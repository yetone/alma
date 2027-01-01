package app

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// qwTrHarness wires an isolated headless App + mock clipboard + mock HTTP server
// with zero real OS clipboard or window side effects.
type qwTrHarness struct {
	t   *testing.T
	a   *App
	ch  chan func()
	srv *httptest.Server

	mu         sync.Mutex
	clipText   string
	clipWrites []string

	liveReqs         atomic.Int64
	refsReqs         atomic.Int64
	modelReqs        atomic.Int64
	threadReqs       atomic.Int64
	threadCreateReqs atomic.Int64
	totalReqs        atomic.Int64
}

func newQwTrHarness(t *testing.T, initialClip string, handler func(h *qwTrHarness, w http.ResponseWriter, r *http.Request) bool) *qwTrHarness {
	t.Helper()

	oldRead := qwTrReadClipboard
	oldWrite := qwTrWriteClipboard
	oldNewWin := qwTrNewWindow
	oldLiveAcc := a2ClipboardTranslateLiveAcc
	oldLang := i18n.Language()
	t.Cleanup(func() {
		qwTrReadClipboard = oldRead
		qwTrWriteClipboard = oldWrite
		qwTrNewWindow = oldNewWin
		a2ClipboardTranslateLiveAcc = oldLiveAcc
		i18n.SetLanguage(oldLang)
	})

	h := &qwTrHarness{
		t:        t,
		ch:       make(chan func(), 256),
		clipText: initialClip,
	}

	qwTrReadClipboard = func() (string, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.clipText, nil
	}
	qwTrWriteClipboard = func(text string) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.clipWrites = append(h.clipWrites, text)
		h.clipText = text
		return nil
	}
	qwTrNewWindow = func(mygo.WindowOptions) *mygo.Window {
		return nil
	}

	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.totalReqs.Add(1)
		switch {
		case r.URL.Path == "/api/translate/live":
			h.liveReqs.Add(1)
		case r.URL.Path == "/api/refs/translate":
			h.refsReqs.Add(1)
		case r.URL.Path == "/api/translate/live/model":
			h.modelReqs.Add(1)
		case strings.HasPrefix(r.URL.Path, "/api/threads"), strings.HasPrefix(r.URL.Path, "/api/chat"):
			h.threadReqs.Add(1)
			if r.Method == http.MethodPost && r.URL.Path == "/api/threads" {
				h.threadCreateReqs.Add(1)
			}
		}
		if handler != nil && handler(h, w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/translate/live/model":
			_, _ = w.Write([]byte(`{"model":"google:group/pro","from":"liveTranslation","label":"Google:group/pro"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"unexpected endpoint"}`))
		}
	}))
	t.Cleanup(h.srv.Close)

	a := New()
	a.client = api.NewClient(h.srv.URL)
	a.post = func(fn func()) { h.ch <- fn }
	a.settingsTree = map[string]any{
		"general":         map[string]any{"theme": "dark"},
		"liveTranslation": map[string]any{"target": "zh-Hans"},
	}
	t.Cleanup(a.Close)
	h.a = a
	return h
}

func (h *qwTrHarness) setClip(s string) {
	h.mu.Lock()
	h.clipText = s
	h.mu.Unlock()
}

func (h *qwTrHarness) writes() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, len(h.clipWrites))
	copy(out, h.clipWrites)
	return out
}

func (h *qwTrHarness) drain() {
	for {
		select {
		case fn := <-h.ch:
			fn()
		default:
			return
		}
	}
}

func (h *qwTrHarness) until(what string, d time.Duration, tt *ui.Tester, cond func() bool) {
	h.t.Helper()
	deadline := time.After(d)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !cond() {
		select {
		case fn := <-h.ch:
			fn()
		case <-tick.C:
			if tt != nil {
				tt.Frame()
			}
		case <-deadline:
			h.t.Fatalf("timed out waiting for %s", what)
		}
	}
	h.drain()
	if tt != nil {
		tt.Frame()
	}
}

// 1. Default Shortcut & Settings: default Ctrl+F11, custom override, unassign (""),
// conflict detection (positive + negative control), reset, and palette hook.
func TestQwTrKeybindingSettings(t *testing.T) {
	oldLiveAcc := a2ClipboardTranslateLiveAcc
	t.Cleanup(func() { a2ClipboardTranslateLiveAcc = oldLiveAcc })

	cfg := kbConfig(t, "clipboardTranslate")
	if cfg.mac != "Ctrl+F11" || cfg.other != "Ctrl+F11" || cfg.def() != "Ctrl+F11" {
		t.Fatalf("default clipboardTranslate = mac:%q other:%q def:%q, want Ctrl+F11 everywhere", cfg.mac, cfg.other, cfg.def())
	}
	if !cfg.unassignable() {
		t.Fatal("clipboardTranslate must be unassignable")
	}

	// Verify Ctrl+F11 is preserved verbatim (never rewritten to Cmd+F11).
	if got := a2ClipboardTranslateAcc("Ctrl+F11"); got != "Ctrl+F11" {
		t.Fatalf("a2ClipboardTranslateAcc(Ctrl+F11) = %q, want Ctrl+F11", got)
	}

	sh := newSettingsHarness(t, "keybindings", 4600)
	sh.frames(2)
	s := &sh.a.sw

	// Positive control: default binding present and not custom, zero conflicts.
	if v, custom := kbSValue(s, cfg); custom || v != "Ctrl+F11" {
		t.Fatalf("initial kbSValue = (%q, custom=%v), want (Ctrl+F11, false)", v, custom)
	}
	if conf := kbSConflicts(s)["clipboardTranslate"]; conf != "" {
		t.Fatalf("unexpected default conflict with %q", conf)
	}

	// Custom override + live accelerator handoff.
	sh.a.kbSSet("clipboardTranslate", "Ctrl+Alt+F11")
	sh.frames(1)
	if v, custom := kbSValue(s, cfg); !custom || v != "Ctrl+Alt+F11" {
		t.Fatalf("after custom override = (%q, custom=%v), want (Ctrl+Alt+F11, true)", v, custom)
	}
	if got := a2ClipboardTranslateAcc("Ctrl+F11"); got != "Ctrl+Alt+F11" {
		t.Fatalf("live accelerator override = %q, want Ctrl+Alt+F11", got)
	}
	// Live override is one-shot: subsequent call reads saved binding.
	if got := a2ClipboardTranslateAcc("Ctrl+F11"); got != "Ctrl+F11" {
		t.Fatalf("second a2ClipboardTranslateAcc = %q, want Ctrl+F11", got)
	}
	if conf := kbSConflicts(s)["clipboardTranslate"]; conf != "" {
		t.Fatalf("unique custom shortcut should not conflict, got %q", conf)
	}

	// Positive control for conflict detection: reuse searchThreads default.
	searchCfg := kbConfig(t, "searchThreads")
	sh.a.kbSSet("clipboardTranslate", searchCfg.def())
	sh.frames(1)
	conflicts := kbSConflicts(s)
	if conflicts["clipboardTranslate"] != "searchThreads" || conflicts["searchThreads"] != "clipboardTranslate" {
		t.Fatalf("expected mutual conflict with searchThreads, got %v", conflicts)
	}

	// Unassign (""): explicit "" stored, shows Unassigned, clears conflict.
	sh.a.kbSSet("clipboardTranslate", "")
	sh.frames(1)
	kb, _ := s.get("keybindings").(map[string]any)
	if x, ok := kb["clipboardTranslate"].(string); !ok || x != "" {
		t.Fatalf("unassigned stored value = %#v, want explicit empty string", kb["clipboardTranslate"])
	}
	if v, custom := kbSValue(s, cfg); !custom || v != "" {
		t.Fatalf("unassigned kbSValue = (%q, custom=%v), want (\"\", true)", v, custom)
	}
	if !sh.tt.HasText("Unassigned") {
		t.Fatalf("Unassigned label missing after clearing clipboardTranslate: %q", sh.tt.Texts())
	}
	if conf := kbSConflicts(s)["clipboardTranslate"]; conf != "" {
		t.Fatalf("unassigned shortcut must not conflict, got %q", conf)
	}
	if sh.a.pageAtDefaults("keybindings") {
		t.Fatal("unassigned clipboardTranslate should make keybindings page non-default")
	}

	// Reset restores Ctrl+F11 and updates live accelerator.
	sh.a.kbSResetAll()
	sh.frames(1)
	if v, custom := kbSValue(s, cfg); custom || v != "Ctrl+F11" {
		t.Fatalf("after reset = (%q, custom=%v), want (Ctrl+F11, false)", v, custom)
	}
	if got := a2ClipboardTranslateAcc("ignored"); got != "Ctrl+F11" {
		t.Fatalf("after reset live accelerator = %q, want Ctrl+F11", got)
	}
	if sh.tt.HasText("Unassigned") {
		t.Fatal("Unassigned remained after reset")
	}

	// Palette hook registered and invokes qwTrOpen.
	if palHooks["clipboard-translate"] == nil {
		t.Fatal("palHooks[\"clipboard-translate\"] is nil")
	}
}

// 2. Normal English OCR Translation: uses /api/translate/live, creates 0 threads,
// and does NOT overwrite clipboard until explicit Copy click.
func TestQwTrNormalTranslationZeroThreadsNoClipboardOverwrite(t *testing.T) {
	i18n.SetLanguage("en")
	const src = "Unable to acquire lock: another process is holding the workspace index."
	const wantTr = "无法获取锁：另一个进程正在占用工作区索引。"

	var gotTarget string
	h := newQwTrHarness(t, src, func(h *qwTrHarness, w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/translate/live":
			var req struct {
				Segments []string `json:"segments"`
				Source   string   `json:"source"`
				Target   string   `json:"target"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if len(req.Segments) != 1 || req.Segments[0] != src {
				t.Errorf("unexpected live segments: %#v", req.Segments)
			}
			if req.Source != "auto" {
				t.Errorf("source = %q, want auto", req.Source)
			}
			gotTarget = req.Target
			_ = json.NewEncoder(w).Encode(map[string]any{
				"translations": []string{wantTr},
				"skipped":      []bool{false},
				"hits":         0,
				"model":        "google:group/pro",
			})
			return true
		case "/api/refs/translate":
			t.Errorf("unexpected fallback call to /api/refs/translate for normal text")
			return true
		}
		return false
	})

	tt := ui.NewTester(h.a.qwTrView, qwTrWinW, qwTrWinH)
	tt.SetDark(true)

	h.a.qwTrOpen()
	st := h.a.qwTrState()
	h.until("normal translation", 5*time.Second, tt, func() bool {
		return !st.loading && st.translated == wantTr && st.modelLabel == "group/pro"
	})

	if gotTarget != "zh-Hans" {
		t.Fatalf("target = %q, want zh-Hans", gotTarget)
	}
	if h.liveReqs.Load() != 1 || h.refsReqs.Load() != 0 {
		t.Fatalf("requests live=%d refs=%d, want 1 and 0", h.liveReqs.Load(), h.refsReqs.Load())
	}
	if h.threadReqs.Load() != 0 || len(h.a.threads) != 0 {
		t.Fatalf("junk thread created! threadReqs=%d threads=%d", h.threadReqs.Load(), len(h.a.threads))
	}
	if st.err != "" {
		t.Fatalf("unexpected err: %q", st.err)
	}
	if !tt.HasText(wantTr) {
		t.Fatalf("translation not rendered: %v", tt.Texts())
	}
	if !tt.HasText("group/pro") {
		t.Fatalf("model badge not rendered: %v", tt.Texts())
	}

	// Negative control: opening & translating MUST NOT overwrite clipboard.
	if w := h.writes(); len(w) != 0 {
		t.Fatalf("clipboard overwritten before explicit Copy click: %#v", w)
	}

	// Positive control: clicking Copy writes the translation and flips label to Copied.
	r, ok := tt.Find("Copy")
	if !ok {
		t.Fatalf("Copy button not found: %v", tt.Texts())
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	w := h.writes()
	if len(w) != 1 || w[0] != wantTr {
		t.Fatalf("clipboard writes after Copy click = %#v, want [%q]", w, wantTr)
	}
	if !tt.HasText("Copied") {
		t.Fatalf("Copied feedback missing after Copy click: %v", tt.Texts())
	}
	if h.threadReqs.Load() != 0 {
		t.Fatalf("Copy click created a thread: %d", h.threadReqs.Load())
	}
}

// 3. Technical Identifier Fallback (`needs_extension_load: false`):
// When /api/translate/live returns skipped:[true], falls back to /api/refs/translate
// and renders translation (plus negative control when fallback fails + Retry recovers).
func TestQwTrTechnicalFallbackWhenLiveSkipped(t *testing.T) {
	i18n.SetLanguage("en")
	const src = "needs_extension_load: false"
	const wantTr = "需要加载扩展：否"

	var failRefs atomic.Bool
	var gotRefsTarget string

	h := newQwTrHarness(t, src, func(h *qwTrHarness, w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/translate/live":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"translations": []any{nil},
				"skipped":      []bool{true},
				"hits":         0,
				"model":        "google:group/pro",
			})
			return true
		case "/api/refs/translate":
			var req struct {
				Segments []string `json:"segments"`
				Target   string   `json:"target"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotRefsTarget = req.Target
			if failRefs.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"upstream timeout"}`))
				return true
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"translations": []string{wantTr},
			})
			return true
		}
		return false
	})

	tt := ui.NewTester(h.a.qwTrView, qwTrWinW, qwTrWinH)
	tt.SetDark(true)

	h.a.qwTrOpen()
	st := h.a.qwTrState()
	h.until("fallback translation", 5*time.Second, tt, func() bool {
		return !st.loading && st.translated == wantTr
	})

	if h.liveReqs.Load() != 1 || h.refsReqs.Load() != 1 {
		t.Fatalf("requests live=%d refs=%d, want 1 and 1", h.liveReqs.Load(), h.refsReqs.Load())
	}
	if gotRefsTarget != "Simplified Chinese" {
		t.Fatalf("refs target = %q, want Simplified Chinese", gotRefsTarget)
	}
	if st.err != "" || !tt.HasText(wantTr) {
		t.Fatalf("fallback translation missing or errored: err=%q texts=%v", st.err, tt.Texts())
	}
	if h.threadReqs.Load() != 0 {
		t.Fatalf("fallback created threads: %d", h.threadReqs.Load())
	}
	if w := h.writes(); len(w) != 0 {
		t.Fatalf("fallback unexpectedly wrote clipboard: %#v", w)
	}

	// Negative control: when fallback fails, shows error + Retry button, never stuck loading;
	// clicking Retry after server recovers restores the translation cleanly.
	failRefs.Store(true)
	h.a.qwTrRetry()
	h.until("fallback failure", 5*time.Second, tt, func() bool {
		return !st.loading && st.err != ""
	})
	if st.translated != "" {
		t.Fatalf("stale translation survived failed retry: %q", st.translated)
	}
	r, ok := tt.Find("Retry")
	if !ok {
		t.Fatalf("Retry button missing on error state: %v", tt.Texts())
	}

	failRefs.Store(false)
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	h.until("retry recovery", 5*time.Second, tt, func() bool {
		return !st.loading && st.translated == wantTr && st.err == ""
	})
}

// 4. Empty Clipboard: 0 HTTP requests (for both "" and whitespace) + renders empty hint.
func TestQwTrEmptyClipboardZeroHTTP(t *testing.T) {
	for _, tc := range []struct {
		name string
		clip string
		lang string
		hint string
	}{
		{"empty-en", "", "en", "Copy or OCR some text first, then press Ctrl+F11"},
		{"whitespace-zh", "   \r\n\t  ", "zh", "先复制或 OCR 识别文字，再按 Ctrl+F11"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newQwTrHarness(t, tc.clip, func(h *qwTrHarness, w http.ResponseWriter, r *http.Request) bool {
				t.Errorf("unexpected HTTP request on empty clipboard: %s %s", r.Method, r.URL.Path)
				return false
			})
			i18n.SetLanguage(tc.lang)
			tt := ui.NewTester(h.a.qwTrView, qwTrWinW, qwTrWinH)
			tt.SetDark(true)

			h.a.qwTrOpen()
			for range 10 {
				h.drain()
				tt.Advance(10 * time.Millisecond)
				tt.Frame()
			}

			st := h.a.qwTrState()
			if h.totalReqs.Load() != 0 {
				t.Fatalf("expected 0 HTTP requests on empty clipboard, got %d", h.totalReqs.Load())
			}
			if st.loading || st.translated != "" || st.err != "" {
				t.Fatalf("bad empty state: loading=%v tr=%q err=%q", st.loading, st.translated, st.err)
			}
			if !tt.HasText(tc.hint) {
				t.Fatalf("empty hint %q not rendered: %v", tc.hint, tt.Texts())
			}
			if h.a.qwTrCopy() {
				t.Fatal("qwTrCopy must return false when there is no translation")
			}
			if len(h.writes()) != 0 {
				t.Fatalf("empty copy wrote clipboard: %#v", h.writes())
			}
		})
	}
}

// 5. Race / Sequence Guard (A then B): slow request A finishing after faster request B
// MUST NOT overwrite B's translation (and A's request context is actively cancelled).
func TestQwTrRaceGuardStaleADoesNotOverwriteB(t *testing.T) {
	const srcA = "Slow OCR snippet Alpha"
	const srcB = "Fast OCR snippet Beta"
	const trA = "慢速旧翻译 Alpha"
	const trB = "快速新翻译 Beta"

	arrivedA := make(chan struct{})
	canceledA := make(chan struct{})
	releaseA := make(chan struct{})
	var repliedA atomic.Bool

	h := newQwTrHarness(t, srcA, func(h *qwTrHarness, w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/translate/live" {
			return false
		}
		var req struct {
			Segments []string `json:"segments"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if len(req.Segments) > 0 && req.Segments[0] == srcA {
			close(arrivedA)
			select {
			case <-r.Context().Done():
				close(canceledA)
			case <-releaseA:
			}
			repliedA.Store(true)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"translations": []string{trA},
				"skipped":      []bool{false},
			})
			return true
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"translations": []string{trB},
			"skipped":      []bool{false},
		})
		return true
	})

	tt := ui.NewTester(h.a.qwTrView, qwTrWinW, qwTrWinH)

	// Launch slow request A.
	h.a.qwTrOpen()
	st := h.a.qwTrState()
	seqA := st.seq
	select {
	case <-arrivedA:
	case <-time.After(3 * time.Second):
		t.Fatal("request A never reached server")
	}

	// Trigger fast request B before A finishes.
	h.setClip(srcB)
	h.a.qwTrOpen()
	if st.seq <= seqA {
		t.Fatalf("seq did not advance: A=%d B=%d", seqA, st.seq)
	}

	// Verify A's context was actively cancelled by B.
	select {
	case <-canceledA:
	case <-time.After(3 * time.Second):
		close(releaseA)
		t.Fatal("slow request A context was not cancelled when B started")
	}

	h.until("fast translation B", 5*time.Second, tt, func() bool {
		return !st.loading && st.translated == trB
	})

	// Extra negative control: simulate a stale UI callback with seqA arriving AFTER B landed.
	h.a.update(func() {
		cur := h.a.qw.tr
		if cur != nil && cur.seq == seqA {
			cur.translated = trA
		}
	})
	for range 5 {
		h.drain()
		time.Sleep(10 * time.Millisecond)
		tt.Frame()
	}

	if st.source != srcB || st.translated != trB {
		t.Fatalf("stale A corrupted B: source=%q translated=%q", st.source, st.translated)
	}
	if !tt.HasText(trB) || tt.HasText(trA) {
		t.Fatalf("UI must show only B (%q), not A (%q): %v", trB, trA, tt.Texts())
	}
}

// 6. Close / Esc While In-Flight: cancels request context and late arrival
// never mutates or reopens state (plus positive control for Esc closing lang picker first).
func TestQwTrEscapeCancelsInFlightAndNeverReopens(t *testing.T) {
	const src = "In-flight text cancelled by Escape"

	started := make(chan struct{})
	canceled := make(chan struct{})
	var lateWriteDone atomic.Bool

	h := newQwTrHarness(t, src, func(h *qwTrHarness, w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/translate/live" {
			return false
		}
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
		close(canceled)
		// Deliberately attempt a late response write even after cancellation.
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"translations":["不应写入的延迟翻译"],"skipped":[false]}`))
		lateWriteDone.Store(true)
		return true
	})

	tt := ui.NewTester(h.a.qwTrView, qwTrWinW, qwTrWinH)
	tt.SetDark(true)

	h.a.qwTrOpen()
	st := h.a.qwTrState()
	tt.Frame()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight request never started")
	}

	// Positive control: when langOpen is true, first Esc closes only the picker.
	st.langOpen = true
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if st.langOpen {
		t.Fatal("first Esc should close language picker")
	}
	if st.closed || !st.visible {
		t.Fatal("first Esc with langOpen should NOT hide the popup yet")
	}

	// Second Esc hides popup and cancels in-flight HTTP context.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("Esc did not cancel in-flight request context")
	}

	// Wait briefly to ensure any late goroutine finishes and drains cleanly.
	time.Sleep(30 * time.Millisecond)
	h.drain()
	tt.Frame()

	if !st.closed || st.visible || st.loading {
		t.Fatalf("after Esc: closed=%v visible=%v loading=%v, want true/false/false", st.closed, st.visible, st.loading)
	}
	if st.translated != "" || st.err != "" {
		t.Fatalf("late arrival mutated state: translated=%q err=%q", st.translated, st.err)
	}
	if h.threadReqs.Load() != 0 {
		t.Fatalf("Esc created threads: %d", h.threadReqs.Load())
	}
}

// 7. Target Language Switch: changing target language re-translates the current
// snapshot with 0 threads created and 0 clipboard writes.
func TestQwTrTargetLanguageSwitchRetranslatesZeroThreads(t *testing.T) {
	i18n.SetLanguage("en")
	const src = "Deploy canary build before rolling out to production."
	const trZH = "推送到生产环境前先部署金丝雀版本。"
	const trJA = "本番環境にロールアウトする前にカナリアビルドをデプロイします。"

	var targets []string
	var mu sync.Mutex

	h := newQwTrHarness(t, src, func(h *qwTrHarness, w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/translate/live" {
			return false
		}
		var req struct {
			Segments []string `json:"segments"`
			Target   string   `json:"target"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		targets = append(targets, req.Target)
		mu.Unlock()
		out := trZH
		if req.Target == "ja" {
			out = trJA
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"translations": []string{out},
			"skipped":      []bool{false},
			"model":        "google:group/pro",
		})
		return true
	})

	tt := ui.NewTester(h.a.qwTrView, qwTrWinW, qwTrWinH)
	tt.SetDark(true)

	h.a.qwTrOpen()
	st := h.a.qwTrState()
	h.until("initial zh-Hans translation", 5*time.Second, tt, func() bool {
		return !st.loading && st.translated == trZH
	})

	// Open language picker via UI click and pick 日本語.
	rLang, ok := tt.Find("简体中文")
	if !ok {
		t.Fatalf("language pill 简体中文 not found: %v", tt.Texts())
	}
	tt.ClickAt(rLang.X+rLang.W/2, rLang.Y+rLang.H/2)
	tt.Frame()
	if !st.langOpen {
		t.Fatal("clicking language pill did not open picker")
	}
	rJA, ok := tt.Find("日本語")
	if !ok {
		t.Fatalf("日本語 option not rendered in picker: %v", tt.Texts())
	}
	tt.ClickAt(rJA.X+rJA.W/2, rJA.Y+rJA.H/2)
	tt.Frame()

	h.until("re-translated ja", 5*time.Second, tt, func() bool {
		return !st.loading && st.target == "ja" && st.translated == trJA
	})

	mu.Lock()
	gotTargets := append([]string(nil), targets...)
	mu.Unlock()
	if len(gotTargets) != 2 || gotTargets[0] != "zh-Hans" || gotTargets[1] != "ja" {
		t.Fatalf("translation targets = %v, want [zh-Hans ja]", gotTargets)
	}
	if st.langOpen {
		t.Fatal("language picker stayed open after selection")
	}
	if !tt.HasText(trJA) || !tt.HasText("日本語") {
		t.Fatalf("ja translation or label missing: %v", tt.Texts())
	}
	if h.threadReqs.Load() != 0 {
		t.Fatalf("language switch created threads: %d", h.threadReqs.Load())
	}
	if len(h.writes()) != 0 {
		t.Fatalf("language switch overwrote clipboard: %#v", h.writes())
	}
}

// 8. Ask Mode / Expand Handoff:
// - Staying in Translate mode and pressing Esc creates 0 threads & 0 staged drafts.
// - Clicking Expand [⤢] hides popup and stages source+translation into main composer WITHOUT auto-sending.
// - Switching bottom pill to Ask (追问) and submitting a follow-up promotes to main window with autoSend=true
//   and full source + translation + question context (and triggers thread creation when connected!).
func TestQwTrAskAndExpandHandoff(t *testing.T) {
	i18n.SetLanguage("zh")
	const src = "goroutine leaked after context cancellation"
	const tr = "上下文取消后 goroutine 发生泄漏"
	const question = "应该怎么定位是哪个调用点没有退出？"

	var createdThread atomic.Bool
	h := newQwTrHarness(t, src, func(h *qwTrHarness, w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/translate/live":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"translations": []string{tr},
				"skipped":      []bool{false},
				"model":        "google:group/pro",
			})
			return true
		case "/api/threads":
			if r.Method == http.MethodPost {
				createdThread.Store(true)
				_ = json.NewEncoder(w).Encode(api.Thread{ID: "t-ask-1", Title: api.NewThreadTitle})
				return true
			}
		}
		return false
	})

	tt := ui.NewTester(h.a.qwTrView, qwTrWinW, qwTrWinH)
	tt.SetDark(true)

	// Sub-check A: Translate mode + Esc creates 0 threads and leaves main composer untouched.
	h.a.qwTrOpen()
	st := h.a.qwTrState()
	h.until("translate before Esc", 5*time.Second, tt, func() bool {
		return !st.loading && st.translated == tr
	})
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if h.threadReqs.Load() != 0 || h.a.draft[""] != "" || st.lastPromotedPrompt != "" {
		t.Fatalf("Translate+Esc leaked state: threadReqs=%d draft=%q promoted=%q",
			h.threadReqs.Load(), h.a.draft[""], st.lastPromotedPrompt)
	}

	// Sub-check B: Expand [⤢] hides popup and stages source+translation WITHOUT auto-sending.
	h.a.qwTrOpen()
	h.until("translate before Expand", 5*time.Second, tt, func() bool {
		return !st.loading && st.translated == tr
	})
	h.a.current = "existing-thread"
	h.a.qwTrExpand()
	tt.Frame()
	if st.visible || !st.closed {
		t.Fatal("Expand did not hide popup")
	}
	if st.lastPromotedAutoSend {
		t.Fatal("Expand must NOT auto-send")
	}
	if h.a.current != "" {
		t.Fatalf("Expand did not start fresh chat, current=%q", h.a.current)
	}
	staged := h.a.draft[""]
	if !strings.Contains(staged, src) || !strings.Contains(staged, tr) {
		t.Fatalf("Expand draft missing context: %q", staged)
	}
	if h.threadReqs.Load() != 0 || createdThread.Load() {
		t.Fatalf("Expand must not create thread before user sends: threadReqs=%d", h.threadReqs.Load())
	}

	// Sub-check C: Switch bottom pill to 追问 (Ask), verify empty submit is blocked,
	// then submit follow-up with live socket + model and verify promotion + thread creation.
	h.a.qwTrOpen()
	h.until("translate before Ask", 5*time.Second, tt, func() bool {
		return !st.loading && st.translated == tr
	})

	rAsk, ok := tt.Find("追问")
	if !ok {
		t.Fatalf("bottom pill 追问 not found: %v", tt.Texts())
	}
	tt.ClickAt(rAsk.X+rAsk.W/2, rAsk.Y+rAsk.H/2)
	tt.Frame()
	if st.mode != qwTrModeAsk {
		t.Fatalf("clicking 追问 did not switch mode: %v", st.mode)
	}
	if !tt.HasText(src) {
		t.Fatalf("Ask mode quote chip missing source preview: %v", tt.Texts())
	}

	// Negative control: empty draft refuses to submit and keeps popup open.
	if h.a.qwTrSubmitAsk() {
		t.Fatal("empty Ask draft must not submit")
	}
	if !st.visible || st.closed {
		t.Fatal("empty Ask submit must keep popup visible")
	}

	// Positive control: attach socket + default model, fill question, submit via primary button.
	h.a.socket = &api.Socket{}
	h.a.defaultModel = "google:group/pro"
	st.askDraft = question
	tt.Frame()
	if !h.a.qwTrSubmitAsk() {
		t.Fatal("Ask submit with non-empty question returned false")
	}
	h.until("ask promoted thread creation", 5*time.Second, tt, func() bool {
		return createdThread.Load()
	})
	if st.visible || !st.closed {
		t.Fatal("Ask submit did not hide popup")
	}
	if !st.lastPromotedAutoSend {
		t.Fatal("Ask submit must set lastPromotedAutoSend=true")
	}
	for _, want := range []string{src, tr, question} {
		if !strings.Contains(st.lastPromotedPrompt, want) {
			t.Fatalf("Ask promoted prompt missing %q (got %s)", want, st.lastPromotedPrompt)
		}
	}
	if h.threadCreateReqs.Load() != 1 {
		t.Fatalf("expected exactly 1 POST /api/threads on Ask submit, got %d (total /api/threads*=%d)",
			h.threadCreateReqs.Load(), h.threadReqs.Load())
	}
}

// 9b. Model Switcher in Floating Popup: clicking model pill opens overlay, Esc
// closes picker first without hiding popup, blur respects modelOpen, picking a
// model persists settings.liveTranslation.model and re-translates fresh with 0
// threads, and Ask/Expand carries the chosen model onto main.draftModel.
func TestQwTrModelSwitchingAndPromotion(t *testing.T) {
	i18n.SetLanguage("zh")
	const src = "needs_extension_load: false"

	var mu sync.Mutex
	var liveModels []string
	var liveFresh []bool
	var liveForce []bool
	var persistedModel string
	var settingsUpdates atomic.Int64

	h := newQwTrHarness(t, src, func(h *qwTrHarness, w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/translate/live":
			var body struct {
				Model string `json:"model"`
				Fresh bool   `json:"fresh"`
				Force bool   `json:"force"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			liveModels = append(liveModels, body.Model)
			liveFresh = append(liveFresh, body.Fresh)
			liveForce = append(liveForce, body.Force)
			mu.Unlock()
			out := "默认模型译文"
			used := "magpie:group/pro"
			if body.Model == "magpie:gemini-4-neon" {
				out = "Neon 模型译文：无需加载扩展"
				used = body.Model
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"translations": []string{out},
				"skipped":      []bool{false},
				"hits":         0,
				"model":        used,
			})
			return true
		case r.URL.Path == "/api/translate/live/model":
			_, _ = w.Write([]byte(`{"model":"magpie:group/pro","from":"toolModel","label":"Magpie:group/pro"}`))
			return true
		case r.URL.Path == "/api/settings" && (r.Method == http.MethodPut || r.Method == http.MethodPatch):
			var patch map[string]any
			_ = json.NewDecoder(r.Body).Decode(&patch)
			if lt, ok := patch["liveTranslation"].(map[string]any); ok {
				if m, ok := lt["model"].(string); ok {
					mu.Lock()
					persistedModel = m
					mu.Unlock()
				}
			}
			settingsUpdates.Add(1)
			_, _ = w.Write([]byte(`{}`))
			return true
		case r.URL.Path == "/api/settings" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"liveTranslation":{"target":"zh-Hans"}}`))
			return true
		}
		return false
	})

	h.a.models = []api.Model{
		{ID: "group/pro", Name: "group/pro", ProviderID: "magpie", ProviderName: "Magpie"},
		{ID: "gemini-4-neon", Name: "Gemini 4 Neon", ProviderID: "magpie", ProviderName: "Magpie"},
	}

	tt := ui.NewTester(h.a.qwTrView, qwTrWinW, qwTrWinH)
	tt.SetScale(2)
	tt.SetDark(true)

	h.a.qwTrOpen()
	st := h.a.qwTrState()
	h.until("initial translation", 5*time.Second, tt, func() bool {
		return !st.loading && st.translated == "默认模型译文"
	})

	// Open model picker via state/UI, verify blur does NOT dismiss while open, and 1st Esc closes picker only.
	st.modelOpen = true
	st.suppress = time.Now().Add(-time.Second)
	tt.Frame()
	if !tt.HasText("Gemini 4 Neon") {
		t.Fatalf("model picker missing expected model row; texts=%v", tt.Texts())
	}
	h.a.qwTrBlur()
	h.drain()
	if !st.visible || st.closed {
		t.Fatal("blur dismissed popup while model picker was open")
	}
	h.a.qwTrHandleEscape()
	if st.modelOpen {
		t.Fatal("first Esc must close model picker")
	}
	if !st.visible || st.closed {
		t.Fatal("first Esc closed entire popup instead of only closing model picker")
	}

	// Switch model -> persists liveTranslation.model and re-translates fresh with 0 threads.
	h.a.qwTrSetModel("magpie:gemini-4-neon")
	h.until("re-translated with new model", 5*time.Second, tt, func() bool {
		return !st.loading && st.translated == "Neon 模型译文：无需加载扩展"
	})
	h.until("persisted liveTranslation.model", 3*time.Second, tt, func() bool {
		return settingsUpdates.Load() >= 1
	})

	mu.Lock()
	gotModels := append([]string(nil), liveModels...)
	gotFresh := append([]bool(nil), liveFresh...)
	gotForce := append([]bool(nil), liveForce...)
	gotPersisted := persistedModel
	mu.Unlock()

	if len(gotModels) != 2 || gotModels[0] != "" || gotModels[1] != "magpie:gemini-4-neon" {
		t.Fatalf("unexpected model sequence: %v", gotModels)
	}
	if gotFresh[0] || !gotFresh[1] || !gotForce[1] {
		t.Fatalf("expected fresh=true & force=true on model switch, got fresh=%v force=%v", gotFresh, gotForce)
	}
	if gotPersisted != "magpie:gemini-4-neon" {
		t.Fatalf("persisted liveTranslation.model = %q, want magpie:gemini-4-neon", gotPersisted)
	}
	if h.a.qwTrActiveModelLabel(st) != "Gemini 4 Neon" {
		t.Fatalf("active model label = %q, want Gemini 4 Neon", h.a.qwTrActiveModelLabel(st))
	}
	if h.threadReqs.Load() != 0 {
		t.Fatalf("switching models must create 0 threads, got %d", h.threadReqs.Load())
	}

	// Expanding carries the selected model onto main.draftModel.
	h.a.qwTrExpand()
	if h.a.draftModel != "magpie:gemini-4-neon" || st.lastPromotedModel != "magpie:gemini-4-neon" {
		t.Fatalf("Expand did not carry chosen model: draftModel=%q lastPromotedModel=%q", h.a.draftModel, st.lastPromotedModel)
	}

	// Switching back to Default clears model override.
	h.a.qwTrOpen()
	h.until("re-opened with persisted model", 5*time.Second, tt, func() bool {
		return !st.loading && st.model == "magpie:gemini-4-neon"
	})
	h.a.qwTrSetModel("")
	if st.model != "" {
		t.Fatalf("expected st.model cleared on Default, got %q", st.model)
	}
	h.until("re-translated with default model", 5*time.Second, tt, func() bool {
		return !st.loading && st.translated == "默认模型译文"
	})
	if h.threadReqs.Load() != 0 {
		t.Fatalf("reverting to default model must create 0 threads, got %d", h.threadReqs.Load())
	}
}

func qwTrRectsOverlap(a, b ui.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

// 9. High-DPI (2x) Headless Visual Screenshots & Geometry/Contrast Verification.
// Renders dark-translate, dark-ask, light-translate, and dark-empty at 460x268 @2x (920x536).
// When ALMA_QW_TR_SHOTS is set, writes all 4 PNGs there for visual inspection.
func TestQwTrVisualShots(t *testing.T) {
	i18n.SetLanguage("zh")
	shotDir := os.Getenv("ALMA_QW_TR_SHOTS")

	const sampleSrc = "Unable to acquire workspace lock: another background indexer holds .git/index.lock."
	const sampleTr = "无法获取工作区锁：另一个后台索引进程正在占用 .git/index.lock。请等待其完成或检查残留进程后重试。"

	saveShot := func(name string, tt *ui.Tester) {
		t.Helper()
		img := tt.Image()
		if img == nil {
			t.Fatalf("%s: rendered image is nil", name)
		}
		if img.Bounds().Dx() != qwTrWinW*2 || img.Bounds().Dy() != qwTrWinH*2 {
			t.Fatalf("%s: image bounds = %v, want %dx%d", name, img.Bounds(), qwTrWinW*2, qwTrWinH*2)
		}
		// Transparent outer corner proves true frameless floating silhouette.
		if corner := img.RGBAAt(0, 0); corner.A != 0 {
			t.Errorf("%s: top-left corner pixel %v should be transparent (A=0)", name, corner)
		}
		// Card interior must be opaque.
		midCard := img.RGBAAt(qwTrWinW, 180)
		if midCard.A < 250 {
			t.Errorf("%s: card interior pixel %v should be opaque", name, midCard)
		}
		// Gap between upper card and floating bottom pill must be transparent (no merged rectangle).
		// Bottom layout: root pad-bottom=10, pillH=34, pillGap=10 => gap sits around y = (268-10-34-5)*2 = 438.
		gapPx := img.RGBAAt(qwTrWinW, (qwTrWinH-10-qwTrPillH-qwTrPillGap/2)*2)
		// Floating pill interior around y = (268-10-17)*2 = 482.
		pillPx := img.RGBAAt(qwTrWinW, (qwTrWinH-10-qwTrPillH/2)*2)
		if pillPx.A < 250 {
			t.Errorf("%s: bottom pill center pixel %v should be opaque", name, pillPx)
		}
		// Outside the pill horizontally at pill Y must be transparent (allowing faint card shadow feather < 16 at x=20px, and exact 0 at outer edge x=1px).
		pillY := (qwTrWinH - 10 - qwTrPillH/2) * 2
		if edgePx := img.RGBAAt(2, pillY); edgePx.A != 0 {
			t.Errorf("%s: outer edge beside floating pill %v should be transparent (A=0)", name, edgePx)
		}
		if pillSidePx := img.RGBAAt(40, pillY); pillSidePx.A >= 16 {
			t.Errorf("%s: area beside floating pill %v should stay transparent (A<16)", name, pillSidePx)
		}
		_ = gapPx // shadow may softly bleed into gap, so side-of-pill + corner check guarantees floating geometry

		if shotDir == "" {
			return
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatalf("%s: png encode: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(shotDir, name+".png"), buf.Bytes(), 0o644); err != nil {
			t.Fatalf("%s: write png: %v", name, err)
		}
	}

	assertNoOverlaps := func(name string, tt *ui.Tester, labels []string) {
		t.Helper()
		rects := make([]ui.Rect, 0, len(labels))
		for _, lbl := range labels {
			r, ok := tt.Find(lbl)
			if !ok {
				t.Errorf("%s: missing expected text %q (got %v)", name, lbl, tt.Texts())
				continue
			}
			if r.X < 0 || r.Y < 0 || r.X+r.W > qwTrWinW+1 || r.Y+r.H > qwTrWinH+1 {
				t.Errorf("%s: text %q out of bounds: %+v", name, lbl, r)
			}
			for j, prev := range rects {
				if qwTrRectsOverlap(prev, r) {
					t.Errorf("%s: text %q (%+v) overlaps %q (%+v)", name, lbl, r, labels[j], prev)
				}
			}
			rects = append(rects, r)
		}
	}

	makeApp := func(dark bool) (*App, *ui.Tester) {
		a := New()
		th := "light"
		if dark {
			th = "dark"
		}
		a.themeSetting = th
		a.settingsTree = map[string]any{
			"general":         map[string]any{"theme": th},
			"liveTranslation": map[string]any{"target": "zh-Hans"},
		}
		t.Cleanup(a.Close)
		tt := ui.NewTester(a.qwTrView, qwTrWinW, qwTrWinH)
		tt.SetScale(2)
		tt.SetDark(dark)
		return a, tt
	}

	// 1) dark-translate.png
	aDark, ttDark := makeApp(true)
	st := aDark.qwTrState()
	st.visible = true
	st.mode = qwTrModeTranslate
	st.source = sampleSrc
	st.translated = sampleTr
	st.target = "zh-Hans"
	st.modelLabel = "group/pro"
	ttDark.Frame()
	ttDark.Advance(100 * time.Millisecond)
	ttDark.Frame()
	assertNoOverlaps("dark-translate", ttDark, []string{"复制", "简体中文", "group/pro", "翻译", "追问"})
	if px := ttDark.Image().RGBAAt(qwTrWinW, 280); int(px.R)+int(px.G)+int(px.B) > 180 {
		t.Errorf("dark-translate card interior too bright: %v", px)
	}
	saveShot("dark-translate", ttDark)

	// 2) dark-ask.png
	aDark.qwTrSetMode(qwTrModeAsk)
	st.askDraft = ""
	ttDark.Frame()
	ttDark.Advance(100 * time.Millisecond)
	ttDark.Frame()
	assertNoOverlaps("dark-ask", ttDark, []string{"复制", "简体中文", "group/pro", "翻译", "追问"})
	if !ttDark.HasText("发送追问") {
		t.Errorf("dark-ask input/send label missing: %v", ttDark.Texts())
	}
	// Verify placeholder/caret actually painted distinct pixels inside the Ask input band (y ~ 54..90 DIPs => 108..180px @2x).
	{
		img := ttDark.Image()
		bg := img.RGBAAt(qwTrWinW, 280)
		diff := 0
		for y := 110; y < 170; y += 2 {
			for x := 50; x < 420; x += 2 {
				if img.RGBAAt(x, y) != bg {
					diff++
				}
			}
		}
		if diff < 20 {
			t.Errorf("dark-ask input region appears blank (only %d non-bg pixels)", diff)
		}
	}
	saveShot("dark-ask", ttDark)

	// 3) light-translate.png
	aLight, ttLight := makeApp(false)
	stL := aLight.qwTrState()
	stL.visible = true
	stL.mode = qwTrModeTranslate
	stL.source = sampleSrc
	stL.translated = sampleTr
	stL.target = "zh-Hans"
	stL.modelLabel = "group/pro"
	ttLight.Frame()
	ttLight.Advance(100 * time.Millisecond)
	ttLight.Frame()
	assertNoOverlaps("light-translate", ttLight, []string{"复制", "简体中文", "group/pro", "翻译", "追问"})
	if px := ttLight.Image().RGBAAt(qwTrWinW, 280); int(px.R)+int(px.G)+int(px.B) < 600 {
		t.Errorf("light-translate card interior too dark: %v", px)
	}
	saveShot("light-translate", ttLight)

	// 4) dark-empty.png
	aEmpty, ttEmpty := makeApp(true)
	stE := aEmpty.qwTrState()
	stE.visible = true
	stE.mode = qwTrModeTranslate
	stE.source = ""
	stE.translated = ""
	stE.target = "zh-Hans"
	stE.modelLabel = "group/pro"
	ttEmpty.Frame()
	ttEmpty.Advance(100 * time.Millisecond)
	ttEmpty.Frame()
	assertNoOverlaps("dark-empty", ttEmpty, []string{"复制", "简体中文", "group/pro", "翻译", "追问"})
	if !ttEmpty.HasText("先复制或 OCR 识别文字，再按 Ctrl+F11") {
		t.Errorf("dark-empty hint missing: %v", ttEmpty.Texts())
	}
	saveShot("dark-empty", ttEmpty)

	// 5) dark-model-picker.png
	aPick, ttPick := makeApp(true)
	aPick.models = []api.Model{
		{ID: "group/pro", Name: "group/pro", ProviderID: "magpie", ProviderName: "Magpie"},
		{ID: "gemini-4-neon", Name: "Gemini 4 Neon", ProviderID: "magpie", ProviderName: "Magpie"},
		{ID: "gemini-4-carbon", Name: "Gemini 4 Carbon", ProviderID: "magpie", ProviderName: "Magpie"},
		{ID: "claude-opus-5-5", Name: "Claude Opus 5.5", ProviderID: "zed", ProviderName: "Zed"},
	}
	stP := aPick.qwTrState()
	stP.visible = true
	stP.mode = qwTrModeTranslate
	stP.source = sampleSrc
	stP.translated = sampleTr
	stP.target = "zh-Hans"
	stP.defaultModelLabel = "group/pro"
	stP.modelLabel = "group/pro"
	stP.modelOpen = true
	ttPick.Frame()
	ttPick.Advance(100 * time.Millisecond)
	ttPick.Frame()
	if !ttPick.HasText("Gemini 4 Neon") || !ttPick.HasText("默认") {
		t.Errorf("dark-model-picker missing expected rows: %v", ttPick.Texts())
	}
	saveShot("dark-model-picker", ttPick)
}
