# Postmortem: 应用冻结与空白重试修复

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-851 |
| **严重级别** | P1 - 严重 (主要功能不可用 / 数据丢失风险) |
| **影响范围** | 所有使用 Electron 桌面应用的用户，尤其是 AI 生成期间、工具图片渲染、预览服务器、AutoContinue 与重试场景 |
| **发生时间** | 2026-09-07 06:19 ~ 2026-09-07 12:27（修复提交时间范围，实际缺陷可能存在更久） |
| **持续时间** | 约 6 小时 8 分（从首个修复到最后一个修复提交） |
| **修复 Commits** | 3 个 |

## 事故描述

本次事故涉及多个相互关联的缺陷，最终表现为两类主要症状：

1. **应用冻结**：渲染进程出现无响应（hang）时，Electron 不会发出 `render-process-gone` 事件，窗口可能永远卡死。此前没有主进程级别的看门狗，用户只能手动结束进程。同时，SQLite 数据库新增文件没有启用增量 auto-vacuum，图片与工具历史持续膨胀，未来在主线程执行全量 `VACUUM` 时会造成长时间阻塞。渲染进程还长期收到携带大量 base64 图像的消息，进一步加重 UI 卡顿。预览服务器的日志无限增长，依赖安装没有超时，也可能导致界面挂起。

2. **空白重试**：当模型仅返回推理内容（reasoning）或普通工具轨迹而没有用户可见的最终回答时，系统误认为生成成功，留下空白消息或覆盖原有有效回复。续写（AutoContinue / AttemptCompletion 提醒）在同一个消息气泡中重新进入生成循环时，因 `readUIMessageStream` 从空消息开始，节流的数据库写入覆盖了此前已持久化的 parts，导致大量工具调用丢失，轨迹不完整。

该事故导致用户可能看到界面无响应、消息空白、历史记录丢失，并且存在因崩溃/强制关闭导致未保存草稿丢失的风险。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2026-09-07 06:19 | fix(server): 续写时保留已持久化的 parts | `d8a96bd3` |
| 2026-09-07 11:46 | fix: 防止空白重试与 UI 加载挂起 | `5f9efd4b` |
| 2026-09-07 12:27 | fix: 约束应用级冻结故障域 | `7a2a6ce3` |

## 根因分析

### 问题 1: 渲染进程无响应后无恢复机制

**文件**: `electron/main.ts`

**问题**：Electron 的渲染进程若发生 JS 主线程长时间阻塞（例如死循环、过重渲染），不会触发 `render-process-gone`，窗口会保持在卡死状态。此前主进程完全没有监听 `unresponsive` / `responsive` 事件，用户只能等待或手动强杀应用，既丢失未保存内容，也无法收集诊断信息。同时，HeapWatcher 以 250ms 间隔轮询，每秒产生四次多进程指标转储，在大规模开发场景下严重干扰性能，本身就是潜在的冻结诱因。

**修复**：在主进程为窗口添加 `unresponsive` 监听，弹出对话框让用户选择“重新加载界面”或“继续等待”。记录渲染进程指标与 hang 日志，并在恢复响应时输出持续时长。将 HeapWatcher 轮询间隔从 250ms 拉长到 2 秒，减少性能干扰。

```typescript
// 问题代码（HeapWatcher 轮询过频）
pollMs: 250,

// 修复代码
// 250ms produced four multi-process metric dumps per second and
// materially distorted large-profile development runs. Two
// seconds still catches growth waves without becoming one.
pollMs: 2_000,
```

```typescript
// 新增渲染进程看门狗
const target = win;
let promptOpen = false;
let stillUnresponsive = false;
let unresponsiveAt = 0;

target.on('unresponsive', () => {
    if (target.isDestroyed()) return;
    stillUnresponsive = true;
    unresponsiveAt = Date.now();
    const metrics = app.getAppMetrics().map(metric => ({
        type: metric.type,
        pid: metric.pid,
        cpu: Math.round(metric.cpu.percentCPUUsage),
        workingSetKb: metric.memory.workingSetSize,
    }));
    console.error('[RendererWatchdog] Main window became unresponsive', metrics);
    captureWarning('renderer-unresponsive', { metrics });
    void fs.promises
        .appendFile(path.join(app.getPath('userData'), 'renderer-hang.log'), `${new Date().toISOString()} unresponsive ${JSON.stringify(metrics)}\n`)
        .catch(() => {});

    if (promptOpen) return;
    promptOpen = true;
    void dialog
        .showMessageBox(target, {
            type: 'warning',
            title: 'Alma is not responding',
            message: 'The Alma interface has stopped responding.',
            detail: 'You can keep waiting, or reload only the interface. Messages already saved by Alma will remain in the conversation.',
            buttons: ['Reload interface', 'Keep waiting'],
            defaultId: 1,
            cancelId: 1,
            noLink: true,
        })
        .then(result => {
            if (result.response === 0 && stillUnresponsive && !target.isDestroyed()) {
                target.webContents.reload();
            }
        })
        .finally(() => {
            promptOpen = false;
        });
});

target.on('responsive', () => {
    if (!stillUnresponsive) return;
    stillUnresponsive = false;
    const durationMs = unresponsiveAt > 0 ? Date.now() - unresponsiveAt : 0;
    console.warn(`[RendererWatchdog] Main window responsive again after ${durationMs}ms`);
    captureWarning('renderer-responsive-again', { durationMs });
});
```

### 问题 2: SQLite 新库未启用增量 auto-vacuum，图片 base64 持久化导致数据库膨胀

**文件**: `electron/database-sqlite.ts`

**问题**：新建 SQLite 数据库默认使用 `auto_vacuum = NONE`。随着图片与工具历史高频写入/删除，数据库文件会无限增长，而未来一旦在主线程执行全量 `VACUUM`，将造成长时间 stop-the-world 卡顿。同时，`extractAndPersistImages` 只识别 `image_base64`，持续的 base64 图片以 data URL 形式长期留在数据库与消息 JSON 中，进一步加剧膨胀。旧有查询也只扫描 `%;base64,%`，无法覆盖 `"image_base64"` 字段。

**修复**：对于新建数据库，在创建表之前设置 `auto_vacuum = INCREMENTAL`，并在启动后 60 秒以 `incremental_vacuum(256)` 的微小分片执行维护，避免长时间阻塞。扩展图片提取逻辑，优先使用 `image_cache_file` 引用（指向 `http://localhost/api/gallery/cache/...`），减少 base64 存储。将查询条件扩充为同时匹配 `image_base64`。

```typescript
// 问题代码
const sqlite = new DatabaseConstructor(this.dbPath);
// 无 auto_vacuum 设置

// 修复代码
const isNewDatabase = !fs.existsSync(this.dbPath) || fs.statSync(this.dbPath).size === 0;
const sqlite = new DatabaseConstructor(this.dbPath);
if (isNewDatabase) sqlite.pragma('auto_vacuum = INCREMENTAL');

// 后续维护分片
const maintenanceTimer = setTimeout(() => {
    try {
        if (Number(sqlite.pragma('auto_vacuum', { simple: true })) === 2) {
            sqlite.pragma('incremental_vacuum(256)');
        }
    } catch (error) {
        console.warn('[Database] Incremental vacuum slice failed:', error);
    }
}, 60_000);
maintenanceTimer.unref();
```

```typescript
// 问题代码：只识别 base64
const output = p.output as { image_base64?: unknown; mime_type?: unknown };
if (typeof output.image_base64 !== 'string' || output.image_base64.length < 16) return null;
const mediaType = ...;
const filename = ...;
return { mediaType, filename, url: `data:${mediaType};base64,${output.image_base64}` };

// 修复代码：同时识别缓存文件引用
const output = p.output as { image_base64?: unknown; image_cache_file?: unknown; mime_type?: unknown };
const mediaType = ...;
const filename = ...;
if (typeof output.image_base64 === 'string' && output.image_base64.length >= 16) {
    return { mediaType, filename, url: `data:${mediaType};base64,${output.image_base64}` };
}
if (typeof output.image_cache_file === 'string' && output.image_cache_file === path.basename(output.image_cache_file)) {
    return { mediaType, filename, url: `http://localhost/api/gallery/cache/${output.image_cache_file}` };
}
return null;
```

```typescript
// 查询条件扩充
// 问题代码
.where(sql`${chatMessages.message} LIKE '%;base64,%'`)

// 修复代码
.where(sql`${chatMessages.message} LIKE '%;base64,%' OR ${chatMessages.message} LIKE '%"image_base64"%'`)
```

### 问题 3: 渲染进程消息载荷携带大体积 base64 图像导致 UI 卡顿

**文件**: `electron/rendererMessagePayload.ts`（新增）

**问题**：此前发送给渲染进程的消息体直接包含了工具输出中的 `image_base64` 字段，大型图像会显著增加 IPC 与渲染内存负担，是 UI 不响应的重要诱因。

**修复**：新增 `rendererMessagePayload.ts`，提供三个函数：

- `slimMessageImagesForRenderer`：将工具输出中的 `image_base64` 替换为已持久化的图片 URL（`image_url`），避免向渲染进程发送大块 base64。
- `externalizeToolImageBase64`：在持久化侧将 base64 提取为 gallery cache 文件，改为存储 `image_cache_file`。
- `rehydrateCachedToolImages`：仅在需要回传给模型时从缓存文件重新加载 base64。

```typescript
// 新增：渲染前进消息瘦身（关键逻辑）
const getFlatToolImageOutput = (part: unknown): ToolImageOutput | null => {
    if (!part || typeof part !== 'object') return null;
    const candidate = part as { type?: unknown; state?: unknown; output?: unknown };
    if (typeof candidate.type !== 'string' || !(candidate.type.startsWith('tool-') || candidate.type === 'dynamic-tool')) return null;
    if (typeof candidate.state === 'string' && candidate.state !== 'output-available') return null;
    if (!candidate.output || typeof candidate.output !== 'object') return null;
    return candidate.output as ToolImageOutput;
};
```

测试用例验证了 slim 后原始消息未被修改，且 `image_base64` 被替换为 `image_url`。

### 问题 4: 无用户可见输出导致空白重试与失败状态残留

**文件**: `electron/assistantOutput.ts`, `electron/database-sqlite.ts`

**问题**：某些模型或供应商可能只返回 `reasoning` 类型的推理部分或普通工具轨迹，便停止输出。此前系统没有区分“有真实回答”和“只有推理/工具痕迹”，导致将这类空响应视为成功，渲染出空白消息。失败的重试（replacement）也会作为完整路径被提交，即使没有可展示内容也不会回滚，用户看到空白气泡或丢失原有答案。

**修复**：新增 `hasUserVisibleAssistantOutput` 判断消息是否存在用户可见输出（文本、`AttemptCompletion` 结果、图片/文件）。同时，在 `DatabaseService` 中新增两个事务方法：

- `rollbackFailedReplacement`：如果替换消息没有可展示输出或失败，回滚到旧响应并删除新分支。
- `discardFailedAssistantMessage`：删除位于活动路径尾部的无输出助手消息。

```typescript
// 新增：判断是否具有用户可见输出
export function hasUserVisibleAssistantOutput(message: Pick<UIMessage, 'parts'> | null | undefined): boolean {
    if (!Array.isArray(message?.parts)) return false;

    return message.parts.some(part => {
        const candidate = part as unknown as Record<string, unknown>;
        const type = candidate.type;

        if ((type === 'text' || type === 'output_text') && hasNonEmptyString(candidate.text)) return true;

        if (type === 'tool-AttemptCompletion') {
            const output = candidate.output as Record<string, unknown> | undefined;
            const input = candidate.input as Record<string, unknown> | undefined;
            return hasNonEmptyString(output?.result) || hasNonEmptyString(input?.result);
        }

        if (type === 'file' || type === 'image' || type === 'output_image') {
            return hasNonEmptyString(candidate.url) || hasNonEmptyString(candidate.data) || candidate.image != null;
        }

        return false;
    });
}
```

```typescript
// 新增：失败替换回滚（摘要）
rollbackFailedReplacement(threadId, targetMessageId, replacementMessageId): boolean {
    const rollback = this.sqlite.transaction(() => {
        const target = this.getMessageById(targetMessageId);
        const replacement = this.getMessageById(replacementMessageId);
        if (!target || !replacement || target.threadId !== threadId || replacement.threadId !== threadId) return false;
        if ((target.slotId ?? target.id) !== (replacement.slotId ?? replacement.id)) return false;

        const thread = this.getThreadById(threadId);
        const meta = (thread.metadata || {}) as any;
        const activePath: string[] = Array.isArray(meta.activePath) ? [...meta.activePath] : [];
        const replacementIndex = activePath.indexOf(replacementMessageId);
        if (replacementIndex === -1 || activePath.includes(targetMessageId)) return false;

        const savedTails = { ...(meta.savedTails || {}) } as Record<string, string[]>;
        const restoredTail = Array.isArray(savedTails[targetMessageId]) ? savedTails[targetMessageId] : [];
        const newActive = [...activePath.slice(0, replacementIndex), targetMessageId, ...restoredTail];
        delete savedTails[targetMessageId];
        delete savedTails[replacementMessageId];

        this.updateThread(threadId, { metadata: { ...meta, activePath: newActive, savedTails } });
        this.db!.delete(chatMessages).where(eq(chatMessages.id, replacementMessageId)).run();
        return true;
    });

    const rolledBack = rollback();
    if (rolledBack) {
        this.removeGalleryImagesForMessage(replacementMessageId);
        this.deleteFtsForMessage(replacementMessageId);
        this.deleteReferenceLinksForMessage(replacementMessageId);
    }
    return rolledBack;
}
```

### 问题 5: 预览日志无限增长与依赖安装无超时挂起

**文件**: `electron/previewLog.ts`, `electron/previewServerManager.ts`

**问题**：预览服务器在 `bun install` 期间，`info.logOutput` 和 `stderr` 使用 `+=` 无限拼接，随着 WebSocket 推送持续增长，最终可能导致内存膨胀和渲染端卡顿。依赖安装没有超时控制，一旦网络或子进程卡死，整个预览流程永久挂起。

**修复**：新增 `previewLog.ts`，提供有界日志追加函数 `appendPreviewLog`，超过限制后截断并保留尾部。为 `bun install` 子进程增加 120 秒超时，超时后发送 `SIGTERM` 并返回明确错误。

```typescript
// 问题代码（预览服务器）
info.logOutput = (info.logOutput || '') + output;
stderr += output;

// 修复代码
const DEPENDENCY_INSTALL_TIMEOUT_MS = 120_000;

let stderr = '';
let settled = false;
const finish = (error?: Error) => {
    if (settled) return;
    settled = true;
    clearTimeout(timeout);
    if (error) reject(error);
    else resolve();
};
const timeout = setTimeout(() => {
    child.kill('SIGTERM');
    finish(new Error(`Dependency installation timed out after ${DEPENDENCY_INSTALL_TIMEOUT_MS / 1000}s`));
}, DEPENDENCY_INSTALL_TIMEOUT_MS);

child.stdout?.on('data', (data: Buffer) => {
    const output = data.toString();
    console.log(`[Preview ${workspaceId}] bun install:`, output.trim());
    info.logOutput = appendPreviewLog(info.logOutput, output);
    this.notifyCallbacks(info);
});

child.stderr?.on('data', (data: Buffer) => {
    const output = data.toString();
    stderr = appendPreviewLog(stderr, output, 4_000);
    console.log(`[Preview ${workspaceId}] bun install stderr:`, output.trim());
    info.logOutput = appendPreviewLog(info.logOutput, output);
    this.notifyCallbacks(info);
});
```

```typescript
// 新增：有界日志函数
export const PREVIEW_LOG_LIMIT = 100_000;

export function appendPreviewLog(existing: string | undefined, chunk: string, limit = PREVIEW_LOG_LIMIT): string {
    const combined = (existing || '') + chunk;
    if (combined.length <= limit) return combined;
    return `[older preview output truncated]\n${combined.slice(-(limit - 33))}`;
}
```

### 问题 6: 同气泡续写覆盖已持久化 parts，导致轨迹丢失

**文件**: `electron/server.ts`

**问题**：AutoContinue 和 AttemptCompletion 提醒重试会以同一个 `uiMessageId` 重新进入生成循环。但 `readUIMessageStream` 总是从空消息开始，因此新产生的节流数据库写入会替换掉之前迭代已持久化的所有 parts。在 FrontierHarness 验证中，`arktype` 线程 91 次 Bash 调用只保留了最后约 24 次，大量工具轨迹丢失，严重时会造成重试看起来“空白”。

**修复**：引入 `sameBubbleContinuation` 变量；在进入续写循环前，从数据库读取已持久化的助手消息并结构化克隆；在 `readUIMessageStream` 调用时传入 `message: sameBubbleContinuation`，使 SDK 在该消息基础上追加而非覆盖。每次使用后重置，确保其他路径仍从新气泡开始。

```typescript
// 问题代码：续写从空消息开始
readUIMessageStream({
    stream: toUIMessageStream({
        stream: result.stream,
        tools: selectedTools,
        ...
    }),
    ...
});

// 修复代码
let sameBubbleContinuation: UIMessage | undefined;
const captureSameBubbleContinuation = (): void => {
    try {
        const stored = messageStorageId ? databaseService.getMessageById(messageStorageId)?.message : undefined;
        sameBubbleContinuation = stored && stored.role === 'assistant' ? (structuredClone(stored) as UIMessage) : undefined;
    } catch (err) {
        console.warn('[Continuation] failed to load the persisted assistant message, restarting from empty parts:', err);
        sameBubbleContinuation = undefined;
    }
};

// 在续写处
readUIMessageStream({
    // Resume the persisted bubble on same-message continuations
    message: sameBubbleContinuation,
    stream: toUIMessageStream({ ... }),
    ...
});

// 使用后重置
sameBubbleContinuation = undefined;

// 在进入续写分支前捕获
captureSameBubbleContinuation();
continue;
```

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `7a2a6ce3` | fix: bound app-wide freeze failure domains（渲染看门狗、HeapWatcher 降频、SQLite 增量 vacuum、图像缓存、渲染进程消息瘦身） |
| `5f9efd4b` | fix: prevent blank retries and UI loading hangs（用户可见输出判定、失败回滚、预览日志有界化、依赖安装超时） |
| `d8a96bd3` | fix(server): keep persisted parts across same-bubble continuations（续写保留已持久化 parts） |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **应用无响应** | 严重 | 渲染进程卡死时无法恢复，用户被迫强杀应用，未保存草稿可能丢失 |
| **数据丢失** | 严重 | 同气泡续写覆盖历史工具 parts，轨迹不完整；失败重试留下空白消息 |
| **空白重试** | 严重 | 模型仅返回推理/工具痕迹时，用户看到空白回复且系统未重试 |
| **UI 卡顿** | 高 | 大体积 base64 图像与无限增长的预览日志增加渲染内存压力 |
| **数据库膨胀** | 中 | 新库缺少增量 auto-vacuum，未来全量 VACUUM 会阻塞主线程 |
| **预览服务器挂起** | 中 | 依赖安装无超时，可能无限等待 |

## 经验教训

### 1. 渲染进程需要主进程级恢复逃生通道

渲染进程 hung 不同于崩溃，Electron 不会主动退出。主进程必须监听 `unresponsive` 并提供显式恢复选项，同时记录分析指标。保留“继续等待”为默认选项，避免在用户不知情下丢弃未保存草稿。

**行动项**: 审查所有浏览器窗口，确保主进程有统一的 unresponsive 处理策略和诊断日志。

### 2. 数据库体积与维护必须考虑“未来冻结”

全量 `VACUUM` 是经典的 stop-the-world 阻塞源。对于新数据库应默认启用增量 auto-vacuum，并将维护任务切分为微小的异步分片，避免主线程长时间暂停。持久化时优先引用外部文件而非嵌入 base64。

**行动项**: 为现有数据库提供离线压缩迁移方案；添加数据库体积增长告警。

### 3. “成功”必须基于用户可见输出判定

模型可能正常返回但没有任何用户可读内容。系统不能仅以“流结束”或“无异常”作为成功标准，必须验证最终消息是否包含文本、有效工具完成结果或媒体内容，否则应回滚或触发重试。

**行动项**: 在生成完成路径强制调用 `hasUserVisibleAssistantOutput`，失败响应自动进入清理/回滚流程。

### 4. 同一资源的续写必须显式续接状态

对同一消息的续写（AutoContinue、reminder 重试）必须传入已持久化的消息作为起点，而不是每次都从空消息开始。否则后续写入会丢失此前状态，造成静默数据丢失。

**行动项**: 审查所有 `readUIMessageStream` 调用点，确认续写场景都正确传递了消息种子。

### 5. 异步流与日志增长要有边界

WebSocket 推送、安装日志等无限拼接的字符串会逐渐拖垮内存。任何追加操作都应有上限，并采用截断/轮换策略。对可能无限等待的外部进程必须有超时。

**行动项**: 建立统一的日志有界写入与子进程超时规范。

## 预防措施

### 短期

- [ ] 为渲染进程 unresponsive / responsive 事件添加集成测试与模拟测试
- [ ] 对所有数据库写入路径添加失败回滚测试，特别是重试替换与失败清理
- [ ] 在生成完成检查点强制使用 `hasUserVisibleAssistantOutput`
- [ ] 审查所有 WebSocket / 日志追加点，统一使用 `appendPreviewLog` 等有界函数
- [ ] 为依赖安装、外部命令统一设置超时参数

### 长期

- [ ] 实现渲染进程状态快照与恢复机制，减少用户数据丢失
- [ ] 迁移现有数据库到增量 auto-vacuum 模式，制定离线压缩流程
- [ ] 建立自动化 E2E 测试覆盖 AutoContinue、AttemptCompletion、失败重试、预览服务器挂起等场景
- [ ] 引入前端渲染负载监控，当 IPC 消息过大时自动降级/分片
- [ ] 将用户可见输出判定标准化库化，避免各处重复实现不一致

## 相关文档

- `electron/main.ts` - 渲染进程看门狗、HeapWatcher 降频
- `electron/database-sqlite.ts` - SQLite 增量 auto-vacuum、图像缓存、失败回滚、查询扩充
- `electron/rendererMessagePayload.ts` - 渲染进程消息瘦身与图像缓存流转
- `electron/assistantOutput.ts` - 用户可见输出判定
- `electron/previewLog.ts` - 预览日志有界追加
- `electron/previewServerManager.ts` - 依赖安装超时与日志限长
- `electron/server.ts` - 同气泡续写保留持久化 parts
- `eval/frontierharness/README.md` - 修复记录与 2026-09-07 双任务验证详情