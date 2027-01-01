package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestVoiceItemCanCancelDownload(t *testing.T) {
	cancelled := false
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(600).Padding(16).Children(func() {
			voiceItemRow(c, theme.Light(), "voice-zh", voiceItem{
				name: "Chinese", loading: true, figure: "40%", detail: "40 of 100 MB",
				cancelLabel: "Cancel", cancel: func() { cancelled = true },
			})
		})
	}, 640, 240)
	settle := func() {
		for i := 0; i < 4; i++ {
			tt.Frame()
		}
	}
	settle()
	buttons := tt.FindAll("Cancel")
	if len(buttons) == 0 {
		t.Fatalf("no cancel control: %q", tt.Texts())
	}
	button := buttons[0]
	tt.ClickAt(button.X+button.W/2, button.Y+button.H/2)
	settle()
	if !cancelled {
		t.Fatal("cancel control did not invoke the download cancellation")
	}
}
