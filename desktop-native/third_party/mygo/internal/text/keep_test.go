package text

import (
	"strings"
	"testing"
)

// iconPara is words, an icon and a name of several words, with the spans
// that make the icon an object, kept with the name when keep.
func iconPara(before, name string, keep bool) (string, string, int) {
	n := len([]rune(before))
	text := before + "\uFFFC" + name
	return text, EncodeSpans([]Span{
		{End: n},
		{End: n + 1, ObjectWidth: 18, ObjectHeight: 11, ObjectDescent: 2, ObjectKeep: keep},
		{End: len([]rune(text)), Weight: 500},
	}), n
}

// An icon stands on the line of the name it belongs to at every width: a
// line that has room for the icon alone breaks before it.
func TestObjectKeepStaysWithWhatFollows(t *testing.T) {
	s := Shared()
	st := Style{Family: "system-ui", Size: 15, LineHeight: 1.6}
	for _, c := range []struct{ before, name string }{
		{"The review is in ", "quarterly-report.pdf and the rest"},
		{"完整的版本在这里：", "季度报告 第二版.pdf，请看第一页"},
		{"see ", "Weekly review of the project.pdf"},
	} {
		text, spans, at := iconPara(c.before, c.name, true)
		loose, looseSpans, _ := iconPara(c.before, c.name, false)
		stranded := func(text, spans string, w float32) bool {
			for _, ln := range s.Layout(Params{Text: text, Style: st, Spans: spans, Width: w}).Lines {
				if ln.End == at+1 && ln.End < len([]rune(text)) {
					return true
				}
			}
			return false
		}
		control := 0
		for w := float32(110); w < 420; w += 3 {
			if stranded(text, spans, w) {
				t.Errorf("%q at %v wide: the icon ends a line", c.name, w)
			}
			if stranded(loose, looseSpans, w) {
				control++
			}
		}
		if control == 0 && !strings.HasPrefix(c.before, "see") {
			t.Errorf("%q: no width strands an icon that is not kept, so this proves nothing", c.name)
		}
	}
}

// The room of an object that stays is the object's, whatever stands for it
// where lines are broken, and the flag survives the cache key.
func TestObjectKeepChangesNoWidth(t *testing.T) {
	s := Shared()
	st := Style{Family: "system-ui", Size: 15}
	text, kept, at := iconPara("in ", "notes.md", true)
	_, loose, _ := iconPara("in ", "notes.md", false)
	a := s.Layout(Params{Text: text, Style: st, Spans: kept}).Lines[0]
	b := s.Layout(Params{Text: text, Style: st, Spans: loose}).Lines[0]
	if a.Width != b.Width || a.Ascent != b.Ascent || a.Descent != b.Descent {
		t.Errorf("kept %v (%v, %v), loose %v (%v, %v)", a.Width, a.Ascent, a.Descent, b.Width, b.Ascent, b.Descent)
	}
	if sp := DecodeSpans(kept); !sp[1].ObjectKeep || sp[0].ObjectKeep || sp[1].ObjectDescent != 2 {
		t.Errorf("decoded %+v", sp)
	}
	runes := []rune(text)
	if got := breakText(runes, DecodeSpans(loose)); &got[0] != &runes[0] {
		t.Error("a text with nothing to keep is copied")
	}
	if got := breakText(runes, DecodeSpans(kept)); got[at] == '\uFFFC' || runes[at] != '\uFFFC' {
		t.Error("breakText must stand another rune for the object, in a copy")
	}
}
