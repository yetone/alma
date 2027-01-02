//go:build linux

package app

// The phone's view of an X11 desktop as video: the display's pixels are
// read with MIT-SHM (XShmGetImage into a shared segment, no copy through
// the socket) on the X connection the screenshot route already has
// (sl_x11screen_linux.go), scaled on several cores and handed to the
// encoder as RGBA frames, the way the wlroots capture does
// (sl_wlcapture_linux.go). Before this an X11 session had no capture, so
// the server's screenshot pump asked for one whole-screen XGetImage, a JPEG
// encode here and a decode there for every frame: a 5120×2880 screen ran
// at 7–8 fps with the encoder idle (Discord: bits). Without MIT-SHM (a
// remote $DISPLAY, an X server that refuses the segment) each frame is a
// plain XGetImage, still without the JPEG round trip.

import (
	"errors"
	"fmt"
	"image"
	"os"
	"strconv"
	"sync"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/unix"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// slLinuxStartCapture and the two below are the capture this app installs
// on Linux: X11's in an X11 session (no WAYLAND_DISPLAY), else wlroots'
// screencopy, which lists nothing on other compositors so the server keeps
// its own grabs there.
func slLinuxStartCapture(o herdr.SlCaptureOptions) (herdr.SlCapture, error) {
	if slx11Session() {
		return slx11StartCapture(o)
	}
	return slwlStartCapture(o)
}

func slLinuxListSources(screens, windows bool) ([]herdr.SlSource, error) {
	if slx11Session() {
		return slx11ListSources(screens)
	}
	return slwlListSources(screens, windows)
}

func slLinuxMainDisplay() uint32 {
	if slx11Session() {
		return slx11MainDisplay()
	}
	return slwlMainDisplay()
}

// slx11Session: an X11 desktop (XWayland's root under a Wayland
// compositor shows only X clients, so it is not one).
func slx11Session() bool {
	return !slwlDisabled() && os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") != ""
}

// slxShmInfo is XShmSegmentInfo; it lives in C memory, since the XImage
// keeps a pointer to it.
type slxShmInfo struct {
	Shmseg   uintptr // ShmSeg (an XID)
	Shmid    int32
	Shmaddr  uintptr
	ReadOnly int32
}

var slxShm struct {
	once sync.Once
	ok   bool

	query         func(dpy uintptr) int32
	createImage   func(dpy, visual uintptr, depth uint32, format int32, data uintptr, info uintptr, w, h uint32) uintptr
	attach        func(dpy, info uintptr) int32
	getImage      func(dpy, d, img uintptr, x, y int32, planes uintptr) int32
	detach        func(dpy, info uintptr) int32
	defaultScreen func(dpy uintptr) int32
	defaultVisual func(dpy uintptr, screen int32) uintptr
	defaultDepth  func(dpy uintptr, screen int32) int32
	sync          func(dpy uintptr, discard int32) int32
	malloc        func(n uintptr) uintptr
	cfree         func(p uintptr)
}

// slxShmLoad binds libXext's MIT-SHM and the Xlib calls it needs.
func slxShmLoad() bool {
	slxShm.once.Do(func() {
		x11, err := slxOpen("libX11.so.6", "libX11.so")
		if err != nil {
			return
		}
		ext, err := slxOpen("libXext.so.6", "libXext.so")
		if err != nil {
			return
		}
		libc, err := slxOpen("libc.so.6", "libc.so")
		if err != nil {
			return
		}
		slxShm.ok = slxBind(ext, &slxShm.query, "XShmQueryExtension") &&
			slxBind(ext, &slxShm.createImage, "XShmCreateImage") &&
			slxBind(ext, &slxShm.attach, "XShmAttach") &&
			slxBind(ext, &slxShm.getImage, "XShmGetImage") &&
			slxBind(ext, &slxShm.detach, "XShmDetach") &&
			slxBind(x11, &slxShm.defaultScreen, "XDefaultScreen") &&
			slxBind(x11, &slxShm.defaultVisual, "XDefaultVisual") &&
			slxBind(x11, &slxShm.defaultDepth, "XDefaultDepth") &&
			slxBind(x11, &slxShm.sync, "XSync") &&
			slxBind(libc, &slxShm.malloc, "malloc") &&
			slxBind(libc, &slxShm.cfree, "free")
	})
	return slxShm.ok
}

// slxSeg is a shared-memory XImage of w×h.
type slxSeg struct {
	img  uintptr // XImage *
	info uintptr // XShmSegmentInfo *, malloc'd
	data []byte
	w, h int
}

// slxSegNew makes a w×h segment attached to the X server (slx.mu held);
// nil when the server can't share it.
func slxSegNew(w, h int) *slxSeg {
	if !slxShmLoad() || slx.dpy == 0 || slxShm.query(slx.dpy) == 0 {
		return nil
	}
	slxGuard()
	scr := slxShm.defaultScreen(slx.dpy)
	info := slxShm.malloc(unsafe.Sizeof(slxShmInfo{}))
	if info == 0 {
		return nil
	}
	si := (*slxShmInfo)(slxPtr(info))
	*si = slxShmInfo{}
	const zPixmap = 2
	img := slxShm.createImage(slx.dpy, slxShm.defaultVisual(slx.dpy, scr), uint32(slxShm.defaultDepth(slx.dpy, scr)), zPixmap, 0, info, uint32(w), uint32(h))
	if img == 0 {
		slxShm.cfree(info)
		return nil
	}
	xi := (*slxImage)(slxPtr(img))
	size := int(xi.BytesPerLine) * int(xi.Height)
	fail := func() *slxSeg {
		xi.Data = 0
		slx.destroyImage(img)
		slxShm.cfree(info)
		return nil
	}
	if size <= 0 {
		return fail()
	}
	id, err := unix.SysvShmGet(unix.IPC_PRIVATE, size, unix.IPC_CREAT|0o600)
	if err != nil {
		return fail()
	}
	data, err := unix.SysvShmAttach(id, 0, 0)
	// Marked for removal now: it goes once both sides let go of it, even
	// when the app dies.
	_, _ = unix.SysvShmCtl(id, unix.IPC_RMID, nil)
	if err != nil {
		return fail()
	}
	si.Shmid = int32(id)
	si.Shmaddr = uintptr(unsafe.Pointer(unsafe.SliceData(data)))
	xi.Data = si.Shmaddr
	slxXErr.Store(0)
	ok := slxShm.attach(slx.dpy, info) != 0
	slxShm.sync(slx.dpy, 0)
	if !ok || slxXErr.Swap(0) != 0 {
		_ = unix.SysvShmDetach(data)
		return fail()
	}
	return &slxSeg{img: img, info: info, data: data, w: w, h: h}
}

// free gives the segment back (slx.mu held).
func (s *slxSeg) free() {
	if s == nil || s.img == 0 {
		return
	}
	if slx.dpy != 0 {
		slxShm.detach(slx.dpy, s.info)
		slxShm.sync(slx.dpy, 0)
		slxXErr.Store(0)
	}
	(*slxImage)(slxPtr(s.img)).Data = 0
	slx.destroyImage(s.img)
	_ = unix.SysvShmDetach(s.data)
	slxShm.cfree(s.info)
	*s = slxSeg{}
}

const (
	slx11MaxFPS     = 60
	slx11DefaultFPS = 30
)

type slx11Capture struct {
	mu         sync.Mutex
	displayID  int64
	maxW, maxH int
	fps        int
	hideCursor bool
	w, h       int
	last       time.Time
	video      func(herdr.Z4NativeFrame)
	pool       []*image.RGBA

	refresh chan struct{}
	first   chan error
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
}

func slx11StartCapture(o herdr.SlCaptureOptions) (herdr.SlCapture, error) {
	if o.WindowID != 0 {
		return nil, errors.New("single-window video capture is not supported on Linux X11")
	}
	if o.Video == nil {
		return nil, errors.New("no picture sink")
	}
	slx.mu.Lock()
	err := slxConnect()
	if err == nil {
		slxGuard()
	}
	slx.mu.Unlock()
	if err != nil {
		return nil, err
	}
	fps := o.FPS
	if fps <= 0 {
		fps = slx11DefaultFPS
	}
	c := &slx11Capture{
		displayID:  int64(o.DisplayID),
		maxW:       o.MaxW,
		maxH:       o.MaxH,
		fps:        min(fps, slx11MaxFPS),
		hideCursor: o.HideCursor,
		last:       time.Now(),
		video:      o.Video,
		refresh:    make(chan struct{}, 1),
		first:      make(chan error, 1),
		stop:       make(chan struct{}),
		done:       make(chan struct{}),
	}
	go c.run(o.Stopped)
	select {
	case err = <-c.first:
	case <-time.After(3 * time.Second):
		err = errors.New("the X server gave no picture of the screen")
	}
	if err != nil {
		c.Stop()
		return nil, err
	}
	return c, nil
}

func (c *slx11Capture) Size() (int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.w, c.h
}

func (c *slx11Capture) Audio() bool { return false }

func (c *slx11Capture) Stop() {
	c.once.Do(func() { close(c.stop) })
	<-c.done
}

func (c *slx11Capture) Reconfigure(maxW, maxH, fps, _, _ int) error {
	c.mu.Lock()
	if maxW > 0 && maxH > 0 {
		c.maxW, c.maxH = maxW, maxH
	}
	if fps > 0 {
		c.fps = min(fps, slx11MaxFPS)
	}
	c.mu.Unlock()
	return c.Refresh()
}

func (c *slx11Capture) Refresh() error {
	select {
	case c.refresh <- struct{}{}:
	default:
	}
	return nil
}

func (c *slx11Capture) SetCursorHidden(hidden bool) error {
	c.mu.Lock()
	c.hideCursor = hidden
	c.mu.Unlock()
	return c.Refresh()
}

func (c *slx11Capture) LastSample() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

func (c *slx11Capture) frame(w, h int) *herdr.Z4RGBAFrame {
	c.mu.Lock()
	var img *image.RGBA
	for len(c.pool) > 0 && img == nil {
		p := c.pool[len(c.pool)-1]
		c.pool = c.pool[:len(c.pool)-1]
		if p.Rect.Dx() == w && p.Rect.Dy() == h {
			img = p
		}
	}
	c.mu.Unlock()
	if img == nil {
		img = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	return herdr.NewZ4RGBAFrame(img, func(f *herdr.Z4RGBAFrame) {
		c.mu.Lock()
		if len(c.pool) < 3 && f.Img.Rect.Dx() == c.w && f.Img.Rect.Dy() == c.h {
			c.pool = append(c.pool, f.Img)
		}
		c.mu.Unlock()
	})
}

func (c *slx11Capture) stopped() bool {
	select {
	case <-c.stop:
		return true
	default:
		return false
	}
}

// slx11Grab is one picture of region, as the source pixels it came in
// (a view of seg's memory, or a copy) and their layout.
type slx11Grab struct {
	pix    []byte
	w, h   int
	stride int
	format uint32 // a wl_shm format slwlBlitToRGBA reads
	cursor *slxCursor
}

// grab reads region (slx.mu held): into seg when there is one, else by
// XGetImage.
func slx11GrabRegion(seg *slxSeg, region slxRect, wantCursor bool) (slx11Grab, error) {
	var g slx11Grab
	var ximg uintptr
	if seg != nil {
		slxXErr.Store(0)
		if slxShm.getImage(slx.dpy, slx.root, seg.img, int32(region.X), int32(region.Y), ^uintptr(0)) == 0 || slxXErr.Swap(0) != 0 {
			return g, errors.New("the X server gave no picture of the screen")
		}
		ximg = seg.img
	} else {
		const zPixmap = 2
		slxXErr.Store(0)
		ximg = slx.getImage(slx.dpy, slx.root, int32(region.X), int32(region.Y), uint32(region.W), uint32(region.H), ^uintptr(0), zPixmap)
		if ximg == 0 || slxXErr.Swap(0) != 0 {
			if ximg != 0 {
				slx.destroyImage(ximg)
			}
			return g, errors.New("the X server gave no picture of the screen")
		}
		defer slx.destroyImage(ximg)
	}
	xi := *(*slxImage)(slxPtr(ximg))
	f := slxFormat{
		Width: int(xi.Width), Height: int(xi.Height),
		BytesPerLine: int(xi.BytesPerLine), BitsPerPixel: int(xi.BitsPerPixel),
		MSBFirst: xi.ByteOrder == 1,
		Red:      uint32(xi.RedMask), Green: uint32(xi.GreenMask), Blue: uint32(xi.BlueMask),
	}
	if xi.Data == 0 || f.Width <= 0 || f.Height <= 0 || f.BytesPerLine <= 0 {
		return g, errors.New("the X server gave no picture of the screen")
	}
	data := unsafe.Slice((*byte)(slxPtr(xi.Data)), f.Height*f.BytesPerLine)
	if f.BitsPerPixel == 32 && !f.MSBFirst && f.Red == 0xff0000 && f.Green == 0xff00 && f.Blue == 0xff {
		// BGRx, what nearly every X server has: read in place (a segment)
		// or copied out of Xlib's buffer, which is freed below.
		pix := data
		if seg == nil {
			pix = append([]byte(nil), data...)
		}
		g = slx11Grab{pix: pix, w: f.Width, h: f.Height, stride: f.BytesPerLine, format: wlShmFormatXRGB8888}
	} else {
		img, err := slxToRGBA(data, f)
		if err != nil {
			return g, err
		}
		g = slx11Grab{pix: img.Pix, w: f.Width, h: f.Height, stride: img.Stride, format: wlShmFormatXBGR8888}
	}
	if wantCursor && slx.fixes {
		if cp := slx.fixesCursor(slx.dpy); cp != 0 {
			ci := *(*slxCursorImage)(slxPtr(cp))
			if n := int(ci.Width) * int(ci.Height); ci.Pixels != 0 && n > 0 {
				px := make([]uint32, n)
				for i, v := range unsafe.Slice((*uintptr)(slxPtr(ci.Pixels)), n) {
					px[i] = uint32(v)
				}
				g.cursor = &slxCursor{
					X: int(ci.X) - int(ci.XHot), Y: int(ci.Y) - int(ci.YHot),
					W: int(ci.Width), H: int(ci.Height), Pixels: px,
				}
			}
			slx.free(cp)
		}
	}
	return g, nil
}

func (c *slx11Capture) run(stopped func(error)) {
	defer close(c.done)
	var seg *slxSeg
	noShm := false
	defer func() {
		slx.mu.Lock()
		seg.free()
		slx.mu.Unlock()
	}()

	sentFirst := false
	signalFirst := func(err error) {
		if !sentFirst {
			sentFirst = true
			c.first <- err
		}
	}
	var displays []mygo.Display
	var displaysAt time.Time
	var prev []byte
	var stopErr error
	force := true
	for !c.stopped() {
		t0 := time.Now()
		select {
		case <-c.refresh:
			force = true
		default:
		}
		c.mu.Lock()
		maxW, maxH, fps, hideCursor, id := c.maxW, c.maxH, c.fps, c.hideCursor, c.displayID
		c.mu.Unlock()
		if fps <= 0 {
			fps = slx11DefaultFPS
		}
		if displays == nil || time.Since(displaysAt) > time.Second {
			displays, displaysAt = slxDisplays(), time.Now()
		}

		slx.mu.Lock()
		var g slx11Grab
		var region slxRect
		err := slxConnect()
		if err == nil {
			var root uintptr
			var gx, gy int32
			var rw, rh, border, depth uint32
			if slx.getGeometry(slx.dpy, slx.root, &root, &gx, &gy, &rw, &rh, &border, &depth) == 0 {
				err = errors.New("can't read the X screen's size")
			} else {
				region, err = slxRegion(displays, &id, int(rw), int(rh))
			}
		}
		if err == nil {
			if seg != nil && (seg.w != region.W || seg.h != region.H) {
				seg.free()
				seg = nil
			}
			if seg == nil && !noShm {
				if seg = slxSegNew(region.W, region.H); seg == nil {
					noShm = true
				}
			}
			g, err = slx11GrabRegion(seg, region, !hideCursor)
		}
		slx.mu.Unlock()
		if err != nil {
			if c.stopped() {
				break
			}
			stopErr = err
			signalFirst(err)
			break
		}

		dstW, dstH := herdr.SlFit(float64(g.w), float64(g.h), maxW, maxH)
		c.mu.Lock()
		c.w, c.h, c.last = dstW, dstH, time.Now()
		c.mu.Unlock()
		f := c.frame(dstW, dstH)
		if !slwlBlitToRGBA(f.Img.Pix, dstW, dstH, g.pix, g.w, g.h, g.stride, g.format, false) {
			f.Release()
			stopErr = errors.New("the screen's pixels could not be read")
			signalFirst(stopErr)
			break
		}
		if g.cursor != nil {
			slxDrawCursor(f.Img, *g.cursor, region, float64(dstW)/float64(g.w))
		}
		if !force && len(prev) == len(f.Img.Pix) && slwlSameBytes(prev, f.Img.Pix) {
			f.Release()
		} else {
			if len(prev) != len(f.Img.Pix) {
				prev = make([]byte, len(f.Img.Pix))
			}
			copy(prev, f.Img.Pix)
			force = false
			signalFirst(nil)
			c.video(f)
			f.Release()
		}

		if wait := time.Second/time.Duration(fps) - time.Since(t0); wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-c.stop:
				timer.Stop()
				return
			case <-c.refresh:
				timer.Stop()
				force = true
			case <-timer.C:
			}
		}
	}
	if !c.stopped() && stopped != nil && stopErr != nil {
		stopped(stopErr)
	}
}

// slx11ListSources is the displays as the power feed has them (their ids
// are what the server picks by), or the whole screen before the app is up.
func slx11ListSources(screens bool) ([]herdr.SlSource, error) {
	if !screens {
		return nil, nil
	}
	slx.mu.Lock()
	err := slxConnect()
	slx.mu.Unlock()
	if err != nil {
		return nil, nil
	}
	ds := slxDisplays()
	if len(ds) == 0 {
		return []herdr.SlSource{{ID: "screen:0:0", Name: "Screen", DisplayID: "0"}}, nil
	}
	out := make([]herdr.SlSource, 0, len(ds))
	for i, d := range ds {
		if d.ID < 0 || d.ID > 0xffffffff {
			continue
		}
		id := strconv.FormatInt(d.ID, 10)
		name := d.Label
		if name == "" {
			name = "Display " + strconv.Itoa(i+1)
		}
		if d.Bounds.Width > 0 && d.Bounds.Height > 0 {
			name = fmt.Sprintf("%s (%d×%d)", name, d.Bounds.Width, d.Bounds.Height)
		}
		out = append(out, herdr.SlSource{ID: "screen:" + id + ":0", Name: name, DisplayID: id})
	}
	return out, nil
}

func slx11MainDisplay() uint32 {
	for _, d := range slxDisplays() {
		if d.Primary && d.ID >= 0 && d.ID <= 0xffffffff {
			return uint32(d.ID)
		}
	}
	return 0
}
