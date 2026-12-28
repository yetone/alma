//go:build darwin

package darwin

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// Background blur behind a window, through CoreGraphics's private
// CGSSetWindowBackgroundBlurRadius: WindowServer blurs what is behind the
// window's transparent parts by the radius in points, shaped to the
// window's rounded corners. Both symbols are looked up at runtime through
// purego; where they are missing (or renamed by a later macOS) the blur is
// a no-op rather than a crash.
var (
	blurOnce        sync.Once
	blurConn        func() uint32
	blurSetRadius   func(conn uint32, windowNumber, radius int) int32
	msgColorWhiteAl func(cls id, s objc.SEL, white, alpha float64) id
)

func loadBackgroundBlur() {
	blurOnce.Do(func() {
		libs := make([]uintptr, 0, 2)
		if lib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_GLOBAL|purego.RTLD_NOW); err == nil {
			libs = append(libs, lib)
		} else if libCG != 0 {
			libs = append(libs, libCG)
		}
		// The private framework WindowServer's blur lives in on some releases.
		if lib, err := purego.Dlopen("/System/Library/PrivateFrameworks/SkyLight.framework/SkyLight", purego.RTLD_GLOBAL|purego.RTLD_NOW); err == nil {
			libs = append(libs, lib)
		}
		var conn, set uintptr
		for _, lib := range libs {
			if conn == 0 {
				conn, _ = purego.Dlsym(lib, "CGSDefaultConnectionForThread")
			}
			if set == 0 {
				set, _ = purego.Dlsym(lib, "CGSSetWindowBackgroundBlurRadius")
			}
		}
		if conn != 0 {
			purego.RegisterFunc(&blurConn, conn)
		}
		if set != 0 {
			purego.RegisterFunc(&blurSetRadius, set)
		}
		if msgSendAddr != 0 && msgColorWhiteAl == nil {
			purego.RegisterFunc(&msgColorWhiteAl, msgSendAddr)
		}
	})
}

// cgsSetBackgroundBlur asks WindowServer to blur behind windowNumber by
// radius points, or to stop blurring when radius is 0.
func cgsSetBackgroundBlur(windowNumber, radius int) {
	loadBackgroundBlur()
	if blurConn == nil || blurSetRadius == nil || windowNumber == 0 {
		return
	}
	blurSetRadius(blurConn(), windowNumber, radius)
}

// SetBackgroundBlur blurs what is behind the window by radius points
// (clamped to 0..100). With no effect view behind the content the window
// drops its opaque backing for a near-clear one so WindowServer shapes the
// blur to the rounded corners; returning to 0 restores the solid window
// when nothing else keeps it translucent.
func (w *window) SetBackgroundBlur(radius int) {
	radius = min(max(radius, 0), 100)
	if w.closed || w.win == 0 {
		return
	}
	w.blurRadius = radius
	cgsSetBackgroundBlur(sendInt(w.win, "windowNumber"), radius)
	w.applyBlurBacking()
}

// clearContentBacking drops any solid color roundContent placed on the
// content view's layer so a live switch to background blur or vibrancy
// shows the desktop through rather than compositing over the old backing.
func (w *window) clearContentBacking() {
	if w.view == 0 {
		return
	}
	w.systemBacking = false
	if layer := send(w.view, "layer"); layer != 0 {
		withPool(func() {
			send(layer, "setBackgroundColor:", uintptr(send(send(class("NSColor"), "clearColor"), "CGColor")))
		})
	}
}

// applyBlurBacking keeps the window's own backing in step with its blur
// and material: non-opaque with a near-clear color while a background blur
// is on and no effect view shows, clear content layer while either blur or
// an effect view is active, and restored to the solid backing once both are
// off and nothing else asks for a see-through window.
func (w *window) applyBlurBacking() {
	if w.closed || w.win == 0 {
		return
	}
	// A flyout or popover draws its own card; leave its backing alone.
	if w.popover != 0 {
		return
	}
	switch {
	case w.blurRadius > 0 && w.effect == 0:
		// Near-clear rather than fully clear, as Tern does: an opaque=false
		// window with a clear color lets WindowServer round the blur.
		w.clearContentBacking()
		send(w.win, "setOpaque:", 0)
		withPool(func() {
			if msgColorWhiteAl == nil {
				return
			}
			c := msgColorWhiteAl(class("NSColor"), sel("colorWithWhite:alpha:"), 1.0, 0.001)
			send(w.win, "setBackgroundColor:", uintptr(c))
		})
	case w.effect != 0:
		w.clearContentBacking()
		send(w.win, "setOpaque:", 0)
		withPool(func() {
			send(w.win, "setBackgroundColor:", uintptr(send(class("NSColor"), "clearColor")))
		})
	case w.blurRadius == 0 && w.effect == 0 && !w.opts.Transparent:
		if w.radius > 0 {
			// Rounded windows keep a clear NSWindow and paint their solid
			// color on the masked content layer (roundContent).
			send(w.win, "setOpaque:", 0)
			withPool(func() {
				send(w.win, "setBackgroundColor:", uintptr(send(class("NSColor"), "clearColor")))
				if w.opts.BackgroundColor != nil {
					w.systemBacking = false
					send(send(w.view, "layer"), "setBackgroundColor:", uintptr(send(nsColor(*w.opts.BackgroundColor), "CGColor")))
					return
				}
				w.systemBacking = true
				w.fillSystemBacking()
			})
			return
		}
		if w.square {
			return
		}
		// Back to solid on an unrounded window.
		send(w.win, "setOpaque:", 1)
		withPool(func() {
			if w.opts.BackgroundColor != nil {
				send(w.win, "setBackgroundColor:", uintptr(nsColor(*w.opts.BackgroundColor)))
				return
			}
			send(w.win, "setBackgroundColor:", uintptr(send(class("NSColor"), "windowBackgroundColor")))
		})
	}
}
