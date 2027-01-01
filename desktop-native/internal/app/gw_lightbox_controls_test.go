package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// TestGwLightboxControlsLightOnDark: the image viewer is dark in every
// theme, so its minimize, maximize and close are drawn light in every
// theme. They took the theme's own foreground when gwmWindowControls moved
// from MutedForeground to Foreground, and a light theme drew them black on
// black (GitHub: #1409).
func TestGwLightboxControlsLightOnDark(t *testing.T) {
	saved := gwmHide
	t.Cleanup(func() { gwmHide = saved })
	gwmHideOnce.Do(func() {})
	gwmHide = false // drawn, also when the tests run under a tiling WM

	a := New()
	for _, tc := range []struct {
		name string
		p    *theme.Palette
	}{{"light", theme.Light()}, {"dark", theme.Dark()}} {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Box(c).Fill().Background(ui.RGB(10, 10, 12)).Padding(5).Children(func() {
					a.gwControls(c, tc.p, nil, true)
				})
			}, 120, 40)
			tt.SetScale(2)
			tt.Frame()
			img := tt.Image()
			for _, label := range []string{
				i18n.T("windowControls.minimize", "Minimize"),
				i18n.T("windowControls.maximize", "Maximize"),
				i18n.T("windowControls.close", "Close"),
			} {
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("no %q button: %q", label, tt.Texts())
				}
				// The glyph's brightest pixel, at the tester's 2x.
				var top uint8
				for y := int(r.Y * 2); y < int((r.Y+r.H)*2); y++ {
					for x := int(r.X * 2); x < int((r.X+r.W)*2); x++ {
						px := img.RGBAAt(x, y)
						top = max(top, min(px.R, px.G, px.B))
					}
				}
				if top < 150 {
					t.Errorf("%s: brightest pixel is %d on the viewer's black, want a light glyph (>= 150)", label, top)
				}
			}
		})
	}
}
