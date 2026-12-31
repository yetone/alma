package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/pion/webrtc/v4"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

type slFakeRTC struct {
	mu        sync.Mutex
	opts      herdr.Z4RTCOptions
	ice       any
	relay     bool
	h         herdr.Z4RTCHandlers
	answers   []string
	cands     []any
	frames    []image.Image
	natives   []herdr.Z4NativeFrame
	audio     [][]byte
	limits    []herdr.Z4RTCLimits
	keyframes int
	hidden    []bool
	closed    bool
}

func (f *slFakeRTC) SetViewerHidden(h bool) {
	f.mu.Lock()
	f.hidden = append(f.hidden, h)
	f.mu.Unlock()
}

func (f *slFakeRTC) SetLimits(l herdr.Z4RTCLimits) {
	f.mu.Lock()
	f.limits = append(f.limits, l)
	f.mu.Unlock()
}

func (f *slFakeRTC) Answer(sdp string) {
	f.mu.Lock()
	f.answers = append(f.answers, sdp)
	f.mu.Unlock()
}
func (f *slFakeRTC) AddICE(c any) { f.mu.Lock(); f.cands = append(f.cands, c); f.mu.Unlock() }
func (f *slFakeRTC) Frame(img image.Image) {
	f.mu.Lock()
	f.frames = append(f.frames, img)
	f.mu.Unlock()
}
func (f *slFakeRTC) FrameNative(n herdr.Z4NativeFrame) {
	f.mu.Lock()
	f.natives = append(f.natives, n)
	f.mu.Unlock()
}
func (f *slFakeRTC) SendAudio(p []byte, _ time.Duration) {
	f.mu.Lock()
	f.audio = append(f.audio, p)
	f.mu.Unlock()
}
func (f *slFakeRTC) ForceKeyframe() { f.mu.Lock(); f.keyframes++; f.mu.Unlock() }
func (f *slFakeRTC) Close()         { f.mu.Lock(); f.closed = true; f.mu.Unlock() }

type slFakeCap struct {
	o       herdr.SlCaptureOptions
	w, h    int
	audio   bool
	stopped bool
	reconf  [][3]int
	src     [2]int
	// cursor is each SetCursorHidden call's hidden.
	cursor []bool
}

func (c *slFakeCap) SetCursorHidden(hidden bool) error {
	c.cursor = append(c.cursor, hidden)
	c.o.HideCursor = hidden
	return nil
}

// Reconfigure fits the box like slFit would for a 2560x1662 display, or
// for the source size it is given (a window resized).
func (c *slFakeCap) Reconfigure(mw, mh, fps, sw, sh int) error {
	c.reconf = append(c.reconf, [3]int{mw, mh, fps})
	if c.src == [2]int{} {
		c.src = [2]int{2560, 1662}
	}
	if sw > 0 && sh > 0 {
		c.src = [2]int{sw, sh}
	}
	pw, ph := float64(c.src[0]), float64(c.src[1])
	sc := min(1, float64(mw)/pw, float64(mh)/ph)
	c.w, c.h = int(pw*sc)&^1, int(ph*sc)&^1
	return nil
}

func (c *slFakeCap) Size() (int, int) { return c.w, c.h }
func (c *slFakeCap) Audio() bool      { return c.audio }
func (c *slFakeCap) Stop()            { c.stopped = true }

type slFakeOpus struct {
	frames int
	closed bool
}

func (o *slFakeOpus) Encode(pcm []float32) ([][]byte, error) {
	o.frames += len(pcm) / 2
	var out [][]byte
	for o.frames >= herdr.SlOpusFrame {
		o.frames -= herdr.SlOpusFrame
		out = append(out, []byte{0xfc})
	}
	return out, nil
}
func (o *slFakeOpus) Close() { o.closed = true }

type slFakeFrame struct{}

func (slFakeFrame) Size() (int, int) { return 2, 2 }
func (slFakeFrame) Retain()          {}
func (slFakeFrame) Release()         {}

type slHarness struct {
	b      *slBridge
	mu     sync.Mutex
	out    []map[string]any
	rtcs   []*slFakeRTC
	caps   []*slFakeCap
	opus   []*slFakeOpus
	capFn  func(o herdr.SlCaptureOptions) (herdr.SlCapture, error)
	rtcErr error
}

func newSlHarness() *slHarness {
	t := &slHarness{}
	t.b = newSlBridge(func(m map[string]any) {
		b, _ := json.Marshal(m)
		var cp map[string]any
		_ = json.Unmarshal(b, &cp)
		t.mu.Lock()
		t.out = append(t.out, cp)
		t.mu.Unlock()
	})
	t.b.newRTC = func(ice any, relay bool, o herdr.Z4RTCOptions, h herdr.Z4RTCHandlers) (slRTC, error) {
		if t.rtcErr != nil {
			return nil, t.rtcErr
		}
		f := &slFakeRTC{opts: o, ice: ice, relay: relay, h: h}
		t.rtcs = append(t.rtcs, f)
		// The sender offers as it is made.
		h.Offer("v=0 offer")
		return f, nil
	}
	t.b.capture = func(o herdr.SlCaptureOptions) (herdr.SlCapture, error) {
		if t.capFn != nil {
			return t.capFn(o)
		}
		c := &slFakeCap{o: o, w: 2560, h: 1662, audio: o.Audio}
		t.caps = append(t.caps, c)
		return c, nil
	}
	t.b.newOpus = func() (herdr.SlOpus, error) {
		o := &slFakeOpus{}
		t.opus = append(t.opus, o)
		return o, nil
	}
	return t
}

func (t *slHarness) in(m map[string]any) {
	b, _ := json.Marshal(m)
	t.b.in(b)
}

func (t *slHarness) sent() []map[string]any {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]map[string]any(nil), t.out...)
}

func (t *slHarness) types() string {
	var ts []string
	for _, m := range t.sent() {
		ts = append(ts, m["t"].(string))
	}
	return strings.Join(ts, ",")
}

func slCreateMsg(id string, source map[string]any, audio bool) map[string]any {
	m := map[string]any{
		"t": "create", "id": id, "iceServers": []any{map[string]any{"urls": "stun:x"}}, "relayOnly": false,
		"width": 1024, "height": 768, "audio": audio,
		"maxBitrate": 12_000_000, "startBitrate": 4_000_000, "minBitrate": 1_000_000,
	}
	if source != nil {
		m["source"] = source
	}
	return m
}

// TestSlBridgeDisplaySession: screen-live's display session captures the
// display directly with sound, says so in source before the offer, and
// relays the session's traffic both ways until close ends it all.
func TestSlBridgeDisplaySession(t *testing.T) {
	h := newSlHarness()
	h.in(slCreateMsg("s1", map[string]any{"kind": "display", "id": "screen:69734208:0", "maxWidth": 2560, "maxHeight": 2560}, true))
	if got := h.types(); got != "source,offer" {
		t.Fatalf("sent %s", got)
	}
	src := h.sent()[0]
	if src["kind"] != "display" || src["width"] != float64(2560) || src["height"] != float64(1662) || src["audio"] != true || src["id"] != "s1" {
		t.Fatalf("source %v", src)
	}
	if len(h.caps) != 1 {
		t.Fatal("no capture")
	}
	c := h.caps[0]
	if c.o.DisplayID != 69734208 || c.o.WindowID != 0 || c.o.MaxW != 2560 || c.o.MaxH != 2560 || c.o.FPS != 30 || !c.o.Audio {
		t.Fatalf("capture options %+v", c.o)
	}
	r := h.rtcs[0]
	if r.opts != (herdr.Z4RTCOptions{MaxBitrate: 12_000_000, StartBitrate: 4_000_000, MinBitrate: 1_000_000, MaxW: 2560, MaxH: 1662, Audio: true, FPS: 30}) {
		t.Fatalf("rtc options %+v", r.opts)
	}
	if l, _ := r.ice.([]any); len(l) != 1 {
		t.Fatalf("ice servers %v", r.ice)
	}
	// Pictures and sound go to the sender.
	c.o.Video(slFakeFrame{})
	c.o.PCM(make([]float32, 2*herdr.SlOpusFrame*3))
	if len(r.natives) != 1 || len(r.audio) != 3 {
		t.Fatalf("%d frames, %d packets", len(r.natives), len(r.audio))
	}
	// main -> bridge.
	h.in(map[string]any{"t": "answer", "id": "s1", "sdp": "v=0 answer"})
	h.in(map[string]any{"t": "ice", "id": "s1", "candidate": map[string]any{"candidate": "candidate:1"}})
	h.in(map[string]any{"t": "answer", "id": "other", "sdp": "nope"})
	if len(r.answers) != 1 || r.answers[0] != "v=0 answer" || len(r.cands) != 1 {
		t.Fatalf("answers %v cands %v", r.answers, r.cands)
	}
	// bridge -> main.
	r.h.ICE(webrtc.ICECandidateInit{Candidate: "candidate:2"})
	r.h.State("connected")
	r.h.Input(`{"type":"tap"}`)
	r.h.Stats(herdr.Z4RTCLive{Width: 2560, Height: 1662, FPS: 30, Codec: "H264", Encoder: "VideoToolbox"})
	r.h.Log("hello")
	out := h.sent()
	if got := h.types(); got != "source,offer,ice,state,input,stats,log" {
		t.Fatalf("sent %s", got)
	}
	if out[1]["sdp"] != "v=0 offer" || out[2]["candidate"].(map[string]any)["candidate"] != "candidate:2" ||
		out[3]["state"] != "connected" || out[4]["msg"] != `{"type":"tap"}` || out[6]["message"] != "hello" {
		t.Fatalf("relayed %v", out)
	}
	live := out[5]["live"].(map[string]any)
	if live["width"] != float64(2560) || live["fps"] != float64(30) || live["encoder"] != "VideoToolbox" || out[5]["id"] != "s1" {
		t.Fatalf("stats %v", out[5])
	}
	h.in(map[string]any{"t": "close", "id": "s1"})
	if !c.stopped || !r.closed || !h.opus[0].closed {
		t.Fatalf("close: capture stopped %v, rtc closed %v, opus closed %v", c.stopped, r.closed, h.opus[0].closed)
	}
	// Late traffic for it goes nowhere.
	h.in(map[string]any{"t": "answer", "id": "s1", "sdp": "late"})
	if len(r.answers) != 1 {
		t.Fatal("answer after close")
	}
}

// TestSlBridgeSilentWhenNotAsked: no sound unless the phone asked.
func TestSlBridgeSilentWhenNotAsked(t *testing.T) {
	h := newSlHarness()
	h.in(slCreateMsg("s1", map[string]any{"kind": "display", "id": "screen:1:0"}, false))
	if h.caps[0].o.Audio || h.rtcs[0].opts.Audio || h.sent()[0]["audio"] != false || len(h.opus) != 0 {
		t.Fatalf("audio on: %+v", h.caps[0].o)
	}
	// The page's default box.
	if h.caps[0].o.MaxW != 1920 || h.caps[0].o.MaxH != 1920 {
		t.Fatalf("box %dx%d", h.caps[0].o.MaxW, h.caps[0].o.MaxH)
	}
}

// TestSlBridgeCaptureRefused: a refused capture (no Screen Recording)
// becomes a canvas session, as the page's does, so screen-live keeps its
// JPEG pump.
func TestSlBridgeCaptureRefused(t *testing.T) {
	h := newSlHarness()
	h.capFn = func(herdr.SlCaptureOptions) (herdr.SlCapture, error) { return nil, errors.New("TCC denied") }
	h.in(slCreateMsg("s1", map[string]any{"kind": "display", "id": "screen:1:0"}, true))
	if got := h.types(); got != "log,source,offer" {
		t.Fatalf("sent %s", got)
	}
	src := h.sent()[1]
	if src["kind"] != "canvas" || src["audio"] != false || src["width"] != float64(1024) || h.rtcs[0].opts.Audio || !h.opus[0].closed {
		t.Fatalf("source %v, rtc %+v", src, h.rtcs[0].opts)
	}
	if !strings.Contains(h.sent()[0]["message"].(string), "TCC denied") {
		t.Fatalf("log %v", h.sent()[0])
	}
}

// A phone that opens this Mac's screen without Screen Recording has macOS
// ask for it, once a run however often the phone reconnects; a canvas
// session of something else (the in-app browser, a simulator) never does.
func TestSlBridgeAsksForTheScreenOnce(t *testing.T) {
	old := slAskScreen
	asked := make(chan struct{}, 8)
	slAskScreen = func() { asked <- struct{}{} }
	slAskedScreen.Store(false)
	t.Cleanup(func() { slAskScreen = old; slAskedScreen.Store(false) })
	h := newSlHarness()
	h.in(slCreateMsg("browser", nil, false))
	if slAskedScreen.Load() {
		t.Fatal("asked for a session that needs no screen")
	}
	for _, id := range []string{"s1", "s2"} {
		m := slCreateMsg(id, nil, false)
		m["askScreen"] = true
		h.in(m)
	}
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("never asked")
	}
	select {
	case <-asked:
		t.Fatal("asked again at a reconnect")
	case <-time.After(50 * time.Millisecond):
	}
	if len(h.rtcs) != 3 {
		t.Fatalf("%d sessions: the phone's pictures must go on meanwhile", len(h.rtcs))
	}
}

// TestSlBridgeCanvasFrames: the iab-live / fallback canvas session paints
// the server's JPEG frames.
func TestSlBridgeCanvasFrames(t *testing.T) {
	h := newSlHarness()
	h.in(slCreateMsg("c1", nil, false))
	if len(h.caps) != 0 || h.sent()[0]["kind"] != "canvas" {
		t.Fatalf("sent %v", h.sent())
	}
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	h.in(map[string]any{"t": "frame", "id": "c1", "data": base64.StdEncoding.EncodeToString(buf.Bytes()), "width": 64, "height": 48})
	h.in(map[string]any{"t": "frame", "id": "c1", "data": "!!!"})
	r := h.rtcs[0]
	if len(r.frames) != 1 || r.frames[0].Bounds().Dx() != 64 || r.frames[0].Bounds().Dy() != 48 {
		t.Fatalf("frames %v", r.frames)
	}
}

// TestSlBridgeSocketGone: the socket going ends every session, and a
// sender that cannot be made fails its session.
func TestSlBridgeSocketGone(t *testing.T) {
	h := newSlHarness()
	h.in(slCreateMsg("a", map[string]any{"kind": "display", "id": "screen:1:0"}, false))
	h.in(slCreateMsg("b", nil, false))
	h.b.in(nil)
	if !h.rtcs[0].closed || !h.rtcs[1].closed || !h.caps[0].stopped {
		t.Fatal("sessions left running")
	}
	h.rtcErr = errors.New("no encoder")
	h.in(slCreateMsg("c", nil, false))
	out := h.sent()
	last := out[len(out)-1]
	if last["t"] != "state" || last["state"] != "failed" || last["id"] != "c" {
		t.Fatalf("last %v", last)
	}
	h.b.mu.Lock()
	n := len(h.b.sess)
	h.b.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d sessions kept", n)
	}
}

func TestSlSourcesHandler(t *testing.T) {
	list := func(screens, windows bool) ([]herdr.SlSource, error) {
		var out []herdr.SlSource
		if screens {
			out = append(out, herdr.SlSource{ID: "screen:1:0", Name: "Entire Screen", DisplayID: "1"})
		}
		if windows {
			out = append(out, herdr.SlSource{ID: "window:7:0", Name: "Notes"})
		}
		return out, nil
	}
	get := func(granted bool, types string) []herdr.SlSource {
		w := httptest.NewRecorder()
		slSourcesHandler(func() bool { return granted }, list)(w, httptest.NewRequest("GET", "/sources?types="+types, nil))
		var body struct {
			Sources []herdr.SlSource `json:"sources"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Sources == nil {
			t.Fatalf("body %q", w.Body.String())
		}
		return body.Sources
	}
	if s := get(true, "screen"); len(s) != 1 || s[0].DisplayID != "1" {
		t.Fatalf("screen %v", s)
	}
	if s := get(true, "screen,window"); len(s) != 2 {
		t.Fatalf("both %v", s)
	}
	if s := get(false, "screen"); len(s) != 0 {
		t.Fatalf("without the grant %v", s)
	}
	if s := get(true, ""); len(s) != 0 {
		t.Fatalf("no types %v", s)
	}
}

func TestSlDisplaysJSON(t *testing.T) {
	out := slDisplaysJSON([]mygo.Display{
		{ID: 69734208, Label: "Built-in", Bounds: mygo.Rectangle{Width: 1512, Height: 982}, WorkArea: mygo.Rectangle{Y: 33, Width: 1512, Height: 949}, ScaleFactor: 2, Internal: true, Primary: true},
		{ID: 5, Bounds: mygo.Rectangle{}},
	})
	if len(out) != 1 {
		t.Fatalf("%v", out)
	}
	b, _ := json.Marshal(out[0])
	want := `{"bounds":{"height":982,"width":1512,"x":0,"y":0},"id":69734208,"internal":true,"label":"Built-in","primary":true,"rotation":0,"scaleFactor":2,"workArea":{"height":949,"width":1512,"x":0,"y":33}}`
	if string(b) != want {
		t.Fatalf("%s", b)
	}
}

// TestSlBridgeUpdate: a viewer's new quality reconfigures the capture,
// tells the server the new picture size, and hands the encoder its new
// limits; a create's fps reaches both.
func TestSlBridgeUpdate(t *testing.T) {
	h := newSlHarness()
	m := slCreateMsg("s1", map[string]any{"kind": "display", "id": "screen:1:0", "maxWidth": 2560, "maxHeight": 2560}, false)
	m["fps"] = 60
	h.in(m)
	c, r := h.caps[0], h.rtcs[0]
	if c.o.FPS != 60 || r.opts.FPS != 60 {
		t.Fatalf("fps capture %d rtc %d", c.o.FPS, r.opts.FPS)
	}
	h.in(map[string]any{"t": "update", "id": "s1", "maxWidth": 1280, "maxHeight": 1280, "fps": 24, "maxBitrate": 1_200_000})
	if len(c.reconf) != 1 || c.reconf[0] != [3]int{1280, 1280, 24} {
		t.Fatalf("reconfigure %v", c.reconf)
	}
	if len(r.limits) != 1 || r.limits[0] != (herdr.Z4RTCLimits{MaxBitrate: 1_200_000, MaxW: 1280, MaxH: 830, FPS: 24}) {
		t.Fatalf("limits %+v", r.limits)
	}
	out := h.sent()
	last := out[len(out)-1]
	if last["t"] != "source" || last["width"] != float64(1280) || last["height"] != float64(830) {
		t.Fatalf("source after update %v", last)
	}
	// An unknown session is ignored.
	h.in(map[string]any{"t": "update", "id": "nope", "fps": 5})
	if len(r.limits) != 1 {
		t.Fatal("update reached another session")
	}
}

// TestSlBridgeUpdateWindowResized: a captured window that changed shape
// reaches the capture as its new size, so the stream is refitted to it
// rather than drawing it into the old size with black beside it.
func TestSlBridgeUpdateWindowResized(t *testing.T) {
	h := newSlHarness()
	h.in(slCreateMsg("s1", map[string]any{"kind": "display", "id": "window:42:0", "maxWidth": 2560, "maxHeight": 2560}, false))
	c, r := h.caps[0], h.rtcs[0]
	h.in(map[string]any{"t": "update", "id": "s1", "maxWidth": 1400, "maxHeight": 1400, "sourceWidth": 1200, "sourceHeight": 1400})
	if c.src != [2]int{1200, 1400} || c.w != 1200 || c.h != 1400 {
		t.Fatalf("capture source %v size %dx%d", c.src, c.w, c.h)
	}
	if len(r.limits) != 1 || r.limits[0].MaxW != 1200 || r.limits[0].MaxH != 1400 {
		t.Fatalf("limits %+v", r.limits)
	}
	out := h.sent()
	if last := out[len(out)-1]; last["t"] != "source" || last["width"] != float64(1200) || last["height"] != float64(1400) {
		t.Fatalf("source after resize %v", last)
	}
}

// TestSlBridgeCursor: the Mac's cursor is in a display capture's picture
// unless the server says the phone draws its own (cursor:false, at create
// or later in an update), and the source tells the server it can be left
// out; a cursor-only update leaves the picture's limits alone.
func TestSlBridgeCursor(t *testing.T) {
	// No cursor field (an older server): the cursor stays in.
	h := newSlHarness()
	h.in(slCreateMsg("s1", map[string]any{"kind": "display", "id": "screen:1:0"}, false))
	c, r := h.caps[0], h.rtcs[0]
	if c.o.HideCursor {
		t.Fatal("cursor left out without being asked")
	}
	if src := h.sent()[0]; src["hidesCursor"] != true {
		t.Fatalf("source does not offer to leave the cursor out: %v", src)
	}
	// Mouse mode on the phone: out; touch again: back in.
	h.in(map[string]any{"t": "update", "id": "s1", "cursor": false})
	h.in(map[string]any{"t": "update", "id": "s1", "cursor": true})
	if len(c.cursor) != 2 || !c.cursor[0] || c.cursor[1] {
		t.Fatalf("cursor calls %v", c.cursor)
	}
	if len(c.reconf) != 0 || len(r.limits) != 0 || h.types() != "source,offer" {
		t.Fatalf("a cursor-only update touched the limits: reconf %v limits %v sent %s", c.reconf, r.limits, h.types())
	}
	// Along with new limits: both.
	h.in(map[string]any{"t": "update", "id": "s1", "maxWidth": 1280, "maxHeight": 1280, "cursor": false})
	if len(c.cursor) != 3 || !c.cursor[2] || len(c.reconf) != 1 {
		t.Fatalf("cursor %v reconf %v", c.cursor, c.reconf)
	}
	// Created in mouse mode: out from the first frame.
	h = newSlHarness()
	m := slCreateMsg("s2", map[string]any{"kind": "display", "id": "screen:1:0"}, false)
	m["cursor"] = false
	h.in(m)
	if !h.caps[0].o.HideCursor {
		t.Fatal("created in mouse mode with the cursor in the picture")
	}
	// A canvas session (capture refused) cannot leave it out.
	h = newSlHarness()
	h.capFn = func(herdr.SlCaptureOptions) (herdr.SlCapture, error) { return nil, errors.New("TCC denied") }
	h.in(slCreateMsg("s3", map[string]any{"kind": "display", "id": "screen:1:0"}, false))
	if src := h.sent()[1]; src["kind"] != "canvas" || src["hidesCursor"] != nil {
		t.Fatalf("canvas source %v", src)
	}
}

// slCountFrame counts its references.
type slCountFrame struct {
	refs *int
	n    int
}

func (slCountFrame) Size() (int, int) { return 2, 2 }
func (f slCountFrame) Retain()        { *f.refs++ }
func (f slCountFrame) Release()       { *f.refs-- }

// TestSlBridgeFrameBeforeSender: a still screen hands its picture once,
// right as the capture starts, before the sender is made; it reaches the
// sender instead of being dropped, which left a new session's phone
// without a picture (Discord: Been).
func TestSlBridgeFrameBeforeSender(t *testing.T) {
	h := newSlHarness()
	refs := 1
	early := slCountFrame{refs: &refs, n: 2}
	h.capFn = func(o herdr.SlCaptureOptions) (herdr.SlCapture, error) {
		c := &slFakeCap{o: o, w: 2560, h: 1662}
		h.caps = append(h.caps, c)
		o.Video(slCountFrame{refs: &refs, n: 1}) // replaced by the next
		o.Video(early)
		return c, nil
	}
	h.in(slCreateMsg("s1", map[string]any{"kind": "display", "id": "screen:69734208:0"}, false))
	r := h.rtcs[0]
	if len(r.natives) != 1 || r.natives[0] != herdr.Z4NativeFrame(early) {
		t.Fatalf("sender got %d pictures, want the capture's latest", len(r.natives))
	}
	if refs != 1 {
		t.Fatalf("%d references left, want the caller's 1", refs)
	}
	h.caps[0].o.Video(slCountFrame{refs: &refs, n: 3})
	if len(r.natives) != 2 {
		t.Fatal("later pictures did not go straight to the sender")
	}
}

// TestSlBridgeRetarget: the phone's display came (or went): the capture
// moves to it on the same connection, the sender is told the new size,
// and the server hears it as a source.
func TestSlBridgeRetarget(t *testing.T) {
	h := newSlHarness()
	h.in(slCreateMsg("s1", map[string]any{"kind": "display", "id": "screen:1:0", "maxWidth": 2560, "maxHeight": 2560}, false))
	first, r := h.caps[0], h.rtcs[0]
	h.capFn = func(o herdr.SlCaptureOptions) (herdr.SlCapture, error) {
		c := &slFakeCap{o: o, w: 1572, h: 3408}
		h.caps = append(h.caps, c)
		return c, nil
	}
	h.in(map[string]any{"t": "update", "id": "s1", "display": 7, "maxWidth": 3408, "maxHeight": 3408, "fps": 30})
	if !first.stopped || len(h.caps) != 2 || h.caps[1].o.DisplayID != 7 || h.caps[1].o.MaxW != 3408 {
		t.Fatalf("capture not moved: stopped=%v caps=%d", first.stopped, len(h.caps))
	}
	if len(h.rtcs) != 1 || r.closed {
		t.Fatal("the connection was remade")
	}
	// A box for both shapes: the picture held from the old display is not refitted.
	if l := r.limits[len(r.limits)-1]; l.MaxW != 2560 || l.MaxH != 3408 {
		t.Fatalf("sender limits %+v", l)
	}
	out := h.sent()
	last := out[len(out)-1]
	if last["t"] != "source" || last["width"] != float64(1572) || last["display"] != float64(7) {
		t.Fatalf("source after retarget %v", last)
	}
	// A display that can't be captured: the server is told, to start over.
	h.capFn = func(o herdr.SlCaptureOptions) (herdr.SlCapture, error) { return nil, errors.New("display 8 not found") }
	h.in(map[string]any{"t": "update", "id": "s1", "display": 8})
	out = h.sent()
	if last = out[len(out)-1]; last["t"] != "retarget" || last["error"] != "display 8 not found" {
		t.Fatalf("failed retarget %v", last)
	}
}

// TestSlBridgeEncoderRefusesTheSize: an AMD Mac's encoder refused a tall
// phone display's 1806×3840, and the phone got nothing while the log
// filled with -12902 (Discord: fengweilin). The sender's TooBig holds the
// capture to what the encoder takes, now and for every later update.
func TestSlBridgeEncoderRefusesTheSize(t *testing.T) {
	h := newSlHarness()
	h.in(slCreateMsg("s1", map[string]any{"kind": "display", "id": "screen:1:0", "maxWidth": 3840, "maxHeight": 3840}, false))
	c, r := h.caps[0], h.rtcs[0]
	c.src = [2]int{1806, 3840}
	r.h.TooBig(1920)
	if len(c.reconf) != 1 || c.reconf[0][0] != 1920 || c.reconf[0][1] != 1920 {
		t.Fatalf("reconfigure %v, want a 1920 box", c.reconf)
	}
	if c.w != 902 || c.h != 1920 {
		t.Fatalf("capture %d×%d, want 902×1920", c.w, c.h)
	}
	out := h.sent()
	if last := out[len(out)-1]; last["t"] != "source" || last["height"] != float64(1920) {
		t.Fatalf("source after the refusal %v", last)
	}
	// A viewer asking for more later still gets the box the encoder takes.
	h.in(map[string]any{"t": "update", "id": "s1", "maxWidth": 3840, "maxHeight": 3840, "fps": 30})
	if got := c.reconf[len(c.reconf)-1]; got != [3]int{1920, 1920, 30} {
		t.Fatalf("update reconfigured %v, want 1920×1920", got)
	}
}

// TestSlBridgeViewerHidden: a viewer gone to the background is sent the
// server's background rate (5 fps); nobody sees the picture, so the
// capture drops to slHiddenFPS and the sender stops refining, and a
// restart by the watchdog keeps that rate. Its own preset's rate when it
// looks again brings both back; an explicit background flag wins.
func TestSlBridgeViewerHidden(t *testing.T) {
	h := newSlHarness()
	h.in(slCreateMsg("s1", map[string]any{"kind": "display", "id": "screen:1:0", "maxWidth": 1920, "maxHeight": 1920}, false))
	c, r := h.caps[0], h.rtcs[0]
	h.in(map[string]any{"t": "update", "id": "s1", "maxWidth": 1920, "maxHeight": 1920, "fps": 5, "maxBitrate": 4_000_000})
	if len(c.reconf) != 1 || c.reconf[0][2] != slHiddenFPS {
		t.Fatalf("hidden: reconfigure %v", c.reconf)
	}
	if len(r.limits) != 1 || r.limits[0].FPS != slHiddenFPS {
		t.Fatalf("hidden: limits %+v", r.limits)
	}
	if len(r.hidden) != 1 || !r.hidden[0] {
		t.Fatalf("hidden: sender told %v", r.hidden)
	}
	s := h.b.sess["s1"]
	s.mu.Lock()
	fps, hid := s.w.opts.FPS, s.w.hidden
	s.mu.Unlock()
	if fps != slHiddenFPS || !hid {
		t.Fatalf("hidden: restart options fps %d hidden %v", fps, hid)
	}
	h.in(map[string]any{"t": "update", "id": "s1", "maxWidth": 1920, "maxHeight": 1920, "fps": 30, "maxBitrate": 12_000_000, "refresh": true})
	if len(c.reconf) != 2 || c.reconf[1][2] != 30 || r.limits[1].FPS != 30 {
		t.Fatalf("shown: reconfigure %v limits %+v", c.reconf, r.limits)
	}
	if len(r.hidden) != 2 || r.hidden[1] || r.keyframes != 1 {
		t.Fatalf("shown: sender told %v, key frames %d", r.hidden, r.keyframes)
	}
	// Said outright, at whatever rate.
	h.in(map[string]any{"t": "update", "id": "s1", "fps": 30, "background": true})
	if len(r.hidden) != 3 || !r.hidden[2] || c.reconf[2][2] != slHiddenFPS {
		t.Fatalf("background flag: sender told %v, reconfigure %v", r.hidden, c.reconf)
	}
	// A cursor change alone says nothing of it.
	no := false
	h.in(map[string]any{"t": "update", "id": "s1", "cursor": no})
	if len(r.hidden) != 3 {
		t.Fatalf("cursor update: sender told %v", r.hidden)
	}
}
