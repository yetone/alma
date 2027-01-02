package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func TestBotIMJumpToLatest(t *testing.T) {
	a, ts := botIMDMFixture(t)
	at := time.Date(2026, 12, 22, 1, 25, 0, 0, time.UTC)
	for i := 0; i < 32; i++ {
		id := "turn-" + itoa(i)
		ts.data.Messages = append(ts.data.Messages, botIMMsgAt(t, id, "assistant", at, map[string]any{"type": "text", "text": id}))
	}
	tt := botIMTester(t, a, ts, false, false, 420)
	botIMPump(tt)
	ls := a.botIMListState(ts.id)
	label := i18n.T("chat.followBottom", "Follow bottom")
	if _, ok := tt.Find(label); ok || !ls.AtEnd() {
		t.Fatal("expected hidden button at end")
	}
	ls.ScrollTo(5, ui.Start)
	botIMPump(tt)
	first, _ := ls.Visible()
	b := narrowFind(t, tt, label)
	if b.X < 600 || b.Y+b.H > 350 {
		t.Fatalf("button outside bottom right: %+v", b)
	}
	botIMShot(t, tt, "history.png")
	msg := botIMMsgAt(t, "new", "assistant", at.Add(time.Minute), map[string]any{"type": "text", "text": "new reply"})
	msg.ThreadID = ts.id
	a.onMessage(msg, true)
	botIMPump(tt)
	if f, _ := ls.Visible(); f != first || ls.AtEnd() {
		t.Fatalf("reading position changed from %d to %d", first, f)
	}
	label = i18n.T("chat.followNewMessages", "Jump to {{count}} new", "count", 1)
	botIMShot(t, tt, "unseen.png")
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	botIMPump(tt)
	if !ls.AtEnd() || ts.unseenBelow != 0 || !tt.HasText("new reply") {
		t.Fatal("did not reach new reply")
	}
	botIMShot(t, tt, "latest.png")

	// The same button remains reachable while the bot is answering.
	a.generating[ts.id] = true
	ls.ScrollTo(5, ui.Start)
	botIMPump(tt)
	label = i18n.T("chat.followBottom", "Follow bottom")
	for i := 0; i < 100 && !tt.Focused(label); i++ {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
	}
	if !tt.Focused(label) {
		t.Fatal("Tab did not reach the jump button")
	}
	tt.Key(0, ui.KeyEnter)
	botIMPump(tt)
	if !ls.AtEnd() {
		t.Fatal("Enter did not return to the end")
	}
}
