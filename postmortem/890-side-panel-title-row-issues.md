# Postmortem: 侧边栏标题行问题

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-890 |
| **严重级别** | P2 - 中等（桌面端交互与视觉体验问题） |
| **影响范围** | 桌面原生端用户：侧边栏非占满时无法通过标题行拖动窗口；Artifact Dock 标签栏无法拖动；宽侧边栏/窄窗口下标题与消息计数闪烁 |
| **发生时间** | 2027-01-02 ~ 2027-01-02 |
| **持续时间** | 同日修复，小于 1 天 |
| **修复 Commits** | 2 个 |

## 事故描述

本次事故包含两个发生在桌面原生端标题行区域的问题，均由用户反馈和回归测试暴露。

第一个问题是窗口拖动失效。桌面原生端的侧边栏标题行 `apHeader` 原先仅在 `full` 状态下调用 `DragWindow()`。当侧边栏没有占满、而是与聊天区域并排显示时，该标题行仍然位于窗口顶部，属于用户预期中的窗口拖动区域，但实际无法通过它拖动窗口。同样，Artifact Dock 的标签栏 `artTabBar` 与标题条共线，但在构建时完全没有启用 `DragWindow()`，导致该区域也无法拖动窗口。

第二个问题是标题与消息计数闪烁。当用户把侧边栏拖到较宽、窗口空间处于临界值时，标题行中的消息计数会在“显示 → 溢出 → 隐藏 → 重新显示”之间高频切换。其直接表现是标题和消息计数在侧边栏较宽时反复闪烁，直到用户调整窗口大小后才可能暂时稳定。

该问题不是数据丢失或安全问题，但影响桌面端日常操作流畅性和视觉稳定性。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2027-01-02 | fix(desktop-native): the window could not be dragged by the side panel's title row (GitHub: alma-releases#1049) | `52c4f8638` |
| 2027-01-02 | fix(desktop-native): the title and the message count flickered beside a wide side panel (GitHub: #1419) | `e2327e50b` |

## 根因分析

### 问题 1: `DragWindow` 调用被错误限制在 `full` 状态

**文件**: `desktop-native/internal/app/ap_panel.go`

**问题**：`apHeader` 负责构建侧边栏标题行。该标题行是否可拖动，应取决于它是否位于窗口顶部区域，而不是取决于侧边栏是否处于 `full` 状态。旧代码仅在 `full` 为真时调用 `row.DragWindow()`，导致侧边栏与聊天并排显示时，标题行虽然仍在窗口顶部，却无法拖动窗口。

```go
// 问题代码
if !gwmBareCorner() {
    row.PaddingEnd(84.5) // windowChromeRightPadding: 6.5rem for the window controls
}
if full {
    row.DragWindow()
}
```

**修复**：将 `DragWindow()` 从 `if full` 条件块中移出，使侧边栏标题行始终作为窗口顶部拖动区域。

```go
// 修复代码
if !gwmBareCorner() {
    row.PaddingEnd(84.5) // windowChromeRightPadding: 6.5rem for the window controls
}
row.DragWindow() // beside the chat too: it is the top of the window there
```

### 问题 2: Artifact Dock 标签栏缺少 `DragWindow`

**文件**: `desktop-native/internal/app/artifacts_dock.go`

**问题**：Artifact Dock 标签栏 `artTabBar` 与标题条共线，是窗口顶部拖拽区域的一部分。旧代码只设置了 padding、border 和 border color，没有调用 `DragWindow()`，导致该区域看起来像标题条，但无法拖动窗口。

```go
// 问题代码
bar := ui.Row(c.Key("art-tabbar")).FillWidth().Height(w3Num(2*chromeMid, 39)).Shrink(0).AlignItems(ui.Center).
    Padding(0, padR, 0, padL).BorderWidth(0, 0, 1, 0).BorderColor(p.Border)
```

**修复**：在构建链中补充 `DragWindow()`，使其与旁边标题条的拖动行为一致。

```go
// 修复代码
bar := ui.Row(c.Key("art-tabbar")).FillWidth().Height(w3Num(2*chromeMid, 39)).Shrink(0).AlignItems(ui.Center).
    Padding(0, padR, 0, padL).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).
    DragWindow() // as the title strip beside it does (GitHub: alma-releases#1049)
```

### 问题 3: 消息计数切换缺少迟滞，且 `leanW` 测量状态不清晰

**文件**: `desktop-native/internal/app/tb_strip.go`

**问题**：`tbMeta` 根据可用宽度 `room` 决定标题元数据的显示级别：

- `tbMetaFull`：显示标题和消息计数
- `tbMetaLean`：只显示标题，不显示计数
- `tbMetaNone`：更窄时进一步隐藏内容

当消息计数被隐藏时，系统会测量没有计数时的宽度 `leanW`。旧逻辑中，`leanW` 可能是实际测量值，也可能是在 `tbMetaFull` 级别下用总宽度减去 `countW` 推算出来的。

由于存在像素级测量误差，`m.leanW + countW <= room` 这个精确阈值判断会在临界宽度附近出现振荡：计数显示后发现放不下，隐藏后重新测量宽度，又发现能放下，于是再次显示，每帧可能发生多次。最终表现为标题和消息计数在宽侧边栏旁持续闪烁。

```go
// 问题代码
type tbMetaState struct {
    last   int     // the level it was last built at
    level  int     // the level that shows
    leanW  float32 // its width without the count
}

// ...
if m.leanW > 0 && room >= 0 {
    level := tbMetaNone
    switch {
    case m.leanW+countW <= room:
        level = tbMetaFull
    case m.leanW <= room:
        level = tbMetaLean
    }
    if level != m.level {
        m.level = level
        c.Invalidate()
    }
}

// ...
lean := w
if m.last == tbMetaFull {
    lean -= countW
}
if lean = max(1, lean); lean != m.leanW {
    m.leanW = lean
    c.Invalidate()
}
```

**修复**：

1. 增加 `leanOK bool`，区分 `leanW` 是实际测量值还是通过已有宽度推算出来的。
2. 增加 `fullW` 和 `fullC`，记录计数最后一次在 `tbMetaFull` 状态下实际占用的总宽度和计数宽度。
3. 在从非 `tbMetaFull` 级别恢复计数前，增加 `tbMetaSlack`（6px）的迟滞余量；如果存在历史 `fullW`，则至少需要达到上次计数实际需要的宽度。
4. 当内容变化导致实测 `leanW` 偏移超过 1px 时，清理过期的 `fullW`，避免使用旧布局数据。

```go
// 修复代码
type tbMetaState struct {
    last   int     // the level it was last built at
    level  int     // the level that shows
    leanW  float32 // its width without the count
    leanOK bool    // leanW was measured without it, not worked out
    fullW  float32 // its width with the count, when it last did not fit (0: not seen)
    fullC  float32 // what the count took then, by cvMetaCountW
}

// tbMetaSlack is the room past its worked-out width that the count needs
// to come back.
const tbMetaSlack = 6

// ...
if m.leanW > 0 && room >= 0 {
    need := m.leanW + countW
    if m.level != tbMetaFull {
        need += tbMetaSlack
        if m.fullW > 0 {
            need = max(need, m.fullW-m.fullC+countW)
        }
    }
    level := tbMetaNone
    switch {
    case need <= room:
        level = tbMetaFull
    case m.leanW <= room:
        level = tbMetaLean
    }
    if level != m.level {
        if m.level == tbMetaFull {
            m.fullW, m.fullC = m.leanW+countW, countW
        }
        m.level = level
        c.Invalidate()
    }
}

// ...
lean, measured := w, m.last != tbMetaFull
if !measured {
    lean -= countW
}
lean = max(1, lean)
if measured && m.leanOK && abs32f(lean-m.leanW) > 1 {
    m.fullW = 0 // something else in it came or went
}
m.leanOK = measured
if lean != m.leanW {
    m.leanW = lean
    c.Invalidate()
}
```

此外，新增了 `tb_strip_settles_test.go` 中的 `TestTitleCountSettles` 回归测试，以亚像素步长遍历计数显示/隐藏的临界宽度，验证同一宽度下连续多帧不会出现级别振荡。

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `52c4f8638` | fix(desktop-native): the window could not be dragged by the side panel's title row (GitHub: alma-releases#1049) |
| `e2327e50b` | fix(desktop-native): the title and the message count flickered beside a wide side panel (GitHub: #1419) |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **窗口拖动失效** | 中 | 侧边栏非占满时，标题行无法拖动窗口；Artifact Dock 标签栏也无法拖动 |
| **视觉闪烁** | 中 | 标题与消息计数在临界宽度附近反复显示/隐藏，干扰阅读和操作 |
| **交互一致性下降** | 低 | 不同标题条区域的拖动行为不一致，用户难以预测可拖动区域 |
| **自动化覆盖缺失** | 低 | 响应式隐藏逻辑未覆盖临界宽度，导致该闪烁问题长期未被发现 |

## 经验教训

### 1. 窗口拖拽区域应基于几何位置，而不是业务状态

`apHeader` 的标题行是否可拖动，应取决于它是否位于窗口顶部区域，而不是取决于侧边栏是否处于 `full` 状态。把拖动行为和业务状态耦合，会导致同一视觉区域在不同状态下表现不一致。

**行动项**：审查所有标题条和工具条，确认 `DragWindow()` 的启用条件是“位于窗口顶部区域”而不是业务状态。

### 2. 可切换布局元素需要迟滞和测量状态机

显示/隐藏元素时，如果判断条件使用精确阈值，且宽度可能来自推算值，那么微小的布局误差就会引起状态振荡。本次消息计数闪烁正是由于缺少迟滞余量，并且没有区分“实测宽度”和“推算宽度”。

**行动项**：为类似标题、工具栏、标签栏的 auto-hide/auto-show 逻辑建立统一规范，要求必须包含迟滞余量，并显式区分实测值与推算值。

### 3. 临界区间需要自动化回归测试

闪烁问题只在特定面板宽度附近出现，手动测试很难稳定复现。本次新增的 `TestTitleCountSettles` 使用亚像素步长遍历临界区间，并验证连续多帧状态稳定，是有效的回归手段。

**行动项**：对响应式 UI 组件增加临界宽度附近的自动化测试，尤其是任何包含自动隐藏/显示逻辑的组件。

## 预防措施

### 短期

- [ ] 将 `tbMeta` 迟滞逻辑合并后，手动验证侧边栏宽度从最小拖到最大并经过消息计数临界点
- [ ] 检查所有 `DragWindow()` 调用点，确保窗口顶部条区域始终可拖动
- [ ] 将 `TestTitleCountSettles` 纳入 CI 回归测试

### 长期

- [ ] 抽象窗口 chrome 组件，统一处理 `DragWindow`，避免遗漏标题条区域
- [ ] 为 `tbMeta` 的响应式状态机制建立文档，明确状态切换、迟滞和宽度测量规则
- [ ] 增加 UI 稳定性测试：模拟多帧布局并断言在输入未变化时不会发生状态变化

## 相关文档

- `desktop-native/internal/app/ap_panel.go` - 侧边栏标题行，修复 `DragWindow` 条件限制
- `desktop-native/internal/app/artifacts_dock.go` - Artifact Dock 标签栏，补充 `DragWindow`
- `desktop-native/internal/app/tb_strip.go` - 标题/消息计数布局状态机与迟滞逻辑
- `desktop-native/internal/app/tb_strip_settles_test.go` - 新增临界宽度稳定性回归测试