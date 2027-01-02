package platform

import (
	"math"
	"testing"
	"time"
)

type directFixture struct {
	input     DirectTouch
	target    TouchTarget
	events    []SurfaceEvent
	highlight uint64
}

func (f *directFixture) send(ev SurfaceEvent) bool {
	switch ev.Kind {
	case TouchHitTest:
		*ev.Touch = f.target
	case TouchHighlight:
		f.highlight = ev.ID
	default:
		f.events = append(f.events, ev)
	}
	return true
}

func (f *directFixture) finger(phase TouchPhase, ms int, y float64) {
	f.input.Input(TouchSample{ID: 7, X: 20, Y: y, At: at(ms), Phase: phase}, f.send)
}

func (f *directFixture) want(t *testing.T, want ...SurfaceEventKind) {
	t.Helper()
	if got := kinds(f.events); !equalKinds(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for _, ev := range f.events {
		if ev.Touch == nil {
			t.Fatalf("missing source on %+v", ev)
		}
	}
	f.events = nil
}

func TestDirectTouchTapAndHold(t *testing.T) {
	for _, ms := range []int{0, 499, 500, 700} {
		f := directFixture{target: TouchTarget{ID: 10}}
		f.finger(TouchBegan, 0, 40)
		f.finger(TouchMoved, ms/2, 44)
		f.want(t)
		if f.highlight != 10 {
			t.Error("no visual feedback before lift")
		}
		f.finger(TouchEnded, ms, 47.999)
		want := 0
		if time.Duration(ms)*time.Millisecond >= TouchLongPress {
			want = 1
		}
		if f.highlight != 0 || len(f.events) != 3 {
			t.Fatalf("at %dms: highlight=%d events=%v", ms, f.highlight, kinds(f.events))
		}
		for _, ev := range f.events[:2] {
			if ev.Button != want || ev.Clicks != 1 || ev.X != 20 || ev.Y != 40 {
				t.Fatalf("at %dms: %+v", ms, ev)
			}
		}
		f.want(t, PointerDown, PointerUp, PointerLeave)
		f.finger(TouchEnded, ms+1, 40)
		f.want(t)
	}
}

func TestDirectTouchLastSample(t *testing.T) {
	// An exact eight-point movement on lift, including after a hold,
	// must never press the button the swipe began on.
	for _, ms := range []int{20, 500} {
		f := directFixture{target: TouchTarget{ID: 10}}
		f.finger(TouchBegan, 0, 100)
		f.finger(TouchEnded, ms, 92)
		if len(f.events) != 3 || f.events[0].Phase != ScrollPhaseBegan || f.events[0].DY != 8 ||
			f.events[1].Phase != ScrollPhaseEnded || f.highlight != 0 || f.input.Coasting() {
			t.Fatalf("lift emitted %+v", f.events)
		}
		f.want(t, PointerScroll, PointerScroll, PointerLeave)
	}
	f := directFixture{}
	f.finger(TouchBegan, 0, 100)
	f.finger(TouchMoved, 10, 84)
	f.finger(TouchMoved, 20, 100)
	f.finger(TouchEnded, 300, 100)
	f.want(t, PointerScroll, PointerScroll, PointerScroll, PointerLeave)
}

func TestDirectTouchDisarm(t *testing.T) {
	for _, why := range []string{"cancel", "replacement", "two fingers"} {
		t.Run(why, func(t *testing.T) {
			f := directFixture{target: TouchTarget{ID: 7}}
			f.finger(TouchBegan, 0, 100)
			switch why {
			case "cancel":
				f.finger(TouchCancelled, 50, 0)
				f.input.Cancel(f.send)
			case "replacement":
				f.target.ID++
			case "two fingers":
				for _, phase := range []TouchPhase{TouchBegan, TouchEnded} {
					f.input.Input(TouchSample{Phase: phase, ID: 9, X: 40, Y: 100, At: at(50)}, f.send)
				}
			}
			f.finger(TouchEnded, 700, 100)
			if f.highlight != 0 || f.input.Coasting() {
				t.Error("disarmed tap kept active")
			}
			f.want(t, PointerLeave)
		})
	}
}

func TestDirectTouchCatchFling(t *testing.T) {
	var total float64
	for _, hz := range []int{60, 120} {
		f := directFixture{target: TouchTarget{ID: 17}}
		f.finger(TouchBegan, 0, 100)
		f.finger(TouchMoved, 10, 80)
		f.finger(TouchEnded, 30, 60)
		if !f.input.Coasting() {
			t.Fatal("final velocity ignored")
		}
		f.want(t, PointerScroll, PointerScroll, PointerScroll)
		for step := 1; step <= hz/2; step++ {
			f.input.Coast(at(30).Add(time.Duration(step)*time.Second/time.Duration(hz)), f.send)
		}
		_, dy := scrolled(f.events)
		if dy <= 0 || total != 0 && math.Abs(dy-total) > 1e-6 {
			t.Fatalf("coasting at %d Hz: %g, previous %g", hz, dy, total)
		}
		total = dy
		f.events = nil
		f.finger(TouchBegan, 550, 40)
		if len(f.events) != 1 || f.events[0].Phase != ScrollPhaseMomentumEnded ||
			!f.events[0].Momentum || f.highlight != 0 || f.input.Coasting() {
			t.Fatalf("touch failed to catch inertia: %+v", f.events)
		}
		f.finger(TouchEnded, 1200, 40)
		f.input.Coast(at(1300), f.send)
		f.want(t, PointerScroll, PointerLeave)
		f.finger(TouchBegan, 1400, 40)
		f.finger(TouchEnded, 1450, 40)
		f.want(t, PointerDown, PointerUp, PointerLeave)
	}
}

func TestDirectTouchHandlesAndSelection(t *testing.T) {
	for _, target := range []TouchTarget{{Handle: true}, {Text: true}, {Window: true}} {
		f := directFixture{target: target}
		f.finger(TouchBegan, 0, 100)
		f.finger(TouchMoved, 500, 85)
		f.finger(TouchEnded, 520, 70)
		if target.Window {
			f.want(t, TouchWindowMove, TouchWindowMove, PointerLeave)
		} else {
			f.want(t, PointerDown, PointerMove, TouchDragEnd, PointerLeave)
		}
		if f.input.Coasting() {
			t.Error("a drag started a fling")
		}
	}
	f := directFixture{target: TouchTarget{Text: true}}
	f.finger(TouchBegan, 0, 100)
	f.finger(TouchMoved, 499, 85)
	f.finger(TouchCancelled, 520, 70)
	f.want(t, PointerScroll, PointerScroll, PointerLeave)
}

func TestDirectTouchInterruptFling(t *testing.T) {
	f := directFixture{}
	f.finger(TouchBegan, 0, 100)
	f.finger(TouchMoved, 10, 80)
	f.finger(TouchEnded, 30, 60)
	f.events = nil
	f.input.Cancel(f.send)
	f.input.Cancel(f.send)
	f.input.Coast(at(100), f.send)
	if len(f.events) == 0 || f.events[0].Phase != ScrollPhaseMomentumEnded {
		t.Fatal("missing end of inertia")
	}
	f.want(t, PointerScroll, PointerLeave)
}

func TestDirectTouchCancelledDoubleTap(t *testing.T) {
	f := directFixture{}
	f.finger(TouchBegan, 0, 10)
	f.finger(TouchEnded, 30, 10)
	f.finger(TouchBegan, 60, 10)
	f.finger(TouchCancelled, 80, 10)
	f.events = nil
	for i := range 2 {
		f.finger(TouchBegan, 110+i*70, 10)
		f.finger(TouchEnded, 140+i*70, 10)
		if len(f.events) != 3 || f.events[0].Clicks != i+1 || f.events[1].Clicks != i+1 {
			t.Fatalf("tap %d after cancellation: %+v", i+1, f.events)
		}
		f.events = nil
	}
}

func TestDirectTouchTwoFingerTranslation(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		f := directFixture{}
		both := func(phase TouchPhase, ms int, left, right float64) {
			samples := []TouchSample{
				{ID: 1, X: left, Y: 12, At: at(ms), Phase: phase},
				{ID: 2, X: right, Y: 12, At: at(ms), Phase: phase},
			}
			if reverse {
				samples[0], samples[1] = samples[1], samples[0]
			}
			f.input.InputBatch(samples, f.send)
		}
		both(TouchBegan, 0, 0, 100)
		both(TouchMoved, 10, 20, 120)
		if dx, dy := scrolled(f.events); dx != -20 || dy != 0 {
			t.Fatalf("two-finger pan: %g, %g", dx, dy)
		}
		f.want(t, PointerScroll)
		both(TouchMoved, 20, 0, 140)
		if len(f.events) != 1 || f.events[0].Scale != 1.4 || f.events[0].X != 70 {
			t.Fatalf("pinch: %+v", f.events)
		}
		f.want(t, PointerZoom)
		both(TouchEnded, 30, 5, 145)
		f.want(t, PointerScroll, PointerScroll, PointerLeave)
	}
}
