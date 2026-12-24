# Postmortem: 上下文压缩处理修复

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-470 |
| **严重级别** | P2 - 中等（用户可见的交互卡死与状态提示错误，无数据丢失/安全风险） |
| **影响范围** | 所有在上下文压缩期间停止回复的 Go 服务端用户（桌面端、移动端、`alma-server`）；所有在压缩期间打开会话的 Android/iOS 移动端用户 |
| **发生时间** | 2026-12-25 02:06 ~ 02:41（+0800） |
| **持续时间** | 约 35 分钟 |
| **修复 Commits** | 2 个 |

## 事故描述

本次事故包含服务端与移动端两个相互关联但独立暴露的问题。

在服务端，当用户正在生成回复的过程中触发上下文压缩时，如果此时停止生成，压缩流程不会被正确关闭。具体表现为：

1. 客户端在 `context_compaction_started` 后持续显示 "Compacting…"，但 `context_compacted` 可能永远不会到达，聊天看起来被卡死。
2. 下一条消息因为线程压缩锁未释放而一直等待，有时长达数分钟。
3. 在 Node 唤醒与睡眠两种部署形态下表现不同：唤醒时关闭广播因 context 被取消而写入失败；睡眠时失败被计入自动压缩失败，导致线程的自动压缩被静默关闭。
4. 被停止的 agent 如果在自行压缩过程中被中断，可能永远不会上报压缩结束。

在移动端，服务端的压缩发生在回复开始之前，手机端此前只显示 "Thinking…"；而如果用户在压缩进行到一半时打开会话，由于 `context_compaction_started` 事件已经错过，界面完全没有任何压缩提示。用户无法理解对话为何没有进展。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2026-12-25 02:06 | fix(mobile): 压缩中的会话在回复即将出现的位置显示提示，中途打开也能看到 | `420f80491` |
| 2026-12-25 02:41 | fix(server): 停止回复时同时结束正在进行的上下文压缩 | `2c74ee744` |

## 根因分析

### 问题 1: Agent 自行压缩缺少 turn 结束时的收尾钩子

**文件**: `server-go/internal/acphost/acphost.go`、`server-go/internal/turns/acp.go`

**问题**：ACP Host 没有记录哪些线程存在未关闭的 agent 压缩。当 agent 自行发起压缩并上报 `context_compaction_started` 后，如果 turn 结束或 agent 被停止，它可能永远不会上报结束事件。由于缺少 turn 结束时的收尾逻辑，压缩状态会一直悬挂，客户端持续显示 "Compacting…"。

```go
// 问题代码：Host 只保存 denied/resets/sources/pins，没有任何压缩状态
type Host struct {
	deniedIDs     map[string]map[string]bool
	resets        map[string]func()
	sources       map[string]string
	pins          map[*acp.Model]*acpsession.ModelPin
}

// 问题代码：onCompaction 只负责广播，不记录「已开始未结束」的压缩
func (h *Host) onCompaction(threadID string, s acpsession.CompactionStatus) {
	if threadID == "" {
		return
	}
	if s.Kind == acpsession.CompactionStarted {
		h.broadcast("context_compaction_started", ...)
		return
	}
	h.broadcast("context_compacted", ...)
}
```

**修复**：在 Host 中维护 `compacting` 集合，记录已经上报开始但尚未上报结束的线程；新增 `EndCompaction` 方法，在 turn 结束时关闭仍处于打开状态的压缩。同时在 `ACPHost` 接口中显式声明该能力。

```go
// 修复代码：新增 compacting 状态
type Host struct {
	deniedIDs map[string]map[string]bool
	resets    map[string]func()
	sources   map[string]string
	// compacting: threads whose agent reported a compaction's start and
	// not its end yet.
	compacting map[string]bool
	pins       map[*acp.Model]*acpsession.ModelPin
}

// 修复代码：onCompaction 维护打开状态
func (h *Host) onCompaction(threadID string, s acpsession.CompactionStatus) {
	if threadID == "" {
		return
	}
	h.mu.Lock()
	if s.Kind == acpsession.CompactionStarted {
		if h.compacting == nil {
			h.compacting = map[string]bool{}
		}
		h.compacting[threadID] = true
	} else {
		delete(h.compacting, threadID)
	}
	h.mu.Unlock()
	if s.Kind == acpsession.CompactionStarted {
		h.broadcast("context_compaction_started", ...)
		return
	}
	h.broadcast("context_compacted", ...)
}

// 修复代码：turn 结束时关闭仍打开的压缩
func (h *Host) EndCompaction(threadID string) {
	h.mu.Lock()
	open := h.compacting[threadID]
	h.mu.Unlock()
	if open {
		h.onCompaction(threadID, acpsession.CompactionStatus{Kind: acpsession.CompactionFailed})
	}
}
```

接口变更：

```go
// 修复代码：ACPHost 接口显式声明 EndCompaction
type ACPHost interface {
	ClearDenial(threadID string)
	// SetTimerReset binds the thread's inactivity-timer reset (nil unbinds).
	SetTimerReset(threadID string, reset func())
	// EndCompaction closes the agent's own compaction when the turn ends
	// with it still open: a stopped agent may never report its end.
	EndCompaction(threadID string)
}
```

### 问题 2: 总结调用与 turn 生命周期脱钩，停止后仍长期占用压缩锁

**文件**: `server-go/internal/turns/compaction_apply.go`、`server-go/internal/turns/presend.go`、`server-go/internal/turns/tokenlimit_local.go`

**问题**：在 turn 执行过程中或 token-limit 重试路径中，总结调用没有与 turn 上下文关联。当用户停止生成时，turn 的 context 被取消，但 summary 调用仍继续运行到底，最长可达数分钟。在此期间，线程的压缩锁一直被占用，下一条消息必须等待锁释放。

修复前的行为在 postmortem 文档中被记录为：

> The summary call had no link to the turn. It ran to its end, up to minutes, holding the thread's compaction lock. The next message waited for that lock.

**修复**：停止现在会结束 summary 调用，不进行重试，也不会将其计入线程的压缩失败统计。清理工作使用 `pastStop(ctx)` 运行，它继承 turn 的上下文数据，但不携带取消信号，并带时间限制。如果 summary 在停止前已经完成，仍然会被保存。

### 问题 3: 「失败」与「被停止」被混为一谈，自动压缩被静默关闭

**文件**: `server-go/internal/turns/presend.go`、`server-go/internal/turns/runner.go`

**问题**：在 Node 睡眠模式下，停止导致的 summary 失败被系统误判为「该线程的压缩无法正常工作」。结果线程的自动压缩被关闭，用户对此毫不知情。后续上下文窗口接近上限时，系统不会再自动压缩，可能直接影响后续消息质量。

修复前的关键错误是关闭广播使用了 turn 自己的、已经被取消的 context：

```go
// 问题代码模式：在可取消调用之后继续使用已被取消的 ctx 发送广播
// 这导致 Node 唤醒时 write 返回 "context canceled"，压缩结束事件永远不会发出
closingBroadcast(ctx) // ctx 可能已被取消
```

**修复**：明确区分停止与失败。停止现在会结束 summary 调用、不重试、不增加 thrash count，也不会改变 `Suspended` 状态。无论代码在 `context_compaction_started` 后以何种路径退出，都会发送 `context_compacted`；使用 `defer` 覆盖 error return 路径。实测结果：

| 场景 | 修复前 | 修复后 |
| --- | --- | --- |
| 停止后关闭压缩（turn 前，Node 唤醒） | 6 秒内不关闭 | 立即关闭 |
| 停止后自动压缩状态（Node 睡眠） | 关闭 | 保持开启 |
| 停止后关闭压缩（turn 中） | 6 秒内不关闭 | 立即关闭 |
| 下一条消息得到应答 | 6 秒内无应答（turn 中） | 20–50 ms |

### 问题 4: 移动端只依赖开始事件，错过压缩状态

**文件**: `android-native/app/src/main/java/me/yetone/alma/app/AppModel.kt`、`android-native/app/src/main/java/me/yetone/alma/chat/CompactionHeal.kt`、`android-native/app/src/main/java/me/yetone/alma/chat/ThreadModel.kt`，iOS 对应文件

**问题**：移动端此前仅在线程模型已经存在时，通过收到 `context_compaction_started` 事件来驱动压缩 UI。如果用户在一个会话正在压缩时打开该会话，开始事件早已过去，应用没有全局状态记录「哪些线程正在压缩」，因此界面完全无提示。同时，服务端压缩发生在 turn 开始之前，用户只看到 "Thinking…"，与实际等待原因不符。

```kotlin
// 问题代码：打开线程模型时只创建 ThreadModel，不关心它是否正在压缩
fun threadModel(id: String): ThreadModel = threadModels.getOrPut(id) { ThreadModel(id, this) }

// 问题代码：事件处理中没有任何全局压缩状态维护
private fun handle(e: ThreadEvent) {
    when (e.type) {
        "sync_connected" -> { ... }
```

**修复**：在 AppModel 中维护全局 `compactingIds` 集合，每次事件到达时通过 `CompactionHeal.compactingAfter` 更新。打开线程模型时，如果该线程在 `compactingIds` 中，则调用 `joinCompaction()` 直接进入压缩状态。

```kotlin
// 修复代码：AppModel 维护全局压缩中的会话集合
private var compactingIds: Set<String> = emptySet()

fun threadModel(id: String): ThreadModel = threadModels.getOrPut(id) {
    ThreadModel(id, this).also { if (id in compactingIds) it.joinCompaction() }
}

private fun handle(e: ThreadEvent) {
    compactingIds = CompactionHeal.compactingAfter(compactingIds, e.type, e.data)
    when (e.type) {
        "sync_connected" -> { ... }
```

```kotlin
// 修复代码：从事件中推导当前压缩中的线程
fun compactingAfter(ids: Set<String>, type: String, data: JsonValue): Set<String> = when (type) {
    "generating_snapshot" -> data["compacting"]?.array?.mapNotNull { it.string }?.toSet() ?: ids
    "context_compaction_started" -> data["threadId"]?.string?.let { ids + it } ?: ids
    "context_compacted" -> data["threadId"]?.string?.let { ids - it } ?: ids
    else -> ids
}
```

```kotlin
// 修复代码：页面打开时加入已开始的压缩
/** This page opened on a chat already compacting: the start event went by before it. */
fun joinCompaction() {
    if (compaction == null) updateCompaction(Compaction.Running)
}
```

### 问题 5: 移动端对话流未区分压缩与思考，且存在冗余提示

**文件**: `android-native/app/src/main/java/me/yetone/alma/chat/ChatView.kt`、`android-native/app/src/main/java/me/yetone/alma/chat/ComposerView.kt`、`android-native/app/src/main/java/me/yetone/alma/chat/MessageRow.kt`

**问题**：在普通聊天中，压缩期间对话流里没有专门的压缩提示，而 `ThinkingIndicator` 只会显示 "Thinking…"，与真实原因不一致。`MessageRow` 在压缩时仍可能显示 streaming 微光；`ComposerView` 在普通聊天中仍显示压缩横幅，造成重复提示。

```kotlin
// 问题代码：只有 isGenerating 才显示 ThinkingIndicator
val hasThinking = !personalChat && !imChat && model.isGenerating && (...)
...
ThinkingIndicator(retry = model.retryStatus, modifier = ...)
```

```kotlin
// 问题代码：ThinkingIndicator 只有 retry 与非 retry 两种形态
fun ThinkingIndicator(modifier: Modifier = Modifier, retry: RetryStatus? = null) {
    if (retry != null) {
        ...
    } else {
        ...
        T("Thinking…", ...)
    }
}
```

**修复**：在对话流中显式识别 `ThreadModel.Compaction.Running`，传入 `ThinkingIndicator` 并显示 "Compacting the conversation…"；在普通聊天中隐藏输入框上方的压缩横幅，因为对话流本身已经说明；压缩期间不显示助理行 streaming 微光。

```kotlin
// 修复代码：压缩状态显示在回复即将出现的位置
val compacting = model.compaction == ThreadModel.Compaction.Running
val hasThinking = !personalChat && !imChat && (compacting || model.isGenerating && (...))
...
if (hasThinking) {
    ThinkingIndicator(retry = model.retryStatus, compacting = compacting, modifier = ...)
}
```

```kotlin
// 修复代码：ThinkingIndicator 支持压缩状态
fun ThinkingIndicator(modifier: Modifier = Modifier, retry: RetryStatus? = null, compacting: Boolean = false) {
    if (retry != null && !compacting) {
        ...
    } else {
        val label = if (compacting) "Compacting the conversation…" else "Thinking…"
        val spoken = if (compacting) L10n.tr(label) else "Thinking"
        Row(...) {
            ThinkingOrb(16.dp)
            T(label, ...)
        }
    }
}
```

```kotlin
// 修复代码：普通聊天中隐藏输入框上方的压缩横幅
val inChat = !LocalPersonalChat.current && app.bots.room(model.threadId) == null && app.bots.dmBot(model.threadId) == null
val compaction = model.compaction.takeUnless { inChat && it == ThreadModel.Compaction.Running }
```

```kotlin
// 修复代码：压缩时不显示 streaming 微光
AnimatedVisibility(
    streaming && groups.isEmpty() && !LocalPersonalChat.current && thread?.retryStatus == null &&
        thread?.compaction != ThreadModel.Compaction.Running,
    ...
)
```

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `2c74ee744` | fix(server): stopping a reply while its context is being compacted ends the compaction too |
| `420f80491` | fix(mobile): a chat being compacted says so where the reply will be, also when it is opened midway |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **聊天卡死** | 严重 | 压缩中停止回复后，客户端持续显示 "Compacting…"，下一条消息因压缩锁未释放而长时间无应答 |
| **自动压缩被静默关闭** | 高 | Node 睡眠模式下，停止被计入失败，线程不再自动压缩，后续上下文可能超限而用户无感知 |
| **移动端无压缩提示** | 中 | 压缩期间打开会话或压缩先于回复时，用户只看到 "Thinking…" 或完全无提示 |
| **冗余 UI 提示** | 低 | 普通聊天中压缩状态同时在对话流和输入框上方展示，造成重复 |
| **视觉状态不一致** | 低 | 压缩期间助理行仍可能显示 streaming 微光，与真实等待原因不符 |

## 经验教训

### 1. 事件对是一个承诺，结束事件应作为 `defer` 紧随开始事件

`context_compaction_started` 与 `context_compacted` 是成对事件。任何在开始事件之后的退出路径，都必须确保结束事件被发送。应将关闭逻辑写成紧接开始事件的 `defer`，而不是放在 happy path 末尾。

**行动项**: 审查所有成对事件（开始/结束、打开/关闭），确认结束事件通过 `defer` 覆盖所有 error return 路径。

### 2. 取消后的清理必须使用不受取消影响的上下文

在可取消调用之后继续使用原 `ctx` 进行广播或写入，可能在 context 已取消时静默失败。清理工作需要在 `pastStop(ctx)` 或等价机制上运行，保留必要的数据，但不携带取消信号。

**行动项**: 搜索所有在可取消调用之后的 broadcast/write，确保它们不在已取消的 context 上执行。

### 3. 「失败」与「被停止」是不同结果

自动压缩、熔断、退避、suspend 等会从失败中学习的机制，必须区分「真正失败」和「被用户停止」。否则一次正常的停止可能被误判为压缩不可用，导致自动压缩被静默关闭。

**行动项**: 在错误处理和统计路径中统一使用 result 类型或错误分类，明确区分 `Stopped`、`Cancelled`、`Failed`。

### 4. 客户端不能仅依赖实时事件，必须保存可被迟到观察者读取的状态

移动端不能在收到 `context_compaction_started` 时才建立状态，因为页面可能在事件之后打开。应采用「全局存储、本地过滤」模式：应用层维护全局数据集合，页面或线程模型创建时从全局状态恢复。

**行动项**: 为所有需要跨页面存活的异步 UI 状态建立全局快照和迟到加入机制。

### 5. 测试需要覆盖 Node 唤醒与睡眠两种形态

同一个 bug 在 Node 唤醒和睡眠模式下表现完全不同的症状：唤醒时表现为事件不发送，睡眠时表现为自动压缩被关闭。只跑其中一种环境会错过一半问题。

**行动项**: 在 CI 中同时运行 Node awake 与 Node asleep 模式的集成测试。

## 预防措施

### 短期

- [ ] 审查所有 `context_compaction_started` 后可能退出的路径，确认 `context_compacted` 一定发送
- [ ] 添加服务端集成测试：压缩中停止、压缩中 turn 结束、agent 自行压缩后停止
- [ ] 添加移动端测试：会话在压缩中途打开时能显示 "Compacting the conversation…"
- [ ] 审查所有可取消调用之后的广播和写入逻辑
- [ ] 在测试中覆盖 Node awake/asleep 两种运行模式

### 长期

- [ ] 将压缩结束逻辑统一封装为 `defer`，所有清理工作基于 `pastStop(ctx)` 执行
- [ ] 建立客户端事件的全局快照与迟到加入机制，避免依赖实时事件
- [ ] 从架构层面分离「失败」与「停止」信号，供自动压缩、熔断等学习型机制使用
- [ ] 添加跨端 E2E 测试覆盖压缩期间停止、压缩期间打开会话等场景

## 相关文档

| 文件 | 描述 |
|------|------|
| `postmortem/469-a-stop-left-the-compaction-open.md` | 服务端停止压缩问题的内部 postmortem 记录 |
| `server-go/contract/ct_stop_compaction_go_test.go` | 服务端压缩中停止的契约测试 |
| `server-go/internal/acphost/acphost.go` | ACP Host：记录未关闭的 agent 压缩，新增 `EndCompaction` |
| `server-go/internal/acphost/compaction_end_test.go` | `EndCompaction` 单元测试 |
| `server-go/internal/turns/acp.go` | ACPHost 接口新增 `EndCompaction` |
| `server-go/internal/turns/acp_test.go` | fakeACP 记录并断言压缩收尾 |
| `server-go/internal/turns/compaction_apply.go` | 压缩应用逻辑，停止时结束 summary 调用 |
| `server-go/internal/turns/compaction_stop_test.go` | 压缩中停止的测试 |
| `server-go/internal/turns/compaction_ui.go` | 压缩 UI 事件相关 |
| `server-go/internal/turns/presend.go` | turn 前压缩的关闭广播与清理 |
| `server-go/internal/turns/runner.go` | turn 执行流程中的压缩收尾 |
| `server-go/internal/turns/steer_interrupt_test.go` | steer/interrupt 相关测试 |
| `server-go/internal/turns/tokenlimit_local.go` | token-limit 重试路径中的压缩处理 |
| `android-native/.../AppModel.kt` | Android 全局维护 `compactingIds` 并恢复打开会话状态 |
| `android-native/.../ChatView.kt` | Android 对话流显示压缩状态 |
| `android-native/.../CompactionHeal.kt` | Android 压缩事件状态推导工具 |
| `android-native/.../ComposerView.kt` | Android 普通聊天隐藏冗余压缩横幅 |
| `android-native/.../MessageRow.kt` | Android 压缩时不显示 streaming 微光 |
| `android-native/.../ThreadModel.kt` | Android `joinCompaction()` 支持中途打开 |
| `android-native/.../CompactionHealTest.kt` | Android 压缩状态推导单元测试 |
| `ios-native/Alma/App/AppModel.swift` | iOS 全局维护压缩状态并恢复打开会话状态 |
| `ios-native/Alma/Chat/ChatCollectionView.swift` | iOS 对话流压缩相关 |
| `ios-native/Alma/Chat/ChatView.swift` | iOS 对话流显示压缩状态 |
| `ios-native/Alma/Chat/CompactionHeal.swift` | iOS 压缩事件状态推导工具 |
| `ios-native/Alma/Chat/ComposerView.swift` | iOS 压缩横幅展示策略 |
| `ios-native/Alma/Chat/MessageRow.swift` | iOS 压缩时隐藏 streaming 微光 |
| `ios-native/Alma/Chat/ThreadModel.swift` | iOS `joinCompaction()` 支持中途打开 |
| `ios-native/AlmaTests/CompactionHealTests.swift` | iOS 压缩状态推导单元测试 |