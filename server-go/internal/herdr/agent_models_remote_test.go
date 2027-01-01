package herdr

import (
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A remote SSH machine must never inherit the host computer's local Claude
// modelPicker, alias relabels, ~/.claude.json defaults, cached "claude
// initialize" output, CLI probes, or Codex/Grok catalogs (yetone/alma#465).
func TestRemoteSSHAgentModelsIsolation(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	none := ""
	claudeDir := filepath.Join(home, ".claude")
	codexDir := filepath.Join(home, ".codex")
	grokDir := filepath.Join(home, ".grok")
	for _, d := range []string{claudeDir, codexDir, grokDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	hostSettings := `{
		"model": "magpie/host-default",
		"effortLevel": "xhigh",
		"env": {
			"ANTHROPIC_BASE_URL": "http://127.0.0.1:38517",
			"ANTHROPIC_DEFAULT_OPUS_MODEL": "magpie/host-opus",
			"ANTHROPIC_DEFAULT_OPUS_MODEL_NAME": "Host Opus via Magpie",
			"ANTHROPIC_SMALL_FAST_MODEL": "magpie/host-fast"
		},
		"modelPicker": {
			"replaceBuiltInOptions": true,
			"options": [
				{"model": "magpie/host-claude", "label": "Host Claude via magpie"}
			]
		}
	}`
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(hostSettings), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexDir, "models_cache.json"), []byte(`{"models":[{"slug":"magpie/host-codex","visibility":"list"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(grokDir, "models_cache.json"), []byte(`{"models":{"host-grok":{"info":{"id":"host-grok"}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pre-populate the host's global "claude initialize" disk cache with gateway models.
	cacheFile := filepath.Join(dir, "herdr", "agent-models-cache.json")
	if err := os.MkdirAll(filepath.Dir(cacheFile), 0o755); err != nil {
		t.Fatal(err)
	}
	staleCache := `{"version":1,"entries":{"claude initialize":{"at":` +
		`1800000000000,"models":[{"id":"magpie/stale-gateway","label":"Stale via magpie"}]}}}`
	if err := os.WriteFile(cacheFile, []byte(staleCache), 0o644); err != nil {
		t.Fatal(err)
	}

	snap := obj(
		"workspaces", []any{
			obj("workspace_id", "ws-remote", "machine", "remote-box", "folder", "/home/u/app"),
			obj("workspace_id", "ws-local", "folder", "/Users/host/app"),
		},
		"panes", []any{
			obj("pane_id", "p-remote", "workspace_id", "ws-remote"),
			obj("pane_id", "p-local", "workspace_id", "ws-local"),
		},
	)
	hub := NewHerdrHub(nil, nil, HerdrHubOptions{})
	hub.state.Apply(snap, 1800000000000)

	var localRuns, wslRuns atomic.Int32
	s := &Service{
		DataDir: dir,
		now:     func() time.Time { return time.UnixMilli(1800000000000) },
		Runtime: &Runtime{
			Hub:      hub,
			Accounts: NewAgentAccounts("", home, nil),
			Router:   &CallRouter{Core: &wslCore{wsl: map[string]bool{"wsl-ubuntu": true}}},
		},
	}
	acctDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(acctDir, "models_cache.json"), []byte(`{"models":[{"slug":"host-acct-codex","visibility":"list"}]}`), 0o644)
	s.Runtime.Accounts.list = append(s.Runtime.Accounts.list, AgentAccount{ID: "acct1", Agent: "codex", Dir: acctDir})
	s.models.roots = func(cwd string) AgentConfigRoots {
		return AgentConfigRoots{Env: map[string]string{}, Home: home, Cwd: cwd, Managed: &none}
	}
	s.models.wslFolder = func(p string) string { return `\\wsl.localhost\Ubuntu` + strings.ReplaceAll(p, "/", `\`) }
	s.models.list = func(name string, args ...string) (string, error) {
		localRuns.Add(1)
		return "", errors.New("should not run local CLI")
	}
	s.models.listWsl = func(distro, name string, args ...string) (string, error) {
		wslRuns.Add(1)
		return "gemini-wsl\tGemini WSL\n", nil
	}

	get := func(q string) string {
		w := httptest.NewRecorder()
		if err := s.agentModelsRoute(w, httptest.NewRequest("GET", "/api/herdr/models"+q, nil), nil, false); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(w.Body.String())
	}

	wantClaudeBuiltIns := `{"models":[{"id":"opus","label":"Opus"},{"id":"sonnet","label":"Sonnet"},{"id":"haiku","label":"Haiku"},{"id":"fable","label":"Fable"},{"id":"opusplan","label":"Opus Plan Mode"},{"id":"opus[1m]","label":"Opus (1M context)"},{"id":"sonnet[1m]","label":"Sonnet (1M context)"}],"efforts":["low","medium","high","xhigh","max"],"launch":{"model":["--model","{model}"],"effort":["--effort","{effort}"]}}`
	for _, q := range []string{
		"?agent=claude&machine=remote-box",
		"?agent=claude&machine=remote-box&cwd=/home/u/app",
		"?agent=claude&pane=" + url.QueryEscape("hc:remote-box/t7"),
		"?agent=claude&pane=" + url.QueryEscape("herdr:hc:remote-box/t7"),
		"?agent=claude&workspace=ws-remote",
		"?agent=claude&pane=p-remote",
	} {
		got := get(q)
		if got != wantClaudeBuiltIns {
			t.Errorf("%s:\n got %s\nwant %s", q, got, wantClaudeBuiltIns)
		}
	}

	// Non-Claude agents on a remote SSH machine must also not leak host catalogs,
	// host account directories, CLI lists, or trigger host-side WSL probes.
	for _, tc := range []struct {
		q    string
		want string
	}{
		{"?agent=codex&machine=remote-box&account=acct1", `{"models":[],"efforts":["low","medium","high","xhigh"],"launch":{"model":["-m","{model}"],"effort":["-c","model_reasoning_effort={effort}"]}}`},
		{"?agent=grok&machine=remote-box", `{"models":[],"efforts":["low","medium","high","xhigh"],"launch":{"model":["-m","{model}"],"effort":["--reasoning-effort","{effort}"]}}`},
		{"?agent=pi&machine=remote-box", `{"models":[],"efforts":["off","minimal","low","medium","high","xhigh","max"],"launch":{"model":["--model","{model}"],"effort":["--thinking","{effort}"]}}`},
		{"?agent=omp&machine=remote-box", `{"models":[],"efforts":["off","minimal","low","medium","high","xhigh","max"],"launch":{"model":["--model","{model}"],"effort":["--thinking","{effort}"]}}`},
		{"?agent=agy&machine=remote-box&cwd=/home/u/app", `{"models":[],"efforts":["low","medium","high","xhigh","max"],"launch":{"model":["--model","{model}"],"effort":["--effort","{effort}"]}}`},
		{"?agent=opencode&machine=remote-box", `{"models":[],"efforts":[]}`},
	} {
		if got := get(tc.q); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.q, got, tc.want)
		}
	}
	if localRuns.Load() != 0 || wslRuns.Load() != 0 {
		t.Fatalf("remote requests ran local=%d wsl=%d commands, want 0", localRuns.Load(), wslRuns.Load())
	}

	// Local requests (machine="" and machine="local") keep existing behavior.
	for _, q := range []string{"?agent=claude", "?agent=claude&machine=local", "?agent=claude&pane=p-local"} {
		got := get(q)
		if !strings.Contains(got, `"id":"magpie/host-claude"`) {
			t.Errorf("local %s should keep host modelPicker: %s", q, got)
		}
	}

	// A WSL pane is this computer's own, not a remote SSH machine.
	wslGot := get("?agent=agy&pane=" + url.QueryEscape("hc:wsl-ubuntu/t4") + "&cwd=/home/u/app")
	if !strings.Contains(wslGot, `"id":"gemini-wsl"`) || wslRuns.Load() != 1 {
		t.Fatalf("WSL pane should still probe WSL: runs=%d got=%s", wslRuns.Load(), wslGot)
	}

	// Direct helper guards: even with host listed models passed in, Remote wins.
	if got := ClaudeModels(AgentConfigRoots{Env: map[string]string{}, Home: home, Managed: &none, Remote: "remote-box"}, []AgentModel{{ID: "magpie/leak"}}); !slices.Equal(rowsOf(got), rowsOf(claudeModels)) {
		t.Fatalf("ClaudeModels with Remote leaked: %+v", got)
	}
	if got := AgentCurrentWithModels("claude", AgentConfigRoots{Env: map[string]string{}, Home: home, Managed: &none, Remote: "remote-box"}, nil); got != (AgentCurrent{}) {
		t.Fatalf("AgentCurrentWithModels with Remote leaked: %+v", got)
	}

	// Non-nil Runtime with nil Router must not panic in isWslMachine or route.
	nilRouterSvc := &Service{DataDir: dir, Runtime: &Runtime{}}
	nilRouterSvc.models.roots = s.models.roots
	if nilRouterSvc.isWslMachine("wsl-ubuntu") {
		t.Fatal("expected false from isWslMachine when Router is nil")
	}
	w := httptest.NewRecorder()
	if err := nilRouterSvc.agentModelsRoute(w, httptest.NewRequest("GET", "/api/herdr/models?agent=claude&machine=remote-box", nil), nil, false); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(w.Body.String()); got != wantClaudeBuiltIns {
		t.Fatalf("nil-router remote route:\n got %s\nwant %s", got, wantClaudeBuiltIns)
	}
}

// Disconnecting the host from a gateway (removing ANTHROPIC_BASE_URL and
// modelPicker from settings.json) must not keep serving the gateway's cached
// "claude initialize" models when local claude fails to refresh (yetone/alma#465).
func TestClaudeListCacheScopedByBaseURL(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	claudeDir := filepath.Join(home, ".claude")
	none := ""
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(claudeDir, "settings.json")
	gatewayURL := "http://127.0.0.1:38517"
	if err := os.WriteFile(settingsPath, []byte(`{"env":{"ANTHROPIC_BASE_URL":"`+gatewayURL+`"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	var answer atomic.Value
	answer.Store(`{"type":"control_response","response":{"subtype":"success","response":{"models":[{"value":"magpie/gw-model","displayName":"GW via magpie"}]}}}` + "\n")

	open := func() *Service {
		s := &Service{DataDir: dir, now: func() time.Time { return now }}
		s.models.roots = func(cwd string) AgentConfigRoots {
			return AgentConfigRoots{Env: map[string]string{}, Home: home, Cwd: cwd, Managed: &none}
		}
		s.models.list = func(name string, args ...string) (string, error) {
			if out := answer.Load().(string); out != "" {
				return out, nil
			}
			return "", errors.New("no credentials")
		}
		return s
	}
	get := func(s *Service) string {
		w := httptest.NewRecorder()
		if err := s.agentModelsRoute(w, httptest.NewRequest("GET", "/api/herdr/models?agent=claude", nil), nil, false); err != nil {
			t.Fatal(err)
		}
		return w.Body.String()
	}

	s1 := open()
	if got := get(s1); !strings.Contains(got, `"id":"magpie/gw-model"`) {
		t.Fatalf("expected gateway model while connected: %s", got)
	}
	cacheFile := filepath.Join(dir, "herdr", "agent-models-cache.json")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(cacheFile); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	rawCache, err := os.ReadFile(cacheFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawCache), gatewayURL) || strings.Contains(string(rawCache), `"claude initialize":`) {
		t.Fatalf("cache should hash gateway base URL outside default key: %s", rawCache)
	}

	// Disconnect from Magpie and simulate local claude failing without credentials.
	if err := os.WriteFile(settingsPath, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	answer.Store("")
	s2 := open()
	got := get(s2)
	if strings.Contains(got, "magpie/gw-model") {
		t.Fatalf("stale gateway model leaked after disconnecting: %s", got)
	}
	if !strings.Contains(got, `"id":"opus","label":"Opus"`) {
		t.Fatalf("expected clean built-in aliases after disconnecting: %s", got)
	}

	// Default config (no CLAUDE_CONFIG_DIR, no ANTHROPIC_BASE_URL) keeps the legacy key.
	if k := claudeListCacheKey(AgentConfigRoots{Env: map[string]string{}, Home: home, Managed: &none}); k != claudeListKey {
		t.Fatalf("default cache key = %q, want %q", k, claudeListKey)
	}

	// Project .claude/settings.local.json must not alter claudeListCacheKey because
	// runListCommand and runWslAgent execute in home without project settings:
	// neither injecting a project gateway URL on a plain host nor clearing
	// ANTHROPIC_BASE_URL in a project when the host uses a gateway may change it.
	projClear := filepath.Join(dir, "proj-clear")
	projGateway := filepath.Join(dir, "proj-gateway")
	for p, raw := range map[string]string{
		projClear:   `{"env":{"ANTHROPIC_BASE_URL":""}}`,
		projGateway: `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:41001"}}`,
	} {
		cfgDir := filepath.Join(p, ".claude")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "settings.local.json"), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if k := claudeListCacheKey(AgentConfigRoots{Env: map[string]string{}, Home: home, Cwd: projGateway, Managed: &none}); k != claudeListKey {
		t.Fatalf("project gateway URL changed plain host cache key: got %q, want %q", k, claudeListKey)
	}
	if err := os.WriteFile(settingsPath, []byte(`{"env":{"ANTHROPIC_BASE_URL":"`+gatewayURL+`"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	hostKey := claudeListCacheKey(AgentConfigRoots{Env: map[string]string{}, Home: home, Managed: &none})
	if hostKey == claudeListKey {
		t.Fatalf("host gateway key collapsed to default key %q", claudeListKey)
	}
	if k := claudeListCacheKey(AgentConfigRoots{Env: map[string]string{}, Home: home, Cwd: projClear, Managed: &none}); k != hostKey {
		t.Fatalf("project clearing ANTHROPIC_BASE_URL altered host gateway cache key: got %q, want %q", k, hostKey)
	}
	if k := claudeListCacheKey(AgentConfigRoots{Env: map[string]string{}, Home: home, Cwd: projGateway, Managed: &none}); k != hostKey {
		t.Fatalf("project gateway URL altered host gateway cache key: got %q, want %q", k, hostKey)
	}
}
