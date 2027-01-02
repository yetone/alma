package threads

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// ctlLog is the order of everything Node and the runner saw.
type ctlLog struct {
	mu  sync.Mutex
	evs []string
}

func (l *ctlLog) add(ev string) {
	l.mu.Lock()
	l.evs = append(l.evs, ev)
	l.mu.Unlock()
}

func (l *ctlLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.evs...)
}

func (l *ctlLog) waitFor(t *testing.T, ev string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range l.snapshot() {
			if e == ev {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no %q in %v", ev, l.snapshot())
}

// ctlNode plays Node's bridge socket: snapshot on open, fence echo, and a
// log line per frame.
type ctlNode struct {
	log   *ctlLog
	conns chan *websocket.Conn
	envs  chan envelope
	// muteOpen: open is read but no generating_snapshot is answered, as a
	// Node that has not reached the bridge message yet.
	muteOpen atomic.Bool

	// B28: the registry state frames Go sent (genmirror.go).
	stMu   sync.Mutex
	states []genregFrame
	bcasts []string // each broadcast's payload as Node received it
}

func (n *ctlNode) lastState() (genregFrame, int) {
	n.stMu.Lock()
	defer n.stMu.Unlock()
	if len(n.states) == 0 {
		return genregFrame{}, 0
	}
	return n.states[len(n.states)-1], len(n.states)
}

func (n *ctlNode) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	n.conns <- c
	for {
		_, data, err := c.Read(context.Background())
		if err != nil {
			return
		}
		// A broadcast's payload is an object: the string field stays empty.
		var env envelope
		_ = json.Unmarshal(data, &env)
		switch env.Op {
		case "genreg":
			var f genregFrame
			_ = json.Unmarshal(data, &f)
			n.stMu.Lock()
			n.states = append(n.states, f)
			n.stMu.Unlock()
			continue
		case "open":
			if !n.muteOpen.Load() {
				b, _ := json.Marshal(envelope{Type: "__alma_go", Op: "send", ClientID: env.ClientID, Payload: `{"type":"generating_snapshot"}`})
				_ = c.Write(context.Background(), websocket.MessageText, b)
			}
		case "fence":
			n.log.add("node:fence")
			b, _ := json.Marshal(envelope{Type: "__alma_go", Op: "fence", ID: env.ID})
			_ = c.Write(context.Background(), websocket.MessageText, b)
		case "broadcast":
			var raw struct {
				Payload broadcastPayload `json:"payload"`
			}
			_ = json.Unmarshal(data, &raw)
			var full struct {
				Payload json.RawMessage `json:"payload"`
			}
			_ = json.Unmarshal(data, &full)
			n.stMu.Lock()
			n.bcasts = append(n.bcasts, string(full.Payload))
			n.stMu.Unlock()
			n.log.add("node:broadcast " + raw.Payload.Type)
		case "message":
			var f clientFrame
			_ = json.Unmarshal([]byte(env.Payload), &f)
			n.log.add("node:message " + f.Type)
		}
		select {
		case n.envs <- env:
		default:
		}
	}
}

type ctlBridge struct {
	log      *ctlLog
	stopped  bool // the close answer
	queued   bool // the steering answer
	closeErr error
	delay    time.Duration
	adds     []nodebridge.TurnSteeringAdd
	mu       sync.Mutex
}

func (b *ctlBridge) TurnToolContextClose(_ context.Context, req nodebridge.TurnToolContextCloseRequest) (*nodebridge.TurnToolContextCloseResponse, error) {
	if req.Settle {
		b.log.add("settle " + req.TurnID)
		return &nodebridge.TurnToolContextCloseResponse{Settled: true}, nil
	}
	time.Sleep(b.delay) // the client's next frames arrive meanwhile
	if req.Reason == "supersede" {
		b.log.add("close-supersede " + req.TurnID)
	} else {
		b.log.add("close " + req.TurnID)
	}
	if b.closeErr != nil {
		return nil, b.closeErr
	}
	// Node's bt is aborted after the first close: a later one finds nothing live.
	b.mu.Lock()
	stopped := b.stopped
	b.stopped = false
	b.mu.Unlock()
	out := &nodebridge.TurnToolContextCloseResponse{Stopped: stopped, ThreadID: "th1"}
	if stopped && req.Reason == "supersede" {
		inflight := "th1--a1"
		out.Inflight = &inflight
	}
	return out, nil
}

func (b *ctlBridge) TurnSteeringAdd(_ context.Context, turnID string, add nodebridge.TurnSteeringAdd) (*nodebridge.TurnSteeringAddResponse, error) {
	b.mu.Lock()
	b.adds = append(b.adds, add)
	b.mu.Unlock()
	b.log.add("steer " + turnID + " " + add.Type)
	b.mu.Lock()
	queued := b.queued
	b.mu.Unlock()
	if queued {
		return &nodebridge.TurnSteeringAddResponse{Queued: true}, nil
	}
	return &nodebridge.TurnSteeringAddResponse{Queued: false, Reason: "bg-resume"}, nil
}

type ctlRunner struct {
	fakeRunner
	log  *ctlLog
	live map[string]bool
	gate map[string]string // StopGate's answers (nil: "claimed")
}

func (r *ctlRunner) HoldStop(turnID string) (func(), bool) {
	if !r.live[turnID] {
		return func() {}, false
	}
	r.log.add("hold " + turnID)
	var once sync.Once
	return func() { once.Do(func() { r.log.add("release " + turnID) }) }, true
}

func (r *ctlRunner) Abort(turnID string) { r.log.add("abort " + turnID) }

func (r *ctlRunner) StopGate(turnID string) string {
	if r.gate != nil {
		return r.gate[turnID]
	}
	return "claimed"
}

type ctlHarness struct {
	svc    *Service
	up     *websocket.Conn
	client *websocket.Conn
	log    *ctlLog
	bridge *ctlBridge
	gen    *genreg.Registry
	node   *ctlNode
	runner *ctlRunner
}

func newCtlHarness(t *testing.T) *ctlHarness {
	t.Helper()
	log := &ctlLog{}
	node := &ctlNode{log: log, conns: make(chan *websocket.Conn, 1), envs: make(chan envelope, 64)}
	nodeSrv := httptest.NewServer(node)
	t.Cleanup(nodeSrv.Close)
	svc := New(func() string { return "ws" + strings.TrimPrefix(nodeSrv.URL, "http") }, "s3cret", nil, nil, nil)
	runner := &ctlRunner{fakeRunner: fakeRunner{runs: make(chan string, 8), aborts: make(chan string, 8), activity: make(chan string, 8)}, log: log, live: map[string]bool{"u1": true}}
	svc.Turns = runner
	bridge := &ctlBridge{log: log, stopped: true, queued: true}
	gen := &genreg.Registry{}
	svc.EnableControls(&Controls{Gen: gen, Bridge: bridge, Runner: runner})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go svc.Channel.RunUpstream(ctx)
	front := httptest.NewServer(svc.Channel)
	t.Cleanup(front.Close)
	up := <-node.conns
	c, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(front.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(websocket.StatusNormalClosure, "") })
	read(t, c) // snapshot
	return &ctlHarness{svc: svc, up: up, client: c, log: log, bridge: bridge, gen: gen, node: node, runner: runner}
}

// own makes th1's generation Go turn u1's, as Node's prepare + turn_run do.
func (h *ctlHarness) own(t *testing.T) {
	t.Helper()
	send(t, h.up, envelope{Type: "__alma_go", Op: "gen", Action: "set", ThreadID: "th1"})
	send(t, h.up, envelope{Type: "__alma_go", Op: "turn_run", Turn: json.RawMessage(`{"turnId":"u1","threadId":"th1"}`)})
	deadline := time.Now().Add(5 * time.Second)
	for !h.gen.GoOwned("th1") {
		if time.Now().After(deadline) {
			t.Fatal("th1 never became Go-owned")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (h *ctlHarness) write(t *testing.T, frame string) {
	t.Helper()
	if err := h.client.Write(context.Background(), websocket.MessageText, []byte(frame)); err != nil {
		t.Fatal(err)
	}
}

func indexOf(evs []string, ev string) int {
	for i, e := range evs {
		if e == ev {
			return i
		}
	}
	return -1
}

// TestGoServedStopOrder: a stop for a Go turn runs stopGeneration's phases in
// Node's order, and the frames the client sent after it reach Node before the
// runner's gate opens.
func TestGoServedStopOrder(t *testing.T) {
	h := newCtlHarness(t)
	h.bridge.delay = 150 * time.Millisecond
	h.own(t)
	stop := `{"type":"stop_generation","data":{"threadId":"th1"}}`
	h.write(t, stop)
	h.write(t, stop)
	// Both holds released: the handed-back one and the served one.
	var evs []string
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		evs = h.log.snapshot()
		n := 0
		for _, e := range evs {
			if e == "release u1" {
				n++
			}
		}
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("releases: %v", evs)
		}
	}
	want := []string{"hold u1", "close u1", "abort u1", "node:broadcast thread_generating", "node:broadcast generation_stopped", "settle u1", "node:message stop_generation"}
	last := -1
	for _, w := range want {
		i := indexOf(evs, w)
		if i < 0 || i < last {
			t.Fatalf("order %v, want %v in order", evs, want)
		}
		last = i
	}
	// The served stop's gate opens last: after the second stop reached Node
	// and a fence after it came back. (The second stop's own hold, handed
	// back, is released before it is forwarded.)
	if l := len(evs); l < 2 || evs[l-1] != "release u1" || evs[l-2] != "node:fence" {
		t.Fatalf("gate release %v, want it after the hand-back and a fence", evs)
	}
	// The second stop went to Node (Node's reset): one stop served in Go.
	n := 0
	for _, e := range evs {
		if e == "node:broadcast generation_stopped" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d Go-served stops: %v", n, evs)
	}
}

// TestGoServedStopHandedBack: a turn that is not live in Node any more (it
// finished, or a newer turn took the thread) gets Node's stop, unchanged.
func TestGoServedStopHandedBack(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stopped bool
		err     error
	}{{"not-live", false, nil}, {"bridge-error", false, errors.New("boom")}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCtlHarness(t)
			h.bridge.stopped = tc.stopped
			h.bridge.closeErr = tc.err
			h.own(t)
			h.write(t, `{"type":"stop_generation","data":{"threadId":"th1"}}`)
			h.log.waitFor(t, "node:message stop_generation")
			evs := h.log.snapshot()
			if indexOf(evs, "release u1") < 0 || indexOf(evs, "release u1") > indexOf(evs, "node:message stop_generation") {
				t.Fatalf("gate not released before the hand-back: %v", evs)
			}
			if indexOf(evs, "abort u1") >= 0 || indexOf(evs, "node:broadcast thread_generating") >= 0 {
				t.Fatalf("Go acted on a stop it handed back: %v", evs)
			}
		})
	}
}

// TestGoServedStopInFinalizeWindow (lifecycle slice C): a stop whose turn
// finished in its finalize window (the stop gate waited) goes to Node, which
// resets; Go holds, closes and broadcasts nothing.
func TestGoServedStopInFinalizeWindow(t *testing.T) {
	h := newCtlHarness(t)
	h.runner.gate = map[string]string{"u1": "waited"}
	h.own(t)
	h.write(t, `{"type":"stop_generation","data":{"threadId":"th1"}}`)
	h.log.waitFor(t, "node:message stop_generation")
	evs := h.log.snapshot()
	for _, e := range []string{"hold u1", "close u1", "abort u1", "node:broadcast thread_generating"} {
		if indexOf(evs, e) >= 0 {
			t.Fatalf("Go acted on a stop in the finalize window (%s): %v", e, evs)
		}
	}
}

// TestControlsOnlyForGoTurns: a Node turn's stop, a cron stop and a
// background-resume retry go straight to Node. (B27: a plain retry of a Go
// turn is Go's supersede, TestGoExecutedSupersede.)
func TestControlsOnlyForGoTurns(t *testing.T) {
	h := newCtlHarness(t)
	send(t, h.up, envelope{Type: "__alma_go", Op: "gen", Action: "set", ThreadID: "th2"})
	h.own(t)
	h.write(t, `{"type":"stop_generation","data":{"threadId":"th2"}}`)
	h.write(t, `{"type":"stop_generation","data":{"threadId":"th1","expectedCronGeneration":{"jobId":"j"}}}`)
	h.write(t, `{"type":"generate_response","data":{"threadId":"th1","userMessage":{"role":"user","parts":[]},"retryOfMessageId":"m1","source":"background-resume"}}`)
	h.write(t, `{"type":"generate_response","data":{"threadId":"th1","userMessage":{"role":"user","parts":[]},"source":"telegram"}}`)
	deadline := time.Now().Add(5 * time.Second)
	for {
		n := 0
		for _, e := range h.log.snapshot() {
			if strings.HasPrefix(e, "node:message ") {
				n++
			}
		}
		if n == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("frames: %v", h.log.snapshot())
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, e := range h.log.snapshot() {
		if strings.HasPrefix(e, "hold ") || strings.HasPrefix(e, "steer ") {
			t.Fatalf("Go served a Node frame: %v", h.log.snapshot())
		}
	}
}

// TestGoServedSteer: a steer for a Go turn is queued in Node through the turn
// bridge; one Node's path does not fold goes to Node unchanged.
func TestGoServedSteer(t *testing.T) {
	h := newCtlHarness(t)
	h.own(t)
	h.write(t, `{"type":"steer_generation","data":{"threadId":"th1","userMessage":{"role":"user","parts":[{"type":"text","text":"also"}]},"userMessageMetadata":{"k":1}}}`)
	h.log.waitFor(t, "steer u1 steer_generation")
	h.bridge.mu.Lock()
	h.bridge.queued = false
	h.bridge.mu.Unlock()
	h.write(t, `{"type":"generate_response","data":{"threadId":"th1","userMessage":{"role":"user","parts":[]}}}`)
	h.log.waitFor(t, "node:message generate_response")
	evs := h.log.snapshot()
	if indexOf(evs, "node:message steer_generation") >= 0 {
		t.Fatalf("a queued steer reached Node's handler: %v", evs)
	}
	h.bridge.mu.Lock()
	defer h.bridge.mu.Unlock()
	if string(h.bridge.adds[0].UserMessageMetadata) != `{"k":1}` || !strings.Contains(string(h.bridge.adds[0].UserMessage), "also") {
		t.Fatalf("add = %+v", h.bridge.adds[0])
	}
}

// TestRegistryMirrorAndBridgeDown: gen ops keep the registry; the bridge
// dropping stops the Go turns.
func TestRegistryMirrorAndBridgeDown(t *testing.T) {
	h := newCtlHarness(t)
	send(t, h.up, envelope{Type: "__alma_go", Op: "gen", Action: "sync", IDs: []string{"a", "b"}})
	h.own(t)
	send(t, h.up, envelope{Type: "__alma_go", Op: "gen", Action: "delete", ThreadID: "a"})
	deadline := time.Now().Add(5 * time.Second)
	for strings.Join(h.gen.Keys(), ",") != "b,th1" {
		if time.Now().After(deadline) {
			t.Fatalf("keys = %v", h.gen.Keys())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !h.svc.Busy("b") || h.svc.Busy("a") {
		t.Fatal("Busy disagrees with the registry")
	}
	h.up.Close(websocket.StatusGoingAway, "")
	h.log.waitFor(t, "abort u1")
	if len(h.gen.Keys()) != 0 {
		t.Fatalf("keys after the bridge dropped = %v", h.gen.Keys())
	}
}

func TestControlOf(t *testing.T) {
	for frame, want := range map[string]string{
		`{"type":"stop_generation","data":{"threadId":"t"}}`:                                           "stop",
		`{"type":"stop_generation","data":{"threadId":"t","expectedCronGeneration":null}}`:             "stop",
		`{"type":"stop_generation","data":{"threadId":"t","expectedCronGeneration":{"x":1}}}`:          "cronstop",
		`{"type":"stop_generation","data":{}}`:                                                         "",
		`{"type":"steer_generation","data":{"threadId":"t","userMessage":{}}}`:                         "steer",
		`{"type":"generate_response","data":{"threadId":"t","userMessage":{},"replaceMessageId":""}}`:  "steer",
		`{"type":"generate_response","data":{"threadId":"t","userMessage":{},"replaceMessageId":"m"}}`: "",
		`{"type":"generate_response","data":{"threadId":"t"}}`:                                         "",
		`{"type":"ping"}`: "",
		`not json`:        "",
	} {
		if got, _ := controlOf([]byte(frame), ""); got != want {
			t.Errorf("controlOf(%s) = %q, want %q", frame, got, want)
		}
	}
}

// nextMessage is the next client frame Node's handler got (op "message").
func (h *ctlHarness) nextMessage(t *testing.T) envelope {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case env := <-h.node.envs:
			if env.Op == "message" {
				return env
			}
		case <-timeout:
			t.Fatal("no message reached Node")
		}
	}
}

func (h *ctlHarness) waitBusy(t *testing.T, threadID string, want bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for h.svc.Busy(threadID) != want {
		if time.Now().After(deadline) {
			t.Fatalf("Busy(%s) never became %v", threadID, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestClaimBeforeForward (B26): a send is claimed, with Go's decision, before
// it reaches Node; the thread is Busy until Node's claim_end.
func TestClaimBeforeForward(t *testing.T) {
	h := newCtlHarness(t)
	h.write(t, `{"type":"generate_response","data":{"threadId":"th1","userMessage":{"role":"user","parts":[]}}}`)
	env := h.nextMessage(t)
	if env.ClaimID == "" || env.Decision != genreg.DecisionTurn {
		t.Fatalf("claim = %q %q, want a claim deciding turn", env.ClaimID, env.Decision)
	}
	// Node has the frame and nothing is registered yet: busy all the same.
	if h.gen.Running("th1") || !h.svc.Busy("th1") {
		t.Fatal("a claimed thread must be Busy before any registry entry")
	}
	send(t, h.up, envelope{Type: "__alma_go", Op: "gen", Action: "set", ThreadID: "th1"})
	send(t, h.up, envelope{Type: "__alma_go", Op: "claim_end", ClaimID: env.ClaimID, Outcome: "turn"})
	deadline := time.Now().Add(5 * time.Second)
	for h.gen.Claimed("th1") {
		if time.Now().After(deadline) {
			t.Fatal("claim_end did not release the claim")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !h.svc.Busy("th1") {
		t.Fatal("the registry entry keeps the thread busy")
	}

	// While it runs (Node's turn): a plain send folds, a retry / an edit /
	// a regenerate supersedes; a stop takes no claim.
	cases := []struct{ frame, want string }{
		{`{"type":"generate_response","data":{"threadId":"th1","userMessage":{"role":"user","parts":[]}}}`, genreg.DecisionFold},
		{`{"type":"steer_generation","data":{"threadId":"th1","userMessage":{"role":"user","parts":[]}}}`, genreg.DecisionFold},
		{`{"type":"generate_response","data":{"threadId":"th1","retryOfMessageId":"m1"}}`, genreg.DecisionSupersede},
		{`{"type":"generate_response","data":{"threadId":"th1","userMessage":{"role":"user","parts":[]},"replaceMessageId":"m1"}}`, genreg.DecisionSupersede},
		{`{"type":"generate_response","data":{"threadId":"th1","regenerate":true}}`, genreg.DecisionSupersede},
		{`{"type":"stop_generation","data":{"threadId":"th1"}}`, ""},
		{`{"type":"generate_response","data":{}}`, ""},
	}
	for _, c := range cases {
		h.write(t, c.frame)
		env := h.nextMessage(t)
		if env.Decision != c.want || (env.ClaimID == "") != (c.want == "") {
			t.Fatalf("%s: claim %q decision %q, want %q", c.frame, env.ClaimID, env.Decision, c.want)
		}
		if env.ClaimID != "" {
			send(t, h.up, envelope{Type: "__alma_go", Op: "claim_end", ClaimID: env.ClaimID, Outcome: c.want})
		}
	}
	send(t, h.up, envelope{Type: "__alma_go", Op: "gen", Action: "delete", ThreadID: "th1"})
	h.waitBusy(t, "th1", false)
}

// TestClaimServedSteerReleased (B26): a steer Go serves for its own turn
// ends its claim in Go (Node never sees it, so no claim_end will come).
func TestClaimServedSteerReleased(t *testing.T) {
	h := newCtlHarness(t)
	h.own(t)
	h.write(t, `{"type":"generate_response","data":{"threadId":"th1","userMessage":{"role":"user","parts":[]}}}`)
	h.log.waitFor(t, "steer u1 generate_response")
	deadline := time.Now().Add(5 * time.Second)
	for h.gen.Claimed("th1") {
		if time.Now().After(deadline) {
			t.Fatal("a steer served in Go kept its claim")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestClaimsDroppedWhenBridgeDown (B26): the bridge dropping forgets claims
// (Node will never answer them).
func TestClaimsDroppedWhenBridgeDown(t *testing.T) {
	h := newCtlHarness(t)
	h.write(t, `{"type":"generate_response","data":{"threadId":"th1","userMessage":{"role":"user","parts":[]}}}`)
	h.nextMessage(t)
	h.up.Close(websocket.StatusGoingAway, "")
	h.waitBusy(t, "th1", false)
}

// TestNoClaimsWithoutControls: outside TURNS mode a send carries no claim.
func TestNoClaimsWithoutControls(t *testing.T) {
	s := &Service{}
	if cl := s.claim([]byte(`{"type":"generate_response","data":{"threadId":"th1","userMessage":{}}}`)); cl.ID != "" {
		t.Fatalf("claim %+v without controls", cl)
	}
	if s.Busy("th1") {
		t.Fatal("Busy without controls")
	}
}

func TestControlOfSupersede(t *testing.T) {
	for frame, want := range map[string]string{
		`{"type":"generate_response","data":{"threadId":"th1","retryOfMessageId":"m1"}}`:                                         "supersede",
		`{"type":"generate_response","data":{"threadId":"th1","regenerate":true}}`:                                               "supersede",
		`{"type":"steer_generation","data":{"threadId":"th1","userMessage":{"role":"user","parts":[]},"replaceMessageId":"m1"}}`: "supersede",
		`{"type":"generate_response","data":{"threadId":"th1","retryOfMessageId":"m1","source":"background-resume"}}`:            "",
		`{"type":"generate_response","data":{"threadId":"th1","regenerate":"true"}}`:                                             "",
		`{"type":"generate_response","data":{"threadId":"th1","userMessage":{"role":"user","parts":[]}}}`:                        "steer",
	} {
		if got, _ := controlOf([]byte(frame), genreg.DecisionSupersede); got != want {
			t.Errorf("controlOf(%s, supersede) = %q, want %q", frame, got, want)
		}
		// Without the supersede decision a branch is never Go's to execute.
		if got, _ := controlOf([]byte(frame), genreg.DecisionTurn); got == "supersede" {
			t.Errorf("controlOf(%s, turn) = supersede", frame)
		}
	}
}

// TestGoExecutedSupersede (B27): a retry claimed as supersede while a Go turn
// runs: Go holds the gate, Node closes the turn (supersede), Go aborts the
// runner and forwards the send with "superseded" and its claim, which stays
// until Node's claim_end. The gate opens after a fence.
func TestGoExecutedSupersede(t *testing.T) {
	h := newCtlHarness(t)
	h.own(t)
	h.write(t, `{"type":"generate_response","data":{"threadId":"th1","retryOfMessageId":"th1--a1"}}`)
	env := h.nextMessage(t)
	if env.Superseded == nil || env.Superseded.TurnID != "u1" || env.Superseded.Inflight == nil || *env.Superseded.Inflight != "th1--a1" {
		t.Fatalf("superseded = %+v", env.Superseded)
	}
	if env.ClaimID == "" || env.Decision != genreg.DecisionSupersede {
		t.Fatalf("claim %q %q", env.ClaimID, env.Decision)
	}
	h.log.waitFor(t, "release u1")
	evs := h.log.snapshot()
	want := []string{"hold u1", "close-supersede u1", "abort u1", "node:message generate_response", "node:fence", "release u1"}
	last := -1
	for _, w := range want {
		i := indexOf(evs, w)
		if i < 0 || i < last {
			t.Fatalf("order %v, want %v in order", evs, want)
		}
		last = i
	}
	if indexOf(evs, "node:broadcast thread_generating") >= 0 || indexOf(evs, "settle u1") >= 0 {
		t.Fatalf("a supersede broadcasts nothing and settles in its close: %v", evs)
	}
	if !h.gen.Claimed("th1") {
		t.Fatal("the forwarded supersede's claim waits for Node's claim_end")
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

// TestGoExecutedSupersedeHandedBack (B27): the turn is not live in Node any
// more: the gate opens and the send goes to Node unchanged (Node supersedes).
func TestGoExecutedSupersedeHandedBack(t *testing.T) {
	h := newCtlHarness(t)
	h.bridge.stopped = false
	h.own(t)
	h.write(t, `{"type":"generate_response","data":{"threadId":"th1","regenerate":true}}`)
	env := h.nextMessage(t)
	if env.Superseded != nil || env.Decision != genreg.DecisionSupersede {
		t.Fatalf("handed-back send = %+v", env)
	}
	evs := h.log.snapshot()
	if indexOf(evs, "abort u1") >= 0 || indexOf(evs, "release u1") < 0 || indexOf(evs, "release u1") > indexOf(evs, "node:message generate_response") {
		t.Fatalf("events %v", evs)
	}
}
