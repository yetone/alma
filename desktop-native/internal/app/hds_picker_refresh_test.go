package app

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func waitUntil(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !cond() {
		t.Fatal(msg)
	}
}

// Running chat picker: clicking Refresh bypasses the 5-minute hdcFetchModels
// throttle, sends refresh=1 (without fast=1), deduplicates in-flight clicks,
// keeps the popover open, updates cached + picker models in-place, and clears
// refreshing on completion.
func TestHdcModelPickerRefreshBypassesThrottleAndUpdatesInPlace(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	var reqCount atomic.Int32
	var gotRefresh, gotFast atomic.Bool
	entered := make(chan struct{}, 4)
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		q := r.URL.Query()
		if q.Get("refresh") == "1" {
			gotRefresh.Store(true)
		}
		if q.Has("fast") {
			gotFast.Store(true)
		}
		entered <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"id":"old-model","label":"Old Model"},{"id":"fresh-model","label":"Fresh Model"}],"efforts":["low","high"],"launch":{"model":["--model","{model}"]}}`))
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	p := theme.Light()
	pane := herdr.ChatPane{ID: "p1", Agent: "claude", Cwd: "/repo", AgentStatus: "idle"}
	ps := &hdcPaneSt{sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", srv.URL), Pane: pane}}
	d := &hdcDraft{}
	d.picker.opts = herdr.AgentLaunch{
		Models:    []herdr.AgentModelOption{{ID: "old-model", Label: "Old Model"}},
		Efforts:   []string{"low", "high"},
		ModelArgs: []string{"--model", "{model}"},
	}
	d.picker.askFor = hdsLaunchCacheKey("local", "claude", "/repo", "")
	d.picker.askAt = time.Now() // freshly fetched: within 5-minute throttle window
	st := &herdr.AgentSettings{Model: "old-model", Cwd: "/repo"}

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(600).Children(func() {
			a.hdcModelPickers(c, p, ps, d, pane, st, nil, nil, func(string) {})
		})
	}, 700, 500)
	tt.Frame()
	if reqCount.Load() != 0 {
		t.Fatalf("expected passive render to stay throttled, got %d requests", reqCount.Load())
	}

	if err := tt.Click("Old Model"); err != nil {
		t.Fatalf("open model picker: %v", err)
	}
	tt.Frame()
	if !d.picker.mpop.open {
		t.Fatal("expected model popover to open")
	}

	if err := tt.Click("Refresh models"); err != nil {
		t.Fatalf("click refresh button: %v", err)
	}
	tt.Frame()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("refresh request did not hit backend")
	}
	if !d.picker.refreshing {
		t.Fatal("expected refreshing=true while in-flight")
	}
	if !d.picker.mpop.open {
		t.Fatal("clicking refresh must not close the popover")
	}

	// Second click while in-flight must be ignored (deduped).
	_ = tt.Click("Refresh models")
	tt.Frame()
	if got := reqCount.Load(); got != 1 {
		t.Fatalf("expected in-flight refresh dedup (1 request), got %d", got)
	}

	close(release)
	waitUntil(t, func() bool { return !d.picker.refreshing }, "refreshing was not cleared after success")
	tt.Frame()

	if !gotRefresh.Load() || gotFast.Load() {
		t.Fatalf("unexpected query flags: refresh=%v fast=%v", gotRefresh.Load(), gotFast.Load())
	}
	if !d.picker.mpop.open {
		t.Fatal("popover closed after refresh completed")
	}
	if !tt.HasText("Fresh Model") {
		t.Fatalf("refreshed model not rendered in-place: %v", tt.Texts())
	}
	cached, ok := a.hdsLaunchCached("local", "claude", "/repo", "")
	if !ok || cached.Model("fresh-model") == nil {
		t.Fatalf("launchCache not updated: ok=%v cached=%+v", ok, cached)
	}
}

// Running chat picker: HTTP errors clear refreshing without wiping existing
// models, and switching keys mid-flight ignores stale responses.
func TestHdcModelPickerRefreshErrorAndStaleGuard(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	var failMode atomic.Bool
	failMode.Store(true)
	entered := make(chan struct{}, 2)
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMode.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		entered <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"id":"stale-claude","label":"Stale Claude"}]}`))
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	pane := herdr.ChatPane{ID: "p1", Agent: "claude", Cwd: "/repo", AgentStatus: "idle"}
	ps := &hdcPaneSt{sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", srv.URL), Pane: pane}}
	d := &hdcDraft{}
	d.picker.opts = herdr.AgentLaunch{Models: []herdr.AgentModelOption{{ID: "kept-model", Label: "Kept"}}}
	d.picker.askFor = hdsLaunchCacheKey("local", "claude", "/repo", "")
	d.picker.askAt = time.Now()

	a.hdcRefreshModels(ps, d, "claude", "/repo")
	waitUntil(t, func() bool { return !d.picker.refreshing }, "refreshing stayed stuck on HTTP 500")
	if d.picker.opts.Model("kept-model") == nil {
		t.Fatalf("existing models lost on refresh error: %+v", d.picker.opts)
	}

	// Now start a refresh for claude, then switch the draft to codex before it finishes.
	failMode.Store(false)
	a.hdcRefreshModels(ps, d, "claude", "/repo")
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("stale-guard request did not start")
	}
	d.picker.askFor = hdsLaunchCacheKey("local", "codex", "/repo", "")
	d.picker.opts = herdr.AgentLaunch{Models: []herdr.AgentModelOption{{ID: "codex-model", Label: "Codex"}}}
	d.picker.refreshing = false
	d.picker.refreshGen++

	close(release)
	time.Sleep(50 * time.Millisecond)
	if d.picker.opts.Model("codex-model") == nil || d.picker.opts.Model("stale-claude") != nil {
		t.Fatalf("stale refresh overwrote new agent opts: %+v", d.picker.opts)
	}
}

// New chat launch picker: refresh calls refresh=1 (no fast=1), normalizes agy
// models via AgyLaunchModels, preserves the user's explicit model selection,
// keeps the popover open, and resets refreshing on both success and failure.
func TestHdsLaunchPickerRefreshAgyAndError(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	var mode atomic.Int32 // 0=initial, 1=refresh-ok, 2=refresh-fail
	var cachedUpdated atomic.Bool
	var sawRefresh, sawFastOnRefresh atomic.Bool
	var sawCwd atomic.Value

	const initialPayload = `{"models":[
			{"id":"gemini-4-neon-high","label":"Gemini 4 Neon (High)"},
			{"id":"gemini-4-neon-low","label":"Gemini 4 Neon (Low)"}
		],"efforts":["low","medium","high","xhigh","max"],"launch":{"model":["--model","{model}"],"effort":["--effort","{effort}"]},"current":{"model":"gemini-4-neon-high","effort":"high"}}`
	const updatedPayload = `{"models":[
				{"id":"gemini-4-neon-high","label":"Gemini 4 Neon (High)"},
				{"id":"gemini-4-neon-low","label":"Gemini 4 Neon (Low)"},
				{"id":"gemini-4-ultra-high","label":"Gemini 4 Ultra (High)"},
				{"id":"gemini-4-ultra-low","label":"Gemini 4 Ultra (Low)"}
			],"efforts":["low","medium","high","xhigh","max"],"launch":{"model":["--model","{model}"],"effort":["--effort","{effort}"]},"current":{"model":"gemini-4-neon-high","effort":"high"}}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("refresh") == "1" {
			sawRefresh.Store(true)
			sawCwd.Store(q.Get("cwd"))
			if q.Has("fast") {
				sawFastOnRefresh.Store(true)
			}
			if mode.Load() == 2 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			cachedUpdated.Store(true)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(updatedPayload))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if cachedUpdated.Load() {
			_, _ = w.Write([]byte(updatedPayload))
			return
		}
		_, _ = w.Write([]byte(initialPayload))
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	p := theme.Light()
	b := herdr.NewChatBackend("local", srv.URL)
	cr := &hdsCreating{id: "~wt-refresh", host: "local", agent: "agy", cwd: "/proj"}
	l := a.hdsLaunchOf(cr, b)
	waitUntil(t, func() bool { return l.loaded && len(l.opts.Models) == 1 }, "initial agy launch catalog did not load")

	// User selects a model and effort explicitly; refresh must preserve them.
	l.setModel("gemini-4-neon")
	l.setEffort("high")

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(600).Children(func() { a.hdsLaunchPickers(c, p, l, false) })
	}, 700, 500)
	tt.Frame()

	if err := tt.Click("Gemini 4 Neon"); err != nil {
		t.Fatalf("open launch model picker: %v", err)
	}
	tt.Frame()
	if !l.mpop.open {
		t.Fatal("expected launch popover to open")
	}

	mode.Store(1)
	if err := tt.Click("Refresh models"); err != nil {
		t.Fatalf("click refresh on launch picker: %v", err)
	}
	waitUntil(t, func() bool { return !l.refreshing && len(l.opts.Models) == 2 }, "launch refresh did not normalize updated agy models")
	tt.Frame()

	if !sawRefresh.Load() || sawFastOnRefresh.Load() {
		t.Fatalf("unexpected refresh query: refresh=%v fast=%v", sawRefresh.Load(), sawFastOnRefresh.Load())
	}
	if got, _ := sawCwd.Load().(string); got != "/proj" {
		t.Fatalf("refresh cwd = %q, want /proj", got)
	}
	if !l.mpop.open {
		t.Fatal("launch popover closed on refresh")
	}
	if l.model != "gemini-4-neon" || l.effort != "high" {
		t.Fatalf("user selection clobbered: model=%q effort=%q", l.model, l.effort)
	}
	if l.opts.Model("gemini-4-ultra") == nil || l.opts.Model("gemini-4-ultra-high") != nil {
		t.Fatalf("agy models were not normalized via AgyLaunchModels: %+v", l.opts.Models)
	}
	if !tt.HasText("Gemini 4 Ultra") {
		t.Fatalf("refreshed agy model not shown in open popover: %v", tt.Texts())
	}
	if cached, ok := a.hdsLaunchCached("local", "agy", "/proj", ""); !ok || cached.Model("gemini-4-ultra-high") == nil {
		t.Fatalf("launchCache did not store fresh raw catalog: ok=%v cached=%+v", ok, cached)
	}

	// Failure path resets refreshing and keeps existing models intact.
	mode.Store(2)
	a.hdsLaunchRefresh(l)
	waitUntil(t, func() bool { return !l.refreshing }, "launch refreshing stayed stuck on HTTP 502")
	if len(l.opts.Models) != 2 {
		t.Fatalf("existing launch models wiped on error: %+v", l.opts.Models)
	}
}

// Falsifiable UI contract for hdsPickerModelList: refresh button is absent
// when onRefresh is nil, present and non-closing when set, and ignores clicks
// while refreshing is true.
func TestHdsPickerModelListRefreshButtonContract(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	a := New()
	defer a.Close()
	p := theme.Light()

	s := &hdsPicker{}
	s.mpop.open = true
	opts := herdr.AgentLaunch{
		Models:    []herdr.AgentModelOption{{ID: "m1", Label: "Model One"}},
		ModelArgs: []string{"--model", "{model}"},
	}

	// Without onRefresh, no Refresh button is rendered.
	ttNil := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(600).Children(func() {
			a.hdsPickers(c, p, s, hdsPickerView{
				agent: "claude", opts: opts, launch: true,
				fallback: "Default model", setModel: func(string) {}, setEffort: func(string) {},
			})
		})
	}, 700, 500)
	ttNil.Frame()
	if err := ttNil.Click("Refresh models"); err == nil {
		t.Fatal("expected Refresh models button to be absent when onRefresh == nil")
	}

	// With onRefresh set, clicking fires once and leaves mpop.open true;
	// while refreshing is true, clicks are ignored.
	calls := 0
	refreshing := false
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(600).Children(func() {
			a.hdsPickers(c, p, s, hdsPickerView{
				agent: "claude", opts: opts, launch: true,
				fallback: "Default model", setModel: func(string) {}, setEffort: func(string) {},
				refreshing: refreshing,
				onRefresh:  func() { calls++ },
			})
		})
	}, 700, 500)
	tt.Frame()
	if err := tt.Click("Refresh models"); err != nil {
		t.Fatalf("expected Refresh models button when onRefresh != nil: %v", err)
	}
	tt.Frame()
	if calls != 1 || !s.mpop.open {
		t.Fatalf("after click: calls=%d open=%v, want 1, true", calls, s.mpop.open)
	}
	refreshing = true
	tt.Frame()
	_ = tt.Click("Refresh models")
	tt.Frame()
	if calls != 1 || !s.mpop.open {
		t.Fatalf("while refreshing: calls=%d open=%v, want 1, true", calls, s.mpop.open)
	}
}

// A loading:true refresh response that still carries fallback models (such as
// Claude's 3 bare built-in aliases on handshake timeout) must NOT downgrade an
// already-loaded enriched catalog or bump askAt in either hdcRefreshModels or
// hdsLaunchRefresh; a subsequent non-loading response must upgrade normally.
func TestRefreshLoadingFallbackDoesNotDowngradeEnrichedCatalog(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	var loading atomic.Bool
	loading.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if loading.Load() {
			_, _ = w.Write([]byte(`{"loading":true,"models":[{"id":"opus","label":"Opus"},{"id":"sonnet","label":"Sonnet"},{"id":"haiku","label":"Haiku"}],"launch":{"model":["--model","{model}"]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"loading":false,"models":[{"id":"opus","label":"Opus 5.7"},{"id":"sonnet","label":"Sonnet 5.7"}],"launch":{"model":["--model","{model}"]}}`))
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	b := herdr.NewChatBackend("local", srv.URL)
	enriched := herdr.AgentLaunch{
		Models: []herdr.AgentModelOption{
			{ID: "opus", Label: "Opus 5.6"},
			{ID: "sonnet", Label: "Sonnet 5.6"},
		},
		ModelArgs: []string{"--model", "{model}"},
	}

	// 1. Running chat (hdcRefreshModels): loading fallback must preserve enriched models and not bump askAt.
	pane := herdr.ChatPane{ID: "p1", Agent: "claude", Cwd: "/repo", AgentStatus: "idle"}
	ps := &hdcPaneSt{sel: &hdcSel{HostID: "local", Backend: b, Pane: pane}}
	d := &hdcDraft{}
	oldAskAt := time.Now().Add(-10 * time.Minute)
	d.picker.opts = enriched
	d.picker.askFor = hdsLaunchCacheKey("local", "claude", "/repo", "")
	d.picker.askAt = oldAskAt

	a.hdcRefreshModels(ps, d, "claude", "/repo")
	waitUntil(t, func() bool { return !d.picker.refreshing }, "hdc refreshing did not clear on loading fallback")
	if d.picker.opts.Loading || d.picker.opts.Model("opus") == nil || d.picker.opts.Model("opus").Label != "Opus 5.6" || d.picker.opts.Model("haiku") != nil {
		t.Fatalf("hdc enriched catalog was downgraded by loading fallback: %+v", d.picker.opts)
	}
	if !d.picker.askAt.Equal(oldAskAt) {
		t.Fatalf("hdc askAt was bumped on loading response: got %v, want %v", d.picker.askAt, oldAskAt)
	}

	// 2. New chat (hdsLaunchRefresh): loading fallback must preserve enriched models.
	l := &hdsLaunch{
		agent:   "claude",
		host:    "local",
		cwd:     "/repo",
		backend: b,
		opts:    enriched,
		loaded:  true,
		asked:   true,
	}
	a.hdsLaunchRefresh(l)
	waitUntil(t, func() bool { return !l.refreshing }, "launch refreshing did not clear on loading fallback")
	if l.opts.Loading || l.opts.Model("opus") == nil || l.opts.Model("opus").Label != "Opus 5.6" || l.opts.Model("haiku") != nil {
		t.Fatalf("launch enriched catalog was downgraded by loading fallback: %+v", l.opts)
	}

	// 3. Falsifiable contrast: once backend returns loading:false, both upgrade to Opus 5.7 and hdc bumps askAt.
	loading.Store(false)
	a.hdcRefreshModels(ps, d, "claude", "/repo")
	waitUntil(t, func() bool { return !d.picker.refreshing }, "hdc refreshing did not clear on full response")
	if d.picker.opts.Model("opus") == nil || d.picker.opts.Model("opus").Label != "Opus 5.7" {
		t.Fatalf("hdc did not upgrade on non-loading response: %+v", d.picker.opts)
	}
	if !d.picker.askAt.After(oldAskAt) {
		t.Fatalf("hdc askAt was not bumped after non-loading refresh: %v <= %v", d.picker.askAt, oldAskAt)
	}

	a.hdsLaunchRefresh(l)
	waitUntil(t, func() bool { return !l.refreshing }, "launch refreshing did not clear on full response")
	if l.opts.Model("opus") == nil || l.opts.Model("opus").Label != "Opus 5.7" {
		t.Fatalf("launch did not upgrade on non-loading response: %+v", l.opts)
	}
}

// HTTP 200 with empty models + problem (transient CLI failure) must preserve
// already-populated models, selections, and askAt in both pickers while
// surfacing an error toast; when the picker had no models yet, it still
// applies the problem inline.
func TestRefreshHTTP200CLIFailurePreservesModelsAndShowsError(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[],"efforts":["low","high"],"launch":{"model":["--model","{model}"],"effort":["--effort","{effort}"]},"problem":{"code":"failed","command":"agy models","detail":"network down"}}`))
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	b := herdr.NewChatBackend("local", srv.URL)
	populated := herdr.AgentLaunch{
		Models:     []herdr.AgentModelOption{{ID: "gemini-4-neon", Label: "Gemini 4 Neon", Efforts: []string{"low", "high"}, HasEfforts: true}},
		Efforts:    []string{"low", "high"},
		ModelArgs:  []string{"--model", "{model}"},
		EffortArgs: []string{"--effort", "{effort}"},
	}

	// 1. Running chat picker preserves populated models and askAt and surfaces toast error.
	pane := herdr.ChatPane{ID: "p1", Agent: "agy", Cwd: "/repo", AgentStatus: "idle"}
	ps := &hdcPaneSt{sel: &hdcSel{HostID: "local", Backend: b, Pane: pane}}
	d := &hdcDraft{}
	oldAskAt := time.Now().Add(-10 * time.Minute)
	d.picker.opts = populated
	d.picker.askFor = hdsLaunchCacheKey("local", "agy", "/repo", "")
	d.picker.askAt = oldAskAt
	a.hdsLaunchPut("local", "agy", "/repo", "", populated)

	a.hdcRefreshModels(ps, d, "agy", "/repo")
	waitUntil(t, func() bool { return !d.picker.refreshing }, "hdc refreshing did not clear on HTTP 200 CLI failure")
	if d.picker.opts.Model("gemini-4-neon") == nil {
		t.Fatalf("hdc visible models wiped by HTTP 200 CLI failure: %+v", d.picker.opts)
	}
	if !d.picker.askAt.Equal(oldAskAt) {
		t.Fatalf("hdc askAt bumped on CLI failure: got %v, want %v", d.picker.askAt, oldAskAt)
	}
	if len(a.toasts) == 0 || a.toasts[0].kind != toastError || !strings.Contains(a.toasts[0].title, "network down") {
		t.Fatalf("expected error toast with problem detail, got %+v", a.toasts)
	}

	// 2. New chat launch picker preserves populated models AND untouched selection while surfacing toast error.
	a.toasts = nil
	l := &hdsLaunch{
		agent:    "agy",
		host:     "local",
		cwd:      "/repo",
		backend:  b,
		opts:     populated,
		loaded:   true,
		asked:    true,
		restored: true,
		model:    "gemini-4-neon",
		effort:   "high",
	}
	a.hdsLaunchRefresh(l)
	waitUntil(t, func() bool { return !l.refreshing }, "launch refreshing did not clear on HTTP 200 CLI failure")
	if l.opts.Model("gemini-4-neon") == nil {
		t.Fatalf("launch visible models wiped by HTTP 200 CLI failure: %+v", l.opts)
	}
	if l.model != "gemini-4-neon" || l.effort != "high" {
		t.Fatalf("launch selection clobbered by CLI failure: model=%q effort=%q", l.model, l.effort)
	}
	if len(a.toasts) == 0 || a.toasts[0].kind != toastError || !strings.Contains(a.toasts[0].title, "network down") {
		t.Fatalf("expected launch error toast with problem detail, got %+v", a.toasts)
	}

	// 3. Negative contrast: when no populated models exist yet, problem is applied inline.
	lEmpty := &hdsLaunch{
		agent:   "agy",
		host:    "local",
		cwd:     "/repo",
		backend: b,
		opts:    herdr.AgentLaunch{Loading: true, ModelArgs: []string{"--model", "{model}"}},
		loaded:  true,
		asked:   true,
	}
	a.hdsLaunchRefresh(lEmpty)
	waitUntil(t, func() bool { return !lEmpty.refreshing }, "empty launch refreshing did not clear")
	if lEmpty.opts.Problem == nil || lEmpty.opts.Problem.Detail != "network down" {
		t.Fatalf("empty picker should display inline problem, got %+v", lEmpty.opts)
	}
}

// Superseded off-screen hdcFetchModels response for key K finishing AFTER
// manual refresh B committed and the picker switched to key J must NOT
// regress either exact launchCache[K] or shared base key (host, agent, "", account).
func TestHdcOffscreenStaleResponseDoesNotRegressLaunchCache(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	staleEntered := make(chan struct{}, 1)
	releaseStale := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		if q.Get("agent") == "agy" && q.Get("refresh") == "1" {
			_, _ = w.Write([]byte(`{"models":[{"id":"fresh-ultra","label":"Fresh Ultra"}],"launch":{"model":["--model","{model}"]}}`))
			return
		}
		if q.Get("agent") == "agy" {
			staleEntered <- struct{}{}
			<-releaseStale
			_, _ = w.Write([]byte(`{"models":[{"id":"stale-pro","label":"Stale Pro"}],"launch":{"model":["--model","{model}"]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"models":[{"id":"codex-1","label":"Codex 1"}],"launch":{"model":["-m","{model}"]}}`))
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	b := herdr.NewChatBackend("local", srv.URL)
	pane := herdr.ChatPane{ID: "p1", Agent: "agy", Cwd: "/repo-a", AgentStatus: "idle"}
	ps := &hdcPaneSt{sel: &hdcSel{HostID: "local", Backend: b, Pane: pane}}
	d := &hdcDraft{}

	// 1. Start ordinary fetch A for key K=(local, agy, /repo-a).
	a.hdcFetchModels(ps, d, "agy", "/repo-a")
	select {
	case <-staleEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("ordinary fetch A did not start")
	}

	// 2. Manual refresh B for key K completes and populates both exact and base launchCache.
	a.hdcRefreshModels(ps, d, "agy", "/repo-a")
	waitUntil(t, func() bool { return !d.picker.refreshing && d.picker.opts.Model("fresh-ultra") != nil }, "refresh B did not complete")

	// 3. Switch picker to key J=(local, codex, /repo-a) so k.askFor != K.
	a.hdcFetchModels(ps, d, "codex", "/repo-a")
	waitUntil(t, func() bool { return d.picker.opts.Model("codex-1") != nil }, "switch to codex did not complete")

	// 4. Release stale fetch A and let its a.update callback run.
	close(releaseStale)
	time.Sleep(80 * time.Millisecond)

	exact, okExact := a.hdsLaunchCached("local", "agy", "/repo-a", "")
	if !okExact || exact.Model("fresh-ultra") == nil || exact.Model("stale-pro") != nil {
		t.Fatalf("exact launchCache[K] regressed to stale fetch A: ok=%v cached=%+v", okExact, exact)
	}
	base, okBase := a.hdsLaunchCached("local", "agy", "/other-repo", "")
	if !okBase || base.Model("fresh-ultra") == nil || base.Model("stale-pro") != nil {
		t.Fatalf("shared base launchCache regressed to stale fetch A: ok=%v cached=%+v", okBase, base)
	}
}

// Clicking the Refresh button in the open model picker must NOT steal keyboard
// focus from the search TextInputBase: Escape and arrow keys must keep working.
func TestHdsPickerRefreshKeepsSearchFocus(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	a := New()
	defer a.Close()
	p := theme.Light()

	s := &hdsPicker{}
	opts := herdr.AgentLaunch{
		Models: []herdr.AgentModelOption{
			{ID: "m1", Label: "Model One"},
			{ID: "m2", Label: "Model Two"},
		},
		ModelArgs: []string{"--model", "{model}"},
	}
	refreshes := 0
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(600).Children(func() {
			a.hdsPickers(c, p, s, hdsPickerView{
				agent: "claude", opts: opts, launch: true,
				fallback: "Default model", setModel: func(string) {}, setEffort: func(string) {},
				onRefresh: func() { refreshes++ },
			})
		})
	}, 700, 500)
	tt.Frame()

	if err := tt.Click("Default model"); err != nil {
		t.Fatalf("open picker: %v", err)
	}
	tt.Frame()
	if !s.mpop.open {
		t.Fatal("popover did not open")
	}

	if err := tt.Click("Refresh models"); err != nil {
		t.Fatalf("click refresh: %v", err)
	}
	tt.Frame()
	if refreshes != 1 || !s.mpop.open {
		t.Fatalf("after refresh click: refreshes=%d open=%v", refreshes, s.mpop.open)
	}

	// Arrow navigation and Escape must still be handled by the search TextInputBase.
	hiBefore := s.hi
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if s.hi == hiBefore {
		t.Fatalf("KeyDown after refresh click did not move selection (focus stolen): hi=%d", s.hi)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if s.mpop.open {
		t.Fatal("Escape after refresh click did not close popover (search input lost focus)")
	}
}

// If initial fast=1 returned loading:true (setting l.loaded=true) and a manual
// Refresh fails with HTTP 502 while discarding the initial full fetch via
// fetchGen, l.asked must reset so hdsLaunchOf recovers instead of stranding
// the picker at empty Loading:true.
func TestHdsLaunchRefreshErrorDuringInitialLoadingRecovers(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	origRetry := hdsLaunchRetryDelay
	hdsLaunchRetryDelay = 15 * time.Millisecond
	t.Cleanup(func() { hdsLaunchRetryDelay = origRetry })

	fullEntered := make(chan struct{}, 2)
	releaseFull := make(chan struct{})
	var phase atomic.Int32 // 0=initial fast loading + slow full, 1=refresh 502, 2=recovered full

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		if q.Get("refresh") == "1" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if phase.Load() == 2 {
			_, _ = w.Write([]byte(`{"models":[{"id":"recovered-model","label":"Recovered Model"}],"launch":{"model":["--model","{model}"]}}`))
			return
		}
		if q.Get("fast") == "1" {
			_, _ = w.Write([]byte(`{"loading":true,"models":[],"launch":{"model":["--model","{model}"]}}`))
			return
		}
		fullEntered <- struct{}{}
		<-releaseFull
		_, _ = w.Write([]byte(`{"models":[{"id":"discarded-initial","label":"Discarded"}],"launch":{"model":["--model","{model}"]}}`))
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	b := herdr.NewChatBackend("local", srv.URL)
	cr := &hdsCreating{id: "~wt-recover", host: "local", agent: "agy", cwd: "/proj"}

	l := a.hdsLaunchOf(cr, b)
	waitUntil(t, func() bool { return l.loaded && l.opts.Loading && len(l.opts.Models) == 0 }, "initial fast loading state not reached")
	select {
	case <-fullEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("initial full poll did not start")
	}

	// Trigger manual refresh that fails with HTTP 502 while initial full poll is still in flight.
	phase.Store(1)
	a.hdsLaunchRefresh(l)
	waitUntil(t, func() bool { return !l.refreshing }, "refreshing did not clear on HTTP 502")
	close(releaseFull)
	time.Sleep(30 * time.Millisecond)

	// l.asked must be reset so the next frame's hdsLaunchOf retries and recovers automatically.
	if l.asked {
		t.Fatal("l.asked stayed true after failed refresh during initial loading (picker stranded)")
	}
	phase.Store(2)
	a.hdsLaunchOf(cr, b)
	waitUntil(t, func() bool { return !l.opts.Loading && l.opts.Model("recovered-model") != nil }, "picker did not recover after failed refresh during loading")
}

// Switching agy accounts on the host must update BOTH running-chat and
// new-chat pickers automatically on popover open (without clicking Refresh and
// without sending refresh=1), and clicking Refresh on an already-open popover
// must short-circuit via fast=1 when the host's per-account cache already
// holds a different catalog (only sending refresh=1 when unchanged).
func TestAgyPickerOpenAutoRecheckAndSmartRefresh(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	var activeAcct atomic.Int32 // 0=ultra (2 models), 1=free (1 model)
	var refreshCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("refresh") == "1" {
			refreshCalls.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		if activeAcct.Load() == 0 {
			_, _ = w.Write([]byte(`{"models":[
				{"id":"gemini-4-neon-high","label":"Gemini Neon (High)"},
				{"id":"gemini-helium-high","label":"Gemini Helium (High)"}
			],"efforts":["low","high"],"launch":{"model":["--model","{model}"],"effort":["--effort","{effort}"]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"models":[
			{"id":"gemini-helium-high","label":"Gemini Helium (High)"}
		],"efforts":["low","high"],"launch":{"model":["--model","{model}"],"effort":["--effort","{effort}"]}}`))
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	p := theme.Light()
	b := herdr.NewChatBackend("local", srv.URL)

	// 1. Running chat: within 5-minute askAt throttle, opening the model popover
	// after account switches Ultra -> Free picks up Free automatically (0 refresh=1).
	pane := herdr.ChatPane{ID: "p1", Agent: "agy", Cwd: "/repo", AgentStatus: "idle"}
	ps := &hdcPaneSt{sel: &hdcSel{HostID: "local", Backend: b, Pane: pane}}
	d := &hdcDraft{}
	d.picker.opts = herdr.AgentLaunch{
		Models: []herdr.AgentModelOption{
			{ID: "gemini-4-neon-high", Label: "Gemini Neon (High)"},
			{ID: "gemini-helium-high", Label: "Gemini Helium (High)"},
		},
		Efforts:   []string{"low", "high"},
		ModelArgs: []string{"--model", "{model}"},
	}
	d.picker.askFor = hdsLaunchCacheKey("local", "agy", "/repo", "")
	d.picker.askAt = time.Now()
	st := &herdr.AgentSettings{Model: "gemini-4-neon-high", Cwd: "/repo"}

	activeAcct.Store(1) // switched to Free on host!
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(600).Children(func() {
			a.hdcModelPickers(c, p, ps, d, pane, st, nil, nil, func(string) {})
		})
	}, 700, 500)
	tt.Frame()
	if err := tt.Click("Gemini Neon"); err != nil {
		t.Fatalf("open running agy picker: %v", err)
	}
	waitUntil(t, func() bool { return !d.picker.rechecking && len(d.picker.opts.Models) == 1 }, "opening running agy picker did not auto-recheck switched account")
	if refreshCalls.Load() != 0 {
		t.Fatalf("popover open auto-recheck must not send refresh=1, got %d", refreshCalls.Load())
	}

	// 2. Popover is ALREADY open showing Free (1 model); host switches back to Ultra (2 models).
	// Clicking Refresh short-circuits via fast=1 (0 refresh=1 calls!) and updates to 2 models.
	activeAcct.Store(0)
	a.hdcRefreshModels(ps, d, "agy", "/repo")
	waitUntil(t, func() bool { return !d.picker.refreshing && len(d.picker.opts.Models) == 2 }, "smart refresh did not pick up switched Ultra cache")
	if refreshCalls.Load() != 0 {
		t.Fatalf("smart refresh should short-circuit on changed cached catalog, got %d refresh=1 calls", refreshCalls.Load())
	}

	// 3. Clicking Refresh AGAIN while already showing Ultra (same model IDs) MUST send refresh=1.
	a.hdcRefreshModels(ps, d, "agy", "/repo")
	waitUntil(t, func() bool { return !d.picker.refreshing && refreshCalls.Load() == 1 }, "explicit refresh on unchanged catalog must still send refresh=1")

	// 4. New chat launch picker: opening after switching Ultra -> Free auto-updates without refresh=1,
	// and smart refresh short-circuits on Free -> Ultra without refresh=1.
	cr := &hdsCreating{id: "~wt-smart", host: "local", agent: "agy", cwd: "/repo"}
	l := a.hdsLaunchOf(cr, b)
	waitUntil(t, func() bool { return l.loaded && len(l.opts.Models) == 2 }, "initial launch agy catalog did not load")
	activeAcct.Store(1)
	a.hdsLaunchRecheck(l)
	waitUntil(t, func() bool { return !l.rechecking && len(l.opts.Models) == 1 }, "launch open auto-recheck did not update to Free")
	if refreshCalls.Load() != 1 {
		t.Fatalf("launch auto-recheck sent unexpected refresh=1: %d", refreshCalls.Load())
	}
	activeAcct.Store(0)
	a.hdsLaunchRefresh(l)
	waitUntil(t, func() bool { return !l.refreshing && len(l.opts.Models) == 2 }, "launch smart refresh did not short-circuit to Ultra")
	if refreshCalls.Load() != 1 {
		t.Fatalf("launch smart refresh sent unexpected refresh=1: %d", refreshCalls.Load())
	}
	a.hdsLaunchRefresh(l)
	waitUntil(t, func() bool { return !l.refreshing && refreshCalls.Load() == 2 }, "launch explicit refresh on unchanged catalog must send refresh=1")

	// 5. Cold account miss on popover open: fast=1 returns loading:true,
	// recheck shows refreshing spinner while waiting on follow-up poll, then
	// swaps to the cold account's catalog with 0 refresh=1 calls.
	coldEntered := make(chan struct{}, 1)
	coldRelease := make(chan struct{})
	var coldRefresh atomic.Int32
	coldSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("refresh") == "1" {
			coldRefresh.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		if q.Get("fast") == "1" {
			_, _ = w.Write([]byte(`{"loading":true,"models":[],"launch":{"model":["--model","{model}"]}}`))
			return
		}
		coldEntered <- struct{}{}
		<-coldRelease
		_, _ = w.Write([]byte(`{"loading":false,"models":[{"id":"gemini-carbon-high","label":"Gemini Carbon (High)"}],"efforts":["high"],"launch":{"model":["--model","{model}"]}}`))
	}))
	defer coldSrv.Close()

	coldB := herdr.NewChatBackend("local", coldSrv.URL)
	coldPS := &hdcPaneSt{sel: &hdcSel{HostID: "local", Backend: coldB, Pane: pane}}
	coldD := &hdcDraft{}
	coldD.picker.opts = herdr.AgentLaunch{
		Models:    []herdr.AgentModelOption{{ID: "gemini-4-neon-high", Label: "Gemini Neon (High)"}},
		ModelArgs: []string{"--model", "{model}"},
	}
	coldD.picker.askFor = hdsLaunchCacheKey("local", "agy", "/repo", "")
	coldD.picker.askAt = time.Now()
	a.hdcRecheckModels(coldPS, coldD, "agy", "/repo")
	select {
	case <-coldEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("cold recheck did not start follow-up poll")
	}
	waitUntil(t, func() bool { return coldD.picker.refreshing }, "cold recheck did not show refreshing spinner while waiting")
	close(coldRelease)
	waitUntil(t, func() bool {
		return !coldD.picker.refreshing && !coldD.picker.rechecking && coldD.picker.opts.Model("gemini-carbon-high") != nil
	}, "cold recheck did not finish updating catalog")
	if coldRefresh.Load() != 0 {
		t.Fatalf("cold recheck must not send refresh=1, got %d", coldRefresh.Load())
	}
}

// Switching keys while hdcRecheckModels is in flight must clear k.rechecking
// so subsequent rechecks never jam, and a cold-miss follow-up poll that returns
// intermediate loading:true or HTTP 200 CLI failure must preserve populated opts.
func TestHdcRecheckKeySwitchAndFailurePreservation(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	recheckAEntered := make(chan struct{}, 1)
	releaseA := make(chan struct{})
	var recheckBCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		if q.Get("cwd") == "/repo-a" {
			recheckAEntered <- struct{}{}
			<-releaseA
			_, _ = w.Write([]byte(`{"models":[{"id":"stale-a","label":"Stale A"}],"launch":{"model":["--model","{model}"]}}`))
			return
		}
		if q.Get("cwd") == "/repo-b" {
			recheckBCount.Add(1)
			_, _ = w.Write([]byte(`{"models":[{"id":"fresh-b","label":"Fresh B"}],"launch":{"model":["--model","{model}"]}}`))
			return
		}
		// /repo-fail: fast=1 returns loading:true, follow-up returns HTTP 200 problem
		if q.Get("fast") == "1" {
			_, _ = w.Write([]byte(`{"loading":true,"models":[],"launch":{"model":["--model","{model}"]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"loading":false,"models":[],"launch":{"model":["--model","{model}"]},"problem":{"code":"failed","command":"agy models","detail":"transient"}}`))
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	b := herdr.NewChatBackend("local", srv.URL)
	pane := herdr.ChatPane{ID: "p1", Agent: "agy", Cwd: "/repo-a", AgentStatus: "idle"}
	ps := &hdcPaneSt{sel: &hdcSel{HostID: "local", Backend: b, Pane: pane}}
	d := &hdcDraft{}
	d.picker.askFor = hdsLaunchCacheKey("local", "agy", "/repo-a", "")
	d.picker.askAt = time.Now()

	// 1. Start recheck on /repo-a, then switch to /repo-b before /repo-a returns.
	a.hdcRecheckModels(ps, d, "agy", "/repo-a")
	select {
	case <-recheckAEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("recheck on /repo-a did not start")
	}
	a.hdcFetchModels(ps, d, "agy", "/repo-b")
	if d.picker.rechecking {
		t.Fatal("switching keys in hdcFetchModels leaked rechecking=true")
	}
	waitUntil(t, func() bool { return d.picker.opts.Model("fresh-b") != nil }, "fetch on /repo-b did not complete")
	close(releaseA)
	time.Sleep(40 * time.Millisecond)

	// Recheck on /repo-b must NOT be jammed by the superseded /repo-a recheck.
	before := recheckBCount.Load()
	a.hdcRecheckModels(ps, d, "agy", "/repo-b")
	waitUntil(t, func() bool { return !d.picker.rechecking && recheckBCount.Load() > before }, "recheck on /repo-b was jammed")

	// 2. Cold-miss follow-up poll returning HTTP 200 CLI failure preserves populated models.
	d2 := &hdcDraft{}
	d2.picker.askFor = hdsLaunchCacheKey("local", "agy", "/repo-fail", "")
	d2.picker.askAt = time.Now()
	d2.picker.opts = herdr.AgentLaunch{
		Models:    []herdr.AgentModelOption{{ID: "kept-agy", Label: "Kept Agy"}},
		ModelArgs: []string{"--model", "{model}"},
	}
	a.hdcRecheckModels(ps, d2, "agy", "/repo-fail")
	waitUntil(t, func() bool { return !d2.picker.rechecking && !d2.picker.refreshing }, "recheck on /repo-fail did not finish")
	if d2.picker.opts.Model("kept-agy") == nil {
		t.Fatalf("populated opts wiped by cold-miss follow-up CLI failure: %+v", d2.picker.opts)
	}
}

// Programmatic mpop.open = true (e.g. usage-limit "Switch model" banner) must
// trigger onOpen exactly once per open edge, and again after closing and reopening.
func TestHdsPickerProgrammaticOpenFiresOnOpenOnce(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	a := New()
	defer a.Close()
	p := theme.Light()

	s := &hdsPicker{}
	opts := herdr.AgentLaunch{
		Models:    []herdr.AgentModelOption{{ID: "m1", Label: "Model One"}},
		ModelArgs: []string{"--model", "{model}"},
	}
	opens := 0
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(600).Children(func() {
			a.hdsPickers(c, p, s, hdsPickerView{
				agent: "agy", opts: opts, launch: true,
				fallback: "Default model", setModel: func(string) {}, setEffort: func(string) {},
				onOpen: func() { opens++ },
			})
		})
	}, 700, 500)

	tt.Frame()
	if opens != 0 {
		t.Fatalf("closed picker fired onOpen %d times", opens)
	}
	s.mpop.open = true
	tt.Frame()
	tt.Frame()
	if opens != 1 {
		t.Fatalf("programmatic open should fire onOpen once, got %d", opens)
	}
	s.mpop.open = false
	tt.Frame()
	s.mpop.open = true
	tt.Frame()
	if opens != 2 {
		t.Fatalf("reopening should fire onOpen again, got %d", opens)
	}
}

// A transient Problem response must never poison launchCache for a new cwd and
// mask a valid base catalog, and a refresh=1 response that times out returning
// loading:true while initially loading must reset l.asked for recovery.
func TestHdsLaunchProblemDoesNotPoisonCacheAndLoadingRefreshRecovers(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	origRetry := hdsLaunchRetryDelay
	hdsLaunchRetryDelay = 15 * time.Millisecond
	t.Cleanup(func() { hdsLaunchRetryDelay = origRetry })

	a := New()
	defer a.Close()

	// 1. Seed base catalog via /repo-1, then put a Problem response for /repo-2.
	good := herdr.AgentLaunch{
		Models:    []herdr.AgentModelOption{{ID: "gemini-4-neon-high", Label: "Gemini Neon (High)"}},
		ModelArgs: []string{"--model", "{model}"},
	}
	a.hdsLaunchPut("local", "agy", "/repo-1", "", good)
	a.hdsLaunchPut("local", "agy", "/repo-2", "", herdr.AgentLaunch{
		ModelArgs: []string{"--model", "{model}"},
		Problem:   &herdr.LaunchProblem{Code: "failed", Command: "agy models", Detail: "offline"},
	})
	cached, ok := a.hdsLaunchCached("local", "agy", "/repo-2", "")
	if !ok || cached.Model("gemini-4-neon-high") == nil {
		t.Fatalf("Problem response poisoned launchCache for /repo-2: ok=%v cached=%+v", ok, cached)
	}

	// 2. Refresh returning HTTP 200 loading:true on an empty loading picker resets l.asked.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"loading":true,"models":[],"launch":{"model":["--model","{model}"]}}`))
	}))
	defer srv.Close()

	l := &hdsLaunch{
		agent:   "agy",
		host:    "local",
		cwd:     "/repo-2",
		backend: herdr.NewChatBackend("local", srv.URL),
		opts:    herdr.AgentLaunch{Loading: true, ModelArgs: []string{"--model", "{model}"}},
		loaded:  true,
		asked:   true,
	}
	a.hdsLaunchRefresh(l)
	waitUntil(t, func() bool { return !l.refreshing }, "refresh did not complete")
	if l.asked {
		t.Fatal("l.asked stayed true after refresh returned loading:true with empty models")
	}
}
