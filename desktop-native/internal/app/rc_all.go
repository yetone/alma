package app

// All computers on the Alma side: one sidebar listing every remembered
// computer's chats, a section per computer, each computer's projects
// inside it — the Alma chat's counterpart of Herdr's All computers
// (hds_allhosts.go).
//
// All computers is a view of the sidebar, not a computer (rc.all.on): the
// window still shows one computer's chat, and the all list stays while a
// chat of any computer is picked in it — selecting a chat switches the
// computer the window shows (rc.sel), and once that computer's chat is
// committed the chat opens there (rcCommit). The picker lists "All
// computers" above the computers when there is more than one (rcHostMenu,
// rc_host.go).
//
// A computer's projects come from its own App's project build
// (sbProjBuild): the same projects its one-computer project sidebar lists
// (empty ones included), its own order, filters and folded state. A chat
// that has no project is one of the Uncategorized group.

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// rcAllHosts is rcUnread's sentinel for every computer's unread count.
const rcAllHosts = "all"

// rcAllPref remembers All computers on the Alma side across launches.
const rcAllPref = "alma.chat.allComputers"

// rcAllThreadInset is a chat row's left inset under its project: the
// one-computer project sidebar's nav-sub inset, so the hierarchy reads
// computer → project → chat.
const rcAllThreadInset = 26

// rcAllState is the All computers view's own state (App.all).
type rcAllState struct {
	// on: the Alma sidebar lists All computers (a sidebar view, not a
	// computer: rc.sel is still the computer whose chat shows).
	on     bool
	items  []rcAllItem // the rows of the last frame
	fold   map[string]bool
	list   ui.ListState
	scroll ui.ScrollState
	// openHost / openThread: a chat picked in All computers to open once
	// its computer's chat is committed (rcCommit).
	openHost   string
	openThread string
}

type rcAllKind int

const (
	rcAllKHost rcAllKind = iota
	rcAllKSep
	rcAllKNote
	rcAllKProj
	rcAllKThread
	rcAllKPinnedHead
	rcAllKPinned
)

// rcAllKey is a row's stable identity for the list (a computer's row, a
// project's, a chat's).
type rcAllKey struct {
	k rcAllKind
	s string
}

// rcAllItem is one row of All computers.
type rcAllItem struct {
	kind  rcAllKind
	key   rcAllKey
	host  string // the computer's id (herdr.LocalHostID for this one)
	name  string
	app   *App
	t     *api.Thread
	note  string
	gid   string // a project row's group id
	empty bool   // a project with no chats: its header alone
	uncat bool   // the Uncategorized group (folded by default in All computers)
	n     int
	look  string // a computer's route ("Local network"…)
	spin  bool   // its tunnel is connecting
}

// rcAllOn reports whether the Alma sidebar lists All computers.
func (a *App) rcAllOn() bool {
	r := a.rcRoot()
	return r.rc.parent == nil && r.all.on && r.hds.reg != nil
}

// rcAllEnter turns the Alma sidebar to All computers, keeping the chat
// the window shows.
func (a *App) rcAllEnter() {
	r := a.rcRoot()
	r.all.on = true
	r.all.openHost, r.all.openThread = "", ""
	r.rc.menu = false
	artPrefSet(rcAllPref, "1")
	r.hdsLoadMachines(r.hdsLocal())
	r.rcPreload()
	if r.win != nil {
		r.win.Invalidate()
	}
}

// rcAllLeave leaves All computers for one computer's own sidebar.
func (a *App) rcAllLeave() {
	r := a.rcRoot()
	if !r.all.on {
		return
	}
	r.all.on = false
	artPrefSet(rcAllPref, "0")
}

// rcAllFrame runs every frame while All computers may show: it starts
// the other computers' chats (rcPreload) and keeps their sidebars going,
// as a computer's own chat would be when it is the one shown.
func (a *App) rcAllFrame() {
	a.rcPreload()
	for _, k := range a.rc.kids {
		k.rcSync()
		k.sbFrame()
	}
}

// rcAllApp is the App whose chats the computer h lists: this one's, or
// its remote chat once that is connected with its threads; nil while it
// is not (the note then says why).
func (a *App) rcAllApp(h *herdr.Host) *App {
	if !h.Remote {
		return a.rcRoot()
	}
	if h.Status == nil || h.Status.State != herdr.TunnelReady {
		return nil
	}
	k := a.rc.kids[h.ID]
	if k == nil || !k.rcReady() {
		return nil
	}
	return k
}

// rcAllNote is why app (nil when its chat isn't up) can't list h's
// chats yet; "" when it can.
func rcAllNote(h *herdr.Host, app *App) string {
	if app == nil {
		if h.Remote && h.Status != nil && (h.Status.State == herdr.TunnelError || h.Status.State == herdr.TunnelClosed) {
			return i18n.T("herdr.empty.unreachable", "Can't reach {{name}}", "name", hdsHostName(h))
		}
		return i18n.T("herdr.empty.connecting", "Connecting…")
	}
	if !app.threadsReady {
		return i18n.T("herdr.empty.connecting", "Connecting…")
	}
	return ""
}

// rcAllOpen picks a chat of host in All computers: its computer is
// selected (rcSelect) and the chat opens there when that is committed,
// while the sidebar stays on All computers.
func (a *App) rcAllOpen(host, id string) {
	r := a.rcRoot()
	if host == herdr.LocalHostID {
		host = ""
	}
	r.all.openHost, r.all.openThread = host, id
	r.rcSelect(host)
}

// rcAllShownHost is the computer whose chat the window shows (this one
// as herdr.LocalHostID).
func (a *App) rcAllShownHost() string {
	if a.rc.sel == "" {
		return herdr.LocalHostID
	}
	return a.rc.sel
}

// rcAllBuild rebuilds a.all.items: the merged Pinned section over the
// computers that have pinned chats, then each computer, its projects
// (empty ones too, as its own project sidebar lists them) and their
// chats. A computer whose chat is loading or away has its note in place
// of the projects.
func (a *App) rcAllBuild() {
	a.sbInit()
	st := a.rcHosts()
	items := a.all.items[:0]

	type pinRow struct {
		host string
		app  *App
		t    *api.Thread
	}
	var pins []pinRow
	for i := range st.Hosts {
		h := &st.Hosts[i]
		app := a.rcAllApp(h)
		if app == nil || !app.threadsReady {
			continue
		}
		app.sbInit()
		for _, t := range app.sbPinned() {
			if t != nil {
				pins = append(pins, pinRow{h.ID, app, t})
			}
		}
	}
	if len(pins) > 0 {
		items = append(items, rcAllItem{kind: rcAllKPinnedHead, key: rcAllKey{rcAllKPinnedHead, ""},
			name: i18n.T("sidebar.pinned.title", "Pinned"), n: len(pins)})
		for _, p := range pins {
			items = append(items, rcAllItem{kind: rcAllKPinned, key: rcAllKey{rcAllKPinned, p.host + "|" + p.t.ID},
				host: p.host, app: p.app, t: p.t})
		}
	}

	for i := range st.Hosts {
		h := &st.Hosts[i]
		if len(items) > 0 { // a hairline between this computer's section and what is above
			items = append(items, rcAllItem{kind: rcAllKSep, key: rcAllKey{rcAllKSep, h.ID}})
		}
		it := rcAllItem{kind: rcAllKHost, key: rcAllKey{rcAllKHost, h.ID}, host: h.ID, name: hdsHostName(h)}
		if look := hdsLookOf(h); look != nil {
			it.look, it.spin = look.text, look.spin
		}
		items = append(items, it)
		if a.all.fold[h.ID] {
			continue
		}
		app := a.rcAllApp(h)
		if note := rcAllNote(h, app); note != "" {
			items = append(items, rcAllItem{kind: rcAllKNote, key: rcAllKey{rcAllKNote, h.ID}, host: h.ID, note: note})
			continue
		}
		app.sbInit()
		app.sbProjBuild()
		// Projects with chats first, then the empty ones as headers alone,
		// and Uncategorized last (folded by default in All computers): a
		// computer's projects are what the list leads with, even while its
		// current chats are all without a project.
		type grpRow struct {
			g   *sbProjGroup
			ids []int
		}
		var live, quiet []grpRow
		var uncat *grpRow
		for gi := range app.sb.proj.groups {
			g := &app.sb.proj.groups[gi]
			shown, filtered := app.sbFilterApply(g)
			if filtered && len(shown) == 0 {
				continue
			}
			list := g.threads
			if filtered { // a project's filter: only its matching chats (sb_filter.go)
				list = shown
			}
			if g.id == sbUncat {
				if len(list) > 0 {
					uncat = &grpRow{g, list}
				}
				continue
			}
			if len(list) > 0 {
				live = append(live, grpRow{g, list})
			} else if !filtered {
				quiet = append(quiet, grpRow{g, nil})
			}
		}
		if len(live) == 0 && len(quiet) == 0 && uncat == nil {
			items = append(items, rcAllItem{kind: rcAllKNote, key: rcAllKey{rcAllKNote, h.ID + "|none"}, host: h.ID,
				note: i18n.T("sidebar.project.noThreads", "No threads yet")})
			continue
		}
		emitThreads := func(r grpRow) {
			for _, ti := range r.ids {
				t := app.sbThread(ti)
				if t == nil {
					continue
				}
				items = append(items, rcAllItem{kind: rcAllKThread, key: rcAllKey{rcAllKThread, h.ID + "|" + t.ID},
					host: h.ID, app: app, t: t})
			}
		}
		for _, r := range live {
			items = append(items, rcAllItem{kind: rcAllKProj, key: rcAllKey{rcAllKProj, h.ID + "|" + r.g.id},
				host: h.ID, app: app, name: r.g.name, gid: r.g.id, n: len(r.ids)})
			if app.sb.projCollapsed[r.g.id] {
				continue
			}
			emitThreads(r)
		}
		for _, r := range quiet {
			items = append(items, rcAllItem{kind: rcAllKProj, key: rcAllKey{rcAllKProj, h.ID + "|" + r.g.id},
				host: h.ID, app: app, name: r.g.name, gid: r.g.id, empty: true})
		}
		if uncat != nil {
			items = append(items, rcAllItem{kind: rcAllKProj, key: rcAllKey{rcAllKProj, h.ID + "|" + uncat.g.id},
				host: h.ID, app: app, name: uncat.g.name, gid: uncat.g.id, uncat: true, n: len(uncat.ids)})
			if v, ok := a.all.fold["u|"+h.ID]; ok && !v { // opened in All computers; folded until asked
				emitThreads(*uncat)
			}
		}
	}
	a.all.items = items
}

// sbAllCard is the sidebar in All computers: the same card as Simple's,
// the computer picker on top (naming All computers), the list below.
func (a *App) sbAllCard(c *ui.Context, p *theme.Palette, op float32) {
	s := &a.sb
	collapsed := !a.sidebarShown
	a.rcAllBuild()
	foot := p.Border.Alpha(0.2)
	if p.Dark {
		foot = ui.RGBA(255, 255, 255, 0.06)
	}
	card := ui.Column(c.Key("sbCard")).Absolute().Left(sidebarMargin).Top(sidebarMargin).Bottom(sidebarMargin).Width(s.width).
		Background(p.Card).Border(1, p.CardEdge).Radius(n1WindowCardRadius()).
		Clip()
	sbCardShadow(card, p)
	w3Card(card)
	sbFlat(card, p, s.width)
	if op < 1 {
		card.Opacity(op)
	}
	defer func() { a.f6.inSide = card.FocusWithin() }()
	card.Children(func() {
		ui.Box(c).Height(39).Shrink(0).DragWindow()
		if !collapsed {
			a.rcHostBar(c, p, 0)
			a.hdsToggle(c, p, 0)
		}
		if collapsed {
			ui.Box(c).Grow(1)
			a.sbResizeHandle(c, p)
			return
		}
		ui.Column(c).Grow(1).Padding(6.5).Children(func() {
			a.all.list.KeepOffset = true
			a.all.list.Key = func(i int) any {
				if i >= 0 && i < len(a.all.items) {
					return a.all.items[i].key
				}
				return i
			}
			list := ui.List(c, &a.all.list, len(a.all.items), func(i int) {
				if i < 0 || i >= len(a.all.items) {
					return
				}
				a.rcAllView(c, p, &a.all.items[i])
			}).Grow(1).TrackScroll(&a.all.scroll).ScrollbarStart()
			sbBarGutter(list, 6.5)
			sbScrollFades(c, p, &a.all.scroll, sbSimpleFadeH, 1, sbSimpleFadeDur)
		})
		a.sbFooterPad(c, p, foot, 9.75, 8.125, 6.5, 6.5)
		a.sbResizeHandle(c, p)
	})
}

func (a *App) rcAllView(c *ui.Context, p *theme.Palette, it *rcAllItem) {
	switch it.kind {
	case rcAllKSep:
		ui.Box(c.Key(it.key)).FillWidth().Height(1).Margin(5, 6.5, 2, 6.5).Background(p.Border.Alpha(0.4))
	case rcAllKHost:
		a.rcAllHostRow(c, p, it)
	case rcAllKNote:
		ui.Text(c.Key(it.key), it.note).FillWidth().Padding(2, 8, 4, 8).FontSize(hdsSubFs()).LineHeight(1.5).
			TextColor(p.MutedForeground).MaxLines(2).Ellipsis("…")
	case rcAllKProj:
		a.rcAllProjRow(c, p, it)
	case rcAllKThread:
		a.rcAllThreadRow(c, p, it.host, it.app, it.t, "", rcAllThreadInset)
	case rcAllKPinnedHead:
		a.rcAllPinnedHead(c, p, it)
	case rcAllKPinned:
		tag := ""
		if st := a.rcHosts(); st.Ready {
			for i := range st.Hosts {
				if st.Hosts[i].ID == it.host {
					tag = hdsHostName(&st.Hosts[i])
				}
			}
		}
		a.rcAllThreadRow(c, p, it.host, it.app, it.t, tag, 6.5)
	}
}

// rcAllHostRow is a computer's header: a chevron folding it, its name,
// its route while remote and its unread count.
func (a *App) rcAllHostRow(c *ui.Context, p *theme.Palette, it *rcAllItem) {
	folded := a.all.fold[it.host]
	row := ui.ButtonBase(c.Key(it.key)).FillWidth().MinHeight(30).Padding(5, 6.5, 4, 6.5).Gap(5).Radius(radiusSm).
		AlignItems(ui.Center).Label(it.name)
	if row.Hovered() {
		row.Background(sbHoverFill(p))
	}
	row.Transition(colorFade(hoverDuration))
	row.Children(func() {
		chev := sbIChevronDown
		if folded {
			chev = sbIChevronRight
		}
		ui.Icon(c, chev).Size(11, 11).Shrink(0).TextColor(p.MutedForeground.Alpha(0.7))
		ui.Text(c, it.name).FontSize(w3Num(mgText, 12.5)).LineHeight(lhSm).FontWeight(int(w3Num(600, 600))).
			TextColor(p.SidebarForeground).MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
		if it.spin {
			g5Spinner(c, 11, p.MutedForeground).Shrink(0)
		} else if it.look != "" {
			ui.Text(c, it.look).FontSize(11).LineHeight(1.3).TextColor(p.MutedForeground.Alpha(0.8)).
				MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
		}
		ui.Spacer(c)
		if n := a.rcUnreadHost(it.host); n > 0 {
			ui.Text(c, itoa(n)).Padding(0, 4.875).Radius(5).Background(p.Muted).FontSize(11).FontWeight(500).
				FontFeatures("tnum").TextColor(p.Foreground).NoWrap()
		}
	})
	if row.Clicked() {
		if a.all.fold == nil {
			a.all.fold = map[string]bool{}
		}
		a.all.fold[it.host] = !folded
	}
}

// rcAllProjRow is a project's header under its computer: a chevron, its
// name and how many chats it has. Clicking folds it, as the one-computer
// project sidebar's header does (the open state is that computer's own).
func (a *App) rcAllProjRow(c *ui.Context, p *theme.Palette, it *rcAllItem) {
	if it.empty { // a project with no chats: its name alone, quiet
		ui.Row(c.Key(it.key)).FillWidth().MinHeight(24).Padding(2, 6.5, 2, 14).Gap(4.875).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(9.75, 9.75).Shrink(0)
			ui.Text(c, it.name).Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start).MaxLines(1).Ellipsis("…").
				FontSize(mgText).LineHeight(lhSm).TextColor(p.MutedForeground.Alpha(0.75))
		})
		return
	}
	folded := false
	if it.uncat { // Uncategorized: folded unless opened in All computers
		v, ok := a.all.fold["u|"+it.host]
		folded = !ok || v
	} else {
		folded = it.app.sb.projCollapsed[it.gid]
	}
	row := ui.ButtonBase(c.Key(it.key)).FillWidth().MinHeight(24).Padding(2, 6.5, 2, 14).Gap(4.875).Radius(radiusSm).
		AlignItems(ui.Center).Label(it.name)
	if row.Hovered() {
		row.Background(sbHoverFill(p))
	}
	row.Transition(colorFade(hoverDuration))
	row.Children(func() {
		chev := sbIChevronDown
		if folded {
			chev = sbIChevronRight
		}
		ui.Icon(c, chev).Size(9.75, 9.75).Shrink(0).TextColor(p.MutedForeground.Alpha(0.7))
		ui.Text(c, it.name).Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start).MaxLines(1).Ellipsis("…").
			FontSize(mgText).LineHeight(lhSm).FontWeight(sbProjHeaderWeight()).TextColor(sbProjHeaderFg(p))
		if it.n > 0 {
			ui.Text(c, itoa(it.n)).FontSize(10.5).LineHeight(1.4).TextColor(p.MutedForeground.Alpha(0.8)).NoWrap()
		}
	})
	if row.Clicked() {
		if it.uncat {
			if a.all.fold == nil {
				a.all.fold = map[string]bool{}
			}
			k := "u|" + it.host
			v, ok := a.all.fold[k]
			a.all.fold[k] = !(!ok || v)
			return
		}
		s := &it.app.sb
		if s.projCollapsed[it.gid] {
			delete(s.projCollapsed, it.gid)
		} else {
			s.projCollapsed[it.gid] = true
		}
		s.proj.rev++
		it.app.sbSaveCollapsed()
	}
}

// rcAllPinnedHead is the merged Pinned header over every computer's
// pinned chats.
func (a *App) rcAllPinnedHead(c *ui.Context, p *theme.Palette, it *rcAllItem) {
	ui.Row(c.Key(it.key)).FillWidth().Padding(4, 6.5, 2, 6.5).Gap(4.875).AlignItems(ui.Center).Children(func() {
		hdsGroupLabel(c, p, it.name, p.MutedForeground)
		ui.Spacer(c)
		sbCountBadge(c, p, itoa(it.n), p.MutedForeground.Alpha(0.7))
	})
}

// rcAllThreadRow is a chat in All computers: its title, the working
// spinner while it runs, its unread dot, and (in the merged Pinned
// section) its computer's name. Clicking it opens it on its computer;
// the sidebar stays on All computers and the chat that is shown is
// highlighted.
func (a *App) rcAllThreadRow(c *ui.Context, p *theme.Palette, host string, app *App, t *api.Thread, tag string, indent float32) {
	if app == nil || t == nil {
		return
	}
	id := t.ID
	title := sbTitle(t)
	active := host == a.rcAllShownHost() && app.current == id
	unread := app.threadUnread(id)
	denH, _, _, denGap := p1DenRow() // p1: ui.density, as threadRow
	rk := rcAllKThread
	if tag != "" { // the merged Pinned section's row: its own key, not its project row's
		rk = rcAllKPinned
	}
	row := ui.ButtonBase(c.Key(rcAllKey{rk, host + "|" + id})).FillWidth().Radius(mgRowRadius).
		PaddingStart(indent).PaddingEnd(6.5).Gap(denGap).AlignItems(ui.Center).Label(title).
		Height(denH).Margin(0, 0, 3.25, 0)
	switch {
	case active:
		sbOnLook(row, p)
	case row.Hovered():
		row.Background(sbHoverFill(p))
	}
	fg := p.SidebarForeground
	if active {
		fg = p.SidebarAccFg
	}
	row.Transition(colorFade(rowDuration))
	fg = fadeColor(row, fgKey{}, fg, rowDuration)
	row.Children(func() {
		wt := int(w3Num(400, 500))
		if unread || active {
			wt = int(w3Num(500, 600))
		}
		ui.Text(c, m1TitleText(c, id, title)).Grow(1).MinWidth(0).TextAlign(ui.Start).MaxLines(1).Ellipsis("…").
			FontSize(mgText).LineHeight(lhSm).FontWeight(wt).TextColor(fg)
		if tag != "" {
			ui.Text(c, tag).FontSize(10.5).LineHeight(1.4).TextColor(p.MutedForeground.Alpha(0.8)).
				MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
		}
		switch {
		case app.sbBusy(id):
			p3ClockSpinner(c).FontSize(textXs).LineHeight(lhXs).MarginEnd(4.95)
		case unread:
			ui.Box(c).Size(6, 6).Radius(3).Background(app.ux26DotColor(p, id)).MarginEnd(4.95).Tooltip(app.ux26DotTip(id))
		}
	})
	if row.Clicked() && !active {
		a.rcAllOpen(host, id)
	}
}

// rcAllUnreadTotal is the unread count over every computer, for the
// computer picker's "All computers" line and the Alma/Herdr toggle.
func (a *App) rcAllUnreadTotal() int {
	r := a.rcRoot()
	n := 0
	for _, h := range r.rcHosts().Hosts {
		n += r.rcUnreadHost(h.ID)
	}
	return n
}

// rcAllTitle is the picker's label in All computers.
func rcAllTitle() string { return i18n.T("herdr.host.allComputers", "All computers") }
