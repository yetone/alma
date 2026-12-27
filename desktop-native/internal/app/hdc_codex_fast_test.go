package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func codexFastCatalog() herdr.AgentLaunch {
	return herdr.ParseAgentLaunch(map[string]any{
		"models":  []any{map[string]any{"id": "gateway/b", "fastMode": true}, map[string]any{"id": "plain"}},
		"launch":  map[string]any{"model": []any{"-m", "{model}"}, "effort": []any{"-c", "model_reasoning_effort={effort}"}},
		"current": map[string]any{"model": "gateway/b", "serviceTier": "fast"},
		"efforts": []any{"low", "high"},
	})
}

func TestHdsCodexFast(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	defer a.Close()
	l := &hdsLaunch{agent: "codex", loaded: true, opts: codexFastCatalog(), effort: "low"}
	tt := ui.NewTester(func(c *ui.Context) { a.hdsLaunchPickers(c, theme.Light(), l, false) }, 620, 680)
	tt.Frame()
	if err := tt.Click("gateway/b"); err != nil {
		t.Fatalf("%v: %v", err, tt.Texts())
	}
	tt.Frame()
	if got := l.Args(); !slices.Equal(got, []string{"-c", "model_reasoning_effort=low"}) {
		t.Fatalf("untouched: %q", got)
	}
	for _, tier := range []string{"default", "fast"} {
		if err := tt.Click("Fast"); err != nil {
			t.Fatalf("%v: %v", err, tt.Texts())
		}
		tt.Frame()
		if got := l.Args(); !slices.Equal(got, []string{"-c", "model_reasoning_effort=low", "-c", "service_tier=" + tier}) {
			t.Fatalf("want %s: %q", tier, got)
		}
	}
	l.setModel("plain")
	tt.Frame()
	if l.fast != nil || slices.Contains(tt.Texts(), "Fast") || slices.Contains(l.Args(), "service_tier=fast") {
		t.Fatalf("unsupported model: %v %v", tt.Texts(), l.Args())
	}
}

func TestHdcCodexFast(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	sent := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Method string
			Params struct{ Text string }
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Method == "agent.prompt" {
			sent <- body.Params.Text
		}
		_, _ = w.Write([]byte(`{"result":{"typed":true}}`))
	}))
	defer srv.Close()
	a := New()
	defer a.Close()
	updates := make(chan func(), 8)
	a.post = func(f func()) { updates <- f }
	pane := herdr.ChatPane{ID: "p1", Agent: "codex", Cwd: "/w", AgentStatus: "idle"}
	ps := &hdcPaneSt{key: "local:p1", sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", srv.URL), Pane: pane}}
	d := a.hdcSt().draft(ps.key)
	d.picker.askFor, d.picker.askAt = "local\x00codex\x00/w", time.Now()
	d.picker.opts = codexFastCatalog()
	// Only the chat can check the switch, even when the launch config says Fast.
	for _, tc := range []struct{ tier, label string }{
		{"", "Fast · /fast"}, {"default", "Fast"}, {"priority", "Fast"},
	} {
		st := herdr.ParseAgentSettings(map[string]any{"model": "b", "effort": "high", "serviceTier": tc.tier})
		tt := ui.NewTester(func(c *ui.Context) {
			a.hdcModelPickers(c, theme.Light(), ps, d, pane, st, nil, nil, func(string) {})
		}, 620, 680)
		tt.Frame()
		if err := tt.Click("b"); err != nil {
			t.Fatalf("%v: %v", err, tt.Texts())
		}
		tt.Frame()
		if got := slices.Contains(tt.Texts(), "reasoning-fast"); got != (tc.tier != "") {
			t.Fatalf("tier %q, switch visible: %t, %v", tc.tier, got, tt.Texts())
		}
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("%v: %v", err, tt.Texts())
		}
		select {
		case fn := <-updates:
			fn()
		case <-time.After(3 * time.Second):
			t.Fatal("Fast was not sent")
		}
		if len(sent) != 1 || <-sent != "/fast" || st.ServiceTier != tc.tier || st.Model != "b" || st.Effort != "high" {
			t.Fatal("one toggle, no speculative session changes")
		}
	}
}
