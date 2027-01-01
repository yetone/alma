# Postmortem: 跨计算机聊天列表同步问题

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-869 |
| **严重级别** | P1 - 高 (跨计算机聊天功能严重不一致/数据可读性问题) |
| **影响范围** | 所有在本机列表中查看另一台通过 Herdr 连接或配对的电脑上聊天记录的用户；涉及桌面端、手机端、Herdr 服务端 |
| **发生时间** | 远机聊天列表功能引入后持续存在，2027-01-01 完成修复 |
| **持续时间** | 长期存在；两个修复提交在同一天同一分钟内完成 |
| **修复 Commits** | 2 个 |

## 事故描述

当用户在本机的聊天列表中查看一台连接在 Herdr Core 上的另一台电脑（例如另一台 Mac）上的聊天时，本机界面展示的聊天与那台电脑本身打开该聊天时存在严重不一致：

- **功能缺失**：本机列表中无法执行 rewind（回退）、branch（分支）、archive（归档）、sleep（休眠）等操作。
- **错误的技能与模型**：斜杠菜单中显示的是本机 Alma 的技能和模型，而不是聊天所属电脑上的。
- **文件卡片无预览**：文件卡片无法显示预览，且如果两台电脑存在相同路径的文件，会错误地打开本机文件。
- **Dock 只读**：Dock 面板只是一个只读文件列表，无法打开、编辑或使用该电脑上的文件。
- **状态与元数据不一致**：聊天的状态、标题、账户、调度消息可能与本机记录不同，甚至出现另一台电脑上已完成的 Claude 聊天在本机没有完成点或通知。
- **Outputs 面板遗漏**：Outputs 面板缺少回复中链接或发送的文件，折叠步骤中的图片缺失，“Past chats”中没有远机归档的聊天。
- **本地链接错误**：localhost 链接打开的是本机端口，而不是聊天所属电脑的端口。
- **新建聊天环境错误**：在远机新建聊天时，没有账户、模型、工作树的选择。

该问题导致跨计算机协作时用户无法信任本机列表中的信息，可能基于错误的文件、模型或状态采取行动，属于高严重级别。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2027-01-01 16:19:25 +0800 | fix(server): the computer a chat runs on answers for it, in every list it is shown in | `4b4551a2e` |
| 2027-01-01 16:19:25 +0800 | fix(desktop-native): a chat on another computer does the same in this computer's list as after switching to it | `730a44bc7` |

> 两个提交几乎同时完成，分别对应服务端代理架构和桌面端统一路由。

## 根因分析

### 核心问题：功能实现假设“聊天位于本机”

桌面端与服务端的功能均是围绕“聊天在本机”这一假设编写的。当用户在另一台电脑上打开聊天时，所有请求都发送到本机 Alma；本机 Alma 查看本机磁盘和记录，因此产生错误的响应。对于通过 Herdr 连接的机器，本机更是无法进入远程 Alma，只能退化为只读或错误行为。

### 问题 1: 桌面端散落的“远程”判断只覆盖配对电脑，不覆盖 Herdr 连接的机器

**文件**: `desktop-native/internal/app/artifacts_dock.go`、`hd_art.go`、`gw_state.go`

**问题**：多个模块使用 `sel.Remote` 或 `sel.Machine` 来判断聊天是否位于其他电脑。`sel.Remote` 仅当用户切换到另一台配对电脑时为真；对于通过 Herdr Core 连接的机器（`hc machine add`），`sel.Remote` 为假，`sel.Machine` 有值但仍无法获得正确的客户端。因此这些聊天被当成本机聊天或只读文件列表处理，导致功能缺失或错误打开本机文件。

```go
// 问题代码 - artifacts_dock.go
if s.hd && cl == nil {
    if sel := a.hdcSelection(); sel != nil && sel.Remote {
        var err error
        cl, err = a.artHdClient(s, sel)
        if err != nil || cl == nil {
            return false
        }
    }
}
```

```go
// 问题代码 - hd_art.go
func (a *App) hdcSide() rcSide {
    sel := a.hdcSelection()
    if sel != nil && sel.Machine != "" {
        // Another machine's pane: no way there, rather than this
        // computer's file of the same path.
        return rcSide{remote: true, host: sel.HostID + "/" + sel.Machine, name: sel.Machine}
    }
    if sel == nil || !sel.Remote {
        return a.rcSide()
    }
    sd := rcSide{remote: true, host: sel.HostID, name: sel.HostName}
    if s := a.artS(); s.hd {
        sd.cl, _ = a.artHdClient(s, sel)
    }
    return sd
}
```

**修复**：引入统一的 `sel.far()` 判断，覆盖“配对远机”和“Herdr 连接的机器”两种到达路径。所有需要询问聊天所属电脑的地方改为使用 `a.artHdClient` 获取客户端，不再散落地判断 `sel.Remote` 或 `sel.Machine`。

```go
// 修复代码 - artifacts_dock.go
if s.hd && cl == nil {
    if sel := a.hdcSelection(); sel.far() {
        var err error
        cl, err = a.artHdClient(s, sel)
        if err != nil || cl == nil || s.hdFarNone(sel) {
            return false
        }
    }
}
```

```go
// 修复代码 - hd_art.go
func (a *App) hdcSide() rcSide {
    sel := a.hdcSelection()
    if !sel.far() {
        return a.rcSide()
    }
    s := a.artSFor(true)
    cl, _ := a.artHdClient(s, sel)
    return a.hdcSideOf(s, sel, cl)
}
```

### 问题 2: 服务端 API 完全由本机 Alma 作答，没有向聊天所属电脑的 Alma 转发

**文件**: `server-go/internal/herdr/archive_routes.go`、`archive_search.go`、`chat.go`、`health.go`

**问题**：所有 `/api/herdr` 路由都只读取本机 `Runtime` 中的数据。当聊天属于另一台电脑时，本机没有其归档、搜索、调度、账户等正确信息。例如归档列表只返回 `rt.PastChats()`，搜索引擎只检索本机档案，健康检查也没有告知远机 Alma 本机可以代为回答。结果就是本机列表中远机聊天缺少归档、搜索、完成状态等。

```go
// 问题代码 - archive_routes.go
for _, c := range rt.PastChats() {
    chats = append(chats, c)
}
```

```go
// 问题代码 - archive_search.go
hits, cut := rt.SearchArchive(ctx, chats, query)
out := make([]any, 0, len(hits))
for _, h := range hits {
    out = append(out, obj("id", h.ID, "snippet", h.Snippet))
}
```

**修复**：服务端在回答前根据路由表 `farroutes.go` 判断该路由应由聊天所属电脑回答。对于归档列表与搜索，本机结果与远机结果合并返回；健康检查增加 `"far": 1` 标记，供远机 Alma 识别新旧版本；聊天页面在检测到远机 pane 时使用远机 transcript 的 home。

```go
// 修复代码 - archive_routes.go
for _, c := range rt.PastChats() {
    chats = append(chats, c)
}
chats = append(chats, rt.farArchives(r)...)
```

```go
// 修复代码 - archive_search.go
var farHits []any
var farCut bool
var far sync.WaitGroup
if r.Header.Get(farAsker) == "" {
    far.Go(func() { farHits, farCut = rt.farArchiveSearch(r.Context(), query, ids, given) })
}
hits, cut := rt.SearchArchive(ctx, chats, query)
far.Wait()
out := make([]any, 0, len(hits)+len(farHits))
for _, h := range hits {
    out = append(out, obj("id", h.ID, "snippet", h.Snippet))
}
out, cut = append(out, farHits...), cut || farCut
```

```go
// 修复代码 - health.go
o.Set("far", 1)
```

```go
// 修复代码 - chat.go
if s.Runtime != nil && s.Runtime.farPane(q["pane"]) && s.Runtime.Transcripts != nil {
    h = s.Runtime.Transcripts.HomeFor(q["pane"])
}
```

### 问题 3: 远机请求错误信息丢失机器可读的错误码，客户端无法区分失败原因

**文件**: `desktop-native/internal/api/artifacts.go`、`client.go`

**问题**：`ArtFetchBytes` 在非 2xx 响应时只返回 HTTP 状态码或简单的 `error` 字符串，丢失了服务端返回的错误码。`parseAPIError` 在错误体为纯字符串时不解析 `code` 字段。因此远端 Alma 返回的结构化错误无法被客户端正确识别，可能导致无法区分“文件不存在”和“Alma 版本过旧不支持该路由”。

```go
// 问题代码 - artifacts.go
msg := resp.Status
data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
var e struct {
    Error string `json:"error"`
}
if json.Unmarshal(data, &e) == nil && e.Error != "" {
    msg = e.Error
}
return nil, &Error{Status: resp.StatusCode, Message: msg}
```

```go
// 问题代码 - client.go
func parseAPIError(data []byte) (msg, code string) {
    var e struct {
        Error json.RawMessage `json:"error"`
    }
    if json.Unmarshal(data, &e) == nil && len(e.Error) > 0 {
        var s string
        if json.Unmarshal(e.Error, &s) == nil && s != "" {
            return s, ""
        }
        ...
```

**修复**：`ArtFetchBytes` 调用 `parseAPIError` 并保留错误码；`parseAPIError` 即便在错误体为纯字符串时也尝试解析旁边的 `code` 字段，使调用方能够获得机器可读的错误码。

```go
// 修复代码 - artifacts.go
msg, code := resp.Status, ""
data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
var e struct {
    Error json.RawMessage `json:"error"`
}
if json.Unmarshal(data, &e) == nil && len(e.Error) > 0 {
    msg, code = parseAPIError(data)
}
return nil, &Error{Status: resp.StatusCode, Message: msg, Code: code}
```

```go
// 修复代码 - client.go
func parseAPIError(data []byte) (msg, code string) {
    var e struct {
        Error json.RawMessage `json:"error"`
        Code  json.RawMessage `json:"code"` // beside a plain error
    }
    if json.Unmarshal(data, &e) == nil && len(e.Error) > 0 {
        var s string
        if json.Unmarshal(e.Error, &s) == nil && s != "" {
            _ = json.Unmarshal(e.Code, &code)
            return s, code
        }
        ...
```

### 问题 4: 输出面板与浏览器会话沿用本机上下文，未跟随聊天所属电脑

**文件**: `desktop-native/internal/app/dock_agents.go`、`bp_state.go`、`app.go`

**问题**：`artOutputs` 和 `hdcOutputs` 被调用时没有携带“远机”相关的标志，导致输出面板无法区分本机文件与远机文件；浏览器会话（`bpEnsureView`）使用 `a.rc.host` 作为远机地址，这只在切换到配对电脑时有效，对于 Herdr 连接的机器会连接到错误的主机。App 结构体中也缺少专门跟踪远机文件状态的字段。

```go
// 问题代码 - dock_agents.go
_, tasks = a.artOutputs(s, cur, ts.data.Messages)
...
_, tasks = a.hdcOutputs(ps, herdr.WithCommandEchoes(st.Items, st.Queued, ps.echoes))
```

```go
// 问题代码 - bp_state.go
if a.rcRemote() {
    name = rcNetSessionName(a.rc.host, envID) // rc_net.go: through that computer
}
...
if a.rcRemote() {
    remote = a.rc.host
}
```

**修复**：输出面板的函数增加标志参数（示例调用传 `false`，远机场景由新状态 `outThere` 区分）；浏览器会话使用统一的 `a.rcComputer()` 获取远机主机名；App 增加 `outThere outThereSt` 字段集中管理远机文件信息。

```go
// 修复代码 - dock_agents.go
_, tasks = a.artOutputs(s, cur, ts.data.Messages, false)
...
_, tasks = a.hdcOutputs(ps, herdr.WithCommandEchoes(st.Items, st.Queued, ps.echoes), false)
```

```go
// 修复代码 - bp_state.go
if a.rcRemote() {
    name = rcNetSessionName(a.rcComputer(), envID) // rc_net.go: through that computer
}
...
if a.rcRemote() {
    remote = a.rcComputer()
}
```

```go
// 修复代码 - app.go
client     *api.Client
swarmBell  hdcBell    // hdc_swarm.go: rung on swarm_changed
outThere   outThereSt // out_there.go
```

## 引起事故的 Commits

| 问题 | 根因 |
|------|------|
| 原始远机聊天列表功能设计 | 功能按“聊天位于本机”假设实现，未统一远机路由 |
| 桌面端 `sel.Remote` / `sel.Machine` 分散判断 | 未覆盖 Herdr 连接机器的场景 |
| 服务端路由无远机转发表 | 每条路由自行决定是否支持远机，缺漏无测试约束 |

> 本次事故为长期架构缺陷，非某一次引入的新增 bug。修复提交为上述两个。

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `4b4551a2e` | fix(server): the computer a chat runs on answers for it, in every list it is shown in |
| `730a44bc7` | fix(desktop-native): a chat on another computer does the same in this computer's list as after switching to it |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **功能缺失** | 高 | 远机聊天无法 rewind、branch、archive、sleep；新建聊天缺少账户/模型/工作树选择 |
| **错误数据展示** | 高 | 状态、标题、账户、调度消息与本机记录不一致；完成状态/通知缺失 |
| **文件误操作风险** | 高 | 相同路径的文件打开为本机文件，可能导致用户修改错误文件 |
| **只读限制** | 中 | Dock 面板仅显示只读文件列表，无法编辑远机文件 |
| **信息遗漏** | 中 | Outputs 面板缺少远机文件，折叠步骤图片缺失，“Past chats”未计入远机归档 |
| **网络连接错误** | 低 | localhost 链接打开本机端口而非远机端口 |

## 经验教训

### 1. 当同一事物有两种到达路径时，功能代码不应感知路径差异

此前每个功能都需要自行判断聊天是否在远机，导致一处遗漏就产生一类故障。修复将所有路径选择收口到 `sel.far()` 和 `a.artHdClient`，服务端则用 `farroutes.go` 路由表。任何新功能不需要关心聊天位于何处。

**行动项**: 将“如何判断聊天属于哪台电脑”集中到一个模块，并通过 lint 或代码评审禁止在业务功能中直接使用 `sel.Remote`。

### 2. 路由表必须由测试强制覆盖，不能靠开发者记忆

服务端修复新增了 `TestFarRulesCoverEveryRoute`，该测试会在任何 `/api/herdr` 路由缺少 `farroutes.go` 规则时失败。这从流程上杜绝了新路由默认本机作答的问题。

**行动项**: 为所有跨模块的路由决策建立类似测试，确保新增路由必须显式声明其归属。

### 3. 错误信息必须保留机器可读的错误码，不能退化为纯人类可读字符串

`parseAPIError` 之前对纯字符串错误直接返回空 code，导致远端 Alma 返回的结构化错误在客户端丢失。这在涉及服务版本兼容和远端能力探测时尤其危险。

**行动项**: 统一 API 错误结构，要求所有错误返回 `code` 字段；客户端解析器必须始终保留并传递 code。

## 预防措施

### 短期

- [ ] 全量审查桌面端代码，将 `sel.Remote` 替换为 `sel.far()`/`sel.computer()`
- [ ] 为桌面端添加 `sel.far()` 的 lint 规则，禁止在业务逻辑中直接使用 `sel.Remote`
- [ ] 在 CI 中运行 `TestFarRulesCoverEveryRoute`，确保新路由有远机归属规则
- [ ] 为文件卡片、预览、Outputs 面板、浏览器会话补充远机集成测试

### 长期

- [ ] 重构 App 结构，将客户端解析逻辑全部收敛到 `a.artHdClient`，禁止业务代码自行构造远机客户端
- [ ] 建立 Alma 间代理的超时与幂等写入规范，避免远机不可达时出现重复操作或数据不一致
- [ ] 完善降级路径：对 Windows、无 Alma、旧版 Alma 的远机行为提供文档和自动化测试
- [ ] 建立跨计算机聊天的 E2E 测试矩阵，覆盖配对连接与 Herdr 连接两种方式

## 相关文档

- `docs/far-computers.md` - 远机聊天架构说明与路由规则
- `postmortem/867-the-same-chat-was-less-in-this-computers-list.md` - 相关历史事故（内部编号 867）
- `server-go/internal/herdr/farroutes.go` - 服务端远机路由决策表
- `server-go/internal/herdr/faralma.go` - 请求远机 Alma 的实现
- `desktop-native/internal/app/hd_far.go` - 桌面端统一的远机客户端获取入口
- `desktop-native/internal/app/out_there.go` - Outputs 面板远机文件状态
- `desktop-native/internal/api/artifacts.go` - 文件获取与错误解析
- `desktop-native/internal/api/client.go` - API 错误码解析
- `server-go/internal/herdr/farstate.go` - 远机聊天元数据状态同步
- `server-go/internal/herdr/farmerge.go` - 远机列表合并逻辑