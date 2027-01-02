# Postmortem: Chrome 扩展作用域快照引用修复

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-881 |
| **严重级别** | P2 - 中等 (功能缺陷，影响自动化稳定性) |
| **影响范围** | 所有使用 Chrome 扩展进行作用域快照（scoped snapshot）的自动化任务 |
| **发生时间** | 2027-01-02 |
| **持续时间** | 约 19 秒（两次提交间隔） |
| **修复 Commits** | 2 个 |

## 事故描述

Chrome 扩展的快照机制在对页面局部区域（通过 `ref` 参数指定作用域）进行快照时，错误地回收或覆盖了页面其他区域已经分配的元素引用（ref）。这导致以下问题：

1. **引用丢失**：页面中未包含在本次作用域快照内的元素，其先前分配的 ref 可能被重新分配给其他元素，造成引用指向错误的对象。
2. **引用冲突**：作用域快照内新出现的元素可能与外部元素使用相同的 ref，后续操作（如点击、输入）会操作错误的目标。
3. **文档切换后状态残留**：当页面导航到新文档时，旧文档的 ref 映射未清理，可能导致新文档中的元素错误复用旧 ref。

该缺陷破坏了快照引用的稳定性，直接影响依赖 Chrome 扩展进行浏览器自动化的功能，可能导致自动化脚本点击错误元素、读取错误内容，甚至中断任务。测试中新增了多个用例来覆盖这些场景（见 `chromeRelaySnapshot.test.ts`）。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2027-01-02 04:23:40 +0800 | 修复作用域快照引用保留逻辑，并新增测试文件 | `83207d7e0` |
| 2027-01-02 04:23:59 +0800 | 发布版本 2.1.1，包含该修复 | `b684b3bfe` |

## 根因分析

### 问题 1: 作用域快照中使用全局 `nth` 计数导致 ref 冲突

**文件**: `electron/chrome-extension/snapshot.js`

**问题**：在旧版 `take` 函数中，`refFor` 使用 `role|name|nth` 作为键来分配 ref。`nth` 是本次快照内相同 `role|name` 出现的序号，从 0 开始计数。当进行一次**作用域快照**（指定 `opts.ref`）时，`nth` 计数是独立重置的，但旧代码会去查询全局的 `t.keys`（存储了上次完整快照的键值映射）。如果某个作用域内元素的 `role|name|0` 键在 `t.keys` 中已存在，且该键对应的 ref 仍在 `t.refs` 中（即该 ref 指向作用域外的某个元素），旧代码会直接返回这个 ref，并在快照结束时用 `t.refs.set(k, v)` 覆盖该 ref 的映射，导致作用域外元素的 ref 被“偷走”。

```javascript
// 问题代码 - 旧 refFor 逻辑
const refFor = (role, name, backend) => {
    const k = role + "|" + name;
    const nth = seen.get(k) || 0;
    seen.set(k, nth + 1);
    const key = k + "|" + nth;
    let ref = t.keys.get(key);
    if (!ref || refs.has(ref)) {
      ref = "e" + t.next++;
      t.keys.set(key, ref);
    }
    refs.set(ref, { backend, role, name, key, ...(sid ? { sid } : {}), ...(frame ? { frame } : {}) });
    return ref;
};
```

**修复**：引入 `byNode` 映射（基于节点的 `sid|frame|backend` 位置）和 `pickNode` 函数，根据节点的实际 DOM 位置复用现有 ref，而不是依赖全局的 `nth` 键。对于作用域快照，新元素使用空 `key` 分配新 ref，确保不会与作用域外元素的键发生碰撞。

```javascript
// 修复代码 - 新增 byNode 和 pickNode
const byNode = new Map();
const pickNode = (loc, role, scopedOnly) => {
    const entries = byNode.get(loc);
    if (!entries) return null;
    const ok = (x) => !refs.has(x.ref) && (!scopedOnly || !x.key);
    return entries.find((x) => x.role === role && ok(x)) || entries.find(ok) || null;
};

// 修改后的 refFor
const refFor = (role, name, backend) => {
    const loc = (sid || "") + "|" + (frame || "") + "|" + backend;
    if (scoped) {
      const prev = pickNode(loc, role, false);
      const ref = prev ? prev.ref : "e" + t.next++;
      const key = prev ? prev.key : "";
      refs.set(ref, { backend, role, name, key, ...(sid ? { sid } : {}), ...(frame ? { frame } : {}) });
      return ref;
    }
    // 完整快照逻辑（略）
};
```

### 问题 2: 文档切换时 `t.refs` 未重置导致跨文档引用污染

**文件**: `electron/chrome-extension/snapshot.js`

**问题**：在 `take` 函数开头，当检测到文档发生变化时会重置 `t.keys` 和 `t.next`，但**没有重置 `t.refs`**。这导致新文档的快照可能继承旧文档的 ref 映射，产生错误引用。

```javascript
// 问题代码
if (doc !== t.doc) {
    t.doc = doc;
    t.keys = new Map();
    t.next = 1;
}
```

**修复**：在文档变化时同时重置 `t.refs`，确保不同文档之间的引用完全隔离。

```javascript
// 修复代码
if (doc !== t.doc) {
    t.doc = doc;
    t.keys = new Map();
    t.refs = new Map();
    t.next = 1;
}
```

### 问题 3: 作用域快照合并逻辑未保留外部 ref 的完整性

**文件**: `electron/chrome-extension/snapshot.js`

**问题**：旧代码在处理作用域快照时，仅在结束时将当前快照新生成的 `refs` 合并到全局 `t.refs`，但没有考虑如何处理作用域外元素的旧 ref。若作用域内新元素分配了与外部元素相同的 ref，合并时就会覆盖外部 ref。

```javascript
// 问题代码 - 合并逻辑
if (opts.ref) for (const [k, v] of refs) t.refs.set(k, v);
else t.refs = refs;
```

**修复**：在构建 `byNode` 时（在 walk 之前），先从 `t.refs` 中加载所有现有 ref 的节点位置信息，这样 `pickNode` 可以识别哪些 ref 是“作用域之外但属于同一节点”的，从而在分配新 ref 时跳过已存在的 ref。同时，在完整快照中，通过 `pickNode(loc, role, true)` 回收作用域快照创建的 ref（`key` 为空）。

```javascript
// 修复代码 - 构建 byNode 并在结束时处理
for (const [k, v] of t.refs) {
    if (!scoped && v.key) continue;
    const loc = (v.sid || "") + "|" + (v.frame || "") + "|" + v.backend;
    let entries = byNode.get(loc);
    if (!entries) byNode.set(loc, (entries = []));
    entries.push({ ref: k, key: v.key || "", role: v.role });
}
// ... walk ...
// 合并逻辑调整
if (scoped) for (const [k, v] of refs) t.refs.set(k, v);
else t.refs = refs;
```

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `83207d7e0` | 修复作用域快照中外层 ref 被错误回收的问题，并新增测试覆盖 |
| `b684b3bfe` | 版本号升至 2.1.1，将修复发布到商店 |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **引用失效** | 高 | 作用域快照导致其他元素的 ref 丢失，后续操作可能失败或操作错误元素 |
| **自动化任务中断** | 高 | 依赖 Chrome 扩展的自动化流程（如网页操作）因元素引用错误而异常终止 |
| **跨文档污染** | 中 | 页面导航后旧 ref 可能被错误复用，导致新页面元素获取到旧元素的引用 |
| **测试覆盖不足** | 中 | 此前缺少针对作用域快照引用保留的测试，问题长期未被发现 |

## 经验教训

### 1. 作用域操作必须隔离全局状态

作用域快照本质上是对全局快照的一次局部视图，但旧实现中 `t.keys` 和 `t.refs` 的共享逻辑没有区分“完整快照”和“作用域快照”的语义差异，导致 `nth` 键冲突。对于任何带作用域的局部操作，必须明确哪些状态是全局的、哪些是临时的，并确保局部操作不会影响全局状态中的其他对象。

**行动项**：审查所有基于 `ref` 的作用域操作，确认是否存在类似的状态共享问题。

### 2. 引用分配应基于节点位置而非序列号

使用 `role|name|nth` 作为引用键在完整快照中是有效的，但在作用域快照中由于 `nth` 重置而产生冲突。更可靠的做法是基于节点的稳定位置（如 `sid|frame|backend`）来复用引用，这避免了作用域差异带来的序号混乱。

**行动项**：将 `byNode` 机制推广到其他需要跨快照稳定引用的场景。

### 3. 纯函数测试能有效捕捉状态污染问题

新增的 `chromeRelaySnapshot.test.ts` 通过模拟 CDP 和 AX 树，覆盖了作用域快照、跨文档、多个交互节点共享同一 `backendDOMNodeId` 等边界场景。这些测试在修复前会失败，修复后通过，证明了测试的价值。

**行动项**：为 `snapshot.js` 添加更多边界测试，特别是涉及 OOPIF、不可读 frame 等场景。

## 预防措施

### 短期
- [ ] 将 `byNode` 逻辑文档化，并补充注释说明 `pickNode` 的语义
- [ ] 对 `snapshot.js` 中的 `t.refs` 生命周期进行审计，确保在所有分支（scoped/full）中正确维护
- [ ] 在 CI 中运行 `chromeRelaySnapshot.test.ts`，防止回归

### 长期
- [ ] 重构快照模块，将“作用域快照”的实现与“完整快照”解耦，使用独立的上下文对象避免共享状态
- [ ] 引入类型系统（如 TypeScript）对 `t.refs`、`byNode` 等结构进行约束，防止遗漏重置
- [ ] 建立浏览器扩展快照的端到端测试，覆盖真实页面导航和作用域操作场景

## 相关文档

- `electron/chrome-extension/snapshot.js` - 快照核心逻辑，本次主要修改文件
- `electron/chrome-extension/manifest.json` - 版本号 2.1.0 → 2.1.1
- `electron/tools/chromeRelaySnapshot.test.ts` - 新增测试，覆盖作用域快照引用保留场景