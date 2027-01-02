package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Herdr reply actions sit inside hdc's Scroll; tooltips must still show there.
func TestUx58ReplyActionsTooltipInScroll(t *testing.T) {
	theme.RegisterFonts()
	a := &App{}
	ps := &hdcPaneSt{
		key: "pane-1",
		sel: &hdcSel{Backend: &herdr.ChatBackend{}, Pane: herdr.ChatPane{Agent: "claude"}},
	}
	p := theme.Light()
	at := time.Date(2026, 12, 29, 13, 43, 0, 0, time.UTC)
	copyLabel := i18n.T("chat.messageMenu.copy", "Copy")
	replyLabel := i18n.T("chat.reply.action", "Reply")

	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(p.UI())
		ui.Box(c).Size(420, 320).Children(func() {
			ui.Scroll(c.Key("scroll")).Absolute().Left(0).Top(0).Size(420, 320).Children(func() {
				ui.Column(c).Width(380).Padding(20).Gap(12).Children(func() {
					ui.Box(c).Height(40)
					reply := func() {}
					a.ux58ReplyActions(c, p, ps, "a1", "hello", at, &herdr.ChatItem{ID: "u1"}, true, reply)
				})
			})
		})
	}, 420, 320)
	tt.Frame()

	for _, label := range []string{copyLabel, replyLabel} {
		btn, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%q button missing in scroll; texts=%q", label, tt.Texts())
		}
		tt.Move(btn.X+btn.W/2, btn.Y+btn.H/2)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		found := false
		for _, r := range tt.FindAll(label) {
			if r.H < btn.H {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("scroll: no %q tooltip; texts=%q", label, tt.Texts())
		}
	}
}