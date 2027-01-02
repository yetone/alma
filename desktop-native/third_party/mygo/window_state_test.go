//go:build !js

package mygo

import (
	"testing"

	"github.com/egoist/mygo/internal/platform"
)

// A MacBook's display (menu bar 37pt, Dock 70pt) and, to its left, a
// second one.
var (
	wsLaptop = platform.Display{ID: 1, Primary: true,
		Bounds:   platform.Rect{Width: 1512, Height: 982},
		WorkArea: platform.Rect{Y: 37, Width: 1512, Height: 875}}
	wsExternal = platform.Display{ID: 2,
		Bounds:   platform.Rect{X: -2560, Y: -200, Width: 2560, Height: 1440},
		WorkArea: platform.Rect{X: -2560, Y: -175, Width: 2560, Height: 1415}}
	wsDefault = Size{1200, 800}
)

func wsInside(r Rectangle, wa platform.Rect) bool {
	return r.X >= wa.X && r.Y >= wa.Y && r.X+r.Width <= wa.X+wa.Width && r.Y+r.Height <= wa.Y+wa.Height
}

func TestPlaceRestoredKeepsNormalBounds(t *testing.T) {
	r := Rectangle{100, 80, 1200, 800}
	if got := placeRestored(r, wsDefault, []platform.Display{wsLaptop}); got != r {
		t.Fatalf("got %v, want %v kept", got, r)
	}
}

// Electron's window-state.json kept getBounds() of a full-screen window,
// the whole display, and older versions could keep a maximized frame as
// the normal one: the window covered the display, under the menu bar, and
// macOS took it for a zoomed window that could not get smaller.
func TestPlaceRestoredFullScreenFrameIsNotNormalBounds(t *testing.T) {
	for _, r := range []Rectangle{
		{0, 0, 1512, 982},  // the display, full screen
		{0, 37, 1512, 875}, // the work area, zoomed
		{-4, 30, 1600, 900},
	} {
		got := placeRestored(r, wsDefault, []platform.Display{wsLaptop})
		if got.Width != 1200 || got.Height != 787 { // 800 limited to 90% of 875
			t.Errorf("%v: got %v, want the default size", r, got)
		}
		if !wsInside(got, wsLaptop.WorkArea) || fillsWorkArea(got, wsLaptop.WorkArea) {
			t.Errorf("%v: got %v, not a normal window in %v", r, got, wsLaptop.WorkArea)
		}
	}
}

func TestPlaceRestoredClampsToWorkArea(t *testing.T) {
	for _, r := range []Rectangle{
		{200, 0, 1000, 700},     // top under the menu bar
		{200, 400, 1000, 700},   // bottom under the Dock
		{1000, 100, 1000, 700},  // right edge off the display
		{-300, 100, 1000, 700},  // left edge off it, no other display there
		{100, 10, 1400, 1100},   // taller than the display
		{-100, -500, 1600, 600}, // mostly above the display
	} {
		got := placeRestored(r, wsDefault, []platform.Display{wsLaptop})
		if !wsInside(got, wsLaptop.WorkArea) {
			t.Errorf("%v: got %v, outside the work area %v", r, got, wsLaptop.WorkArea)
		}
	}
	// Only as far as it must: the size is kept, the place moved down.
	if got := placeRestored(Rectangle{200, 0, 1000, 700}, wsDefault, []platform.Display{wsLaptop}); got != (Rectangle{200, 37, 1000, 700}) {
		t.Errorf("got %v, want {200 37 1000 700}", got)
	}
}

// Saved on a display that is gone: the window comes back centered on the
// primary display, not where nothing shows it.
func TestPlaceRestoredOffscreenComesBack(t *testing.T) {
	r := Rectangle{-2000, 100, 1300, 900}
	got := placeRestored(r, wsDefault, []platform.Display{wsLaptop})
	if !wsInside(got, wsLaptop.WorkArea) {
		t.Fatalf("got %v, outside %v", got, wsLaptop.WorkArea)
	}
	if got.Width != 1300 || got.Height != 875 {
		t.Errorf("got %v, want its width kept and its height limited", got)
	}
	// With the display still there, it stays on it.
	if got := placeRestored(r, wsDefault, []platform.Display{wsLaptop, wsExternal}); got != r {
		t.Errorf("on the external display: got %v, want %v", got, r)
	}
	// Mostly on the external display, a little on the laptop's: it goes
	// whole onto the external one.
	r = Rectangle{-1100, 700, 1200, 800}
	got = placeRestored(r, wsDefault, []platform.Display{wsLaptop, wsExternal})
	if !wsInside(got, wsExternal.WorkArea) {
		t.Errorf("straddling: got %v, outside %v", got, wsExternal.WorkArea)
	}
}

func TestNextWindowStateKeepsNormalBounds(t *testing.T) {
	ds := []platform.Display{wsLaptop}
	prev := WindowState{X: 100, Y: 80, Width: 1200, Height: 800}
	if got := nextWindowState(prev, false, false, false, Rectangle{150, 90, 1100, 700}, ds); got != (WindowState{X: 150, Y: 90, Width: 1100, Height: 700}) {
		t.Errorf("normal: got %+v", got)
	}
	// Maximized, full screen or minimized, the normal bounds stay.
	if got := nextWindowState(prev, true, false, false, Rectangle{0, 37, 1512, 875}, ds); got != (WindowState{X: 100, Y: 80, Width: 1200, Height: 800, Maximized: true}) {
		t.Errorf("maximized: got %+v", got)
	}
	if got := nextWindowState(prev, false, true, false, Rectangle{0, 0, 1512, 982}, ds); got != (WindowState{X: 100, Y: 80, Width: 1200, Height: 800, FullScreen: true}) {
		t.Errorf("full screen: got %+v", got)
	}
	if got := nextWindowState(prev, false, false, true, Rectangle{0, 0, 10, 10}, ds); got != prev {
		t.Errorf("minimized: got %+v", got)
	}
}

// A window leaving full screen has lost its full-screen style while its
// frame is still the display's, and macOS's tiling fills the work area
// without zooming: neither frame becomes the normal bounds.
func TestNextWindowStateFullScreenFrameIsNotNormalBounds(t *testing.T) {
	ds := []platform.Display{wsLaptop, wsExternal}
	prev := WindowState{X: 100, Y: 80, Width: 1200, Height: 800}
	for _, b := range []Rectangle{
		{0, 0, 1512, 982},
		{0, 37, 1512, 875},
		{-2560, -200, 2560, 1440},
	} {
		got := nextWindowState(prev, false, false, false, b, ds)
		if got.X != prev.X || got.Y != prev.Y || got.Width != prev.Width || got.Height != prev.Height {
			t.Errorf("%v became the normal bounds: %+v", b, got)
		}
		if !got.Maximized || got.FullScreen {
			t.Errorf("%v: got %+v, want kept as maximized", b, got)
		}
	}
	// And restored, it is a normal window again.
	got := nextWindowState(WindowState{}, false, false, false, Rectangle{0, 0, 1512, 982}, ds)
	if got.Width != 0 || got.Height != 0 {
		t.Errorf("a first state of the display's frame: %+v, want none", got)
	}
}

func TestFitInWorkAreaKeepsNewWindowOnScreen(t *testing.T) {
	displays := []platform.Display{{Primary: true, Bounds: platform.Rect{Width: 1093, Height: 614}, WorkArea: platform.Rect{Width: 1093, Height: 590}}}
	p := &platform.WindowOptions{Center: true, Width: 980, Height: 740, MinSize: platform.Size{Width: 600, Height: 640}}
	fitInWorkArea(p, displays)
	if p.Width != 980 || p.Height != 590 || p.MinSize.Height != 590 || p.MinSize.Width != 600 {
		t.Fatalf("centered: %+v", p)
	}
	p = &platform.WindowOptions{X: 30, Y: 30, Width: 1093, Height: 590}
	fitInWorkArea(p, displays)
	if p.X != 0 || p.Y != 0 || p.Width != 1093 || p.Height != 590 {
		t.Fatalf("offset from a maximized window: %+v", p)
	}
	p = &platform.WindowOptions{X: 100, Y: 50, Width: 400, Height: 300}
	fitInWorkArea(p, displays)
	if p.X != 100 || p.Y != 50 || p.Width != 400 || p.Height != 300 {
		t.Fatalf("a window that fits moved: %+v", p)
	}
}

// A window saved in full screen by a version that had it there, and that
// can't be since: it opens as a window, not as a screen with no button to
// leave it.
func TestRestoreFullScreenOnlyWhereItCanBe(t *testing.T) {
	prev := windowStates
	defer func() { windowStates = prev }()
	windowStates.loaded = true
	windowStates.byKey = map[string]WindowState{"s": {X: 100, Y: 80, Width: 900, Height: 700, FullScreen: true}}
	for _, can := range []bool{true, false} {
		p := platform.WindowOptions{Width: 980, Height: 680, Fullscreenable: can}
		restoreWindowState("s", &p)
		if p.FullScreen != can {
			t.Errorf("fullscreenable %v: opens full screen %v", can, p.FullScreen)
		}
		if p.Width <= 0 || p.Height <= 0 {
			t.Errorf("fullscreenable %v: %dx%d", can, p.Width, p.Height)
		}
	}
}
