package app

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// dnFrostFade is the custom Dialog's backdrop (bg-black/30
// backdrop-blur-[3px] transition-opacity duration-200) at progress v: the
// tint and the blur ramp in together, as chatview_updater's scrim does,
// instead of a plain tint that turns frosted only once settled. The layer
// must not sit inside a group opacity (a backdrop material can't), so the
// dialogs fade their panel, not their root.
func dnFrostFade(e ui.Element, p *theme.Palette, v, radius float32, tint ui.Color) {
	tint = lightScrim(tint)
	switch {
	case v <= 0:
	case v >= 1:
		frost(e, p, true, radius, tint)
	default:
		t := tint
		t.A = uint8(float32(t.A)*v + 0.5)
		e.Material(frosted{glass.Blur{Radius: glassFrostSigma(p, radius*v)}, t})
	}
}
