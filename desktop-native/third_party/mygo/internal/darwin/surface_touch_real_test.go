//go:build darwin && bkreal

package darwin

// Run with the main-thread AppKit host from bk_real_test.go:
//   go test -tags bkreal -count=1 -run 'Real(DirectTouch|Touch)' -v ./internal/darwin
// The recognizers and views are real. Private in-memory test objects
// supply touch samples. Nothing is posted to the system or another app.

import (
	"slices"
	"sync"
	"testing"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo/internal/platform"
)

var (
	testTouchOnce  sync.Once
	testTouchEvent struct {
		event, finger, view     id
		kind, fingerType, phase uintptr
		caps                    uintptr
		point                   NSPoint
		stamp                   float64
	}
)

func newTouchFixture(view id) id {
	f := &testTouchEvent
	testTouchOnce.Do(func() {
		classDef("MyGoTestContact", "NSObject", nil, []objc.MethodDef{
			method("touchCapabilities", func(self id, _ objc.SEL) uintptr { return f.caps }),
			method("type", func(self id, _ objc.SEL) uintptr {
				if self == f.event {
					return f.kind
				}
				return f.fingerType
			}),
			method("identity", func(self id, _ objc.SEL) id {
				// Equivalent but not pointer-identical on later samples.
				return send(class("NSMutableString"), "stringWithString:", uintptr(nsString("finger")))
			}),
			// purego allows a one-double struct (returned in the same
			// register as a double) but no scalar float callbacks.
			method("timestamp", func(self id, _ objc.SEL) struct{ S float64 } {
				return struct{ S float64 }{f.stamp}
			}),
			method("modifierFlags", func(self id, _ objc.SEL) uintptr { return 0 }),
			method("locationInView:", func(self id, _ objc.SEL, view id) NSPoint {
				if view != f.view {
					return NSPoint{}
				}
				return f.point
			}),
			method("touchesMatchingPhase:inView:", func(self id, _ objc.SEL, mask uintptr, view id) id {
				if view != f.view || mask != f.phase {
					return 0
				}
				return send(class("NSSet"), "setWithObject:", uintptr(f.finger))
			}),
		})
	})
	f.view = view
	f.event = send(send(class("MyGoTestContact"), "new"), "autorelease")
	f.finger = send(send(class("MyGoTestContact"), "new"), "autorelease")
	return f.event
}

func TestRealTouchCapabilities(t *testing.T) {
	done := make(chan struct{})
	bkMain <- func() {
		defer close(done)
		t.Logf("connected direct-touch display: %v", HasTouchScreen())
		withPool(func() {
			if supportsDirectTouch(nsString("no capability selector")) {
				t.Error("old systems must keep the desktop layout")
			}
			screen := newTouchFixture(0)
			for _, tc := range []struct {
				flags uintptr
				want  bool
			}{{0, false}, {1, true}, {2, false}, {3, true}} {
				testTouchEvent.caps = tc.flags
				if got := supportsDirectTouch(screen); got != tc.want {
					t.Errorf("touchCapabilities %#x: got %v, want %v", tc.flags, got, tc.want)
				}
			}
		})
	}
	<-done
}

func TestRealDirectTouch(t *testing.T) {
	done := make(chan struct{})
	supported := false
	bkMain <- func() {
		defer close(done)
		supported = sendBool(class("NSScreen"), "instancesRespondToSelector:", uintptr(sel("touchCapabilities")))
		if !supported {
			return
		}
		withPool(func() { checkRealDirectTouch(t) })
	}
	<-done
	if !supported {
		t.Skip("requires macOS 27")
	}
}

func checkRealDirectTouch(t *testing.T) {
	b := theBackend
	theBackend = New()
	defer func() { theBackend = b }()
	saved := attachTouch.Load()
	defer attachTouch.Store(saved)
	SetTouchScrolling(false)
	if attachTouch.Load() != nil {
		t.Error("disabled touch attached a recognizer")
	}
	SetTouchScrolling(true)
	view := send(send(class("MyGoSurfaceView"), "alloc"), "init")
	defer release(view)
	h := &bkHandler{}
	s := &surface{view: view, w: &window{h: h, b: theBackend}}
	theBackend.bySurface[view] = s
	s.touch = (*attachTouch.Load())(s)
	m, ok := s.touch.(*macTouch)
	if !ok {
		t.Error("the recognizer did not initialize")
		return
	}
	defer m.close()
	r := m.rec
	if send(r, "view") != view || send(r, "delegate") != r || sendInt(r, "allowedTouchTypes") != 1 ||
		!sendBool(r, "isEnabled") || sendBool(r, "delaysPrimaryMouseButtonEvents") || sendBool(r, "delaysKeyEvents") {
		t.Error("unexpected recognizer configuration")
	}
	event := newTouchFixture(view)
	f := &testTouchEvent
	for _, k := range []uintptr{1, 5, 6, 22, 30, 37} {
		f.kind = k
		if sendBool(r, "gestureRecognizer:shouldAttemptToRecognizeWithEvent:", uintptr(r), uintptr(event)) != (k == 37) {
			t.Errorf("wrong eligibility for event type %d", k)
		}
	}
	for _, k := range []uintptr{1, 0} {
		f.fingerType = k
		if sendBool(r, "gestureRecognizer:shouldReceiveTouch:", uintptr(r), uintptr(f.finger)) != (k == 0) {
			t.Errorf("wrong eligibility for touch type %d", k)
		}
	}
	action := func() {
		sendSel(send(r, "target"), objc.SEL(send(r, "action")), uintptr(r))
	}
	f.phase, f.point, f.stamp = 1, NSPoint{35.5, 18.75}, 1000
	send(r, "touchesBeganWithEvent:", uintptr(event))
	if len(m.ids) != 1 {
		t.Error("direct contact rejected")
		return
	}
	action()
	f.phase, f.stamp = 8, 1000.5
	send(r, "touchesEndedWithEvent:", uintptr(event))
	if len(m.ids) != 0 {
		t.Error("lost contact identity")
		return
	}
	action()
	action() // a queued action must not replay the tap
	var got []platform.SurfaceEventKind
	for _, ev := range h.got {
		if ev.Kind == platform.TouchHitTest {
			continue
		}
		got = append(got, ev.Kind)
		if ev.Kind == platform.PointerDown && (ev.X != 35.5 || ev.Y != 18.75 || ev.Button != 1) {
			t.Errorf("bad view coordinates or hold duration: %+v", ev)
		}
	}
	if !slices.Equal(got, []platform.SurfaceEventKind{platform.PointerDown, platform.PointerUp, platform.PointerLeave}) ||
		len(m.ids) != 0 || len(m.pending) != 0 {
		t.Errorf("tap emitted %v, kept %d contacts and %d samples", got, len(m.ids), len(m.pending))
	}

	// The same view receives another gesture. Let the action drain both
	// queued samples, then interrupt it via the system's reset path.
	send(r, "reset")
	h.got = nil
	f.phase, f.point, f.stamp = 1, NSPoint{35.5, 100}, 1001
	send(r, "touchesBeganWithEvent:", uintptr(event))
	f.phase, f.point.Y, f.stamp = 2, 92, 1001.01
	send(r, "touchesMovedWithEvent:", uintptr(event))
	action()
	f.phase = 16
	send(r, "touchesCancelledWithEvent:", uintptr(event))
	send(r, "reset")
	action()
	got = nil
	for _, ev := range h.got {
		if ev.Kind == platform.TouchHitTest {
			continue
		}
		if ev.Phase == platform.ScrollPhaseBegan && (ev.DY != 8 || !ev.Precise || ev.Y != 100) {
			t.Errorf("wrong scroll delta or position: %+v", ev)
		}
		got = append(got, ev.Kind)
	}
	if !slices.Equal(got, []platform.SurfaceEventKind{platform.PointerScroll, platform.PointerScroll, platform.PointerLeave}) ||
		len(m.ids) != 0 || len(m.pending) != 0 || m.input.Coasting() {
		t.Errorf("cancelled swipe emitted %v, kept %d contacts and %d samples", got, len(m.ids), len(m.pending))
	}
}
