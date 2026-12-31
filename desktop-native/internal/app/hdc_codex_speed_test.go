package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestHdcCodexSpeed(t *testing.T) {
	fast := i18n.T("reasoning.fast", "Fast")
	for tier, want := range map[string]string{
		"": "", "unrecognized": "", "default": i18n.T("reasoning.standard", "Standard"),
		"priority": fast, "fast": fast, "ultrafast": i18n.T("reasoning.ultrafast", "Ultrafast"), "flex": "Flex",
	} {
		st := herdr.ParseAgentSettings(map[string]any{"serviceTier": tier})
		tt := ui.NewTester(func(c *ui.Context) {
			hdcCodexSpeed(c, theme.Light(), st)
		}, 160, 48)
		tt.Frame()
		if (want == "" && len(tt.Texts()) > 0) || (want != "" && !slices.Contains(tt.Texts(), want)) {
			t.Errorf("tier %q: got %v, want %q", tier, tt.Texts(), want)
		}
	}
}
