//go:build linux && (amd64 || arm64)

package linux

import (
	"math"
	"unsafe"

	"github.com/egoist/mygo/internal/platform"
)

// GTK 3 exposes only integer scale factors through gtk_widget_get_scale_factor
// and gdk_monitor_get_scale_factor. On X11 desktops (Deepin/DDE, Cinnamon,
// Xfce, KDE X11, etc.), fractional scaling such as 150% is reported via
// gdk_screen_get_resolution / gtk-xft-dpi (e.g. 144 DPI = 1.5x) while the
// integer GTK scale factor remains 1.
//
// extraScale is the remaining fractional factor beyond the integer GTK scale
// so that gtkScale * extraScale == dpi / 96. GTK widget geometry, window
// bounds, and pointer coordinates stay in GTK logical units inside this
// package, while platform boundaries convert between DIPs and GTK units.
func computeExtraScale(dpi float64, gtkScale int32) float64 {
	if gtkScale < 1 {
		gtkScale = 1
	}
	if dpi <= 0 || math.IsNaN(dpi) || math.IsInf(dpi, 0) {
		return 1
	}
	extra := (dpi / 96.0) / float64(gtkScale)
	if extra < 1.0 || math.Abs(extra-1.0) < 0.01 {
		return 1
	}
	if extra > 4.0 {
		return 4.0
	}
	return extra
}

func gtkDPI() float64 {
	if gdkScreenGetDefault != nil && gdkScreenGetResolution != nil {
		if scr := gdkScreenGetDefault(); scr != 0 {
			if res := gdkScreenGetResolution(scr); res > 0 {
				return res
			}
		}
	}
	if gtkSettingsGetDefault != nil && gObjectGetPtr != nil {
		if settings := gtkSettingsGetDefault(); settings != 0 {
			var xftDPI int32
			gObjectGetPtr(settings, cs("gtk-xft-dpi"), unsafe.Pointer(&xftDPI), 0)
			if xftDPI > 0 {
				return float64(xftDPI) / 1024.0
			}
		}
	}
	return 0
}

func extraScaleForGTKScale(gtkScale int32) float64 {
	return computeExtraScale(gtkDPI(), gtkScale)
}

func primaryMonitorScale() int32 {
	if gdkDisplayGetDefault == nil {
		return 1
	}
	d := gdkDisplayGetDefault()
	if d == 0 {
		return 1
	}
	m := gdkDisplayGetPrimaryMonitor(d)
	if m == 0 && gdkDisplayGetNMonitors(d) > 0 {
		m = gdkDisplayGetMonitor(d, 0)
	}
	if m == 0 {
		return 1
	}
	return max(gdkMonitorGetScaleFactor(m), 1)
}

func monitorScaleAtPoint(d ptr, x, y int32) int32 {
	if d != 0 && gdkDisplayGetMonitorAtPoint != nil {
		if m := gdkDisplayGetMonitorAtPoint(d, x, y); m != 0 {
			return max(gdkMonitorGetScaleFactor(m), 1)
		}
	}
	return primaryMonitorScale()
}

func (s *surface) extraScale() float64 {
	gtkScale := int32(1)
	if s != nil && s.area != 0 && gtkWidgetGetScaleFactor != nil {
		gtkScale = max(gtkWidgetGetScaleFactor(s.area), 1)
	}
	return extraScaleForGTKScale(gtkScale)
}

func (w *window) extraScale() float64 {
	gtkScale := primaryMonitorScale()
	if w != nil && w.win != 0 && gtkWidgetGetScaleFactor != nil {
		if sf := gtkWidgetGetScaleFactor(w.win); sf >= 1 {
			gtkScale = sf
		}
	}
	return extraScaleForGTKScale(gtkScale)
}

func dipToGTK(v int, scale float64) int32 {
	if v == 0 || scale == 1 {
		return int32(v)
	}
	return int32(math.Round(float64(v) * scale))
}

func gtkToDIP(v int32, scale float64) int {
	if v == 0 || scale == 1 {
		return int(v)
	}
	return int(math.Round(float64(v) / scale))
}

func rectDIPToGTK(r platform.Rect, scale float64) platform.Rect {
	if scale == 1 {
		return r
	}
	return platform.Rect{
		X:      int(dipToGTK(r.X, scale)),
		Y:      int(dipToGTK(r.Y, scale)),
		Width:  int(dipToGTK(r.Width, scale)),
		Height: int(dipToGTK(r.Height, scale)),
	}
}

func rectGTKToDIP(r platform.Rect, scale float64) platform.Rect {
	if scale == 1 {
		return r
	}
	return platform.Rect{
		X:      gtkToDIP(int32(r.X), scale),
		Y:      gtkToDIP(int32(r.Y), scale),
		Width:  gtkToDIP(int32(r.Width), scale),
		Height: gtkToDIP(int32(r.Height), scale),
	}
}

func rectFScale(r platform.RectF, scale float64) platform.RectF {
	if scale == 1 {
		return r
	}
	return platform.RectF{X: r.X * scale, Y: r.Y * scale, W: r.W * scale, H: r.H * scale}
}
