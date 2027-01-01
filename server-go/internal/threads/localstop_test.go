package threads

import (
	"context"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// nodeLessCtlRunner is ctlRunner whose turns are Node-less.
type nodeLessCtlRunner struct {
	ctlRunner
	stopped map[string]bool
}

func (r *nodeLessCtlRunner) NodeLess(turnID string) bool { return r.live[turnID] }

func (r *nodeLessCtlRunner) StopLocal(turnID string) bool {
	if !r.live[turnID] || r.stopped[turnID] {
		return false
	}
	r.stopped[turnID] = true
	r.log.add("stop-local " + turnID)
	return true
}

// TestLocalStopNodeLessTurn (G7 d step 6): with Node idle, a stop of a
// thread whose generation is a Node-less turn is served in Go alone — the
// turn's abort, the steering queue and the registry entry dropped,
// isGenerating false, thread_generating then generation_stopped, the stop
// gate opened — and Node is never asked for. A second stop finds the turn
// aborted: the idle reset.
func TestLocalStopNodeLessTurn(t *testing.T) {
	r := newLocalHubRig(t)
	runner := &nodeLessCtlRunner{ctlRunner: ctlRunner{log: r.log, live: map[string]bool{"tu1": true}}, stopped: map[string]bool{}}
	r.svc.ctl.Runner = runner
	gen := r.svc.ctl.Gen
	gen.NodeSet("th1")
	if !gen.GoOwn("th1", "tu1") {
		t.Fatal("GoOwn")
	}
	gen.SteerSet("th1", []string{"s1"})
	var markedThread, markedState string
	var markedIDs []string
	r.svc.MarkSteeringState = func(_ context.Context, threadID string, ids []string, state string) []string {
		markedThread, markedState, markedIDs = threadID, state, append([]string{}, ids...)
		return ids
	}

	c := r.dial()
	if got := read(t, c); !strings.HasPrefix(got, `{"type":"generating_snapshot","data":{"ids":["th1"]`) {
		t.Fatal(got)
	}
	ctx := context.Background()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"stop_generation","data":{"threadId":"th1"}}`)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`{"type":"thread_generating","data":{"id":"th1","isGenerating":false},"timestamp":"`,
		`{"type":"generation_stopped","data":{"threadId":"th1","unprocessedSteerCount":1},"timestamp":"`,
	} {
		if got := read(t, c); !strings.HasPrefix(got, want) {
			t.Fatalf("got %s\nwant %s…", got, want)
		}
	}
	if markedThread != "th1" || markedState != "dropped" || len(markedIDs) != 1 || markedIDs[0] != "s1" {
		t.Fatalf("MarkSteeringState got (%q, %v, %q), want (th1, [s1], dropped)", markedThread, markedIDs, markedState)
	}
	if got := strings.Join(r.log.snapshot(), ","); got != "hold tu1,stop-local tu1,release tu1" {
		t.Fatalf("log %s", got)
	}
	if gen.Busy("th1") || len(gen.Steers("th1")) != 0 {
		t.Fatal("the registry entry and the steering queue are dropped")
	}
	var g int
	db := r.svc.ctl.DB()
	if err := db.QueryRow(`SELECT is_generating FROM chat_threads WHERE id = 'th1'`).Scan(&g); err != nil || g != 0 {
		t.Fatalf("is_generating %d (%v)", g, err)
	}
	if d := r.demanded.Load(); d != nil {
		t.Fatalf("Node asked for: %v", d)
	}

	// The turn still holds the thread but was aborted already: the reset.
	gen.NodeSet("th1")
	gen.GoOwn("th1", "tu1")
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"stop_generation","data":{"threadId":"th1"}}`)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, c); !strings.HasPrefix(got, `{"type":"thread_generating","data":{"id":"th1","isGenerating":false,"reason":"reset"}`) {
		t.Fatal(got)
	}
	if d := r.demanded.Load(); d != nil {
		t.Fatalf("Node asked for: %v", d)
	}
}

// TestEndGenerationNodeLess: a Node-less turn's end drops its registry
// entry with no frame to Node (none may run).
func TestEndGenerationNodeLess(t *testing.T) {
	r := newLocalHubRig(t)
	r.svc.ctl.Runner = &nodeLessCtlRunner{ctlRunner: ctlRunner{log: r.log, live: map[string]bool{"tu1": true}}, stopped: map[string]bool{}}
	gen := r.svc.ctl.Gen
	gen.NodeSet("th1")
	gen.GoOwn("th1", "tu1")
	if !r.svc.EndGeneration("th1", "tu1") || gen.Busy("th1") {
		t.Fatal("ended in Go with Node down")
	}
	if r.svc.EndGeneration("th1", "tu1") {
		t.Fatal("ended twice")
	}
}

// TestLocalStopNodeLessTurnNoPendingSteers: without queued steers,
// generation_stopped keeps its exact minimal payload without
// unprocessedSteerCount and MarkSteeringState is not called.
func TestLocalStopNodeLessTurnNoPendingSteers(t *testing.T) {
	r := newLocalHubRig(t)
	runner := &nodeLessCtlRunner{ctlRunner: ctlRunner{log: r.log, live: map[string]bool{"tu2": true}}, stopped: map[string]bool{}}
	r.svc.ctl.Runner = runner
	called := false
	r.svc.MarkSteeringState = func(_ context.Context, _ string, _ []string, _ string) []string {
		called = true
		return nil
	}
	gen := r.svc.ctl.Gen
	gen.NodeSet("th1")
	gen.GoOwn("th1", "tu2")

	c := r.dial()
	_ = read(t, c)
	if err := c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"stop_generation","data":{"threadId":"th1"}}`)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`{"type":"thread_generating","data":{"id":"th1","isGenerating":false},"timestamp":"`,
		`{"type":"generation_stopped","data":{"threadId":"th1"},"timestamp":"`,
	} {
		if got := read(t, c); !strings.HasPrefix(got, want) {
			t.Fatalf("got %s\nwant %s…", got, want)
		}
	}
	if called {
		t.Fatal("MarkSteeringState should not run when no steers were pending")
	}
}

// TestResetStopCallsOnResetStopBeforeBroadcast verifies that an idle/reset
// stop_generation (producing thread_generating {isGenerating:false, reason:"reset"})
// invokes OnResetStop for that thread before broadcasting the reset frame.
func TestResetStopCallsOnResetStopBeforeBroadcast(t *testing.T) {
	r := newLocalHubRig(t)
	var resetThreads []string
	r.svc.ctl.OnResetStop = func(threadID string) {
		resetThreads = append(resetThreads, threadID)
	}

	c := r.dial()
	_ = read(t, c) // generating_snapshot
	if err := c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"stop_generation","data":{"threadId":"th1"}}`)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, c); !strings.HasPrefix(got, `{"type":"thread_generating","data":{"id":"th1","isGenerating":false,"reason":"reset"}`) {
		t.Fatalf("got %s, want reset thread_generating", got)
	}
	if len(resetThreads) != 1 || resetThreads[0] != "th1" {
		t.Fatalf("OnResetStop calls = %v, want [th1]", resetThreads)
	}
}
