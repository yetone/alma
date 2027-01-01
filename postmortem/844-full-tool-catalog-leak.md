# Postmortem: 全量工具目录泄漏到 LLM 请求（145 tools）

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-844 |
| **严重级别** | P0 - 严重（计费失败 + 全 provider 静默浪费 token） |
| **影响范围** | 所有 provider（静默浪费 token）；claude-subscription HTTP 直连（硬报错，无法生成） |
| **引入时间** | 2026-01-08（commit `fc517adbb`） |
| **暴露时间** | 2026-06-20（恢复 HTTP 订阅 + 破解 cch 之后） |
| **潜伏时长** | ~5 个月 |
| **根因修复** | `0ca55023` |
| **防御加固** | 本次（INVARIANT GUARD + 本文档） |

## 事故描述

每次 LLM 请求本应只携带**个位数**工具（ToolSearch 的设计：只发少量 active 工具，其余由模型动态发现激活）。但在 auto 工具选择返回空时，请求会把**全量 145 个工具目录**全部发给模型。

- 对所有 provider：静默浪费 token + 让模型看到一坨无关工具（可能影响工具选择质量），**不报错**。
- 对 claude-subscription（HTTP cloaking）：Anthropic 的 client-identity 检查里有"工具数 ≤140"这一项，145 个工具被判定为第三方 App → 计费走 extra usage → `Third-party apps now draw from your extra usage` 硬报错，**无法生成**。

## 根因

`fc517adbb`（"fix: enable ToolSearch to dynamically activate discovered tools in same turn"）为了让 ToolSearch 能在**同一轮**激活发现的工具，做了两件事：

1. 把 `selectedTools` 从 `resolveToolSelection(effectiveToolKeys)`（**只有被选中的几个**）改成 `resolveAllAvailableTools()`（**全量 145**）—— 这样任何被发现的工具都已在目录里，可被 `activeTools` 激活。意图正确。
2. 用 `activeTools` 限制初始暴露的工具集 —— **但这段写在 `if (effectiveToolKeys.length > 0)` 里**。

致命组合:`tools`（目录）永远是全量 145,而 `activeTools`（过滤器)只在 `effectiveToolKeys` 非空时才设置。**auto 选空 → 门进不去 → `initialActiveTools` 一直是 `undefined`**。

AI SDK 的语义(`ai@6` `prepareToolsAndToolChoice`,`index.mjs`):

```js
const filteredTools = activeTools != null
    ? Object.entries(tools).filter(([name]) => activeTools.includes(name))  // 过滤
    : Object.entries(tools);                                                // ← activeTools 缺位 = 全发
```

`activeTools == null` → **全量目录直接上 wire**。

## 为什么潜伏了 5 个月

两个触发条件直到 2026-06-20 才第一次同时满足:

| 时间 | 路径 | 状态 |
|------|------|------|
| 01-08 ~ 04-04 | HTTP cloaking | bug 已埋,但 Anthropic **当时没有工具数检查** → 145 静默被接收,只浪费 token |
| 04-04 | —— | Anthropic 上线 client-identity 检查 → cloaking 整体失效(切 CLI 的导火索) |
| 04-04 ~ 06-02 | (挣扎) | HTTP 订阅全废 |
| 06-02 `ac73e52c` | 切 `claude -p` CLI | CLI 用自己的 frozen tools.json,**完全绕过这条 activeTools 代码** |
| 06-20 | HTTP + 破解 cch | cch 过了客户端校验,但工具数检查把潜伏的 145 泄漏**第一次照成硬报错** |

非订阅 provider 没有工具数检查,所以即使一直在白发 145 个工具,也从不报错 —— 无人发现。

## 修复

1. **根因(`0ca55023`)**:去掉 `if (effectiveToolKeys.length > 0)` 这道门,**永远**构建一个小的 `initialActiveTools`(ToolSearch + 生成式 UI + run_script/Task ≈ 8 个),哪怕 auto 选空。wire 永远是个位数,ToolSearch 照常动态发现其余工具。
2. **防御加固(本次)**:在 streamText 调用前加 **INVARIANT GUARD** —— 若 `activeTools` 缺位且目录 > 40,`captureWarning()`(console.error + Sentry,**绝不静默**)并兜底回退到最小工具集。这样任何**未来的**代码路径再次丢掉过滤器,都会被立刻照亮 + 自动止损,而不是再潜伏 5 个月。

## 经验教训

1. **`selectedTools`(目录)和 `initialActiveTools`(wire 过滤器)解耦是反复踩的坑** —— PM-001 是"工具进了 selectedTools 但没进 initialActiveTools",本次是反向"目录全量 + 过滤器缺位"。**这两个量必须强绑定**:目录是全量时,过滤器必须存在且小。
2. **"不报错"不等于"没问题"** —— 这个 P0 静默烧了 5 个月 token。对"本不该发生"的不变量,要么编译期保证,要么运行期 `captureWarning` 大声喊,绝不允许静默降级。
3. **切换底层实现会照出潜伏 bug** —— CLI→HTTP 的切换暴露了 1 月就埋下的漏洞。重大路径切换后,要重新审视被绕过的代码路径。
4. **第三方依赖的隐式契约要写进代码注释** —— AI SDK `activeTools == null → 全发` 这个语义不直观,已在 guard 注释里固化,并指回本文档。

## 防止复发

- ✅ INVARIANT GUARD(运行期,大声 + 兜底)
- ✅ 本 postmortem(CLAUDE.md 要求改 bug 前先搜 postmortem/)
- ⬜ 建议:把 `{selectedTools, initialActiveTools}` 的构建收敛到**单一函数**,返回时即保证不变量(目录全量 ⇒ activeTools 必非空且 ≤ 阈值),消除多处独立赋值导致的解耦。
- ⬜ 建议:回归测试 —— 断言 `effectiveToolKeys=[]` 时传给 streamText 的 wire 工具数为个位数。
