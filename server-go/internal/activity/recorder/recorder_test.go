package recorder

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/schema"
	appstore "github.com/yetone/alma/server-go/internal/store"
)

// fakeClock fires timers only when the test advances it.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	seq    int
	timers map[int]*fakeTimer
}

type fakeTimer struct {
	at  time.Time
	seq int
	f   func()
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 11, 20, 10, 0, 0, 0, time.Local), timers: map[int]*fakeTimer{}}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) AfterFunc(d time.Duration, f func()) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	id := c.seq
	c.timers[id] = &fakeTimer{at: c.now.Add(d), seq: id, f: f}
	return func() {
		c.mu.Lock()
		delete(c.timers, id)
		c.mu.Unlock()
	}
}

// advance moves time forward by d, firing each due timer at its time.
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	end := c.now.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		var next *fakeTimer
		for _, t := range c.timers {
			if t.at.After(end) {
				continue
			}
			if next == nil || t.at.Before(next.at) || (t.at.Equal(next.at) && t.seq < next.seq) {
				next = t
			}
		}
		if next == nil {
			c.now = end
			c.mu.Unlock()
			return
		}
		delete(c.timers, next.seq)
		if next.at.After(c.now) {
			c.now = next.at
		}
		c.mu.Unlock()
		next.f()
	}
}

// screen is the fake display: a background colour and a box.
type screen struct {
	mu  sync.Mutex
	bg  color.RGBA
	box image.Rectangle
	err error
	n   int
	// asked is the display of every shot, in order; displayErr fails the
	// shots of the displays it names.
	asked      []int
	displayErr map[int]error
}

func (s *screen) set(bg color.RGBA, box image.Rectangle) {
	s.mu.Lock()
	s.bg, s.box = bg, box
	s.mu.Unlock()
}

// shot is computerUseManager.shotDisplay over a 1280x720 display.
func (s *screen) shot(_ context.Context, out string, maxWidth int, quality float64, displayID int) (string, error) {
	s.mu.Lock()
	bg, box, err := s.bg, s.box, s.err
	s.n++
	s.asked = append(s.asked, displayID)
	if derr := s.displayErr[displayID]; derr != nil {
		err = derr
	}
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	w := min(maxWidth, 1280)
	h := w * 9 / 16
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := bg
			if (image.Point{X: x * 1280 / w, Y: y * 720 / h}).In(box) {
				c = color.RGBA{255 - bg.R, 255 - bg.G, 255 - bg.B, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: int(quality * 100)}); err != nil {
		return "", err
	}
	return out, os.WriteFile(out, buf.Bytes(), 0o644)
}

func (s *screen) shots() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

// displays is the display of each shot so far, in order.
func (s *screen) displays() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int(nil), s.asked...)
}

type harness struct {
	t     *testing.T
	r     *Recorder
	clock *fakeClock
	db    *sql.DB
	scr   *screen
	out   string
	logMu sync.Mutex
	logs  []string
}

func baseConfig(out string) *jsonx.Object {
	c := jsonx.NewObject()
	for _, kv := range [][2]any{
		{"enabled", true}, {"outputDir", out}, {"snapshotDebounceMs", 3000.0}, {"heartbeatIntervalMs", 120000.0},
		{"idleThresholdMs", 60000.0}, {"typingPauseMs", 1500.0}, {"visualCheckIntervalMs", 0.0},
		{"histogramChangeThreshold", 0.02}, {"pixelDiffThreshold", 0.01}, {"pixelTolerance", 8.0},
		{"enableOcr", true}, {"ocrLanguages", []any{"en-US"}}, {"ocrEveryN", 1.0}, {"ocrRedactRules", []any{}},
		{"enableInputMonitor", false}, {"sensitiveApps", []any{"com.1password.1password"}},
		{"maxStorageBytes", 10.0 * 1024 * 1024 * 1024}, {"captureFormat", "jpg"}, {"jpegQuality", 70.0},
		{"browserPollIntervalMs", 0.0}, {"nativeCaptureMac", true},
	} {
		c.Set(kv[0].(string), kv[1])
	}
	return c
}

func writeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func newHarness(t *testing.T, mutate func(*jsonx.Object), opt func(*Options)) *harness {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "data", appstore.DBFile)
	if _, err := schema.Migrate(context.Background(), dbPath); err != nil {
		t.Fatal(err)
	}
	db, err := appstore.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h := &harness{t: t, clock: newFakeClock(), db: db, scr: &screen{bg: color.RGBA{30, 30, 30, 255}}, out: filepath.Join(dir, "rec")}
	cfg := baseConfig(h.out)
	if mutate != nil {
		mutate(cfg)
	}
	o := Options{
		DB: func() *sql.DB { return db }, Home: filepath.Join(dir, "home"), GOOS: "darwin", Env: []string{"PATH=/usr/bin:/bin"},
		Getenv: func(string) string { return "" }, Clock: h.clock,
		Logf: func(f string, a ...any) {
			h.logMu.Lock()
			h.logs = append(h.logs, fmt.Sprintf(f, a...))
			h.logMu.Unlock()
		},
		Shot: h.scr.shot, ShotAvailable: func() bool { return true },
		OCRBinary:          writeScript(t, dir, "ocr", `echo "invoice ready token sk-abcdefghijklmnopqrstuvwx $2"`),
		InputMonitorBinary: writeScript(t, dir, "input", `exit 0`),
		BrowserTabBinary:   writeScript(t, dir, "tab", `exit 0`),
		FocusPoll:          func(context.Context) (string, error) { return "", fmt.Errorf("no display") },
	}
	if opt != nil {
		opt(&o)
	}
	h.r = New(o, cfg)
	t.Cleanup(h.r.Close)
	return h
}

// settle waits for the recorder's goroutines.
func (h *harness) settle() { h.r.wg.Wait() }

func (h *harness) input(kind string, extra ...any) {
	h.t.Helper()
	p := jsonx.NewObject()
	p.Set("type", kind)
	p.Set("timestamp", float64(h.clock.Now().UnixMilli()))
	for i := 0; i+1 < len(extra); i += 2 {
		p.Set(extra[i].(string), extra[i+1])
	}
	if err := h.r.HandleInput(p); err != nil {
		h.t.Fatalf("handle %s: %v", kind, err)
	}
	h.settle()
}

func (h *harness) rows(q string, args ...any) []string {
	h.t.Helper()
	rs, err := h.db.Query(q, args...)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rs.Close()
	cols, _ := rs.Columns()
	var out []string
	for rs.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rs.Scan(ptrs...); err != nil {
			h.t.Fatal(err)
		}
		parts := make([]string, len(vals))
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			parts[i] = fmt.Sprint(v)
		}
		out = append(out, strings.Join(parts, "|"))
	}
	return out
}

func (h *harness) count(q string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRow(q, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *harness) logged(sub string) bool {
	h.logMu.Lock()
	defer h.logMu.Unlock()
	for _, l := range h.logs {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

func TestSessionEventsAndCapture(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.r.Start()
	h.settle() // swift helpers (fakes)
	h.input("app_focus", "bundleId", "com.apple.Safari", "appName", "Safari")
	if n := h.count(`SELECT COUNT(*) FROM activity_snapshots`); n != 1 {
		t.Fatalf("snapshots after app_focus = %d", n)
	}
	// The same screen again, after the debounce: a duplicate, no row.
	h.clock.advance(4 * time.Second)
	h.input("click", "x", 10.0, "y", 20.0, "button", "left")
	if n := h.count(`SELECT COUNT(*) FROM activity_snapshots`); n != 1 {
		t.Fatalf("a duplicate click frame was stored: %d", n)
	}
	// Compare-first: the click took only a compare frame.
	if got := h.scr.shots(); got != 3 { // app_focus: compare+full, click: compare
		t.Fatalf("shots = %d, want 3", got)
	}
	// A changed screen is stored.
	h.scr.set(color.RGBA{30, 30, 30, 255}, image.Rect(0, 0, 900, 500))
	h.clock.advance(4 * time.Second)
	h.input("click", "x", 11.0)
	if n := h.count(`SELECT COUNT(*) FROM activity_snapshots`); n != 2 {
		t.Fatalf("changed frame not stored: %d", n)
	}
	ev := h.rows(`SELECT kind, app_name, data FROM activity_events ORDER BY timestamp, rowid`)
	want := []string{
		`app_focus|Safari|{"bundleId":"com.apple.Safari"}`,
		`click|Safari|{"x":10,"y":20,"button":"left"}`,
		`click|Safari|{"x":11}`,
	}
	if strings.Join(ev, "\n") != strings.Join(want, "\n") {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(ev, "\n"), strings.Join(want, "\n"))
	}
	snaps := h.rows(`SELECT trigger, app_name, width, height, diff_pct IS NULL FROM activity_snapshots ORDER BY timestamp`)
	if snaps[0] != "app_focus|Safari|1280|720|1" || !strings.HasPrefix(snaps[1], "click|Safari|1280|720|0") {
		t.Fatalf("snapshots: %v", snaps)
	}
	// OCR ran on each stored frame, redacted, with the languages.
	ocr := h.rows(`SELECT text FROM activity_ocr_frames`)
	if len(ocr) != 2 || ocr[0] != "invoice ready token [REDACTED:API_KEY] en-US" {
		t.Fatalf("ocr: %v", ocr)
	}
	// Counters on the session.
	s := h.rows(`SELECT event_count, snapshot_count, app_names, ended_at IS NULL FROM activity_sessions`)
	if len(s) != 1 || !strings.HasPrefix(s[0], `3|2|["Safari"]|1`) {
		t.Fatalf("session: %v", s)
	}
	// The temp dir holds no stray compare frames.
	if left, _ := os.ReadDir(filepath.Join(h.out, ".capture-tmp")); len(left) != 0 {
		t.Fatalf("capture-tmp left %d files", len(left))
	}
	h.r.Stop()
	if !h.logged("session closed (shutdown)") {
		t.Fatal("no shutdown close log")
	}
	if n := h.count(`SELECT COUNT(*) FROM activity_sessions WHERE ended_at IS NULL`); n != 0 {
		t.Fatal("session left open")
	}
}

func TestKeypressBatchingAndTypingPause(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.r.Start()
	h.settle()
	h.input("app_focus", "bundleId", "com.microsoft.VSCode", "appName", "Code")
	for i := 0; i < 3; i++ {
		h.clock.advance(100 * time.Millisecond)
		h.input("keypress", "keyCode", float64(i), "modifiers", "x")
	}
	if n := h.count(`SELECT COUNT(*) FROM activity_events WHERE kind='keypress'`); n != 0 {
		t.Fatal("flushed early")
	}
	h.clock.advance(time.Second)
	h.settle()
	got := h.rows(`SELECT data FROM activity_events WHERE kind='keypress'`)
	if len(got) != 1 || !strings.Contains(got[0], `"count":3`) || !strings.Contains(got[0], `"lastKeyCode":2,"modifiers":null`) {
		t.Fatalf("keypress rows: %v", got)
	}
	// 40 keys flush at once.
	h.clock.advance(3 * time.Second)
	h.settle()
	before := h.scr.shots()
	for i := 0; i < 40; i++ {
		h.input("keypress", "keyCode", 1.0)
	}
	if n := h.count(`SELECT COUNT(*) FROM activity_events WHERE kind='keypress'`); n != 2 {
		t.Fatalf("batch of 40 not flushed: %d", n)
	}
	// The typing pause took a (duplicate, dropped) compare frame.
	h.clock.advance(5 * time.Second)
	h.settle()
	if h.scr.shots() != before+1 {
		t.Fatalf("typing pause shots %d -> %d", before, h.scr.shots())
	}
}

func TestSensitiveLockAndIdle(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.r.Start()
	h.settle()
	h.input("app_focus", "bundleId", "com.1password.1password", "appName", "1Password")
	h.input("keypress")
	h.clock.advance(time.Second)
	h.input("click")
	h.clock.advance(5 * time.Second)
	h.input("keypress")
	got := h.rows(`SELECT kind, data FROM activity_events ORDER BY timestamp`)
	if len(got) != 2 || got[0] != `system|{"suppressed":true,"reason":"sensitive_app"}` || got[1] != got[0] {
		t.Fatalf("sensitive events: %v", got)
	}
	if h.count(`SELECT COUNT(*) FROM activity_snapshots`) != 0 {
		t.Fatal("captured a sensitive app")
	}
	h.input("app_focus", "bundleId", "com.apple.Terminal", "appName", "Terminal")
	h.input("lock")
	if n := h.count(`SELECT COUNT(*) FROM activity_sessions WHERE ended_at IS NULL`); n != 0 {
		t.Fatal("lock left the session open")
	}
	h.clock.advance(10 * time.Second)
	h.input("click") // locked: dropped
	if n := h.count(`SELECT COUNT(*) FROM activity_events WHERE kind='click'`); n != 0 {
		t.Fatal("click while locked recorded")
	}
	h.input("unlock")
	h.clock.advance(61 * time.Second) // idle threshold
	if n := h.count(`SELECT COUNT(*) FROM activity_sessions WHERE ended_at IS NULL`); n != 0 {
		t.Fatal("idle timer left the session open")
	}
	kinds := h.rows(`SELECT kind FROM activity_events ORDER BY timestamp, rowid`)
	if strings.Join(kinds, ",") != "system,system,app_focus,lock,unlock" {
		t.Fatalf("kinds: %v", kinds)
	}
}

func TestHeartbeatKeepsDuplicateAndBackoff(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.r.Start()
	h.settle()
	h.clock.advance(120 * time.Second)
	h.settle()
	h.clock.advance(120 * time.Second)
	h.settle()
	rows := h.rows(`SELECT trigger, diff_pct FROM activity_snapshots ORDER BY timestamp`)
	if len(rows) != 2 || rows[1] != "heartbeat|0" {
		t.Fatalf("heartbeat rows: %v", rows)
	}
	// A failing daemon is not given up (G403): the headless server has
	// no desktopCapturer to fall back to, so the next capture asks the
	// daemon again.
	h.scr.mu.Lock()
	h.scr.err = fmt.Errorf("screen recording denied")
	h.scr.mu.Unlock()
	h.clock.advance(120 * time.Second)
	h.settle()
	if h.logged("native capture unavailable") || !h.logged("heartbeat capture error: "+errNoScreenSource+" (native capture: screen recording denied)") {
		t.Fatalf("failure logs: %v", h.logs)
	}
	h.scr.mu.Lock()
	h.scr.err = nil
	h.scr.mu.Unlock()
	h.clock.advance(120 * time.Second)
	h.settle()
	if n := len(h.rows(`SELECT trigger FROM activity_snapshots`)); n != 3 {
		t.Fatalf("the daemon back: %d snapshots, want 3", n)
	}
}

// G403's kill switch: a failing daemon falls back for the rest of the
// run, as in Node, and the fallback has no screen.
func TestG403NativeGiveUpKillSwitch(t *testing.T) {
	h := newHarness(t, nil, func(o *Options) {
		o.Getenv = func(k string) string {
			if k == "ALMA_NODE_REC_NATIVE_GIVEUP" {
				return "1"
			}
			return ""
		}
	})
	h.r.Start()
	h.settle()
	h.clock.advance(120 * time.Second)
	h.settle()
	h.scr.mu.Lock()
	h.scr.err = fmt.Errorf("screen recording denied")
	h.scr.mu.Unlock()
	h.clock.advance(120 * time.Second)
	h.settle()
	if !h.logged("native capture unavailable") || !h.logged("heartbeat capture error: "+errNoScreenSource) {
		t.Fatalf("fallback logs: %v", h.logs)
	}
	h.scr.mu.Lock()
	h.scr.err = nil
	h.scr.mu.Unlock()
	before := len(h.rows(`SELECT trigger FROM activity_snapshots`))
	h.clock.advance(120 * time.Second)
	h.settle()
	if n := len(h.rows(`SELECT trigger FROM activity_snapshots`)); n != before {
		t.Fatalf("given-up daemon asked again: %d snapshots, had %d", n, before)
	}
}

// The visual poll runs while the user is at the computer and stops once
// nobody has touched it for the idle threshold (60s): no session, picture
// or OCR for a screen nobody is using.
func TestVisualChangeStopsWhenAway(t *testing.T) {
	h := newHarness(t, func(c *jsonx.Object) {
		c.Set("visualCheckIntervalMs", 10000.0)
		c.Set("enableInputMonitor", true)
		c.Set("heartbeatIntervalMs", 3600000.0)
	}, nil)
	h.r.Start()
	h.settle()
	h.r.mu.Lock()
	h.r.lastInputAt = float64(h.clock.Now().UnixMilli())
	h.r.mu.Unlock()
	var at []int
	for tick := 1; tick <= 40; tick++ {
		before := h.scr.shots()
		h.clock.advance(10 * time.Second)
		h.settle()
		if h.scr.shots() != before {
			at = append(at, tick)
		}
	}
	if want := "[1 2 3 4 5 6]"; fmt.Sprint(at) != want {
		t.Fatalf("visual ticks %v, want %s", at, want)
	}
	if n := h.count(`SELECT COUNT(*) FROM activity_sessions`); n != 1 {
		t.Fatalf("sessions: %d, want the one before going away", n)
	}
	// Input brings it back.
	h.input("click")
	before := h.scr.shots()
	h.clock.advance(10 * time.Second)
	h.settle()
	if h.scr.shots() == before {
		t.Fatal("visual poll did not resume after input")
	}
}

func TestUpdateConfigRestartsOnlyOnChange(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.r.Start()
	h.settle()
	h.r.UpdateConfig(baseConfig(h.out))
	if h.logged("Stopping") {
		t.Fatal("same config restarted")
	}
	c := baseConfig(h.out)
	c.Set("snapshotDebounceMs", 5000.0)
	h.r.UpdateConfig(c)
	if !h.logged("Stopping") || !h.r.Running() {
		t.Fatal("changed config did not restart")
	}
	c = baseConfig(h.out)
	c.Set("enabled", false)
	h.r.UpdateConfig(c)
	if h.r.Running() {
		t.Fatal("disabled config kept running")
	}
	st := h.r.Status()
	if st.Val("running") != false || st.Val("currentSessionId") != nil {
		t.Fatalf("status %s", jsonx.Marshal(st))
	}
}

func TestPowerEventsAndFocusPoll(t *testing.T) {
	names := []string{"Code", "Code", "Firefox"}
	var mu sync.Mutex
	h := newHarness(t, nil, func(o *Options) {
		o.GOOS = "linux"
		o.FocusPoll = func(context.Context) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			if len(names) == 0 {
				return "Firefox\n", nil
			}
			n := names[0]
			names = names[1:]
			return " " + n + "\n", nil
		}
	})
	h.r.Start()
	for i := 0; i < 4; i++ {
		h.clock.advance(3 * time.Second)
		h.settle()
	}
	got := h.rows(`SELECT app_name, data FROM activity_events ORDER BY timestamp, rowid`)
	if strings.Join(got, "\n") != "Code|{\"bundleId\":\"Code\",\"via\":\"poll\"}\nFirefox|{\"bundleId\":\"Firefox\",\"via\":\"poll\"}" {
		t.Fatalf("focus events:\n%s", strings.Join(got, "\n"))
	}
	h.r.PowerEvent("lock-screen")
	h.clock.advance(3 * time.Second)
	h.settle()
	if n := h.count(`SELECT COUNT(*) FROM activity_events WHERE kind='lock' AND data LIKE '%powerMonitor%'`); n != 1 {
		t.Fatal("no power lock")
	}
	before := h.count(`SELECT COUNT(*) FROM activity_snapshots`)
	h.clock.advance(120 * time.Second)
	h.settle()
	if h.count(`SELECT COUNT(*) FROM activity_snapshots`) != before {
		t.Fatal("captured while locked")
	}
	h.r.PowerEvent("resume")
	h.clock.advance(120 * time.Second)
	h.settle()
	// Off macOS there is no daemon: desktopCapturer has no source.
	if !h.logged(errNoScreenSource) {
		t.Fatal("expected the no-source error off macOS")
	}
}

func TestWaylandAndPlatform(t *testing.T) {
	h := newHarness(t, nil, func(o *Options) {
		o.GOOS = "linux"
		o.Getenv = func(k string) string {
			if k == "XDG_SESSION_TYPE" {
				return " Wayland "
			}
			return ""
		}
	})
	h.r.Start()
	if h.r.Running() || !h.logged("Wayland session detected") {
		t.Fatal("started on Wayland")
	}
	h2 := newHarness(t, nil, func(o *Options) { o.GOOS = "freebsd" })
	h2.r.Start()
	if h2.r.Running() || !h2.logged("Unsupported platform: freebsd") {
		t.Fatal("started on freebsd")
	}
}

func TestStartClosesLeftoverSessions(t *testing.T) {
	h := newHarness(t, nil, nil)
	if _, err := h.db.Exec(`INSERT INTO activity_sessions (id, started_at, created_at, updated_at) VALUES ('old', 1000, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	h.r.Start()
	h.settle()
	if got := h.rows(`SELECT ended_at IS NOT NULL FROM activity_sessions WHERE id='old'`); got[0] != "1" {
		t.Fatal("leftover session not closed")
	}
}

func TestDailySummaryKickAndDefer(t *testing.T) {
	var mu sync.Mutex
	var keys []string
	defer1 := true
	h := newHarness(t, nil, func(o *Options) {
		o.DailySummary = func(_ context.Context, key string) error {
			mu.Lock()
			defer mu.Unlock()
			keys = append(keys, key)
			if defer1 {
				defer1 = false
				return ErrSummaryDeferred
			}
			return nil
		}
	})
	h.r.Start()
	h.settle()
	h.clock.advance(2 * time.Minute)
	h.settle()
	h.clock.advance(13 * time.Minute)
	h.settle()
	mu.Lock()
	defer mu.Unlock()
	if fmt.Sprint(keys) != "[2026-11-19 2026-11-19]" {
		t.Fatalf("keys %v", keys)
	}
	if !h.logged("Generated daily summary for 2026-11-19") {
		t.Fatal("no generated log")
	}
}

func TestBrowserVisit(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.r.Start()
	h.settle()
	h.input("app_focus", "bundleId", "com.google.Chrome", "appName", "Google Chrome")
	h.r.mu.Lock()
	err := h.r.browserScriptOut("com.google.Chrome", "https://example.com/a\t Example A \nignored")
	h.r.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	h.r.mu.Lock()
	_ = h.r.browserScriptOut("com.google.Chrome", "https://example.com/a\tExample A")
	_ = h.r.browserScriptOut("com.google.Chrome", "file:///x\tLocal")
	h.r.mu.Unlock()
	got := h.rows(`SELECT kind, data FROM activity_events WHERE kind IN ('browser_visit','window_title') ORDER BY rowid`)
	want := []string{
		`browser_visit|{"url":"https://example.com/a","title":"Example A","bundleId":"com.google.Chrome"}`,
		`window_title|{"title":"Example A","bundleId":"com.google.Chrome","source":"browser"}`,
	}
	sort.Strings(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("browser rows:\n%s", strings.Join(got, "\n"))
	}
	// The next snapshot of that browser carries the tab title.
	h.scr.set(color.RGBA{200, 10, 10, 255}, image.Rect(0, 0, 100, 100))
	h.clock.advance(4 * time.Second)
	h.input("click")
	if got := h.rows(`SELECT window_title FROM activity_snapshots WHERE trigger='click'`); len(got) != 1 || got[0] != "Example A" {
		t.Fatalf("window title %v", got)
	}
}

func TestBindErrorsMatchNode(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.r.Start()
	h.settle()
	// appName as an object: better-sqlite3 refuses to bind it, nothing written.
	p := jsonx.NewObject()
	p.Set("type", "click")
	p.Set("appName", jsonx.NewObject())
	if err := h.r.HandleInput(p); err == nil || !strings.Contains(err.Error(), "can only bind") {
		t.Fatalf("err %v", err)
	}
	if h.count(`SELECT COUNT(*) FROM activity_events`) != 0 {
		t.Fatal("row written")
	}
}

// Off macOS the native app's /screen/shot is the screen (Discord:
// bennyshi2020): before it, Windows recorded sessions with no frames.
func TestHostShotOffMacOS(t *testing.T) {
	var asked []int
	var mu sync.Mutex
	h := newHarness(t, nil, func(o *Options) {
		o.GOOS = "windows"
		o.HostShot = func(ctx context.Context, maxWidth int, quality float64) ([]byte, error) {
			mu.Lock()
			asked = append(asked, maxWidth)
			mu.Unlock()
			p, err := o.Shot(ctx, filepath.Join(t.TempDir(), "x.jpg"), maxWidth, quality, 0)
			if err != nil {
				return nil, err
			}
			return os.ReadFile(p)
		}
	})
	h.r.Start()
	h.settle()
	h.clock.advance(120 * time.Second)
	h.settle()
	files := h.rows(`SELECT file_path FROM activity_snapshots`)
	if len(files) == 0 {
		t.Fatalf("no snapshot; logs: %v", h.logs)
	}
	for _, f := range files {
		if b, err := os.ReadFile(f); err != nil || len(b) < 2 || b[0] != 0xff || b[1] != 0xd8 {
			t.Fatalf("snapshot %s is not the app's JPEG (%v)", f, err)
		}
	}
	if !h.logged(hostCaptureLog) || h.logged(errNoScreenSource) {
		t.Fatalf("logs: %v", h.logs)
	}
	mu.Lock()
	n := len(asked)
	mu.Unlock()
	if n == 0 {
		t.Fatal("the app was never asked")
	}
	// The app gone: the frame is skipped, with why.
	h.r.mu.Lock()
	h.r.opt.HostShot = func(context.Context, int, float64) ([]byte, error) {
		return nil, fmt.Errorf("the Alma app's screen capture is not registered")
	}
	h.r.mu.Unlock()
	h.clock.advance(120 * time.Second)
	h.settle()
	if !h.logged(errNoScreenSource + " (the Alma app's screen capture is not registered)") {
		t.Fatalf("logs: %v", h.logs)
	}
}

// A Mac with a second monitor: the frames are of the display the user is
// working on, the daemon asked which one once per capture, for the compare
// frame and the full frame alike.
func TestCaptureFollowsTheActiveDisplay(t *testing.T) {
	var mu sync.Mutex
	asks := 0
	h := newHarness(t, nil, func(o *Options) {
		o.ActiveDisplay = func(context.Context) (int, error) {
			mu.Lock()
			asks++
			mu.Unlock()
			return 7, nil
		}
	})
	h.r.Start()
	h.settle()
	h.input("app_focus", "bundleId", "com.apple.Safari", "appName", "Safari")
	if n := h.count(`SELECT COUNT(*) FROM activity_snapshots`); n != 1 {
		t.Fatalf("snapshots = %d, want 1", n)
	}
	// app_focus took a compare frame and a full one, of the one display.
	if got := fmt.Sprint(h.scr.displays()); got != "[7 7]" {
		t.Fatalf("displays shot: %s, want [7 7]", got)
	}
	if snap := h.rows(`SELECT width, height FROM activity_snapshots`); snap[0] != "1280|720" {
		t.Fatalf("snapshot: %v", snap)
	}
	// The same screen after the debounce: a duplicate, but of the display
	// the user is on.
	h.clock.advance(4 * time.Second)
	h.input("click", "x", 10.0, "y", 20.0, "button", "left")
	if got := fmt.Sprint(h.scr.displays()); got != "[7 7 7]" {
		t.Fatalf("displays shot: %s, want [7 7 7]", got)
	}
	mu.Lock()
	n := asks
	mu.Unlock()
	if n != 2 { // one per capture, not one per frame
		t.Fatalf("the active display was asked %d times for two captures", n)
	}
	if n := strings.Count(strings.Join(h.logs, "\n"), "[ActivityRecorder] capturing display 7"); n != 1 {
		t.Fatalf("the display was logged %d times, want once: %v", n, h.logs)
	}
}

// No display to follow: the primary display is what the recorder always
// shot, the frames go on and nothing is logged about displays.
func TestPrimaryDisplayWhenTheActiveOneIsUnknown(t *testing.T) {
	for _, tc := range []struct {
		name   string
		active func(context.Context) (int, error)
	}{
		{"error", func(context.Context) (int, error) { return 0, fmt.Errorf("screen_windows: no focused window") }},
		{"no display", func(context.Context) (int, error) { return 0, nil }},
		{"not wired", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil, func(o *Options) { o.ActiveDisplay = tc.active })
			h.r.Start()
			h.settle()
			h.input("app_focus", "bundleId", "com.apple.Safari", "appName", "Safari")
			if n := h.count(`SELECT COUNT(*) FROM activity_snapshots`); n != 1 {
				t.Fatalf("snapshots = %d, want 1", n)
			}
			for _, id := range h.scr.displays() {
				if id != 0 {
					t.Fatalf("displays shot: %v, want the primary display", h.scr.displays())
				}
			}
			if h.logged("capturing display") {
				t.Fatalf("logs: %v", h.logs)
			}
		})
	}
}

// The display the user was on went away (unplugged, asleep): the primary
// display instead, in the same capture, and the frame is stored.
func TestActiveDisplayGoneFallsBackToThePrimary(t *testing.T) {
	h := newHarness(t, nil, func(o *Options) {
		o.ActiveDisplay = func(context.Context) (int, error) { return 7, nil }
	})
	h.scr.mu.Lock()
	h.scr.displayErr = map[int]error{7: fmt.Errorf("The display could not be captured")}
	h.scr.mu.Unlock()
	h.r.Start()
	h.settle()
	h.input("app_focus", "bundleId", "com.apple.Safari", "appName", "Safari")
	if n := h.count(`SELECT COUNT(*) FROM activity_snapshots`); n != 1 {
		t.Fatalf("snapshots = %d, want 1", n)
	}
	// The compare frame's shot of that display failed, the primary one
	// answered it, and the full frame asked the primary straight away.
	if got := fmt.Sprint(h.scr.displays()); got != "[7 0 0]" {
		t.Fatalf("displays shot: %s, want [7 0 0]", got)
	}
	if !h.logged("display 7: The display could not be captured; the primary display instead") {
		t.Fatalf("logs: %v", h.logs)
	}
	if !h.logged("[ActivityRecorder] capturing the primary display") {
		t.Fatalf("logs: %v", h.logs)
	}
}
