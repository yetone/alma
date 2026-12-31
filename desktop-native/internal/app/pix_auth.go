package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type pixSavedAccount struct {
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Token       string `json:"token"`
	AddedAt     int64  `json:"addedAt"`
}

type pixAccountsFile struct {
	ActiveEmail string            `json:"activeEmail"`
	Accounts    []pixSavedAccount `json:"accounts"`
}

type pixAuthState struct {
	cfg            api.PixAuthConfig
	cfgLoaded      bool
	checked        bool
	account        *api.PixAccount
	saved          []pixSavedAccount
	activeEmail    string
	loginRequired  bool
	addAccountOpen bool
	switchMenuOpen bool
	step           string // "email" | "code"
	emailDraft     string
	codeDraft      string
	busy           bool
	err            string
	info           string
	cooldownUntil  time.Time
}

func pixAccountsPath() string {
	if env := strings.TrimSpace(os.Getenv("PIX_ACCOUNTS_PATH")); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "alma-easytier", "accounts.json")
}

func pixLoadAccounts() pixAccountsFile {
	path := pixAccountsPath()
	if path == "" {
		return pixAccountsFile{}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return pixAccountsFile{}
	}
	var out pixAccountsFile
	if json.Unmarshal(raw, &out) != nil {
		return pixAccountsFile{}
	}
	return out
}

func pixSaveAccounts(data pixAccountsFile) {
	path := pixAccountsPath()
	if path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, append(raw, '\n'), 0o600)
}

func (a *App) pixApplySessionToken(client *api.Client, tok string) {
	if client != nil {
		client.SetSessionToken(tok)
	}
	if t := a.etCurrentTunnel(); t != nil {
		t.SetSessionToken(tok)
	}
}

func (a *App) pixPersistAuthStateLocked() {
	pixSaveAccounts(pixAccountsFile{
		ActiveEmail: a.pixUI.auth.activeEmail,
		Accounts:    a.pixUI.auth.saved,
	})
}

func (a *App) pixActiveSavedToken() string {
	for _, s := range a.pixUI.auth.saved {
		if strings.EqualFold(s.Email, a.pixUI.auth.activeEmail) {
			return s.Token
		}
	}
	if len(a.pixUI.auth.saved) > 0 {
		return a.pixUI.auth.saved[0].Token
	}
	return ""
}

func (a *App) pixPrimeSavedSession(client *api.Client) {
	st := &a.pixUI.auth
	loaded := pixLoadAccounts()
	st.saved = loaded.Accounts
	st.activeEmail = strings.ToLower(strings.TrimSpace(loaded.ActiveEmail))
	tok := a.pixActiveSavedToken()
	a.pixApplySessionToken(client, tok)
}

func (a *App) pixIsAdmin() bool {
	if !a.easytierMode {
		return true
	}
	if a.pixUI.auth.account == nil {
		return !a.pixUI.auth.cfg.RequireLogin
	}
	return strings.EqualFold(strings.TrimSpace(a.pixUI.auth.account.Role), "admin")
}

func (a *App) pixResetSessionCachesLocked() {
	a.threads = nil
	a.threadsReady = false
	a.sb.pers.id, a.sb.pers.none, a.sb.pers.stale = "", false, true
	a.bots.bots = nil
	a.bots.rooms = nil
	a.bots.loaded = false
	a.bots.dirty = true
	a.pixUI.devices.loaded = false
	a.pixUI.devices.computerLoaded = false
	a.pixUI.devices.list = nil
	a.pixUI.devices.pending = nil
	a.pixUI.devices.logs = nil
	a.pixUI.devices.err = ""
	a.pixUI.vnc.open = false
	a.pixUI.vnc.docked = false
	a.pixUI.vnc.status = nil
	a.pixUI.vnc.viewLoaded = false
	a.pixUI.vnc.viewURL = ""
	a.sw.pages = nil
	a.sw.kept = nil
}

func (a *App) pixReconnectSockets(client *api.Client) {
	if client == nil {
		return
	}
	if a.socket != nil {
		a.socket.Close()
	}
	sock := &api.Socket{URL: client.WSURL("/ws/threads")}
	sock.OnEvent = a.onSocketEvent
	sock.OnConnect = func() {
		a.update(func() {
			a.connected = true
			a.refreshAll()
			a.openPathFlush()
			a.rcRoot().updRestoreStep()
		})
		go a.loadModels(client)
		go a.loadSettings(client)
	}
	sock.OnClose = func(error) { a.update(func() { a.connected = false; a.genSnapSeen = false }) }
	a.socket = sock
	go sock.Run(a.ctx)
	a.syncSocketsStart(client)
	a.brPlStart(client)
	a.pixDevicesStart(client)
}

func (a *App) pixAuthBootstrap(client *api.Client) {
	a.pixPrimeSavedSession(client)
	st := &a.pixUI.auth
	tok := a.pixActiveSavedToken()
	if st.step == "" {
		st.step = "email"
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cfg, cerr := client.PixAuthConfig(ctx)
		var acc *api.PixAccount
		var merr error
		if tok != "" {
			acc, merr = client.PixAuthMe(ctx)
		}
		a.update(func() {
			st.checked = true
			if cerr == nil && cfg != nil {
				st.cfg = *cfg
				st.cfgLoaded = true
			}
			if acc != nil {
				st.account = acc
				st.activeEmail = acc.Email
				st.loginRequired = false
				for i := range st.saved {
					if strings.EqualFold(st.saved[i].Email, acc.Email) {
						st.saved[i].DisplayName = acc.DisplayName
					}
				}
				a.pixPersistAuthStateLocked()
				return
			}
			if merr != nil {
				var ae *api.Error
				if errors.As(merr, &ae) && ae.Status == 401 {
					st.removeSavedByEmailLocked(st.activeEmail)
					st.account = nil
					a.pixApplySessionToken(client, "")
					a.pixPersistAuthStateLocked()
				}
			}
			if st.cfg.RequireLogin && st.account == nil {
				st.loginRequired = true
			}
		})
	}()
}

func (st *pixAuthState) removeSavedByEmailLocked(email string) {
	low := strings.ToLower(strings.TrimSpace(email))
	out := st.saved[:0]
	for _, s := range st.saved {
		if !strings.EqualFold(s.Email, low) {
			out = append(out, s)
		}
	}
	st.saved = out
	if strings.EqualFold(st.activeEmail, low) {
		if len(st.saved) > 0 {
			st.activeEmail = st.saved[0].Email
		} else {
			st.activeEmail = ""
		}
	}
}

func (a *App) pixAuthOpenAddAccount() {
	st := &a.pixUI.auth
	st.addAccountOpen = true
	st.step = "email"
	st.codeDraft = ""
	st.err = ""
	st.info = ""
}

func (a *App) pixAuthSendCode() {
	client := a.client
	st := &a.pixUI.auth
	email := strings.ToLower(strings.TrimSpace(st.emailDraft))
	if client == nil || email == "" || st.busy {
		return
	}
	st.busy = true
	st.err = ""
	st.info = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		resp, err := client.PixAuthSendCode(ctx, email)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			cd := 60
			if resp != nil && resp.CooldownSec > 0 {
				cd = resp.CooldownSec
			}
			st.emailDraft = email
			st.step = "code"
			st.codeDraft = ""
			st.cooldownUntil = time.Now().Add(time.Duration(cd) * time.Second)
			st.info = "验证码已发送至 " + email + "（10 分钟内有效）"
		})
	}()
}

func (a *App) pixAuthVerifyCode() {
	client := a.client
	st := &a.pixUI.auth
	email := strings.ToLower(strings.TrimSpace(st.emailDraft))
	code := strings.TrimSpace(st.codeDraft)
	if client == nil || email == "" || len(code) != 6 || st.busy {
		return
	}
	_, devName := a.pixEnsureDeviceIdentity()
	st.busy = true
	st.err = ""
	st.info = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		resp, err := client.PixAuthVerifyCode(ctx, email, code, devName)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			if resp == nil || resp.Token == "" {
				st.err = "登录响应无效"
				return
			}
			acc := resp.Account
			st.account = &acc
			st.activeEmail = acc.Email
			st.loginRequired = false
			st.addAccountOpen = false
			st.step = "email"
			st.codeDraft = ""
			st.info = ""
			updated := false
			for i := range st.saved {
				if strings.EqualFold(st.saved[i].Email, acc.Email) {
					st.saved[i].DisplayName = acc.DisplayName
					st.saved[i].Token = resp.Token
					updated = true
					break
				}
			}
			if !updated {
				st.saved = append(st.saved, pixSavedAccount{
					Email:       acc.Email,
					DisplayName: acc.DisplayName,
					Token:       resp.Token,
					AddedAt:     time.Now().UnixMilli(),
				})
			}
			a.pixApplySessionToken(client, resp.Token)
			a.pixPersistAuthStateLocked()
				a.pixResetSessionCachesLocked()
				a.pixReconnectSockets(client)
			a.refreshAll()
			go a.loadModels(client)
			go a.loadSettings(client)
		})
	}()
}

func (a *App) pixAuthSwitchAccount(email string) {
	client := a.client
	st := &a.pixUI.auth
	var target *pixSavedAccount
	for i := range st.saved {
		if strings.EqualFold(st.saved[i].Email, email) {
			target = &st.saved[i]
			break
		}
	}
	if target == nil || client == nil {
		return
	}
	tok := target.Token
	em := target.Email
	a.pixApplySessionToken(client, tok)
	st.activeEmail = em
	st.switchMenuOpen = false
	a.pixPersistAuthStateLocked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		acc, err := client.PixAuthMe(ctx)
		a.update(func() {
			if err != nil {
				var ae *api.Error
				if errors.As(err, &ae) && ae.Status == 401 {
					st.removeSavedByEmailLocked(em)
					st.account = nil
					a.pixApplySessionToken(client, "")
					a.pixPersistAuthStateLocked()
					st.err = "该账号会话已过期，请重新登录"
					a.pixAuthOpenAddAccount()
					return
				}
				st.err = d6ErrText(err)
				return
			}
			st.account = acc
			st.loginRequired = false
				a.pixResetSessionCachesLocked()
				a.pixReconnectSockets(client)
			a.refreshAll()
			go a.loadModels(client)
			go a.loadSettings(client)
		})
	}()
}

func (a *App) pixAuthRemoveSavedAccount(email string) {
	st := &a.pixUI.auth
	st.removeSavedByEmailLocked(email)
	a.pixPersistAuthStateLocked()
}

func (a *App) pixAuthLogout() {
	client := a.client
	st := &a.pixUI.auth
	curEmail := st.activeEmail
	if st.account != nil {
		curEmail = st.account.Email
	}
	curTok := ""
	if client != nil {
		curTok = client.SessionToken()
	}
	go func() {
		if client != nil && curTok != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			_ = client.PixAuthLogout(ctx)
		}
		a.update(func() {
			st.removeSavedByEmailLocked(curEmail)
			st.account = nil
			st.switchMenuOpen = false
			if len(st.saved) > 0 {
				nextEmail := st.saved[0].Email
				a.pixPersistAuthStateLocked()
				a.pixAuthSwitchAccount(nextEmail)
				return
			}
			a.pixApplySessionToken(client, "")
			a.pixPersistAuthStateLocked()
				a.pixResetSessionCachesLocked()
				if a.socket != nil {
					a.socket.Close()
				}
			if st.cfg.RequireLogin {
				st.loginRequired = true
				st.step = "email"
				st.codeDraft = ""
				st.err = ""
				st.info = ""
			}
		})
	}()
}

func pixAccountInitials(name, email string) string {
	src := strings.TrimSpace(name)
	if src == "" {
		src = strings.TrimSpace(email)
	}
	r := []rune(src)
	if len(r) == 0 {
		return "P"
	}
	if len(r) == 1 || (len(r) >= 2 && r[0] > 127) {
		return strings.ToUpper(string(r[0]))
	}
	return strings.ToUpper(string(r[:2]))
}

// ---- Full-window Email OTP Login / Add Account Overlay ----

func (a *App) pixAuthOverlay(c *ui.Context, p *theme.Palette) {
	st := &a.pixUI.auth
	if !st.loginRequired && !st.addAccountOpen {
		return
	}
	backdrop := ui.ButtonBase(c.Key("pix-auth-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
		Background(p.Background.Alpha(0.92)).Label("登录遮罩")
	if backdrop.Clicked() && !st.loginRequired {
		st.addAccountOpen = false
		return
	}
	amber := ui.Hex("#d97706")
	if p.Dark {
		amber = ui.Hex("#fbbf24")
	}
	title := "登录 Pix"
	if st.addAccountOpen && !st.loginRequired {
		title = "添加账号"
	}
	ui.Column(c.Key("pix-auth-wrap")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
		AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
		ui.Column(c.Key("pix-auth-card")).Width(420).Padding(28, 30).Gap(14).Radius(18).
			Background(p.Background).Border(1, p.Border).
			Shadow(0, 20, 56, 0, ui.RGBA(0, 0, 0, 0.16)).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
				a.pixBotCircleAvatar(c, p, nil, 42, "pix-auth-logo")
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, title).FontSize(18).FontWeight(700).TextColor(p.Foreground)
					ui.Text(c, "使用白名单邮箱接收 6 位一次性验证码").FontSize(12.5).TextColor(p.MutedForeground)
				})
				if !st.loginRequired {
					a.pixCloseCircleBtn(c, p, "pix-auth-close", func() { st.addAccountOpen = false })
				}
			})

			if st.cfgLoaded && !st.cfg.SMTPConfigured {
				ui.Column(c).FillWidth().Padding(10, 12).Radius(10).Background(amber.Alpha(0.12)).Border(1, amber.Alpha(0.35)).Gap(3).Children(func() {
					ui.Text(c, "尚未配置阿里企业邮 SMTP 凭据").FontSize(12).FontWeight(600).TextColor(amber)
					ui.Text(c, "请在服务端主机运行 deploy/pix-docker/setup-smtp-from-alimail.sh，写入后服务端会自动生效，无需重启。").
						FontSize(11.5).LineHeight(1.4).TextColor(p.Foreground.Alpha(0.85))
				})
			}

			if st.step == "code" {
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, "邮箱："+st.emailDraft).FontSize(12).FontWeight(500).TextColor(p.MutedForeground)
					in := g5Input(c.Key("pix-auth-code"), p, &st.codeDraft, "输入 6 位数字验证码").Label("验证码")
					if in.Submitted() {
						a.pixAuthVerifyCode()
					}
				})
				if st.info != "" {
					ui.Text(c, st.info).FontSize(12).TextColor(p.MutedForeground)
				}
				ui.Text(c, "如未收到，请检查垃圾邮件箱（Gmail 首次收信可能归入垃圾邮件）。").FontSize(11.5).TextColor(p.MutedForeground)
				if st.err != "" {
					ui.Text(c, st.err).FontSize(12).TextColor(p.Destructive)
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					rem := int(time.Until(st.cooldownUntil).Seconds())
					resendLabel := "重新发送"
					resendDisabled := st.busy
					if rem > 0 {
						resendLabel = fmt.Sprintf("重新发送 (%ds)", rem)
						resendDisabled = true
					}
					if sButton(c.Key("pix-auth-resend"), p, btnOutline, resendLabel, resendDisabled).Clicked() {
						a.pixAuthSendCode()
					}
					if sButton(c.Key("pix-auth-chg"), p, btnGhost, "更换邮箱", st.busy).Clicked() {
						st.step = "email"
						st.codeDraft = ""
						st.err = ""
					}
					ui.Spacer(c)
					vLabel := "验证并登录"
					if st.busy {
						vLabel = "验证中…"
					}
					if sButton(c.Key("pix-auth-verify"), p, btnPrimary, vLabel, st.busy || len(strings.TrimSpace(st.codeDraft)) != 6).Clicked() {
						a.pixAuthVerifyCode()
					}
				})
			} else {
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, "电子邮箱").FontSize(12).FontWeight(500).TextColor(p.Foreground.Alpha(0.85))
					in := g5Input(c.Key("pix-auth-email"), p, &st.emailDraft, "name@company.com").Label("电子邮箱")
					if in.Submitted() {
						a.pixAuthSendCode()
					}
				})
				if st.err != "" {
					ui.Text(c, st.err).FontSize(12).TextColor(p.Destructive)
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Justify(ui.End).Children(func() {
					if !st.loginRequired {
						if sButton(c.Key("pix-auth-cancel"), p, btnOutline, "取消", st.busy).Clicked() {
							st.addAccountOpen = false
						}
					}
					sLabel := "发送验证码"
					if st.busy {
						sLabel = "发送中…"
					}
					if sButton(c.Key("pix-auth-send"), p, btnPrimary, sLabel, st.busy || strings.TrimSpace(st.emailDraft) == "").Clicked() {
						a.pixAuthSendCode()
					}
				})
			}
			ui.Text(c, "登录凭据仅保存在本机（权限 600），可随时在「设置 → 通用 → 账号」中切换或退出。").
				FontSize(11).LineHeight(1.4).TextColor(p.MutedForeground)
		})
	})
}
