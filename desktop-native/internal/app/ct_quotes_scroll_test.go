package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// Seven quotes used to take the whole window over the composer, the chat
// they came from pushed out of it (alma-releases#1121). They scroll now:
// the last one added is the one in view, and the first is a scroll away.
func TestQuotesOverTheComposerScroll(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	a, ts := liveApp()
	var say []string
	for i := 1; i <= 9; i++ {
		say = append(say, fmt.Sprintf("Point number %d stands.", i))
	}
	full := strings.Join(say, " ")
	ts.data.Messages = []api.Message{mustMsg("a0", "assistant", full, 0)}
	quote := func(i int) {
		at := strings.Index(full, say[i])
		a.msgSelQuote(ts, "t1", "a0", say[i], []ui.SelectedText{{Text: full, Start: at, End: at + len(say[i])}})
	}
	tt := ui.NewTester(a.View, 1100, 760)
	ctFrames(tt, 6)
	top := func() float32 { // where the quotes' reply boxes start
		y := float32(760)
		for _, r := range tt.FindAll("Reply to this passage…") {
			if r.H > 0 && r.Y > 0 {
				y = min(y, r.Y)
			}
		}
		return y
	}
	quote(0)
	quote(1)
	ctFrames(tt, 30)
	two := top()
	for i := 2; i < 9; i++ {
		quote(i)
		ctFrames(tt, 30)
	}
	permShot(t, tt, "quotes-nine")
	rt := a.n3aS().pending["t1"]
	if rt == nil || len(rt.allCites()) != 9 {
		t.Fatalf("want nine quotes, got %+v", rt)
	}
	// What shows are the last quotes, each with its reply box: the quote
	// added last just over the composer's text, and none past a third up.
	boxes := tt.FindAll("Reply to this passage…")
	lo, hi := float32(1e9), float32(0)
	for _, r := range boxes {
		if r.H > 0 && r.Y > 0 {
			lo, hi = min(lo, r.Y), max(hi, r.Y+r.H)
		}
	}
	if len(boxes) == 0 || lo < 420 || hi < 600 || hi > 700 {
		t.Fatalf("nine quotes' boxes run from %v to %v of 760 (two: %v): %+v", lo, hi, two, boxes)
	}
	seen := func(s string) bool { // in the quotes' list, not in the reply itself
		for _, txt := range tt.Texts() {
			if strings.HasPrefix(txt, "…") && strings.HasSuffix(txt, s) {
				return true
			}
		}
		return false
	}
	if !seen("9 stands.") {
		t.Fatalf("the quote added last is not in view: %q", tt.Texts())
	}
}
