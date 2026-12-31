package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	pixMaxStdoutBytes = 32 * 1024
	pixMaxStderrBytes = 16 * 1024
)

type pixDevicesState struct {
	localID            string
	localName          string
	wsConnected        bool
	loading            bool
	loaded             bool
	err                string
	list               []api.PixDevice
	pending            []api.PixDeviceApproval
	logs               []api.PixDeviceExecLog
	computer           api.PixComputerStatus
	computerLoaded     bool
	renamingID         string
	renameDraft        string
	remoteExecDeviceID string
	remoteCmdDraft     string
	remoteCwdDraft     string
	remoteBusy         bool
	remoteLastLog      *api.PixDeviceExecLog
	remoteErr          string
	resetConfirm       bool
	compActionMsg      string
	compActionErr      bool
	compBusy           bool
	deciding           map[string]bool
	orgModalOpen       bool
	logsExpanded       bool
	cancel             context.CancelFunc
	egressConnected    bool
	egressCancel       context.CancelFunc
}

func pixLocalDeviceID() string {
	path := strings.TrimSpace(os.Getenv("PIX_DEVICE_ID_PATH"))
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			var b [6]byte
			_, _ = rand.Read(b[:])
			return "dev_" + hex.EncodeToString(b[:])
		}
		path = filepath.Join(home, ".config", "alma-easytier", "device-id")
	}
	if raw, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(raw)); id != "" {
			return id
		}
	}
	var b [6]byte
	_, _ = rand.Read(b[:])
	id := "dev_" + hex.EncodeToString(b[:])
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte(id+"\n"), 0o600)
	return id
}

func pixLocalDeviceName() string {
	if env := strings.TrimSpace(os.Getenv("PIX_DEVICE_NAME")); env != "" {
		return env
	}
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("scutil", "--get", "ComputerName").Output(); err == nil {
			if name := strings.TrimSpace(string(out)); name != "" {
				return name
			}
		}
	}
	if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
		return strings.TrimSuffix(strings.TrimSpace(hn), ".local")
	}
	return "This Mac"
}

func (a *App) pixEnsureDeviceIdentity() (string, string) {
	if a.pixUI.devices.localID == "" {
		a.pixUI.devices.localID = pixLocalDeviceID()
	}
	if a.pixUI.devices.localName == "" {
		a.pixUI.devices.localName = pixLocalDeviceName()
	}
	return a.pixUI.devices.localID, a.pixUI.devices.localName
}

func (a *App) pixDevicesStart(client *api.Client) {
	if a.pixUI.devices.cancel != nil {
		a.pixUI.devices.cancel()
		a.pixUI.devices.cancel = nil
	}
	if os.Getenv("PIX_DISABLE_DEVICE_AGENT") == "1" {
		return
	}
	localID, localName := a.pixEnsureDeviceIdentity()
	hn, _ := os.Hostname()
	ctx, cancel := context.WithCancel(a.ctx)
	a.pixUI.devices.cancel = cancel
	go a.pixDevicesWSLoop(ctx, client, localID, localName, hn)
}

type pixDeviceWSFrame struct {
	Type       string                  `json:"type"`
	Devices    []api.PixDevice         `json:"devices"`
	Pending    []api.PixDeviceApproval `json:"pending"`
	Logs       []api.PixDeviceExecLog  `json:"logs"`
	Request    *api.PixDeviceApproval  `json:"request"`
	ExecID     string                  `json:"execId"`
	Status     string                  `json:"status"`
	Log        *api.PixDeviceExecLog   `json:"log"`
	Command    string                  `json:"command"`
	Cwd        string                  `json:"cwd"`
	TimeoutSec int                     `json:"timeoutSec"`
}

func (a *App) pixDevicesWSLoop(ctx context.Context, client *api.Client, deviceID, name, hostname string) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		dctx, dcancel := context.WithTimeout(ctx, 10*time.Second)
		ws, _, err := websocket.Dial(dctx, client.WSURL("/ws/devices"), nil)
		dcancel()
		if err != nil {
			a.update(func() { a.pixUI.devices.wsConnected = false })
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 8*time.Second)
			continue
		}
		backoff = time.Second
		ws.SetReadLimit(1 << 20)

		var writeMu sync.Mutex
		sendJSON := func(payload any) error {
			raw, merr := json.Marshal(payload)
			if merr != nil {
				return merr
			}
			writeMu.Lock()
			defer writeMu.Unlock()
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			defer wcancel()
			return ws.Write(wctx, websocket.MessageText, raw)
		}

		helloErr := sendJSON(map[string]any{
			"type":       "hello",
			"deviceId":   deviceID,
			"name":       name,
			"hostname":   hostname,
			"platform":   runtime.GOOS,
			"arch":       runtime.GOARCH,
			"appVersion": aboutVersion(),
		})
		if helloErr != nil {
			_ = ws.Close(websocket.StatusInternalError, "")
			continue
		}
		a.update(func() { a.pixUI.devices.wsConnected = true })

		pingDone := make(chan struct{})
		go func() {
			defer close(pingDone)
			tk := time.NewTicker(25 * time.Second)
			defer tk.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tk.C:
					if sendJSON(map[string]any{"type": "ping"}) != nil {
						return
					}
				}
			}
		}()

		for {
			_, raw, rerr := ws.Read(ctx)
			if rerr != nil {
				break
			}
			var frame pixDeviceWSFrame
			if json.Unmarshal(raw, &frame) != nil {
				continue
			}
			switch frame.Type {
			case "state":
				a.update(func() {
					a.pixUI.devices.list = frame.Devices
					a.pixUI.devices.pending = frame.Pending
					a.pixUI.devices.logs = frame.Logs
					a.pixUI.devices.loaded = true
					a.pixUI.devices.err = ""
					a.pixEgressSync(client)
				})
			case "devices_updated":
				a.update(func() {
					a.pixUI.devices.list = frame.Devices
					a.pixUI.devices.loaded = true
					a.pixEgressSync(client)
				})
			case "approval_requested":
				if frame.Request != nil {
					req := *frame.Request
					a.update(func() {
						for i := range a.pixUI.devices.pending {
							if a.pixUI.devices.pending[i].ExecID == req.ExecID {
								a.pixUI.devices.pending[i] = req
								return
							}
						}
						a.pixUI.devices.pending = append(a.pixUI.devices.pending, req)
					})
				}
			case "approval_resolved":
				execID := frame.ExecID
				a.update(func() {
					out := a.pixUI.devices.pending[:0]
					for _, p := range a.pixUI.devices.pending {
						if p.ExecID != execID {
							out = append(out, p)
						}
					}
					a.pixUI.devices.pending = out
					delete(a.pixUI.devices.deciding, execID)
				})
			case "exec_finished":
				if frame.Log != nil {
					l := *frame.Log
					a.update(func() {
						a.pixUpsertDeviceLogLocked(l)
						if a.pixUI.devices.remoteLastLog != nil && a.pixUI.devices.remoteLastLog.ID == l.ID {
							cp := l
							a.pixUI.devices.remoteLastLog = &cp
							a.pixUI.devices.remoteBusy = false
						}
					})
				}
			case "exec_run":
				execID, cmdStr, cwd, timeoutSec := frame.ExecID, frame.Command, frame.Cwd, frame.TimeoutSec
				go func() {
					res := pixRunLocalShell(ctx, execID, cmdStr, cwd, timeoutSec)
					_ = sendJSON(res)
				}()
			}
		}
		_ = ws.Close(websocket.StatusNormalClosure, "")
		<-pingDone
		a.update(func() { a.pixUI.devices.wsConnected = false })
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
	}
}

func (a *App) pixUpsertDeviceLogLocked(l api.PixDeviceExecLog) {
	for i := range a.pixUI.devices.logs {
		if a.pixUI.devices.logs[i].ID == l.ID {
			a.pixUI.devices.logs[i] = l
			return
		}
	}
	a.pixUI.devices.logs = append([]api.PixDeviceExecLog{l}, a.pixUI.devices.logs...)
	if len(a.pixUI.devices.logs) > 30 {
		a.pixUI.devices.logs = a.pixUI.devices.logs[:30]
	}
}

type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.buf.Len() >= b.limit {
		b.truncated = true
		return n, nil
	}
	rem := b.limit - b.buf.Len()
	if len(p) > rem {
		b.buf.Write(p[:rem])
		b.truncated = true
		return n, nil
	}
	b.buf.Write(p)
	return n, nil
}

func (b *cappedBuffer) String() string {
	if b.truncated {
		return b.buf.String() + "\n...[truncated]"
	}
	return b.buf.String()
}

func pixRunLocalShell(parent context.Context, execID, command, cwd string, timeoutSec int) map[string]any {
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	if timeoutSec > 120 {
		timeoutSec = 120
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(timeoutSec)*time.Second)
	defer cancel()
	shell := "/bin/zsh"
	if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
	}
	cmd := exec.CommandContext(ctx, shell, "-lc", command)
	if dir := strings.TrimSpace(cwd); dir != "" {
		if strings.HasPrefix(dir, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				dir = filepath.Join(home, dir[2:])
			}
		} else if dir == "~" {
			if home, err := os.UserHomeDir(); err == nil {
				dir = home
			}
		}
		cmd.Dir = dir
	}
	stdout := &cappedBuffer{limit: pixMaxStdoutBytes}
	stderr := &cappedBuffer{limit: pixMaxStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	exitCode := 0
	errMsg := ""
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			exitCode = -1
			errMsg = "执行超时"
		} else if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = -1
			errMsg = err.Error()
		}
	}
	return map[string]any{
		"type":     "exec_result",
		"execId":   execID,
		"exitCode": exitCode,
		"stdout":   stdout.String(),
		"stderr":   stderr.String(),
		"error":    errMsg,
	}
}

func (a *App) pixRefreshDevicesAndComputer() {
	client := a.client
	if client == nil || a.pixUI.devices.loading {
		return
	}
	a.pixUI.devices.loading = true
	a.pixUI.devices.err = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, derr := client.PixDevicesList(ctx)
		cst, cerr := client.PixComputerStatus(ctx)
		a.update(func() {
			a.pixUI.devices.loading = false
			a.pixUI.devices.loaded = true
			if derr != nil {
				a.pixUI.devices.err = derr.Error()
			} else if snap != nil {
				a.pixUI.devices.list = snap.Devices
				a.pixUI.devices.pending = snap.Pending
				a.pixUI.devices.logs = snap.Logs
			}
			if cerr == nil && cst != nil {
				a.pixUI.devices.computer = *cst
				a.pixUI.devices.computerLoaded = true
			}
			a.pixEgressSync(client)
		})
	}()
}

func (a *App) pixUpdateDevice(id string, name *string, policy *string) {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		dev, err := client.PixDeviceUpdate(ctx, id, name, policy)
		a.update(func() {
			if err != nil {
				a.pixUI.devices.err = err.Error()
				return
			}
			if dev != nil {
				found := false
				for i := range a.pixUI.devices.list {
					if a.pixUI.devices.list[i].ID == dev.ID {
						a.pixUI.devices.list[i] = *dev
						found = true
						break
					}
				}
				if !found {
					a.pixUI.devices.list = append(a.pixUI.devices.list, *dev)
				}
				if dev.ID == a.pixUI.devices.localID {
					a.pixUI.devices.localName = dev.Name
				}
				a.pixUI.devices.renamingID = ""
			}
		})
	}()
}

func (a *App) pixDeleteDevice(id string) {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.PixDeviceDelete(ctx, id); err != nil {
			a.update(func() { a.pixUI.devices.err = err.Error() })
			return
		}
		a.update(func() {
			out := a.pixUI.devices.list[:0]
			for _, d := range a.pixUI.devices.list {
				if d.ID != id {
					out = append(out, d)
				}
			}
			a.pixUI.devices.list = out
		})
	}()
}

func (a *App) pixDecideDeviceApproval(execID, decision string) {
	client := a.client
	if client == nil {
		return
	}
	localID, _ := a.pixEnsureDeviceIdentity()
	if a.pixUI.devices.deciding == nil {
		a.pixUI.devices.deciding = map[string]bool{}
	}
	a.pixUI.devices.deciding[execID] = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := client.PixDeviceDecideApproval(ctx, execID, decision, localID)
		a.update(func() {
			delete(a.pixUI.devices.deciding, execID)
			if err != nil {
				a.pixUI.devices.err = err.Error()
				return
			}
			out := a.pixUI.devices.pending[:0]
			for _, p := range a.pixUI.devices.pending {
				if p.ExecID != execID {
					out = append(out, p)
				}
			}
			a.pixUI.devices.pending = out
			if res != nil {
				a.pixUpsertDeviceLogLocked(*res)
			}
		})
	}()
}

func (a *App) pixRunRemoteDeviceCommand(deviceID string) {
	client := a.client
	cmd := strings.TrimSpace(a.pixUI.devices.remoteCmdDraft)
	if client == nil || cmd == "" || a.pixUI.devices.remoteBusy {
		return
	}
	localID, localName := a.pixEnsureDeviceIdentity()
	cwd := strings.TrimSpace(a.pixUI.devices.remoteCwdDraft)
	a.pixUI.devices.remoteBusy = true
	a.pixUI.devices.remoteErr = ""
	a.pixUI.devices.remoteLastLog = nil
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 130*time.Second)
		defer cancel()
		logEntry, err := client.PixDeviceExec(ctx, api.PixDeviceExecRequest{
			Device:              deviceID,
			Command:             cmd,
			Cwd:                 cwd,
			RequestedBy:         localName,
			RequestedByDeviceID: localID,
			Async:               true,
		})
		a.update(func() {
			if err != nil {
				a.pixUI.devices.remoteBusy = false
				a.pixUI.devices.remoteErr = err.Error()
				return
			}
			if logEntry != nil {
				cp := *logEntry
				a.pixUI.devices.remoteLastLog = &cp
				a.pixUpsertDeviceLogLocked(cp)
				if cp.Status != "pending" && cp.Status != "running" {
					a.pixUI.devices.remoteBusy = false
				}
			} else {
				a.pixUI.devices.remoteBusy = false
			}
		})
	}()
}

func (a *App) pixRestartCloudBrowser() {
	client := a.client
	if client == nil || a.pixUI.devices.compBusy {
		return
	}
	a.pixUI.devices.compBusy = true
	a.pixUI.devices.compActionMsg = "正在重启浏览器…"
	a.pixUI.devices.compActionErr = false
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		st, err := client.PixComputerRestartBrowser(ctx)
		a.update(func() {
			a.pixUI.devices.compBusy = false
			if err != nil {
				a.pixUI.devices.compActionMsg = "重启失败：" + err.Error()
				a.pixUI.devices.compActionErr = true
				return
			}
			if st != nil {
				a.pixUI.vnc.status = st
				a.pixUI.devices.computer.VNCRunning = st.Running
				a.pixUI.devices.computer.VNCTakeover = st.Takeover
			}
			a.pixUI.devices.compActionMsg = "已重启共享浏览器"
			a.pixUI.devices.compActionErr = false
		})
	}()
}

func (a *App) pixResetCloudBrowser() {
	client := a.client
	if client == nil || a.pixUI.devices.compBusy {
		return
	}
	a.pixUI.devices.compBusy = true
	a.pixUI.devices.resetConfirm = false
	a.pixUI.devices.compActionMsg = "正在重置浏览器环境…"
	a.pixUI.devices.compActionErr = false
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		st, err := client.PixComputerResetBrowser(ctx)
		a.update(func() {
			a.pixUI.devices.compBusy = false
			if err != nil {
				a.pixUI.devices.compActionMsg = "重置失败：" + err.Error()
				a.pixUI.devices.compActionErr = true
				return
			}
			if st != nil {
				a.pixUI.vnc.status = st
				a.pixUI.devices.computer.VNCRunning = st.Running
				a.pixUI.devices.computer.VNCTakeover = st.Takeover
			}
			a.pixUI.devices.compActionMsg = "已清空浏览器登录态并重置环境"
			a.pixUI.devices.compActionErr = false
		})
	}()
}

func (a *App) pixOpenManageOrg() {
	a.pixUI.devices.orgModalOpen = true
	if !a.bots.loaded && !a.bots.loading {
		a.botsRefresh()
	}
}

func pixPolicyLabel(pol string) string {
	switch pol {
	case "always":
		return "始终允许"
	case "never":
		return "永不允许"
	default:
		return "每次询问"
	}
}

func pixExecStatusLabel(st string) string {
	switch st {
	case "pending":
		return "待审批"
	case "approved":
		return "已批准"
	case "running":
		return "执行中"
	case "completed":
		return "已完成"
	case "denied":
		return "已拒绝"
	case "timeout":
		return "已超时"
	case "offline":
		return "设备离线"
	default:
		return "失败"
	}
}

func pixFormatDiskBytes(b uint64) string {
	const gb = 1024 * 1024 * 1024
	const mb = 1024 * 1024
	if b >= gb {
		return fmt.Sprintf("%.1f GB", float64(b)/float64(gb))
	}
	if b >= mb {
		return fmt.Sprintf("%.0f MB", float64(b)/float64(mb))
	}
	return fmt.Sprintf("%d B", b)
}

func pixFormatUptime(sec int64) string {
	if sec < 60 {
		return fmt.Sprintf("%d 秒", max(sec, 0))
	}
	if sec < 3600 {
		return fmt.Sprintf("%d 分钟", sec/60)
	}
	h := sec / 3600
	if h < 24 {
		return fmt.Sprintf("%d 小时", h)
	}
	return fmt.Sprintf("%d 天 %d 小时", h/24, h%24)
}

func pixRelativeTime(ms int64) string {
	if ms <= 0 {
		return "未知"
	}
	d := time.Since(time.UnixMilli(ms))
	if d < time.Minute {
		return "刚刚"
	}
	if d < time.Hour {
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%d 小时前", int(d.Hours()))
	}
	return fmt.Sprintf("%d 天前", int(d.Hours()/24))
}

func (a *App) pixPolicySeg(c *ui.Context, p *theme.Palette, keyPrefix, current string, disabled bool, onPick func(string)) {
	opts := []struct{ id, label string }{
		{"ask", "每次询问"},
		{"always", "始终允许"},
		{"never", "永不允许"},
	}
	ui.Row(c.Key(keyPrefix+"-seg")).Padding(2).Radius(8).Background(p.Muted.Alpha(0.7)).Border(1, p.Border.Alpha(0.7)).Gap(2).Shrink(0).Children(func() {
		for _, opt := range opts {
			active := current == opt.id
			btn := ui.ButtonBase(c.Key(keyPrefix+"-"+opt.id)).Height(24).Padding(0, 9).Radius(6).
				Justify(ui.Center).AlignItems(ui.Center).Label(opt.label).Disabled(disabled)
			if active {
				btn.Background(p.Background).Border(1, p.Border.Alpha(0.8)).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.06))
			} else if btn.Hovered() {
				btn.Background(p.Foreground.Alpha(0.05))
			}
			fg := p.MutedForeground
			fw := 400
			if active {
				fg = p.Foreground
				fw = 500
			}
			btn.Children(func() {
				ui.Text(c, opt.label).FontSize(11.5).FontWeight(fw).TextColor(fg).NoWrap()
			})
			if btn.Clicked() && !active {
				onPick(opt.id)
			}
		}
	})
}

// ---- Cross-Device Floating Approval Banner ----

func pixApprovalRemaining(expiresAt int64) string {
	if expiresAt <= 0 {
		return ""
	}
	rem := time.Until(time.UnixMilli(expiresAt))
	if rem <= 0 {
		return "即将超时"
	}
	sec := int(rem.Seconds())
	return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
}

// pixInlineApprovalCard renders pending cross-device approvals directly inside
// the conversation above the composer, matching Grok Bot's approval flow.
func (a *App) pixInlineApprovalCard(c *ui.Context, p *theme.Palette) {
	if !a.easytierMode || len(a.pixUI.devices.pending) == 0 {
		return
	}
	req := a.pixUI.devices.pending[0]
	extra := len(a.pixUI.devices.pending) - 1
	busy := a.pixUI.devices.deciding[req.ExecID]
	amber := ui.Hex("#d97706")
	if p.Dark {
		amber = ui.Hex("#fbbf24")
	}
	ui.Column(c.Key("pix-inline-appr-"+req.ExecID)).FillWidth().Margin(0, 0, 10, 0).
		Padding(12, 14).Gap(9).Radius(14).
		Background(p.Card).Border(1, p.Border).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
			ui.Box(c).Size(7.5, 7.5).ForceRadius(4).Background(amber).Shrink(0)
			ui.Text(c, req.RequestedBy+" 请求在「"+req.DeviceName+"」上运行命令").
				FontSize(12.5).FontWeight(600).TextColor(p.Foreground).MaxLines(1).Ellipsis("…").Grow(1).MinWidth(0)
			if cd := pixApprovalRemaining(req.ExpiresAt); cd != "" {
				ui.Text(c, cd).FontSize(11).TextColor(p.MutedForeground).NoWrap()
			}
			if extra > 0 {
				ui.Text(c, fmt.Sprintf("+%d", extra)).FontSize(11).FontWeight(500).TextColor(p.MutedForeground).NoWrap()
			}
			if sButton(c.Key("pix-iappr-rules"), p, btnGhost, "管理规则", false).Clicked() {
				a.showSettings("computer", "")
			}
		})
		ui.Column(c).FillWidth().Padding(8, 10).Radius(8).
			Background(p.Muted.Alpha(0.65)).Border(1, p.Border.Alpha(0.55)).Gap(3).Children(func() {
			ui.Text(c, req.Command).FontSize(12).LineHeight(1.4).TextColor(p.Foreground).MaxLines(4).Ellipsis("…")
			if req.Cwd != "" {
				ui.Text(c, "目录："+req.Cwd).FontSize(11).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
			}
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "批准后将在目标设备执行并回传结果").FontSize(11).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if sButton(c.Key("pix-iappr-deny"), p, btnDanger, "拒绝", busy).Clicked() {
				a.pixDecideDeviceApproval(req.ExecID, "deny")
			}
			if sButton(c.Key("pix-iappr-always"), p, btnOutline, "始终允许此设备", busy).Clicked() {
				a.pixDecideDeviceApproval(req.ExecID, "always_allow")
			}
			if sButton(c.Key("pix-iappr-allow"), p, btnPrimary, "仅此次允许", busy).Clicked() {
				a.pixDecideDeviceApproval(req.ExecID, "allow_once")
			}
		})
	})
}

func (a *App) pixModalCoversComposer() bool {
	return (a.settingsOpen && a.sw.win == nil && a.sw.tab != "computer") ||
		a.pixUI.appsOpen ||
		a.pixUI.botDetailsID != "" ||
		a.pixUI.newBotOpen ||
		(a.pixUI.vnc.open && !a.pixUI.vnc.docked) ||
		a.pixUI.devices.orgModalOpen
}

func (a *App) pixDeviceApprovalOverlay(c *ui.Context, p *theme.Palette) {
	if len(a.pixUI.devices.pending) == 0 || !a.pixModalCoversComposer() {
		return
	}
	req := a.pixUI.devices.pending[0]
	extra := len(a.pixUI.devices.pending) - 1
	busy := a.pixUI.devices.deciding[req.ExecID]
	amber := ui.Hex("#d97706")
	if p.Dark {
		amber = ui.Hex("#fbbf24")
	}
	ui.Column(c.Key("pix-dev-appr-wrap")).Absolute().Right(20).Bottom(92).Width(420).PassThrough().Children(func() {
		ui.Column(c.Key("pix-dev-appr-card")).FillWidth().Padding(14, 16).Gap(10).Radius(14).
			Background(p.Background).Border(1, p.Border).
			Shadow(0, 14, 38, 0, ui.RGBA(0, 0, 0, 0.16)).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
				ui.Box(c).Size(8, 8).ForceRadius(4).Background(amber).Shrink(0)
				ui.Text(c, req.RequestedBy+" 请求在「"+req.DeviceName+"」上运行命令").
					FontSize(12.5).FontWeight(600).TextColor(p.Foreground).MaxLines(1).Ellipsis("…").Grow(1).MinWidth(0)
				if extra > 0 {
					ui.Text(c, fmt.Sprintf("+%d", extra)).FontSize(11).FontWeight(500).
						TextColor(p.MutedForeground).NoWrap()
				}
			})
			ui.Column(c).FillWidth().Padding(8, 10).Radius(8).Background(p.Muted.Alpha(0.65)).Border(1, p.Border.Alpha(0.6)).Gap(3).Children(func() {
				ui.Text(c, req.Command).FontSize(12).LineHeight(1.4).TextColor(p.Foreground).MaxLines(4).Ellipsis("…")
				if req.Cwd != "" {
					ui.Text(c, "目录："+req.Cwd).FontSize(11).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
				}
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Justify(ui.End).Children(func() {
				if sButton(c.Key("pix-appr-deny"), p, btnDanger, "拒绝", busy).Clicked() {
					a.pixDecideDeviceApproval(req.ExecID, "deny")
				}
				if sButton(c.Key("pix-appr-always"), p, btnOutline, "始终允许此设备", busy).Clicked() {
					a.pixDecideDeviceApproval(req.ExecID, "always_allow")
				}
				if sButton(c.Key("pix-appr-allow"), p, btnPrimary, "仅此次允许", busy).Clicked() {
					a.pixDecideDeviceApproval(req.ExecID, "allow_once")
				}
			})
		})
	})
}

// ---- Manage Categories & Group Chats Modal ----

func (a *App) pixManageOrgModal(c *ui.Context, p *theme.Palette) {
	if !a.pixUI.devices.orgModalOpen {
		return
	}
	st := pageState[botsSettingsState](&a.sw, "bots")
	a.botsSettingsEnsureDefaults(st)
	left, _, _ := a.pixModalArea(c)
	backdrop := ui.ButtonBase(c.Key("pix-org-backdrop")).Absolute().Left(left).Top(0).Right(0).Bottom(0).
		Background(ui.RGBA(0, 0, 0, 0.25)).Label("关闭分类与群聊管理")
	if backdrop.Clicked() {
		a.pixUI.devices.orgModalOpen = false
		return
	}
	w, h := a.pixModalCardBounds(c, 580, 620)
	ui.Column(c.Key("pix-org-wrap")).Absolute().Left(left).Right(0).Top(0).Bottom(0).
		AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
		ui.Column(c.Key("pix-org-box")).Width(w).Height(h).Radius(16).
			Background(p.Background).Border(1, p.Border).Clip().
			Shadow(0, 18, 48, 0, ui.RGBA(0, 0, 0, 0.18)).Children(func() {
			ui.Row(c).Padding(16, 20, 12, 20).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
				ui.Icon(c, luFolder).Size(16, 16).TextColor(p.Foreground.Alpha(0.85))
				ui.Box(c).Width(8)
				ui.Text(c, "管理分类与群聊").FontSize(16).FontWeight(600).TextColor(p.Foreground)
				ui.Spacer(c)
				a.pixCloseCircleBtn(c, p, "pix-org-close", func() { a.pixUI.devices.orgModalOpen = false })
			})
			ui.Scroll(c.Key("pix-org-scroll")).Grow(1).MinHeight(0).Padding(14, 20).Children(func() {
				sgStack(c, func() {
					a.botsCategoriesSection(c.Key("org-cats"), p, st)
					a.botsRoomsSection(c.Key("org-rooms"), p, st)
				})
			})
		})
	})
}
