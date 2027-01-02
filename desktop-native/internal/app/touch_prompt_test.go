package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The test owns the prompt on screen. A real answer still has to confirm
// it against the fake pane. There is no connection to a user's terminal.
func touchPromptRig(t *testing.T, prompt *herdr.PendingPrompt, screen string, width, height int) (*App, *hdcPaneSt, *ui.Tester, <-chan []string) {
	t.Helper()
	sent := make(chan []string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string
			Params struct{ Keys []string }
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if req.Method == "pane.read" {
			_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"read": map[string]string{"text": screen}}})
			return
		}
		sent <- req.Params.Keys
		_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]bool{"ok": true}})
	}))
	t.Cleanup(srv.Close)
	a := pickerTestApp(t)
	a.post = func(func()) {} // No background screen updates during simulated gestures.
	ps := &hdcPaneSt{
		sel:     &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", srv.URL), Pane: herdr.ChatPane{ID: "test", Agent: "claude", AgentStatus: "blocked"}},
		prompt:  hdcPromptSt{mounted: true, gen: 1, prompt: prompt},
		effects: map[string]*hdcEffect{"prompt-read": {dep: "test|blocked|1"}, "prompt-watch": {dep: "test|1"}},
		chatH:   float32(height),
	}
	t.Cleanup(ps.stopEffects)
	tt := ui.NewTester(func(c *ui.Context) {
		p := theme.Light()
		ui.Column(c).Fill().Padding(8).Background(p.Background).Children(func() {
			a.hdcPromptBanner(c, p, ps, func() {})
		})
	}, width, height)
	tt.SetRendering(false)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	return a, ps, tt, sent
}

func TestTouchPromptScrollAndKeyboard(t *testing.T) {
	q := "Choose an option"
	p := &herdr.PendingPrompt{Question: &q, Cancel: true}
	for i := 1; i <= 14; i++ {
		p.Options = append(p.Options, herdr.PromptOption{Number: itoa(i), Label: "Option " + itoa(i), Selected: i == 1})
	}
	a, ps, tt, sent := touchPromptRig(t, p, "", 320, 510)
	pickerTarget(t, tt, i18n.T("herdr.prompt.cancel", "Cancel (Esc)"))
	pickerTarget(t, tt, i18n.T("herdr.pane.showScreen", "Show terminal"))
	first := pickerTarget(t, tt, "Option 1")
	second := pickerTarget(t, tt, "Option 2")
	if first.H < 52 || first.W < 275 || second.Y-first.Y-first.H < 7.9 {
		t.Fatalf("undersized or crowded prompt choices: %v %v", first, second)
	}
	x, y := second.X+24, second.Y+22
	tt.TouchBegin(x, y)
	for range 5 {
		tt.Advance(20 * time.Millisecond)
		y -= 20
		tt.TouchMove(x, y)
	}
	tt.TouchEnd(x, y)
	tt.Frame()
	after := pickerTarget(t, tt, "Option 2")
	if after.Y > second.Y-35 || ps.prompt.answerSeq != 0 || len(sent) != 0 || hdcPromptKbRow(&ps.prompt) != 0 {
		t.Fatalf("scroll changed the answer or did not move: before=%v after=%v answers=%d", second, after, ps.prompt.answerSeq)
	}
	tt.Advance(time.Second)
	for range 13 {
		if !a.hdcPromptKey(ps, ui.KeyDown) {
			t.Fatal("keyboard navigation lost")
		}
		tt.Frame()
	}
	end := pickerTarget(t, tt, "Option 14")
	if end.Y < 8 || end.Y+end.H > 355 || hdcPromptKbRow(&ps.prompt) != 13 || ps.prompt.answerSeq != 0 {
		t.Fatalf("keyboard could not reveal the last row: %v", end)
	}
}

func TestTouchPromptCancelAndQueuedPermission(t *testing.T) {
	screen := testQueuedPermissionScreen("1 of 2", "Review task", "echo sample-A")
	next := testQueuedPermissionScreen("2 of 2", "Review task", "echo sample-B")
	p := herdr.ParsePrompt(screen)
	if p == nil {
		t.Fatal("permission not parsed")
	}
	_, ps, tt, sent := touchPromptRig(t, p, screen, 430, 830)
	pickerTarget(t, tt, i18n.T("common.copy", "Copy"))
	yes := pickerTarget(t, tt, "Yes")
	no := pickerTarget(t, tt, "No")
	if no.Y-yes.Y-yes.H < 7.9 {
		t.Fatalf("permissions touch: %v %v", yes, no)
	}
	x, y := yes.X+15, yes.Y+20
	tt.TouchBegin(x, y)
	tt.TouchCancel()
	tt.TouchBegin(x, y)
	tt.TouchMove(x+30, y)
	tt.TouchEnd(x, y)
	tt.TouchBegin(x, y)
	ps.prompt.prompt = herdr.ParsePrompt(next)
	tt.Frame()
	tt.TouchEnd(x, y)
	if ps.prompt.answerSeq != 0 || len(sent) != 0 {
		t.Fatal("cancel, round-trip swipe or change to another permission sent an answer")
	}
	// A deliberate tap on No still takes the original confirmation path.
	ps.prompt.prompt = p
	tt.Frame()
	no = pickerTarget(t, tt, "No")
	pickerTap(tt, no.X+no.W-10, no.Y+no.H/2)
	select {
	case got := <-sent:
		if !slices.Equal(got, []string{"down", "enter"}) {
			t.Fatalf("unexpected answer %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("intentional rejection did not reach the test pane")
	}
}

func TestTouchPromptControls(t *testing.T) {
	q := "Pick settings"
	cmd := strings.Repeat("echo example\n", 22)
	p := &herdr.PendingPrompt{Question: &q, Cancel: true, Context: &herdr.PromptContext{Command: &cmd}, Options: []herdr.PromptOption{
		{Number: "1", Label: "Mode", Value: "Extended reasoning", Cycles: true},
		{Number: "2", Label: "Type something"},
	}}
	_, ps, tt, sent := touchPromptRig(t, p, "", 280, 550)
	fold := pickerTarget(t, tt, strings.ReplaceAll(i18n.T("herdr.prompt.showAll", "Show all {{count}} lines"), "{{count}}", "23"))
	if fold.W < 48 || fold.H < 48 {
		t.Fatalf("fold too small: %v", fold)
	}
	// With a short context, the setting, both arrows and text entry fit.
	ps.prompt.prompt = &herdr.PendingPrompt{Question: &q, Options: p.Options}
	tt.Frame()
	name := pickerTarget(t, tt, "Mode")
	prev, next := pickerTarget(t, tt, "left"), pickerTarget(t, tt, "right")
	if name.X+name.W > prev.X || prev.X+prev.W+5 > next.X || next.X+next.W > 280 {
		t.Fatalf("field buttons overlap: %v %v %v", name, prev, next)
	}
	input := pickerTarget(t, tt, "Type something")
	pickerTap(tt, input.X+8, input.Y+10)
	if ps.prompt.editing != "2" || len(sent) != 0 {
		t.Fatal("free text must open for editing without sending")
	}
}
