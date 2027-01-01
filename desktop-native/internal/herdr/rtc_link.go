package herdr

// rtcLink is the WebRTC half of origin's ScreenLive and SimulatorLive:
// rtc_start when the screen is live (three attempts), answering the
// host's rtc_offer, trading rtc_ice, a 5 s watchdog for video that never
// plays, rtc_stop and a retry after 6 s × attempts when it fails, and
// input over the data channel while it is open. Without a decoder it
// never starts, and the socket's stills show, as origin's renderer
// without RTCPeerConnection.

import (
	"encoding/json"
	"image"
	"sync"
	"time"
)

var (
	rtcAttempts       = 5
	rtcWatchdog       = 5 * time.Second
	rtcScreenWatchdog = 10 * time.Second
	rtcHealthyReset   = 10 * time.Second
	rtcRetryUnit      = 4 * time.Second
	// rtcSlowRetry: a screen whose video failed every attempt asks again
	// this often, so a host whose encoder or bridge came up later (or a
	// network that came back) gets video without reopening the screen.
	rtcSlowRetry  = 30 * time.Second
	rtcSupportedF = RTCVideoSupported
)

type rtcLink struct {
	sock *liveSocket
	// sim: a simulator asks for a still when video stops (its stills
	// stopped while video played).
	sim bool
	// live tells whether the screen is live now (a retry waits for it).
	live    func() bool
	changed func()
	// frame is told of each new frame while video shows.
	frame func()

	mu        sync.Mutex
	peer      *rtcPeer
	frames    *rtcFrames
	video     bool
	attempts  int
	inputSeq  uint64
	watchdog  *time.Timer
	healthyTm *time.Timer
	timers    map[*time.Timer]struct{}
	closed    bool
	// quality is the viewer's preset, sent with each rtc_start (nil: the
	// host's default).
	quality map[string]any
	// background: nobody is looking (the window is minimized); the host
	// sends 5 fps until it is false again (rtc_quality background, as the
	// phone in the background).
	background bool
	// hevc asks a host for HEVC 4:4:4 where this Mac plays it (a remote
	// screen; a simulator's host has no such encoder).
	hevc bool
	// sound plays what that computer plays (nil: it isn't asked for).
	sound *liveSound
	// retrying: a retry timer is armed.
	retrying bool
	// why is the reason the last attempt gave no video (RTCWhy*), "" while
	// video plays or before any attempt.
	why string
	// path and rttMs are the host's last rtc_stats: the ICE pair's road
	// ("host", "srflx", "relay"…) and its round trip.
	path  string
	rttMs int
}

// Why video isn't showing (rtcLink.why).
const (
	RTCWhyNoDecoder   = "noDecoder"   // this computer can't decode it
	RTCWhyUnavailable = "unavailable" // the host has no video encoder or bridge
	RTCWhyFailed      = "failed"      // the host's video failed to start or connect
	RTCWhyNoFrames    = "noFrames"    // it connected but no picture came
)

func newRTCLink(sock *liveSocket, sim bool, live func() bool, changed, frame func()) *rtcLink {
	return &rtcLink{sock: sock, sim: sim, live: live, changed: changed, frame: frame, timers: map[*time.Timer]struct{}{}}
}

// Video tells whether video shows rather than stills.
func (k *rtcLink) Video() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.video
}

// Frame is the newest video frame and its number (nil without video);
// the one returned stays as it is until the next call.
func (k *rtcLink) Frame() (*image.RGBA, uint64) {
	k.mu.Lock()
	f, video := k.frames, k.video
	k.mu.Unlock()
	if f == nil || !video {
		return nil, 0
	}
	return f.take()
}

// startMsg is an rtc_start carrying the quality asked for.
func (k *rtcLink) startMsg() map[string]any {
	k.mu.Lock()
	defer k.mu.Unlock()
	m := map[string]any{"type": "rtc_start"}
	if k.quality != nil {
		m["quality"] = k.quality
	}
	if k.hevc && rtcHEVC444Supported() {
		m["codecs"] = []string{"hevc444"}
	}
	if k.sound != nil {
		m["audio"] = true
	}
	return m
}

// setQuality keeps q for the next rtc_start and tells the host immediately
// (even in JPEG fallback mode so Native/HD presets take effect right away).
func (k *rtcLink) setQuality(q map[string]any) {
	k.mu.Lock()
	k.quality = q
	k.mu.Unlock()
	k.sock.send(map[string]any{"type": "rtc_quality", "quality": q})
}

// setBackground tells the host whether anyone looks at the video; an
// rtc_start resets it there, so sendStart says it again.
func (k *rtcLink) setBackground(b bool) {
	k.mu.Lock()
	changed := k.background != b
	k.background = b
	playing := k.peer != nil
	k.mu.Unlock()
	if changed && playing {
		k.sock.send(map[string]any{"type": "rtc_quality", "background": b})
	}
}

// sendStart asks for video, then for the background rate when nobody looks.
func (k *rtcLink) sendStart() {
	k.sock.send(k.startMsg())
	k.mu.Lock()
	bg := k.background
	k.mu.Unlock()
	if bg {
		k.sock.send(map[string]any{"type": "rtc_quality", "background": true})
	}
}

// Why is the reason video isn't showing (RTCWhy*), "" when it is or
// nothing has been tried; Link is the video's road and round trip as the
// host last said.
func (k *rtcLink) Why() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.video {
		return ""
	}
	return k.why
}

func (k *rtcLink) Link() (path string, rttMs int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.video {
		return "", 0
	}
	return k.path, k.rttMs
}

// started: the screen went live; ask for video when there is none.
func (k *rtcLink) started() {
	sup := rtcSupportedF()
	k.mu.Lock()
	ok := !k.closed && k.peer == nil && !k.retrying && k.attempts < rtcAttempts && sup
	if ok {
		k.attempts++
	}
	if !sup {
		k.why = RTCWhyNoDecoder
	}
	k.mu.Unlock()
	if ok {
		k.sendStart()
	}
}

// receive handles the rtc_* messages; false for others.
func (k *rtcLink) receive(msg map[string]any) bool {
	switch msg["type"] {
	case "rtc_offer":
		if sdp, ok := msg["sdp"].(string); ok {
			k.answer(sdp, msg["iceServers"], msg["motion"] == true)
		}
	case "rtc_ice":
		k.mu.Lock()
		p := k.peer
		k.mu.Unlock()
		if p != nil && msg["candidate"] != nil {
			p.addICE(msg["candidate"])
		}
	case "rtc":
		if s, _ := msg["state"].(string); s == "failed" || s == "closed" || s == "unavailable" {
			k.mu.Lock()
			if msg["retry"] == true {
				k.attempts = 0
			}
			if s != "closed" {
				k.why = RTCWhyFailed
				if s == "unavailable" {
					k.why = RTCWhyUnavailable
				}
			}
			p := k.peer
			k.mu.Unlock()
			if p != nil {
				// "unavailable" is retried too, slowly once the attempts
				// are spent: a Windows host's encoder or video bridge may
				// come up after the screen did.
				k.lost(p, s != "closed")
			} else if s != "closed" {
				// Refused before any offer (no encoder yet, the bridge
				// failed to make the session): before, nothing asked
				// again and the screen kept to stills for good.
				k.changed()
				k.retry()
			}
		}
	case "rtc_stats":
		k.mu.Lock()
		k.path, _ = msg["path"].(string)
		k.rttMs = int(num(msg["rttMs"]))
		k.mu.Unlock()
	default:
		return false
	}
	return true
}

func (k *rtcLink) answer(sdp string, servers any, motion bool) {
	k.stop(false)
	k.mu.Lock()
	if k.closed {
		k.mu.Unlock()
		return
	}
	frames := newRTCFrames()
	var p *rtcPeer
	ready := make(chan struct{})
	first := func() {
		<-ready
		k.playing(p)
	}
	lost := func() {
		<-ready
		k.lost(p, true)
	}
	k.mu.Unlock()
	shown := func() {
		if k.Video() && k.frame != nil {
			k.frame()
		}
	}
	p, err := rtcAnswer(sdp, rtcIceServers(servers), frames, k.sock.send, first, lost, shown, k.hevc && rtcHEVC444Supported(), motion, k.sound)
	k.mu.Lock()
	if err != nil {
		close(ready)
		closed := k.closed
		k.mu.Unlock()
		if closed {
			return
		}
		// rtcLost(true) on the failed answer's peer.
		k.sock.send(map[string]any{"type": "rtc_stop"})
		if k.sim {
			k.sock.send(map[string]any{"type": "frame"})
		}
		k.retry()
		return
	}
	if k.closed || k.peer != nil {
		k.mu.Unlock()
		close(ready)
		p.close()
		return
	}
	k.peer, k.frames = p, frames
	// Video that never arrives is no better than none: keep the stills.
	// Real remote screens cross TURN/WAN so they get rtcScreenWatchdog and retry;
	// simulators keep the short rtcWatchdog without extra retries.
	wait := rtcWatchdog
	if !k.sim && rtcScreenWatchdog > wait {
		wait = rtcScreenWatchdog
	}
	k.watchdog = time.AfterFunc(wait, func() {
		k.mu.Lock()
		k.why = RTCWhyNoFrames
		k.mu.Unlock()
		if p.isHEVC() {
			// H.265 that never played: H.264 from now on, at once.
			rtcHEVCBroken.Store(true)
			k.lost(p, true)
			return
		}
		k.lost(p, !k.sim)
	})
	k.mu.Unlock()
	close(ready)
}

// playing is videoPlaying: the first frame decoded.
func (k *rtcLink) playing(p *rtcPeer) {
	k.mu.Lock()
	if k.peer != p || k.video {
		k.mu.Unlock()
		return
	}
	if k.watchdog != nil {
		k.watchdog.Stop()
		k.watchdog = nil
	}
	k.video = true
	k.why = ""
	if k.healthyTm != nil {
		k.healthyTm.Stop()
	}
	// Reset retry budget after a stable stretch so long remote sessions recover
	// from unlimited transient drops across hours of use.
	k.healthyTm = time.AfterFunc(rtcHealthyReset, func() {
		k.mu.Lock()
		if k.peer == p && k.video {
			k.attempts = 0
		}
		k.mu.Unlock()
	})
	k.mu.Unlock()
	k.changed()
}

func (k *rtcLink) lostAny(retry bool) {
	k.mu.Lock()
	p := k.peer
	k.mu.Unlock()
	if p != nil {
		k.lost(p, retry)
	}
}

// lost is rtcLost: stop, ask for a still, and maybe try again.
func (k *rtcLink) lost(p *rtcPeer, retry bool) {
	k.mu.Lock()
	if k.peer != p || p == nil {
		k.mu.Unlock()
		return
	}
	k.mu.Unlock()
	k.stop(true)
	if k.sim {
		k.sock.send(map[string]any{"type": "frame"})
	}
	if retry {
		k.retry()
	}
}

func (k *rtcLink) retry() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed || k.retrying {
		return
	}
	wait := rtcRetryUnit * time.Duration(max(k.attempts, 1))
	if k.attempts >= rtcAttempts {
		if k.sim {
			return
		}
		wait = rtcSlowRetry
	}
	k.retrying = true
	var t *time.Timer
	t = time.AfterFunc(wait, func() {
		k.mu.Lock()
		delete(k.timers, t)
		k.retrying = false
		ok := !k.closed && k.peer == nil && (k.attempts < rtcAttempts || !k.sim)
		k.mu.Unlock()
		if !ok {
			return
		}
		if !k.live() {
			if !k.sim {
				k.retry()
			}
			return
		}
		k.mu.Lock()
		k.attempts++
		k.mu.Unlock()
		k.sendStart()
	})
	k.timers[t] = struct{}{}
}

// stop is stopRTC.
func (k *rtcLink) stop(tell bool) {
	k.mu.Lock()
	if k.watchdog != nil {
		k.watchdog.Stop()
		k.watchdog = nil
	}
	if k.healthyTm != nil {
		k.healthyTm.Stop()
		k.healthyTm = nil
	}
	p := k.peer
	k.peer = nil
	had := k.video
	k.video = false
	k.mu.Unlock()
	if p == nil {
		return
	}
	p.close()
	if tell {
		k.sock.send(map[string]any{"type": "rtc_stop"})
	}
	if had {
		k.changed()
	}
}

// dropped: the socket closed; the next one starts over.
func (k *rtcLink) dropped() {
	k.stop(false)
	k.mu.Lock()
	k.attempts = 0
	// A pending (maybe slow) retry would hold off the fresh socket's start.
	for t := range k.timers {
		t.Stop()
	}
	k.timers = map[*time.Timer]struct{}{}
	k.retrying = false
	k.mu.Unlock()
}

// ping sends an input_ping over the socket (not the data channel: it times
// the socket's road, the one the stills take) and returns its seq.
func (k *rtcLink) ping() uint64 {
	k.mu.Lock()
	k.inputSeq++
	seq := k.inputSeq
	k.mu.Unlock()
	k.sock.send(map[string]any{"type": "input_ping", "seq": seq})
	return seq
}

// input sends msg over the data channel when it is open, else the socket.
// Stamps a rising `seq` so the host discards any late move arriving on the
// unordered 'motion' channel.
func (k *rtcLink) input(msg map[string]any) {
	k.mu.Lock()
	p := k.peer
	k.inputSeq++
	seq := k.inputSeq
	k.mu.Unlock()
	msg["seq"] = seq
	isMove := msg["type"] == "pointer" && msg["action"] == "move"
	if p != nil {
		if b, err := json.Marshal(msg); err == nil && p.input(b, isMove) {
			return
		}
	}
	k.sock.send(msg)
}

// restart forces a fresh WebRTC session (used by pulse freeze detection).
func (k *rtcLink) restart() {
	k.mu.Lock()
	k.attempts = 0
	p := k.peer
	k.mu.Unlock()
	if p != nil {
		k.lost(p, true)
	}
}

func (k *rtcLink) close() {
	k.mu.Lock()
	k.closed = true
	for t := range k.timers {
		t.Stop()
	}
	k.timers = map[*time.Timer]struct{}{}
	k.mu.Unlock()
	k.stop(true)
}
