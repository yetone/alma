package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// step is one update of a dictation, after an edit of the draft.
type qaStep struct {
	edit         func(string) string
	commit, tail string // the whole commit so far
	want         string
}

func TestQaText(t *testing.T) {
	rep := func(a, b string) func(string) string {
		return func(s string) string { return strings.Replace(s, a, b, 1) }
	}
	for name, tc := range map[string]struct {
		draft string
		steps []qaStep
	}{
		"the tail is replaced": {"", []qaStep{
			{nil, "", " hello word", "hello word"},
			{nil, " hello", " world and", "hello world and"},
			{nil, " hello world", "", "hello world"},
		}},
		"after a draft": {"Note:", []qaStep{
			{nil, "", "one", "Note: one"},
			{nil, "one", " two", "Note: one two"},
			{nil, "", "", "Note:"},
		}},
		"after a newline": {"Note:\n", []qaStep{{nil, "一", "二", "Note:\n一二"}}},
		"an edit before it": {"ab", []qaStep{
			{nil, "one", " two", "ab one two"},
			{rep("ab", "abcd"), "one two", " three", "abcd one two three"},
			{rep("abcd ", ""), "one two three", "", "one two three"},
		}},
		"an edit after it": {"", []qaStep{
			{nil, "one", " two", "one two"},
			{func(s string) string { return s + "!" }, "one two", " three", "one two three!"},
		}},
		"an edit of the final part": {"", []qaStep{
			{nil, "wan", " two", "wan two"},
			{rep("wan", "one"), "wan too", " three", "one too three"},
			{nil, "wan too three", "", "one too three"},
		}},
		"an edit of the tail": {"", []qaStep{
			{nil, "one", " too", "one too"},
			{rep("too", "two"), "one too", " three", "one two three"},
			{nil, "one too three four", "", "one two three four"},
		}},
		"the final part of a draft": {"x", []qaStep{
			{nil, "wan", " two", "x wan two"},
			{rep("wan", "one"), "wan too", " three", "x one too three"},
		}},
		"sent meanwhile": {"hi", []qaStep{
			{nil, "one", " two", "hi one two"},
			{func(string) string { return "" }, "one two", " three", "three"},
			{nil, "one two three", " four", "three four"},
		}},
		"withdrawn then sent": {"hi", []qaStep{
			{nil, "", "uh", "hi uh"},
			{nil, "", "", "hi"},
			{func(string) string { return "" }, "one", "", "one"},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			var q qaText
			d := tc.draft
			for i, s := range tc.steps {
				if s.edit != nil {
					d = s.edit(d)
				}
				if d, _ = q.put(d, s.commit, s.tail, 0); d != s.want {
					t.Fatalf("step %d: %q, want %q", i, d, s.want)
				}
			}
		})
	}
}

func TestQaTextCaret(t *testing.T) {
	var q qaText
	d, at := q.put("ab", "one", " two", 2)
	if at != 10 || d != "ab one two" {
		t.Fatalf("caret at the end: %q %d", d, at)
	}
	if _, at = q.put(d, "one two", " three", 1); at != 1 {
		t.Fatalf("caret before the dictation moved to %d", at)
	}
}

type qaFakeEngine struct {
	mu        sync.Mutex
	loadGate  chan struct{}
	loadErr   error
	streamErr error
	model     string
	lang      string
	chunk     int
	pushed    int
	canceled  bool
	on        func(commit, tail string)
	final     string
	wavs      int
}

func (f *qaFakeEngine) Load(m string) error {
	if f.loadGate != nil {
		<-f.loadGate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.model = m
	return f.loadErr
}

func (f *qaFakeEngine) Stream(lang string, chunk, rate int, on func(commit, tail string)) qaStream {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lang, f.chunk, f.on = lang, chunk, on
	return f
}

func (f *qaFakeEngine) Push(s []float32) { f.mu.Lock(); f.pushed += len(s); f.mu.Unlock() }
func (f *qaFakeEngine) Finish() (string, error) {
	return f.final, f.streamErr
}
func (f *qaFakeEngine) Cancel() { f.mu.Lock(); f.canceled = true; f.mu.Unlock() }
func (f *qaFakeEngine) Transcribe(wav []byte, lang string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.wavs++
	f.lang = lang
	return "whole text", nil
}
func (f *qaFakeEngine) Close() {}

type qaFakeMic struct{}

func (qaFakeMic) Close() {}

// qaRig is an app dictating with a fake engine and microphone; run waits
// for ok on the UI's queue.
type qaRig struct {
	a    *App
	eng  *qaFakeEngine
	mic  func([]float32)
	post chan func()
}

func newQaRig(t *testing.T, whisper map[string]any) *qaRig {
	r := &qaRig{a: New(), eng: &qaFakeEngine{final: "one two three"}, post: make(chan func(), 1024)}
	r.a.post = func(fn func()) { r.post <- fn }
	oldEng, oldSrc, oldAcc, oldSup := qaNewEngine, spOpenSource, spMicAccess, qaSupported
	qaNewEngine = func(context.Context) qaEngine { return r.eng }
	spOpenSource = func(on func([]float32)) (spSource, error) { r.mic = on; return qaFakeMic{}, nil }
	spMicAccess = func() string { return "granted" }
	qaSupported = func() bool { return true }
	t.Cleanup(func() { qaNewEngine, spOpenSource, spMicAccess, qaSupported = oldEng, oldSrc, oldAcc, oldSup })
	whisper["enabled"], whisper["provider"] = true, qaProvider
	r.a.client = api.NewClient("http://127.0.0.1:1")
	r.a.ctx = t.Context()
	r.a.current = "k"
	r.a.settingsTree = map[string]any{"whisper": whisper}
	return r
}

func (r *qaRig) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	end := time.After(5 * time.Second)
	for !ok() {
		select {
		case fn := <-r.post:
			fn()
		case <-end:
			t.Fatalf("never: %s", what)
		}
	}
}

func TestQaDictation(t *testing.T) {
	r := newQaRig(t, map[string]any{"quickasrChunk": 3.0, "language": "ru"})
	r.eng.loadGate = make(chan struct{})
	r.a.spStart("k")
	r.until(t, "recording", func() bool { return r.a.sp.phase == spRecording })
	r.mic(spTone(spRate/2, 0.05)) // spoken before the model is ready
	close(r.eng.loadGate)
	r.until(t, "the backlog", func() bool {
		time.Sleep(time.Millisecond)
		select {
		case fn := <-r.post:
			fn()
		default:
		}
		r.eng.mu.Lock()
		defer r.eng.mu.Unlock()
		return r.eng.pushed == spRate/2 || func() bool { r.post <- func() {}; return false }()
	})
	if r.eng.model != qaRecommended(i18n.Tag()) || r.eng.chunk != 3 || r.eng.lang != "auto" {
		t.Fatalf("model %q chunk %d language %q", r.eng.model, r.eng.chunk, r.eng.lang)
	}
	go func() { r.eng.on("", "one to"); r.eng.on("one", " two") }()
	r.until(t, "live text", func() bool { return r.a.draft["k"] == "one two" })
	r.a.sp.live.composing = true
	go r.eng.on(" two", " thr")
	r.until(t, "text held for the composition", func() bool { return r.a.sp.live.held })
	if r.a.draft["k"] != "one two" {
		t.Fatalf("changed under a composition: %q", r.a.draft["k"])
	}
	r.mic(spTone(1000, 0.05))
	r.a.spStop()
	r.until(t, "the end", func() bool { return r.a.sp.phase == spIdle })
	if r.a.draft["k"] != "one two three" || r.a.sp.err != "" || r.eng.pushed != spRate/2+1000 || r.eng.wavs != 0 {
		t.Fatalf("draft %q err %q pushed %d", r.a.draft["k"], r.a.sp.err, r.eng.pushed)
	}
}

func TestQaDictationNotLive(t *testing.T) {
	r := newQaRig(t, map[string]any{"quickasrChunk": 0.0, "quickasrModel": "qwen3-asr-0.6b", "language": "ru"})
	r.a.spStart("k")
	r.until(t, "recording", func() bool { return r.a.sp.phase == spRecording })
	r.mic(spTone(spRate, 0.05))
	r.a.spStop()
	r.until(t, "the end", func() bool { return r.a.sp.phase == spIdle })
	if r.a.draft["k"] != "whole text" || r.eng.on != nil || r.eng.lang != "ru" || r.eng.model != "qwen3-asr-0.6b" {
		t.Fatalf("draft %q, lang %q, model %q", r.a.draft["k"], r.eng.lang, r.eng.model)
	}
}

// A stream that breaks loses nothing: the recording is transcribed again.
func TestQaDictationStreamBreaks(t *testing.T) {
	r := newQaRig(t, map[string]any{})
	r.eng.streamErr = qaErrExited
	r.a.spStart("k")
	r.until(t, "recording", func() bool { return r.a.sp.phase == spRecording })
	r.mic(spTone(spRate, 0.05))
	r.until(t, "the stream", func() bool {
		r.eng.mu.Lock()
		defer r.eng.mu.Unlock()
		if r.eng.on == nil {
			time.AfterFunc(time.Millisecond, func() { r.post <- func() {} })
		}
		return r.eng.on != nil
	})
	go r.eng.on("whale", " tex")
	r.until(t, "live text", func() bool { return r.a.draft["k"] == "whale tex" })
	r.a.spStop()
	r.until(t, "the end", func() bool { return r.a.sp.phase == spIdle })
	if r.a.draft["k"] != "whole text" || r.a.sp.err != "" {
		t.Fatalf("draft %q err %q", r.a.draft["k"], r.a.sp.err)
	}
}

// A guess at noise that comes to nothing is taken back.
func TestQaDictationNothingSaid(t *testing.T) {
	r := newQaRig(t, map[string]any{})
	r.eng.final = ""
	r.a.draft["k"] = "note"
	r.a.spStart("k")
	r.until(t, "recording", func() bool { return r.a.sp.phase == spRecording })
	r.mic(spTone(spRate, 0.05))
	r.a.qaShow(r.a.sp.live, "", "uh")
	if r.a.draft["k"] != "note uh" {
		t.Fatalf("draft %q", r.a.draft["k"])
	}
	r.a.spStop()
	r.until(t, "the end", func() bool { return r.a.sp.phase == spIdle })
	if r.a.draft["k"] != "note" || r.a.sp.err != "No speech recognized" {
		t.Fatalf("draft %q err %q", r.a.draft["k"], r.a.sp.err)
	}
}

func TestQaDictationNoModel(t *testing.T) {
	r := newQaRig(t, map[string]any{})
	r.eng.loadErr = errors.New("Speech model not downloaded.")
	r.a.spStart("k")
	r.until(t, "the error", func() bool { return r.a.sp.err != "" })
	if r.a.sp.phase != spIdle || r.a.sp.src != nil || r.a.sp.live != nil {
		t.Fatalf("still recording: %+v", r.a.sp.phase)
	}
}

func TestQaDictationCanceled(t *testing.T) {
	r := newQaRig(t, map[string]any{})
	r.a.spStart("k")
	r.until(t, "recording", func() bool { return r.a.sp.phase == spRecording })
	live := r.a.sp.live
	r.a.spCancel()
	r.a.qaShow(live, "late", "")
	if r.a.draft["k"] != "" || r.a.sp.live != nil {
		t.Fatalf("draft %q after a cancel", r.a.draft["k"])
	}
}

func TestQaChunk(t *testing.T) {
	for v, want := range map[any]int{nil: 2, 1.0: 1, 4.0: 4, 0.0: 0, 9.0: 2, -1.0: 2, "x": 2} {
		if got := qaChunk(v); got != want {
			t.Errorf("qaChunk(%v) = %d, want %d", v, got, want)
		}
	}
	if slices.Contains(qaLangs("cohere-transcribe-2-nano"), "ru") || !slices.Contains(qaLangs("qwen3-asr-0.6b"), "ru") {
		t.Error("languages")
	}
}

// In the composer itself: the user types before the dictation and after it
// while words come, and the caret stays where they left it.
func TestQaComposerTyping(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a, _ := liveApp()
	a.defaultModel = "p:m"
	a.draft["t1"] = "ab"
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Frame()
	a.cmp.caret, a.cmp.caretKey = 2, "t1"
	tt.Frame()
	tt.Frame()
	live := &qaLive{gen: a.sp.gen, key: "t1", selStart: -1}
	a.sp.live = live
	is := func(want string) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		if got := a.draft["t1"]; got != want {
			t.Fatalf("draft %q, want %q", got, want)
		}
	}
	tt.Frame()
	a.qaShow(live, "", " one to")
	is("ab one to")
	tt.Type("!") // the caret went to the end with the words
	is("ab one to!")
	a.qaShow(live, " one two", " three")
	is("ab one two three!")
	for range len("ab one two three!") - 1 {
		tt.Key(0, ui.KeyLeft)
	}
	tt.Frame()
	tt.Type("X")
	is("aXb one two three!")
	a.qaShow(live, " three", " four")
	is("aXb one two three four!")
	tt.Type("Y")
	is("aXYb one two three four!")
}

// The words that may still change are drawn muted, wherever edits move them.
func TestQaUnsure(t *testing.T) {
	var q qaText
	d, _ := q.put("ab", "one", " two", 0)
	for _, tc := range []struct{ draft, want string }{
		{d, " two"},
		{"abcd one two", " two"}, // typed before
		{"ab one two!", " two"},  // after
		{"ab one tow", ""},       // in them: the user's now
		{"", ""},                 // sent
	} {
		st, en := q.unsure(tc.draft)
		if got := string([]rune(tc.draft)[st:en]); got != tc.want {
			t.Errorf("%q: unsure %q, want %q", tc.draft, got, tc.want)
		}
	}
	d, _ = q.put(d, "one two", "", 0)
	if st, en := q.unsure(d); st != en {
		t.Errorf("final text is still unsure: %d-%d", st, en)
	}
}

// Live dictation into another computer's chat uses this computer's provider,
// model and helper, as Whisper does, and counts as use of that helper.
func TestQaRemoteChatUsesThisComputer(t *testing.T) {
	oldEng, oldSup := qaNewEngine, qaSupported
	t.Cleanup(func() { qaNewEngine, qaSupported = oldEng, oldSup })
	qaSupported = func() bool { return true }
	made := 0
	qaNewEngine = func(context.Context) qaEngine { made++; return &qaFakeEngine{} }
	root, kid, hits := spRemoteRig(t)
	w := root.settingsTree["whisper"].(map[string]any)
	w["provider"], w["quickasrModel"], w["quickasrChunk"] = qaProvider, "qwen3-asr-0.6b", 3.0
	if model, lang, chunk := kid.qaSettings(); !kid.qaOn() || model != "qwen3-asr-0.6b" || lang != "en" || chunk != 3 {
		t.Fatalf("on %v, %q %q %d", kid.qaOn(), model, lang, chunk)
	}
	spRecordIn(t, kid)
	spRecordIn(t, root)
	if made != 1 || kid.sp.qa != nil {
		t.Fatalf("%d helpers started", made)
	}
	if hits("there /api/whisper/models")+hits("there /api/speech/transcribe") != 0 {
		t.Fatal("the other computer was asked")
	}
	root.sp.qaUser, kid.sp.live = kid, &qaLive{}
	if !root.qaBusy() {
		t.Fatal("Settings may close the helper the other chat uses")
	}
	// With no server here, quickasr is not tried either.
	kid.sp.live, root.client = nil, nil
	kid.settingsTree["whisper"].(map[string]any)["provider"] = qaProvider
	if errText, _ := spRecordIn(t, kid); !strings.HasPrefix(errText, "This computer has no speech model") {
		t.Fatalf("err %q", errText)
	}
}
