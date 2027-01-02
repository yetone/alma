package app

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// Live dictation (whisper.provider "quickasr"): the words show in the
// composer while they are spoken, and the last few may still change.

// qaText is the dictated text's place in a draft. The user may edit the
// draft meanwhile: text they touched is theirs and is left alone, and what
// is dictated next goes after it.
type qaText struct {
	last  []rune // the draft as this left it
	at    int    // where the text shown starts in it
	shown []rune // the dictation from skip on
	fixed int    // how much of shown is final
	skip  int    // dictated text that is the user's now
	lead  int    // shown's length less the dictation's: a space added or left out
	begun bool
}

// qaDiff is the edit that made b of a: a[p:q] became b[p:q2].
func qaDiff(a, b []rune) (p, q, q2 int) {
	n := min(len(a), len(b))
	for p < n && a[p] == b[p] {
		p++
	}
	q, q2 = len(a), len(b)
	for q > p && q2 > p && a[q-1] == b[q2-1] {
		q--
		q2--
	}
	return p, q, q2
}

// put shows the dictation so far, commit (final) and tail, in draft and
// returns the new draft and pos, an offset in draft, in it.
func (t *qaText) put(draft, commit, tail string, pos int) (string, int) {
	if commit = strings.TrimLeft(commit, " "); commit == "" {
		tail = strings.TrimLeft(tail, " ")
	}
	cur := []rune(draft)
	full := []rune(commit + tail)
	if !t.begun {
		if len(full) == 0 {
			return draft, pos
		}
		t.begun, t.at, t.last = true, len(cur), cur
	} else if !slices.Equal(cur, t.last) {
		p, q, q2 := qaDiff(t.last, cur)
		grown := q2 - q
		switch end := t.at + len(t.shown); {
		case q <= t.at: // before it
			t.at += grown
		case p >= end: // after it
		case q <= t.at+t.fixed: // in the final part
			t.skip += max(0, t.fixed-t.lead)
			t.lead = 0
			t.at += t.fixed + grown
			t.shown = t.shown[t.fixed:]
		default:
			t.skip += max(0, len(t.shown)-t.lead)
			t.lead = 0
			t.at = max(q, end) + grown
			t.shown = nil
		}
	}
	t.lead = 0
	next := full[min(t.skip, len(full)):]
	fixed := max(0, utf8.RuneCountInString(commit)-t.skip)
	before := cur[:t.at]
	if len(next) > 0 {
		// The space between the draft and the dictation is part of the
		// text shown, so it goes when the text does.
		space := len(before) > 0 && !qaSpace(before[len(before)-1])
		if t.skip == 0 && space {
			next = append([]rune{' '}, next...)
			fixed++
			t.lead = 1
		} else if t.skip > 0 && !space {
			// After text the user took over: the dictation's own spacing,
			// but none at the start of a line or of the draft.
			trimmed := []rune(strings.TrimLeft(string(next), " "))
			t.lead = len(trimmed) - len(next)
			fixed += t.lead
			next = trimmed
		}
	}
	fixed = max(0, min(fixed, len(next)))
	end := t.at + len(t.shown)
	out := make([]rune, 0, len(cur)+len(next))
	out = append(append(append(out, before...), next...), cur[end:]...)
	switch {
	case pos >= end:
		pos += len(next) - len(t.shown)
	case pos > t.at:
		pos = t.at + len(next)
	}
	t.last, t.shown, t.fixed = out, next, fixed
	return string(out), pos
}

// unsure is where draft holds the words that may still change, or 0, 0. The
// user may have edited it since the last put: words they touched are theirs.
func (t *qaText) unsure(draft string) (start, end int) {
	start, end = t.at+t.fixed, t.at+len(t.shown)
	if start >= end {
		return 0, 0
	}
	if cur := []rune(draft); !slices.Equal(cur, t.last) {
		switch p, q, q2 := qaDiff(t.last, cur); {
		case q <= start:
			start, end = start+q2-q, end+q2-q
		case p < end:
			return 0, 0
		}
	}
	return start, end
}

func qaSpace(r rune) bool { return r == ' ' || r == '\n' || r == '\t' || r == '\u3000' }

// qaLive is the live dictation going on.
type qaLive struct {
	gen       int
	key       string
	stop      chan []float32 // the whole recording, when it stops
	cancel    chan struct{}
	text      qaText
	commit    string // UI thread
	tail      string
	held      bool // text waits for an input method's composition to end
	selStart  int  // the composer's selection as last drawn, -1 unknown
	selEnd    int
	composing bool
}

// qaOn reports whether dictation uses quickasr.
func (a *App) qaOn() bool {
	a = a.spHost()
	id, _ := a.settingAt("whisper.provider").(string)
	return id == qaProvider && qaSupported()
}

// qaSettings are the model, the language it is to hear, and the step.
func (a *App) qaSettings() (model, lang string, chunk int) {
	a = a.spHost()
	model, _ = a.settingAt(qaModelPath).(string)
	model = qaModelID(model)
	_, lang = a.spSettings()
	if !slices.Contains(qaLangs(model), lang) {
		lang = "auto"
	}
	return model, lang, qaChunk(a.settingAt(qaChunkPath))
}

// qaBusy reports whether a chat of this window is dictating with a's helper.
func (a *App) qaBusy() bool {
	return a.sp.live != nil || a.sp.qaUser != nil && a.sp.qaUser.sp.live != nil
}

func qaChunk(v any) int {
	n, ok := settingsNum(v)
	if !ok || n < qaChunkOff || n > qaChunkMax {
		return qaChunkDefault
	}
	return int(n)
}

// qaRecord follows the recording gen, whose microphone is open: it loads the
// model, sends the audio as it comes, the part from before the model was
// ready first, and ends with the text in the composer.
func (a *App) qaRecord(eng qaEngine, live *qaLive, model, lang string, chunk int) {
	st := &a.sp
	loaded := make(chan error, 1)
	go func() { loaded <- eng.Load(model) }()
	var pcm []float32
	stopped := false
	var err error
	for waiting := true; waiting; {
		select {
		case err = <-loaded:
			waiting = false
		case pcm = <-live.stop:
			stopped = true
			live.stop = nil
		case <-live.cancel:
			return
		}
	}
	if err != nil {
		a.update(func() {
			if a.sp.gen == live.gen {
				a.spRelease()
				a.sp.live = nil
			}
		})
		a.spFail(live.gen, err.Error())
		return
	}
	var s qaStream
	if chunk != qaChunkOff {
		s = eng.Stream(lang, chunk, spRate, func(commit, tail string) {
			a.update(func() { a.qaShow(live, commit, tail) })
		})
	}
	sent := 0
	if s != nil {
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for !stopped {
			select {
			case <-tick.C:
				st.mu.Lock()
				var more []float32
				if st.captureGen == live.gen && len(st.pcm) > sent {
					more = slices.Clone(st.pcm[sent:])
				}
				st.mu.Unlock()
				if len(more) > 0 {
					s.Push(more)
					sent += len(more)
				}
			case pcm = <-live.stop:
				stopped = true
			case <-live.cancel:
				s.Cancel()
				return
			}
		}
	} else if !stopped {
		select {
		case pcm = <-live.stop:
		case <-live.cancel:
			return
		}
	}
	fail := func(msg string) {
		if s != nil {
			s.Cancel()
		}
		a.spFail(live.gen, msg)
	}
	switch {
	case len(pcm) == 0:
		fail(i18n.T("speech.noAudioData", "No audio data captured"))
		return
	case spSilent(pcm):
		fail(i18n.T("speech.noSound", "The microphone sent only silence. Check the input device in your sound settings."))
		return
	}
	var text string
	if s != nil {
		if sent < len(pcm) {
			s.Push(pcm[sent:])
		}
		text, err = s.Finish()
	}
	if s == nil || err != nil {
		// Not live, or the stream broke: the recording is all here.
		text, err = eng.Transcribe(spWAV(spResample(pcm, spRate, spWhisperRate), spWhisperRate), lang)
	}
	if err != nil {
		a.spFail(live.gen, err.Error())
		return
	}
	if strings.TrimSpace(text) == "" {
		a.update(func() { // a guess shown meanwhile was not speech
			if a.sp.gen == live.gen {
				a.qaPut(live, "", "")
			}
		})
		a.spFail(live.gen, i18n.T("speech.noSpeech", "No speech recognized"))
		return
	}
	a.update(func() {
		if a.sp.gen != live.gen {
			return
		}
		a.qaPut(live, text, "")
		a.sp.phase, a.sp.live = spIdle, nil
		if live.key != a.current {
			a.n1NewChatDraftSave(live.key, a.draft[live.key])
		}
	})
}

// qaShow takes a step's text.
func (a *App) qaShow(live *qaLive, commit, tail string) {
	if a.sp.gen != live.gen || a.sp.live != live {
		return
	}
	live.commit, live.tail = live.commit+commit, tail
	if live.composing {
		// New text under a composition would end it (Chinese typed while
		// dictating): qaSeen shows it after.
		live.held = true
		return
	}
	a.qaPut(live, live.commit, live.tail)
}

// qaPut puts the dictation in its draft and keeps the caret where it was in
// the text around it.
func (a *App) qaPut(live *qaLive, commit, tail string) {
	cur := a.draft[live.key]
	start, end := live.selStart, live.selEnd
	if start < 0 {
		start = utf8.RuneCountInString(cur)
		end = start
	}
	was := live.text
	next, s := live.text.put(cur, commit, tail, start)
	_, e := was.put(cur, commit, tail, end)
	live.held = false
	if next == cur {
		return
	}
	a.draft[live.key] = next
	live.selStart, live.selEnd = s, e
	a.cmp.caret, a.cmp.caretEnd, a.cmp.caretKey = s, e, live.key
}

// qaUnsure is the part of key's draft to draw as not final yet.
func (a *App) qaUnsure(key, text string) (start, end int) {
	if live := a.sp.live; live != nil && live.key == key {
		return live.text.unsure(text)
	}
	return 0, 0
}

// qaSeen notes the selection and composition of the composer's text area as
// drawn, for the text that comes next.
func (a *App) qaSeen(key string, ta ui.Element) {
	live := a.sp.live
	if live == nil || live.key != key {
		return
	}
	live.selStart, live.selEnd = ta.TextSelection()
	live.composing = ta.Composing()
	if live.held && !live.composing {
		a.update(func() {
			if live.held && a.sp.live == live {
				a.qaPut(live, live.commit, live.tail)
			}
		})
	}
}
