package herdr

import (
	"errors"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lead/startref"
)

func TestGraphPaneReservedBeforeAgentStarts(t *testing.T) {
	f := newHub()
	f.snap = testSnap()
	f.calls["tab.create"] = func(*jsonx.Object) (any, *jsonx.Object) {
		return obj("tab", obj("tab_id", "t9"), "root_pane", obj("pane_id", "w1:p9")), nil
	}
	var reserved string
	var starts, prompts int
	f.calls["agent.start"] = func(*jsonx.Object) (any, *jsonx.Object) {
		starts++
		if reserved != "herdr:w1:p9" {
			t.Fatal("agent started before the new pane was reserved", reserved)
		}
		return obj(), nil
	}
	f.calls["agent.prompt"] = func(*jsonx.Object) (any, *jsonx.Object) {
		prompts++
		return obj(), nil
	}
	s := &Service{DataDir: t.TempDir(), Hub: f.hub, Runtime: &Runtime{}}
	s.sleep = func(int) {}
	s.randName = func() string { return "test" }
	op := obj("op", "start", "body", obj("workspace", "Alma", "agent", "pi", "text", "test the form"))
	ctx := startref.WithReservation(t.Context(), func(ref string) error {
		if reserved != "" {
			return errors.New("duplicate conversation")
		}
		reserved = ref
		return nil
	})
	if res := s.BoardOp(ctx, op); res.Val("error") != nil || starts != 1 || prompts != 1 {
		t.Fatal(js(res), starts, prompts)
	}
	if res := s.BoardOp(ctx, op); res.Val("error") == nil || starts != 1 || prompts != 1 {
		t.Fatal("a refused reservation must not start the agent", js(res), starts, prompts)
	}
}
