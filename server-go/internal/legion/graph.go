package legion

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

// Graph is the squad's editable formation. Operations keep a separate
// snapshot so a subsequent edit only applies to the next deployment.
type Graph struct {
	Nodes []GraphNode `json:"nodes"`
	Edges []GraphEdge `json:"edges"`
}

type GraphNode struct {
	ID          string  `json:"id"`
	UnitID      string  `json:"unitId"`
	Title       string  `json:"title"`
	Task        string  `json:"task,omitempty"`
	Deliverable string  `json:"deliverable,omitempty"`
	Agent       string  `json:"agent,omitempty"` // empty inherits the unit's agent
	Swarm       bool    `json:"swarm,omitempty"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
}

type GraphEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func (g *Graph) clone() *Graph {
	if g == nil {
		return nil
	}
	return &Graph{Nodes: slices.Clone(g.Nodes), Edges: slices.Clone(g.Edges)}
}

const (
	graphMaxNodes = 64
	graphMaxEdges = graphMaxNodes * (graphMaxNodes - 1) / 2
)

// The HTTP body limit is much larger than a formation. Check array lengths
// before the decoder reserves space for typed nodes. Check coordinates here
// too, since JSON.stringify turns an overflowing number into null.
func decodeGraph(raw any) (*Graph, error) {
	if o, ok := jsonx.AsObject(raw); ok {
		for _, key := range o.Keys() {
			if key != "nodes" && key != "edges" {
				return nil, lerr(400, "unexpected graph field "+cut(key, 80))
			}
		}
		nodes, _ := o.Val("nodes").([]any)
		edges, _ := o.Val("edges").([]any)
		if len(nodes) > graphMaxNodes || len(edges) > graphMaxEdges {
			return nil, lerr(400, "a graph allows up to 64 nodes and 2016 edges")
		}
		for _, v := range nodes {
			n, _ := jsonx.AsObject(v)
			for _, axis := range []string{"x", "y"} {
				value, set := n.Get(axis)
				if f, num := value.(float64); set && (value == nil || num && !finite(f)) {
					return nil, lerr(400, "invalid graph node position")
				}
			}
		}
	}
	// Misspelled dependency fields must not silently drop constraints.
	dec := json.NewDecoder(bytes.NewReader(jsonx.Marshal(raw)))
	dec.DisallowUnknownFields()
	var g *Graph
	if err := dec.Decode(&g); err != nil {
		return nil, lerr(400, "invalid graph ("+err.Error()+")")
	}
	return g, nil
}

// IDs appear in CLI commands. Letters in any script are welcome (postmortem
// 575); a leading dash would be taken for a flag.
var graphID = lazyre.New(`^[\p{L}\p{N}_][\p{L}\p{N}\p{M}_-]{0,63}$`)

// validateGraph resolves callsigns to durable unit IDs on a private copy and
// computes the dependency layers for a dry run. Call with s.mu held.
func (s *Service) validateGraph(x *Squad, g *Graph) ([][]string, error) {
	if g == nil || len(g.Nodes) == 0 || len(g.Nodes) > graphMaxNodes {
		return nil, lerr(400, "a graph needs 1 to 64 nodes")
	}
	if len(g.Edges) > graphMaxEdges {
		return nil, lerr(400, "too many edges for a graph with 64 nodes")
	}
	units := make(map[string]*Unit)
	var commander *Unit
	for _, m := range s.members(x) {
		u := m.unit
		units[u.ID] = u
		units[u.Callsign] = u
		if commander == nil && u.Role == "cmd" {
			commander = u
		}
	}
	in := make(map[string]int, len(g.Nodes))
	cmd := ""
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if !graphID.MatchString(n.ID) {
			return nil, lerr(400, "a node ID needs 1 to 64 letters, numbers, dashes or underscores and cannot start with a dash")
		}
		if _, exists := in[n.ID]; exists {
			return nil, lerr(400, "duplicate graph node "+n.ID)
		}
		in[n.ID] = 0
		n.Title = jsonx.TrimJS(n.Title)
		if n.Title == "" || utf8.RuneCountInString(n.Title) > 120 {
			return nil, lerr(400, "node "+n.ID+" needs a title of 1 to 120 characters")
		}
		if utf8.RuneCountInString(n.Task) > 4000 || utf8.RuneCountInString(n.Deliverable) > 4000 {
			return nil, lerr(400, "node "+n.ID+" allows up to 4000 characters each for the task and deliverable")
		}
		if !(math.Abs(n.X) <= 1e6 && math.Abs(n.Y) <= 1e6) {
			return nil, lerr(400, "node "+n.ID+" has an invalid position")
		}
		u := units[strings.ToLower(jsonx.TrimJS(n.UnitID))]
		if u == nil {
			return nil, lerr(400, "node "+n.ID+" needs a member of this squad (unitId or callsign)")
		}
		n.UnitID = u.ID
		if n.Agent != "" && !isAgent(n.Agent) {
			return nil, lerr(400, "unknown agent for node "+n.ID+". Choose one of "+strings.Join(agents, ", "))
		}
		if u.Role == "cmd" {
			if cmd != "" || u != commander {
				return nil, lerr(400, "only the squad's first commander can have a node, and only one")
			}
			if n.Agent != "" && n.Agent != u.Agent {
				return nil, lerr(400, "the commander's node must use the commander's agent")
			}
			cmd = n.ID
		}
	}

	out := make(map[string][]string)
	seen := make(map[GraphEdge]bool, len(g.Edges))
	for _, edge := range g.Edges {
		if _, ok := in[edge.From]; !ok {
			return nil, lerr(400, "unknown source node "+edge.From)
		}
		if _, ok := in[edge.To]; !ok {
			return nil, lerr(400, "unknown destination node "+edge.To)
		}
		switch {
		case edge.From == edge.To:
			return nil, lerr(400, "node "+edge.To+" cannot depend on itself")
		case seen[edge]:
			return nil, lerr(400, "duplicate dependency from "+edge.From+" to "+edge.To)
		case edge.To == cmd:
			return nil, lerr(400, "the commander's node must have no dependencies")
		}
		seen[edge] = true
		in[edge.To]++
		out[edge.From] = append(out[edge.From], edge.To)
	}
	if g.Edges == nil {
		g.Edges = []GraphEdge{}
	}
	// Kahn's algorithm, taking all free nodes at once in the author's order.
	// A level is a preview only; a live node waits for just its own inputs.
	var levels [][]string
	for len(in) > 0 {
		var level []string
		for _, n := range g.Nodes {
			if count, pending := in[n.ID]; pending && count == 0 {
				level = append(level, n.ID)
			}
		}
		if len(level) == 0 {
			return nil, lerr(400, "graph dependencies form a cycle")
		}
		levels = append(levels, level)
		for _, id := range level {
			delete(in, id)
			for _, next := range out[id] {
				in[next]--
			}
		}
	}
	return levels, nil
}

type graphView struct {
	Squad     string     `json:"squad"`
	Formation string     `json:"formation"`
	UpdatedAt int64      `json:"updatedAt"`
	Graph     *Graph     `json:"graph"`
	Levels    [][]string `json:"levels"`
	Valid     bool       `json:"valid"`
	Problem   string     `json:"problem,omitempty"`
}

// GraphShow also returns an old graph that lost a member, so it can be fixed.
func (s *Service) GraphShow(q *jsonx.Object) (any, error) {
	return s.graphDefinition(q, "show")
}

// GraphValidate checks an editor draft or the stored graph without saving it.
func (s *Service) GraphValidate(b *jsonx.Object) (any, error) {
	return s.graphDefinition(b, "validate")
}

// GraphSet saves and selects a formation in the same write.
func (s *Service) GraphSet(b *jsonx.Object) (any, error) {
	return s.graphDefinition(b, "set")
}

func (s *Service) graphDefinition(b *jsonx.Object, action string) (any, error) {
	// A misspelled selector must not edit the only squad, nor a misspelled
	// draft silently validate the previously saved graph.
	if action != "show" {
		for _, k := range b.Keys() {
			switch k {
			case "squad", "cwd":
				if str(b.Val(k)) == "" {
					return nil, lerr(400, "expected a non-empty "+k)
				}
			case "graph", "updatedAt":
			default:
				return nil, lerr(400, "unexpected graph request field "+cut(k, 80))
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	x, err := s.findSquad(b.Val("squad"), str(b.Val("cwd")))
	if err != nil {
		return nil, err
	}
	if name := str(b.Val("squad")); name != "" && name != x.ID && slices.ContainsFunc(s.st.Squads, func(other *Squad) bool {
		return other != x && strings.EqualFold(other.Name, name)
	}) {
		return nil, lerr(409, "several squads have this name, pass --squad with the squad ID")
	}
	if action == "set" {
		if s.deploying[x.ID] {
			return nil, lerr(409, "this squad is deploying, try again in a moment")
		}
		if expected, ok := b.Get("updatedAt"); ok && expected != float64(x.UpdatedAt) && expected != x.UpdatedAt {
			return nil, lerr(409, "the squad changed since you opened it, reload it before saving")
		}
	}
	var g *Graph
	if action == "show" || action == "validate" && !b.Has("graph") {
		g = x.Graph.clone()
	} else {
		g, err = decodeGraph(b.Val("graph"))
		if err != nil {
			return nil, err
		}
	}
	levels, err := s.validateGraph(x, g)
	view := graphView{Squad: x.ID, Formation: x.Formation, UpdatedAt: x.UpdatedAt, Graph: g, Levels: levels, Valid: err == nil}
	if err != nil {
		if action != "show" {
			return nil, err
		}
		view.Levels = [][]string{}
		if g != nil {
			view.Problem = err.Error()
		}
		return view, nil
	}
	if action != "set" {
		return view, nil
	}
	if s.broken {
		return nil, lerr(500, "could not read the Legion store, the graph was not saved")
	}
	was := *x
	x.Formation, x.Graph = "graph", g.clone()
	s.touched(x)
	if err := s.write(); err != nil {
		*x = was
		return nil, err
	}
	if s.host.Changed != nil {
		s.host.Changed()
	}
	view.Formation, view.UpdatedAt = x.Formation, x.UpdatedAt
	return view, nil
}
