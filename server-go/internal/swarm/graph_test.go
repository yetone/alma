package swarm

import (
	"errors"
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
