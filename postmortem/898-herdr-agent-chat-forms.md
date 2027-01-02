# Postmortem: Herdr 智能体聊天问答表单修复

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-898 |
| **严重级别** | P1 - 高 (核心交互功能不可用) |
| **影响范围** | 使用 Herdr 聊天视图回答 omp Ask 表单或 Codex Hooks 审查的用户；涉及 Android / iOS / Desktop / Server |
| **发生时间** | 2027-01-02 13:47 ~ 2027-01-02 15:08 CST |
| **持续时间** | 约 1 小时 21 分钟 |
| **修复 Commits** | 2 个 |

## 事故描述

Herdr 的聊天视图应当把智能体在终端中等待用户操作的界面转换为可点击的问答卡片。本次事故暴露了两个明显的功能缺口：

1. **omp Ask 表单无法在聊天中回答**：omp 的 `ask` 工具会在终端中绘制一个表单，包含单选、复选、文本输入、多题分步、折叠状态等。该表单与 Herdr 已支持的审批面板、Dim prompt 等布局不同，聊天视图完全没有识别出它是一个可回答的表单。用户看到的现象是 agent 一直显示“等待中”，但没有任何可以操作的问题卡片，只能被迫返回终端操作。

2. **Codex Hooks 审查无法在聊天中信任**：Codex 在 hook 未经用户信任前不会执行，它通过 `/hooks` 面板展示事件表格和具体命令。该面板是表格布局，不是标准的选择列表，因此聊天视图没有生成 “Trust this hook / Trust all / Don't trust” 等操作卡片。用户无法在聊天中完成 hook 审查，Codex 执行流程被阻塞。

问题覆盖桌面端、iPhone 和 Android，分别对应 GitHub issue #1635 和 #1353。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2027-01-02 13:47 | 修复 Codex Hooks 审查无法在聊天中回答的问题 | `1801782d9` |
| 2027-01-02 15:08 | 修复 omp Ask 表单无法在聊天中回答的问题 | `a83fbf413` |

## 根因分析

### 核心问题概述

聊天视图依赖 `PendingPrompt` 屏幕解析器将终端 UI 转换为问答卡片。该解析器对已适配的 agent 面板采用顺序调用：

```
ompApproval → DimPrompt → ompSwitchSheet → CodexHooks → OmpAsk → fallback
```

问题在于，omp Ask 和 Codex Hooks 均是自定义 TUI 布局，此前没有对应的解析器。更根本的是，`inputBoxShows`、`screenDialog` 和 `screenAsks` 等屏幕可回答性判定函数只了解旧的交互形态，既会漏报真正需要回答的表单，也会误把 Codex 的纯展示面板当成可操作的卡片。

---

### 问题 1：omp Ask 表单未被屏幕解析器识别

**文件**: `android-native/app/src/main/java/me/yetone/alma/agents/AgentScreen.kt`

**问题**：omp 的 `ask` 工具在终端中绘制一个盒子状表单，问题没有编号，且表单下方仍保留 composer。旧解析逻辑不认识这种布局，因此 `inputBoxShows` 不会在 omp 表单出现时返回 `false`，`screenDialog` 也不会把该屏幕视为对话框，最终聊天视图不会生成问答卡片。

```kotlin
// 问题代码
if (agyApprovalRow(lines) >= 0 || ompApprovalRow(lines) >= 0 || DimPrompt.read(lines) != null) return false

// 修复代码
if (agyApprovalRow(lines) >= 0 || ompApprovalRow(lines) >= 0 || OmpAsk.shows(lines) || DimPrompt.read(lines) != null) return false
```

同样，`screenDialog` 也漏掉了 omp Ask：

```kotlin
// 问题代码
if (agyApprovalRow(lines) >= 0 || ompApprovalRow(lines) >= 0 || ompSwitchSheet(lines) != null || DimPrompt.read(lines) != null) return true

// 修复代码
if (agyApprovalRow(lines) >= 0 || ompApprovalRow(lines) >= 0 || OmpAsk.shows(lines) || ompSwitchSheet(lines) != null || DimPrompt.read(lines) != null) return true
```

修复通过新增 `OmpAsk.kt`，专门解析 omp 表单的折叠状态、单选/多选、文本框、提交按钮和取消按键序列。

---

### 问题 2：`PendingPrompt` 数据模型缺少“允许空表单提交”与“多次取消键”

**文件**: `android-native/app/src/main/java/me/yetone/alma/agents/AgentScreen.kt`

**问题**：omp 表单允许用户在没有勾选任何选项的情况下提交，也允许 `Esc` 只把焦点交还给 composer，第二次 `Esc` 才真正取消。旧 `PendingPrompt` 模型只有 `submitKeys`，没有空提交标记，也没有取消键序列，无法描述这类交互。

```kotlin
// 问题代码
data class PendingPrompt(
    val tab: Int? = null,
    /** What submits it, where no cursor goes to its row (Dim). */
    val submitKeys: List<List<String>>? = null,
)
```

```kotlin
// 修复代码
data class PendingPrompt(
    val tab: Int? = null,
    /** What submits it, where no cursor goes to its row (Dim). */
    val submitKeys: List<List<String>>? = null,
    /** It goes in with nothing ticked too: omp's form takes a question left
     *  without an answer. */
    val submitEmpty: Boolean = false,
    /** What dismisses it where one Esc doesn't (omp's form). */
    val cancelKeys: List<List<String>>? = null,
)
```

---

### 问题 3：提交按钮的可用性判断不适用于空表单

**文件**: `android-native/app/src/main/java/me/yetone/alma/agents/AgentPaneView.kt`

**问题**：旧逻辑只有在至少一个选项被勾选时才允许点击 Submit。对于 omp 的“允许未回答直接提交”场景，Submit 按钮永远不会变为可用。

```kotlin
// 问题代码
val ready = p.options.any { o ->
    val sc = o.checked ?: return@any false
    pendingChecks[o.number] ?: sc
}
```

```kotlin
// 修复代码
val ready = p.submitEmpty || p.options.any { o ->
    val sc = o.checked ?: return@any false
    pendingChecks[o.number] ?: sc
}
```

---

### 问题 4：取消操作硬编码为单次 Esc

**文件**: `android-native/app/src/main/java/me/yetone/alma/agents/AgentPaneView.kt`

**问题**：旧代码固定发送 `esc`。omp 表单折叠后，第一次 `Esc` 只会交还 composer，不能直接取消表单。需要根据解析结果发送不同的按键序列。

```kotlin
// 问题代码
confirm(seen) { reason = it } ?: return@launch onNotSent(reason)
...
agents.sendKeys(pane, listOf("esc"))
```

```kotlin
// 修复代码
val now = confirm(seen) { reason = it } ?: return@launch onNotSent(reason)
...
send(now.cancelKeys ?: listOf(listOf("esc")))
```

---

### 问题 5：Codex Hooks 审查表格未被解析

**文件**: `android-native/app/src/main/java/me/yetone/alma/agents/AgentScreen.kt`  
新增文件: `android-native/app/src/main/java/me/yetone/alma/agents/CodexHooks.kt`

**问题**：Codex 的 `/hooks` 面板是一个表格：事件名、Active/Installed 数量、`[!]` 标记等。旧解析器没有尝试解析这种表格，因此聊天视图没有 Trust 操作。

```kotlin
// 修复前解析入口
ompApproval(whole)?.let { return it }
DimPrompt.read(whole)?.let { return it }
ompSwitchSheet(whole)?.let { return it }
```

```kotlin
// 修复后解析入口
ompSwitchSheet(whole)?.let { return it }
CodexHooks.read(whole)?.let { return it }
```

新增的 `CodexHooks.kt` 通过尾部 footer、计数行、事件行和 hook 行等特征识别面板：

```kotlin
private val footer = Regex("""(?:(?:t trust all · enter review|t trust|space/enter toggle) · )?esc (?:close|back)""")
private val counted = Regex("""^(?:⚠ )?(\d+) hooks? needs? review before\b""")
private val titled = Regex("""[A-Za-z]+ hooks""")
private val event = Regex("""^([› ]) ([A-Za-z]+) +(?:\d+ +\d+ +(\d+)(?: .*)?|(\d+)/(\d+)( !)?)$""")
private val hook = Regex("""^([› ]) \[(.)] +\d+ +(\S.*)$""")
```

---

### 问题 6：通用可回答性判断会把 Codex 的纯展示面板误判为可回答

**文件**: `android-native/app/src/main/java/me/yetone/alma/agents/AgentScreen.kt`  
**文件**: `android-native/app/src/main/java/me/yetone/alma/agents/AgentPaneView.kt`

**问题**：旧 `screenAsks` 只用 `screenDialog && parse != null` 判断屏幕是否可回答。这对于 Codex 并不充分，因为 Codex 的很多面板只是展示信息，通用的 `parse` 可能返回一个看似可回答的对象，导致聊天视图弹出没有实际作用的操作卡片。

```kotlin
// 问题代码
fun screenAsks(plain: String): Boolean = screenDialog(plain) && parse(plain) != null
```

```kotlin
// 修复代码
fun screenAsks(plain: String, codex: Boolean = false): Boolean {
    val p = if (screenDialog(plain)) parse(plain) else null
    return p != null && (!codex || CodexPanel.asks(plain, p))
}
```

调用方也需要传入当前 agent 类型：

```kotlin
// 问题代码
if (screen != null) screenAsks = PendingPrompt.screenAsks(screen)

// 修复代码
if (screen != null) screenAsks = PendingPrompt.screenAsks(screen, codex = pane.agent == "codex")
```

这确保 Codex 只有在 `CodexPanel.asks` 确认屏幕确实是需要回答的面板时才生成卡片。

---

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `1801782d9` | fix(herdr): Codex's hooks review could not be answered in the chat (GitHub: #1353) |
| `a83fbf413` | fix(herdr): omp's question form could not be answered in the chat (GitHub: #1635) |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **核心功能不可用** | 高 | omp Ask 表单在聊天中完全不显示，用户无法远程回答问题 |
| **流程阻塞** | 高 | Codex Hooks 审查无法在聊天中完成，未信任 hook 导致 Codex 不执行相关动作 |
| **用户困惑** | 中 | agent 显示等待，但聊天视图没有可操作入口，用户不清楚被阻塞在哪里 |
| **移动端体验断裂** | 高 | 移动端用户无法回到终端操作，只能等回桌面端处理 |
| **误判风险** | 中 | Codex 纯展示面板可能被旧 `screenAsks` 当作可回答，产生无效卡片 |

## 经验教训

### 1. 多 agent 终端 UI 解析必须采用统一注册机制

omp、Codex、Dim、Claude Code 等不同的 agent 各自拥有独特的交互式 TUI。靠手写 `if/else` 顺序追加解析器，必然会出现遗漏。  
**行动项**: 将 `PendingPrompt` 的解析入口重构为 agent 类型驱动的 parser registry，新增 agent 时强制注册其可回答屏幕解析器。

### 2. 抽象模型需要随交互形态演进

`PendingPrompt` 最初只考虑“有选项且可选中后提交”的表单。omp 的空表单提交和多次取消键打破了这个假设。  
**行动项**: 对 `PendingPrompt` 数据模型做一次系统 review，提炼出提交、取消、空答案、折叠态、键盘流转等通用能力，避免每次发现新表单都加字段。

### 3. “可解析”不等于“可回答”

Codex 的屏幕可以被通用 `parse` 解析出一组内容，但不一定存在用户需要执行的信任操作。旧 `screenAsks` 只判断 `parse != null`，造成误报。  
**行动项**: 为每个 agent 增加独立的 `asks` 判定逻辑，确保只有真正需要用户操作的屏幕才生成聊天卡片。

### 4. 终端 UI 回归测试需要真实屏幕快照

本次修复引入了大量 `testdata/*.txt` 屏幕样本，说明真实终端布局无法仅靠单元逻辑覆盖。  
**行动项**: 建立跨 Android / iOS / Desktop 的 screen fixture 测试集，并在 CI 中对所有交互式面板做 golden 对比。

## 预防措施

### 短期

- [ ] 将 `OmpAskTest.kt`、`CodexHooksTest.kt`、`prompt_ompask_test.go`、`prompt_codexhooks_test.go` 等新增测试纳入 CI
- [ ] 对 Android / iOS / Desktop 三端补充 omp Ask 与 Codex Hooks 的 e2e 测试
- [ ] 审查所有 `PendingPrompt` 解析入口顺序，确认不再存在“屏幕可回答但未注册”的 agent 面板
- [ ] 在 `screenAsks` 中为所有已知 agent 添加类似 Codex 的专属 `asks` 过滤，减少误报

### 长期

- [ ] 设计统一的终端交互描述 schema，供各 agent 面板解析器输出，降低新 agent 接入成本
- [ ] 建立终端屏幕 fixture 库与 golden diff 机制，TUI 变更时自动触发解析器回归
- [ ] 在移动端增加“等待中但无法生成问答卡片”的可诊断日志，便于远程发现未覆盖的交互面板
- [ ] 将 agent 面板解析器按平台抽象为共享核心库，避免 Android / iOS / Desktop 各维护一份不一致的解析逻辑

## 相关文档

- `android-native/app/src/main/java/me/yetone/alma/agents/OmpAsk.kt` - 新增，Android 端 omp Ask 表单解析器
- `android-native/app/src/main/java/me/yetone/alma/agents/CodexHooks.kt` - 新增，Android 端 Codex Hooks 面板解析器
- `android-native/app/src/main/java/me/yetone/alma/agents/AgentScreen.kt` - `PendingPrompt` 解析入口、`screenDialog`、`screenAsks`、`inputBoxShows`
- `android-native/app/src/main/java/me/yetone/alma/agents/AgentPaneView.kt` - 问答卡片提交、取消、按键发送逻辑
- `android-native/app/src/main/java/me/yetone/alma/agents/DimPrompt.kt` - `submitLabel` 对空表单提交的适配
- `ios-native/Alma/Agents/OmpAsk.swift` - iOS 端 omp Ask 表单解析器
- `ios-native/Alma/Agents/CodexHooks.swift` - iOS 端 Codex Hooks 面板解析器
- `ios-native/Alma/Agents/AgentScreen.swift` - iOS 端屏幕解析核心
- `desktop-native/internal/herdr/prompt_ompask.go` - Desktop 端 omp Ask 解析器
- `desktop-native/internal/herdr/prompt_codexhooks.go` - Desktop 端 Codex Hooks 解析器
- `desktop-native/internal/herdr/codex_panel.go` - Desktop 端 Codex 面板可回答性判断
- `server-go/internal/herdr/ompask.go` - Server 端 omp Ask 解析处理
- `server-go/internal/herdr/screenbox.go` - Server 端屏幕框相关处理
- `android-native/app/src/test/java/me/yetone/alma/agents/OmpAskTest.kt` - Android omp 表单单元测试
- `android-native/app/src/test/java/me/yetone/alma/agents/CodexHooksTest.kt` - Android Codex hooks 单元测试
- `ios-native/AlmaTests/OmpAskTests.swift` - iOS omp 表单单元测试
- `ios-native/AlmaTests/CodexHooksTests.swift` - iOS Codex hooks 单元测试
- `desktop-native/internal/herdr/prompt_ompask_test.go` - Desktop omp 表单测试
- `desktop-native/internal/herdr/prompt_codexhooks_test.go` - Desktop Codex hooks 测试
- `shared/locales/*.json` / Android `l10n` / iOS `Localizable.strings` - 多语言文案新增