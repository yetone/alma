//go:build linux && (amd64 || arm64)

package linux

import (
	"math"
	"testing"

	"github.com/egoist/mygo/internal/platform"
)

func TestComputeExtraScale(t *testing.T) {
	cases := []struct {
		name     string
		dpi      float64
		gtkScale int32
		want     float64
	}{
		{name: "100% standard", dpi: 96, gtkScale: 1, want: 1},
		{name: "125% xft-only", dpi: 120, gtkScale: 1, want: 1.25},
		{name: "150% xft-only", dpi: 144, gtkScale: 1, want: 1.5},
		{name: "175% xft-only", dpi: 168, gtkScale: 1, want: 1.75},
		{name: "200% xft-only", dpi: 192, gtkScale: 1, want: 2},
		{name: "200% GDK_SCALE=2 + Xft.dpi=192", dpi: 192, gtkScale: 2, want: 1},
		{name: "200% GDK_SCALE=2 + Xft.dpi=144", dpi: 144, gtkScale: 2, want: 1},
		{name: "200% GDK_SCALE=2 + Xft.dpi=96", dpi: 96, gtkScale: 2, want: 1},
		{name: "250% GDK_SCALE=2 + Xft.dpi=240", dpi: 240, gtkScale: 2, want: 1.25},
		{name: "GNOME Wayland 150% (scale=2, res=144)", dpi: 144, gtkScale: 2, want: 1},
		{name: "near-1 tolerance", dpi: 96.5, gtkScale: 1, want: 1},
		{name: "zero dpi", dpi: 0, gtkScale: 1, want: 1},
		{name: "negative dpi", dpi: -1, gtkScale: 1, want: 1},
		{name: "NaN dpi", dpi: math.NaN(), gtkScale: 1, want: 1},
		{name: "Inf dpi", dpi: math.Inf(1), gtkScale: 1, want: 1},
		{name: "zero gtkScale treated as 1", dpi: 144, gtkScale: 0, want: 1.5},
		{name: "extreme dpi clamped to 4x", dpi: 960, gtkScale: 1, want: 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := computeExtraScale(tc.dpi, tc.gtkScale)
			if math.Abs(got-tc.want) > 1e-6 {
				t.Fatalf("computeExtraScale(%v, %d) = %v, want %v", tc.dpi, tc.gtkScale, got, tc.want)
			}
		})
	}
}

func TestDPIConversionHelpers(t *testing.T) {
	if got := dipToGTK(800, 1.5); got != 1200 {
		t.Fatalf("dipToGTK(800, 1.5) = %d, want 1200", got)
	}
	if got := gtkToDIP(1200, 1.5); got != 800 {
		t.Fatalf("gtkToDIP(1200, 1.5) = %d, want 800", got)
	}
	if got := dipToGTK(100, 1); got != 100 || gtkToDIP(100, 1) != 100 {
		t.Fatalf("identity scale failed")
	}

	orig := platform.Rect{X: 100, Y: 200, Width: 800, Height: 600}
	for _, scale := range []float64{1, 1.25, 1.5, 1.75, 2} {
		gtk := rectDIPToGTK(orig, scale)
		back := rectGTKToDIP(gtk, scale)
		if back != orig {
			t.Fatalf("scale %v round-trip: orig=%+v gtk=%+v back=%+v", scale, orig, gtk, back)
		}
	}

	rf := rectFScale(platform.RectF{X: 10, Y: 20, W: 100, H: 50}, 1.5)
	wantRF := platform.RectF{X: 15, Y: 30, W: 150, H: 75}
	if rf != wantRF {
		t.Fatalf("rectFScale = %+v, want %+v", rf, wantRF)
	}
}
