package app

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

type hdcLoadEarlierHarness struct {
	a       *App
	tt      *ui.Tester
	ch      chan func()
	sel     *hdcSel
	feed    chan any
	reqHits atomic.Int32
}

func (h *hdcLoadEarlierHarness) drain() {
	for {
		select {
		case fn := <-h.ch:
			fn()
		default:
			return
		}
	}
}

func (h *hdcLoadEarlierHarness) step(n int) {
	for range n {
		h.drain()
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()
	}
	h.drain()
}

func (h *hdcLoadEarlierHarness) until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		h.drain()
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (h *hdcLoadEarlierHarness) ps() *hdcPaneSt {
	return h.a.hdcSt().panes["local:p1"]
}

// asks says the row at the top shows "Load earlier messages" to press; a
// page on its way, it has the words for a screen reader only.
func (h *hdcLoadEarlierHarness) asks() bool {
	return len(h.tt.FindAll("Load earlier messages")) > 1
}

func (h *hdcLoadEarlierHarness) store() *herdr.ChatStore {
	return h.a.hdcSt().store
}

func newHdcLoadEarlierHarness(t *testing.T, handler func(w http.ResponseWriter, r *http.Request), winW, winH int) *hdcLoadEarlierHarness {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	h := &hdcLoadEarlierHarness{
		ch:   make(chan func(), 4096),
		feed: make(chan any, 64),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/herdr/chat", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("before") != "" {
			h.reqHits.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		handler(w, r)
	})
	mux.HandleFunc("/api/herdr/chat/turns", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"session_id":"s1","turns":[]}`))
	})
	mux.HandleFunc("/api/herdr/commands", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"commands":[]}`))
	})
	mux.HandleFunc("/api/herdr/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[],"efforts":[]}`))
	})
	mux.HandleFunc("/api/herdr/rpc", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":{"read":{"text":""}}}`))
	})
	mux.HandleFunc("/ws/herdr/chat", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		for {
			select {
			case v := <-h.feed:
				b, _ := json.Marshal(v)
				if c.Write(ctx, websocket.MessageText, b) != nil {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	a := New()
	t.Cleanup(a.Close)
	a.post = func(fn func()) { h.ch <- fn }

	b := herdr.NewChatBackend("local", srv.URL)
	pane := herdr.ChatPane{
		ID:             "p1",
		WorkspaceLabel: "alma",
		Title:          "Investigate memory usage",
		Agent:          "pi",
		SessionAgent:   "pi",
		SessionKind:    "id",
		SessionID:      "s1",
		Cwd:            "/tmp/alma",
		AgentStatus:    "working",
	}
	h.sel = &hdcSel{HostID: "local", HostName: "This Mac", Backend: b, Pane: pane}
	hdcTestSelect = func(*App) *hdcSel { return h.sel }
	t.Cleanup(func() { hdcTestSelect = nil })

	view := func(c *ui.Context) {
		pl := a.palette(c)
		cgDocRoot(ui.Box(c).Fill().Background(pl.Background)).Children(func() {
			ui.Column(c.Key("hdc-test-main")).Fill().Children(func() {
				a.hdcPane(c, pl)
			})
		})
	}
	tt := ui.NewTester(view, winW, winH)
	tt.SetScale(1)
	tt.SetRefreshRate(62.5)
	h.a, h.tt = a, tt
	return h
}

func makeHdcToolTurn(prefix string, userText string, steps int, replyText string, base time.Time) []map[string]any {
	out := make([]map[string]any, 0, steps+2)
	out = append(out, map[string]any{
		"id":   prefix + "-u",
		"kind": "user",
		"text": userText,
		"time": base.Format(time.RFC3339),
	})
	for i := range steps {
		at := base.Add(time.Duration(i+1) * time.Second).Format(time.RFC3339)
		id := fmt.Sprintf("%s-s%d", prefix, i)
		if i%3 == 0 {
			out = append(out, map[string]any{
				"id":   id,
				"kind": "thinking",
				"text": "Checking files for step " + strconv.Itoa(i),
				"time": at,
			})
		} else {
			out = append(out, map[string]any{
				"id":   id,
				"kind": "tool",
				"time": at,
				"tool": map[string]any{
					"id":      id,
					"name":    "Read",
					"summary": fmt.Sprintf("/tmp/work/file_%d.go", i),
					"done":    true,
				},
			})
		}
	}
	if replyText != "" {
		out = append(out, map[string]any{
			"id":   prefix + "-a",
			"kind": "assistant",
			"text": replyText,
			"time": base.Add(time.Duration(steps+2) * time.Second).Format(time.RFC3339),
		})
	}
	return out
}

// Reproduces the exact bug in Alma.mp4: a working session whose last turn has
// hundreds/thousands of collapsed tool steps fits inside a single viewport
// (sc.MaxY == 0), so ps.following stays true. The earlier messages come by
// themselves, there being no way to scroll up to them, and stay: they flashed
// for 1 frame and then hdcWindow immediately evicted them back to the last turn
// on the very next frame.
func TestHdcLoadEarlierShortCollapsedTailDoesNotSnapBack(t *testing.T) {
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	var all []map[string]any
	for i := range 6 {
		all = append(all, makeHdcToolTurn(
			fmt.Sprintf("old%d", i),
			fmt.Sprintf("Earlier prompt %d: inspect subsystem %d", i, i),
			4,
			strings.Repeat(fmt.Sprintf("Earlier reply %d with enough text to scroll above the tail.\n\n", i), 4),
			base.Add(time.Duration(i)*time.Hour),
		)...)
	}
	// Make the final turn exceed hdcWinMaxRawKeep (2600 collapsed steps) so
	// the initial window starts at this final turn (including its prompt!)
	// and fits in one viewport (MaxY == 0).
	all = append(all, makeHdcToolTurn(
		"cur",
		"Current final prompt on screen",
		2600,
		"",
		base.Add(10*time.Hour),
	)...)

	h := newHdcLoadEarlierHarness(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": "s1",
			"page": map[string]any{
				"start": 0,
				"end":   len(all),
				"items": all,
			},
		})
	}, 1200, 900)

	h.until(t, "current prompt rendered", func() bool {
		return h.tt.HasText("Current final prompt on screen")
	})
	ps := h.ps()
	if !ps.olderKeep {
		t.Fatalf("test setup invariant broken: the final turn alone filled the pane, winFirst=%q MaxY=%v", ps.winFirst, ps.scroll.MaxY)
	}
	// Advance well past Frame 1 (measure), Frame 2 (insert), and Frame 3+ (where
	// the old code evicted the newly loaded older page back to cur-u).
	h.step(12)

	if ps.winFirst == "cur-u" {
		t.Fatalf("Load earlier messages snapped back to cur-u! winFirst=%q scroll.Y=%v MaxY=%v following=%v",
			ps.winFirst, ps.scroll.Y, ps.scroll.MaxY, ps.following)
	}
	if !h.tt.HasText("Earlier reply 5 with enough text to scroll above the tail.") {
		t.Fatalf("older message did not stay visible after clicking Load earlier messages; winFirst=%q scroll.Y=%v MaxY=%v",
			ps.winFirst, ps.scroll.Y, ps.scroll.MaxY)
	}
	if ps.scroll.MaxY <= 100 {
		t.Fatalf("expected scrollable history above after Load earlier, got MaxY=%v", ps.scroll.MaxY)
	}

	// New live steps arriving right after clicking Load earlier must also not evict it.
	winBeforeLive := ps.winFirst
	live := make([]map[string]any, 0, 5)
	for i := range 5 {
		id := fmt.Sprintf("live-%d", i)
		live = append(live, map[string]any{
			"id":   id,
			"kind": "tool",
			"time": base.Add(11*time.Hour + time.Duration(i)*time.Second).Format(time.RFC3339),
			"tool": map[string]any{"id": id, "name": "Read", "summary": "/tmp/live.go", "done": true},
		})
	}
	h.feed <- map[string]any{"type": "items", "items": live, "end": len(all) + len(live)}
	h.until(t, "live items received", func() bool { return len(h.store().State().Items) == len(all)+len(live) })
	h.step(8)
	if ps.winFirst != winBeforeLive {
		t.Fatalf("live tool steps evicted user-loaded older history: winFirst went from %q to %q", winBeforeLive, ps.winFirst)
	}

	// Scrolling slightly up and back down to the end must also not rip visible
	// older messages off screen.
	ps.scroll.Y = max(0, ps.scroll.MaxY-80)
	h.step(3)
	ps.scroll.Y = ps.scroll.MaxY
	h.step(5)
	if !h.tt.HasText("Earlier reply 5 with enough text to scroll above the tail.") {
		t.Fatalf("returning to bottom evicted visible older reply; winFirst=%q Y=%v MaxY=%v", ps.winFirst, ps.scroll.Y, ps.scroll.MaxY)
	}
}

// A page fetched from the server for a short tail, the total item count past
// hdcWinKeep+hdcWinPage, must also stay loaded instead of snapping back to the
// tail on Frame 3.
func TestHdcLoadEarlierServerPageShortTailDoesNotSnapBack(t *testing.T) {
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	older := makeHdcToolTurn(
		"srv-old",
		"Server older prompt",
		120,
		strings.Repeat("Server older reply paragraph that must stay visible.\n\n", 6),
		base,
	)
	latest := makeHdcToolTurn(
		"srv-cur",
		"Server current prompt",
		280,
		"",
		base.Add(time.Hour),
	)

	h := newHdcLoadEarlierHarness(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("before") == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "s1",
				"page": map[string]any{
					"start": 100,
					"end":   200,
					"items": latest,
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": "s1",
			"page": map[string]any{
				"start": 0,
				"end":   100,
				"items": older,
			},
		})
	}, 1200, 900)

	h.until(t, "latest server page rendered", func() bool {
		return h.tt.HasText("Server current prompt")
	})
	h.until(t, "server older page fetched", func() bool { return len(h.store().State().Items) == len(older)+len(latest) })
	h.step(12)

	ps := h.ps()
	if ps.winFirst != "srv-old-u" {
		t.Fatalf("server older page was evicted back to %q (want srv-old-u); Y=%v MaxY=%v following=%v",
			ps.winFirst, ps.scroll.Y, ps.scroll.MaxY, ps.following)
	}
	if !h.tt.HasText("Server older reply paragraph that must stay visible.") {
		t.Fatalf("server older reply not visible after Load earlier")
	}
}

// A chat a little taller than its pane, at its end: its top is as near as it
// is to a reader who scrolled up, so the page before it comes too, once, and
// the view stays at the end.
func TestHdcLoadEarlierFollowingShortChatStaysAtEnd(t *testing.T) {
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	latest := makeHdcToolTurn(
		"short",
		"Short chat prompt",
		2,
		strings.Repeat("A short chat line to produce a small MaxY around 80-150px.\n\n", 14),
		base,
	)

	releaseOlder := make(chan struct{})
	h := newHdcLoadEarlierHarness(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("before") == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "s1",
				"page": map[string]any{
					"start": 100,
					"end":   200,
					"items": latest,
				},
			})
			return
		}
		<-releaseOlder
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": "s1",
			"page": map[string]any{
				"start": 0,
				"end":   100,
				"items": makeHdcToolTurn("older", "Older", 1, strings.Repeat("Older reply line.\n\n", 20), base.Add(-time.Hour)),
			},
		})
	}, 1200, 760)

	h.until(t, "older page asked for", func() bool { return h.reqHits.Load() > 0 })
	ps := h.ps()
	if y := ps.scroll.MaxY; y <= 0 || y >= hdcOlderReach {
		t.Fatalf("test setup invariant broken: got MaxY=%v, want 0 < MaxY < %v", y, hdcOlderReach)
	}
	close(releaseOlder)
	h.until(t, "older page in", func() bool { return len(h.store().State().Items) > len(latest) })
	h.step(15)
	if got := h.reqHits.Load(); got != 1 {
		t.Fatalf("asked for the older page %d times, want once", got)
	}
	if ps.scroll.Y != ps.scroll.MaxY || !ps.following {
		t.Fatalf("left the end: Y=%v MaxY=%v following=%v", ps.scroll.Y, ps.scroll.MaxY, ps.following)
	}
}

// With centered Chat Width enabled (rowsL > 19.5), hdcOlderMeasure must measure
// the prepended older groups at the actual column width so the scroll offset
// holds the previously-top message at the same Y, and Frame 2 must not cull
// visible rows into blank boxes.
func TestHdcLoadEarlierCenteredColumnAnchorNoJump(t *testing.T) {
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	longPara := strings.Repeat("Wrapped reading column paragraph text that takes twice as many lines in a 720px centered column compared to a 1400px full pane width. ", 8)
	older := []map[string]any{
		{"id": "o1-u", "kind": "user", "text": "Older wrapped turn 1", "time": base.Format(time.RFC3339)},
		{"id": "o1-a", "kind": "assistant", "text": longPara + "\n\n" + longPara, "time": base.Add(time.Minute).Format(time.RFC3339)},
		{"id": "o2-u", "kind": "user", "text": "Older wrapped turn 2", "time": base.Add(2 * time.Minute).Format(time.RFC3339)},
		{"id": "o2-a", "kind": "assistant", "text": longPara + "\n\n" + longPara, "time": base.Add(3 * time.Minute).Format(time.RFC3339)},
	}
	var latest []map[string]any
	for i := range 8 {
		latest = append(latest,
			map[string]any{"id": fmt.Sprintf("l%d-u", i), "kind": "user", "text": fmt.Sprintf("Latest anchor turn %d", i), "time": base.Add(time.Duration(10+i) * time.Minute).Format(time.RFC3339)},
			map[string]any{"id": fmt.Sprintf("l%d-a", i), "kind": "assistant", "text": strings.Repeat(fmt.Sprintf("Latest body line %d.\n\n", i), 6), "time": base.Add(time.Duration(10+i)*time.Minute + time.Second).Format(time.RFC3339)},
		)
	}

	releaseOlder := make(chan struct{})
	h := newHdcLoadEarlierHarness(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("before") == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "s1",
				"page":       map[string]any{"start": 100, "end": 200, "items": latest},
			})
			return
		}
		<-releaseOlder
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": "s1",
			"page":       map[string]any{"start": 0, "end": 100, "items": older},
		})
	}, 1500, 820)

	// Default Chat Width is "standard" (820px centered column on 1500px window).
	h.until(t, "latest turns loaded", func() bool {
		return h.tt.HasText("Latest anchor turn 7")
	})
	h.step(5)

	ps := h.ps()
	if ps.scroll.MaxY < 800 {
		t.Fatalf("expected tall latest page (MaxY >= 800), got %v", ps.scroll.MaxY)
	}
	// Scroll to top (triggers gated older-page fetch), settle a frame, and
	// record the exact screen Y of "Latest anchor turn 0" before older arrives.
	ps.following = false
	ps.scroll.Y = 0
	h.step(3)
	anchorRect, ok := h.tt.Find("Latest anchor turn 0")
	if !ok {
		t.Fatalf("Latest anchor turn 0 not found at top")
	}
	beforeY := anchorRect.Y
	close(releaseOlder)

	// Wait for older page to arrive and settle; verify every frame keeps
	// "Latest anchor turn 0" rendered (never culled blank!) and within 2px.
	h.until(t, "older page merged", func() bool { return len(h.store().State().Items) == len(older)+len(latest) })
	for f := range 6 {
		h.drain()
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()
		r, found := h.tt.Find("Latest anchor turn 0")
		if !found {
			t.Fatalf("frame %d after older page merge: Latest anchor turn 0 disappeared (blank-box cull or wrong jump! scroll.Y=%v MaxY=%v)",
				f, ps.scroll.Y, ps.scroll.MaxY)
		}
		// Once the older page is in flow and "Load earlier" is gone, Y should
		// match beforeY (within 2px).
		if ps.anchor == nil && ps.oldHold == 0 {
			if diff := math.Abs(float64(r.Y - beforeY)); diff > 2.0 {
				t.Fatalf("frame %d: anchor jumped from Y=%.2f to Y=%.2f (diff=%.2f, scroll.Y=%v MaxY=%v)",
					f, beforeY, r.Y, diff, ps.scroll.Y, ps.scroll.MaxY)
			}
		}
	}
}

// If a server LoadOlder request fails (HTTP 500), ps.anchor must clear and the
// row at the top say "Load earlier messages": pressed, it asks at once.
func TestHdcLoadEarlierFailedServerFetchClearsAnchor(t *testing.T) {
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	older := makeHdcToolTurn("retry-old", "Recovered older prompt", 2, "Recovered older reply", base)
	latest := makeHdcToolTurn("retry-cur", "Retry current prompt", 2, "Retry current reply", base.Add(time.Hour))

	var attempts atomic.Int32
	h := newHdcLoadEarlierHarness(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("before") == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "s1",
				"page":       map[string]any{"start": 100, "end": 200, "items": latest},
			})
			return
		}
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"boom"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": "s1",
			"page":       map[string]any{"start": 0, "end": 100, "items": older},
		})
	}, 1200, 900)

	h.until(t, "first older fetch attempted and finished", func() bool {
		return attempts.Load() >= 1 && !h.store().State().LoadingOlder && h.asks()
	})
	h.step(5)

	ps := h.ps()
	if ps.anchor != nil {
		t.Fatalf("ps.anchor stayed wedged non-nil after failed LoadOlder fetch")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("asked %d times right after a failure, want 1 until the wait is over", got)
	}

	if err := h.tt.Click("Load earlier messages"); err != nil {
		t.Fatalf("click after failure: %v", err)
	}
	h.until(t, "second older fetch succeeded", func() bool {
		return h.tt.HasText("Recovered older prompt")
	})
}

// A tool-heavy working turn with ~250 collapsed steps must not cause the
// initial window to drop all earlier turns and open half-empty.
func TestHdcToolHeavyInitialWindowShowsEarlierTurns(t *testing.T) {
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	var all []map[string]any
	for i := range 6 {
		all = append(all, makeHdcToolTurn(
			fmt.Sprintf("prev%d", i),
			fmt.Sprintf("Previous turn %d", i),
			3,
			fmt.Sprintf("Previous answer %d", i),
			base.Add(time.Duration(i)*time.Hour),
		)...)
	}
	all = append(all, makeHdcToolTurn("cur", "Latest working prompt", 260, "", base.Add(8*time.Hour))...)

	h := newHdcLoadEarlierHarness(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": "s1",
			"page":       map[string]any{"start": 0, "end": len(all), "items": all},
		})
	}, 1200, 900)

	h.until(t, "latest prompt rendered", func() bool {
		return h.tt.HasText("Latest working prompt")
	})
	h.step(5)

	if !h.tt.HasText("Previous answer 5") {
		t.Fatalf("initial window dropped all earlier turns above a 260-step collapsed turn; winFirst=%q", h.ps().winFirst)
	}
}

// When the final turn has user -> assistant -> 2600 collapsed steps, hdcWinCut
// lands on the step run (not a KindUser item). Loading earlier messages, then
// scrolling slightly up and back to the bottom must never evict the visible
// older messages above that turn.
func TestHdcLoadEarlierMidTurnStepCutDoesNotEvict(t *testing.T) {
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	var all []map[string]any
	for i := range 4 {
		all = append(all, makeHdcToolTurn(
			fmt.Sprintf("pre%d", i),
			fmt.Sprintf("Pre turn %d", i),
			3,
			strings.Repeat(fmt.Sprintf("Pre answer %d visible above the mid-turn cut.\n\n", i), 4),
			base.Add(time.Duration(i)*time.Hour),
		)...)
	}
	all = append(all,
		map[string]any{"id": "mid-u", "kind": "user", "text": "Start deep check", "time": base.Add(6 * time.Hour).Format(time.RFC3339)},
		map[string]any{"id": "mid-a", "kind": "assistant", "text": "Checking files now.", "time": base.Add(6*time.Hour + time.Second).Format(time.RFC3339)},
	)
	for i := range 2600 {
		id := fmt.Sprintf("mid-s%d", i)
		all = append(all, map[string]any{
			"id":   id,
			"kind": "tool",
			"time": base.Add(6*time.Hour + time.Duration(i+2)*time.Second).Format(time.RFC3339),
			"tool": map[string]any{"id": id, "name": "Read", "summary": fmt.Sprintf("/tmp/m_%d.go", i), "done": true},
		})
	}

	h := newHdcLoadEarlierHarness(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": "s1",
			"page":       map[string]any{"start": 0, "end": len(all), "items": all},
		})
	}, 1200, 900)

	h.until(t, "mid-turn step run and what is above it rendered", func() bool {
		return h.tt.HasText("Start deep check")
	})
	h.step(10)
	if !h.tt.HasText("Start deep check") || !h.tt.HasText("Checking files now.") {
		t.Fatalf("mid-turn Load earlier failed to keep user/assistant visible; winFirst=%q", h.ps().winFirst)
	}
	// Scroll up a bit (clears olderKeep) and back down to the bottom:
	// hdcWinSafeEvict must keep the visible turn on screen.
	ps := h.ps()
	ps.scroll.Y = max(0, ps.scroll.MaxY-100)
	h.step(3)
	ps.scroll.Y = ps.scroll.MaxY
	h.step(6)
	if !h.tt.HasText("Start deep check") {
		t.Fatalf("returning to bottom evicted visible turn opening; winFirst=%q Y=%v MaxY=%v", ps.winFirst, ps.scroll.Y, ps.scroll.MaxY)
	}
}

// hdcPagesHarness serves all as the server does, per items a page.
func hdcPagesHarness(t *testing.T, all []map[string]any, per, winW, winH int) *hdcLoadEarlierHarness {
	t.Helper()
	return newHdcLoadEarlierHarness(t, func(w http.ResponseWriter, r *http.Request) {
		end := len(all)
		if b, err := strconv.Atoi(r.URL.Query().Get("before")); err == nil {
			end = min(b, end)
		}
		start := max(0, end-per)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": "s1",
			"page":       map[string]any{"start": start, "end": end, "items": all[start:end]},
		})
	}, winW, winH)
}

// A long turn's last pages fold into a line or two that leave the pane mostly
// empty, with nothing to scroll: the pages before come by themselves, one
// after another, until there is something to scroll up to, and no further.
// "Load earlier messages" had to be pressed for each.
func TestHdcLoadEarlierFillsAPaneOfFoldedSteps(t *testing.T) {
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	var all []map[string]any
	for i := range 60 {
		all = append(all, makeHdcToolTurn(fmt.Sprintf("old%d", i), fmt.Sprintf("Earlier prompt %d", i), 8,
			strings.Repeat(fmt.Sprintf("Earlier reply %d.\n\n", i), 4), base.Add(time.Duration(i)*time.Minute))...)
	}
	all = append(all, makeHdcToolTurn("cur", "Current prompt", 400, "", base.Add(2*time.Hour))...)

	h := hdcPagesHarness(t, all, 60, 1200, 900)
	h.until(t, "earlier turns come by themselves", func() bool {
		if h.asks() {
			t.Fatal("asked to press for earlier messages, with none refused")
		}
		return h.tt.HasText("Current prompt") && h.tt.HasText("Earlier prompt 59") && h.ps().scroll.MaxY >= hdcOlderReach
	})
	h.step(30)
	ps := h.ps()
	asked := h.reqHits.Load()
	if ps.scroll.Y != ps.scroll.MaxY || !ps.following {
		t.Fatalf("left the end: Y=%v MaxY=%v following=%v", ps.scroll.Y, ps.scroll.MaxY, ps.following)
	}
	// 401 items of the turn are 7 pages, one of them there to begin with.
	if asked < 6 || asked > 8 {
		t.Fatalf("asked for %d pages, want what fills the pane (6 to 8)", asked)
	}
	time.Sleep(50 * time.Millisecond)
	h.step(30)
	if got := h.reqHits.Load(); got != asked {
		t.Fatalf("still asking with the pane full: %d pages, then %d", asked, got)
	}
}

// A chat already taller than its pane opens at its end and asks for nothing.
func TestHdcLoadEarlierTallChatAsksNothingAtItsEnd(t *testing.T) {
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	var all []map[string]any
	for i := range 60 {
		all = append(all, makeHdcToolTurn(fmt.Sprintf("t%d", i), fmt.Sprintf("Prompt %d", i), 1,
			strings.Repeat(fmt.Sprintf("Reply %d.\n\n", i), 4), base.Add(time.Duration(i)*time.Minute))...)
	}
	h := hdcPagesHarness(t, all, 60, 1200, 900)
	h.until(t, "chat opened at its end", func() bool { return h.tt.HasText("Prompt 59") })
	time.Sleep(50 * time.Millisecond)
	h.step(40)
	if got := h.reqHits.Load(); got != 0 {
		t.Fatalf("asked for %d earlier pages at the end of a tall chat (MaxY=%v)", got, h.ps().scroll.MaxY)
	}
}

// A page that keeps not coming is asked for less and less often: a chat that
// fits its pane asks with nobody scrolling.
func TestHdcOlderFailedWaitsLonger(t *testing.T) {
	ps := &hdcPaneSt{}
	for i, want := range []time.Duration{3 * time.Second, 6 * time.Second, 12 * time.Second, 24 * time.Second, 48 * time.Second, time.Minute, time.Minute} {
		ps.hdcOlderFailed()
		if got := time.Until(ps.olderRetryAt); got > want || got < want-time.Second {
			t.Fatalf("failure %d waits %v, want %v", i+1, got, want)
		}
	}
}

// The same with a turn past what the window keeps (hdcWinMaxRawKeep), the
// agent still working: what filled the pane stays there as steps come in, at
// the end, with nothing let go and asked for again.
func TestHdcLoadEarlierFilledPaneStaysFilledWhileWorking(t *testing.T) {
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	var all []map[string]any
	for i := range 30 {
		all = append(all, makeHdcToolTurn(fmt.Sprintf("old%d", i), fmt.Sprintf("Earlier prompt %d", i), 8,
			strings.Repeat(fmt.Sprintf("Earlier reply %d.\n\n", i), 4), base.Add(time.Duration(i)*time.Minute))...)
	}
	turn := makeHdcToolTurn("cur", "Current prompt", 3000, "", base.Add(2*time.Hour))
	const live = 600 // of the turn's steps, how many come while it is open
	all = append(all, turn[:len(turn)-live]...)

	h := hdcPagesHarness(t, all, 200, 1200, 900)
	h.tt.SetRendering(false)
	h.until(t, "earlier turns come by themselves", func() bool {
		return h.tt.HasText("Current prompt") && h.tt.HasText("Earlier prompt 29") && h.ps().scroll.MaxY >= hdcOlderReach
	})
	h.step(20)
	asked := h.reqHits.Load()
	fresh := turn[len(turn)-live:]
	for k := 0; k < live; k += 100 {
		h.feed <- map[string]any{"type": "items", "items": fresh[k : k+100]}
		want := fresh[k+99]["id"].(string)
		h.until(t, "live steps", func() bool {
			its := h.store().State().Items
			return its[len(its)-1].ID == want
		})
		for range 4 {
			h.step(1)
			if ps := h.ps(); !h.tt.HasText("Current prompt") || !h.tt.HasText("Earlier prompt 29") || ps.scroll.Y != ps.scroll.MaxY {
				t.Fatalf("after %d live steps: current %v, earlier %v, Y=%v MaxY=%v", k+100,
					h.tt.HasText("Current prompt"), h.tt.HasText("Earlier prompt 29"), ps.scroll.Y, ps.scroll.MaxY)
			}
		}
	}
	if got := h.reqHits.Load(); got != asked {
		t.Fatalf("asked for %d more pages while the agent worked", got-asked)
	}
}
