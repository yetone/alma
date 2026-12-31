package app

// The native app as the server's WebRTC bridge (electron/iab-rtc-bridge.ts,
// origin c37f69b0): the hidden Chromium page that Electron's server
// encodes phone video in does not exist in the headless server, so it
// hands the sessions to the app over the host socket (api/sl_rtcbridge.go)
// and this does what the page does: a session is either the Mac's screen
// captured directly ({source:{kind:'display', id:'screen:<id>:0'}}, with
// the computer's sound when asked) or a canvas the server paints JPEG
// frames into, sent with the OS's H.264 encoder (herdr/z4_rtcsend.go).

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	"log"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// slRTC is the part of herdr.Z4RTCSend a session drives.
type slRTC interface {
	Answer(sdp string)
	AddICE(c any)
	Frame(img image.Image)
	FrameNative(f herdr.Z4NativeFrame)
	SendAudio(pkt []byte, dur time.Duration)
	SetLimits(l herdr.Z4RTCLimits)
	ForceKeyframe()
	SetViewerHidden(hidden bool)
	Close()
}

// slBridge runs the sessions of one host socket's server.
type slBridge struct {
	// send queues one bridge -> server message (in order).
	send func(m map[string]any)
	// The OS's parts (fakes in tests).
	newRTC  func(ice any, relayOnly bool, o herdr.Z4RTCOptions, h herdr.Z4RTCHandlers) (slRTC, error)
	capture func(o herdr.SlCaptureOptions) (herdr.SlCapture, error)
	// mainDisplay: where a capture whose display went away moves to.
	mainDisplay func() uint32
	newOpus     func() (herdr.SlOpus, error)
	// now is the capture watchdog's clock (nil: time.Now; tests set it).
	now         func() time.Time
	manualWatch bool

	mu   sync.Mutex
	sess map[string]*slBridgeSess

	// vd: the display at the phone's shape (sl_vdisplay.go), its requests
	// run in order off the read loop (making one takes a second or two).
	vd     *slVDMgr
	vdOnce sync.Once
	vdOps  chan func()
	// vdAsk: the latest vdisplay request per id (by vdN); an older one
	// still queued behind it is skipped (slVDAsk).
	vdAsk map[string]uint64
	vdN   uint64
}

type slBridgeSess struct {
	id  string
	mu  sync.Mutex
	rtc slRTC
	cap herdr.SlCapture
	enc herdr.SlOpus
	// early: the latest picture the capture handed before the sender was
	// made (retained). A still screen hands its picture once, right as the
	// capture starts: dropped, a new session's phone had none (Discord:
	// Been).
	early herdr.Z4NativeFrame
	// closed: a close came (or the socket went) while it was being made.
	closed bool
	// w is the capture watchdog's state (sl_rtcwatch.go); clock is the
	// bridge's.
	w     slWatch
	clock func() time.Time
}

// slCreate is a create message (iab-rtc-bridge.ts createSession).
type slCreate struct {
	ID         string `json:"id"`
	IceServers any    `json:"iceServers"`
	RelayOnly  bool   `json:"relayOnly"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	MaxWidth   int    `json:"maxWidth"`
	MaxHeight  int    `json:"maxHeight"`
	Source     *struct {
		Kind      string `json:"kind"`
		ID        string `json:"id"`
		MaxWidth  int    `json:"maxWidth"`
		MaxHeight int    `json:"maxHeight"`
	} `json:"source"`
	Audio        bool `json:"audio"`
	MaxBitrate   int  `json:"maxBitrate"`
	StartBitrate int  `json:"startBitrate"`
	MinBitrate   int  `json:"minBitrate"`
	// FPS caps the frame rate (slSourceFPS when 0).
	FPS int `json:"fps"`
	// Cursor false leaves the Mac's cursor out of a display capture: the
	// phone draws its own pointer (mouse mode). Absent keeps it in.
	Cursor *bool `json:"cursor"`
	// HEVC444: the viewer (a Mac) decodes H.265 4:4:4 and asked for it.
	HEVC444 bool `json:"hevc444"`
	// AskScreen: it wanted this Mac's screen, which Alma may not record yet.
	AskScreen bool `json:"askScreen"`
}

// slUpdate is an update message (RtcSession.update): a viewer's new
// quality, its window's new size, a session gone to the background.
// Zero leaves a limit as it is.
type slUpdate struct {
	MaxWidth   int `json:"maxWidth"`
	MaxHeight  int `json:"maxHeight"`
	FPS        int `json:"fps"`
	MaxBitrate int `json:"maxBitrate"`
	// SourceWidth×SourceHeight is the captured window's new pixel size
	// after it was resized (0: unchanged).
	SourceWidth  int `json:"sourceWidth"`
	SourceHeight int `json:"sourceHeight"`
	// Cursor puts the Mac's cursor into the picture (true) or takes it
	// out (false: the phone went to mouse mode); absent leaves it.
	Cursor *bool `json:"cursor"`
	// Display moves the capture to that display (the phone's display came
	// or went: sl_vdisplay.go), on the same connection (retarget).
	Display uint32 `json:"display"`
	// Refresh forces an immediate IDR key frame and capture refresh (e.g.
	// when the phone returns from background or recreates its video view).
	Refresh bool `json:"refresh"`
	// Background: the viewer is not looking (its app or window went to
	// the background) or is again; absent: told by FPS (slHidden).
	Background *bool `json:"background"`
}

// slSourceFPS is the page's maxFrameRate for a display source.
const slSourceFPS = 30

// A viewer that went to the background is sent its limits at the
// server's background rate (videoBackgroundFPS, 5: screen-video-limits.ts,
// server-go screenlive/limits.go) and its own preset's (24 and up) when it
// looks again, with a refresh: an update at slHiddenMaxFPS or under is a
// hidden viewer, unless it says so itself (Background). Nobody sees the
// picture then, so the capture runs at slHiddenFPS and nothing is refined
// (SetViewerHidden): before, a phone in the pocket kept the Mac capturing,
// encoding and sharpening at 5 fps.
const (
	slHiddenMaxFPS = 5
	slHiddenFPS    = 1
)

// slHidden tells from u whether the viewer looks at the picture: hidden,
// and whether u says at all.
func slHidden(u slUpdate) (hidden, told bool) {
	if u.Background != nil {
		return *u.Background, true
	}
	if u.FPS > 0 {
		return u.FPS <= slHiddenMaxFPS, true
	}
	return false, false
}

// slSourceBox is the page's default maxWidth/maxHeight.
const slSourceBox = 1920

func newSlBridge(send func(m map[string]any)) *slBridge {
	return &slBridge{
		send: send,
		newRTC: func(ice any, relayOnly bool, o herdr.Z4RTCOptions, h herdr.Z4RTCHandlers) (slRTC, error) {
			return herdr.Z4NewRTCSendWith(ice, relayOnly, o, h)
		},
		capture:     herdr.SlStartCapture,
		mainDisplay: herdr.SlMainDisplay,
		newOpus:     func() (herdr.SlOpus, error) { return herdr.SlNewOpus(herdr.SlOpusBitrate) },
		sess:        map[string]*slBridgeSess{},
		vd:          newSlVDMgr(),
	}
}

// slVDSlow: a vdisplay request taking longer is logged (the server waits 25 s).
const slVDSlow = 5 * time.Second

// vdMark records a vdisplay request for id as the latest; vdLatest says
// whether request n still is.
func (b *slBridge) vdMark(id string) uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.vdAsk == nil {
		b.vdAsk = map[string]uint64{}
	}
	b.vdN++
	b.vdAsk[id] = b.vdN
	return b.vdN
}

func (b *slBridge) vdLatest(id string, n uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.vdAsk[id] == n
}

// vdMarkAll invalidates every pending per-session vdisplay request so a
// wildcard teardown ("*", 0×0) cannot be followed by a stale queued spawn.
func (b *slBridge) vdMarkAll() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.vdAsk == nil {
		b.vdAsk = map[string]uint64{}
	}
	b.vdN++
	for k := range b.vdAsk {
		b.vdAsk[k] = b.vdN
	}
	b.vdAsk["*"] = b.vdN
	return b.vdN
}

// slRtcFast: a message the read loop hands over at once (it only queues
// work of its own), never behind a capture starting or moving, which can
// take a long while: a display request waiting behind one went unanswered
// for minutes (2026-12-11, the phone's shape never came).
func slRtcFast(raw json.RawMessage) bool {
	var m struct {
		T string `json:"t"`
	}
	return raw != nil && json.Unmarshal(raw, &m) == nil && (m.T == "vdisplay" || m.T == "vdwindow")
}

// slRtcType is a message's t, for the log.
func slRtcType(raw json.RawMessage) string {
	var m struct {
		T string `json:"t"`
	}
	if json.Unmarshal(raw, &m) != nil || m.T == "" {
		return "?"
	}
	return m.T
}

// vdDo runs op on the display's queue. Teardown ops use vdDoMust so
// they are never dropped when the queue is full.
func (b *slBridge) vdDo(op func()) {
	b.vdInit()
	select {
	case b.vdOps <- op:
	default:
		log.Printf("[screen-live] phone display: dropped a request (queue full)")
	}
}

func (b *slBridge) vdDoMust(op func()) {
	b.vdInit()
	select {
	case b.vdOps <- op:
	default:
		go func() { b.vdOps <- op }()
	}
}

func (b *slBridge) vdInit() {
	b.vdOnce.Do(func() {
		b.vdOps = make(chan func(), 64)
		go func() {
			for op := range b.vdOps {
				op()
			}
		}()
	})
}

// slRtcCodecs is what the bridge reports in ready: none where there is no
// H.264 encoder (the server then keeps to its own bridge).
func slRtcCodecs() []string {
	if !herdr.Z4RTCAvailable() {
		return nil
	}
	if herdr.Z4HEVC444Available() {
		return []string{"video/H264", "video/H265"}
	}
	return []string{"video/H264"}
}

// in takes one server -> bridge message; nil means the socket went.
func (b *slBridge) in(raw json.RawMessage) {
	if raw == nil {
		b.closeAll()
		return
	}
	var m struct {
		T         string  `json:"t"`
		ID        string  `json:"id"`
		SDP       string  `json:"sdp"`
		Candidate any     `json:"candidate"`
		Data      string  `json:"data"`
		Width     float64 `json:"width"`
		Height    float64 `json:"height"`
		Window    float64 `json:"window"`
		// Seq: the server's number for a vdisplay request, echoed in the
		// answer so a late answer is never taken for a later request's.
		Seq *float64 `json:"seq"`
	}
	if json.Unmarshal(raw, &m) != nil || m.ID == "" {
		return
	}
	switch m.T {
	case "vdisplay":
		if b.vd != nil {
			id, w, h, seq := m.ID, m.Width, m.Height, m.Seq
			removing := w <= 0 || h <= 0
			var n uint64
			if removing && id == "*" {
				n = b.vdMarkAll()
			} else {
				n = b.vdMark(id)
			}
			run := func() {
				if !removing && !b.vdLatest(id, n) {
					// A newer ask for id (or wildcard teardown) is queued behind this one.
					return
				}
				if removing && !b.vdLatest(id, n) {
					return
				}
				start := time.Now()
				reply := b.vd.request(id, w, h)
				if d := time.Since(start); d > slVDSlow {
					log.Printf("[screen-live] phone display: %.0f×%.0f took %s", w, h, slDur(d))
				}
				if seq != nil {
					reply["seq"] = *seq
				}
				b.send(reply)
			}
			if removing {
				b.vdDoMust(run)
			} else {
				b.vdDo(run)
			}
		}
		return
	case "vdwindow":
		if b.vd != nil && m.Window > 0 && m.Window < 1<<32 {
			id, wid := m.ID, uint32(m.Window)
			b.vdDo(func() {
				go func() {
					moved := b.vd.window(id, wid)
					b.send(map[string]any{"t": "vdwindow", "id": id, "window": wid, "moved": moved})
				}()
			})
		}
		return
	case "create":
		var c slCreate
		if json.Unmarshal(raw, &c) == nil {
			b.create(c)
		}
		return
	case "close":
		b.mu.Lock()
		s := b.sess[m.ID]
		delete(b.sess, m.ID)
		b.mu.Unlock()
		if s != nil {
			s.close()
		}
		return
	}
	b.mu.Lock()
	s := b.sess[m.ID]
	b.mu.Unlock()
	if s == nil {
		return
	}
	if m.T == "update" {
		var u slUpdate
		if json.Unmarshal(raw, &u) == nil {
			b.update(s, u)
		}
		return
	}
	s.mu.Lock()
	rtc := s.rtc
	s.mu.Unlock()
	if rtc == nil {
		return
	}
	switch m.T {
	case "frame":
		jp, err := base64.StdEncoding.DecodeString(m.Data)
		if err != nil {
			return
		}
		img, _, err := image.Decode(bytes.NewReader(jp))
		if err != nil {
			b.log(m.ID, "frame: "+err.Error())
			return
		}
		rtc.Frame(img)
	case "answer":
		if m.SDP != "" {
			rtc.Answer(m.SDP)
		}
	case "ice":
		if m.Candidate != nil {
			rtc.AddICE(m.Candidate)
		}
	}
}

// update applies a viewer's new limits: the capture's box and frame rate
// first (a smaller picture costs the Mac less), then the encoder's.
func (b *slBridge) update(s *slBridgeSess, u slUpdate) {
	if hidden, told := slHidden(u); told {
		if hidden && u.FPS != 0 {
			u.FPS = slHiddenFPS
		}
		s.mu.Lock()
		if hidden && !s.w.hidden {
			s.w.hiddenAt = b.clock()
		} else if !hidden {
			s.w.hiddenAt = time.Time{}
			if s.w.parked {
				// After the rest of u, so the capture starts as it asks.
				defer b.unpark(s)
			}
		}
		s.w.hidden = hidden
		rtc := s.rtc
		s.mu.Unlock()
		if rtc != nil {
			rtc.SetViewerHidden(hidden)
		}
	}
	u.Background = nil // told; the rest compares as before
	if u.Display != 0 {
		b.retarget(s, u)
		return
	}
	s.mu.Lock()
	rtc, cp := s.rtc, s.cap
	// A capture the watchdog starts again starts as the viewer last asked.
	if u.Cursor != nil {
		s.w.opts.HideCursor = !herdr.SlShowsCursor(u.Cursor)
	}
	if u.MaxWidth > 0 && u.MaxHeight > 0 {
		u.MaxWidth, u.MaxHeight = s.w.fit(u.MaxWidth, u.MaxHeight)
		s.w.opts.MaxW, s.w.opts.MaxH = u.MaxWidth, u.MaxHeight
	}
	if u.FPS > 0 {
		s.w.opts.FPS = u.FPS
	}
	s.mu.Unlock()
	if u.Cursor != nil {
		if hc, ok := cp.(herdr.SlCursorHider); ok {
			if err := hc.SetCursorHidden(!herdr.SlShowsCursor(u.Cursor)); err != nil {
				b.log(s.id, "display capture cursor: "+err.Error())
			}
		}
		if u == (slUpdate{Cursor: u.Cursor}) {
			return // the cursor alone: the picture's limits stay
		}
	}
	if u.Refresh && rtc != nil {
		rtc.ForceKeyframe()
		if u == (slUpdate{Refresh: true}) {
			return
		}
	}
	l := herdr.Z4RTCLimits{MaxBitrate: u.MaxBitrate, FPS: u.FPS}
	if r, ok := cp.(herdr.SlReconfigurer); ok {
		if err := r.Reconfigure(u.MaxWidth, u.MaxHeight, u.FPS, u.SourceWidth, u.SourceHeight); err != nil {
			b.log(s.id, "display capture update: "+err.Error())
		} else if w, h := cp.Size(); w > 0 && h > 0 {
			l.MaxW, l.MaxH = w, h
			src := map[string]any{"t": "source", "id": s.id, "kind": "display", "audio": cp.Audio(), "width": w, "height": h}
			if _, ok := cp.(herdr.SlCursorHider); ok {
				src["hidesCursor"] = true
			}
			b.send(src)
		}
	} else if u.MaxWidth > 0 && u.MaxHeight > 0 {
		l.MaxW, l.MaxH = u.MaxWidth, u.MaxHeight
	}
	if rtc != nil {
		rtc.SetLimits(l)
	}
}

// retarget moves s's capture to display u.Display with u's limits, and
// the sender carries on with its pictures: the phone's video never stops,
// so it holds the last picture of the old display until the first of the
// new one (no black frame, no new connection). The old capture stops
// before the new one starts: pictures of both, interleaved, would remake
// the encoder at each change of size. The server hears the new size as a
// source message, as after a resize; one it can't retarget answers
// {t:'retarget', id, error}, and the server starts the video again.
func (b *slBridge) retarget(s *slBridgeSess, u slUpdate) {
	fail := func(msg string) {
		b.log(s.id, "display capture retarget: "+msg)
		b.send(map[string]any{"t": "retarget", "id": s.id, "error": msg})
	}
	s.mu.Lock()
	w := &s.w
	if s.closed || w.stop == nil || w.restarting {
		s.mu.Unlock()
		fail("not a running display capture")
		return
	}
	if w.parked {
		// Moved while parked: it captures the new display, and parks again
		// if the viewer still doesn't look.
		w.parked = false
		if w.hidden {
			w.hiddenAt = b.clock()
		}
	}
	o := w.opts
	o.DisplayID, o.WindowID = u.Display, 0
	if u.MaxWidth > 0 && u.MaxHeight > 0 {
		o.MaxW, o.MaxH = u.MaxWidth, u.MaxHeight
	}
	o.MaxW, o.MaxH = w.fit(o.MaxW, o.MaxH)
	if u.FPS > 0 {
		o.FPS = u.FPS
	}
	if u.Cursor != nil {
		o.HideCursor = !herdr.SlShowsCursor(u.Cursor)
	}
	w.opts = o
	w.restarting = true
	old, rtc := s.cap, s.rtc
	s.cap = nil
	s.mu.Unlock()
	start := time.Now()
	var ow, oh int
	if old != nil {
		ow, oh = old.Size()
		old.Stop()
	}
	cp, err := b.startCapture(s, o)
	s.mu.Lock()
	w.restarting = false
	w.askedAt = time.Time{}
	if s.closed {
		s.mu.Unlock()
		if cp != nil {
			cp.Stop()
		}
		return
	}
	if err != nil {
		// The watchdog tries again with the new display (opts), as after a
		// failed restart.
		w.backoff = min(max(w.backoff*2, time.Second), slRestartBackoffMax)
		w.retryAt = b.clock().Add(w.backoff)
		s.mu.Unlock()
		fail(err.Error())
		return
	}
	s.cap = cp
	w.backoff, w.retryAt = 0, time.Time{}
	w.capLostAt, w.capLostFailed = time.Time{}, false
	w.frameAt = b.clock()
	w.probeAfter = slProbeAfter
	s.mu.Unlock()
	cw, ch := cp.Size()
	b.log(s.id, fmt.Sprintf("display capture: now display %d, %d×%d, in %s", o.DisplayID, cw, ch, slDur(time.Since(start))))
	if rtc != nil {
		// A box both pictures fit: the sender re-encodes the one it holds
		// (the old display's) as limits change, and it stays as it was
		// rather than shrunk into the new shape for a frame. The capture
		// already gives the new pictures at their size.
		rtc.SetLimits(herdr.Z4RTCLimits{MaxW: max(cw, ow), MaxH: max(ch, oh), FPS: u.FPS, MaxBitrate: u.MaxBitrate})
	}
	src := map[string]any{"t": "source", "id": s.id, "kind": "display", "audio": cp.Audio(), "width": cw, "height": ch, "display": o.DisplayID}
	if _, ok := cp.(herdr.SlCursorHider); ok {
		src["hidesCursor"] = true
	}
	b.send(src)
}

func (b *slBridge) log(id, msg string) {
	b.send(map[string]any{"t": "log", "id": id, "message": msg})
}

// create is the page's create(m).
func (b *slBridge) create(c slCreate) {
	if c.AskScreen {
		slAskScreenOnce()
	}
	s := &slBridgeSess{id: c.ID, clock: b.clock}
	b.mu.Lock()
	old := b.sess[c.ID]
	b.sess[c.ID] = s
	b.mu.Unlock()
	if old != nil {
		old.close()
	}
	id := c.ID
	fps := c.FPS
	if fps <= 0 {
		fps = slSourceFPS
	}
	kind, w, h := "canvas", c.Width, c.Height
	audio, hidesCursor := false, false
	full := c.HEVC444 && herdr.Z4HEVC444Available()
	if src := c.Source; src != nil && src.Kind == "display" && src.ID != "" {
		if disp, win, ok := herdr.SlParseSource(src.ID); ok {
			mw, mh := src.MaxWidth, src.MaxHeight
			if mw <= 0 {
				mw = slSourceBox
			}
			if mh <= 0 {
				mh = slSourceBox
			}
			var enc herdr.SlOpus
			if c.Audio {
				var err error
				if enc, err = b.newOpus(); err != nil {
					b.log(id, "display capture with sound: "+err.Error())
					enc = nil
				}
			}
			o := herdr.SlCaptureOptions{
				DisplayID: disp, WindowID: win, MaxW: mw, MaxH: mh, FPS: fps, Audio: enc != nil,
				HideCursor: !herdr.SlShowsCursor(c.Cursor),
				Full:       full,
				Video:      s.video,
				PCM:        s.pcm,
			}
			s.mu.Lock()
			s.w.opts = o
			s.mu.Unlock()
			cp, err := b.startCapture(s, o)
			if err != nil {
				b.log(id, "display capture: "+err.Error())
				if enc != nil {
					enc.Close()
				}
			} else {
				kind = "display"
				w, h = cp.Size()
				_, hidesCursor = cp.(herdr.SlCursorHider)
				audio = enc != nil && cp.Audio()
				if !audio && enc != nil {
					enc.Close()
					enc = nil
				}
				s.mu.Lock()
				if s.closed {
					// Closed while the capture started (the socket dropped,
					// closeAll): close() saw no capture to stop, so it
					// would have run with nobody to stop it, and macOS
					// showed the screen as shared (Discord: JoeyBase).
					s.mu.Unlock()
					cp.Stop()
					if enc != nil {
						enc.Close()
					}
					return
				}
				s.cap, s.enc = cp, enc
				s.w.frameAt = b.clock()
				s.w.probeAfter = slProbeAfter
				s.w.stop = make(chan struct{})
				go b.watch(s)
				s.mu.Unlock()
			}
		} else {
			b.log(id, "display capture: unknown source "+src.ID)
		}
	}
	src := map[string]any{"t": "source", "id": id, "kind": kind, "audio": audio}
	if hidesCursor {
		// The server may leave the Mac's cursor out of this picture (the
		// cursor field) instead of hiding it on the Mac itself.
		src["hidesCursor"] = true
	}
	if w > 0 && h > 0 {
		src["width"], src["height"] = w, h
	}
	b.send(src)
	opts := herdr.Z4RTCOptions{MaxBitrate: c.MaxBitrate, StartBitrate: c.StartBitrate, MinBitrate: c.MinBitrate, Audio: audio, FPS: fps}
	if kind == "display" {
		opts.MaxW, opts.MaxH = max(w, 2), max(h, 2)
		opts.HEVC444 = full
	} else if c.MaxWidth > 0 && c.MaxHeight > 0 {
		opts.MaxW, opts.MaxH = max(c.MaxWidth, 2), max(c.MaxHeight, 2)
	}
	ice := c.IceServers
	if ice == nil {
		ice = []any{}
	}
	rtc, err := b.newRTC(ice, c.RelayOnly, opts, herdr.Z4RTCHandlers{
		Offer: func(sdp string) { b.send(map[string]any{"t": "offer", "id": id, "sdp": sdp}) },
		ICE:   func(cand webrtc.ICECandidateInit) { b.send(map[string]any{"t": "ice", "id": id, "candidate": cand}) },
		State: func(st string) {
			s.mu.Lock()
			s.w.connected = st == "connected"
			s.mu.Unlock()
			b.send(map[string]any{"t": "state", "id": id, "state": st})
		},
		Input: func(text string) {
			s.mu.Lock()
			s.w.inputAt = b.clock()
			s.mu.Unlock()
			b.send(map[string]any{"t": "input", "id": id, "msg": text})
		},
		Log:    func(msg string) { b.log(id, msg) },
		TooBig: func(long int) { b.encoderRefused(s, long) },
		Stats: func(l herdr.Z4RTCLive) {
			s.mu.Lock()
			if s.w.stop != nil {
				l.CaptureAgeMs = int(b.clock().Sub(s.w.frameAt) / time.Millisecond)
				l.CaptureRestarts = s.w.restarts
			}
			s.mu.Unlock()
			b.send(map[string]any{"t": "stats", "id": id, "live": l})
		},
		Refresh: func() {
			s.mu.Lock()
			cp := s.cap
			s.mu.Unlock()
			if r, ok := cp.(herdr.SlRefresher); ok {
				if err := r.Refresh(); err != nil {
					b.log(id, "display capture refresh: "+err.Error())
				}
			}
		},
	})
	if err != nil {
		b.log(id, "offer: "+err.Error())
		b.send(map[string]any{"t": "state", "id": id, "state": "failed"})
		b.mu.Lock()
		if b.sess[id] == s {
			delete(b.sess, id)
		}
		b.mu.Unlock()
		s.close()
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		rtc.Close()
		return
	}
	s.rtc = rtc
	early := s.early
	s.early = nil
	s.mu.Unlock()
	if early != nil {
		rtc.FrameNative(early)
		early.Release()
	}
}

// video hands a captured picture to the encoder.
func (s *slBridgeSess) video(f herdr.Z4NativeFrame) {
	s.mu.Lock()
	rtc := s.rtc
	if s.clock != nil {
		s.w.noteFrame(s.clock())
	}
	var old herdr.Z4NativeFrame
	if rtc == nil && !s.closed {
		f.Retain()
		old, s.early = s.early, f
	}
	s.mu.Unlock()
	if old != nil {
		old.Release()
	}
	if rtc != nil {
		rtc.FrameNative(f)
	}
}

// pcm encodes the captured sound and sends its packets.
func (s *slBridgeSess) pcm(pcm []float32) {
	s.mu.Lock()
	rtc, enc := s.rtc, s.enc
	s.mu.Unlock()
	if enc == nil {
		return
	}
	// Encoded even before the peer is up, so the encoder's queue stays
	// short; SendAudio drops what comes before connected.
	pkts, err := enc.Encode(pcm)
	if err != nil || rtc == nil {
		return
	}
	for _, p := range pkts {
		rtc.SendAudio(p, 20*time.Millisecond)
	}
}

func (s *slBridgeSess) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	rtc, cp, enc, early := s.rtc, s.cap, s.enc, s.early
	s.rtc, s.cap, s.early = nil, nil, nil
	if s.w.stop != nil {
		close(s.w.stop)
	}
	s.mu.Unlock()
	if early != nil {
		early.Release()
	}
	if cp != nil {
		cp.Stop() // no more pcm calls once it returns
	}
	if rtc != nil {
		rtc.Close()
	}
	if enc != nil {
		s.mu.Lock()
		s.enc = nil
		s.mu.Unlock()
		enc.Close()
	}
}

func (b *slBridge) closeAll() {
	b.mu.Lock()
	all := b.sess
	b.sess = map[string]*slBridgeSess{}
	b.mu.Unlock()
	for _, s := range all {
		s.close()
	}
	// The server that asked for the phone's display is gone: so is the display.
	if b.vd != nil {
		b.vdDoMust(b.vd.closeAll)
	}
}

// slRtcStart makes h the server's WebRTC bridge (from brIabStart). The
// sessions run off the socket's read loop; their messages go out in order
// on one writer.
func (a *App) slRtcStart(h *api.BrIabHost) {
	out := make(chan map[string]any, 1024)
	b := newSlBridge(func(m map[string]any) {
		// Only telemetry/log messages may be shed under backpressure; never
		// drop input clicks, signaling, or state transitions.
		t, _ := m["t"].(string)
		if t == "stats" || t == "log" {
			select {
			case out <- m:
			default:
				log.Printf("[screen-live] bridge: dropped %v (queue full)", m["t"])
			}
			return
		}
		select {
		case out <- m:
		case <-a.ctx.Done():
		}
	})
	go func() {
		for {
			select {
			case <-a.ctx.Done():
				b.closeAll()
				return
			case m := <-out:
				_ = h.SlSendRtc(a.ctx, m)
			}
		}
	}()
	ins := make(chan json.RawMessage, 1024)
	go func() {
		for {
			select {
			case <-a.ctx.Done():
				return
			case m := <-ins:
				start := time.Now()
				b.in(m)
				if d := time.Since(start); d > slVDSlow {
					log.Printf("[screen-live] bridge: a %s message held the read loop %s", slRtcType(m), slDur(d))
				}
			}
		}
	}()
	h.SlRtcCodecs = slRtcCodecs
	h.SlRtcVirtualDisplay = herdr.SlVirtualDisplaysAvailable
	h.SlOnRtc = func(m json.RawMessage) {
		if m == nil {
			// The socket went: every session ends, ahead of anything queued.
			b.closeAll()
		}
		if slRtcFast(m) {
			b.in(m)
			return
		}
		select {
		case ins <- m:
		case <-a.ctx.Done():
		}
	}
}
