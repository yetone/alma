//go:build darwin

package darwin

import (
	"slices"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo/internal/platform"
)

// SetTouchScrolling opts new surfaces into AppKit's direct finger events.
// Keeping the constructor behind this hook lets the linker omit the
// recognizer from apps which don't use it.
func SetTouchScrolling(enabled bool) {
	if enabled {
		attach := newMacTouch
		attachTouch.Store(&attach)
	} else {
		attachTouch.Store(nil)
	}
}

const touchClass = "MyGoDirectTouchRecognizer"

// NSGestureRecognizerState
const (
	gesturePossible = iota
	gestureBegan
	gestureChanged
	gestureEnded
	gestureCancelled
	gestureFailed
)

var (
	registerTouchOnce sync.Once
	msgTouchPoint     func(id, objc.SEL, id) NSPoint
)

// macTouch is private to a surface. The NSView hit test already passes
// through to embedded web views, so WebKit keeps its own gestures.
type macTouch struct {
	s       *surface
	rec     id
	ids     []id // retained NSTouch.identity objects, until lifted
	pending []platform.TouchSample
	epoch   time.Time
	input   platform.DirectTouch
}

func newMacTouch(s *surface) surfaceTouch {
	// Direct finger input on a Mac display arrived with macOS 27.
	// Check the API rather than a version string or the main screen:
	// a window can move to a touch display after it was created.
	if !sendBool(class("NSScreen"), "instancesRespondToSelector:", uintptr(sel("touchCapabilities"))) {
		return nil
	}
	registerTouchOnce.Do(registerDirectTouch)
	t := &macTouch{s: s}
	t.input.DoubleClick = time.Duration(msgFloat(class("NSEvent"), sel("doubleClickInterval")) * float64(time.Second))
	t.rec = send(send(class(touchClass), "alloc"), "initWithTarget:action:", 0, 0)
	if t.rec == 0 {
		return nil
	}
	send(t.rec, "setAllowedTouchTypes:", 1) // NSTouchTypeMaskDirect
	send(t.rec, "setDelegate:", uintptr(t.rec))
	send(t.rec, "setTarget:", uintptr(t.rec))
	send(t.rec, "setAction:", uintptr(sel("mygoDeliverTouch:")))
	send(s.view, "addGestureRecognizer:", uintptr(t.rec))
	return t
}

// registerDirectTouch registers a single set of callbacks for all windows.
// Only the action delivers input into the application. The recognizer's
// overrides record contacts and advance its state, as AppKit requires.
func registerDirectTouch() {
	purego.RegisterFunc(&msgTouchPoint, msgSendAddr)
	lookup := func(rec id) *macTouch {
		if theBackend != nil {
			if s := theBackend.surfaceOf(send(rec, "view")); s != nil {
				if t, ok := s.touch.(*macTouch); ok && t.rec == rec {
					return t
				}
			}
		}
		return nil
	}
	touches := func(phase platform.TouchPhase, mask uintptr) func(id, objc.SEL, id) {
		return func(rec id, cmd objc.SEL, ev id) {
			sendSuper(rec, touchClass, cmd, uintptr(ev))
			if t := lookup(rec); t != nil {
				t.gather(phase, mask, ev)
			}
		}
	}
	classDef(touchClass, "NSGestureRecognizer", []string{"NSGestureRecognizerDelegate"}, []objc.MethodDef{
		// Pointer streams are still handled by mouseDown:, scrollWheel:,
		// etc. Never infer touch from the speed or shape of a mouse drag.
		method("gestureRecognizer:shouldAttemptToRecognizeWithEvent:", func(self id, _ objc.SEL, rec, ev id) bool {
			return sendInt(ev, "type") == 37 // NSEventTypeDirectTouch
		}),
		method("gestureRecognizer:shouldReceiveTouch:", func(self id, _ objc.SEL, rec, touch id) bool {
			return sendInt(touch, "type") == 0 // NSTouchTypeDirect
		}),
		method("touchesBeganWithEvent:", touches(platform.TouchBegan, 1)),
		method("touchesMovedWithEvent:", touches(platform.TouchMoved, 2)),
		method("touchesEndedWithEvent:", touches(platform.TouchEnded, 8)),
		method("touchesCancelledWithEvent:", touches(platform.TouchCancelled, 16)),
		method("mygoDeliverTouch:", func(rec id, _ objc.SEL, sender id) {
			if t := lookup(rec); t != nil {
				t.perform(sendInt(rec, "state"))
			}
		}),
		method("reset", func(rec id, cmd objc.SEL) {
			// Cancellation or failure can lead straight to reset without
			// an action. A normal end has no live contacts and may coast.
			if t := lookup(rec); t != nil && (len(t.ids) != 0 || len(t.pending) != 0) {
				t.cancel()
			}
			sendSuper(rec, touchClass, cmd)
		}),
	})
}

// identity follows one contact across events. NSTouch itself is replaced
// from sample to sample, and its identities compare with isEqual:.
func (t *macTouch) identity(key id, phase platform.TouchPhase) id {
	for i, stored := range t.ids {
		if key == stored || sendBool(stored, "isEqual:", uintptr(key)) {
			if phase == platform.TouchEnded {
				t.ids = slices.Delete(t.ids, i, i+1)
				release(stored)
			}
			return stored
		}
	}
	if phase == platform.TouchBegan && key != 0 {
		t.ids = append(t.ids, retain(key))
		return key
	}
	return 0
}

func (t *macTouch) gather(phase platform.TouchPhase, mask uintptr, ev id) {
	state := sendInt(t.rec, "state")
	if state >= gestureEnded {
		return
	}
	if phase != platform.TouchCancelled {
		if !t.collect(phase, mask, ev) && phase == platform.TouchEnded {
			// Don't leave a candidate pressed if AppKit lost its identity.
			phase = platform.TouchCancelled
		}
	}
	switch {
	case state == gesturePossible && (phase == platform.TouchCancelled || len(t.ids) == 0 && phase != platform.TouchEnded):
		send(t.rec, "setState:", gestureFailed)
	case phase == platform.TouchCancelled:
		send(t.rec, "setState:", gestureCancelled)
	case len(t.ids) == 0:
		send(t.rec, "setState:", gestureEnded)
	case state == gesturePossible:
		send(t.rec, "setState:", gestureBegan)
	default:
		send(t.rec, "setState:", gestureChanged)
	}
}

func (t *macTouch) collect(phase platform.TouchPhase, mask uintptr, ev id) bool {
	count := len(t.pending)
	touches := send(send(ev, "touchesMatchingPhase:inView:", mask, uintptr(t.s.view)), "allObjects")
	// NSEvent timestamps measure uptime. Anchor them once for this
	// stream, so queued samples keep their spacing and the display
	// link's monotonic clock can take over after the lift.
	stamp := time.Duration(msgFloat(ev, sel("timestamp")) * float64(time.Second))
	// State may still be Possible until AppKit resolves contenders.
	// Re-anchoring on each queued event would lose the hold duration.
	if phase == platform.TouchBegan && len(t.ids) == 0 {
		t.epoch = time.Now().Add(-stamp)
	}
	for i := range sendInt(touches, "count") {
		touch := send(touches, "objectAtIndex:", uintptr(i))
		if sendInt(touch, "type") != 0 {
			continue
		}
		token := t.identity(send(touch, "identity"), phase)
		if token == 0 {
			continue
		}
		// MyGoSurfaceView is flipped. AppKit already returns its
		// logical points, including on a Retina display.
		p := msgTouchPoint(touch, sel("locationInView:"), t.s.view)
		t.pending = append(t.pending, platform.TouchSample{
			ID: uint64(token), X: p.X, Y: p.Y, Phase: phase, At: t.epoch.Add(stamp), Mods: eventMods(ev),
		})
	}
	return len(t.pending) > count
}

func (t *macTouch) perform(state int) {
	if state == gestureCancelled || state == gestureFailed {
		t.cancel()
		return
	}
	// A menu may spin a nested event loop. Don't let callbacks there
	// replay this batch or address a surface the action just closed.
	batch := t.pending
	t.pending = nil
	for current := batch; len(current) != 0; {
		if t.rec == 0 {
			return
		}
		// The action can run after more than one event. Only contacts
		// from the same event share a position update.
		n := 1
		for n < len(current) && current[n].Phase == current[0].Phase && current[n].At == current[0].At {
			n++
		}
		t.input.InputBatch(current[:n], t.send)
		current = current[n:]
	}
	if t.pending == nil {
		t.pending = batch[:0]
	}
	if t.input.Coasting() && t.rec != 0 {
		if sendBool(send(class("NSWorkspace"), "sharedWorkspace"), "accessibilityDisplayShouldReduceMotion") {
			t.cancel()
		} else {
			t.s.RequestFrame()
		}
	}
}

func (t *macTouch) send(ev platform.SurfaceEvent) bool {
	s := t.s
	if t.rec == 0 || s.w.closed {
		return false
	}
	switch ev.Kind {
	case platform.PointerDown:
		send(s.w.win, "makeFirstResponder:", uintptr(s.view))
	case platform.TouchWindowMove:
		if s.w.IsMovable() && !s.w.IsFullScreen() {
			f := msgRect(s.w.win, sel("frame"))
			p := NSPoint{f.Origin.X + ev.DX, f.Origin.Y - ev.DY}
			if screen := send(s.w.win, "screen"); screen != 0 {
				v := msgRect(screen, sel("visibleFrame"))
				p = belowMenuBar(p, f.Size.Height, v.Origin.Y+v.Size.Height)
			}
			msgSetPoint(s.w.win, sel("setFrameOrigin:"), p)
		}
		return true
	}
	return s.send(ev)
}

func (t *macTouch) frame(now time.Time) {
	if !t.input.Coasting() {
		return
	}
	if !t.s.visible() {
		t.cancel()
		return
	}
	t.input.Coast(now, t.send)
	if t.input.Coasting() {
		t.s.RequestFrame()
	}
}

func (t *macTouch) cancel() {
	for _, token := range t.ids {
		release(token)
	}
	t.ids = t.ids[:0]
	t.pending = t.pending[:0]
	t.input.Cancel(t.send)
}

func (t *macTouch) close() {
	rec := t.rec
	t.rec = 0
	t.cancel()
	send(rec, "setDelegate:", 0)
	send(rec, "setTarget:", 0)
	send(t.s.view, "removeGestureRecognizer:", uintptr(rec))
	release(rec)
}

// HasTouchScreen reports direct input, not a trackpad. AppKit added the
// capability on macOS 27. Older systems have no such selector.
func HasTouchScreen() bool {
	var found bool
	withPool(func() {
		for _, screen := range arrayItems(send(class("NSScreen"), "screens")) {
			if supportsDirectTouch(screen) {
				found = true
				break
			}
		}
	})
	return found
}

func supportsDirectTouch(screen id) bool {
	const multiTouch = 1 << 0 // NSScreenTouchCapabilitiesMultiTouch
	return respondsTo(screen, "touchCapabilities") && uintptr(send(screen, "touchCapabilities"))&multiTouch != 0
}
