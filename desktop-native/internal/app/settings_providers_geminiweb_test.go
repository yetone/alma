package app

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

var geminiWebShotDir = os.Getenv("ALMA_GEMINI_WEB_SHOT_DIR")

func gwTestProviderRow() api.ProvConfig {
	return api.ProvConfig{
		ID:      "gemini-web",
		Name:    "Gemini Web (Browser)",
		Type:    "gemini-web",
		Enabled: true,
		Models: []string{
			"gemini-web-carbon", "gemini-web-neon", "gemini-web-helium",
			"gemini-web-task-carbon", "gemini-web-task-neon",
		},
	}
}

func gwSampleStatus() *api.GeminiWebStatus {
	s := &api.GeminiWebStatus{
		Transport:      "auto",
		AutoMention:    "Alma",
		AutoApproveMcp: true,
		Connected:      true,
		ActiveDriver:   "chrome-relay",
	}
	s.ChromeRelay.Connected = true
	s.MagpieBrowser.Connected = true
	s.MagpieBrowser.Browsers = []api.GeminiWebBrowserItem{
		{ID: "b1", Label: "Comet 158 (Work)", Default: true},
		{ID: "b2", Label: "Comet 158 (Personal)", Default: false},
	}
	return s
}

func gwSaveShot(t *testing.T, tt *ui.Tester, name string) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, tt.Image()); err != nil {
		t.Fatal(err)
	}
	if b.Len() < 50_000 {
		t.Fatalf("screenshot %s too small: %d bytes", name, b.Len())
	}
	if geminiWebShotDir == "" {
		t.Logf("screenshot encoded in memory (%d bytes); set ALMA_GEMINI_WEB_SHOT_DIR to write", b.Len())
		return ""
	}
	if err := os.MkdirAll(geminiWebShotDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(geminiWebShotDir, name)
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("screenshot saved: %s (%d bytes)", path, b.Len())
	return path
}

func TestGeminiWebProviderSettings(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)

	var statusCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/gemini-web/status" {
			statusCalls.Add(1)
			b, _ := json.Marshal(gwSampleStatus())
			w.Write(b)
			return
		}
		if r.URL.Path == "/api/models" {
			w.Write([]byte(`{"data":[{"providerId":"gemini-web","providerName":"Gemini Web (Browser)","providerType":"gemini-web","id":"gemini-web-task-carbon","name":"Gemini Carbon · Task (Web)","capabilities":{"functionCalling":true,"reasoning":true}}]}`))
			return
		}
		if r.URL.Path == "/api/providers" {
			b, _ := json.Marshal([]api.ProvConfig{gwTestProviderRow()})
			w.Write(b)
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	a.post = func(fn func()) { fn() }
	a.client = api.NewClient(srv.URL)
	a.settingsTree = map[string]any{}
	a.showSettings("providers", "")
	a.sw.tab = "providers"

	st := a.provState()
	st.active = "gemini-web"
	st.activeInit = true
	row := gwTestProviderRow()
	st.list = []api.ProvConfig{row}
	st.loaded = true
	st.testRes["gemini-web"] = &provTestRes{success: true, latency: 38, model: "gemini-web-carbon"}

	var patched []map[string]any
	cfg := a.gwState()
	cfg.testOverride = true
	cfg.st = gwSampleStatus()
	cfg.autoApprove = true
	cfg.autoApproveSet = true
	cfg.onPatch = func(m map[string]any) { patched = append(patched, m) }

	tt := ui.NewTester(a.SettingsView, 1240, 1280)
	tt.SetScale(2)
	for i := 0; i < 20; i++ {
		st.active = "gemini-web"
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	bgdSettle(tt)
	st.active = "gemini-web"
	tt.Frame()

	if !tt.HasText("Gemini Web (Browser)") {
		t.Fatalf("provider card not rendered: %q", tt.Texts())
	}
	for _, want := range []string{"Alma Browser Extension", "Magpie Browser", "Refresh", "Auto-attach @Connector", "Auto-approve MCP tool calls", "Gemini Carbon · Task (Web)"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in settings view: %q", want, tt.Texts())
		}
	}

	// Interaction: clicking the Magpie Browser transport pill patches config.
	rects := tt.FindAll("Magpie Browser")
	clicked := false
	for i := len(rects) - 1; i >= 0 && !clicked; i-- {
		r := rects[i]
		tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		for k := 0; k < 4; k++ {
			tt.Frame()
			tt.Advance(32 * time.Millisecond)
		}
		if len(patched) > 0 {
			clicked = true
		}
	}
	for i := 0; i < 8; i++ {
		st.active = "gemini-web"
		tt.Advance(32 * time.Millisecond)
		tt.Frame()
	}
	foundPatch := false
	for _, p := range patched {
		if p["transport"] == "magpie-browser" {
			foundPatch = true
		}
	}
	if !foundPatch {
		t.Fatalf("transport click did not call gwPatchConfig, got %v", patched)
	}

	// Click b2 browser profile pill and verify magpieBrowserId patch.
	patched = nil
	bpRects := tt.FindAll("b2 · Comet 158 (Personal)")
	bpClicked := false
	for i := len(bpRects) - 1; i >= 0 && !bpClicked; i-- {
		r := bpRects[i]
		tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		for k := 0; k < 4; k++ {
			tt.Frame()
			tt.Advance(32 * time.Millisecond)
		}
		for _, p := range patched {
			if p["magpieBrowserId"] == "b2" {
				bpClicked = true
			}
		}
	}
	if !bpClicked {
		t.Fatalf("browser profile b2 click did not patch magpieBrowserId, got %v", patched)
	}

	// Click the Refresh pill and verify it forces a fresh status fetch.
	cfg.testOverride = false
	cfg.autoApproveSet = true
	before := statusCalls.Load()
	refRects := tt.FindAll("Refresh")
	if len(refRects) == 0 {
		t.Fatal("Refresh pill not rendered")
	}
	r := refRects[len(refRects)-1]
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	for k := 0; k < 25; k++ {
		tt.Frame()
		tt.Advance(16 * time.Millisecond)
	}
	if statusCalls.Load() <= before {
		t.Fatalf("Refresh pill did not force gwLoadStatus(true): calls=%d before=%d", statusCalls.Load(), before)
	}
	cfg.testOverride = true

	// Restore visual selection for the canonical screenshot and verify
	// toggleString + model display names.
	gwModelDisplayName("gemini-web-task-carbon")
	if got := toggleString(row.Models, "gemini-web-neon", false); len(got) != 4 {
		t.Fatalf("toggleString off = %v", got)
	}
	cfg.st.Transport = "auto"
	cfg.st.MagpieBrowserID = ""
	tt.Frame()
	st.active = "gemini-web"
	tt.Frame()
	gwSaveShot(t, tt, "shot-blade2-provider-settings.png")
}

func TestGeminiWebChatThreadShot(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	a, ts := liveApp()
	defer a.Close()
	a.post = func(fn func()) { fn() }
	a.client = api.NewClient(srv.URL)
	a.sidebarShown = true
	a.threads = []api.Thread{
		{ID: "t1", Title: "Herdr status via @Alma", UpdatedAt: time.Now().UTC().Format(time.RFC3339)},
		{ID: "t2", Title: "Release checklist review", UpdatedAt: time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339)},
		{ID: "t3", Title: "Gemini Web session notes", UpdatedAt: time.Now().Add(-12 * time.Minute).UTC().Format(time.RFC3339)},
	}
	ts.data.Thread = a.threads[0]
	ts.data.Model = "gemini-web:gemini-web-task-carbon"
	a.models = []api.Model{{ProviderID: "gemini-web", ProviderName: "Gemini Web (Browser)", ProviderType: "gemini-web", ID: "gemini-web-task-carbon", Name: "Gemini Carbon · Task (Web)"}}

	d0, d1 := 0, 1
	thought := "The user wants Herdr workspace status from their local machine. I should call @Alma with herdr workspace list and summarize the live panes."
	answer := "I asked **@Alma** (Herdr bridge) and it ran `herdr workspace list` on your Mac. Here is what came back:\n\n" +
		"| Workspace | Panes | State |\n| --- | --- | --- |\n| `workspace-main` | 5 | 3 active Gemini CLI seats |\n| `alma-dev` | 2 | Blade 2 running `go test` |\n\n" +
		"**Summary:** Herdr is healthy — the `alma-dev` Blade 2 pane is mid-verification and `workspace-main` has 3 idle seats ready."
	ts.data.Messages = []api.Message{
		bgdMsg("u1", "user", narrowPart(t, map[string]any{"type": "text", "state": "done", "text": "Check my Herdr workspaces using @Alma and summarize what is running."})),
		bgdMsg("a1", "assistant",
			rfPart(t, `{"type":"reasoning","text":"`+thought+`","state":"done","reasoningDurationMs":3800}`),
			narrowPart(t, map[string]any{"type": "text", "state": "done", "text": answer}),
		),
	}
	ts.data.Messages[0].Metadata = api.Meta{Depth: &d0}
	ts.data.Messages[1].Metadata = api.Meta{Depth: &d1}
	a.generating["t1"] = false

	tt := ui.NewTester(a.View, 1180, 760)
	tt.SetScale(2)
	tt.SetDark(true)
	for i := 0; i < 30 && len(a.cmp.models) == 0; i++ {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	a.cmp.models = []api.CmpModel{{
		ProviderID: "gemini-web", ProviderName: "Gemini Web (Browser)", ProviderType: "gemini-web",
		ID: "gemini-web-task-carbon", Name: "Gemini Carbon · Task (Web)",
		Capabilities: api.CmpCaps{FunctionCalling: true, Reasoning: true},
	}}
	ts.data.Model = "gemini-web:gemini-web-task-carbon"
	bgdSettle(tt)

	if !strings.Contains(strings.Join(tt.Texts(), " "), "Gemini Carbon") {
		t.Fatalf("model selector did not show Gemini Carbon · Task (Web): %q", tt.Texts())
	}
	gwSaveShot(t, tt, "shot-blade2-chat-thread.png")
}
