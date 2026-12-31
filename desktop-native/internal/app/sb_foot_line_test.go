package app

import (
	"fmt"
	"image/color"
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

// footLine is how far over the foot's first button a line is drawn across
// the sidebar, 0 for none: a row of pixels unlike the one right over the
// button, from side to side.
func footLine(tt *ui.Tester, btn ui.Rect, w float32) float32 {
	img := tt.Image()
	at := func(x, y float32) color.RGBA {
		return color.RGBAModel.Convert(img.At(int(x*2), int(y*2))).(color.RGBA)
	}
	off := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
	for up := float32(2); up <= 24; up += 0.5 {
		n, all := 0, 0
		for x := float32(24); x < w-24; x += 2 {
			p, q := at(x, btn.Y-up), at(x, btn.Y-1)
			all++
			if max(off(p.R, q.R), off(p.G, q.G), off(p.B, q.B)) > 2 {
				n++
			}
		}
		if n > all*9/10 {
			return up
		}
	}
	return 0
}

// No sidebar has a line over its foot, whatever its mode or tab: Project
// and Smart had one and the others none, so it came and went as one
// switched.
func TestFootHasNoLine(t *testing.T) {
	const w = 300
	check := func(t *testing.T, tt *ui.Tester, btn, name string) {
		t.Helper()
		if os.Getenv("ALMA_SHOTS") != "" {
			footShot(t, tt, "line-"+name)
		}
		b, ok := tt.Find(btn)
		if !ok || b.Y < 600 {
			t.Fatalf("no foot: %s is at %+v; %q", btn, b, tt.Texts())
		}
		if up := footLine(tt, b, w); up != 0 {
			t.Errorf("a line %v over the foot's buttons", up)
		}
	}
	for _, dark := range []bool{false, true} {
		look := map[bool]string{false: "light", true: "dark"}[dark]
		for _, mode := range []string{"chrono", "project", "gtd", "smart"} {
			t.Run(mode+"-"+look, func(t *testing.T) {
				_, tt, _ := newFootCase(t, footCase{mode: mode, width: w, dark: dark})
				check(t, tt, "More", mode+"-"+look)
			})
		}
		for _, tab := range []struct{ name, route, btn string }{
			{"inbox", ibxRoute, "More"},
			{"herdr", "/agents", "Settings"},
			{"desktop", "/agents/local/screen", "Settings"},
		} {
			t.Run(fmt.Sprint(tab.name, "-", look), func(t *testing.T) {
				a, tt, frames := newFootCase(t, footCase{mode: "project", width: w, dark: dark})
				a.rcRoot().navigate(tab.route)
				frames(40)
				check(t, tt, tab.btn, tab.name+"-"+look)
			})
		}
	}
}
