package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func lgGraphFixture(t *testing.T) api.LegionSquad {
	t.Helper()
	var s api.LegionSquad
	if err := json.Unmarshal([]byte(lgFakeSquad), &s); err != nil {
		t.Fatal(err)
	}
	s.Scaffold = nil
	s.Slots[1].Area, s.Slots[2].Area, s.Slots[3].Area = "Frontend", "Backend", "QA"
	return s
}

// A suggested graph is a draft, independent of the stored graph. Only the
// graph controls dependencies. Multiple tasks assigned to one unit can be
// ready together, but run one at a time.
func TestLegionGraphDraft(t *testing.T) {
	s := lgGraphFixture(t)
	g := newLGGraphEditor(&s)
	if err := g.validate(); err != "" || s.Graph != nil || s.Formation != "pincer" {
		t.Fatalf("bad starting draft %q: %+v", err, s)
	}
	if levels, err := lgGraphLevels(g.graph, true); err != "" || !reflect.DeepEqual(levels, [][]int{{0}, {1, 2}, {3}}) {
		t.Fatalf("default levels=%v, err=%q", levels, err)
	}
	saved := lgGraphCopy(&g.graph)
	s.Graph = &saved
	for _, edge := range [][2]string{{"n1", "n1"}, {"n1", "n2"}, {"n4", "n2"}, {"n2", "n1"}, {"missing", "n3"}} {
		g.connect(edge[0], edge[1])
		if g.err == "" || g.dirty() || len(g.history) != 0 {
			t.Fatalf("invalid edge %v accepted, graph=%v, err=%q", edge, g.graph, g.err)
		}
	}
	g.connect("n2", "n3")
	if !g.dirty() || !g.linked("n2", "n3") {
		t.Fatal("missing dependency")
	}
	g.undo()
	g.remove("n2")
	if g.node("n2") != nil || len(g.graph.Edges) != 2 {
		t.Fatalf("dangling edges=%v", g.graph.Edges)
	}
	g.undo()
	g.selectNode("n2")
	n := *g.node("n2")
	n.Title = ""
	g.edit(n, "title")
	if g.validate() == "" {
		t.Fatal("empty title accepted")
	}
	n.Title = strings.Repeat("测", 120)
	g.edit(n, "title")
	if g.validate() != "" || len(g.history) != 1 {
		t.Fatal("title input should undo together")
	}
	n.Task = strings.Repeat("审", 4001)
	g.edit(n, "task")
	if g.validate() == "" {
		t.Fatal("long task accepted")
	}
	g.undo()
	g.undo()
	if !reflect.DeepEqual(g.graph, saved) || g.dirty() {
		t.Fatal("undo changed the stored formation")
	}
	n = *g.node("n2")
	n.UnitID = "u1"
	g.edit(n, "")
	if g.err == "" || g.dirty() {
		t.Fatal("second commander task accepted")
	}
	g.add()
	id := g.selected
	if id != "n5" || g.node(id).UnitID != "u2" {
		t.Fatalf("unexpected new node %v", g.node(id))
	}
	g.connect("n1", id)
	levels, err := lgGraphLevels(g.graph, true)
	if err != "" || !reflect.DeepEqual(levels, [][]int{{0}, {1, 2}, {3, 4}}) {
		t.Fatalf("one member claimed both nodes %v %q", levels, err)
	}
	if len(s.Graph.Nodes) != 4 || len(s.Graph.Edges) != 4 {
		t.Fatal("draft changed the squad")
	}
	g.graph.Nodes[0].Agent = "claude" // the CLI may name the commander's own agent
	if g.validate() != "" {
		t.Fatal("commanding member cannot use their own agent")
	}
	x := lgxState{}
	if why := x.graphOverview(&s).problem; why != "" {
		t.Fatal(why)
	}
	s.Slots = s.Slots[:3]
	if g.validate() == "" || x.graphOverview(&s).problem == "" {
		t.Fatal("missing reviewer accepted")
	}
	s.Graph = nil
	if v := x.graphOverview(&s); len(v.plan.Nodes) != 3 || v.problem != "" {
		t.Fatal("preview still refers to a previous squad")
	}
}

// The two Chinese catalogs share a language code. Switching between them
// must refresh both suggested roles and validation messages on the same squad.
func TestLegionGraphPreviewCatalog(t *testing.T) {
	defer i18n.SetLanguage(i18n.Tag())
	s := lgGraphFixture(t)
	var x lgxState
	for _, lang := range []string{"zh", "zh-TW"} {
		i18n.SetLanguage(lang)
		if got, want := x.graphOverview(&s).plan.Nodes[0].Title, lgRole("cmd"); got != want {
			t.Fatalf("%s draft title = %q, want %q", lang, got, want)
		}
	}
	s.Graph = &api.LegionGraph{}
	for _, lang := range []string{"zh-TW", "zh"} {
		i18n.SetLanguage(lang)
		if got, want := x.graphOverview(&s).problem, lgGraphCountError(); got != want {
			t.Fatalf("%s validation = %q, want %q", lang, got, want)
		}
	}
}

func TestLegionGraphBounds(t *testing.T) {
	s := lgGraphFixture(t)
	g := newLGGraphEditor(&s)
	for len(g.graph.Nodes) < lgGraphLimit {
		g.add()
	}
	g.add()
	if len(g.graph.Nodes) != 64 || g.err == "" {
		t.Fatal("node limit ignored")
	}
	g.graph.Edges = nil
	for i, n := range g.graph.Nodes {
		for _, later := range g.graph.Nodes[i+1:] {
			g.graph.Edges = append(g.graph.Edges, api.LegionGraphEdge{From: n.ID, To: later.ID})
		}
	}
	if err := g.validate(); err != "" {
		t.Fatal(err)
	}
	g.arrange()
	g.canvas.w, g.canvas.h = 330, 425
	g.canvas.fit(g.graph)
	for _, n := range g.graph.Nodes {
		r := g.canvas.rect(n)
		if r.X < 0 || r.X+r.W > g.canvas.w || r.Y < 0 || r.Y+r.H > g.canvas.h {
			t.Fatalf("off canvas %v", r)
		}
	}
	preview := lgGraphMiniArrange(g.graph, 299)
	if !preview.dots || len(preview.positions) != 64 {
		t.Fatal("missing compact preview")
	}
	for id, r := range preview.positions {
		if r.X < 0 || r.X+r.W > preview.w || r.Y < 0 || r.Y+r.H > preview.h {
			t.Fatalf("preview lost %s at %v", id, r)
		}
	}
	g.selectNode("n64")
	if g.canvas.zoom < .8 {
		t.Fatal("node picker did not reveal distant card")
	}
	g.connect("n64", "n2")
	if g.err == "" {
		t.Fatal("cycle accepted")
	}
}

// Deleting an extra node must not leave the rest of a short graph out
// of frame. A long dependency through a column must have its own route.
func TestLegionGraphFrame(t *testing.T) {
	s := lgGraphFixture(t)
	g := newLGGraphEditor(&s)
	g.canvas.w, g.canvas.h = 814, 676
	g.add()
	g.connect("n4", "n5")
	g.arrange()
	g.add()
	g.canvas.oy += 300
	g.remove("n6")
	pos := make(map[string]ui.Rect)
	for _, n := range g.graph.Nodes {
		r := g.canvas.rect(n)
		if r.X < 0 || r.X+r.W > g.canvas.w || r.Y < 0 || r.Y+r.H > g.canvas.h {
			t.Fatalf("after removing a node %v is off canvas at %v", n.ID, r)
		}
		pos[n.ID] = r
	}
	if _, bypass := lgGraphLane(pos["n1"], pos["n4"], pos); bypass {
		t.Fatal("route should fit between parallel members")
	}
	r := pos["n4"]
	if lane, bypass := lgGraphLane(pos["n1"], pos["n5"], pos); !bypass || lane >= r.X && lane <= r.X+r.W {
		t.Fatal("long dependency hidden by a node")
	}
}

// Compact horizontal columns still need a bypass for a dependency that
// skips the middle card. A mixed or vertical layout keeps vertical ports.
func TestLegionGraphHorizontalRouting(t *testing.T) {
	const step = lgGraphW + lgGraphGapX
	graph := api.LegionGraph{
		Nodes: []api.LegionGraphNode{{ID: "a"}, {ID: "b", X: step}, {ID: "c", X: 2 * step}},
		Edges: []api.LegionGraphEdge{{From: "a", To: "b"}, {From: "b", To: "c"}, {From: "a", To: "c"}},
	}
	v := lgGraphCanvas{zoom: .85, ox: 20, oy: 70}
	pos := v.arrowRects(graph)
	lane, bypass := lgGraphLane(pos["a"], pos["c"], pos)
	middle := v.rect(graph.Nodes[1])
	if !v.horizontal || !bypass || lane >= middle.Y && lane <= middle.Y+middle.H {
		t.Fatalf("horizontal skip hidden behind %v at %v", middle, lane)
	}
	v.drag = &lgGraphDrag{id: "c"}
	graph.Nodes[2].X, graph.Nodes[2].Y = step, 120
	v.arrowRects(graph)
	if !v.horizontal {
		t.Fatal("ports moved during a drag")
	}
	v.drag = nil
	v.arrowRects(graph)
	if v.horizontal {
		t.Fatal("mixed dependencies should keep vertical ports")
	}
	graph.Edges = graph.Edges[2:] // a wide, downward diagonal
	v.arrowRects(graph)
	if v.horizontal {
		t.Fatal("a wide vertical layout switched to side ports")
	}
}

// A saved left-to-right join at 85% zoom. Drive the actual canvas
// and dependency checkboxes, with a nonzero origin for the arrow transform.
func TestLegionGraphSidePorts(t *testing.T) {
	fxWithLang(t, "en")
	s := lgGraphFixture(t)
	s.Graph = &api.LegionGraph{
		Nodes: []api.LegionGraphNode{
			{ID: "a", UnitID: "u1", Title: "Client"},
			{ID: "b", UnitID: "u2", Title: "Service", Y: 220},
			{ID: "c", UnitID: "u3", Title: "Tester", X: 360, Y: 110},
			{ID: "d", UnitID: "u4", Title: "Auditor", X: 720, Y: 110},
		},
		Edges: []api.LegionGraphEdge{{From: "a", To: "c"}, {From: "b", To: "c"}, {From: "c", To: "d"}},
	}
	g := newLGGraphEditor(&s)
	g.selected = "c"
	opts := []selOpt{{"a", "1. Client"}, {"b", "2. Service"}, {"c", "3. Tester"}, {"d", "4. Auditor"}}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(1120).Height(698).Padding(18, 22).Background(p.Background).Children(func() {
			ui.Column(c).Width(816).Height(662).Children(func() { g.canvasView(c, p, nil) })
			ui.Column(c).Width(260).Children(func() {
				lgGraphDependencies(c, p, g, *g.node(g.selected), opts, false)
			})
		})
	}, 1120, 698)
	tt.Frame() // measure the viewport
	tt.Frame()
	box, ok := tt.Find(lgFormation("graph"))
	if !ok || !g.canvas.horizontal || abs32f(g.canvas.zoom-.85) > .01 || g.dirty() {
		t.Fatalf("saved layout: canvas=%+v, box=%v, dirty=%v", g.canvas, box, g.dirty())
	}
	problemShot(tt, "lg-graph-side-ports.png")
	// Check the painted lines too. A misaligned painter transform can leave
	// the hit targets correct while drawing the arrows outside the canvas.
	checkStroke := func(x, y float32) {
		t.Helper()
		img := tt.Image()
		for i := int(x) - 5; i <= int(x)+5; i++ {
			for j := int(y) - 2; j <= int(y)+2; j++ {
				if img.RGBAAt(i, j).R < 190 { // darker than the faint grid
					return
				}
			}
		}
		t.Fatalf("missing stroke near (%g, %g)", x, y)
	}
	a, c := g.canvas.rect(*g.node("a")), g.canvas.rect(*g.node("c"))
	d := g.canvas.rect(*g.node("d"))
	checkStroke(box.X+(c.X+c.W+d.X)/2, box.Y+c.Y+c.H/2)
	if id, port := g.hit(a.X+a.W/2, a.Y+a.H); id != "a" || port != 0 {
		t.Fatal("the old bottom port still starts a dependency")
	}
	x0, y0 := box.X+a.X+a.W, box.Y+a.Y+a.H/2
	x1, y1 := box.X+c.X, box.Y+c.Y+c.H/2
	for _, reverse := range []bool{false, true} {
		if err := tt.Click("1. Client"); err != nil {
			t.Fatal(err)
		}
		if g.linked("a", "c") || !g.linked("b", "c") || !g.canvas.horizontal {
			t.Fatalf("removing one prerequisite disturbed the others: %v", g.graph.Edges)
		}
		if reverse {
			x0, y0, x1, y1 = x1, y1, x0, y0
		}
		tt.Press(x0, y0)
		tt.Move((x0+x1)/2, y0)
		if d := g.canvas.drag; d == nil || d.port == 0 || (d.port < 0) != reverse || !g.canvas.horizontal {
			t.Fatalf("reverse=%v, drag=%+v", reverse, d)
		}
		checkStroke(x0+(x1-x0)/4, y0)
		tt.Move(x1, y1)
		problemShot(tt, "lg-graph-side-drag.png")
		tt.Release(x1, y1)
		if !g.linked("a", "c") || g.selected != "c" || g.err != "" || !slices.Equal(g.graph.Nodes, s.Graph.Nodes) {
			t.Fatalf("reverse=%v, graph=%v, error=%q", reverse, g.graph, g.err)
		}
		g.undo()
		g.undo()
		tt.Frame()
		if g.dirty() {
			t.Fatal("undo did not restore the saved graph")
		}
	}
	g.arrange()
	tt.Frame()
	c = g.canvas.rect(*g.node("c"))
	if id, port := g.hit(c.X+c.W/2, c.Y); g.canvas.horizontal || id != "c" || port != -1 {
		t.Fatal("auto layout did not restore top inputs")
	}
	g.undo()
	tt.Frame()
	if !g.canvas.horizontal || !reflect.DeepEqual(g.graph, *s.Graph) {
		t.Fatal("undo did not restore the original positions and side ports")
	}
}

// Drive the same controls and routes as desktop and Web. A rejected save
// must leave the draft editable; a reload can be undone before saving again.
func TestLegionGraphEditorJourney(t *testing.T) {
	fxWithLang(t, "en")
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	chIsolateLocal(t)
	s := lgGraphFixture(t)
	var mu sync.Mutex
	saves, reads, deploys := 0, 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		emit := func(x any) { _ = json.NewEncoder(w).Encode(x) }
		switch r.URL.Path {
		case "/api/legion/squads":
			emit(map[string]any{"squads": []api.LegionSquad{s}})
		case "/api/legion/roster":
			emit(map[string]any{"units": []api.LegionUnit{}})
		case "/api/legion/squad/update":
			var b struct{ Squad, Formation string }
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Squad != s.ID || b.Formation != "graph" {
				t.Errorf("formation change %v, err=%v", b, err)
			}
			s.Formation = b.Formation
			s.UpdatedAt++
			emit(s)
		case "/api/legion/graph", "/api/legion/graph/set":
			if r.URL.Path == "/api/legion/graph/set" {
				var b api.LegionGraphView
				if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Squad != s.ID || b.Graph == nil || r.Method != "POST" {
					t.Errorf("save body %v, err=%v", b, err)
				}
				saves++
				if b.UpdatedAt != s.UpdatedAt {
					w.WriteHeader(409)
					emit(map[string]any{"error": "revision changed"})
					return
				}
				s.Graph = b.Graph
				s.UpdatedAt++
			} else {
				reads++
				if r.URL.Query().Get("squad") != s.ID || r.Method != "GET" {
					t.Errorf("reload %s", r.URL)
				}
			}
			emit(api.LegionGraphView{Squad: s.ID, Formation: s.Formation, Graph: s.Graph, UpdatedAt: s.UpdatedAt})
		case "/api/legion/deploy":
			deploys++
			w.WriteHeader(400)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	a := New()
	defer a.cancel()
	a.client = api.NewClient(srv.URL)
	posted := make(chan func(), 32)
	a.post = func(fn func()) { posted <- fn }
	p := theme.Light()
	st := a.lg()
	const w, h = 1180, 900
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(w).Height(h).Background(p.Background).Children(func() { a.lgPage(c, p) })
	}, w, h)
	tt.SetRendering(false)
	settle := func() {
		t.Helper()
		tt.Frame()
		deadline := time.After(5 * time.Second)
		for st.fetching || st.busy != "" {
			select {
			case fn := <-posted:
				fn()
			case <-deadline:
				t.Fatalf("waiting on %q: %v", st.busy, tt.Texts())
			}
			tt.Frame()
		}
		for range 3 {
			tt.Advance(350 * time.Millisecond)
			tt.Frame()
		}
	}
	shot := func(name string) {
		if os.Getenv("ALMA_SHOTS") != "" {
			tt.SetRendering(true)
			tt.Frame()
			problemShot(tt, name)
			tt.SetRendering(false)
		}
	}
	find := func(label string, minH float32) ui.Rect {
		t.Helper()
		for _, r := range slices.Backward(tt.FindAll(label)) {
			if r.H > minH && r.W > 0 && r.Y >= 0 && r.Y+r.H <= h {
				return r
			}
		}
		t.Fatalf("could not find %q in %q: %v", label, tt.Texts(), tt.FindAll(label))
		return ui.Rect{}
	}
	click := func(label string) {
		t.Helper()
		r := find(label, 0)
		tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		settle()
	}
	drag := func(x0, y0, x1, y1 float32) {
		t.Helper()
		tt.Press(x0, y0)
		tt.Move((x0+x1)/2, (y0+y1)/2)
		tt.Move(x1, y1)
		tt.Release(x1, y1)
		settle()
	}
	settle()
	click("Graph")
	if st.squad() == nil || st.squad().Formation != "graph" || st.squad().Graph != nil {
		t.Fatal("formation selection persisted the draft")
	}
	shot("lg-graph-squad.png")
	click("Deploy")
	if st.deploy.open {
		t.Fatal("opened deploy before a graph was saved")
	}
	click("Edit graph")
	g := a.lgx().graph
	if g == nil || g.canvas.w == 0 || g.canvas.h == 0 {
		t.Fatalf("missing graph dialog: %v", tt.Texts())
	}
	shot("lg-graph-editor.png")
	node := find("Frontend", 40)
	x0, y0 := node.X+node.W/2, node.Y+node.H/2
	drag(x0, y0, x0-35, y0+15)
	if g.selected != "n2" || g.node("n2").X >= -30 || len(g.history) != 1 {
		t.Fatalf("drag = %+v, selected %q, history %d", g.node("n2"), g.selected, len(g.history))
	}
	shot("lg-graph-node.png")
	click("Auto layout")
	if g.node("n2").X != 0 {
		t.Fatal("auto layout failed")
	}
	click("Undo")
	if g.node("n2").X >= -30 {
		t.Fatal("could not undo auto layout")
	}
	click("Undo")
	front, back := find("Frontend", 40), find("Backend", 40)
	connect := func(a, b ui.Rect) { drag(a.X+a.W/2, a.Y+a.H, b.X+b.W/2, b.Y) }
	connect(front, back)
	if !g.linked("n2", "n3") || g.selected != "n3" {
		t.Fatalf("dragging the output to an input failed: %v, %s", g.graph.Edges, g.err)
	}
	click("Auto layout")
	pos := make(map[string]ui.Rect)
	for _, n := range g.graph.Nodes {
		pos[n.ID] = g.canvas.rect(n)
	}
	first, a1 := lgGraphLane(pos["n1"], pos["n3"], pos)
	next, a2 := lgGraphLane(pos["n2"], pos["n4"], pos)
	if !a1 || !a2 || first == next {
		t.Fatal("successive dependencies overlap behind the column")
	}
	shot("lg-graph-bypass.png")
	click("Undo")
	connect(back, front)
	if g.err == "" || g.linked("n3", "n2") {
		t.Fatal("cycle allowed")
	}
	click("Undo")
	if g.linked("n2", "n3") {
		t.Fatal("dependency survived undo")
	}
	click("Add node")
	if len(g.graph.Nodes) != 5 {
		t.Fatal("add failed")
	}
	click("Delete node")
	if len(g.graph.Nodes) != 4 {
		t.Fatal("delete failed")
	}
	click("Simulate")
	click("Next")
	states := g.simulationStates()
	if states["n1"] != "approved" || states["n2"] != "running" || states["n3"] != "running" || states["n4"] != "blocked" {
		t.Fatalf("parallel step %v", states)
	}
	shot("lg-graph-rehearsal.png")
	click("Next")
	if g.simulationStates()["n4"] != "running" {
		t.Fatal("join failed")
	}
	click("Next")
	if g.simulationStates()["n4"] != "approved" {
		t.Fatal("rehearsal did not finish")
	}
	click("Edit graph")
	click("Save")
	if g.open || st.squad().Graph == nil {
		t.Fatalf("save failed: %+v", st.squad())
	}
	click("Edit graph")
	g = a.lgx().graph
	click("Add node")
	click("Cancel")
	if !g.confirm {
		t.Fatal("closing a dirty graph lost the draft")
	}
	click("Back")
	mu.Lock()
	s.UpdatedAt++ // another caller changed the squad
	mu.Unlock()
	click("Save")
	if !g.open || g.err == "" || len(g.graph.Nodes) != 5 {
		t.Fatal("stale save lost the draft")
	}
	click("Reload graph")
	if len(g.graph.Nodes) != 4 || g.dirty() {
		t.Fatalf("reload %v", g.graph)
	}
	click("Undo")
	if len(g.graph.Nodes) != 5 || !g.dirty() {
		t.Fatal("reload could not be undone")
	}
	click("Save")
	click("Deploy")
	if !st.deploy.open {
		t.Fatal("deploy didn't open with a saved graph")
	}
	mu.Lock()
	defer mu.Unlock()
	if saves != 3 || reads != 1 || deploys != 0 || len(s.Graph.Nodes) != 5 {
		t.Fatalf("saves=%d reads=%d deploys=%d stored graph=%+v", saves, reads, deploys, s.Graph)
	}
}

// Keep five equal formation cards on an ordinary page. Shorter screens
// still expose the whole editor, its node picker and the primary action.
func TestLegionGraphResponsive(t *testing.T) {
	for _, lang := range []string{"en", "zh", "zh-TW", "ja", "ko", "ru", "vi", "tr"} {
		t.Run(lang, func(t *testing.T) {
			fxWithLang(t, lang)
			a := New()
			defer a.cancel()
			s := lgGraphFixture(t)
			s.Formation = "graph"
			s.Graph = new(api.LegionGraph)
			*s.Graph = lgGraphSuggestion(&s)
			a.lg().squads = []api.LegionSquad{s}
			a.lg().squadID = s.ID
			p := theme.Light()
			w, h := float32(712), float32(330)
			show := false
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Width(w).Height(h).Background(p.Background).Children(func() {
					if !show {
						a.lgFormationRow(c, p, &s)
					}
					a.lgGraphDialog(c, p)
				})
			}, int(w), int(h))
			tt.SetRendering(false)
			settle := func() {
				for range 4 {
					tt.Advance(400 * time.Millisecond)
					tt.Frame()
				}
			}
			shot := func(id string) {
				if os.Getenv("ALMA_SHOTS") != "" {
					tt.SetRendering(true)
					tt.Frame()
					problemShot(tt, "lg-graph-"+id+"-"+lang+".png")
					tt.SetRendering(false)
				}
			}
			settle()
			shot("formations")
			if len(lgFormations) != 5 {
				t.Fatal(lgFormations)
			}
			prev := ui.Rect{}
			for i, f := range lgFormations {
				r, ok := tt.Find(lgFormation(f))
				if !ok || r.H < 48 || (i > 0 && (r.Y != prev.Y || r.X <= prev.X)) {
					t.Fatalf("formation %s at %+v after %+v", f, r, prev)
				}
				prev = r
			}
			for _, width := range []int{360, 720, 1200} {
				show = true
				w, h = float32(width), 620
				p = theme.Dark()
				tt.SetSize(int(w), int(h))
				g := newLGGraphEditor(&s)
				g.selectNode("n2")
				a.lgx().graph = g
				settle()
				shot(strconv.Itoa(width))
				for _, label := range []string{i18n.T("common.save", "Save"), i18n.T("legion.graph.add", "Add node")} {
					r, ok := tt.Find(label)
					if !ok || r.W < 18 || r.X < 0 || r.Y < 0 || r.X+r.W > w || r.Y+r.H > h {
						t.Fatalf("%v at %q %v: %v", width, label, r, tt.Texts())
					}
				}
				if g.canvas.w <= 0 || g.canvas.h <= 0 {
					t.Fatalf("canvas unavailable at %d", width)
				}
			}
		})
	}
}
