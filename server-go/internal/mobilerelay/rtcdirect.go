package mobilerelay

// WebRTC direct: the phone's E2E tunnel over a WebRTC data channel, for a
// phone that can't reach the Mac on any address it was told (no LAN, no
// tailnet, no public address that answers) but whose NAT and the Mac's let
// a UDP hole be punched. The phone offers through the tunnel it already has
// (POST /__alma_rtc__ {sdp}, every candidate gathered); the Mac answers
// with its own ({sdp}), and the data channel then carries what the LAN
// socket carries: the handshake as text, AEAD frames as binary, answered by
// the same Responder. No TURN: a pair of NATs that can't be punched stays
// on the relay.
//
// A data channel message is one chunk (rtcChunkBytes at most, the size
// every WebRTC stack takes): byte 0 is its kind, the rest its payload.
//
//	0x00 binary, last chunk   0x02 binary, more follow
//	0x01 text, last chunk     0x03 text, more follow
//	0x04 ping                 0x05 pong (the ping's payload back)
//
// A tunnel message is its chunks in order (the channel is reliable and
// ordered), up to lanMaxPayload.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/webrtc/v4"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	rtcSignalPath = "/__alma_rtc__"
	rtcLabel      = "alma"
	rtcChunkBytes = 16 * 1024

	rtcKindBinary     = 0x00
	rtcKindText       = 0x01
	rtcKindMore       = 0x02
	rtcKindPing       = 0x04
	rtcKindPong       = 0x05
	rtcMaxConnections = 4
	// rtcSendHigh: the data channel's own buffer is kept under this, so
	// back-pressure reaches the responder (Drain) instead of piling up in SCTP.
	rtcSendHigh = 1 << 20
	rtcSendLow  = 256 * 1024
)

// rtcGatherTimeout caps how long the answer waits for this side's
// candidates (a STUN server that never answers).
var rtcGatherTimeout = 6 * time.Second

// rtcICEServers are the STUN servers both sides learn their public
// addresses from (the phone uses the same list).
var rtcICEServers = []webrtc.ICEServer{{URLs: []string{
	"stun:stun.cloudflare.com:3478",
	"stun:stun.l.google.com:19302",
	"stun:stun.miwifi.com:3478",
}}}

// rtcEnabled: ALMA_NO_WEBRTC=1 turns WebRTC direct off.
var rtcEnabled = os.Getenv("ALMA_NO_WEBRTC") != "1"

var errRTCOff = errors.New("WebRTC direct is off")

// rtcHost is a Host that answers the phone's WebRTC offers.
type rtcHost interface {
	RTC(ctx context.Context, body []byte) (status int, text string)
}

// rtcAnswerJSON runs answer on a signalling body ({sdp}) and returns the
// HTTP status and JSON the phone gets.
func rtcAnswerJSON(ctx context.Context, body []byte, answer func(ctx context.Context, offer string) (string, error)) (int, string) {
	var in struct {
		SDP string `json:"sdp"`
	}
	if err := json.Unmarshal(body, &in); err != nil || in.SDP == "" {
		return 400, `{"error":"An offer SDP is required"}`
	}
	if answer == nil {
		return 404, `{"error":"WebRTC direct is off"}`
	}
	sdp, err := answer(ctx, in.SDP)
	if err != nil {
		status := 500
		if errors.Is(err, errRTCOff) {
			status = 404
		} else if errors.Is(err, errRTCBusy) {
			status = 503
		}
		b, _ := json.Marshal(map[string]string{"error": err.Error()})
		return status, string(b)
	}
	b, _ := json.Marshal(map[string]string{"sdp": sdp})
	return 200, string(b)
}

var errRTCBusy = errors.New("Too many WebRTC connections")

// rtcConn is one phone's peer connection.
type rtcConn struct {
	l      *LanDirect
	pc     *webrtc.PeerConnection
	out    *wsWriter
	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
	opened time.Time

	mu   sync.Mutex
	resp *Responder
	dc   *webrtc.DataChannel
}

func (c *rtcConn) ready() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.resp != nil && c.resp.Ready()
}

// close tears the connection down once, with why in the log.
func (c *rtcConn) close(why string) {
	c.once.Do(func() {
		c.out.close()
		c.cancel()
		c.mu.Lock()
		resp := c.resp
		c.mu.Unlock()
		if resp != nil {
			resp.Destroy()
		}
		go func() { _ = c.pc.Close() }()
		c.l.mu.Lock()
		delete(c.l.rtc, c)
		c.l.mu.Unlock()
		secs := math.Round(time.Since(c.opened).Seconds())
		c.l.cfg.Log.Log("log", fmt.Sprintf("WebRTC direct: phone left after %ss (%s)", jsonx.FormatNumber(secs), why))
	})
}

// rtcAPI is the WebRTC API the answers use (tests swap it).
var rtcAPI = func() *webrtc.API {
	var se webrtc.SettingEngine
	// A punched path that goes quiet is given up quickly: the phone falls
	// back to the relay while this side forgets the peer.
	se.SetICETimeouts(5*time.Second, 15*time.Second, 2*time.Second)
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6})
	return webrtc.NewAPI(webrtc.WithSettingEngine(se))
}

// AnswerRTC answers the phone's offer: a peer connection that waits for
// the phone's data channel and runs the E2E tunnel on it.
func (l *LanDirect) AnswerRTC(ctx context.Context, offer string) (string, error) {
	if l == nil || l.cfg.LANOnly || !rtcEnabled {
		return "", errRTCOff
	}
	l.mu.Lock()
	if l.stopped {
		l.mu.Unlock()
		return "", errRTCOff
	}
	var stale *rtcConn
	if len(l.rtc) >= rtcMaxConnections {
		// The oldest one still in its handshake gives way: a phone that
		// offered again gave up on it.
		for c := range l.rtc {
			if !c.ready() && (stale == nil || c.opened.Before(stale.opened)) {
				stale = c
			}
		}
		if stale == nil {
			l.mu.Unlock()
			return "", errRTCBusy
		}
	}
	l.mu.Unlock()
	if stale != nil {
		stale.close("replaced by a new offer")
	}

	pc, err := rtcAPI().NewPeerConnection(webrtc.Configuration{ICEServers: rtcICEServers})
	if err != nil {
		return "", err
	}
	cctx, cancel := context.WithCancel(l.stopCtx)
	c := &rtcConn{l: l, pc: pc, out: newWSWriter(), ctx: cctx, cancel: cancel, opened: time.Now()}
	l.mu.Lock()
	if l.stopped {
		l.mu.Unlock()
		cancel()
		_ = pc.Close()
		return "", errRTCOff
	}
	if l.rtc == nil {
		l.rtc = map[*rtcConn]struct{}{}
	}
	l.rtc[c] = struct{}{}
	l.mu.Unlock()

	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		switch st {
		case webrtc.PeerConnectionStateFailed:
			c.close("connection failed")
		case webrtc.PeerConnectionStateClosed:
			c.close("closed")
		case webrtc.PeerConnectionStateConnected:
			l.cfg.Log.Log("log", "WebRTC direct: connected"+rtcPairOf(pc))
		}
	})
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() != rtcLabel {
			_ = dc.Close()
			return
		}
		dc.OnOpen(func() { c.attach(dc) })
	})

	// Dropped when it never finishes the handshake.
	go func() {
		t := time.NewTimer(lanHandshakeDeadline)
		defer t.Stop()
		select {
		case <-cctx.Done():
		case <-t.C:
			if !c.ready() {
				c.close("no handshake")
			}
		}
	}()

	fail := func(err error) (string, error) {
		c.close("offer failed: " + err.Error())
		return "", err
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return fail(err)
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return fail(err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		return fail(err)
	}
	gctx, gcancel := context.WithTimeout(ctx, rtcGatherTimeout)
	defer gcancel()
	select {
	case <-gathered:
	case <-gctx.Done():
		if ctx.Err() != nil {
			return fail(ctx.Err())
		}
		// What was gathered so far goes out; a slow STUN server only
		// loses its own candidate.
	case <-cctx.Done():
		return "", errRTCOff
	}
	local := pc.LocalDescription()
	if local == nil {
		return fail(errors.New("no local description"))
	}
	l.cfg.Log.Log("log", "WebRTC direct: answered an offer")
	return local.SDP, nil
}

// rtcPairOf describes the selected candidate pair for the log.
func rtcPairOf(pc *webrtc.PeerConnection) string {
	sctp := pc.SCTP()
	if sctp == nil || sctp.Transport() == nil || sctp.Transport().ICETransport() == nil {
		return ""
	}
	pair, err := sctp.Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || pair == nil || pair.Local == nil || pair.Remote == nil {
		return ""
	}
	return fmt.Sprintf(" (%s %s ↔ %s %s)", pair.Local.Typ, pair.Local.Protocol, pair.Remote.Typ, pair.Remote.Protocol)
}

// attach runs the tunnel on the open data channel.
func (c *rtcConn) attach(dc *webrtc.DataChannel) {
	c.mu.Lock()
	if c.dc != nil || c.ctx.Err() != nil {
		c.mu.Unlock()
		_ = dc.Close()
		return
	}
	c.dc = dc
	c.mu.Unlock()
	l := c.l
	low := make(chan struct{}, 1)
	dc.SetBufferedAmountLowThreshold(rtcSendLow)
	dc.OnBufferedAmountLow(func() {
		select {
		case low <- struct{}{}:
		default:
		}
	})
	write := func(ctx context.Context, typ websocket.MessageType, data []byte) error {
		kind := byte(rtcKindBinary)
		switch typ {
		case websocket.MessageText:
			kind = rtcKindText
		case rtcPongType:
			kind = rtcKindPong
		}
		return rtcSendChunks(kind, data, func(chunk []byte) error {
			for dc.BufferedAmount() > rtcSendHigh {
				select {
				case <-low:
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(50 * time.Millisecond):
				}
			}
			return dc.Send(chunk)
		})
	}
	go func() {
		c.out.runWith(c.ctx, write)
		c.close("send failed")
	}()
	responder := NewResponder(ResponderConfig{
		Code:      l.cfg.Code,
		LocalAddr: l.cfg.LocalAddr,
		Host:      lanHost{Host: l.cfg.Host, l: l},
		Phone:     true,
		Send: func(data []byte, text bool) {
			typ := websocket.MessageBinary
			if text {
				typ = websocket.MessageText
			}
			c.out.enqueue(typ, append([]byte(nil), data...))
		},
		Drain: func(dctx context.Context) {
			for c.out.buffered() > lanBackpressureLimit {
				select {
				case <-dctx.Done():
					return
				case <-c.ctx.Done():
					return
				case <-time.After(10 * time.Millisecond):
				}
			}
		},
		OnError: func(msg string) {
			log.Printf("[LanDirect] WebRTC E2E tunnel error: %s", msg)
			c.close("tunnel error")
		},
	})
	c.mu.Lock()
	c.resp = responder
	c.mu.Unlock()
	if c.ctx.Err() != nil {
		responder.Destroy()
		return
	}
	var asm rtcAssembler
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		data, text, ctrl, err := asm.push(m.Data)
		switch {
		case err != nil:
			c.close(err.Error())
		case ctrl == rtcKindPing:
			c.out.enqueue(rtcPongType, data)
		case ctrl != 0:
		case data != nil:
			responder.OnMessage(data, text)
		}
	})
	dc.OnClose(func() { c.close("channel closed") })
	l.cfg.Log.Log("log", "WebRTC direct: phone's data channel open")
}

// rtcPongType marks a queued pong (written as one 0x05 chunk).
const rtcPongType websocket.MessageType = 100

// rtcSendChunks splits one tunnel message into data channel messages.
func rtcSendChunks(kind byte, data []byte, send func([]byte) error) error {
	if kind == rtcKindPong {
		return send(append([]byte{rtcKindPong}, data...))
	}
	const room = rtcChunkBytes - 1
	for {
		n := len(data)
		more := n > room
		if more {
			n = room
		}
		k := kind
		if more {
			k |= rtcKindMore
		}
		chunk := make([]byte, 1+n)
		chunk[0] = k
		copy(chunk[1:], data[:n])
		if err := send(chunk); err != nil {
			return err
		}
		data = data[n:]
		if !more {
			return nil
		}
	}
}

// rtcAssembler joins chunks back into tunnel messages.
type rtcAssembler struct {
	buf     []byte
	text    bool
	started bool
}

// push takes one data channel message: a whole tunnel message (data, text)
// once its last chunk came, a control kind (ctrl, with its payload in
// data), or nothing yet.
func (a *rtcAssembler) push(m []byte) (data []byte, text bool, ctrl byte, err error) {
	if len(m) == 0 {
		return nil, false, 0, errors.New("empty WebRTC message")
	}
	k, payload := m[0], m[1:]
	switch k {
	case rtcKindPing, rtcKindPong:
		return append([]byte(nil), payload...), false, k, nil
	}
	if k > rtcKindText|rtcKindMore {
		return nil, false, 0, fmt.Errorf("unknown WebRTC chunk kind %#x", k)
	}
	isText := k&rtcKindText != 0
	if a.started && isText != a.text {
		return nil, false, 0, errors.New("WebRTC chunk of another message")
	}
	if len(a.buf)+len(payload) > lanMaxPayload {
		return nil, false, 0, errors.New("WebRTC message too large")
	}
	if k&rtcKindMore != 0 {
		a.started, a.text = true, isText
		a.buf = append(a.buf, payload...)
		return nil, false, 0, nil
	}
	if !a.started {
		return append(make([]byte, 0, len(payload)), payload...), isText, 0, nil
	}
	out := append(a.buf, payload...)
	a.buf, a.started = nil, false
	return out, isText, 0, nil
}
