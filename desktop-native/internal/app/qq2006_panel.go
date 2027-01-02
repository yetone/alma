package app

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// qq2006_panel.go: the QQ 2006 main panel, the window on the left: its blue
// title with the presence at the end, the profile card, and the foot with
// the green Menu button, Find, the horn and the speaker. After
// wilbeibi/herdr-qq2006.

// qq2006Tally is who is busy and who waits for the user: the chats of this
// computer and the agents of every computer in view.
type qq2006Tally struct {
	typing, waiting, unread int
	jump                    func() // to the first that waits, or else the first unread
}

func (a *App) qq2006Count() qq2006Tally {
	var t qq2006Tally
	var waits, news func()
	for _, on := range a.generating {
		if on {
			t.typing++
		}
	}
	pend := map[string]bool{}
	if s := a.msgPend; s != nil {
		for _, r := range s.approvals {
			pend[r.ThreadID] = true
		}
		for _, q := range s.questions {
			pend[q.ThreadID] = true
		}
	}
	t.waiting += len(pend)
	for i := range a.threads {
		id := a.threads[i].ID
		if pend[id] && waits == nil {
			waits = func() { a.navigate(id) }
		}
		if id != a.current && a.threadUnread(id) {
			t.unread++
			if news == nil {
				news = func() { a.navigate(id) }
			}
		}
	}
	r := a.rcRoot()
	if r.hds.reg != nil {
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
				if herdr.IsUnread(&seen, pn) {
					t.unread++
					if news == nil {
						id := pn.ID
						news = func() { r.hdsOpenPane(host, id) }
					}
				}
			}
			for _, pn := range herdr.NeedsYou(snap) {
				if pn.AgentStatus != herdr.StatusBlocked || away(pn.TabID) {
					continue
				}
				t.waiting++
				if waits == nil {
					id := pn.ID
					waits = func() { r.hdsOpenPane(host, id) }
				}
			}
		}
	}
	t.jump = waits
	if t.jump == nil {
		t.jump = news
	}
	return t
}

// qq2006Jump goes to whoever waits for the user, with the message sound;
// with nobody waiting it does nothing and says so.
func (a *App) qq2006Jump(t qq2006Tally) bool {
	if t.jump == nil {
		return false
	}
	a.qq2006Sfx("msg", false)
	t.jump()
	return true
}

// qq2006Place is where the window in front is: the group (the project, or
// herdr's workspace) and the folder, with the computer before it when it is
// another one and the branch behind it.
func (a *App) qq2006Place() (group, dir string) {
	r := a.rcRoot()
	if r.hds.reg != nil && r.hdsSidebarOn() {
		sel := r.hdsSelected()
		if sel.Store == nil {
			return "", ""
		}
		snap := sel.State.Snapshot
		var ws *herdr.Workspace
		if sel.Pane != nil {
			ws = snap.FindWorkspace(sel.Pane.WorkspaceID)
			dir = a.qq2006PaneDir(sel.Host, sel.Pane)
		} else if ws = r.hdsProjectOf(sel); ws == nil {
			ws = r.hdsNewTabWs(sel)
		}
		if ws != nil {
			group = hdsWsTitle(snap, sel.Host, ws)
		}
		return group, dir
	}
	group = a.qq2006ActiveWorkspaceName()
	if a.current != "" {
		if ws := a.threadProjectWS(a.current); ws != nil && ws.Path != "" {
			dir = qq2006ShortPath(ws.Path)
		}
	}
	return group, dir
}

// qq2006PaneDir is a herdr pane's folder, as the skin writes it: the
// computer first when it is not this one.
func (a *App) qq2006PaneDir(h *herdr.Host, pn *herdr.Pane) string {
	if pn.Cwd == "" {
		return ""
	}
	if h == nil || h.ID == herdr.LocalHostID {
		return qq2006ShortPath(pn.Cwd)
	}
	return hdsHostName(h) + ": " + qq2006FarPath(pn.Cwd)
}

// qq2006SidebarTitleBar draws the main panel's own blue title bar: the
// penguin, "QQ 2006", and the presence at its end. Returns true when drawn,
// so callers skip the modern 39px empty drag strip.
func (a *App) qq2006SidebarTitleBar(c *ui.Context, p *theme.Palette) bool {
	if !qq2006On() {
		return false
	}
	qq2006GlossyTitleBar(c, "qq2006-sb-title", 28, i18n.T("qq2006.windowTitle", "QQ 2006"), true, true, func() {
		a.qq2006Presence(c)
		_, tip := a.a1SbTip("Toggle sidebar") // a1_main.go
		b := ui.ButtonBase(c.Key("qq-sb-min")).Label("Toggle sidebar")
		if k, ok := a.palBinding(sbIconBinding["Toggle sidebar"]); ok {
			a1KbdTip(c, p, b, tip, k)
		} else {
			b.Tooltip(tip)
		}
		qq2006WinButton(c, b, "qq2006", "min", b.Hovered(), b.Pressed(), w3Cur.blurred)
		if b.Clicked() {
			a.sidebarShown = false
		}
	})
	return true
}

// qq2006Presence is the Online / Busy chip: busy is every sound off.
func (a *App) qq2006Presence(c *ui.Context) {
	muted := a.qq2006SoundsMuted()
	label, tip := i18n.T("qq2006.online", "Online"), i18n.T("qq2006.onlineTip", "Switch to Busy (mute QQ 2006 sounds)")
	if muted {
		label, tip = i18n.T("qq2006.busy", "Busy"), i18n.T("qq2006.busyTip", "Switch to Online (enable QQ 2006 sounds)")
	}
	b := ui.ButtonBase(c.Key("qq-presence")).Height(19).Padding(0, 4).Gap(4).Shrink(0).AlignItems(ui.Center).
		ForceRadius(2).Label(label).Tooltip(tip)
	if b.Hovered() {
		b.Background(ui.Hex("#1254a2"))
	}
	b.Children(func() {
		if muted {
			qq2006Icon(c, "sound-off", 14)
		} else {
			ui.Box(c).Size(9, 9).ForceRadius(4.5).Background(ui.Hex("#38d463")).Border(1, qqC.white).Shrink(0)
		}
		ui.Text(c, label).FontSize(12).LineHeight(1.2).TextColor(colorWhite).NoWrap()
	})
	if b.Clicked() {
		a.qq2006SetMuted(!muted, false)
	}
}

// qq2006ProfileCard is the user's card under the title: the framed penguin,
// the name with its sun, moon and star, the group, and the services.
func (a *App) qq2006ProfileCard(c *ui.Context, p *theme.Palette) {
	if !qq2006On() || !a.sidebarShown {
		return
	}
	sub := i18n.T("qq2006.tagline", "Ready to code today?")
	if group, _ := a.qq2006Place(); group != "" {
		sub = i18n.T("qq2006.groupPrefix", "Group: {{name}}", "name", group)
	}
	card := ui.Row(c.Key("qq2006-profile")).Shrink(0).Padding(7, 8, 5, 8).Gap(8).AlignItems(ui.Center).
		LinearGradient(ui.LinearGradient{Angle: 180, From: w3Re(ui.Hex("#eaf4ff")), To: w3Re(ui.Hex("#c4dcf5"))}).
		BorderWidth(0, 0, 1, 0).BorderColor(w3Re(qqC.drawerBorder))
	card.Children(func() {
		ui.Box(c.Key("qq-av-frame")).Size(42, 42).Shrink(0).Background(qqC.white).
			Border(1, w3Re(qqC.frameDark)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			qq2006Pic(c, qq2006Art().penguin, 36)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).MinWidth(0).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, qq2006UserNick()).FontSize(12).LineHeight(1.25).
					TextColor(w3Re(qqC.text)).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				for _, n := range []string{"level-sun", "level-moon", "level-star"} {
					qq2006Icon(c, n, 12)
				}
			})
			ui.Text(c, sub).FontSize(12).LineHeight(1.25).TextColor(w3Re(qqC.sub)).
				SingleLine().Ellipsis("…").FillWidth()
			a.qq2006Services(c)
		})
	})
}

// qq2006Services is the card's row of little services.
func (a *App) qq2006Services(c *ui.Context) {
	ui.Row(c).Gap(3).Margin(0, 0, 0, -2).AlignItems(ui.Center).Children(func() {
		sp := qqSprites()
		svc := func(key string, bmp *ui.Bitmap, tip string, onClick func()) {
			b := ui.ButtonBase(c.Key(key)).Size(20, 18).ForceRadius(2).Shrink(0).
				AlignItems(ui.Center).Justify(ui.Center).Label(tip).Tooltip(tip)
			if b.Hovered() {
				b.Background(w3Re(ui.Hex("#b7d6f5")))
			}
			b.Children(func() { ui.Image(c, bmp).Size(16, 16) })
			if b.Clicked() {
				onClick()
			}
		}
		svc("qq-svc-zone", sp.svcZone, i18n.T("qq2006.svcZone", "Space"), func() {
			a.qq2006Sfx("global", false)
			a.showSuccess(i18n.T("qq2006.svcZone", "Space"),
				i18n.T("qq2006.svcZoneMsg", "Space popularity +1 today — welcome back to Alma!"))
		})
		svc("qq-svc-mail", sp.svcMail, i18n.T("qq2006.svcMail", "Inbox"), func() {
			if !a.qq2006Jump(a.qq2006Count()) {
				a.qq2006Sfx("msg", false)
				a.showToast(i18n.T("qq2006.svcMailEmpty", "Inbox is clear — no unread threads waiting"))
			}
		})
		svc("qq-svc-pet", sp.svcPet, i18n.T("qq2006.svcPet", "Pet"), func() {
			a.qq2006Sfx("knock", false)
			a.showSuccess(i18n.T("qq2006.svcPet", "Pet"),
				i18n.T("qq2006.svcPetMsg", "All clear! Your pixel buddy is watching your agents."))
		})
		svc("qq-svc-music", sp.svcMusic, i18n.T("qq2006.svcMusic", "Audition classic chime"), func() {
			a.qq2006Sfx("msg", true)
		})
		svc("qq-svc-game", sp.svcGame, i18n.T("qq2006.svcGame", "Minesweeper"), func() {
			a.qq2006Sfx("folder", false)
			a.palRun("open-minesweeper", i18n.T("minesweeper.title", "Minesweeper"))
		})
	})
}

// qq2006MoreButton renders the green glossy "菜单" button in the panel's
// foot. Returns (element, true) when rendered.
func (a *App) qq2006MoreButton(c *ui.Context, p *theme.Palette) (ui.Element, bool) {
	if !qq2006On() {
		return ui.Element{}, false
	}
	m := &a.menus
	label := i18n.T("qq2006.menu", "Menu")
	b := ui.ButtonBase(c.Key("qq-menu-btn")).Height(24).Padding(0, 8, 0, 5).Gap(4).Shrink(0).ForceRadius(3).
		AlignItems(ui.Center).Justify(ui.Center).Label(label).Tooltip(label)
	hovered := b.Hovered()
	down := b.Pressed() || m.open
	var top, mid, bot, border ui.Color
	switch {
	case down:
		top, mid, bot, border = ui.Hex("#257314"), ui.Hex("#36941f"), ui.Hex("#5ec443"), ui.Hex("#184f0c")
	case hovered:
		top, mid, bot, border = ui.Hex("#a6f078"), ui.Hex("#4cc22f"), ui.Hex("#2c8a18"), ui.Hex("#1d5e0e")
	default:
		top, mid, bot, border = ui.Hex("#8de05a"), ui.Hex("#3ea324"), ui.Hex("#267814"), ui.Hex("#1d5e0e")
	}
	b.Border(1, border).LinearGradient(ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: top, At: 0},
			{Color: mid, At: 0.48},
			{Color: bot, At: 1},
		},
	})
	if down {
		b.InsetShadow(1, 1, 0, 0, ui.RGBA(0, 0, 0, 0.25))
	} else {
		b.InsetShadow(0, 1, 0, 0, ui.RGBA(255, 255, 255, 0.55))
	}
	switch {
	case hovered && !m.btnHover:
		a.pmOpen()
	case !hovered && m.btnHover:
		a.pmScheduleClose(c)
	}
	m.btnHover = hovered
	if b.Clicked() {
		a.qq2006Sfx("folder", false)
		a.pmOpen()
	}
	b.Children(func() {
		qq2006Icon(c, "qq-penguin", 16)
		ui.Text(c, label).FontSize(12).LineHeight(1.2).TextColor(colorWhite).NoWrap()
	})
	return b, true
}

// qq2006FooterExtras is Find, beside the green Menu button; its glass alone
// where the foot is short.
func (a *App) qq2006FooterExtras(c *ui.Context, p *theme.Palette, short bool) {
	if !qq2006On() {
		return
	}
	label := i18n.T("qq2006.find", "Find")
	b := ui.ButtonBase(c.Key("qq-find-btn")).Height(24).Padding(0, 6).Gap(4).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).Label(label).Tooltip(i18n.T("qq2006.findTip", "Find threads and commands"))
	ink := qq2006ButtonStyle(b, b.Hovered(), b.Pressed())
	b.Children(func() {
		qq2006Icon(c, "search", 14)
		if !short {
			ui.Text(c, label).FontSize(12).LineHeight(1.2).TextColor(ink).NoWrap()
		}
	})
	if b.Clicked() {
		a.qq2006Sfx("folder", false)
		a.openPalette()
	}
}

// qq2006FooterW is what the horn and the speaker take of the foot.
const qq2006FooterW = 2*26 + 4

// qq2006SpeakerW is the speaker and the gap before it, and qq2006FooterGaps
// the gaps between what is in the foot, which its fit doesn't count.
const (
	qq2006SpeakerW   = 26 + 4
	qq2006FooterGaps = 20
)

// qq2006FooterEnd is the foot's right end: the horn, with how many wait for
// the user (a click goes to the first), and the speaker, every sound's switch.
func (a *App) qq2006FooterEnd(c *ui.Context, speaker bool) {
	if !qq2006On() {
		return
	}
	t := a.qq2006Count()
	tip := i18n.T("qq2006.hornTip", "Go to the next friend waiting for you")
	b := ui.ButtonBase(c.Key("qq-horn")).Height(24).MinWidth(26).Padding(0, 5).Gap(3).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).Label(tip).Tooltip(tip)
	qq2006ButtonStyle(b, b.Hovered(), b.Pressed())
	b.Children(func() {
		qq2006Icon(c, "horn", 14)
		if t.waiting > 0 {
			ui.Text(c, strconv.Itoa(t.waiting)).FontSize(12).LineHeight(1.2).TextColor(qqC.busy).NoWrap()
		}
	})
	if b.Clicked() && !a.qq2006Jump(t) {
		a.qq2006Sfx("msg", true)
	}
	if !speaker { // the status bar has one too
		return
	}
	muted := a.qq2006SoundsMuted()
	icon, stip := "sound-on", i18n.T("qq2006.muteTip", "Mute QQ 2006 sounds")
	if muted {
		icon, stip = "sound-off", i18n.T("qq2006.unmuteTip", "Unmute QQ 2006 sounds")
	}
	s := ui.ButtonBase(c.Key("qq-speaker")).Size(26, 24).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).Label(stip).Tooltip(stip)
	qq2006ButtonStyle(s, s.Hovered(), s.Pressed())
	s.Children(func() { qq2006Icon(c, icon, 14) })
	if s.Clicked() {
		a.qq2006SetMuted(!muted, true)
	}
}

// qq2006MenuPlaces are the pages herdr's foot has as icons elsewhere: under
// this theme the foot is the panel's own, and they are in its menu.
func (a *App) qq2006MenuPlaces(item func(icon *ui.SVG, label string) bool, done func()) {
	r := a.rcRoot()
	if !qq2006On() || r.hds.reg == nil || !r.hdsSidebarOn() || hdsSideOf(r.cvRoute()) == hdsSideScreen {
		return
	}
	sel := r.hdsSelected()
	if sel.Reg == nil {
		return
	}
	if st := r.bdEntryOf(sel); st != nil && item(bdIKanban, i18n.T("board.title", "Boards")) {
		done()
		r.bdEntryOpen(st)
	}
	if r.lgEntryOn(sel) && item(lgIFlag, i18n.T("legion.title", "Legion")) {
		done()
		r.lgOpen()
	}
}

// qq2006SetMuted turns every QQ sound off or on; coming back on is heard
// when the speaker did it (the presence chip is silent, as in the skin).
func (a *App) qq2006SetMuted(mute, heard bool) {
	st := a.qq2006St()
	st.busy = mute
	if mute {
		return
	}
	if a.settingAt("themeConfig.qq2006Sounds") == false { // else the speaker would not turn
		if w := a.settingsWrite(map[string]any{"themeConfig": map[string]any{"qq2006Sounds": true}}); w != nil {
			go func() { _ = w() }()
		}
	}
	if heard {
		a.qq2006Sfx("folder", false)
	}
}

// qq2006PaneBand is an agent's band.
func (a *App) qq2006PaneBand(c *ui.Context, p *theme.Palette, sel *hdcSel, ps *hdcPaneSt, chatCapable bool, current string, info *herdr.AgentSettings) qq2006Band {
	pane := sel.Pane
	o := qq2006Band{
		seed: pane.ID, agent: pane.Agent, title: pane.ConversationTitle(), dirKey: pane.Cwd,
		dir: herdr.ChatShortCwd(pane.Cwd), lead: pane.ConversationTitle(),
		waiting: pane.AgentStatus == string(herdr.StatusBlocked),
		split:   a.qq2006SplitWith(), more: true,
	}
	if info != nil {
		o.branch = info.GitBranch
	}
	if chatCapable {
		o.modes = func() {
			on := 0
			if current == "screen" {
				on = 1
			}
			labels := []string{i18n.T("herdr.pane.chat", "Chat"), i18n.T("herdr.pane.screen", "Terminal")}
			i, _ := hdcSegmentsOpts(c, p, "qq-mode", i18n.T("herdr.pane.view", "View"), labels, labels,
				[]bool{false, !hdcPaneHasLiveTerminal(sel, ps)}, on, false)
			if i >= 0 {
				a.qq2006Sfx("folder", false)
				a.hdcSetPaneMode(sel, ps, []string{"chat", "screen"}[i], true)
			}
		}
	}
	return o
}

// qq2006HerdrFoot is the panel's foot on the agents' side: Menu (Settings
// and the pages are in it), Find, the computer, the horn and the speaker.
func (a *App) qq2006HerdrFoot(c *ui.Context, p *theme.Palette, sel hdsSel) bool {
	if !qq2006On() {
		return false
	}
	row := ui.Row(c.Key("hds-foot")).Shrink(0).Height(35).Padding(0, 5).Gap(4).AlignItems(ui.Center)
	qq2006FooterSkin(row)
	row.Children(func() {
		more := a.palMoreButton(c, p)
		a.palMoreMenu(c, p, more)
		a.qq2006FooterExtras(c, p, false)
		a.cvUpdateBadgeButton(c, p)
		ui.Spacer(c)
		if a.sbFooterUndoCue(c, p, true) {
			return
		}
		if sel.Reg != nil {
			a.footComputer(c, p, a.hdsFootHost(sel))
		}
		a.qq2006FooterEnd(c, true)
	})
	return true
}
