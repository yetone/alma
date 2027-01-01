package herdr

import (
	"errors"
	"image"
)

// Z4RTCRecv is the phone's side of the live-browser video, for tests: the
// receiver rtc_peer.go is (answer, decode with the OS's decoder, the input
// data channel). Nothing in the app uses it.
type Z4RTCRecv struct {
	p      *rtcPeer
	frames *rtcFrames
}

// Z4RTCReceive answers offer; send gets {type:'rtc_answer'|'rtc_ice', ...}.
func Z4RTCReceive(offer string, iceServers any, send func(msg any)) (*Z4RTCRecv, error) {
	return Z4RTCReceiveWith(offer, iceServers, false, send)
}

// Z4RTCReceiveWith is Z4RTCReceive that also answers H.265 4:4:4 when hevc.
func Z4RTCReceiveWith(offer string, iceServers any, hevc bool, send func(msg any)) (*Z4RTCRecv, error) {
	if rtcNewDecoder == nil {
		return nil, errors.New("no H.264 decoder")
	}
	r := &Z4RTCRecv{frames: newRTCFrames()}
	p, err := rtcAnswer(offer, rtcIceServers(iceServers), r.frames, send, func() {}, func() {}, func() {}, hevc, false, nil)
	if err != nil {
		return nil, err
	}
	r.p = p
	return r, nil
}

// AddICE adds one of the sender's candidates.
func (r *Z4RTCRecv) AddICE(c any) { r.p.addICE(c) }

// Frames is how many pictures decoded.
func (r *Z4RTCRecv) Frames() uint64 { return r.frames.count() }

// Latest is the newest decoded picture (nil before the first).
func (r *Z4RTCRecv) Latest() *image.RGBA {
	if r.frames.count() == 0 {
		return nil
	}
	img, _ := r.frames.take()
	if img == nil {
		return nil
	}
	cp := *img
	cp.Pix = append([]byte(nil), img.Pix...)
	return &cp
}

// Input sends text on the 'input' data channel; false while it is not open.
func (r *Z4RTCRecv) Input(text string) bool { return r.p.input([]byte(text), false) }

// Close hangs up.
func (r *Z4RTCRecv) Close() { r.p.close() }
