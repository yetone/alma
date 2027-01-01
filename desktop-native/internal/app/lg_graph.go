package app

// The graph editor works on a draft. A legion_changed event can replace a
// squad while the dialog is open, but cannot replace what the user is typing.
// Saving checks the squad's revision and the server revalidates the graph.
import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

const (
	lgGraphLimit     = 64
	lgGraphUndoLimit = 80
	lgGraphBound     = 1e6
	lgGraphW         = 176
	lgGraphH         = 64
	lgGraphGapX      = 32
	lgGraphGapY      = 56
)

type lgGraphEditor struct {
	open         bool
	pres         presence
	squad        *api.LegionSquad
	revision     int64
	graph, saved api.LegionGraph
	selected     string
	err          string
	history      []lgGraphSnapshot
	typing       string // repeated keystrokes in one field undo together
	canvas       lgGraphCanvas
	confirm      bool // discard unsaved changes
	details      bool // narrow windows alternate between canvas and inspector

	// A rehearsal never calls deploy or starts a unit.
	waves      [][]int
	step       int
	followStep bool
}

type lgGraphSnapshot struct {
	graph    api.LegionGraph
	selected string
}

func lgGraphCopy(src *api.LegionGraph) api.LegionGraph {
	if src == nil {
		return api.LegionGraph{}
	}
	return api.LegionGraph{Nodes: slices.Clone(src.Nodes), Edges: slices.Clone(src.Edges)}
}

func lgGraphUnit(s *api.LegionSquad, id string) *api.LegionUnit {
	for _, sl := range s.Slots {
		if sl.UnitID == id {
			return sl.Unit
		}
	}
	return nil
}

func lgGraphCommander(s *api.LegionSquad) string {
	for _, sl := range s.Slots {
		if sl.Unit != nil && sl.Unit.Role == "cmd" {
			return sl.UnitID
		}
	}
	return ""
}

func (g *lgGraphEditor) node(id string) *api.LegionGraphNode {
	for i := range g.graph.Nodes {
		if g.graph.Nodes[i].ID == id {
			return &g.graph.Nodes[i]
		}
	}
	return nil
}

func (g *lgGraphEditor) selectNode(id string) {
	if n := g.node(id); n != nil {
		g.selected, g.typing = id, ""
		g.canvas.reveal(*n)
	}
}

func (g *lgGraphEditor) linked(from, to string) bool {
	return slices.Contains(g.graph.Edges, api.LegionGraphEdge{From: from, To: to})
}

func (g *lgGraphEditor) dirty() bool {
	return !slices.Equal(g.graph.Nodes, g.saved.Nodes) || !slices.Equal(g.graph.Edges, g.saved.Edges)
}

func (g *lgGraphEditor) remember(field string) {
	g.err, g.confirm = "", false
	if field != "" && field == g.typing {
		return
	}
	g.typing = field
	if len(g.history) >= lgGraphUndoLimit {
		g.history = slices.Delete(g.history, 0, 1)
	}
	g.history = append(g.history, lgGraphSnapshot{lgGraphCopy(&g.graph), g.selected})
}

func (g *lgGraphEditor) undo() {
	if len(g.history) == 0 {
		return
	}
	i := len(g.history) - 1
	restore := g.history[i]
	g.history = slices.Delete(g.history, i, i+1)
	g.graph, g.selected = restore.graph, restore.selected
	g.err, g.typing, g.confirm = "", "", false
	g.canvas.fit(g.graph)
}

func lgGraphLeadError() string {
	return i18n.T("legion.graph.commanderRoot", "The commander can take one starting node only, using their own agent.")
}

// A commander works in the operation's lead chat. Only the squad's first
// commander has that chat, and it cannot wait for a member it must direct.
func (g *lgGraphEditor) unitError(n api.LegionGraphNode) string {
	u := lgGraphUnit(g.squad, n.UnitID)
	if u == nil {
		return i18n.T("legion.graph.missingMember", "Choose a squad member for “{{title}}”.", "title", n.Title)
	}
	if u.Role != "cmd" {
		return ""
	}
	if n.UnitID != lgGraphCommander(g.squad) || (n.Agent != "" && n.Agent != u.Agent) {
		return lgGraphLeadError()
	}
	for _, x := range g.graph.Nodes {
		if n.ID != x.ID && n.UnitID == x.UnitID {
			return lgGraphLeadError()
		}
	}
	for _, e := range g.graph.Edges {
		if e.To == n.ID {
			return lgGraphLeadError()
		}
	}
	return ""
}

func (g *lgGraphEditor) edit(next api.LegionGraphNode, field string) {
	n := g.node(next.ID)
	if n == nil || next == *n {
		return
	}
	if next.UnitID != n.UnitID || next.Agent != n.Agent {
		if err := g.unitError(next); err != "" {
			g.err = err
			return
		}
	}
	if field != "" {
		field = n.ID + "/" + field
	}
	g.remember(field)
	*n = next
}

func (g *lgGraphEditor) remove(id string) {
	if g.node(id) == nil {
		return
	}
	g.remember("")
	g.graph.Edges = slices.DeleteFunc(g.graph.Edges, func(e api.LegionGraphEdge) bool {
		return e.From == id || e.To == id
	})
	g.graph.Nodes = slices.DeleteFunc(g.graph.Nodes, func(n api.LegionGraphNode) bool { return n.ID == id })
	g.canvas.reframe(g.graph)
	if g.selected == id {
		g.selected = ""
		if len(g.graph.Nodes) > 0 {
			g.selectNode(g.graph.Nodes[0].ID)
		}
	}
}

func (g *lgGraphEditor) connect(from, to string) {
	if from == to {
		g.err = i18n.T("legion.graph.self", "A node can't depend on itself.")
		return
	}
	dst := g.node(to)
	if dst == nil || g.node(from) == nil {
		g.err = lgGraphUnknownNode()
		return
	}
	if g.linked(from, to) {
		g.err = lgGraphDuplicate()
		return
	}
	if u := lgGraphUnit(g.squad, dst.UnitID); u != nil && u.Role == "cmd" {
		g.err = lgGraphLeadError()
		return
	}
	trial := g.graph
	trial.Edges = append(trial.Edges, api.LegionGraphEdge{From: from, To: to})
	if _, err := lgGraphLevels(trial, false); err != "" {
		g.err = err
		return
	}
	g.remember("")
	g.graph.Edges = trial.Edges
}

func (g *lgGraphEditor) disconnect(from, to string) {
	i := slices.Index(g.graph.Edges, api.LegionGraphEdge{From: from, To: to})
	if i >= 0 {
		g.remember("")
		g.graph.Edges = slices.Delete(g.graph.Edges, i, i+1)
	}
}

func lgGraphUnknownNode() string {
	return i18n.T("legion.graph.unknownNode", "A dependency points to a missing node.")
}

func lgGraphDuplicate() string {
	return i18n.T("legion.graph.duplicate", "This dependency already exists.")
}

// lgGraphLevels computes a stable topological layout. For a dry run, apply
// the server's additional constraint that one member can work on only one
// node at a time. The real scheduler releases each dependency individually.
func lgGraphLevels(graph api.LegionGraph, rehearsal bool) ([][]int, string) {
	index := make(map[string]int, len(graph.Nodes))
	for i, n := range graph.Nodes {
		if _, ok := index[n.ID]; ok || n.ID == "" {
			return nil, i18n.T("legion.graph.nodeID", "Each node needs a unique ID.")
		}
		index[n.ID] = i
	}
	indegree := make([]int, len(graph.Nodes))
	out := make([][]int, len(graph.Nodes))
	seen := make(map[api.LegionGraphEdge]bool, len(graph.Edges))
	for _, e := range graph.Edges {
		src, fromOK := index[e.From]
		dst, toOK := index[e.To]
		if !fromOK || !toOK {
			return nil, lgGraphUnknownNode()
		}
		if seen[e] {
			return nil, lgGraphDuplicate()
		}
		seen[e] = true
		indegree[dst]++
		out[src] = append(out[src], dst)
	}

	var levels [][]int
	for left := len(graph.Nodes); left > 0; {
		var ready []int
		assigned := map[string]bool{}
		for i, d := range indegree {
			if d != 0 {
				continue
			}
			if rehearsal {
				unit := graph.Nodes[i].UnitID
				if assigned[unit] {
					continue
				}
				assigned[unit] = true
			}
			ready = append(ready, i)
		}
		if len(ready) == 0 {
			return nil, i18n.T("legion.graph.cycle", "These dependencies form a cycle.")
		}
		for _, i := range ready {
			indegree[i] = -1
			for _, dst := range out[i] {
				indegree[dst]--
			}
		}
		levels = append(levels, ready)
		left -= len(ready)
	}
	return levels, ""
}

func lgGraphCountError() string {
	return i18n.T("legion.graph.limit", "A graph needs 1 to 64 nodes.")
}

func (g *lgGraphEditor) validate() string {
	if len(g.graph.Nodes) == 0 || len(g.graph.Nodes) > lgGraphLimit {
		return lgGraphCountError()
	}
	for i, n := range g.graph.Nodes {
		if err := g.unitError(n); err != "" {
			return err
		}
		if title := strings.TrimSpace(n.Title); title == "" || utf8.RuneCountInString(title) > 120 {
			return i18n.T("legion.graph.titleLimit", "Node {{n}} needs a role name of 1 to 120 characters.", "n", strconv.Itoa(i+1))
		}
		if utf8.RuneCountInString(n.Task) > 4000 || utf8.RuneCountInString(n.Deliverable) > 4000 {
			return i18n.T("legion.graph.textLimit", "The task and deliverable for node {{n}} can each have up to 4,000 characters.", "n", strconv.Itoa(i+1))
		}
	}
	_, err := lgGraphLevels(g.graph, false)
	return err
}

func lgGraphArrange(graph api.LegionGraph) string {
	levels, err := lgGraphLevels(graph, false)
	if err != "" {
		return err
	}
	width := 0
	for _, level := range levels {
		width = max(width, len(level))
	}
	for row, level := range levels {
		for col, i := range level {
			n := &graph.Nodes[i]
			n.X = (float32(col) + float32(width-len(level))/2) * (lgGraphW + lgGraphGapX)
			n.Y = float32(row) * (lgGraphH + lgGraphGapY)
		}
	}
	return ""
}

func (g *lgGraphEditor) arrange() {
	next := lgGraphCopy(&g.graph)
	if err := lgGraphArrange(next); err != "" {
		g.err = err
		return
	}
	if !slices.Equal(next.Nodes, g.graph.Nodes) {
		g.remember("")
		g.graph = next
	}
	g.canvas.fit(g.graph)
}

// Start from this squad's own members. The suggested split and join is
// only a draft; selecting Graph never changes an existing formation's plan.
func lgGraphSuggestion(s *api.LegionSquad) api.LegionGraph {
	graph := api.LegionGraph{Edges: []api.LegionGraphEdge{}}
	var phases [4][]string
	for _, sl := range s.Slots {
		u := sl.Unit
		if u == nil || len(graph.Nodes) == lgGraphLimit {
			continue
		}
		phase := 2
		switch u.Role {
		case "cmd":
			if len(phases[0]) != 0 {
				continue
			}
			phase = 0
		case "sco":
			phase = 1
		case "rev":
			phase = 3
		}
		title := strings.TrimSpace(sl.Area)
		if title == "" || utf8.RuneCountInString(title) > 120 {
			title = lgRole(u.Role)
		}
		id := "n" + strconv.Itoa(len(graph.Nodes)+1)
		graph.Nodes = append(graph.Nodes, api.LegionGraphNode{ID: id, UnitID: sl.UnitID, Title: title})
		phases[phase] = append(phases[phase], id)
	}
	var previous []string
	for _, next := range phases {
		if len(next) == 0 {
			continue
		}
		for _, from := range previous {
			for _, to := range next {
				graph.Edges = append(graph.Edges, api.LegionGraphEdge{From: from, To: to})
			}
		}
		previous = next
	}
	lgGraphArrange(graph)
	return graph
}

// A graph set from the command line need not carry layout coordinates.
func lgGraphDraft(s *api.LegionSquad, saved *api.LegionGraph) api.LegionGraph {
	if saved == nil {
		return lgGraphSuggestion(s)
	}
	graph := lgGraphCopy(saved)
	if len(graph.Nodes) > 1 && !slices.ContainsFunc(graph.Nodes, func(n api.LegionGraphNode) bool {
		return n.X != 0 || n.Y != 0
	}) {
		lgGraphArrange(graph)
	}
	return graph
}

func newLGGraphEditor(s *api.LegionSquad) *lgGraphEditor {
	graph := lgGraphDraft(s, s.Graph)
	g := &lgGraphEditor{
		squad: s, open: true, revision: s.UpdatedAt,
		graph: graph, saved: lgGraphCopy(&graph),
	}
	if len(graph.Nodes) > 0 {
		g.selected = graph.Nodes[0].ID
	}
	return g
}

func (g *lgGraphEditor) add() {
	if len(g.graph.Nodes) >= lgGraphLimit {
		g.err = lgGraphCountError()
		return
	}
	// Prefer an unused member, then the one with the fewest nodes.
	used := map[string]int{}
	for _, n := range g.graph.Nodes {
		used[n.UnitID]++
	}
	best := lgGraphLimit
	id, title := "", ""
	for _, sl := range g.squad.Slots {
		u := sl.Unit
		if u == nil || (u.Role == "cmd" && (used[sl.UnitID] != 0 || sl.UnitID != lgGraphCommander(g.squad))) {
			continue
		}
		if used[sl.UnitID] < best {
			best, id, title = used[sl.UnitID], sl.UnitID, lgRole(u.Role)
		}
	}
	if id == "" {
		g.err = i18n.T("legion.graph.needsMember", "Add another member to the squad first.")
		return
	}

	n := api.LegionGraphNode{Title: title, UnitID: id}
	for i := 1; ; i++ {
		n.ID = "n" + strconv.Itoa(i)
		if g.node(n.ID) == nil {
			break
		}
	}
	if sel := g.node(g.selected); sel != nil {
		n.X, n.Y = sel.X+lgGraphW+lgGraphGapX, sel.Y
	}
	for slices.ContainsFunc(g.graph.Nodes, func(x api.LegionGraphNode) bool {
		return abs32f(n.X-x.X) < lgGraphW+12 && abs32f(n.Y-x.Y) < lgGraphH+12
	}) {
		n.Y += lgGraphH + lgGraphGapY
	}
	if n.X > lgGraphBound || n.Y > lgGraphBound {
		n.X, n.Y = 0, 0
	}
	g.remember("")
	g.graph.Nodes = append(g.graph.Nodes, n)
	g.canvas.reframe(g.graph)
	g.selectNode(n.ID)
}
