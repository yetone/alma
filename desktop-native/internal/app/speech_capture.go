package app

import (
	"encoding/binary"
	"errors"
	"log"
	"math"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/audio"
)

// Speech input's audio: where it is recorded from (the microphone through
// mygo's audio.OpenInput; tests swap in a synthetic source), the level the
// SoundWave shows, and the WAV Whisper is given.

// spRate is the rate recorded at: the AudioContext's default, which the
// analyser in SpeechInputAction measures at and the recording decodes to.
const spRate = 48000

// spWhisperRate is what Whisper takes (WHISPER_SAMPLE_RATE).
const spWhisperRate = 16000

// spSource is a recording in progress.
type spSource interface{ Close() }

// spGuard remembers a recent fallback to a plain input so an idle render
// device does not make every dictation stall before switching (#932).
var spGuard = &spVoiceGuard{}

// spOpenSource starts recording mono float32 at spRate; onFrames runs on
// the source's own goroutine. Tests replace it.
var spOpenSource = func(onFrames func([]float32)) (spSource, error) {
	return spGuard.open(spOpenInput, onFrames)
}

// spOpenInput opens the microphone, through the system's voice processing
// or as a plain input. Tests replace it.
var spOpenInput = func(voice bool, onFrames func([]float32)) (spSource, error) {
	in, err := audio.OpenInput(audio.InputOptions{SampleRate: spRate, VoiceProcessing: voice}, onFrames)
	if err != nil {
		return nil, err
	}
	return in, nil
}

// spSilence is the peak below which samples are taken for silence: about
// -74 dBFS, under any real microphone's noise floor.
const spSilence = 2e-4

// spSilentProbe is how much of a voice-processed recording may be silence
// before it is reopened as a plain input: 1.5 s.
const spSilentProbe = spRate * 3 / 2

// spPlainCooldown is how long dictation opens a plain input directly
// after the voice-processed input had to fall back, so an idle render
// device (such as a Windows Bluetooth A2DP speaker with no active
// playback) does not stall every recording before switching (#932).
const spPlainCooldown = 5 * time.Minute

// spDefaultStallAfter returns how long watch waits for frames before
// falling back to a plain input. On Windows the Voice Capture DSP finishes
// setup before returning, so an idle render device produces zero frames
// right away; waiting 1.5 s clips the beginning of speech (#932).
func spDefaultStallAfter(goos string) time.Duration {
	if goos == "windows" {
		return 300 * time.Millisecond
	}
	return 1500 * time.Millisecond
}

// spStallAfter is how long a voice-processed input may go without
// delivering anything before it is reopened as a plain input. Tests
// shorten it.
var spStallAfter = spDefaultStallAfter(runtime.GOOS)

// spVoiceGuard skips voice processing for a cooldown window after a
// guarded recording had to fall back to a plain input, then re-probes
// voice processing once the window expires.
type spVoiceGuard struct {
	mu         sync.Mutex
	plainUntil time.Time
	now        func() time.Time
	cooldown   time.Duration
}

func (g *spVoiceGuard) timeNow() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

func (g *spVoiceGuard) ttl() time.Duration {
	if g.cooldown > 0 {
		return g.cooldown
	}
	return spPlainCooldown
}

func (g *spVoiceGuard) skipVoice() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.plainUntil.IsZero() && g.timeNow().Before(g.plainUntil)
}

func (g *spVoiceGuard) noteFallback() {
	g.mu.Lock()
	g.plainUntil = g.timeNow().Add(g.ttl())
	g.mu.Unlock()
}

func (g *spVoiceGuard) reset() {
	g.mu.Lock()
	g.plainUntil = time.Time{}
	g.mu.Unlock()
}

func (g *spVoiceGuard) open(open func(voice bool, onFrames func([]float32)) (spSource, error), onFrames func([]float32)) (spSource, error) {
	if g.skipVoice() {
		src, err := open(false, onFrames)
		if err != nil {
			g.reset()
			return nil, err
		}
		return src, nil
	}
	return spOpenGuardedWith(open, onFrames, g.noteFallback)
}

// spSilent reports whether every sample is under spSilence.
func spSilent(samples []float32) bool {
	for _, v := range samples {
		if v > spSilence || v < -spSilence {
			return false
		}
	}
	return true
}

// spGuarded is a recording through voice processing that turns into a
// plain one when the processed input gives nothing but silence. On some
// Macs (an aggregate or Bluetooth input, another app holding the voice
// unit) VoiceProcessingIO opens fine, lights the mic indicator, and
// delivers zeros, so dictation sent an empty recording and got no text
// back (X: @gpt666666).
type spGuarded struct {
	mu         sync.Mutex
	cur        spSource
	closed     bool
	switched   atomic.Bool
	done       chan struct{} // closed when a switch finished, nil before one
	seen       int           // samples of the voice input; its goroutine only
	fed        atomic.Int64  // the voice input's callbacks so far
	stop       chan struct{} // closed by Close
	onFallback func()        // called once a switch to plain input succeeds
}

func spOpenGuarded(open func(voice bool, onFrames func([]float32)) (spSource, error), onFrames func([]float32)) (spSource, error) {
	return spOpenGuardedWith(open, onFrames, nil)
}

func spOpenGuardedWith(open func(voice bool, onFrames func([]float32)) (spSource, error), onFrames func([]float32), onFallback func()) (spSource, error) {
	g := &spGuarded{stop: make(chan struct{}), onFallback: onFallback}
	src, err := open(true, func(s []float32) {
		if g.switched.Load() {
			return // a plain input records from here on
		}
		g.fed.Add(1)
		onFrames(s)
		if g.seen < 0 {
			return // sound came: this input is fine
		}
		if !spSilent(s) {
			g.seen = -1
			return
		}
		if g.seen += len(s); g.seen >= spSilentProbe {
			g.seen = -1
			g.switchPlain(open, onFrames)
		}
	})
	if err != nil {
		return nil, err
	}
	g.mu.Lock()
	g.cur = src
	g.mu.Unlock()
	go g.watch(open, onFrames)
	return g, nil
}

// watch turns the recording plain when the voice input stops delivering
// audio altogether, which the silence probe cannot see: on Windows the
// Voice Capture DSP opened, held the microphone for about a second, then
// its ProcessOutput failed and the input ended without a frame, so every
// dictation said "No audio data captured" (#967).
func (g *spGuarded) watch(open func(bool, func([]float32)) (spSource, error), onFrames func([]float32)) {
	t := time.NewTicker(spStallAfter)
	defer t.Stop()
	var last int64
	for {
		select {
		case <-g.stop:
			return
		case <-t.C:
		}
		if g.switched.Load() {
			return
		}
		if n := g.fed.Load(); n != last {
			last = n
			continue
		}
		log.Printf("[speech] the voice-processed input stopped delivering audio; recording from a plain input")
		g.switchPlain(open, onFrames)
		return
	}
}

// switchPlain opens a plain input and closes the voice one, off the
// voice input's own thread: closing an input waits for its callback.
func (g *spGuarded) switchPlain(open func(bool, func([]float32)) (spSource, error), onFrames func([]float32)) {
	g.mu.Lock()
	if g.closed || g.done != nil {
		g.mu.Unlock()
		return
	}
	done := make(chan struct{})
	g.done = done
	g.mu.Unlock()
	// The voice input's samples stop counting now, so the two never
	// interleave in the recording.
	g.switched.Store(true)
	go func() {
		defer close(done)
		plain, err := open(false, onFrames)
		if err != nil {
			g.switched.Store(false) // keep the voice input; the silence is reported at stop
			return
		}
		g.mu.Lock()
		if g.closed {
			g.mu.Unlock()
			plain.Close()
			return
		}
		old := g.cur
		g.cur = plain
		g.mu.Unlock()
		if g.onFallback != nil {
			g.onFallback()
		}
		if old != nil {
			old.Close()
		}
	}()
}

// Close stops whichever input records, and waits for a switch under way.
func (g *spGuarded) Close() {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	g.closed = true
	close(g.stop)
	cur, done := g.cur, g.done
	g.mu.Unlock()
	if cur != nil {
		cur.Close()
	}
	if done != nil {
		<-done
	}
}

// spMicAccess and spRequestMic are request-microphone-permission
// (main.ts): macOS asks the user; elsewhere access is granted up front.
var (
	spMicAccess  = audio.MicrophoneAccess
	spRequestMic = audio.RequestMicrophoneAccess
)

// spOpenMicSettings is open-microphone-settings: the system's microphone
// privacy page.
var spOpenMicSettings = func() {
	switch runtime.GOOS {
	case "darwin":
		openExternal("x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone")
	case "windows":
		openExternal("ms-settings:privacy-microphone")
	case "linux":
		// GNOME's sound settings, where there are any.
		if p, err := exec.LookPath("gnome-control-center"); err == nil {
			_ = exec.Command(p, "sound").Start()
		}
	}
}

// spMicDenied reports whether err is the system refusing the microphone.
func spMicDenied(err error) bool { return errors.Is(err, audio.ErrMicrophoneDenied) }

// spLevelWindow is the analyser's fftSize: the samples one level reads.
const spLevelWindow = 256

// spLevel is calculateRMS + normalizeRMS over the latest samples, read as
// getByteTimeDomainData does (bytes around 128).
func spLevel(samples []float32) float32 {
	if len(samples) == 0 {
		return 0
	}
	var sum, peak float64
	for _, s := range samples {
		b := math.Floor(128 * (1 + float64(s)))
		b = min(255, max(0, b))
		v := (b - 128) / 128
		sum += v * v
		peak = max(peak, math.Abs(v))
	}
	rms := math.Sqrt(sum/float64(len(samples)))*0.7 + peak*0.3
	return float32(min(1, max(0.02, math.Pow(rms*15, 1.2))))
}

// spResample is resampleAudio (whisper-service.ts): linear interpolation.
func spResample(in []float32, from, to int) []float32 {
	if from == to || len(in) == 0 {
		return in
	}
	ratio := float64(from) / float64(to)
	n := int(math.Round(float64(len(in)) / ratio))
	out := make([]float32, n)
	for i := range out {
		src := float64(i) * ratio
		lo := int(math.Floor(src))
		hi := min(lo+1, len(in)-1)
		lo = min(lo, len(in)-1)
		t := float32(src - float64(lo))
		out[i] = in[lo]*(1-t) + in[hi]*t
	}
	return out
}

// spWAV encodes mono samples as a 16-bit PCM WAV, scaled as
// whisper-service.ts converts to Int16.
func spWAV(samples []float32, rate int) []byte {
	data := len(samples) * 2
	b := make([]byte, 44+data)
	copy(b[0:], "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+data))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1) // PCM
	binary.LittleEndian.PutUint16(b[22:], 1) // mono
	binary.LittleEndian.PutUint32(b[24:], uint32(rate))
	binary.LittleEndian.PutUint32(b[28:], uint32(rate*2))
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(data))
	for i, s := range samples {
		s = min(1, max(-1, s))
		var v int16
		if s < 0 {
			v = int16(s * 32768)
		} else {
			v = int16(s * 32767)
		}
		binary.LittleEndian.PutUint16(b[44+i*2:], uint16(v))
	}
	return b
}
