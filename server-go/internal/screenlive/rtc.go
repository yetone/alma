package screenlive

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/iabhost"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The video (screen-live.ts "---- WebRTC ----"): the native app's bridge
// (iab-rtc-bridge, iabhost here) encodes the display, or the window, or the
// pump's pictures handed to it, and the phone plays it over WebRTC. The
// JPEG pictures on the socket carry the picture until it connects and
// whenever it drops.

// rtcBridgeWait: how long a phone's rtc_start waits for the bridge to come up.
const rtcBridgeWait = 3 * time.Second

// rtcIceWait is how long the video waits for the relay's TURN servers. Most
// connections are direct and need none, and a relay that can't be reached
// took 8 s to say so, each time.
var rtcIceWait = 1500 * time.Millisecond

// fallbackIceServers: STUN only, when no TURN servers came.
func fallbackIceServers() []any {
	return []any{obj("urls", "stun:stun.cloudflare.com:3478")}
}

// RTCVideo is one session on the bridge (*iabhost.RTCSession).
type RTCVideo interface {
	Answer(sdp string)
	AddIce(candidate any)
	SendFrame(data string, width, height int)
	Update(l iabhost.RTCLimits)
	Close()
}

// RTCBridge is iabRtcBridge; a nil Create: no bridge (alma-server alone).
type RTCBridge struct {
	Available     func() bool
	WhenAvailable func(ctx context.Context, d time.Duration) bool
	// Codecs is videoCodecs (video/H265 when it encodes 4:4:4).
	Codecs func() []string
	// Motion: the bridge opens the 'motion' channel.
	Motion func() bool
	Create func(opts iabhost.RTCOptions, h iabhost.RTCHandlers) (RTCVideo, error)
}

func (b RTCBridge) available() bool { return b.Create != nil && b.Available != nil && b.Available() }

func (b RTCBridge) whenAvailable(ctx context.Context, d time.Duration) bool {
	return b.Create != nil && b.WhenAvailable != nil && b.WhenAvailable(ctx, d)
}

func (b RTCBridge) codecs() []string {
	if b.Codecs == nil {
		return nil
	}
	return b.Codecs()
}

func (b RTCBridge) motion() bool { return b.Motion != nil && b.Motion() }

// rtcStartArgs are rtc_start's, kept to start the video again.
type rtcStartArgs struct{ relayOnly, audio, hevc444 bool }

func intOf(v float64) *int {
	i := int(jsRound(v))
	return &i
}

// hasTurn: one of the servers is a TURN server.
func hasTurn(servers []any) bool {
	for _, sv := range servers {
		o, _ := jsonx.AsObject(sv)
		if o == nil {
			continue
		}
		urls := o.Val("urls")
		list, ok := urls.([]any)
		if !ok {
			list = []any{urls}
		}
		for _, u := range list {
			if us, ok := u.(string); ok && strings.HasPrefix(us, "turn") {
				return true
			}
		}
	}
	return false
}

// limitsLocked: the video's limits for what it shows now.
func (s *Session) limitsLocked() (VideoLimits, float64, float64) {
	w, h := s.videoSourceSize()
	return Limits(w, h, s.videoView, s.videoQuality, s.videoBackground), w, h
}

// refitVideoLocked: new limits for the running capture; resized, the
// window (or the display) changed shape and the capture hears its new size.
func (s *Session) refitVideoLocked(resized bool) {
	if s.rtc == nil {
		return
	}
	l, w, h := s.limitsLocked()
	lim := iabhost.RTCLimits{MaxWidth: intOf(l.Edge), MaxHeight: intOf(l.Edge), Fps: intOf(l.FPS), MaxBitrate: intOf(l.MaxBitrate)}
	// Pictures handed to the bridge: the pump sizes them; the encoder's
	// box goes too so 4K/HiDPI frames aren't downscaled to 2560x1600.
	if s.rtcCaptures && resized {
		lim.SourceWidth, lim.SourceHeight = intOf(w), intOf(h)
	}
	s.rtc.Update(lim)
}

// restartVideoLocked: the video starts again on what is shown now.
func (s *Session) restartVideoLocked() {
	if s.rtc != nil && s.rtcArgs != nil {
		a := *s.rtcArgs
		s.startRtcLocked(a.relayOnly, a.audio, a.hevc444)
	}
}

// stopRtcLocked: the video stops; the phone hears state (with extra).
func (s *Session) stopRtcLocked(state string, extra func(o *jsonx.Object)) {
	wasConnected := s.rtcConnected
	session := s.rtc
	s.rtc = nil
	s.rtcConnected = false
	s.rtcNative = false
	s.videoHidesCursor = false
	s.rtcCursorSent = nil
	s.rtcGeneration++
	// A fresh JPEG fallback frame whenever the video stops.
	s.lastSentData = ""
	if session != nil {
		session.Close()
		o := obj("type", "rtc", "state", state)
		if extra != nil {
			extra(o)
		}
		s.sendLocked(o)
	}
	s.lastLive = nil
	s.lastLiveAt = time.Time{}
	s.rtcCreatedAt = time.Time{}
	s.rtcDisconnectedAt = time.Time{}
	// The screenshots carry the picture again.
	s.applyCursorPlanLocked()
	if wasConnected {
		s.sendStatusLocked(nil)
		// The gap until the first JPEG is drawn is not this flow's freeze.
		s.flow.Pause()
		if s.latestFrame != nil {
			s.sendFrameLocked(s.latestFrame)
		}
		// The pump idled while the video streamed; bring it back now.
		s.pump.cancel()
		s.pump = nil
		s.scheduleLocked(0)
	}
}

// startRtcLocked is startRtc: audio, the phone plays the computer's sound
// (it asks for it: an older app would route an unexpected audio track to
// the earpiece and open its microphone).
func (s *Session) startRtcLocked(relayOnly, audio, hevc444 bool) {
	s.stopRtcLocked("closed", nil)
	s.rtcCreatedAt = s.now()
	gen := s.rtcGeneration
	go s.startRtc(gen, relayOnly, audio, hevc444)
}

// turnServers asks for the TURN servers, false when none came in time. The
// request goes on by itself, so the next video has what it brings.
func (s *Session) turnServers(relayOnly bool) ([]any, bool) {
	type answer struct {
		servers []any
		err     error
	}
	ch := make(chan answer, 1)
	go func() {
		servers, err := s.opts.IceServers(s.ctx)
		ch <- answer{servers, err}
	}()
	var late <-chan time.Time
	if !relayOnly { // nothing to start without them
		t := time.NewTimer(rtcIceWait)
		defer t.Stop()
		late = t.C
	}
	select {
	case a := <-ch:
		if a.err != nil {
			s.d.Logf("[screen-live] ICE servers unavailable, STUN only: %s", errMessage(a.err))
			return nil, false
		}
		return a.servers, true
	case <-late:
		s.d.Logf("[screen-live] no ICE servers after %dms, STUN only for this video", rtcIceWait.Milliseconds())
	case <-s.ctx.Done():
	}
	return nil, false
}

func (s *Session) startRtc(gen int, relayOnly, audio, hevc444 bool) {
	b := s.d.RTC
	// stale: a newer attempt (or the phone's stop) took over. Under mu.
	stale := func() bool { return s.closed || gen != s.rtcGeneration }
	// No video bridge (alma-server on its own): the phone keeps the
	// pictures it gets over this socket, told plainly there is no video.
	if !b.available() && !b.whenAvailable(s.ctx, rtcBridgeWait) {
		s.mu.Lock()
		if !stale() {
			s.sendLocked(obj("type", "rtc", "state", "unavailable"))
		}
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	gone := stale()
	s.mu.Unlock()
	if gone {
		return
	}
	ice := fallbackIceServers()
	if s.opts.IceServers != nil {
		if fetched, ok := s.turnServers(relayOnly); ok && len(fetched) > 0 {
			ice = fetched
		}
	}
	// ?fit=: the video starts on the phone's display, not the Mac's for a moment.
	s.mu.Lock()
	ready := s.fitReady
	fitting := s.fitFirst
	s.mu.Unlock()
	if fitting && ready != nil {
		select {
		case <-ready:
		case <-s.ctx.Done():
		}
	}
	s.mu.Lock()
	if stale() {
		s.mu.Unlock()
		return
	}
	if relayOnly && !hasTurn(ice) {
		s.sendLocked(obj("type", "rtc", "state", "failed"))
		s.sendLocked(obj("type", "error", "message", "No TURN server available for a relay-only connection"))
		s.mu.Unlock()
		return
	}
	// Behind the lock screen only the helper's capture sees anything.
	// Never the display's source when a single window was asked for, even
	// before the first shot_window says where it is.
	limits, _, _ := s.limitsLocked()
	edge := int(jsRound(limits.Edge))
	locked := s.locked
	var wid *int64
	if s.windowID != nil {
		w := *s.windowID
		wid = &w
	}
	disp := s.display
	s.mu.Unlock()
	var sourceID string
	switch {
	case locked:
	case wid != nil:
		if s.d.WindowSource != nil {
			sourceID = s.d.WindowSource(s.ctx, *wid)
		}
	default:
		sourceID = s.displaySource(disp)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if stale() {
		return
	}
	var source *iabhost.RTCDisplaySource
	if sourceID != "" {
		source = &iabhost.RTCDisplaySource{ID: sourceID, MaxWidth: edge, MaxHeight: edge}
	}
	s.rtcCaptures = source != nil
	// The video leaves the Mac's cursor out while the phone draws its own.
	createCursor := s.cursorPlan().VideoCursor
	opts := iabhost.RTCOptions{
		IceServers: ice, RelayOnly: relayOnly,
		MaxWidth: edge, MaxHeight: edge, Source: source, Audio: audio,
		MaxBitrate: int(jsRound(limits.MaxBitrate)), StartBitrate: int(jsRound(limits.StartBitrate)), MinBitrate: int(jsRound(limits.MinBitrate)),
		Fps: int(jsRound(limits.FPS)), NoCursor: !createCursor,
		AskScreen: !locked && source == nil && s.d.ScreenDenied != nil && s.d.ScreenDenied(),
	}
	if f := s.latestFrame; f != nil {
		opts.Width, opts.Height = int(f.Width), int(f.Height)
	}
	// Only the native app's bridge encodes it (it says so in its codecs).
	if hevc444 {
		for _, c := range b.codecs() {
			if c == "video/H265" {
				opts.Hevc444 = true
			}
		}
	}
	var session RTCVideo
	mine := func() bool { return session != nil && s.rtc == session }
	handlers := iabhost.RTCHandlers{
		Offer: func(sdp string) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if !mine() {
				return
			}
			// motion: the phone may send the pointer's moves on the
			// negotiated 'motion' channel (id 100), numbered with seq.
			o := obj("type", "rtc_offer", "sdp", sdp, "iceServers", ice)
			if b.motion() {
				o.Set("motion", true)
			}
			s.sendLocked(o)
		},
		Ice: func(candidate any) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if mine() {
				s.sendLocked(obj("type", "rtc_ice", "candidate", candidate))
			}
		},
		Source: func(src iabhost.RTCSource) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if mine() {
				s.rtcSourceLocked(src, source, audio)
			}
		},
		RetargetFailed: func(e string) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if !mine() {
				return
			}
			s.d.Logf("[screen-live] video could not move to display %d: %s", s.display.ID, e)
			s.restartVideoLocked()
		},
		Stats: func(live *jsonx.Object) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if !mine() || live == nil {
				return
			}
			s.lastLive = live
			s.lastLiveAt = s.now()
			if !s.rtcConnected {
				return
			}
			o := obj("type", "rtc_stats")
			for _, k := range live.Keys() {
				o.Set(k, live.Val(k))
			}
			s.sendLocked(o)
		},
		State: func(state string) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if mine() {
				s.rtcStateLocked(session, state)
			}
		},
		Input: func(text string) {
			v, err := jsonx.Parse([]byte(text))
			if err != nil {
				return
			}
			msg, _ := jsonx.AsObject(v)
			if msg == nil {
				return
			}
			if t, _ := msg.Val("type").(string); strings.HasPrefix(t, "rtc_") {
				return
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if !s.closed {
				s.handleInputLocked(msg)
			}
		},
	}
	created, err := b.Create(opts, handlers)
	if err != nil {
		s.sendLocked(obj("type", "rtc", "state", "failed"))
		s.sendLocked(obj("type", "error", "message", errMessage(err)))
		return
	}
	session = created
	s.rtc = session
	s.rtcCursorSent = &createCursor
	// Mouse mode may have changed while the session was being made.
	s.applyCursorPlanLocked()
	if f := s.latestFrame; f != nil && !s.rtcNative {
		session.SendFrame(f.Data, int(f.Width), int(f.Height))
	}
}

// displaySource: the bridge's capture id for the display shown ("": the
// pump's pictures instead).
func (s *Session) displaySource(disp shownDisplay) string {
	// Just made: the capture finds the phone's display by its id before
	// the source list does.
	if disp.HasID && s.isPhoneDisplay(disp.ID) {
		return fmt.Sprintf("screen:%d:0", disp.ID)
	}
	if s.d.DisplaySource == nil {
		return ""
	}
	return s.d.DisplaySource(s.ctx, disp.ID)
}

func (s *Session) isPhoneDisplay(id int64) bool {
	return s.d.PhoneDisplays != nil && s.d.PhoneDisplays.IsPhoneDisplay(&id)
}

func (s *Session) rtcSourceLocked(src iabhost.RTCSource, source *iabhost.RTCDisplaySource, audio bool) {
	if m := src.Moved; m != nil && s.display.HasID && int64(m.Lost) == s.display.ID && s.windowID == nil {
		// The display the video showed went away (unplugged, a virtual
		// display taken away): the bridge moved to another. Input and the
		// status follow it, so the phone isn't left on a frozen picture.
		s.d.Logf("[screen-live] display %d is gone: now display %d", int64(m.Lost), int64(m.Display))
		s.displays = s.macDisplays()
		id := int64(m.Display)
		s.displayID = &id
		s.display = s.displayInfo(&id)
		s.sendStatusLocked(nil)
	}
	s.rtcNative = src.Kind == "display"
	s.videoHidesCursor = s.rtcNative && src.HidesCursor
	s.applyCursorPlanLocked()
	// Which display and at what size: with several (virtual ones from
	// remote-desktop tools) a frozen picture may just be the wrong one.
	isWindowSource := source != nil && strings.HasPrefix(source.ID, "window:")
	dims := ""
	if src.Width != nil && src.Height != nil {
		dims = fmt.Sprintf(" %sx%s", jsonx.FormatNumber(*src.Width), jsonx.FormatNumber(*src.Height))
	}
	which := ""
	if src.Kind == "display" {
		if isWindowSource {
			which = " " + source.ID + dims
		} else {
			which = fmt.Sprintf(" %d", s.display.ID)
			for _, d := range s.displays {
				if d.ID == s.display.ID {
					which += ` "` + d.Name + `"`
					break
				}
			}
			which += dims
			if len(s.displays) > 1 {
				parts := make([]string, len(s.displays))
				for i, d := range s.displays {
					parts[i] = fmt.Sprintf("%d \"%s\" %sx%s", d.ID, d.Name, jsonx.FormatNumber(d.Width), jsonx.FormatNumber(d.Height))
					if d.Primary {
						parts[i] += " primary"
					}
				}
				which += " (of " + strings.Join(parts, ", ") + ")"
			}
		}
	}
	sound := ""
	if audio {
		sound = ", no sound"
		if src.Audio {
			sound = ", with sound"
		}
	}
	s.d.Logf("[screen-live] video source: %s%s%s", src.Kind, which, sound)
}

func (s *Session) rtcStateLocked(session RTCVideo, state string) {
	s.d.Logf("[screen-live] rtc %s", state)
	switch state {
	case "connected":
		s.rtcConnected = true
		s.rtcConnectedAt = s.now()
		s.rtcDisconnectedAt = time.Time{}
		s.flow.Pause()
		s.applyCursorPlanLocked()
		s.sendLocked(obj("type", "rtc", "state", state))
		s.sendStatusLocked(nil)
		if f := s.latestFrame; f != nil && !s.rtcNative {
			s.announceViewportLocked(f)
			session.SendFrame(f.Data, int(f.Width), int(f.Height))
		}
		return
	case "failed", "closed":
		s.stopRtcLocked(state, nil)
		return
	}
	wasConnected := s.rtcConnected
	s.rtcConnected = false
	s.applyCursorPlanLocked()
	s.sendLocked(obj("type", "rtc", "state", state))
	if state == "disconnected" {
		if s.rtcDisconnectedAt.IsZero() {
			s.rtcDisconnectedAt = s.now()
		}
		s.lastSentData = ""
		if wasConnected {
			s.sendStatusLocked(nil)
			s.flow.Pause()
		}
		if s.latestFrame != nil {
			s.sendFrameLocked(s.latestFrame)
		}
		// Resume fresh JPEG captures immediately while ICE tries to recover so
		// the phone never freezes on a stale pre-RTC frame.
		s.pump.cancel()
		s.pump = nil
		s.scheduleLocked(0)
	}
}

// rtcWatchdogLocked: watches for wedged WebRTC sessions — stuck connecting,
// stuck disconnected, or connected whose bridge stats stopped. Drops it with
// retry:true so JPEG carries the picture immediately and the phone rebuilds.
func (s *Session) rtcWatchdogLocked(now time.Time) {
	if s.rtc == nil {
		return
	}
	if !s.rtcConnected {
		if !s.rtcDisconnectedAt.IsZero() && now.Sub(s.rtcDisconnectedAt) >= rtcDisconnectStale {
			ms := now.Sub(s.rtcDisconnectedAt).Milliseconds()
			s.rtcRebuilds++
			s.d.Logf("[screen-live] watchdog: video disconnected for %dms: dropping it for a new one (#%d)", ms, s.rtcRebuilds)
			s.hub.noteDiag(fmt.Sprintf("watchdog: video disconnected %dms, rebuilding (#%d)", ms, s.rtcRebuilds), s.id)
			s.stopRtcLocked("failed", func(o *jsonx.Object) { o.Set("retry", true) })
			return
		}
		if !s.rtcCreatedAt.IsZero() && now.Sub(s.rtcCreatedAt) >= rtcConnectStale {
			ms := now.Sub(s.rtcCreatedAt).Milliseconds()
			s.rtcRebuilds++
			s.d.Logf("[screen-live] watchdog: video stuck connecting for %dms: dropping it for a new one (#%d)", ms, s.rtcRebuilds)
			s.hub.noteDiag(fmt.Sprintf("watchdog: video connect stuck %dms, rebuilding (#%d)", ms, s.rtcRebuilds), s.id)
			s.stopRtcLocked("failed", func(o *jsonx.Object) { o.Set("retry", true) })
		}
		return
	}
	if !s.rtcNative && s.lastLiveAt.IsZero() {
		return
	}
	since := s.lastLiveAt
	if s.rtcConnectedAt.After(since) {
		since = s.rtcConnectedAt
	}
	ms := now.Sub(since).Milliseconds()
	if now.Sub(since) <= rtcStatsStale {
		return
	}
	s.rtcRebuilds++
	s.d.Logf("[screen-live] watchdog: the video's stats stopped %dms ago: dropping it for a new one (#%d)", ms, s.rtcRebuilds)
	s.hub.noteDiag(fmt.Sprintf("watchdog: video stats stopped %dms ago, rebuilding (#%d)", ms, s.rtcRebuilds), s.id)
	s.stopRtcLocked("failed", func(o *jsonx.Object) { o.Set("retry", true) })
}

// rtcMessageLocked handles the phone's rtc_* messages; false: not one.
func (s *Session) rtcMessageLocked(msg *jsonx.Object) bool {
	switch msg.Val("type") {
	case "rtc_start":
		s.videoView = ParseVideoView(msg.Val("view"))
		s.videoQuality = ParseVideoQuality(msg.Val("quality"))
		s.videoBackground = false
		s.backgroundAt = time.Time{}
		// codecs ['hevc444']: a Mac viewer decodes H.265 4:4:4.
		a := rtcStartArgs{relayOnly: msg.Val("relayOnly") == true, audio: msg.Val("audio") == true}
		if list, ok := msg.Val("codecs").([]any); ok {
			for _, c := range list {
				if c == "hevc444" {
					a.hevc444 = true
				}
			}
		}
		s.rtcArgs = &a
		s.startRtcLocked(a.relayOnly, a.audio, a.hevc444)
	case "rtc_quality":
		wasBackground := s.videoBackground
		if msg.Has("view") {
			if v := ParseVideoView(msg.Val("view")); v != nil {
				s.videoView = v
			}
		}
		if msg.Has("quality") {
			s.videoQuality = ParseVideoQuality(msg.Val("quality"))
		}
		if bg, ok := msg.Val("background").(bool); ok {
			parked := s.backgroundParkedLocked()
			s.videoBackground = bg
			switch {
			case bg && s.backgroundAt.IsZero():
				s.backgroundAt = s.now()
			case !bg:
				if parked && s.pump != nil {
					// The parked pump looks in once a second: back now.
					s.pump.cancel()
					s.pump = nil
					s.scheduleLocked(0)
				}
				s.backgroundAt = time.Time{}
			}
		}
		s.lastSentData = ""
		s.refitVideoLocked(false)
		if s.rtc != nil && (msg.Val("refresh") == true || (wasBackground && !s.videoBackground)) {
			s.rtc.Update(iabhost.RTCLimits{Refresh: true})
		}
		if !s.rtcConnected {
			s.scheduleLocked(0)
		}
	case "rtc_answer":
		if sdp, ok := msg.Val("sdp").(string); ok && s.rtc != nil {
			s.rtc.Answer(sdp)
		}
	case "rtc_ice":
		c := msg.Val("candidate")
		_, isObj := jsonx.AsObject(c)
		_, isList := c.([]any)
		if (isObj || isList) && s.rtc != nil {
			s.rtc.AddIce(c)
		}
	case "rtc_stop":
		s.stopRtcLocked("closed", nil)
	default:
		return false
	}
	return true
}

// videoSummary is summary()'s video part ("" with no stats).
func (s *Session) videoSummary() string {
	l := s.lastLive
	if l == nil {
		return ""
	}
	orZero := func(k string) string {
		if v := l.Val(k); v != nil {
			return jsText(v)
		}
		return "0"
	}
	return fmt.Sprintf("; video %s fps %s kbps rtt %sms qp %s, capture %sms old, %s restarts",
		jsText(l.Val("fps")), jsText(l.Val("kbps")), jsText(l.Val("rttMs")), jsText(l.Val("qp")), orZero("captureAgeMs"), orZero("captureRestarts"))
}

// jsText is a value in a JS template string.
func jsText(v any) string {
	switch x := v.(type) {
	case nil:
		return "undefined"
	case float64:
		return jsonx.FormatNumber(x)
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	return jsonx.ToString(v)
}
