package app

import (
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestReplyHeadingColors(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	for _, style := range []string{"reading", "classic"} {
		t.Run(style, func(t *testing.T) {
			a, _ := liveApp()
			defer a.Close()
			p := theme.Dark()
			settings := map[string]any{"replyStyle": style, "strongColor": "#f38ba8"}
			a.settingsTree = map[string]any{"ui": settings}
			before := *a.msgMarkdown(p).prose.Theme
			skill := ui.NewTester(func(c *ui.Context) {
				a.w6SkillResult(c, p, "## Skill output")
			}, 360, 240)
			nonReply := func() map[string][6]markdown.HeadingStyle {
				s := a.msgMarkdown(p)
				m := a.hdcMarkdown(p)
				skill.Frame()
				return map[string][6]markdown.HeadingStyle{
					"thinking":       s.think.Theme.Headings,
					"skill result":   w6Skill.opts.Theme.Headings,
					"task result":    a.mzResultMD(s).Theme.Headings,
					"herdr thinking": m.think.Theme.Headings,
					"herdr note":     m.note.Theme.Headings,
					"herdr dialog":   m.dialogRes.Theme.Headings,
					"herdr relay":    m.relayOp.Theme.Headings,
					"herdr user":     m.user.Theme.Headings,
				}
			}
			original := nonReply()
			check := func(want [6]markdown.HeadingStyle) {
				t.Helper()
				for name, headings := range nonReply() {
					if headings != original[name] {
						t.Errorf("reply heading colors changed %s", name)
					}
				}
				for name, th := range map[string]*markdown.Theme{
					"Alma":  a.msgMarkdown(p).prose.Theme,
					"herdr": a.hdcMarkdown(p).reply.Theme,
				} {
					if th.Headings != want {
						t.Errorf("%s headings = %v, want %v", name, th.Headings, want)
					}
					if th.Strong != before.Strong || th.Text != before.Text || th.Code != before.Code {
						t.Errorf("%s changed bold, body or inline code", name)
					}
				}
			}
			want := before.Headings
			for i, hex := range []string{"#fab387", "#f9e2af", "#89b4fa", "#a6e3a1", "#cba6f7", "#f5c2e7"} {
				settings["h"+strconv.Itoa(i+1)+"Color"] = hex
				want[i].Color = ui.Hex(hex)
			}
			check(want)
			settings["h1Color"] = ""
			settings["h5Color"] = "invalid"
			want[0], want[4] = before.Headings[0], before.Headings[4]
			check(want)
		})
	}
}
