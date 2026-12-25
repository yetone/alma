package app

import (
	"testing"

	"github.com/egoist/mygo"
)

// TestQwQcBounds: the Quick Chat window opens centered horizontally,
// qwQcBottomGap above the bottom of the work area, and wholly inside it.
// The work area is in DIP, so the Windows screen reported in issue #152
// (2560×1440 at 125%) is a 2048×1104 work area with a 600×400 default
// window at (724, 654) — not at the top of the screen.
func TestQwQcBounds(t *testing.T) {
	primary := mygo.Rectangle{X: 0, Y: 0, Width: 2048, Height: 1104}
	second := mygo.Rectangle{X: 2048, Y: 0, Width: 1920, Height: 1040}
	for _, c := range []struct {
		name         string
		wa           mygo.Rectangle
		w, h         int
		x, y, bw, bh int
	}{
		{"125% primary, default size", primary, 600, 400, 724, 654, 600, 400},
		{"125% primary, saved smaller than work area", primary, 800, 700, 624, 354, 800, 700},
		{"offset second display", second, 600, 400, 2048 + 660, 590, 600, 400},
		{"taller than work area: fit, keep the gap", primary, 800, 2000, 624, 0, 800, 1054},
		{"wider than work area: fit", primary, 4000, 400, 0, 654, 2048, 400},
		{"snapped/maximized saved size: default", primary, 2048, 1104, 724, 654, 600, 400},
		{"tiny work area", mygo.Rectangle{X: 0, Y: 0, Width: 400, Height: 300}, 2048, 1104, 0, 0, 400, 250},
	} {
		x, y, bw, bh := qwQcBounds(c.wa, c.w, c.h)
		if x != c.x || y != c.y || bw != c.bw || bh != c.bh {
			t.Errorf("%s: qwQcBounds = (%d,%d %d×%d), want (%d,%d %d×%d)", c.name, x, y, bw, bh, c.x, c.y, c.bw, c.bh)
		}
		if y < c.wa.Y || x < c.wa.X || y+bh > c.wa.Y+c.wa.Height || x+bw > c.wa.X+c.wa.Width {
			t.Errorf("%s: (%d,%d %d×%d) not inside work area %+v", c.name, x, y, bw, bh, c.wa)
		}
	}
}
