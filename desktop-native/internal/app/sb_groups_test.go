package app

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func makeGroupedThread(id, title string, grp *sbThreadGroup) api.Thread {
	m := map[string]any{}
	if grp != nil {
		m["threadGroup"] = map[string]any{"id": grp.ID, "name": grp.Name}
	}
	b, _ := json.Marshal(m)
	return api.Thread{ID: id, Title: title, Metadata: b}
}

func TestSbBuildSimpleItemsCoalesceAndCollapse(t *testing.T) {
	mu := &sbThreadGroup{ID: "grp_mu", Name: "Mu 编辑与文档组件"}
	a := &App{
		threads: []api.Thread{
			makeGroupedThread("t1", "Solo Top", nil),
			makeGroupedThread("t2", "Commander", mu),
			makeGroupedThread("t3", "Solo Mid", nil),
			makeGroupedThread("t4", "Worker 1", mu),
			makeGroupedThread("t5", "Worker 2", mu),
		},
		current: "t4",
	}
	a.sb.collapsedGroups = map[string]bool{}
	rows := []int{0, 1, 2, 3, 4}

	// Expanded: t1, header(Mu), t2, t4, t5, t3
	items := a.sbBuildSimpleItems(rows)
	if len(items) != 6 {
		t.Fatalf("expanded items len = %d, want 6", len(items))
	}
	if items[0].key != "t1" || !items[1].isGroup || items[1].group.ID != "grp_mu" || len(items[1].members) != 3 {
		t.Fatalf("unexpected head items: %+v %+v", items[0], items[1])
	}
	if items[2].key != "t2" || !items[2].inGroup || !items[2].tgFirst || items[2].tgLast {
		t.Fatalf("unexpected member 0: %+v", items[2])
	}
	if items[3].key != "t4" || !items[3].inGroup || items[3].tgFirst || items[3].tgLast {
		t.Fatalf("unexpected member 1: %+v", items[3])
	}
	if items[4].key != "t5" || !items[4].inGroup || items[4].tgFirst || !items[4].tgLast {
		t.Fatalf("unexpected member 2: %+v", items[4])
	}
	if items[5].key != "t3" || items[5].inGroup {
		t.Fatalf("unexpected tail item: %+v", items[5])
	}

	// Collapsed: keeps ONLY active thread t4 under the collapsed group header.
	a.sb.collapsedGroups["grp_mu"] = true
	collapsed := a.sbBuildSimpleItems(rows)
	if len(collapsed) != 4 {
		t.Fatalf("collapsed items len = %d, want 4", len(collapsed))
	}
	if collapsed[1].key != "tg:grp_mu" || collapsed[2].key != "t4" || !collapsed[2].tgFirst || !collapsed[2].tgLast {
		t.Fatalf("unexpected collapsed active view: %+v", collapsed)
	}

	// Collapsed with active thread outside group: hides all members.
	a.current = "t1"
	collapsedAll := a.sbBuildSimpleItems(rows)
	if len(collapsedAll) != 3 || collapsedAll[1].key != "tg:grp_mu" || collapsedAll[2].key != "t3" {
		t.Fatalf("unexpected fully collapsed view: %+v", collapsedAll)
	}
}

func TestSbGroupRenameAndDissolve(t *testing.T) {
	mu := &sbThreadGroup{ID: "grp_mu", Name: "Mu Docs"}
	a := &App{
		threads: []api.Thread{
			makeGroupedThread("t1", "A", mu),
			makeGroupedThread("t2", "B", mu),
			makeGroupedThread("t3", "C", nil),
		},
	}
	a.sbRenameThreadGroup("grp_mu", "Mu Suite")
	for _, idx := range []int{0, 1} {
		g := sbGroupOf(&a.threads[idx])
		if g == nil || g.Name != "Mu Suite" {
			t.Fatalf("thread %d group = %+v, want Mu Suite", idx, g)
		}
	}
	if sbGroupOf(&a.threads[2]) != nil {
		t.Fatalf("ungrouped thread unexpectedly got group")
	}

	a.sbDissolveThreadGroup("grp_mu")
	for i := range a.threads {
		if g := sbGroupOf(&a.threads[i]); g != nil {
			t.Fatalf("thread %d still grouped after dissolve: %+v", i, g)
		}
	}
}

func TestSbGroupUIProjectAndSimple(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	s := func(v string) *string { return &v }
	mu := &sbThreadGroup{ID: "grp_mu", Name: "Mu Docs"}
	a, _ := liveApp()
	a.settingsTree = map[string]any{}
	a.sidebarMode = "project"
	a.sb.workspaces = []api.Workspace{{ID: "p1", Name: "Website"}}
	now := time.Now().UTC().Format(time.RFC3339)
	t1 := makeGroupedThread("t_cap", "Commander", mu)
	t1.WorkspaceID, t1.UpdatedAt = s("p1"), now
	t2 := makeGroupedThread("t_w1", "Worker Alpha", mu)
	t2.WorkspaceID, t2.UpdatedAt = s("p1"), now
	t3 := makeGroupedThread("t_solo", "Standalone", nil)
	t3.WorkspaceID, t3.UpdatedAt = s("p1"), time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	a.threads = []api.Thread{t3, t1, t2}
	a.current = "t_solo"
	a.sidebarShown = true
	a.sb.collapsedGroups = map[string]bool{}
	a.sbTouch()

	tt := ui.NewTester(a.View, 1100, 760)
	tt.SetScale(2)
	frames := func() {
		for i := 0; i < 12; i++ {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	frames()
	for _, want := range []string{"Mu Docs", "Commander", "Worker Alpha", "Standalone"} {
		if !tt.HasText(want) {
			t.Fatalf("Project mode missing %q", want)
		}
	}
	// Clicking group header collapses members while keeping group title and standalone row.
	if err := tt.Click("Mu Docs"); err != nil {
		t.Fatal(err)
	}
	frames()
	if tt.HasText("Commander") || tt.HasText("Worker Alpha") {
		t.Fatalf("expected group members hidden after collapse")
	}
	if !tt.HasText("Mu Docs") || !tt.HasText("Standalone") {
		t.Fatalf("expected group header and standalone row to stay visible")
	}
	// Right-clicking group header opens group menu.
	if err := tt.RightClick("Mu Docs"); err != nil {
		t.Fatal(err)
	}
	frames()
	if !tt.HasText("Rename group…") || !tt.HasText("Ungroup all") {
		t.Fatalf("expected group context menu items after right click")
	}
	// Pinning moves the collapsed group ahead of the newer chat immediately.
	for _, action := range []string{"Pin group", "Unpin group"} {
		if err := tt.Click(action); err != nil {
			t.Fatal(err)
		}
		frames()
		group, ok := tt.Find("Mu Docs")
		solo, found := tt.Find("Standalone")
		if !ok || !found || (group.Y < solo.Y) != (action == "Pin group") || tt.HasText("Commander") {
			t.Fatalf("after %s: group %v, standalone %v, expected a collapsed group in the new position", action, group, solo)
		}
		if err := tt.RightClick("Mu Docs"); err != nil {
			t.Fatal(err)
		}
		frames()
	}
	// Clicking "Ungroup all" dissolves the group.
	if err := tt.Click("Ungroup all"); err != nil {
		t.Fatal(err)
	}
	frames()
	if tt.HasText("Mu Docs") {
		t.Fatalf("group header still visible after Ungroup all")
	}
	if !tt.HasText("Commander") || !tt.HasText("Worker Alpha") {
		t.Fatalf("members should return as ungrouped rows after Ungroup all")
	}
}

func TestSbPinnedGroups(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	first := &sbThreadGroup{ID: "grp_a", Name: "Docs"}
	second := &sbThreadGroup{ID: "grp_b", Name: "Code"}
	a := &App{threads: []api.Thread{
		makeGroupedThread("solo", "Latest", nil),
		makeGroupedThread("a1", "One", first),
		makeGroupedThread("other", "Other", nil),
		makeGroupedThread("b", "Two", second),
		makeGroupedThread("a2", "Three", first),
	}}
	rows := []int{0, 1, 2, 3, 4}
	check := func(want ...string) {
		t.Helper()
		var got []string
		for _, item := range a.sbBuildSimpleItems(rows) {
			got = append(got, item.key)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("simple sidebar = %v, want %v", got, want)
		}
	}
	a.sbToggleGroupPinned(second.ID)
	a.sbToggleGroupPinned(first.ID)
	check("tg:grp_a", "a1", "a2", "tg:grp_b", "b", "solo", "other")

	// Both groups stay visible even when the project shows just one recent item.
	a.current = "a2"
	a.sbToggleGroupCollapsed(first.ID)
	items := a.sbProjEmitGrouped(nil, 0, "p", "p", rows, 1, false, func(ti, k int) sbProjItem {
		return sbProjItem{kind: sbPKRow, ti: ti}
	})
	if len(items) != 6 || items[0].kind != sbPKThreadGroup || items[0].tg.ID != first.ID ||
		!items[1].inTG || items[1].ti != 4 || items[2].kind != sbPKThreadGroup || items[2].tg.ID != second.ID ||
		!items[3].inTG || items[3].ti != 3 || items[4].kind != sbPKRow || items[4].ti != 0 ||
		items[5].kind != sbPKFold || items[5].hidden != 1 {
		t.Fatalf("unexpected folded project rows: %+v", items)
	}

	a.sbToggleGroupPinned(first.ID)
	check("tg:grp_b", "b", "solo", "tg:grp_a", "a2", "other")
	a.sbRenameThreadGroup(second.ID, "Renamed")
	if fresh := new(App); !fresh.sbGroupPinned(second.ID) || fresh.sbGroupPinned(first.ID) {
		t.Fatal("group pins should survive a rename and reload, including unpinning")
	}
	a.sbDissolveThreadGroup(second.ID)
	if new(App).sbGroupPinned(second.ID) {
		t.Fatal("dissolved group is still pinned")
	}
}
