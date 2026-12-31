package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A formula a model writes between single dollars shows as one with the
// setting left off, and prices and shell variables stay as written: the
// reply showed its $\pi/2$ as source on the desktop while the phones drew
// it (postmortem 826). The setting still reads everything between them.
func TestMsgSingleDollarTeXShows(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a, ts := liveApp()
	md := "**碳（$^{14}\\text{C}$）的态**：用 $\\pi/2$ 脉冲把 $|1\\rangle$ 转到叠加态，其中 $E = mc^2$。\n\n" +
		"| 式 | 价 |\n| - | - |\n| $x_1^2$ | $5 |\n\n" +
		"It costs $5 and $10, see $HOME/$PATH_A/$B."
	ts.data.Messages = append(ts.data.Messages, mustMsg("u1", "user", "hi", 0), mustMsg("a1", "assistant", md, 1))
	tt := ui.NewTester(a.View, 1280, 800)
	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		mdSettle(tt)
		all := strings.Join(tt.Texts(), "\n")
		for _, source := range []string{"$^{14}", "\\pi/2$", "\\rangle$", "mc^2$", "$x_1"} {
			if strings.Contains(all, source) {
				t.Errorf("dark %v: %s shows as source", dark, source)
			}
		}
		for _, text := range []string{"$5 and $10", "$HOME/$PATH_A/$B"} {
			if !strings.Contains(all, text) {
				t.Errorf("dark %v: %s is not shown as written", dark, text)
			}
		}
		mdShot(t, tt, map[bool]string{false: "dollar-light", true: "dollar-dark"}[dark])
	}
	p := theme.Light()
	if ext := a.msgMarkdown(p).prose.Extensions; ext&parser.ExtDollarMath != 0 || ext&parser.ExtDollarTeX == 0 {
		t.Errorf("setting off: extensions %b", ext)
	}
	a.settingsTree = map[string]any{"chat": map[string]any{"singleDollarTextMath": true}}
	if ext := a.msgMarkdown(p).prose.Extensions; ext&parser.ExtDollarMath == 0 {
		t.Errorf("setting on: extensions %b", ext)
	}
}
