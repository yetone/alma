# Postmortem: Codex 消息与命令处理问题

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-893 |
| **严重级别** | P1 - 高（核心用户流程受影响：消息丢失、审批命令展示错误、输入框状态误判） |
| **影响范围** | 所有使用 Codex agent 的桌面端、iOS、Android 用户，尤其是审批卡、`/status`、`/hooks`、`/config` 等 Codex 内置命令，以及 Codex 运行期间继续发送消息的场景 |
| **发生时间** | 2027-01-02 10:45 ~ 2027-01-02 12:28 (+0800) |
| **持续时间** | 约 1 小时 43 分钟 |
| **修复 Commits** | 3 个 |

## 事故描述

本次事故包含三类相互关联但根因不同的 Codex 消息与命令处理问题：

1. **Codex 审批卡错误展示命令片段**  
   Codex 在运行命令或请求编辑外部文件前会弹出审批卡。旧解析逻辑错误地复用了 Claude Code 的布局假设，将审批卡中“选项上方的一行”当成问题本身。由于 Codex 的问题位于面板顶部，而选项上方的一行通常是命令的最后一行或文件列表的最后一段，用户会看到审批卡只问 `-20`、`PY` 之类的片段，完整命令被截断成灰色原文，第二个选项被排版截掉。这属于安全风险：用户可能在未看清完整命令的情况下批准执行。

2. **`/status` 等 Codex 命令后发送消息会丢失**  
   Codex 的 `/status`、`/hooks`、`/warnings`、`/config` 以及各种选择器会在输入框的位置绘制面板。旧发送逻辑未检测到输入框已被面板覆盖，直接将消息键入面板中，消息就此丢失。同时桌面端聊天区也未展示这类命令面板内容，`/` 命令列表严重滞后于当时 Codex 版本。

3. **Codex 运行期间发送的消息从聊天中消失，或停留在 Codex 输入框内**  
   旧逻辑在发送成功后启动固定超时，超时即从聊天中移除“已发送”状态。Codex 在一条命令运行结束前不会真正接收新消息，导致用户在 Codex 运行期间发送的消息很可能在进入 transcript 或队列前就被客户端删除。Electron 端也没有在 agent 处于 `working` 状态时重新检查输入框，丢失的 Enter 按键无人补发，消息可能一直卡在 Codex 输入框。这个问题与 Codex 0.180 新版输入框被上下边框包围、底部 footer 位于第二条边框之下的新布局叠加，使旧 composer 检测逻辑进一步失效。

这三类问题覆盖 Codex 审批、命令面板、运行期间发送消息等关键路径，跨越 server、desktop、Electron、Android、iOS 多个端。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2027-01-02 10:45:46 | fix(herdr): Codex 工作期间发送的消息从聊天中消失，或停留在 Codex 输入框 (GitHub: alma-releases#1168) | `6eae32470` |
| 2027-01-02 11:52:13 | fix(herdr): `/status` 等 Codex 命令后发送的消息丢失，`/` 列表过时 (GitHub: #1756) | `2f356853c` |
| 2027-01-02 12:28:30 | fix(herdr): Codex 审批卡错误使用命令最后片段作为问题并截断其余内容 (GitHub: #1183) | `166152002` |

## 根因分析

### 问题 1: Codex 审批卡解析器复用 Claude Code 布局假设

**文件**: `android-native/app/src/main/java/me/yetone/alma/agents/AgentScreen.kt`、`CodexApproval.kt`、`AgentPaneView.kt`、`desktop-native/internal/herdr/prompt_codexapproval.go`、`ios-native/Alma/Agents/CodexApproval.swift`

**问题**：旧 parser 在 Codex 分支的最后直接返回通用解析结果。该通用解析假设“问题位于选项上方一行”，这对 Claude Code 成立，但对 Codex 不成立——Codex 的问题在面板顶部，选项上方一行是命令的最后一段。因此审批卡的问题文本变成 `-20`、`PY` 等末尾片段，完整命令以灰色原文显示且第二个选项被截断。此外，原本用于将终端自动换行行重新合并的 `unwrap` 函数是局部函数，无法被新的专用 Codex 解析器复用。

```typescript
// 问题代码 - AgentScreen.kt
return prompt

// 问题代码 - AgentPaneView.kt
val title = context.title.ifEmpty { if (command != null) "Command" else "" }
```

**修复**：新增专用 `CodexApproval` 解析器，显式识别 Codex 审批卡的完整结构：顶部问题、Reason、完整命令（或目标文件）、所有选项全文。同时引入 `untitled` 语义：当问题本身已经说明要运行命令时，不再添加多余的 “Command” 标题。`unwrapRows` 被提取为可复用函数，供通用面板解析和 Codex 专用解析共用。

```kotlin
// 修复代码 - AgentScreen.kt
return CodexApproval.read(whole, off + bst.first, prompt)

// 修复代码 - AgentPaneView.kt
val title = context.title.ifEmpty { if (command != null && !context.untitled) "Command" else "" }

// 修复代码 - CodexApproval.kt
internal object CodexApproval {
    private val option = Regex("""^([❯›>]\s*)?(\d{1,2})[.)]\s+(.+)$""")
    private const val FILE = "Destination:"

    fun read(rows: List<String>, one: Int, p: PendingPrompt): PendingPrompt {
        val labels = choices(rows.subList(one, rows.size))
        if (labels.size != p.options.size || labels.lastOrNull()?.startsWith("No, and tell Codex ") != true) return p
        val head = (one - 1 downTo 0).firstOrNull { i ->
            val t = rows[i].trim()
            (t.startsWith("Would you like to ") || t.startsWith("Do you want to approve ")) && (i == 0 || rows[i - 1].isBlank())
        }
        ...
        return p.copy(
            question = question.ifEmpty { null },
            options = p.options.mapIndexed { i, o -> o.copy(label = labels[i]) }
        )
    }
}
```

---

### 问题 2: Codex 命令面板覆盖输入框，发送路径未识别与关闭面板

**文件**: `server-go/internal/herdr/callroute.go`、`server-go/internal/herdr/corecall2.go`、`server-go/internal/herdr/codex_panel.go`、`desktop-native/internal/app/hdc_agypanel.go`、`hdc_bars.go`、`android-native/app/src/main/java/me/yetone/alma/agents/AgentCommand.kt`

**问题**：Codex 的 `/status`、`/hooks`、`/warnings`、`/config` 及 pickers 会绘制在输入框位置，覆盖 composer。旧发送路径没有在发送前检测并关闭面板，导致消息被键入到面板内，而不是 composer。此外，桌面端聊天区没有展示这类命令面板的输出，且各端 `/` 命令列表滞后于 Codex 的实际命令集。

```kotlin
// 问题代码 - AgentCommand.kt: 过时的 Codex 命令列表
"codex" -> listOf(
    AgentCommand("compact", w("Summarize the conversation to free up context")),
    AgentCommand("new", w("Start a new conversation")),
    AgentCommand("model", w("Choose the model")),
    AgentCommand("review", w("Review the current changes")),
)
```

**修复**：服务端在发送用户消息前，先发送一次 Esc 关闭 Codex 面板；当 Codex 列出早期会话等无法安全关闭的场景时，拒绝发送并给出原因。桌面端 chat 通过 `hdcShownReader` 读取面板屏幕内容并显示在命令下方。`/` 命令列表同步更新为当前 Codex 版本。

```kotlin
// 修复代码 - AgentCommand.kt: 更新后的 Codex 命令列表
"codex" -> listOf(
    AgentCommand("compact", w("Summarize the conversation to free up context")),
    AgentCommand("new", w("Start a new conversation")),
    AgentCommand("model", w("Choose the model")),
    AgentCommand("fast", w("Answer faster, for more of your usage")),
    AgentCommand("permissions", w("Choose what it may do without asking")),
    AgentCommand("status", w("Show the session's configuration and token usage")),
    AgentCommand("review", w("Review the current changes")),
    AgentCommand("diff", w("Show the git diff, new files included")),
    AgentCommand("plan", w("Plan before making changes")),
    AgentCommand("goal", w("Work until a goal is reached"), "<goal>"),
    AgentCommand("resume", w("Resume an earlier conversation")),
    AgentCommand("fork", w("Fork the conversation")),
    AgentCommand("rename", w("Rename the conversation"), "<name>"),
    AgentCommand("skills", w("Use a skill")),
    AgentCommand("mcp", w("List MCP tools")),
)
```

```go
// 修复代码 - hdc_agypanel.go: 命令面板现在是显示内容的一部分
// What agy draws for a command of its own (/skills, /usage) is under its
// input box and nowhere else, and what Codex answers to one of its (/status,
// /mcp) is over its box or in its place: the chat shows it below the
// command, read from the pane's screen while it is up.
```

---

### 问题 3: 消息发送状态机忽略 Codex 工作状态，sent 消息被过早删除

**文件**: `android-native/app/src/main/java/me/yetone/alma/agents/AgentsModel.kt`、`desktop-native/internal/herdr/chat_sending.go`、`electron/herdr/core-source.ts`、`core-status.ts`、`pane-health.ts`、`submit.ts`

**问题**：旧逻辑在发送成功后只判断 `waitingForTranscript`，超时后立即删除聊天中“已发送”的占位消息。但 Codex 在运行命令期间不会立即接收新消息，导致消息可能在进入 transcript 或队列前就被客户端删除。Electron 端在 `terminal.send` 返回 `started: true` 时不会重新检查输入框；当 agent 状态为 `working` 时，即使消息仍停留在 Codex 输入框，也不补发 Enter。同时，Codex 0.180 将 composer 放在两条 `─` 边框之间，footer 紧贴第二条边框下方，旧 `codexComposer` 会把 footer 误读成 composer 内容。

```typescript
// 问题代码 - AgentsModel.kt
fun sent(id: String, scope: CoroutineScope) {
    val hold = SENT_HOLD_MS
    scope.launch {
        val since = System.currentTimeMillis()
        do {
            delay(hold)
        } while (waitingForTranscript && System.currentTimeMillis() - since < hold * 90)
        drop(setOf(id))
    }
}
```

**修复**：在客户端引入 `working && !isCommand(...)` 条件。当 agent 正在工作且消息不是 agent 自身命令时，继续保留“已发送”占位，直到 agent 停止工作或超时上限。Electron 端即使 `terminal.send` 返回 `started: true`，只要 agent 处于 `working` 态且属于 `claude/codex/grok`，也会重新检查输入框并补发 Enter。`codexComposer` 被重写为 `codexBox`，通过上下 `─` 边框定位 composer，避免读取 footer。

```kotlin
// 修复代码 - AgentsModel.kt
fun sent(id: String, scope: CoroutineScope) {
    val hold = sentHoldMs
    scope.launch {
        val since = System.currentTimeMillis()
        do {
            delay(hold)
        } while (mayStillCome(id) && System.currentTimeMillis() - since < hold * 90)
        drop(setOf(id))
    }
}

private fun mayStillCome(id: String): Boolean {
    val item = sending.firstOrNull { it.id == id } ?: return false
    return waitingForTranscript || (working && !isCommand(item.text ?: ""))
}
```

```go
// 修复代码 - chat_sending.go
func (s *ChatStore) Sent(id string) { s.sentFor(id, 1) }

func (s *ChatStore) sentFor(id string, n int) {
	time.AfterFunc(ChatSentLinger, func() {
		s.mu.Lock()
		i := slices.IndexFunc(s.state.Sending, func(it ChatItem) bool { return it.ID == id })
		waits := s.working && n < chatSentMost && i >= 0 && !chatCommand(s.state.Sending[i].Text)
		s.mu.Unlock()
		if waits {
			s.sentFor(id, n+1)
			return
		}
		s.Unsend(id)
	})
}
```

```typescript
// 修复代码 - core-source.ts
let sent: { started?: boolean; status?: string } | null;
...
const busy = sent?.started === true && sent.status === 'working' && /^(?:claude|codex|grok)$/.test(agent ?? '');
if (sent?.started !== true || busy) {
    const pressed = await ensureSubmitted(
        { ...submitIo, busy },
        text,
        sent?.started === false ? 0 : SUBMIT_SETTLE_MS
    );
}
```

```typescript
// 修复代码 - core-status.ts
export function codexComposer(screen: string): string | null {
    return codexBox(screen.split(/\r?\n/).map(l => l.replace(/\s+$/, '')))?.text ?? null;
}

/** A rule over or under Codex's composer, as wide as the screen. */
const CODEX_EDGE = /^─{10,}$/;

export function codexBox(rows: string[]): { text: string; from: number } | null {
    for (let i = rows.length - 1; i >= 0; i--) {
        const ruled = i > 0 && CODEX_EDGE.test(rows[i - 1]);
        const first = rows[i].match(ruled ? /^\s{0,3}›\s?(.*)$/ : /^›\s?(.*)$/);
        if (!first) continue;
        let end = i + 1;
        while (end < rows.length && rows[end] !== '' && !CODEX_EDGE.test(rows[end])) end++;
        const closed = end < rows.length && rows[end] !== '';
        if (!(ruled && closed) && rows.slice(closed ? end + 1 : end).some(l => l !== '' && !/^\s/.test(l))) return null;
        return { text: [first[1], ...rows.slice(i + 1, end).map(l => l.trim())].join('\n').trim(), from: ruled ? i - 1 : i };
    }
    return null;
}
```

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `6eae32470` | fix(herdr): Codex 工作期间发送的消息从聊天中消失，或停留在 Codex 输入框 (GitHub: alma-releases#1168) |
| `2f356853c` | fix(herdr): `/status` 等 Codex 命令后发送消息丢失，`/` 列表过时 (GitHub: #1756) |
| `166152002` | fix(herdr): Codex 审批卡错误使用命令最后片段作为问题并截断其余内容 (GitHub: #1183) |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **安全风险** | 高 | 审批卡只显示命令最后片段，用户可能在未看清完整命令的情况下批准执行 |
| **消息丢失** | 高 | `/status`、`/hooks` 等面板打开时发送的消息会进入面板并丢失 |
| **消息丢失** | 高 | Codex 工作期间发送的消息因客户端过早删除而消失，导致用户重复发送或认为消息未发出 |
| **输入阻塞** | 中 | 消息可能停留在 Codex 输入框而未被提交，用户需要手动处理 |
| **信息缺失** | 中 | `/` 命令列表过时，用户无法发现或选择新命令 |
| **视觉混乱** | 中 | 命令面板内容未在桌面聊天中展示，用户无法确认命令输出 |
| **跨端体验不一致** | 低 | Android、iOS、Electron、desktop 对同一 Codex 行为的处理不一致 |

## 经验教训

### 1. 不同 agent 的 TUI 面板布局不能依赖同一种启发式解析

Claude Code 的审批问题通常位于选项上方，而 Codex 的问题位于面板顶部。旧 parser 将“选项上方一行”当作问题，正是本次审批卡事故的直接原因。终端 UI 解析必须按 agent 分别建模，并用真实截图或 golden screen 测试校验。

**行动项**: 为每个 agent 的审批卡、命令面板、composer、pickers 建立独立解析器，并维护真实终端截图 fixture 作为 table-driven 测试输入。

---

### 2. 消息发送状态机必须覆盖 agent 的工作状态、面板覆盖状态和 composer 可见性

仅依赖 `waitingForTranscript` 或固定超时来管理“已发送”占位消息是脆弱的。Codex 在运行期间可能长时间不接收新消息，但不代表消息失败。发送路径必须在 `working`、`busy`、面板覆盖等状态下做出正确判断，并在 composer 不可见时先关闭面板或明确拒绝。

**行动项**: 在 Android、desktop、Electron 的发送状态机中统一考虑 `working`、`pickerOpen`、`codexBox`、面板覆盖状态；增加 E2E 测试覆盖“agent 工作中发送消息”和“面板打开时发送消息”。

---

### 3. 上游 agent TUI 的升级会破坏硬编码解析和静态命令列表

Codex 0.180 将 composer 放在两条 `─` 边框之间，footer 位于第二条边框下方。旧 `codexComposer` 直接找 `›` 行并读取其后文本，把 footer 误认为 composer 内容。同时 `/` 命令列表是静态维护的，未与上游版本同步。依赖“屏幕形状”的代码必须有版本感知和回归测试。

**行动项**: 为 Codex/Claude Code 的高频屏幕建立版本化 golden files；在升级依赖或检测到 agent 版本变化时自动运行屏幕解析测试，避免静默回归。

## 预防措施

### 短期

- [ ] 为 Android、iOS、desktop 增加 Codex 审批卡完整命令回归测试
- [ ] 为 `/status`、`/hooks`、`/warnings`、`/config` 等 Codex 面板增加消息发送压制与恢复测试
- [ ] 在 Electron 端验证 `codexBox` 对 Codex 0.180 边框布局的解析，并回填 `pane-health.ts` 调用
- [ ] 将所有 `/` 命令列表与当前 Codex/Claude Code 版本对齐，补充本地化字符串

### 长期

- [ ] 将 terminal screen parser 抽成跨 server、desktop、Electron、iOS、Android 共用的单一模块，避免各端分别实现导致漂移
- [ ] 建立 agent screen golden file 契约测试体系，并在 agent 版本升级时自动跑批
- [ ] 为异步终端 UI 引入状态快照与恢复机制，使 agent 工作期间的消息发送、面板关闭、composer 检测可组合

## 相关文档

- `android-native/app/src/main/java/me/yetone/alma/agents/CodexApproval.kt` - 新建 Codex 审批卡专用解析器
- `android-native/app/src/main/java/me/yetone/alma/agents/AgentScreen.kt` - 修复 `PendingPrompt` 解析与 `untitled` 语义
- `android-native/app/src/main/java/me/yetone/alma/agents/AgentPaneView.kt` - 审批卡标题显示逻辑
- `desktop-native/internal/herdr/prompt_codexapproval.go` - 桌面端 Codex 审批卡解析
- `ios-native/Alma/Agents/CodexApproval.swift` - iOS 端 Codex 审批卡解析
- `server-go/internal/herdr/callroute.go` / `corecall2.go` / `codex_panel.go` - 服务端关闭 Codex 面板及发送拒绝逻辑
- `desktop-native/internal/app/hdc_agypanel.go` / `hdc_bars.go` - 桌面端命令面板展示
- `android-native/app/src/main/java/me/yetone/alma/agents/AgentCommand.kt` - `/` 命令列表更新
- `android-native/app/src/main/java/me/yetone/alma/agents/AgentsModel.kt` - Android 端 `sent` 状态在 working 期间保持
- `desktop-native/internal/herdr/chat_sending.go` - 桌面端 `sent` 状态在 working 期间保持
- `electron/herdr/core-source.ts` - Electron 端 working 状态下补发 Enter
- `electron/herdr/core-status.ts` - `codexBox` 替代 `codexComposer`
- `electron/herdr/pane-health.ts` - 使用 `codexBox` 定位 composer 起始行
- `electron/herdr/submit.ts` - busy 状态下重新提交逻辑
- `desktop-native/internal/app/e2e_hdc_codexpanel_test.go` - Codex 面板 E2E 测试
- `desktop-native/internal/app/e2e_hdc_codexapproval_test.go` - Codex 审批卡 E2E 测试