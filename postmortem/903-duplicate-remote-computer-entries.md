# Postmortem: 远程电脑重复通知与列表

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-903 |
| **严重级别** | P2 - 中等（通知/列表重复，未读计数不准确，但无数据泄漏） |
| **影响范围** | 使用 Herdr Core（`hc machine add`）将多台电脑相连，并同时启用“全部电脑”列表、Dock 未读角标或通知的用户；尤其是某台远端电脑同时被本机配对/关注时 |
| **发生时间** | 2027-01-02 16:51 ~ 17:10 (+0800) |
| **持续时间** | 约 19 分钟（从首个修复到第二个修复的提交间隔） |
| **修复 Commits** | 2 个 |

## 事故描述

当用户的 Alma 电脑通过 Herdr Core 相互连接后，每台电脑的快照都会把对方终端列在自己的终端列表中。例如，电脑 A 和电脑 B 都运行 Alma 并互连，那么 A 的“全部电脑”视图里既会列出 A 自己的终端，也会列出 B 的终端；B 也会同样列出 A 的终端。

如果同一台电脑同时被本机配对关注，则同一个终端在系统中会存在多个“投影”：

- 一个属于该终端自己的电脑；
- 一个或多个属于通过 Herdr Core 连接到该电脑的其他电脑。

修复前，系统把这些投影当作彼此独立的聊天。于是同一个聊天会：

1. 在“全部电脑”列表中重复出现，常常还使用不同名称；
2. 在 Dock 上把同一个未读会话计为 2；
3. 同一个问题触发多次响铃/通知；
4. 用户在一个入口阅读后，另一个入口仍显示未读；
5. 如果该会话属于 Lead 子代理，提醒静音判断可能失效，造成重复打扰。

该问题没有造成跨用户数据泄漏，但会严重干扰用户对远程电脑状态和未读数量的判断。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2027-01-02 16:51:09 +0800 | 修复“全部电脑”视图下同一聊天被列出两次的问题；引入 `MeshKey` 与 `hds_once` 去重 | `94c121ef4` |
| 2027-01-02 17:10:34 +0800 | 修复既配对又连接的电脑上的聊天响铃两次、Dock 计数两次的问题；引入 `MeshTellers`/`hdsTwins` 单一发声机制 | `57038dda6` |

## 根因分析

### 核心问题：同一终端在多台电脑快照中存在多个投影，但系统没有统一身份和唯一发声者

在 Herdr Core 互连场景下，一个终端不只属于一台电脑的快照。每台电脑的快照使用本机 `pane.ID` 标识终端，而这些 `pane.ID` 在不同电脑上并不相同。例如同一个远端终端，可能在远端电脑上是 `hc:t4`，在本机快照里却是 `hc:studio/t4`。

修复前，系统没有：

1. 一个稳定、跨主机的终端身份（后引入 `MeshKey`）；
2. 一个“谁代表这个终端说话”的仲裁机制（后引入 `MeshTellers`）；
3. 对同一终端所有投影执行统一状态变更的能力（后引入 `hdsTwins`）。

因此列表、未读计数、通知、已读状态都按各台电脑的快照独立计算，最终造成重复。

---

### 问题 1：All computers 列表按主机独立生成，完全不去重

**文件**: `desktop-native/internal/app/hds_allhosts.go`

**问题**：  
在“全部电脑”视图中，修复前直接对每台被关注的电脑调用 `hdsAllRowsOf`，该方法内部调用 `hdsConversations` 生成该主机自己的会话列表。由于一台被互连的电脑会列出另一台电脑的终端，同一个聊天就会在多个主机的列表里同时出现。

```go
// 问题代码
for i := range hosts {
    h := hosts[i]
    st, act := a.hdsWatch(h.ID)
    hss[i] = hdsSel{Reg: sel.Reg, Hosts: sel.Hosts, Host: &h, Store: st, Activity: act, State: st.State()}
    rows[i] = a.hdsAllRowsOf(hss[i], now)
    a.hdsPollWsIcons(hss[i])
}
```

**修复**：  
新增 `hds_once.go`，先把所有主机的原始会话列表收集出来，再通过 `hdsListOnce` 基于 `Pane.MeshKey()` 识别同一个终端，并保留“自己的电脑”那一行；副本行在远端电脑仍然可回答时移除，在远端电脑不回答时才临时显示副本。`hdsAllRowsOf` 改为接收已经去重后的列表和活动行。

```go
// 修复代码
lists := make([][]herdr.Conversation, len(hosts))
for i := range hosts {
    h := hosts[i]
    st, act := a.hdsWatch(h.ID)
    hss[i] = hdsSel{Reg: sel.Reg, Hosts: sel.Hosts, Host: &h, Store: st, Activity: act, State: st.State()}
    lists[i] = a.hdsAllConvs(hss[i])
    a.hdsPollWsIcons(hss[i])
}
once := &a.hds.lists.once // hds_once.go
lists, again := once.of(hss, lists, now)
if again > 0 {
    c.After(again)
}
open := once.at(a.hdsAllOpen(hss))
for i := range hosts {
    activeTab := ""
    if open.host == i {
        activeTab = open.row
    }
    rows[i] = a.hdsAllRowsOf(hss[i], lists[i], activeTab, now)
}
```

其中 `hdsListOnce` 的关键判断如下：

```go
k, mine, ok := list[j].Pane.MeshKey()
if ok && mine && answers[i] {
    own[k] = hdsOnceRow{i, list[j].RowID()}
}
copies = copies || ok && !mine
```

也就是说：

- `mine == true` 的行是“自己的电脑”上的权威行；
- `mine == false` 的行是其他电脑快照中的副本；
- 如果权威行存在且该电脑正在回答，则副本被移动/移除；
- 如果权威行所在电脑不回答，则保留一个可达的副本。

---

### 问题 2：Dock 角标和未读统计对所有主机快照独立累加

**文件**: `desktop-native/internal/app/qq2006_panel.go`、`desktop-native/internal/herdr/activity.go`

**问题**：  
Dock 未读角标统计原本直接遍历所有被关注主机：

```go
// 问题代码：按主机快照独立统计
for _, h := range r.hds.reg.State().Hosts {
    if !r.hds.watched[h.ID] {
        continue
    }
    st, act := r.hdsWatch(h.ID)
    state := st.State()
    snap, seen, host := state.Snapshot, act.State(), h.ID
    away := state.PutAway(time.Now().UnixMilli())
    for _, pn := range snap.Panes {
        if pn.Agent != "" && pn.AgentStatus == herdr.StatusWorking {
            t.typing++
        }
        // ...
    }
    for _, pn := range herdr.NeedsYou(snap) {
        if pn.AgentStatus != herdr.StatusBlocked || away(pn.TabID) {
            continue
        }
        t.waiting++
    }
}
```

同一终端在它自己的电脑和一台互连电脑中都会出现，所以每个 `working`、`blocked` 或未读状态都会被重复计算。

**修复**：  
引入 `herdr.MeshTellersOf(hosts)`，为每个 `MeshKey` 选举一个唯一的“发声者”主机。统计时如果某个 pane 的终端由其他主机发声，则跳过该 pane。

```go
// 修复代码：先构建 MeshHost 列表，并计算每个终端的发声者
var hosts []herdr.MeshHost
for _, h := range r.hds.reg.State().Hosts {
    if r.hds.watched[h.ID] {
        st, _ := r.hdsWatch(h.ID)
        state := st.State()
        hosts = append(hosts, herdr.MeshHost{ID: h.ID, State: &state})
    }
}
tellers := herdr.MeshTellersOf(hosts)
for i, h := range hosts {
    _, act := r.hdsWatch(h.ID)
    state, seen, host := h.State, act.State(), h.ID
    snap := state.Snapshot
    away := state.PutAway(time.Now().UnixMilli())
    for _, pn := range snap.Panes {
        if tellers.Elsewhere(i, &pn) { // counted on its own computer
            continue
        }
        // ...
    }
    for _, pn := range herdr.NeedsYou(snap) {
        if pn.AgentStatus != herdr.StatusBlocked || away(pn.TabID) || tellers.Elsewhere(i, &pn) {
            continue
        }
        t.waiting++
    }
}
```

对应的 `AttentionCount` 也改为支持外部传入 `elsewhere` 判定：

```go
// 修复代码
func AttentionCount(s *State) int {
    return attentionCount(s, func(*Pane) bool { return false })
}

func attentionCount(s *State, elsewhere func(*Pane) bool) int {
    // ...
    for _, p := range Leads(s.Snapshot) {
        if p != nil && p.Agent != "" && p.AgentStatus == StatusBlocked &&
           !p.IsSnoozed(nowMs) && !away(p.TabID) && !elsewhere(p) {
            n++
        }
    }
}
```

---

### 问题 3：通知聚焦判断与已读清除未传播到孪生行

**文件**: `desktop-native/internal/app/hds_state.go`

**问题**：  
即使同一个终端在另一台电脑上有一个孪生行，系统的通知聚焦判断和已读状态仍然只作用于告警原始 `hostID + paneID`。例如用户正在查看“通过另一台电脑打开的同一聊天”时，通知路径仍按原始主机/终端匹配，导致该通知可能被认为处于未聚焦状态；阅读该聊天时，也只会把原始主机上的行标记为已读，其他电脑上的孪生行仍然是未读。

**修复前 `hdsAlert`**：

```go
if a.leadMutesHerdr(al.HostID, al.PaneID, al.NeedsYou) {
    return
}
if !a.hds.gate.Allow(al, focused) {
    return
}
```

**修复后 `hdsAlert`**：

```go
if a.leadMutesHerdr(al.HostID, al.PaneID, al.NeedsYou) {
    return
}
for _, at := range a.hdsTwins(al.HostID, al.PaneID) { // open by way of another computer
    if focused == herdr.PaneRoute(at.Host, at.Pane) {
        focused = al.Path
    }
}
if !a.hds.gate.Allow(al, focused) {
    return
}
```

这样即使用户正在查看孪生行，告警也能正确匹配到当前聚焦的聊天。

**修复前 `hdsMarkSeen`**：

```go
a.hds.reg.Activity(hostID).MarkSeen(paneID)
a.rcRoot().ibxSawRow(ibxKeyOn(hostID, "herdr:"+paneID))
```

**修复后 `hdsMarkSeen`**：

```go
r := a.rcRoot()
for _, at := range append(r.hdsTwins(hostID, paneID), herdr.MeshPane{Host: hostID, Pane: paneID}) {
    a.hds.reg.Activity(at.Host).MarkSeen(at.Pane)
    r.ibxSawRow(ibxKeyOn(at.Host, "herdr:"+at.Pane))
}
```

阅读一次聊天后，同一终端在所有电脑上的投影都会被标记为已读。

---

### 问题 4：Lead 子代理静音判断未覆盖孪生行

**文件**: `desktop-native/internal/app/lead_mute.go`

**问题**：  
Lead 子代理的提醒静音判断原本只检查告警原始 `hostID + paneID` 是否属于某个 Lead 的子代理。对于一个运行在远端电脑上的子代理，本机可能是通过孪生行识别它的，因此原始判断无法命中，导致子代理提醒无法被静音，进而产生重复打扰。

**修复前**：

```go
return leadChildNotifyMuted(mute, keep,
    a.isLeadChildRef(leadHerdrRef(hostID, hostID != "" && hostID != herdr.LocalHostID, pane)),
    needsYou)
```

**修复后**：

```go
child := func(host, pane string) bool {
    return a.isLeadChildRef(leadHerdrRef(host, host != "" && host != herdr.LocalHostID, pane))
}
// A lead here knows its child on another computer by this one's row of
// it, and the alert is that computer's.
is := child(hostID, pane) ||
    slices.ContainsFunc(a.hdsTwins(hostID, pane), func(at herdr.MeshPane) bool {
        return child(at.Host, at.Pane)
    })
return leadChildNotifyMuted(mute, keep, is, needsYou)
```

---

### 问题 5：缺少统一的“同一终端、单一发声者”的仲裁层

**文件**: `desktop-native/internal/herdr/mesh.go`（新增）

**问题**：  
修复前系统没有区分“某个 pane 是其他电脑终端的副本”。所有计数、已读、静音逻辑都依赖本地的 `hostID + paneID`，没有稳定的跨主机身份，也没有谁能代表终端发声的规则。

**修复**：  
新增 `desktop-native/internal/herdr/mesh.go`，定义：

- `MeshHost`：被关注电脑及其状态；
- `MeshPane`：某台电脑上的一个 pane；
- `MeshTellers`：每个 `MeshKey` 对应的发声者主机索引；
- `MeshTwins`：给定某个主机/pane，找出同一终端在其他主机上的所有投影。

核心选举逻辑如下：

```go
func MeshTellersOf(hosts []MeshHost) MeshTellers {
    if len(hosts) < 2 || !meshReaches(hosts) {
        return nil
    }
    type pick struct{ host, rank int }
    best := map[MeshKey]pick{}
    for i, h := range hosts {
        s := h.State
        answers := s.Available == AvailYes && s.Connected && s.Live && s.HerdrOnline
        for j := range s.Snapshot.Panes {
            k, own, ok := s.Snapshot.Panes[j].MeshKey()
            if !ok {
                continue
            }
            rank := 1
            switch {
            case own && answers:
                rank = 4
            case answers:
                rank = 3
            case own:
                rank = 2
            }
            if rank > best[k].rank {
                best[k] = pick{i, rank}
            }
        }
    }
    out := make(MeshTellers, len(best))
    for k, b := range best {
        out[k] = b.host
    }
    return out
}
```

排序规则保证：

1. “自己的电脑 + 正在回答”优先；
2. 其次“任何正在回答的电脑”；
3. 再次“自己的电脑”；
4. 最后按最后看到的顺序兜底。

这样每个终端都有且仅有一个发声者，避免重复计数。

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `94c121ef4` | fix(desktop-native): with All computers on, a chat was listed twice, under two names |
| `57038dda6` | fix(desktop-native): a chat of a computer that is both paired and connected rang twice and counted twice on the Dock |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **重复通知/响铃** | 高 | 同一问题可能触发多次提醒，干扰用户并降低对通知的信任 |
| **Dock 未读角标错误** | 中 | 同一未读会话在 Dock 上可能显示为 2，用户误判未读数量 |
| **列表重复** | 中 | “全部电脑”视图下同一聊天列在多个电脑条目下，名称可能不同 |
| **已读状态不同步** | 中 | 在一个入口阅读后，孪生行仍显示未读，可能再次提醒 |
| **子代理静音失效** | 中 | Lead 子代理提醒可能因孪生行未识别而无法静音 |
| **视觉/认知混乱** | 低 | 同一聊天来源不唯一，用户难以判断真实归属 |

## 经验教训

### 1. 分布式投影必须使用稳定身份，不能只靠主机本地 pane ID 或标题

在多台电脑通过 Herdr Core 互连时，同一个终端会出现在不同主机的快照中。`pane.ID` 是主机本地标识，标题也不可靠。必须用 `Pane.MeshKey()` 这类跨主机稳定身份来识别“同一个终端”。

**行动项**: 审查所有直接使用 `hostID + paneID` 判断同一条聊天的地方，统一改为基于 `MeshKey` 的查询和比较。

### 2. 多源聚合必须显式选举唯一发声者

当多个源都能产生同一事件时，不能让每个源独立累加。否则 Dock 角标、未读数、通知都会按投影数量倍增。

**行动项**: 所有统计、通知、未读相关逻辑必须通过 `MeshTellersOf` 或等价的仲裁层计算，禁止按主机快照直接累加。

### 3. 状态变更必须作用于同一终端的所有投影

“已读”“静音”等状态是终端级概念，不是某个主机 pane 的局部概念。只更新一个投影，其他投影会继续产生未读和提醒。

**行动项**: 为 `MarkSeen`、`mute` 等状态操作建立 twin-aware API，使用 `hdsTwins`/`MeshTwins` 同步所有投影。

### 4. 远端状态需要 grace 机制，避免瞬时断连导致列表抖动

`hdsOnceGrace = 30s` 的引入说明，当远端电脑瞬时断连后，系统不应立即把列表切到本机副本，否则用户会看到列表反复跳变。

**行动项**: 对远端“可用→不可用→可用”的状态变化增加 grace 或防抖，避免重复副本进出造成 UI 抖动。

## 预防措施

### 短期

