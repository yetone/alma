package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

const (
	blanksMerge = "合并 pr {{ repo }} {{ pr no. }}。之后清理分支"
	blanksThree = "{{a}} then {{b}} then {{c}}"
)

// blanksComposer is a chat whose composer has just had a prompt with content
// picked with "/" and Enter; "" leaves the composer empty.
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
	if content != "" {
		blanksPick(t, a, tt, "/squash")
	}
	return a, tt
}

func blanksPick(t *testing.T, a *App, tt *ui.Tester, query string) {
	t.Helper()
	tt.Type(query)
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
		{"the first word goes with its space", "{{who}} merges", func(_ *testing.T, tt *ui.Tester) { tt.Key(0, ui.KeyBackspace) }, "XYmerges "},
		{"a blank without a name", "merge {{ }} now", blanksClick("Skip {{ }}"), "merge XYnow "},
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

// Only a saved prompt's blanks are offered: any other {{ x }} is plain text,
// and Backspace takes one letter of it.
func TestComposerBlanksLeaveOtherBracesAlone(t *testing.T) {
	a, tt := blanksComposer(t, "merge {{pr}}")
	tt.Key(0, ui.KeyEnd)
	tt.Type("{{other}}")
	tt.Frame()
	if _, ok := tt.Find("Skip pr"); !ok {
		t.Fatal("the prompt's blank is not offered")
	}
	if _, ok := tt.Find("Skip other"); ok {
		t.Fatal("typed text is offered as a blank")
	}
	tt.Key(0, ui.KeyBackspace)
	blanksDraft(t, a, tt, "merge {{pr}} {{other}")
}

// A draft that comes back (from the stash, a failed send, a restart) still
// has its blanks to fill in.
func TestComposerBlanksOfARestoredDraft(t *testing.T) {
	a, tt := blanksComposer(t, "merge {{pr}} now")
	draft := a.draft["t1"]
	a.draft["t1"] = ""
	tt.Frame()
	a.draft["t1"] = draft
	tt.Frame()
	blanksClick("Fill in pr")(t, tt)
	blanksType(tt, "#1")
	blanksDraft(t, a, tt, "merge #1 now ")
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

// Undo takes back one thing at a time: a skip gives its blank back and keeps
// what was filled in before it.
func TestComposerBlanksUndo(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(t *testing.T, tt *ui.Tester)
	}{
		{"a blank filled in", func(_ *testing.T, tt *ui.Tester) { tt.Type("7") }},
		{"a skip with backspace", func(_ *testing.T, tt *ui.Tester) { tt.Key(0, ui.KeyBackspace) }},
		{"a skip with the chip's x", blanksClick("Skip b")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := blanksComposer(t, blanksThree)
			blanksType(tt, "one")
			tt.Key(0, ui.KeyTab)
			tt.Frame()
			tc.do(t, tt)
			tt.Frame()
			if got := a.draft["t1"]; strings.Contains(got, "{{b}}") {
				t.Fatalf("draft %q still has the blank", got)
			}
			tt.Command("undo")
			blanksDraft(t, a, tt, "one then {{b}} then {{c}} ")
			blanksType(tt, "B")
			blanksDraft(t, a, tt, "one then B then {{c}} ")
		})
	}
}

// Keys that come faster than the window draws land where they would have.
func TestComposerBlanksKeysBeforeTheNextFrame(t *testing.T) {
	a, tt := blanksComposer(t, "")
	a.cmp.prompts[0].Content = blanksThree
	tt.Type("/squash")
	tt.Frame()
	tt.SetPaced(true)
	tt.Key(0, ui.KeyEnter)
	tt.Type("one")
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyBackspace)
	tt.Type("three")
	tt.SetPaced(false)
	tt.Frame()
	tt.Type("!")
	blanksDraft(t, a, tt, "one then then three! ")
}

// A × pressed as its blank is typed over, before the window draws that, has
// nothing left to skip.
func TestComposerBlanksSkipOfOneJustFilledIn(t *testing.T) {
	a, tt := blanksComposer(t, "merge {{pr}} now")
	tt.SetPaced(true)
	tt.Type("7")
	blanksClick("Skip pr")(t, tt)
	tt.SetPaced(false)
	blanksDraft(t, a, tt, "merge 7 now ")
}

// A second prompt adds its blanks to what the first one left.
func TestComposerBlanksOfTwoPrompts(t *testing.T) {
	a, tt := blanksComposer(t, "merge {{pr}}")
	a.cmp.prompts = append(a.cmp.prompts, api.Prompt{ID: "p2", Name: "tell", Content: "notify {{who}}"})
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	blanksPick(t, a, tt, "/tell")
	blanksDraft(t, a, tt, "merge {{pr}} notify {{who}} ")
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	blanksType(tt, "#1")
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	blanksType(tt, "Ann")
	blanksDraft(t, a, tt, "merge #1 notify Ann ")
}
