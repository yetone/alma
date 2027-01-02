package ui

import (
	"image/color"
	"testing"
)

func TestShadowHalfSpreadDrawsAllFourSides(t *testing.T) {
	border := Hex("#e3e3e8")
	want := color.RGBA{R: 0xe3, G: 0xe3, B: 0xe8, A: 0xff}

	for _, tc := range []struct {
		name  string
		scale float32
	}{
		{"1x", 1},
		{"1.5x", 1.5},
		{"2x", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tester := NewTester(func(ctx *Context) {
				Box(ctx).Fill().Background(Hex("#ffffff")).Children(func() {
					Box(ctx.Key("card")).Absolute().Left(40).Top(40).Width(120).Height(60).
						Radius(12).Background(Hex("#ffffff")).Shadow(0, 0, 0, 0.5, border)
				})
			}, 200, 140)
			tester.SetScale(tc.scale)
			tester.SetRendering(true)
			tester.Frame()

			img := tester.Image()
			scale := int(tc.scale * 2) // avoid float drift for 1x/1.5x/2x
			px := func(dip int) int { return dip * scale / 2 }

			midX := px(40 + 60)
			midY := px(40 + 30)
			left := px(40)
			right := px(40 + 120)
			top := px(40)
			bottom := px(40 + 60)

			hasBorderAlong := func(label string, x0, y0, dx, dy, steps int) {
				t.Helper()
				for step := 0; step < steps; step++ {
					got := img.RGBAAt(x0+step*dx, y0+step*dy)
					if got.R != 0xff || got.G != 0xff || got.B != 0xff {
						if got != want {
							// Antialiased partial pixel still proves the edge is drawn,
							// but for snapped integer spread it should be crisp border color.
							t.Errorf("%s edge pixel = #%02x%02x%02x, want crisp #%02x%02x%02x", label, got.R, got.G, got.B, want.R, want.G, want.B)
						}
						return
					}
				}
				t.Errorf("%s edge is missing (all pixels #ffffff)", label)
			}

			hasBorderAlong("top", midX, top-2, 0, 1, 3)
			hasBorderAlong("bottom", midX, bottom, 0, 1, 3)
			hasBorderAlong("left", left-2, midY, 1, 0, 3)
			hasBorderAlong("right", right, midY, 1, 0, 3)
		})
	}

	t.Run("fractional position and negative spread stay symmetric", func(t *testing.T) {
		tester := NewTester(func(ctx *Context) {
			Box(ctx).Fill().Background(Hex("#ffffff")).Children(func() {
				Box(ctx.Key("frac")).Absolute().Left(40.25).Top(40.25).Width(120).Height(60).
					Radius(8).Background(Hex("#ffffff")).Shadow(0, 0, 0, 0.5, border)
				Box(ctx.Key("neg")).Absolute().Left(10).Top(10).Width(10).Height(10).
					Background(Hex("#ffffff")).Shadow(0, 2, 4, -8, RGBA(0, 0, 0, 0.3))
			})
		}, 200, 140)
		tester.SetScale(1)
		tester.SetRendering(true)
		tester.Frame()

		img := tester.Image()
		for _, edge := range []struct {
			name string
			x, y int
		}{
			{"top", 100, 39},
			{"bottom", 100, 100},
			{"left", 39, 70},
			{"right", 160, 70},
		} {
			if got := img.RGBAAt(edge.x, edge.y); got != want {
				t.Errorf("%s edge at (%d,%d) = #%02x%02x%02x, want #%02x%02x%02x",
					edge.name, edge.x, edge.y, got.R, got.G, got.B, want.R, want.G, want.B)
			}
		}
	})
}
