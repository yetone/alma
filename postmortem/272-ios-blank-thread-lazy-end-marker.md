# Postmortem: iOS 1.28 部分 thread 打开后不渲染任何 message 卡片（回归）

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-272 |
| **严重级别** | P0 - 紧急（手机上打开部分 thread 是一页空白，没有任何消息卡片） |
| **影响范围** | iOS 原生端 1.28（build 202609251132），iOS 27 实机；模拟器（iOS 26.5）从不复现 |
| **发生时间** | 2026-09-25 12:49（用户手机装上 1.28）~ 13:xx（1.29 上传 TestFlight）(+0800) |
| **引入 Commit** | `45d302dd`（1.28，「the newest reply is no longer drawn over the one before it」） |
| **修复 Commit** | 本次（1.29） |

## 事故描述

用户报告「有些 thread 又渲染不出任何的 message 卡片了，感觉像是某个 bug 的回归」。这是 PM-270 那一族「thread 打开空白」的症状再现。

ground truth 先于猜测：

1. 手机在桌面端 `mobile_push_devices` 表里的自报版本是 `1.28 (202609251132)`，`updated_at` 是 1.28 上线后几分钟——这次的反馈**确实**来自 1.28，不是 PM-270 那种「修复没送达」。
2. 用户桌面端 relay 稳定连接，`connectedAt` 30 秒内不抖，隐藏测试实例 `hasToken=false`——排除 PM-269 的配对抢占。
3. 用完整 19 位 thread id 直接 GET 用户后端，消息都在——排除数据问题。（一开始把 id 截成 10 位去探，全部 404，差点误判成后端问题。**id 永远不要截断。**）
4. `git log -- ios-native/Alma/Chat/ChatView.swift`：1.27→1.28 之间只有 `45d302dd` 一个改动，且只改这个文件。

## 根因分析

`cd903fa0`（1.22，「a thread no longer opens blank on iOS 27」）留下的两条保证是：

- 最新一轮对话是 lazy stack **之后**的一个普通 VStack，「不管可见与否都会布局」；
- 末尾锚点 `"bottom"` 在 lazy stack **之外**，「即使 lazy stack 一行都没实现，pin 也能落到它」。

`45d302dd` 为了治 Been 的「新回复盖在上一条上」（iOS 27 键盘弹起时 lazy stack 上报的高度滞后于实际绘制位置），把最新一轮对话**和末尾锚点一起**搬进了同一个 LazyVStack。commit message 自己也承认「拆分它们的防线撤掉了，只剩 container-relative 的 floor 和 hold」。

于是在 iOS 27 上，当 lazy stack 恰好整个落在可视区外（`.defaultScrollAnchor(.bottom)` 与容器相对高度的 floor 在首帧的竞争，正是 cd903fa0 记录的那种打开即空白的场景），它一行都不实现、也永远不会重新测量；而 `rescueBlankRows` 的唯一手段 `scrollTo("bottom")` 现在指向的是**同一个 lazy stack 里一个未实现的子视图**——nudge 无处可落，空白页永远不会自愈。

```swift
// 1.28（45d302dd）—— 锚点成了 lazy 子视图
LazyVStack {
    ForEach(head) { … }
    ZStack { hold; VStack { ForEach(tail) { … } } }
    Color.clear.frame(height: 1).id("bottom")   // ← 在 lazy stack 里
}
```

## 修复

只把末尾锚点搬回 lazy stack 之外，最新一轮对话仍留在同一个 lazy stack 里（保住 1.28 的重叠修复：同一 stack 的行不可能互相覆盖；1pt 的透明锚点也不可能盖住任何东西）：

```swift
VStack(alignment: .leading, spacing: 0) {
    LazyVStack(alignment: .leading, spacing: Theme.Spacing.messageGap) {
        ForEach(head) { … }
        ZStack { hold; VStack { ForEach(tail) { … } } }
    }
    Color.clear.frame(height: 1).id("bottom")   // 永远布局，pin 永远能落到
}
```

并把 `rescueBlankRows` 从「nudge 一次」升级为「nudge → 300ms 后复查 → 仍空白则给 ScrollView 换一个 `.id(rescueGeneration)` 重建整页 → 500ms 后再查」，最多重建两次，每步都写日志（`rows not on screen … nudging` / `rows still off screen … rebuilding the page (n)`），Settings → Connection log 里可见。空白判定也补上了「内容整体在可视区下方」（`minY > viewport`）这一路。

## 验证

- iOS 26.5 模拟器（Debug，只读连用户真实后端）：2 条、5 条（含图片）、75 条消息的 thread，浅色/深色截图都正常渲染，`settled`/`messages 0→N` 日志 content 范围正确，无 `rows not on screen`。
- **iOS 27 实机只能由用户验证**：模拟器没有 iOS 27 runtime，这一族 bug 在模拟器上从不复现。

## 经验教训

1. **末尾锚点和 lazy stack 必须分家。** 任何一次「合并进一个 stack」的重构都要先回读 cd903fa0 的两条保证，撤掉一条就要给出替代防线。
2. **自愈手段不能依赖被救的那个东西。** `scrollTo` 的目标若在 lazy 容器里，容器空白时它也一起空白。重建（换 id）是唯一不依赖 lazy 布局的兜底。
3. 手机侧反馈先查 `mobile_push_devices` 的自报版本，再决定是「回归」还是「没送达」（PM-270）。
4. 探测 thread 时用完整 id（18/19 位），截断会把「数据在」误判成「数据丢」。
