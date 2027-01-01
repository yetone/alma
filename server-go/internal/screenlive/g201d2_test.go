package screenlive

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/iabhost"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// ---- a fake video bridge (never the native app's) ----

type fakeVideo struct {
	mu      sync.Mutex
	opts    iabhost.RTCOptions
	h       iabhost.RTCHandlers
	answers []string
	ice     []string
	frames  []string
	updates []iabhost.RTCLimits
	closed  bool
}

func (v *fakeVideo) Answer(sdp string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.answers = append(v.answers, sdp)
}
func (v *fakeVideo) AddIce(c any) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ice = append(v.ice, jsonx.MarshalString(c))
}
func (v *fakeVideo) SendFrame(data string, w, h int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.frames = append(v.frames, data)
}
func (v *fakeVideo) Update(l iabhost.RTCLimits) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.updates = append(v.updates, l)
}
func (v *fakeVideo) Close() { v.mu.Lock(); defer v.mu.Unlock(); v.closed = true }

func (v *fakeVideo) isClosed() bool { v.mu.Lock(); defer v.mu.Unlock(); return v.closed }
func (v *fakeVideo) nFrames() int   { v.mu.Lock(); defer v.mu.Unlock(); return len(v.frames) }
func (v *fakeVideo) lastUpdate() (iabhost.RTCLimits, int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.updates) == 0 {
		return iabhost.RTCLimits{}, 0
	}
	return v.updates[len(v.updates)-1], len(v.updates)
}

type fakeBridge struct {
	mu       sync.Mutex
	avail    bool
	codecs   []string
	motion   bool
	wait     chan struct{}
	sessions []*fakeVideo
}

func (b *fakeBridge) rtc() RTCBridge {
	return RTCBridge{
		Available: func() bool { b.mu.Lock(); defer b.mu.Unlock(); return b.avail },
		WhenAvailable: func(ctx context.Context, d time.Duration) bool {
			b.mu.Lock()
			w := b.wait
			b.mu.Unlock()
			if w == nil {
				return false
			}
			<-w
			return true
		},
		Codecs: func() []string { return b.codecs },
		Motion: func() bool { return b.motion },
		Create: func(opts iabhost.RTCOptions, h iabhost.RTCHandlers) (RTCVideo, error) {
			v := &fakeVideo{opts: opts, h: h}
			b.mu.Lock()
			defer b.mu.Unlock()
			b.sessions = append(b.sessions, v)
			return v, nil
		},
	}
}

func (b *fakeBridge) n() int { b.mu.Lock(); defer b.mu.Unlock(); return len(b.sessions) }
func (b *fakeBridge) last() *fakeVideo {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sessions[len(b.sessions)-1]
}

func rtcStates(c *fakeConn) []string {
	var out []string
	for _, o := range c.sent("rtc") {
		out = append(out, jsonx.ToString(o.Val("state")))
	}
	return out
}

func f64(v float64) *float64 { return &v }

func modeOf(s *Session) string { s.mu.Lock(); defer s.mu.Unlock(); return s.mode() }

// videoRig: display 7 shown, its first JPEG on the phone, a bridge ready.
func videoRig(t *testing.T, opts Options) (*rig, *fakeBridge, *Session) {
	t.Helper()
	r := newRig(t, twoDisplays)
	r.helper.answer = shotAnswer(jpegA, 2560, 1440)
	b := &fakeBridge{avail: true, codecs: []string{"video/VP8", "video/H265"}, motion: true}
	r.hub.d.RTC = b.rtc()
	r.hub.d.DisplaySource = func(ctx context.Context, id int64) string { return "screen:" + jsonx.FormatNumber(float64(id)) + ":0" }
	r.hub.d.WindowSource = func(ctx context.Context, wid int64) string {
		return "window:" + jsonx.FormatNumber(float64(wid)) + ":0"
	}
	if opts.DisplayID == nil {
		d := int64(7)
		opts.DisplayID = &d
	}
	s := r.hub.Open(r.conn, opts)
	t.Cleanup(s.Close)
	r.clock.advance(0)
	settle(t, "first frame", func() bool { return len(r.conn.sent("frame")) == 1 })
	settle(t, "pump idle", func() bool { return r.pending(s) })
	return r, b, s
}

// ---- tests ----

func TestG201d2NoBridge(t *testing.T) {
	r := newRig(t, twoDisplays)
	s := r.hub.Open(r.conn, Options{})
	t.Cleanup(s.Close)
	s.Message([]byte(`{"type":"rtc_start"}`))
	settle(t, "unavailable", func() bool { return len(r.conn.sent("rtc")) == 1 })
	if st := rtcStates(r.conn); st[0] != "unavailable" {
		t.Fatal(st)
	}
}

// The app is told to ask for Screen Recording when a phone's video wanted
// the screen and Alma may not record it: not with the permission, and not
// behind the lock screen, where the helper's pictures are all there is.
func TestAskScreen(t *testing.T) {
	for _, c := range []struct {
		name                 string
		source               string
		denied, locked, want bool
	}{
		{"denied", "", true, false, true},
		{"granted", "screen:7:0", false, false, false},
		{"granted, nothing to capture", "", false, false, false},
		{"locked", "", true, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, b, s := videoRig(t, Options{})
			r.hub.d.DisplaySource = func(context.Context, int64) string { return c.source }
			r.hub.d.ScreenDenied = func() bool { return c.denied }
			s.mu.Lock()
			s.d.DisplaySource, s.d.ScreenDenied, s.locked = r.hub.d.DisplaySource, r.hub.d.ScreenDenied, c.locked
			s.mu.Unlock()
			s.Message([]byte(`{"type":"rtc_start"}`))
			settle(t, "session made", func() bool { return b.n() == 1 })
			if got := b.last().opts.AskScreen; got != c.want {
				t.Fatalf("AskScreen %v, want %v", got, c.want)
			}
		})
	}
}

func TestG201d2VideoLifecycle(t *testing.T) {
	ice := []any{obj("urls", []any{"stun:stun.example.invalid:3478", "turn:turn.example.invalid:3478?transport=udp"}, "username", "u", "credential", "c")}
	r, b, s := videoRig(t, Options{IceServers: func(ctx context.Context) ([]any, error) { return ice, nil }})
	s.Message([]byte(`{"type":"rtc_start","relayOnly":true,"audio":true,"codecs":["hevc444"],"view":{"w":390,"h":844},"quality":{"fps":30,"kbps":4000}}`))
	settle(t, "session made", func() bool { return b.n() == 1 })
	v := b.last()
	o := v.opts
	if o.Source == nil || o.Source.ID != "screen:7:0" || o.Source.MaxWidth != o.MaxWidth || o.MaxWidth == 0 {
		t.Fatalf("source %+v max %d", o.Source, o.MaxWidth)
	}
	if !o.RelayOnly || !o.Audio || !o.Hevc444 || o.Fps != 30 || o.Width != 2560 || o.Height != 1440 || len(o.IceServers) != 1 {
		t.Fatalf("opts %+v", o)
	}
	// Until the bridge says its source is the display itself, it is handed the pump's pictures.
	settle(t, "first picture to the bridge", func() bool { return v.nFrames() == 1 })

	v.h.Offer("v=0 offer")
	v.h.Ice(obj("candidate", "candidate:1", "sdpMid", "0"))
	if off := r.conn.sent("rtc_offer"); len(off) != 1 || off[0].Val("sdp") != "v=0 offer" || off[0].Val("motion") != true || len(off[0].Val("iceServers").([]any)) != 1 {
		t.Fatalf("offer %v", off)
	}
	if c := r.conn.sent("rtc_ice"); len(c) != 1 || jsonx.MarshalString(c[0]) != `{"type":"rtc_ice","candidate":{"candidate":"candidate:1","sdpMid":"0"}}` {
		t.Fatalf("ice %v", c)
	}
	s.Message([]byte(`{"type":"rtc_answer","sdp":"v=0 answer"}`))
	s.Message([]byte(`{"type":"rtc_ice","candidate":{"candidate":"candidate:2"}}`))
	s.Message([]byte(`{"type":"rtc_ice","candidate":"nope"}`))
	if len(v.answers) != 1 || len(v.ice) != 1 {
		t.Fatalf("answers %v ice %v", v.answers, v.ice)
	}

	v.h.Source(iabhost.RTCSource{Kind: "display", Width: f64(2560), Height: f64(1440), Audio: true})
	statusBefore := len(r.conn.sent("status"))
	v.h.State("connected")
	if st := rtcStates(r.conn); len(st) != 1 || st[0] != "connected" {
		t.Fatal(st)
	}
	stl := r.conn.sent("status")
	if len(stl) != statusBefore+1 || stl[len(stl)-1].Val("mode") != "video" {
		t.Fatalf("status %v", stl[len(stl)-1])
	}
	if v.nFrames() != 1 {
		t.Fatalf("the bridge captures the display itself: %d pictures handed to it", v.nFrames())
	}
	found := false
	for _, l := range *r.logs {
		if strings.Contains(l, `video source: display 7 "Display 2" 2560x1440 (of 1 "Built-in Retina Display" 1512x982 primary, 7 "Display 2" 2560x1440), with sound`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("logs %v", *r.logs)
	}

	v.h.Stats(obj("fps", 30.0, "kbps", 2500.0, "rttMs", 12.0, "qp", 21.0, "frames", 300.0, "captureAgeMs", 16.0))
	if st := r.conn.sent("rtc_stats"); len(st) != 1 || st[0].Val("frames") != float64(300) {
		t.Fatalf("stats %v", st)
	}
	r.clock.advance(pulseEvery)
	p := r.conn.sent("pulse")
	if len(p) == 0 || p[len(p)-1].Val("mode") != "video" || p[len(p)-1].Val("frames") != float64(300) || p[len(p)-1].Val("captureAgeMs") != float64(16) {
		t.Fatalf("pulse %v", p)
	}
	s.mu.Lock()
	sum := s.summaryLocked()
	s.mu.Unlock()
	diag := jsonx.MarshalString(s.Diag().Val("video"))
	if !strings.Contains(sum, "; video 30 fps 2500 kbps rtt 12ms qp 21, capture 16ms old, 0 restarts") {
		t.Fatal(sum)
	}
	if !strings.Contains(diag, `"connected":true,"native":true,"statsAgeMs":1000,`) || !strings.Contains(diag, `"rebuilds":0`) {
		t.Fatal(diag)
	}

	// rtc_quality refits the running capture (same source size: no source box).
	s.Message([]byte(`{"type":"rtc_quality","view":{"w":844,"h":390},"background":true}`))
	l, n := v.lastUpdate()
	if n == 0 || l.MaxWidth == nil || l.Fps == nil || l.SourceWidth != nil {
		t.Fatalf("refit %+v (%d)", l, n)
	}

	// The stats stop: the watchdog drops the wedged session for a new one.
	r.clock.advance(rtcStatsStale + 2*pulseEvery)
	if !v.isClosed() {
		t.Fatal("watchdog left the video")
	}
	rt := r.conn.sent("rtc")
	if last := rt[len(rt)-1]; last.Val("state") != "failed" || last.Val("retry") != true {
		t.Fatalf("watchdog %v", last)
	}
	diag = jsonx.MarshalString(s.Diag().Val("video"))
	mode := modeOf(s)
	if diag != `{"rebuilds":1}` || mode != "jpeg" {
		t.Fatalf("after watchdog %s %s", diag, mode)
	}
	// The JPEG carries the picture again at once.
	settle(t, "fallback frame", func() bool { return len(r.conn.sent("frame")) >= 2 })
}

func TestG201d2RelayOnlyNeedsTurn(t *testing.T) {
	r, b, s := videoRig(t, Options{})
	s.Message([]byte(`{"type":"rtc_start","relayOnly":true}`))
	settle(t, "error", func() bool { return len(r.conn.sent("error")) == 1 })
	if st := rtcStates(r.conn); len(st) != 1 || st[0] != "failed" {
		t.Fatal(st)
	}
	if e := r.conn.sent("error")[0]; e.Val("message") != "No TURN server available for a relay-only connection" {
		t.Fatal(e)
	}
	if b.n() != 0 {
		t.Fatal("made a session")
	}
	// Not relay-only: STUN is enough; the stop closes it, the phone hears so.
	s.Message([]byte(`{"type":"rtc_start","codecs":["hevc444"]}`))
	settle(t, "session", func() bool { return b.n() == 1 })
	v := b.last()
	if o := v.opts; o.Hevc444 != true || jsonx.MarshalString(o.IceServers) != `[{"urls":"stun:stun.cloudflare.com:3478"}]` {
		t.Fatalf("opts %+v", o)
	}
	s.Message([]byte(`{"type":"rtc_stop"}`))
	if !v.isClosed() || rtcStates(r.conn)[1] != "closed" {
		t.Fatal(rtcStates(r.conn))
	}
	// A closed session's late events are not this video's.
	v.h.Offer("late")
	v.h.State("connected")
	if len(r.conn.sent("rtc_offer")) != 0 || len(rtcStates(r.conn)) != 2 {
		t.Fatal(r.conn.texts)
	}
}

func TestG201d2StaleStart(t *testing.T) {
	r, b, s := videoRig(t, Options{})
	b.mu.Lock()
	b.avail = false
	b.wait = make(chan struct{})
	b.mu.Unlock()
	s.Message([]byte(`{"type":"rtc_start"}`))
	s.Message([]byte(`{"type":"rtc_start"}`))
	s.Message([]byte(`{"type":"rtc_stop"}`))
	close(b.wait)
	time.Sleep(50 * time.Millisecond)
	if b.n() != 0 || len(r.conn.sent("rtc")) != 0 {
		t.Fatalf("stale starts made %d sessions: %v", b.n(), r.conn.texts)
	}
	// The bridge came up in time: one start, one session.
	b.mu.Lock()
	b.wait = make(chan struct{})
	b.mu.Unlock()
	s.Message([]byte(`{"type":"rtc_start"}`))
	s.Message([]byte(`{"type":"rtc_start"}`))
	close(b.wait)
	settle(t, "one session", func() bool { return b.n() == 1 })
	time.Sleep(30 * time.Millisecond)
	if b.n() != 1 {
		t.Fatal(b.n())
	}
}

func TestG201d2FailedFallsBackAndEnds(t *testing.T) {
	r, b, s := videoRig(t, Options{})
	s.Message([]byte(`{"type":"rtc_start"}`))
	settle(t, "session", func() bool { return b.n() == 1 })
	v := b.last()
	v.h.State("connected")
	if m := modeOf(s); m != "video-jpeg" {
		t.Fatal(m)
	}
	// Frames the pump takes go to the bridge, not the socket, while it streams.
	frames := len(r.conn.sent("frame"))
	v.h.State("disconnected")
	if st := rtcStates(r.conn); st[len(st)-1] != "disconnected" || len(r.conn.sent("frame")) != frames+1 {
		t.Fatalf("disconnected: %v frames %d", st, len(r.conn.sent("frame")))
	}
	v.h.State("connected")
	v.h.State("failed")
	if !v.isClosed() || modeOf(s) != "jpeg" {
		t.Fatal("failed kept the video")
	}
	// The phone's commands arrive over the data channel too; its rtc_* do not.
	s.Message([]byte(`{"type":"rtc_start"}`))
	settle(t, "second session", func() bool { return b.n() == 2 })
	v2 := b.last()
	v2.h.Input(`{"type":"rtc_stop"}`)
	v2.h.Input(`not json`)
	if v2.isClosed() {
		t.Fatal("rtc_stop over the data channel")
	}
	v2.h.Input(`{"type":"mouse_mode","on":true}`)
	if p := r.conn.sent("pointer"); p[len(p)-1].Val("phone") != true {
		t.Fatalf("pointer %v", p)
	}
	// The phone draws its pointer: the display capture leaves the Mac's out.
	if l, n := v2.lastUpdate(); n == 0 || l.Cursor == nil || *l.Cursor {
		t.Fatalf("cursor %+v", l)
	}
	s.Close()
	// The socket is going: only the bridge hears it.
	if !v2.isClosed() {
		t.Fatal("end left the video")
	}
}

func TestG201d2SourceMovedAndLock(t *testing.T) {
	r, b, s := videoRig(t, Options{})
	s.Message([]byte(`{"type":"rtc_start"}`))
	settle(t, "session", func() bool { return b.n() == 1 })
	v := b.last()
	v.h.Source(iabhost.RTCSource{Kind: "display", Moved: &iabhost.RTCSourceMoved{Display: 1, Lost: 7}})
	st := r.conn.sent("status")
	if last := st[len(st)-1]; last.Val("displayId") != float64(1) {
		t.Fatalf("status %v", last)
	}
	v.h.State("connected")
	// Locked: the display capture goes dark; the video starts over on the helper's pictures.
	s.mu.Lock()
	s.locked = true
	s.lockFlippedLocked()
	s.mu.Unlock()
	if !v.isClosed() {
		t.Fatal("lock kept the display capture")
	}
	s.Message([]byte(`{"type":"rtc_start"}`))
	settle(t, "locked session", func() bool { return b.n() == 2 })
	v2 := b.last()
	if v2.opts.Source != nil {
		t.Fatalf("locked source %+v", v2.opts.Source)
	}
	// Still locked and on pictures: the flip back to unlocked drops it.
	s.mu.Lock()
	s.lockFlippedLocked()
	s.mu.Unlock()
	if v2.isClosed() {
		t.Fatal("pictures dropped while locked")
	}
	s.mu.Lock()
	s.locked = false
	s.lockFlippedLocked()
	s.mu.Unlock()
	if !v2.isClosed() {
		t.Fatal("unlock kept the pictures")
	}
}
