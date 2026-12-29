package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A newly opened lazy Herdr chat tab has no pane yet, so its composer must
// fetch custom, plugin and project slash commands using the workspace cwd
// before the first message is sent (Discord: humorce).
func TestHdsLazyComposerLoadsCustomSlashCommands(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	const wantCwd = "/Users/dev/my-repo"

	var mu sync.Mutex
	var gotAgent, gotPane, gotCwd string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/herdr/commands":
			mu.Lock()
			gotAgent = r.URL.Query().Get("agent")
			gotPane = r.URL.Query().Get("pane")
			gotCwd = r.URL.Query().Get("cwd")
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"commands": []map[string]any{
					{"name": "exa:exa-agent", "description": "Exa research agent", "source": "plugin"},
					{"name": "exa:search", "description": "Search web via Exa", "source": "plugin"},
				},
			})
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	a := New()
	defer a.Close()

	backend := herdr.NewChatBackend("local", srv.URL)
	pane := herdr.ChatPane{ID: "", Agent: "claude", Cwd: wantCwd}
	cr := &hdsCreating{
		id:    "creating:test",
		host:  "local",
		agent: herdr.AgentKind("claude"),
		cwd:   wantCwd,
		lazy:  true,
		draft: &hdcDraft{text: "/exa", caret: -1, hov: -1},
	}
	sel := hdsSel{}
	ps := &hdcPaneSt{
		key:       "local:creating:test",
		following: true,
		atBottom:  true,
		known:     map[string]bool{},
		arrivedAt: map[string]time.Time{},
		open:      map[string]bool{},
		effects:   map[string]*hdcEffect{},
		modeFade:  1,
		sel:       &hdcSel{HostID: "local", Backend: backend, Pane: pane},
	}
	p := theme.Light()

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
			a.hdsLazyComposer(c, p, sel, cr, ps, pane)
		})
	}, 672, 360)

	// First frame triggers the async /api/herdr/commands fetch.
	tt.Frame()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(cr.draft.own) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(cr.draft.own) != 2 {
		t.Fatalf("expected 2 custom commands loaded on lazy tab, got %d", len(cr.draft.own))
	}

	mu.Lock()
	agent, paneID, cwd := gotAgent, gotPane, gotCwd
	mu.Unlock()
	if agent != "claude" || paneID != "" || cwd != wantCwd {
		t.Fatalf("commands query = (agent=%q, pane=%q, cwd=%q), want (claude, \"\", %q)", agent, paneID, cwd, wantCwd)
	}

	// Render again now that d.own is populated: both plugin commands must appear.
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"/exa:exa-agent", "/exa:search"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q in lazy composer slash picker texts: %q", want, tt.Texts())
		}
	}
}

func TestHdsLazyComposerPassesMachineForRemoteOmpWorkspace(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	const (
		wantCwd     = "/home/dev/remote-repo"
		wantMachine = "ubuntu"
	)

	var mu sync.Mutex
	var gotAgent, gotPane, gotCwd, gotMachine string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/herdr/commands":
			mu.Lock()
			gotAgent = r.URL.Query().Get("agent")
			gotPane = r.URL.Query().Get("pane")
			gotCwd = r.URL.Query().Get("cwd")
			gotMachine = r.URL.Query().Get("machine")
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"commands": []map[string]any{
					{"name": "skill:deploy-check", "description": "Remote deploy skill", "source": "skill"},
				},
			})
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	uiQueue := make(chan func(), 16)
	a.post = func(fn func()) { uiQueue <- fn }

	backend := herdr.NewChatBackend("local", srv.URL)
	pane := herdr.ChatPane{ID: "", Agent: "omp", Cwd: wantCwd}
	cr := &hdsCreating{
		id:    "creating:remote-omp",
		host:  "local",
		ws:    herdr.Workspace{ID: "hc:sp1", Folder: wantCwd, Machine: wantMachine},
		agent: herdr.AgentKind("omp"),
		cwd:   wantCwd,
		lazy:  true,
		draft: &hdcDraft{text: "/skill:", caret: -1, hov: -1},
	}
	sel := hdsSel{}
	ps := &hdcPaneSt{
		key:       "local:creating:remote-omp",
		following: true,
		atBottom:  true,
		known:     map[string]bool{},
		arrivedAt: map[string]time.Time{},
		open:      map[string]bool{},
		effects:   map[string]*hdcEffect{},
		modeFade:  1,
		sel:       &hdcSel{HostID: "local", Machine: wantMachine, Backend: backend, Pane: pane},
	}
	p := theme.Light()

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
			a.hdsLazyComposer(c, p, sel, cr, ps, pane)
		})
	}, 672, 360)

	tt.Frame()

	deadline := time.After(3 * time.Second)
	for len(cr.draft.own) == 0 {
		select {
		case fn := <-uiQueue:
			fn()
		case <-deadline:
			t.Fatalf("timed out waiting for remote omp skills on lazy tab")
		}
	}
	if len(cr.draft.own) != 1 {
		t.Fatalf("expected 1 remote omp skill loaded on lazy tab, got %d", len(cr.draft.own))
	}

	mu.Lock()
	agent, paneID, cwd, machine := gotAgent, gotPane, gotCwd, gotMachine
	mu.Unlock()
	if agent != "omp" || paneID != "" || cwd != wantCwd || machine != wantMachine {
		t.Fatalf("commands query = (agent=%q, pane=%q, cwd=%q, machine=%q), want (omp, \"\", %q, %q)", agent, paneID, cwd, machine, wantCwd, wantMachine)
	}

	tt.Frame()
	tt.Frame()
	if !tt.HasText("/skill:deploy-check") {
		t.Errorf("missing /skill:deploy-check in lazy composer slash picker texts: %q", tt.Texts())
	}
}

func TestHdsLazyComposerOmitsMachineForPairedRemoteHostLocalWorkspace(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	const wantCwd = "/Users/remote/app"

	var mu sync.Mutex
	var gotMachine string
	var gotHasMachine bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/herdr/commands":
			mu.Lock()
			gotMachine = r.URL.Query().Get("machine")
			gotHasMachine = r.URL.Query().Has("machine")
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"commands": []map[string]any{
					{"name": "skill:paired-local", "description": "Paired host own skill", "source": "skill"},
				},
			})
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	uiQueue := make(chan func(), 16)
	a.post = func(fn func()) { uiQueue <- fn }

	backend := herdr.NewChatBackend("paired-mac", srv.URL)
	pane := herdr.ChatPane{ID: "", Agent: "omp", Cwd: wantCwd}
	cr := &hdsCreating{
		id:    "creating:paired-local",
		host:  "paired-mac",
		ws:    herdr.Workspace{ID: "hc:sp1", Folder: wantCwd, Machine: ""},
		agent: herdr.AgentKind("omp"),
		cwd:   wantCwd,
		lazy:  true,
		draft: &hdcDraft{text: "/skill:", caret: -1, hov: -1},
	}
	ps := &hdcPaneSt{
		key:       "paired-mac:creating:paired-local",
		following: true,
		atBottom:  true,
		known:     map[string]bool{},
		arrivedAt: map[string]time.Time{},
		open:      map[string]bool{},
		effects:   map[string]*hdcEffect{},
		modeFade:  1,
		sel:       &hdcSel{HostID: "paired-mac", HostName: "Office Mac", Remote: true, Machine: "", Backend: backend, Pane: pane},
	}
	p := theme.Light()

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
			a.hdsLazyComposer(c, p, hdsSel{}, cr, ps, pane)
		})
	}, 672, 360)

	tt.Frame()

	deadline := time.After(3 * time.Second)
	for len(cr.draft.own) == 0 {
		select {
		case fn := <-uiQueue:
			fn()
		case <-deadline:
			t.Fatalf("timed out waiting for paired host commands on lazy tab")
		}
	}

	mu.Lock()
	machine, hasMachine := gotMachine, gotHasMachine
	mu.Unlock()
	if hasMachine || machine != "" {
		t.Fatalf("paired host local workspace sent unexpected machine=%q (present=%v)", machine, hasMachine)
	}
}

func TestHdcComposerForwardsMachineAndCwdForRemotePane(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	const (
		wantPane    = "hc:ubuntu/t7"
		wantCwd     = "/home/dev/service"
		wantMachine = "ubuntu"
	)

	var mu sync.Mutex
	var gotPane, gotCwd, gotMachine, gotAgent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/herdr/commands":
			mu.Lock()
			gotPane = r.URL.Query().Get("pane")
			gotCwd = r.URL.Query().Get("cwd")
			gotMachine = r.URL.Query().Get("machine")
			gotAgent = r.URL.Query().Get("agent")
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"commands": []map[string]any{
					{"name": "skill:remote-omp", "description": "Remote omp skill", "source": "skill"},
				},
			})
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	uiQueue := make(chan func(), 16)
	a.post = func(fn func()) { uiQueue <- fn }

	backend := herdr.NewChatBackend("local", srv.URL)
	pane := herdr.ChatPane{ID: wantPane, Agent: "omp", Cwd: wantCwd, AgentStatus: "idle"}
	s := &hdcState{panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
	ps := &hdcPaneSt{
		key:       "local:" + wantPane,
		following: true,
		atBottom:  true,
		known:     map[string]bool{},
		arrivedAt: map[string]time.Time{},
		open:      map[string]bool{},
		effects:   map[string]*hdcEffect{},
		modeFade:  1,
		sel:       &hdcSel{HostID: "local", Machine: wantMachine, Backend: backend, Pane: pane},
	}
	d := s.draft(ps.key)
	d.text = "/skill:"
	p := theme.Light()

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
			a.hdcComposer(c, p, s, ps, herdr.ChatState{})
		})
	}, 672, 360)

	tt.Frame()

	deadline := time.After(3 * time.Second)
	for len(d.own) == 0 {
		select {
		case fn := <-uiQueue:
			fn()
		case <-deadline:
			t.Fatalf("timed out waiting for active remote pane omp skills")
		}
	}

	mu.Lock()
	gotP, gotC, gotM, gotA := gotPane, gotCwd, gotMachine, gotAgent
	mu.Unlock()
	if gotP != wantPane || gotC != wantCwd || gotM != wantMachine || gotA != "omp" {
		t.Fatalf("active remote composer query = (pane=%q, cwd=%q, machine=%q, agent=%q), want (%q, %q, %q, omp)",
			gotP, gotC, gotM, gotA, wantPane, wantCwd, wantMachine)
	}
}
