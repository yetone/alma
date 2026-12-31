package swarm

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGraphSwarmNeedsPermissionBeforeStarting(t *testing.T) {
	r := newRig(t)
	allowed := ""
	r.svc.o.AllowAdd = func(pane string) bool { return pane == allowed }
	req := obj("pane", "w1:p1", "name", "reviewer", "brief", "Check the tests.")
	_, err := r.svc.Add(req)
	var refused *Error
	if !errors.As(err, &refused) || refused.Code != "swarm_not_allowed" {
		t.Fatal("an opt-out node could start a swarm", err)
	}
	if len(r.herdr.startsCopy()) != 0 || r.snap("pane", "w1:p1")["swarm"] != nil {
		t.Fatal("refusal opened a worker or registered a coordinator")
	}
	allowed = "w1:p1"
	if _, err := r.svc.Add(req); err != nil || len(r.herdr.startsCopy()) != 1 {
		t.Fatal("an opt-in node should be allowed to add a worker", err)
	}
}

func TestGraphHoldsHelpersAndDeliveriesThroughRestart(t *testing.T) {
	r := newRig(t)
	const coordinator = "w1:p1"
	var held atomic.Bool
	allow := func(pane string) bool {
		// The graph recognizes only its own coordinator. The other
		// panes are ordinary Herdr chats as far as Legion is concerned.
		return pane != coordinator || !held.Load()
	}
	r.svc.o.AllowAdd = allow
	a := r.add("pane", coordinator, "name", "parser", "brief", "Own the parser.")
	worker := a.Added[0].Pane
	r.herdr.set(coordinator, "idle")
	r.herdr.set(worker, "idle")
	r.post("pane", worker, "text", "@coordinator check the grammar")
	held.Store(true)
	r.svc.Stop()
	r.svc = r.make()
	r.svc.o.AllowAdd = allow
	r.herdr.resetStarts()
	for _, pane := range []string{coordinator, worker} {
		_, err := r.svc.Add(obj("pane", pane, "name", "helper", "brief", "More work."))
		if !errors.Is(err, errSwarmNotAllowed) {
			t.Fatal("added a helper during the hold", pane, err)
		}
	}
	if _, err := r.svc.Model(obj("pane", coordinator, "name", "parser", "model", "opus")); !errors.Is(err, errSwarmNotAllowed) {
		t.Fatal("sent a model command to the held worker", err)
	}
	r.settle()
	if len(r.herdr.startsCopy()) != 0 || member(r.snap("pane", coordinator), "helper") != nil {
		t.Fatal("a held swarm dispatched work or registered a helper")
	}
	held.Store(false)
	r.settle()
	r.settle()
	if starts := r.herdr.startsCopy(); len(starts) != 1 || starts[0].Val("pane") != coordinator || !strings.Contains(str(starts[0].Val("text")), "check the grammar") {
		t.Fatal("the queued report should be delivered once after resume", starts)
	}
	if added := r.add("pane", worker, "name", "helper", "brief", "More work."); len(added.Added) != 1 || added.Swarm != a.Swarm {
		t.Fatal("the worker could not delegate again after resume", added)
	}
}

func TestGraphHoldDoesNotReviveWorkersOrBlockOtherSwarms(t *testing.T) {
	r := newRig(t)
	var held atomic.Bool
	r.svc.o.AllowAdd = func(pane string) bool { return pane != "w1:p1" || !held.Load() }
	r.herdr.panes = append(r.herdr.panes, &fakePane{id: "w2:p1", ws: "w2", agent: "pi", status: "working"})
	for _, pane := range []string{"w1:p1", "w2:p1"} {
		r.add("pane", pane, "name", "parser", "brief", "Own parser.")
		r.post("pane", pane, "text", "@parser another case in "+pane)
	}
	r.herdr.mu.Lock()
	r.herdr.panes = r.herdr.panes[:2] // Both workers exited.
	r.herdr.mu.Unlock()
	r.advance(120_000)
	r.herdr.resetStarts()
	held.Store(true)
	r.svc.Sweep()
	flush()
	if starts := r.herdr.startsCopy(); len(starts) != 1 || starts[0].Val("workspace") != "w2" {
		t.Fatal("only the unrelated swarm can restart a worker", starts)
	}
	held.Store(false)
	r.svc.Sweep()
	flush()
	if starts := r.herdr.startsCopy(); len(starts) != 2 || starts[1].Val("workspace") != "w1" || !strings.Contains(str(starts[1].Val("text")), "another case in w1:p1") {
		t.Fatal("resume did not deliver the pending work", starts)
	}
}

func TestGraphRevokedWhilePreparingWorker(t *testing.T) {
	r := newRig(t)
	var held atomic.Bool
	r.svc.o.AllowAdd = func(string) bool {
		// Permission checks may call back into Swarm. Never hold its lock.
		r.svc.Workers(map[string]string{})
		return !held.Load()
	}
	r.svc.o.Git = func(cwd string, args ...string) (string, error) {
		if args[0] == "worktree" {
			held.Store(true)
		}
		return cwd, nil
	}
	added := r.add("pane", "w1:p1", "name", "reviewer", "brief", "Review.", "workspace", "share")
	if len(added.Errors) != 1 || len(added.Added) != 0 || len(r.herdr.startsCopy()) != 0 {
		t.Fatal("launched a worker after permission was revoked", added)
	}
	r.svc.Sweep()
}
