package legion

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// GraphRun belongs to the operation, not the squad. It retains the exact
// graph, assignments and settings deployed even when the next version is
// already being edited in the barracks.
type GraphRun struct {
	CommanderID string      `json:"commanderId,omitempty"`
	Commander   string      `json:"commander,omitempty"`
	PendingLead bool        `json:"pendingLead,omitempty"`
	WindowStart int64       `json:"windowStart,omitempty"`
	Nodes       []GraphStep `json:"nodes"`
	Edges       []GraphEdge `json:"edges"`
	// Until all retired threads have been stopped it is unsafe to launch their
	// replacements, including after a restart in the middle of a rework.
	Retiring []string `json:"retiring,omitempty"`
	retiring bool
}

type GraphStep struct {
	GraphNode
	Callsign  string          `json:"callsign"`
	Model     string          `json:"model,omitempty"`
	Effort    string          `json:"effort,omitempty"`
	Base      string          `json:"base,omitempty"`
	Commander bool            `json:"commander,omitempty"`
	Level     int             `json:"level"`
	State     string          `json:"state"`
	Attempt   int             `json:"attempt"`
	Ref       string          `json:"ref,omitempty"`
	N         int             `json:"n,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Why       string          `json:"why,omitempty"`
	UpdatedAt int64           `json:"updatedAt"`
	// Previous refs identify a stale submission even when the caller left out
	// the attempt number. Only the most recent prior output is needed to redo it.
	Previous   []string        `json:"previous,omitempty"`
	LastResult json.RawMessage `json:"lastResult,omitempty"`

	// An approved deliverable can precede the member's final reply.
	// Only the next assignment to this same unit waits for it.
	Finishing bool `json:"finishing,omitempty"`

	// A starting node without a live reservation came from disk. It must be
	// reconciled with Lead before it can ever be started again.
	launching bool
}

// graphRun is called before making a commander. It resolves every member
// under the store lock and rejects a graph with a missing or changed unit.
func (s *Service) graphRun(x *Squad) (*GraphRun, []*Round, error) {
	def := x.Graph.clone()
	levels, err := s.validateGraph(x, def)
	if err != nil {
		return nil, nil, err
	}
	g := &GraphRun{Nodes: make([]GraphStep, len(def.Nodes)), Edges: def.Edges}
	for _, m := range s.members(x) {
		if m.unit.Role == "cmd" {
			g.CommanderID, g.Commander = m.unit.ID, m.unit.Callsign
			break
		}
	}
	for i, n := range def.Nodes {
		u := s.unit(n.UnitID)
		step := GraphStep{GraphNode: n, Callsign: u.Callsign, Commander: u.Role == "cmd", State: "blocked", UpdatedAt: s.now()}
		if n.Agent == "" || n.Agent == u.Agent {
			step.Agent, step.Model, step.Effort = u.Agent, u.Model, u.Effort
		}
		g.Nodes[i] = step
	}
	// The native briefing, estimate and watch pages see a plan. Its levels
	// are for display only: running a node never waits for unrelated peers.
	rounds := make([]*Round, len(levels))
	for i, ids := range levels {
		r := &Round{}
		var titles []string
		for _, id := range ids {
			n := g.node(id)
			n.Level = i + 1
			titles = append(titles, n.Title)
			r.Tasks = append(r.Tasks, PlanTask{Callsign: n.Callsign, What: n.Title, Brief: n.Task})
		}
		r.Title = cut(strings.Join(titles, " · "), 120)
		rounds[i] = r
	}
	g.refresh()
	return g, rounds, nil
}

func (g *GraphRun) node(id string) *GraphStep {
	for i := range g.Nodes {
		if g.Nodes[i].ID == id {
			return &g.Nodes[i]
		}
	}
	return nil
}

func (g *GraphRun) complete() bool {
	return len(g.Nodes) > 0 && !slices.ContainsFunc(g.Nodes, func(n GraphStep) bool { return n.State != "approved" })
}

// refresh makes eligibility a function of accepted inputs. A unit works
// on one piece at a time, even when it occupies several positions in a DAG.
func (g *GraphRun) refresh() {
	approved, busy := map[string]bool{}, map[string]bool{}
	for _, n := range g.Nodes {
		switch n.State {
		case "approved":
			approved[n.ID] = true
			if n.Finishing {
				busy[n.UnitID] = true
			}
		case "starting", "running", "review":
			busy[n.UnitID] = true
		}
	}
	blocked := map[string]bool{}
	for _, edge := range g.Edges {
		if !approved[edge.From] {
			blocked[edge.To] = true
		}
	}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.State != "blocked" && n.State != "ready" {
			continue
		}
		if busy[n.UnitID] || blocked[n.ID] {
			n.State = "blocked"
		} else {
			n.State = "ready"
			busy[n.UnitID] = true
		}
	}
}

// affected is the transitive closure starting at id. A rework must not
// invalidate siblings whose inputs have not changed.
func (g *GraphRun) affected(id string) map[string]bool {
	out := map[string][]string{}
	for _, edge := range g.Edges {
		out[edge.From] = append(out[edge.From], edge.To)
	}
	seen := map[string]bool{id: true}
	queue := []string{id}
	for len(queue) > 0 {
		for _, child := range out[queue[0]] {
			if !seen[child] {
				seen[child] = true
				queue = append(queue, child)
			}
		}
		queue = queue[1:]
	}
	return seen
}

// refs includes a member's earlier pieces and all retired attempts. Copy
// before polling costs, which releases the lock between calls.
func (g *GraphRun) refs(unitID string) []string {
	var refs []string
	for _, n := range g.Nodes {
		if n.UnitID == unitID && !n.Commander {
			refs = append(refs, n.Previous...)
			if n.Ref != "" {
				refs = append(refs, n.Ref)
			}
		}
	}
	return refs
}

func (g *GraphRun) owns(ref string) bool {
	return ref != "" && slices.ContainsFunc(g.Nodes, func(n GraphStep) bool {
		return !n.Commander && (n.Ref == ref || slices.Contains(n.Previous, ref))
	})
}

func (g *GraphRun) running(ref string) *GraphStep {
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if ref != "" && n.Ref == ref && n.State == "running" {
			return n
		}
	}
	return nil
}

// graphOp accepts the same explicit operation or conversation context as
// legion op. A member's own thread is also a valid CLI context.
func (s *Service) graphOp(b *jsonx.Object) (*Op, string, error) {
	caller := str(b.Val("ref"))
	if caller == "" {
		caller = str(b.Val("lead"))
	}
	var op *Op
	if id := str(b.Val("op")); id != "" {
		var err error
		if op, err = s.findOp(id, ""); err != nil {
			return nil, "", err
		}
	} else if caller != "" {
		for _, o := range s.st.Ops {
			if o.Lead != caller && (o.Graph == nil || !o.Graph.owns(caller)) {
				continue
			}
			if op == nil || o.State == "active" && op.State != "active" ||
				(o.State == "active") == (op.State == "active") && o.StartedAt >= op.StartedAt {
				op = o
			}
		}
	}
	if op == nil {
		return nil, "", lerr(404, "which operation? (pass --op)")
	}
	if op.Graph == nil {
		return nil, "", lerr(409, "operation "+op.ID+" does not use a graph")
	}
	return op, caller, nil
}

type graphStatus struct {
	Op       string    `json:"op"`
	State    string    `json:"state"`
	Phase    string    `json:"phase"`
	Paused   bool      `json:"paused"`
	Complete bool      `json:"complete"`
	Ready    []string  `json:"ready"`
	Graph    *GraphRun `json:"graph"`
}

func statusOfGraph(op *Op) graphStatus {
	g := *op.Graph
	g.Nodes = slices.Clone(g.Nodes)
	ready := []string{}
	for _, n := range g.Nodes {
		if n.State == "ready" && op.State == "active" {
			ready = append(ready, n.ID)
		}
	}
	return graphStatus{Op: op.ID, State: op.State, Phase: op.Phase, Paused: op.Paused, Complete: g.complete(), Ready: ready, Graph: &g}
}

func (s *Service) GraphStatus(b *jsonx.Object) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, _, err := s.graphOp(b)
	if err != nil {
		return nil, err
	}
	return statusOfGraph(op), nil
}

func (s *Service) GraphSubmit(b *jsonx.Object) (any, error) {
	return s.graphAction(b, "submit")
}

func (s *Service) GraphApprove(b *jsonx.Object) (any, error) {
	return s.graphAction(b, "approve")
}

func (s *Service) GraphRework(b *jsonx.Object) (any, error) {
	return s.graphAction(b, "rework")
}

func (s *Service) graphAction(b *jsonx.Object, action string) (any, error) {
	// A typo in a selector or in "attempt" must never drop a stale-write check.
	for _, k := range b.Keys() {
		switch k {
		case "op", "node", "ref", "lead":
			if _, ok := b.Val(k).(string); !ok {
				return nil, lerr(400, "expected a string for "+k)
			}
		case "attempt", "view", "why", "result":
		default:
			return nil, lerr(400, "unexpected graph action field "+cut(k, 80))
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	op, caller, err := s.graphOp(b)
	if err != nil {
		return nil, err
	}
	g := op.Graph
	switch {
	case op.State != "active":
		return nil, lerr(409, "this operation has ended")
	case op.stopped() || op.Paused && action != "submit":
		return nil, lerr(409, "resume the operation first")
	case op.Phase != "battle":
		return nil, lerr(409, "the briefing is not confirmed yet")
	case s.debriefing[op.ID]:
		return nil, lerr(409, "the objectives are being checked")
	}
	n := g.node(str(b.Val("node")))
	if n == nil {
		return nil, lerr(404, "no such graph node")
	}
	if caller != op.Lead && (action != "submit" || caller != n.Ref) && s.graphMemberRef(caller) {
		return nil, lerr(403, "members can only submit their own current piece")
	}
	if a, ok := b.Get("attempt"); ok && a != float64(n.Attempt) && a != n.Attempt {
		return nil, lerr(409, "node "+n.ID+" changed, reload its current attempt")
	}
	// The regular cost poll may be several nodes behind a quick chain.
	// Check spend before approving or paying for another attempt. Polling
	// yields the lock, so revalidate the exact attempt afterwards.
	if action != "submit" && s.host.CostOf != nil {
		state, attempt := n.State, n.Attempt
		if err := s.refreshGraphBudget(op); err != nil {
			return nil, err
		}
		if op.State != "active" || op.Paused || s.debriefing[op.ID] || n.State != state || n.Attempt != attempt {
			return nil, lerr(409, "the graph changed or was paused, reload its status")
		}
	}
	rollback := s.graphRollback(op)
	now := s.now()
	switch action {
	case "submit":
		if n.State != "running" {
			return nil, lerr(409, "node "+n.ID+" is not running")
		}
		result, err := graphResult(b.Val("result"))
		if err != nil {
			return nil, err
		}
		n.Result, n.State = result, "review"
		if m := memberAt(op, n.Ref); m != nil {
			prev := m.State
			if stepMember(m, "done", now) {
				s.onMemberState(op, m, prev, nil)
			}
		}
		s.feed(op, "report", n.Callsign, n.Title, dataOf("node", n.ID, "attempt", n.Attempt), "")
		if !n.Commander {
			s.tell(op, "Node "+n.ID+" submitted its result. Inspect it with `alma legion graph status --op "+op.ID+" --json`, then approve or rework it.")
		}
	case "approve":
		if n.State != "review" || len(n.Result) == 0 {
			return nil, lerr(409, "node "+n.ID+" has no result awaiting approval")
		}
		n.State = "approved"
		n.Finishing = s.waitForGraphTurn(op, n)
		if n.Level > 0 && n.Level <= len(op.Rounds) && !slices.ContainsFunc(g.Nodes, func(x GraphStep) bool { return x.Level == n.Level && x.State != "approved" }) {
			op.Rounds[n.Level-1].EndedAt = &now
		}
		s.feed(op, "report", n.Callsign, n.Title, dataOf("node", n.ID, "approved", true), "")
		if g.complete() && caller != op.Lead {
			s.tell(op, "Every graph node is approved. Check the delivered work and run `alma legion debrief` against the objectives.")
		}
	case "rework":
		why := str(b.Val("why"))
		if why == "" {
			return nil, lerr(400, "a reason for rework is required (--why)")
		}
		if err := s.reworkGraph(op, n, cut(why, 4000)); err != nil {
			return nil, err
		}
	}
	n.UpdatedAt = now
	if err := s.advanceGraph(op); err != nil {
		rollback()
		return nil, err
	}
	if n.Finishing {
		s.checkGraphTurns(op)
	}
	if b.Val("view") == true {
		return s.opView(op), nil
	}
	return statusOfGraph(op), nil
}

func graphResult(v any) (json.RawMessage, error) {
	raw := jsonx.Marshal(v)
	if len(raw) > 32<<10 {
		return nil, lerr(413, "result exceeds 32 KiB; submit a summary and the artifact paths")
	}
	switch string(raw) {
	case "null", "{}", "[]":
		return nil, lerr(400, "submit a non-empty result")
	}
	if raw[0] != '{' && raw[0] != '[' && (raw[0] != '"' || str(v) == "") {
		return nil, lerr(400, "result must be a non-empty string, object or array")
	}
	return raw, nil
}

// reworkGraph retires the exact attempts whose inputs changed. Revoking
// their refs first prevents an old child racing a fresh submission.
func (s *Service) reworkGraph(op *Op, root *GraphStep, why string) error {
	g := op.Graph
	if root.State != "approved" && root.State != "review" && root.State != "failed" && root.State != "running" {
		return lerr(409, "node "+root.ID+" cannot be reworked in its current state")
	}
	if m := memberOf(op, root.Callsign); m != nil && m.State == "withdrawn" {
		return lerr(409, "this member has been withdrawn")
	}
	if openAsk(op, func(a *Ask) bool { return a.Kind == "rework" && a.From == root.Callsign }) != nil {
		return lerr(409, "wait for the user to decide about this member")
	}
	if len(g.Retiring) > 0 {
		return lerr(409, "wait for the previous attempts to stop")
	}
	affected := g.affected(root.ID)
	for _, n := range g.Nodes {
		if affected[n.ID] && n.State == "starting" {
			return lerr(409, "node "+n.ID+" is starting, retry the rework in a moment")
		}
	}
	now := s.now()
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if !affected[n.ID] || n.State == "blocked" || n.State == "ready" {
			continue
		}
		if n.Level > 0 && n.Level <= len(op.Rounds) {
			op.Rounds[n.Level-1].EndedAt = nil
		}
		n.Finishing = false
		if m := memberOf(op, n.Callsign); m != nil && m.State == "withdrawn" {
			// A changed input invalidates the output. It doesn't undo
			// the user's decision to withdraw this downstream member.
			n.decline(now)
			continue
		}
		if n.Ref != "" && !n.Commander {
			n.Previous = append(n.Previous, n.Ref)
			// A CLI submission, including one made on behalf of the
			// member, does not prove its host turn has finished.
			g.Retiring = append(g.Retiring, n.Ref)
			if m := memberAt(op, n.Ref); m != nil {
				prev := m.State
				if stepMember(m, "pending", now) && prev == "needs_you" {
					s.onMemberState(op, m, prev, nil)
				}
				m.Ref, m.N = "", 0
			}
		}
		n.State, n.UpdatedAt, n.Ref, n.N = "blocked", now, "", 0
		n.LastResult = nil
		if n == root {
			n.LastResult = n.Result
		}
		n.Result, n.Why = nil, ""
	}
	op.SignedOff = false
	root.Why = why
	m := memberOf(op, root.Callsign)
	if root.Commander {
		m = &Member{UnitID: root.UnitID, Callsign: root.Callsign, Role: "cmd"}
	}
	if m != nil {
		s.rework(op, m, why)
	}
	return nil
}

func graphOnlyError() error {
	return lerr(409, "this operation follows a graph; use `alma legion graph status` and the node actions")
}

// labelForAttempt is stable on disk on both sides of the Legion → Lead
// handoff. Display titles may be edited and never establish ownership.
func labelForAttempt(op *Op, n *GraphStep) string {
	return "Legion " + op.ID + " · node " + n.ID + " · attempt " + strconv.Itoa(n.Attempt) + "\n"
}

// deliverySummary gives the native operation and its Board card the
// approved final work. Keep intermediate inputs and internal JSON fields
// in the graph. Divide the available space among all terminal deliveries.
func (g *GraphRun) deliverySummary() string {
	upstream := map[string]bool{}
	for _, e := range g.Edges {
		upstream[e.From] = true
	}
	var terminal []GraphStep
	for _, n := range g.Nodes {
		if !upstream[n.ID] && n.State == "approved" {
			terminal = append(terminal, n)
		}
	}
	var lines []string
	for _, n := range terminal {
		value, _ := jsonx.Parse(n.Result)
		text := deliveryText(value)
		if o, ok := jsonx.AsObject(value); ok {
			for _, key := range []string{"summary", "evidence", "artifacts", "artifact", "result", "path", "tests"} {
				if text = deliveryText(o.Val(key)); text != "" {
					break
				}
			}
		}
		limit := 2000 / len(terminal)
		if text == "" {
			text = n.Title
		} else if len(terminal) > 1 {
			text = cut(n.Title, limit/3) + " — " + text
		}
		lines = append(lines, cut(text, limit))
	}
	return cut(strings.Join(lines, "\n"), 2000)
}

func deliveryText(value any) string {
	text := str(value)
	if list, ok := value.([]any); ok {
		var items []string
		for _, v := range list {
			if line := str(v); line != "" {
				items = append(items, line)
			}
		}
		text = strings.Join(items, " · ")
	}
	return strings.Join(strings.Fields(text), " ")
}
