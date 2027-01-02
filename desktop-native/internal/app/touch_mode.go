package app

import (
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Direct touch is separate from trackpad scrolling. Only a touchscreen
// selects the larger controls. Keep listening for new displays so a Mac
// can be docked or undocked without reopening the app.
var directTouchLayout atomic.Bool

func touchMode() bool { return directTouchLayout.Load() }

// InitDirectTouch runs on the UI thread before the first native window.
// The adapter accepts direct contacts only. Trackpads still use AppKit.
func InitDirectTouch() {
	mygo.SetTouchScrolling(true)
	update := func() { directTouchLayout.Store(mygo.HasTouchScreen()) }
	update()
	mygo.Screen.OnDisplaysChanged(update)
}

const (
	touchTarget = 48
	touchGap    = 6
)

func touchDim(desktop, tablet float32) float32 {
	if touchMode() {
		return tablet
	}
	return desktop
}

// Only the tools strip pans. Send and Stop stay under the same thumb, outside
// the scroll view, even while the width changes or the side pane opens.
func touchToolStrip(c *ui.Context, body func()) {
	if !touchMode() {
		body()
		return
	}
	ui.ScrollHorizontal(c.Key("touch-tool-scroll")).Grow(1).Shrink(1).MinWidth(0).Height(touchTarget + 8).Children(func() {
		ui.Row(c.Key("touch-tool-items")).Height(touchTarget + 8).PaddingX(4).
			AlignItems(ui.Center).Gap(touchGap).Shrink(0).Children(body)
	})
}

// The soft keyboard sends ordinary HID Return. A plain Return has the same
// meaning as in the expanded editor; the user's explicit send chords survive.
func composerMultiline(expanded bool) bool { return expanded || touchMode() }

// Keep press decoration independent from activation. The direct touch
// recognizer delivers an actual Clicked only once a tap has won.
func touchPressed(b ui.Element) bool { return b.Pressed() || b.TouchHighlighted() }

// The title strip's width budget must use the exact same value as both
// its meta buttons and dock actions. Keep legacy theme bands at their
// original height.
func touchTitleSize(n float32) float32 {
	if touchMode() && !w3On() && !qq2006On() {
		return 44
	}
	return n
}
func touchTitleTop(n float32) float32 {
	if touchTitleSize(iconBtn) > iconBtn {
		return (topBarH - 44) / 2
	}
	return n
}

// Menus consume a direct touch on the backdrop while the same click
// outside still reaches a mouse target, as on the desktop.
func touchMenuCapture(panel ui.Element, open bool, alsoInside ...ui.Element) {
	if touchMode() && open {
		panel.ConsumeOutsideTouch(alsoInside...)
	}
}
