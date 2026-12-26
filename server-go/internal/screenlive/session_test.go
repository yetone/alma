package screenlive

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// ---- fakes: the helper, the phone's socket and the clock ----

type helperCall struct {
	Lane, Cmd string
	Args      string
}

type fakeHelper struct {
	mu     sync.Mutex
	calls  []helperCall
	answer func(lane, cmd string, args *jsonx.Object) (any, error)
}

func (h *fakeHelper) Call(ctx context.Context, lane, cmd string, args any, timeout time.Duration) (any, error) {
	o, _ := jsonx.AsObject(args)
	h.mu.Lock()
	h.calls = append(h.calls, helperCall{Lane: lane, Cmd: cmd, Args: jsonx.MarshalString(args)})
	answer := h.answer
	h.mu.Unlock()
	if ctx.Err() != nil {
		return nil, &HelperError{Code: "aborted", Message: "aborted"}
	}
	if answer == nil {
		return obj("ok", true), nil
	}
	return answer(lane, cmd, o)
}

func (h *fakeHelper) of(cmd string) []helperCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []helperCall
	for _, c := range h.calls {
		if c.Cmd == cmd {
			out = append(out, c)
		}
	}
	return out
}

type fakeConn struct {
	mu         sync.Mutex
	texts      []string
	bins       [][]byte
	buffered   int
	terminated bool
}

func (c *fakeConn) SendText(b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.texts = append(c.texts, string(b))
}
func (c *fakeConn) SendBinary(b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bins = append(c.bins, b)
}
func (c *fakeConn) Buffered() int { c.mu.Lock(); defer c.mu.Unlock(); return c.buffered }
func (c *fakeConn) Terminate()    { c.mu.Lock(); defer c.mu.Unlock(); c.terminated = true }

// sent: the messages of one type, parsed.
func (c *fakeConn) sent(typ string) []*jsonx.Object {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []*jsonx.Object
	for _, t := range c.texts {
		v, _ := jsonx.Parse([]byte(t))
		o, _ := jsonx.AsObject(v)
		if o != nil && o.Val("type") == typ {
			out = append(out, o)
		}
	}
	return out
}

type fakeTimer struct {
	at      time.Time
	f       func()
	stopped bool
}

type fakeClock struct {
	mu     sync.Mutex
	t      time.Time
	timers []*fakeTimer
}

func newFakeClock() *fakeClock { return &fakeClock{t: time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)} }

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

func (c *fakeClock) AfterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	ft := &fakeTimer{at: c.t.Add(d), f: f}
	c.timers = append(c.timers, ft)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		was := !ft.stopped
		ft.stopped = true
		return was
	}
}

// advance moves time on, firing what falls due in order (in this goroutine).
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	end := c.t.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		var next *fakeTimer
		for _, ft := range c.timers {
			if !ft.stopped && !ft.at.After(end) && (next == nil || ft.at.Before(next.at)) {
				next = ft
			}
		}
		if next == nil {
			c.t = end
			c.mu.Unlock()
			return
		}
		next.stopped = true
		if next.at.After(c.t) {
			c.t = next.at
		}
		c.mu.Unlock()
		next.f()
	}
}

// settle waits (real time, briefly) for cond: the helper calls run in goroutines.
func settle(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

type rig struct {
	hub    *Hub
	helper *fakeHelper
	conn   *fakeConn
	clock  *fakeClock
	logs   *[]string
	files  map[string][]byte
	rmMu   sync.Mutex
	rm     []string
	logMu  sync.Mutex
}

var jpegA = base64.StdEncoding.EncodeToString([]byte("\xff\xd8jpeg-A"))
var jpegB = base64.StdEncoding.EncodeToString([]byte("\xff\xd8jpeg-B"))

func newRig(t *testing.T, displays []Display) *rig {
	t.Helper()
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	r := &rig{helper: &fakeHelper{}, conn: &fakeConn{}, clock: newFakeClock(), logs: &[]string{}, files: map[string][]byte{}}
	r.hub = NewHub(Deps{
		Helper:          r.helper,
		HelperAvailable: func() bool { return true },
		Displays:        func() []Display { return displays },
		Now:             r.clock.Now,
		AfterFunc:       r.clock.AfterFunc,
		ReadFile: func(p string) ([]byte, error) {
			if b, ok := r.files[p]; ok {
				return b, nil
			}
			return nil, errors.New("no such file")
		},
		RemoveFile: func(p string) error { r.rmMu.Lock(); defer r.rmMu.Unlock(); r.rm = append(r.rm, p); return nil },
		TempDir:    t.TempDir(),
		Logf: func(f string, a ...any) {
			r.logMu.Lock()
			defer r.logMu.Unlock()
			*r.logs = append(*r.logs, fmt.Sprintf(f, a...))
		},
	})
	return r
}

var twoDisplays = []Display{
	{ID: 1, HasID: true, Label: "Built-in Retina Display", Internal: true, Primary: true, Width: 1512, Height: 982, Scale: 2},
	{ID: 7, HasID: true, Width: 2560, Height: 1440, Scale: 1},
}

func shotAnswer(data string, w, h float64) func(lane, cmd string, args *jsonx.Object) (any, error) {
	return func(lane, cmd string, args *jsonx.Object) (any, error) {
		switch cmd {
		case "shot_display":
			return obj("data", data, "path", args.Val("out"), "width", w, "height", h, "shows_cursor", false), nil
		}
		return obj("ok", true), nil
	}
}

func armed(s *Session) func() bool {
	return func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.pump != nil
	}
}

func (r *rig) pending(s *Session) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.pumpBusy
}

// ---- tests ----

func TestG201bStatusAndFirstFrame(t *testing.T) {
	r := newRig(t, twoDisplays)
	r.helper.answer = shotAnswer(jpegA, 1512, 982)
	disp := int64(7)
	s := r.hub.Open(r.conn, Options{DisplayID: &disp, Ack: true})
	t.Cleanup(s.Close)

	st := r.conn.sent("status")
	if len(st) != 1 {
		t.Fatalf("status: %v", r.conn.texts)
	}
	want := `{"type":"status","bound":true,"displayId":7,"width":2560,"height":1440,"scale":1,"mode":"jpeg","locked":false,"platform":"darwin",` +
		`"displays":[{"id":1,"name":"Built-in Retina Display","width":1512,"height":982,"scale":2,"primary":true},{"id":7,"name":"Display 2","width":2560,"height":1440,"scale":1,"primary":false}],` +
		`"windows":true,"windowOrb":true,"windowClose":"mac","windowFocus":true,"displayModes":true,"phoneDisplay":false,"mediaKeys":true}`
	if got := jsonx.MarshalString(st[0]); got != want {
		t.Fatalf("status\n got %s\nwant %s", got, want)
	}

	r.clock.advance(0)
	settle(t, "first frame", func() bool { return len(r.conn.sent("frame")) == 1 })
	shot := r.helper.of("shot_display")[0]
	if !strings.Contains(shot.Args, `"display_id":7,"shows_cursor":true,"inline":true`) || !strings.HasPrefix(shot.Args, `{"out":"`) {
		t.Fatalf("shot args %s", shot.Args)
	}
	f := r.conn.sent("frame")[0]
	if f.Val("data") != jpegA || f.Val("seq") != float64(1) || f.Val("width") != float64(1512) {
		t.Fatalf("frame %v", f)
	}
	if vp := r.conn.sent("viewport"); len(vp) != 1 || jsonx.MarshalString(vp[0]) != `{"type":"viewport","width":1512,"height":982}` {
		t.Fatalf("viewport %v", vp)
	}
	// The shot can leave the cursor out: the phone hears it draws none (it does not point).
	if p := r.conn.sent("pointer"); len(p) != 1 || p[0].Val("phone") != false {
		t.Fatalf("pointer %v", p)
	}

	// The same picture again is not sent twice; nor while the last is undrawn.
	settle(t, "pump idle", func() bool { return r.pending(s) })
	r.clock.advance(jpegInterval)
	settle(t, "second shot", func() bool { return len(r.helper.of("shot_display")) == 2 })
	settle(t, "pump idle", func() bool { return r.pending(s) })
	if n := len(r.conn.sent("frame")); n != 1 {
		t.Fatalf("dup sent: %d", n)
	}
	r.helper.mu.Lock()
	r.helper.answer = shotAnswer(jpegB, 1512, 982)
	r.helper.mu.Unlock()
	r.clock.advance(jpegInterval)
	settle(t, "third shot", func() bool { return len(r.helper.of("shot_display")) == 3 })
	settle(t, "second frame", func() bool { return len(r.conn.sent("frame")) == 2 })
	if f := r.conn.sent("frame")[1]; f.Val("data") != jpegB || f.Val("seq") != float64(2) {
		t.Fatalf("frame 2 %v", f)
	}
	settle(t, "pump idle", func() bool { return r.pending(s) })
	// Acking: two frames undrawn hold the next capture back.
	r.clock.advance(jpegInterval)
	r.clock.advance(40 * time.Millisecond)
	if n := len(r.helper.of("shot_display")); n != 3 {
		t.Fatalf("captured past undrawn frames: %d", n)
	}
	s.Message([]byte(`{"type":"frame_ack","frame":2}`))
	r.clock.advance(40 * time.Millisecond)
	settle(t, "fourth shot", func() bool { return len(r.helper.of("shot_display")) == 4 })
}

func TestG201bBinaryFramesAndFile(t *testing.T) {
	r := newRig(t, nil)
	r.helper.answer = func(lane, cmd string, args *jsonx.Object) (any, error) {
		if cmd == "shot_display" {
			p := jsonx.ToString(args.Val("out"))
			r.files[p] = []byte("\xff\xd8from-file")
			return obj("path", p, "width", 800.0, "height", 500.0), nil
		}
		return obj("ok", true), nil
	}
	s := r.hub.Open(r.conn, Options{Bin: true})
	t.Cleanup(s.Close)
	if st := r.conn.sent("status"); len(st) != 1 || st[0].Has("displayId") || st[0].Val("width") != float64(1920) {
		t.Fatalf("no displays: %v", r.conn.texts)
	}
	r.clock.advance(0)
	settle(t, "binary frame", func() bool { r.conn.mu.Lock(); defer r.conn.mu.Unlock(); return len(r.conn.bins) == 1 })
	want := EncodeBinaryFrame(1, 800, 500, []byte("\xff\xd8from-file"))
	if string(r.conn.bins[0]) != string(want) {
		t.Fatalf("packet %x", r.conn.bins[0])
	}
	// No shows_cursor answer: the cursor is in the picture, the phone draws none.
	if p := r.conn.sent("pointer"); len(p) != 0 {
		t.Fatalf("pointer %v", p)
	}
	s.Close()
	settle(t, "tmp removed", func() bool { r.rmMu.Lock(); defer r.rmMu.Unlock(); return len(r.rm) == 1 })
	if !strings.HasPrefix(r.rm[0], r.hub.d.TempDir) || !strings.HasSuffix(r.rm[0], ".jpg") {
		t.Fatal(r.rm)
	}
}

func TestG201bCaptureFailures(t *testing.T) {
	r := newRig(t, twoDisplays)
	var mu sync.Mutex
	fail := []error{
		&HelperError{Code: "timeout", Message: "shot_display timed out", Retryable: true},
		&HelperError{Code: "timeout", Message: "shot_display timed out", Retryable: true},
		&HelperError{Code: "timeout", Message: "shot_display timed out", Retryable: true},
		&CodedError{Code: "locked", Message: "The Mac is locked"},
	}
	r.helper.answer = func(lane, cmd string, args *jsonx.Object) (any, error) {
		if cmd != "shot_display" {
			return obj("ok", true), nil
		}
		mu.Lock()
		defer mu.Unlock()
		if len(fail) > 0 {
			e := fail[0]
			fail = fail[1:]
			return nil, e
		}
		return obj("data", jpegA, "width", 10.0, "height", 10.0, "shows_cursor", true), nil
	}
	s := r.hub.Open(r.conn, Options{})
	t.Cleanup(s.Close)
	r.clock.advance(0)
	// The first timeout is retried at once, unheard.
	settle(t, "retried", func() bool { return len(r.helper.of("shot_display")) >= 1 })
	settle(t, "idle", func() bool { return r.pending(s) })
	r.clock.advance(0)
	settle(t, "second shot", func() bool { return len(r.helper.of("shot_display")) == 2 })
	settle(t, "reported", func() bool { return len(r.conn.sent("error")) == 1 })
	if got := jsonx.MarshalString(r.conn.sent("error")[0]); got != `{"type":"error","message":"Screen capture timed out","code":"timeout","retryable":true}` {
		t.Fatal(got)
	}
	settle(t, "idle", func() bool { return r.pending(s) })
	// The same failure again is not said again; back off 1s.
	r.clock.advance(999 * time.Millisecond)
	if n := len(r.helper.of("shot_display")); n != 2 {
		t.Fatalf("backoff: %d", n)
	}
	r.clock.advance(time.Millisecond)
	settle(t, "third shot", func() bool { return len(r.helper.of("shot_display")) == 3 })
	settle(t, "idle", func() bool { return r.pending(s) })
	if n := len(r.conn.sent("error")); n != 1 {
		t.Fatalf("repeated error: %d", n)
	}
	// Locked at the computer: the status says so, and it looks every second.
	r.clock.advance(1500 * time.Millisecond)
	settle(t, "locked", func() bool {
		st := r.conn.sent("status")
		return len(st) == 2 && st[1].Val("error") == "The Mac is locked"
	})
	if e := r.conn.sent("error"); len(e) != 2 || jsonx.MarshalString(e[1]) != `{"type":"error","message":"The Mac is locked","code":"locked"}` {
		t.Fatalf("locked error %v", e)
	}
	settle(t, "idle", func() bool { return r.pending(s) })
	r.clock.advance(time.Second)
	settle(t, "picture back", func() bool { return len(r.conn.sent("frame")) == 1 })
	if st := r.conn.sent("status"); len(st) != 3 || st[2].Has("error") {
		t.Fatalf("unlocked status %v", st)
	}
}

func TestG201bWindowShotAndGone(t *testing.T) {
	r := newRig(t, twoDisplays)
	var mu sync.Mutex
	gone := false
	r.helper.answer = func(lane, cmd string, args *jsonx.Object) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		switch cmd {
		case "shot_window":
			if gone {
				return nil, &HelperError{Code: "window_closed", Message: "window 42 was closed"}
			}
			return obj("data", jpegA, "path", "x", "width", 640.0, "height", 400.0,
				"window", obj("app", "Notes", "title", "Groceries", "bundleId", "com.apple.Notes", "width", 640.4, "height", 399.6, "displayId", 7.0)), nil
		case "shot_display":
			return obj("data", jpegB, "width", 100.0, "height", 50.0, "shows_cursor", true), nil
		}
		return obj("ok", true), nil
	}
	wid := int64(42)
	s := r.hub.Open(r.conn, Options{WindowID: &wid})
	t.Cleanup(s.Close)
	settle(t, "focused", func() bool { return len(r.helper.of("focus_window")) == 1 })
	if c := r.helper.of("focus_window")[0]; c.Lane != "input" || c.Args != `{"window_id":42}` {
		t.Fatal(c)
	}
	if len(r.conn.sent("status")) != 0 {
		t.Fatal("a window's first status waits for its capture")
	}
	settle(t, "pump armed", armed(s))
	r.clock.advance(0)
	settle(t, "window frame", func() bool { return len(r.conn.sent("frame")) == 1 })
	st := r.conn.sent("status")
	if len(st) != 1 {
		t.Fatalf("status %v", st)
	}
	if got := jsonx.MarshalString(st[0].Val("window")); got != `{"id":42,"app":"Notes","title":"Groceries","bundleId":"com.apple.Notes"}` {
		t.Fatal(got)
	}
	if st[0].Val("width") != float64(640) || st[0].Val("height") != float64(400) || st[0].Val("displayId") != float64(7) {
		t.Fatalf("window status %v", st[0])
	}
	if c := r.helper.of("shot_window")[0]; !strings.Contains(c.Args, `"window_id":42,"max_width":`) || !strings.HasSuffix(c.Args, `"inline":true}`) {
		t.Fatal(c.Args)
	}
	// Input lands on the window's display, the window named.
	s.Message([]byte(`{"type":"pointer","action":"click","x":0.25,"y":2,"seq":1}`))
	settle(t, "click", func() bool { return len(r.helper.of("remote_input")) == 1 })
	if c := r.helper.of("remote_input")[0]; c.Lane != "input" || c.Args != `{"kind":"pointer","action":"click","x":0.25,"y":1,"button":"left","display_id":7,"window_id":42}` {
		t.Fatal(c)
	}
	// The window closes: back to the display.
	settle(t, "idle", func() bool { return r.pending(s) })
	mu.Lock()
	gone = true
	mu.Unlock()
	r.clock.advance(jpegInterval)
	settle(t, "closed status", func() bool { st := r.conn.sent("status"); return st[len(st)-1].Val("windowClosed") == true })
	settle(t, "pump armed", armed(s))
	r.clock.advance(0)
	settle(t, "display frame", func() bool { return len(r.conn.sent("frame")) == 2 })
	st = r.conn.sent("status")
	last := st[len(st)-1]
	if last.Val("windowClosed") != true || last.Has("window") || last.Val("width") != float64(1512) {
		t.Fatalf("closed status %v", last)
	}
}

func TestG201bInputQueue(t *testing.T) {
	r := newRig(t, twoDisplays)
	release := make(chan struct{})
	var once sync.Once
	r.helper.answer = func(lane, cmd string, args *jsonx.Object) (any, error) {
		if cmd == "remote_input" && args.Val("action") == "down" {
			<-release
		}
		if cmd == "shot_display" {
			return obj("data", jpegA, "width", 10.0, "height", 10.0), nil
		}
		return obj("ok", true), nil
	}
	s := r.hub.Open(r.conn, Options{})
	t.Cleanup(func() { once.Do(func() { close(release) }); s.Close() })
	// A press holds the queue; moves behind it fold into one, scroll steps add up.
	s.Message([]byte(`{"type":"pointer","action":"down","x":0.1,"y":0.1,"fresh":true,"seq":1}`))
	settle(t, "down", func() bool { return len(r.helper.of("remote_input")) == 1 })
	s.Message([]byte(`{"type":"pointer","action":"move","x":0.2,"y":0.2,"seq":2}`))
	s.Message([]byte(`{"type":"pointer","action":"move","x":0.3,"y":0.3,"seq":4}`))
	s.Message([]byte(`{"type":"pointer","action":"move","x":0.9,"y":0.9,"seq":3}`)) // late: dropped
	s.Message([]byte(`{"type":"scroll","x":0.5,"y":0.5,"dx":1,"dy":2}`))
	s.Message([]byte(`{"type":"scroll","x":0.6,"y":0.6,"dx":3,"dy":-1}`))
	s.Message([]byte(`{"type":"text","text":"héllo"}`))
	s.Message([]byte(`{"type":"key","key":"a","phase":"down"}`))
	s.Message([]byte(`{"type":"key","key":"b","phase":"up"}`)) // never held: nothing
	s.Message([]byte(`{"type":"key","key":"cmd+l"}`))
	s.Message([]byte(`not json`))
	once.Do(func() { close(release) })
	settle(t, "drained", func() bool { return len(r.helper.of("remote_input")) == 6 })
	var got []string
	for _, c := range r.helper.of("remote_input") {
		got = append(got, c.Args)
	}
	want := []string{
		`{"kind":"pointer","action":"down","x":0.1,"y":0.1,"button":"left","fresh":true}`,
		`{"kind":"pointer","action":"move","x":0.3,"y":0.3,"button":"left"}`,
		`{"kind":"scroll","x":0.6,"y":0.6,"dx":4,"dy":1}`,
		`{"kind":"text","text":"héllo"}`,
		`{"kind":"key","key":"a","phase":"down"}`,
		`{"kind":"key","key":"cmd+l"}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("inputs\n%s", strings.Join(got, "\n"))
	}
	// Both the held key and the held mouse button are let go when the phone leaves.
	s.Close()
	settle(t, "key and button up", func() bool { return len(r.helper.of("remote_input")) == 8 })
	var sawKeyUp, sawBtnUp bool
	for _, c := range r.helper.of("remote_input")[6:] {
		if c.Args == `{"kind":"key","key":"a","phase":"up"}` {
			sawKeyUp = true
		}
		if c.Args == `{"kind":"pointer","action":"up","x":0.1,"y":0.1,"button":"left"}` {
			sawBtnUp = true
		}
	}
	if !sawKeyUp || !sawBtnUp {
		t.Fatalf("expected both key up and pointer up on close; got %+v", r.helper.of("remote_input")[6:])
	}
}

func TestG201bInputErrorsAndDryRun(t *testing.T) {
	r := newRig(t, nil)
	r.helper.answer = func(lane, cmd string, args *jsonx.Object) (any, error) {
		if cmd == "remote_input" {
			return nil, &HelperError{Code: "failed", Message: "Accessibility is off"}
		}
		return obj("data", jpegA, "width", 10.0, "height", 10.0), nil
	}
	s := r.hub.Open(r.conn, Options{})
	t.Cleanup(s.Close)
	s.Message([]byte(`{"type":"text","text":"x"}`))
	s.Message([]byte(`{"type":"text","text":"y"}`))
	settle(t, "both tried", func() bool { return len(r.helper.of("remote_input")) == 2 })
	settle(t, "error", func() bool { return len(r.conn.sent("error")) == 1 })
	time.Sleep(20 * time.Millisecond)
	// Throttled: one error a 2s.
	if e := r.conn.sent("error"); len(e) != 1 || jsonx.MarshalString(e[0]) != `{"type":"error","message":"Accessibility is off"}` {
		t.Fatalf("errors %v", e)
	}

	d := newRig(t, nil)
	d.hub.d.DryRun = true
	ds := d.hub.Open(d.conn, Options{})
	t.Cleanup(ds.Close)
	ds.Message([]byte(`{"type":"key","key":"return"}`))
	if n := len(d.helper.of("remote_input")); n != 0 {
		t.Fatalf("dry run moved the mouse: %d", n)
	}
	found := false
	for _, l := range *d.logs {
		found = found || l == `[screen-live] dry-run input {"kind":"key","key":"return"}`
	}
	if !found {
		t.Fatal(*d.logs)
	}
}

func TestG201bPulseSilenceAndRelock(t *testing.T) {
	r := newRig(t, twoDisplays)
	r.helper.answer = func(lane, cmd string, args *jsonx.Object) (any, error) {
		switch cmd {
		case "session_state":
			return obj("locked", false), nil
		case "shot_display":
			return obj("data", jpegA, "width", 10.0, "height", 10.0), nil
		}
		return obj("ok", true), nil
	}
	s := r.hub.Open(r.conn, Options{})
	s.mu.Lock()
	s.unlockedByPhone = true // as an unlock from the phone sets it
	s.mu.Unlock()
	if r.hub.LiveSockets() != 1 {
		t.Fatal("live")
	}
	r.clock.advance(time.Second)
	if p := r.conn.sent("pulse"); len(p) != 1 || p[0].Val("mode") != "jpeg" {
		t.Fatalf("pulse %v", p)
	}
	// Silence is watched only once the phone reports its stats.
	r.clock.advance(25 * time.Second)
	if r.conn.terminated {
		t.Fatal("ended without stats")
	}
	s.Message([]byte(`{"type":"viewer_stats","fps":30,"freezes":2,"worstFreezeMs":900,"mode":"jpeg","note":"` + strings.Repeat("x", 65) + `","nested":{"a":1}}`))
	if got := jsonx.MarshalString(s.Diag().Val("viewer")); !strings.HasSuffix(got, `"fps":30,"freezes":2,"worstFreezeMs":900,"mode":"jpeg"}`) {
		t.Fatal(got)
	}
	r.clock.advance(20 * time.Second)
	if r.conn.terminated {
		t.Fatal("ended at 20s")
	}
	r.clock.advance(time.Second)
	if !r.conn.terminated {
		t.Fatal("silent phone kept")
	}
	if r.hub.LiveSockets() != 0 {
		t.Fatal("still counted")
	}
	settle(t, "lock polls done", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.lockChecking })
	polls := len(r.helper.of("session_state"))
	// Gone silent counts as leaving: re-locked 1.5s on.
	r.clock.advance(1499 * time.Millisecond)
	if len(r.helper.of("lock_screen")) != 0 {
		t.Fatal("early")
	}
	r.clock.advance(time.Millisecond)
	settle(t, "relocked", func() bool { return len(r.helper.of("lock_screen")) == 1 })
	if c := r.helper.of("session_state"); len(c) != polls+1 || c[polls].Lane != "session" {
		t.Fatal(c)
	}
	if c := r.helper.of("lock_screen")[0]; c.Lane != "unlock" {
		t.Fatal(c)
	}

	// A phone back within the grace claims the pending re-lock.
	r2 := newRig(t, nil)
	a := r2.hub.Open(r2.conn, Options{})
	a.mu.Lock()
	a.unlockedByPhone = true
	a.mu.Unlock()
	a.Close()
	b := r2.hub.Open(&fakeConn{}, Options{})
	t.Cleanup(b.Close)
	if !b.unlockedByPhone {
		t.Fatal("not claimed")
	}
	r2.clock.advance(relockGrace + time.Second)
	if len(r2.helper.of("lock_screen")) != 0 {
		t.Fatal("re-locked under a watching phone")
	}
}

func TestG201bRelockSettings(t *testing.T) {
	for _, tc := range []struct {
		name     string
		when     func() (bool, error)
		lockSet  string
		wantLock bool
	}{
		{"default", nil, "", true},
		{"kept unlocked", func() (bool, error) { return false, nil }, "", false},
		{"unreadable", func() (bool, error) { return false, errors.New("bad") }, "", true},
		{"lock screen off", nil, "off", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, nil)
			r.hub.d.ScreenLockSetting = func(context.Context) string { return tc.lockSet }
			r.helper.answer = func(lane, cmd string, args *jsonx.Object) (any, error) {
				if cmd == "session_state" {
					return obj("locked", false), nil
				}
				return obj("ok", true), nil
			}
			s := r.hub.Open(r.conn, Options{RelockWhenPhoneLeaves: tc.when})
			s.mu.Lock()
			s.unlockedByPhone = true
			s.mu.Unlock()
			s.Close()
			r.clock.advance(relockGrace)
			if tc.wantLock {
				settle(t, "locked", func() bool { return len(r.helper.of("lock_screen")) == 1 })
			} else {
				time.Sleep(20 * time.Millisecond)
				if len(r.helper.of("lock_screen")) != 0 {
					t.Fatal("locked")
				}
			}
		})
	}
}

// TestG201bLockWhenPhoneLeaves: with "Lock the computer when the phone
// leaves" on, the computer is locked when the phone's session ends even
// though the phone did not unlock it; off (nil, false, or unreadable) leaves
// it alone.
func TestG201bLockWhenPhoneLeaves(t *testing.T) {
	for _, tc := range []struct {
		name     string
		relock   func() (bool, error)
		when     func() (bool, error)
		unlocked bool
		wantLock bool
	}{
		{"off", nil, nil, false, false},
		{"on", nil, func() (bool, error) { return true, nil }, false, true},
		{"off explicitly", nil, func() (bool, error) { return false, nil }, false, false},
		{"unreadable", nil, func() (bool, error) { return false, errors.New("bad") }, false, false},
		{"on overrides relock off", func() (bool, error) { return false, nil }, func() (bool, error) { return true, nil }, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, nil)
			r.helper.answer = func(lane, cmd string, args *jsonx.Object) (any, error) {
				if cmd == "session_state" {
					return obj("locked", false), nil
				}
				return obj("ok", true), nil
			}
			s := r.hub.Open(r.conn, Options{RelockWhenPhoneLeaves: tc.relock, LockWhenPhoneLeaves: tc.when})
			if tc.unlocked {
				s.mu.Lock()
				s.unlockedByPhone = true
				s.mu.Unlock()
			}
			s.Close()
			r.clock.advance(relockGrace)
			if tc.wantLock {
				settle(t, "locked", func() bool { return len(r.helper.of("lock_screen")) == 1 })
			} else {
				time.Sleep(20 * time.Millisecond)
				if len(r.helper.of("lock_screen")) != 0 {
					t.Fatal("locked")
				}
			}
		})
	}
}

// TestG201bLockWhenPhoneLeavesReconnect: reconnecting within the grace period
// must neither lock prematurely nor mark a non-unlock session as phone-unlocked.
func TestG201bLockWhenPhoneLeavesReconnect(t *testing.T) {
	r := newRig(t, nil)
	r.helper.answer = func(lane, cmd string, args *jsonx.Object) (any, error) {
		if cmd == "session_state" {
			return obj("locked", false), nil
		}
		return obj("ok", true), nil
	}
	opts := Options{
		RelockWhenPhoneLeaves: func() (bool, error) { return true, nil },
		LockWhenPhoneLeaves:   func() (bool, error) { return false, nil },
	}
	s1 := r.hub.Open(r.conn, opts)
	s1.Close()
	r.clock.advance(5 * time.Second)

	s2 := r.hub.Open(&fakeConn{}, opts)
	s2.mu.Lock()
	claimed := s2.unlockedByPhone
	s2.mu.Unlock()
	if claimed {
		t.Fatal("non-unlock timer polluted unlockedByPhone")
	}
	s2.Close()
	r.clock.advance(relockGrace)
	time.Sleep(20 * time.Millisecond)
	if len(r.helper.of("lock_screen")) != 0 {
		t.Fatal("locked after reconnect with LockWhenPhoneLeaves off")
	}
}

// TestG201bLockWhenPhoneLeavesNoOwedRelock: a non-unlock timer firing while
// another socket is open must not set owedRelock.
func TestG201bLockWhenPhoneLeavesNoOwedRelock(t *testing.T) {
	r := newRig(t, nil)
	r.helper.answer = func(lane, cmd string, args *jsonx.Object) (any, error) {
		if cmd == "session_state" {
			return obj("locked", false), nil
		}
		return obj("ok", true), nil
	}
	opts := Options{
		RelockWhenPhoneLeaves: func() (bool, error) { return true, nil },
		LockWhenPhoneLeaves:   func() (bool, error) { return false, nil },
	}
	s1 := r.hub.Open(r.conn, opts)
	s1.Close()
	// Simulate another socket opened before s1's timer fires without claiming it.
	r.hub.mu.Lock()
	r.hub.liveSockets = 1
	r.hub.mu.Unlock()
	r.clock.advance(relockGrace)
	time.Sleep(20 * time.Millisecond)
	r.hub.mu.Lock()
	owed := r.hub.owedRelock
	r.hub.liveSockets = 0
	r.hub.mu.Unlock()
	if owed {
		t.Fatal("non-unlock timer polluted owedRelock")
	}
}

// TestG201bLockWhenPhoneLeavesCancelsOnReconnect: opening a new socket during
// the grace cancels the pending lock until the new socket closes.
func TestG201bLockWhenPhoneLeavesCancelsOnReconnect(t *testing.T) {
	r := newRig(t, nil)
	r.helper.answer = func(lane, cmd string, args *jsonx.Object) (any, error) {
		if cmd == "session_state" {
			return obj("locked", false), nil
		}
		return obj("ok", true), nil
	}
	opts := Options{
		RelockWhenPhoneLeaves: func() (bool, error) { return true, nil },
		LockWhenPhoneLeaves:   func() (bool, error) { return true, nil },
	}
	s1 := r.hub.Open(r.conn, opts)
	s1.Close()
	r.clock.advance(5 * time.Second)
	s2 := r.hub.Open(&fakeConn{}, opts)
	r.clock.advance(relockGrace)
	time.Sleep(20 * time.Millisecond)
	if len(r.helper.of("lock_screen")) != 0 {
		t.Fatal("locked while reconnected socket was open")
	}
	s2.Close()
	r.clock.advance(relockGrace)
	settle(t, "locked", func() bool { return len(r.helper.of("lock_screen")) == 1 })
}

func TestG201bNoHelperAndDisplayMode(t *testing.T) {
	r := newRig(t, nil)
	r.hub.d.HelperAvailable = func() bool { return false }
	s := r.hub.Open(r.conn, Options{})
	t.Cleanup(s.Close)
	st := r.conn.sent("status")
	if len(st) != 1 || st[0].Val("bound") != false || st[0].Val("error") != "The Alma Computer Use helper is not available" || st[0].Has("windows") {
		t.Fatalf("%v", r.conn.texts)
	}
	r.clock.advance(time.Second)
	if len(r.helper.of("shot_display")) != 0 {
		t.Fatal("captured without a helper")
	}

	// The shown display takes another resolution: the phone hears its new size.
	disp := []Display{{ID: 3, HasID: true, Primary: true, Width: 1440, Height: 900, Scale: 2}}
	var mu sync.Mutex
	m := newRig(t, nil)
	m.hub.d.Displays = func() []Display { mu.Lock(); defer mu.Unlock(); return disp }
	m.helper.answer = shotAnswer(jpegA, 10, 10)
	ms := m.hub.Open(m.conn, Options{})
	t.Cleanup(ms.Close)
	mu.Lock()
	disp = []Display{{ID: 3, HasID: true, Primary: true, Width: 1920, Height: 1200, Scale: 2}}
	mu.Unlock()
	m.clock.advance(time.Second)
	st = m.conn.sent("status")
	if len(st) != 2 || st[1].Val("width") != float64(1920) || st[1].Val("height") != float64(1200) {
		t.Fatalf("mode change %v", st)
	}
}

func TestG201bDiagnostics(t *testing.T) {
	r := newRig(t, twoDisplays)
	r.helper.answer = shotAnswer(jpegA, 10, 10)
	s := r.hub.Open(r.conn, Options{Ack: true})
	t.Cleanup(s.Close)
	r.clock.advance(0)
	settle(t, "frame", func() bool { return len(r.conn.sent("frame")) == 1 })
	r.clock.advance(1500 * time.Millisecond)
	s.Message([]byte(`{"type":"frame_ack","frame":1}`))
	d := r.hub.Diagnostics()
	list, _ := d.Val("sessions").([]any)
	if len(list) != 1 {
		t.Fatal(jsonx.MarshalString(d))
	}
	one := list[0].(*jsonx.Object)
	if one.Val("mode") != "jpeg" || one.Val("ack") != true || one.Val("helper") != true || one.Val("openedSecondsAgo") != float64(2) {
		t.Fatal(jsonx.MarshalString(one))
	}
	jp := one.Val("jpeg").(*jsonx.Object)
	if jp.Val("seq") != int64(1) || jp.Val("acked") != 1 || jp.Val("sent") != 1 {
		t.Fatal(jsonx.MarshalString(jp))
	}
	if got := jsonx.ToString(one.Val("summary")); !strings.HasPrefix(got, "[screen-live] jpeg: jpeg 1 sent/1 drawn/0 skipped, ") {
		t.Fatal(got)
	}
	s.Close()
	if l := r.hub.Diagnostics().Val("sessions").([]any); len(l) != 0 {
		t.Fatal("ended session still listed")
	}
}

// TestRelockOwedAcrossOverlappingSockets: the phone back on a new socket
// before its old one was given up on still gets the Mac locked again when
// it leaves for good (Discord: Axel Burks).
func TestRelockOwedAcrossOverlappingSockets(t *testing.T) {
	answer := func(lane, cmd string, args *jsonx.Object) (any, error) {
		if cmd == "session_state" {
			return obj("locked", false), nil
		}
		return obj("ok", true), nil
	}
	r := newRig(t, nil)
	r.helper.answer = answer
	a := r.hub.Open(r.conn, Options{})
	a.mu.Lock()
	a.unlockedByPhone = true
	a.mu.Unlock()
	b := r.hub.Open(&fakeConn{}, Options{}) // the phone back, a not closed yet
	a.Close()
	r.clock.advance(relockGrace + time.Second)
	time.Sleep(20 * time.Millisecond)
	if len(r.helper.of("lock_screen")) != 0 {
		t.Fatal("re-locked under a watching phone")
	}
	b.Close()
	r.clock.advance(relockGrace)
	settle(t, "locked once the last socket went", func() bool { return len(r.helper.of("lock_screen")) == 1 })

	// Locked again while the second socket watched: nothing is owed.
	r2 := newRig(t, nil)
	r2.helper.answer = answer
	c := r2.hub.Open(r2.conn, Options{})
	c.mu.Lock()
	c.unlockedByPhone = true
	c.mu.Unlock()
	d := r2.hub.Open(&fakeConn{}, Options{})
	c.Close()
	d.mu.Lock()
	d.notOursToRelockLocked()
	d.mu.Unlock()
	d.Close()
	r2.clock.advance(relockGrace + time.Second)
	time.Sleep(20 * time.Millisecond)
	if len(r2.helper.of("lock_screen")) != 0 {
		t.Fatal("re-locked a Mac locked since")
	}
}
