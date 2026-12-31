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

// VbMainVibrancy is the Windows platform base; macOS's selectable material
// (including the opt-in translucent sidebar) is resolved in glass.go.
func VbMainVibrancy() mygo.Vibrancy {
	if runtime.GOOS == "windows" {
		return mygo.VibrancyMica
	}
	return mygo.VibrancyNone
}

// vbMica follows this window, including a preference change before the native
// backdrop has been removed. Retro themes always paint their own chrome.
func vbMica(c *ui.Context) bool {
	return c.Vibrancy() && !c.Preferences().ReduceTransparency && !w3On()
}

// vbMicaFill is fill, or its veil where the main window shows Mica. Under
// the glass material (p.Glass) the palette's alphas are already modulated,
// so the fill is used as is.
func vbMicaFill(c *ui.Context, p *theme.Palette, fill ui.Color, veil float32) ui.Color {
	if vbMica(c) && !p.Glass {
		return fill.Alpha(veil)
	}
	return fill
}

// vbSidebarFill is the sidebar's translucent veil over native vibrancy when
// enabled (Windows Mica, or macOS when the user explicitly opts in).
func vbSidebarFill(c *ui.Context, p *theme.Palette) ui.Color {
	veil := float32(0.35)
	if vbMac {
		veil = 0.72
	}
	return vbMicaFill(c, p, p.Sidebar, veil)
}

// vbMainFill is the conversation canvas background: solid opaque under native
// vibrancy so wallpaper colors never bleed into prose, and using the configured
// pane opacity when p.Glass is active.
func vbMainFill(c *ui.Context, p *theme.Palette) ui.Color {
	return p.Background
}

// vbDockFill is the right-hand workspace dock's background: solid mixed surface
// under native vibrancy so panes stay crisp without wallpaper bleed, and matching
// the configured pane opacity when p.Glass is active.
func vbDockFill(c *ui.Context, p *theme.Palette) ui.Color {
	base := p.Background.Mix(p.Muted, 0.3)
	if p.Glass {
		base.A = p.Background.A // the muted tint must not raise the configured pane opacity
	}
	return base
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
