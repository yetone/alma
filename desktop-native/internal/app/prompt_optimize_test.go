package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestPromptOptimizeChatFlowAndUndo(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

	var gotReq api.PromptOptimizeRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&gotReq)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{
			Prompt: "Please inspect @[Plan](alma://thread/t9) and list the key edge cases.",
			Model:  "openai:gpt-4o-mini",
		})
	}))
	defer srv.Close()

	a := New()
	a.client = api.NewClient(srv.URL)
	a.current = "th-1"
	a.defaultModel = "openai:gpt-5"
	posts := make(chan func(), 8)
	a.post = func(fn func()) { posts <- fn }

	drain := func() {
		t.Helper()
		select {
		case fn := <-posts:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for async optimize callback")
		}
	}

	// Seed draft with an Alma inline reference chip.
	a.draft["th-1"] = "check @Plan"
	a.cmpRefS().toks["th-1"] = []cmpRefToken{{label: "Plan", uri: "alma://thread/t9", kind: "thread"}}

	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		txt := a.draft["th-1"]
		ui.Row(c).Width(400).Height(40).Children(func() {
			a.poAction(c, p, "th-1", "openai:gpt-5", &txt, false)
		})
		a.draft["th-1"] = txt
	}, 420, 80)
	tt.Frame()

	// Click Optimize prompt.
	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("click optimize: %v", err)
	}
	tt.Frame()
	if !a.poEntry("chat:th-1").loading {
		t.Fatal("expected loading state after click")
	}

	drain()
	tt.Frame()

	if gotReq.Prompt != "check @[Plan](alma://thread/t9)" {
		t.Fatalf("expected materialized prompt sent, got %q", gotReq.Prompt)
	}
	if gotReq.Model != "openai:gpt-5" || gotReq.ThreadID != "th-1" || gotReq.Mode != "chat" {
		t.Fatalf("unexpected request metadata: %+v", gotReq)
	}
	if a.draft["th-1"] != "Please inspect @Plan and list the key edge cases." {
		t.Fatalf("expected unmaterialized optimized draft, got %q", a.draft["th-1"])
	}
	if mat := a.cmpRefMaterialize("th-1", a.draft["th-1"]); !strings.Contains(mat, "@[Plan](alma://thread/t9)") {
		t.Fatalf("reference token lost after optimize: %q", mat)
	}

	// Undo restores the exact original draft & tokens.
	if err := tt.Click("Undo optimization"); err != nil {
		t.Fatalf("click undo: %v", err)
	}
	tt.Frame()
	if a.draft["th-1"] != "check @Plan" {
		t.Fatalf("undo did not restore original draft: %q", a.draft["th-1"])
	}
	if a.poEntry("chat:th-1").undo != nil {
		t.Fatal("undo state should clear after revert")
	}
}

func TestPromptOptimizeCancelAndErrorHandling(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

	started := make(chan struct{}, 1)
	shutdown := make(chan struct{})
	var canceled atomic.Bool
	var failMode atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if failMode.Load() {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "No model configured."})
			return
		}
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
			canceled.Store(true)
		case <-shutdown:
		}
	}))
	defer func() {
		close(shutdown)
		srv.Close()
	}()

	a := New()
	a.client = api.NewClient(srv.URL)
	posts := make(chan func(), 8)
	a.post = func(fn func()) { posts <- fn }
	a.draft["th-2"] = "original draft"

	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		txt := a.draft["th-2"]
		ui.Row(c).Width(400).Height(40).Children(func() {
			a.poAction(c, p, "th-2", "", &txt, false)
		})
		a.draft["th-2"] = txt
	}, 420, 80)
	tt.Frame()

	// Start in-flight request.
	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("first click: %v", err)
	}
	tt.Frame()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("server never received optimize request")
	}

	// Second click while running cancels cleanly.
	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("cancel click: %v", err)
	}
	tt.Frame()
	if a.poEntry("chat:th-2").loading {
		t.Fatal("expected loading=false immediately after cancel click")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !canceled.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !canceled.Load() {
		t.Fatal("HTTP request context was not cancelled on second click")
	}
	if a.draft["th-2"] != "original draft" {
		t.Fatalf("draft corrupted on cancel: %q", a.draft["th-2"])
	}

	// Drain any stale callback if posted.
	for len(posts) > 0 {
		(<-posts)()
	}

	// Error response shows error toast and keeps draft intact.
	failMode.Store(true)
	tt.Frame()
	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("error click: %v", err)
	}
	tt.Frame()
	select {
	case fn := <-posts:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for error callback")
	}
	if a.draft["th-2"] != "original draft" {
		t.Fatalf("draft modified on error: %q", a.draft["th-2"])
	}
	if len(a.toasts) == 0 || !strings.Contains(a.toasts[0].title, "No model configured.") {
		t.Fatalf("expected error toast, got %+v", a.toasts)
	}
}

func TestPromptOptimizeHerdrComposerFlow(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

	var gotMode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req api.PromptOptimizeRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotMode = req.Mode
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{
			Prompt: "Fix the failing unit test in server-go/internal/promptopt and verify with go test.",
		})
	}))
	defer srv.Close()

	a := New()
	a.client = api.NewClient(srv.URL)
	posts := make(chan func(), 8)
	a.post = func(fn func()) { posts <- fn }

	p := theme.Light()
	s := &hdcState{panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
	ps := &hdcPaneSt{key: "h:p1", sel: &hdcSel{Pane: herdr.ChatPane{ID: "p1"}}}
	d := s.draft(ps.key)
	d.text = "fix test in promptopt"

	tt := ui.NewTester(func(c *ui.Context) {
		a.hdcComposer(c, p, s, ps, herdr.ChatState{})
	}, 600, 300)
	tt.Frame()

	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("click herdr optimize: %v", err)
	}
	tt.Frame()

	select {
	case fn := <-posts:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for herdr optimize callback")
	}
	tt.Frame()

	if gotMode != "herdr" {
		t.Fatalf("expected mode=herdr, got %q", gotMode)
	}
	if !strings.Contains(d.text, "server-go/internal/promptopt") {
		t.Fatalf("herdr draft not updated: %q", d.text)
	}

	if err := tt.Click("Undo optimization"); err != nil {
		t.Fatalf("click herdr undo: %v", err)
	}
	tt.Frame()
	if d.text != "fix test in promptopt" {
		t.Fatalf("herdr undo did not restore draft: %q", d.text)
	}
}

func TestPromptOptimizeWhileStreamingAndUndo(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

	reqs := make(chan api.PromptOptimizeRequest, 4)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		var req api.PromptOptimizeRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		reqs <- req
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{
			Prompt: "Optimized follow-up: " + req.Prompt,
			Model:  "openai:gpt-4o-mini",
		})
	}))
	defer srv.Close()

	a := New()
	t.Cleanup(a.Close)
	a.client = api.NewClient(srv.URL)
	a.current = "th-stream"
	a.defaultModel = "openai:gpt-5"
	a.cmpInit()
	a.cmp.modelsSig = a.cmpModelsSig()
	a.cmp.listsAt = time.Now()
	a.generating["th-stream"] = true
	a.draft["th-stream"] = "check edge cases too"

	posts := make(chan func(), 64)
	a.post = func(fn func()) { posts <- fn }
	drainUntil := func(cond func() bool) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for !cond() {
			select {
			case fn := <-posts:
				fn()
			case <-deadline:
				t.Fatal("timed out waiting for async callback")
			}
		}
	}

	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(700).Height(240).Children(func() {
			a.composer(c, p, false)
		})
	}, 720, 260)
	tt.Frame()

	// Optimize prompt is enabled and works while the session is streaming.
	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("click optimize while streaming: %v", err)
	}
	tt.Frame()
	if !a.poEntry("chat:th-stream").loading {
		t.Fatal("expected loading state after click while streaming")
	}

	drainUntil(func() bool { return !a.poEntry("chat:th-stream").loading })
	tt.Frame()

	if calls.Load() != 1 {
		t.Fatalf("expected 1 optimize request, got %d", calls.Load())
	}
	gotReq := <-reqs
	if gotReq.ThreadID != "th-stream" || gotReq.Mode != "chat" || gotReq.Prompt != "check edge cases too" {
		t.Fatalf("unexpected request: %+v", gotReq)
	}
	if a.draft["th-stream"] != "Optimized follow-up: check edge cases too" {
		t.Fatalf("draft not updated while streaming: %q", a.draft["th-stream"])
	}

	// Undo appears and restores original draft while still streaming.
	if err := tt.Click("Undo optimization"); err != nil {
		t.Fatalf("click undo while streaming: %v", err)
	}
	tt.Frame()
	if a.draft["th-stream"] != "check edge cases too" {
		t.Fatalf("undo while streaming did not restore draft: %q", a.draft["th-stream"])
	}
	if a.poEntry("chat:th-stream").undo != nil {
		t.Fatal("undo state should clear after revert")
	}

	// Transitioning generating true -> false mid-flight still applies cleanly.
	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("second optimize click: %v", err)
	}
	tt.Frame()
	delete(a.generating, "th-stream")
	drainUntil(func() bool { return !a.poEntry("chat:th-stream").loading })
	tt.Frame()
	if a.draft["th-stream"] != "Optimized follow-up: check edge cases too" {
		t.Fatalf("draft not updated across generating->false transition: %q", a.draft["th-stream"])
	}
}

func TestPromptOptimizeSubmitFollowUpCancelsInFlight(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

	for _, tc := range []struct {
		name     string
		behavior string
		btnLabel string
		wantQ    int
	}{
		{name: "queue", behavior: "queue", btnLabel: "Queue message", wantQ: 1},
		{name: "steer", behavior: "steer", btnLabel: "Steer", wantQ: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan struct{}, 1)
			release := make(chan struct{})
			wsConnected := make(chan struct{}, 1)
			wsSent := make(chan string, 4)
			var canceled atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/ws" {
					c, err := websocket.Accept(w, r, nil)
					if err != nil {
						return
					}
					defer c.CloseNow()
					select {
					case wsConnected <- struct{}{}:
					default:
					}
					for {
						_, b, err := c.Read(r.Context())
						if err != nil {
							return
						}
						wsSent <- string(b)
					}
				}
				if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
					http.NotFound(w, r)
					return
				}
				_, _ = io.Copy(io.Discard, r.Body)
				select {
				case started <- struct{}{}:
				default:
				}
				select {
				case <-r.Context().Done():
					canceled.Store(true)
				case <-release:
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{
						Prompt: "STALE OPTIMIZED TEXT",
					})
				}
			}))
			t.Cleanup(func() {
				close(release)
				srv.Close()
			})

			a := New()
			a.client = api.NewClient(srv.URL)
			sock := &api.Socket{URL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"}
			a.socket = sock
			sockCtx, sockCancel := context.WithCancel(context.Background())
			sockDone := make(chan struct{})
			go func() { defer close(sockDone); sock.Run(sockCtx) }()
			t.Cleanup(func() { sockCancel(); <-sockDone; a.Close() })
			select {
			case <-wsConnected:
			case <-time.After(2 * time.Second):
				t.Fatal("test websocket never connected")
			}

			a.current = "th-follow"
			a.defaultModel = "openai:gpt-5"
			a.settingsTree = map[string]any{"chat": map[string]any{"followUpBehavior": tc.behavior}}
			a.cmpInit()
			a.cmp.modelsSig = a.cmpModelsSig()
			a.cmp.listsAt = time.Now()
			a.generating["th-follow"] = true
			a.draft["th-follow"] = "draft follow up"

			posts := make(chan func(), 64)
			a.post = func(fn func()) {
				select {
				case posts <- fn:
				default:
				}
			}

			p := theme.Light()
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Width(700).Height(240).Children(func() {
					a.composer(c, p, false)
				})
			}, 720, 260)
			tt.Frame()

			if err := tt.Click("Optimize prompt"); err != nil {
				t.Fatalf("click optimize: %v", err)
			}
			tt.Frame()
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("server never received optimize request")
			}

			// Submitting the follow-up while optimize is in-flight cancels it.
			if err := tt.Click(tc.btnLabel); err != nil {
				t.Fatalf("click %s: %v", tc.btnLabel, err)
			}
			tt.Frame()

			if a.poEntry("chat:th-follow").loading {
				t.Fatal("expected optimize loading=false immediately after follow-up submit")
			}
			if a.draft["th-follow"] != "" {
				t.Fatalf("expected cleared draft after submit, got %q", a.draft["th-follow"])
			}
			if len(a.cmp.queue["th-follow"]) != tc.wantQ {
				t.Fatalf("queue len=%d, want %d", len(a.cmp.queue["th-follow"]), tc.wantQ)
			}
			if tc.behavior == "steer" {
				select {
				case msg := <-wsSent:
					if !strings.Contains(msg, `"steer_generation"`) || !strings.Contains(msg, "draft follow up") {
						t.Fatalf("unexpected steer payload: %s", msg)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("timed out waiting for steer_generation over websocket")
				}
			}
			deadline := time.Now().Add(2 * time.Second)
			for !canceled.Load() && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if !canceled.Load() {
				t.Fatal("in-flight optimize HTTP request was not canceled on follow-up submit")
			}

			// Drain any queued callbacks; cleared draft must not be overwritten
			// and explicit submit must not emit a mid-flight-edit notice.
			for len(posts) > 0 {
				(<-posts)()
			}
			if a.draft["th-follow"] != "" {
				t.Fatalf("stale optimize callback overwrote cleared draft: %q", a.draft["th-follow"])
			}
			if len(a.toasts) != 0 {
				t.Fatalf("expected no toasts after submit cancel, got %+v", a.toasts)
			}
		})
	}
}

func TestPromptOptimizeDisabledWhileSubmitting(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/prompt/optimize" {
			calls.Add(1)
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	a := New()
	t.Cleanup(a.Close)
	a.client = api.NewClient(srv.URL)
	posts := make(chan func(), 64)
	a.post = func(fn func()) {
		select {
		case posts <- fn:
		default:
		}
	}
	a.current = ""
	a.defaultModel = "openai:gpt-5"
	a.cmpInit()
	a.cmp.modelsSig = a.cmpModelsSig()
	a.cmp.listsAt = time.Now()
	a.cmp.submitting = true
	a.draft[""] = "optimized draft"
	a.poEntry("chat:").undo = &promptOptUndo{
		original:  "raw draft",
		optimized: "optimized draft",
	}

	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(700).Height(240).Children(func() {
			a.composer(c, p, false)
		})
	}, 720, 260)
	tt.Frame()

	// Undo button must be hidden while submitting.
	if err := tt.Click("Undo optimization"); err == nil {
		t.Fatal("expected Undo optimization button to be hidden while submitting")
	}
	// Clicking Optimize prompt must be a no-op while submitting (button remains rendered & disabled).
	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("expected Optimize prompt button to remain rendered while submitting: %v", err)
	}
	tt.Frame()
	if a.poEntry("chat:").loading || calls.Load() != 0 {
		t.Fatalf("optimize started while submitting: loading=%v calls=%d", a.poEntry("chat:").loading, calls.Load())
	}

	// Blank side chat creation (ux34Busy[draftKey]) also disables optimize & undo.
	draftKey := ux34DraftKey("parent-1")
	ux34Busy[draftKey] = true
	t.Cleanup(func() { delete(ux34Busy, draftKey) })
	a.cmp.submitting = false
	a.current = draftKey
	a.draft[draftKey] = "optimized side draft"
	a.poEntry("chat:" + draftKey).undo = &promptOptUndo{
		original:  "raw side draft",
		optimized: "optimized side draft",
	}
	tt.Frame()

	if err := tt.Click("Undo optimization"); err == nil {
		t.Fatal("expected Undo optimization button to be hidden while side chat is creating")
	}
	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("expected Optimize prompt button to remain rendered while side chat is creating: %v", err)
	}
	tt.Frame()
	if a.poEntry("chat:"+draftKey).loading || calls.Load() != 0 {
		t.Fatalf("optimize started while side chat creating: loading=%v calls=%d", a.poEntry("chat:"+draftKey).loading, calls.Load())
	}
}

func TestPromptOptimizeStashCancelsInFlight(t *testing.T) {
	t.Run("stash_push_and_unstash_prevents_stale_overwrite", func(t *testing.T) {
		t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{
				Prompt: "STALE OPTIMIZED TEXT",
			})
		}))
		defer srv.Close()

		a := New()
		t.Cleanup(a.Close)
		a.client = api.NewClient(srv.URL)
		a.current = "th-stash"
		a.defaultModel = "openai:gpt-5"
		a.stash = stashState{loaded: true}
		a.cmpInit()
		a.cmp.modelsSig = a.cmpModelsSig()
		a.cmp.listsAt = time.Now()
		a.draft["th-stash"] = "original draft"

		posts := make(chan func(), 16)
		a.post = func(fn func()) { posts <- fn }

		// Server responds immediately; capture the queued UI callback after
		// initial frame setup so we simulate a 200 OK racing with Cmd+S.
		p := theme.Light()
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(700).Height(280).Children(func() {
				a.composer(c, p, false)
			})
		}, 720, 300)
		tt.Frame()
		for len(posts) > 0 {
			(<-posts)()
		}

		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize: %v", err)
		}
		tt.Frame()
		if !a.poEntry("chat:th-stash").loading {
			t.Fatal("expected loading=true after click")
		}
		var staleCB func()
		select {
		case staleCB = <-posts:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for raced optimize callback")
		}

		// Cmd+S stashes the draft and cancels the in-flight optimization.
		tt.Advance(16 * time.Millisecond)
		tt.Key(ui.Cmd, ui.KeyS)
		tt.Frame()
		if a.draft["th-stash"] != "" || len(a.stash.entries) != 1 {
			t.Fatalf("stash push failed: draft=%q entries=%d", a.draft["th-stash"], len(a.stash.entries))
		}
		if a.poEntry("chat:th-stash").loading {
			t.Fatal("expected loading=false immediately after stash push")
		}

		// Second Cmd+S unstashes the exact original draft (a.draft[key] == raw).
		tt.Advance(16 * time.Millisecond)
		tt.Key(ui.Cmd, ui.KeyS)
		tt.Frame()
		if a.draft["th-stash"] != "original draft" || len(a.stash.entries) != 0 {
			t.Fatalf("unstash failed: draft=%q entries=%d", a.draft["th-stash"], len(a.stash.entries))
		}

		// Execute the raced stale callback: it must be ignored (no overwrite, no notice).
		staleCB()
		for len(posts) > 0 {
			(<-posts)()
		}
		if a.draft["th-stash"] != "original draft" {
			t.Fatalf("stale optimize overwrote unstashed draft: %q", a.draft["th-stash"])
		}
		if a.poEntry("chat:th-stash").undo != nil {
			t.Fatal("unexpected undo state after canceled optimize")
		}
		if len(a.toasts) != 0 {
			t.Fatalf("expected no mid-flight notice after stash cancel, got %+v", a.toasts)
		}
	})

	t.Run("stash_cancels_blocking_http_and_list_restore_cancels", func(t *testing.T) {
		t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

		started := make(chan struct{}, 2)
		shutdown := make(chan struct{})
		var canceled atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
				canceled.Add(1)
			case <-shutdown:
			}
		}))
		defer func() {
			close(shutdown)
			srv.Close()
		}()

		a := New()
		t.Cleanup(a.Close)
		a.client = api.NewClient(srv.URL)
		a.current = "th-stash-list"
		a.defaultModel = "openai:gpt-5"
		a.stash = stashState{
			loaded: true,
			entries: []stashEntry{
				{ID: "s1", Text: "first stashed", At: time.Now().UnixMilli()},
				{ID: "s2", Text: "second stashed", At: time.Now().UnixMilli()},
			},
		}
		a.cmpInit()
		a.cmp.modelsSig = a.cmpModelsSig()
		a.cmp.listsAt = time.Now()
		a.draft["th-stash-list"] = "active draft"

		posts := make(chan func(), 16)
		a.post = func(fn func()) { posts <- fn }

		p := theme.Light()
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(700).Height(340).Children(func() {
				a.composer(c, p, false)
			})
		}, 720, 360)
		tt.Frame()

		// Open stash list while optimizing, then click a row to restore.
		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize: %v", err)
		}
		tt.Frame()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("server never received optimize request")
		}

		if err := tt.Click("Stash 2"); err != nil {
			t.Fatalf("open stash list: %v", err)
		}
		tt.Frame()
		if err := tt.Click("Restore stashed message: first stashed"); err != nil {
			t.Fatalf("click stash restore: %v", err)
		}
		tt.Frame()
		if a.poEntry("chat:th-stash-list").loading {
			t.Fatal("expected loading=false after stash row restore")
		}
		if a.draft["th-stash-list"] != "active draft\n\nfirst stashed" {
			t.Fatalf("unexpected draft after stash row restore: %q", a.draft["th-stash-list"])
		}

		deadline := time.Now().Add(2 * time.Second)
		for canceled.Load() < 1 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if canceled.Load() < 1 {
			t.Fatal("HTTP context was not canceled on stash row restore")
		}

		// Also test Enter restore inside the open stash list.
		a.stash.open = true
		a.stash.hi = 0
		a.stash.shown = a.draft["th-stash-list"]
		tt.Frame()
		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("second optimize click: %v", err)
		}
		tt.Frame()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("server never received second optimize request")
		}
		if err := tt.Click("Type a message..."); err != nil {
			t.Fatalf("focus composer: %v", err)
		}
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if a.poEntry("chat:th-stash-list").loading {
			t.Fatal("expected loading=false after stash list Enter restore")
		}
		if a.draft["th-stash-list"] != "active draft\n\nfirst stashed\n\nsecond stashed" {
			t.Fatalf("unexpected draft after stash list Enter restore: %q", a.draft["th-stash-list"])
		}
		if len(a.stash.entries) != 0 {
			t.Fatalf("expected 0 remaining stash entries after Enter restore, got %d", len(a.stash.entries))
		}
		deadline = time.Now().Add(2 * time.Second)
		for canceled.Load() < 2 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if canceled.Load() < 2 {
			t.Fatal("HTTP context was not canceled on stash list Enter restore")
		}
		for len(posts) > 0 {
			(<-posts)()
		}
		if len(a.toasts) != 0 {
			t.Fatalf("expected no toasts after stash cancels, got %+v", a.toasts)
		}
	})
}

func TestPromptOptimizeHistoryNavCancelsInFlight(t *testing.T) {
	t.Run("chat", func(t *testing.T) {
		t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
		old := cmpHistory
		cmpHistory = &inputHistory{
			pref:   "composer.history.byChat",
			loaded: true,
			boxes:  []*inputHistoryBox{{Box: "th-hist", Items: []string{"first", "second"}}},
		}
		defer func() { cmpHistory = old }()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{Prompt: "STALE OPTIMIZED"})
		}))
		defer srv.Close()

		a := New()
		t.Cleanup(a.Close)
		a.client = api.NewClient(srv.URL)
		a.current = "th-hist"
		a.defaultModel = "openai:gpt-5"
		a.cmpInit()
		a.cmp.modelsSig = a.cmpModelsSig()
		a.cmp.listsAt = time.Now()

		posts := make(chan func(), 64)
		a.post = func(fn func()) { posts <- fn }

		p := theme.Light()
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(700).Height(260).Children(func() {
				a.composer(c, p, false)
			})
		}, 720, 280)
		tt.Frame()
		tt.Frame()

		// Up recalls "second" into the composer.
		tt.Key(0, ui.KeyUp)
		tt.Frame()
		if a.draft["th-hist"] != "second" {
			t.Fatalf("after Up: draft=%q, want %q", a.draft["th-hist"], "second")
		}
		for len(posts) > 0 {
			(<-posts)()
		}

		// Start optimize on "second"; capture raced response callback.
		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize: %v", err)
		}
		tt.Frame()
		var staleCB func()
		select {
		case staleCB = <-posts:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for raced optimize callback")
		}

		// Refocus composer and step Up ("first") then Down back to "second" (== raw).
		if err := tt.Click("Type a message..."); err != nil {
			t.Fatalf("focus composer: %v", err)
		}
		tt.Frame()
		tt.Key(0, ui.KeyUp)
		tt.Frame()
		if a.draft["th-hist"] != "first" {
			t.Fatalf("after second Up: draft=%q, want %q", a.draft["th-hist"], "first")
		}
		if a.poEntry("chat:th-hist").loading {
			t.Fatal("expected loading=false immediately after history Up")
		}

		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if a.draft["th-hist"] != "second" {
			t.Fatalf("after Down: draft=%q, want %q", a.draft["th-hist"], "second")
		}

		// Stale callback must not overwrite "second" or emit a notice.
		staleCB()
		for len(posts) > 0 {
			(<-posts)()
		}
		if a.draft["th-hist"] != "second" {
			t.Fatalf("stale optimize overwrote history draft: %q", a.draft["th-hist"])
		}
		if len(a.toasts) != 0 {
			t.Fatalf("expected no toasts after history cancel, got %+v", a.toasts)
		}
	})

	t.Run("herdr", func(t *testing.T) {
		t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
		old := hdcHistory
		hdcHistory = &inputHistory{
			pref:   "herdr.composer.history.byPane",
			loaded: true,
			boxes:  []*inputHistoryBox{{Box: "h:hist", Items: []string{"ls", "git status"}}},
		}
		defer func() { hdcHistory = old }()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{Prompt: "STALE HERDR OPTIMIZED"})
		}))
		defer srv.Close()

		a := New()
		a.client = api.NewClient(srv.URL)
		posts := make(chan func(), 16)
		a.post = func(fn func()) { posts <- fn }

		p := theme.Light()
		s := &hdcState{panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
		ps := &hdcPaneSt{key: "h:hist", sel: &hdcSel{Pane: herdr.ChatPane{ID: "p1"}}, focusComposer: true}
		d := s.draft(ps.key)

		tt := ui.NewTester(func(c *ui.Context) {
			a.hdcComposer(c, p, s, ps, herdr.ChatState{})
		}, 600, 300)
		tt.Frame()
		tt.Frame()

		tt.Key(0, ui.KeyUp)
		tt.Frame()
		if d.text != "git status" {
			t.Fatalf("after Up: text=%q", d.text)
		}

		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click herdr optimize: %v", err)
		}
		tt.Frame()
		var staleCB func()
		select {
		case staleCB = <-posts:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for herdr raced callback")
		}

		ps.focusComposer = true
		tt.Frame()
		tt.Key(0, ui.KeyUp)
		tt.Frame()
		if d.text != "ls" {
			t.Fatalf("after second Up: text=%q", d.text)
		}
		if a.poEntry("herdr:h:hist").loading {
			t.Fatal("expected herdr loading=false after history Up")
		}
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if d.text != "git status" {
			t.Fatalf("after Down: text=%q", d.text)
		}

		staleCB()
		for len(posts) > 0 {
			(<-posts)()
		}
		if d.text != "git status" {
			t.Fatalf("stale herdr optimize overwrote history text: %q", d.text)
		}
		if len(a.toasts) != 0 {
			t.Fatalf("expected no toasts after herdr history cancel, got %+v", a.toasts)
		}
	})
}

func TestPromptOptimizeQueueEditCancelsInFlight(t *testing.T) {
	t.Run("click_row", func(t *testing.T) {
		t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{Prompt: "STALE OPTIMIZED"})
		}))
		defer srv.Close()

		a := New()
		t.Cleanup(a.Close)
		a.client = api.NewClient(srv.URL)
		a.current = "th-qedit"
		a.defaultModel = "openai:gpt-5"
		a.cmpInit()
		a.cmp.modelsSig = a.cmpModelsSig()
		a.cmp.listsAt = time.Now()
		a.generating["th-qedit"] = true
		a.cmp.queue["th-qedit"] = []*cmpQueued{{id: "q1", content: "queued follow-up"}}
		a.draft["th-qedit"] = "next draft"

		posts := make(chan func(), 64)
		a.post = func(fn func()) { posts <- fn }

		p := theme.Light()
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(700).Height(340).Children(func() {
				a.composer(c, p, false)
			})
		}, 720, 360)
		tt.Frame()
		for len(posts) > 0 {
			(<-posts)()
		}

		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize: %v", err)
		}
		tt.Frame()
		var staleCB func()
		select {
		case staleCB = <-posts:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for raced optimize callback")
		}

		// Clicking the queued message row enters queue-edit and cancels optimize.
		if err := tt.Click("queued follow-up"); err != nil {
			t.Fatalf("click queued row: %v", err)
		}
		tt.Frame()
		if a.cmp.editID != "q1" {
			t.Fatalf("expected editID=q1, got %q", a.cmp.editID)
		}
		if a.poEntry("chat:th-qedit").loading {
			t.Fatal("expected loading=false immediately after queue-edit click")
		}

		staleCB()
		for len(posts) > 0 {
			(<-posts)()
		}
		if a.draft["th-qedit"] != "next draft" {
			t.Fatalf("stale optimize overwrote draft during queue-edit: %q", a.draft["th-qedit"])
		}
		if len(a.toasts) != 0 {
			t.Fatalf("expected no toasts after queue-edit cancel, got %+v", a.toasts)
		}
	})

	t.Run("alt_up_shortcut", func(t *testing.T) {
		t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

		started := make(chan struct{}, 1)
		shutdown := make(chan struct{})
		var canceled atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
				canceled.Store(true)
			case <-shutdown:
			}
		}))
		defer func() {
			close(shutdown)
			srv.Close()
		}()

		a := New()
		t.Cleanup(a.Close)
		a.client = api.NewClient(srv.URL)
		a.current = "th-qkey"
		a.defaultModel = "openai:gpt-5"
		a.cmpInit()
		a.cmp.modelsSig = a.cmpModelsSig()
		a.cmp.listsAt = time.Now()
		a.generating["th-qkey"] = true
		a.cmp.queue["th-qkey"] = []*cmpQueued{{id: "q1", content: "queued via alt-up"}}
		a.draft["th-qkey"] = "draft in box"

		posts := make(chan func(), 16)
		a.post = func(fn func()) { posts <- fn }

		p := theme.Light()
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(700).Height(340).Children(func() {
				a.composer(c, p, false)
			})
		}, 720, 360)
		tt.Frame()

		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize: %v", err)
		}
		tt.Frame()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("server never received optimize request")
		}

		// Focus composer with caret at 0 and press Alt+Up to edit last queued item.
		if err := tt.Click("Type a message..."); err != nil {
			t.Fatalf("focus composer: %v", err)
		}
		a.cmp.caret, a.cmp.caretKey = 0, "th-qkey"
		tt.Frame()
		tt.Key(ui.Alt, ui.KeyUp)
		tt.Frame()

		if a.cmp.editID != "q1" {
			t.Fatalf("Alt+Up did not enter queue edit: editID=%q", a.cmp.editID)
		}
		if a.poEntry("chat:th-qkey").loading {
			t.Fatal("expected loading=false immediately after Alt+Up queue-edit")
		}
		deadline := time.Now().Add(2 * time.Second)
		for !canceled.Load() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if !canceled.Load() {
			t.Fatal("in-flight HTTP request was not canceled on Alt+Up queue-edit")
		}
		for len(posts) > 0 {
			(<-posts)()
		}
		if a.draft["th-qkey"] != "draft in box" {
			t.Fatalf("draft corrupted after Alt+Up queue-edit: %q", a.draft["th-qkey"])
		}
		if len(a.toasts) != 0 {
			t.Fatalf("expected no toasts after Alt+Up queue-edit cancel, got %+v", a.toasts)
		}
	})
}

func TestPromptOptimizeMidFlightEditShowsNotice(t *testing.T) {
	t.Run("chat_en_and_zh", func(t *testing.T) {
		prevLang := i18n.Tag()
		defer i18n.SetLanguage(prevLang)

		for _, tc := range []struct {
			lang string
			want string
		}{
			{lang: "en", want: "Draft changed — optimization discarded"},
			{lang: "zh-CN", want: "草稿已修改，已放弃本次优化"},
		} {
			t.Run(tc.lang, func(t *testing.T) {
				t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
				i18n.SetLanguage(tc.lang)

				release := make(chan struct{})
				var releaseOnce sync.Once
				releaseNow := func() { releaseOnce.Do(func() { close(release) }) }
				started := make(chan struct{}, 1)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
						http.NotFound(w, r)
						return
					}
					_, _ = io.Copy(io.Discard, r.Body)
					select {
					case started <- struct{}{}:
					default:
					}
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{
						Prompt: "OPTIMIZED SHOULD BE DISCARDED",
					})
				}))
				defer srv.Close()
				defer releaseNow()

				a := New()
				t.Cleanup(a.Close)
				a.client = api.NewClient(srv.URL)
				a.current = "th-edit"
				a.defaultModel = "openai:gpt-5"
				a.cmpInit()
				a.cmp.modelsSig = a.cmpModelsSig()
				a.cmp.listsAt = time.Now()
				a.draft["th-edit"] = "initial draft"

				posts := make(chan func(), 64)
				a.post = func(fn func()) { posts <- fn }

				p := theme.Light()
				tt := ui.NewTester(func(c *ui.Context) {
					ui.Column(c).Width(700).Height(240).Children(func() {
						a.composer(c, p, false)
					})
				}, 720, 260)
				tt.Frame()

				if err := tt.Click(i18n.T("chat.optimizePrompt", "Optimize prompt")); err != nil {
					t.Fatalf("click optimize: %v", err)
				}
				tt.Frame()
				select {
				case <-started:
				case <-time.After(2 * time.Second):
					t.Fatal("server never received optimize request")
				}

				// User types 1 character mid-flight while optimization is running.
				if err := tt.Click(i18n.T("chat.typing", "Type a message...")); err != nil {
					t.Fatalf("focus composer: %v", err)
				}
				a.cmp.caret, a.cmp.caretKey = len("initial draft"), "th-edit"
				tt.Frame()
				tt.Type("!")
				tt.Frame()
				if a.draft["th-edit"] != "initial draft!" {
					t.Fatalf("mid-flight edit did not update draft: %q", a.draft["th-edit"])
				}

				// Server finishes: spinner stops, edited draft stays, subtle notice appears.
				releaseNow()
				deadline := time.After(2 * time.Second)
				for a.poEntry("chat:th-edit").loading {
					select {
					case fn := <-posts:
						fn()
					case <-deadline:
						t.Fatal("timed out waiting for optimize callback")
					}
				}
				tt.Frame()

				if a.poEntry("chat:th-edit").loading {
					t.Fatal("expected spinner stopped after mid-flight discard")
				}
				if a.poEntry("chat:th-edit").undo != nil {
					t.Fatal("expected no undo entry when optimization was discarded")
				}
				if a.draft["th-edit"] != "initial draft!" {
					t.Fatalf("edited draft was overwritten: %q", a.draft["th-edit"])
				}
				if len(a.toasts) != 1 {
					t.Fatalf("expected 1 discard notice toast, got %+v", a.toasts)
				}
				if a.toasts[0].kind != toastPlain || a.toasts[0].title != tc.want {
					t.Fatalf("unexpected discard toast: kind=%v title=%q want=%q", a.toasts[0].kind, a.toasts[0].title, tc.want)
				}
			})
		}
	})

	t.Run("herdr_mid_flight_edit_shows_notice", func(t *testing.T) {
		t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
		prevLang := i18n.Tag()
		i18n.SetLanguage("en")
		defer i18n.SetLanguage(prevLang)

		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseNow := func() { releaseOnce.Do(func() { close(release) }) }
		started := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{
				Prompt: "OPTIMIZED HERDR SHOULD BE DISCARDED",
			})
		}))
		defer srv.Close()
		defer releaseNow()

		a := New()
		a.client = api.NewClient(srv.URL)
		posts := make(chan func(), 16)
		a.post = func(fn func()) { posts <- fn }

		p := theme.Light()
		s := &hdcState{panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
		ps := &hdcPaneSt{key: "h:edit", sel: &hdcSel{Pane: herdr.ChatPane{ID: "p1"}}}
		d := s.draft(ps.key)
		d.text = "fix test"

		tt := ui.NewTester(func(c *ui.Context) {
			a.hdcComposer(c, p, s, ps, herdr.ChatState{})
		}, 600, 300)
		tt.Frame()

		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click herdr optimize: %v", err)
		}
		tt.Frame()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("server never received herdr optimize request")
		}

		// User edits the Herdr draft mid-flight.
		d.text = "fix test now"
		releaseNow()
		deadline := time.After(2 * time.Second)
		for a.poEntry("herdr:h:edit").loading {
			select {
			case fn := <-posts:
				fn()
			case <-deadline:
				t.Fatal("timed out waiting for herdr optimize callback")
			}
		}
		tt.Frame()

		if a.poEntry("herdr:h:edit").loading {
			t.Fatal("expected herdr spinner stopped")
		}
		if d.text != "fix test now" {
			t.Fatalf("herdr edited draft was overwritten: %q", d.text)
		}
		if len(a.toasts) != 1 || a.toasts[0].kind != toastPlain || a.toasts[0].title != "Draft changed — optimization discarded" {
			t.Fatalf("expected subtle discard toast for herdr, got %+v", a.toasts)
		}
	})

	t.Run("explicit_cancel_and_msg_edit_emit_no_notice", func(t *testing.T) {
		t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
		prevLang := i18n.Tag()
		i18n.SetLanguage("en")
		defer i18n.SetLanguage(prevLang)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{Prompt: "STALE OPTIMIZED"})
		}))
		defer srv.Close()

		a := New()
		t.Cleanup(a.Close)
		a.client = api.NewClient(srv.URL)
		a.current = "th-cancel"
		a.defaultModel = "openai:gpt-5"
		a.draft["th-cancel"] = "original"

		posts := make(chan func(), 16)
		a.post = func(fn func()) { posts <- fn }

		p := theme.Light()
		tt := ui.NewTester(func(c *ui.Context) {
			txt := a.draft["th-cancel"]
			ui.Row(c).Width(400).Height(40).Children(func() {
				a.poAction(c, p, "th-cancel", "openai:gpt-5", &txt, false)
			})
			a.draft["th-cancel"] = txt
		}, 420, 80)
		tt.Frame()

		// Explicit cancel click + subsequent draft edit must never emit discard notice.
		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize: %v", err)
		}
		tt.Frame()
		staleCB := recvPost(t, posts)
		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click cancel: %v", err)
		}
		tt.Frame()
		a.draft["th-cancel"] = "changed after explicit cancel"
		staleCB()
		if len(a.toasts) != 0 {
			t.Fatalf("expected no toast after explicit cancel, got %+v", a.toasts)
		}

		// msgStartEdit / msgCancelEdit also cancel cleanly with no discard notice.
		a.draft["th-cancel"] = "before edit"
		tt.Frame()
		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize 2: %v", err)
		}
		tt.Frame()
		staleCB2 := recvPost(t, posts)
		a.msgStartEdit("th-cancel", &api.Message{
			ID:      "m1",
			Message: api.UIMessage{Role: "user", Parts: []api.Part{{Type: "text", Text: "before edit"}}},
		})
		if a.poEntry("chat:th-cancel").loading {
			t.Fatal("msgStartEdit did not cancel optimize")
		}
		staleCB2()
		if a.draft["th-cancel"] != "before edit" || len(a.toasts) != 0 {
			t.Fatalf("msgStartEdit stale callback failed: draft=%q toasts=%+v", a.draft["th-cancel"], a.toasts)
		}

		tt.Frame()
		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize 3: %v", err)
		}
		tt.Frame()
		staleCB3 := recvPost(t, posts)
		a.msgCancelEdit()
		if a.poEntry("chat:th-cancel").loading {
			t.Fatal("msgCancelEdit did not cancel optimize")
		}
		staleCB3()
		if a.draft["th-cancel"] != "" || len(a.toasts) != 0 {
			t.Fatalf("msgCancelEdit stale callback failed: draft=%q toasts=%+v", a.draft["th-cancel"], a.toasts)
		}
	})
}

func recvPost(t *testing.T, posts <-chan func()) func() {
	t.Helper()
	select {
	case fn := <-posts:
		return fn
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for posted UI callback")
		return nil
	}
}

func TestPromptOptimizeHerdrEditAndLifecycleCancels(t *testing.T) {
	t.Run("herdr_edit_start_escape_banner_and_send", func(t *testing.T) {
		t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
		prevLang := i18n.Tag()
		i18n.SetLanguage("en")
		defer i18n.SetLanguage(prevLang)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{Prompt: "STALE HERDR OPTIMIZED"})
		}))
		defer srv.Close()

		a := New()
		t.Cleanup(a.Close)
		a.client = api.NewClient(srv.URL)
		posts := make(chan func(), 64)
		a.post = func(fn func()) { posts <- fn }

		p := theme.Light()
		s := a.hdcSt()
		ps := &hdcPaneSt{
			key: "h:edit-life",
			sel: &hdcSel{
				HostID: "h",
				Pane:   herdr.ChatPane{ID: "p1", Agent: "claude", AgentStatus: "idle"},
			},
		}
		d := s.draft(ps.key)
		d.text = "original draft"

		tt := ui.NewTester(func(c *ui.Context) {
			a.hdcComposer(c, p, s, ps, herdr.ChatState{})
		}, 640, 320)
		tt.Frame()
		for len(posts) > 0 {
			(<-posts)()
		}

		// 1. hdcStartEdit cancels in-flight optimization even when edited text matches raw.
		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize (start edit): %v", err)
		}
		tt.Frame()
		staleStart := recvPost(t, posts)
		a.hdcStartEdit(ps, &herdr.ChatItem{ID: "u1", Text: "original draft"})
		if a.poEntry("herdr:h:edit-life").loading {
			t.Fatal("hdcStartEdit did not cancel optimize")
		}
		staleStart()
		if d.text != "original draft" || d.edit != "u1" || len(a.toasts) != 0 {
			t.Fatalf("stale callback after hdcStartEdit: text=%q edit=%q toasts=%+v", d.text, d.edit, a.toasts)
		}

		// 2. Window-level Esc (hdcEditEscape) cancels in-flight optimization during edit.
		tt.Frame()
		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize (window esc): %v", err)
		}
		tt.Frame()
		staleWinEsc := recvPost(t, posts)
		a.cmp.hdcEdit, a.cmp.hdcEditKey = d, ps.key
		if !a.hdcEditEscape() {
			t.Fatal("expected hdcEditEscape to return true")
		}
		if a.poEntry("herdr:h:edit-life").loading {
			t.Fatal("hdcEditEscape did not cancel optimize")
		}
		staleWinEsc()
		if d.edit != "" || d.text != "original draft" || len(a.toasts) != 0 {
			t.Fatalf("stale callback after hdcEditEscape: text=%q edit=%q toasts=%+v", d.text, d.edit, a.toasts)
		}

		// 3. Composer OnTextKey(KeyEscape) cancels in-flight optimization during edit.
		a.hdcStartEdit(ps, &herdr.ChatItem{ID: "u2", Text: "edited text"})
		tt.Frame()
		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize (composer esc): %v", err)
		}
		tt.Frame()
		staleCompEsc := recvPost(t, posts)
		d.focus = true
		tt.Frame()
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if a.poEntry("herdr:h:edit-life").loading {
			t.Fatal("composer Esc did not cancel optimize")
		}
		staleCompEsc()
		if d.edit != "" || d.text != "original draft" || len(a.toasts) != 0 {
			t.Fatalf("stale callback after composer Esc: text=%q edit=%q toasts=%+v", d.text, d.edit, a.toasts)
		}

		// 4. hdcEditBanner Cancel button cancels in-flight optimization.
		a.hdcStartEdit(ps, &herdr.ChatItem{ID: "u3", Text: "banner edit text"})
		tt.Frame()
		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize (banner cancel): %v", err)
		}
		tt.Frame()
		staleBanner := recvPost(t, posts)
		if err := tt.Click("Cancel"); err != nil {
			t.Fatalf("click edit banner cancel: %v", err)
		}
		tt.Frame()
		if a.poEntry("herdr:h:edit-life").loading {
			t.Fatal("hdcEditBanner Cancel did not cancel optimize")
		}
		staleBanner()
		if d.edit != "" || d.text != "original draft" || len(a.toasts) != 0 {
			t.Fatalf("stale callback after banner cancel: text=%q edit=%q toasts=%+v", d.text, d.edit, a.toasts)
		}

		// 5. hdcSendEdit cancels in-flight optimization before rewinding/sending.
		a.hdcStartEdit(ps, &herdr.ChatItem{ID: "u4", Text: "send edit text"})
		tt.Frame()
		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize (send edit): %v", err)
		}
		tt.Frame()
		staleSend := recvPost(t, posts)
		a.hdcSendEdit(ps, d, "send edit text", func(string) {})
		if a.poEntry("herdr:h:edit-life").loading {
			t.Fatal("hdcSendEdit did not cancel optimize")
		}
		staleSend()
		if d.text != "" || len(a.toasts) != 0 {
			t.Fatalf("stale callback after hdcSendEdit: text=%q toasts=%+v", d.text, a.toasts)
		}
	})

	t.Run("herdr_tab_ghost_accept_cancels", func(t *testing.T) {
		t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
		prevLang := i18n.Tag()
		i18n.SetLanguage("en")
		defer i18n.SetLanguage(prevLang)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{Prompt: "STALE GHOST OPTIMIZED"})
		}))
		defer srv.Close()

		a := New()
		t.Cleanup(a.Close)
		a.client = api.NewClient(srv.URL)
		posts := make(chan func(), 64)
		a.post = func(fn func()) { posts <- fn }

		p := theme.Light()
		s := a.hdcSt()
		ps := &hdcPaneSt{
			key:     "h:ghost",
			replies: []string{"run tests"},
			sel: &hdcSel{
				HostID: "h",
				Pane:   herdr.ChatPane{ID: "p1", Agent: "claude", AgentStatus: "idle"},
			},
		}
		d := s.draft(ps.key)
		d.text = "run tests"

		tt := ui.NewTester(func(c *ui.Context) {
			a.hdcComposer(c, p, s, ps, herdr.ChatState{})
		}, 640, 320)
		tt.Frame()
		for len(posts) > 0 {
			(<-posts)()
		}

		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize: %v", err)
		}
		tt.Frame()
		staleCB := recvPost(t, posts)

		// User clears draft manually so ghost suggestion appears, then accepts with Tab.
		d.text = ""
		d.focus = true
		tt.Frame()
		tt.Key(0, ui.KeyTab)
		tt.Frame()

		if d.text != "run tests" {
			t.Fatalf("Tab did not accept ghost suggestion: text=%q", d.text)
		}
		if a.poEntry("herdr:h:ghost").loading {
			t.Fatal("Herdr Tab suggestion accept did not cancel optimize")
		}
		staleCB()
		if d.text != "run tests" {
			t.Fatalf("stale optimize overwrote Tab-accepted ghost text: %q", d.text)
		}
		if len(a.toasts) != 0 {
			t.Fatalf("expected no toast after Tab suggestion cancel, got %+v", a.toasts)
		}
	})

	t.Run("herdr_resume_and_send_cancels", func(t *testing.T) {
		t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
		prevLang := i18n.Tag()
		i18n.SetLanguage("en")
		defer i18n.SetLanguage(prevLang)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{Prompt: "STALE RESUME OPTIMIZED"})
		}))
		defer srv.Close()

		a := New()
		t.Cleanup(a.Close)
		a.client = api.NewClient(srv.URL)
		posts := make(chan func(), 64)
		a.post = func(fn func()) { posts <- fn }

		p := theme.Light()
		s := a.hdcSt()
		ps := &hdcPaneSt{
			key: "h:resume",
			sel: &hdcSel{
				HostID: "h",
				Pane: herdr.ChatPane{
					ID:           "p1",
					Agent:        "claude",
					Disconnected: &herdr.PaneDisconnected{Agent: "claude", SessionID: "sess-1"},
				},
			},
		}
		d := s.draft(ps.key)
		d.text = "continue work"

		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(600).Height(320).Gap(8).Children(func() {
				a.hdcDisconnectedBar(c, p, s, ps, func() {})
				ui.Row(c).Width(400).Height(40).Children(func() {
					a.hdcPromptOptAction(c, p, ps.key, d)
				})
			})
		}, 640, 340)
		tt.Frame()

		if err := tt.Click("Optimize prompt"); err != nil {
			t.Fatalf("click optimize: %v", err)
		}
		tt.Frame()
		staleCB := recvPost(t, posts)

		if err := tt.Click("Resume & Send"); err != nil {
			t.Fatalf("click Resume & Send: %v", err)
		}
		tt.Frame()

		if a.poEntry("herdr:h:resume").loading {
			t.Fatal("Resume & Send did not cancel optimize")
		}
		if d.text != "" {
			t.Fatalf("Resume & Send did not clear draft: %q", d.text)
		}
		// Even if user re-types original text before stale callback runs, no overwrite or toast.
		d.text = "continue work"
		staleCB()
		if d.text != "continue work" || len(a.toasts) != 0 {
			t.Fatalf("stale callback after Resume & Send: text=%q toasts=%+v", d.text, a.toasts)
		}
	})

	t.Run("scheduled_send_and_mobile_relay_cancel_upfront", func(t *testing.T) {
		t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
		prevLang := i18n.Tag()
		i18n.SetLanguage("en")
		defer i18n.SetLanguage(prevLang)

		schedRelease := make(chan struct{})
		var schedOnce sync.Once
		releaseSched := func() { schedOnce.Do(func() { close(schedRelease) }) }
		chatSchedStarted := make(chan struct{}, 1)
		herdrSchedStarted := make(chan struct{}, 1)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/api/prompt/optimize":
				_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{Prompt: "STALE SCHED OPTIMIZED"})
			case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/scheduled-send") && strings.HasPrefix(r.URL.Path, "/api/threads/"):
				select {
				case chatSchedStarted <- struct{}{}:
				default:
				}
				select {
				case <-schedRelease:
				case <-r.Context().Done():
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"scheduledSend": map[string]any{"text": "continue after limit", "at": time.Now().Add(time.Hour).UnixMilli()},
				})
			case r.Method == http.MethodPut && r.URL.Path == "/api/herdr/scheduled-send":
				select {
				case herdrSchedStarted <- struct{}{}:
				default:
				}
				select {
				case <-schedRelease:
				case <-r.Context().Done():
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"result": map[string]any{"text": "continue herdr", "at": time.Now().Add(time.Hour).UnixMilli()},
				})
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		defer releaseSched()

		a := New()
		t.Cleanup(a.Close)
		a.client = api.NewClient(srv.URL)
		posts := make(chan func(), 64)
		a.post = func(fn func()) { posts <- fn }

		// 1. Chat ssSchedule cancels BEFORE the SetScheduledSend RPC returns.
		a.draft["th-ss"] = "continue after limit"
		a.poStartChat("th-ss", "openai:gpt-5", "continue after limit")
		chatStaleCB := recvPost(t, posts)
		a.ssSchedule("th-ss", "continue after limit", time.Now().Add(time.Hour), true)
		select {
		case <-chatSchedStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("chat SetScheduledSend request never started")
		}
		if a.poEntry("chat:th-ss").loading {
			t.Fatal("ssSchedule did not cancel optimize before RPC completion")
		}
		chatStaleCB()
		if a.draft["th-ss"] != "continue after limit" {
			t.Fatalf("stale optimize overwrote draft before scheduled-send RPC completed: %q", a.draft["th-ss"])
		}

		// 2. Herdr hdcSsSchedule cancels BEFORE the SetScheduledSend RPC returns.
		s := a.hdcSt()
		ps := &hdcPaneSt{
			key: "h:ss",
			sel: &hdcSel{
				HostID:  "h",
				Backend: herdr.NewChatBackend("h", srv.URL),
				Pane:    herdr.ChatPane{ID: "p1", Agent: "claude"},
			},
		}
		d := s.draft(ps.key)
		d.text = "continue herdr"
		a.poStartHerdr(ps.key, d)
		herdrStaleCB := recvPost(t, posts)
		a.hdcSsSchedule(ps, "continue herdr", time.Now().Add(time.Hour), true, "continue herdr")
		select {
		case <-herdrSchedStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("herdr SetScheduledSend request never started")
		}
		if a.poEntry("herdr:h:ss").loading {
			t.Fatal("hdcSsSchedule did not cancel optimize before RPC completion")
		}
		herdrStaleCB()
		if d.text != "continue herdr" {
			t.Fatalf("stale optimize overwrote herdr draft before scheduled-send RPC completed: %q", d.text)
		}

		// Release both scheduled-send RPCs and run their completion callbacks cleanly.
		releaseSched()
		deadline := time.After(2 * time.Second)
		for a.draft["th-ss"] != "" || d.text != "" {
			select {
			case fn := <-posts:
				fn()
			case <-deadline:
				t.Fatalf("timed out waiting for scheduled-send completions: chat=%q herdr=%q", a.draft["th-ss"], d.text)
			}
		}

		// 3. Mobile Relay setup fallback cancels home chat optimization before staging prompt.
		a.socket = nil
		a.draft[""] = "old home draft"
		a.poStartChat("", "openai:gpt-5", "old home draft")
		relayStaleCB := recvPost(t, posts)
		a.mobileRelaySetupWithAlma()
		if a.poEntry("chat:").loading {
			t.Fatal("mobileRelaySetupWithAlma did not cancel home optimize")
		}
		wantPrompt := i18n.T("settings.mobileRelay.setupWithAlmaPrompt",
			"Use the relay-setup skill to help me deploy and configure my own Alma Relay server.")
		if a.draft[""] != wantPrompt {
			t.Fatalf("unexpected mobile relay staged prompt: %q", a.draft[""])
		}
		relayStaleCB()
		if a.draft[""] != wantPrompt || len(a.toasts) != 0 {
			t.Fatalf("stale callback after mobileRelaySetupWithAlma: draft=%q toasts=%+v", a.draft[""], a.toasts)
		}
	})
}
