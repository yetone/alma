package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestMdFigZoomHUD(t *testing.T) {
	for _, lo := range []float32{0.25, 0.5} {
		st := figureState{zoom: 1}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Box(c).Fill().Children(func() {
				zoomHUD(c, paletteDark, &st.zoom, lo, 4, .25, st.zoom == 1 && st.panX == 0, func() { st.panX = 0 })
			})
		}, 320, 200)
		if err := tt.Click("Zoom in"); err != nil {
			t.Fatal(err)
		}
		if st.zoom != 1.25 || !tt.HasText("125%") {
			t.Fatalf("zoom = %v, labels = %v", st.zoom, tt.Texts())
		}
		st.panX = 7
		if err := tt.Click("Reset"); err != nil {
			t.Fatal(err)
		}
		if st.zoom != 1 || st.panX != 0 {
			t.Fatalf("reset left zoom/pan at %v/%v", st.zoom, st.panX)
		}
		for st.zoom > lo {
			if err := tt.Click("Zoom out"); err != nil {
				t.Fatal(err)
			}
		}
		if st.zoom != lo {
			t.Fatalf("zoom crossed lower bound: %v < %v", st.zoom, lo)
		}
	}
}
