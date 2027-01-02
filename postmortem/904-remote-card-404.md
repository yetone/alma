# Postmortem: 远程卡片图片与文件404

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-904 |
| **严重级别** | P1 - 高（核心功能不可用，并存在一定数据读取与安全风险） |
| **影响范围** | 桌面端查看另一台电脑（已配对电脑，或 hc 网络中的机器）上智能体发送的 HTML 卡片、点击回复中命名文件卡片的用户；手机端查看 hc 网络远端机器上智能体发送的 HTML 卡片的用户 |
| **发生时间** | 2027-01-02 16:46 ~ 16:55 |
| **持续时间** | 约 9 分钟（修复提交窗口） |
| **修复 Commits** | 3 个 |

## 事故描述

当用户查看另一台计算机上的智能体生成的 HTML 卡片时，卡片的图片、打开、分享、保存等操作把请求发到了只能承载 herdr 路由的代理上，而不是卡片实际所属的 Alma 服务。这些 `/api/cards/*` 请求被代理以 HTTP 404 应答。与此同时，桌面端对智能体回复中仅提及、但并未通过 `alma send` 发送的文件卡片，也错误地请求了 `/api/herdr/sent`。该接口只包含 `alma send` 实际发送过的文件，因此对“仅被回复命名”的文件返回 HTTP 404。

服务端还存在同一类根因问题：手机端请求 `/api/cards/herdr/asset` 时，服务端在自身磁盘上通过 `VerifySentFile` 查找远程 hc 机器窗格的文件。远端文件在本机不存在时返回 404；如果两台机器恰好有相同路径，则可能读取到错误的本地文件。分享流程也使用同一检查，可能把本机文件误当作远端文件发布出去。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2027-01-02 16:46:04 | fix(desktop-native): 修复跨计算机卡片的图片显示，以及卡片按钮访问目标计算机 | `d8bf8834d` |
| 2027-01-02 16:54:02 | fix(desktop-native): 修复另一台电脑智能体回复中仅命名的文件卡片点击后返回 HTTP 404 | `0eadc0ba2` |
| 2027-01-02 16:55:04 | fix(server): 修复来自另一台 hc 机器智能体的卡片在手机上无法显示图片 | `4370c9b2f` |

## 根因分析

### 问题 1: 跨机卡片 API 调用错误地经过 herdr 代理，导致 404 与令牌暴露

**文件**: `desktop-native/internal/api/cards.go`、`desktop-native/internal/app/bp_card_frame.go`、`desktop-native/internal/app/hdc_widget.go`

**问题**：

卡片的元数据 `bpgCardMeta` 过去保存 `herdrBase` 和 `herdrHTTP`，并通过 `CardHTTPDo` 直接向该 base 拼接 `/api/cards/preview`、`/api/cards/share` 等卡片接口。但该 base 是 herdr 代理地址，只能承载 herdr 自己的路由；`/api/cards/*` 不属于 herdr 路由，因此代理返回 404。

更严重的是，预览返回的地址会与 `herdrBase` 拼接，生成带有远程 Alma 完整令牌的 URL，泄漏给页面或浏览器。

```go
// 问题代码
type bpgCardMeta struct {
	version   int
	herdrPane string
	herdrPath string
	herdrBase string
	herdrHTTP *http.Client
	seamless  bool
}
```

```go
// 问题代码
func CardHTTPDo(ctx context.Context, base string, hc *http.Client, method, path string, body, out any) error {
	if hc == nil {
		hc = http.DefaultClient
	}
	...
	u := strings.TrimRight(base, "/") + path
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	...
}
```

**修复**：

`bpgCardMeta` 现在保存资源所属的 Alma 客户端 `owner`，以及 `far`、`computer` 标记。所有卡片操作通过 `cardClient(meta)` 选择正确的 Alma 服务，而不是手工拼 base。远端打开卡片时使用 `ExportCard` 将完整卡片导出为单个文件，避免生成携带令牌的 URL。`CardHTTPDo` 被删除。

```go
// 修复代码
func (a *App) cardClient(meta bpgCardMeta) (*api.Client, error) {
	switch {
	case meta.far && meta.owner == nil:
		return nil, cardNoWay(meta.computer)
	case meta.far:
		return meta.owner, nil
	case a.client == nil:
		return nil, errors.New("server unavailable")
	}
	return a.client, nil
}
```

```go
// 修复代码
func (c *Client) ExportCard(ctx context.Context, req CardShareReq) ([]byte, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+"/api/cards/export", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	h := *c.HTTP
	h.Timeout = 0
	resp, err := h.Do(r)
	...
}
```

### 问题 2: 文件卡片误用 `/api/herdr/sent`，而该接口只包含 `alma send` 发送的文件

**文件**: `desktop-native/internal/app/hdc_filecards.go`、`desktop-native/internal/app/hd_art.go`

**问题**：

`hdcReplyFile` 在 far/remote 场景下，只要 `hdcSentURL(sel, abs)` 非空，就调用 `hdcSentOpen` 下载并打开文件。`hdcSentOpen` 内部通过 `/api/herdr/sent` 获取文件。但 `/api/herdr/sent` 只包含 `alma send` 主动发送的文件；智能体只是在回复文本中写出路径、并未发送的文件，不在此接口里，因此固定请求会返回 HTTP 404。

```go
// 问题代码
open := func() {
	if webFileUI {
		a.webDownloadPath(a.hdcSide(), abs)
		return
	}
	if mygo.App.IsReady() {
		if far && hdcSentURL(sel, abs) != "" {
			a.hdcSentOpen(sel, abs, false)
			return
		}
		_ = a.sideOpenPath(a.hdcSide(), abs)
	}
}
```

**修复**：

不再对回复文件卡片走 `/api/herdr/sent` 下载路径，而是像页面中的链接一样，通过 `sideOpenPath` / `sideReveal` 从文件所在计算机打开。上下文选择改为 `hdcSideFor(sel)`，以处理当前选中的远端侧。

```go
// 修复代码
open := func() {
	if webFileUI {
		a.webDownloadPath(a.hdcSideFor(sel), abs)
		return
	}
	if rcShell.ready() {
		_ = a.sideOpenPath(a.hdcSideFor(sel), abs)
	}
}
reveal := func() {
	if rcShell.ready() {
		a.sideReveal(a.hdcSideFor(sel), abs)
	}
}
```

同时，`hdcSide` 被拆分为基于具体选择的方法：

```go
// 修复代码
func (a *App) hdcSide() rcSide { return a.hdcSideFor(a.hdcSelection()) }

func (a *App) hdcSideFor(sel *hdcSel) rcSide {
	if !sel.far() {
		return a.rcSide()
	}
	...
}
```

### 问题 3: 服务端在远程 hc 机器窗格上误读了本机磁盘

**文件**: `server-go/internal/herdr/sent.go`、`server-go/internal/cards/routes.go`

**问题**：

`VerifySentFile` 在确认文件由窗格智能体发送后，直接在服务端本机 `os.Stat(p)`。对于智能体运行在另一台 hc 机器上的窗格，文件并不在服务端本机磁盘中。结果是：

- 本机没有该文件：返回 404。
- 本机恰好有相同路径：读取到错误的本机文件。
- 分享流程也走同一检查，可能把本机同名文件误发布出去。

```go
// 问题代码
func (s *Service) VerifySentFile(ctx context.Context, pane, rawPath string) (string, error) {
	if s == nil || s.Transcript == nil {
		return "", errors.New("herdr transcript unavailable")
	}
	p := expandHome(strings.TrimSpace(rawPath))
	...
	p = filepath.Clean(p)
	...
	if !sent[p] {
		return "", errors.New("not a file this pane's agent sent")
	}
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() {
		return "", errors.New("file not found")
	}
	return p, nil
}
```

**修复**：

`VerifySentFile` 在 `os.Stat` 前调用 `paneMachine(pane)`。如果窗格属于另一台 hc 机器，则直接返回明确错误，绝不再读取本机同路径文件。新增 `SentOnMachine` 用于返回远端机器上的路径和读取回调；`/api/cards/herdr/asset` 在调用本地 `VerifyHerdrSent` 前，先通过 `HerdrSentFar` 处理远端机器资产。

```go
// 修复代码
func (s *Service) VerifySentFile(ctx context.Context, pane, rawPath string) (string, error) {
	p, err := s.sentPath(ctx, pane, rawPath)
	if err != nil {
		return "", err
	}
	if machine := s.paneMachine(pane); machine != "" {
		return "", errors.New("the file is on " + machine + ", not on this computer")
	}
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() {
		return "", errors.New("file not found")
	}
	return p, nil
}
```

```go
// 