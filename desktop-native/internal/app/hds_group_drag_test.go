package app

import (
	"slices"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func newGroupedTree(t *testing.T) *hdsTreeRig {
	t.Helper()
	ws := herdr.Workspace{ID: "w", Label: "Project", Folder: "/code/project"}
	snap := herdr.Snapshot{Workspaces: []herdr.Workspace{ws}}
	groups := map[string]herdr.ThreadGroup{}
	for i, id := range []string{"Alpha", "Bravo", "Charlie", "Delta", "Echo", "Foxtrot"} {
		snap.Tabs = append(snap.Tabs, herdr.Tab{ID: id, WorkspaceID: ws.ID, Label: id, AgentStatus: herdr.StatusIdle})
		snap.Panes = append(snap.Panes, herdr.Pane{ID: "hc:" + id, TabID: id, WorkspaceID: ws.ID, Cwd: ws.Folder, Agent: "claude", AgentStatus: herdr.StatusIdle, Title: id})
		if i < 3 {
			groups[id] = herdr.ThreadGroup{ID: "a", Name: "First"}
		} else if i < 5 {
			groups[id] = herdr.ThreadGroup{ID: "b", Name: "Second"}
		}
	}
	r := newHdsTreeWithSnapshot(t, snap, true, 520)
	r.a.hdsSaveLocalGroups("local", groups)
	r.tt.Invalidate()
	r.settle()
	return r
}

func (r *hdsTreeRig) dragGroup(t *testing.T, src, dst string, after bool) bool {
	t.Helper()
	tt := r.tt
	from, ok := tt.Find(src)
	if !ok {
		t.Fatalf("missing %q in %q", src, tt.Texts())
	}
	to, ok := tt.Find(dst)
	if !ok {
		t.Fatalf("missing %q in %q", dst, tt.Texts())
	}
	y := to.Y + to.H*0.25
	if after {
		y = to.Y + to.H*0.75
	}
	tt.Press(128, from.Y+from.H/2)
	tt.Move(130, from.Y+from.H/2+7)
	tt.Move(130, y)
	d := r.a.hds.split
	if d == nil {
		t.Fatal("drag did not start")
	}
	hit := d.groupDrop.group.ID != ""
	tt.Release(130, y)
	r.settle()
	if r.a.hds.split != nil {
		t.Fatal("drag did not end")
	}
	return hit
}

func TestHdsGroupDragTree(t *testing.T) {
	r := newGroupedTree(t)
	a, tt := r.a, r.tt
	drag := func(src, dst string, after bool) {
		t.Helper()
		if !r.dragGroup(t, src, dst, after) {
			t.Fatalf("no target for %s -> %s", src, dst)
		}
	}
	check := func(want ...string) {
		t.Helper()
		if got := r.order(want...); !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	check("Alpha", "Bravo", "Charlie", "Delta", "Echo")
	// Move away after crossing a valid target: no stale drop on release.
	src, _ := tt.Find("Alpha")
	second, _ := tt.Find("Second")
	tt.Press(128, src.Y+src.H/2)
	tt.Move(128, src.Y+src.H/2+6)
	tt.Move(128, second.Y+second.H/2)
	tt.Release(450, 610)
	r.settle()
	if g, _ := a.hdsGroupOf("local", "Alpha"); g.ID != "a" {
		t.Fatal("a cancelled drag changed groups")
	}
	drag("Charlie", "Alpha", false)
	check("Charlie", "Alpha", "Bravo")
	drag("Charlie", "Bravo", true)
	check("Alpha", "Bravo", "Charlie")
	drag("Bravo", "Echo", false)
	if g, _ := a.hdsGroupOf("local", "Bravo"); g.ID != "b" {
		t.Fatal("not moved to second group")
	}
	check("Delta", "Bravo", "Echo")
	drag("Foxtrot", "First", false)
	check("Alpha", "Charlie", "Foxtrot")
	a.hdsToggleGroupCollapsed("local", "b")
	tt.Invalidate()
	r.settle()
	drag("Charlie", "Second", false)
	if g, _ := a.hdsGroupOf("local", "Charlie"); g.ID != "b" {
		t.Fatal("drop onto folded header failed")
	}
	a.hdsToggleGroupCollapsed("local", "b")
	LocalFlush()
	artPrefsMu.Lock()
	artPrefsData = nil // simulate reloading ui-prefs.json from disk
	artPrefsMu.Unlock()
	a.hds.groupOrder = nil
	a.hds.groups = nil
	tt.Invalidate()
	r.settle()
	check("Delta", "Bravo", "Echo", "Charlie")
	if len(a.hdsGroupOrders("remote")) != 0 {
		t.Fatal("order leaked to another host")
	}
}

func TestHdsGroupTreeFolderBoundary(t *testing.T) {
	r := newGroupedTree(t)
	r.sel.State.Snapshot.FindPane("hc:Charlie").Cwd = "/code/project/sub"
	r.sel.State.Seq++
	r.tt.Invalidate()
	r.settle()
	if r.dragGroup(t, "Charlie", "Delta", true) {
		t.Fatal("offered a position in another folder")
	}
	if g, _ := r.a.hdsGroupOf("local", "Charlie"); g.ID != "a" {
		t.Fatal("invalid insertion changed the chat's group")
	}
	// A header changes membership without promising a position in that folder.
	if !r.dragGroup(t, "Charlie", "Second", false) {
		t.Fatal("group header unavailable")
	}
	if g, _ := r.a.hdsGroupOf("local", "Charlie"); g.ID != "b" {
		t.Fatal("header did not change membership")
	}
}

func TestHdsGroupDragWorker(t *testing.T) {
	r := newGroupedTree(t)
	r.a.hds.swarms = map[string]*hdsSwarmHost{"local": {off: true, teams: []hdsSwarmTeam{{Lead: "hc:Alpha", Panes: []string{"hc:Bravo"}}}}}
	r.tt.Invalidate()
	r.settle()
	if r.dragGroup(t, "Bravo", "Second", false) {
		t.Fatal("offered a group drop for a nested worker")
	}
	if g, _ := r.a.hdsGroupOf("local", "Bravo"); g.ID != "a" {
		t.Fatal("nested worker changed group")
	}
}

func TestHdsGroupAppendWhileFiltered(t *testing.T) {
	r := newGroupedTree(t)
	for _, id := range []string{"Delta", "Foxtrot"} {
		p := r.sel.State.Snapshot.FindPane("hc:" + id)
		p.AgentStatus = herdr.StatusDone
		r.sel.Activity.MarkUnread(p.ID)
	}
	r.sel.State.Seq++
	r.a.hds.unreadOnly = true
	r.tt.Invalidate()
	r.settle()
	if r.tt.HasText("Echo") {
		t.Fatal("read chat was not filtered")
	}
	if !r.dragGroup(t, "Foxtrot", "Second", false) {
		t.Fatal("group header unavailable")
	}
	r.a.hds.unreadOnly = false
	r.tt.Invalidate()
	r.settle()
	want := []string{"Delta", "Echo", "Foxtrot"}
	if got := r.order(want...); !slices.Equal(got, want) {
		t.Fatalf("after clearing unread filter: got %q, want %q", got, want)
	}
}
