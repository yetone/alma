package legion

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestGraphWinStopsWorkersAndDeliversUserFollowups(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: loginGraph().Nodes[:2]}, false)
	s := r.svc
	r.busy.Store(true)
	stops := make(chan string, 4)
	s.host.StopTurn = func(_ context.Context, ref string) error { stops <- ref; return nil }
	r.deploy()
	web, api := r.node("front", "running"), r.node("back", "running")
	if _, err := s.Followup(obj("op", r.opID, "kind", "merge")); err == nil {
		t.Fatal("merged while still active")
	}
	r.setChild(web.N-1, "working", nil)
	r.setChild(api.N-1, "done", nil)
	r.tick()
	for _, id := range []string{"front", "back"} {
		r.submit(id, "done")
		r.approve(id)
	}
	if _, err := s.Debrief(t.Context(), obj("op", r.opID, "signoff", true)); err != nil {
		t.Fatal(err)
	}
	if s.AllowSwarm(web.Ref) || !s.AllowSwarm("alma:T1") {
		t.Fatal("a finished graph should release the commander, not permit more member swarms")
	}
	for _, kind := range []string{"merge", "retro"} {
		if _, err := s.Followup(obj("op", r.opID, "kind", kind)); err != nil {
			t.Fatal(err)
		}
	}
	s.Stop()
	if len(stops) != 1 || <-stops != web.Ref {
		t.Fatal("only the worker still editing may be interrupted")
	}
	s.mu.Lock()
	s.queueTell(r.opID, "alma:T1", "stale report")
	err := s.save()
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	r.svc = r.open("legion.json")
	r.busy.Store(false)
	r.svc.FlushTells(t.Context())
	msg := r.lastTold()
	if !strings.Contains(msg, "legion/bravo") || !strings.Contains(msg, "retrospective") ||
		!strings.Contains(msg, "--op "+r.opID+" --json") || strings.Contains(msg, "stale report") ||
		len(r.svc.PendingTells("alma:T1")) != 0 {
		t.Fatalf("unexpected post-win delivery %q", msg)
	}
	// A postmortem must never change the approved graph or count rework.
	before := jstr(at(r.view(), "op"))
	if _, err := r.svc.Lesson(obj("op", r.opID, "ref", web.Ref, "callsign", "web", "text", "forged")); err == nil {
		t.Fatal("a finished worker wrote a retrospective")
	}
	if _, err := r.svc.Lesson(obj("lead", "alma:T1", "callsign", "web", "text", "implicit")); err == nil {
		t.Fatal("an implicit operation wrote a retrospective")
	}
	for _, who := range []string{"web", "chief"} {
		if _, err := r.svc.Lesson(obj("op", r.opID, "ref", "alma:T1", "callsign", who, "text", "Check expiry")); err != nil {
			t.Fatal(err)
		}
	}
	if after := jstr(at(r.view(), "op")); before != after || r.count() != 2 {
		t.Fatal("retrospective modified the operation or relaunched workers")
	}
	r.svc.Stop()
	r.svc = r.open("legion.json")
	for _, who := range []string{"web", "chief"} {
		if got := at(r.unitBy(who), "lessons.0.text"); got != "Check expiry" {
			t.Fatalf("lesson missing on %s: %v", who, got)
		}
	}
}

func TestGraphReportCannotCrossOperations(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: loginGraph().Nodes[:1]}, false)
	r.deploy()
	old := r.node("front", "running")
	if _, err := r.svc.Debrief(t.Context(), obj("op", r.opID, "end", "cancel")); err != nil {
		t.Fatal(err)
	}
	r.now.Add(1000)
	r.deploy()
	current := r.node("front", "running")
	if _, err := r.svc.Report(obj("op", r.opID, "ref", old.Ref, "callsign", "web", "text", "stale", "cost", 999.0)); err == nil {
		t.Fatal("a previous operation's member reported into a new graph")
	}
	if _, err := r.svc.Report(obj("op", r.opID, "ref", current.Ref, "text", "working", "cost", 0.25)); err != nil {
		t.Fatal(err)
	}
	if r.status().Paused || at(r.view(), "op.cost") != 0.25 {
		t.Fatal("incorrect cost after stale report")
	}
}

func TestGraphBudgetEndIsFinal(t *testing.T) {
	for _, mode := range []string{"ask", "pause"} {
		t.Run(mode, func(t *testing.T) {
			r := graphFixture(t, Graph{Nodes: loginGraph().Nodes[:1]}, false)
			s := r.svc
			stops := make(chan string, 2)
			s.host.StopTurn = func(_ context.Context, ref string) error { stops <- ref; return nil }
			if _, err := s.UpdateSquad(obj("squad", r.squad, "orders", obj("budget", 1.0, "overBudget", mode))); err != nil {
				t.Fatal(err)
			}
			r.deploy()
			n := r.node("front", "running")
			r.setChild(n.N-1, "working", nil)
			if _, err := s.Report(obj("op", r.opID, "ref", n.Ref, "text", "running", "cost", 3.0)); err != nil {
				t.Fatal(err)
			}
			ask := find(at(r.view(), "op.asks"), "kind", "budget")
			if ask == nil || s.AllowSwarm(n.Ref) || s.AllowLeadSend("alma:T1", n.Ref) {
				t.Fatal("new work permitted over budget")
			}
			if _, err := s.Answer(t.Context(), obj("op", r.opID, "ask", at(ask, "id"), "answer", "end")); err != nil {
				t.Fatal(err)
			}
			s.Stop()
			if len(stops) != 1 || <-stops != n.Ref {
				t.Fatal("budget termination missed the worker")
			}
			r.svc = r.open("legion.json")
			r.svc.recoverGraphs()
			if r.status().State != "ended" || r.svc.AllowSwarm(n.Ref) || at(find(at(r.view(), "op.asks"), "kind", "budget"), "answer") != "end" {
				t.Fatal("budget cancellation was not durable")
			}
			if _, err := r.svc.GraphSubmit(obj("op", r.opID, "node", "front", "result", "late")); err == nil {
				t.Fatal("accepted delivery after budget termination")
			}
			if _, err := r.svc.Debrief(t.Context(), obj("op", r.opID, "signoff", true)); err == nil {
				t.Fatal("won a terminated operation")
			}
		})
	}
}

func TestGraphWithdrawRevokesOtherAssignments(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: []GraphNode{
		{ID: "a", UnitID: "api", Title: "Design"},
		{ID: "b", UnitID: "api", Title: "Build", Agent: "pi", Swarm: true},
		{ID: "c", UnitID: "web", Title: "Other work", Agent: "pi", Swarm: true},
		{ID: "d", UnitID: "qa", Title: "Requirements"},
	}, Edges: []GraphEdge{{"d", "b"}}}, false)
	s := r.svc
	stops := make(chan string, 8)
	s.host.StopTurn = func(_ context.Context, ref string) error { stops <- ref; return nil }
	if _, err := s.UpdateSquad(obj("squad", r.squad, "orders", obj("maxRework", 0.0))); err != nil {
		t.Fatal(err)
	}
	r.deploy()
	a, c := r.node("a", "running"), r.node("c", "running")
	d := r.node("d", "running")
	r.setChild(d.N-1, "done", nil)
	r.submit("d", "requirements")
	r.approve("d")
	r.setChild(a.N-1, "done", nil)
	r.submit("a", "first draft")
	r.approve("a")
	b := r.node("b", "running")
	r.setChild(b.N-1, "working", nil)
	r.redo("a", "improve draft")
	ask := find(at(r.view(), "op.asks"), "kind", "rework")
	// Trimming unrelated history cannot stand in for an explicit decision.
	s.mu.Lock()
	op, err := s.findOp(r.opID, "")
	if err == nil {
		for range 52 {
			s.closeAsk(s.addAsk(op, askIn{from: "chief", text: "Any news?"}), "yes")
		}
	}
	file := s.opts.File
	s.opts.File += "/broken"
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Answer(t.Context(), obj("op", r.opID, "ask", at(ask, "id"), "answer", "once_more")); err == nil {
		t.Fatal("write to a broken store succeeded")
	}
	s.mu.Lock()
	s.opts.File = file
	s.mu.Unlock()
	if _, err := s.Answer(t.Context(), obj("op", r.opID, "ask", at(ask, "id"), "answer", "withdraw")); err != nil {
		t.Fatal(err)
	}
	r.node("a", "failed")
	r.node("b", "failed")
	r.node("c", "running")
	if s.AllowSwarm(b.Ref) || s.AllowLeadSend("alma:T1", b.Ref) || !s.AllowSwarm(c.Ref) {
		t.Fatal("withdrawal revoked the wrong assignment")
	}
	if _, err := s.GraphRework(obj("op", r.opID, "node", "b", "why", "again")); err == nil {
		t.Fatal("restarted a withdrawn member")
	}
	s.Stop()
	if len(stops) != 1 || <-stops != b.Ref {
		t.Fatal("withdrawal did not stop the other active assignment")
	}
	r.svc = r.open("legion.json")
	r.svc.recoverGraphs()
	r.redo("d", "change requirements")
	r.node("b", "failed")
	if at(find(at(r.view(), "op.members"), "callsign", "api"), "state") != "withdrawn" || r.count() != 4 {
		t.Fatal("withdrawal did not survive restart and upstream rework")
	}
}

func TestGraphCancellationDuringSpawnSurvivesShutdown(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: loginGraph().Nodes[:1]}, false)
	s := r.svc
	spawn := s.host.LeadSpawn
	started, release := make(chan Spawned, 1), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	s.host.LeadSpawn = func(ctx context.Context, b *jsonx.Object) (Spawned, error) {
		child, err := spawn(ctx, b)
		started <- child
		<-release
		return child, err
	}
	stops := make(chan string, 4)
	s.host.StopTurn = func(_ context.Context, ref string) error { stops <- ref; return nil }
	r.deploy()
	var child Spawned
	select {
	case child = <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("launch did not reach host")
	}
	if _, err := s.Debrief(t.Context(), obj("op", r.opID, "end", "cancel")); err != nil {
		t.Fatal(err)
	}
	// Stop can no longer enqueue a second goroutine after shutdown begins.
	// The already tracked launch must finish the cleanup itself.
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	unblock()
	s.Stop()
	if len(stops) != 1 || <-stops != child.Ref {
		t.Fatal("late child was not interrupted exactly once")
	}
	r.svc = r.open("legion.json")
	if _, ok := r.svc.KnownGraphStops("alma:T1")[child.Ref]; !ok || r.svc.AllowSwarm(child.Ref) {
		t.Fatal("a cancelled child lost its identity on restart")
	}
}
func TestGraphBudgetCheckedOnConfirmAndRecovery(t *testing.T) {
	for _, test := range []string{"confirm", "recover"} {
		t.Run(test, func(t *testing.T) {
			r := graphFixture(t, Graph{Nodes: loginGraph().Nodes[:1]}, test == "confirm")
			if _, err := r.svc.UpdateSquad(obj("squad", r.squad, "orders", obj("budget", 1.0))); err != nil {
				t.Fatal(err)
			}
			r.deploy()
			if test == "recover" {
				r.node("front", "running")
				r.svc.Stop()
				r.svc = r.open("legion.json")
			}
			r.mu.Lock()
			r.costs["alma:T1"] = 3.0
			r.mu.Unlock()
			if test == "recover" {
				r.svc.recoverGraphs()
			} else if _, err := r.svc.Confirm(obj("op", r.opID)); err != nil {
				t.Fatal(err)
			}
			if !r.status().Paused || at(r.view(), "op.cost") != 3.0 {
				t.Fatal("spent money before refreshing the commander's cost")
			}
			if test == "confirm" && (r.count() != 0 || r.status().Graph.node("front").Attempt != 0) {
				t.Fatal("over-budget briefing spawned a member")
			}
		})
	}
}

func TestGraphTwoAssignmentsCannotShareOneLeadChild(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: loginGraph().Nodes[:2]}, false)
	r.svc.host.LeadSpawn = func(context.Context, *jsonx.Object) (Spawned, error) {
		return Spawned{Ref: "herdr:one", N: 1}, nil
	}
	r.deploy()
	deadline := time.Now().Add(2 * time.Second)
	for {
		status := r.status()
		a, b := status.Graph.node("front"), status.Graph.node("back")
		if a.State == "failed" {
			a, b = b, a
		}
		if a.State == "running" && b.State == "failed" {
			if a.Ref != "herdr:one" || b.Ref != "" || !strings.Contains(b.Why, "existing graph conversation") {
				t.Fatal(a, b)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected a single bound child: %+v, %+v", a, b)
		}
		time.Sleep(time.Millisecond)
	}
}
