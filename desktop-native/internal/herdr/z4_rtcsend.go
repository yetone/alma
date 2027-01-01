//go:build !js

package herdr

// The sending side of the phone's live-browser video, for the native app:
// electron/iab-rtc-bridge.ts with pion in place of a hidden Chromium page.
// One Z4RTCSend is one peer connection: an H.264 offer (High before Main
// before Baseline, as far as the OS encoder goes; Constrained High is
// offered as 640c1f directly, the profile the phone's hardware decoder
// advertises), an ordered 'input' data channel, the picture encoded with
// the OS's encoder (z4_h264enc*.go) at its own size, send-side bandwidth
// estimation (GCC over transport-cc, with libwebrtc's pacing and probing)
// driving the encoder's bitrate from Chromium's 300 kbit/s up to 8 Mbit/s, key frames on PLI/FIR, and the bridge's key-frame refresh once
// the estimate has grown well past what the last key frame was made at.

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/cc"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	xdraw "golang.org/x/image/draw"
)

const (
	z4RTCMaxBitrate   = 8_000_000       // sendEncodings maxBitrate
	z4RTCStartBitrate = 300_000         // Chromium's default start (the bridge passes none)
	z4RTCMinBitrate   = 30_000          // and its default minimum
	z4RTCStatsEvery   = 2 * time.Second // STATS_INTERVAL_MS
	z4RTCRefreshGrow  = 1.8             // REFRESH_GROWTH
	z4RTCRefreshGap   = 2500 * time.Millisecond
	z4RTCRefreshMax   = 5
	z4RTCMaxW         = 2560 // past this the picture is scaled down to fit
	z4RTCMaxH         = 1600
	z4RTCFallbackW    = 1920 // and to this when the encoder refuses a size
	z4RTCFallbackH    = 1080
	z4RTCRedo         = 150 * time.Millisecond // a dropped picture goes again after
	// z4RTCBacklogSkip: while the pacer still holds more than this of what
	// was sent, the next picture waits instead of joining the queue, and
	// whichever is newest when it drains goes (libwebrtc's encoder
	// pushback). A remote screen shows the latest picture late at most by
	// one frame's sending, never a growing queue of stale ones.
	z4RTCBacklogSkip = 50 * time.Millisecond
	z4RTCFPS         = 30 // sendEncodings maxFramerate 30
	z4RTCMaxFPS      = 120
	// z4RTCCeiling is GCC's own cap: a viewer may raise its preset's
	// bitrate while the session runs, up to this.
	z4RTCCeiling = 50_000_000

	// Refining a still picture (Airhand's pipeline.rs): a big change (a
	// window switch, a scroll) gets about one frame's worth of bits, so its
	// text is soft, and a capture that only delivers changes would leave
	// it so. Once the picture has held still z4RefineAfter, the last frame
	// is encoded again every z4RefineEvery: the encoder only adds the
	// residual, and the picture closes in on the source.
	//
	// The encoder adds it at its own pace, not per pass. After a picture
	// far over a frame's budget, VideoToolbox skips passes or puts out
	// ~120-byte ones until its rate control has paid the picture off (on
	// time stamps, not on passes), then adds a big step, then waits again:
	// a 1440p page at 1 Mbit/s (a relay link's estimate floor) gave
	// nothing for 4 s, and reached 38 dB PSNR from 23 dB in 12 s. Passes
	// a frame apart that stopped at the first small one (as they did)
	// stopped there: the phone kept the blurry picture for good (Discord:
	// Axel Burks). So refinement goes on while passes still add: it ends
	// once none has come out at z4RefineDoneBytes or more for twice the
	// time the biggest frame of the picture takes at the current rate
	// (z4RefineQuietMin..z4RefineQuietMax) and z4RefineIdle passes came
	// out (a skipped one says the encoder is still paying), and at most
	// z4RefineFor after the picture. A pass that adds nothing costs ~120
	// bytes.
	z4RefineAfter     = 200 * time.Millisecond
	z4RefineEvery     = 100 * time.Millisecond
	z4RefineFor       = 30 * time.Second
	z4RefineDoneBytes = 512
	z4RefineQuietMin  = 250 * time.Millisecond
	z4RefineQuietMax  = 10 * time.Second
	z4RefineIdle      = 2
	// A pass that adds nothing (skipped, or under z4RefineDoneBytes) puts
	// the next one off twice as long, up to z4RefineEvery<<z4RefineDryMax
	// (1.6 s): the encoder still paying a big picture off pays it on time
	// stamps, not on passes, so passes ten a second for up to ten seconds
	// of quiet only cost the Mac (a still screen's stats said 8 fps). A
	// pass that adds brings them back to z4RefineEvery. A picture whose
	// passes kept adding past z4RefineMaxAdds is as sharp as it gets: the
	// rest is the source's own noise, and refinement ends.
	z4RefineDryMax  = 4
	z4RefineMaxAdds = 120
	// z4SmallChange: a captured picture that changed in less than this
	// share of it (Z4NativeFrame ChangedShare: a caret's blink, a spinner,
	// a clock's tick, a progress bar) goes at most every z4SmallGap, not
	// at the preset's rate, and starts no refinement of its own (one that
	// small comes out whole in a frame's budget). Within z4SmallInputGrace
	// of the phone's input it goes at full rate: the pointer, caret and
	// echo the phone's user is waiting for.
	z4SmallChange     = 0.01
	z4SmallGap        = 250 * time.Millisecond
	z4SmallInputGrace = 1500 * time.Millisecond
	// Encoder self-healing thresholds: a VideoToolbox session invalidated by
	// sleep or display reconfiguration is recreated immediately; repeated
	// failures drop the video session so the server falls back to JPEG and
	// rebuilds a fresh peer connection.
	z4EncodeFailLimit = 3
	z4NilOutReset     = 8
	z4NilOutFailLimit = 20
)

// Z4RTCHandlers are told what the peer connection does (iab-rtc-bridge.ts
// SessionHandlers).
type Z4RTCHandlers struct {
	Offer func(sdp string)
	ICE   func(candidate webrtc.ICECandidateInit)
	State func(state string)
	Input func(text string)
	Log   func(msg string)
	// Stats gets the live numbers every z4RTCStatsEvery while connected
	// (the bridge's {t:'stats', live}); nil for none.
	Stats func(Z4RTCLive)
	// Refresh is told when the capture should hand a new picture (nil for
	// none): one came out all black (z4BlankHold), or the phone clicked or
	// typed and no new picture followed (z4InputWatch).
	Refresh func()
	// TooBig is told that the encoder refused a native picture's size
	// (an AMD card's VideoToolbox makes no 1806×3840 for a tall phone
	// display): the capture should hand pictures at most long px a side
	// from now on. Pictures bigger than that are dropped meanwhile. Nil:
	// the refusal is only logged.
	TooBig func(long int)
}

// Z4RTCOptions are one session's limits (the bridge's create message);
// zero values are the defaults above.
type Z4RTCOptions struct {
	MaxBitrate, StartBitrate, MinBitrate int
	// MaxW×MaxH is the box the picture is scaled down into.
	MaxW, MaxH int
	// Audio adds a sendonly stereo Opus track (SendAudio feeds it).
	Audio bool
	// FPS caps the frame rate (z4RTCFPS when 0).
	FPS int
	// HEVC444 offers H.265 from 4:4:4 pictures only (a Mac viewer asked
	// for it, and Z4HEVC444Available): sharp coloured text at the
	// bitrate H.264 4:2:0 needs for blurred one.
	HEVC444 bool
	// Align16 encodes at sizes that are multiples of 16 (the picture is
	// scaled a few pixels to fit). The sidebar browser's page comes at any
	// width, and some Android phones' hardware H.264 decoders turn a width
	// that is not a multiple of 16 into horizontal stripes (Discord:
	// tangcuyu); a screen's sizes are standard and stay as they are.
	Align16 bool
}

// Z4RTCLimits are the limits a viewer may change while the session runs
// (its quality preset, its window's size, a session gone to the
// background); zero leaves one as it is.
type Z4RTCLimits struct {
	MaxBitrate int
	MaxW, MaxH int
	FPS        int
}

// Z4RTCLive is the bridge's live stats message (RtcLiveStats).
type Z4RTCLive struct {
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	FPS        int    `json:"fps"`
	Kbps       int    `json:"kbps"`
	TargetKbps int    `json:"targetKbps"`
	QP         int    `json:"qp"`
	RTTMs      int    `json:"rttMs"`
	Codec      string `json:"codec"`
	Profile    string `json:"profile"`
	Encoder    string `json:"encoder"`
	Path       string `json:"path"`
	Limit      string `json:"limit"`
	Refreshes  int    `json:"refreshes"`
	// The bridge's capture watchdog (app/sl_rtcbridge.go): how long ago
	// the capture last handed a picture (-1: no capture of its own), and
	// how often it was started again because it had stopped.
	CaptureAgeMs    int `json:"captureAgeMs,omitempty"`
	CaptureRestarts int `json:"captureRestarts,omitempty"`
	// Frames is the session's video frames sent so far: a viewer that
	// sees it climb while its own picture stands still is frozen.
	Frames int `json:"frames"`
}

// Z4NativeFrame is a picture in the OS's own form (a captured
// CVPixelBuffer on macOS), handed to an encoder that takes it as is.
// Retain and Release count references; the sender holds one while it keeps
// the frame.
type Z4NativeFrame interface {
	Size() (w, h int)
	Retain()
	Release()
}

// z4Blanker is a native frame that can tell it is all black.
type z4Blanker interface{ Blank() bool }

// z4Changed is a native frame that can tell what share of it changed
// since the capture's last picture (0..1; below 0: not known).
type z4Changed interface{ ChangedShare() float64 }

// z4SmallFrame says f changed in less than z4SmallChange of it.
func z4SmallFrame(f Z4NativeFrame) bool {
	c, ok := f.(z4Changed)
	if !ok {
		return false
	}
	v := c.ChangedShare()
	return v >= 0 && v < z4SmallChange
}

// z4BlankHold is how long a black picture is held back, after a lit one
// (the phone keeps that) or as a session's first (the phone has none
// yet), while the capture makes a new one; black that lasts longer is the
// screen's own and goes out, a new frame or not.
const z4BlankHold = 1500 * time.Millisecond

// z4BlankRetry: once black has gone out, the capture is asked for a new
// picture again this long after, while nothing lit replaces it. A Mac
// unlocked from the phone reports so as the password is taken, while the
// lock screen is still fading out: the new session's capture handed black
// through the hold and the refresh, the desktop behind it then sat still
// and sent nothing, and the phone stayed black under its own pointer
// (Discord: jym, "输完密码就黑屏了").
var z4BlankRetry = []time.Duration{2 * time.Second, 5 * time.Second}

// z4InputWatch: a click, key or scroll from the phone that no new picture
// follows within this long has the capture make one, as a zoom does — a
// still headless Mac's capture handed nothing after a tap, the phone
// showing the old picture until zoomed (Discord: Been).
const z4InputWatch = 400 * time.Millisecond

// z4NativeEncoder is an encoder that takes native frames of its size.
type z4NativeEncoder interface {
	EncodeNative(f Z4NativeFrame, ts time.Duration, key bool) error
}

// Z4MotionChannelID is the negotiated id of the pointer-move channel the
// phone opens next to 'input' (ScreenLiveModel's motion channel).
const Z4MotionChannelID = 100

// z4OpusPT is the Opus payload type offered (Chromium's).
const z4OpusPT = 111

// Z4RTCSend is one video session.
type Z4RTCSend struct {
	h         Z4RTCHandlers
	pc        *webrtc.PeerConnection
	cancelNet func()
	opts      Z4RTCOptions
	track     *z4BoundTrack
	audio     *webrtc.TrackLocalStaticSample // nil without sound
	audioTx   *webrtc.RTPSender
	// audioOff: the phone's answer declined the sound (mu).
	audioOff bool
	// early: the phone's candidates that came before its answer (iceMu);
	// answered: the answer is set and candidates go straight in.
	iceMu    sync.Mutex
	early    []webrtc.ICECandidateInit
	answered bool
	sender   *webrtc.RTPSender
	profile  string // what the encoder would make before negotiation

	encMu          sync.Mutex // held while the encoder is used outside mu
	mu             sync.Mutex
	closed         bool
	connected      bool
	bwe            cc.BandwidthEstimator
	img            *image.RGBA // the latest picture (kept for key frames)
	nat            Z4NativeFrame
	dirty          bool
	key            bool
	wake           chan struct{}
	enc            Z4H264
	encW           int
	encH           int
	encProf        string
	small          bool // the encoder refused the full size
	resetEnc       bool // recreate the encoder before the next encode
	encodeFails    int
	nilFails       int
	failedReported bool
	// natLong: the encoder refused a native picture's size, and TooBig
	// asked the capture for at most this many px a side (encMu).
	natLong   int
	lastKey   bool // the picture being encoded was to be a key frame
	bitrate   int
	keyRate   int
	keyAt     time.Time
	refreshes int
	// lit: the last native picture sent was not all black; shown: one was
	// sent at all; blankAt: when the black ones being held back began
	// (encMu).
	lit     bool
	shown   bool
	blankAt time.Time
	// blankGen counts the times black went out after a hold, so a retry
	// (z4BlankRetry) left from an earlier one asks nothing (encMu).
	blankGen int
	// natSeq counts the native pictures handed in; inputWait: a watch for
	// one after the phone's input is pending (mu).
	natSeq    int
	inputWait bool
	// fresh: the pending picture is a new capture (not a key frame or a
	// redo of the same one); refineAt: when the still picture is encoded
	// again next; refineEnd: when that stops at the latest (zero: none);
	// refineGain: when the picture or the last pass that added came
	// out; refineBig: the biggest frame of the picture so far, in bytes;
	// refineIdle: passes that came out since, adding nothing.
	fresh      bool
	refineAt   time.Time
	refineEnd  time.Time
	refineGain time.Time
	refineBig  int
	refineIdle int
	refineFor  time.Duration // z4RefineFor, unless a test sets it
	refineWait bool
	// refineDry: passes in a row that added nothing (skipped ones too),
	// which put the next one off (z4RefineDryMax); refineAdds: passes of
	// the picture that added (z4RefineMaxAdds).
	refineDry  int
	refineAdds int
	// refining: the picture in the encoder is a refinement (mu).
	refining bool
	// tiny: the pending picture (and any it replaced before it was
	// encoded) is a small change (z4SmallChange); encSmall: the picture
	// in the encoder is one. inputAt: the phone's last input (mu).
	tiny     bool
	encSmall bool
	inputAt  time.Time
	// hidden: nobody sees the picture (the viewer's app or window went to
	// the background, SetViewerHidden): no refinement (mu).
	hidden  bool
	started time.Time
	encAt   time.Time // when the last picture went to the encoder
	gapWait bool      // a wake-up after the frame gap is pending
	frames  int
	bytes   int
	statAt  time.Time // the last stats message: when, and the counts then
	statFr  int
	statBy  int
}

var (
	z4ProfOnce sync.Once
	z4Profs    []string
)

// Z4RTCAvailable says whether this machine can encode the video
// (iabRtcBridge.available).
func Z4RTCAvailable() bool {
	z4ProfOnce.Do(func() { z4Profs = Z4H264Profiles() })
	return len(z4Profs) > 0
}

// z4RTCCodecs are the H.264 formats offered, best first.
var z4RTCCodecs = []struct {
	profile string
	fmtp    string
	pt      webrtc.PayloadType
}{
	{"high", "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=640c1f", 102},
	{"main", "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=4d001f", 104},
	{"baseline", "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f", 106},
}

// z4HEVC444Fmtp is the H.265 format offered for 4:4:4 (RExt, profile-id 4).
const z4HEVC444Fmtp = "level-id=180;profile-id=4;tier-flag=0;tx-mode=SRST"

// z4HEVC444PT is its payload type.
const z4HEVC444PT webrtc.PayloadType = 116

// z4ProfileOf is the encoder profile for a negotiated fmtp line.
func z4ProfileOf(fmtp string) string {
	f := strings.ToLower(fmtp)
	if strings.Contains(f, "profile-id=4") && !strings.Contains(f, "profile-level-id") {
		return z4ProfHEVC444
	}
	if i := strings.Index(f, "profile-level-id="); i >= 0 && len(f) >= i+19 {
		switch f[i+17 : i+19] {
		case "64":
			return "high"
		case "4d":
			return "main"
		}
	}
	return "baseline"
}

// z4BoundTrack records which H.264 format the answer bound the track to,
// and packetizes the access units itself: pion's TrackLocalStaticSample
// stamps a sample with the sum of the durations given before it, and a
// sample's duration is only known once the next one comes, so every frame
// went out with the previous one's time. A screen that holds still and then
// moves sent a picture a second late by its own clock and the next one a
// second early, the phone's jitter buffer took that for a network a second
// jittery and held the picture back by hundreds of milliseconds until it
// calmed down again (z4_rtcts_test.go). Here a frame's RTP time is when it
// went, so the stamps space the frames as they were sent.
type z4BoundTrack struct {
	*webrtc.TrackLocalStaticRTP
	mu   sync.Mutex
	fmtp string
	pk   rtp.Packetizer
	// The RTP clock: when the first frame went, and the samples the
	// packetizer has been moved on since.
	t0  time.Time
	adv uint64
	// playout: the playout-delay extension's id (0: not negotiated).
	playout uint8
}

// z4PlayoutDelayURI asks the phone's jitter buffer to hold a picture no
// longer than z4PlayoutMax (libwebrtc's low-latency renderer): a remote
// screen that is driven by hand shows what is there now, not a smoothed
// picture of a moment ago.
const (
	z4PlayoutDelayURI = "http://www.webrtc.org/experiments/rtp-hdrext/playout-delay"
	z4PlayoutMax      = 100 * time.Millisecond
	z4RTPMTU          = 1200 // pion's outboundMTU
)

func (t *z4BoundTrack) Bind(c webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	p, err := t.TrackLocalStaticRTP.Bind(c)
	if err != nil {
		return p, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.fmtp = p.SDPFmtpLine
	for _, e := range c.HeaderExtensions() {
		if e.URI == z4PlayoutDelayURI {
			t.playout = uint8(e.ID) //nolint:gosec
		}
	}
	if t.pk == nil {
		var pl rtp.Payloader = &codecs.H264Payloader{}
		if strings.EqualFold(p.MimeType, webrtc.MimeTypeH265) {
			pl = &codecs.H265Payloader{}
		}
		t.pk = rtp.NewPacketizerWithOptions(z4RTPMTU, pl, rtp.NewRandomSequencer(), p.ClockRate)
	}
	return p, nil
}

func (t *z4BoundTrack) bound() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.fmtp
}

// writeAU sends one access unit stamped with at (90 kHz from the first).
func (t *z4BoundTrack) writeAU(au []byte, at time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock() // held while writing: the packets go in order
	if t.pk == nil {
		return nil
	}
	if t.t0.IsZero() {
		t.t0 = at
	}
	if d := at.Sub(t.t0); d > 0 {
		if want := uint64(d) * 90 / uint64(time.Millisecond); want > t.adv {
			t.pk.SkipSamples(uint32(want - t.adv)) //nolint:gosec // wraps like the RTP clock
			t.adv = want
		}
	}
	pkts := t.pk.Packetize(au, 0)
	var ext []byte
	if t.playout != 0 && len(pkts) > 0 {
		ext, _ = (&rtp.PlayoutDelayExtension{MinDelay: 0, MaxDelay: uint16(z4PlayoutMax / (10 * time.Millisecond))}).Marshal()
	}
	var first error
	for _, p := range pkts {
		if ext != nil {
			_ = p.SetExtension(t.playout, ext)
		}
		if err := t.TrackLocalStaticRTP.WriteRTP(p); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Z4NewRTCSend makes the peer connection and sends its offer through h.
// iceServers is the wire list ([{urls, username?, credential?}]).
func Z4NewRTCSend(iceServers any, relayOnly bool, h Z4RTCHandlers) (*Z4RTCSend, error) {
	return Z4NewRTCSendWith(iceServers, relayOnly, Z4RTCOptions{}, h)
}

// Z4NewRTCSendWith is Z4NewRTCSend with the session's own limits.
func Z4NewRTCSendWith(iceServers any, relayOnly bool, o Z4RTCOptions, h Z4RTCHandlers) (*Z4RTCSend, error) {
	o = z4RTCDefaults(o)
	if !Z4RTCAvailable() {
		return nil, errors.New("no H.264 encoder")
	}
	have := map[string]bool{}
	for _, p := range z4Profs {
		have[p] = true
	}
	me := &webrtc.MediaEngine{}
	fb := []webrtc.RTCPFeedback{{Type: "goog-remb"}, {Type: "transport-cc"}, {Type: "ccm", Parameter: "fir"}, {Type: "nack"}, {Type: "nack", Parameter: "pli"}}
	best, mime := "", webrtc.MimeTypeH264
	if o.HEVC444 && Z4HEVC444Available() {
		best, mime = z4HEVC444Fmtp, webrtc.MimeTypeH265
		if err := me.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH265, ClockRate: 90000, SDPFmtpLine: z4HEVC444Fmtp, RTCPFeedback: fb},
			PayloadType:        z4HEVC444PT,
		}, webrtc.RTPCodecTypeVideo); err != nil {
			return nil, err
		}
	}
	for _, c := range z4RTCCodecs {
		if !have[c.profile] {
			continue
		}
		if best == "" {
			best = c.fmtp
		}
		if err := me.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: c.fmtp, RTCPFeedback: fb},
			PayloadType:        c.pt,
		}, webrtc.RTPCodecTypeVideo); err != nil {
			return nil, err
		}
	}
	ir := &interceptor.Registry{}
	ccf, err := cc.NewInterceptor(func() (cc.BandwidthEstimator, error) {
		// GCC with libwebrtc's pacing and probing (z4_rtcprobe.go).
		return newZ4BWE(o.StartBitrate, o.MinBitrate, o.MaxBitrate)
	})
	if err != nil {
		return nil, err
	}
	if o.Audio {
		if err := me.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2, SDPFmtpLine: "minptime=10;useinbandfec=1", RTCPFeedback: []webrtc.RTCPFeedback{{Type: "transport-cc"}}},
			PayloadType:        z4OpusPT,
		}, webrtc.RTPCodecTypeAudio); err != nil {
			return nil, err
		}
	}
	s := &Z4RTCSend{h: h, opts: o, wake: make(chan struct{}, 1), bitrate: o.StartBitrate, profile: z4ProfileOf(best)}
	bweCh := make(chan cc.BandwidthEstimator, 1)
	ccf.OnNewPeerConnection(func(_ string, e cc.BandwidthEstimator) {
		select {
		case bweCh <- e:
		default:
		}
	})
	ir.Add(ccf)
	// The phone's jitter buffer holds a picture no longer than z4PlayoutMax.
	if err := me.RegisterHeaderExtension(webrtc.RTPHeaderExtensionCapability{URI: z4PlayoutDelayURI}, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, err
	}
	if err := webrtc.ConfigureTWCCHeaderExtensionSender(me, ir); err != nil {
		return nil, err
	}
	if err := webrtc.RegisterDefaultInterceptors(me, ir); err != nil {
		return nil, err
	}
	cfg := webrtc.Configuration{ICEServers: rtcIceServers(iceServers), BundlePolicy: webrtc.BundlePolicyMaxBundle}
	if relayOnly {
		cfg.ICETransportPolicy = webrtc.ICETransportPolicyRelay
	}
	se := rtcSettings(relayOnly)
	rn, cancelNet := newRTCCancelNet()
	if rn != nil {
		se.SetNet(rn)
	}
	pc, err := webrtc.NewAPI(webrtc.WithMediaEngine(me), webrtc.WithInterceptorRegistry(ir), webrtc.WithSettingEngine(se)).NewPeerConnection(cfg)
	if err != nil {
		cancelNet()
		return nil, err
	}
	s.pc = pc
	s.cancelNet = cancelNet
	select {
	case s.bwe = <-bweCh:
	default:
	}
	fail := func(err error) (*Z4RTCSend, error) {
		cancelNet()
		go func() { _ = pc.Close() }()
		return nil, err
	}
	inner, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: mime, ClockRate: 90000, SDPFmtpLine: best}, "video", "iab")
	if err != nil {
		return fail(err)
	}
	s.track = &z4BoundTrack{TrackLocalStaticRTP: inner}
	tr, err := pc.AddTransceiverFromTrack(s.track, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly})
	if err != nil {
		return fail(err)
	}
	s.sender = tr.Sender()
	if o.Audio {
		// A stream of its own: in the picture's stream the phone would hold
		// every frame back to line it up with the sound's jitter buffer.
		at, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "audio", "iab-audio")
		if err != nil {
			return fail(err)
		}
		atr, err := pc.AddTransceiverFromTrack(at, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly})
		if err != nil {
			return fail(err)
		}
		s.audio, s.audioTx = at, atr.Sender()
		go func() { // drain the audio sender's RTCP so its interceptors run
			for {
				if _, _, err := atr.Sender().ReadRTCP(); err != nil {
					return
				}
			}
		}()
	}
	ordered := true
	dc, err := pc.CreateDataChannel("input", &webrtc.DataChannelInit{Ordered: &ordered})
	if err != nil {
		return fail(err)
	}
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		if h.Input != nil {
			h.Input(string(m.Data))
		}
		s.noteInput()
		s.watchInput()
	})
	// The pointer's moves have a channel of their own (UU Remote's split):
	// unordered and never resent, so one lost packet on the Wi-Fi holds up
	// nothing and a resent old position never arrives after a newer one;
	// the clicks, keys and scrolls stay on 'input'. Negotiated at a fixed
	// id, so a phone that does not open it never sees it (it would take any
	// channel the Mac announces for its 'input').
	unordered, never, neg, mid := false, uint16(0), true, uint16(Z4MotionChannelID)
	mc, err := pc.CreateDataChannel("motion", &webrtc.DataChannelInit{Ordered: &unordered, MaxRetransmits: &never, Negotiated: &neg, ID: &mid})
	if err != nil {
		return fail(err)
	}
	mc.OnMessage(func(m webrtc.DataChannelMessage) {
		if h.Input != nil {
			h.Input(string(m.Data))
		}
		s.noteInput()
	})
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c != nil && h.ICE != nil {
			h.ICE(c.ToJSON())
		}
	})
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		up := st == webrtc.PeerConnectionStateConnected
		s.connected = up
		if up {
			// A connected track gets a key frame of what is there now.
			s.key = true
			s.dirty = s.has()
			if s.started.IsZero() {
				s.started = time.Now()
			}
		}
		s.mu.Unlock()
		if up {
			s.poke()
		}
		if h.State != nil {
			h.State(st.String())
		}
	})
	pc.OnICEConnectionStateChange(func(st webrtc.ICEConnectionState) {
		if st == webrtc.ICEConnectionStateFailed && h.State != nil {
			h.State("failed")
		}
	})
	if s.bwe != nil {
		if b, ok := s.bwe.(*z4BWE); ok {
			b.log = s.log
		}
		s.bwe.OnTargetBitrateChange(func(bps int) { s.setRate(bps) })
	}
	go s.rtcp()
	go s.loop()
	offer, err := pc.CreateOffer(nil)
	if err == nil {
		err = pc.SetLocalDescription(offer)
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	if h.Offer != nil {
		h.Offer(pc.LocalDescription().SDP)
	}
	return s, nil
}

func (s *Z4RTCSend) log(msg string) {
	if s.h.Log != nil {
		s.h.Log(msg)
	}
}

// Answer takes the phone's answer (with the bridge's Opus munge: stereo at
// up to 128 kbit/s, which the phone's answer does not ask for itself).
func (s *Z4RTCSend) Answer(sdp string) {
	if s.audio != nil {
		if !z4AnswerTakesOpus(sdp) {
			// A phone that declines the sound still gets the picture
			// (pion would refuse the whole answer for the track).
			if err := s.pc.RemoveTrack(s.audioTx); err != nil {
				s.log("audio: " + err.Error())
			}
			s.mu.Lock()
			s.audioOff = true
			s.mu.Unlock()
		}
		sdp = Z4MungeOpus(sdp)
	}
	s.iceMu.Lock()
	defer s.iceMu.Unlock()
	if err := s.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sdp}); err != nil {
		s.log("answer: " + err.Error())
		return
	}
	s.answered = true
	for _, c := range s.early {
		if err := s.pc.AddICECandidate(c); err != nil {
			s.log("ice: " + err.Error())
		}
	}
	s.early = nil
}

// AddICE takes one of the phone's candidates ({candidate, sdpMid, ...}).
// One that comes before the answer waits for it: pion refuses a candidate
// with no remote description, and Android's WebRTC hands its first
// candidates (the LAN ones) out before its answer is ready, so they were
// lost and a phone beside the Mac could only get through the relay
// (Discord: haohaolalahao).
func (s *Z4RTCSend) AddICE(v any) {
	b, _ := json.Marshal(v)
	var c webrtc.ICECandidateInit
	if json.Unmarshal(b, &c) != nil || c.Candidate == "" {
		return
	}
	s.iceMu.Lock()
	defer s.iceMu.Unlock()
	if !s.answered {
		if len(s.early) < 64 {
			s.early = append(s.early, c)
		}
		return
	}
	if err := s.pc.AddICECandidate(c); err != nil {
		s.log("ice: " + err.Error())
	}
}

// Frame queues a picture; the encoder takes the latest one.
func (s *Z4RTCSend) Frame(img image.Image) {
	rgba, ok := img.(*image.RGBA)
	if !ok || rgba.Rect.Min != (image.Point{}) {
		b := img.Bounds()
		rgba = image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		xdraw.Draw(rgba, rgba.Rect, img, b.Min, xdraw.Src)
	}
	s.mu.Lock()
	old := s.nat
	s.img, s.nat, s.dirty, s.fresh, s.tiny = rgba, nil, true, true, false
	s.mu.Unlock()
	if old != nil {
		old.Release()
	}
	s.poke()
}

// FrameNative queues a native picture (the sender retains it while it is
// the latest); it is encoded at its own size, which the capture fits
// into the session's box.
func (s *Z4RTCSend) FrameNative(f Z4NativeFrame) {
	small := z4SmallFrame(f)
	f.Retain()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		f.Release()
		return
	}
	old := s.nat
	// A picture replacing one not yet encoded carries that one's change
	// too: small only if both were.
	if s.fresh {
		small = small && s.tiny
	}
	s.img, s.nat, s.dirty, s.fresh, s.tiny = nil, f, true, true, small
	s.natSeq++
	s.mu.Unlock()
	if old != nil {
		old.Release()
	}
	s.poke()
}

// HasAudio says whether the session sends sound.
func (s *Z4RTCSend) HasAudio() bool { return s.audio != nil }

// SendAudio puts one Opus packet of dur on the audio track (no-op
// without one, or before the phone is connected).
func (s *Z4RTCSend) SendAudio(pkt []byte, dur time.Duration) {
	if s.audio == nil {
		return
	}
	s.mu.Lock()
	up := s.connected && !s.closed && !s.audioOff
	s.mu.Unlock()
	if up {
		_ = s.audio.WriteSample(media.Sample{Data: pkt, Duration: dur})
	}
}

// has says whether there is a picture to send (mu held).
func (s *Z4RTCSend) has() bool { return s.img != nil || s.nat != nil }

// Close ends the session.
func (s *Z4RTCSend) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	enc := s.enc
	s.enc = nil
	cancelNet := s.cancelNet
	s.cancelNet = nil
	if s.nat != nil {
		s.nat.Release()
		s.nat = nil
	}
	frames, bytes, started := s.frames, s.bytes, s.started
	refreshes := s.refreshes
	s.mu.Unlock()
	if cancelNet != nil {
		cancelNet()
	}
	s.poke()
	if enc != nil {
		s.encMu.Lock() // a frame being encoded finishes first
		enc.Close()
		s.encMu.Unlock()
	}
	if !started.IsZero() {
		secs := max(0.001, time.Since(started).Seconds())
		s.log(strings.Join([]string{
			"session: ", time.Since(started).Round(time.Second).String(), ", ",
			strconv.Itoa(frames), " frames, ", strconv.Itoa(int(float64(bytes) * 8 / secs / 1000)), " kbit/s, ",
			strconv.Itoa(refreshes), " refreshes",
		}, ""))
	}
	go func() { _ = s.pc.Close() }()
}

func (s *Z4RTCSend) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Z4RTCSend) setRate(bps int) {
	s.mu.Lock()
	bps = min(max(bps, min(s.opts.MinBitrate, s.opts.MaxBitrate)), s.opts.MaxBitrate)
	s.bitrate = bps
	s.mu.Unlock()
	s.encMu.Lock()
	defer s.encMu.Unlock()
	s.mu.Lock()
	enc := s.enc
	s.mu.Unlock()
	if enc != nil {
		enc.SetBitrate(bps)
	}
}

// gap is the least time between two encodes (mu held).
// refineOn is whether the still picture is still refined at now (mu
// held): within its window, and a pass added something lately, lately
// being twice what the picture's biggest frame takes at the current rate,
// or too few passes have come out since to tell.
func (s *Z4RTCSend) refineOn(now time.Time) bool {
	if s.hidden || s.refineEnd.IsZero() || !now.Before(s.refineEnd) || s.refineAdds >= z4RefineMaxAdds {
		return false
	}
	quiet := z4RefineQuietMax
	if s.bitrate > 0 {
		quiet = min(max(time.Duration(float64(2*8*s.refineBig)/float64(s.bitrate)*float64(time.Second)), z4RefineQuietMin), z4RefineQuietMax)
	}
	return now.Sub(s.refineGain) < quiet || s.refineIdle < z4RefineIdle
}

func (s *Z4RTCSend) gap() time.Duration {
	return time.Second / time.Duration(min(max(s.opts.FPS, 1), z4RTCMaxFPS))
}

// ForceKeyframe schedules an immediate IDR key frame and asks the capture for
// a fresh picture (e.g. when a phone returns from background or recreates its
// video surface).
func (s *Z4RTCSend) ForceKeyframe() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.key = true
	s.dirty = s.has()
	s.mu.Unlock()
	s.poke()
	s.refresh()
}

// Forget drops the held picture: the page it showed is no longer the one
// watched (the phone turned to another tab), so no refine pass, key frame
// or refresh may send it again; the next Frame, the new page's, goes out
// as a key frame.
func (s *Z4RTCSend) Forget() {
	s.mu.Lock()
	old := s.nat
	s.img, s.nat, s.dirty, s.fresh, s.tiny = nil, nil, false, false, false
	s.refineEnd = time.Time{}
	s.key = true
	s.mu.Unlock()
	if old != nil {
		old.Release()
	}
}

// dropEncoder closes the active encoder so the next frame creates a fresh one
// (encMu held).
func (s *Z4RTCSend) dropEncoder() {
	s.mu.Lock()
	enc := s.enc
	s.enc = nil
	s.encW, s.encH, s.encProf = 0, 0, ""
	s.mu.Unlock()
	if enc != nil {
		enc.Close()
	}
}

// reportFailed notifies the host once that this video session is unrecoverable
// so the server falls back to JPEG and rebuilds WebRTC cleanly.
func (s *Z4RTCSend) reportFailed(why string) {
	s.mu.Lock()
	if s.closed || s.failedReported {
		s.mu.Unlock()
		return
	}
	s.failedReported = true
	s.mu.Unlock()
	s.log(why)
	if s.h.State != nil {
		go s.h.State("failed")
	}
}

// frameGap is how long after the last frame the next may go (s.mu held),
// and whether it is a small change (z4SmallChange): the preset's gap, or
// z4SmallGap for a small change while the phone's user isn't at work.
func (s *Z4RTCSend) frameGap(refine bool, now time.Time) (small bool, gap time.Duration) {
	small = !refine && s.fresh && s.tiny && !s.key
	gap = s.gap()
	if small && now.Sub(s.inputAt) >= z4SmallInputGrace {
		gap = max(gap, z4SmallGap)
	}
	return small, gap
}

// planRefine books the frame about to be encoded (s.mu held): a pass
// puts the next off (longer after passes that added nothing); a new
// picture or a key frame starts refinement over, a small change leaves it
// as it is (running or done); nothing is refined for a hidden viewer.
func (s *Z4RTCSend) planRefine(now time.Time, refine, small, key bool) {
	if refine {
		every := z4RefineEvery << min(s.refineDry, z4RefineDryMax)
		s.refineAt = now.Add(max(s.gap(), every))
	} else if (s.fresh && !small) || key {
		window := s.refineFor
		if window <= 0 {
			window = z4RefineFor
		}
		s.refineAt, s.refineEnd = now.Add(z4RefineAfter), now.Add(window)
		s.refineGain, s.refineBig, s.refineIdle = now, 0, 0
		s.refineDry, s.refineAdds = 0, 0
	}
	if s.hidden {
		s.refineEnd = time.Time{}
	}
	s.refining = refine
	s.encSmall = small && !key
}

// noteOut books an encoded frame of n bytes for refinement (s.mu held).
func (s *Z4RTCSend) noteOut(n int, key bool, now time.Time) {
	switch {
	case !s.refining && s.encSmall && !key:
		// A small change: the refinement of the picture under it goes on
		// (or stays done) as it was.
	case !s.refining || key || n >= z4RefineDoneBytes:
		s.refineGain = now // the picture, or a pass that added
		s.refineBig = max(s.refineBig, n)
		s.refineIdle, s.refineDry = 0, 0
		if s.refining {
			s.refineAdds++
		}
	default:
		s.refineIdle++
		s.refineDry++
	}
}

// SetViewerHidden says whether anybody sees the picture: a viewer whose
// app or window went to the background gets its pictures (at the rate
// SetLimits gave) but no refinement of them; it asks for a key frame
// when it looks again (ForceKeyframe), which is refined as usual.
func (s *Z4RTCSend) SetViewerHidden(hidden bool) {
	s.mu.Lock()
	if s.closed || s.hidden == hidden {
		s.mu.Unlock()
		return
	}
	s.hidden = hidden
	if hidden {
		s.refineEnd = time.Time{}
	}
	s.mu.Unlock()
	s.poke()
}

// noteInput: the phone clicked, typed, scrolled or moved its pointer.
func (s *Z4RTCSend) noteInput() {
	s.mu.Lock()
	s.inputAt = time.Now()
	s.mu.Unlock()
}

// SetLimits changes the session's limits while it runs.
func (s *Z4RTCSend) SetLimits(l Z4RTCLimits) {
	s.mu.Lock()
	if l.FPS > 0 {
		s.opts.FPS = min(l.FPS, z4RTCMaxFPS)
	}
	if l.MaxW > 0 && l.MaxH > 0 {
		s.opts.MaxW, s.opts.MaxH = l.MaxW, l.MaxH
	}
	var est int
	if l.MaxBitrate > 0 {
		s.opts.MaxBitrate = min(l.MaxBitrate, z4RTCCeiling)
		s.opts.StartBitrate = min(s.opts.StartBitrate, s.opts.MaxBitrate)
	}
	est = s.bitrate
	// A new size or rate: the next picture starts the refinement over.
	s.dirty = s.has()
	s.mu.Unlock()
	if l.MaxBitrate > 0 {
		if b, ok := s.bwe.(*z4BWE); ok {
			b.setMax(min(l.MaxBitrate, z4RTCCeiling))
		}
		s.setRate(est)
	}
	s.poke()
}

// rtcp turns the phone's PLI/FIR into key frames.
func (s *Z4RTCSend) rtcp() {
	for {
		pkts, _, err := s.sender.ReadRTCP()
		if err != nil {
			return
		}
		for _, p := range pkts {
			switch p.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				s.mu.Lock()
				s.key = true
				s.dirty = s.has()
				s.mu.Unlock()
				s.poke()
			}
		}
	}
}

// loop encodes the latest picture whenever there is one, and every two
// seconds weighs a sharper key frame (iab-rtc-bridge.ts maybeRefresh).
func (s *Z4RTCSend) loop() {
	stats := time.NewTicker(z4RTCStatsEvery)
	defer stats.Stop()
	for {
		select {
		case <-s.wake:
		case <-stats.C:
			s.maybeRefresh()
			s.sendStats()
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		if !s.connected || !s.has() {
			s.mu.Unlock()
			continue
		}
		refine := false
		if !s.dirty {
			// Nothing new: refine the still picture when it is due.
			if !s.refineOn(time.Now()) {
				s.refineEnd = time.Time{}
				s.mu.Unlock()
				continue
			}
			if wait := time.Until(s.refineAt); wait > 0 {
				s.wakeAfter(&s.refineWait, wait)
				s.mu.Unlock()
				continue
			}
			refine = true
		}
		// At most maxFramerate: a picture that comes sooner waits (the
		// latest one wins) until the gap is up. A small change waits
		// z4SmallGap, unless the phone's user is at work.
		small, gap := s.frameGap(refine, time.Now())
		if wait := gap - time.Since(s.encAt); !s.encAt.IsZero() && wait > 0 {
			s.wakeAfter(&s.gapWait, wait)
			s.mu.Unlock()
			continue
		}
		// The pacer still busy with earlier frames: this one waits (a key
		// frame doesn't, since the phone is stuck until it has one).
		if b, ok := s.bwe.(*z4BWE); ok && !s.key {
			if d := b.pacer.backlog(); d > z4RTCBacklogSkip {
				s.wakeAfter(&s.gapWait, d-z4RTCBacklogSkip+time.Millisecond)
				s.mu.Unlock()
				continue
			}
		}
		img, nat, key := s.img, s.nat, s.key
		if nat != nil {
			nat.Retain() // a newer frame may replace it while it is encoded
		}
		resetEnc := s.resetEnc
		s.resetEnc = false
		if resetEnc {
			key = true
		}
		s.planRefine(time.Now(), refine, small, key)
		if !s.refineEnd.IsZero() {
			s.wakeAfter(&s.refineWait, time.Until(s.refineAt))
		}
		s.dirty, s.key, s.fresh = false, false, false
		s.encAt = time.Now()
		s.lastKey = key
		s.mu.Unlock()
		s.encMu.Lock()
		if resetEnc {
			s.dropEncoder()
		}
		var err error
		if nat != nil {
			err = s.encodeNative(nat, key)
			nat.Release()
		} else {
			err = s.encode(img, key)
		}
		if err != nil {
			s.dropEncoder()
		}
		s.encMu.Unlock()
		if err != nil {
			s.mu.Lock()
			closed := s.closed // closing closes the encoder under it
			var fails int
			if !closed {
				s.encodeFails++
				fails = s.encodeFails
			}
			s.mu.Unlock()
			if !closed {
				if fails >= z4EncodeFailLimit {
					s.reportFailed(fmt.Sprintf("encode failed %d times in a row (%v): dropping video", fails, err))
				} else {
					s.log("encode: " + err.Error() + "; recreating encoder")
					time.AfterFunc(z4RTCRedo, func() {
						s.mu.Lock()
						if !s.closed && s.has() {
							s.dirty = true
							s.key = true
						}
						s.mu.Unlock()
						s.poke()
					})
				}
			}
		}
	}
}

// wakeAfter pokes the loop after d unless a wake-up of this kind is
// already pending (mu held).
func (s *Z4RTCSend) wakeAfter(pending *bool, d time.Duration) {
	if *pending {
		return
	}
	*pending = true
	time.AfterFunc(max(d, time.Millisecond), func() {
		s.mu.Lock()
		*pending = false
		s.mu.Unlock()
		s.poke()
	})
}

func (s *Z4RTCSend) maybeRefresh() {
	if s.bwe == nil {
		return
	}
	target := s.bwe.GetTargetBitrate()
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.connected || target <= 0 {
		return
	}
	if s.keyRate == 0 {
		s.keyRate, s.keyAt = target, now
		return
	}
	if s.refreshes >= z4RTCRefreshMax || float64(target) < float64(s.keyRate)*z4RTCRefreshGrow || now.Sub(s.keyAt) < z4RTCRefreshGap {
		return
	}
	s.keyRate, s.keyAt = target, now
	s.refreshes++
	s.key = true
	s.dirty = s.has()
	if s.dirty {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// z4Fit is the even size img is encoded at (within mw×mh).
func z4Fit(w, h, mw, mh int) (int, int) {
	sc := min(1.0, float64(mw)/float64(w), float64(mh)/float64(h))
	return max(2, int(float64(w)*sc)&^1), max(2, int(float64(h)*sc)&^1)
}

// z4ShrinkTo is the longest side to ask of a capture whose pictures,
// longest side n, the encoder refused; 0 when it is small already.
func z4ShrinkTo(n int) int {
	for _, l := range []int{1920, 1280} {
		if n > l {
			return l
		}
	}
	return 0
}

// z4Align16 is n rounded down to a multiple of 16 (16 at least).
func z4Align16(n int) int {
	return max(16, n&^15)
}

func (s *Z4RTCSend) encode(img *image.RGBA, key bool) error {
	b := img.Bounds()
	if b.Dx() < 2 || b.Dy() < 2 {
		return nil
	}
	prof := s.profile
	if f := s.track.bound(); f != "" {
		prof = z4ProfileOf(f)
	}
	s.mu.Lock()
	mw, mh := s.opts.MaxW, s.opts.MaxH
	if s.small {
		mw, mh = z4RTCFallbackW, z4RTCFallbackH
	}
	w, h := z4Fit(b.Dx(), b.Dy(), mw, mh)
	align := s.opts.Align16
	s.mu.Unlock()
	if align {
		w, h = z4Align16(w), z4Align16(h)
	}
	enc, key, w, h, err := s.encoderFor(w, h, prof, key, func() (int, int) {
		fw, fh := z4Fit(b.Dx(), b.Dy(), z4RTCFallbackW, z4RTCFallbackH)
		if align {
			fw, fh = z4Align16(fw), z4Align16(fh)
		}
		return fw, fh
	})
	if enc == nil {
		return err
	}
	pic := img
	if w != b.Dx() || h != b.Dy() {
		pic = image.NewRGBA(image.Rect(0, 0, w, h))
		xdraw.ApproxBiLinear.Scale(pic, pic.Rect, img, b, xdraw.Src, nil)
	}
	return enc.Encode(pic, time.Since(s.startedAt()), key)
}

// encoderFor is the encoder for w×h of prof, made (or remade) as needed;
// key is true for a new one. small gives the fallback size for an encoder
// that refuses w×h (nil: no fallback). A nil encoder with a nil error
// means the session closed.
func (s *Z4RTCSend) encoderFor(w, h int, prof string, key bool, small func() (int, int)) (Z4H264, bool, int, int, error) {
	s.mu.Lock()
	enc := s.enc
	if enc != nil && (s.encProf != prof || s.encW != w || s.encH != h) {
		s.enc = nil
	} else {
		enc = nil
	}
	rate := s.bitrate
	s.mu.Unlock()
	if enc != nil {
		enc.Close()
	}
	s.mu.Lock()
	enc = s.enc
	s.mu.Unlock()
	if enc != nil {
		return enc, key, w, h, nil
	}
	key = true
	var err error
	if enc, err = Z4NewH264(w, h, prof, rate, s.out); err != nil {
		if small == nil {
			return nil, key, w, h, err
		}
		fw, fh := small()
		if fw == w && fh == h {
			return nil, key, w, h, err
		}
		// Too big for this encoder: stay at the smaller size from now on.
		w, h = fw, fh
		if enc, err = Z4NewH264(w, h, prof, rate, s.out); err != nil {
			return nil, key, w, h, err
		}
		s.mu.Lock()
		s.small = true
		s.mu.Unlock()
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		enc.Close()
		return nil, key, w, h, nil
	}
	s.enc, s.encW, s.encH, s.encProf = enc, w, h, prof
	s.mu.Unlock()
	return enc, key, w, h, nil
}

// encodeNative encodes a native frame at its own size.
func (s *Z4RTCSend) encodeNative(f Z4NativeFrame, key bool) error {
	w, h := f.Size()
	if w < 2 || h < 2 {
		return nil
	}
	prof := s.profile
	if fm := s.track.bound(); fm != "" {
		prof = z4ProfileOf(fm)
	}
	if s.natLong > 0 && max(w, h) > s.natLong {
		return nil // too big for the encoder: the capture is shrinking
	}
	enc, key, _, _, err := s.encoderFor(w&^1, h&^1, prof, key, nil)
	if enc == nil {
		if err != nil && s.h.TooBig != nil {
			if l := z4ShrinkTo(max(w, h)); l > 0 {
				// Asked once, not at every picture: an AMD Mac logged
				// -12902 a thousand times while the phone showed nothing
				// (Discord: fengweilin).
				s.natLong = l
				s.log(fmt.Sprintf("encode: the encoder refuses %d×%d (%v): asking the capture for %d px a side at most", w, h, err, l))
				go s.h.TooBig(l)
				return nil
			}
		}
		return err
	}
	ne, ok := enc.(z4NativeEncoder)
	rf, plain := f.(*Z4RGBAFrame)
	if !ok && !plain {
		return errors.New("this encoder takes no native frames")
	}
	if b, ok := f.(z4Blanker); ok {
		if !b.Blank() {
			s.lit, s.blankAt = true, time.Time{}
		} else if s.lit || !s.shown {
			// A still headless Mac's capture handed black pictures, the
			// phone black until a zoom made a new capture, and a new
			// session's first picture came out black (Discord: Been): hold
			// them back and have the capture make a new one.
			if s.blankAt.IsZero() {
				s.blankAt = time.Now()
				if s.shown {
					s.log("picture came out black after a lit one: asking the capture for a new one")
				} else {
					s.log("first picture came out black: asking the capture for a new one")
				}
				s.refresh()
				// Nothing may come to replace it: the hold ends anyway.
				at := s.blankAt
				time.AfterFunc(z4BlankHold+10*time.Millisecond, func() { s.holdOver(at) })
			}
			if time.Since(s.blankAt) < z4BlankHold {
				if key {
					// The key frame is still owed (a new phone, a PLI).
					s.mu.Lock()
					s.key = true
					s.mu.Unlock()
				}
				return nil
			}
			s.log("picture still black: sending it")
			s.lit, s.blankAt = false, time.Time{}
			s.blankGen++
			gen := s.blankGen
			for _, d := range z4BlankRetry {
				time.AfterFunc(d, func() { s.blankRetry(gen) })
			}
		}
	}
	s.shown = true
	if plain {
		// A plain picture (Windows' GDI grabs): every encoder takes RGBA.
		return enc.Encode(rf.Img, time.Since(s.startedAt()), key)
	}
	return ne.EncodeNative(f, time.Since(s.startedAt()), key)
}

// refresh has the capture make a new picture.
func (s *Z4RTCSend) refresh() {
	if s.h.Refresh != nil {
		go s.h.Refresh()
	}
}

// blankRetry asks the capture again for a picture if the black that went
// out as gen is still what the phone shows.
func (s *Z4RTCSend) blankRetry(gen int) {
	s.encMu.Lock()
	still := s.blankGen == gen && !s.lit
	s.encMu.Unlock()
	if !still {
		return
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return
	}
	s.log("picture still black: asking the capture again")
	s.refresh()
}

// holdOver sends the black picture held back since at if nothing has
// replaced it (a still screen hands no other).
func (s *Z4RTCSend) holdOver(at time.Time) {
	s.encMu.Lock()
	held := s.blankAt.Equal(at)
	s.encMu.Unlock()
	if !held {
		return
	}
	s.mu.Lock()
	if s.closed || !s.has() {
		s.mu.Unlock()
		return
	}
	s.dirty = true
	s.mu.Unlock()
	s.poke()
}

// watchInput: the phone clicked, typed or scrolled. A capture that hands
// no new picture within z4InputWatch is asked for one.
func (s *Z4RTCSend) watchInput() {
	s.mu.Lock()
	if s.closed || s.nat == nil || s.inputWait || s.h.Refresh == nil {
		s.mu.Unlock()
		return
	}
	s.inputWait = true
	seq := s.natSeq
	s.mu.Unlock()
	time.AfterFunc(z4InputWatch, func() {
		s.mu.Lock()
		s.inputWait = false
		stale := !s.closed && s.connected && s.nat != nil && s.natSeq == seq
		s.mu.Unlock()
		if stale {
			s.log("no new picture after the phone's input: asking the capture for one")
			s.refresh()
		}
	})
}

// sendStats tells Stats the last interval's numbers (iab-rtc-bridge.ts liveStats).
func (s *Z4RTCSend) sendStats() {
	if s.h.Stats == nil {
		return
	}
	now := time.Now()
	s.mu.Lock()
	if !s.connected || s.closed {
		s.mu.Unlock()
		return
	}
	at := s.statAt
	if at.IsZero() {
		at = s.started
	}
	dt := max(0.001, now.Sub(at).Seconds())
	live := Z4RTCLive{
		Width: s.encW, Height: s.encH,
		FPS:       int(float64(s.frames-s.statFr)/dt + 0.5),
		Kbps:      int(float64(s.bytes-s.statBy)*8/dt/1000 + 0.5),
		Codec:     z4CodecName(s.encProf),
		Profile:   z4ProfileHex(s.encProf),
		Encoder:   z4EncoderName,
		Refreshes: s.refreshes,
		Frames:    s.frames,
	}
	s.statAt, s.statFr, s.statBy = now, s.frames, s.bytes
	rate := s.bitrate
	s.mu.Unlock()
	if s.bwe != nil {
		rate = s.bwe.GetTargetBitrate()
	}
	live.TargetKbps = rate / 1000
	if rate <= s.opts.MinBitrate*11/10 {
		live.Limit = "bandwidth"
	}
	live.RTTMs, live.Path = z4PairStats(s.pc)
	s.h.Stats(live)
}

// z4ProfileHex is the profile-level-id the encoder's profile is sent as.
// z4CodecName is the stats' codec for an encoder profile.
func z4CodecName(prof string) string {
	if prof == z4ProfHEVC444 {
		return "H265"
	}
	return "H264"
}

func z4ProfileHex(prof string) string {
	switch prof {
	case "high":
		return "640c1f"
	case "main":
		return "4d001f"
	case "baseline":
		return "42e01f"
	}
	return ""
}

// z4PairStats is the selected candidate pair's round trip and path
// ("host->srflx", as the bridge says it).
func z4PairStats(pc *webrtc.PeerConnection) (int, string) {
	rep := pc.GetStats()
	for _, v := range rep {
		p, ok := v.(webrtc.ICECandidatePairStats)
		if !ok || p.State != webrtc.StatsICECandidatePairStateSucceeded || !p.Nominated {
			continue
		}
		path := "?->?"
		l, lok := rep[p.LocalCandidateID].(webrtc.ICECandidateStats)
		r, rok := rep[p.RemoteCandidateID].(webrtc.ICECandidateStats)
		if lok && rok {
			path = l.CandidateType.String() + "->" + r.CandidateType.String()
		}
		return int(p.CurrentRoundTripTime*1000 + 0.5), path
	}
	return 0, ""
}

// z4RTCDefaults fills the zero options in.
func z4RTCDefaults(o Z4RTCOptions) Z4RTCOptions {
	if o.MaxBitrate <= 0 {
		o.MaxBitrate = z4RTCMaxBitrate
	}
	if o.MinBitrate <= 0 {
		o.MinBitrate = z4RTCMinBitrate
	}
	if o.StartBitrate <= 0 {
		o.StartBitrate = z4RTCStartBitrate
	}
	o.MinBitrate = min(o.MinBitrate, o.MaxBitrate)
	o.StartBitrate = min(max(o.StartBitrate, o.MinBitrate), o.MaxBitrate)
	if o.MaxW <= 0 || o.MaxH <= 0 {
		o.MaxW, o.MaxH = z4RTCMaxW, z4RTCMaxH
	}
	if o.FPS <= 0 {
		o.FPS = z4RTCFPS
	}
	o.FPS = min(o.FPS, z4RTCMaxFPS)
	return o
}

// z4AnswerTakesOpus says whether an answer accepts an audio section with
// Opus in it.
func z4AnswerTakesOpus(sdp string) bool {
	audio := false
	for _, l := range strings.Split(strings.ReplaceAll(sdp, "\r\n", "\n"), "\n") {
		if rest, ok := strings.CutPrefix(l, "m="); ok {
			f := strings.Fields(rest)
			audio = len(f) > 1 && f[0] == "audio" && f[1] != "0"
			continue
		}
		if rest, ok := strings.CutPrefix(l, "a=rtpmap:"); ok && audio {
			if sp := strings.IndexByte(rest, ' '); sp > 0 && strings.HasPrefix(strings.ToLower(rest[sp+1:]), "opus/48000") {
				return true
			}
		}
	}
	return false
}

// Z4MungeOpus is the bridge's mungeOpus: the Opus payload's fmtp gets
// stereo=1;sprop-stereo=1;maxaveragebitrate=128000 (replacing what it had
// of those), or an fmtp line with them after its rtpmap.
func Z4MungeOpus(sdp string) string {
	nl := "\r\n"
	if !strings.Contains(sdp, "\r\n") {
		nl = "\n"
	}
	lines := strings.Split(sdp, nl)
	pt := ""
	for _, l := range lines {
		if rest, ok := strings.CutPrefix(l, "a=rtpmap:"); ok {
			if sp := strings.IndexByte(rest, ' '); sp > 0 && strings.HasPrefix(strings.ToLower(rest[sp+1:]), "opus/48000") {
				pt = rest[:sp]
				break
			}
		}
	}
	if pt == "" {
		return sdp
	}
	want := []string{"stereo=1", "sprop-stereo=1", "maxaveragebitrate=" + strconv.Itoa(SlOpusBitrate)}
	fmtp := "a=fmtp:" + pt + " "
	out := make([]string, 0, len(lines)+1)
	had := false
	for _, l := range lines {
		if strings.HasPrefix(l, fmtp) {
			had = true
			var keep []string
			for _, kv := range strings.Split(strings.TrimPrefix(l, fmtp), ";") {
				k, _, _ := strings.Cut(strings.TrimSpace(kv), "=")
				switch strings.ToLower(k) {
				case "stereo", "sprop-stereo", "maxaveragebitrate", "":
				default:
					keep = append(keep, strings.TrimSpace(kv))
				}
			}
			l = fmtp + strings.Join(append(keep, want...), ";")
		}
		out = append(out, l)
	}
	if !had {
		withFmtp := make([]string, 0, len(out)+1)
		for _, l := range out {
			withFmtp = append(withFmtp, l)
			if strings.HasPrefix(l, "a=rtpmap:"+pt+" ") {
				withFmtp = append(withFmtp, fmtp+strings.Join(want, ";"))
			}
		}
		out = withFmtp
	}
	return strings.Join(out, nl)
}

// out puts one access unit on the track, timed by when it came out.
func (s *Z4RTCSend) out(au []byte, key bool) {
	if au == nil {
		// The encoder's rate control skipped the picture: a page that then
		// holds still would never show it, so it goes again shortly. A
		// refinement pass needn't: the picture is up, and the next pass
		// comes anyway (a redo on top of it only resent the picture).
		s.mu.Lock()
		refining := s.refining
		if refining {
			s.refineDry++
		}
		var nilFails int
		if !refining && !s.closed {
			s.nilFails++
			nilFails = s.nilFails
			if nilFails >= z4NilOutReset && nilFails%z4NilOutReset == 0 {
				s.resetEnc = true
			}
		}
		s.mu.Unlock()
		if refining {
			return
		}
		if nilFails >= z4NilOutFailLimit {
			s.reportFailed(fmt.Sprintf("encoder produced no frames for %d consecutive attempts: dropping video", nilFails))
			return
		}
		time.AfterFunc(z4RTCRedo, func() {
			s.mu.Lock()
			if !s.closed && s.has() {
				s.dirty = true
				s.key = s.key || s.lastKey
			}
			s.mu.Unlock()
			s.poke()
		})
		return
	}
	if b, ok := s.bwe.(*z4BWE); ok {
		s.mu.Lock()
		refining := s.refining
		s.mu.Unlock()
		b.frame(len(au), key || z4IsIDR(au), refining) // a probe cluster when one is due
	}
	if err := s.track.writeAU(au, time.Now()); errors.Is(err, io.ErrClosedPipe) {
		s.reportFailed("video track closed: dropping video")
		return
	}
	s.mu.Lock()
	s.encodeFails = 0
	s.nilFails = 0
	s.noteOut(len(au), key, time.Now())
	s.frames++
	s.bytes += len(au)
	s.mu.Unlock()
}

func (s *Z4RTCSend) startedAt() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started.IsZero() {
		s.started = time.Now()
	}
	return s.started
}
