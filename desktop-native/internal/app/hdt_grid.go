package app

import "math"

// hdtGridMax is the most cells a side the view asks a pane for.
const (
	hdtGridMax   = 1000
	hdtGridSlack = 1e-3
)

// hdtGridCols is the column count viewport holds at fontSize in a face of
// cell width per point: 0 when not laid out or too narrow for a terminal.
func hdtGridCols(viewport, fontSize, cell float32) int {
	if viewport <= 0 || fontSize <= 0 || cell <= 0 {
		return 0
	}
	// A hair of slack: a width that is exactly n cells is n.
	cols := int(math.Floor(float64(viewport/(fontSize*cell)) + hdtGridSlack))
	if cols < 2 {
		return 0
	}
	return min(cols, hdtGridMax)
}

// hdtGrid is the terminal grid a herdr screen view holds whole: viewport
// is the text's width (the box's, less hdtViewInset and the bar's gutter),
// height the box's. Columns are what the width takes at the user's font
// size; rows what fits under the padding at the row pitch the view will
// draw them at, which in fit mode is the size that fills the width with
// those columns (as hdtScreen works it out once the pane has them). The
// pane is sized to it, so a full-screen program's last row (Claude Code's
// input box and status line) is on screen with no scrolling. 0, 0 when
// the box isn't laid out yet or has no room for a terminal.
func hdtGrid(viewport, height, fontSize, cell, dpr float32, lineHeight float64, fit bool) (cols, rows int) {
	if height <= 0 {
		return 0, 0
	}
	cols = hdtGridCols(viewport, fontSize, cell)
	if cols == 0 {
		return 0, 0
	}
	size := fontSize
	if fit {
		size = hdtClamp(viewport/(float32(cols)*cell), hdtFitMin, hdtSizeMax)
	}
	rows = int(math.Floor(float64((height-hdtPadTop-hdtPadBottom)/ga1RowPitch(size, dpr, lineHeight)) + hdtGridSlack))
	if rows < 2 {
		return 0, 0
	}
	return cols, min(rows, hdtGridMax)
}
