package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// The first reply starts in the composer. When the second quote gives
// each passage its own field, typing must go to the newly quoted passage.
func TestCtQuoteFocusFollowsNewPassage(t *testing.T) {
	a, ts := liveApp()
	a.defaultModel = "p:m"
	ts.data.Messages = []api.Message{
		mustMsg("a0", "assistant", "Which language?", 0),
		mustMsg("a1", "assistant", "Which database?", 1),
		mustMsg("a2", "assistant", "Which platform?", 2),
	}
	tt := ui.NewTester(a.View, 1200, 800)
	ctFrames(tt, 6)
	quote := func(m api.Message) {
		passage := m.Message.Parts[0].Text
		a.msgSelQuote(ts, ts.id, m.ID, passage, []ui.SelectedText{{Text: passage, End: len([]rune(passage))}})
		ctFrames(tt, 3)
	}
	answers := []string{"Go", "SQLite", "macOS"}
	for i, m := range ts.data.Messages {
		quote(m)
		tt.Type(answers[i])
		ctFrames(tt, 3)
		if i == 0 {
			if got := a.draft[ts.id]; got != answers[0] {
				t.Fatalf("single quote's reply in composer = %q, want %q", got, answers[0])
			}
			continue
		}
		if got := a.draft[ts.id]; got != "" {
			t.Fatalf("quote %d put %q in the main composer", i+1, got)
		}
		cites := a.n3aS().pending[ts.id].allCites()
		if len(cites) != i+1 {
			t.Fatalf("got %d quotes, want %d", len(cites), i+1)
		}
		for j, ct := range cites {
			if ct.Note != answers[j] {
				t.Fatalf("quote %d has %q, want %q", j+1, ct.Note, answers[j])
			}
		}
	}
	tt.Key(0, ui.KeyEnter)
	ctFrames(tt, 3)
	tt.Type("Overall")
	ctFrames(tt, 3)
	if got := a.draft[ts.id]; got != "Overall" {
		t.Fatalf("Return from the last reply did not focus the composer, draft = %q", got)
	}

	// Quoting the same passage again reuses its field. Return advances
	// to the following passage without disturbing the overall comment.
	quote(ts.data.Messages[0])
	tt.Type("!")
	ctFrames(tt, 3)
	cites := a.n3aS().pending[ts.id].allCites()
	if len(cites) != 3 || !strings.Contains(cites[0].Note, "!") {
		t.Fatalf("reselecting a passage did not focus its existing reply, draft = %q", a.draft[ts.id])
	}
	tt.Key(0, ui.KeyEnter)
	ctFrames(tt, 3)
	tt.Type("?")
	ctFrames(tt, 3)
	if !strings.Contains(cites[1].Note, "?") || a.draft[ts.id] != "Overall" {
		t.Fatalf("Return from first reply: second = %q, draft = %q", cites[1].Note, a.draft[ts.id])
	}
}

// A cite's jump moves the focus to the cited response (T3Code #37813),
// unless a field is being typed in; the response holds it afterwards.
func TestCtFocusSource(t *testing.T) {
	var field string
	jump := false
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			ui.TextInputBase(c.Key("f"), &field).Label("field").Width(200)
			row := ui.Column(c.Key("src")).Label("source").Width(200).Height(40)
			ctKeepFocus(row)
			if jump {
				jump = false
				ctFocusSource(c, row)
			}
		})
	}, 400, 300)
	tt.Frame()

	jump = true
	tt.Frame()
	for i := 0; i < 3; i++ {
		tt.Frame()
		if !tt.Focused("source") {
			t.Fatalf("frame %d after the jump: the source does not hold the focus", i)
		}
	}

	if err := tt.Click("field"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	jump = true
	tt.Frame()
	tt.Frame()
	if tt.Focused("source") || !tt.Focused("field") {
		t.Fatal("the jump took the focus from the field being typed in")
	}
}

// In the chat, the click on the card ends with the focus in the cited
// response, not on the card.
func TestCtJumpFocusesSource(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)

	a, _ := ctScene(true)
	tt := ui.NewTester(a.View, 1200, 800)
	ctFrames(tt, 6)
	card := "Quote: " + ctSel
	if err := tt.Click(card); err != nil {
		t.Fatalf("no cite card: %v", err)
	}
	ctFrames(tt, 12)
	if f := a.n3aS().flash; f == nil || f.start.IsZero() {
		t.Fatal("the source's mark never started")
	}
	src := ""
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, "Moving them is safe") {
			src = s
			break
		}
	}
	if src == "" {
		t.Fatalf("source text not drawn: %q", tt.Texts())
	}
	if tt.Focused(card) || !tt.Focused(src) {
		t.Fatal("the focus did not move to the cited response")
	}
	ctFrames(tt, 120) // the mark ends; the focus stays
	if !tt.Focused(src) {
		t.Fatal("the cited response let the focus go")
	}
}
