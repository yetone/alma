package app

import (
	"slices"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// Two computers with the same ids in one snapshot keep apart, and each
// workspace says which computer it is on.
func TestHdsAllSnapshotKeepsComputersApart(t *testing.T) {
	part := func(id, label string, remote bool, st herdr.AgentStatus) hdsSel {
		store := herdr.NewStore(&herdr.Backend{HostID: id})
		return hdsSel{Host: &herdr.Host{ID: id, Label: label, Remote: remote}, Store: store,
			State: herdr.State{Available: herdr.AvailYes, HerdrOnline: true, Live: true, Snapshot: herdr.Snapshot{
				Workspaces: []herdr.Workspace{{ID: "w1", Label: "alma", Also: []string{"w9"}}, {ID: "w2", Label: "box", Machine: "nas"}},
				Tabs:       []herdr.Tab{{ID: "t1", WorkspaceID: "w1"}, {ID: "t9", WorkspaceID: "w9"}},
				Panes:      []herdr.Pane{{ID: "p1", TabID: "t1", WorkspaceID: "w1", Agent: "codex", AgentStatus: st}},
			}}}
	}
	off := part("gone", "Gone", true, herdr.StatusIdle)
	off.State.HerdrOnline = false
	snap := hdsAllSnapshot([]hdsSel{part(herdr.LocalHostID, "", false, herdr.StatusIdle), part("studio", "Studio", true, herdr.StatusBlocked), off})
	if len(snap.Workspaces) != 4 || len(snap.Tabs) != 4 || len(snap.Panes) != 2 {
		t.Fatalf("%d workspaces, %d tabs, %d panes", len(snap.Workspaces), len(snap.Tabs), len(snap.Panes))
	}
	studio := snap.FindWorkspace(hdsAllID("studio", "w1"))
	if studio == nil || studio.Machine != "Studio" {
		t.Fatalf("studio's workspace: %+v", studio)
	}
	if n := len(snap.SpaceTabs(*studio)); n != 2 {
		t.Errorf("studio's workspace holds %d tabs, want its own and the folded one's", n)
	}
	if w := snap.FindWorkspace(hdsAllID("studio", "w2")); w == nil || w.Machine != "Studio · nas" {
		t.Errorf("a workspace over SSH: %+v", w)
	}
	st := hdsWsStats(snap)
	if st[hdsAllID(herdr.LocalHostID, "w1")].waiting || !st[studio.ID].waiting {
		t.Errorf("who waits: %+v", st)
	}

	// The orders run over every computer's.
	ids := func(by string, pins ...string) (out []string) {
		for _, w := range hdsSortSpaces(snap, by, pins...) {
			h, id, _ := hdsAllSplit(w.ID)
			out = append(out, h+"/"+id)
		}
		return
	}
	loc := herdr.LocalHostID
	if got, want := ids(hdsSortHerdr), []string{loc + "/w1", loc + "/w2", "studio/w1", "studio/w2"}; !slices.Equal(got, want) {
		t.Errorf("as on the computers: %q", got)
	}
	if got, want := ids(hdsSortName), []string{loc + "/w1", "studio/w1", loc + "/w2", "studio/w2"}; !slices.Equal(got, want) {
		t.Errorf("by name: %q", got)
	}
	if got := ids(hdsSortStatus); got[0] != "studio/w1" {
		t.Errorf("needs you first: %q", got)
	}
	if got := ids(hdsSortHerdr, hdsAllID("studio", "w2")); got[0] != "studio/w2" {
		t.Errorf("pinned first: %q", got)
	}
}
