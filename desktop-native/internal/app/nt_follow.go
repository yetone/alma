package app

import "github.com/yetone/alma/desktop-native/internal/herdr"

// A notification's click shows what it is about in the sidebar too, not
// only in the main area (Discord: Sloan): with the sidebar kept to one
// workspace, a chat or an agent from another one opened on the right
// while the left still listed the old workspace, its row nowhere in sight.

// ntFollowThread lets the chat list show thread id once it is open: a
// workspace (ux72) that leaves it out gives way to the one its project
// is in, else to every project, and the Projects tree scrolls to its row.
func (a *App) ntFollowThread(id string) {
	t := a.threadByID(id)
	if t == nil {
		return
	}
	if a.ux39Out(t, a.ux39ScopeKey()) {
		root := sbUncat
		if t.WorkspaceID != nil && *t.WorkspaceID != "" && a.sbWorkspace(*t.WorkspaceID) != nil {
			root = a.ux39Root(*t.WorkspaceID)
		}
		if sp := a.ux72SpaceOf(root); sp != "" {
			a.ux72Select(sp)
		} else {
			a.ux39SetAll(nil)
		}
	}
	a.sbReveal(id, false)
}

// ntFollowAgent moves the herdr side's workspace filter to the workspace
// of the agent path opens, when it keeps to another one.
func (a *App) ntFollowAgent(path string) {
	host, pane, ok := herdr.AgentsRoute(path)
	if !ok {
		return
	}
	a.hdsFollowPane(host, pane)
}

// hdsFollowPane is the same for a pane opened from anywhere, the sidebar's
// rows included (Discord: Sloan): with the filter on workspace A, a chat
// of workspace B opened on the right while the left stayed on A.
func (a *App) hdsFollowPane(host, pane string) {
	if a.hds.reg == nil || host == "" || pane == "" {
		return
	}
	if a.hdsAllHostsOn(hdsSel{Hosts: a.hds.reg.State()}) {
		a.hdsAllFollow(host, pane) // hds_allspaces.go
	}
	cur := a.hdsProject(host)
	if cur == "" {
		return
	}
	if id, ok := hdsFollowSpace(a.hds.reg.Store(host).State().Snapshot, cur, pane); ok {
		a.hdsSetProject(host, id)
	}
}

// hdsFollowSpace is the space to show for pane when the filter is on cur:
// the space holding the pane's workspace (it may be folded into another),
// and false when cur already shows it or the pane is unknown.
func hdsFollowSpace(snap herdr.Snapshot, cur, pane string) (string, bool) {
	p := snap.FindPane(pane)
	if p == nil || p.WorkspaceID == "" {
		return "", false
	}
	if sp := snap.SpaceOf(cur); sp != nil && sp.Has(p.WorkspaceID) || p.WorkspaceID == cur {
		return "", false
	}
	if sp := snap.SpaceOf(p.WorkspaceID); sp != nil {
		return sp.ID, true
	}
	return p.WorkspaceID, true
}
