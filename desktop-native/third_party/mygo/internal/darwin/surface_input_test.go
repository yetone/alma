//go:build darwin

package darwin

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/internal/platform"
)

// imeField is a text field with the caret at its end, as the content of a
// surface.
type imeField struct {
	platform.WindowHandler
	s    *surface
	text []rune
	keys []platform.Key
}

func (f *imeField) SurfaceEvent(ev platform.SurfaceEvent) bool {
	switch ev.Kind {
	case platform.KeyPressed:
		f.keys = append(f.keys, ev.Key)
		if ev.Key == platform.KeyBackspace && len(f.text) > 0 {
			f.text = f.text[:len(f.text)-1]
		}
	case platform.TextInput:
		from, to := len(f.text), len(f.text)
		if ev.Replace {
			from, to = ev.From, ev.To
		}
		f.text = slices.Replace(f.text, from, to, []rune(ev.Text)...)
	}
	n := len(f.text)
	f.s.SetTextInput(platform.TextInputState{Active: true, Text: string(f.text), Start: n, End: n})
	return false
}

// newIMEField returns a field whose keys go through keyDown: of a surface's
// view that is in no window, and press, which presses a key that the input
// method answers with answer.
func newIMEField(t *testing.T, text string) (f *imeField, press func(code uint16, chars string, answer func(*surface))) {
	load()
	loadSurface()
	registerClasses()
	b, interpret := theBackend, interpretKeys
	theBackend = New()
	view := send(send(class("MyGoSurfaceView"), "alloc"), "init")
	f = &imeField{text: []rune(text)}
	f.s = &surface{view: view, w: &window{h: f}}
	n := len(f.text)
	f.s.input = platform.TextInputState{Active: true, Text: text, Start: n, End: n}
	theBackend.bySurface[view] = f.s
	t.Cleanup(func() {
		theBackend, interpretKeys = b, interpret
		release(view)
	})
	return f, func(code uint16, chars string, answer func(*surface)) {
		interpretKeys = func(id, id) { answer(f.s) }
		withPool(func() {
			c := nsString(chars)
			send(view, "keyDown:", uintptr(msgKeyEvent(class("NSEvent"), sel("keyEventWithType:location:modifierFlags:timestamp:windowNumber:context:characters:charactersIgnoringModifiers:isARepeat:keyCode:"),
				10, NSPoint{}, 0, 0, 0, 0, c, c, false, code)))
		})
	}
}

// The answers are those macOS 26's 2-Set Korean gives to Backspace.
func TestKoreanBackspace(t *testing.T) {
	none := nsRange{Location: nsNotFound}
	command := func(s *surface, name string) {
		send(s.view, "doCommandBySelector:", uintptr(sel(name)))
	}
	for _, c := range []struct {
		name, text, marked string
		answer             func(*surface)
		want               string
		keys               int
	}{
		{"a lone jamo", "abㄱ", "", func(s *surface) {
			s.insertText("ㄱ", nsRange{Location: 2, Length: 1})
			command(s, "deleteBackward:")
		}, "ab", 1},
		{"a syllable gives up a jamo", "ab가", "", func(s *surface) {
			s.insertText("ㄱ", nsRange{Location: 2, Length: 1})
		}, "abㄱ", 0},
		{"a lone jamo as marked text", "ab", "ㄱ", func(s *surface) {
			s.setMarkedText("ㄱ", nsRange{Location: 1}, none)
			s.insertText("ㄱ", none)
			command(s, "deleteBackward:")
		}, "ab", 1},
		{"marked text the input method keeps", "ab", "가", func(s *surface) {
			s.setMarkedText("ㄱ", nsRange{Location: 1}, none)
		}, "ab", 0},
		{"nothing composed", "ab", "", func(s *surface) {
			command(s, "deleteBackward:")
		}, "a", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, press := newIMEField(t, c.text)
			if c.marked != "" {
				f.s.setMarkedText(c.marked, nsRange{Location: 1}, none)
			}
			press(51, "\x7f", c.answer)
			if got := string(f.text); got != c.want || len(f.keys) != c.keys {
				t.Fatalf("one Backspace left %q and sent %d keys, want %q and %d", got, len(f.keys), c.want, c.keys)
			}
		})
	}
}
