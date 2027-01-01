package herdr

import (
	"encoding/binary"
	"math"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// soundPackets is testdata/screen_sound.bin: what a Mac host's encoder made
// of 440 Hz at 0.25 on the left and 660 Hz at 0.25 on the right (with
// quieter tones above them), 20 ms a packet, each after its length.
func soundPackets(t *testing.T) [][]byte {
	t.Helper()
	b, err := os.ReadFile("testdata/screen_sound.bin")
	if err != nil {
		t.Fatal(err)
	}
	var out [][]byte
	for len(b) > 2 {
		n := int(binary.LittleEndian.Uint16(b))
		out = append(out, b[2:2+n])
		b = b[2+n:]
	}
	return out
}

// toneOf is how strong hz is in channel ch of interleaved stereo s.
func toneOf(s []float32, ch int, hz float64) float64 {
	var c, q float64
	n := len(s) / 2
	for k := range n {
		v, w := float64(s[2*k+ch]), 2*math.Pi*hz*float64(k)/SlOpusRate
		c += v * math.Cos(w)
		q += v * math.Sin(w)
	}
	return 2 * math.Hypot(c, q) / float64(n)
}

// What a Mac host encodes is heard as it was played there, each side on its
// own side; a lost packet is made up for and a late one isn't played twice.
func TestSoundDecoder(t *testing.T) {
	pk := soundPackets(t)
	var d soundDecoder
	var out []float32
	for i, p := range pk {
		if i == 20 {
			continue // lost
		}
		s := d.decode(uint16(65530+i), p) // the numbers wrap on the way
		want := 2 * SlOpusFrame
		if i == 21 {
			want *= 2
		}
		if len(s) != want {
			t.Fatalf("packet %d: %d samples, want %d", i, len(s), want)
		}
		out = append(out, s...)
	}
	if s := d.decode(14, pk[20]); s != nil {
		t.Fatal("a late packet played")
	}
	got := out[2*4800 : 2*(4800+9600)] // 100–300 ms, before the loss
	for _, c := range []struct {
		ch       int
		hz, want float64
	}{{0, 440, 0.25}, {1, 660, 0.25}, {0, 660, 0}, {1, 440, 0}} {
		if a := toneOf(got, c.ch, c.hz); math.Abs(a-c.want) > 0.01 {
			t.Errorf("channel %d at %v Hz: %.3f, want %.3f", c.ch, c.hz, a, c.want)
		}
	}
	d.reset()
	if s := d.decode(7, pk[0]); len(s) != 2*SlOpusFrame {
		t.Fatalf("after a reset: %d samples", len(s))
	}
	if s := d.decode(8, []byte{0xff, 0xff, 0xff}); len(s) != 0 {
		t.Fatalf("a broken packet gave %d samples", len(s))
	}
}

// quietOut stands in for the speakers; n counts how many players started,
// open how many still play.
func quietOut(t *testing.T) (n, open *atomic.Int32, last *atomic.Pointer[remoteAudio]) {
	n, open, last = new(atomic.Int32), new(atomic.Int32), new(atomic.Pointer[remoteAudio])
	old := remoteAudioOut
	t.Cleanup(func() { remoteAudioOut = old })
	remoteAudioOut = func(d *remoteAudio) (func(float64), func()) {
		n.Add(1)
		open.Add(1)
		last.Store(d)
		return func(float64) {}, func() { open.Add(-1) }
	}
	return n, open, last
}

// The output opens with the first sound, not with the silence a host sends
// while nothing plays, and closes again after a long rest.
func TestSoundPlayRests(t *testing.T) {
	n, open, _ := quietOut(t)
	var p soundPlay
	silence, tone := make([]float32, 2*SlOpusFrame), make([]float32, 2*SlOpusFrame)
	tone[100] = 0.2
	for range 200 {
		p.push(silence)
	}
	if n.Load() != 0 {
		t.Fatal("silence opened the output")
	}
	p.push(tone)
	for range 499 { // just short of soundRest
		p.push(silence)
	}
	if n.Load() != 1 || open.Load() != 1 {
		t.Fatalf("started %d, open %d", n.Load(), open.Load())
	}
	p.push(silence)
	p.push(silence)
	if open.Load() != 0 {
		t.Fatal("still open after a long silence")
	}
	p.push(tone)
	if n.Load() != 2 || open.Load() != 1 {
		t.Fatalf("started %d, open %d", n.Load(), open.Load())
	}
	p.end()
	p.end()
	if open.Load() != 0 {
		t.Fatal("still open at the end")
	}
}

// A steady stream that is only just ahead isn't taken for one that ran dry:
// what is queued goes on without waiting for the prebuffer again.
func TestScreenPaceKeepsPlaying(t *testing.T) {
	a := newPacedAudio(screenPace)
	var heard atomic.Int64
	a.heard = heard.Load
	a.push(make([]float32, 2*screenPace.pre))
	buf := make([]float32, 2*4096)
	if n, _ := a.Read(buf); n != 2*screenPace.pre {
		t.Fatalf("read %d", n)
	}
	got := make(chan int, 1)
	read := func() { n, _ := a.Read(buf); got <- n }
	// 50 ms still unheard, and one 20 ms packet comes.
	heard.Store(int64(screenPace.pre - SlOpusRate*50/1000))
	go read()
	time.Sleep(30 * time.Millisecond)
	a.push(make([]float32, 2*SlOpusFrame))
	select {
	case n := <-got:
		if n != 2*SlOpusFrame {
			t.Fatalf("read %d", n)
		}
	case <-time.After(time.Second):
		t.Fatal("waited for the prebuffer with sound still playing")
	}
	// All heard: it ran dry, and holds until the prebuffer is in.
	heard.Store(int64(screenPace.pre + SlOpusFrame))
	go read()
	time.Sleep(30 * time.Millisecond)
	a.push(make([]float32, 2*SlOpusFrame))
	select {
	case <-got:
		t.Fatal("played on one packet after running dry")
	case <-time.After(60 * time.Millisecond):
	}
	a.push(make([]float32, 2*screenPace.pre))
	<-got
	_ = a.Close()
}

// A screen asks its host for sound; a simulator, whose host has none to
// send, doesn't.
func TestScreenAsksForSound(t *testing.T) {
	sock := newIdleSocket(nil, "", nil, nil)
	k := newRTCLink(sock, false, nil, nil, nil)
	if _, ok := k.startMsg()["audio"]; ok {
		t.Fatal("asked for sound with nothing to play it")
	}
	k.sound = newLiveSound(nil)
	if k.startMsg()["audio"] != true {
		t.Fatal("the screen didn't ask for sound")
	}
}

// The whole road: the sending side a host runs, this side's answer, and the
// samples at the player; muted, nothing plays, and unmuted it does again.
func TestScreenSoundOverRTC(t *testing.T) {
	if !Z4RTCAvailable() || rtcNewDecoder == nil {
		t.Skip("no H.264 encoder or decoder here")
	}
	pk := soundPackets(t)
	started, open, last := quietOut(t)
	offers := make(chan string, 1)
	toViewer := make(chan webrtc.ICECandidateInit, 64)
	s, err := Z4NewRTCSendWith([]any{}, false, Z4RTCOptions{Audio: true}, Z4RTCHandlers{
		Offer: func(sdp string) { offers <- sdp },
		ICE:   func(c webrtc.ICECandidateInit) { toViewer <- c },
		State: func(string) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var came atomic.Int32
	sound := newLiveSound(func() { came.Add(1) })
	sound.setMuted(true)
	answer := make(chan string, 1)
	toHost := make(chan any, 64)
	send := func(m any) {
		switch v := m.(map[string]any); v["type"] {
		case "rtc_answer":
			answer <- v["sdp"].(string)
		case "rtc_ice":
			toHost <- v["candidate"]
		}
	}
	nop := func() {}
	p, err := rtcAnswer(<-offers, nil, newRTCFrames(), send, nop, nop, nop, false, false, sound)
	if err != nil {
		t.Fatal(err)
	}
	s.Answer(<-answer)
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case c := <-toViewer:
				p.addICE(c)
			case c := <-toHost:
				s.AddICE(c)
			case <-done:
				return
			}
		}
	}()
	i := 0
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); !ok(); i++ {
			if time.Now().After(end) {
				t.Fatalf("never %s", what)
			}
			s.SendAudio(pk[i%len(pk)], 20*time.Millisecond)
			time.Sleep(20 * time.Millisecond)
		}
	}
	until("heard of", func() bool { return came.Load() == 1 })
	n := i
	until("sent muted", func() bool { return i > n+10 })
	if started.Load() != 0 {
		t.Fatal("played while muted")
	}
	sound.setMuted(false)
	until("played", func() bool {
		q := last.Load()
		if q == nil {
			return false
		}
		q.mu.Lock()
		defer q.mu.Unlock()
		return len(q.q) > 2*screenPace.keep
	})
	q := last.Load()
	q.mu.Lock()
	got := append([]float32(nil), q.q...)
	q.mu.Unlock()
	if a := toneOf(got, 0, 440); a < 0.15 {
		t.Errorf("440 Hz on the left: %.3f", a)
	}
	sound.setMuted(true)
	until("stopped", func() bool { return open.Load() == 0 })
	sound.setMuted(false)
	until("played again", func() bool { return open.Load() == 1 })
	p.close()
	for end := time.Now().Add(5 * time.Second); open.Load() != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("still playing after the connection closed")
		}
	}
	if came.Load() != 1 {
		t.Errorf("told of sound %d times", came.Load())
	}
}

// This computer's own windows come without sound: played here, it would be
// recorded with them again.
func TestOwnScreenHasNoSound(t *testing.T) {
	for host, want := range map[string]bool{LocalHostID: false, "mini": true} {
		l := NewScreenLiveWindow(&Backend{HostID: host, Base: "http://127.0.0.1:1"}, 7, func() {}, nil)
		l.SetMuted(false)
		_, asked := l.rtc.startMsg()["audio"]
		l.Close()
		if asked != want {
			t.Errorf("%s: asked for sound = %v, want %v", host, asked, want)
		}
	}
}
