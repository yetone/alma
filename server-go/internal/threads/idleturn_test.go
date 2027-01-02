package threads

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// idleRig is newLocalHubRig with Go's entry able to take a send: the plugin
// gate answers "no plugin" and UserSave writes the row (broadcast).
func idleRig(t *testing.T, build IdleBuildFunc) *localHubRig {
	r := newLocalHubRig(t)
	db := r.svc.ctl.DB()
	if _, err := db.Exec(`CREATE TABLE providers (id TEXT PRIMARY KEY, type TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO providers VALUES ('p1', 'openai')`); err != nil {
		t.Fatal(err)
	}
	r.svc.ctl.PluginGate = func(context.Context, string) bool { return false }
	var n int
	var mu sync.Mutex
	r.svc.UserSave = func(ctx context.Context, in *jsonx.Object, push func(context.Context, string, any) error, committed func(string, string, string)) *jsonx.Object {
		mu.Lock()
		n++
		id := in.Val("threadId").(string) + "--user-" + string(rune('0'+n))
		mu.Unlock()
		out := jsonx.NewObject()
		out.Set("ok", true)
		out.Set("id", id)
		out.Set("broadcast", true)
		return out
	}
	r.svc.IdleBuild = build
	return r
}

func idleSendFrame(thread string) []byte {
	return []byte(`{"type":"generate_response","data":{"threadId":"` + thread + `","model":"p1:m1","userMessage":{"role":"user","parts":[{"type":"text","text":"hi"}]}}}`)
}

// TestIdleTurnRunsWithoutNode (G7 (d) step 7): a plain send while Node never
// came up is entered in Go and its turn started by the builder's run, on
// the generation Go reserved; Node is never asked for. A frame the client
// sends while the turn is prepared waits and is handled after.
func TestIdleTurnRunsWithoutNode(t *testing.T) {
	type built struct {
		in  IdleSend
		ran chan struct{}
	}
	calls := make(chan built, 4)
	release := make(chan struct{})
	r := idleRig(t, func(ctx context.Context, in IdleSend) (string, func(), func(), string) {
		b := built{in: in, ran: make(chan struct{})}
		calls <- b
		<-release
		return "turn-" + in.ThreadID, func() { close(b.ran) }, nil, ""
	})
	c := r.dial()
	read(t, c) // Go's snapshot
	ctx := context.Background()
	if err := c.Write(ctx, websocket.MessageText, idleSendFrame("th9")); err != nil {
		t.Fatal(err)
	}
	var b built
	select {
	case b = <-calls:
	case <-time.After(5 * time.Second):
		t.Fatal("the builder was never called")
	}
	if b.in.ThreadID != "th9" || b.in.RowID != "th9--user-1" || b.in.ClaimID == "" {
		t.Fatalf("build input %+v", b.in)
	}
	// While the build runs, the client's next frame waits behind it.
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"ping"}`)); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case <-b.ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never started")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if id, ok := r.svc.ctl.Gen.GoTurn("th9"); ok && id == "turn-th9" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the generation is not the Go turn's")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// The client's frames are its read goroutine's again: a second send on
	// another thread is the driver's too.
	if err := c.Write(ctx, websocket.MessageText, idleSendFrame("th8")); err != nil {
		t.Fatal(err)
	}
	select {
	case b2 := <-calls:
		if b2.in.ThreadID != "th8" {
			t.Fatalf("second build %+v", b2.in)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second send never reached the builder: the frames stayed held")
	}
	if d := r.demanded.Load(); d != nil {
		t.Fatalf("Node asked for: %v", d)
	}
	if strings.Contains(strings.Join(r.log.snapshot(), "\n"), "node:message") {
		t.Fatalf("a frame reached Node: %v", r.log.snapshot())
	}
}

// TestIdleTurnFallsBackToNode: a send the builder gives back reaches Node
// once, with the claim, the generation and the user row Go wrote, as a
// forwarded send would have.
func TestIdleTurnFallsBackToNode(t *testing.T) {
	dropped := make(chan struct{})
	r := idleRig(t, func(ctx context.Context, in IdleSend) (string, func(), func(), string) {
		return "", nil, func() { close(dropped) }, "MCP tool x__y: test fallback"
	})
	c := r.dial()
	read(t, c)
	if err := c.Write(context.Background(), websocket.MessageText, idleSendFrame("th9")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-dropped:
	case <-time.After(5 * time.Second):
		t.Fatal("drop was not called")
	}
	// Node comes up for the handover (a bridge up before the send would
	// have ended Go's hub: no idle driver then).
	r.ready()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case env := <-r.node.envs:
			if env.Op != "message" {
				continue
			}
			if env.ClaimID == "" || env.Gid == 0 || env.Entered == nil || env.Entered.ID != "th9--user-1" || env.Plugins == nil || *env.Plugins {
				t.Fatalf("forwarded envelope %+v (entered %+v)", env, env.Entered)
			}
			// G352: the wake names the step, not the builder's words.
			if d, _ := r.demanded.Load().(string); d != "ws /ws/threads generate_response (given back: builder)" {
				t.Fatalf("demand reason %q", d)
			}
			// Once: no second copy of the frame from the queue.
			select {
			case e2 := <-r.node.envs:
				for e2.Op != "message" {
					select {
					case e2 = <-r.node.envs:
					case <-time.After(300 * time.Millisecond):
						return
					}
				}
				t.Fatalf("the send reached Node twice: %+v", e2)
			case <-time.After(300 * time.Millisecond):
			}
			return
		case <-deadline:
			t.Fatalf("the send never reached Node: %v", r.log.snapshot())
		}
	}
}

// TestStartTurnFallbackWakesNode: a turn Go started itself (a thread send,
// a goal, a loop) while Node slept, which the builder gives back (an ACP
// provider's), wakes Node and reaches it once the bridge is up; it used to
// meet no upstream and be dropped with its claim (Discord: oneideals).
func TestStartTurnFallbackWakesNode(t *testing.T) {
	dropped := make(chan struct{})
	r := idleRig(t, func(ctx context.Context, in IdleSend) (string, func(), func(), string) {
		return "", nil, func() { close(dropped) }, "test fallback"
	})
	r.svc.InheritedTurnSettings = func(threadID string, frame []byte) *jsonx.Object {
		settings := jsonx.NewObject()
		settings.Set("threadId", threadID)
		settings.Set("toolKeys", []any{"__auto__"})
		settings.Set("enabledMCPServerIds", []any{})
		return settings
	}
	frame := idleSendFrame("th7")
	claim, sent, busy := r.svc.StartTurn("th7", frame)
	if !sent || busy || claim == "" {
		t.Fatalf("StartTurn = %q, %v, %v", claim, sent, busy)
	}
	select {
	case <-dropped:
	case <-time.After(5 * time.Second):
		t.Fatal("drop was not called")
	}
	deadline := time.After(5 * time.Second)
	for r.demanded.Load() == nil {
		select {
		case <-deadline:
			t.Fatal("Node was not woken")
		case <-time.After(10 * time.Millisecond):
		}
	}
	// Node takes a moment to come up after the wake.
	time.Sleep(200 * time.Millisecond)
	r.ready()
	deadline = time.After(5 * time.Second)
	for {
		select {
		case env := <-r.node.envs:
			if env.Op != "message" {
				continue
			}
			if env.Payload != string(frame) || string(env.TurnSettings) != `{"threadId":"th7","toolKeys":["__auto__"],"enabledMCPServerIds":[]}` {
				t.Fatalf("original payload and inherited settings must stay separate: %+v", env)
			}
			if env.ClaimID != claim || env.Gid == 0 || env.Entered == nil || env.Entered.ID != "th7--user-1" {
				t.Fatalf("forwarded envelope %+v (entered %+v)", env, env.Entered)
			}
			return
		case <-deadline:
			t.Fatalf("the send never reached Node: %v", r.log.snapshot())
		}
	}
}

func TestClaimEndAppliesInteractiveSelectionBeforeRelease(t *testing.T) {
	g := &genreg.Registry{}
	s := &Service{ctl: &Controls{Gen: g}}
	var seen []string
	s.OnInteractiveTurnSettings = func(id string, raw json.RawMessage) {
		seen = append(seen, id+":"+string(raw))
	}
	g.Claim("target", "wrong-thread", genreg.DecisionTurn)
	s.onUpstream([]byte(`{"type":"__alma_go","op":"claim_end","claimId":"wrong-thread","threadId":"other","interactiveTurnSettings":{"settings":{"toolKeys":[]}}}`))
	if len(seen) != 0 {
		t.Fatalf("a mismatched thread updated settings: %v", seen)
	}
	g.Claim("target", "active", genreg.DecisionTurn)
	g.OnChange = func() {
		if len(seen) != 1 {
			t.Fatalf("selection was not applied before release: %v", seen)
		}
	}
	done := []byte(`{"type":"__alma_go","op":"claim_end","claimId":"active","threadId":"target","interactiveTurnSettings":{"settings":{"toolKeys":[]}}}`)
	s.onUpstream(done)
	s.onUpstream(done) // A repeated end no longer owns the claim.
	if g.Claimed("target") || len(seen) != 1 || seen[0] != `target:{"settings":{"toolKeys":[]}}` {
		t.Fatalf("claim or interactive settings not settled exactly once: %v", seen)
	}
}
