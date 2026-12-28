package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// WuSix (Discord): ui.strongColor inks a reply's bold words; unset or not
// a colour, they keep the theme's.
func TestMsgStrongColor(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want ui.Color
		ok   bool
	}{
		{"#e5484d", ui.RGB(0xe5, 0x48, 0x4d), true},
		{"f80", ui.RGB(0xff, 0x88, 0x00), true},
		{"", ui.Color{}, false},
		{"red", ui.Color{}, false},
		{nil, ui.Color{}, false},
	} {
		got, ok := msgTextColor(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("msgTextColor(%v) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
	if msgHex(ui.RGB(1, 0xab, 0xff)) != "#01abff" {
		t.Error(msgHex(ui.RGB(1, 0xab, 0xff)))
	}
}

func TestMsgStrongColorReachesReplies(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a, _ := liveApp()
	p := theme.Light()
	before := a.msgMarkdown(p).prose.Theme.Strong
	a.settingsTree = map[string]any{"ui": map[string]any{"strongColor": "#e5484d"}}
	if got := a.msgMarkdown(p).prose.Theme.Strong; got != ui.RGB(0xe5, 0x48, 0x4d) {
		t.Fatalf("bold ink %v, want #e5484d", got)
	}
	a.settingsTree = map[string]any{"ui": map[string]any{}}
	if got := a.msgMarkdown(p).prose.Theme.Strong; got != before {
		t.Fatalf("unset, bold ink %v, want the theme's %v", got, before)
	}
}
