package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The command palette's frost during its 200ms entrance.
//
// CommandPalette.tsx fades its fixed root (transition-opacity duration-200)
// around the bg-black/40 backdrop-blur-[2px] backdrop and the
// bg-white/70 backdrop-blur-xl panel. In Chrome a translucent ancestor is a
// backdrop root, so both blurs see nothing until the fade ends and then
// snap on (ref4 light-7a-search-in-50/100 show no blur at all). With
// frPalFrostRamp the palette instead ramps blur radius and tint with the
// open progress, as the other dialogs do (dn_modal.go dnFrostFade): the
// root is never translucent; the backdrop and panel frost, the panel's
// border and shadow, and the panel's content fade on their own. Set it
// false for Chrome's exact snap.
const frPalFrostRamp = false // Electron parity: the blur snaps on (integrator choice)

// frPalFrost is frost at open progress v.
func frPalFrost(e ui.Element, p *theme.Palette, v float32, settled bool, radius float32, tint ui.Color) {
	if !frPalFrostRamp {
		frost(e, p, settled, radius, tint)
		return
	}
	dnFrostFade(e, p, v, radius, tint)
}

// frPalAlpha is col faded with the open progress, while the root is not.
func frPalAlpha(col ui.Color, v float32) ui.Color {
	if !frPalFrostRamp || v >= 1 {
		return col
	}
	col.A = uint8(float32(col.A)*max(v, 0) + 0.5)
	return col
}

// frPalContent fades the panel's content with the open progress, while
// the root is not.
func frPalContent(e ui.Element, v float32) ui.Element {
	if frPalFrostRamp && v < 1 {
		e.Opacity(max(v, 0))
	}
	return e
}
