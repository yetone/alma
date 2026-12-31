package legion

import (
	"context"
	"errors"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lead/startref"
)

func TestGraphStartingMemberCannotDelegate(t *testing.T) {
	r := graphFixture(t, loginGraph(), false)
	s := r.svc
	spawn := s.host.LeadSpawn
	s.host.LeadSpawn = func(ctx context.Context, b *jsonx.Object) (Spawned, error) {
		child, err := spawn(ctx, b)
		if err != nil {
			return child, err
		}
		if err := startref.Reserve(ctx, child.Ref); err != nil {
			return Spawned{}, err
		}
		// The agent is live but Lead has not yet returned its child.
		if s.AllowSwarm(child.Ref) || s.AllowLeadSpawn(t.Context(), child.Ref) || s.AllowLeadSend("alma:T1", child.Ref) {
			t.Error("allowed work before the member was registered", child.Ref)
		}
		if !s.AllowSwarm("herdr:other") || !s.AllowLeadSpawn(t.Context(), "alma:other") {
			t.Error("unrelated work was held during a graph launch")
		}
		return child, nil
	}
	r.deploy()
	front, back := r.node("front", "running"), r.node("back", "running")
	if !s.AllowSwarm(front.Ref) || s.AllowSwarm(back.Ref) || !s.AllowLeadSend("alma:T1", back.Ref) {
		t.Fatal("the running nodes did not inherit their own permissions")
	}
}

func TestGraphReservesNewCommanderUntilDeploymentReturns(t *testing.T) {
	r := graphFixture(t, loginGraph(), true)
	s := r.svc
	if _, err := s.UpdateUnit(obj("unit", "chief", "agent", "pi")); err != nil {
		t.Fatal(err)
	}
	const ref = "herdr:w1:p9"
	fail := true
	s.host.StartHerdr = func(ctx context.Context, _ HerdrStart) (string, error) {
		if err := startref.Reserve(ctx, ref); err != nil {
			return "", err
		}
		if s.AllowSwarm(ref) || s.AllowLeadSpawn(t.Context(), ref) {
			t.Fatal("the new commander could delegate before registration")
		}
		if fail {
			return "", errors.New("agent unavailable")
		}
		return "w1:p9", nil
	}
	if _, err := s.Deploy(t.Context(), obj("squad", r.squad, "task", "First attempt")); err == nil {
		t.Fatal("commander should have failed")
	}
	if !s.AllowSwarm(ref) || !s.AllowLeadSpawn(t.Context(), ref) {
		t.Fatal("failed to release the interrupted launch")
	}
	fail = false
	r.deploy()
	if s.AllowSwarm(ref) || s.AllowLeadSpawn(t.Context(), ref) {
		t.Fatal("the deployed graph lost its commander")
	}
}

func TestGraphSquadNameMustBeUnambiguousForFormationAndDeploy(t *testing.T) {
	r, id, graph := graphDraft(t)
	s := r.svc
	if _, err := s.GraphSet(obj("squad", "shop", "graph", graph)); err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateSquad(obj("cwd", t.TempDir(), "name", "SHOP"))
	otherID := at(must(t, other, err), "id").(string)
	for _, f := range []func() (any, error){
		func() (any, error) { return s.UpdateSquad(obj("squad", "Shop", "formation", "relay")) },
		func() (any, error) {
			return s.Deploy(t.Context(), obj("squad", "shop", "cwd", r.proj, "task", "Login"))
		},
	} {
		_, err := f()
		var e *Error
		if !errors.As(err, &e) || e.Status != 409 {
			t.Fatalf("ambiguous squad: %v", err)
		}
	}
	current, err := s.Squad(obj("cwd", r.proj))
	if got := must(t, current, err); at(got, "id") != id || at(got, "formation") != "graph" || at(got, "activeOp") != nil {
		t.Fatal(got)
	}
	// Even a squad named after another squad's ID can't shadow that ID.
	if _, err := s.UpdateSquad(obj("squad", id, "name", otherID)); err != nil {
		t.Fatal(err)
	}
	changed, err := s.UpdateSquad(obj("squad", otherID, "formation", "cover"))
	if got := must(t, changed, err); at(got, "id") != otherID || at(got, "formation") != "cover" {
		t.Fatal(got)
	}
}

func TestGraphMemberCannotCommandWithExplicitOperation(t *testing.T) {
	r := graphFixture(t, Graph{Nodes: []GraphNode{{ID: "a", UnitID: "api", Title: "API"}}}, false)
	r.deploy()
	n := r.node("a", "running")
	s := r.svc
	if _, err := s.Report(obj("op", r.opID, "ref", n.Ref, "text", "Testing")); err != nil {
		t.Fatal(err)
	}
	r.submit("a", "OK")
	for _, action := range []func() (any, error){
		func() (any, error) { return s.Debrief(t.Context(), obj("op", r.opID, "lead", n.Ref, "end", "cancel")) },
		func() (any, error) { return s.StopOp(t.Context(), obj("op", r.opID, "self", n.Ref)) },
		func() (any, error) { return s.Pause(obj("op", r.opID, "ref", n.Ref, "paused", true)) },
		func() (any, error) { return s.Ask(obj("op", r.opID, "ref", n.Ref, "callsign", "me", "text", "Ship?")) },
	} {
		_, err := action()
		var e *Error
		if !errors.As(err, &e) || e.Status != 403 {
			t.Fatalf("expected member command to be refused: %v", err)
		}
	}
	if st := r.status(); st.State != "active" || st.Paused || st.Graph.node("a").State != "review" {
		t.Fatalf("member command changed the operation: %+v", st)
	}
	// A user in a terminal can pause, and the commander can resume.
	r.pause(true)
	if _, err := s.Pause(obj("lead", "alma:T1", "paused", false)); err != nil {
		t.Fatal(err)
	}
	r.redo("a", "try again")
	r.node("a", "running")
	if _, err := s.Debrief(t.Context(), obj("op", r.opID, "lead", n.Ref, "end", "late cancel")); err == nil {
		t.Fatal("retired member ended its replacement's operation")
	}
	if _, err := s.Debrief(t.Context(), obj("op", r.opID, "lead", "alma:personal", "end", "cancel")); err != nil {
		t.Fatal(err)
	}
}

func TestGraphCommandContextAcrossOperations(t *testing.T) {
	s := newRig(t).svc
	s.mu.Lock()
	defer s.mu.Unlock()
	old := &Op{ID: "old", Lead: "alma:lead", State: "ended", Graph: &GraphRun{Nodes: []GraphStep{{Ref: "alma:worker"}}}}
	current := &Op{ID: "current", Lead: "alma:new", State: "active", Graph: &GraphRun{}}
	rounds := &Op{ID: "rounds", Lead: "alma:ordinary", State: "active"}
	s.st.Ops = []*Op{old, current, rounds}
	b := obj("op", current.ID, "ref", "alma:worker")
	if _, err := s.commandTarget(b); err == nil {
		t.Fatal("member of another operation could command this graph")
	}
	b.Set("op", rounds.ID)
	if got, err := s.commandTarget(b); err != nil || got != rounds {
		t.Fatal("legacy operation lookup changed", got, err)
	}
}
