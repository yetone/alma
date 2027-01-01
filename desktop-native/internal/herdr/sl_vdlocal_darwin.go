//go:build darwin

package herdr

import (
	"math"

	"github.com/ebitengine/purego/objc"
)

// The person at the Mac while the phone has its display (Fit to phone):
// the display sits beside the Mac's main one but shows on no screen here,
// so a window the phone took looks dead from the Dock (Discord:
// xiaoyumuxi). The app side (app/sl_vdlocal_darwin.go) watches the Mac's
// own input; these are the looks and moves it asks for.

// SlVDArea is where display info lies, in global points.
func SlVDArea(info SlVirtualDisplayInfo) (x, y, w, h float64) {
	if info.ID != 0 && slLoadVD() == nil {
		if b := slVD.bounds(info.ID); b.W > 0 && b.H > 0 {
			return b.X, b.Y, b.W, b.H
		}
	}
	s := info.Scale
	if s <= 0 {
		s = 1
	}
	return info.X, info.Y, info.Width / s, info.Height / s
}

// SlVDHome is the middle of the Mac's main display, in global points.
func SlVDHome() (x, y float64, ok bool) {
	if slLoadVD() != nil {
		return 0, 0, false
	}
	b := slVD.bounds(slVDOwnMain())
	if b.W <= 0 || b.H <= 0 {
		return 0, 0, false
	}
	return b.X + b.W/2, b.Y + b.H/2, true
}

// slVDFrontPID is the Mac's frontmost app's process (0: none).
func slVDFrontPID() int32 {
	var pid int32
	slPool(func() {
		sel := objc.RegisterName
		ws := objc.ID(objc.GetClass("NSWorkspace")).Send(sel("sharedWorkspace"))
		if ws == 0 {
			return
		}
		if fa := ws.Send(sel("frontmostApplication")); fa != 0 {
			pid = objc.Send[int32](fa, sel("processIdentifier"))
		}
	})
	return pid
}

// SlVDReclaimFront brings the frontmost app's front window back off
// display info when it lies there: the person at the Mac brought the app
// forward (the Dock, Cmd-Tab, a click) and it would sit on a display they
// can't see. It goes back where it was before the display came (before),
// else into the middle of the main display. Reports whether it moved one.
func SlVDReclaimFront(info SlVirtualDisplayInfo, before SlVDWindows) bool {
	if info.ID == 0 || slLoadVD() != nil || !slVD.axTrusted() {
		return false
	}
	pid := slVDFrontPID()
	if pid <= 0 {
		return false
	}
	ax, ay, aw, ah := SlVDArea(info)
	area := slCGRect{ax, ay, aw, ah}
	// The window list runs front to back: the app's first is its front one.
	var win slVDWindow
	for _, w := range slVDTargetWindows(pid, 0) {
		if w.bounds.W >= 40 && w.bounds.H >= 40 {
			win = w
			break
		}
	}
	if win.id == 0 || !slInside(win.bounds, area) || !SlVDOnline(info.ID) {
		return false
	}
	return slVDReclaim(win, area, before)
}

func slVDReclaim(win slVDWindow, area slCGRect, before SlVDWindows) bool {
	to, ok := slCGRect{}, false
	for _, w := range before {
		if w.pid == win.pid && w.id == win.id && !slInside(w.bounds, area) {
			to, ok = w.bounds, true
			break
		}
	}
	if !ok {
		m := slVD.bounds(slVDOwnMain())
		if m.W <= 0 || m.H <= 0 {
			return false
		}
		to = slVDCentred(win.bounds, m)
	}
	slVDMoveWindowsOf(win.pid, map[uint32]slCGRect{win.id: to})
	slVDRaiseWindowOf(win.pid, win.id)
	return true
}

// slVDCentred is a window of w's size (shrunk to fit) in the middle of m,
// below the menu bar.
func slVDCentred(w, m slCGRect) slCGRect {
	const menuBar = 25
	ww := math.Min(w.W, m.W*0.9)
	hh := math.Min(w.H, (m.H-menuBar)*0.9)
	return slCGRect{X: m.X + (m.W-ww)/2, Y: m.Y + menuBar + (m.H-menuBar-hh)/2, W: ww, H: hh}
}
