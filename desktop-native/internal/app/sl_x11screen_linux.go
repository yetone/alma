//go:build linux

package app

// The X11 grab behind the capture host's POST /screen/shot on Linux
// (sl_x11screen.go): libX11 and libXfixes through purego (no cgo), on a
// connection of our own to $DISPLAY, so GTK's is never touched off its
// thread. A custom XSetErrorHandler traps errors on our connection so a
// BadMatch (e.g. rootless XWayland or a hotplug race) returns an error
// instead of letting Xlib's default handler call exit(1).

import (
	"net/http"

	"errors"
	"fmt"
	"image"
	"os"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
)

// The screen routes here: the display's picture. Input is xdotool's
// (screen-linux.ts), and there is no window to pick.
const (
	slwSupported      = true
	slwInputSupported = false
)

func slwShot(req slwShotRequest) ([]byte, int, int, error) { return slxShot(req) }
func slwInput(slwInputArgs) error                          { return errSlwUnsupported }

func slwWindows(slwWindowsRequest) ([]slwWindowRow, error) { return nil, errSlwUnsupported }
func slwShotWindow(slwShotRequest) ([]byte, int, int, slwWindowInfo, error) {
	return nil, 0, 0, slwWindowInfo{}, errSlwUnsupported
}
func slwFocusWindow(int64) error { return errSlwUnsupported }
func slwCloseWindow(int64) error { return errSlwUnsupported }

// slwLockRoutes: Windows only (sl_winsecure_windows.go).
func slwLockRoutes(*http.ServeMux) {}

// slxImage is Xlib's XImage up to the colour masks.
type slxImage struct {
	Width, Height, XOffset, Format int32
	Data                           uintptr
	ByteOrder, BitmapUnit          int32
	BitmapBitOrder, BitmapPad      int32
	Depth, BytesPerLine            int32
	BitsPerPixel                   int32
	RedMask, GreenMask, BlueMask   uintptr // unsigned long
}

// slxCursorImage is XFixesCursorImage up to its pixels.
type slxCursorImage struct {
	X, Y          int16
	Width, Height uint16
	XHot, YHot    uint16
	Serial        uintptr // unsigned long
	Pixels        uintptr // unsigned long *: one ARGB pixel in each
}

var slx struct {
	mu   sync.Mutex
	once sync.Once
	err  error

	openDisplay  func(name uintptr) uintptr
	defaultRoot  func(dpy uintptr) uintptr
	getGeometry  func(dpy, d uintptr, root *uintptr, x, y *int32, w, h, border, depth *uint32) int32
	getImage     func(dpy, d uintptr, x, y int32, w, h uint32, planes uintptr, format int32) uintptr
	destroyImage func(img uintptr) int32
	free         func(p uintptr) int32
	setHandler   func(h uintptr) uintptr

	// XFixes, for the pointer; nil without libXfixes or the extension.
	fixesQuery  func(dpy uintptr, event, err *int32) int32
	fixesVer    func(dpy uintptr, major, minor *int32) int32
	fixesCursor func(dpy uintptr) uintptr

	dpy, root uintptr
	fixes     bool
}

// slxXErr is the last X error on our own connection (its error_code),
// which our handler takes instead of Xlib's default, that exits the
// process. slxDpy mirrors slx.dpy atomically for lock-free checks in
// slxErrorHandler when another thread triggers an X error on GTK's display.
var (
	slxDpy       atomic.Uintptr
	slxXErr      atomic.Int32
	slxPrevErr   uintptr
	slxHandlerOn bool
)

// slxErrorHandler keeps an error on our connection from ending the app;
// any other display's goes to the handler that was there before.
func slxErrorHandler(dpy, ev uintptr) uintptr {
	if dpy != 0 && dpy == slxDpy.Load() {
		// XErrorEvent: type, display, resourceid, serial, then error_code.
		slxXErr.Store(int32(*(*uint8)(unsafe.Add(slxPtr(ev), 4*unsafe.Sizeof(uintptr(0))))))
		return 0
	}
	if slxPrevErr != 0 {
		r, _, _ := purego.SyscallN(slxPrevErr, dpy, ev)
		return r
	}
	return 0
}

// slxGuard installs slxErrorHandler once (slx.mu held, loaded).
func slxGuard() {
	if slxHandlerOn || slx.setHandler == nil {
		return
	}
	slxHandlerOn = true
	slxPrevErr = slx.setHandler(purego.NewCallback(slxErrorHandler))
}

// slxDisplays is the displays as the power feed reports them (their ids
// are the shim's); none before the app is up.
var slxDisplays = func() []mygo.Display {
	if !mygo.App.IsReady() {
		return nil
	}
	return mygo.Screen.Displays()
}

func slxLoad() error {
	slx.once.Do(func() {
		lib, err := slxOpen("libX11.so.6", "libX11.so")
		if err != nil {
			slx.err = errors.New("Screen streaming needs libX11 (an X11 session)")
			return
		}
		ok := slxBind(lib, &slx.openDisplay, "XOpenDisplay") &&
			slxBind(lib, &slx.defaultRoot, "XDefaultRootWindow") &&
			slxBind(lib, &slx.getGeometry, "XGetGeometry") &&
			slxBind(lib, &slx.getImage, "XGetImage") &&
			slxBind(lib, &slx.destroyImage, "XDestroyImage") &&
			slxBind(lib, &slx.free, "XFree") &&
			slxBind(lib, &slx.setHandler, "XSetErrorHandler")
		if !ok {
			slx.err = errors.New("this libX11 lacks XGetImage")
			return
		}
		if fx, err := slxOpen("libXfixes.so.3", "libXfixes.so"); err == nil {
			if !(slxBind(fx, &slx.fixesQuery, "XFixesQueryExtension") &&
				slxBind(fx, &slx.fixesVer, "XFixesQueryVersion") &&
				slxBind(fx, &slx.fixesCursor, "XFixesGetCursorImage")) {
				slx.fixesCursor = nil
			}
		}
	})
	return slx.err
}

// slxPtr is memory Xlib allocated, as a pointer (vet-clean: it is not Go's).
func slxPtr(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

func slxOpen(names ...string) (uintptr, error) {
	var last error
	for _, n := range names {
		h, err := purego.Dlopen(n, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err == nil {
			return h, nil
		}
		last = err
	}
	return 0, last
}

func slxBind(lib uintptr, fn any, name string) bool {
	sym, err := purego.Dlsym(lib, name)
	if err != nil || sym == 0 {
		return false
	}
	purego.RegisterFunc(fn, sym)
	return true
}

// slxConnect opens the connection once (slx.mu held).
func slxConnect() error {
	if err := slxLoad(); err != nil {
		return err
	}
	if slx.dpy != 0 {
		return nil
	}
	if os.Getenv("DISPLAY") == "" {
		return errors.New("Screen streaming on Linux needs an X11 or Wayland display")
	}
	dpy := slx.openDisplay(0)
	if dpy == 0 {
		return fmt.Errorf("can't open the X display %s", os.Getenv("DISPLAY"))
	}
	slx.dpy, slx.root = dpy, slx.defaultRoot(dpy)
	slxDpy.Store(dpy)
	slxGuard()
	if slx.fixesCursor != nil {
		var ev, er, major, minor int32 = 0, 0, 4, 0
		// The version must be asked for before any other XFixes request.
		slx.fixes = slx.fixesQuery(dpy, &ev, &er) != 0 && slx.fixesVer(dpy, &major, &minor) != 0 && major >= 1
	}
	return nil
}

func slxShot(req slwShotRequest) ([]byte, int, int, error) {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		return nil, 0, 0, errors.New("X11 screen capture is unavailable in a Wayland session")
	}
	img, err := slxGrab(slxDisplays(), req)
	if err != nil {
		return nil, 0, 0, err
	}
	return slxEncode(img, req.MaxWidth, req.Quality)
}

// slxGrab is the display's pixels, with the pointer drawn in when asked.
func slxGrab(displays []mygo.Display, req slwShotRequest) (*image.RGBA, error) {
	slx.mu.Lock()
	defer slx.mu.Unlock()
	if err := slxConnect(); err != nil {
		return nil, err
	}
	var root uintptr
	var gx, gy int32
	var rw, rh, border, depth uint32
	if slx.getGeometry(slx.dpy, slx.root, &root, &gx, &gy, &rw, &rh, &border, &depth) == 0 {
		return nil, errors.New("can't read the X screen's size")
	}
	region, err := slxRegion(displays, req.DisplayID, int(rw), int(rh))
	if err != nil {
		return nil, err
	}
	const zPixmap = 2
	slxXErr.Store(0)
	ximg := slx.getImage(slx.dpy, slx.root, int32(region.X), int32(region.Y), uint32(region.W), uint32(region.H), ^uintptr(0), zPixmap)
	if ximg == 0 || slxXErr.Swap(0) != 0 {
		if ximg != 0 {
			slx.destroyImage(ximg)
		}
		return nil, errors.New("the X server gave no picture of the screen")
	}
	xi := *(*slxImage)(slxPtr(ximg))
	f := slxFormat{
		Width: int(xi.Width), Height: int(xi.Height),
		BytesPerLine: int(xi.BytesPerLine), BitsPerPixel: int(xi.BitsPerPixel),
		MSBFirst: xi.ByteOrder == 1,
		Red:      uint32(xi.RedMask), Green: uint32(xi.GreenMask), Blue: uint32(xi.BlueMask),
	}
	var img *image.RGBA
	err = errors.New("the X server gave no picture of the screen")
	if xi.Data != 0 && f.Height > 0 && f.BytesPerLine > 0 {
		img, err = slxToRGBA(unsafe.Slice((*byte)(slxPtr(xi.Data)), f.Height*f.BytesPerLine), f)
	}
	slx.destroyImage(ximg)
	if err != nil {
		return nil, err
	}
	if req.Cursor && slx.fixes {
		if c := slx.fixesCursor(slx.dpy); c != 0 {
			ci := *(*slxCursorImage)(slxPtr(c))
			if n := int(ci.Width) * int(ci.Height); ci.Pixels != 0 && n > 0 {
				px := make([]uint32, n)
				for i, v := range unsafe.Slice((*uintptr)(slxPtr(ci.Pixels)), n) {
					px[i] = uint32(v)
				}
				slxDrawCursor(img, slxCursor{
					X: int(ci.X) - int(ci.XHot), Y: int(ci.Y) - int(ci.YHot),
					W: int(ci.Width), H: int(ci.Height), Pixels: px,
				}, region, 1)
			}
			slx.free(c)
		}
	}
	return img, nil
}
