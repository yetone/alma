# Postmortem: Telegram机器人聊天处理优化

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-848 |
| **严重级别** | P2 - 中等 (功能缺陷影响用户体验) |
| **影响范围** | 所有使用Telegram机器人的用户，特别是群聊用户 |
| **发生时间** | 2026-02-11 ~ 2026-02-11 |
| **持续时间** | 约 3 小时 |
| **修复 Commits** | 3 个 |

## 事故描述

Telegram机器人在处理群聊消息时存在多个影响用户体验的问题：

1. **群聊消息检测过于保守**：机器人错过了许多应该回复的消息，特别是跟进对话和相关问题
2. **回复消息的图片无法处理**：当用户回复包含图片的消息时，图片内容丢失，影响AI理解上下文
3. **工具生成的图片未自动发送**：bash工具生成的图片路径无法自动发送到Telegram
4. **心跳服务重复报警**：已处理的群聊消息仍然触发不必要的报警通知
5. **默认工作空间未正确使用**：新创建的对话线程未遵循用户设置的默认工作空间

这些问题导致机器人在群聊中表现不佳，用户体验下降。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 02-11 20:15 | 修复心跳服务重复报警问题 | `6129131` |
| 02-11 20:18 | 优化群聊消息检测策略 | `94e8a07` |
| 02-11 23:03 | **主要修复**：综合性Telegram改进 | `0636316` |

## 根因分析

### 问题 1: 群聊消息检测过于保守

**文件**: `electron/channels/telegram-bot.ts`

**问题**：AI判断逻辑过于严格，导致许多应该回复的消息被错过。系统指令要求"保守"判断，只有明确信号才回复。

```typescript
// 问题代码
const prompt = recentCtx
    ? `Recent group chat:\n${recentCtx}\n\nNew message from ${senderName}: "${text}"\n\nIs this message directed at Alma (the bot)? Consider: conversation flow, follow-up to bot's reply, asking for help/info that a bot would answer. Answer YES or NO only.`
    : `In a group chat, someone wrote: "${text}"\n\nWith no prior context, is this likely directed at an AI assistant named Alma? Answer YES or NO only.`;

system: 'You determine if a group chat message is directed at an AI assistant named Alma. Answer ONLY "YES" or "NO". Be conservative — only YES if there are clear signals (follow-up to bot conversation, asking AI-type questions, using bot\'s name without @). Casual chatter between humans → NO.'
```

**修复**：改为"包容性"策略，将Alma视为积极的群组参与者，疑惑时选择回复。

```typescript
// 修复代码  
const prompt = recentCtx
    ? `Recent group chat:\n${recentCtx}\n\nNew message from ${senderName}: "${text}"\n\nShould Alma respond to this message? Consider: is it a follow-up to something Alma said? Is it a question Alma could help with? Is the person engaging with a topic Alma was part of? In a small group, Alma is an active participant — when in doubt, YES. Answer YES or NO only.`
    : `In a small group chat (4 members), someone wrote: "${text}"\n\nAlma is an active group member. Should she respond? If it's a question, comment, or anything conversational — YES. Only NO for very private/irrelevant messages. Answer YES or NO only.`;

system: 'You determine if a group chat message is directed at or relevant to an AI assistant named Alma. Answer ONLY "YES" or "NO". Be INCLUSIVE — answer YES if:\n- Follow-up to Alma\'s reply (even without @mention)\n- Asking questions Alma could answer\n- Talking about topics Alma was involved in\n- Responding to something Alma said\n- General questions in a small group where Alma is expected to participate\n- Using Alma\'s name in any form\nOnly answer NO for purely private conversations between humans that clearly don\'t involve or interest Alma.'
```

### 问题 2: 回复消息的图片无法处理

**文件**: `electron/channels/telegram-bot.ts`

**问题**：TypeScript类型定义中缺少`reply_to_message`的`photo`和`document`字段，导致回复消息中的图片信息丢失。

```typescript
// 问题代码 - 类型定义不完整
interface TelegramUpdate {
    message?: {
        reply_to_message?: {
            from?: { id: number; first_name?: string; username?: string; is_bot?: boolean };
            text?: string;
            caption?: string;
            // 缺少 photo 和 document 字段
        };
    };
}
```

**修复**：补充类型定义并实现图片下载功能。

```typescript
// 修复代码 - 完整的类型定义
interface TelegramUpdate {
    message?: {
        reply_to_message?: {
            from?: { id: number; first_name?: string; username?: string; is_bot?: boolean };
            text?: string;
            caption?: string;
            photo?: Array<{ file_id: string; file_unique_id: string; width: number; height: number; file_size?: number }>;
            document?: { file_id: string; file_unique_id: string; file_name?: string; mime_type?: string; file_size?: number };
        };
    };
}

// 新增图片下载功能
async downloadReplyPhoto(replyTo?: TelegramUpdate['message']['reply_to_message']): Promise<string | null> {
    if (!replyTo?.photo || replyTo.photo.length === 0) return null;
    try {
        const largestPhoto = replyTo.photo[replyTo.photo.length - 1];
        const fileUrl = await this.getFileUrl(largestPhoto.file_id);
        if (!fileUrl) return null;
        const resp = await networkFetch(fileUrl);
        const buffer = Buffer.from(await resp.arrayBuffer());
        const ext = fileUrl.includes('.png') ? '.png' : '.jpg';
        const localPath = `/tmp/alma-telegram-reply-photo-${Date.now()}${ext}`;
        fs.writeFileSync(localPath, buffer);
        return localPath;
    } catch (err) {
        console.error('[TelegramBot] Failed to download reply photo:', err);
        return null;
    }
}
```

### 问题 3: 工具生成图片未自动发送

**文件**: `electron/channels/message-bridge.ts`

**问题**：bash工具生成的图片只存储在工具结果中，但未被自动发送到Telegram，用户需要手动操作。

```typescript
// 问题代码 - 只检查生成的图片部分
await this.sendGeneratedImages(gen.chatId, threadId);
// 缺少对工具结果中图片路径的处理
```

**修复**：新增扫描工具结果并自动发送图片的功能。

```typescript
// 修复代码
await this.sendGeneratedImages(gen.chatId, threadId);

// 新增：检查工具结果中的图片文件路径
await this.sendImagesFromToolResults(gen.chatId, threadId);

private async sendImagesFromToolResults(chatId: number, threadId: string): Promise<void> {
    try {
        const fs = await import('fs');
        const messages = databaseService.getMessagesByThreadId(threadId);
        const lastAsst = [...messages].reverse().find((m: any) => {
            const parsed = typeof m.message === 'string' ? JSON.parse(m.message) : m.message;
            return parsed.role === 'assistant';
        });
        if (!lastAsst) return;
        const parsed = typeof lastAsst.message === 'string' ? JSON.parse(lastAsst.message) : lastAsst.message;
        const parts = parsed.parts || [];
        
        const imagePathRegex = /([/~][^\s`"'<>]+\.(?:jpg|jpeg|png|gif|webp|bmp))/gi;
        const sentPaths = new Set<string>();
        
        for (const part of parts) {
            const partType = part.type || '';
            if (!partType.startsWith('tool-')) continue;
            const text = typeof part.result === 'string' ? part.result : part.text || '';
            if (!text) continue;
            const matches = text.matchAll(imagePathRegex);
            for (const match of matches) {
                let filePath = match[1];
                if (filePath.startsWith('~')) {
                    filePath = filePath.replace('~', process.env.HOME || '/Users/me');
                }
                if (!sentPaths.has(filePath) && fs.existsSync(filePath)) {
                    debugLog(`[MessageBridge] Sending image from tool result: ${filePath}`);
                    await this.bot?.sendPhoto(chatId, filePath);
                    sentPaths.add(filePath);
                }
            }
        }
    } catch (err) {
        debugLog('[MessageBridge] sendImagesFromToolResults error:', err);
    }
}
```

### 问题 4: 默认工作空间未正确使用

**文件**: `electron/channels/message-bridge.ts`

**问题**：创建新对话线程时没有考虑用户设置的默认工作空间，总是使用系统默认值。

```typescript
// 问题代码
const newThread = databaseService.createThread(username ? `Telegram: ${username}` : 'Telegram Chat', defaultModel);
// 缺少工作空间参数
```

**修复**：实现获取用户默认工作空间的逻辑并在创建线程时使用。

```typescript
// 修复代码
function getDefaultWorkspaceId(): string | undefined {
    try {
        const settingsResult = databaseService.getSettings();
        if (settingsResult?.settingsData) {
            const settings = JSON.parse(settingsResult.settingsData);
            const defaultWorkspaceId = settings?.general?.defaultWorkspaceId;
            if (defaultWorkspaceId) {
                const workspace = databaseService.getWorkspaceById(defaultWorkspaceId);
                if (workspace) return defaultWorkspaceId;
            }
        }
        const defaultWorkspace = databaseService.getOrCreateDefaultWorkspace();
        return defaultWorkspace.id;
    } catch (e) {
        debugLog('[MessageBridge] Failed to get default workspace ID:', e);
        return undefined;
    }
}

const newThread = databaseService.createThread(username ? `Telegram: ${username}` : 'Telegram Chat', defaultModel, getDefaultWorkspaceId());
```

### 问题 5: 心跳服务重复报警

**文件**: `electron/services/heartbeatService.ts`

**问题**：即使心跳服务已经处理了群聊消息，仍然会发送报警通知给用户，造成不必要的干扰。

```typescript
// 问题代码 - 无条件发送报警
if (this.sendToTelegram && this.config.targetChatId) {
    const alertText = `💓 Heartbeat Alert:\n\n${responseText}`;
    await this.sendTelegramMessage(alertText);
}
```

**修复**：检查心跳响应是否已处理群聊，如已处理则不发送报警。

```typescript
// 修复代码
const handledGroupChat = responseText.includes('alma group send') || responseText.includes('已经在群');
if (handledGroupChat) {
    console.log('[Heartbeat] Handled group chat proactively, no alert needed');
    return;
}

if (this.sendToTelegram && this.config.targetChatId) {
    const alertText = `💓 Heartbeat Alert:\n\n${responseText}`;
    await this.sendTelegramMessage(alertText);
}
```

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `6129131` | 修复心跳服务重复报警，避免已处理消息的重复通知 |
| `94e8a07` | 优化群聊检测策略，从保守改为包容，提高回复率 |
| `0636316` | **主要修复**：综合性改进，包括图片处理、工作空间支持等 |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **消息遗漏** | 中 | 群聊中机器人错过应该回复的消息 |
| **上下文丢失** | 中 | 回复包含图片的消息时，图片信息无法传递给AI |
| **功能缺失** | 中 | 工具生成的图片需要手动发送，用户体验不佳 |
| **通知干扰** | 低 | 重复的心跳报警通知影响用户 |
| **工作空间混乱** | 低 | 新对话未使用用户设置的默认工作空间 |

## 经验教训

### 1. AI判断策略需要结合实际使用场景

在小群聊环境中，机器人应该表现为积极参与者，而不是被动响应工具。过于保守的判断策略会导致用户体验下降。

**行动项**: 建立不同群聊场景的响应策略文档，避免一刀切的判断逻辑。

### 2. 数据类型定义需要完整准确

TypeScript类型定义不完整会导致运行时数据丢失，特别是在处理第三方API响应时。

**行动项**: 建立API响应类型定义的验证流程，确保类型与实际数据结构一致。

### 3. 工具链集成需要端到端考虑

生成内容的工具链应该考虑完整的用户体验，包括自动化的结果传递和展示。

**行动项**: 为所有生成型工具建立统一的结果处理机制。

## 预防措施

### 短期

- [ ] 为群聊消息检测添加A/B测试机制
- [ ] 建立Telegram API响应数据的监控和验证
- [ ] 添加工具结果图片路径的自动扫描测试

### 长期

- [ ] 重构消息处理架构，支持可配置的响应策略
- [ ] 实现统一的多媒体内容处理管道
- [ ] 建立用户偏好设置的全局一致性保证机制

## 相关文档

- `electron/channels/message-bridge.ts` - 主要消息处理逻辑
- `electron/channels/telegram-bot.ts` - Telegram机器人核心功能
- `electron/services/heartbeatService.ts` - 心跳服务和报警机制
- `electron/services/cronService.ts` - 定时任务服务
- `electron/tools/createThread.ts` - 对话线程创建工具
- `electron/skills/skillsManager.ts` - 技能管理器