package app

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestVcResample(t *testing.T) {
	if got := vcResample(nil, 5); len(got) != 5 || got[0] != 0 || got[4] != 0 {
		t.Fatalf("empty waveform: %v", got)
	}
	if got := vcResample([]float64{.5}, 3); got[0] != .5 || got[2] != .5 {
		t.Fatalf("one amplitude: %v", got)
	}
	// Down: each bar is its bucket's loudest.
	got := vcResample([]float64{0, 1, 0, 0, .5, 0, .2, .3}, 4)
	want := []float32{1, 0, .5, .3}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("down: %v, want %v", got, want)
		}
	}
	// Up: interpolated, the ends kept.
	got = vcResample([]float64{0, 1}, 5)
	want = []float32{0, .25, .5, .75, 1}
	for i := range want {
		if math.Abs(float64(got[i]-want[i])) > 1e-6 {
			t.Fatalf("up: %v, want %v", got, want)
		}
	}
	if got := vcResample([]float64{1, 1}, 0); len(got) != 0 {
		t.Fatalf("no bars: %v", got)
	}
}

func TestVcClock(t *testing.T) {
	for _, c := range []struct {
		d       time.Duration
		elapsed bool
		want    string
	}{
		{4210 * time.Millisecond, false, "0:04"},
		{300 * time.Millisecond, false, "0:01"},
		{0, false, "0:00"},
		{75 * time.Second, false, "1:15"},
		{1900 * time.Millisecond, true, "0:01"},
		{0, true, "0:00"},
	} {
		if got := vcClock(c.d, c.elapsed); got != c.want {
			t.Fatalf("vcClock(%v, %v) = %q, want %q", c.d, c.elapsed, got, c.want)
		}
	}
}

func vcVoiceJSON(url string, ms int) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"url": url, "mediaType": "audio/wav", "durationMs": ms,
		"waveform": []float64{.1, .4, .9, .6, .3, .8, .2, .5}})
	return b
}

func vcWithVoice(m api.Message, url string, ms int) api.Message {
	if m.Metadata.Extra == nil {
		m.Metadata.Extra = map[string]json.RawMessage{}
	}
	m.Metadata.Extra["voice"] = vcVoiceJSON(url, ms)
	return m
}

// The reply's voice arrives after the turn in a message_updated (the
// server's synthesis); it must merge into the shown message, as must one
// arriving mid-stream.
func TestVcMessageUpdatedMergesVoice(t *testing.T) {
	a, ts := liveApp()
	a.handleEvent(ev("thread_generating", map[string]any{"id": "t1", "isGenerating": true}))
	a.handleEvent(ev("message_added", mustMsg("u1", "user", "hi", 0)))
	a.handleEvent(ev("message_added", mustMsg("a1", "assistant", "", 1)))
	a.handleEvent(ev("message_delta", map[string]any{"messageId": "a1", "threadId": "t1", "deltas": []map[string]any{
		{"type": "text_append", "seq": 1, "partIndex": 0, "text": "Hello there"},
	}}))
	a.handleEvent(ev("generation_completed", map[string]any{"threadId": "t1"}))
	a.handleEvent(ev("thread_generating", map[string]any{"id": "t1", "isGenerating": false}))
	if _, ok := ts.data.Messages[1].Voice(); ok {
		t.Fatal("voice before the update")
	}
	a.handleEvent(ev("message_updated", vcWithVoice(mustMsg("a1", "assistant", "Hello there", 1), "/api/gallery/cache/attachment-a1.wav", 2000)))
	m := ts.data.Messages[indexOf(ts.data.Messages, "a1")]
	v, ok := m.Voice()
	if !ok || v.URL != "/api/gallery/cache/attachment-a1.wav" || v.DurationMs != 2000 {
		t.Fatalf("late voice not merged: %+v %v", v, ok)
	}
	if got := messageText(&m); got != "Hello there" {
		t.Fatalf("text changed: %q", got)
	}

	// Mid-stream: the update carries less text than streamed so far; the
	// text stays, the voice merges.
	a.handleEvent(ev("thread_generating", map[string]any{"id": "t1", "isGenerating": true}))
	a.handleEvent(ev("message_added", mustMsg("u2", "user", "more", 2)))
	a.handleEvent(ev("message_added", mustMsg("a2", "assistant", "", 3)))
	a.handleEvent(ev("message_delta", map[string]any{"messageId": "a2", "threadId": "t1", "deltas": []map[string]any{
		{"type": "text_append", "seq": 1, "partIndex": 0, "text": "Streaming a longer reply"},
	}}))
	a.handleEvent(ev("message_updated", vcWithVoice(mustMsg("a2", "assistant", "Stream", 3), "/api/gallery/cache/attachment-a2.wav", 1000)))
	m = ts.data.Messages[indexOf(ts.data.Messages, "a2")]
	if _, ok := m.Voice(); !ok {
		t.Fatal("mid-stream voice not merged")
	}
	if got := messageText(&m); got != "Streaming a longer reply" {
		t.Fatalf("mid-stream text lost: %q", got)
	}
}

// vcTestWAV writes d of silence as a 16 kHz mono 16-bit WAV.
func vcTestWAV(t *testing.T, d time.Duration) string {
	const rate = 16000
	n := int(d.Seconds() * rate)
	b := make([]byte, 44+2*n)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+2*n))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], rate)
	binary.LittleEndian.PutUint32(b[28:], rate*2)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(2*n))
	p := filepath.Join(t.TempDir(), "voice.wav")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func vcWait(t *testing.T, a *App, what string, ok func(s *vcState) bool) {
	t.Helper()
	s := a.vcS()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		s.mu.Lock()
		done := ok(s)
		s.mu.Unlock()
		if done {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// The capsule's layout (button, waveform right of it, duration, the
// transcript under it in the user's bubble; above the reply on the
// assistant's), and its hit targets: the button plays and pauses, a click
// on the waveform seeks there, one capsule plays at a time.
func TestVcCapsuleLayoutAndHitTest(t *testing.T) {
	wav := vcTestWAV(t, 4*time.Second)
	fetched := map[string]int{}
	old := vcFetch
	vcFetch = func(a *App, ctx context.Context, v api.Voice) (string, error) {
		fetched[v.URL]++
		return wav, nil
	}
	defer func() { vcFetch = old }()

	a, _ := liveApp()
	t.Cleanup(func() { // before the temp dir goes: Windows keeps a playing file open
		a.vcStop()
		time.Sleep(z2TtsTeardown + 100*time.Millisecond)
	})
	a.handleEvent(ev("message_added", vcWithVoice(mustMsg("u1", "user", "hello transcript", 0), "/api/gallery/cache/attachment-u1.wav", 4000)))
	a.handleEvent(ev("message_added", vcWithVoice(mustMsg("a1", "assistant", "The reply text", 1), "/api/gallery/cache/attachment-a1.wav", 4000)))
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Frame()

	plays := tt.FindAll("Play")
	if len(plays) != 2 {
		t.Fatalf("want 2 capsule buttons, got %d (%v)", len(plays), tt.Texts())
	}
	userBtn, asstBtn := plays[0], plays[1]
	if userBtn.W < 33 || userBtn.W > 37 || userBtn.H != userBtn.W {
		t.Fatalf("button not a ~34pt circle: %+v", userBtn)
	}
	if len(tt.FindAll("0:04")) != 2 {
		t.Fatalf("durations missing: %v", tt.Texts())
	}
	tr, ok := tt.Find("hello transcript")
	if !ok {
		t.Fatalf("transcript missing: %v", tt.Texts())
	}
	if tr.Y < userBtn.Y+userBtn.H-1 {
		t.Fatalf("transcript %+v not under the capsule %+v", tr, userBtn)
	}
	reply, ok := tt.Find("The reply text")
	if !ok {
		t.Fatalf("reply missing: %v", tt.Texts())
	}
	if reply.Y < asstBtn.Y+asstBtn.H-1 {
		t.Fatalf("reply %+v not under its capsule %+v", reply, asstBtn)
	}
	dur, _ := tt.Find("0:04")
	if dur.X < userBtn.X+userBtn.W+vcWaveMinW {
		t.Fatalf("duration %+v not right of the waveform (button %+v)", dur, userBtn)
	}

	// The button plays the assistant's capsule.
	tt.ClickAt(asstBtn.X+asstBtn.W/2, asstBtn.Y+asstBtn.H/2)
	vcWait(t, a, "a1 playing", func(s *vcState) bool { return s.id == "a1" && s.stat == "playing" })
	tt.Frame()
	if _, ok := tt.Find("Pause"); !ok {
		t.Fatalf("no Pause button while playing: %v", tt.Texts())
	}
	// A second click pauses.
	tt.ClickAt(asstBtn.X+asstBtn.W/2, asstBtn.Y+asstBtn.H/2)
	s := a.vcS()
	s.mu.Lock()
	if s.stat != "paused" || s.pl == nil || s.pl.Playing() {
		s.mu.Unlock()
		t.Fatalf("not paused: %q", s.stat)
	}
	s.mu.Unlock()

	// A click halfway along the user's waveform starts that capsule there,
	// and stops the other.
	wx := userBtn.X + userBtn.W + 9.75
	ww := vcWaveWidth(4 * time.Second)
	tt.ClickAt(wx+ww/2, userBtn.Y+userBtn.H/2)
	vcWait(t, a, "u1 playing", func(s *vcState) bool { return s.id == "u1" && s.stat == "playing" })
	s.mu.Lock()
	pos := s.pl.Position()
	s.mu.Unlock()
	if pos < 1500*time.Millisecond || pos > 3500*time.Millisecond {
		t.Fatalf("seek landed at %v, want about 2s", pos)
	}
	tt.Frame()
	if n := len(tt.FindAll("Pause")); n != 1 {
		t.Fatalf("%d capsules playing, want 1", n)
	}
	if fetched["/api/gallery/cache/attachment-u1.wav"] != 1 || fetched["/api/gallery/cache/attachment-a1.wav"] != 1 {
		t.Fatalf("fetches: %v", fetched)
	}

	// Stopping (dictation, read-aloud) resets it.
	a.vcStop()
	tt.Frame()
	if len(tt.FindAll("Play")) != 2 {
		t.Fatalf("stop did not reset: %v", tt.Texts())
	}
}

// Audio that would not decode leaves its capsule's button disabled.
func TestVcUndecodableDisables(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.wav")
	if err := os.WriteFile(bad, []byte("not audio at all, not even close"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := vcFetch
	vcFetch = func(a *App, ctx context.Context, v api.Voice) (string, error) {
		p := filepath.Join(filepath.Dir(bad), "copy.wav")
		b, _ := os.ReadFile(bad)
		return p, os.WriteFile(p, b, 0o644)
	}
	defer func() { vcFetch = old }()
	a, _ := liveApp()
	a.handleEvent(ev("message_added", vcWithVoice(mustMsg("u1", "user", "spoken", 0), "/api/gallery/cache/attachment-bad.wav", 1000)))
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Frame()
	if err := tt.Click("Play"); err != nil {
		t.Fatal(err)
	}
	vcWait(t, a, "decode failure", func(s *vcState) bool { return s.failed["/api/gallery/cache/attachment-bad.wav"] && s.stat == "" })
	tt.Frame()
	if err := tt.Click("Play"); err != nil {
		t.Fatal(err)
	}
	s := a.vcS()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stat != "" {
		t.Fatalf("a disabled capsule started: %q", s.stat)
	}
}

// An AAC voice note (what the phones record) decodes on this OS: through
// AudioToolbox on macOS, Media Foundation on Windows, ffmpeg on Linux
// when it is installed (otherwise the capsule is disabled, as vcCanPlay
// says).
func TestVcOpenM4A(t *testing.T) {
	if !vcCanPlay(".m4a") {
		t.Skip("no AAC decoder here (Linux without ffmpeg); the capsule shows disabled")
	}
	pl, err := vcOpen(filepath.Join("testdata", "vc_voice_1s.m4a"))
	if err != nil {
		t.Fatal(err)
	}
	defer pl.Close()
	if d := pl.Duration(); d < 900*time.Millisecond || d > 1200*time.Millisecond {
		t.Fatalf("duration %v, want about 1s", d)
	}
}

func TestVcLoadErrors(t *testing.T) {
	old := vcFetch
	defer func() { vcFetch = old }()

	fetchErr := os.ErrNotExist
	vcFetch = func(*App, context.Context, api.Voice) (string, error) {
		return "", fetchErr
	}
	if pl, decodeErr, err := vcLoad(nil, context.Background(), api.Voice{URL: "/api/gallery/cache/missing.wav"}); pl != nil || decodeErr || err != fetchErr {
		t.Fatalf("fetch error: pl=%v decodeErr=%v err=%v, want nil/false/%v", pl, decodeErr, err, fetchErr)
	}

	bad := filepath.Join(t.TempDir(), "bad.wav")
	if err := os.WriteFile(bad, []byte("not audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	vcFetch = func(*App, context.Context, api.Voice) (string, error) {
		return bad, nil
	}
	if pl, decodeErr, err := vcLoad(nil, context.Background(), api.Voice{URL: "/api/gallery/cache/bad.wav"}); pl != nil || !decodeErr || err == nil {
		t.Fatalf("decode error: pl=%v decodeErr=%v err=%v, want nil/true/non-nil", pl, decodeErr, err)
	}
	if _, err := os.Stat(bad); !os.IsNotExist(err) {
		t.Fatalf("bad downloaded file was not removed: %v", err)
	}
}

