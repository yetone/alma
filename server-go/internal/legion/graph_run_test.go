package legion

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

type graphRig struct {
	*rig
	squad, opID string
}

func graphFixture(t *testing.T, def Graph, confirm bool) *graphRig {
	t.Helper()
	r := newRig(t)
	v, err := r.svc.CreateSquad(obj("projectId", "p1", "name", "Login"))
	id := at(must(t, v, err), "id").(string)
	for _, c := range []string{"chief", "web", "api", "qa", "audit", "spare"} {
		role := "eng"
		switch c {
		case "chief":
			role = "cmd"
		case "audit":
			role = "rev"
		case "spare":
			role = "sco"
		}
		if _, err := r.svc.Recruit(obj("squad", id, "role", role, "callsign", c, "agent", "alma", "model", "model-"+c, "effort", "high")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.svc.UpdateSquad(obj("squad", id, "orders", obj("confirmBrief", confirm))); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.GraphSet(obj("squad", id, "graph", def)); err != nil {
		t.Fatal(err)
	}
	return &graphRig{rig: r, squad: id}
}

func loginGraph() Graph {
	return Graph{
		Nodes: []GraphNode{
			{ID: "front", UnitID: "web", Title: "Frontend", Task: "Implement the login form", Deliverable: "Frontend tests", Agent: "pi", Swarm: true},
			{ID: "back", UnitID: "api", Title: "Backend", Task: "Implement the API"},
			{ID: "join", UnitID: "qa", Title: "Integration", Task: "Exercise both paths"},
			{ID: "review", UnitID: "audit", Title: "Independent review"},
		},
		Edges: []GraphEdge{{"front", "join"}, {"back", "join"}, {"join", "review"}},
	}
}

func (r *graphRig) deploy() {
	r.t.Helper()
	v, err := r.svc.Deploy(context.Background(), obj("squad", r.squad, "task", "Rework login"))
	if err != nil {
		r.t.Fatal(err)
	}
	r.opID = v.(*jsonx.Object).Val("op").(*Op).ID
}

func (r *graphRig) status() graphStatus {
	r.t.Helper()
	v, err := r.svc.GraphStatus(obj("op", r.opID))
	if err != nil {
		r.t.Fatal(err)
	}
	return v.(graphStatus)
}

func (r *graphRig) node(id, want string) GraphStep {
	r.t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		got := r.status().Graph.node(id)
		if got == nil {
			r.t.Fatalf("missing node %s", id)
		}
		if got.State == want {
			return *got
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("want %s %s, got %+v", id, want, got)
		}
		time.Sleep(time.Millisecond)
	}
}

// OpOf contains live native pointers. Serialize under the service lock,
// just like the HTTP layer does while a background launch can finish.
func (r *graphRig) view() any {
	r.t.Helper()
	v, err := r.svc.OpOf(obj("op", r.opID))
	r.svc.mu.Lock()
	defer r.svc.mu.Unlock()
	return must(r.t, v, err)
}

func (r *graphRig) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.spawned)
}

func (r *graphRig) request(ref string) *jsonx.Object {
	r.t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, child := range r.children {
		if child.Ref == ref {
			return r.spawned[i]
		}
	}
	r.t.Fatalf("no child %s", ref)
	return nil
}

func (r *graphRig) submit(id string, result any) {
	r.t.Helper()
	n := r.node(id, "running")
	_, err := r.svc.GraphSubmit(obj("node", id, "ref", n.Ref, "result", result, "attempt", n.Attempt))
	if err != nil {
		r.t.Fatal(err)
	}
	r.node(id, "review")
}

func (r *graphRig) approve(id string) {
	r.t.Helper()
	_, err := r.svc.GraphApprove(obj("node", id, "lead", "alma:T1"))
	if err != nil {
		r.t.Fatal(err)
	}
	r.node(id, "approved")
}

func (r *graphRig) redo(id, why string) {
	r.t.Helper()
	_, err := r.svc.GraphRework(obj("node", id, "op", r.opID, "why", why))
	if err != nil {
		r.t.Fatal(err)
	}
}

func (r *graphRig) pause(hold bool) {
	r.t.Helper()
	if _, err := r.svc.Pause(obj("op", r.opID, "paused", hold)); err != nil {
		r.t.Fatal(err)
	}
}

// Both independent members must reach the host before either call can
// return. Briefing confirmation and competing actions must reserve once.
func TestGraphDispatchAndJoin(t *testing.T) {
	r := graphFixture(t, loginGraph(), true)
	spawn := r.svc.host.LeadSpawn
	entered, release := make(chan struct{}, 8), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	r.svc.host.LeadSpawn = func(ctx context.Context, b *jsonx.Object) (Spawned, error) {
		entered <- struct{}{}
		<-release
		return spawn(ctx, b)
	}
	r.deploy()
	if st := r.status(); st.Phase != "briefing" || !slices.Equal(st.Ready, []string{"front", "back"}) || r.count() != 0 {
		t.Fatal(st)
	}
	if got := r.sentAlma[0]; !strings.Contains(got, "graph status") || strings.Contains(got, "alma legion round") || strings.Contains(got, "undefined") {
		t.Fatal(got)
	}
	o := obj("op", r.opID, "callsign", "qa", "text", "start")
	if _, err := r.svc.Spawn(context.Background(), o); err == nil {
		t.Fatal("manual spawn bypassed the graph")
	}
	for _, f := range []func(*jsonx.Object) (any, error){r.svc.NextRound, r.svc.Plan, r.svc.Retry, r.svc.Swap, r.svc.Reinforce, r.svc.Lesson} {
		if _, err := f(o); err == nil {
			t.Fatal("manual intervention bypassed the graph")
		}
	}
	for range 3 {
		if _, err := r.svc.Confirm(o); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("eligible nodes did not start concurrently")
		}
	}
	r.node("front", "starting")
	r.node("back", "starting")
	r.node("join", "blocked")
	if _, err := r.svc.GraphSubmit(obj("op", r.opID, "node", "join", "result", "premature")); err == nil {
		t.Fatal("submitted a blocked node")
	}
	if _, err := r.svc.Debrief(context.Background(), obj("op", r.opID, "signoff", true)); err == nil {
		t.Fatal("premature debrief")
	}
	unblock()
	f, b := r.node("front", "running"), r.node("back", "running")
	if r.count() != 2 || f.Ref == b.Ref || f.Model != "" || f.Agent != "pi" || b.Model != "model-api" {
		t.Fatal(f, b, r.count())
	}
	front := r.request(f.Ref)
	if front.Has("model") || front.Has("effort") || front.Val("agent") != "pi" || front.Val("cwd") != r.proj || front.Val("newWorkspace") != true {
		t.Fatal(jstr(front))
	}
	for _, part := range []string{"Implement the login form", "Frontend tests", "Rework login", "Swarm", "graph submit front", "--attempt 1", "Standing orders"} {
		if !strings.Contains(str(front.Val("brief")), part) {
			t.Fatalf("missing %q in %s", part, front.Val("brief"))
		}
	}
	if back := r.request(b.Ref); back.Val("model") != "model-api" || back.Val("effort") != "high" || back.Val("projectId") != "p1" {
		t.Fatal(jstr(back))
	}
	if _, err := r.svc.GraphSubmit(obj("node", "front", "op", r.opID, "ref", b.Ref, "result", "other")); err == nil {
		t.Fatal("submitted another member's node")
	}
	if _, err := r.svc.GraphApprove(obj("node", "front", "op", r.opID)); err == nil {
		t.Fatal("approved before submission")
	}
	r.submit("front", obj("branch", "web-v1"))
	if _, err := r.svc.GraphApprove(obj("node", "front", "ref", f.Ref)); err == nil {
		t.Fatal("a member approved itself")
	}
	r.approve("front")
	r.submit("back", "api-v1")
	r.node("join", "blocked")
	if r.count() != 2 {
		t.Fatal("join launched before every approval")
	}
	// Two clients accepting the same delivery can only launch one join.
	answers := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := r.svc.GraphApprove(obj("node", "back", "op", r.opID))
			answers <- err
		}()
	}
	if first, second := <-answers, <-answers; (first == nil) == (second == nil) {
		t.Fatal(first, second)
	}
	j := r.node("join", "running")
	if r.count() != 3 {
		t.Fatal(r.count())
	}
	inputs := str(r.request(j.Ref).Val("brief"))
	if !strings.Contains(inputs, "web-v1") || !strings.Contains(inputs, "api-v1") {
		t.Fatal(inputs)
	}
	r.submit("join", "token expiry fails")
	r.redo("front", "handle expiry")
	replacement := r.node("front", "running")
	if replacement.Attempt != 2 || replacement.Ref == f.Ref || !strings.Contains(str(r.request(replacement.Ref).Val("brief")), "handle expiry") {
		t.Fatal(replacement)
	}
	if _, err := r.svc.GraphSubmit(obj("op", r.opID, "node", "front", "ref", f.Ref, "result", "obsolete")); err == nil {
		t.Fatal("stale ref accepted")
	}
	if _, err := r.svc.GraphSubmit(obj("op", r.opID, "node", "front", "attempt", 1, "result", "obsolete")); err == nil {
		t.Fatal("stale attempt accepted")
	}
	if len(r.node("join", "blocked").Result) > 0 || r.node("back", "approved").Ref != b.Ref {
		t.Fatal("incorrect invalidation")
	}
	r.submit("front", "web-v2")
	r.approve("front")
	j2 := r.node("join", "running")
	inputs = str(r.request(j2.Ref).Val("brief"))
	if strings.Contains(inputs, "web-v1") || !strings.Contains(inputs, "web-v2") || !strings.Contains(inputs, "api-v1") {
		t.Fatal(inputs)
	}
	r.submit("join", "green")
	r.approve("join")
	r.submit("review", "independently verified")
	r.approve("review")
	if !r.status().Complete || r.count() != 6 {
		t.Fatal(r.status(), r.count())
	}
	v, err := r.svc.Debrief(context.Background(), obj("op", r.opID, "signoff", true))
	outcome := must(t, v, err)
	if at(outcome, "op.state") != "won" || at(outcome, "op.summary") != "independently verified" {
		t.Fatal("missing graph win or final review summary", outcome)
	}
	if _, err := r.svc.GraphRework(obj("op", r.opID, "node", "front", "why", "too late")); err == nil {
		t.Fatal("reworked an ended op")
	}
	if at(r.unitBy("web"), "stats.reworks") != 1.0 || at(r.unitBy("spare"), "stats.ops") != 0.0 {
		t.Fatal("incorrect graph service record")
	}
}

func TestGraphMemberRecoveryAndSnapshot(t *testing.T) {
	def := loginGraph()
	def.Nodes = append(def.Nodes, GraphNode{ID: "plan", UnitID: "chief", Title: "Plan"})
	def.Edges = append(def.Edges, GraphEdge{"plan", "front"}, GraphEdge{"plan", "back"})
	r := graphFixture(t, def, false)
	r.deploy()
	if n := r.node("plan", "running"); n.Ref != "alma:T1" || r.count() != 0 {
		t.Fatal(n)
	}
	r.submit("plan", "design")
	r.approve("plan")
	f, b := r.node("front", "running"), r.node("back", "running")
	r.submit("back", "API")
	r.approve("back")
	// A future edit and a unit change do not retarget the deployed graph.
	if _, err := r.svc.GraphSet(obj("squad", r.squad, "graph", Graph{Nodes: []GraphNode{{ID: "tiny", UnitID: "web", Title: "Next task"}}})); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.UpdateUnit(obj("unit", "qa", "model", "future")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.UpdateSquad(obj("squad", r.squad, "formation", "relay")); err != nil {
		t.Fatal(err)
	}
	r.svc.Stop()
	r.svc = r.open("legion.json")
	r.svc.recoverGraphs()
	if r.count() != 2 || r.node("back", "approved").Ref != b.Ref || r.node("front", "running").Ref != f.Ref {
		t.Fatal(r.status())
	}
	r.submit("front", "UI")
	r.approve("front")
	j := r.node("join", "running")
	if j.Model != "model-qa" || r.count() != 3 {
		t.Fatal(j, r.count())
	}
	v, err := r.svc.OpOf(obj("ref", j.Ref))
	if err != nil || v.(*OpView).Squad.Formation != "graph" {
		t.Fatal(v, err)
	}
	// Simulate the crash window between a successful host handoff and
	// storing the result. The Lead record survives and is reattached.
	s := r.svc
	s.mu.Lock()
	op := s.st.Ops[0]
	n := op.Graph.node("join")
	n.State, n.Ref, n.N = "starting", "", 0
	m := memberOf(op, "qa")
	m.Ref, m.N = "", 0
	s.save()
	s.mu.Unlock()
	s.Stop()
	r.svc = r.open("legion.json")
	r.svc.host.FindSpawn = func(lead, prefix string) (string, int) {
		if lead != "alma:T1" || !strings.HasPrefix(str(r.request(j.Ref).Val("brief")), prefix) {
			t.Error(lead, prefix)
		}
		return j.Ref, j.N
	}
	r.svc.recoverGraphs()
	if r.node("join", "running").Ref != j.Ref || r.count() != 3 {
		t.Fatal("replayed a launch")
	}
}

func TestGraphUncertainLaunchRequiresRework(t *testing.T) {
	r := graphFixture(t, loginGraph(), true)
	r.deploy()
	s := r.svc
	s.mu.Lock()
	op := s.st.Ops[0]
	op.Phase = "battle"
	n := op.Graph.node("front")
	n.State, n.Attempt = "starting", 1
	s.save()
	s.mu.Unlock()
	s.Stop()
	r.svc = r.open("legion.json")
	r.svc.recoverGraphs()
	r.node("back", "running")
	if got := r.node("front", "failed"); got.Why == "" || r.count() != 1 {
		t.Fatal(got)
	}
	r.redo("front", "retry after checking Lead")
	if got := r.node("front", "running"); got.Attempt != 2 || r.count() != 2 {
		t.Fatal(got)
	}
}

func TestGraphNoGlobalLayerBarrier(t *testing.T) {
	g := loginGraph()
	g.Edges = []GraphEdge{{"front", "join"}, {"back", "review"}}
	r := graphFixture(t, g, false)
	r.deploy()
	r.node("front", "running")
	r.node("back", "running")
	r.submit("front", "ready")
	r.approve("front")
	r.node("join", "running")
	r.node("review", "blocked")
	r.node("back", "running")
	if r.count() != 3 {
		t.Fatal(r.count())
	}
}

func TestGraphRepeatedUnitAndResultValidation(t *testing.T) {
	g := Graph{Nodes: []GraphNode{{ID: "a", UnitID: "api", Title: "A"}, {ID: "b", UnitID: "api", Title: "B"}}}
	r := graphFixture(t, g, false)
	r.deploy()
	old := r.node("a", "running")
	r.node("b", "blocked")
	for _, result := range []any{nil, 0, true, "", " \t ", arr(), obj(), strings.Repeat("a", 33<<10)} {
		if _, err := r.svc.GraphSubmit(obj("op", r.opID, "node", "a", "result", result)); err == nil {
			t.Fatalf("accepted invalid result %v", result)
		}
	}
	r.submit("a", arr("a"))
	r.node("b", "blocked")
	r.setChild(old.N-1, "done", nil)
	r.approve("a")
	next := r.node("b", "running")
	if next.Ref == old.Ref || r.count() != 2 {
		t.Fatal(next)
	}
	r.setChild(old.N-1, "error", strp("old failure"))
	r.tick()
	r.node("b", "running")
}

func TestGraphPauseReworkLimitsAndFailures(t *testing.T) {
	r := graphFixture(t, loginGraph(), false)
	if _, err := r.svc.UpdateSquad(obj("squad", r.squad, "orders", obj("maxRework", 0.0, "timeLimit", 1.0))); err != nil {
		t.Fatal(err)
	}
	r.deploy()
	r.node("front", "running")
	back := r.node("back", "running")
	r.pause(true)
	r.submit("front", "alpha")
	if _, err := r.svc.GraphApprove(obj("node", "front", "op", r.opID)); err == nil {
		t.Fatal("advanced a paused operation")
	}
	r.pause(false)
	r.approve("front")
	r.setChild(back.N-1, "error", strp("compile failed"))
	r.tick()
	if n := r.node("back", "failed"); !strings.Contains(n.Why, "compile failed") || !r.status().Paused {
		t.Fatal(n, r.status())
	}
	r.pause(false)
	r.redo("back", "fix the compiler error")
	ask := find(at(r.view(), "op.asks"), "kind", "rework")
	if r.count() != 2 || ask == nil {
		t.Fatal("ignored rework limit", r.count(), ask)
	}
	if _, err := r.svc.Answer(context.Background(), obj("op", r.opID, "ask", at(ask, "id"), "answer", "once_more")); err != nil {
		t.Fatal(err)
	}
	if next := r.node("back", "running"); next.Ref == back.Ref || next.Attempt != 2 {
		t.Fatal(next)
	}
}

func TestGraphStopsRetiredAttemptsBeforeRelaunch(t *testing.T) {
	r := graphFixture(t, loginGraph(), false)
	stops := make(chan string, 1)
	finish := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(finish) }) }
	defer unblock()
	r.svc.host.StopTurn = func(_ context.Context, ref string) error {
		stops <- ref
		<-finish
		return nil
	}
	r.deploy()
	r.submit("front", "UI")
	r.submit("back", "API")
	r.approve("front")
	r.approve("back")
	old := r.node("join", "running")
	// The approved API turn really has ended, so only the downstream
	// integration test should be interrupted.
	r.setChild(r.node("back", "approved").N-1, "done", nil)
	r.redo("back", "redo API")
	select {
	case ref := <-stops:
		if ref != old.Ref {
			t.Fatal(ref)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dependent child was not stopped")
	}
	// Another poll or a second confirmation must not bypass retirement.
	r.tick()
	if _, err := r.svc.Confirm(obj("op", r.opID)); err != nil {
		t.Fatal(err)
	}
	if r.count() != 3 {
		t.Fatal("a replacement started before retirement")
	}
	if _, err := r.svc.GraphSubmit(obj("node", "join", "ref", old.Ref, "result", "stale")); err == nil {
		t.Fatal("obsolete job submitted")
	}
	unblock()
	r.node("back", "running")
	r.node("join", "blocked")
}

func TestGraphLaunchFailureAndRetry(t *testing.T) {
	g := Graph{Nodes: []GraphNode{{ID: "verify", UnitID: "qa", Title: "Inspect"}}}
	r := graphFixture(t, g, false)
	spawn := r.svc.host.LeadSpawn
	r.svc.host.LeadSpawn = func(context.Context, *jsonx.Object) (Spawned, error) { return Spawned{}, errors.New("quota exhausted") }
	r.deploy()
	if n := r.node("verify", "failed"); n.Why != "quota exhausted" {
		t.Fatal(n)
	}
	r.svc.mu.Lock()
	r.svc.host.LeadSpawn = spawn
	r.svc.mu.Unlock()
	r.redo("verify", "retry")
	n := r.node("verify", "running")
	r.setChild(n.N-1, "done", strp("partial output"))
	r.tick()
	r.node("verify", "running")
	if r.count() != 1 || n.Attempt != 2 || !strings.Contains(str(r.request(n.Ref).Val("brief")), "--attempt "+strconv.Itoa(n.Attempt)) {
		t.Fatal(n)
	}
}

func TestGraphDeploymentReservation(t *testing.T) {
	r := graphFixture(t, loginGraph(), true)
	s := r.svc
	began, released := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(released) }) }
	defer unblock()
	s.opts.Git = func(context.Context, string, ...string) (string, error) {
		select {
		case <-began:
		default:
			close(began)
			<-released
		}
		return "", nil
	}
	deploy := func() error {
		_, err := s.Deploy(context.Background(), obj("squad", r.squad, "task", "Login"))
		return err
	}
	done := make(chan error, 1)
	go func() { done <- deploy() }()
	select {
	case <-began:
	case <-time.After(2 * time.Second):
		t.Fatal("deployment did not begin its scan")
	}
	if err := deploy(); err == nil {
		t.Fatal("second deployment reached the host")
	}
	for _, fn := range []func(*jsonx.Object) (any, error){s.GraphSet, s.UpdateSquad, s.UpdateUnit, s.Dismiss, s.DeleteSquad, s.Recruit} {
		_, err := fn(obj("squad", r.squad, "formation", "relay", "graph", loginGraph(), "unit", "web", "model", "new", "callsign", "another", "role", "eng", "agent", "pi"))
		if err == nil {
			t.Fatal("mutated squad during deployment")
		}
	}
	if _, err := s.GraphSet(obj("squad", r.squad, "graph", loginGraph())); err == nil {
		t.Fatal("edited a deploying graph")
	}
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(r.threads) != 1 || len(r.leads) != 1 || len(s.st.Ops) != 1 || len(s.st.Units) != 6 {
		t.Fatal("duplicate or partial deployment", r.threads, r.leads)
	}
	if _, err := s.UpdateSquad(obj("squad", r.squad, "formation", "relay")); err != nil {
		t.Fatal("reservation was not cleared", err)
	}
}

func TestGraphNativeLaunchAndSwarmGuards(t *testing.T) {
	r := graphFixture(t, loginGraph(), false)
	s := r.svc
	spawn := s.host.LeadSpawn
	s.host.LeadSpawn = func(ctx context.Context, b *jsonx.Object) (Spawned, error) {
		if !s.AllowLeadSpawn(ctx, str(b.Val("lead"))) {
			return Spawned{}, errors.New("native launch refused its own reservation")
		}
		return spawn(ctx, b)
	}
	r.deploy()
	web, api := r.node("front", "running"), r.node("back", "running")
	if s.AllowLeadSpawn(context.Background(), "alma:T1") || !s.AllowLeadSpawn(context.Background(), "alma:unrelated") {
		t.Fatal("a graph bypass was allowed or an unrelated lead blocked")
	}
	if !s.AllowSwarm(web.Ref) || s.AllowSwarm(api.Ref) || s.AllowSwarm("alma:T1") || !s.AllowSwarm("herdr:other") {
		t.Fatal("wrong initial swarm permission")
	}
	r.pause(true)
	if s.AllowSwarm(web.Ref) {
		t.Fatal("paused graph started a swarm")
	}
	r.pause(false)
	r.submit("front", "v1")
	if s.AllowSwarm(web.Ref) {
		t.Fatal("submitted node started a swarm")
	}
	r.redo("front", "new design")
	if !s.AllowSwarm(r.node("front", "running").Ref) || s.AllowSwarm(web.Ref) {
		t.Fatal("obsolete attempt got swarm permission")
	}
}

func TestGraphBudgetIncludesPreviousAttempts(t *testing.T) {
	g := Graph{Nodes: []GraphNode{{ID: "a", UnitID: "web", Title: "Implement"}, {ID: "b", UnitID: "qa", Title: "Test"}}, Edges: []GraphEdge{{"a", "b"}}}
	r := graphFixture(t, g, false)
	s := r.svc
	if _, err := s.UpdateSquad(obj("squad", r.squad, "orders", obj("budget", 1.0))); err != nil {
		t.Fatal(err)
	}
	r.deploy()
	a := r.node("a", "running")
	r.submit("a", "v1")
	r.redo("a", "redo")
	a2 := r.node("a", "running")
	r.mu.Lock()
	r.costs[a.Ref], r.costs[a2.Ref] = 0.60, 0.70
	r.mu.Unlock()
	r.tick()
	r.submit("a", "v2")
	if _, err := s.Pause(obj("op", r.opID, "paused", false)); err == nil {
		t.Fatal("over-budget operation resumed without authorisation")
	}
	op := r.view()
	ask := find(at(op, "op.asks"), "kind", "budget")
	if at(op, "op.cost") != 1.3 || ask == nil || !r.status().Paused || r.count() != 2 {
		t.Fatal("incorrect budget aggregation", op)
	}
	if _, err := s.Answer(context.Background(), obj("op", r.opID, "ask", at(ask, "id"), "answer", "raise")); err != nil {
		t.Fatal(err)
	}
	r.approve("a")
	r.node("b", "running")
	if r.count() != 3 || r.status().Paused {
		t.Fatal("budget increase did not release the join")
	}
}

func TestGraphStopInterruptsLateLaunch(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: []GraphNode{{ID: "a", UnitID: "qa", Title: "Test"}}}, false)
	s := r.svc
	s.stopAgain = time.Millisecond
	spawn := s.host.LeadSpawn
	started, release, stopped := make(chan struct{}), make(chan struct{}), make(chan string, 8)
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	s.host.LeadSpawn = func(ctx context.Context, b *jsonx.Object) (Spawned, error) {
		close(started)
		<-release
		return spawn(ctx, b)
	}
	s.host.StopTurn = func(ctx context.Context, ref string) error {
		stopped <- ref
		return nil
	}
	r.deploy()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("node did not start")
	}
	if _, err := s.StopOp(context.Background(), obj("op", r.opID)); err != nil {
		t.Fatal(err)
	}
	unblock()
	n := r.node("a", "running")
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ref := <-stopped:
			if ref != n.Ref {
				continue
			}
		case <-deadline:
			t.Fatal("a late launch escaped Stop")
		}
		break
	}
	if _, err := s.GraphSubmit(obj("op", r.opID, "node", "a", "result", "stale")); err == nil {
		t.Fatal("a stopped member submitted work")
	}
	s.Stop()
	r.svc = r.open("legion.json")
	r.svc.recoverGraphs()
	if !r.status().Paused || r.count() != 1 {
		t.Fatal("restarted a stopped operation")
	}
	r.pause(false)
	if r.status().Paused || r.count() != 1 {
		t.Fatal("resuming duplicated a launch")
	}
}

func TestGraphRejectsSharedCommander(t *testing.T) {
	r := graphFixture(t, loginGraph(), true)
	s := r.svc
	v, err := s.CreateSquad(obj("projectId", "p1", "name", "Another"))
	other := at(must(t, v, err), "id").(string)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	const lead = "alma:existing"
	start := s.host.StartLead
	s.host.StartLead = func(ctx context.Context, ref, goal, title string, self bool) error {
		if goal == "first" {
			close(entered)
			<-release
		}
		return start(ctx, ref, goal, title, self)
	}
	deploy := func(id, task string) error {
		_, err := s.Deploy(context.Background(), obj("squad", id, "task", task, "lead", lead))
		return err
	}
	done := make(chan error, 1)
	go func() { done <- deploy(r.squad, "first") }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("did not start the commander")
	}
	if err := deploy(other, "concurrent"); err == nil || !strings.Contains(err.Error(), "--new") || s.AllowLeadSpawn(context.Background(), lead) || s.AllowSwarm(lead) {
		t.Fatal("shared a commander during deployment", err)
	}
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := deploy(other, "later"); err == nil || !strings.Contains(err.Error(), "--new") {
		t.Fatal("shared an active graph's commander", err)
	}
	if _, err := s.Debrief(context.Background(), obj("lead", lead, "end", "cancel")); err != nil {
		t.Fatal(err)
	}
	if err := deploy(other, "after end"); err != nil {
		t.Fatal(err)
	}
}

func TestGraphReworkClosesObsoleteQuestion(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: []GraphNode{{ID: "a", UnitID: "api", Title: "API"}}}, false)
	r.deploy()
	n := r.node("a", "running")
	r.setChild(n.N-1, "needs_you", strp("Which endpoint?"))
	r.tick()
	ask := find(at(r.view(), "op.asks"), "auto", true)
	if ask == nil {
		t.Fatal("missing automatic question")
	}
	r.redo("a", "use a different endpoint")
	fresh := r.node("a", "running")
	if _, err := r.svc.Answer(context.Background(), obj("op", r.opID, "ask", at(ask, "id"), "answer", "obsolete answer")); err != nil {
		t.Fatal(err)
	}
	if r.svc.AllowLeadSend("alma:T1", n.Ref) || !r.svc.AllowLeadSend("alma:T1", fresh.Ref) || r.svc.AllowLeadSpawn(context.Background(), fresh.Ref) {
		t.Fatal("incorrect guard on original and replacement threads")
	}
	if _, err := r.svc.Report(obj("op", r.opID, "ref", n.Ref, "callsign", "api", "text", "stale")); err == nil {
		t.Fatal("a retired member reported progress")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, sent := range r.sentTo {
		if sent[0] == fresh.Ref {
			t.Fatal("answer to retired question reached the replacement", sent)
		}
	}
}

func TestGraphRetiresSubmittedMemberStillAtWork(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: []GraphNode{{ID: "a", UnitID: "api", Title: "API"}}}, false)
	stopped := make(chan string, 1)
	r.svc.host.StopTurn = func(_ context.Context, ref string) error { stopped <- ref; return nil }
	r.deploy()
	a := r.node("a", "running")
	r.setChild(a.N-1, "working", nil)
	r.tick()
	r.submit("a", "manual result")
	r.approve("a")
	r.redo("a", "fix API")
	r.node("a", "running")
	select {
	case ref := <-stopped:
		if ref != a.Ref {
			t.Fatal(ref)
		}
	default:
		t.Fatal("old worker was still active when its replacement started")
	}
}

func TestGraphRefreshesBudgetBeforeLaunchingNextNode(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: []GraphNode{{ID: "a", UnitID: "api", Title: "API"}, {ID: "b", UnitID: "qa", Title: "Test"}}, Edges: []GraphEdge{{"a", "b"}}}, false)
	if _, err := r.svc.UpdateSquad(obj("squad", r.squad, "orders", obj("budget", 1.0))); err != nil {
		t.Fatal(err)
	}
	r.deploy()
	a := r.node("a", "running")
	r.tick()
	r.mu.Lock()
	r.costs[a.Ref] = 4
	r.mu.Unlock()
	r.submit("a", "v1")
	if _, err := r.svc.GraphApprove(obj("op", r.opID, "node", "a")); err == nil || !r.status().Paused || r.count() != 1 {
		t.Fatal("the regular cost poll was too late to prevent a new launch", err)
	}
	r.node("a", "review")
	r.node("b", "blocked")
	if _, err := r.svc.UpdateSquad(obj("squad", r.squad, "orders", obj("budget", 6.0), "slots", arr(obj("unitId", "missing")))); err == nil || !r.status().Paused {
		t.Fatal("invalid edit lifted the budget pause")
	}
	if _, err := r.svc.UpdateSquad(obj("squad", r.squad, "orders", obj("budget", 6.0))); err != nil {
		t.Fatal(err)
	}
	r.approve("a")
	r.node("b", "running")
}

func TestGraphDecisionAndOutcomeRollbackOnWriteFailure(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: []GraphNode{{ID: "a", UnitID: "api", Title: "API"}, {ID: "b", UnitID: "qa", Title: "Test"}}, Edges: []GraphEdge{{"a", "b"}}}, false)
	r.deploy()
	s := r.svc
	file := s.opts.File
	failWrite := func(on bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.opts.File = file
		if on {
			s.opts.File += "/broken"
		}
	}
	a := r.node("a", "running")
	failWrite(true)
	if _, err := s.GraphSubmit(obj("op", r.opID, "node", "a", "result", "unsaved")); err == nil {
		t.Fatal("reported an unsaved submission")
	}
	if got := r.node("a", "running"); len(got.Result) > 0 || got.Ref != a.Ref {
		t.Fatal(got)
	}
	failWrite(false)
	r.submit("a", "v1")
	failWrite(true)
	if _, err := s.GraphRework(obj("op", r.opID, "node", "a", "why", "obsolete")); err == nil {
		t.Fatal("reported an unsaved rework")
	}
	if got := r.node("a", "review"); got.Ref != a.Ref || len(list(at(r.unitBy("api"), "lessons"))) != 0 {
		t.Fatal("rework was not rolled back", got)
	}
	if _, err := s.GraphApprove(obj("op", r.opID, "node", "a")); err == nil {
		t.Fatal("reported an unsaved approval")
	}
	failWrite(false)
	r.pause(true)
	r.pause(false)
	r.node("a", "review")
	r.node("b", "blocked")
	if r.count() != 1 {
		t.Fatal("unsaved approval survived a later save")
	}
	r.approve("a")
	r.submit("b", "v2")
	r.approve("b")
	failWrite(true)
	debrief := func() error {
		_, err := s.Debrief(context.Background(), obj("op", r.opID, "signoff", true))
		return err
	}
	if err := debrief(); err == nil || r.status().State != "active" || at(r.unitBy("api"), "stats.ops") != 0.0 {
		t.Fatal("credited an unsaved win", err)
	}
	failWrite(false)
	if err := debrief(); err != nil || r.status().State != "won" || at(r.unitBy("api"), "stats.ops") != 1.0 {
		t.Fatal("could not retry a rolled back win", err)
	}
}

func TestGraphDeliveriesOnBoard(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: []GraphNode{{ID: "a", UnitID: "web", Title: "Web"}, {ID: "b", UnitID: "api", Title: "API"}}}, false)
	r.deploy()
	r.submit("a", obj("summary", "登录页已更新\n测试通过", "evidence", "superseded", "internal", "private payload"))
	r.submit("b", obj("evidence", arr("go test ./...", "login.md", strings.Repeat("好", 3000))))
	r.approve("a")
	r.approve("b")
	v, err := r.svc.Debrief(context.Background(), obj("op", r.opID, "signoff", true))
	summary := at(must(t, v, err), "op.summary").(string)
	if !strings.HasPrefix(summary, "Web — 登录页已更新 测试通过\nAPI — go test ./... · login.md") || cut(summary, 2000) != summary {
		t.Fatal("unexpected terminal summary", summary)
	}
	r.svc.Stop()
	r.svc = r.open("legion.json")
	if got := at(r.view(), "op.summary"); got != summary {
		t.Fatal("summary did not survive reload", got)
	}
}

func TestGraphUsesCodingBaseOnlyWhenNeeded(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: []GraphNode{{ID: "a", UnitID: "web", Title: "Design"}, {ID: "b", UnitID: "web", Agent: "pi", Title: "Implement"}}, Edges: []GraphEdge{{"a", "b"}}}, false)
	r.svc.host.Computers = func(context.Context) ([]HostComputer, error) {
		return []HostComputer{{ID: "remote1", Label: "Remote QA", State: "online"}}, nil
	}
	if _, err := r.svc.UpdateSquad(obj("squad", r.squad, "orders", obj("base", "remote1"))); err != nil {
		t.Fatal(err)
	}
	r.deploy()
	a := r.node("a", "running")
	if a.Base != "" || r.request(a.Ref).Has("computer") {
		t.Fatal("Alma member assigned remote", a)
	}
	r.submit("a", "proposal")
	r.setChild(a.N-1, "done", nil)
	r.approve("a")
	b := r.node("b", "running")
	if b.Base != "Remote QA" || r.request(b.Ref).Val("computer") != "Remote QA" {
		t.Fatal("coding override ignored the saved base", b)
	}
}

func TestGraphMissingChildOnlyOnSuccessfulSnapshot(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: []GraphNode{{ID: "a", UnitID: "api", Title: "API"}}}, false)
	existing := r.svc.host.LeadStatus
	available := false
	r.svc.host.LeadStatus = func(ctx context.Context, lead string) ([]LeadChild, bool) {
		if !available {
			return nil, false
		}
		return existing(ctx, lead)
	}
	r.svc.host.StopTurn = func(context.Context, string) error { return errors.New("pane gone") }
	r.deploy()
	r.node("a", "running")
	r.mu.Lock()
	// No matching worker remains. Keep an unrelated slot so the fake
	// host gives the replacement a fresh ref instead of reusing p1.
	r.children = []*LeadChild{{Ref: "herdr:unrelated", N: 1}}
	r.mu.Unlock()
	r.tick()
	r.node("a", "running")
	available = true
	r.tick()
	r.node("a", "failed")
	r.redo("a", "restart missing worker")
	if n := r.node("a", "running"); n.Attempt != 2 {
		t.Fatal(n)
	}
}

func TestGraphPersistedOperationOnCommanderFailure(t *testing.T) {
	for _, scenario := range []string{"send", "reserve"} {
		t.Run(scenario, func(t *testing.T) {
			def := loginGraph()
			def.Nodes = append(def.Nodes, GraphNode{ID: "plan", UnitID: "chief", Title: "Plan"})
			r := graphFixture(t, def, false)
			s := r.svc
			file := s.opts.File
			s.host.SendAlma = func(context.Context, string, string, string, string) (int, any) {
				if scenario == "send" {
					return 503, obj("error", "offline")
				}
				s.mu.Lock()
				s.opts.File = file + "/broken"
				s.mu.Unlock()
				return 200, nil
			}
			v, err := s.Deploy(context.Background(), obj("squad", r.squad, "task", "Login"))
			op, ok := v.(*Op)
			if !ok || err == nil || op.ID == "" || !op.Paused || r.count() != 0 {
				t.Fatal("a failed deployment lost its operation link or launched a node", v, err)
			}
			if n := op.Graph.node("plan"); n.State != "ready" || n.Attempt != 0 || n.Ref != "" {
				t.Fatal("unsaved commander dispatch survived the failed reservation", n)
			}
			if !slices.ContainsFunc(op.Feed, func(item FeedItem) bool {
				return item.Kind == "state" && item.Data.Val("state") == "error" && item.Text != ""
			}) {
				t.Fatal("a paused deployment must explain why it did not start", op.Feed)
			}
			if !StoredGraphOwns(file, op.Lead) || StoredGraphOwns(file, "alma:other") {
				t.Fatal("commander was not durably reserved")
			}
			s.Stop()
			r.svc = r.open("legion.json")
			r.opID = op.ID
			r.svc.recoverGraphs()
			if !r.status().Paused || r.count() != 0 {
				t.Fatal("resumed unexpectedly")
			}
		})
	}
}

func TestGraphEndStopsPendingAndSubmittedTurns(t *testing.T) {
	for _, scenario := range []string{"review", "approved", "expired-rework"} {
		t.Run(scenario, func(t *testing.T) {
			r := graphFixture(t, Graph{Nodes: []GraphNode{{ID: "a", UnitID: "api", Title: "API"}}}, false)
			s := r.svc
			if _, err := s.UpdateSquad(obj("squad", r.squad, "orders", obj("timeLimit", 1.0))); err != nil {
				t.Fatal(err)
			}
			stops := make(chan string, 3)
			s.host.StopTurn = func(_ context.Context, ref string) error { stops <- ref; return nil }
			r.deploy()
			n := r.node("a", "running")
			r.setChild(n.N-1, "working", nil)
			r.submit("a", "draft")
			if scenario == "approved" {
				r.approve("a")
			}
			if scenario == "expired-rework" {
				r.now.Add(61_000)
				r.redo("a", "revise")
				if !r.status().Paused {
					t.Fatal("missed time limit")
				}
			}
			v, err := s.Debrief(context.Background(), obj("op", r.opID, "end", "called off"))
			if err != nil || v.(*jsonx.Object).Val("op").(*Op).Summary != "called off" {
				t.Fatal(v, err)
			}
			s.Stop()
			if len(stops) != 1 || <-stops != n.Ref || r.count() != 1 {
				t.Fatal("cancellation missed or duplicated an active turn")
			}
		})
	}
}

func TestGraphMemberCannotCommandAnotherSquad(t *testing.T) {
	r := graphFixture(t, loginGraph(), false)
	r.deploy()
	n := r.node("front", "running")
	v, err := r.svc.CreateSquad(obj("projectId", "p1", "name", "Another"))
	id := at(must(t, v, err), "id").(string)
	if _, err := r.svc.Deploy(context.Background(), obj("squad", id, "lead", n.Ref, "task", "nested")); err == nil || !strings.Contains(err.Error(), "--new") {
		t.Fatal("an active member became a commander", err)
	}
	if !StoredGraphOwns(r.svc.opts.File, n.Ref) {
		t.Fatal("stored graph lost member identity")
	}
}

func TestGraphKnownStopsAndStaleTells(t *testing.T) {
	r := graphFixture(t, loginGraph(), false)
	r.busy.Store(true)
	r.deploy()
	const lead = "alma:T1"
	s := r.svc
	web, api := r.node("front", "running"), r.node("back", "running")
	if len(s.KnownGraphStops(lead)) != 0 {
		t.Fatal("a running piece needs its reports")
	}
	r.submit("front", "v1")
	if known := s.KnownGraphStops(lead); len(known) != 1 || known[web.Ref] != 0 {
		t.Fatal(known)
	}
	r.redo("front", "fix form")
	next := r.node("front", "running")
	known := s.KnownGraphStops(lead)
	if _, ok := known[web.Ref]; !ok || len(known) != 1 {
		t.Fatal("lost the retired child", known)
	}
	if len(s.KnownGraphStops("alma:unrelated")) != 0 {
		t.Fatal("affected an unrelated commander")
	}
	if _, err := s.Debrief(context.Background(), obj("op", r.opID, "end", "cancel")); err != nil {
		t.Fatal(err)
	}
	known = s.KnownGraphStops(lead)
	if len(known) != 3 || known[web.Ref] == 0 || known[api.Ref] == 0 || known[next.Ref] == 0 {
		t.Fatal("missing graph termination time", known)
	}
	s.Stop()
	// A pending copy restored from a stale write must be filtered by op
	// ID, leaving newer conversations at this same lead alone.
	s.mu.Lock()
	s.queueTell(r.opID, lead, "stale delivery")
	s.queueTell("", lead, "unrelated message")
	s.save()
	s.mu.Unlock()
	r.svc = r.open("legion.json")
	r.busy.Store(false)
	r.svc.FlushTells(context.Background())
	if got := r.lastTold(); got != "unrelated message" {
		t.Fatal("delivered stale instructions", got)
	}
}
