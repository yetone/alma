package app

import (
	"sort"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// All computers (Discord: oreoft): with more than one computer, the
// sidebar can list every computer's chats at once, a section each, as the
// phone's Agents tab does. A row opens its pane on its own computer; the
// route then selects that computer for the main area.

const (
	hdsAllHostsPref = "alma.herdr.allHosts"
	// A computer's settled chats beyond this fold into "N more", which
	// shows that computer alone.
	hdsAllHostsCap = 8
)

// hdsAllHostsOn reports whether the sidebar lists every computer.
func (a *App) hdsAllHostsOn(sel hdsSel) bool {
	s := &a.hds
	if !s.allHostsRead {
		s.allHostsRead = true
		var v string
		artPrefGet(hdsAllHostsPref, &v)
		s.allHosts = v == "1"
	}
	return s.allHosts && len(sel.Hosts.Hosts) > 1
}

func (a *App) hdsSetAllHosts(on bool) {
	a.hds.allHosts, a.hds.allHostsRead = on, true
	hdsPrefFlag(hdsAllHostsPref, on)
}

// hdsShowHost leaves All computers for one computer.
func (a *App) hdsShowHost(id string) {
	a.hdsSetAllHosts(false)
	a.hds.reg.Select(id)
	a.rcFollow(id)
	a.navigate("/agents")
}

// hdsAllRows is one computer's chats for All computers, its pinned ones
// apart; none while the computer can't show any yet.
type hdsAllRows struct {
	list, pinned, later, done []herdr.Conversation
	laterMap                  map[string]int64
	activeTab                 string
}

func (a *App) hdsAllHostSels(sel hdsSel) []hdsSel {
	if a.hds.reg == nil {
		return nil
	}
	hosts := sel.Hosts.Hosts
	hss := make([]hdsSel, len(hosts))
	for i := range hosts {
		h := hosts[i]
		st, act := a.hdsWatch(h.ID)
		hss[i] = hdsSel{Reg: sel.Reg, Hosts: sel.Hosts, Host: &h, Store: st, Activity: act, State: st.State()}
	}
	return hss
}

func hdsAllHostReady(hs hdsSel) bool {
	st := hs.State
	if hs.Store == nil || hs.Host == nil || st.Available != herdr.AvailYes || !st.HerdrOnline ||
		(len(st.Snapshot.Workspaces) == 0 && !st.Live) {
		return false
	}
	return true
}

func hdsAllHostLive(hs hdsSel) bool {
	if !hdsAllHostReady(hs) {
		return false
	}
	st := hs.State
	if !st.Connected || !st.Live {
		return false
	}
	if h := hs.Host; h.Status != nil && (h.Status.State == herdr.TunnelError || h.Status.State == herdr.TunnelClosed) {
		return false
	}
	return true
}

type hdsAllMeshOwner struct {
	hostID string
	paneID string
}

// hdsAllMeshOwners maps each herdr-core terminal key (`<machine_id>|<terminal>`)
// to the connected, live, online host and pane in hss that serves it directly
// (own=true) and lists it as a conversation.
func hdsAllMeshOwners(hss []hdsSel) map[string]hdsAllMeshOwner {
	if len(hss) < 2 {
		return nil
	}
	var owners map[string]hdsAllMeshOwner
	for _, hs := range hss {
		if !hdsAllHostLive(hs) {
			continue
		}
		snap := hs.State.Snapshot
		if len(snap.Tabs) == 0 || len(snap.Panes) == 0 {
			continue
		}
		hasMesh := false
		for i := range snap.Panes {
			if snap.Panes[i].MachineID != "" && snap.Panes[i].TerminalID != "" {
				hasMesh = true
				break
			}
		}
		if !hasMesh {
			continue
		}
		leads := herdr.Leads(snap)
		leadID := make(map[string]string, len(snap.Tabs))
		for i, t := range snap.Tabs {
			if leads[i] != nil {
				leadID[t.ID] = leads[i].ID
			}
		}
		for _, p := range snap.Panes {
			key, own, ok := p.MeshKey()
			if !ok || !own {
				continue
			}
			lid, hasTab := leadID[p.TabID]
			if !hasTab || (p.Agent == "" && lid != p.ID) {
				continue
			}
			if owners == nil {
				owners = map[string]hdsAllMeshOwner{}
			}
			if _, exists := owners[key]; !exists {
				owners[key] = hdsAllMeshOwner{hostID: hs.Host.ID, paneID: p.ID}
			}
		}
	}
	return owners
}

func hdsAllIsMirrored(hostID string, p herdr.Pane, owners map[string]hdsAllMeshOwner) bool {
	if len(owners) == 0 {
		return false
	}
	key, own, ok := p.MeshKey()
	if !ok || own {
		return false
	}
	owner, exists := owners[key]
	return exists && owner.hostID != hostID
}

// hdsAllDropMirrored drops SSH-mirrored conversations served directly by
// another live host in All computers without mutating rows.
func hdsAllDropMirrored(hostID string, rows []herdr.Conversation, owners map[string]hdsAllMeshOwner) []herdr.Conversation {
	if len(owners) == 0 || len(rows) == 0 {
		return rows
	}
	var out []herdr.Conversation
	for i, cv := range rows {
		if hdsAllIsMirrored(hostID, cv.Pane, owners) {
			if out == nil {
				out = make([]herdr.Conversation, i, len(rows)-1)
				copy(out, rows[:i])
			}
			continue
		}
		if out != nil {
			out = append(out, cv)
		}
	}
	if out == nil {
		return rows
	}
	return out
}

// hdsAllCanonicalPaneIn maps a suppressed SSH-mirrored (hostID, paneID) onto
// its owning live host's canonical (hostID, paneID) in All computers.
func hdsAllCanonicalPaneIn(hss []hdsSel, owners map[string]hdsAllMeshOwner, hostID, paneID string) (string, string) {
	if len(owners) == 0 || hostID == "" || paneID == "" {
		return hostID, paneID
	}
	for _, other := range hss {
		if other.Host == nil || other.Host.ID != hostID {
			continue
		}
		p := other.State.Snapshot.FindPane(paneID)
		if p == nil {
			return hostID, paneID
		}
		key, own, ok := p.MeshKey()
		if !ok || own {
			return hostID, paneID
		}
		if owner, exists := owners[key]; exists && owner.hostID != hostID {
			return owner.hostID, owner.paneID
		}
		return hostID, paneID
	}
	return hostID, paneID
}

func (a *App) hdsAllCanonicalPane(hostID, paneID string) (string, string) {
	sel := a.hdsSelected()
	if !a.hdsAllHostsOn(sel) {
		return hostID, paneID
	}
	hss := a.hdsAllHostSels(sel)
	return hdsAllCanonicalPaneIn(hss, hdsAllMeshOwners(hss), hostID, paneID)
}

// hdsAllActiveTab resolves the active row ID for hs in All computers. When the
// current route points at an SSH-mirrored pane on another host that was
// suppressed in favor of hs's own pane, the matching row on hs stays active.
func hdsAllActiveTab(hs hdsSel, hss []hdsSel, owners map[string]hdsAllMeshOwner, route string) string {
	if hs.Host == nil {
		return ""
	}
	routeHost, routePane, screen := hdsRouteOf(route)
	if screen || routeHost == "" || routePane == "" {
		return ""
	}
	canonHost, canonPane := hdsAllCanonicalPaneIn(hss, owners, routeHost, routePane)
	if canonHost != hs.Host.ID {
		return ""
	}
	snap := hs.State.Snapshot
	if pane := snap.FindPane(canonPane); pane != nil {
		return herdr.ConversationRowID(snap, pane.ID)
	}
	return ""
}

func (a *App) hdsAllVisibleConvs(hs hdsSel, owners map[string]hdsAllMeshOwner, now int64) []herdr.Conversation {
	if !hdsAllHostReady(hs) {
		return nil
	}
	var act herdr.ActivityState
	if hs.Activity != nil {
		act = hs.Activity.State()
	}
	list := a.hdsConversations(hs, &act, "")
	list = hdsAllDropMirrored(hs.Host.ID, list, owners)
	_, list = hdsSplitSnoozed(list, now)
	return list
}

func (a *App) hdsAllCollectRows(hss []hdsSel, now int64) []hdsAllRows {
	owners := hdsAllMeshOwners(hss)
	rows := make([]hdsAllRows, len(hss))
	for i := range hss {
		rows[i] = a.hdsAllRowsOfIn(hss[i], hss, owners, now)
	}
	return rows
}

func (a *App) hdsAllUnreadIn(hss []hdsSel, owners map[string]hdsAllMeshOwner, now int64) int {
	unread := 0
	for _, hs := range hss {
		if hs.Activity == nil {
			continue
		}
		for _, cv := range a.hdsAllVisibleConvs(hs, owners, now) {
			if cv.Unread {
				unread++
			}
		}
	}
	return unread
}

func (a *App) hdsAllUnreadCount(sel hdsSel, now int64) int {
	hss := a.hdsAllHostSels(sel)
	return a.hdsAllUnreadIn(hss, hdsAllMeshOwners(hss), now)
}

func hdsAllMarkAllReadIn(hss []hdsSel) {
	for _, hs := range hss {
		if !hdsAllHostReady(hs) || hs.Activity == nil {
			continue
		}
		if ids := hdsUnreadPanes(hs); len(ids) > 0 {
			hs.Activity.MarkAllSeen(ids)
		}
	}
}

// hdsAllMarkAllRead marks every unread pane across ready hosts in All computers
// as seen, including suppressed SSH mirrors so they do not resurface as unread
// if their owning host later disconnects.
func (a *App) hdsAllMarkAllRead(sel hdsSel) {
	hdsAllMarkAllReadIn(a.hdsAllHostSels(sel))
}

func (a *App) hdsAllList(c *ui.Context, p *theme.Palette, sel hdsSel) {
	a.hdsPrefs()
	now := c.Now().UnixMilli()
	hss := a.hdsAllHostSels(sel)
	for i := range hss {
		a.hdsPollWsIcons(hss[i])
	}
	rows := a.hdsAllCollectRows(hss, now)
	// Every computer's pinned chats in one Pinned section on top, as the
	// phone shows them (Discord: oreoft); each row still opens on its own
	// computer.
	a.hdsAllPinned(c, p, hss, rows, now)
	for i := range hss {
		hs, r := hss[i], rows[i]
		ui.Column(c.Key("all:"+hs.Host.ID)).Shrink(0).FillWidth().Padding(w3Num(10, 7), 0, 0, 0).Children(func() {
			a.hdsAllHost(c, p, hs, r, now)
		})
	}
	a.hdsAllLater(c, p, hss, rows, now)
	a.hdsAllDone(c, p, hss, rows, now) // hds_done.go
}

// hdsAllRowsOf is hs's chats, pinned ones apart (hds_pinned.go).
func (a *App) hdsAllRowsOf(hs hdsSel, now int64) hdsAllRows {
	return a.hdsAllRowsOfIn(hs, nil, nil, now)
}

func (a *App) hdsAllRowsOfIn(hs hdsSel, hss []hdsSel, owners map[string]hdsAllMeshOwner, now int64) hdsAllRows {
	if !hdsAllHostReady(hs) {
		return hdsAllRows{}
	}
	list := a.hdsAllVisibleConvs(hs, owners, now)
	laterMap := a.hdsLaterTabs(hs.Host.ID)
	laterRows, list := hdsSplitLater(laterMap, list, now)
	doneRows, list := hdsSplitDone(hs.State.DoneTabs, list)
	activeTab := hdsAllActiveTab(hs, hss, owners, a.cvRoute())
	if a.hds.unreadOnly {
		laterRows = hdsUnreadOf(laterRows, activeTab)
		doneRows = hdsUnreadOf(doneRows, activeTab)
		list = hdsUnreadOf(list, activeTab)
	}
	pinned, list := hdsSplitPinned(a.hdsPinnedTabs(hs.Host.ID), list)
	return hdsAllRows{list: list, pinned: pinned, later: laterRows, done: doneRows, laterMap: laterMap, activeTab: activeTab}
}

// hdsAllLater is the combined Later section at the bottom of All computers.
func (a *App) hdsAllLater(c *ui.Context, p *theme.Palette, hss []hdsSel, rows []hdsAllRows, now int64) {
	s := &a.hds
	count := 0
	for _, r := range rows {
		count += len(hdsUnits(r.later))
	}
	if count == 0 {
		return
	}
	ui.Column(c.Key("all-later")).Shrink(0).FillWidth().Padding(w3Num(10, 7), 0, 0, 0).Children(func() {
		a.hdsFoldSection(c, p, "lt", i18n.T("herdr.sidebar.later", "Later"), count, false, &s.laterFolded, "alma.herdr.laterFolded", func() {
			ui.Column(c.Key("lt-rows")).Shrink(0).Padding(2, 0, 0, 0).Children(func() {
				for i, r := range rows {
					if len(r.later) == 0 {
						continue
					}
					hs, r := hss[i], r
					units := hdsUnits(r.later)
					prevLater := s.laterRowMap
					w := s.accW
					s.laterRowMap = r.laterMap
					s.accW = hdsLaterAccWidth(c, units, r.laterMap, now)
					ui.Column(c.Key("lt:" + hs.Host.ID)).Shrink(0).FillWidth().Children(func() {
						a.hdsRenderBlocks(c, p, hs, "lt:"+hs.Host.ID, units, true, r.activeTab, now, true, false)
					})
					s.laterRowMap = prevLater
					s.accW = w
				}
			})
		})
	})
}

// hdsAllPinned is the one Pinned section over every computer's pins.
func (a *App) hdsAllPinned(c *ui.Context, p *theme.Palette, hss []hdsSel, rows []hdsAllRows, now int64) {
	s := &a.hds
	var all []herdr.Conversation
	count, blocked := 0, false
	for _, r := range rows {
		all = append(all, r.pinned...)
		count += len(hdsUnits(r.pinned))
		for _, cv := range r.pinned {
			if cv.Pane.Agent != "" && cv.Pane.AgentStatus == herdr.StatusBlocked {
				blocked = true
			}
		}
	}
	if count == 0 {
		return
	}
	ui.Column(c.Key("all-pinned")).Shrink(0).FillWidth().Padding(w3Num(10, 7), 0, 0, 0).Children(func() {
		a.hdsFoldSection(c, p, "pn", i18n.T("herdr.sidebar.pinned", "Pinned"), count, blocked, &s.pinnedFolded, "alma.herdr.pinnedFolded", func() {
			s.accW = hdsAccWidth(c, all, now)
			ui.Column(c.Key("pn-rows")).Shrink(0).Padding(2, 0, 0, 0).Children(func() {
				for i, r := range rows {
					if len(r.pinned) == 0 {
						continue
					}
					// Rows are keyed by tab id, which two computers can
					// share: each computer's pins get their own column.
					hs, r := hss[i], r
					ui.Column(c.Key("pn:" + hs.Host.ID)).Shrink(0).FillWidth().Children(func() {
						a.hdsRenderBlocks(c, p, hs, "pn:"+hs.Host.ID, hdsUnits(r.pinned), true, r.activeTab, now, false, false)
					})
				}
			})
		})
	})
}

// hdsAllHostRank orders a computer's chats: waiting on you, then working,
// then the rest, newest first.
func hdsAllHostRank(u hdsUnit) (rank int, last int64) {
	rank = 2
	for _, cv := range append([]herdr.Conversation{u.Lead}, u.Kids...) {
		if cv.Time > last {
			last = cv.Time
		}
		if cv.Pane.Agent == "" {
			continue
		}
		switch cv.Pane.AgentStatus {
		case herdr.StatusBlocked:
			rank = 0
		case herdr.StatusWorking:
			if rank > 1 {
				rank = 1
			}
		}
	}
	return rank, last
}

func (a *App) hdsAllHost(c *ui.Context, p *theme.Palette, hs hdsSel, rows hdsAllRows, now int64) {
	s := &a.hds
	st := hs.State
	name := hdsHostName(hs.Host)
	ui.Row(c.Key("head")).FillWidth().Gap(6).Padding(w3Num(4, 3), 8).AlignItems(ui.Center).Children(func() {
		hdsGroupLabel(c, p, name, p.MutedForeground)
		ui.Box(c).Grow(1)
		if look := hdsLookOf(hs.Host); look != nil && look.text != "" {
			ui.Text(c, look.text).FontSize(hdsSubFs()).TextColor(p.MutedForeground.Alpha(0.8)).MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
		}
	})
	note := func(text string) {
		ui.Text(c.Key("note"), text).FillWidth().Padding(2, 8, 4, 8).FontSize(hdsSubFs()).LineHeight(1.5).
			TextColor(p.MutedForeground).MaxLines(2).Ellipsis("…")
	}
	switch {
	case hs.Store == nil || st.Available == herdr.AvailUnknown:
		if h := hs.Host; h != nil && h.Status != nil && (h.Status.State == herdr.TunnelError || h.Status.State == herdr.TunnelClosed) {
			note(i18n.T("herdr.empty.unreachable", "Can't reach {{name}}", "name", name))
		} else {
			note(i18n.T("herdr.empty.connecting", "Connecting…"))
		}
		return
	case st.Available == herdr.AvailNo:
		note(i18n.T("herdr.empty.tooOld", "Update Alma on that computer to use its agents here."))
		return
	case !st.HerdrOnline:
		note(i18n.T("herdr.empty.offline", "herdr isn't running"))
		return
	case len(st.Snapshot.Workspaces) == 0 && !st.Live:
		note(i18n.T("herdr.empty.connecting", "Connecting…"))
		return
	}

	list, activeTab := rows.list, rows.activeTab
	if len(list) == 0 {
		if len(rows.pinned) > 0 || len(rows.later) > 0 || len(rows.done) > 0 {
			return // all of them are in Pinned, Later or Done
		}
		if s.unreadOnly {
			note(i18n.T("herdr.sidebar.allRead", "All caught up"))
		} else {
			note(i18n.T("herdr.page.noAgents", "No agents yet"))
		}
		return
	}

	type ranked struct {
		u    hdsUnit
		rank int
		last int64
	}
	var all []ranked
	for _, u := range hdsUnits(list) {
		r, last := hdsAllHostRank(u)
		all = append(all, ranked{u, r, last})
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].rank != all[j].rank {
			return all[i].rank < all[j].rank
		}
		return all[i].last > all[j].last
	})
	var groups [3][]hdsUnit
	shown, hidden := 0, 0
	for _, r := range all {
		open := false
		for _, cv := range append([]herdr.Conversation{r.u.Lead}, r.u.Kids...) {
			if cv.RowID() == activeTab {
				open = true
			}
		}
		if r.rank == 2 && shown >= hdsAllHostsCap && !open {
			hidden++
			continue
		}
		shown++
		groups[r.rank] = append(groups[r.rank], r.u)
	}
	s.accW = hdsAccWidth(c, list, now)
	ui.Column(c.Key("rows")).Shrink(0).FillWidth().Padding(2, 0, 0, 0).Children(func() {
		for rank, keys := range [3]string{"ny", "wk", "st"} {
			if len(groups[rank]) > 0 {
				a.hdsRenderBlocks(c, p, hs, keys, groups[rank], true, activeTab, now, rank == 1, false)
			}
		}
	})
	if hidden > 0 {
		more := ui.ButtonBase(c.Key("more")).FillWidth().Radius(6).Padding(w3Num(4, 3), 8).AlignItems(ui.Center).
			Label(i18n.T("herdr.host.moreChats", "{{count}} more", "count", hidden))
		fg := p.MutedForeground
		if more.Hovered() {
			more.Background(hdsPick(sbHoverFill(p), p.Foreground.Alpha(0.04)))
			fg = p.Foreground
		}
		more.Transition(colorFade(hoverDuration))
		more.Children(func() {
			ui.Text(c, i18n.T("herdr.host.moreChats", "{{count}} more", "count", hidden)).FontSize(hdsSubFs()).TextColor(fg)
		})
		if more.Clicked() && hs.Host != nil {
			a.hdsShowHost(hs.Host.ID)
		}
	}
}
