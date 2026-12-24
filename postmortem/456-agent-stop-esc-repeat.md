# Postmortem: 停止操作按 Esc 重复问题

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-456 |
| **严重级别** | P2 - 中等（功能可用性 / 停止操作可靠性） |
| **影响范围** | 所有在桌面端或移动端点击 Stop / 停止按钮来中止 Agent 运行的用户 |
| **发生时间** | 2026-12-24 |
| **持续时间** | 约 5 分钟（修复提交间隔） |
| **修复 Commits** | 2 个 |

## 事故描述

用户 `tuantuantrader` 从 Discord 反馈：在 Agent 运行期间点击停止按钮后，界面虽然显示“正在停止”或按钮进入 `stopping` 状态，但 Agent 实际上仍在继续工作。

根因是系统将“停止 Agent”简化为发送一次 `Esc` 按键。但在许多终端界面中，第一次 `Esc` 可能会被打开的菜单、补全列表、Vim 的插入模式等消费，并不会真正送达 Agent。由于没有发送后确认机制，系统不会检查 Agent 的屏幕状态；界面已经进入“停止中”状态，而 Agent 从未收到停止指令。

此外，移动端存在两个加剧问题的缺陷：

1. 首次 `Esc` 发送失败时错误被静默吞掉，用户无法知道停止指令根本没有送达。
2. 移动端的“8 秒后才能再次停止”计时是从 `agents.stop()` 返回后开始的；在慢链路下，这会让用户等得比 8 秒久得多。

最终修复同时覆盖桌面端和移动端：发送 `Esc` 后读取 Agent 状态行，若状态行仍显示 Live / 仍在工作，则再次发送 `Esc`，最多额外发送两次；同时让首次发送失败显式报错，并在移动端 UI 中显示错误提示。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2026-12-24 23:19 | 修复移动端停止逻辑：停止失败给出提示、8 秒计时从点击开始、状态仍活跃时再次发送 Esc | `f6ffc69ac` |
| 2026-12-24 23:24 | 修复桌面端停止逻辑：用 `StopTurn` 替换直接 `SendKeys`，状态仍活跃时再次发送 Esc | `d1fad25e5` |

## 根因分析

### 问题 1: 单次 Esc 发送假设不成立，未校验 Agent 是否真的停止

**文件**: `desktop-native/internal/app/hdc_bars.go`、`desktop-native/internal/herdr/resend.go`、`android-native/app/src/main/java/me/yetone/alma/agents/AgentsModel.kt`、`ios-native/Alma/Agents/AgentsModel.swift`

**问题**：原始实现只是向 pane 发送一次 `esc`。终端界面中 `Esc` 具有上下文相关性，可能被菜单、补全、Vim 模式等消费。因此“发送了 Esc”并不等价于“Agent 已停止”。

```go
// 问题代码 - desktop-native/internal/app/hdc_bars.go
err := sel.Backend.SendKeys(ctx, sel.Pane.ID, "esc")
```

```kotlin
// 问题代码 - Android AgentsModel.kt
quietly { sendKeys(pane, listOf("esc")) }
if (pane.agent != "claude") return null
```

```swift
// 问题代码 - iOS AgentsModel.swift
try? await sendKeys(pane, ["esc"])
guard pane.agent == "claude" else { return nil }
```

**修复**：桌面端新增 `StopTurn` 方法。发送首次 `Esc` 后，按 `StopLooks` 指定的间隔读取屏幕；如果状态行仍为 `Live`，则再次发送 `Esc`。移动端在 `stop()` 中实现同样逻辑，默认等待 `2_000ms` 和 `2_500ms` 后再检查。

```go
// 修复代码 - desktop-native/internal/herdr/resend.go
var StopLooks = []time.Duration{2500 * time.Millisecond, 2500 * time.Millisecond}

func (b *ChatBackend) StopTurn(ctx context.Context, paneID string) error {
	if err := b.SendKeys(ctx, paneID, "esc"); err != nil {
		return err
	}
	for _, d := range StopLooks {
		if !resendSleep(ctx, d) {
			return nil
		}
		screen, err := b.Screen(ctx, paneID, false)
		if err != nil {
			return nil
		}
		if l := AgentStatusLineOf(screen); l == nil || !l.Live {
			return nil
		}
		_ = b.SendKeys(ctx, paneID, "esc")
	}
	return nil
}
```

```kotlin
// 修复代码 - Android AgentsModel.kt
suspend fun stop(
    pane: HerdrPane,
    sent: List<String>,
    look: List<Long> = listOf(2_000L, 2_500L)
): String? {
    sendKeys(pane, listOf("esc"))
    if (pane.agent == "claude") takeBack(pane, sent)?.let { return it }
    for (wait in look) {
        delay(wait)
        val now = quietly { screen(pane, ansi = false) } ?: return null
        if (AgentStatusLine.parse(now)?.live != true) return null
        quietly { sendKeys(pane, listOf("esc")) }
    }
    return null
}
```

```swift
// 修复代码 - iOS AgentsModel.swift
func stop(_ pane: HerdrPane, sent: [String], look: [Double] = [2, 2.5]) async throws -> String? {
    try await sendKeys(pane, ["esc"])
    if pane.agent == "claude", let text = await takeBack(pane, sent: sent) { return text }
    for delay in look {
        try? await Task.sleep(for: .seconds(delay))
        guard !Task.isCancelled, let now = try? await screen(pane, ansi: false),
              AgentStatusLine.parse(now)?.live == true, !Task.isCancelled else { return nil }
        try? await sendKeys(pane, ["esc"])
    }
    return nil
}
```

### 问题 2: 首次 Esc 发送失败被静默吞掉，用户无感知

**文件**: `android-native/app/src/main/java/me/yetone/alma/agents/AgentsModel.kt`、`ios-native/Alma/Agents/AgentsModel.swift`

**问题**：移动端使用 `quietly` / `try?` 包裹首次 `sendKeys`。当 RPC 请求失败、连接断开、pane 不可达时，停止指令没有送达，但函数仍继续执行，界面也不会提示错误。用户只能看到“正在停止”，Agent 却仍在运行。

```kotlin
// 问题代码 - Android AgentsModel.kt
suspend fun stop(pane: HerdrPane, sent: List<String>): String? {
    suspend fun <T> quietly(f: suspend () -> T): T? =
        try { f() } catch (e: CancellationException) { throw e } catch (_: Throwable) { null }
    quietly { sendKeys(pane, listOf("esc")) }
    ...
}
```

```swift
// 问题代码 - iOS AgentsModel.swift
func stop(_ pane: HerdrPane, sent: [String]) async -> String? {
    try? await sendKeys(pane, ["esc"])
    guard pane.agent == "claude" else { return nil }
    ...
}
```

**修复**：首次 `Esc` 发送不再被静默捕获，而是直接抛出异常。移动端 UI 捕获该异常后，将错误信息展示给用户。

```kotlin
// 修复代码 - Android AgentsModel.kt
suspend fun stop(...): String? {
    sendKeys(pane, listOf("esc"))
    ...
}
```

```swift
// 修复代码 - iOS AgentsModel.swift
func stop(...) async throws -> String? {
    try await sendKeys(pane, ["esc"])
    ...
}
```

Android UI 显示错误：

```kotlin
// 修复代码 - Android AgentPaneView.kt
catch (e: Throwable) {
    stopping = false
    restoredPrompt = RestoredPrompt(
        "",
        replace = true,
        error = L10n.tr("Couldn't stop the agent") + ": " + HerdrResend.errorText(e)
    )
}
```

iOS UI 显示错误：

```swift
// 修复代码 - iOS AgentPaneView.swift
.alert("Couldn't stop the agent", isPresented: Binding(
    get: { stopFailure != nil },
    set: { if !$0 { stopFailure = nil } }
)) {} message: {
    Text(stopFailure ?? "")
}
```

### 问题 3: 移动端“8 秒后允许再停止”的计时与慢链路执行时间耦合

**文件**: `android-native/app/src/main/java/me/yetone/alma/agents/AgentPaneView.kt`、`ios-native/Alma/Agents/AgentPaneView.swift`

**问题**：原实现把 8 秒等待放在 `agents.stop()` 返回之后。`agents.stop()` 在慢链路下需要多次读取屏幕、睡眠等待，可能实际耗时远超用户预期。这样 `stopping` 状态会比预期更久，用户无法及时再次点击停止。

```kotlin
// 问题代码 - Android AgentPaneView.kt
pageScope.launch {
    agents.stop(pane, sent)?.let { restoredPrompt = RestoredPrompt(it) }
    // An agent that ignored it can be stopped again.
    delay(8_000)
    stopping = false
}
```

```swift
// 问题代码 - iOS AgentPaneView.swift
Task {
    if let text = await agents.stop(pane, sent: sent) {
        restoredPrompt = RestoredPrompt(text: text)
    }
    // An agent that ignored it can be stopped again.
    try? await Task.sleep(for: .seconds(8))
    if stopping { withAnimation(Motion.snappy) { stopping = false } }
}
```

**修复**：8 秒计时从现在“用户点击时”开始，并作为独立协程/任务运行，与 `agents.stop()` 解耦。

```kotlin
// 修复代码 - Android AgentPaneView.kt
stopRun.value = pageScope.launch {
    // Counted from the tap, not from the last answer of a slow link:
    // an agent that ignored it can be stopped again.
    launch { delay(8_000); stopping = false }
    try {
        agents.stop(pane, sent)?.let { restoredPrompt = RestoredPrompt(it) }
    } catch (e: CancellationException) {
        throw e
    } catch (e: Throwable) {
        stopping = false
        restoredPrompt = RestoredPrompt("", replace = true, error = ...)
    }
}
```

```swift
// 修复代码 - iOS AgentPaneView.swift
let tap = Date()
stopTap = tap
// Counted from the tap, not from the last answer of a slow link.
Task {
    try? await Task.sleep(for: .seconds(8))
    if stopTap == tap, stopping {
        withAnimation(Motion.snappy) { stopping = false }
    }
}
let sent = ...
stopRun?.cancel()
stopRun = Task {
    do {
        if let text = try await agents.stop(pane, sent: sent) {
            restoredPrompt = RestoredPrompt(text: text)
        }
    } catch {
        guard stopTap == tap, !Task.isCancelled else { return }
        Haptics.notify(.error)
        withAnimation(Motion.snappy) { stopping = false }
        stopFailure = error.localizedDescription
    }
}
```

### 问题 4: 缺少停止任务取消和防竞态机制

**文件**: `android-native/app/src/main/java/me/yetone/alma/agents/AgentPaneView.kt`、`ios-native/Alma/Agents/AgentPaneView.swift`

**问题**：用户在快速连续点击 Stop 时，每次点击都会启动一个新的停止任务，旧任务既不会被取消，也可能在稍后写入过期状态。例如旧任务完成后把 `stopping` 置回 `false`，与新任务的状态发生竞争。

```kotlin
// 问题代码 - Android AgentPaneView.kt
// 无 Job 引用，旧协程无法被取消
pageScope.launch {
    agents.stop(pane, sent)?.let { restoredPrompt = RestoredPrompt(it) }
    delay(8_000)
    stopping = false
}
```

```swift
// 问题代码 - iOS AgentPaneView.swift
// 无 Task 引用，旧任务无法被取消
Task {
    if let text = await agents.stop(pane, sent: sent) { ... }
    try? await Task.sleep(for: .seconds(8))
    if stopping { ... }
}
```

**修复**：保存当前停止任务句柄；新点击先取消旧任务。iOS 额外使用 `stopTap` 作为点击时间戳，当旧任务返回时校验该时间戳，避免过期结果影响当前 UI 状态。

```kotlin
// 修复代码 - Android AgentPaneView.kt
val stopRun = remember { mutableStateOf<Job?>(null) }

fun stop() {
    ...
    stopRun.value?.cancel()
    stopRun.value = pageScope.launch { ... }
}
```

```swift
// 修复代码 - iOS AgentPaneView.swift
@State private var stopTap: Date?
@State private var stopRun: Task<Void, Never>?

func stop() {
    ...
    let tap = Date()
    stopTap = tap
    ...
    stopRun?.cancel()
    stopRun = Task { ... }
}
```

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `d1fad25e5` | fix(desktop): Stop presses Esc again while the agent still works (Discord: tuantuantrader) |
| `f6ffc69ac` | fix(agents): Stop on a phone says so when it didn't arrive, can be tapped again after 8 s on a slow link, and presses Esc again while the agent still works (Discord: tuantuantrader) |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **停止功能失效** | 高 | 单次 Esc 被菜单、补全、Vim 插入模式等消费后，Agent 继续工作，用户误以为已停止 |
| **停止状态虚假** | 高 | UI 显示“正在停止”或进入 `stopping` 状态，但实际停止指令未生效 |
| **错误无提示** | 中 | 移动端停止请求失败时，用户无法知道停止未送达 |
| **重复停止延迟过长** | 中 | 慢链路下，移动端 8 秒重新可点的计时被错误地顺延 |
| **并发点击状态竞争** | 低 | 快速重复点击停止可能触发多个并发任务，旧任务可能覆盖新状态 |
| **用户信任下降** | 中 | 停止按钮不可靠会让用户对 Agent 执行状态产生误判 |

## 经验教训

### 1. 关键控制指令必须验证执行效果

将“停止 Agent”等价于“发送一次 Esc”是一个不安全假设。终端 UI 中，按键可能被其他控件消费，发送成功不代表指令生效。

**行动项**: 对停止、重发、权限授予等关键控制操作增加发送后状态校验；必要时读取状态行或屏幕快照确认目标状态已达成。

### 2. 用户关键路径的错误不能被静默吞掉

移动端原先使用 `quietly` / `try?` 包裹停止请求，是为了容忍屏幕读取等非关键失败，但这同时也吞掉了真正的发送失败。关键指令的首次发送失败必须显式上抛并反馈给用户。

**行动项**: 审查所有 `quietly`、`try?`、`catch (_: Throwable) { nil }` 等静默捕获逻辑，明确区分“可忽略错误”与“必须暴露错误”。

### 3. UI 计时与异步任务必须以用户输入时间为基准，并具备取消与防竞态机制

移动端原 8 秒重置计时绑定在 `agents.stop()` 返回之后，且没有取消旧任务的机制。慢链路会放大延迟，重复点击会产生竞态。正确做法是：

- 计时从用户点击时间开始；
- 保存并取消上一个任务；
- 使用时间戳令牌防止旧任务结果覆盖新状态。

**行动项**: 建立移动端异步 UI 操作规范：任何可重复触发的异步操作都要具备 `Job` / `Task` 句柄、取消机制和过期结果校验。

### 4. 跨端相似逻辑应优先抽象，避免实现漂移

桌面端和移动端都实现了“检查状态行并重复发送 Esc”的逻辑，但分别位于 Go、Kotlin、Swift 三处。若后续策略调整，容易出现实现不一致。

**行动项**: 评估将停止策略配置（等待时间、最大尝试次数、状态行判断条件）统一为协议或共享规范，减少跨端漂移。

## 预防措施

### 短期

- [ ] 为桌面端 `StopTurn`、Android/iOS `stop()` 增加集成测试，覆盖“首次停止”“二次停止”“始终未停止”“首次发送失败”等场景。
- [ ] 在发送停止指令后增加结构化日志，记录首次 Esc 是否成功、状态行 Live 状态、额外 Esc 发送次数。
- [ ] 审查现有所有“发送按键后不检查结果”的调用点，标记其中会影响用户关键路径的位置。

### 长期

- [ ] 将“停止 Agent”抽象为后端明确能力，例如 `StopTurn` RPC，而不是由各端自行组合 `send_keys` + `screen`。
- [ ] 建立移动端错误提示与重试交互规范，统一“失败可见、状态准确、可重复操作”的行为。
- [ ] 引入跨平台测试用例共享机制，确保桌面端、Android、iOS 对停止行为的预期一致。
- [ ] 对慢链路和弱网环境建立模拟测试，验证 8 秒重置、错误提示及重复点击不会出现竞态。

## 相关文档

- `desktop-native/internal/app/hdc_bars.go` - 桌面端停止按钮与后端调用入口
- `desktop-native/internal/herdr/resend.go` - 桌面端 `StopTurn` 实现与停止状态检查
- `desktop-native/internal/herdr/resend_test.go` - 桌面端 `StopTurn` 测试
- `android-native/app/src/main/java/me/yetone/alma/agents/AgentsModel.kt` - Android 停止模型与状态行检查
- `android-native/app/src/main/java/me/yetone/alma/agents/AgentPaneView.kt` - Android 停止 UI、错误提示与任务管理
- `android-native/app/src/test/java/me/yetone/alma/agents/AgentStopTest.kt` - Android 停止逻辑单元测试
- `ios-native/Alma/Agents/AgentsModel.swift` - iOS 停止模型与状态行检查
- `ios-native/Alma/Agents/AgentPaneView.swift` - iOS 停止 UI、错误提示与任务管理
- `ios-native/AlmaTests/AgentStopTests.swift` - iOS 停止逻辑单元测试
- `android-native/app/src/main/assets/l10n/zh-Hans.android.strings` - Android 中文本地化：“没能停止 Agent”
- `ios-native/Alma/Resources/zh-Hans.lproj/Localizable.strings` - iOS 中文本地化：“没能停止 Agent”