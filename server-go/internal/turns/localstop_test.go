package turns

import (
	"context"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// TestStopLocal: a user stop aborts a running Node-less turn once (Node's
// closeTurn answers not stopped after), marks it stopped by a user (the
// trace's aborted finalize, no reason) and leaves its end state to the stop
// (the finish answers { ok, aborted }); a turn Node holds is never stopped
// here.
func TestStopLocal(t *testing.T) {
	tr, _, _, _, _ := localFinishTurn(t) // the finish is Go's
	r := tr.r
	r.turns = map[string]*turn{"tu": tr}
	buf := captureLog(t)
	if !r.NodeLess("tu") || r.NodeLess("other") {
		t.Fatal("NodeLess")
	}
	if !r.StopLocal("tu") {
		t.Fatal("a running Node-less turn is stopped in Go")
	}
	if !tr.isAborted() || !tr.stoppedLocally() || tr.ctx.Err() == nil {
		t.Fatal("aborted, stopped by a user, its stream cancelled")
	}
	if r.StopLocal("tu") || r.StopLocal("other") {
		t.Fatal("an aborted or unknown turn is not stopped again")
	}
	if !strings.Contains(buf.String(), "[local-stop] thread th: Node-less turn tu stopped in Go") {
		t.Fatal(buf.String())
	}
	resp, err := (localBridge{tr}).TurnFinish(context.Background(), nodebridge.TurnFinishRequest{})
	if err != nil || !resp.OK || !resp.Aborted || resp.EndState != "" {
		t.Fatal("the stop wrote the end state", resp, err)
	}
	if tr.traceAbortReason("") != "" {
		t.Fatal("a user stop has no abort reason")
	}

	// The watchdog's abort is not a user stop.
	wd := nodeLessTurn(t, nil, t.TempDir())
	wd.r.turns = map[string]*turn{"tu": wd}
	wd.abort()
	if wd.r.StopLocal("tu") || wd.stoppedLocally() {
		t.Fatal("an aborted turn is not a user stop")
	}

	node := nodeLessTurn(t, nil, t.TempDir())
	node.p.NodeLess = false
	node.r.turns = map[string]*turn{"tu": node}
	if node.r.NodeLess("tu") || node.r.StopLocal("tu") || node.isAborted() {
		t.Fatal("Node's turn: its stop asks Node")
	}
}

func TestInflightStorageID(t *testing.T) {
	tr := nodeLessTurn(t, nil, t.TempDir())
	tr.r.turns = map[string]*turn{"tu": tr}
	got := tr.r.InflightStorageID("tu")
	if got == nil || *got != "th--a" {
		t.Fatalf("InflightStorageID(tu) = %v, want th--a", got)
	}
	if tr.r.InflightStorageID("missing") != nil {
		t.Fatal("unknown turn should return nil")
	}

	// Follows a local retry chain to the live attempt's storage ID.
	retried := nodeLessTurn(t, nil, t.TempDir())
	retried.storageID = "th--a2"
	tr.retakenBy = "tu2"
	tr.r.turns["tu2"] = retried
	if got := tr.r.InflightStorageID("tu"); got == nil || *got != "th--a2" {
		t.Fatalf("InflightStorageID through retakenBy = %v, want th--a2", got)
	}

	// Aborted turns and Node-held turns return nil.
	retried.abort()
	if tr.r.InflightStorageID("tu") != nil {
		t.Fatal("aborted turn should return nil")
	}
	node := nodeLessTurn(t, nil, t.TempDir())
	node.p.NodeLess = false
	node.r.turns = map[string]*turn{"tu": node}
	if node.r.InflightStorageID("tu") != nil {
		t.Fatal("Node-held turn should return nil")
	}
}
