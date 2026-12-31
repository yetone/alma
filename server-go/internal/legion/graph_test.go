package legion

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func graphDraft(t *testing.T) (*rig, string, *Graph) {
	t.Helper()
	r := newRig(t)
	v, err := r.svc.CreateSquad(obj("projectId", "p1", "name", "Shop"))
	id := at(must(t, v, err), "id").(string)
	for _, c := range []struct{ name, role string }{
		{"指挥官", "cmd"}, {"前端", "eng"}, {"api", "eng"}, {"qa", "rev"}, {"other", "cmd"},
	} {
		if _, err := r.svc.Recruit(obj("squad", id, "callsign", c.name, "role", c.role)); err != nil {
			t.Fatal(err)
		}
	}
	// The declaration order of siblings and the order of their edges differ.
	g := &Graph{
		Nodes: []GraphNode{
			{ID: "plan", UnitID: "指挥官", Title: "Assign"},
			{ID: "test", UnitID: "qa", Title: "Test"},
			{ID: "ui_1", UnitID: "前端", Title: "Build UI", X: -0.5, Y: 42.5, Swarm: true, Task: "登录", Deliverable: "Screenshots", Agent: "pi"},
			{ID: "后端-2", UnitID: "API", Title: "Build API"},
		},
		Edges: []GraphEdge{{"plan", "后端-2"}, {"plan", "ui_1"}, {"后端-2", "test"}, {"ui_1", "test"}},
	}
	return r, id, g
}

func TestGraphDefinitionRoundTrip(t *testing.T) {
	r, id, g := graphDraft(t)
	s := r.svc
	q := obj("squad", id)
	v, err := s.GraphShow(q)
	before := must(t, v, err)
	if at(before, "graph") != nil || at(before, "valid") != false || at(before, "problem") != nil {
		t.Fatal(before)
	}
	changed := 0
	s.host.Changed = func() { changed++ }
	body := obj("squad", "shop", "graph", g, "updatedAt", at(before, "updatedAt"))
	v, err = s.GraphValidate(body)
	dry := must(t, v, err)
	if jstr(at(dry, "levels")) != `[["plan"],["ui_1","后端-2"],["test"]]` || at(dry, "valid") != true {
		t.Fatal(dry)
	}
	v, err = s.GraphShow(q)
	if got := must(t, v, err); jstr(got) != jstr(before) || changed != 0 {
		t.Fatalf("validation mutated the squad: %v", got)
	}
	v, err = s.GraphSet(body)
	saved := must(t, v, err)
	if changed != 1 || at(saved, "formation") != "graph" || at(saved, "updatedAt") == at(before, "updatedAt") {
		t.Fatal(saved, changed)
	}
	if at(saved, "graph.nodes.3.unitId") != at(r.unitBy("api"), "id") || at(saved, "graph.nodes.2.unitId") != at(r.unitBy("前端"), "id") {
		t.Fatalf("unit IDs: %v", saved)
	}
	// Typos in the envelope must not fall back to this saved graph or to
	// the only squad on this computer.
	_, err = s.GraphValidate(obj("squad", id, "grahp", g))
	wantErr(t, err, "grahp")
	_, err = s.GraphSet(obj("sqaud", "wrong", "graph", g))
	wantErr(t, err, "sqaud")
	_, err = s.GraphSet(obj("squad", arr(id), "graph", g))
	wantErr(t, err, "squad")
	if changed != 1 {
		t.Fatal("bad request overwrote the graph")
	}
	// Responses and in-memory inputs must never alias the stored graph.
	g.Nodes[0].Title = "changed"
	v.(graphView).Graph.Edges[0].To = "wrong"
	if _, err := s.UpdateUnit(obj("unit", "api", "callsign", "backend")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateSquad(obj("squad", id, "formation", "relay")); err != nil {
		t.Fatal(err)
	}
	reloaded := r.open("legion.json")
	v, err = reloaded.GraphValidate(q)
	after := must(t, v, err)
	if at(after, "formation") != "relay" || jstr(at(after, "graph")) != jstr(at(saved, "graph")) {
		t.Fatalf("saved: %v, reloaded: %v", saved, after)
	}
	if _, err := reloaded.Dismiss(obj("unit", "backend")); err != nil {
		t.Fatal(err)
	}
	v, err = reloaded.GraphShow(q)
	stale := must(t, v, err)
	if at(stale, "valid") != false || at(stale, "problem") == nil || jstr(at(stale, "graph")) != jstr(at(saved, "graph")) {
		t.Fatalf("the old graph must still open for repair: %v", stale)
	}
	_, err = reloaded.GraphValidate(q)
	wantErr(t, err, "member")
}

func TestGraphInvalidDraftIsNeverSaved(t *testing.T) {
	r, id, draft := graphDraft(t)
	s := r.svc
	if _, err := s.Recruit(obj("callsign", "outside")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		want string
		edit func(*Graph)
	}{
		{"1 to 64", func(g *Graph) { g.Nodes = nil }},
		{"1 to 64", func(g *Graph) { g.Nodes = make([]GraphNode, 65) }},
		{"node ID", func(g *Graph) { g.Nodes[0].ID = "--op" }},
		{"node ID", func(g *Graph) { g.Nodes[1].ID = strings.Repeat("测", 65) }},
		{"duplicate graph node", func(g *Graph) { g.Nodes[1].ID = "plan" }},
		{"title", func(g *Graph) { g.Nodes[2].Title = " \n " }},
		{"title", func(g *Graph) { g.Nodes[2].Title = strings.Repeat("测", 121) }},
		{"4000", func(g *Graph) { g.Nodes[2].Task = strings.Repeat("a", 4001) }},
		{"4000", func(g *Graph) { g.Nodes[3].Deliverable = strings.Repeat("a", 4001) }},
		{"position", func(g *Graph) { g.Nodes[2].Y = -1e7 }},
		{"member", func(g *Graph) { g.Nodes[1].UnitID = "outside" }},
		{"member", func(g *Graph) { g.Nodes[1].UnitID = "" }},
		{"unknown agent", func(g *Graph) { g.Nodes[2].Agent = "unknown" }},
		{"commander's agent", func(g *Graph) { g.Nodes[0].Agent = "codex" }},
		{"first commander", func(g *Graph) { g.Nodes[0].UnitID = "other" }},
		{"only one", func(g *Graph) { g.Nodes[1].UnitID = "指挥官" }},
		{"no dependencies", func(g *Graph) { g.Edges = []GraphEdge{{"test", "plan"}} }},
		{"itself", func(g *Graph) { g.Edges = []GraphEdge{{"test", "test"}} }},
		{"unknown source", func(g *Graph) { g.Edges[1].From = "missing" }},
		{"unknown destination", func(g *Graph) { g.Edges[1].To = "missing" }},
		{"duplicate dependency", func(g *Graph) { g.Edges = append(g.Edges, g.Edges[0]) }},
		{"cycle", func(g *Graph) { g.Edges = append(g.Edges, GraphEdge{"test", "ui_1"}) }},
	} {
		t.Run(tc.want, func(t *testing.T) {
			g := draft.clone()
			tc.edit(g)
			_, err := s.GraphSet(obj("squad", id, "graph", g))
			wantErr(t, err, tc.want)
		})
	}
	for _, bad := range []any{nil, 10, obj("nodes", arr(obj("dependsOn", arr("foo")))), obj("nodes", arr(obj("swarm", "yes")))} {
		if _, err := s.GraphSet(obj("squad", id, "graph", bad)); err == nil {
			t.Fatalf("accepted malformed input %v", bad)
		}
	}
	for _, raw := range []string{
		`{"nodes":[{"id":"test","unitId":"qa","title":"Test","x":1e500}]}`,
		`{"nodes":[{"id":"test","unitId":"qa","title":"Test","y":null}]}`,
		`{"nodes":[{"id":"test","unitId":"qa","title":"Test","state":"approved"}]}`,
		`{"nodes":[{"id":"test","unitId":"qa","title":"Test","dependsOn":["ui"]}]}`,
		`{"nodes":[{"id":"test","unitId":"qa","title":"Test"}],"edges":[{"form":"ui","to":"test"}]}`,
		`{"nodes":[{"id":"test","unitId":"qa","title":"Test"}],"dependencies":[]}`,
	} {
		g, err := jsonx.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.GraphSet(obj("squad", id, "graph", g)); err == nil {
			t.Fatalf("accepted malformed input %s", raw)
		}
	}
	if x := s.st.Squads[0]; x.Graph != nil || x.Formation != "relay" {
		t.Fatal(x)
	}
}

func TestGraphStableDenseLayers(t *testing.T) {
	r, id, _ := graphDraft(t)
	g := &Graph{}
	for i := range 64 {
		n := GraphNode{ID: fmt.Sprintf("step%d", i), UnitID: "qa", Title: strings.Repeat("测", 120)}
		for _, prev := range g.Nodes {
			g.Edges = append(g.Edges, GraphEdge{prev.ID, n.ID})
		}
		g.Nodes = append(g.Nodes, n)
	}
	v, err := r.svc.GraphValidate(obj("squad", id, "graph", g))
	levels := list(at(must(t, v, err), "levels"))
	if len(levels) != len(g.Nodes) {
		t.Fatalf("wanted one layer per node, got %v", levels)
	}
	for i, level := range levels {
		if jstr(level) != jstr([]string{g.Nodes[i].ID}) {
			t.Fatal(level)
		}
	}
	g.Nodes[0].X = math.NaN()
	_, err = r.svc.validateGraph(r.svc.st.Squads[0], g)
	wantErr(t, err, "position")
}

func TestGraphSaveGuards(t *testing.T) {
	r, id, draft := graphDraft(t)
	s := r.svc
	x := s.st.Squads[0]
	request := obj("squad", id, "graph", draft, "updatedAt", x.UpdatedAt)
	s.deploying[id] = true
	_, err := s.GraphSet(request)
	wantErr(t, err, "deploying")
	delete(s.deploying, id)
	// Force an atomic store write to fail before the rename.
	file := s.opts.File
	s.opts.File = filepath.Join(file, "invalid")
	if _, err := s.GraphSet(request); err == nil || x.Graph != nil || x.Formation != "relay" || x.UpdatedAt != request.Val("updatedAt") {
		t.Fatalf("save failure did not roll back: %v, %v", x, err)
	}
	s.opts.File = file
	if _, err := s.GraphSet(request); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	request.Set("graph", jsonx.NewObject()) // even a now-invalid edit is stale
	_, err = s.GraphSet(request)
	var le *Error
	if !errors.As(err, &le) || le.Status != 409 {
		t.Fatalf("expected conflict, got %v", err)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != string(original) {
		t.Fatal("stale edit overwrote the saved graph", err)
	}
}

func TestGraphCompetingEditors(t *testing.T) {
	r, id, draft := graphDraft(t)
	// Both editors opened the same version. Even when the clock hasn't
	// moved, exactly one new version should be accepted.
	opened := float64(r.svc.st.Squads[0].UpdatedAt)
	results := make(chan error, 2)
	for _, title := range []string{"Login", "Sign up"} {
		g := draft.clone()
		g.Nodes[0].Title = title
		input, err := jsonx.Parse(jsonx.Marshal(g))
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			_, err := r.svc.GraphSet(obj("squad", id, "updatedAt", opened, "graph", input))
			results <- err
		}()
	}
	accepted := 0
	for range 2 {
		err := <-results
		if err == nil {
			accepted++
		} else {
			wantErr(t, err, "reload")
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted %d edits of the same version", accepted)
	}
}

func TestGraphAmbiguousSquadNeedsID(t *testing.T) {
	r, id, g := graphDraft(t)
	if _, err := r.svc.CreateSquad(obj("projectId", "p1", "name", "SHOP")); err != nil {
		t.Fatal(err)
	}
	_, err := r.svc.GraphSet(obj("squad", "shop", "graph", g))
	wantErr(t, err, "squad ID")
	if _, err := r.svc.GraphSet(obj("squad", id, "graph", g)); err != nil {
		t.Fatal(err)
	}
}
