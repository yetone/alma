package app

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestHDSOMPMenuMark(t *testing.T) {
	var a App
	a.hds.newTabMenu = true
	var sel hdsSel
	sel.State.Snapshot.Workspaces = []herdr.Workspace{{ID: "test", Label: "Example"}}
	sel.State.Installed = []herdr.AgentKind{"claude", "codex", "pi", "omp", "agy"}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Size(220, 320).Padding(12).Background(p.Background).Children(func() {
			anchor := ui.Box(c).Size(14, 4)
			a.hdsNewTabMenu(c, p, anchor, sel, nil, false)
			ui.Box(c).Grow(1)
			for _, kind := range []string{"pi", "omp"} {
				ui.Row(c).Height(26).Padding(0, 6.5).Gap(6.5).AlignItems(ui.Center).Label("small-" + kind).Children(func() {
					hdsAgentMark(c, p, kind, true, true)
					ui.Text(c, kind+" · muted").FontSize(12).TextColor(p.MutedForeground)
				})
			}
		})
	}, 220, 320)
	tt.SetScale(2)
	for _, name := range []string{"light", "dark"} {
		if name == "dark" {
			p = theme.Dark()
			tt.SetDark(true)
		}
		tt.Frame()
		tt.Advance(time.Second)
		img := tt.Image()
		for prefix, size := range map[string]int{"": 14, "small-": 11} {
			pi := hdsMarkMask(t, tt, img, prefix+"pi", size)
			omp := hdsMarkMask(t, tt, img, prefix+"omp", size)
			diff := 0
			for i := range pi {
				if pi[i] != omp[i] {
					diff++
				}
			}
			t.Logf("%s %dpt: silhouette difference %d/%d pixels", name, size, diff, len(pi))
			if diff*10 < len(pi) {
				t.Errorf("%s %dpt: pi and omp silhouettes differ at only %d/%d pixels", name, size, diff, len(pi))
			}
		}
	}
}

// Sample the icon after the row's 6.5pt inset at 2x. Ignore hue and
// antialiasing fringes so recoloring the same silhouette won't pass.
func hdsMarkMask(t *testing.T, tt *ui.Tester, img *image.RGBA, label string, size int) []bool {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok || r.H != 26 {
		t.Fatalf("missing row %q: %v, labels %v", label, tt.FindAll(label), tt.Texts())
	}
	x, y := int(2*r.X+13), int(2*r.Y+r.H)-size
	bg := img.RGBAAt(x-4, y)
	mask := make([]bool, 4*size*size)
	ink := 0
	var pink, blue bool
	for i := range mask {
		v := img.RGBAAt(x+i%(2*size), y+i/(2*size))
		dr, dg, db := int(v.R)-int(bg.R), int(v.G)-int(bg.G), int(v.B)-int(bg.B)
		if dr*dr+dg*dg+db*db > 3*32*32 {
			mask[i] = true
			ink++
			pink = pink || int(v.R) > int(v.G)+60 && v.B > 160
			blue = blue || int(v.B) > int(v.R)+60 && v.G > 110
		}
	}
	if label == "omp" && (!pink || !blue) {
		t.Error("OMP menu mark lost its pink-to-blue gradient")
	}
	if ink < len(mask)/10 || ink > len(mask)*3/4 {
		t.Errorf("%s: unexpected visible area %d/%d", label, ink, len(mask))
	}
	return mask
}
