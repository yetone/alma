package app

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// All computers on Alma's side: every computer's chats in one list, a
// section each, as Herdr's side has (hds_allhosts.go). Each section is
// drawn by that computer's own App, so a row's status, menu and drags are
// its computer's. Opening a row brings its computer to the front, and the
// list stays; picking one computer at the sidebar's foot leaves it.

const (
	rcAllHostsPref = "alma.chat.allHosts"
	// A computer's settled chats beyond this fold into "N more", which
	// shows that computer alone. The open chat is always listed.
	rcAllHostsCap = 8
	// rcAllActFor is how long after a section's menu or popover was open
	// a chat that computer opens is taken as its answer (a fork, a new
	// room): it is made on the server first.
	rcAllActFor = 15 * time.Second
)

// rcAllState is All computers' state, on this computer's App: whichever
// computer is in front, the list is one.
type rcAllState struct {
	on, read bool
	scroll   ui.ScrollState
	glide    navGlide
	// drawing is the App whose rows or overlays are being built while it
	// is not the sidebar's own; side is the App whose sidebar has them.
	drawing, side *App
	// act is the App last asked, from the list, for a chat its server
	// makes first (rcAllActFor).
	act   *App
	actAt time.Time
	// open is the front chat's row as drawn last, revealed the chat the
	// list last scrolled to.
	open     ui.Rect
	revealed string
	// order is the rows drawn last, for ⌘1–9 and Ctrl+Tab (ux3_jump.go).
	order []ux3Target
}

// rcAllOn reports whether Alma's sidebar lists every computer.
func (a *App) rcAllOn() bool {
	r := a.rcRoot()
	s := &r.rc.all
	if !s.read {
		s.read = true
		var v string
		artPrefGet(rcAllHostsPref, &v)
		s.on = v == "1"
	}
	return s.on && len(r.rcHosts().Hosts) > 1
}

func (a *App) rcSetAll(on bool) {
	r := a.rcRoot()
	r.rc.all.on, r.rc.all.read = on, true
	hdsPrefFlag(rcAllHostsPref, on)
	if on {
		r.rc.menu = false
	}
	r.rcAllMoved(on)
	for _, k := range r.rc.kids {
		k.rcAllMoved(on)
	}
}

// rcAllMoved tells a's rows that they move by the user's own hand. The
// list has no Select Mode.
func (a *App) rcAllMoved(on bool) {
	if on && a.selectMode {
		a.sbLeaveSelect()
		return
	}
	a.ux21OwnMove()
}

// rcShowHost leaves All computers for the computer id.
func (a *App) rcShowHost(id string) {
	r := a.rcRoot()
	if r.rcAllOn() {
		r.rcSetAll(false)
	}
	r.updRestoreUserNav()
	r.rcSelect(id)
}

// rcAllHost is one section's computer; app is nil until its chat is made.
type rcAllHost struct {
	host herdr.Host
	app  *App
}

// rcAllApps are the computers All computers lists, in the registry's
// order. Client-only has no chats of its own.
func (a *App) rcAllApps() []rcAllHost {
	r := a.rcRoot()
	hosts := r.rcHosts().Hosts
	out := make([]rcAllHost, 0, len(hosts))
	for _, h := range hosts {
		if h.ID == herdr.LocalHostID {
			if !r.gd1IsClientOnly() {
				out = append(out, rcAllHost{h, r})
			}
			continue
		}
		out = append(out, rcAllHost{h, r.rcKid(h.ID)})
	}
	return out
}

// rcAllDo runs fn for x while side's sidebar is the window's. Another
// computer than side's has no chat open while fn runs (rcSideHold): only
// the chat in front is marked, and a click on the one x had open opens it.
func (r *App) rcAllDo(side, x *App, fn func()) {
	if x == side {
		fn()
		return
	}
	s := &r.rc.all
	prev := s.drawing
	s.drawing = x
	// Beside an agent this computer's App has none open already, and its
	// page is what says so.
	if x != r || !r.hdsOn() {
		x.rcSideHold()
	}
	defer func() {
		x.rcSideRelease() // nothing to do when a row was opened
		s.drawing = prev
	}()
	fn()
	if s.drawing == x && (x.sb.menu != nil || x.bots.newRoom.open) {
		s.act, s.actAt = x, time.Now()
	}
}

// rcAllTouch notes that a, one of the list's computers, was asked for a
// chat its server makes first: opening it brings a to the front.
func (a *App) rcAllTouch() {
	s := &a.rcRoot().rc.all
	if s.drawing == a {
		s.act, s.actAt = a, time.Now()
	}
}

// rcAllLeave brings a to the front when route id was opened from its part
// of All computers.
func (a *App) rcAllLeave(id string) {
	r := a.rcRoot()
	s := &r.rc.all
	if s.drawing != a {
		late := s.act == a && id != "" && time.Since(s.actAt) < rcAllActFor && r.rcAllOn()
		if !late || r.rcFront() == a {
			return
		}
	} else {
		s.drawing = nil
		a.rcSideRelease()
	}
	s.act = nil
	if herdr.IsAgentsPath(id) {
		return // herdr is this computer's side, whichever is picked
	}
	r.rc.pending = ""
	host := a.rc.host
	if a == r {
		host = ""
		r.rc.stay = true // its own navigation leaves the agent
	}
	r.rcCommit(host)
}

// rcAllShown reports whether side's sidebar is drawing All computers now:
// neither herdr's side nor the inbox (ibx_list.go) is in its place.
func (a *App) rcAllShown() bool {
	r := a.rcRoot()
	return a.rcAllOn() && !r.hdsSidebarOn() && r.cvRoute() != ibxRoute
}

// rcAllOthers are the listed Apps no View or rcSide work runs for.
func (r *App) rcAllOthers(front *App) []*App {
	side := front
	if k := r.rcSideKid(); k != nil {
		side = k
	}
	var out []*App
	for _, x := range r.rcAllApps() {
		if x.app != nil && x.app != front && x.app != side {
			out = append(out, x.app)
		}
	}
	return out
}

// rcAllFrame is the part of the listed computers' frames their rows need
// while another App builds the window: drags, the lead links' polls.
func (a *App) rcAllFrame(c *ui.Context, p *theme.Palette) {
	if !a.rcAllShown() {
		return
	}
	r := a.rcRoot()
	for _, x := range r.rcAllOthers(a) {
		x.rcAllSync(a)
		r.rcAllDo(a, x, func() {
			x.w8Tick(c, p)
			x.leadFrame()
		})
	}
}

// rcAllSync gives a listed computer's App the window's sidebar.
func (a *App) rcAllSync(side *App) {
	if a.rc.parent != nil {
		a.rcSync()
	}
	a.sidebarShown = side.sidebarShown
	if side.sb.width > 0 {
		a.sb.width = side.sb.width
	}
}

// rcAllOverlays draws what the listed computers' rows open over the
// window, which their own Views draw when they are in front.
func (a *App) rcAllOverlays(c *ui.Context, p *theme.Palette) {
	if !a.rcAllShown() {
		return
	}
	r := a.rcRoot()
	for _, x := range r.rcAllOthers(a) {
		r.rcAllDo(a, x, func() {
			x.threadMenu(c, p)
			x.trashDialog(c, p)
			x.pjOverlays(c, p)
			x.leadHandoffDialog(c, p)
			if x != r { // the front App draws this computer's (rcOverlays, toaster)
				x.qwPlOverlays(c, p)
				x.rcBrowseDialog(c, p)
				x.toaster(c, p)
			}
			x.w8DragLayer(c)
		})
	}
}

// rcAllList is the list, in the place of a's own.
func (a *App) rcAllList(c *ui.Context, p *theme.Palette) {
	r := a.rcRoot()
	s := &r.rc.all
	s.side = a
	defer func() { s.side = nil }()
	col := ui.Column(c.Key("rc-all")).Grow(1).MinHeight(0).Padding(6.5)
	if qq2006On() {
		qq2006BevelWell(col.Margin(4, 4, 4, 4).Padding(4, 6, 4, 6), w3Re(qqC.listBg))
	}
	s.open = ui.Rect{}
	col.Children(func() {
		s.glide.begin(p, mgRowRadius)
		list := ui.Scroll(c.Key("rc-all-list")).Grow(1).MinHeight(0).ScrollbarStart().TrackScroll(&s.scroll)
		sbBarGutter(list, 6.5)
		list.Children(func() {
			if a.sidebarShown {
				a.hdsMergeSection(c, p) // herdr's agents over the chats (hds_merge.go)
			}
			for _, h := range r.rcAllApps() {
				ui.Column(c.Key("all:"+h.host.ID)).Shrink(0).FillWidth().Padding(w3Num(10, 7), 0, 0, 0).Children(func() {
					r.rcAllSection(c, p, a, h)
				})
			}
		})
		s.glide.end(list)
		a.rcAllReveal(c)
		sbScrollFades(c, p, &s.scroll, sbSimpleFadeH, 1, sbSimpleFadeDur)
	})
	if a.sidebarShown { // closed, the keys keep the last rows
		s.order = append(s.order[:0], a.ux3.next...)
	}
}

// rcAllReveal scrolls the list to the front chat when it changes, as
// little as shows its row (ux20RevealCurrent does it for one computer's).
func (a *App) rcAllReveal(c *ui.Context) {
	s := &a.rcRoot().rc.all
	id := a.rcHostID() + "|" + a.current
	if a.current == "" || id == s.revealed || s.open.H <= 0 {
		return
	}
	s.revealed = id
	view := s.scroll.Bounds(c)
	if view.H <= 0 {
		return
	}
	const room = 12 // clear of the fades
	if up := view.Y + room - s.open.Y; up > 0 {
		s.scroll.Y = max(0, s.scroll.Y-up)
	} else if down := s.open.Y + s.open.H + room - view.Y - view.H; down > 0 {
		s.scroll.Y = min(s.scroll.Y+down, s.scroll.MaxY)
	}
}

// rcAllSection is one computer's part: its name, then its bots and chats.
func (r *App) rcAllSection(c *ui.Context, p *theme.Palette, side *App, h rcAllHost) {
	name := hdsHostName(&h.host)
	look := hdsLookOf(&h.host)
	ui.Row(c.Key("head")).FillWidth().Gap(6).Padding(w3Num(4, 3), 8).AlignItems(ui.Center).Children(func() {
		hdsGroupLabel(c, p, name, p.MutedForeground)
		ui.Box(c).Grow(1)
		if look != nil && look.text != "" {
			ui.Text(c, look.text).FontSize(hdsSubFs()).TextColor(p.MutedForeground.Alpha(0.8)).MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
		}
	})
	note := func(text string) {
		ui.Text(c.Key("note"), text).FillWidth().Padding(2, 8, 4, 8).FontSize(hdsSubFs()).LineHeight(1.5).
			TextColor(p.MutedForeground).MaxLines(2).Ellipsis("…")
	}
	x := h.app
	if x != nil && x != side {
		x.rcAllSync(side)
	}
	if x == nil || !x.threadsReady {
		if st := h.host.Status; h.host.Remote && st != nil && (st.State == herdr.TunnelError || st.State == herdr.TunnelClosed) {
			note(i18n.T("herdr.empty.unreachable", "Can't reach {{name}}", "name", name))
		} else {
			note(i18n.T("herdr.empty.connecting", "Connecting…"))
		}
		return
	}
	hidden := 0
	r.rcAllDo(side, x, func() {
		if x != side {
			x.sbFrame()
			x.sb.fv = side.sb.fv
			x.sbMotionTick(c)
		}
		x.sb.glideIn = &r.rc.all.glide
		defer func() { x.sb.glideIn = nil }()
		units, more := x.rcAllUnits()
		hidden = more
		bots := x.sbBotsShown() && len(x.sbBotsListed())+len(x.bots.rooms) > 0
		if len(units) == 0 && !bots {
			note(i18n.T("chat.noHistory", "No chat history"))
		}
		ui.Column(c.Key("rows")).Shrink(0).FillWidth().Padding(2, 0, 0, 0).Children(func() {
			if bots {
				x.sbBotsGroups(c, p)
			}
			for _, u := range units {
				for i := range u {
					x.rcAllRow(c, p, &u[i])
				}
			}
		})
		x.sbFlushFreshGone(c)
	})
	if hidden > 0 && hdsMoreRow(c, p, "more", i18n.T("herdr.host.moreChats", "{{count}} more", "count", hidden)) {
		r.rcShowHost(h.host.ID)
	}
}

// rcAllUnits are the chats a's section lists, a lead with those under it
// as one: waiting on you, then working, then the rest in the sidebar's
// order; hidden counts those past the cap.
func (a *App) rcAllUnits() (units [][]lgFlatRow, hidden int) {
	rows := a.sbRows()
	a.sb.simpleItems, a.sb.mo.shown = nil, nil                 // its own list is not drawn
	if ti := a.sb.pers.ti; ti >= 0 && !a.rcAllMainInBots(ti) { // on her card otherwise, one a window
		rows = append([]int{ti}, rows...)
	}
	flat := a.sbExpandTreeTo(a.sb.flatBuf, rows, true, true)
	if len(flat) == 0 {
		return nil, 0
	}
	a.sb.flatBuf = flat
	clear(flat[len(flat):cap(flat)])
	a.sbFlatLink(flat)
	return rcAllCap(flat, a.rcAllRank)
}

// rcAllMainInBots reports whether the Bots group above the chats already
// lists the main conversation at ti, as the bot it belongs to: she is in the
// section once.
func (a *App) rcAllMainInBots(ti int) bool {
	t := a.sbThread(ti)
	if t == nil || !a.sbBotsShown() || !a.sbBotsOpen("bots") {
		return false
	}
	for _, b := range a.sbBotsListed() {
		if b.IsDefault && b.DmThreadID != nil && *b.DmThreadID == t.ID {
			return true
		}
	}
	return false
}

// rcAllMark is what places a unit in its section.
type rcAllMark struct {
	rank int  // 0 waiting on you, 1 working, 2 the rest
	keep bool // listed whatever the cap: the chat in front
}

// rcAllRank is what a's row says of its unit.
func (a *App) rcAllRank(fr *lgFlatRow) rcAllMark {
	m := rcAllMark{rank: 2}
	if fr.kind != lgFlatThread || fr.rowIdx >= len(a.threads) {
		return m // an agent's row, or one on its way out
	}
	t := a.sbThread(fr.rowIdx)
	if t == nil {
		return m
	}
	m.keep = t.ID == a.current
	if a.sbBusy(t.ID) {
		m.rank = 1
	}
	if sbWaitingCounts != nil {
		if approvals, questions := sbWaitingCounts(a, t.ID); approvals+questions > 0 {
			m.rank = 0
		}
	}
	return m
}

// rcAllCap cuts flat into units, orders them by rank and folds the settled
// ones past rcAllHostsCap away.
func rcAllCap(flat []lgFlatRow, mark func(*lgFlatRow) rcAllMark) (units [][]lgFlatRow, hidden int) {
	var by [3][][]lgFlatRow
	var keep []bool // by[2]'s
	for i := 0; i < len(flat); {
		end := i + 1
		for end < len(flat) && flat[end].depth > flat[i].depth {
			end++
		}
		m := rcAllMark{rank: 2}
		for k := i; k < end; k++ {
			o := mark(&flat[k])
			m.rank, m.keep = min(m.rank, o.rank), m.keep || o.keep
		}
		by[m.rank] = append(by[m.rank], flat[i:end:end])
		if m.rank == 2 {
			keep = append(keep, m.keep)
		}
		i = end
	}
	units = slices.Concat(by[0], by[1])
	n := len(units)
	for i, u := range by[2] {
		switch {
		case n < rcAllHostsCap: // a kept one counts: opening a chat moves nothing
			n++
			units = append(units, u)
		case keep[i]:
			units = append(units, u)
		default:
			hidden++
		}
	}
	return units, hidden
}

// rcAllRow draws one row of a's section, as a's own list does.
func (a *App) rcAllRow(c *ui.Context, p *theme.Palette, fr *lgFlatRow) {
	_, _, _, denGap := p1DenRow()
	at := sbNestAt{line: fr.line, depth: fr.depth, gap: denGap}
	switch fr.kind {
	case lgFlatCmd:
		a.lgCmdRow(c, p, fr.tree, leadNestIndent(fr.depth, denGap))
	case lgFlatAgent:
		a.lgAgentRow(c, p, fr.agent, at)
	case lgFlatHerdr:
		a.lgHerdrSessionRow(c, p, fr.session, at, fr.leaf)
	default:
		t := a.sbThread(fr.rowIdx)
		if t == nil {
			return
		}
		g := a.sbGhostAt(fr.rowIdx)
		b := a.sbmoSimpleRow(c, t.ID, g, false, func() {
			if fr.isLeaf {
				sbLeafGuide(c, p, at, fr.leaf, 0)
			}
			if g != nil {
				a.sbGhostRow(c, g, func() { a.threadRow(c, p, t, false) })
				return
			}
			a.threadRow(c, p, t, false)
		})
		if t.ID == a.current { // no other computer has one while it draws
			a.rcRoot().rc.all.open = b.Bounds()
		}
	}
}

// rcAllOpen opens a row by its place in the list (⌘1–9, Ctrl+Tab).
func (a *App) rcAllOpen(t ux3Target) {
	r := a.rcRoot()
	x := r
	if t.Chat != herdr.LocalHostID {
		x = r.rc.kids[t.Chat]
	}
	if x == nil {
		return
	}
	side := r.rcFront()
	k := r.rcSideKid()
	if k != nil {
		side = k
	}
	if x == side && x != k && x.current == t.Thread {
		return
	}
	r.rcAllDo(side, x, func() { x.navigate(t.Thread) })
}

// rcAllIs reports whether t is the chat in front.
func (a *App) rcAllIs(t ux3Target) bool {
	f := a.rcFront()
	return t.Chat != "" && t.Chat == f.rcHostID() && t.Thread == f.current && f.current != ""
}
