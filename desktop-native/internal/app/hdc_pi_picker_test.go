package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const piMissScreen = "Scope: all | scoped\nTab scope (all/scoped)\n\n> provider/group/model  \n\n  No matching models\n"

func TestHdcPiScopedMiss(t *testing.T) {
	for _, tc := range []struct {
		screen string
		want   bool
	}{
		{piMissScreen, true},
		{strings.ReplaceAll(piMissScreen, "\n", "\r\n"), true},
		{strings.Replace(piMissScreen, "provider/", "other/", 1), false},
		{strings.Replace(piMissScreen, "Scope: all | scoped", "Only showing models from configured providers.", 1), false},
		{strings.Replace(piMissScreen, "No matching models", "group/model", 1), false},
		{"No matching models\nModel: group/model", false},
	} {
		if got := hdcPiScopedMiss(tc.screen, "provider/group/model"); got != tc.want {
			t.Errorf("scoped miss for %q = %v", tc.screen, got)
		}
	}
}

func TestHdcPiScopedRejection(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if r.URL.Path != "/api/herdr/rpc" || json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Errorf("unexpected request: %s %v", r.URL.Path, req)
			return
		}
		switch req.Method {
		case "agent.prompt":
			if req.Params["target"] != "hc:test" || req.Params["text"] != "/model provider/group/model" {
				t.Errorf("unexpected prompt: %v", req.Params)
			}
			_, _ = w.Write([]byte(`{"result":{"typed":true}}`))
		case "pane.read":
			if req.Params["pane_id"] != "hc:test" || req.Params["source"] != "visible" {
				t.Errorf("unexpected screen request: %v", req.Params)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"read": map[string]string{"text": piMissScreen}}})
		default:
			t.Errorf("unexpected method: %s", req.Method)
		}
	}))
	defer srv.Close()
	a := New()
	defer a.Close()
	updates := make(chan func(), 32)
	a.post = func(fn func()) { updates <- fn }
	pane := herdr.ChatPane{ID: "hc:test", Agent: "pi", Cwd: "/project"}
	ps := &hdcPaneSt{key: "remote:hc:test", sel: &hdcSel{HostID: "remote", Backend: herdr.NewChatBackend("remote", srv.URL), Pane: pane}}
	d := a.hdcSt().draft(ps.key)
	d.picker.askFor = hdsLaunchCacheKey("remote", "pi", pane.Cwd, "")
	d.picker.askAt = time.Now()
	d.picker.opts.Models = []herdr.AgentModelOption{{ID: "provider/group/model", Label: "group/model", Group: "provider"}}
	d.picker.pendingModel, d.picker.pendingAt = "provider/stale", time.Now()
	d.picker.mpop.open, d.picker.continueAfterPick = true, true
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(560).Children(func() {
			a.hdcModelPickers(c, theme.Light(), ps, d, pane, &herdr.AgentSettings{Model: "previous"}, nil, nil, func(string) { t.Error("reported a rejected switch as successful") })
		})
	}, 600, 500)
	tt.Frame()
	if err := tt.Click("group/model"); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(4 * time.Second)
	for len(a.toasts) == 0 {
		select {
		case fn := <-updates:
			fn()
		case <-deadline:
			t.Fatal("no feedback for rejected model")
		}
	}
	if d.picker.pendingModel != "" || a.toasts[0].kind != toastError || !strings.Contains(a.toasts[0].title, "/scoped-models") {
		t.Fatalf("pending = %q, toast = %q", d.picker.pendingModel, a.toasts[0].title)
	}
}
