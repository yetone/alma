package threads

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/genreg"
)

// nodeLessCtlRunner is ctlRunner whose turns are Node-less.
type nodeLessCtlRunner struct {
	ctlRunner
	stopped  map[string]bool
	inflight map[string]string
}

func (r *nodeLessCtlRunner) NodeLess(turnID string) bool { return r.live[turnID] }

func (r *nodeLessCtlRunner) InflightStorageID(turnID string) *string {
	if !r.live[turnID] || r.stopped[turnID] {
		return nil
	}
	if id, ok := r.inflight[turnID]; ok && id != "" {
		return &id
	}
	return nil
}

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

// TestSupersedeNodeLessTurn: an edit, retry, or regenerate arriving while a
// Node-less Go turn runs stops the old turn locally in Go (never calling
// Node's closeTurn, which doesn't own it), clears its steering queue and
// registry entry (synchronously publishing the updated mirror to Node), emits
// no thread_generating/generation_stopped broadcast, forwards the frame with
// Superseded (including the in-flight assistant row ID for regenerate), and
// opens the stop gate after Node's fence.
func TestSupersedeNodeLessTurn(t *testing.T) {
	h := newCtlHarness(t)
	// Node's bridge holds nothing of a Node-less turn, so closeTurn would
	// answer stopped=false if mistakenly called.
	h.bridge.stopped = false
	runner := &nodeLessCtlRunner{
		ctlRunner: ctlRunner{log: h.log, live: map[string]bool{"u1": true}},
		stopped:   map[string]bool{},
		inflight:  map[string]string{"u1": "th1--a1"},
	}
	h.svc.ctl.Runner = runner
	h.gen.NodeSet("th1")
	if !h.gen.GoOwn("th1", "u1") {
		t.Fatal("GoOwn")
	}
	h.gen.MarkLocal("th1", "u1")
	h.gen.SteerSet("th1", []string{"s1"})

	h.write(t, `{"type":"generate_response","data":{"threadId":"th1","regenerate":true}}`)
	env := h.nextMessage(t)
	if env.Superseded == nil || env.Superseded.TurnID != "u1" || env.Superseded.Inflight == nil || *env.Superseded.Inflight != "th1--a1" {
		t.Fatalf("superseded = %+v, want turnId=u1 inflight=th1--a1", env.Superseded)
	}
	if env.ClaimID == "" || env.Decision != genreg.DecisionSupersede {
		t.Fatalf("claim = (%q, %q), want supersede", env.ClaimID, env.Decision)
	}
	h.log.waitFor(t, "release u1")
	evs := h.log.snapshot()
	want := []string{"hold u1", "stop-local u1", "node:message generate_response", "node:fence", "release u1"}
	last := -1
	for _, w := range want {
		i := indexOf(evs, w)
		if i < 0 || i < last {
			t.Fatalf("order %v, want %v in order", evs, want)
		}
		last = i
	}
	for _, bad := range []string{"close-supersede u1", "close u1", "node:broadcast thread_generating", "node:broadcast generation_stopped", "settle u1"} {
		if indexOf(evs, bad) >= 0 {
			t.Fatalf("unexpected event %q in %v", bad, evs)
		}
	}
	if h.gen.GoOwned("th1") || len(h.gen.Steers("th1")) != 0 {
		t.Fatal("old Node-less turn's registry entry and steering queue must be cleared")
	}
	if !h.gen.Claimed("th1") {
		t.Fatal("forwarded supersede claim must remain until Node's claim_end")
	}
	st, n := h.node.lastState()
	if n == 0 {
		t.Fatal("expected genreg mirror update to reach Node")
	}
	if ts, ok := st.Threads["th1"]; ok && ts.Running {
		t.Fatalf("Node's genreg mirror still shows th1 running: %+v", ts)
	}
	send(t, h.up, envelope{Type: "__alma_go", Op: "claim_end", ClaimID: env.ClaimID, Outcome: "supersede"})
	deadline := time.Now().Add(5 * time.Second)
	for h.gen.Claimed("th1") {
		if time.Now().After(deadline) {
			t.Fatal("claim_end did not release the claim")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestSupersedeNodeLessTurnAlreadyAborted: if the Node-less turn was already
// aborted before supersede ran, serveSupersedeLocal releases the stop gate
// and falls through to forwarding without Superseded.
func TestSupersedeNodeLessTurnAlreadyAborted(t *testing.T) {
	h := newCtlHarness(t)
	h.bridge.stopped = false
	runner := &nodeLessCtlRunner{
		ctlRunner: ctlRunner{log: h.log, live: map[string]bool{"u1": true}},
		stopped:   map[string]bool{"u1": true},
		inflight:  map[string]string{"u1": "th1--a1"},
	}
	h.svc.ctl.Runner = runner
	h.gen.NodeSet("th1")
	if !h.gen.GoOwn("th1", "u1") {
		t.Fatal("GoOwn")
	}
	h.gen.MarkLocal("th1", "u1")

	h.write(t, `{"type":"generate_response","data":{"threadId":"th1","retryOfMessageId":"th1--a1"}}`)
	env := h.nextMessage(t)
	if env.Superseded != nil {
		t.Fatalf("already-aborted turn should not attach Superseded: %+v", env.Superseded)
	}
	h.log.waitFor(t, "release u1")
	evs := h.log.snapshot()
	if indexOf(evs, "close-supersede u1") >= 0 {
		t.Fatalf("should not call Node's closeTurn for a Node-less turn: %v", evs)
	}
}
