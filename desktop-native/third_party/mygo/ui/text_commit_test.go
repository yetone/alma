package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/text"
)

type commitHarness struct {
	*Tester
	t     *testing.T
	value string
	n     *node
	calls []TextCommit
}

func newCommitHarness(t *testing.T, multiline bool, value string, hook func(TextCommit) (string, int)) *commitHarness {
	t.Helper()
	h := &commitHarness{t: t, value: value}
	h.Tester = NewTester(func(c *Context) {
		var e Element
		if multiline {
			e = TextArea(c.Key("field"), &h.value).Label("field").Width(320).Height(120)
		} else {
			e = TextInput(c.Key("field"), &h.value).Label("field").Width(320)
		}
		h.n = e.OnTextCommit(func(tc TextCommit) (string, int) {
			h.calls = append(h.calls, tc)
			if hook == nil {
				return tc.Insert, -1
			}
			return hook(tc)
		}).node()
	}, 500, 400)
	h.Frame()
	if err := h.Click("field"); err != nil {
		t.Fatal(err)
	}
	h.Frame()
	return h
}

func (h *commitHarness) ed() *editor { return h.n.st.editor }

func (h *commitHarness) selectRange(a, b int) {
	ed := h.ed()
	ed.editorSelection = editorSelection{anchor: a, caret: b}
	ed.visualSelection, ed.selected = false, nil
	h.Frame()
}

func (h *commitHarness) caret() int {
	s, e := h.ed().selection()
	if s != e {
		h.t.Fatalf("selection is %d-%d, want a caret", s, e)
	}
	return s
}

func TestTextCommitTypingAndUndo(t *testing.T) {
	h := newCommitHarness(t, false, "", func(tc TextCommit) (string, int) {
		if tc.Insert == "a" || tc.Insert == "b" {
			return " " + tc.Insert, 2
		}
		return tc.Insert, -1
	})
	h.Type("a")
	h.Frame()
	if h.value != " a" || h.caret() != 2 {
		t.Fatalf("after typing a: value %q caret %d, want %q at 2", h.value, h.caret(), " a")
	}
	if len(h.calls) != 1 || h.calls[0] != (TextCommit{Text: "", Start: 0, End: 0, Insert: "a"}) {
		t.Fatalf("hook saw %+v", h.calls)
	}
	h.Type("b")
	h.Frame()
	if h.value != " a b" || h.caret() != 4 {
		t.Fatalf("after typing b: value %q caret %d", h.value, h.caret())
	}
	if got := h.calls[len(h.calls)-1]; got != (TextCommit{Text: " a", Start: 2, End: 2, Insert: "b"}) {
		t.Fatalf("second hook call %+v", got)
	}
	// One undo takes the typed character and its added space together.
	h.Command("undo")
	h.Frame()
	if h.value != "" || h.caret() != 0 {
		t.Fatalf("after undo: value %q caret %d, want empty at 0", h.value, h.caret())
	}
	h.Command("redo")
	h.Frame()
	if h.value != " a b" || h.caret() != 4 {
		t.Fatalf("after redo: value %q caret %d", h.value, h.caret())
	}
	if len(h.calls) != 2 {
		t.Fatalf("undo/redo called the hook: %d calls", len(h.calls))
	}
}

func TestTextCommitTrailingCaretAndSelection(t *testing.T) {
	h := newCommitHarness(t, false, "文", func(tc TextCommit) (string, int) {
		if tc.Insert == "a" {
			return "a ", 1
		}
		return tc.Insert, -1
	})
	h.selectRange(0, 0)
	h.Type("a")
	h.Frame()
	if h.value != "a 文" || h.caret() != 1 {
		t.Fatalf("trailing space: value %q caret %d, want %q at 1", h.value, h.caret(), "a 文")
	}
	h.Advance(2 * time.Second)
	h.Type("b")
	h.Frame()
	if h.value != "ab 文" || h.caret() != 2 {
		t.Fatalf("caret before trailing space: value %q caret %d", h.value, h.caret())
	}
	h.Command("undo")
	h.Frame()
	if h.value != "a 文" || h.caret() != 1 {
		t.Fatalf("undo of b left %q at %d", h.value, h.caret())
	}
	h.Command("undo")
	h.Frame()
	if h.value != "文" || h.caret() != 0 || h.ed().compose != "" {
		t.Fatalf("undo of a left %q at %d", h.value, h.caret())
	}

	// Replacing a selection passes the range to the hook and puts the
	// caret where the hook asks.
	h2 := newCommitHarness(t, true, "abcd", func(tc TextCommit) (string, int) {
		if tc.Insert == "X" {
			return " X ", 2
		}
		return tc.Insert, -1
	})
	h2.selectRange(1, 3)
	h2.Type("X")
	h2.Frame()
	if h2.value != "a X d" || h2.caret() != 3 {
		t.Fatalf("selection commit: value %q caret %d, want %q at 3", h2.value, h2.caret(), "a X d")
	}
	got := h2.calls[len(h2.calls)-1]
	if got != (TextCommit{Text: "abcd", Start: 1, End: 3, Insert: "X"}) {
		t.Fatalf("selection hook saw %+v", got)
	}
}

func TestTextCommitCompose(t *testing.T) {
	h := newCommitHarness(t, false, "", func(tc TextCommit) (string, int) {
		return tc.Insert + "!", 0
	})
	h.Compose("zhong", 5)
	h.Frame()
	if len(h.calls) != 0 || h.value != "" || h.ed().compose != "zhong" {
		t.Fatalf("preedit: %d calls, value %q, compose %q", len(h.calls), h.value, h.ed().compose)
	}
	h.Compose("中", 1)
	h.Frame()
	if len(h.calls) != 0 || h.ed().compose != "中" {
		t.Fatalf("second preedit: %d calls, compose %q", len(h.calls), h.ed().compose)
	}
	// An input method's commit reaches the hook once, after preedit.
	h.Type("中")
	h.Frame()
	if len(h.calls) != 1 || h.calls[0] != (TextCommit{Text: "", Start: 0, End: 0, Insert: "中"}) {
		t.Fatalf("commit hook saw %+v", h.calls)
	}
	if h.value != "中!" || h.ed().compose != "" {
		t.Fatalf("after commit: value %q compose %q", h.value, h.ed().compose)
	}

	// Enter while composing commits the candidate through the same hook.
	h2 := newCommitHarness(t, false, "", func(tc TextCommit) (string, int) {
		return strings.ToUpper(tc.Insert), -1
	})
	h2.Compose("nihao", 5)
	h2.Frame()
	h2.Key(0, KeyEnter)
	h2.Frame()
	if h2.value != "NIHAO" || len(h2.calls) != 1 || h2.calls[0].Insert != "nihao" {
		t.Fatalf("composing Enter: value %q calls %+v", h2.value, h2.calls)
	}
}

func TestTextCommitInternalCommitsAreNotHooked(t *testing.T) {
	h := newCommitHarness(t, false, "", func(tc TextCommit) (string, int) {
		return "[" + tc.Insert + "]", -1
	})
	// A new marked text with an explicit range commits the old preedit
	// internally; that intermediate text is not a user commit.
	h.Compose("abc", 3)
	h.Frame()
	r := TextInputRange{Start: 0, End: 3}
	h.ed().client.SetMarkedText(&r, "de", TextInputRange{Start: 2, End: 2})
	h.Frame()
	if len(h.calls) != 0 {
		t.Fatalf("SetMarkedText called the hook: %+v", h.calls)
	}
	if h.value != "" || h.ed().compose != "de" {
		t.Fatalf("after SetMarkedText: value %q compose %q", h.value, h.ed().compose)
	}
	// ReplaceText with a range commits the preedit internally first, then
	// the final replacement is the one the hook sees and may change.
	r = TextInputRange{Start: 0, End: 2}
	h.ed().client.ReplaceText(&r, "XY")
	h.Frame()
	if len(h.calls) != 1 || h.calls[0].Insert != "XY" || h.calls[0].Start != 0 || h.calls[0].End != 2 {
		t.Fatalf("ReplaceText hook saw %+v", h.calls)
	}
	if h.value != "[XY]" || h.ed().compose != "" {
		t.Fatalf("after ReplaceText: value %q compose %q", h.value, h.ed().compose)
	}
}

func TestTextCommitPasteAndAppWritesUntouched(t *testing.T) {
	h := newCommitHarness(t, false, "中", func(tc TextCommit) (string, int) {
		return "[" + tc.Insert + "]", -1
	})
	h.SetClipboard("abc")
	h.Command("paste")
	h.Frame()
	if h.value != "中abc" || len(h.calls) != 0 {
		t.Fatalf("paste: value %q calls %d", h.value, len(h.calls))
	}
	h.value = "新值"
	h.Frame()
	if h.value != "新值" || len(h.calls) != 0 {
		t.Fatalf("app write: value %q calls %d", h.value, len(h.calls))
	}
	h.Type("a")
	h.Frame()
	if h.value != "新值[a]" || len(h.calls) != 1 {
		t.Fatalf("typing after app write: value %q calls %d", h.value, len(h.calls))
	}
	h.Command("undo")
	h.Frame()
	h.Command("redo")
	h.Frame()
	if len(h.calls) != 1 {
		t.Fatalf("undo/redo called the hook: %d calls", len(h.calls))
	}
}

func TestTextCommitKoreanReplacementRange(t *testing.T) {
	h := newCommitHarness(t, false, "中a", nil)
	// The Korean input method replaces the syllable before the caret by
	// an explicit range, in UTF-16 units.
	r := TextInputRange{Start: 1, End: 2}
	h.ed().client.ReplaceText(&r, "b")
	h.Frame()
	got := h.calls[len(h.calls)-1]
	if got != (TextCommit{Text: "中a", Start: 1, End: 2, Insert: "b"}) {
		t.Fatalf("hook saw %+v", got)
	}
	if h.value != "中b" {
		t.Fatalf("value %q", h.value)
	}
	// A surrogate pair before the range keeps rune offsets aligned.
	h2 := newCommitHarness(t, false, "😀a", nil)
	r = TextInputRange{Start: 2, End: 3}
	h2.ed().client.ReplaceText(&r, "b")
	h2.Frame()
	got = h2.calls[len(h2.calls)-1]
	if got != (TextCommit{Text: "😀a", Start: 1, End: 2, Insert: "b"}) {
		t.Fatalf("surrogate hook saw %+v", got)
	}
	if h2.value != "😀b" {
		t.Fatalf("surrogate value %q", h2.value)
	}
}

func TestTextCommitUndoGroupsWithSpaces(t *testing.T) {
	h := newCommitHarness(t, true, "", func(tc TextCommit) (string, int) {
		if tc.Insert == "a" {
			return " a ", 2
		}
		return tc.Insert, -1
	})
	h.Type("a")
	h.Frame()
	if h.value != " a " || h.caret() != 2 {
		t.Fatalf("value %q caret %d", h.value, h.caret())
	}
	h.Command("undo")
	h.Frame()
	if h.value != "" || h.caret() != 0 {
		t.Fatalf("undo left %q at %d", h.value, h.caret())
	}
	h.Command("redo")
	h.Frame()
	if h.value != " a " || h.caret() != 2 {
		t.Fatalf("redo gave %q at %d", h.value, h.caret())
	}
	if got := h.calls; len(got) != 1 || !slices.Equal([]string{got[0].Insert}, []string{"a"}) {
		t.Fatalf("calls %+v", got)
	}
	// A pause starts a new undo step; the earlier space stays in its own.
	h.Advance(2 * time.Second)
	h.selectRange(0, len([]rune(h.value)))
	h.Type("b")
	h.Frame()
	if h.value != "b" {
		t.Fatalf("after replacing all: %q", h.value)
	}
	h.Command("undo")
	h.Frame()
	if h.value != " a " {
		t.Fatalf("undo after pause: %q", h.value)
	}
}

// A mixed-direction visual selection is several discontiguous logical
// ranges. The hook sees the range the text replaces, not the unselected
// text between the ranges.
func TestTextCommitDiscontiguousVisualSelection(t *testing.T) {
	const before = "abאבגcd"
	h := newCommitHarness(t, true, before, nil)
	ed := h.ed()
	ed.movePosition(text.CaretPosition{Index: 0, Affinity: text.Downstream}, false)
	ed.movePosition(text.CaretPosition{Index: 3, Affinity: text.Downstream}, true)
	want := []text.Range{{Start: 0, End: 2}, {Start: 3, End: 5}}
	if got := ed.selectedRanges(); !slices.Equal(got, want) {
		t.Fatalf("selectedRanges() = %+v, want %+v", got, want)
	}
	h.Type("x")
	h.Frame()
	if h.value != "xאcd" || h.caret() != 1 {
		t.Fatalf("value %q caret %d, want %q at 1", h.value, h.caret(), "xאcd")
	}
	if len(h.calls) != 1 || h.calls[0] != (TextCommit{Text: before, Start: 0, End: 2, Insert: "x"}) {
		t.Fatalf("hook saw %+v", h.calls)
	}
}

// A multi-paragraph visual selection can be several discontiguous ranges.
// Replacing it passes the hook only the range being replaced, not the
// unselected text in between.
func TestTextCommitMultiParagraphSelection(t *testing.T) {
	const before = "中abאבג\n尾"
	h := newCommitHarness(t, true, before, func(tc TextCommit) (string, int) {
		if tc.Insert == "a" {
			return " a", 2
		}
		return tc.Insert, -1
	})
	ed := h.ed()
	ed.movePosition(text.CaretPosition{Index: 1, Affinity: text.Downstream}, false)
	ed.movePosition(text.CaretPosition{Index: len([]rune(before)), Affinity: text.Downstream}, true)
	h.Frame()
	want := []text.Range{{Start: 1, End: 3}, {Start: 6, End: 8}}
	if got := ed.selectedRanges(); !slices.Equal(got, want) {
		t.Fatalf("selectedRanges() = %+v, want %+v", got, want)
	}
	h.Type("a")
	h.Frame()
	if h.value != "中 aאבג" || h.caret() != 3 {
		t.Fatalf("value %q caret %d, want %q at 3", h.value, h.caret(), "中 aאבג")
	}
	if len(h.calls) != 1 || h.calls[0] != (TextCommit{Text: before, Start: 1, End: 3, Insert: "a"}) {
		t.Fatalf("hook saw %+v", h.calls)
	}
}
