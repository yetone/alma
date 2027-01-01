package app

import "testing"

// A herdr pane sized to hdtGrid fills the screen view: every row, the last
// (Claude Code's status line) included, is in view with no scrolling, at
// Retina and fractional scales, and one row more would not fit (菜汤Andy:
// the 200×120 a herdr-core terminal has with no viewer put the input box
// below the view).
func TestHdtGridFitsTheView(t *testing.T) {
	for _, lineHeight := range []float64{1, ga1LineHeight, 1.5, 2} {
		checkHdtGridFitsTheView(t, lineHeight)
	}
}

func checkHdtGridFitsTheView(t *testing.T, lineHeight float64) {
	t.Helper()
	const cell = 0.6
	for _, dpr := range []float32{1, 1.25, 1.5, 2, 3} {
		for _, fit := range []bool{false, true} {
			for _, fontSize := range []float32{8, 11, 13, 13.5, 16, 22} {
				for w := float32(240); w <= 2400; w += 137 {
					for h := float32(120); h <= 1600; h += 91 {
						viewport := w - hdtViewInset
						cols, rows := hdtGrid(viewport, h, fontSize, cell, dpr, lineHeight, fit)
						if cols == 0 {
							continue
						}
						// The size the view draws at once the pane has these columns (hdtScreen).
						shown := fontSize
						if fit {
							shown = hdtClamp(viewport/(float32(cols)*cell), hdtFitMin, hdtSizeMax)
						}
						lh := ga1RowPitch(shown, dpr, lineHeight)
						contentH := hdtPadTop + float32(rows)*lh + hdtPadBottom
						if contentH > h+0.01 {
							t.Fatalf("dpr %v fit %v size %v view %vx%v: %d rows are %vpx, taller than the view", dpr, fit, fontSize, w, h, rows, contentH)
						}
						if rows < hdtGridMax && contentH+lh <= h-0.01 {
							t.Fatalf("dpr %v fit %v size %v view %vx%v: room for a row more than %d", dpr, fit, fontSize, w, h, rows)
						}
						textW := float32(cols) * fontSize * cell
						if textW > viewport+0.01 || (cols < hdtGridMax && textW+fontSize*cell <= viewport-0.01) {
							t.Fatalf("dpr %v size %v viewport %v: %d columns are %vpx", dpr, fontSize, viewport, cols, textW)
						}
						if fit && float32(cols)*shown*cell > viewport+0.01 {
							t.Fatalf("fit: %d columns at %v overflow %v", cols, shown, viewport)
						}
					}
				}
			}
		}
	}
}

func TestHdtGridExamples(t *testing.T) {
	for _, c := range []struct {
		name               string
		viewport, h, size  float32
		dpr                float32
		fit                bool
		wantCols, wantRows int
	}{
		// 13px at 1.25 is 16.25, 16.5 on a Retina screen: (720−22.75)/16.5.
		{"retina", 900 - hdtViewInset, 720, 13, 2, false, 111, 42},
		{"standard", 900 - hdtViewInset, 720, 13, 1, false, 111, 43},
		// Exactly 40 rows of 16.5px fit, not 39.
		{"exact", 600, hdtPadTop + hdtPadBottom + 40*16.5, 13, 2, false, 76, 40},
		{"not laid out", 0, 0, 13, 2, false, 0, 0},
		{"no room", 600, 30, 13, 2, false, 0, 0},
	} {
		cols, rows := hdtGrid(c.viewport, c.h, c.size, 0.6, c.dpr, ga1LineHeight, c.fit)
		if cols != c.wantCols || rows != c.wantRows {
			t.Errorf("%s: got %dx%d, want %dx%d", c.name, cols, rows, c.wantCols, c.wantRows)
		}
	}
}
