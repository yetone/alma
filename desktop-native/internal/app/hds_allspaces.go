package app

import (
	"strings"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// The workspace filter of All computers: every computer's workspaces in the
// one bar on top, in the look and the order chosen in the More menu, as the
// phones' Agents tab has them. The looks (hds_wsstyle.go) draw one
// computer's snapshot, so they get one with every computer's workspaces in
// it. Two computers can both have a "w1": there a workspace goes by its
// computer's id and its own, and is given back to its computer before
// anything is done with it (hdsAllPart).

// hdsAllHostID stands for every computer, where one's id goes.
const hdsAllHostID = "*all"

// hdsAllMemo is the snapshot of every computer's, put together again only
// when one of them has another.
type hdsAllMemo struct {
	parts []hdsSel // every computer this frame
	key   []hdsAllKey
	snap  herdr.Snapshot
}

type hdsAllKey struct {
	store      *herdr.Store
	seq        uint64
	host, name string
	ready      bool
}

func hdsAllID(host, id string) string { return host + "\x00" + id }

// hdsAllSplit is the computer and the workspace of an id hdsAllID made.
func hdsAllSplit(id string) (host, ws string, ok bool) { return strings.Cut(id, "\x00") }

// hdsAllReady is whether the computer's chats can show.
func hdsAllReady(hs hdsSel) bool {
	st := hs.State
	return hs.Store != nil && hs.Host != nil && st.Available == herdr.AvailYes && st.HerdrOnline &&
		(len(st.Snapshot.Workspaces) > 0 || st.Live)
}

// hdsAllParts is each computer as it is selected alone.
func (a *App) hdsAllParts(sel hdsSel) []hdsSel {
	hosts := sel.Hosts.Hosts
	out := make([]hdsSel, len(hosts))
	for i := range hosts {
		h := hosts[i]
		st, act := a.hdsWatch(h.ID)
		out[i] = hdsSel{Reg: sel.Reg, Hosts: sel.Hosts, Host: &h, Store: st, Activity: act, State: st.State()}
	}
	return out
}

// hdsAllSel is every computer together, for the workspace filter. It has no
// store: nothing is done to it.
func (a *App) hdsAllSel(sel hdsSel) hdsSel {
	m := &a.hds.all
	m.parts = a.hdsAllParts(sel)
	key := make([]hdsAllKey, len(m.parts))
	for i, hs := range m.parts {
		key[i] = hdsAllKey{store: hs.Store, seq: hs.State.Seq, host: hs.Host.ID, name: hdsHostName(hs.Host), ready: hdsAllReady(hs)}
	}
	if !sameKeys(m.key, key) {
		m.key, m.snap = key, hdsAllSnapshot(m.parts)
	}
	var muted map[string]bool
	for _, hs := range m.parts {
		for id, on := range hs.State.Muted {
			if muted == nil {
				muted = map[string]bool{}
			}
			muted[hdsAllID(hs.Host.ID, id)] = on
		}
	}
	return hdsSel{Reg: sel.Reg, Hosts: sel.Hosts, Host: &herdr.Host{ID: hdsAllHostID},
		State: herdr.State{Available: herdr.AvailYes, HerdrOnline: true, Snapshot: m.snap, Muted: muted}}
}

func sameKeys(a, b []hdsAllKey) bool {
	if a == nil || len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// hdsAllSnapshot is what the filter reads of every computer's snapshot, a
// workspace's machine being the computer it is on.
func hdsAllSnapshot(parts []hdsSel) herdr.Snapshot {
	var out herdr.Snapshot
	for _, hs := range parts {
		if !hdsAllReady(hs) {
			continue
		}
		host, name, snap := hs.Host.ID, hdsHostName(hs.Host), hs.State.Snapshot
		for _, w := range snap.Workspaces {
			w.ID = hdsAllID(host, w.ID)
			also := make([]string, len(w.Also))
			for i, id := range w.Also {
				also[i] = hdsAllID(host, id)
			}
			w.Also = also
			if w.Machine == "" {
				w.Machine = name
			} else {
				w.Machine = name + " · " + w.Machine // over SSH from that one
			}
			out.Workspaces = append(out.Workspaces, w)
		}
		for _, t := range snap.Tabs {
			t.ID, t.WorkspaceID = hdsAllID(host, t.ID), hdsAllID(host, t.WorkspaceID)
			out.Tabs = append(out.Tabs, t)
		}
		for _, pn := range snap.Panes {
			pn.ID, pn.TabID, pn.WorkspaceID = hdsAllID(host, pn.ID), hdsAllID(host, pn.TabID), hdsAllID(host, pn.WorkspaceID)
			out.Panes = append(out.Panes, pn)
		}
	}
	return out
}

// hdsAllPart is the computer a workspace of the filter is on, and the
// workspace as that computer has it; nil when it is gone.
func (a *App) hdsAllPart(id string) (hdsSel, *herdr.Workspace) {
	host, ws, ok := hdsAllSplit(id)
	if !ok {
		return hdsSel{}, nil
	}
	for _, hs := range a.hds.all.parts {
		if hs.Host.ID == host {
			return hs, hs.State.Snapshot.FindWorkspace(ws)
		}
	}
	return hdsSel{}, nil
}

// hdsAllProject is the workspace the filter of all (hdsAllSel) is on, nil
// for every one: one closed since, or on a computer that went away, shows
// everything again.
func (a *App) hdsAllProject(all hdsSel) *herdr.Workspace {
	if a.hdsTreeOn() {
		return nil // folders show every workspace
	}
	id := a.hdsProject(hdsAllHostID)
	if id == "" {
		return nil
	}
	return all.State.Snapshot.FindWorkspace(id)
}

// hdsFilterID is the workspace id sel's filter is on, "" for all. All
// computers has one filter for them all, apart from each computer's own.
func (a *App) hdsFilterID(sel hdsSel) string {
	if sel.Host == nil {
		return ""
	}
	if !a.hdsAllHostsOn(sel) {
		return a.hdsProject(sel.Host.ID)
	}
	if host, ws, ok := hdsAllSplit(a.hdsProject(hdsAllHostID)); ok && host == sel.Host.ID {
		return ws
	}
	return ""
}

// hdsAllPins is every computer's pinned workspaces, as the filter names them.
func (a *App) hdsAllPins() []string {
	var out []string
	for _, hs := range a.hds.all.parts {
		for _, id := range a.hdsPinnedWorkspaces(hs.Host.ID) {
			out = append(out, hdsAllID(hs.Host.ID, id))
		}
	}
	return out
}

// hdsAllLaterTabs is every computer's tabs put off, named the same way.
func (a *App) hdsAllLaterTabs() map[string]int64 {
	out := map[string]int64{}
	for _, hs := range a.hds.all.parts {
		for id, until := range a.hdsLaterTabs(hs.Host.ID) {
			out[hdsAllID(hs.Host.ID, id)] = until
		}
	}
	return out
}

// hdsAllUnread counts what is unread on every computer, in the workspace
// the filter is on.
func (a *App) hdsAllUnread(all hdsSel) int {
	project, n := a.hdsAllProject(all), 0
	for _, hs := range a.hds.all.parts {
		pid := a.hdsFilterID(hs)
		if !hdsAllReady(hs) || project != nil && pid == "" {
			continue
		}
		if project == nil {
			pid = ""
		}
		act := hs.Activity.State()
		list := a.hds.convs.view(hs, &act, pid)
		for i := range list {
			if list[i].Unread {
				n++
			}
		}
	}
	return n
}

// hdsAllFollow moves the filter of All computers to the workspace of a pane
// opened on host, when it is on another (hdsFollowPane).
func (a *App) hdsAllFollow(host, pane string) {
	at, cur, ok := hdsAllSplit(a.hdsProject(hdsAllHostID))
	if !ok {
		return
	}
	if at != host {
		cur = ""
	}
	if id, ok := hdsFollowSpace(a.hds.reg.Store(host).State().Snapshot, cur, pane); ok {
		a.hdsSetProject(hdsAllHostID, hdsAllID(host, id))
	}
}
