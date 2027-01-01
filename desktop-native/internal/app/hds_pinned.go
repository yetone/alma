package app

// Pinned herdr chats: a conversation pinned from its context menu sits in
// a Pinned section at the top of the sidebar, in the order it was pinned,
// whatever its agent is doing; it leaves Needs you, Working, Settled and
// its workspace group while pinned (its row still shows what it is doing).
// The computer's Alma keeps the pins (GET/PUT /api/herdr/pins), so the
// desktop, the phone and every other client of it show the same ones; the
// pins this app kept itself before (alma.herdr.pinned.<host>) go up once.
// Against an older Alma they stay here. A pin whose tab herdr doesn't show
// is left out of the list, not dropped (Herdr Core restarting shows none
// for a while); archiving the chat unpins it.

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func hdsPinnedKey(host string) string           { return "alma.herdr.pinned." + host }
func hdsPinnedWorkspacesKey(host string) string { return "alma.herdr.pinnedWorkspaces." + host }

// hdsPinStore is host's store when its Alma keeps the pins, else nil.
func (a *App) hdsPinStore(host string) (*herdr.Store, []string) {
	if a.hds.reg == nil {
		return nil, nil
	}
	st := a.hds.reg.Running(host)
	if st == nil {
		return nil, nil
	}
	pins := st.State().Pins
	if pins == nil {
		return nil, nil
	}
	return st, pins
}

// hdsWsPinStore is host's store when its Alma keeps workspace pins, else nil.
func (a *App) hdsWsPinStore(host string) (*herdr.Store, []string) {
	if a.hds.reg == nil {
		return nil, nil
	}
	st := a.hds.reg.Running(host)
	if st == nil {
		return nil, nil
	}
	pins := st.State().PinnedWorkspaces
	if pins == nil {
		return nil, nil
	}
	return st, pins
}

// hdsLocalPins is the pins this app keeps itself for host.
func (a *App) hdsLocalPins(host string) []string {
	s := &a.hds
	if s.pinned == nil {
		s.pinned = map[string][]string{}
	}
	if v, ok := s.pinned[host]; ok {
		return v
	}
	var v []string
	artPrefGet(hdsPinnedKey(host), &v)
	s.pinned[host] = v
	return v
}

func (a *App) hdsSaveLocalPins(host string, pins []string) {
	a.hdsLocalPins(host)
	a.hds.pinned[host] = pins
	artPrefSet(hdsPinnedKey(host), pins)
}

// hdsLocalWsPins is the workspace pins this app keeps itself for host.
func (a *App) hdsLocalWsPins(host string) []string {
	s := &a.hds
	if s.pinnedWs == nil {
		s.pinnedWs = map[string][]string{}
	}
	if v, ok := s.pinnedWs[host]; ok {
		return v
	}
	var v []string
	artPrefGet(hdsPinnedWorkspacesKey(host), &v)
	s.pinnedWs[host] = v
	return v
}

func (a *App) hdsSaveLocalWsPins(host string, pins []string) {
	a.hdsLocalWsPins(host)
	a.hds.pinnedWs[host] = pins
	artPrefSet(hdsPinnedWorkspacesKey(host), pins)
}

func hdsPinCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}

// hdsPinnedWorkspaces is host's pinned workspace ids, in the order they were pinned.
func (a *App) hdsPinnedWorkspaces(host string) []string {
	if host == "" {
		return nil
	}
	if host == hdsAllHostID {
		return a.hdsAllPins() // hds_allspaces.go
	}
	st, pins := a.hdsWsPinStore(host)
	if st == nil {
		return a.hdsLocalWsPins(host)
	}
	if s := &a.hds; !s.pinWsMoved[host] {
		if s.pinWsMoved == nil {
			s.pinWsMoved = map[string]bool{}
		}
		s.pinWsMoved[host] = true
		if old := a.hdsLocalWsPins(host); len(old) > 0 && len(pins) > 0 {
			a.hdsSaveLocalWsPins(host, nil)
		} else if len(old) > 0 {
			go func() {
				ctx, cancel := hdsPinCtx()
				defer cancel()
				if st.SetPinnedWorkspaces(ctx, old) == nil {
					a.update(func() { a.hdsSaveLocalWsPins(host, nil) })
				}
			}()
		}
	}
	return pins
}

func (a *App) hdsIsWorkspacePinned(host string, ws herdr.Workspace) bool {
	for _, id := range a.hdsPinnedWorkspaces(host) {
		if ws.Has(id) {
			return true
		}
	}
	return false
}

// hdsSetWorkspacePinned pins ws on host (last among pinned workspaces) or unpins it.
func (a *App) hdsSetWorkspacePinned(host string, ws herdr.Workspace, on bool) {
	if host == "" || ws.ID == "" {
		return
	}
	if st, _ := a.hdsWsPinStore(host); st != nil {
		go func() {
			ctx, cancel := hdsPinCtx()
			defer cancel()
			if err := st.SetWorkspacePinned(ctx, ws, on); err != nil {
				a.hdsFail("herdr.menu.pinWorkspaceFailed", "Couldn't change pinned workspaces: {{error}}", err)
			}
		}()
		return
	}
	var next []string
	for _, id := range a.hdsLocalWsPins(host) {
		if ws.Has(id) {
			if on {
				return
			}
			continue
		}
		next = append(next, id)
	}
	if on {
		next = append(next, ws.ID)
	}
	a.hdsSaveLocalWsPins(host, next)
}

// hdsSortedSpaces returns sel's workspaces in pin-first + chosen sort order.
func (a *App) hdsSortedSpaces(sel hdsSel) []herdr.Workspace {
	var pins []string
	if sel.Host != nil {
		pins = a.hdsPinnedWorkspaces(sel.Host.ID)
	}
	return hdsSortSpaces(sel.State.Snapshot, a.hds.spaceSort, pins...)
}

// hdsWsSpacesOf returns All (nil), then sel's workspaces in pin-first + chosen sort order.
func (a *App) hdsWsSpacesOf(sel hdsSel) []*herdr.Workspace {
	var pins []string
	if sel.Host != nil {
		pins = a.hdsPinnedWorkspaces(sel.Host.ID)
	}
	return hdsWsSpaces(sel.State.Snapshot, a.hds.spaceSort, pins...)
}

// hdsPinnedTabs is host's pinned tab ids, in the order they were pinned.
func (a *App) hdsPinnedTabs(host string) []string {
	st, pins := a.hdsPinStore(host)
	if st == nil {
		return a.hdsLocalPins(host)
	}
	if s := &a.hds; !s.pinMoved[host] {
		// The pins kept here before go up once, unless the computer has
		// some already; then they are left behind.
		if s.pinMoved == nil {
			s.pinMoved = map[string]bool{}
		}
		s.pinMoved[host] = true
		if old := a.hdsLocalPins(host); len(old) > 0 && len(pins) > 0 {
			a.hdsSaveLocalPins(host, nil)
		} else if len(old) > 0 {
			// Kept here until the computer has them; tried once a run.
			go func() {
				ctx, cancel := hdsPinCtx()
				defer cancel()
				if st.SetPins(ctx, old) == nil {
					a.update(func() { a.hdsSaveLocalPins(host, nil) })
				}
			}()
		}
	}
	return pins
}

func (a *App) hdsIsPinned(host, tab string) bool {
	for _, id := range a.hdsPinnedTabs(host) {
		if id == tab {
			return true
		}
	}
	return false
}

// hdsSetPinned pins tab on host (last in the section) or unpins it.
func (a *App) hdsSetPinned(host, tab string, on bool) {
	if host == "" || tab == "" {
		return
	}
	if st, _ := a.hdsPinStore(host); st != nil {
		go func() {
			ctx, cancel := hdsPinCtx()
			defer cancel()
			if err := st.SetPinned(ctx, tab, on); err != nil {
				a.hdsFail("herdr.menu.pinFailed", "Couldn't change pinned chats: {{error}}", err)
			}
		}()
		return
	}
	var next []string
	for _, id := range a.hdsLocalPins(host) {
		if id != tab {
			next = append(next, id)
		}
	}
	if on {
		next = append(next, tab)
	}
	a.hdsSaveLocalPins(host, next)
}

// hdsUnpinArchived unpins the tab of a chat being archived. Nothing else
// drops a pin: a pin whose tab a snapshot lacks is only left out of the
// list (hdsSplitPinned). Herdr Core leaves a tab out of its snapshot until
// its terminals are back, so pruning by snapshot unpinned every chat each
// time it restarted.
func (a *App) hdsUnpinArchived(host string, snap herdr.Snapshot, paneID string) {
	pane := snap.FindPane(paneID)
	if pane == nil || pane.TabID == "" || len(snap.PanesOf(pane.TabID)) > 1 {
		return
	}
	if a.hdsIsPinned(host, pane.TabID) {
		a.hdsSetPinned(host, pane.TabID, false)
	}
}

// hdsSplitPinned takes the pinned conversations out of rows, in pin order.
func hdsSplitPinned(pins []string, rows []herdr.Conversation) (pinned, rest []herdr.Conversation) {
	if len(pins) == 0 {
		return nil, rows
	}
	at := make(map[string]int, len(pins))
	for i, id := range pins {
		at[id] = i
	}
	// A pin is a tab: every agent in it comes along, in the tab's order,
	// and so do the tabs listed under it (swarm workers / child agents,
	// hds_nest.go), keeping each parent+children tree intact.
	home := hdsHomes(rows)
	slot := make([][]herdr.Conversation, len(pins))
	for i := range rows {
		if j, ok := at[home(rows[i])]; ok {
			slot[j] = append(slot[j], rows[i])
			continue
		}
		rest = append(rest, rows[i])
	}
	for _, cvs := range slot {
		pinned = append(pinned, cvs...)
	}
	return pinned, rest
}

// hdsPinnedSection is the Pinned section: its rows, undimmed, across spaces.
func (a *App) hdsPinnedSection(c *ui.Context, p *theme.Palette, sel hdsSel, rows []herdr.Conversation, showProject bool, activeTab string, now int64) {
	s := &a.hds
	blocked := false
	for _, cv := range rows {
		if cv.Pane.Agent != "" && cv.Pane.AgentStatus == herdr.StatusBlocked {
			blocked = true
		}
	}
	units := hdsUnits(rows)
	a.hdsFoldSection(c, p, "pn", i18n.T("herdr.sidebar.pinned", "Pinned"), len(units), blocked, &s.pinnedFolded, "alma.herdr.pinnedFolded", func() {
		// A section's own trailing column, as Working's and the time
		// sections' are: with the whole list's, a pinned agent at work had
		// its 12px spinner pushed out by Yesterday's width, a blank gap
		// before it.
		w := s.accW
		s.accW = hdsAccWidth(c, rows, now)
		ui.Column(c.Key("pn-rows")).Shrink(0).Padding(2, 0, 0, 0).Children(func() {
			a.hdsRenderBlocks(c, p, sel, "pn", units, showProject, activeTab, now, false, false)
		})
		s.accW = w // Needs you and the spaces below keep the list's
	})
}

// hdsWithout is rows less the ones in drop.
func hdsWithout(rows, drop []herdr.Conversation) []herdr.Conversation {
	if len(drop) == 0 {
		return rows
	}
	gone := make(map[string]bool, len(drop))
	for _, cv := range drop {
		gone[cv.RowID()] = true
	}
	var out []herdr.Conversation
	for _, cv := range rows {
		if !gone[cv.RowID()] {
			out = append(out, cv)
		}
	}
	return out
}
