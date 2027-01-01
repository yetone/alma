package herdr

// The Remote Browser's sound: what the tab plays on that computer, heard
// here. It comes as {type:'audio'} chunks of IMA ADPCM, 24 kHz stereo
// (electron/chrome-live-audio.ts has the format), about 85ms each and none
// while the page is silent, and plays through the app's mixer.
//
// It comes over the same road as the frames, so it arrives in bursts: a
// little is held before playing (and again after running dry), and what
// piles up past half a second is dropped, so the sound stays about as late
// as the picture and never drifts further behind.

import (
	"encoding/base64"
	"encoding/binary"
	"io"
	"sync"
	"time"

	"github.com/egoist/mygo/audio"
)

const (
	remoteAudioRate = 24000
	// Held before playing, at the start and after running dry.
	remoteAudioPrebuffer = remoteAudioRate * 120 / 1000
	// Handed to the player ahead of what is heard.
	remoteAudioAhead = remoteAudioRate * 200 / 1000
	// More queued than this: the oldest goes, down to keep.
	remoteAudioMax  = remoteAudioRate * 500 / 1000
	remoteAudioKeep = remoteAudioRate * 250 / 1000
)

var imaSteps = [89]int32{7, 8, 9, 10, 11, 12, 13, 14, 16, 17, 19, 21, 23, 25, 28, 31, 34, 37, 41, 45, 50, 55, 60, 66, 73, 80, 88, 97, 107, 118, 130, 143, 157, 173, 190, 209, 230, 253, 279, 307, 337, 371, 408, 449, 494, 544, 598, 658, 724, 796, 876, 963, 1060, 1166, 1282, 1411, 1552, 1707, 1878, 2066, 2272, 2499, 2749, 3024, 3327, 3660, 4026, 4428, 4871, 5358, 5894, 6484, 7132, 7845, 8630, 9493, 10442, 11487, 12635, 13899, 15289, 16818, 18500, 20350, 22385, 24623, 27086, 29794, 32767}
var imaIndex = [16]int32{-1, -1, -1, -1, 2, 4, 6, 8, -1, -1, -1, -1, 2, 4, 6, 8}

type imaState struct{ pred, idx int32 }

func (s *imaState) next(n byte) float32 {
	step := imaSteps[s.idx]
	d := step >> 3
	if n&4 != 0 {
		d += step
	}
	if n&2 != 0 {
		d += step >> 1
	}
	if n&1 != 0 {
		d += step >> 2
	}
	if n&8 != 0 {
		s.pred -= d
	} else {
		s.pred += d
	}
	s.pred = min(max(s.pred, -32768), 32767)
	s.idx = min(max(s.idx+imaIndex[n], 0), 88)
	return float32(s.pred) / 32768
}

// decodeRemoteAudio decodes one chunk into interleaved stereo samples.
func decodeRemoteAudio(b []byte) ([]float32, bool) {
	if len(b) < 8 || b[2] > 88 || b[6] > 88 {
		return nil, false
	}
	l := imaState{int32(int16(binary.LittleEndian.Uint16(b))), int32(b[2])}
	r := imaState{int32(int16(binary.LittleEndian.Uint16(b[4:]))), int32(b[6])}
	out := make([]float32, 0, 2*(len(b)-8))
	for _, v := range b[8:] {
		out = append(out, l.next(v&15), r.next(v>>4))
	}
	return out, true
}

// soundPace is how a stream's sound is queued, in frames at its rate.
type soundPace struct {
	rate int
	// pre is held before playing, at the start and after running dry;
	// ahead is handed to the player ahead of what is heard.
	pre, ahead int
	// dry: with nothing queued and no more than this handed over unheard,
	// the sound ran dry. Negative: as soon as nothing is queued.
	dry int
	// More than max queued: the oldest goes, down to keep.
	max, keep int
}

var browserPace = soundPace{rate: remoteAudioRate, pre: remoteAudioPrebuffer, ahead: remoteAudioAhead, dry: -1, max: remoteAudioMax, keep: remoteAudioKeep}

// remoteAudio is the sound's queue, read by the player as its decoder.
type remoteAudio struct {
	pace    soundPace
	mu      sync.Mutex
	q       []float32 // interleaved stereo
	filling bool      // held until the prebuffer is in
	out     int64     // frames handed to the player
	closed  bool
	heard   func() int64 // frames the player has played
}

func newRemoteAudio() *remoteAudio { return newPacedAudio(browserPace) }

func newPacedAudio(p soundPace) *remoteAudio { return &remoteAudio{pace: p, filling: true} }

// push queues a chunk's samples.
func (r *remoteAudio) push(s []float32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.q = append(r.q, s...)
	if len(r.q) > 2*r.pace.max {
		r.q = append(r.q[:0], r.q[len(r.q)-2*r.pace.keep:]...)
	}
}

// reset drops what is queued (another tab).
func (r *remoteAudio) reset() {
	r.mu.Lock()
	r.q, r.filling = r.q[:0], true
	r.mu.Unlock()
}

func (r *remoteAudio) SampleRate() int               { return r.pace.rate }
func (r *remoteAudio) Channels() int                 { return 2 }
func (r *remoteAudio) SetPosition(frame int64) error { return nil }
func (r *remoteAudio) Len() int64                    { return -1 }

// Read waits for sound and for the player to need it: it hands over
// little ahead of what is heard, so a burst waits here, where it can be
// trimmed, not in the player's second-long ring.
func (r *remoteAudio) Read(buf []float32) (int, error) {
	for {
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return 0, io.EOF
		}
		ahead := r.out
		if r.heard != nil {
			ahead -= r.heard()
		}
		if len(r.q) == 0 {
			r.filling = r.filling || r.pace.dry < 0 || ahead <= int64(r.pace.dry)
		} else if r.filling && len(r.q) >= 2*r.pace.pre {
			r.filling = false
		}
		if !r.filling && len(r.q) > 0 && ahead < int64(r.pace.ahead) {
			n := copy(buf[:len(buf)/2*2], r.q)
			r.q = r.q[:copy(r.q, r.q[n:])]
			r.out += int64(n / 2)
			r.mu.Unlock()
			return n, nil
		}
		r.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
}

func (r *remoteAudio) Close() error {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	return nil
}

// remoteAudioOut plays d until stop; nil when there is no output. A
// variable so tests hear nothing.
var remoteAudioOut = func(d *remoteAudio) (setVolume func(float64), stop func()) {
	if audio.Err() != nil {
		return nil, nil
	}
	p := audio.NewPlayer(d)
	d.mu.Lock()
	d.heard = func() int64 { return int64(p.Position().Seconds() * float64(d.pace.rate)) }
	d.mu.Unlock()
	p.Play()
	return func(v float64) { p.SetVolume(v) }, p.Close
}

// sound takes one {type:'audio'} message.
func (l *BrowserLive) sound(msg map[string]any) {
	s, _ := msg["data"].(string)
	if msg["codec"] != "ima-adpcm" || num(msg["rate"]) != remoteAudioRate || num(msg["channels"]) != 2 {
		return
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return
	}
	samples, ok := decodeRemoteAudio(b)
	if !ok {
		return
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	start := l.audio == nil
	if start {
		l.audio = newRemoteAudio()
	}
	a, heard := l.audio, l.st.Sound
	l.st.Sound = true
	l.mu.Unlock()
	a.push(samples)
	if start {
		setVolume, stop := remoteAudioOut(a)
		l.mu.Lock()
		l.setVolume, l.stopAudio = setVolume, stop
		muted, closed := l.st.Muted, l.closed
		l.mu.Unlock()
		if closed && stop != nil {
			stop()
		} else if muted && setVolume != nil {
			setVolume(0)
		}
	}
	if !heard && l.onChange != nil {
		l.onChange()
	}
}

// SetMuted silences the tab here (it still plays there).
func (l *BrowserLive) SetMuted(muted bool) {
	l.mu.Lock()
	l.st.Muted = muted
	setVolume := l.setVolume
	l.mu.Unlock()
	if setVolume != nil {
		v := 1.0
		if muted {
			v = 0
		}
		setVolume(v)
	}
	if l.onChange != nil {
		l.onChange()
	}
}

func (l *BrowserLive) closeSound() {
	l.mu.Lock()
	l.closed = true
	stop, a := l.stopAudio, l.audio
	l.stopAudio = nil
	l.mu.Unlock()
	if stop != nil {
		stop()
	}
	if a != nil {
		a.Close()
	}
}
