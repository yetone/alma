package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Toolbar actions fade with per-control alpha; their tooltips must still open
// when the row is visible enough to interact with (not via row.Opacity).
func TestUx58ToolbarFadeCopyTooltip(t *testing.T) {
	theme.RegisterFonts()
	p := theme.Light()
	copyLabel := i18n.T("chat.messageMenu.copy", "Copy")

	for name, fadeAlpha := range map[string]float32{"shown": 1, "half": 0.55} {
		t.Run(name, func(t *testing.T) {
			tt := ui.NewTester(func(c *ui.Context) {
				c.SetTheme(p.UI())
				row := ui.Row(c).Height(iconBtn).Gap(3.25).AlignItems(ui.Center)
				_ = toolbarAlpha(row, true)
				fade := ghostToolbarFade(fadeAlpha)
				row.Children(func() {
					btn := ghostIcon{w: iconBtn, radius: radiusXl, icon: 9.8, fg: p.MutedForeground, hoverBg: p.Muted.Alpha(.5), barFade: fade}
					btn.build(c.Key("copy"), p, luCopy, copyLabel)
				})
			}, 200, 120)
			tt.Frame()
			btn, ok := tt.Find(copyLabel)
			if !ok {
				t.Fatalf("%s: copy button missing; texts=%q", name, tt.Texts())
			}
			tt.Move(btn.X+btn.W/2, btn.Y+btn.H/2)
			tt.Frame()
			tt.Advance(250 * time.Millisecond)
			tt.Frame()
			found := false
			for _, r := range tt.FindAll(copyLabel) {
				if r.H < btn.H {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("%s: no %q tooltip; texts=%q", name, copyLabel, tt.Texts())
			}
		})
	}
}