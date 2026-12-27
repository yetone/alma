package app

// herdr's conversation draws emoji as Twemoji, as Alma's messages do
// (pol_twemoji.go): its replies, notes, thinking and what was typed, not
// the system's color font.

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func TestHdcMarkdownTwemoji(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	src := "Ship it 🚀 now 👍🏽, the 🇯🇵 build too."
	for _, name := range []string{"reply", "note", "dialogRes", "think", "user"} {
		t.Run(name, func(t *testing.T) {
			var sel ui.TextSelection
			tt := ui.NewTester(func(c *ui.Context) {
				md := a.hdcMarkdown(a.palette(c))
				o := map[string]*markdown.Options{"reply": &md.reply, "note": &md.note,
					"dialogRes": &md.dialogRes, "think": &md.think, "user": &md.user}[name]
				ui.Column(c).Fill().Padding(20).Selectable().Children(func() { markdown.View(c, src, o) })
				sel, _ = c.TextSelection()
			}, 800, 300)
			for range 3 {
				tt.Frame()
				tt.Advance(400 * time.Millisecond)
			}
			r, ok := tt.Find(src)
			if !ok {
				t.Fatalf("not shown: %q", tt.Texts())
			}
			tt.Press(r.X+1, r.Y+r.H/2)
			tt.Move(r.X+r.W/2, r.Y+r.H/2)
			tt.Move(r.X+r.W-1, r.Y+r.H/2)
			tt.Release(r.X+r.W-1, r.Y+r.H/2)
			tt.Frame()
			tt.Frame()
			objects := 0
			for _, p := range sel.Parts {
				objects += strings.Count(p.Text, "￼")
			}
			if objects < 3 {
				t.Errorf("lays out %d objects, want the 3 emoji as Twemoji: %+v", objects, sel.Parts)
			}
		})
	}
}

func TestHdcMarkdownEmojiStyleSystem(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	src := "Ship it 🚀 now 👍🏽, the 🇯🇵 build too."
	for _, name := range []string{"reply", "note", "dialogRes", "think", "user"} {
		t.Run(name, func(t *testing.T) {
			a.settingsTree = map[string]any{"ui": map[string]any{"emojiStyle": "twemoji"}}
			var sel ui.TextSelection
			tt := ui.NewTester(func(c *ui.Context) {
				md := a.hdcMarkdown(a.palette(c))
				o := map[string]*markdown.Options{"reply": &md.reply, "note": &md.note,
					"dialogRes": &md.dialogRes, "think": &md.think, "user": &md.user}[name]
				ui.Column(c).Fill().Padding(20).Selectable().Children(func() { markdown.View(c, src, o) })
				sel, _ = c.TextSelection()
			}, 800, 300)
			measure := func() (int, string) {
				for range 3 {
					tt.Frame()
					tt.Advance(400 * time.Millisecond)
				}
				r, ok := tt.Find(src)
				if !ok {
					t.Fatalf("not shown: %q", tt.Texts())
				}
				tt.Press(r.X+1, r.Y+r.H/2)
				tt.Move(r.X+r.W/2, r.Y+r.H/2)
				tt.Move(r.X+r.W-1, r.Y+r.H/2)
				tt.Release(r.X+r.W-1, r.Y+r.H/2)
				tt.Frame()
				tt.Frame()
				if len(sel.Parts) == 0 {
					t.Fatal("dragging over the paragraph selected nothing")
				}
				n := 0
				var parts []string
				for _, p := range sel.Parts {
					n += strings.Count(p.Text, "\uFFFC")
					parts = append(parts, msgSelPartText(p))
				}
				return n, strings.Join(parts, "")
			}
			if got, txt := measure(); got < 3 || !strings.Contains(txt, "🚀 now 👍🏽, the 🇯🇵") {
				t.Fatalf("twemoji laid out %d objects text=%q, want >= 3", got, txt)
			}
			a.settingsTree = map[string]any{"ui": map[string]any{"emojiStyle": "system"}}
			if got, txt := measure(); got != 0 || !strings.Contains(txt, "🚀 now 👍🏽, the 🇯🇵") {
				t.Fatalf("system emoji laid out %d objects text=%q, want 0 with emoji intact", got, txt)
			}
			if a.hdcMarkdown(paletteLight).relayOp.InlineEmoji != nil {
				t.Fatal("relayOp InlineEmoji stayed non-nil in system mode")
			}
			a.settingsTree = map[string]any{"ui": map[string]any{"emojiStyle": "twemoji"}}
			if got, _ := measure(); got < 3 {
				t.Fatalf("restored twemoji laid out %d objects, want >= 3", got)
			}
			if a.hdcMarkdown(paletteLight).relayOp.InlineEmoji == nil {
				t.Fatal("relayOp InlineEmoji did not restore in twemoji mode")
			}
		})
	}
}
