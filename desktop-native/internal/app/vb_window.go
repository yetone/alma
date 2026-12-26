package app

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Window materials and corners, as Electron sets them on macOS, and Mica
// behind the main window on Windows 11 (VbMainVibrancy). Nothing on Linux.

// vbMac is whether the platform materials and corners below apply.
var vbMac = runtime.GOOS == "darwin"

// VbMainVibrancy is the main window's material: Mica on Windows, which
// Windows 11 22H2 and later show behind the sidebar, tinted by the
// wallpaper as Windows' own apps are, and Windows 10 shows none of
// (X, 2026-12-01: "Mica on the Windows version, as Codex has it, would make
// the light theme look much better"). None elsewhere: macOS keeps its
// opaque look.
func VbMainVibrancy() mygo.Vibrancy {
	if runtime.GOOS == "windows" {
		return mygo.VibrancyMica
	}
	return mygo.VibrancyNone
}

// vbMica reads this window's material; retro themes keep opaque panes.
func vbMica(c *ui.Context) bool { return c.Vibrancy() && !w3On() }

// vbMicaFill is fill, or its veil where the main window shows Mica. Under
// the glass material (p.Glass) the palette's alphas are already modulated,
// so the fill is used as is.
func vbMicaFill(c *ui.Context, p *theme.Palette, fill ui.Color, veil float32) ui.Color {
	if vbMica(c) && !p.Glass {
		return fill.Alpha(veil)
	}
	return fill
}

// VbWindowCornerRadius is the 26px corner the main window's page cuts
// itself to on macOS (Layout.tsx, SettingsWindow.tsx: rounded-[26px] on
// the shell and its bg-background backdrop); 0 elsewhere.
func VbWindowCornerRadius() int {
	if vbMac {
		return n1MacWindowRadius() // n1: c1aaeb42 (was 26)
	}
	return 0
}

// vbPipVibrancy is pipStack.ts's vibrancy: 'hud' (visualEffectState
// 'active'), the frosted material in the letterbox around the frame.
func vbPipVibrancy() mygo.Vibrancy {
	if vbMac {
		return mygo.VibrancyHUD
	}
	return mygo.VibrancyNone
}

// vbPipBackdrop is the panel's fill: clear where the HUD material shows
// (pipStackHtml.ts's html/body are transparent), the window's #1c1c1e
// where it does not.
func vbPipBackdrop(c *ui.Context, fill ui.Color) ui.Color {
	if c.Vibrancy() {
		return ui.Transparent
	}
	return fill
}

// vbNtVibrancy is the native toast's NSVisualEffectView (alma-notifications
// addon.mm: Popover material, behind the window, active), cut to the card
// with vbNtRegion.
func vbNtVibrancy() mygo.Vibrancy {
	if vbMac {
		return mygo.VibrancyPopover
	}
	return mygo.VibrancyNone
}

// vbNtCardFill is the card's fill: the addon's toast.html card has none,
// the material is its background; the fallback panel's bg-card/82.
func vbNtCardFill(c *ui.Context, fill ui.Color) ui.Color {
	if c.Vibrancy() {
		return ui.Transparent
	}
	return fill
}

// vbNtInit hides the material of a card's new window until the card shows.
func vbNtInit(it *qwNtItem) {
	if !vbMac || it.win == nil {
		return
	}
	it.vbLast = mygo.VibrancyRegion{}
	it.win.SetVibrancyRegion(&it.vbLast)
}

// vbNtRegion cuts the panel's material to the card in a frame laid out at
// b (qwNtFrame), as the frame's transform (translate x, y; scale about the
// card's top center) and opacity move it; an empty b hides it.
func vbNtRegion(it *qwNtItem, b ui.Rect, x, y, scale, opacity float32) {
	w := it.win
	if !vbMac || w == nil || w.IsDestroyed() {
		return
	}
	var r mygo.VibrancyRegion
	if b.W > 0 && b.H > qwNtHitPad {
		cx, cy := b.X+qwNtHitPad, b.Y+qwNtHitPad
		cw, ch := float32(qwNtCardW), b.H-qwNtHitPad
		ox, oy := cx+cw/2, b.Y // TransformOrigin
		r = mygo.VibrancyRegion{
			X:       float64(ox + (cx-ox)*scale + x),
			Y:       float64(oy + (cy-oy)*scale + y),
			Width:   float64(cw * scale),
			Height:  float64(ch * scale),
			Radius:  float64(qwNtCardRadius * scale),
			Opacity: float64(opacity),
		}
	}
	if r == it.vbLast {
		return
	}
	it.vbLast = r
	w.SetVibrancyRegion(&r)
}
