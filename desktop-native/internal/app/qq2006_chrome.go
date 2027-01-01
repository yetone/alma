package app

// qq2006_chrome: classic QQ 2006 UI chrome widgets rendered while the qq2006
// skin is active — sidebar user profile card with level badges & 5 mini
// service icons, green glossy Menu button, vertical blue More-menu banner,
// cream-yellow chat security/brief notice strip with local window nudge,
// sunken-well bottom status bar, and classic QQ system-message popups.

import (
	"cmp"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// qq2006UserNick returns the user's home directory basename, as herdr-qq2006 does.
func qq2006UserNick() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		if base := filepath.Base(h); base != "" && base != "." && base != string(filepath.Separator) {
			return base
		}
	}
	return "Alma"
}

// qq2006SafetyTips are classic tongue-in-cheek QQ 2006 security tips (inspired
// by herdr-qq2006), chosen deterministically per conversation seed.
var qq2006SafetyTipsZH = []string{
	"交谈中请勿轻信汇款、中奖信息，谨防 Agent 删库跑路",
	"凡宣称这是最后一个漏洞者，请参照中奖信息谨慎核实",
	"陌生依赖频繁申请加好友时，请逐一核验，切勿一键全通过",
	"好友发来火星文式虚构接口时，请先核查文档",
	"请勿放任好友通宵挂太阳，谨防额度如 Q 币般见底",
	"谨防好友只踩空间不留言，仅留下一行 TODO",
	"对方自称\"测试全部通过\"，请核实后再合并",
	"对方说\"You're absolutely right!\"，不代表你真的对",
}

var qq2006SafetyTipsEN = []string{
	"Never trust unsolicited prize claims or an agent asking for rm -rf",
	"Claims of \"this is the final bug\" should be verified like lottery alerts",
	"Verify unfamiliar dependencies before accepting all friend requests",
	"Check the docs whenever a buddy invents a brand-new API method",
	"Don't leave buddies idling overnight just to grind sun levels",
	"Watch out for buddies who leave only a silent TODO in your files",
	"When a buddy says \"all tests pass\", double-check before merging",
	"\"You're absolutely right!\" does not guarantee it will compile",
}

func qq2006SafetyTip(seed string) string {
	tips := qq2006SafetyTipsEN
	if i18n.Language() == "zh" {
		tips = qq2006SafetyTipsZH
	}
	var h uint32 = 5381
	for i := 0; i < len(seed); i++ {
		h = h*33 + uint32(seed[i])
	}
	return tips[int(h)%len(tips)]
}

// qq2006BevelWell applies the classic QQ 2006 sunken bevel well look.
func qq2006BevelWell(e ui.Element, bg ui.Color) ui.Element {
	return e.Background(bg).
		InsetShadow(1, 1, 0, 0, w3Re(qqC.frameShadow)).
		InsetShadow(-1, -1, 0, 0, w3Re(qqC.frameHi))
}

// qq2006LightBarP returns a dark-navy-foreground palette for controls placed
// on QQ 2006's light sky-blue metallic top tab strip (#c4def8 -> #98c0eb).
func qq2006LightBarP(p *theme.Palette) *theme.Palette {
	if !qq2006On() || p == nil {
		return p
	}
	q := *p
	q.Foreground = w3Re(qqC.text)
	q.MutedForeground = w3Re(qqC.sub)
	q.Muted = ui.RGBA(255, 255, 255, 0.45)
	return &q
}

// qq2006DesktopMat paints the cool metallic sky-blue desktop/workspace canvas
// underneath QQ 2006's independent floating left, center, and right windows.
func qq2006DesktopMat(c *ui.Context, h float32) {
	if h <= 0 {
		h = 2000
	}
	ui.Box(c.Key("qq2006-mat")).Absolute().Left(0).Right(0).Top(0).Height(h).
		LinearGradient(ui.LinearGradient{
			Angle: 180,
			From:  w3Re(ui.Hex("#b8d5f2")),
			To:    w3Re(ui.Hex("#93bce6")),
		}).PassThrough()
}

// qq2006GlossyTitleBar renders a classic QQ 2006 glossy blue window title bar
// (28px for the left main buddy window, 25px for chat/dock windows) with
// penguin/mascot icon, shadowed bold white title, optional right-side content,
// and focus/blur desaturation.
func qq2006GlossyTitleBar(c *ui.Context, key string, height float32, title string, focused, drag bool, right func()) {
	stops := w3Skins["qq2006"].stops
	if w3Cur.blurred || !focused {
		stops = w3Skins["qq2006"].blur
	}
	if w3Cur.sk != nil {
		stops = w3Cur.sk.stops
		if w3Cur.blurred || !focused {
			stops = w3Cur.sk.blur
		}
	}
	bar := ui.Row(c.Key(key)).FillWidth().Height(height).Shrink(0).Padding(0, 6, 0, 7).Gap(5).
		AlignItems(ui.Center).
		LinearGradient(ui.LinearGradient{Angle: 180, Stops: stops}).
		BorderWidth(0, 0, 1, 0).BorderColor(w3Re(qqC.frameOuter))
	if drag {
		bar.DragWindow()
	}
	bar.Children(func() {
		qq2006Icon(c, "qq-penguin", 16)
		ui.Box(c).Grow(1).MinWidth(0).Children(func() {
			// Crisp 1px classic QQ title shadow beneath the white label.
			ui.Box(c).Height(0).Children(func() {
				ui.Text(c, title).Absolute().Left(1).Top(1).Font(theme.FontPixel).FontSize(12).
					LineHeight(1.2).TextColor(ui.Hex("#0d356b")).SingleLine().Ellipsis("…")
			})
			ui.Text(c, title).Font(theme.FontPixel).FontSize(12).LineHeight(1.2).
				TextColor(colorWhite).SingleLine().Ellipsis("…").FillWidth()
		})
		if right != nil {
			right()
		}
	})
}

// qq2006TopStripStyle skins the right-side 30px top metallic tab/utility strip.
func qq2006TopStripStyle(row ui.Element) {
	if !qq2006On() {
		return
	}
	row.LinearGradient(ui.LinearGradient{
		Angle: 180,
		From:  w3Re(ui.Hex("#b8d4f2")),
		To:    w3Re(ui.Hex("#8bb6e6")),
	}).BorderWidth(0, 0, 1, 0).BorderColor(w3Re(qqC.frameDark))
}

// qq2006TabStyle skins the active conversation breadcrumb in topBar as a
// classic raised QQ 2006 rounded-top tab sitting along the bottom edge.
func qq2006TabStyle(row ui.Element) {
	if !qq2006On() {
		return
	}
	row.Height(24).Padding(0, 8, 0, 6).ForceRadius(4, 4, 0, 0).
		LinearGradient(ui.LinearGradient{
			Angle: 180,
			From:  qqC.white,
			To:    w3Re(ui.Hex("#e8f3ff")),
		}).
		BorderWidth(1, 1, 0, 1).BorderColor(w3Re(qqC.frameOuter))
}

// qq2006RightTopFiller renders a matching 30px light metallic sky-blue strip
// at the top of right-side panels (artDock, leadPanel, apPanel) so the outer
// window's min/max/close controls sit cleanly above the independent right QQ
// 2006 window without ever overlapping its own glossy title bar.
func qq2006RightTopFiller(c *ui.Context, key string) {
	row := ui.Row(c.Key(key)).FillWidth().Height(qq2006StripH).Shrink(0).DragWindow()
	qq2006TopStripStyle(row)
}

// qq2006WinOpts configures an independent QQ 2006 chat window frame.
type qq2006WinOpts struct {
	key        string
	seed       string
	title      string
	badge      string
	badgeAlert bool
	focused    bool
	split      bool
	onMin      func()
	onMax      func()
	onClose    func()
}

// qq2006ChatWindow wraps a conversation (single chat, split pane, Home, or
// Herdr agent pane) inside its own independent floating QQ 2006 chat window:
// metallic workspace padding, 4-sided #1c4a82 outer frame, 3D bevel, drop
// shadow, glossy blue "与 <name> 聊天中" title bar with status badge and its
// own glossy min/max/close buttons, plus whole-window nudge shake!
func (a *App) qq2006ChatWindow(c *ui.Context, p *theme.Palette, o qq2006WinOpts, body func()) {
	if !qq2006On() || a.qwQuickChat() {
		body()
		return
	}
	st := a.qq2006St()
	nowMs := c.Now().UnixMilli()
	var shakeX, shakeY float32
	if st.nudgeUntil > nowMs && st.nudgeSeed == o.seed {
		rem := float64(st.nudgeUntil - nowMs)
		shakeX = float32(math.Sin(rem*0.075) * 4.5)
		shakeY = float32(math.Cos(rem*0.055) * 2.0)
		c.AnimationFrame()
	}

	padL, padR, padT, padB := float32(4), float32(6), float32(6), float32(6)
	if o.split {
		padL, padR, padT, padB = 3, 3, 5, 5
	}
	slot := ui.Column(c.Key("qq-win-slot-"+o.key)).Grow(1).MinWidth(0).MinHeight(0).
		Padding(padT, padR, padB, padL)
	slot.Children(func() {
		edge := ui.Hex("#1560bd")
		if !o.focused {
			edge = ui.Hex("#5b89bf")
		}
		win := ui.Column(c.Key("qq-win-"+o.key)).Grow(1).MinWidth(0).MinHeight(0).FillWidth().
			Background(w3Re(edge)).
			Border(1, w3Re(qqC.frameOuter)).ForceRadius(4).Clip().
			Shadow(1, 2, 5, 0, ui.RGBA(12, 36, 74, 0.26))
		if shakeX != 0 || shakeY != 0 {
			win.Translate(shakeX, shakeY)
		}
		win.Children(func() {
			titleStr := i18n.T("qq2006.chatTitle", "Chatting with {{name}}", "name", o.title)
			qq2006GlossyTitleBar(c, "qq-win-tb-"+o.key, 25, titleStr, o.focused, false, func() {
				if o.badge != "" {
					bg, fg := w3Re(ui.Hex("#11468a")), ui.Hex("#d6ecff")
					if o.badgeAlert {
						bg, fg = qqC.flashBg, qqC.flashText
					}
					ui.Row(c.Key("qq-win-badge-"+o.key)).Shrink(0).Height(17).Padding(0, 6).
						AlignItems(ui.Center).ForceRadius(2).Background(bg).Margin(0, 4, 0, 0).Children(func() {
						ui.Text(c, o.badge).FontSize(12).LineHeight(1.2).TextColor(fg).NoWrap().MaxWidth(260).Ellipsis("…")
					})
				}
				ui.Row(c.Key("qq-win-ctl-" + o.key)).Shrink(0).AlignItems(ui.Center).Children(func() {
					miniBtn := func(which, tip string, fn func()) {
						b := ui.ButtonBase(c.Key("qq-wc-" + o.key + "-" + which)).Label(tip).Tooltip(tip)
						qq2006WinButton(c, b, "qq2006", which, b.Hovered(), b.Pressed(), !o.focused || w3Cur.blurred)
						if b.Clicked() && fn != nil {
							a.qq2006Sfx("folder", false)
							fn()
						}
					}
					miniBtn("min", i18n.T("qq2006.winMin", "Minimize chat window"), o.onMin)
					miniBtn("max", i18n.T("qq2006.winMax", "Toggle wide chat window"), o.onMax)
					miniBtn("close", i18n.T("qq2006.winClose", "Close chat window"), o.onClose)
				})
			})
			ui.Column(c.Key("qq-win-in-"+o.key)).Grow(1).MinWidth(0).MinHeight(0).Margin(0, 2, 2, 2).
				Background(qqC.white).Clip().Children(body)
		})
	})
}

// qq2006SideWindow wraps a right-hand panel (artDock, leadPanel, apPanel) as
// its own independent floating QQ 2006 side window, with a matching 30px top
// metallic strip above it (for the outer window buttons), metallic mat gap,
// 4-sided #1c4a82 border, glossy blue title bar with fill/close buttons, and
// metallic #cde0f5 interior shell.
func (a *App) qq2006SideWindow(c *ui.Context, p *theme.Palette, key, title string, filled bool, onFill, onClose func(), body func()) {
	qq2006RightTopFiller(c, key+"-topfill")
	ui.Column(c.Key(key+"-slot")).Grow(1).MinWidth(0).MinHeight(0).FillWidth().
		Padding(6, 6, 6, 2).Children(func() {
		win := ui.Column(c.Key(key+"-win")).Grow(1).MinWidth(0).MinHeight(0).FillWidth().
			Background(w3Re(qqC.frameFace)).
			Border(1, w3Re(qqC.frameOuter)).ForceRadius(3).Clip().
			InsetShadow(1, 1, 0, 0, w3Re(qqC.frameHi)).
			InsetShadow(-1, -1, 0, 0, w3Re(qqC.frameShadow)).
			Shadow(1, 2, 5, 0, ui.RGBA(12, 36, 74, 0.26))
		win.Children(func() {
			qq2006GlossyTitleBar(c, key+"-tb", 25, title, true, false, func() {
				ui.Row(c.Key(key + "-ctl")).Shrink(0).AlignItems(ui.Center).Children(func() {
					if onFill != nil {
						which := "max"
						if filled {
							which = "restore"
						}
						b := ui.ButtonBase(c.Key(key + "-fill")).Label(a.artFillLabel(filled)).Tooltip(a.artFillLabel(filled))
						qq2006WinButton(c, b, "qq2006", which, b.Hovered(), b.Pressed(), w3Cur.blurred)
						if b.Clicked() {
							a.qq2006Sfx("folder", false)
							onFill()
						}
					}
					if onClose != nil {
						b := ui.ButtonBase(c.Key(key + "-close")).Label(i18n.T("common.close", "Close")).Tooltip(i18n.T("qq2006.dockMin", "Collapse panel"))
						qq2006WinButton(c, b, "qq2006", "close", b.Hovered(), b.Pressed(), w3Cur.blurred)
						if b.Clicked() {
							a.qq2006Sfx("folder", false)
							onClose()
						}
					}
				})
			})
			body()
		})
	})
}

// qq2006ThreadWinOpts builds qq2006WinOpts for an Alma conversation pane.
func (a *App) qq2006ThreadWinOpts(ts *threadState, split bool) qq2006WinOpts {
	id := ""
	if ts != nil {
		id = ts.id
	}
	title := "Alma"
	badge := ""
	if t := a.threadByID(id); t != nil {
		if s := strings.TrimSpace(t.Title); s != "" && s != api.NewThreadTitle {
			title = s
		}
		if ws := a.threadProjectWS(id); ws != nil {
			if ws.Path != "" {
				badge = qq2006ShortPath(ws.Path)
			} else if ws.Name != "" {
				badge = ws.Name
			}
		}
	}
	alert := false
	if s := a.msgPend; s != nil {
		for _, r := range s.approvals {
			alert = alert || r.ThreadID == id
		}
		for _, q := range s.questions {
			alert = alert || q.ThreadID == id
		}
	}
	switch {
	case alert:
		badge = i18n.T("qq2006.badgeWaiting", "Waiting for reply!")
	case a.generating[id]:
		badge = i18n.T("qq2006.badgeTyping", "Typing…")
	}
	focused := id == a.current
	return qq2006WinOpts{
		key:   "t-" + id,
		seed:  id,
		title: title,
		badge: badge, badgeAlert: alert,
		focused: focused,
		split:   split,
		onMin: func() {
			if split {
				a.ux34Close(id)
			} else {
				a.newChat()
			}
		},
		onMax: func() {
			a.sidebarShown = !a.sidebarShown
		},
		onClose: func() {
			if split {
				a.ux34Close(id)
			} else {
				a.newChat()
			}
		},
	}
}

// qq2006ActiveDockTitle returns the glossy title bar caption for the right
// sidebar (artDock) window under QQ 2006.
func qq2006ActiveDockTitle(s *artState) string {
	base := i18n.T("qq2006.dockTitle", "QQ Toolbox")
	for _, t := range s.tabs() {
		if t.id == s.tab {
			return base + " · " + t.title()
		}
	}
	return base
}

// qq2006ActiveWorkspaceName returns a short label for the user's current workspace.
func (a *App) qq2006ActiveWorkspaceName() string {
	if a.current != "" {
		if ws := a.threadProjectWS(a.current); ws != nil && ws.Name != "" {
			return ws.Name
		}
	}
	if id, _ := a.settingAt("general.defaultWorkspaceId").(string); id != "" {
		if ws := a.sbWorkspace(id); ws != nil && ws.Name != "" {
			return ws.Name
		}
	}
	return ""
}

// qq2006FooterSkin applies the QQ 2006 bottom control strip gradient and border.
func qq2006FooterSkin(row ui.Element) {
	if !qq2006On() {
		return
	}
	row.LinearGradient(ui.LinearGradient{Angle: 180, From: w3Re(ui.Hex("#deecfa")), To: w3Re(ui.Hex("#b4d0ee"))}).
		BorderWidth(1, 0, 0, 0).BorderColor(w3Re(qqC.drawerBorder))
}

// qq2006DrawerStyle turns a collapsible sidebar header into a classic QQ 2006
// sky-blue (or warm gold when alert) gradient drawer strip.
func qq2006DrawerStyle(h ui.Element, alert bool) {
	if !qq2006On() {
		return
	}
	from, to, edge := w3Re(qqC.drawerTop), w3Re(qqC.drawerBot), w3Re(qqC.drawerBorder)
	if alert {
		from, to, edge = qqC.drawerHoverTop, qqC.drawerHoverBot, qqC.flashBorder
	}
	h.ForceRadius(0).NoShadow().
		LinearGradient(ui.LinearGradient{Angle: 180, From: from, To: to}).
		BorderWidth(1, 0, 1, 0).BorderColor(edge)
}

// qq2006Band is what the band under a chat window's title shows.
type qq2006Band struct {
	seed       string
	agent      string // "" for Alma's own chats: the penguin
	dir, title string
	dirKey     string // the folder in full, what the friend's job goes by
	branch     string
	lead       string // in the folder's place, with none
	waiting    bool
	modes      func()            // the Chat / Terminal switch
	split      func(side string) // nil: no other chat to open beside this one
	more       bool              // the modern header has something for "…"
}

// qq2006ChatBanner is the band under the chat window's title: the friend's
// framed picture, the cream notice with the folder and a safety tip, and
// the little toolbar.
func (a *App) qq2006ChatBanner(c *ui.Context, p *theme.Palette, o qq2006Band) {
	if !qq2006On() || a.qwQuickChat() {
		return
	}
	st := a.qq2006St()
	detail := i18n.T("qq2006.safetyPrefix", "QQ Safety Tip: {{tip}}", "tip", qq2006SafetyTip(o.seed))
	lead := o.lead
	if o.dir != "" {
		lead = i18n.T("qq2006.folderPrefix", "Folder: {{path}}", "path", o.dir)
		if o.branch != "" {
			lead += " [" + o.branch + "]"
		}
	}
	if lead == "" {
		lead = i18n.T("qq2006.chattingWith", "Chatting with Alma")
	}

	strip := ui.Row(c.Key("qq2006-chat-strip")).Height(43).Shrink(0).Padding(3, 6).Gap(6).AlignItems(ui.Center).
		Background(w3Re(qqC.frameFace)).BorderWidth(0, 0, 1, 0).BorderColor(w3Re(qqC.frameShadow))
	strip.Children(func() {
		if o.agent == "" {
			ui.Box(c.Key("qq-ch-av")).Size(34, 34).Shrink(0).Background(qqC.white).
				Border(1, w3Re(qqC.frameDark)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				qq2006Pic(c, qq2006Art().penguin, 30)
			})
		} else {
			qq2006Face(c, "qq-ch-av", a.qq2006BuddyOf(o.seed, o.dirKey, o.title), o.agent, 34, ui.Color{}, 1)
		}
		nbg, nedge, lfg := qqC.noticeBg, qqC.noticeBorder, w3Re(qqC.text)
		if o.waiting {
			nbg, nedge, lfg = ui.Hex("#fff3cc"), qqC.flashBorder, qqC.flashText
		}
		notice := ui.Column(c.Key("qq-ch-notice")).Grow(1).MinWidth(0).Height(36).Padding(0, 7).
			Justify(ui.Center).Background(nbg).Border(1, nedge).ForceRadius(2).Tooltip(lead + "\n" + detail)
		notice.Children(func() {
			ui.Row(c).MinWidth(0).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Image(c, qqSprites().shield).Size(12, 12).Shrink(0)
				ui.Text(c, lead).FontSize(12).LineHeight(1.3).TextColor(lfg).
					SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			})
			ui.Text(c, detail).FontSize(12).LineHeight(1.3).TextColor(qqC.noticeText).
				SingleLine().Ellipsis("…").FillWidth()
		})
		if o.modes != nil {
			o.modes()
		}
		art := qq2006Art().tools
		tool := func(key, pic, tip string) bool {
			b := ui.ButtonBase(c.Key(key)).Size(22, 22).ForceRadius(2).Shrink(0).
				AlignItems(ui.Center).Justify(ui.Center).Label(tip).Tooltip(tip)
			if b.Hovered() {
				b.Background(w3Re(ui.Hex("#e2f0ff"))).Border(1, w3Re(qqC.drawerBorder))
			}
			b.Children(func() { qq2006Pic(c, art[pic], 16) })
			return b.Clicked()
		}
		ui.Row(c.Key("qq-tools")).Shrink(0).Gap(2).AlignItems(ui.Center).Children(func() {
			if tool("qq-tb-face", "face", i18n.T("qq2006.toolSound", "Audition classic message chime")) {
				a.qq2006Sfx("msg", true)
			}
			if tool("qq-tb-nudge", "nudge", i18n.T("qq2006.toolNudge", "Nudge window")) {
				a.qq2006Nudge(c, o.seed)
			}
			if tool("qq-tb-share", "share", i18n.T("qq2006.toolFiles", "Shared files")) {
				a.qq2006Sfx("folder", false)
				a.qq2006Dock(artTabFiles)
			}
			if tool("qq-tb-changes", "changes", i18n.T("qq2006.toolChanges", "Changes")) {
				a.qq2006Sfx("folder", false)
				a.qq2006Dock(artTabDiff)
			}
			if o.split != nil {
				if tool("qq-tb-splitr", "splitr", i18n.T("qq2006.toolSplitR", "Another chat beside this one")) {
					a.qq2006Sfx("folder", false)
					o.split("right")
				}
				if tool("qq-tb-splitd", "splitd", i18n.T("qq2006.toolSplitD", "Another chat below this one")) {
					a.qq2006Sfx("folder", false)
					o.split("bottom")
				}
			}
			if !o.more {
				return
			}
			tip := i18n.T("qq2006.toolMore", "More tools")
			b := ui.ButtonBase(c.Key("qq-tb-more")).Size(18, 22).ForceRadius(2).Shrink(0).
				AlignItems(ui.Center).Justify(ui.Center).Label(tip).Tooltip(tip)
			switch {
			case st.toolbar:
				b.Background(w3Re(qqC.white)).Border(1, w3Re(qqC.frameMid))
			case b.Hovered():
				b.Background(w3Re(ui.Hex("#e2f0ff"))).Border(1, w3Re(qqC.drawerBorder))
			}
			b.Children(func() {
				ico := luChevronDown
				if st.toolbar {
					ico = luChevronUp
				}
				ui.Icon(c, ico).Size(12, 12).TextColor(w3Re(qqC.sub))
			})
			if b.Clicked() {
				a.qq2006Sfx("folder", false)
				st.toolbar = !st.toolbar
			}
		})
	})
}

// qq2006Nudge shakes the chat's window, with its own sound, muted or not:
// that is what a nudge is for.
func (a *App) qq2006Nudge(c *ui.Context, seed string) {
	st := a.qq2006St()
	st.nudgeSeed = seed
	st.nudgeUntil = c.Now().Add(720 * time.Millisecond).UnixMilli()
	a.qq2006Sfx("security", true)
	c.AnimationFrame()
}

// qq2006Dock opens the side panel on tab, or closes it when it shows it.
func (a *App) qq2006Dock(tab string) {
	s := a.artS()
	if s.open && s.tab == tab {
		a.artSetOpen(false)
		return
	}
	a.artUnfoldOnFiles(s, tab)
	a.artSetTab(tab)
	a.artSetOpen(true)
}

// qq2006SplitWith opens the next tab's chat beside or below the one in
// front; nil when there is none that fits.
func (a *App) qq2006SplitWith() func(side string) {
	tabs := a.qq2006TabList()
	i := slices.IndexFunc(tabs, func(t qq2006Tab) bool { return t.on })
	if i < 0 || len(tabs) < 2 {
		return nil
	}
	return func(side string) {
		r := a.rcRoot()
		for k := 1; k < len(tabs); k++ {
			t := tabs[(i+k)%len(tabs)]
			if rest, ok := strings.CutPrefix(t.key, "hd-"); ok {
				host := strings.TrimSuffix(rest, ":"+t.seed)
				if !r.hdcSplitShown(host, t.seed) && r.hdcSplitCanOpen(host, t.seed, side) {
					r.hdcOpenSplit(host, t.seed, side)
					return
				}
			} else if !t.home && a.cvSplitCanOpen(t.seed, side) {
				a.cvOpenSplit(t.seed, side)
				return
			}
		}
	}
}

// qq2006ThreadBand is an Alma chat's band.
func (a *App) qq2006ThreadBand(c *ui.Context, p *theme.Palette, ts *threadState) qq2006Band {
	o := qq2006Band{more: true}
	if ts == nil {
		return o
	}
	o.seed = ts.id
	if t := a.threadByID(ts.id); t != nil {
		o.title = strings.TrimSpace(t.Title)
		o.lead = o.title
	}
	if ws := a.threadProjectWS(ts.id); ws != nil {
		if o.dir = ws.Name; ws.Path != "" {
			o.dir = qq2006ShortPath(ws.Path)
		}
	}
	if s := a.msgPend; s != nil {
		for _, r := range s.approvals {
			o.waiting = o.waiting || r.ThreadID == ts.id
		}
		for _, q := range s.questions {
			o.waiting = o.waiting || q.ThreadID == ts.id
		}
	}
	if ts.id == a.current {
		o.split = a.qq2006SplitWith()
		if a.tdPersonal() {
			o.modes = func() { a.tdSwitch(c, p) }
		}
	} else {
		o.more = false
	}
	return o
}

// qq2006ThreadTools is the modern strip (meta and tools), under the band
// while "…" is on.
func (a *App) qq2006ThreadTools(c *ui.Context, p *theme.Palette, ts *threadState) {
	if !qq2006On() || !a.qq2006St().toolbar || ts == nil || ts.id != a.current {
		return
	}
	ui.Row(c.Key("qq-tools-row")).Height(30).Shrink(0).Padding(2, 6).AlignItems(ui.Center).
		Background(w3Re(ui.Hex("#eaf4ff"))).BorderWidth(0, 0, 1, 0).BorderColor(w3Re(qqC.frameShadow)).Children(func() {
		a.tbStrip(c, p, false)
	})
}

// qq2006FarPath shortens another computer's folder: its home is not known
// here, only what homes look like.
func qq2006FarPath(p string) string {
	for _, root := range []string{"/Users/", "/home/"} {
		if rest, ok := strings.CutPrefix(p, root); ok {
			if _, in, ok := strings.Cut(rest, "/"); ok {
				return "~/" + in
			}
			return "~"
		}
	}
	return p
}

func qq2006ShortPath(p string) string {
	if h, err := os.UserHomeDir(); err == nil && h != "" && strings.HasPrefix(p, h) {
		rest := p[len(h):]
		if rest == "" || rest[0] == filepath.Separator || rest[0] == '/' {
			return "~" + rest
		}
	}
	return p
}

// qq2006StatusBar is the window's foot: who waits or is typing, the group
// and folder in front, and the speaker with the clock.
func (a *App) qq2006StatusBar(c *ui.Context, p *theme.Palette) {
	if !qq2006On() || a.qwQuickChat() {
		return
	}
	now := c.Now()
	c.After(qq2006ClockDelay(now)) // on the minute, for the clock
	t := a.qq2006Count()
	muted := a.qq2006SoundsMuted()
	group, dir := a.qq2006Place()

	bar := ui.Row(c.Key("qq2006-statusbar")).Height(26).Shrink(0).Padding(0, 4).Gap(4).AlignItems(ui.Center).
		LinearGradient(ui.LinearGradient{Angle: 180, From: w3Re(ui.Hex("#dcebfa")), To: w3Re(ui.Hex("#bad4f0"))}).
		BorderWidth(1, 0, 0, 0).BorderColor(w3Re(qqC.frameDark))
	well := func(key string, fn func()) ui.Element {
		w := qq2006BevelWell(ui.Row(c.Key(key)).Height(20).Padding(0, 6).Gap(4).AlignItems(ui.Center), w3Re(qqC.frameLight))
		w.Children(fn)
		return w
	}
	bar.Children(func() {
		well("qq-st-alert", func() {
			fg := w3Re(qqC.sub)
			txt := i18n.T("qq2006.statusOnline", "Online · All caught up")
			switch {
			case t.waiting > 0:
				fg = qqC.busy
				txt = i18n.T("qq2006.statusWaiting", "{{count}} waiting for your reply!", "count", strconv.Itoa(t.waiting))
			case t.typing > 0:
				fg = qqC.online
				txt = i18n.T("qq2006.statusTyping", "{{count}} typing…", "count", strconv.Itoa(t.typing))
			case t.unread > 0:
				fg = qqC.done
				txt = i18n.T("qq2006.statusUnread", "{{count}} unread", "count", strconv.Itoa(t.unread))
			}
			b := ui.ButtonBase(c.Key("qq-st-alert-btn")).Gap(4).AlignItems(ui.Center).Label(txt)
			b.Children(func() {
				qq2006Icon(c, "qq-penguin", 16)
				ui.Text(c, txt).FontSize(12).LineHeight(1.2).TextColor(fg).NoWrap()
			})
			if b.Clicked() && !a.qq2006Jump(t) {
				a.qq2006Sfx("folder", false)
			}
		}).Shrink(0)
		well("qq-st-mid", func() {
			mid := i18n.T("qq2006.statusWelcome", "QQ 2006 for Alma")
			switch {
			case group != "" && dir != "":
				mid = i18n.T("qq2006.statusPlace", "Group: {{name}} · Folder: {{path}}", "name", group, "path", dir)
			case group != "":
				mid = i18n.T("qq2006.statusGroup", "Group: {{name}}", "name", group)
			}
			ui.Text(c, mid).FontSize(12).LineHeight(1.2).TextColor(w3Re(qqC.sub)).
				SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		}).Grow(1).MinWidth(0)
		well("qq-st-right", func() {
			icon, tip := "sound-on", i18n.T("qq2006.muteTip", "Mute QQ 2006 sounds")
			if muted {
				icon, tip = "sound-off", i18n.T("qq2006.unmuteTip", "Unmute QQ 2006 sounds")
			}
			sb := ui.ButtonBase(c.Key("qq-st-snd")).Size(16, 16).AlignItems(ui.Center).Justify(ui.Center).Label(tip).Tooltip(tip)
			sb.Children(func() { qq2006Icon(c, icon, 14) })
			if sb.Clicked() {
				a.qq2006SetMuted(!muted, true)
			}
			ui.Text(c, now.Format("15:04")).FontSize(12).LineHeight(1.2).TextColor(w3Re(qqC.text)).NoWrap()
		}).Shrink(0)
	})
}

// qq2006UnixSecondRemainder helps schedule the status bar clock cleanly.
func qq2006ClockDelay(now time.Time) time.Duration {
	return time.Minute - time.Duration(now.Second())*time.Second - time.Duration(now.Nanosecond())
}

// qq2006NotificationCard draws a floating notification as a classic QQ 2006
// "QQ 系统消息" popup card. Returns true if it handled the card.
func (a *App) qq2006NotificationCard(c *ui.Context, p *theme.Palette, it *qwNtItem) bool {
	if !a.qq2006ThemeActive(p.Dark) {
		return false
	}
	isErr := it.n.Status != nil && it.n.Status.Tone == "error"
	bodyBg := qqC.noticeBg
	if isErr {
		bodyBg = ui.Hex("#fff2f2")
	}

	outer := ui.Column(c.Key("qq-nt-card")).Width(qwNtCardW).Padding(1).Background(qqC.frameMid).
		Border(1, qqC.frameOuter).Shadow(2, 3, 6, 0, ui.RGBA(12, 36, 74, 0.35))
	outer.Children(func() {
		inner := ui.Column(c).FillWidth().Background(bodyBg).
			InsetShadow(1, 1, 0, 0, qqC.frameHi).InsetShadow(-1, -1, 0, 0, qqC.frameShadow)
		inner.Children(func() {
			// Glossy blue title header (22px).
			hdrTitle := i18n.T("qq2006.systemNotice", "QQ System Message")
			if it.n.Subtitle != "" {
				hdrTitle = it.n.Subtitle
			}
			ui.Row(c.Key("qq-nt-hdr")).Height(22).FillWidth().Padding(0, 5).Gap(5).AlignItems(ui.Center).
				LinearGradient(ui.LinearGradient{
					Angle: 180,
					Stops: []ui.GradientStop{
						{Color: qqC.titleTop, At: 0},
						{Color: qqC.titleMid, At: 0.5},
						{Color: qqC.titleBot, At: 1},
					},
				}).BorderWidth(0, 0, 1, 0).BorderColor(qqC.frameOuter).Children(func() {
				ui.Image(c, qqSprites().buddy).Size(15, 15).Shrink(0)
				ui.Text(c, hdrTitle).FontSize(11).FontWeight(700).LineHeight(1.2).TextColor(colorWhite).
					SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				cls := ui.ButtonBase(c.Key("qq-nt-cls")).Label(i18n.T("windowControls.close", "Close"))
				qq2006WinButton(c, cls, "qq2006", "close", cls.Hovered(), cls.Pressed(), false)
				if cls.Clicked() {
					a.qq2006Sfx("folder", false)
					a.qwNtDismiss(it, 0)
				}
			})

			// Cream-yellow notice body.
			body := ui.Row(c.Key("qq-nt-body")).FillWidth().Padding(8, 10).Gap(8).AlignItems(ui.Center).
				Background(bodyBg).Cursor(ui.CursorGrab)
			if body.Hovered() {
				body.Background(ui.Hex("#fff3cc"))
			}
			if body.Clicked() && !it.exiting && it.dragRaw == 0 {
				a.qq2006Sfx("folder", false)
				if it.n.OnClick != nil {
					it.n.OnClick()
				}
				a.qwNtDismiss(it, 0)
			}
			a.qwNtDragFrom(body, it)
			body.Children(func() {
				ui.Box(c).Size(30, 30).Shrink(0).Padding(1).Background(qqC.white).
					Border(1, qqC.frameMid).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Image(c, theme.AlmaIcon()).Size(26, 26)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, it.n.Title).FontSize(12).FontWeight(700).LineHeight(1.25).TextColor(qqC.text).
						MaxLines(1).Ellipsis("…").FillWidth()
					if it.n.Message != "" {
						ui.Text(c, it.n.Message).FontSize(11).LineHeight(1.3).TextColor(qqC.sub).
							MaxLines(3).Ellipsis("…").FillWidth()
					}
				})
			})
			if len(it.n.Actions) > 0 {
				ui.Row(c).FillWidth().Justify(ui.End).Gap(6).Padding(0, 10, 8, 10).Background(bodyBg).Children(func() {
					for _, act := range it.n.Actions {
						a.qwNtActionButton(c.Key(act.ID), p, it, act)
					}
				})
			}
		})
	})
	return true
}

// qq2006MoreMenuPanel wraps the More menu with the classic 22px vertical blue
// left banner when QQ 2006 is active.
func qq2006MoreMenuWrap(c *ui.Context, content func()) {
	if !qq2006On() {
		content()
		return
	}
	ui.Row(c.Key("qq-more-wrap")).FillWidth().AlignItems(ui.Stretch).Children(func() {
		ui.Column(c.Key("qq-more-banner")).Width(22).Shrink(0).Padding(8, 0).AlignItems(ui.Center).Justify(ui.End).
			LinearGradient(ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: w3Re(qqC.titleTop), At: 0},
					{Color: w3Re(qqC.titleMid), At: 0.45},
					{Color: w3Re(qqC.titleBot), At: 1},
				},
			}).BorderWidth(0, 1, 0, 0).BorderColor(w3Re(qqC.frameOuter)).Children(func() {
			ui.Image(c, qqSprites().buddy).Size(16, 16).Margin(0, 0, 4, 0)
			ui.Text(c, "Q").FontSize(10).FontWeight(700).LineHeight(1.1).TextColor(colorWhite)
			ui.Text(c, "Q").FontSize(10).FontWeight(700).LineHeight(1.1).TextColor(colorWhite)
		})
		ui.Column(c).Grow(1).MinWidth(0).Padding(3, 3, 4, 3).Gap(2).Children(content)
	})
}

// tcQQ2006Row renders the QQ 2006 options row in Settings → Color scheme
// (sound effects toggle + quick audition button), beside Win98's trail option.
func (a *App) tcQQ2006Row(c *ui.Context, p *theme.Palette) {
	T := i18n.T
	sGroup(c, p, "", func() {
		on := a.sw.get("themeConfig.qq2006Sounds") != false
		if sSwitchRow(c, p, T("settings.themeConfig.qq2006Sounds", "QQ 2006 sound effects"), "", on, false) {
			a.tcSet("qq2006Sounds", !on)
			if !on {
				a.qq2006Sfx("msg", true)
			}
		}
		if !on {
			return
		}
		sRow(c, p, T("settings.themeConfig.qq2006Audition", "Classic chime"), "", func() {
			ui.Row(c).Gap(6).Wrap().Justify(ui.End).AlignItems(ui.Center).Children(func() {
				for _, s := range qq2006Auditions() {
					if sButton(c.Key("qq-aud-"+s.value), p, btnOutline, s.label, false).Clicked() {
						a.qq2006Sfx(s.value, true)
					}
				}
			})
		})
	})
	if a.sw.get("themeConfig.qq2006Sounds") == false {
		return
	}
	sAdvanced(c.Key("qq2006-adv"), p, "qq2006", nil, func() {
		sRow(c, p, T("qq2006.preset", "When agents finish"), "", func() {
			if v, ok := sSegmented(c, p, "qq2006-preset", a.qq2006Preset(), []selOpt{
				{value: "classic", label: T("qq2006.presetClassic", "Beep")},
				{value: "knock", label: T("qq2006.presetKnock", "Knock")},
				{value: "quiet", label: T("qq2006.presetQuiet", "Silent")},
			}); ok {
				a.tcSet("qq2006Preset", v)
				a.qq2006Sfx(cmp.Or(qq2006ChangeSound(v, qq2006Done), "cough"), true)
			}
		})
	})
}

// qq2006Auditions are the sounds Settings lets the user hear.
func qq2006Auditions() []selOpt {
	T := i18n.T
	return []selOpt{
		{value: "msg", label: T("qq2006.sfxMsg", "Beep")},
		{value: "cough", label: T("qq2006.sfxCough", "Cough")},
		{value: "knock", label: T("qq2006.sfxKnock", "Knock")},
		{value: "call", label: T("qq2006.sfxCall", "Call")},
		{value: "global", label: T("qq2006.sfxGlobal", "Broadcast")},
		{value: "security", label: T("qq2006.sfxNudge", "Nudge")},
	}
}
