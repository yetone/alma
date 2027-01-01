package legion

import (
	"context"
	"path/filepath"
	"testing"
)

func TestBoardOperationHaltReason(t *testing.T) {
	s := New(Options{File: filepath.Join(t.TempDir(), "legion.json"), Host: Host{
		LeadState: func(context.Context, string) (string, bool) { return "error", true },
		Tell:      func(context.Context, string, string) (bool, error) { return true, nil },
	}})
	t.Cleanup(s.Stop)
	op := &Op{ID: "op_1", State: "active", Lead: "alma:chief", Members: []*Member{}}
	s.st.Ops = []*Op{op}
	check := func(waiting bool, result string) {
		t.Helper()
		v, err := s.BoardOperation(op.ID)
		if err != nil || v.Waiting != waiting || v.Result != result {
			t.Fatalf("expected waiting=%v and %q, got %+v %v", waiting, result, v, err)
		}
	}

	// Member launch failures arrive before the halt. A later report
	// from another member shouldn't obscure what needs attention.
	s.feed(op, "state", "api", "old failure", dataOf("state", "error"), "")
	s.feed(op, "state", "api", "compile failed", dataOf("state", "error"), "")
	s.setPaused(op, true, "halt", "")
	s.feed(op, "state", "web", "finished", dataOf("state", "done"), "")
	s.feed(op, "report", "web", "site ready", nil, "")
	check(true, "compile failed")
	q := s.addAsk(op, askIn{from: "chief", text: "Retry?"})
	check(true, "Retry?")
	s.closeAsk(q, "yes")
	check(true, "compile failed")
	s.setPaused(op, false, "", "")
	check(false, "site ready")

	// A failed first turn records the failure after the pause. The
	// regular watch clears a stall question on a paused operation.
	s.setPaused(op, true, "halt", "")
	check(true, "site ready")
	s.feed(op, "state", "chief", "HTTP 503", dataOf("state", "error"), "")
	s.addAsk(op, askIn{from: "chief", text: "Cannot start", kind: "stall"})
	check(true, "Cannot start")
	s.Tick(t.Context())
	check(true, "HTTP 503")
}
