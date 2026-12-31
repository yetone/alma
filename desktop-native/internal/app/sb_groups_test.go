package app

import (
	"encoding/json"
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
	t3.WorkspaceID, t3.UpdatedAt = s("p1"), now
	a.threads = []api.Thread{t1, t2, t3}
	a.current = "t_solo"
	a.sidebarShown = true
	a.sb.collapsedGroups = map[string]bool{}
	a.sbTouch()

	tt := ui.NewTester(a.View, 1100, 760)
	tt.SetScale(2)
	frames := func() { // longer than a fold takes
		for i := 0; i < 45; i++ {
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
