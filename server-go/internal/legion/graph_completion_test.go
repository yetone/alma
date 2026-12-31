package legion

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sameMemberGraph() Graph {
	return Graph{
		Nodes: []GraphNode{
			{ID: "a", UnitID: "api", Title: "API design"},
			{ID: "b", UnitID: "api", Title: "API implementation"},
			{ID: "c", UnitID: "web", Title: "Form"},
		},
		Edges: []GraphEdge{{"a", "b"}, {"a", "c"}},
	}
}

func TestGraphRepeatedMemberWaitsForApprovedTurnToFinish(t *testing.T) {
	for _, submitter := range []string{"member", "panel"} {
		t.Run(submitter, func(t *testing.T) {
			r := graphFixture(t, sameMemberGraph(), false)
			s := r.svc
			stops := make(chan string, 3)
			s.host.StopTurn = func(_ context.Context, ref string) error { stops <- ref; return nil }
			r.deploy()
			a := r.node("a", "running")
			r.setChild(a.N-1, "working", nil)
			r.tick()
			if submitter == "member" {
				r.submit("a", "v1")
			} else if _, err := s.GraphSubmit(obj("op", r.opID, "node", "a", "result", "v1")); err != nil {
				t.Fatal(err)
			}
			r.approve("a")
			r.node("c", "running")
			r.tick()
			if b := r.status().Graph.node("b"); b.State != "blocked" || b.Attempt != 0 || r.count() != 2 {
				t.Fatalf("old turn %s is working but got next assignment %+v (launches=%d)", a.Ref, b, r.count())
			}
			r.setChild(a.N-1, "done", strp("Final summary"))
			r.tick()
			b := r.node("b", "running")
			r.tick()
			s.Stop()
			if b.Ref == a.Ref || r.count() != 3 || len(stops) != 0 {
				t.Fatalf("worker was interrupted, rebound or assigned twice: %+v", b)
			}
		})
	}
}
func repeatedAssignments() Graph {
	return Graph{Nodes: sameMemberGraph().Nodes[:2]}
}

func TestGraphFinishingMemberSurvivesPauseAndRestart(t *testing.T) {
	r := graphFixture(t, repeatedAssignments(), false)
	r.deploy()
	a := r.node("a", "running")
	r.setChild(a.N-1, "working", nil)
	r.submit("a", "approved result")
	r.approve("a")
	r.pause(true)
	r.svc.Stop()
	r.svc = r.open("legion.json")
	if st := r.status(); !st.Paused || !st.Graph.node("a").Finishing || len(st.Ready) != 0 {
		t.Fatal("lost the busy slot on disk", st)
	}
	r.svc.recoverGraphs()
	r.pause(false)
	for _, state := range []string{"starting", "needs_you", "working"} {
		r.setChild(a.N-1, state, nil)
		r.tick()
		if st := r.status(); len(st.Ready) != 0 || st.Graph.node("b").State != "blocked" || r.count() != 1 {
			t.Fatal("member was still busy", state, st)
		}
	}
	r.pause(true)
	r.setChild(a.N-1, "idle", nil)
	r.tick()
	if r.count() != 1 || r.status().Graph.node("a").Finishing {
		t.Fatal("completion did not respect the pause")
	}
	r.pause(false)
	r.node("b", "running")
	if r.count() != 2 {
		t.Fatal("resuming launched multiple replacements")
	}
}

func TestGraphFinishingMemberHostAvailability(t *testing.T) {
	for _, scenario := range []string{"absent", "missing", "offline", "error"} {
		t.Run(scenario, func(t *testing.T) {
			r := graphFixture(t, repeatedAssignments(), false)
			s := r.svc
			var available atomic.Bool
			switch scenario {
			case "absent":
				s.host.LeadStatus = nil
			case "missing":
				// Unknown is not gone. A later successful empty snapshot
				// means the old conversation was removed from Lead.
				s.host.LeadStatus = func(context.Context, string) ([]LeadChild, bool) {
					return nil, available.Load()
				}
			case "offline":
				s.host.LeadState = func(context.Context, string) (string, bool) {
					return "idle", available.Load()
				}
			}
			r.deploy()
			a := r.node("a", "running")
			r.setChild(a.N-1, "idle", nil)
			if scenario == "error" {
				r.setChild(a.N-1, "error", nil)
			}
			r.submit("a", "approved result")
			r.approve("a")
			if scenario == "offline" || scenario == "missing" {
				r.tick()
				if got := r.status().Graph.node("b"); got.State != "blocked" || r.count() != 1 {
					t.Fatal("unavailable status released an assignment", got)
				}
				available.Store(true)
				r.tick()
			}
			r.node("b", "running")
			if r.count() != 2 || r.status().Graph.node("a").State != "approved" {
				t.Fatal("lost an approval when the old turn finished")
			}
		})
	}
}

func TestGraphFinishingReleaseRetriesFailedSave(t *testing.T) {
	r := graphFixture(t, repeatedAssignments(), false)
	r.deploy()
	a := r.node("a", "running")
	r.setChild(a.N-1, "working", nil)
	r.submit("a", "done")
	r.approve("a")
	s := r.svc
	s.mu.Lock()
	file := s.opts.File
	s.opts.File += "/broken"
	s.mu.Unlock()
	r.setChild(a.N-1, "done", nil)
	r.tick()
	if st := r.status(); !st.Graph.node("a").Finishing || st.Graph.node("b").Attempt != 0 || r.count() != 1 {
		t.Fatal("unpersisted release escaped", st)
	}
	s.mu.Lock()
	s.opts.File = file
	s.mu.Unlock()
	r.tick()
	r.node("b", "running")
	if r.count() != 2 {
		t.Fatal("release was not retried exactly once")
	}
}

func TestGraphSlowTurnCheckDoesNotBlockOtherUnits(t *testing.T) {
	r := graphFixture(t, sameMemberGraph(), false)
	s := r.svc
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	status := s.host.LeadStatus
	var calls atomic.Int32
	s.host.LeadStatus = func(ctx context.Context, lead string) ([]LeadChild, bool) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
			return nil, true // stale snapshot taken before attempt two
		}
		return status(ctx, lead)
	}
	r.deploy()
	first := r.node("a", "running")
	r.submit("a", "v1")
	r.approve("a")
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("did not query the host after approval")
	}
	c := r.node("c", "running")
	r.setChild(first.N-1, "done", nil)
	r.setChild(c.N-1, "done", nil)
	r.redo("a", "revise design")
	second := r.node("a", "running")
	r.setChild(second.N-1, "working", nil)
	r.submit("a", "v2")
	r.approve("a")
	r.node("c", "running")
	unblock()
	// Exercise the stale result under the same lock as the slow callback.
	s.mu.Lock()
	op, err := s.findOp(r.opID, "")
	if err == nil {
		s.finishGraphTurns(op, []string{first.Ref})
	}
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if st := r.status(); !st.Graph.node("a").Finishing || st.Graph.node("b").State != "blocked" {
		t.Fatal("a stale status released a different turn", st)
	}
	r.setChild(second.N-1, "done", nil)
	r.tick()
	r.node("b", "running")
	if r.count() != 5 {
		t.Fatal("duplicate dispatch", r.count())
	}
}

func TestGraphFormationCannotSetFinishingMarker(t *testing.T) {
	r := graphFixture(t, repeatedAssignments(), false)
	node := obj("id", "a", "title", "A", "unitId", "api", "finishing", false)
	_, err := r.svc.GraphSet(obj("squad", r.squad, "graph", obj("nodes", arr(node))))
	wantErr(t, err, "finishing")
}
func TestGraphFinishingReleaseRechecksBudget(t *testing.T) {
	r := graphFixture(t, repeatedAssignments(), false)
	s := r.svc
	if _, err := s.UpdateSquad(obj("squad", r.squad, "orders", obj("budget", 1.0))); err != nil {
		t.Fatal(err)
	}
	status := s.host.LeadStatus
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	s.host.LeadStatus = func(ctx context.Context, lead string) ([]LeadChild, bool) {
		close(entered)
		<-release
		return status(ctx, lead)
	}
	r.deploy()
	a := r.node("a", "running")
	r.submit("a", "v1")
	r.approve("a")
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("did not check the prior turn")
	}
	r.mu.Lock()
	r.costs[a.Ref] = 3
	r.mu.Unlock()
	r.setChild(a.N-1, "done", nil)
	unblock()
	deadline := time.Now().Add(2 * time.Second)
	for !r.status().Paused {
		if r.count() > 1 || time.Now().After(deadline) {
			t.Fatal("an over-budget worker was released")
		}
		time.Sleep(time.Millisecond)
	}
	if r.status().Graph.node("b").Attempt != 0 || r.count() != 1 {
		t.Fatal("the next assignment was reserved despite the budget hold")
	}
}

func TestGraphRemoteIdleUsesLeadSnapshot(t *testing.T) {
	r := newRig(t)
	r.svc.host.LeadState = func(context.Context, string) (string, bool) {
		t.Fatal("remote state cannot be queried on this computer")
		return "", false
	}
	const ref = "herdr:0123456789abcdef/w1:p1"
	got := r.svc.finishedGraphRefs(t.Context(), []string{ref}, []LeadChild{{Ref: ref, State: "idle"}})
	if len(got) != 1 || got[0] != ref {
		t.Fatal("remote idle worker was not released")
	}
	r.svc.host.LeadStatus = func(context.Context, string) ([]LeadChild, bool) {
		return []LeadChild{{Ref: ref, State: "idle"}, {Ref: "alma:T2", State: "idle"}, {Ref: "alma:T3", State: "working"}}, true
	}
	active, unknown := r.svc.activeGraphRefs("alma:T1", []string{ref, "alma:T2", "alma:T3"})
	if len(unknown) != 0 || len(active) != 1 || active[0] != "alma:T3" {
		t.Fatal("only the working Alma child should be interrupted", active, unknown)
	}
}

func TestGraphReworkRechecksIdleHerdr(t *testing.T) {
	r := graphFixture(t, repeatedAssignments(), false)
	s := r.svc
	stops := make(chan string, 2)
	s.host.StopTurn = func(_ context.Context, ref string) error { stops <- ref; return nil }
	s.host.LeadState = func(context.Context, string) (string, bool) { return "working", true }
	r.deploy()
	a := r.node("a", "running")
	r.setChild(a.N-1, "idle", nil)
	r.submit("a", "v1")
	r.approve("a")
	// The same cached Lead snapshot must not keep the unit busy on
	// approval but release it without stopping the old turn on rework.
	r.redo("a", "revise")
	next := r.node("a", "running")
	if next.Attempt != 2 || len(stops) != 1 || <-stops != a.Ref || r.count() != 2 {
		t.Fatal("rework overlapped the old turn")
	}
}

func TestGraphReworkOfflineHerdrSurvivesRestart(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: loginGraph().Nodes[:1]}, false)
	s := r.svc
	stops := make(chan string, 2)
	s.host.StopTurn = func(_ context.Context, ref string) error { stops <- ref; return nil }
	s.host.LeadState = func(context.Context, string) (string, bool) { return "", false }
	r.deploy()
	f := r.node("front", "running")
	r.setChild(f.N-1, "idle", nil)
	r.redo("front", "fix the form")
	eventually(t, "retirement", func() bool { return r.status().Paused || r.count() > 1 })
	s.Stop()
	r.svc = r.open("legion.json")
	r.svc.host.StopTurn = s.host.StopTurn
	r.svc.host.LeadState = func(context.Context, string) (string, bool) { return "idle", true }
	r.svc.recoverGraphs()
	if st := r.status(); !st.Paused || len(st.Graph.Retiring) != 1 || st.Graph.Retiring[0] != f.Ref || r.count() != 1 || len(stops) != 0 {
		t.Fatal("a missing Herdr snapshot was treated as a stopped turn")
	}
	r.pause(false)
	if next := r.node("front", "running"); next.Attempt != 2 || len(stops) != 0 || r.count() != 2 || len(r.status().Graph.Retiring) != 0 {
		t.Fatal("resuming should leave the resting terminal alone and start one new attempt")
	}
}

func TestGraphStopRechecksIdleHerdr(t *testing.T) {
	for _, action := range []string{"stop", "end"} {
		t.Run(action, func(t *testing.T) {
			r := graphFixture(t, Graph{Nodes: loginGraph().Nodes[:1]}, false)
			s := r.svc
			s.stopAgain = time.Millisecond
			stops := make(chan string, 2)
			var probes atomic.Int32
			s.host.StopTurn = func(_ context.Context, ref string) error {
				if probes.Load() < 2 {
					t.Error("interrupted a pane without checking that it was working")
				}
				stops <- ref
				return nil
			}
			s.host.LeadState = func(context.Context, string) (string, bool) {
				return "working", probes.Add(1) > 1
			}
			r.deploy()
			f := r.node("front", "running")
			r.setChild(f.N-1, "idle", nil)
			var err error
			if action == "stop" {
				_, err = s.StopOp(t.Context(), obj("op", r.opID, "self", "alma:T1"))
			} else {
				_, err = s.Debrief(t.Context(), obj("op", r.opID, "end", "cancel"))
			}
			if err != nil {
				t.Fatal(err)
			}
			s.Stop()
			if probes.Load() < 2 || len(stops) != 1 || <-stops != f.Ref {
				t.Fatal("a worker was missed during a temporary Herdr outage")
			}
		})
	}
}

func TestGraphStopWithoutLeadSnapshot(t *testing.T) {
	for _, action := range []string{"rework", "stop", "end"} {
		t.Run(action, func(t *testing.T) {
			r := graphFixture(t, Graph{Nodes: loginGraph().Nodes[:1]}, false)
			s := r.svc
			s.stopAgain = time.Millisecond
			s.host.LeadStatus = func(context.Context, string) ([]LeadChild, bool) { return nil, false }
			s.host.LeadState = func(context.Context, string) (string, bool) { return "idle", true }
			stops := make(chan string, 2)
			s.host.StopTurn = func(_ context.Context, ref string) error { stops <- ref; return nil }
			r.deploy()
			r.node("front", "running")
			var err error
			switch action {
			case "rework":
				r.redo("front", "revise")
				if r.node("front", "running").Attempt != 2 {
					t.Fatal("the idle worker was not replaced")
				}
			case "stop":
				_, err = s.StopOp(t.Context(), obj("op", r.opID, "self", "alma:T1"))
			case "end":
				_, err = s.Debrief(t.Context(), obj("op", r.opID, "end", "cancel"))
			}
			if err != nil {
				t.Fatal(err)
			}
			s.Stop()
			if len(stops) != 0 {
				t.Fatal("an unavailable Lead snapshot triggered Esc on an idle local pane")
			}
		})
	}
}
