package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// spFakeInput is a microphone the test feeds by hand.
type spFakeInput struct {
	voice    bool
	onFrames func([]float32)
	mu       sync.Mutex
	closed   bool
}

func (f *spFakeInput) feed(s []float32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.onFrames(s)
	}
}

func (f *spFakeInput) Close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
}

func (f *spFakeInput) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

// spFakeOpener records the inputs opened; a plain open fails with plainErr.
type spFakeOpener struct {
	mu       sync.Mutex
	inputs   []*spFakeInput
	plainErr error
	opened   chan *spFakeInput
}

func newSpFakeOpener() *spFakeOpener { return &spFakeOpener{opened: make(chan *spFakeInput, 4)} }

func (o *spFakeOpener) open(voice bool, onFrames func([]float32)) (spSource, error) {
	if !voice && o.plainErr != nil {
		o.opened <- nil
		return nil, o.plainErr
	}
	in := &spFakeInput{voice: voice, onFrames: onFrames}
	o.mu.Lock()
	o.inputs = append(o.inputs, in)
	o.mu.Unlock()
	o.opened <- in
	return in, nil
}

func (o *spFakeOpener) next(t *testing.T) *spFakeInput {
	t.Helper()
	select {
	case in := <-o.opened:
		return in
	case <-time.After(5 * time.Second):
		t.Fatal("no input opened")
		return nil
	}
}

func (o *spFakeOpener) none(t *testing.T) {
	t.Helper()
	select {
	case in := <-o.opened:
		t.Fatalf("an input opened: %+v", in)
	case <-time.After(100 * time.Millisecond):
	}
}

// spRecorder collects what the recording gets.
type spRecorder struct {
	mu  sync.Mutex
	pcm []float32
}

func (r *spRecorder) onFrames(s []float32) {
	r.mu.Lock()
	r.pcm = append(r.pcm, s...)
	r.mu.Unlock()
}

func (r *spRecorder) len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pcm)
}

func spTone(n int, v float32) []float32 {
	s := make([]float32, n)
	for i := range s {
		if i%2 == 0 {
			s[i] = v
		} else {
			s[i] = -v
		}
	}
	return s
}

func spWaitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	end := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// X: @gpt666666: dictation lit the mic and recorded, but the voice
// processing input gave only zeros, so nothing came back. After 1.5 s of
// silence the recording carries on from a plain input.
func TestSpGuardedSilentVoiceInputTurnsPlain(t *testing.T) {
	o := newSpFakeOpener()
	rec := &spRecorder{}
	src, err := spOpenGuarded(o.open, rec.onFrames)
	if err != nil {
		t.Fatal(err)
	}
	voice := o.next(t)
	if !voice.voice {
		t.Fatal("first input is not voice-processed")
	}
	frame := spRate / 100
	for range spSilentProbe/frame - 1 {
		voice.feed(make([]float32, frame))
	}
	o.none(t) // under 1.5 s: still the voice input
	voice.feed(make([]float32, frame))
	plain := o.next(t)
	if plain.voice {
		t.Fatal("fallback input is voice-processed")
	}
	spWaitFor(t, "voice input closed", voice.isClosed)
	before := rec.len()
	voice.feed(spTone(frame, 0.1)) // a late callback of the old input
	if rec.len() != before {
		t.Fatal("the closed voice input still records")
	}
	plain.feed(spTone(frame, 0.1))
	if rec.len() != before+frame {
		t.Fatalf("plain input's samples: %d, want %d", rec.len()-before, frame)
	}
	src.Close()
	if !plain.isClosed() {
		t.Fatal("Close left the plain input open")
	}
}

func TestSpGuardedVoiceInputWithSoundStays(t *testing.T) {
	o := newSpFakeOpener()
	rec := &spRecorder{}
	src, err := spOpenGuarded(o.open, rec.onFrames)
	if err != nil {
		t.Fatal(err)
	}
	voice := o.next(t)
	frame := spRate / 100
	voice.feed(spTone(frame, 0.01))
	for range 2 * spSilentProbe / frame {
		voice.feed(make([]float32, frame)) // a pause after speech
	}
	o.none(t)
	if want := frame + 2*spSilentProbe/frame*frame; rec.len() != want {
		t.Fatalf("recorded %d samples, want %d", rec.len(), want)
	}
	src.Close()
	if !voice.isClosed() {
		t.Fatal("Close left the voice input open")
	}
}

func TestSpGuardedKeepsVoiceInputWhenPlainFails(t *testing.T) {
	o := newSpFakeOpener()
	o.plainErr = errors.New("no plain input")
	rec := &spRecorder{}
	src, err := spOpenGuarded(o.open, rec.onFrames)
	if err != nil {
		t.Fatal(err)
	}
	voice := o.next(t)
	frame := spRate / 100
	for range spSilentProbe / frame {
		voice.feed(make([]float32, frame))
	}
	if in := o.next(t); in != nil {
		t.Fatal("plain open should have failed")
	}
	src.(*spGuarded).mu.Lock()
	done := src.(*spGuarded).done
	src.(*spGuarded).mu.Unlock()
	<-done
	before := rec.len()
	voice.feed(spTone(frame, 0.1))
	if rec.len() != before+frame {
		t.Fatal("the voice input stopped recording after a failed switch")
	}
	src.Close()
	if !voice.isClosed() {
		t.Fatal("Close left the voice input open")
	}
}

func TestSpGuardedCloseDuringSwitch(t *testing.T) {
	gate := make(chan struct{})
	o := newSpFakeOpener()
	open := func(voice bool, onFrames func([]float32)) (spSource, error) {
		if !voice {
			<-gate
		}
		return o.open(voice, onFrames)
	}
	src, err := spOpenGuarded(open, (&spRecorder{}).onFrames)
	if err != nil {
		t.Fatal(err)
	}
	voice := o.next(t)
	frame := spRate / 100
	for range spSilentProbe / frame {
		voice.feed(make([]float32, frame))
	}
	closed := make(chan struct{})
	go func() { src.Close(); close(closed) }()
	spWaitFor(t, "voice input closed", voice.isClosed)
	close(gate)
	plain := o.next(t)
	<-closed
	if !plain.isClosed() {
		t.Fatal("an input opened during Close stays open")
	}
}

type spStubTranscriber struct{ text string }

func (s *spStubTranscriber) Init(string) error                         { return nil }
func (s *spStubTranscriber) Transcribe([]byte, string) (string, error) { return s.text, nil }
func (s *spStubTranscriber) Close()                                    {}

// spStopWith runs spStop over pcm and returns the error it shows (or the
// draft when it inserted text).
func spStopWith(t *testing.T, a *App, pcm []float32) (err, draft string) {
	t.Helper()
	posted := make(chan func(), 4)
	a.post = func(fn func()) { posted <- fn }
	a.sp.phase, a.sp.key, a.sp.pcm = spRecording, "k", pcm
	a.spStop()
	select {
	case fn := <-posted:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("spStop never finished")
	}
	if a.sp.phase != spIdle {
		t.Fatalf("phase = %v", a.sp.phase)
	}
	return a.sp.err, a.draft["k"]
}

func TestSpStopSilentRecordingSaysSo(t *testing.T) {
	a := New()
	tr := &spStubTranscriber{text: "should not be asked"}
	a.sp.tr = tr
	err, draft := spStopWith(t, a, make([]float32, spRate))
	if !strings.HasPrefix(err, "The microphone sent only silence") || draft != "" {
		t.Fatalf("err %q, draft %q", err, draft)
	}
}

func TestSpStopNoSpeechSaysSo(t *testing.T) {
	a := New()
	a.sp.tr = &spStubTranscriber{text: "  "}
	err, draft := spStopWith(t, a, spTone(spRate, 0.05))
	if err != "No speech recognized" || draft != "" {
		t.Fatalf("err %q, draft %q", err, draft)
	}
	a.sp.err = ""
	a.sp.tr = &spStubTranscriber{text: "hello"}
	err, draft = spStopWith(t, a, spTone(spRate, 0.05))
	if err != "" || draft != "hello" {
		t.Fatalf("err %q, draft %q", err, draft)
	}
}

// Cloud dictation: an empty transcript from the provider and the
// provider's error both reach the mic's tooltip.
func TestSpStopCloudEmptyAndError(t *testing.T) {
	var reply func(w http.ResponseWriter)
	var got []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/speech/transcribe" {
			http.NotFound(w, r)
			return
		}
		got = make([]byte, r.ContentLength)
		_, _ = r.Body.Read(got)
		reply(w)
	}))
	defer srv.Close()
	a := New()
	a.ctx = context.Background()
	a.client = api.NewClient(srv.URL)
	a.sp.cloud = true

	reply = func(w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]any{"text": "", "language": "zh"})
	}
	err, _ := spStopWith(t, a, spTone(spRate, 0.05))
	if err != "No speech recognized" {
		t.Fatalf("empty transcript: err %q", err)
	}
	if len(got) < 44 || string(got[:4]) != "RIFF" {
		t.Fatalf("server got no WAV: %d bytes", len(got))
	}

	reply = func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "Doubao: HTTP 403 requested resource not granted"})
	}
	err, _ = spStopWith(t, a, spTone(spRate, 0.05))
	if !strings.Contains(err, "Doubao: HTTP 403 requested resource not granted") {
		t.Fatalf("provider error: err %q", err)
	}
}

// #967: on Windows the Voice Capture DSP opened and held the microphone
// for about a second, then ended without delivering a frame, so every
// dictation said "No audio data captured". A voice input that delivers
// nothing is reopened as a plain one.
func TestSpGuardedStarvedVoiceInputTurnsPlain(t *testing.T) {
	old := spStallAfter
	spStallAfter = 30 * time.Millisecond
	t.Cleanup(func() { spStallAfter = old })
	o := newSpFakeOpener()
	rec := &spRecorder{}
	src, err := spOpenGuarded(o.open, rec.onFrames)
	if err != nil {
		t.Fatal(err)
	}
	voice := o.next(t)
	plain := o.next(t) // nothing came from the voice input
	if plain.voice {
		t.Fatal("fallback input is voice-processed")
	}
	spWaitFor(t, "voice input closed", voice.isClosed)
	frame := spRate / 100
	plain.feed(spTone(frame, 0.1))
	if rec.len() != frame {
		t.Fatalf("recorded %d, want %d", rec.len(), frame)
	}
	src.Close()
	if !plain.isClosed() {
		t.Fatal("Close left the plain input open")
	}
}

// A voice input that delivered sound and then stopped is reopened as a
// plain one too; one that keeps delivering stays.
func TestSpGuardedStalledVoiceInputTurnsPlain(t *testing.T) {
	old := spStallAfter
	spStallAfter = 150 * time.Millisecond
	t.Cleanup(func() { spStallAfter = old })
	o := newSpFakeOpener()
	rec := &spRecorder{}
	src, err := spOpenGuarded(o.open, rec.onFrames)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	voice := o.next(t)
	frame := spRate / 100
	end := time.Now().Add(600 * time.Millisecond)
	for time.Now().Before(end) {
		voice.feed(spTone(frame, 0.1))
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case in := <-o.opened:
		t.Fatalf("a delivering voice input was replaced by %+v", in)
	default:
	}
	plain := o.next(t) // it stopped
	if plain.voice {
		t.Fatal("fallback input is voice-processed")
	}
	spWaitFor(t, "voice input closed", voice.isClosed)
}

// Closing the recording stops the watch: no input opens afterwards.
func TestSpGuardedCloseStopsWatch(t *testing.T) {
	old := spStallAfter
	spStallAfter = 20 * time.Millisecond
	t.Cleanup(func() { spStallAfter = old })
	o := newSpFakeOpener()
	src, err := spOpenGuarded(o.open, (&spRecorder{}).onFrames)
	if err != nil {
		t.Fatal(err)
	}
	o.next(t)
	src.Close()
	o.none(t)
}

// #932: when a voice-processed input opens without delivering a single frame
// (for example Voice Capture DSP on an idle Bluetooth A2DP sink), spGuarded
// falls back after spFirstFrameAfter rather than waiting the full 1.5 s
// mid-stream spStallAfter.
func TestSpGuardedInitialStarvationUsesFastTimeout(t *testing.T) {
	oldStall, oldFirst := spStallAfter, spFirstFrameAfter
	spStallAfter = 2 * time.Second
	spFirstFrameAfter = 40 * time.Millisecond
	t.Cleanup(func() {
		spStallAfter = oldStall
		spFirstFrameAfter = oldFirst
	})
	o := newSpFakeOpener()
	rec := &spRecorder{}
	start := time.Now()
	src, err := spOpenGuarded(o.open, rec.onFrames)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	voice := o.next(t)
	plain := o.next(t)
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Fatalf("initial fallback took %v, want well under spStallAfter (%v)", elapsed, spStallAfter)
	}
	if plain.voice {
		t.Fatal("fallback input is voice-processed")
	}
	spWaitFor(t, "voice input closed", voice.isClosed)
}
