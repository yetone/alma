package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A gateway's model is listed as "gateway/path/model", and Codex's
// transcript names it "model" alone. Switching the level goes by the listed
// name, prefix and all, and offers the levels that model has; two gateways
// with the same model are told apart by the one Codex is set up with
// (Discord: 尉迟恭).
func TestHdcCodexEffortKeepsTheGatewayPrefix(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	own := []string{"low", "medium", "high", "xhigh", "max", "ultra"}
	const listed = "gate-one/codex/gpt-6.3-astra"
	one := herdr.AgentModelOption{ID: listed, Label: "GPT-6.3 Astra", HasEfforts: true, Efforts: own}
	two := herdr.AgentModelOption{ID: "gate-two/gpt-6.3-astra", Label: "GPT-6.3 Astra (two)", HasEfforts: true, Efforts: []string{"low"}}
	for _, tc := range []struct {
		name   string
		models []herdr.AgentModelOption
	}{
		{"one gateway has it", []herdr.AgentModelOption{one}},
		{"two have it", []herdr.AgentModelOption{two, one}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var prompts []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Method string         `json:"method"`
					Params map[string]any `json:"params"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				if body.Method == "agent.prompt" {
					txt, _ := body.Params["text"].(string)
					mu.Lock()
					prompts = append(prompts, txt)
					mu.Unlock()
					_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"typed": true}})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"read": map[string]any{"text": ""}}})
			}))
			defer srv.Close()

			a := New()
			defer a.Close()
			updates := make(chan func(), 64)
			a.post = func(fn func()) { updates <- fn }
			pane := herdr.ChatPane{ID: "p1", Agent: "codex", Cwd: "/w", AgentStatus: "idle"}
			ps := &hdcPaneSt{key: "local:p1", sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", srv.URL), Pane: pane}}
			d := a.hdcSt().draft(ps.key)
			d.picker.askFor, d.picker.askAt = "local\x00codex\x00/w", time.Now()
			d.picker.opts = herdr.AgentLaunch{
				CurrentModel: listed, CurrentEffort: "high",
				Efforts: []string{"low", "medium", "high", "xhigh"}, Models: tc.models,
			}
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Width(560).Children(func() {
					a.hdcModelPickers(c, theme.Light(), ps, d, pane, &herdr.AgentSettings{Model: "gpt-6.3-astra", Effort: "high"}, func() {}, nil, func(string) {})
				})
			}, 600, 700)
			tt.Frame()
			if err := tt.Click("High"); err != nil {
				t.Fatalf("open the levels: %v (texts=%v)", err, tt.Texts())
			}
			tt.Frame()
			for _, lv := range own {
				if name := hdsEffortName(lv); !slices.Contains(tt.Texts(), name) {
					t.Errorf("level %q isn't offered: %s", name, strings.Join(tt.Texts(), " | "))
				}
			}
			if t.Failed() {
				return
			}
			if err := tt.Click(hdsEffortName("ultra")); err != nil {
				t.Fatalf("pick a level: %v", err)
			}
			deadline := time.Now().Add(3 * time.Second)
			sent := func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(prompts) }
			for time.Now().Before(deadline) && len(sent()) == 0 {
				select {
				case fn := <-updates:
					fn()
				case <-time.After(10 * time.Millisecond):
				}
			}
			if got, want := sent(), "/model "+listed+" --reasoning=ultra"; len(got) != 1 || got[0] != want {
				t.Fatalf("sent %q, want %q", got, want)
			}
		})
	}
}

func TestHdcCodexSwitchBeforeFirstMessageUpdatesPickers(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	efforts := []string{"low", "medium", "high", "xhigh"}
	models := []herdr.AgentModelOption{
		{ID: "gpt-6.2-astra", Label: "GPT-6.2 Astra", DefaultEffort: "high", HasEfforts: true, Efforts: efforts},
		{ID: "gpt-6.3-astra", Label: "GPT-6.3 Astra", DefaultEffort: "low", HasEfforts: true, Efforts: efforts},
	}

	var mu sync.Mutex
	var prompts []string
	var screenText string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body.Method {
		case "agent.prompt":
			txt, _ := body.Params["text"].(string)
			mu.Lock()
			prompts = append(prompts, txt)
			screenText += "\nModel changed to " + txt + "\n"
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"typed": true}})
			return
		case "pane.read":
			mu.Lock()
			scr := screenText
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"read": map[string]any{"text": scr}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"read": map[string]any{"text": ""}}})
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	updates := make(chan func(), 64)
	a.post = func(fn func()) { updates <- fn }
	pane := herdr.ChatPane{ID: "p1", Agent: "codex", Cwd: "/w", AgentStatus: "idle"}
	ps := &hdcPaneSt{key: "local:p1", sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", srv.URL), Pane: pane}}
	d := a.hdcSt().draft(ps.key)
	d.picker.askFor, d.picker.askAt = "local\x00codex\x00/w", time.Now()
	d.picker.opts = herdr.AgentLaunch{
		CurrentModel:  "gpt-6.2-astra",
		CurrentEffort: "high",
		Efforts:       efforts,
		Models:        models,
	}
	st := &herdr.AgentSettings{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(560).Children(func() {
			a.hdcModelPickers(c, theme.Light(), ps, d, pane, st, func() {}, nil, func(string) {})
		})
	}, 600, 700)
	drain := func(cond func() bool) {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case fn := <-updates:
				fn()
				tt.Frame()
			case <-time.After(15 * time.Millisecond):
				tt.Frame()
			}
			if cond() {
				return
			}
		}
	}

	tt.Frame()
	if err := tt.Click("GPT-6.2 Astra"); err != nil {
		t.Fatalf("open model picker: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("GPT-6.3 Astra"); err != nil {
		t.Fatalf("pick new model: %v (texts=%v)", err, tt.Texts())
	}
	drain(func() bool {
		return slices.Contains(tt.Texts(), "GPT-6.3 Astra") && slices.Contains(tt.Texts(), "Low")
	})
	if !slices.Contains(tt.Texts(), "GPT-6.3 Astra") || !slices.Contains(tt.Texts(), "Low") {
		t.Fatalf("chips did not update to confirmed model and its default effort; texts=%v", tt.Texts())
	}

	if !d.picker.pendingAt.IsZero() {
		d.picker.pendingAt = time.Now().Add(-15 * time.Second)
	}
	tt.Advance(15 * time.Second)
	tt.Frame()
	if !slices.Contains(tt.Texts(), "GPT-6.3 Astra") || !slices.Contains(tt.Texts(), "Low") {
		t.Fatalf("confirmed pre-turn selection reverted after 15s; texts=%v", tt.Texts())
	}

	if err := tt.Click("Low"); err != nil {
		t.Fatalf("open effort picker on switched model: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Medium"); err != nil {
		t.Fatalf("pick Medium effort: %v (texts=%v)", err, tt.Texts())
	}
	drain(func() bool {
		mu.Lock()
		n := len(prompts)
		mu.Unlock()
		return n >= 2 && slices.Contains(tt.Texts(), "Medium")
	})
	mu.Lock()
	gotPrompts := slices.Clone(prompts)
	mu.Unlock()
	wantPrompts := []string{"/model gpt-6.3-astra", "/model gpt-6.3-astra --reasoning=medium"}
	if !slices.Equal(gotPrompts, wantPrompts) {
		t.Fatalf("prompts = %q, want %q", gotPrompts, wantPrompts)
	}
}
