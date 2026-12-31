//go:build e2e

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
)

// TestE2EUx30Redirect: a message sent while a call waits for approval
// declines the call and goes in; the turn ends instead of hanging on the
// card.
func TestE2EUx30Redirect(t *testing.T) {
	a, p, tt, _ := msgE2EStart(t, msgGapSeed)
	defer a.Close()
	a.msgUI = msgUIState{}
	a.newChat()
	tt.Advance(100 * time.Millisecond)
	a.send("Clean the build output")
	p.until(t, "thread", 10*time.Second, tt, func() bool { return a.current != "" })
	id := a.current
	p.until(t, "approval", 20*time.Second, tt, func() bool { return len(a.ux30Waiting(id)) > 0 })
	tt.Advance(300 * time.Millisecond)
	if a.ux30Placeholder("x", false) == "x" || !tt.HasText("Needs your OK") {
		t.Fatalf("no redirect placeholder: %v", tt.Texts())
	}
	shot(t, tt, "ux30-redirect-hint")
	a.send("Use make clean instead")
	p.until(t, "declined", 20*time.Second, tt, func() bool { return len(a.ux30Waiting(id)) == 0 })
	p.until(t, "turn ends", 30*time.Second, tt, func() bool { return !a.generating[id] })
	ts := a.states[id]
	found := false
	for i := range ts.data.Messages {
		if m := &ts.data.Messages[i]; m.Role() == "user" && strings.Contains(messageText(m), "make clean") {
			found = true
		}
	}
	if !found {
		t.Fatal("the redirect message is not in the thread")
	}
	tt.Advance(500 * time.Millisecond)
	shot(t, tt, "ux30-redirect-done")
}

// TestE2EUx31ApprovalNotify: a call held for approval in a thread left
// behind raises a card; Allow on it lets the turn finish.
func TestE2EUx31ApprovalNotify(t *testing.T) {
	chime, speak, use := qwNtChime, qwNtSpeak, hdnUseSystem
	qwNtChime, qwNtSpeak = func() {}, func(*App, string) {}
	hdnUseSystem = func() bool { return false }
	qwNt, ux31Cards = qwNtManager{}, map[ux31CardKey]string{}
	t.Cleanup(func() {
		qwNtChime, qwNtSpeak, hdnUseSystem = chime, speak, use
		qwNt, ux31Cards = qwNtManager{}, map[ux31CardKey]string{}
	})
	a, p, tt, _ := msgE2EStart(t, msgGapSeed)
	defer a.Close()
	a.msgUI = msgUIState{}
	a.newChat()
	tt.Advance(100 * time.Millisecond)
	a.send("Clean the build output")
	p.until(t, "thread", 10*time.Second, tt, func() bool { return a.current != "" })
	id := a.current
	a.newChat() // leave it
	p.until(t, "card", 20*time.Second, tt, func() bool { return len(ux31Cards) > 0 })
	it := qwNtTop()
	if it == nil || len(it.n.Actions) != 2 {
		t.Fatalf("card %+v", it)
	}
	t.Logf("card: %q / %q / %q", it.n.Title, it.n.Subtitle, it.n.Message)
	w, h := qwNtWindowSize(mygo.Rectangle{})
	ct := ui.NewTester(func(c *ui.Context) { a.qwNtItemView(c, it) }, w, h)
	ct.Frame()
	ct.Advance(time.Second)
	shot(t, ct, "ux31-card")
	it.n.OnAction("allow")
	p.until(t, "allowed", 20*time.Second, tt, func() bool { return len(a.ux30Waiting(id)) == 0 })
	p.until(t, "turn ends", 30*time.Second, tt, func() bool { return !a.generating[id] })
	p.until(t, "card gone", 5*time.Second, tt, func() bool { return len(ux31Cards) == 0 })
}

// TestE2EUx31QuestionNotify: a question asked in a thread left behind
// raises a card with the question; it goes once the question is answered
// or dismissed.
func TestE2EUx31QuestionNotify(t *testing.T) {
	chime, speak, use := qwNtChime, qwNtSpeak, hdnUseSystem
	qwNtChime, qwNtSpeak = func() {}, func(*App, string) {}
	hdnUseSystem = func() bool { return false }
	qwNt, ux31Cards = qwNtManager{}, map[ux31CardKey]string{}
	t.Cleanup(func() {
		qwNtChime, qwNtSpeak, hdnUseSystem = chime, speak, use
		qwNt, ux31Cards = qwNtManager{}, map[ux31CardKey]string{}
	})
	a, p, tt, _ := msgE2EStart(t, msgGapSeed)
	defer a.Close()
	a.msgUI = msgUIState{}
	a.newChat()
	tt.Advance(100 * time.Millisecond)
	a.send("Plan the dashboard")
	p.until(t, "thread", 10*time.Second, tt, func() bool { return a.current != "" })
	id := a.current
	a.newChat()
	p.until(t, "card", 20*time.Second, tt, func() bool { return len(ux31Cards) > 0 })
	it := qwNtTop()
	if it == nil || it.n.Message == "" || it.n.Subtitle != "Waiting for your answer" {
		t.Fatalf("card %+v", it)
	}
	t.Logf("card: %q / %q / %q", it.n.Title, it.n.Subtitle, it.n.Message)
	w, h := qwNtWindowSize(mygo.Rectangle{})
	ct := ui.NewTester(func(c *ui.Context) { a.qwNtItemView(c, it) }, w, h)
	ct.Frame()
	ct.Advance(time.Second)
	shot(t, ct, "ux31-question")
	var q *api.QuestionRequest
	for i := range a.msgPend.questions {
		if a.msgPend.questions[i].ThreadID == id {
			q = &a.msgPend.questions[i]
		}
	}
	if q == nil {
		t.Fatal("no pending question")
	}
	a.msgRespondQuestion(q, "decline", nil)
	p.until(t, "card gone", 20*time.Second, tt, func() bool { return len(ux31Cards) == 0 })
}

// TestE2EUx30TypingGuard: the user is typing when the approval shows up;
// the Enter that ends their sentence sends it without declining the call
// they never saw.
func TestE2EUx30TypingGuard(t *testing.T) {
	a, p, tt, _ := msgE2EStart(t, msgGapSeed)
	defer a.Close()
	a.msgUI = msgUIState{}
	a.newChat()
	tt.Advance(100 * time.Millisecond)
	a.send("Clean the build output")
	p.until(t, "thread", 10*time.Second, tt, func() bool { return a.current != "" })
	id := a.current
	tt.Frame()
	// The guard's clock moves with the keys, 200ms a key: a loaded
	// machine's software-rendered frames take over a second each, which
	// would read as the user pausing.
	clock := time.Now()
	ux30Now = func() time.Time { return clock }
	defer func() { ux30Now = time.Now }()
	// Keys go in a few times a second, each with its frame; between them
	// the pump only takes the server's events, which a frame per tick
	// would starve.
	last := time.Time{}
	p.until(t, "approval while typing", 20*time.Second, nil, func() bool {
		if len(a.ux30Waiting(id)) > 0 {
			return true
		}
		if time.Since(last) > 300*time.Millisecond {
			tt.Type("a")
			tt.Frame()
			clock = clock.Add(200 * time.Millisecond)
			last = time.Now()
		}
		return false
	})
	tt.Frame()
	if w := a.ux30Waiting(id); len(w) == 0 || !a.ux30Held(w[0].RequestID) {
		t.Fatalf("not held: n=%d focused=%v since=%v held=%v seen=%v", len(w), a.ux30G.focused, time.Since(a.ux30G.typed), a.ux30G.held, a.ux30G.seen)
	}
	tt.Type(" thanks")
	clock = clock.Add(200 * time.Millisecond)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	// Steered while the turn is blocked: it leaves the composer and goes
	// in once the turn moves on.
	p.until(t, "sent", 10*time.Second, tt, func() bool { return a.draft[id] == "" })
	clock = clock.Add(2 * time.Second) // past the idle window: no key held it
	deadline := time.Now().Add(1500 * time.Millisecond)
	p.until(t, "a beat", 3*time.Second, tt, func() bool { return time.Now().After(deadline) })
	w := a.ux30Waiting(id)
	if len(w) == 0 {
		t.Fatal("the send declined an approval that arrived mid-sentence")
	}
	a.msgRespondApproval(&w[0], api.ApprovalResponse{Action: "deny"})
	p.until(t, "turn ends", 30*time.Second, tt, func() bool { return !a.generating[id] })
	p.until(t, "message in", 10*time.Second, tt, func() bool {
		for i := range a.states[id].data.Messages {
			if m := &a.states[id].data.Messages[i]; m.Role() == "user" && strings.Contains(messageText(m), "thanks") {
				return true
			}
		}
		return false
	})
}
