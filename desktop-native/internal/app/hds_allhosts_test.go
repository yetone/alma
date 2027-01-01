package app

import (
	"testing"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// TestHdsAllGroupWS: a computer's chats group by workspace, in the order
// each workspace first appears in the sorted list (needs-you first), with
// empty workspaces left out and a tab whose workspace is unknown still
// listed (under a group with no heading).
func TestHdsAllGroupWS(t *testing.T) {
	snap := herdr.Snapshot{Workspaces: []herdr.Workspace{
		{ID: "code", Label: "Code"},
		{ID: "tilde", Label: "~"},
		{ID: "empty", Label: "Empty"},
		{ID: "code2", Label: "Code", Also: []string{"code-also"}},
	}}
	unit := func(tab, ws string) hdsUnit {
		return hdsUnit{Lead: herdr.Conversation{Tab: herdr.Tab{ID: tab, WorkspaceID: ws}}}
	}
	all := []hdsAllRanked{
		{u: unit("t1", "tilde"), rank: 0},
		{u: unit("t2", "code2"), rank: 2},
		{u: unit("t3", "tilde"), rank: 2},
		{u: unit("t4", "code-also"), rank: 1},
		{u: unit("t5", "ghost"), rank: 2},
	}
	got := hdsAllGroupWS(snap, all)
	if len(got) != 3 {
		t.Fatalf("groups = %d, want 3 (tilde, code, ghost)", len(got))
	}
	// Group order follows the first chat of each in all: tilde first (t1
	// waits on you), then code, then the unknown workspace.
	if got[0].id != "tilde" || got[1].id != "code2" {
		t.Fatalf("group order = %q, %q; want tilde, code2", got[0].id, got[1].id)
	}
	if len(got[0].units) != 2 || got[0].units[0].u.Lead.Tab.ID != "t1" || got[0].units[1].u.Lead.Tab.ID != "t3" {
		t.Fatalf("tilde units wrong: %+v", got[0].units)
	}
	if got[0].units[0].rank != 0 || got[0].units[1].rank != 2 {
		t.Fatalf("tilde ranks wrong: %+v", got[0].units)
	}
	if got[1].ws == nil || got[1].ws.Label != "Code" {
		t.Fatalf("code group lost its workspace: %+v", got[1].ws)
	}
	// A folded workspace (Also) files under the workspace that lists it.
	if len(got[1].units) != 2 || got[1].units[0].u.Lead.Tab.ID != "t2" || got[1].units[1].u.Lead.Tab.ID != "t4" || got[1].units[1].rank != 1 {
		t.Fatalf("code units wrong: %+v", got[1].units)
	}
	if got[2].ws != nil || len(got[2].units) != 1 || got[2].units[0].u.Lead.Tab.ID != "t5" {
		t.Fatalf("unknown workspace chat wrong: %+v", got[2])
	}
	for _, g := range got {
		if g.ws != nil && g.ws.Label == "Empty" {
			t.Fatalf("empty workspace made a group")
		}
	}
}

func TestHdsAllGroupWSNoWorkspace(t *testing.T) {
	u := hdsUnit{Lead: herdr.Conversation{Tab: herdr.Tab{ID: "t1"}}}
	got := hdsAllGroupWS(herdr.Snapshot{}, []hdsAllRanked{{u: u, rank: 2}})
	if len(got) != 1 || got[0].ws != nil || len(got[0].units) != 1 {
		t.Fatalf("no-workspace group = %+v", got)
	}
}
