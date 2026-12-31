package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestUserMessagePreviewSetting(t *testing.T) {
	a, ts := liveApp()
	p := theme.Light()
	m := mustMsg("preview", "user", strings.Repeat("line\n", 3)+"end", 0)
	tt := ui.NewTester(func(c *ui.Context) { a.mzUserBubble(c, p, ts, &m) }, 640, 400)
	more := i18n.T("herdr.chat.outputMore", "Show all")
	if settingsDefaults["chat.userMessagePreviewLines"] != 5.0 || tt.HasText(more) {
		t.Fatal("four lines should fit the default five-line preview")
	}
	for _, tc := range []struct {
		lines float64
		fold  bool
	}{{3, true}, {0, false}, {1, true}, {4, false}} {
		a.settingsTree = map[string]any{"chat": map[string]any{"userMessagePreviewLines": tc.lines}}
		tt.Frame()
		if tt.HasText(more) != tc.fold {
			t.Fatalf("preview lines %v: want toggle %t", tc.lines, tc.fold)
		}
	}
}
