package turns

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func gateTurn(r *Runner, id string, goWindow bool) *turn {
	p := &nodebridge.TurnPrepareResponse{TurnID: id}
	if goWindow {
		off, at := 1.5, 2.5
		p.FinalizeWindow = &nodebridge.TurnFinalizeResponse{PerfOffsetMs: &off, GenerationRequestedAt: &at, Selections: json.RawMessage(`{"usedMemories":[]}`)}
	}
	t := &turn{r: r, p: p}
	r.mu.Lock()
	if r.turns == nil {
		r.turns = map[string]*turn{}
	}
	r.turns[id] = t
	r.mu.Unlock()
	return t
}

// TestStopGate (lifecycle slice C): a stop before the window claims the turn
// (the window never opens); a stop in the window waits for the finish; a
// turn Node holds the window for (kill switch) is never claimed.
func TestStopGate(t *testing.T) {
	r := &Runner{}
	if got := r.StopGate("none"); got != StopGateGone {
		t.Fatalf("unknown turn: %q", got)
	}

	node := gateTurn(r, "node", false)
	if got := r.StopGate("node"); got != StopGateClaimed {
		t.Fatalf("Node's window: %q", got)
	}
	if !node.openFinalizeWindow() {
		t.Fatal("a turn Node holds the window for was claimed")
	}

	a := gateTurn(r, "a", true)
	if got := r.StopGate("a"); got != StopGateClaimed {
		t.Fatalf("before the window: %q", got)
	}
	if a.openFinalizeWindow() {
		t.Fatal("the window opened after a claim")
	}

	ab := gateTurn(r, "ab", true)
	ab.mu.Lock()
	ab.aborted = true
	ab.mu.Unlock()
	if ab.openFinalizeWindow() {
		t.Fatal("the window opened on an aborted turn")
	}

	b := gateTurn(r, "b", true)
	if !b.openFinalizeWindow() {
		t.Fatal("the window did not open")
	}
	done := make(chan string, 1)
	go func() { done <- r.StopGate("b") }()
	select {
	case got := <-done:
		t.Fatalf("the stop did not wait for the window: %q", got)
	case <-time.After(150 * time.Millisecond):
	}
	b.closeFinalizeWindow()
	b.closeFinalizeWindow() // idempotent
	select {
	case got := <-done:
		if got != StopGateWaited {
			t.Fatalf("in the window: %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stop was not released by the finish")
	}

	old := finWindowHold
	finWindowHold = 50 * time.Millisecond
	defer func() { finWindowHold = old }()
	c := gateTurn(r, "c", true)
	c.openFinalizeWindow()
	if got := r.StopGate("c"); got != StopGateWaited {
		t.Fatalf("bounded wait: %q", got)
	}
}

func TestServeStopGate(t *testing.T) {
	r := &Runner{}
	gateTurn(r, "a", true)
	w := httptest.NewRecorder()
	r.ServeStopGate(w, httptest.NewRequest(http.MethodPost, StopGatePath, strings.NewReader(`{"turnIds":["a","zz"]}`)))
	var out struct {
		Results map[string]string `json:"results"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if out.Results["a"] != StopGateClaimed || out.Results["zz"] != StopGateGone {
		t.Fatalf("results = %v", out.Results)
	}
	w = httptest.NewRecorder()
	r.ServeStopGate(w, httptest.NewRequest(http.MethodPost, StopGatePath, strings.NewReader(`{}`)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty body: %d", w.Code)
	}
}

func TestStopGateChildEnv(t *testing.T) {
	env := []string{"A=1", StopGateEnv + "=stale"}
	got := strings.Join(StopGateChildEnv(env, true, "http://x"), " ")
	if got != "A=1 "+StopGateEnv+"=http://x" {
		t.Fatalf("on: %s", got)
	}
	if got := strings.Join(StopGateChildEnv(env, false, "http://x"), " "); got != "A=1" {
		t.Fatalf("no go turns: %s", got)
	}
	t.Setenv("ALMA_NODE_TURN_FINALIZE_WINDOW", "1")
	if got := strings.Join(StopGateChildEnv(env, true, "http://x"), " "); got != "A=1" {
		t.Fatalf("kill switch: %s", got)
	}
	t.Setenv("ALMA_NODE_TURN_FINALIZE_WINDOW", "")
	t.Setenv("ALMA_NODE_TURN_FINALIZE", "1")
	if got := strings.Join(StopGateChildEnv(env, true, "http://x"), " "); got != "A=1" {
		t.Fatalf("finalize in Node: %s", got)
	}
}

type fakeFinalize struct {
	reqs []nodebridge.TurnFinalizeRequest
	resp *nodebridge.TurnFinalizeResponse
}

func (f *fakeFinalize) TurnFinalize(_ context.Context, req nodebridge.TurnFinalizeRequest) (*nodebridge.TurnFinalizeResponse, error) {
	f.reqs = append(f.reqs, req)
	return f.resp, nil
}

// TestFinalizeIngredients (lifecycle slice C): the begin's ingredients serve
// unless the row needs a side-channel result or a Node tool changed the
// selections; then /turn/finalize answers them, ingredients only.
func TestFinalizeIngredients(t *testing.T) {
	r := &Runner{}
	tt := gateTurn(r, "a", true)
	fb := &fakeFinalize{resp: &nodebridge.TurnFinalizeResponse{Selections: json.RawMessage(`{"x":1}`)}}
	got, err := tt.finalizeIngredients(context.Background(), fb, &finalizeRow{})
	if err != nil || len(fb.reqs) != 0 || got == tt.p.FinalizeWindow || *got.PerfOffsetMs != 1.5 || string(got.Selections) != `{"usedMemories":[]}` {
		t.Fatalf("begin's: %+v %v %v", got, err, fb.reqs)
	}
	got, _ = tt.finalizeIngredients(context.Background(), fb, &finalizeRow{toolCallIDs: []string{"c1"}})
	if len(fb.reqs) != 1 || !fb.reqs[0].IngredientsOnly || fb.reqs[0].ToolCallIDs[0] != "c1" || string(got.Selections) != `{"x":1}` {
		t.Fatalf("side channel: %+v %+v", got, fb.reqs)
	}
	tt.selectionsChanged = true
	tt.finalizeIngredients(context.Background(), fb, &finalizeRow{})
	if len(fb.reqs) != 2 {
		t.Fatalf("stale selections: %+v", fb.reqs)
	}
	fb.resp = &nodebridge.TurnFinalizeResponse{Aborted: true}
	if got, err := tt.finalizeIngredients(context.Background(), fb, &finalizeRow{}); got != nil || err != nil {
		t.Fatalf("aborted: %+v %v", got, err)
	}
}

// TestFinalizeIngredientsLocal (G7 (d) step 4): a Node-less turn (no
// bridge) takes the begin's ingredients, with each unfinished tool part's
// side-channel result from Go's store as Node's answer carries it; stale
// selections, no store, and an output whose key order was lost stay gaps.
func TestFinalizeIngredientsLocal(t *testing.T) {
	r := &Runner{}
	tt := gateTurn(r, "l", true)
	tt.p.ThreadID = "owner"
	row := &finalizeRow{toolCallIDs: []string{"c1", "c2", "c3"}}
	if got, err := tt.finalizeIngredients(context.Background(), nil, row); got != nil || err != errFinalizeDecline {
		t.Fatalf("no store: %+v %v", got, err)
	}
	r.SideChannel = func(threadID, id string) (any, bool, bool) {
		if threadID != "owner" {
			t.Fatalf("finalizer looked up %s in %q", id, threadID)
		}
		switch id {
		case "c1":
			return map[string]any{"stdout": "ok"}, false, true
		case "c2":
			return "boom", true, true
		}
		return nil, false, false
	}
	got, err := tt.finalizeIngredients(context.Background(), nil, row)
	if err != nil || got == nil || *got.PerfOffsetMs != 1.5 || string(got.Selections) != `{"usedMemories":[]}` {
		t.Fatalf("local: %+v %v", got, err)
	}
	if s := string(got.SideChannel); s != `{"c1":{"output":{"stdout":"ok"},"isError":false},"c2":{"output":"boom","isError":true}}` {
		t.Errorf("side channel: %s", s)
	}
	if tt.p.FinalizeWindow.SideChannel != nil {
		t.Error("the begin's window was changed")
	}
	// No tool parts: the begin's, no side channel.
	if got, _ := tt.finalizeIngredients(context.Background(), nil, &finalizeRow{}); got == nil || got.SideChannel != nil {
		t.Fatalf("no tool parts: %+v", got)
	}
	r.SideChannel = func(string, string) (any, bool, bool) { return map[string]any{"a": 1, "b": 2}, false, true }
	if got, _ := tt.finalizeIngredients(context.Background(), nil, row); got != nil {
		t.Fatalf("key order lost: %+v", got)
	}
	r.SideChannel = func(string, string) (any, bool, bool) { return nil, false, false }
	tt.selectionsChanged = true
	if got, _ := tt.finalizeIngredients(context.Background(), nil, &finalizeRow{}); got != nil {
		t.Fatalf("stale selections: %+v", got)
	}
}

// TestWaitThreadIdle: the entry's wait for a turn that wrote its end and is
// still finishing — true once it leaves the runner, false at the bound;
// another thread's turn is not waited on.
func TestWaitThreadIdle(t *testing.T) {
	r := &Runner{turns: map[string]*turn{
		"a": {p: &nodebridge.TurnPrepareResponse{ThreadID: "th"}},
		"b": {p: &nodebridge.TurnPrepareResponse{ThreadID: "other"}},
	}}
	if r.WaitThreadIdle("th", 20*time.Millisecond) {
		t.Fatal("idle with a turn in the runner")
	}
	go func() {
		time.Sleep(30 * time.Millisecond)
		r.mu.Lock()
		delete(r.turns, "a")
		r.mu.Unlock()
	}()
	start := time.Now()
	if !r.WaitThreadIdle("th", 2*time.Second) {
		t.Fatal("not idle after the turn left")
	}
	if d := time.Since(start); d < 25*time.Millisecond || d > time.Second {
		t.Fatalf("waited %v", d)
	}
	if !r.WaitThreadIdle("none", 0) {
		t.Fatal("a thread with no turn is not idle")
	}
}
