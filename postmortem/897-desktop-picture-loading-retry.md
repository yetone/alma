# Postmortem: 桌面端图片加载与重试问题

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-897 |
| **严重级别** | P0 - 严重（核心功能错误：图片串项目显示、图片永久失败） |
| **影响范围** | 所有使用桌面端 Markdown 本地图片、相对路径图片及远端电脑图片的用户 |
| **发生时间** | 2027-01-02 |
| **持续时间** | 同日修复（两个修复提交间隔约 6 分钟，具体引入时间未记录） |
| **修复 Commits** | 2 个 |

## 事故描述

桌面端在渲染聊天消息中的图片时出现两类严重缺陷：

**第一类：相对路径图片按字面地址缓存，导致跨项目串图。**  
多个项目的工作区各自拥有同名文件 `./chart.png` 时，由于图片缓存仅以用户写入的相对地址 `./chart.png` 作为键，第二个项目会直接命中第一个项目的缓存图片，显示错误的图片。同时在聊天的工作区信息尚未加载完成时，相对路径图片会被立即判定为“无法解析相对图片路径”，用户会看到红色报错闪烁，而正确的行为应当是显示加载中占位并等待工作区路径到达。

**第二类：一次瞬时网络故障导致图片永久失败。**  
当图片来自另一台电脑（例如远程桌面/中继连接），一次请求失败（如线路闪断、中继重连）后，该图片会一直保持“Failed to load”的失败状态，直到整个窗口关闭。失败占位展示了对方电脑的完整路径，用户只能看到红色路径，无法区分是线路问题还是文件不存在。此外，大图在慢速中继上下载超过默认的一分钟超时后被误判为失败；包含 `%20` 的路径也无法正确找到空格文件名。

这两个问题共同作用，使得图片加载功能在常见使用场景下产生数据串扰、误导性报错及永久失败，严重影响用户体验并可能造成信息泄露风险（跨项目看到他人项目的图片内容）。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2027-01-02 15:08 | 修复：远程图片一次失败后永久显示 “Failed to load”，加入自动重试、连接恢复重试、四分钟大图超时、百分号编码路径解码，并将失败占位改为文件名加 Retry | `be9fc610e` |
| 2027-01-02 15:14 | 修复：相对路径图片按字面地址缓存导致多项目串图；在文件夹未知前误报 “Cannot resolve relative image path” | `927b15f18` |

> 注：实际代码提交时间从 diff 头部信息显示为 15:08:25 和 15:14:56。此处按提交内容逻辑顺序排列：先修复重试与超时（`be9fc610e`），再修复相对路径缓存键与等待逻辑（`927b15f18`）。两个提交均在同一天完成。

## 根因分析

### 问题 1：相对路径图片缓存键仅使用用户原始输入，未包含工作区上下文

**文件**: `desktop-native/internal/app/messages_media.go`, `desktop-native/internal/app/msg_pic_again.go`, `desktop-native/internal/app/w5_media.go`

**问题**：图片缓存 `m.pics` 以图片地址字符串 `u` 直接作为键。对于相对路径图片（如 `./chart.png`），该键不包含其所属的工作区或项目信息。当两个不同项目工作区中都有 `./chart.png` 时，第二个项目的图片会直接命中第一个项目缓存，导致串图。此外，相对路径的真实文件位置取决于当前聊天线程的工作区，因此在工作区未知前无法确认唯一键。

**修复**：引入 `msgPicKey` 计算图片缓存键：如果图片地址不是相对路径，直接使用原始地址；如果是相对路径，则通过 `w5ImgRef` 解析出包含工作区完整路径的地址，以此作为缓存键。若工作区路径尚未就绪，则返回等待标记，显示加载中状态而非误报错误。

```go
// 修复前：直接使用原始地址作为缓存键
if pic := m.pics[u]; pic != nil {
    ...
}

// 修复后：先计算唯一键，并根据等待状态返回占位
key, waits := a.msgPicKey(u)
if waits {
    return &cvTeamPic{loading: true}
}
if pic := m.pics[key]; pic != nil {
    ...
}

// 新增加的缓存键计算逻辑
func (a *App) msgPicKey(u string) (key string, waits bool) {
    if !msgPicRelative(u) {
        return u, false
    }
    if p, _, ok := a.w5ImgRef(u); ok {
        return p, false
    }
    return u, a.cvThreadWorkspaceWaits()
}
```

同时新增 `msgPicRelative` 函数用于判断图片地址是否属于相对路径（排除 `data:`、`file://`、绝对路径、Windows 盘符路径）：

```go
func msgPicRelative(u string) bool {
    return !strings.HasPrefix(u, "data:") && msgLocalImage(u) && !strings.HasPrefix(u, "file://") &&
        !strings.HasPrefix(u, "/") && !filepath.IsAbs(u) && !(len(u) > 2 && u[1] == ':' && (u[2] == '/' || u[2] == '\\'))
}
```

### 问题 2：工作区信息未就绪时相对路径图片被立即判定为无法解析

**文件**: `desktop-native/internal/app/w5_media.go`, `desktop-native/internal/app/chatview_title.go`, `desktop-native/internal/app/msg_pic_again.go`

**问题**：之前的 `w5ImgRef` 在找不到工作区路径时直接返回错误信息 `"Cannot resolve relative image path: " + u`。这导致在聊天工作区信息尚未从服务端加载完成时，所有相对路径图片立即显示红色错误，而不是等待工作区信息到达后再解析。

**修复**：将 `w5ImgRef` 的返回值从 `(resolved string, local bool, errMsg string)` 改为 `(resolved string, local, ok bool)`。当工作区路径为空时，返回 `ok=false`，而不是错误消息。调用方通过 `cvThreadWorkspaceWaits` 判断工作区是否仍在加载中，若是则显示加载占位。

```go
// 修复前：工作区为空时返回错误消息
func (a *App) w5ImgRef(u string) (resolved string, local bool, errMsg string) {
    ...
    if ws == "" {
        return u, true, "Cannot resolve relative image path: " + u
    }
    ...
}

// 修复后：工作区为空时返回 ok=false，由调用方决定等待
func (a *App) w5ImgRef(u string) (resolved string, local, ok bool) {
    ...
    if ws == "" {
        return u, true, false
    }
    ...
}
```

新增 `cvThreadWorkspaceWaits`，用于检测当前聊天的工作区路径是否还在加载中：

```go
func (a *App) cvThreadWorkspaceWaits() bool {
    if a.client == nil || a.cvThreadWorkspace() != nil {
        return false
    }
    id := cvThreadWorkspaceID(a.threadByID(a.current))
    w := a.cv.ws[id]
    return id != "" && w != nil && !w.loaded
}
```

### 问题 3：单次请求失败被永久缓存，缺少自动重试与连接恢复触发

**文件**: `desktop-native/internal/app/app.go`, `desktop-native/internal/app/messages_media.go`, `desktop-native/internal/app/msg_pic_again.go`

**问题**：在 `msgPic` 中，图片获取函数 `msgFetchImage` 只执行一次。一旦因线路抖动、中继重连等原因失败，错误状态会立即被写入缓存，并且后续没有自动重试机制。只有在用户手动点击 Retry 或者重新打开窗口才会再次请求。同时，即使 WebSocket 重新连接成功，之前失败的图片也不会自动刷新。

**修复**：引入 `msgFetchImageAgain` 包装函数，对可重试的“线路故障”类错误自动重试至多两次（间隔可配置，默认 1 秒和 3 秒）。同时在 `Connect` 的 `OnConnect` 回调中调用 `msgPicsReconnected`，清除所有失败图片的缓存，下次渲染时自动重新请求。

```go
// 修复前：单次请求失败，错误直接进入缓存
func() ([]byte, error) { return msgFetchImage(ctx, client, u, ws) },

// 修复后：自动重试线路故障
func() ([]byte, error) { return msgFetchImageAgain(ctx, client, u, ws) },

// msgFetchImageAgain 重试逻辑
func msgFetchImageAgain(ctx context.Context, client *api.Client, u, ws string) ([]byte, error) {
    for i := 0; ; i++ {
        b, err := msgFetchImage(ctx, client, u, ws)
        if err == nil || i >= len(msgPicWaits) || !msgPicLineFault(err) {
            return b, err
        }
        select {
        case <-ctx.Done():
            return nil, err
        case <-time.After(msgPicWaits[i]):
        }
    }
}
```

`msgPicLineFault` 识别哪些错误属于可重试的线路故障（5xx、请求超时、429、网络无响应、`io.ErrUnexpectedEOF`），而 404、400 等确定性错误不重试。

连接恢复时清除失败缓存：

```go
// app.go - OnConnect 回调中新增
a.msgPicsReconnected()

// msgPicsReconnected 清除失败图片，等待下一次渲染重新拉取
func (a *App) msgPicsReconnected() {
    m := &a.msgState().media
    for u, pic := range m.pics {
        if pic.failed {
            delete(m.pics, u)
        }
    }
}
```

### 问题 4：远端大图下载超时过短，被过早判定为失败

**文件**: `desktop-native/internal/api/artifacts.go`, `desktop-native/internal/app/messages_media.go`

**问题**：对于来自另一台电脑的图片，`msgFetchImage` 调用 `client.ArtFetchBytes` 获取图片数据。`ArtFetchBytes` 使用 `http.Client` 的默认超时（通常约 1 分钟）。当图片较大且通过慢速中继传输时，请求会在数据尚未传完时被超时中断，进而被标记为永久失败。

**修复**：在 API 层新增 `ArtFetchBytesWithin` 函数，允许调用方指定独立的超时时间。为图片获取定义 `msgPicPatience = 4 * time.Minute`，并将所有远端图片获取切换到该函数，确保大图有足够时间完成下载。

```go
// 新增：允许自定义超时的获取函数
func (c *Client) ArtFetchBytesWithin(ctx context.Context, u string, limit int64, d time.Duration) ([]byte, error) {
    h := *c.HTTP
    h.Timeout = d
    return artFetchBytes(ctx, c, &h, u, limit)
}

// 修复前：远程图片使用默认 HTTP 超时
return client.ArtFetchBytes(ctx, rcAbsURL(client, path), 64<<20)

// 修复后：远程图片使用 4 分钟超时
return client.ArtFetchBytesWithin(ctx, rcAbsURL(client, path), 64<<20, msgPicPatience)
```

同时新增常量 `msgPicPatience`：

```go
// msgPicPatience is how long one picture from another computer may take
const msgPicPatience = 4 * time.Minute
```

### 问题 5：百分号编码路径（%20）未被正确处理，空格文件名无法加载

**文件**: `desktop-native/internal/app/messages_media.go`, `desktop-native/internal/app/msg_pic_again.go`

**问题**：Markdown 图片地址中空格通常被写为 `%20`，例如 `C:/Users/Li%20Lei/a%20b.png`。旧逻辑仅在 `file://` 路径上执行了一次 `url.PathUnescape`，对于其他本地路径或远程路径未做解码。而真实文件名可能包含空格，导致读取 `C:/Users/Li%20Lei/a%20b.png` 时找不到文件，图片失败。但反向情况是文件名本身就包含 `%` 字符（如 `50%.png`），解码会将其错误地变为 `50%.png`，因此不能简单全部解码。

**修复**：先按原始路径尝试读取；如果返回“文件不存在”（`msgPicMissing` 为真），再用 `msgPathPlain` 解码成无 `%` 编码的“明文”路径再尝试一次。这样既能正确处理 `%20` 表示空格的情况，又能保留真实文件名中的 `%` 字符。

```go
// 修复前：仅对 file:// 路径一次性解码
path := strings.TrimPrefix(u, "file://")
if p, err := url.PathUnescape(path); err == nil {
    path = p
}
...
return os.ReadFile(path)

// 修复后：先尝试原始路径，若不存在再尝试解码的明文路径
path := strings.TrimPrefix(u, "file://")
plain := msgPathPlain(path)
if plain != "" {
    b, err := msgReadImageFile(ctx, client, path, ws)
    if !msgPicMissing(err) {
        return b, err
    }
    path = plain
}
return msgReadImageFile(ctx, client, path, ws)

// msgPathPlain 返回解码后的路径，若不含 % 或解码失败则返回 ""
func msgPathPlain(path string) string {
    if !strings.Contains(path, "%") {
        return ""
    }
    p, err := url.PathUnescape(path)
    if err != nil || p == path {
        return ""
    }
    return p
}
```

### 问题 6：失败占位 UI 暴露完整路径，且 Retry 按钮在无效场景下错误显示

**文件**: `desktop-native/internal/app/messages_media.go`, `desktop-native/internal/app/msg_pic_again.go`

**问题**：图片加载失败时，旧 UI 直接在红色背景行中显示图片的完整地址。该地址通常是另一台电脑上的完整路径（如 `C:/Users/someone/work/preview.png`），对用户来说过长且可能包含隐私信息。同时 Retry 按钮始终显示；但对于相对路径且工作区未知的情况，继续重试没有意义，还会重复触发“无法解析相对图片路径”的错误。

**修复**：将失败占位 UI 抽取为 `msgPicFailed` 函数。显示文件名（而非完整路径），完整路径放在 Tooltip 中。同时增加判断：如果 `w5ImgRef` 返回 `ok=false`（即相对路径但工作区未知），则不显示 Retry 按钮，因为此时重试必然会失败。

```go
// 修复前：直接显示完整地址
ui.Row(c).Padding(3.25, 6.5).Radius(radiusMd).Background(p.Destructive.Alpha(.1)).Children(func() {
    ui.Text(c, i18n.T("errors.mediaFailed", "Failed to load: {{url}}", "url", u)).FontSize(textSm).LineHeight(lhSm).TextColor(p.Destructive).MaxLines(1)
})

// 修复后：调用 msgPicFailed 显示文件名 + Tooltip + 条件 Retry
a.msgPicFailed(c, p, u, msgImageName(u, filename))

// msgPicFailed 中条件显示 Retry
if _, _, ok := a.w5ImgRef(u); !ok {
    return  // 工作区未知，不显示 Retry
}
if mgBtn(c.Key("pic-retry"), p, btnOpt{V: btnGhost, Sm: true, Label: i18n.T("common.retry", "Retry")}).Clicked() {
    a.msgPicRetry(u)
}
```

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `be9fc610e` | 修复远程图片一次失败后永久显示 “Failed to load”：加入线路故障自动重试、连接恢复重试、4 分钟大图超时、百分号编码路径解码、失败 UI 显示文件名 + Tooltip + Retry |
| `927b15f18` | 修复相对路径图片缓存键未包含工作区上下文导致跨项目串图；在文件夹信息未知前误报 “Cannot resolve relative image path” |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **数据串扰** | 严重 | 多个项目使用相同相对路径 `./chart.png` 时，后打开的项目显示前一个项目的图片 |
| **误导性错误** | 严重 | 工作区信息尚未加载完成时，相对路径图片立即显示 “Cannot resolve relative image path”，而后又可能成功加载 |
| **永久失败** | 严重 | 远程图片因一次线路抖动失败后，在窗口关闭前一直保持失败状态，无法自动恢复 |
| **超时误判** | 高 | 大图通过慢速中继下载超过默认 1 分钟超时被误判为失败 |
| **路径解码错误** | 高 | 包含空格或 `%` 的文件路径无法正确加载 |
| **隐私暴露** | 中 | 失败占位显示对方电脑的完整路径，可能泄露目录结构与用户信息 |
| **无效操作** | 中 | 工作区未知时 Retry 按钮仍然显示，点击后重复失败 |

## 经验教训

### 1. 缓存键必须包含完整的资源解析上下文，而非仅用户输入

使用用户输入的原始字符串作为缓存键，当同一输入在不同上下文（如不同工作区、不同项目）下对应不同资源时，必然产生冲突。相对路径必须解析为包含工作区完整路径的“规范化”地址后作为缓存键。若上下文尚未就绪，应等待而非使用可能冲突的临时键。

**行动项**: 审查所有以用户输入直接作为缓存键的代码路径，确保键包含足够的上下文信息；在无法确定完整上下文时，延迟缓存操作或使用唯一占位符。

### 2. 区分瞬时故障与确定性故障，选择合适的重试策略

网络请求中的 `5xx`、超时、连接重置等瞬时故障可通过重试解决；而 `404`、`400` 等确定性错误重试不会改变结果。无限期的失败状态是糟糕的用户体验，应该在连接恢复、应用重连时自动清除失败缓存并重新尝试。

**行动项**: 建立统一的网络请求重试规范：仅对可恢复错误自动重试，对确定性错误立即失败；在连接恢复事件中触发失败资源的重试。

### 3. 超时时间应与资源特性和传输介质匹配

统一使用默认 HTTP 客户端超时无法适应大文件、慢速中继等场景。对于可能耗时较长的资源（如大图片、视频），应提供独立的、可配置的超时参数，避免误判。

**行动项**: 对资源下载类操作，根据文件大小上限和网络条件设置合理的超时时间，并将超时参数集中管理，避免默认值假设。

### 4. 路径解析需要处理多种编码与反例情况

URL 中的 `%20` 可能表示空格，但真实文件名也可能包含 `%` 字符。简单的一次性解码或完全不解码都会导致错误。采用“先按原样尝试，失败后再尝试解码”的 fallback 策略，兼顾两种可能性。

**行动项**: 统一实现路径解析辅助函数，覆盖编码解码的边界情况，并编写对应测试。

### 5. 错误 UI 应显示用户可识别的信息，避免暴露内部路径

失败占位显示完整路径（尤其对方电脑路径）既不友好也不安全。应显示文件名或简短描述，将完整地址放入 Tooltip 或详情中，并在操作按钮无意义时隐藏。

**行动项**: 制定错误信息展示规范：默认显示简短标识，完整技术信息可折叠或放入提示；操作按钮仅在能产生有效结果时出现。

## 预防措施

### 短期

- [ ] 为相对路径图片增加跨工作区隔离的单元测试，覆盖多项目同名文件、工作区延迟加载、工作区缺失等场景
- [ ] 为网络请求重试逻辑添加测试，覆盖 5xx、429、超时、连接重置、404 等各类错误
- [ ] 审查所有远程图片加载的超时设置，将大文件下载切换到 `ArtFetchBytesWithin`
- [ ] 添加路径百分号编码/解码的回归测试
- [ ] 在 UI 测试中验证失败占位仅显示文件名，不显示完整路径

### 长期

- [ ] 重构图片缓存系统，使用结构化上下文（如工作区 ID + 解析后路径）作为缓存键，从架构上避免类似碰撞
- [ ] 实现统一的网络请求重试与超时管理模块，集中配置各类资源的重试策略与超时时间
- [ ] 在 WebSocket 重连、应用恢复时自动触发所有失败资源的刷新，而非仅图片
- [ ] 增加 E2E 测试覆盖：多项目切换、远端图片线路抖动、慢速中继大图、`%20` 路径加载

## 相关文档

- `desktop-native/internal/app/messages_media.go` - 图片获取核心逻辑：缓存键、本地/远程读取、失败 UI 分支
- `desktop-native/internal/app/msg_pic_again.go` - 重试、缓存键、路径解码、失败占位 UI
- `desktop-native/internal/app/msg_pic_again_test.go` - 重试、缓存键、路径解码、失败 UI 的单元测试
- `desktop-native/internal/app/w5_media.go` - Markdown 图片地址解析与工作区上下文获取
- `desktop-native/internal/app/chatview_title.go` - 工作区 ID 提取逻辑，用于确定当前线程的工作区
- `desktop-native/internal/app/cv_video.go` - 视频源解析，适配 `w5ImgRef` 新签名
- `desktop-native/internal/api/artifacts.go` - 新增支持自定义超时的 `ArtFetchBytesWithin`
- `desktop-native/internal/app/app.go` - WebSocket 连接恢复时触发失败图片重试
- `desktop-native/internal/app/e2e_w5_test.go` - E2E 测试更新：等待缺失图片的行出现，校验文件名
- `desktop-native/internal/app/rc_host.go` - 远程宿主相关文件读取辅助