package app

// p1: the sidebar ThreadItem is a ghost <Button> (data-slot=button,
// size default), so index.css's density block resizes it too: min-height
// --ui-density-control-height-default, padding-inline
// --ui-density-control-padding-x, padding-block
// --ui-density-control-padding-y and gap --ui-density-control-gap
// (DENSITY_TOKENS, rem = 13). Electron's rows are 29.3 / 32.5 / 35.8 tall
// at compact / comfortable / spacious, and the virtualizer lays them at
// round(h + pb-1) = 33 / 36 / 39 pitches. The native row was measured at
// compact and stayed there at every density.

// p1DenRow is the row's height, padding-start, padding-block (for the
// h-auto multi-line row) and gap at the current density; compact returns
// the measured compact geometry unchanged. Density is the rows' spacing
// only: their start and the icon's gap stay where compact has them, so
// the list keeps its left edge under the sidebar's headers (Discord: WuSix).
func p1DenRow() (h, padStart, padY, gap float32) {
	h, padStart, padY, gap = mgRowH, 8, 5.2, 4.875 // Magpie's sidebar row: 30 high, 8 in
	if touchMode() {
		return sbTouchRow, padStart, sbTouchPadY, gap
	}
	d, _ := polDensity.Load().(string)
	t, ok := polDenTable[d]
	if !ok || d == "compact" {
		return
	}
	py := float32(0.55 * 13)
	if d == "spacious" {
		py = 0.75 * 13
	}
	return t.h, padStart, py, gap
}
