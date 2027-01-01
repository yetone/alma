//go:build darwin

package herdr

// The display at the phone's shape (remote desktop, "Fit to phone
// screen"), made with CGVirtualDisplay: CoreGraphics' class for a display
// with no hardware behind it (macOS 11+; DeskPad, BetterDisplay and
// Apple's own Sidecar plumbing use it).
//
// Why this route. The picture's shape is the Mac's display's shape, so
// only a display of the phone's shape fills the phone without cropping;
// macOS has no public API for one. The choices were:
//   - CGVirtualDisplay (private, in-process): used here. Alma ships
//     outside the App Store (Developer ID, notarized), and notarization
//     does not reject private Objective-C classes. Risk: Apple can change
//     or drop the class in any release; every selector is checked before
//     use and a missing one is an error the phone shows (the feature then
//     falls back to the Mac's own display).
//   - A DriverKit display driver: needs an entitlement Apple grants
//     case by case, plus a system extension the user approves. Out of
//     proportion for one setting.
//   - System tools: none makes a display (Sidecar wants an iPad; screen
//     sharing's virtual display is for a Mac client only).
//
// What we learned the hard way (2026-11-21 and -28, mac1 and mac2, macOS
// 27): WindowServer does not take a released virtual display away while
// the displays are asleep; it goes at the next wake. Headless test Macs
// sleep their displays for hours, which looked like "the display outlives
// the process". And after any mode change (CGDisplaySetDisplayMode,
// needed for a 2× mode), releasing the object does nothing until the
// process that made it exits.
//
// So the display lives in a process of its own, the app's binary run as
// `--virtual-display-helper` (SlVDHelperMain): taking it away is that
// process exiting, which works after a mode change too, and the helper
// exits by itself when Alma does (its stdin closes), crash included. It
// holds the displays awake while it lives and declares user activity
// before it goes, so the removal is never deferred to a later wake.
//
// Living with an extra display (comments where each is handled):
//   - The pointer can move onto it and windows can be dragged there:
//     macOS has no API to stop either. It goes to the left of the main
//     display (SlVDBeside): one on the right macOS makes the main one.
//   - Other displays are never touched (slVDConfigure): no origin, no
//     mode, no enable or disable, no part in any display configuration.
//     Every change is to the display this helper made, checked by its
//     vendor before CoreGraphics is asked. Moving the Mac's own display to
//     get ours placed is what made UU Remote drop its virtual display on
//     HQ (2026-11-28: a MacBook with the lid closed, seen only through
//     UU Remote, left on WindowServer's 1920×1080 placeholder until the
//     remote client connected again).
//   - Another app's virtual display is welcome (2026-11-29): a MacBook
//     with its lid closed and UU Remote's display its only, main one is
//     the Mac that most wants the phone's shape. Ours goes beside it as a
//     second display, which macOS allows; that display staying main is
//     the arrangement we want, not a reason to stop.
//   - macOS often makes a new display the main one a second or two after
//     it came (the Mac's menu bar and desktop on the phone's display).
//     The helper puts its own display back beside the main one, and
//     answers only once the arrangement has held for 2 s as a new process
//     sees it (settle, slVDLook: the helper's own CoreGraphics answers
//     what it set). Where something keeps undoing it (each fix undone a
//     second later) it gives up after slVDFixes fixes and the phone stays
//     on the Mac's display with the reason (ErrSlVDMain): never a desktop
//     flickering between the two, never the desktop left on the phone's
//     display, never a fight won by moving someone else's display.
//   - A new shape (the phone turned, a fold) takes a new display: macOS
//     fixes a display's modes when it comes (slVDisplay.apply). The new
//     one comes at the other corner, the video and the windows move over,
//     the old one goes (slVDMgr in app/sl_vdisplay.go).
//   - Windows still on it when it goes would be moved by macOS to
//     wherever it likes (or, deferred, nowhere visible): the helper moves
//     them to the main display first (slVDisplay.close); once the display has
//     gone Alma puts every window of the Mac's own displays back where it
//     was before the display came (SlVDSnapshot, SlVDRestore).
//   - Spaces: with "Displays have separate Spaces" (the default) the
//     display gets its own Space; a full-screen app there has a Space on
//     it, which macOS folds back into the main display's Spaces when the
//     display goes. Stage Manager runs per display and leaves the main
//     display's stage as it was. Mission Control shows it as one more
//     display. Nothing of that outlives the display.
//   - Displays already there stay as they are: it is one more display,
//     never a mirror.
//   - A Mac with no monitor at all (its only display WindowServer's
//     1920×1080 placeholder, as a MacBook with its lid closed has with no
//     remote-desktop app connected) gets the display as its only one:
//     WindowServer drops the placeholder for it, so the Mac's desktop is
//     the phone's shape, which is what the phone came for. Nothing is
//     placed or kept beside anything (alone): there is nothing beside.
//     When it goes WindowServer makes the placeholder again, and Alma puts
//     the windows back on it (SlVDRestore). It used to be refused, and the
//     phone showed the placeholder's 1920×1080 with bars above and below
//     (HQ, a Duo half folded, 2026-11-30).
//   - Turning it off (or the phone going) takes away only this display:
//     the helper exits, macOS drops what it set for this process
//     (kCGConfigureForAppOnly), and nothing else was ever set.
//   - Each new (vendor, product, serial) leaves a colour profile in
//     /Library/ColorSync/Profiles/Displays: the serials are fixed, one
//     per slot (SlVDSlots), so there are two at most.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type slCGSize struct{ W, H float64 }
type slCGPoint struct{ X, Y float64 }

// The display's identity: fixed (slVDSerial + its slot), so macOS keeps one
// colour profile and one arrangement entry per slot. The serials differ
// from the 2026-11 probes'.
const (
	slVDVendor  = 0xA1A1
	slVDProduct = 0x0010
	slVDSerial  = 0x414C4D50 // "ALMP"
	slVDName    = "Alma Phone"
)

// slVDPlaceholderVendor is the vendor of the display WindowServer makes up
// on a Mac with no monitor ('unkn').
const slVDPlaceholderVendor = 0x756e6b6e

var slVD struct {
	once sync.Once
	err  error

	bounds     func(id uint32) slCGRect
	curMode    func(id uint32) uintptr
	onlineList func(max uint32, ids *uint32, count *uint32) int32
	mainID     func() uint32
	vendor     func(id uint32) uint32
	asleep     func(id uint32) uint32
	// The calls that change a display: only ever for the display the
	// helper made (slVDisplay.ours), never another (slVDisplay.place).
	beginConfig func(cfg *uintptr) int32
	origin      func(cfg uintptr, display uint32, x, y int32) int32
	complete    func(cfg uintptr, option uint32) int32
	cancel      func(cfg uintptr) int32
	allModes    func(id uint32, opts uintptr) uintptr
	modeW       func(mode uintptr) uintptr
	modeH       func(mode uintptr) uintptr
	modePW      func(mode uintptr) uintptr
	setMode     func(id uint32, mode uintptr, opts uintptr) int32
	configMode  func(cfg uintptr, id uint32, mode uintptr, opts uintptr) int32
	windowList  func(opt uint32, rel uint32) uintptr
	queue       uintptr
	dupModes    uintptr // kCGDisplayShowDuplicateLowResolutionModes
	cfTrue      uintptr // kCFBooleanTrue

	// Power: hold the displays awake, wake them.
	assertCreate func(kind uintptr, level uint32, name uintptr, id *uint32) int32
	declare      func(name uintptr, userType uint32, id *uint32) int32
	assertDrop   func(id uint32) int32
	cfString     func(alloc uintptr, s string, enc uint32) uintptr
	cfRelease    func(uintptr)

	// Accessibility: move windows.
	axTrusted  func() bool
	axApp      func(pid int32) uintptr
	axCopy     func(el, attr uintptr, out *uintptr) int32
	axSet      func(el, attr, val uintptr) int32
	axPerform  func(el, action uintptr) int32
	axValueNew func(kind uint32, p unsafe.Pointer) uintptr
	axValueGet func(val uintptr, kind uint32, p unsafe.Pointer) bool
	axWindowID func(el uintptr, id *uint32) int32
	arrCount   func(a uintptr) int
	arrAt      func(a uintptr, i int) uintptr
}

func slLoadVD() error {
	slVD.once.Do(func() {
		v := &slVD
		const rt = purego.RTLD_NOW | purego.RTLD_GLOBAL
		open := func(path string) uintptr {
			h, err := purego.Dlopen(path, rt)
			if err != nil && v.err == nil {
				v.err = err
			}
			return h
		}
		cg := open("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
		sys := open("/usr/lib/libSystem.B.dylib")
		iokit := open("/System/Library/Frameworks/IOKit.framework/IOKit")
		cf := open("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
		ax := open("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices")
		if v.err != nil {
			return
		}
		reg := func(fptr any, lib uintptr, name string) {
			p, err := purego.Dlsym(lib, name)
			if err != nil {
				if v.err == nil {
					v.err = err
				}
				return
			}
			purego.RegisterFunc(fptr, p)
		}
		reg(&v.bounds, cg, "CGDisplayBounds")
		reg(&v.curMode, cg, "CGDisplayCopyDisplayMode")
		reg(&v.onlineList, cg, "CGGetOnlineDisplayList")
		reg(&v.mainID, cg, "CGMainDisplayID")
		reg(&v.vendor, cg, "CGDisplayVendorNumber")
		reg(&v.asleep, cg, "CGDisplayIsAsleep")
		reg(&v.beginConfig, cg, "CGBeginDisplayConfiguration")
		reg(&v.origin, cg, "CGConfigureDisplayOrigin")
		reg(&v.complete, cg, "CGCompleteDisplayConfiguration")
		reg(&v.cancel, cg, "CGCancelDisplayConfiguration")
		reg(&v.allModes, cg, "CGDisplayCopyAllDisplayModes")
		reg(&v.modeW, cg, "CGDisplayModeGetWidth")
		reg(&v.modeH, cg, "CGDisplayModeGetHeight")
		reg(&v.modePW, cg, "CGDisplayModeGetPixelWidth")
		reg(&v.setMode, cg, "CGDisplaySetDisplayMode")
		reg(&v.configMode, cg, "CGConfigureDisplayWithDisplayMode")
		reg(&v.windowList, cg, "CGWindowListCopyWindowInfo")
		var queueCreate func(label string, attr uintptr) uintptr
		reg(&queueCreate, sys, "dispatch_queue_create")
		reg(&v.assertCreate, iokit, "IOPMAssertionCreateWithName")
		reg(&v.declare, iokit, "IOPMAssertionDeclareUserActivity")
		reg(&v.assertDrop, iokit, "IOPMAssertionRelease")
		reg(&v.cfString, cf, "CFStringCreateWithCString")
		reg(&v.cfRelease, cf, "CFRelease")
		reg(&v.arrCount, cf, "CFArrayGetCount")
		reg(&v.arrAt, cf, "CFArrayGetValueAtIndex")
		reg(&v.axTrusted, ax, "AXIsProcessTrusted")
		reg(&v.axApp, ax, "AXUIElementCreateApplication")
		reg(&v.axCopy, ax, "AXUIElementCopyAttributeValue")
		reg(&v.axSet, ax, "AXUIElementSetAttributeValue")
		reg(&v.axPerform, ax, "AXUIElementPerformAction")
		reg(&v.axValueNew, ax, "AXValueCreate")
		reg(&v.axValueGet, ax, "AXValueGetValue")
		reg(&v.axWindowID, ax, "_AXUIElementGetWindow")
		if v.err != nil {
			return
		}
		for _, c := range []string{"CGVirtualDisplay", "CGVirtualDisplayDescriptor", "CGVirtualDisplaySettings", "CGVirtualDisplayMode"} {
			if objc.GetClass(c) == 0 {
				v.err = fmt.Errorf("this macOS has no %s", c)
				return
			}
		}
		global := func(lib uintptr, name string) uintptr {
			p, err := purego.Dlsym(lib, name)
			if err != nil {
				return 0
			}
			return **(**uintptr)(unsafe.Pointer(&p)) // the variable at p
		}
		v.dupModes, v.cfTrue = global(cg, "kCGDisplayShowDuplicateLowResolutionModes"), global(cf, "kCFBooleanTrue")
		if v.dupModes == 0 || v.cfTrue == 0 {
			v.err = errors.New("CoreGraphics: no kCGDisplayShowDuplicateLowResolutionModes")
			return
		}
		v.queue = queueCreate("now.alma.virtual-display\x00", 0)
	})
	return slVD.err
}

// SlVirtualDisplaysAvailable says whether this Mac can make the display.
func SlVirtualDisplaysAvailable() bool { return slLoadVD() == nil }

// slOnline is the Mac's online displays.
func slOnline() []uint32 {
	var ids [32]uint32
	var n uint32
	if slVD.onlineList(uint32(len(ids)), &ids[0], &n) != 0 {
		return nil
	}
	return append([]uint32(nil), ids[:n]...)
}

// SlVDOnline says whether display id is still there.
func SlVDOnline(id uint32) bool {
	if slLoadVD() != nil {
		return false
	}
	for _, d := range slOnline() {
		if d == id {
			return true
		}
	}
	return false
}

// slVDHeadless says whether the Mac has no display of its own: its only
// displays are WindowServer's made-up one, or ours (one taking over from
// another at a new shape, on such a Mac).
func slVDHeadless() bool {
	for _, id := range slOnline() {
		if v := slVD.vendor(id); v != slVDPlaceholderVendor && v != slVDVendor {
			return false
		}
	}
	return true
}

// SlVDAnyOnline says whether the Mac lists a display at all: on a Mac with
// no monitor, WindowServer's placeholder comes back a moment after ours
// went, and windows put back before it has nowhere to go.
func SlVDAnyOnline() bool {
	return slLoadVD() == nil && len(slOnline()) > 0
}

// SlVDWake lights the displays, as a key press would: a display taken
// away while they sleep stays until they wake.
func SlVDWake() {
	if slLoadVD() != nil {
		return
	}
	name := slVD.cfString(0, "Alma: the phone's display is going", 0x08000100)
	if name == 0 {
		return
	}
	defer slVD.cfRelease(name)
	var id uint32
	if slVD.declare(name, 0, &id) == 0 {
		time.AfterFunc(5*time.Second, func() { slVD.assertDrop(id) })
	}
}

// slVDAwake holds the displays awake until the returned func runs.
func slVDAwake() func() {
	kind := slVD.cfString(0, "PreventUserIdleDisplaySleep", 0x08000100)
	name := slVD.cfString(0, "Alma: the phone's display", 0x08000100)
	defer slVD.cfRelease(kind)
	defer slVD.cfRelease(name)
	var id uint32
	if slVD.assertCreate(kind, 255, name, &id) != 0 {
		return func() {}
	}
	return func() { slVD.assertDrop(id) }
}

func slNSString(s string) objc.ID {
	b := append([]byte(s), 0)
	return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), unsafe.Pointer(&b[0]))
}

// slVDisplay is the display, in the helper.
type slVDisplay struct {
	obj  objc.ID
	id   uint32
	w, h int // points
	slot int // SlVDBeside's, and the serial's
	// own is the Mac's main display from before this one came: macOS
	// often makes the new display the main one (place puts that back).
	own uint32
	// alone: the Mac has no display of its own (slVDHeadless), so this one
	// is its desktop: placed beside nothing, main as it should be.
	alone bool
	mu    sync.Mutex // place: the stdin loop's and keepPlaced's
}

// slNewVDisplay makes the display, w×h points at 2×, and places it.
func slNewVDisplay(w, h, slot int) (*slVDisplay, error) {
	if err := slLoadVD(); err != nil {
		return nil, err
	}
	d := &slVDisplay{slot: slot, own: slVDOwnMain(), alone: slVDHeadless()}
	var err error
	slPool(func() {
		sel := objc.RegisterName
		desc := objc.ID(objc.GetClass("CGVirtualDisplayDescriptor")).Send(sel("alloc")).Send(sel("init"))
		if desc == 0 {
			err = errors.New("CGVirtualDisplayDescriptor: none")
			return
		}
		defer desc.Send(sel("release"))
		for _, s := range []string{"setName:", "setMaxPixelsWide:", "setMaxPixelsHigh:", "setSizeInMillimeters:", "setVendorID:", "setProductID:", "setSerialNum:"} {
			if !slResponds(desc, s) {
				err = fmt.Errorf("CGVirtualDisplayDescriptor has no %s", s)
				return
			}
		}
		if slResponds(desc, "setDispatchQueue:") {
			desc.Send(sel("setDispatchQueue:"), slVD.queue)
		} else {
			desc.Send(sel("setQueue:"), slVD.queue)
		}
		desc.Send(sel("setName:"), slNSString(slVDName))
		desc.Send(sel("setMaxPixelsWide:"), uint32(slVDMaxPixels))
		desc.Send(sel("setMaxPixelsHigh:"), uint32(slVDMaxPixels))
		// About a phone's density per point (~150 points an inch): macOS
		// then lists the 2× modes.
		mm := func(points int) float64 { return math.Round(float64(points) / 150 * 25.4) }
		desc.Send(sel("setSizeInMillimeters:"), slCGSize{mm(slVDMaxPixels / 2), mm(slVDMaxPixels / 2)})
		desc.Send(sel("setVendorID:"), uint32(slVDVendor))
		desc.Send(sel("setProductID:"), uint32(slVDProduct))
		desc.Send(sel("setSerialNum:"), uint32(slVDSerial+slot))
		d.obj = objc.ID(objc.GetClass("CGVirtualDisplay")).Send(sel("alloc")).Send(sel("initWithDescriptor:"), desc)
		if d.obj == 0 {
			// The one with our serial is still there (a helper that has not
			// gone yet), or the Mac drives no more displays.
			err = errors.New("CGVirtualDisplay: not made (the last one still going, or no room for another display)")
			return
		}
		d.id = objc.Send[uint32](d.obj, sel("displayID"))
	})
	if err != nil {
		return nil, err
	}
	if err := d.apply(w, h); err != nil {
		d.release()
		return nil, err
	}
	return d, nil
}

// apply gives the display its requested mode (w×h points at 2×) first plus
// same-aspect Display Size sibling modes (SlVDModes) so switching between
// Larger Text / Default / More Space changes mode in place without spawning a
// new display. Falls back to the single requested mode if macOS rejects the
// list. macOS fixes a display's modes when it first comes, and lists only
// those of the first mode's shape (and its stock 4:3 ones): a later
// applySettings changes nothing, and a turned mode given with the first is
// dropped. So any new aspect ratio (a turn, a fold) still takes a new display
// (slVDMgr does that).
func (d *slVDisplay) apply(w, h int) error {
	applyList := func(modes [][2]int) bool {
		var ok bool
		slPool(func() {
			sel := objc.RegisterName
			settings := objc.ID(objc.GetClass("CGVirtualDisplaySettings")).Send(sel("alloc")).Send(sel("init"))
			defer settings.Send(sel("release"))
			settings.Send(sel("setHiDPI:"), uint32(1))
			arr := objc.ID(objc.GetClass("NSMutableArray")).Send(sel("arrayWithCapacity:"), uintptr(len(modes)))
			for _, m := range modes {
				mode := objc.ID(objc.GetClass("CGVirtualDisplayMode")).Send(sel("alloc")).Send(sel("initWithWidth:height:refreshRate:"), uint32(m[0]), uint32(m[1]), float64(60))
				if mode != 0 {
					arr.Send(sel("addObject:"), mode)
					mode.Send(sel("release"))
				}
			}
			settings.Send(sel("setModes:"), arr)
			ok = objc.Send[bool](d.obj, sel("applySettings:"), settings)
		})
		return ok
	}
	modes := SlVDModes(w, h)
	ok := applyList(modes)
	if !ok && len(modes) > 1 {
		ok = applyList([][2]int{{w, h}})
	}
	if !ok {
		return fmt.Errorf("CGVirtualDisplay: %d×%d not applied", w, h)
	}
	return d.show(w, h)
}

func (d *slVDisplay) isAt2x(w, h int) bool {
	b := slVD.bounds(d.id)
	if int(b.W) != w || int(b.H) != h {
		return false
	}
	m := slVD.curMode(d.id)
	if m == 0 {
		return false
	}
	defer slVD.cfRelease(m)
	return int(slVD.modePW(m)) == 2*w
}

// modeAt2x says whether the display's mode is the w×h-point 2× one, its
// bounds read back or not.
func (d *slVDisplay) modeAt2x(w, h int) bool {
	m := slVD.curMode(d.id)
	if m == 0 {
		return false
	}
	defer slVD.cfRelease(m)
	return int(slVD.modeW(m)) == w && int(slVD.modeH(m)) == h && int(slVD.modePW(m)) == 2*w
}

// match2x returns the listed 2× HiDPI mode matching w×h (exact or within ±4pt).
func (d *slVDisplay) match2x(w, h int) (int, int, bool) {
	var modes [][2]int
	slPool(func() {
		sel := objc.RegisterName
		opts := objc.ID(objc.GetClass("NSDictionary")).Send(sel("dictionaryWithObject:forKey:"), slVD.cfTrue, slVD.dupModes)
		arr := slVD.allModes(d.id, uintptr(opts))
		if arr == 0 {
			return
		}
		defer slVD.cfRelease(arr)
		for i := 0; i < slVD.arrCount(arr); i++ {
			m := slVD.arrAt(arr, i)
			mw, mh := int(slVD.modeW(m)), int(slVD.modeH(m))
			if int(slVD.modePW(m)) == 2*mw {
				modes = append(modes, [2]int{mw, mh})
			}
		}
	})
	return SlVDMatchMode(modes, w, h)
}

// show sets the w×h-point 2× mode, waits for macOS to show it and places
// the display.
func (d *slVDisplay) show(w, h int) error {
	// macOS may come up in the 1× mode of the same points: the bounds
	// alone don't tell, the mode's pixels do. (This process has no run
	// loop, so its CoreGraphics answers from what it saw after the display
	// came: a mode this process set reads back as set. A display that
	// came while another was there is listed at 2× from the start.)
	at2x := func() bool {
		b := slVD.bounds(d.id)
		return int(b.W) == w && int(b.H) == h && d.modeAt2x(w, h)
	}
	// The mode is set once, then again only if macOS hasn't shown it a
	// second later (slVDAskMode): every set reconfigures all displays.
	wait2x := func(limit time.Duration) bool {
		var asked time.Time
		sets := 0
		start := time.Now()
		defer func() {
			if sets > 1 {
				fmt.Fprintf(os.Stderr, "[phone-display] display %d: 2× mode %d×%d set %d times before macOS showed it (%v)\n", d.id, w, h, sets, time.Since(start).Round(time.Millisecond))
			}
		}()
		for end := time.Now().Add(limit); !at2x(); time.Sleep(25 * time.Millisecond) {
			if time.Now().After(end) {
				return false
			}
			if slVDAskMode(!asked.IsZero(), time.Since(asked), d.modeAt2x(w, h)) {
				if d.pick2x(w, h) {
					asked = time.Now()
					sets++
				}
			}
		}
		return true
	}
	fail := func() error {
		b := slVD.bounds(d.id)
		return fmt.Errorf("CGVirtualDisplay: asked %d×%d at 2×, the Mac shows %.0f×%.0f", w, h, b.W, b.H)
	}
	if !wait2x(4 * time.Second) {
		return fail()
	}
	d.w, d.h = w, h
	d.place()
	if !wait2x(2 * time.Second) {
		return fail()
	}
	return nil
}

// pick2x sets the display's w×h-point 2× mode once macOS lists it, and
// says whether it did (false: not listed yet, or not ours).
func (d *slVDisplay) pick2x(w, h int) bool {
	if !d.ours() {
		return false
	}
	set := false
	d.with2x(w, h, func(m uintptr) { slVD.setMode(d.id, m, 0); set = true })
	return set
}

// ours says whether d.id is the display this helper made (and still
// holds), by its vendor. Every change to a display (pick2x, place) asks first, so
// no mode, origin or configuration ever reaches another display, the
// Mac's own or another app's virtual one (HARD RULE, see place).
func (d *slVDisplay) ours() bool {
	return d.obj != 0 && d.id != 0 && slVD.vendor(d.id) == slVDVendor
}

// with2x runs f with the display's w×h-point 2× mode, if macOS lists it.
func (d *slVDisplay) with2x(w, h int, f func(mode uintptr)) {
	slPool(func() {
		sel := objc.RegisterName
		// kCGDisplayShowDuplicateLowResolutionModes: the 2× modes are the "duplicates".
		opts := objc.ID(objc.GetClass("NSDictionary")).Send(sel("dictionaryWithObject:forKey:"), slVD.cfTrue, slVD.dupModes)
		arr := slVD.allModes(d.id, uintptr(opts))
		if arr == 0 {
			return
		}
		defer slVD.cfRelease(arr)
		for i := 0; i < slVD.arrCount(arr); i++ {
			m := slVD.arrAt(arr, i)
			if int(slVD.modeW(m)) == w && int(slVD.modeH(m)) == h && slVD.modePW(m) == 2*slVD.modeW(m) {
				f(m)
				return
			}
		}
	})
}

// slVDOwnMain is the Mac's main display, read before a display of ours
// comes; if one of ours is main already (a takeover after macOS moved
// things), the first display that is not ours.
func slVDOwnMain() uint32 {
	main := slVD.mainID()
	if slVD.vendor(main) != slVDVendor {
		return main
	}
	for _, id := range slOnline() {
		if slVD.vendor(id) != slVDVendor {
			return id
		}
	}
	return main
}

// place puts the display to the left of the main one (SlVDBeside), for
// this process only (kCGConfigureForAppOnly: undone when the helper goes,
// with the display). The 2× mode goes in the same configuration: one with
// the origin alone sets the display back to the mode macOS picked itself
// (1×). This process can't see whether it held (its CoreGraphics answers
// what it set): settle and keepPlaced look from a new one (slVDLook).
//
// HARD RULE: the configuration names this display, d.id, and no other.
// Never the Mac's own display, never another app's virtual one: not its
// origin, not its mode, not its enabled state, not even "back to 0,0" to
// win main back. Doing that on HQ (2026-11-28), where the Mac's only
// display was UU Remote's, made UU Remote drop its display and left the
// Mac on WindowServer's placeholder. When macOS keeps ours main anyway,
// settle gives up (ErrSlVDMain) rather than touch the others.
// TestSlVDChangesOnlyItsOwnDisplay holds this file to it.
func (d *slVDisplay) place() {
	if !d.ours() {
		return
	}
	x, y := SlVDBeside(0, 0, d.w, d.h, d.slot)
	var cfg uintptr
	if slVD.beginConfig(&cfg) != 0 {
		return
	}
	d.with2x(d.w, d.h, func(m uintptr) { slVD.configMode(cfg, d.id, m, 0) })
	// Alone, it is the desktop: where it is is macOS's to say (the
	// origin), only its 2× mode is set.
	if !d.alone && slVD.origin(cfg, d.id, int32(x), int32(y)) != 0 {
		slVD.cancel(cfg)
		return
	}
	const forAppOnly = 0
	slVD.complete(cfg, forAppOnly)
}

// ErrSlVDMain: something on this Mac keeps the phone's display the main
// one (the helper gives up rather than leave the Mac's desktop on it, or
// move another display to win main back). Phones key on "its main one".
var ErrSlVDMain = fmt.Errorf("this Mac keeps making the phone's display its main one: put back beside the main display %d times, undone each time (another app, such as a remote-desktop tool, rearranges the displays); the Mac's own display is shown", slVDFixes)

// slVDFixes is how many times settle and keepPlaced put the arrangement
// back before they leave it: past that it is a fight with whatever moves
// it (on HQ, a MacBook shown through UU Remote's own virtual display:
// every fix undone a second later, the whole desktop flickering between
// the two).
const slVDFixes = 3

// settle waits until the arrangement holds: macOS moves a new display to
// main a second or two after it came (macOS 26.2 on a MacBook, 7 runs in
// 8: the phone's display main at the origin, the Mac's menu bar and
// desktop on it), and that is put back (place). ErrSlVDMain when it won't
// stay; nil too when a look can't be had (no telling).
func (d *slVDisplay) settle() error {
	if d.alone {
		return nil // main, as it should be: nothing to put beside
	}
	const hold = 2 * time.Second
	fixes := 0
	since := time.Now()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		seen, ok := slVDLook()
		if !ok {
			return nil
		}
		if d.placedIn(seen) {
			if time.Since(since) >= hold {
				return nil
			}
			continue
		}
		if fixes++; fixes > slVDFixes {
			return ErrSlVDMain
		}
		d.place()
		since = time.Now()
	}
	return ErrSlVDMain
}

// keepPlaced puts the arrangement back if macOS moves it later on (a
// display coming or going), now and then, until stop; a few fixes at
// most (slVDFixes), then it leaves it, and says so (native.log): never a
// silent give-up, never a fix by moving another display.
func (d *slVDisplay) keepPlaced(stop <-chan struct{}) {
	if d.alone {
		return
	}
	for fixes := 0; fixes < slVDFixes; {
		select {
		case <-stop:
			return
		case <-time.After(3 * time.Second):
		}
		seen, ok := slVDLook()
		if !ok || d.placedIn(seen) {
			continue
		}
		fixes++
		fmt.Fprintf(os.Stderr, "[phone-display] display %d moved (main %d): putting it back beside the main display, %d of %d\n", d.id, seen.Main, fixes, slVDFixes)
		d.mu.Lock()
		d.place()
		d.mu.Unlock()
	}
	select {
	case <-stop:
	case <-time.After(3 * time.Second):
		if seen, ok := slVDLook(); ok && !d.placedIn(seen) {
			fmt.Fprintf(os.Stderr, "[phone-display] giving up on display %d: %v\n", d.id, ErrSlVDMain)
		}
	}
}

// seenBounds is display id's bounds as WindowServer has them now, else as
// this process saw them last.
func seenBounds(id uint32) slCGRect {
	if seen, ok := slVDLook(); ok {
		if s, ok := seen.at(id); ok {
			return slCGRect{X: s.X, Y: s.Y, W: s.W, H: s.H}
		}
	}
	return slVD.bounds(id)
}

// placedIn says whether seen has the Mac's own display main at the origin
// and this one beside it (SlVDBeside).
func (d *slVDisplay) placedIn(seen slVDSeen) bool {
	o, ok := seen.at(d.own)
	me, ok2 := seen.at(d.id)
	if !ok || !ok2 {
		return true // one gone: nothing to put right
	}
	x, y := SlVDBeside(0, 0, d.w, d.h, d.slot)
	return seen.Main == d.own && o.X == 0 && o.Y == 0 && int(me.X) == x && int(me.Y) == y
}

// SlVDProbeArg is the app binary's argument that runs SlVDProbeMain.
const SlVDProbeArg = "--virtual-display-probe"

// slVDSeen is the displays' arrangement as a new process sees it.
type slVDSeen struct {
	Main     uint32           `json:"main"`
	Displays []slVDSeenScreen `json:"displays"`
}

type slVDSeenScreen struct {
	ID         uint32
	X, Y, W, H float64
}

func (s slVDSeen) at(id uint32) (slVDSeenScreen, bool) {
	for _, d := range s.Displays {
		if d.ID == id {
			return d, true
		}
	}
	return slVDSeenScreen{}, false
}

// SlVDProbeMain writes the displays' arrangement (slVDSeen) as one JSON
// line: a process with no run loop (the helper) keeps CoreGraphics' first
// view of them, so it asks a new one (slVDLook).
func SlVDProbeMain(out io.Writer) int {
	if slLoadVD() != nil {
		return 1
	}
	seen := slVDSeen{Main: slVD.mainID()}
	for _, id := range slOnline() {
		b := slVD.bounds(id)
		seen.Displays = append(seen.Displays, slVDSeenScreen{id, b.X, b.Y, b.W, b.H})
	}
	if json.NewEncoder(out).Encode(seen) != nil {
		return 1
	}
	return 0
}

// slVDProbeCmd is the probe: the app binary (a test binary sets its own).
var slVDProbeCmd = func() *exec.Cmd {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	return exec.Command(exe, SlVDProbeArg)
}

// slVDLook is the displays' arrangement as WindowServer has it now.
func slVDLook() (slVDSeen, bool) {
	var seen slVDSeen
	cmd := slVDProbeCmd()
	if cmd == nil {
		return seen, false
	}
	t := time.AfterFunc(3*time.Second, func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})
	defer t.Stop()
	out, err := cmd.Output()
	if err != nil || json.Unmarshal(out, &seen) != nil || len(seen.Displays) == 0 {
		return seen, false
	}
	return seen, true
}

// slVDWhere is where display id is now, as WindowServer has it (slVDLook).
func slVDWhere(id uint32) (slCGRect, bool) {
	seen, ok := slVDLook()
	if !ok {
		return slCGRect{}, false
	}
	s, ok := seen.at(id)
	if !ok {
		return slCGRect{}, false
	}
	return slCGRect{s.X, s.Y, s.W, s.H}, true
}

func (d *slVDisplay) info() SlVirtualDisplayInfo {
	b := slVD.bounds(d.id)
	return SlVirtualDisplayInfo{ID: d.id, X: b.X, Y: b.Y, Width: b.W, Height: b.H, Scale: 2}
}

func (d *slVDisplay) release() {
	if d.obj == 0 {
		return
	}
	obj := d.obj
	d.obj = 0
	slPool(func() { obj.Send(objc.RegisterName("release")) })
}

// ---- Windows ----

// slVDWindow is one window of an app, as the window list has it.
type slVDWindow struct {
	pid    int32
	id     uint32
	bounds slCGRect
}

// CoreGraphics 提供窗口顺序和屏幕上的外观。台前调度会把后台窗口画成
// 侧边缩略图，不能用这里的矩形设置应用的真实窗口。
func slVDListedWindows() []slVDWindow {
	var out []slVDWindow
	slPool(func() {
		const onScreenOnly, excludeDesktop = 1 << 0, 1 << 4
		arr := slVD.windowList(onScreenOnly|excludeDesktop, 0)
		if arr == 0 {
			return
		}
		defer slVD.cfRelease(arr)
		sel := objc.RegisterName
		num := func(dict objc.ID, key string) float64 {
			v := dict.Send(sel("objectForKey:"), slNSString(key))
			if v == 0 {
				return math.NaN()
			}
			return objc.Send[float64](v, sel("doubleValue"))
		}
		for i := 0; i < slVD.arrCount(arr); i++ {
			w := objc.ID(slVD.arrAt(arr, i))
			if num(w, "kCGWindowLayer") != 0 {
				continue
			}
			b := w.Send(sel("objectForKey:"), slNSString("kCGWindowBounds"))
			if b == 0 {
				continue
			}
			out = append(out, slVDWindow{
				pid:    int32(num(w, "kCGWindowOwnerPID")),
				id:     uint32(num(w, "kCGWindowNumber")),
				bounds: slCGRect{num(b, "X"), num(b, "Y"), num(b, "Width"), num(b, "Height")},
			})
		}
	})
	return out
}

func slInside(r, of slCGRect) bool {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	return cx >= of.X && cx < of.X+of.W && cy >= of.Y && cy < of.Y+of.H
}

// 读写都按进程和窗口编号匹配同一个辅助功能对象。
func slVDWithAXWindows(pid int32, visit func(wid uint32, el, aPos, aSize uintptr)) {
	app := slVD.axApp(pid)
	if app == 0 {
		return
	}
	defer slVD.cfRelease(app)
	attr := func(s string) uintptr { return slVD.cfString(0, s, 0x08000100) }
	aWindows, aPos, aSize := attr("AXWindows"), attr("AXPosition"), attr("AXSize")
	defer slVD.cfRelease(aWindows)
	defer slVD.cfRelease(aPos)
	defer slVD.cfRelease(aSize)
	var wins uintptr
	if slVD.axCopy(app, aWindows, &wins) != 0 || wins == 0 {
		return
	}
	defer slVD.cfRelease(wins)
	for i := 0; i < slVD.arrCount(wins); i++ {
		el := slVD.arrAt(wins, i)
		var wid uint32
		if slVD.axWindowID(el, &wid) == 0 && wid != 0 {
			visit(wid, el, aPos, aSize)
		}
	}
}

const slVDAXPoint, slVDAXSize = 1, 2

func slVDMoveWindows(pid int32, frames map[uint32]slCGRect) {
	slVDWithAXWindows(pid, func(wid uint32, el, aPos, aSize uintptr) {
		f, ok := frames[wid]
		if !ok {
			return
		}
		// Size, then place, then size again: a window too big for where it
		// lands is shrunk by the first set or clamped by the second.
		sz := slCGSize{f.W, f.H}
		pt := slCGPoint{f.X, f.Y}
		for _, step := range []struct {
			a    uintptr
			kind uint32
			p    unsafe.Pointer
		}{{aSize, slVDAXSize, unsafe.Pointer(&sz)}, {aPos, slVDAXPoint, unsafe.Pointer(&pt)}, {aSize, slVDAXSize, unsafe.Pointer(&sz)}} {
			if v := slVD.axValueNew(step.kind, step.p); v != 0 {
				slVD.axSet(el, step.a, v)
				slVD.cfRelease(v)
			}
		}
	})
}

// slVDMainWait bounds the wait for the main thread: the main loop may be
// busy (or quitting) while the display's queue holds a lock it needs.
const slVDMainWait = 2 * time.Second

// slVDMoveWindowsFn is slVDMoveWindows (a stand-in in tests).
var slVDMoveWindowsFn = slVDMoveWindows

// slVDRaiseWindow promotes wid above other windows after moving it onto a
// display (macOS separate Spaces can drop a newly moved window behind the
// display's previous front window).
func slVDRaiseWindow(pid int32, wid uint32) {
	app := slVD.axApp(pid)
	if app == 0 {
		return
	}
	defer slVD.cfRelease(app)
	attr := func(s string) uintptr { return slVD.cfString(0, s, 0x08000100) }
	aWindows, aMain, aRaise, aFront := attr("AXWindows"), attr("AXMain"), attr("AXRaise"), attr("AXFrontmost")
	defer slVD.cfRelease(aWindows)
	defer slVD.cfRelease(aMain)
	defer slVD.cfRelease(aRaise)
	defer slVD.cfRelease(aFront)
	var wins uintptr
	if slVD.axCopy(app, aWindows, &wins) == 0 && wins != 0 {
		defer slVD.cfRelease(wins)
		for i := 0; i < slVD.arrCount(wins); i++ {
			el := slVD.arrAt(wins, i)
			var id uint32
			if slVD.axWindowID(el, &id) != 0 || id != wid {
				continue
			}
			slVD.axSet(el, aMain, slVD.cfTrue)
			slVD.axPerform(el, aRaise)
			break
		}
	}
	slVD.axSet(app, aFront, slVD.cfTrue)
}

// slVDRaiseWindowFn is slVDRaiseWindow (a stand-in in tests).
var slVDRaiseWindowFn = slVDRaiseWindow

func slVDRunForPID(pid int32, fn func()) {
	if pid != int32(os.Getpid()) {
		fn()
		return
	}
	onMain := SlVDOnMain
	if onMain == nil {
		return
	}
	done := make(chan struct{})
	onMain(func() {
		defer close(done)
		fn()
	})
	select {
	case <-done:
	case <-time.After(slVDMainWait):
	}
}

// slVDMoveWindowsOf moves pid's windows: another app's from here, this
// app's own on the main thread (waited for, up to slVDMainWait), or not at
// all where there is no main loop to run them on (the helper process has
// no windows of its own).
func slVDMoveWindowsOf(pid int32, frames map[uint32]slCGRect) {
	slVDRunForPID(pid, func() { slVDMoveWindowsFn(pid, frames) })
}

func slVDRaiseWindowOf(pid int32, wid uint32) {
	slVDRunForPID(pid, func() { slVDRaiseWindowFn(pid, wid) })
}

// SlVDHandOver moves the windows on display from onto display to: the
// phone's display at its new shape takes over from the old one with them,
// each window of a real size filling it under its menu bar (slVDFill).
func SlVDHandOver(from, to uint32) {
	if slLoadVD() != nil || !SlVDOnline(from) || !SlVDOnline(to) {
		return
	}
	slVDMoveOver(slVD.bounds(from), slVD.bounds(to), true)
}

// slVDMoveOver moves the windows inside vd onto the display at to
// (slVDMoveOverFrames): fill for the phone's display at its new shape,
// not for the Mac's own one a going display's windows land on.
func slVDMoveOver(vd, to slCGRect, fill bool) {
	if !slVD.axTrusted() {
		return // without Accessibility macOS moves them itself as the display goes
	}
	for pid, frames := range slVDMoveOverFrames(slVDWindows(), vd, to, fill) {
		slVDMoveWindowsOf(pid, frames)
	}
}

// slVDMoveOverFrames says where each window inside vd goes on the display
// at to, by pid. With fill, a window of a real size (slVDRealSize) fills
// it under its menu bar, as the window brought onto a new display does
// (slVDFill): kept at its size, the window a portrait phone display held
// covered the top of a landscape one, or the left of a portrait one after
// a landscape one, the rest wallpaper, and slVDBringFront took it for
// "a window is on it already" (native.log, 2026-12-07 05:37:39-56,
// displays 391-393: the phone showed a sliver of Chrome on an empty
// desktop, never a screen like a Mac's). Without fill, and for a panel,
// the same size, cut to fit, at the same place from the display's top-left.
func slVDMoveOverFrames(wins []slVDWindow, vd, to slCGRect, fill bool) map[int32]map[uint32]slCGRect {
	byPid := map[int32]map[uint32]slCGRect{}
	for _, w := range wins {
		if !slInside(w.bounds, vd) {
			continue
		}
		var f slCGRect
		if fill && slVDRealSize(w) {
			f = slVDFill(to)
		} else {
			f = w.bounds
			f.W, f.H = min(f.W, to.W), min(f.H, to.H-25)
			f.X = to.X + min(max(0, w.bounds.X-vd.X), to.W-f.W)
			f.Y = to.Y + 25 + min(max(0, w.bounds.Y-vd.Y), to.H-25-f.H)
		}
		if byPid[w.pid] == nil {
			byPid[w.pid] = map[uint32]slCGRect{}
		}
		byPid[w.pid][w.id] = f
	}
	return byPid
}

// slVDFill is where a window fills the display at to: all of it under its
// menu bar, as a maximised window on a Mac's own screen.
func slVDFill(to slCGRect) slCGRect {
	return slCGRect{to.X, to.Y + 25, to.W, to.H - 25}
}

// slVDFills says whether a window at r fills the display at to already
// (slVDFill), give or take what the app rounds or the menu bar's height.
func slVDFills(r, to slCGRect) bool {
	const slack = 8
	return math.Abs(r.X-to.X) <= slack && math.Abs(r.X+r.W-(to.X+to.W)) <= slack &&
		r.Y <= to.Y+40 && r.Y >= to.Y-slack && math.Abs(r.Y+r.H-(to.Y+to.H)) <= slack
}

// slVDRealSize: a window, not a palette, a small panel or a sliver an app
// keeps on screen (a 1×1 helper, a tool strip).
func slVDRealSize(w slVDWindow) bool {
	return w.bounds.W >= 320 && w.bounds.H >= 240
}

// SlVDBringFront makes display d (where it is now, slVDWhere, else where
// the helper that made it reports it) hold a window filling it under its
// menu bar, as a Mac's own screen shows the app in use (slVDFrontToMove):
// the one on it already, fitted if it doesn't fill it, else one from display from (the phone's display
// at the shape before, 0 when none), else the Mac's frontmost. A new
// display is empty, and the phone it was made for would see only the
// wallpaper (Discord: emmm). keep, when set, says whether d is still the
// phone's display (nothing moves once it isn't). SlVDRestore puts the
// window back once the display goes. Waits up to slVDSettle for the
// display to come online.
//
// Moving another app's window takes Accessibility for Alma itself. The
// phone's taps go through Alma Computer Use, a separate app with its own
// grant, so a Mac that can be driven from the phone may still have Alma
// untrusted. Up to 0.4.1396 that returned silently: the display came,
// nothing moved onto it, and the phone showed the wallpaper and a
// pointer (X: @Orz_C). Now Alma asks for the permission, says so in the
// log, and moves the window as soon as it is granted while the display
// is still there.
func SlVDBringFront(d SlVirtualDisplayInfo, from uint32, keep func() bool) {
	if slLoadVD() != nil {
		return
	}
	var fromAt func() slCGRect
	if from != 0 {
		fromAt = func() slCGRect {
			if !SlVDOnline(from) {
				return slCGRect{}
			}
			return slVD.bounds(from)
		}
	}
	slVDBringFrontWith(d, slVDFrontEnv{
		online:  SlVDOnline,
		bounds:  func(id uint32) slCGRect { return slVD.bounds(id) },
		where:   slVDWhere,
		from:    fromAt,
		keep:    keep,
		trusted: func() bool { return slVD.axTrusted() },
		ask: func() {
			if f := SlVDAskAccessibility; f != nil {
				f()
			}
		},
		windows: slVDFrontWindows,
		move:    slVDMoveWindowsOf,
		sleep:   time.Sleep,
		now:     time.Now,
		logf:    log.Printf,
	})
}

// SlVDAskAccessibility shows macOS's request for Alma's Accessibility
// permission (the app sets it).
var SlVDAskAccessibility func()

// slVDFrontEnv is what slVDBringFrontWith works through (stand-ins in tests).
type slVDFrontEnv struct {
	online  func(id uint32) bool
	bounds  func(id uint32) slCGRect
	where   func(id uint32) (slCGRect, bool) // as a new process sees it (nil: not to be had)
	from    func() slCGRect                  // the display before (nil, or empty when gone)
	keep    func() bool                      // still the phone's display (nil: yes)
	trusted func() bool
	ask     func()
	windows func() []slVDWindow
	move    func(pid int32, frames map[uint32]slCGRect)
	sleep   func(time.Duration)
	now     func() time.Time
	logf    func(format string, args ...any)
}

// slVDAXWait bounds the wait for Accessibility to be granted.
const slVDAXWait = 3 * time.Minute

// slVDAsked: macOS's request was shown once in this run already.
var slVDAsked sync.Once

// slVDMoveTries: a move Accessibility took but the window list doesn't
// show yet (the app moves it on its own run loop) is looked at again, and
// set again, this many times at most.
const slVDMoveTries = 3

func slVDBringFrontWith(d SlVirtualDisplayInfo, e slVDFrontEnv) {
	end := e.now().Add(slVDSettle)
	for !e.online(d.ID) {
		if e.now().After(end) {
			e.logf("[screen-live] phone display %d: not online after %v, no window moved", d.ID, slVDSettle)
			return
		}
		e.sleep(100 * time.Millisecond)
	}
	// Where the display is now, as a new process sees it (slVDLook). The
	// helper's answer is where the display was when it was made, and that
	// goes stale: on a Mac with no screen of its own the phone's display
	// at the shape before is the main one, the new one is put beside it,
	// and once the old one goes macOS moves the new one to 0,0. Going by
	// the helper's place then pushed the window off the display, and the
	// phone, turned from landscape to portrait, saw it all white but for a
	// sliver of the window at its right edge (yetone, 2026-12-22 20:36).
	// Read twice until it holds: the arrangement may still be changing.
	look := func() (slCGRect, bool) {
		if e.where == nil {
			return slCGRect{}, false
		}
		r, ok := e.where(d.ID)
		if !ok || r.W <= 0 || r.H <= 0 {
			return slCGRect{}, false
		}
		for i := 0; i < slVDLookTries; i++ {
			e.sleep(slVDLookGap)
			again, ok := e.where(d.ID)
			if !ok || again.W <= 0 || again.H <= 0 || again == r {
				break
			}
			r = again
		}
		return r, true
	}
	to := slCGRect{d.X, d.Y, d.Width, d.Height}
	if to.W <= 0 || to.H <= 0 {
		to = e.bounds(d.ID)
	}
	if r, ok := look(); ok {
		if r != to {
			e.logf("[screen-live] phone display %d: at %v now, not at %v where its helper put it", d.ID, r, to)
		}
		to = r
	} else {
		// No look to be had: this process may still see the display where
		// macOS first placed it, before the helper moved it beside the main
		// display: wait for the two to agree, else go by the helper's.
		for e.bounds(d.ID) != to && !e.now().After(end) {
			e.sleep(100 * time.Millisecond)
		}
	}
	waited := false // for Accessibility: the display may have moved meanwhile
	if !e.trusted() {
		waited = true
		e.logf("[screen-live] phone display %d: Alma has no Accessibility permission, asking for it; the front window moves onto the display once it is granted", d.ID)
		slVDAsked.Do(e.ask)
		for until := e.now().Add(slVDAXWait); !e.trusted(); e.sleep(time.Second) {
			if e.now().After(until) || !e.online(d.ID) {
				e.logf("[screen-live] phone display %d: no Accessibility permission, no window moved", d.ID)
				return
			}
		}
	}
	for try := 0; try < slVDMoveTries; try++ {
		if try > 0 {
			e.sleep(400 * time.Millisecond)
		}
		if !e.online(d.ID) || (e.keep != nil && !e.keep()) {
			return // gone, or another display took over: its own call fills that one
		}
		if try > 0 || waited {
			if r, ok := look(); ok {
				to = r
			}
		}
		var from slCGRect
		if e.from != nil {
			from = e.from()
		}
		w, ok := slVDFrontToMove(e.windows(), to, from)
		if !ok {
			if try == 0 {
				e.logf("[screen-live] phone display %d at %v: a window fills it already, or none to move", d.ID, to)
			}
			return
		}
		// 等待应用返回真实窗口位置期间，手机可能已经断开或换了屏幕。
		if !e.online(d.ID) || (e.keep != nil && !e.keep()) {
			return
		}
		e.move(w.pid, map[uint32]slCGRect{w.id: slVDFill(to)})
		e.logf("[screen-live] phone display %d at %v: window %d of pid %d (at %v) now fills it", d.ID, to, w.id, w.pid, w.bounds)
	}
}

// slVDSettle bounds SlVDBringFront's wait for a new display.
const slVDSettle = 4 * time.Second

// slVDLookTries and slVDLookGap: how often, and how far apart, the
// display's place is read again until two reads agree.
const (
	slVDLookTries = 10
	slVDLookGap   = 150 * time.Millisecond
)

// slVDFrontToMove picks, from windows front to back (the window list's
// order), the one SlVDBringFront makes fill the display at to: the
// frontmost window of a real size on it already, unless it fills it
// already (then none); else, with none of a real size on it, the
// frontmost on from (the phone's display at the shape before, empty when
// none), else the frontmost anywhere. Only a real-size window counts as
// one on it: a 1×1 helper or a palette a display happens to hold left the
// phone looking at the wallpaper ("a window is on it already").
func slVDFrontToMove(wins []slVDWindow, to, from slCGRect) (slVDWindow, bool) {
	var real []slVDWindow
	for _, w := range wins {
		if slVDRealSize(w) {
			real = append(real, w)
		}
	}
	for _, w := range real {
		if slInside(w.bounds, to) {
			return w, !slVDFills(w.bounds, to)
		}
	}
	if from.W > 0 && from.H > 0 {
		for _, w := range real {
			if slInside(w.bounds, from) {
				return w, true
			}
		}
	}
	if len(real) > 0 {
		return real[0], true
	}
	return slVDWindow{}, false
}

// SlVDMoveOnto moves window wid onto display d, unless it is there
// already: the phone's dock brought it forward wherever it lay, and one on
// another of the Mac's displays came forward out of the phone's picture,
// so the tap looked like it did nothing (photo, 2026-12-03 02:44).
// Raises wid after moving so separate-Space displays don't leave it behind
// the window that filled d before. Reports whether the window was moved.
// SlVDRestore puts it back once the display goes.
func SlVDMoveOnto(d SlVirtualDisplayInfo, wid uint32) bool {
	if slLoadVD() != nil || !SlVDOnline(d.ID) || !slVD.axTrusted() {
		return false
	}
	wins := slVDTargetWindows(0, wid)
	if !SlVDOnline(d.ID) {
		return false
	}
	w, f, ok := slVDPlaceOnto(wins, wid, slVD.bounds(d.ID))
	if !ok {
		return false
	}
	slVDMoveWindowsOf(w.pid, map[uint32]slCGRect{w.id: f})
	slVDRaiseWindowOf(w.pid, w.id)
	log.Printf("[screen-live] phone display %d: moved window %d of pid %d onto it from the dock", d.ID, w.id, w.pid)
	return true
}

// slVDPlaceOnto says where window wid goes on the display at to: a window
// of a real size fills it under its menu bar, as the app in use on a Mac's
// own screen (slVDFill); a smaller one at its own size, centred. False
// when it is on the display already, or not on screen.
func slVDPlaceOnto(wins []slVDWindow, wid uint32, to slCGRect) (slVDWindow, slCGRect, bool) {
	for _, w := range wins {
		if w.id != wid {
			continue
		}
		if slInside(w.bounds, to) {
			return w, slCGRect{}, false
		}
		if slVDRealSize(w) {
			return w, slVDFill(to), true
		}
		f := w.bounds
		f.W, f.H = min(f.W, to.W), min(f.H, to.H-25)
		f.X = to.X + (to.W-f.W)/2
		f.Y = to.Y + 25 + (to.H-25-f.H)/2
		return w, f, true
	}
	return slVDWindow{}, slCGRect{}, false
}

// SlVDWindows is where the Mac's windows were (SlVDSnapshot).
type SlVDWindows []slVDWindow

// SlVDSnapshot is where the Mac's windows are now, taken before the
// display comes: macOS may shuffle some as a display comes and goes, and
// SlVDRestore puts them back once it has gone.
func SlVDSnapshot() SlVDWindows {
	if slLoadVD() != nil || !slVD.axTrusted() {
		return nil
	}
	return slVDWindows()
}

// SlVDRestore puts every window of before that is still there, and was
// moved, back where it was.
func SlVDRestore(before SlVDWindows) {
	if len(before) == 0 || slLoadVD() != nil || !slVD.axTrusted() {
		return
	}
	for pid, frames := range slVDRestoreFrames(before, slVDWindows()) {
		slVDMoveWindowsOf(pid, frames)
	}
}

func slVDRestoreFrames(before, now []slVDWindow) map[int32]map[uint32]slCGRect {
	was := map[uint32]slVDWindow{}
	for _, w := range before {
		was[w.id] = w
	}
	byPid := map[int32]map[uint32]slCGRect{}
	for _, w := range now {
		prev, ok := was[w.id]
		if !ok || prev.pid != w.pid || prev.bounds == w.bounds {
			continue
		}
		if byPid[w.pid] == nil {
			byPid[w.pid] = map[uint32]slCGRect{}
		}
		byPid[w.pid][w.id] = prev.bounds
	}
	return byPid
}

// ---- The helper process ----

// SlVDHelperArg is the app binary's argument that runs SlVDHelperMain.
const SlVDHelperArg = "--virtual-display-helper"

// SlVDHelperMain is the helper process: it makes the display at
// phoneW×phoneH points' shape (SlVDSize), says where it is on stdout as
// one JSON line ({displayId, x, y, width, height, scale} or {error}),
// answers each {"w","h"} line on stdin of its own shape with where it is
// again and any other (a turn, a fold) with ErrSlVDShape's error (a new
// helper's display takes over: slVDMgr), and on stdin's end (Alma closing it, or gone) moves the windows
// off it onto the main display, takes the display away and exits.
// Answers the exit code.
func SlVDHelperMain(args []string, in io.Reader, out io.Writer) int {
	enc := json.NewEncoder(out)
	fail := func(err error) int {
		_ = enc.Encode(map[string]string{"error": err.Error()})
		return 1
	}
	var pw, ph float64
	if len(args) < 2 {
		return fail(errors.New("usage: --virtual-display-helper <phone width> <phone height> [slot]"))
	}
	slot := 0
	if len(args) > 2 {
		if _, err := fmt.Sscan(args[2], &slot); err != nil || slot < 0 || slot >= SlVDSlots {
			return fail(fmt.Errorf("slot %q", args[2]))
		}
	}
	if _, err := fmt.Sscan(args[0], &pw); err != nil {
		return fail(err)
	}
	if _, err := fmt.Sscan(args[1], &ph); err != nil {
		return fail(err)
	}
	w, h := SlVDSize(pw, ph)
	if w == 0 {
		return fail(errors.New("no phone size"))
	}
	if err := slLoadVD(); err != nil {
		return fail(err)
	}
	release := slVDAwake()
	defer release()
	d, err := slNewVDisplay(w, h, slot)
	if err != nil {
		return fail(err)
	}
	if err := d.settle(); err != nil {
		d.close()
		return fail(err)
	}
	_ = enc.Encode(d.info())
	stop := make(chan struct{})
	go d.keepPlaced(stop)
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		var m struct{ W, H float64 }
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		nw, nh := SlVDSize(m.W, m.H)
		if nw == 0 || (nw == d.w && nh == d.h) {
			// Its own size: already at 2× needs no CoreGraphics reconfigure
			// flash (keeps reconnects instantaneous); otherwise restore 2×.
			d.mu.Lock()
			var err error
			if !d.isAt2x(d.w, d.h) {
				err = d.show(d.w, d.h)
			}
			info := d.info()
			d.mu.Unlock()
			if err != nil {
				_ = enc.Encode(map[string]string{"error": err.Error()})
				continue
			}
			_ = enc.Encode(info)
			continue
		}
		if SlVDSameShape(d.w, d.h, m.W, m.H) {
			d.mu.Lock()
			if mw, mh, ok := d.match2x(nw, nh); ok {
				err := d.show(mw, mh)
				info := d.info()
				d.mu.Unlock()
				if err != nil {
					_ = enc.Encode(map[string]string{"error": err.Error()})
					continue
				}
				_ = enc.Encode(info)
				continue
			}
			d.mu.Unlock()
		}
		// Another shape (or an unlisted mode) takes another display (apply).
		_ = enc.Encode(map[string]string{"error": ErrSlVDShape.Error()})
	}
	close(stop)
	d.mu.Lock() // a fix under way finishes first
	defer d.mu.Unlock()
	d.close()
	// After the 2× mode change only this process's exit takes the display
	// away: Alma, which waits for that, then puts the Mac's windows back
	// (SlVDSnapshot).
	return 0
}

// close: the displays awake (a removal while they sleep waits for the next
// wake), the windows off the display, then the display away.
func (d *slVDisplay) close() {
	SlVDWake()
	// The windows on it onto the Mac's own, none left on a display that is
	// going; by where the displays are now (this process's view is old).
	// Alone there is none yet: the placeholder comes once this one has
	// gone, and Alma puts the windows back there (SlVDRestore).
	if !d.alone {
		slVDMoveOver(seenBounds(d.id), seenBounds(d.own), false)
	}
	d.release()
}
