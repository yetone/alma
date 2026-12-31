package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A draft should survive typing, a change of member and a trip to another
// node. The same dependencies edited on the canvas are toggled here.
func TestLegionGraphInspector(t *testing.T) {
	fxWithLang(t, "en")
	var s api.LegionSquad
	if err := json.Unmarshal([]byte(lgFakeSquad), &s); err != nil {
		t.Fatal(err)
	}
	s.Graph = &api.LegionGraph{
		Nodes: []api.LegionGraphNode{
			{ID: "plan", UnitID: "u1", Title: "Plan"},
			{ID: "build", UnitID: "u3", Title: "Build"},
			{ID: "test", UnitID: "u4", Title: "Test"},
		},
		Edges: []api.LegionGraphEdge{{From: "build", To: "test"}},
	}
	a := New()
	defer a.cancel()
	g := newLGGraphEditor(&s)
	g.selectNode("build")
	p := theme.Light()
	const w, h = 272, 720
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(w).Height(h).Background(p.Card).Children(func() {
			a.lgGraphInspector(c, p, &s, g)
		})
	}, w, h)
	settle := func() {
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
	}
	press := func(text string) {
		t.Helper()
		if err := tt.Click(text); err != nil {
			t.Fatalf("%v in %q", err, tt.Texts())
		}
		settle()
	}
	typeIn := func(label string, value string) {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %q in %q", label, tt.Texts())
		}
		tt.ClickAt(r.X+18, r.Y+r.H+18)
		tt.Key(ui.Cmd, ui.KeyA)
		for _, ch := range value {
			tt.Type(string(ch))
			tt.Frame()
		}
	}
	settle()
	problemShot(tt, "lg-graph-inspector.png")
	if !tt.HasText("Model · sonnet") {
		t.Fatalf("missing inherited model in %q", tt.Texts())
	}
	typeIn("Role title", "开发")
	typeIn("Task", "Build API")
	typeIn("Deliverable", "API tests")
	press("Member default · Claude Code")
	if err := tt.ChooseMenuItem("pi"); err != nil {
		t.Fatalf("%v in %q", err, tt.Menu())
	}
	settle()
	if g.node("build").Agent != "pi" || !tt.HasText("Model · The agent's default") {
		t.Fatalf("override kept the other agent's model: %+v in %q", g.node("build"), tt.Texts())
	}
	press("Cleo · " + lgRole("eng"))
	if tt.HasText("Ada · " + lgRole("cmd")) {
		t.Fatal("offered the commander a second node")
	}
	problemShot(tt, "lg-graph-units.png")
	press("Bolt · " + lgRole("eng"))
	press("Allow Swarm")
	n := g.node("build")
	if n.Title != "开发" || n.Task != "Build API" || n.Deliverable != "API tests" || n.UnitID != "u2" || n.Agent != "" || !n.Swarm {
		t.Fatalf("node edits: %+v, %q", n, tt.Texts())
	}
	press("1. Plan · Ada")
	if !g.linked("plan", "build") {
		t.Fatal("didn't add dependency")
	}
	press("3. Test · Dune")
	if g.err == "" || g.linked("test", "build") {
		t.Fatal("checking a downstream node allowed a cycle")
	}
	press("1. Plan · Ada")
	if g.err != "" || g.linked("plan", "build") {
		t.Fatal("didn't remove dependency")
	}
	press("2. 开发 · Bolt")
	problemShot(tt, "lg-graph-nodes.png")
	options := tt.FindAll("1. Plan · Ada")
	for _, r := range options {
		if r.Y < h/2 {
			tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
			break
		}
	}
	settle()
	if g.selected != "plan" || !tt.HasText("The commander starts at the root.") {
		t.Fatalf("didn't pick commander: %q in %q", g.selected, tt.Texts())
	}
	press("Delete node")
	if g.node("plan") != nil || g.selected != "build" || g.node("build").Task != "Build API" {
		t.Fatalf("wrong node after delete: %+v", g.graph)
	}
	g.undo()
	settle()
	if g.node("plan") == nil || g.node("build").Task != "Build API" || s.Graph.Nodes[1].Task != "" {
		t.Fatal("undo or working draft changed unrelated fields")
	}
	g.selectNode("build")
	settle()
	typeIn("Role title", "界")
	tt.Type(strings.Repeat("界", 120))
	tt.Frame()
	if !tt.HasText("121/120") || g.validate() == "" {
		t.Fatalf("missing title limit on Unicode title: %q", tt.Texts())
	}
}
