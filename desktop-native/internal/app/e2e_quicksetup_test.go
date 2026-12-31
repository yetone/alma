//go:build e2e

package app

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestE2EQuickSetup is a new user's first minutes: the intro can be
// skipped at once, the home screen offers to connect a model in one step,
// a failed key leaves no provider behind, and a provider found on this
// computer ("Use") is ready to chat with — models on, default picked —
// without opening Settings.
func TestE2EQuickSetup(t *testing.T) {
	base := os.Getenv("ALMA_E2E_URL")
	if base == "" {
		t.Skip("ALMA_E2E_URL not set")
	}
	llm := fakeLLM(t)
	// Magpie's gateway, pointed at the fake LLM.
	for i := range provPredefined {
		if provPredefined[i].id == "magpie" {
			old := provPredefined[i].baseURL
			provPredefined[i].baseURL = llm
			defer func() { provPredefined[i].baseURL = old }()
		}
	}

	// What the card finds on this computer. Set on the card itself, it was
	// overwritten when the real look's answer came late through the pump.
	look := frQsProbe
	frQsProbe = func() []string { return []string{"magpie"} }
	defer func() { frQsProbe = look }()

	p := &pump{ch: make(chan func(), 4096)}
	a := New()
	a.post = p.post
	tt := ui.NewTester(a.View, 1280, 820)
	tt.SetScale(2)
	a.Connect(base)
	defer a.Close()
	// Everything posted runs before the next frame, as in the app. One update
	// a frame, at up to a second a frame on a busy Mac, left the reply queued
	// long after the server had sent it.
	drain := func() {
		for {
			select {
			case fn := <-p.ch:
				fn()
			default:
				return
			}
		}
	}
	until := func(what string, d time.Duration, cond func() bool) {
		t.Helper()
		start, frames := time.Now(), 0
		for drain(); !cond(); drain() {
			if time.Since(start) > d {
				t.Fatalf("timed out waiting for %s after %d frames", what, frames)
			}
			tt.Frame()
			frames++
			time.Sleep(2 * time.Millisecond)
		}
	}
	settle := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
			drain()
			tt.Advance(8 * time.Millisecond)
			tt.Frame()
		}
	}
	until("connect", 20*time.Second, func() bool { return a.connected && a.threadsReady && a.settingsTree != nil })

	// The intro: Skip is there on the audio check, and Start Now within ~6s.
	onbAsksSound(t, true)
	a.cvShowOnboarding()
	settle(300 * time.Millisecond)
	shot(t, tt, "qs-1-audio-check")
	if !tt.HasText("Skip") {
		t.Fatalf("no Skip on the audio check: %v", tt.Texts())
	}
	if err := tt.Click("Continue Silently"); err != nil {
		t.Fatal(err)
	}
	// The intro's clock is the tester's: step it 6s, frame by frame.
	for end := tt.Now().Add(6 * time.Second); tt.Now().Before(end); {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	shot(t, tt, "qs-2-intro-6s")
	if o := a.cvApp().onb; !o.button {
		t.Fatalf("Start Now not shown 6.5s after the choice")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if o := a.cvApp().onb; o.visible && !o.exiting {
		t.Fatal("Esc did not start leaving the intro")
	}
	for end := tt.Now().Add(1500 * time.Millisecond); tt.Now().Before(end); {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if a.cvApp().onb.visible {
		t.Fatal("the intro was still up 1.5s after Esc")
	}

	// The home card, no provider yet.
	a.navigate("")
	until("no providers", 10*time.Second, func() bool { return a.cv.provNone })
	until("the look's answer", 30*time.Second, func() bool { return slices.Contains(a.cv.qs.found, "magpie") })
	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		settle(800 * time.Millisecond)
		name := "light"
		if dark {
			name = "dark"
		}
		shot(t, tt, "qs-3-card-"+name)
	}
	tt.SetDark(false)
	if !tt.HasText("Connect a model to start chatting") {
		t.Fatalf("no setup card: %v", tt.Texts())
	}

	// A key the provider refuses: an error, and nothing left behind.
	a.cv.qs.key = "sk-ant-not-a-real-key"
	settle(300 * time.Millisecond)
	shot(t, tt, "qs-4-key-guessed")
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	until("bad key refused", 60*time.Second, func() bool { return a.cv.qs.busy == "" && a.cv.qs.err != "" })
	settle(300 * time.Millisecond)
	shot(t, tt, "qs-5-key-refused")
	if ps, err := a.client.Providers(a.ctx); err != nil || len(ps) != 0 {
		t.Fatalf("a refused key left providers behind: %v %v", ps, err)
	}

	// Use: Magpie (the fake) connects, models on, default set.
	a.cv.qs.key, a.cv.qs.err = "", ""
	settle(200 * time.Millisecond)
	if err := tt.Click("Use"); err != nil {
		t.Fatal(err)
	}
	until("connected", 30*time.Second, func() bool { return len(a.models) > 0 && !a.cv.provNone })
	if a.defaultModel != "magpie:fake-1" {
		t.Fatalf("default model %q, want magpie:fake-1", a.defaultModel)
	}
	settle(800 * time.Millisecond)
	shot(t, tt, "qs-6-ready")
	if tt.HasText("Connect a model to start chatting") {
		t.Fatal("the setup card stayed after connecting")
	}

	// And the first message gets an answer.
	a.send("hello")
	until("reply", 30*time.Second, func() bool {
		ts := a.states[a.current]
		if a.current == "" || ts == nil || ts.data == nil || len(ts.data.Messages) < 2 {
			return false
		}
		m := ts.data.Messages[len(ts.data.Messages)-1]
		return m.Role() == "assistant" && strings.TrimSpace(messageText(&m)) != "" && !a.generating[a.current]
	})
	settle(800 * time.Millisecond)
	shot(t, tt, "qs-7-first-reply")
}
