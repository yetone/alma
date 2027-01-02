package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestHdcComposerUnfocusedBorderVisibleInLightMode(t *testing.T) {
	prevFlat := ui.FlatShadows
	ui.FlatShadows = true
	defer func() { ui.FlatShadows = prevFlat }()

	for _, scale := range []float32{1, 2} {
		application := New()
		t.Cleanup(application.Close)
		pal := theme.Light()
		pane := herdr.ChatPane{ID: "p1", Agent: "pi", Cwd: "/w", AgentStatus: "idle"}
		state := &hdcState{panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
		paneSt := &hdcPaneSt{key: "local:p1", sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", "http://127.0.0.1:1"), Pane: pane}}

		var cardBounds ui.Rect
		tester := ui.NewTester(func(ctx *ui.Context) {
			box := ui.Column(ctx).Width(640).Padding(24).Background(pal.Background)
			box.Children(func() {
				application.hdcComposer(ctx, pal, state, paneSt, herdr.ChatState{})
			})
			if rect := box.Bounds(); rect.W > 48 && rect.H > 48 {
				cardBounds = ui.Rect{X: rect.X + 24, Y: rect.Y + 24, W: rect.W - 48, H: rect.H - 48}
			}
		}, 640, 200)
		tester.SetScale(scale)
		tester.SetRendering(true)
		tester.Frame()
		tester.Frame()

		if cardBounds.W == 0 || cardBounds.H == 0 {
			t.Fatalf("scale=%v: composer card has empty bounds %+v", scale, cardBounds)
		}
		img := tester.Image()
		s := int(scale)
		left := int(cardBounds.X+0.5) * s
		right := int(cardBounds.X+cardBounds.W+0.5) * s
		top := int(cardBounds.Y+0.5) * s
		bottom := int(cardBounds.Y+cardBounds.H+0.5) * s
		midX := (left + right) / 2
		midY := (top + bottom) / 2

		checkEdge := func(name string, x0, y0, dx, dy int) {
			t.Helper()
			var minR uint8 = 0xff
			for step := -3; step <= 3; step++ {
				px := img.RGBAAt(x0+step*dx, y0+step*dy)
				if px.R < minR {
					minR = px.R
				}
			}
			if minR > 0xec {
				t.Errorf("scale=%v: unfocused light-mode composer %s edge has no visible border (darkest R=0x%02x, want <= 0xec near #e3e3e8)", scale, name, minR)
			}
		}

		checkEdge("top", midX, top, 0, 1)
		checkEdge("bottom", midX, bottom, 0, 1)
		checkEdge("left", left, midY, 1, 0)
		checkEdge("right", right, midY, 1, 0)
	}
}
