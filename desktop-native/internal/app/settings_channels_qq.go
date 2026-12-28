package app

// settings_channels_qq.go is Settings → Channels → QQ: a QQ Open Platform
// bot over the WebSocket Gateway (no public callback address), QR-code quick
// bind, App ID and secret, a connection test, its model, streaming switch,
// the allowlist with who it turned away, and its chats' workspaces.

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// chBrandQQ is a simplified QQ penguin mark drawn from basic shapes:
// black body, white face/belly, orange beak and a red scarf.
var chBrandQQ = svgLit(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><ellipse cx="12" cy="12.6" rx="6.8" ry="9.2" fill="#111111"/><ellipse cx="12" cy="14.6" rx="4.4" ry="6.9" fill="#FFFFFF"/><circle cx="10.1" cy="10.4" r="0.95" fill="#111111"/><circle cx="13.9" cy="10.4" r="0.95" fill="#111111"/><path d="M9.8 12.7 L14.2 12.7 L12 14.4 Z" fill="#FF9F1C"/><path d="M5.6 9.4 Q12 12 18.4 9.4 L17.9 11.5 Q12 13.9 6.1 11.5 Z" fill="#E60012"/></svg>`)

type chQQState struct {
	status     *api.CHQQStatus
	poll       chPoll
	testing    bool
	testOK     bool
	testMsg    string
	restarting bool

	qr        chQR
	qrState   *api.CHQQQRStatus
	qrPoll    chPoll
	qrLoading bool
}

func (a *App) chQQFetch(qq *chQQState) {
	client := a.client
	if client == nil {
		return
	}
	qq.poll.busy = true
	go func() {
		r, err := client.CHQQStatusGet(a.ctx)
		a.update(func() {
			qq.poll.busy, qq.poll.at = false, time.Now()
			qq.status = r
			if err != nil {
				qq.status = nil
			}
		})
	}()
}

func (a *App) chQQTest(qq *chQQState, appID, appSecret string) {
	client := a.client
	if client == nil {
		return
	}
	qq.testing, qq.testMsg = true, ""
	go func() {
		why, err := client.CHTestQQ(a.ctx, appID, appSecret)
		a.update(func() {
			qq.testing = false
			switch {
			case err != nil:
				qq.testOK, qq.testMsg = false, err.Error()
			case why != "":
				qq.testOK, qq.testMsg = false, why
			default:
				qq.testOK, qq.testMsg = true, i18n.T("settings.qq.testOK", "Connected to QQ")
			}
		})
	}()
}

func (a *App) chQQRestart(qq *chQQState) {
	client := a.client
	if client == nil {
		return
	}
	qq.restarting = true
	go func() {
		_ = client.CHQQRestart(a.ctx)
		a.update(func() {
			qq.restarting = false
			qq.poll.at = time.Time{}
		})
	}()
}

func (a *App) chQQQRStart(qq *chQQState) {
	client := a.client
	if client == nil {
		return
	}
	qq.qrLoading = true
	go func() {
		r, err := client.CHQQQRStart(a.ctx)
		a.update(func() {
			qq.qrLoading = false
			qq.qrPoll.at = time.Now()
			if err != nil {
				qq.qrState = &api.CHQQQRStatus{Phase: "error", Error: err.Error()}
				return
			}
			qq.qrState = r
		})
	}()
}

func (a *App) chQQQRFetch(qq *chQQState) {
	client := a.client
	if client == nil {
		return
	}
	qq.qrPoll.busy = true
	go func() {
		r, err := client.CHQQQRStatusGet(a.ctx)
		a.update(func() {
			qq.qrPoll.busy, qq.qrPoll.at = false, time.Now()
			if err != nil || r == nil {
				return
			}
			if r.Phase == "completed" && r.AppID != "" && r.AppSecret != "" {
				chUpdate(&a.sw, "qq", "appId", r.AppID)
				chUpdate(&a.sw, "qq", "appSecret", r.AppSecret)
				if r.UserOpenid != "" {
					cur := chStrList(a.sw.get("qq.allowedUserIds"))
					if !slices.Contains(cur, r.UserOpenid) {
						chUpdate(&a.sw, "qq", "allowedUserIds", append(cur, r.UserOpenid))
					}
				}
				qq.qrState = nil
				qq.poll.at = time.Time{}
				go func() { _ = client.CHQQQRCancel(a.ctx) }()
				return
			}
			qq.qrState = r
		})
	}()
}

func (a *App) chQQQRCancel(qq *chQQState) {
	qq.qrState = nil
	qq.qrLoading = false
	qq.qrPoll.at = time.Time{}
	if client := a.client; client != nil {
		go func() { _ = client.CHQQQRCancel(a.ctx) }()
	}
}

func (a *App) chQQ(c *ui.Context, p *theme.Palette, st *chState) {
	s := &a.sw
	qq := &st.qq
	q := func(key, fallback string, args ...any) string {
		return i18n.T("settings.qq."+key, fallback, args...)
	}
	on := s.on("qq.enabled")
	appID, appSecret := s.str("qq.appId"), s.str("qq.appSecret")
	if on && a.client != nil && qq.poll.due(c, 5*time.Second) {
		a.chQQFetch(qq)
	}
	if on && a.client != nil && qq.qrState != nil && qq.qrState.Phase == "waiting" && qq.qrPoll.due(c, 2*time.Second) {
		a.chQQQRFetch(qq)
	}
	if !on {
		qq.status, qq.poll.at = nil, time.Time{}
		if qq.qrState != nil {
			a.chQQQRCancel(qq)
		}
	}
	// Streaming defaults on server-side (qq.ReadSettings); only an explicit
	// false in settings turns it off.
	streamOn := true
	if v := s.get("qq.streamingEnabled"); v == false {
		streamOn = false
	}
	sStack(c, sgCardGap, func() {
		chCard(c.Key("qq-bot"), p, sgStackY, func() {
			chBrandHeader(c, p, chBrandQQ, 20, sgInlineX, q("bot", "QQ Bot"))
			ui.Column(c).Gap(sgStackY).Children(func() {
				if chSwitchRow(c, p, q("enableBot", "Enable QQ Bot"), q("enableBotDescription", "Chat with Alma in QQ from the QQ Open Platform — private chats and @-mentions in groups"), on, nil) {
					chUpdate(s, "qq", "enabled", !on)
				}
				if !on {
					return
				}
				a.chQQQRCard(c.Key("qq-qr"), p, qq, q, appID != "" && appSecret != "")
				a.chQQCreds(c.Key("qq-creds"), p, st, appID, appSecret)
				if appID != "" && appSecret != "" {
					chQQConn(c.Key("qq-conn"), p, qq, q, func() { a.chQQRestart(qq) })
				}
				a.chModelField(c.Key("qq-model"), p, st, "qq", i18n.T("settings.weixin.defaultModel", "Default Model"),
					q("defaultModelDescription", "AI model for QQ conversations. Falls back to the global default if not set."), i18n.T("settings.weixin.selectModelPlaceholder", "Select model..."))
				if chSwitchRow(c, p, q("streamingEnabled", "Streaming replies (private chat)"), q("streamingEnabledDescription", "Stream replies token by token in QQ private chats"), streamOn, nil) {
					chUpdate(s, "qq", "streamingEnabled", !streamOn)
				}
				if wl := s.on("qq.allowlistOnly"); chSwitchRow(c, p, q("allowlistOnly", "Only Answer the Allowlist"), q("allowlistOnlyDescription", "Only allowlisted users and allowlisted groups get a reply"), wl, nil) {
					chUpdate(s, "qq", "allowlistOnly", !wl)
				}
				if s.on("qq.allowlistOnly") {
					a.chIDList(c, p, st, "qq", "allowedUserIds", nil, q("userAllowlist", "User Allowlist"), "", q("userIdPlaceholder", "User openid"), nil)
					a.chIDList(c, p, st, "qq", "allowedChatIds", nil, q("chatAllowlist", "Group Allowlist"), "", q("chatIdPlaceholder", "Group openid"), nil)
				}
			})
		})
		if !on {
			return
		}
		a.chBindings(c.Key("qq-bind"), p, st, "qq", "Chat ID", "e.g. c2c:<openid>")
	})
}

// chQQQRCard lets the user bind a QQ bot by scanning a QR code with mobile QQ,
// automatically filling App ID and App Secret on completion.
func (a *App) chQQQRCard(c *ui.Context, p *theme.Palette, qq *chQQState, q func(string, string, ...any) string, configured bool) {
	chInnerCard(c, p, func() {
		qr := qq.qrState
		switch {
		case qr != nil && qr.Phase == "waiting" && qr.QRDataURL != "":
			ui.Column(c).Gap(sgCardListGap).AlignItems(ui.Center).Children(func() {
				ui.Text(c, q("scanQrHint", "Scan QR code with mobile QQ to connect your bot")).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground)
				ui.Box(c).Size(156, 156).Radius(7.375).Border(1, p.Border).Clip().Children(func() {
					if img := qq.qr.image(qr.QRDataURL); img != nil {
						ui.Image(c, img).Size(154, 154).Label(q("qrCodeAlt", "QQ QR code"))
					}
				})
				if qr.URL != "" {
					ui.RichText(c).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Children(func() {
						chLinkText(c, q("openInBrowser", "Open QR link in browser"), qr.URL)
					})
				}
				ui.Row(c).Gap(sgIconX).AlignItems(ui.Center).Children(func() {
					if chSmallButton(c.Key("qr-refresh"), p, q("refreshQr", "Refresh"), qq.qrLoading, qq.qrLoading).Clicked() {
						a.chQQQRStart(qq)
					}
					if chSmallButton(c.Key("qr-cancel"), p, i18n.T("common.cancel", "Cancel"), false, false).Clicked() {
						a.chQQQRCancel(qq)
					}
				})
			})
		case qr != nil && (qr.Phase == "expired" || qr.Phase == "error"):
			ui.Column(c).Gap(sgIconX).AlignItems(ui.Center).Children(func() {
				msg := q("qrExpired", "QR code expired")
				col := chYellow
				if qr.Phase == "error" && qr.Error != "" {
					msg, col = qr.Error, p.Destructive
				}
				ui.Text(c, msg).FontSize(textSm).LineHeight(lhSm).TextColor(col)
				ui.Row(c).Gap(sgIconX).AlignItems(ui.Center).Children(func() {
					if chSmallButton(c.Key("qr-retry"), p, q("refreshQr", "Refresh"), qq.qrLoading, qq.qrLoading).Clicked() {
						a.chQQQRStart(qq)
					}
					if chSmallButton(c.Key("qr-close"), p, i18n.T("common.cancel", "Cancel"), false, false).Clicked() {
						a.chQQQRCancel(qq)
					}
				})
			})
		default:
			ui.Row(c).Gap(sgIconX).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, q("scanQrTitle", "Quick connect via QQ QR code")).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0)
				label := q("scanQrConnect", "Scan QR Code")
				if configured {
					label = q("rescanQr", "Re-scan QR Code")
				}
				if qq.qrLoading {
					label = i18n.T("settings.weixin.loading", "Loading...")
				}
				if chSmallButton(c.Key("qr-start"), p, label, qq.qrLoading, qq.qrLoading).Clicked() {
					a.chQQQRStart(qq)
				}
			})
		}
	})
}

// chQQCreds is the bot's App ID and App Secret, where to get them, and the test.
func (a *App) chQQCreds(c *ui.Context, p *theme.Palette, st *chState, appID, appSecret string) {
	s := &a.sw
	qq := &st.qq
	q := func(key, fallback string, args ...any) string {
		return i18n.T("settings.qq."+key, fallback, args...)
	}
	if st.showToken == nil {
		st.showToken = map[string]bool{}
	}
	ui.Column(c).Gap(sgCardListGap).Children(func() {
		ui.Column(c).Children(func() {
			sLabel(c, p, q("appId", "App ID")).Margin(0, 0, sgListItemPad, 0)
			v := appID
			if chMonoInput(c.Key("appId"), p, &v, "1024xxxxxx").Changed() {
				chUpdate(s, "qq", "appId", v)
			}
		})
		ui.Column(c).Children(func() {
			sLabel(c, p, q("appSecret", "App Secret")).Margin(0, 0, sgListItemPad, 0)
			ui.Row(c).Gap(sgIconX).AlignItems(ui.Start).Children(func() {
				v := appSecret
				in := chMonoInput(c.Key("appSecret"), p, &v, "")
				if !st.showToken["qq"] {
					in.Password()
				}
				if in.Changed() {
					chUpdate(s, "qq", "appSecret", v)
				}
				if chEyeButton(c, p, st.showToken["qq"]) {
					st.showToken["qq"] = !st.showToken["qq"]
				}
			})
			ui.Row(c).Height(26).Gap(sgIconX).AlignItems(ui.Center).Justify(ui.SpaceBetween).Margin(sgIconX, 0, 0, 0).Children(func() {
				ui.RichText(c).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, q("getKeysFrom", "Create a bot at the")+" ")
					chLinkText(c, q("devConsole", "QQ Open Platform"), "https://q.qq.com/")
				})
				label := q("test", "Test")
				if qq.testing {
					label = i18n.T("settings.telegram.testing", "Testing...")
				}
				if chSmallButton(c, p, label, appID == "" || appSecret == "" || qq.testing, qq.testing).Clicked() {
					a.chQQTest(qq, appID, appSecret)
				}
			})
			if qq.testMsg != "" {
				fg, icon := p.Destructive, siChCircleX
				if qq.testOK {
					fg, icon = chGreen, siChCircleCheck
				}
				ui.Row(c).Gap(sgTight).AlignItems(ui.Center).Margin(sgListItemPad, 0, 0, 0).Children(func() {
					ui.Icon(c, icon).Size(12, 12).Shrink(0).TextColor(fg)
					ui.Text(c, qq.testMsg).FontSize(textXs).LineHeight(lhXs).TextColor(fg).Grow(1).MinWidth(0)
				})
			}
		})
	})
}

// chQQConn is one line: the Gateway connection's state, the last error
// while it is down, and Reconnect.
func chQQConn(c *ui.Context, p *theme.Palette, qq *chQQState, q func(string, string, ...any) string, restart func()) {
	col, label := chYellow, q("connecting", "Connecting…")
	errText := ""
	if s := qq.status; s != nil {
		switch {
		case s.Connected:
			col, label = chGreen, q("connected", "Connected")
		case !s.Running:
			col, label = chRed, q("notRunning", "Not running")
		}
		if !s.Connected {
			errText = s.LastError
		}
	}
	ui.Column(c).Gap(sgTextY).Children(func() {
		ui.Row(c).Gap(sgIconX).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Row(c).Gap(sgIconX).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
				chDot(c, col)
				ui.Text(c, label).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground)
				if s := qq.status; s != nil && s.Connected && s.LastEventTime != nil && *s.LastEventTime != 0 {
					ui.Text(c, q("lastMessage", "Last message {{ago}}", "ago", chAgo(*s.LastEventTime, true))).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1)
				}
			})
			if qq.status != nil && !qq.status.Connected {
				if chXsButton(c.Key("restart"), p, siChRefreshCw, q("reconnect", "Reconnect"), qq.restarting).Clicked() {
					restart()
				}
			}
		})
		if errText != "" {
			ui.Text(c, errText).FontSize(textXs).LineHeight(lhXs).TextColor(p.Destructive)
		}
	})
}

// chQQBlocked renders blocked QQ sender chips for one allowlist.
func (a *App) chQQBlocked(c *ui.Context, p *theme.Palette, st *chState, key string, ids []string) {
	if st.qq.status == nil {
		return
	}
	a.chBlockedChips(c, p, "qq", key, ids, st.qq.status.Blocked)
}
