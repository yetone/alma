package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

const (
	blanksMerge = "合并 pr {{ repo }} {{ pr no. }}。之后清理分支"
	blanksThree = "{{a}} then {{b}} then {{c}}"
)

// blanksComposer is a chat whose composer has just had a prompt picked with
// "/" and Enter.
func blanksComposer(t *testing.T, content string) (*App, *ui.Tester) {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a, _ := liveApp()
	a.defaultModel = "p:m"
	a.cmp.prompts = []api.Prompt{{ID: "p1", Name: "squash-merge", Content: content}}
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Frame()
	a.cmp.refFocus = new("t1")
	tt.Frame()
	blanksPick(t, a, tt)
	return a, tt
}

func blanksPick(t *testing.T, a *App, tt *ui.Tester) {
	t.Helper()
	tt.Type("/squash")
	tt.Frame()
	tt.Frame()
	if s := a.cmp.slash; s == nil || !s.p.open || len(s.items) != 1 {
		t.Fatalf("the slash picker is not open on the prompt: draft %q", a.draft["t1"])
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
}

// blanksType types as a person does, a frame after each letter.
func blanksType(tt *ui.Tester, s string) {
	for _, r := range s {
		tt.Type(string(r))
		tt.Frame()
		tt.Frame()
	}
}

func blanksDraft(t *testing.T, a *App, tt *ui.Tester, want string) {
	t.Helper()
	tt.Frame()
	tt.Frame()
	if got := a.draft["t1"]; got != want {
		t.Fatalf("draft %q, want %q", got, want)
	}
}

func TestComposerBlanksFillInTurn(t *testing.T) {
	a, tt := blanksComposer(t, blanksMerge)
	blanksType(tt, "yetone/alma")
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	blanksType(tt, "#67")
	blanksDraft(t, a, tt, "合并 pr yetone/alma #67。之后清理分支 ")
	if tt.HasText("Tab next · ⌫ skip") {
		t.Fatal("the bar is still there with every blank filled in")
	}
}

func TestComposerBlanksSkip(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		skip          func(t *testing.T, tt *ui.Tester)
		want          string // after the skip, then "XY" typed
	}{
		{"backspace goes on to the next", blanksMerge, func(_ *testing.T, tt *ui.Tester) { tt.Key(0, ui.KeyBackspace) }, "合并 pr XY。之后清理分支 "},
		{"delete goes on to the next", blanksMerge, func(_ *testing.T, tt *ui.Tester) { tt.Key(0, ui.KeyDelete) }, "合并 pr XY。之后清理分支 "},
		{"the chip's x goes on to the next", blanksMerge, blanksClick("Skip repo"), "合并 pr XY。之后清理分支 "},
		{"the last leaves the caret there", "merge {{pr}} now", func(_ *testing.T, tt *ui.Tester) { tt.Key(0, ui.KeyBackspace) }, "merge XYnow "},
		{"a word before it keeps its space", "v{{n}} out", func(_ *testing.T, tt *ui.Tester) { tt.Key(0, ui.KeyBackspace) }, "vXY out "},
		{"a chip skips a blank out of turn", blanksThree, blanksClick("Skip b"), "{{a}} then then XY "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := blanksComposer(t, tc.content)
			tc.skip(t, tt)
			tt.Frame()
			tt.Frame()
			blanksType(tt, "XY")
			blanksDraft(t, a, tt, tc.want)
		})
	}
}

func blanksClick(label string) func(*testing.T, *ui.Tester) {
	return func(t *testing.T, tt *ui.Tester) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
}

func TestComposerBlanksMove(t *testing.T) {
	a, tt := blanksComposer(t, blanksThree)
	for range 2 {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
	}
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	blanksType(tt, "B")
	blanksDraft(t, a, tt, "{{a}} then B then {{c}} ")
	blanksClick("Fill in a")(t, tt)
	tt.Frame()
	tt.Frame()
	blanksType(tt, "A")
	blanksDraft(t, a, tt, "A then B then {{c}} ")
}

// Past the last blank Tab does what it does without blanks, so the keyboard
// is not held in the composer.
func TestComposerBlanksTabLeavesPastTheLast(t *testing.T) {
	a, tt := blanksComposer(t, "merge {{pr}}")
	if !a.f6.inCmp {
		t.Fatal("the composer has no focus after the pick")
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	tt.Frame()
	if a.f6.inCmp {
		t.Fatalf("Tab past the last blank kept the focus: draft %q", a.draft["t1"])
	}
}

// A {{ x }} no prompt brought in is plain text: no bar, and Tab and
// Backspace keep their meaning. That holds after a prompt was sent too.
func TestComposerBlanksOnlyFromPrompts(t *testing.T) {
	a, tt := blanksComposer(t, "merge {{pr}}")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	blanksDraft(t, a, tt, "")
	tt.Type("see {{pr}} and {{other}}")
	blanksDraft(t, a, tt, "see {{pr}} and {{other}}")
	if _, ok := tt.Find("Skip pr"); ok {
		t.Fatal("typed text is offered as a blank")
	}
	tt.Key(0, ui.KeyBackspace)
	blanksDraft(t, a, tt, "see {{pr}} and {{other}")
}

// Beside a prompt's blank, a {{ x }} typed by hand is still plain text.
func TestComposerBlanksLeaveTypedOnesAlone(t *testing.T) {
	_, tt := blanksComposer(t, "merge {{pr}}")
	tt.Key(0, ui.KeyEnd)
	tt.Type("{{other}}")
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("Skip pr"); !ok {
		t.Fatal("the prompt's blank is not offered")
	}
	if _, ok := tt.Find("Skip other"); ok {
		t.Fatal("typed text is offered as a blank")
	}
}

// A chip clicked while the composer has no focus brings the keyboard back.
func TestComposerBlanksChipTakesFocusBack(t *testing.T) {
	a, tt := blanksComposer(t, blanksThree)
	tt.ClickAt(700, 200)
	tt.Frame()
	tt.Frame()
	if a.f6.inCmp {
		t.Fatal("a press on the chat left the focus in the composer")
	}
	blanksClick("Fill in c")(t, tt)
	tt.Frame()
	tt.Frame()
	blanksType(tt, "C")
	blanksDraft(t, a, tt, "{{a}} then {{b}} then C ")
}

// Undo brings a filled blank back, and the bar with it.
func TestComposerBlanksUndo(t *testing.T) {
	a, tt := blanksComposer(t, "merge {{pr}} now")
	tt.Type("7")
	blanksDraft(t, a, tt, "merge 7 now ")
	tt.Command("undo")
	blanksDraft(t, a, tt, "merge {{pr}} now ")
	if _, ok := tt.Find("Skip pr"); !ok {
		t.Fatal("the blank came back without its chip")
	}
}

// A second prompt adds its blanks to what the first one left.
func TestComposerBlanksOfTwoPrompts(t *testing.T) {
	a, tt := blanksComposer(t, "merge {{pr}}")
	a.cmp.prompts[0].Content = "notify {{who}}"
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	blanksPick(t, a, tt)
	blanksDraft(t, a, tt, "merge {{pr}} notify {{who}} ")
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	blanksType(tt, "#1")
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	blanksType(tt, "Ann")
	blanksDraft(t, a, tt, "merge #1 notify Ann ")
}
