package app

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// qq2006_tabs.go: the row over the chat window under QQ 2006: a tab for
// every chat of the group in front (herdr), or for the chats opened since
// the app started (Alma's own), then New chat, QQ Show and Skin.

const (
	qq2006StripH    = 34
	qq2006TabH      = 26
	qq2006TabMinW   = 84
	qq2006TabMaxW   = 204
	qq2006TabGap    = 4
	qq2006TabsKept  = 12 // Alma chats with a tab at once
	qq2006DressPref = "qq2006.dress"
)

type qq2006Tab struct {
	key, title, agent string
	seed, dir         string
	status            herdr.AgentStatus
	on, home          bool
	open, shut        func()
	menu              func(x, y float32)
}

// qq2006TabList is the row's tabs; those closed are left out until they are
// opened again some other way.
func (a *App) qq2006TabList() []qq2006Tab {
	st := a.qq2006St()
	r := a.rcRoot()
	if a.current == "" && r.hds.reg != nil && r.hdsSidebarOn() {
		if tabs := a.qq2006PaneTabs(r); len(tabs) > 0 {
			return tabs
		}
	}
	if a.current != "" {
		delete(st.hidden, a.current)
		if !slices.Contains(st.tabs, a.current) {
			st.tabs = append(st.tabs, a.current)
			if len(st.tabs) > qq2006TabsKept {
				st.tabs = st.tabs[1:]
			}
		}
	}
	var out []qq2006Tab
	for _, id := range st.tabs {
		t := a.threadByID(id)
		if st.hidden[id] || (t == nil && id != a.current) {
			continue
		}
		tab := qq2006Tab{key: "t-" + id, title: "Alma", seed: id, on: id == a.current}
		if t != nil {
			if s := strings.TrimSpace(t.Title); s != "" && s != api.NewThreadTitle {
				tab.title = s
			}
		}
		if ws := a.threadProjectWS(id); ws != nil {
			tab.dir = ws.Path
		}
		switch {
		case a.generating[id]:
			tab.status = herdr.StatusWorking
		case id != a.current && a.threadUnread(id):
			tab.status = herdr.StatusDone
		}
		tab.open = func() { a.navigate(id) }
		tab.shut = func() { a.qq2006TabShut(id, tab.on) }
		tab.menu = func(x, y float32) { a.sbOpenMenu(id, x, y) }
		out = append(out, tab)
	}
	if a.current == "" {
		out = append(out, qq2006Tab{key: "home", title: "Alma", on: true, home: true, open: func() {}})
	}
	return out
}

// qq2006TabShut takes an Alma chat's tab away; the chat stays in the list.
func (a *App) qq2006TabShut(id string, on bool) {
	st := a.qq2006St()
	i := slices.Index(st.tabs, id)
	if i < 0 {
		return
	}
	st.tabs = slices.Delete(st.tabs, i, i+1)
	if !on {
		return
	}
	if n := len(st.tabs); n > 0 {
		a.navigate(st.tabs[min(i, n-1)])
		return
	}
	a.newChat()
}

// qq2006PaneTabs is the chats of the herdr workspace in front.
func (a *App) qq2006PaneTabs(r *App) []qq2006Tab {
	sel := r.hdsSelected()
	if sel.Store == nil || sel.Host == nil {
		return nil
	}
	snap := sel.State.Snapshot
	open := hdsActivePane(sel, r.cvRoute())
	var ws *herdr.Workspace
	if pn := snap.FindPane(open); pn != nil {
		ws = snap.SpaceOf(pn.WorkspaceID)
	}
	if ws == nil {
		ws = r.hdsNewTabWs(sel)
	}
	if ws == nil {
		return nil
	}
	act := sel.Activity.State()
	host, now := sel.Host.ID, time.Now().UnixMilli()
	st := a.qq2006St()
	var out []qq2006Tab
	for _, cv := range herdr.Conversations(snap, &act, ws.ID) {
		key := host + ":" + cv.Pane.ID
		on := cv.Pane.ID == open
		if on {
			delete(st.hidden, key)
		}
		if st.hidden[key] {
			continue
		}
		status := cv.Pane.AgentStatus
		if status == herdr.StatusDone && !cv.Unread {
			status = herdr.StatusIdle
		}
		out = append(out, qq2006Tab{
			key: "hd-" + key, title: cv.Title, agent: cv.Pane.Agent, seed: cv.Pane.ID, dir: cv.Pane.Cwd,
			status: status, on: on,
			open: func() { r.hdsOpenPane(host, cv.Pane.ID) },
			menu: func(x, y float32) { r.hdsOpenCtx(r.hdsTabCtxMenu(sel, cv, nil, x, y, now)) },
		})
	}
	for i := range out {
		out[i].shut = func() {
			if st.hidden == nil {
				st.hidden = map[string]bool{}
			}
			st.hidden[strings.TrimPrefix(out[i].key, "hd-")] = true
			if !out[i].on {
				return
			}
			switch {
			case i+1 < len(out):
				out[i+1].open()
			case i > 0:
				out[i-1].open()
			default:
				r.navigate("/agents")
			}
		}
	}
	return out
}

// qq2006Tabs draws the row's tabs and its buttons.
func (a *App) qq2006Tabs(c *ui.Context, p *theme.Palette) {
	st := a.qq2006St()
	tabs := a.qq2006TabList()
	row := ui.Row(c.Key("qq-tabs")).Grow(1).MinWidth(0).Height(qq2006TabH).Gap(qq2006TabGap).AlignItems(ui.End).Clip()
	avail := row.Bounds().W
	// More than fit: as many as do, the one in front among them.
	n := len(tabs)
	if fit := int((avail + qq2006TabGap) / (qq2006TabMinW + qq2006TabGap)); avail > 0 && n > max(fit, 1) {
		n = max(fit, 1)
	}
	if on := slices.IndexFunc(tabs, func(t qq2006Tab) bool { return t.on }); on >= 0 {
		st.tabFirst = min(st.tabFirst, on)
		st.tabFirst = max(st.tabFirst, on-n+1)
	}
	st.tabFirst = max(0, min(st.tabFirst, len(tabs)-n))
	row.Children(func() {
		for _, t := range tabs[st.tabFirst : st.tabFirst+n] {
			a.qq2006TabItem(c, t)
		}
	})
	padR := a.titleCornerRight(8)
	if a.artS().open {
		padR = 8
	}
	ui.Row(c.Key("qq-strip-btns")).Shrink(0).Gap(4).Margin(0, padR, 3, 0).AlignItems(ui.Center).Children(func() {
		a.sbNewButton(c, p, p) // sidebar_layer.go: the pen, drawn by qq2006NewChatButton
		show := i18n.T("qq2006.show", "QQ Show")
		if a.qq2006StripButton(c, "qq-top-show", show, i18n.T("qq2006.showTip", "Another look for this friend"), func(ui.Color) {
			if bm := qq2006Art().tools["show"]; bm != nil {
				qq2006Pic(c, bm, 16)
			}
		}).Clicked() {
			a.qq2006Sfx("folder", false)
			a.qq2006DressNext(tabs)
		}
		skin := i18n.T("qq2006.switchSkin", "Skin")
		if a.qq2006StripButton(c, "qq-top-skin", skin, i18n.T("qq2006.toolSkin", "Switch theme"), nil).Clicked() {
			a.qq2006Sfx("folder", false)
			a.th.req = true
		}
	})
}

func (a *App) qq2006TabItem(c *ui.Context, t qq2006Tab) {
	b := ui.ButtonBase(c.Key("qq-tab-"+t.key)).Height(qq2006TabH-2).MinWidth(qq2006TabMinW).MaxWidth(qq2006TabMaxW).
		Shrink(1).Padding(0, 5, 0, 6).Gap(5).AlignItems(ui.Center).ForceRadius(4, 4, 0, 0).Label(t.title).Tooltip(t.title)
	top, bot := ui.Hex("#e3f0fc"), ui.Hex("#c0daf5")
	edge, ink := qqC.drawerBorder, qqC.sub
	switch {
	case t.on:
		top, bot, edge, ink = qqC.white, ui.Hex("#f2f8ff"), qqC.frameOuter, qqC.text
		b.Height(qq2006TabH)
	case t.status == herdr.StatusBlocked:
		top, bot, edge, ink = qqC.drawerHoverTop, qqC.drawerHoverBot, qqC.flashBorder, qqC.flashText
	case b.Hovered():
		top, bot = ui.Hex("#f4f9ff"), ui.Hex("#d5e7fa")
	}
	b.LinearGradient(ui.LinearGradient{Angle: 180, From: w3Re(top), To: w3Re(bot)}).
		BorderWidth(1, 1, 0, 1).BorderColor(w3Re(edge))
	var x ui.Element
	b.Children(func() {
		if t.home || t.agent == "" {
			qq2006Icon(c, "qq-penguin", 16)
		} else {
			qq2006Face(c, "face", a.qq2006BuddyOf(t.seed, t.dir, t.title), t.agent, 18, ui.Color{}, 1)
		}
		ui.Text(c, t.title).FontSize(12).LineHeight(1.25).TextColor(w3Re(ink)).
			SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
		if dot := qq2006StatusInk(t.status); t.status != "" && t.status != herdr.StatusIdle && dot != (ui.Color{}) {
			ui.Box(c).Size(6, 6).Shrink(0).ForceRadius(3).Background(dot)
		}
		if t.shut == nil {
			return
		}
		tip := i18n.T("qq2006.tabClose", "Close tab")
		x = ui.ButtonBase(c.Key("x")).Size(14, 14).Shrink(0).ForceRadius(2).
			AlignItems(ui.Center).Justify(ui.Center).Label(tip).Tooltip(tip)
		xInk := qqC.sub
		if x.Hovered() {
			x.Background(ui.Hex("#df5b4f"))
			xInk = colorWhite
		}
		x.Children(func() { ui.Icon(c, luX).Size(10, 10).TextColor(w3Re(xInk)) })
		if x.Clicked() {
			a.qq2006Sfx("folder", false)
			t.shut()
		}
	})
	if b.Clicked() && (t.shut == nil || !x.Clicked()) && !t.on {
		a.qq2006Sfx("folder", false)
		t.open()
	}
	if b.RightClicked() && t.menu != nil {
		bb := b.Bounds()
		px, py, _ := b.PointerPosition()
		t.menu(bb.X+px, bb.Y+py)
	}
}

// qq2006StripButton is a small raised button of the row.
func (a *App) qq2006StripButton(c *ui.Context, key, label, tip string, icon func(ink ui.Color)) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Height(22).Padding(0, 6).Gap(3).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).Label(label).Tooltip(tip)
	ink := qq2006ButtonStyle(b, b.Hovered(), b.Pressed())
	b.Children(func() {
		if icon != nil {
			icon(ink)
		}
		ui.Text(c, label).FontSize(12).LineHeight(1.2).TextColor(ink).NoWrap()
	})
	return b
}

// qq2006NewChatButton is the sidebar's pen (sbPenButton) in the row: "+ New
// chat". What a click or a right click does is the pen's.
func (a *App) qq2006NewChatButton(c *ui.Context, tip string, open, enabled bool) ui.Element {
	b := a.qq2006StripButton(c, "qq-top-new", i18n.T("qq2006.newChat", "New chat"), tip, func(ink ui.Color) {
		ui.Icon(c, cmpPlus).Size(11, 11).TextColor(ink)
	})
	b.Label(tip)
	if !enabled {
		b.Disabled(true).Opacity(.5)
	} else if open {
		qq2006ButtonStyle(b, true, true)
	}
	if b.Clicked() {
		a.qq2006Sfx("folder", false)
	}
	return b
}

// qq2006Dress is the looks the user picked with QQ Show, by chat.
func (a *App) qq2006Dress() map[string]string {
	st := a.qq2006St()
	if st.dress == nil {
		artPrefGet(qq2006DressPref, &st.dress)
		if st.dress == nil {
			st.dress = map[string]string{}
		}
	}
	return st.dress
}

// qq2006DressNext gives the chat in front the next look.
func (a *App) qq2006DressNext(tabs []qq2006Tab) {
	i := slices.IndexFunc(tabs, func(t qq2006Tab) bool { return t.on && t.agent != "" })
	if i < 0 {
		a.showToast(i18n.T("qq2006.showNone", "Open a friend's chat first, then pick a look"))
		return
	}
	t := tabs[i]
	names := slices.Sorted(maps.Keys(qq2006Art().faces))
	if len(names) == 0 {
		return
	}
	now := slices.Index(names, a.qq2006BuddyOf(t.seed, t.dir, t.title).face)
	dress := a.qq2006Dress()
	if len(dress) >= 400 { // panes long gone
		clear(dress)
	}
	dress[t.seed] = names[(now+1)%len(names)]
	artPrefSet(qq2006DressPref, dress)
}
