package ui

import (
	"bytes"
	"testing"
	"time"
)

// TestPaintKeyframesPaintsAsBuilt: a box bobbed by PaintKeyframes (for
// ever, and once) through PaintTransform shows, at every frame, the pixels
// one built with Keyframes and Translate shows; the endless one moves
// without building the view, on the endless animations' grid; and under
// reduced motion both stand at their final values, asking for no frames.
func TestPaintKeyframesPaintsAsBuilt(t *testing.T) {
	fg := Hex("#f4f4f5")
	kf := []Keyframe{{At: 0, Value: 0}, {At: 320 * time.Millisecond, Value: 6, Ease: EaseInOut},
		{At: 700 * time.Millisecond, Value: -4, Ease: EaseInOut}, {At: 1100 * time.Millisecond, Value: 0, Ease: EaseInOut}}
	builds, show := 0, false
	var o KeyframeOptions
	mk := func(paint bool) *Tester {
		return NewTester(func(c *Context) {
			builds++
			Row(c).Gap(10).Padding(12).Children(func() {
				if !show {
					return // until both clocks agree
				}
				// Two, one bobbing behind the other.
				for i := range 2 {
					b := Box(c.Key(i)).Size(16, 16).Radius(3).Background(fg).Label("b")
					if paint {
						y := b.PaintKeyframes("bob", kf, o)
						x := b.PaintKeyframes("sway", kf, o)
						b.PaintTransform(func(p *Painter, _ Rect) Transform { return Translation(x(p)/2, y(p)).Then(Rotation(x(p))) })
					} else {
						y := b.Keyframes("bob", kf, o)
						x := b.Keyframes("sway", kf, o)
						b.Translate(x/2, y).Rotate(x)
					}
				}
			})
		}, 100, 50)
	}
	// Endless and once: apart, as the two ask for frames at different
	// times (the grid's and the display's), which a frame between them
	// would show the one painted with as of the latest.
	for _, run := range []struct {
		forever, reduce bool
	}{{true, false}, {false, false}, {true, true}, {false, true}} {
		reduce := run.reduce
		o = KeyframeOptions{}
		if run.forever {
			o.Repeat = RepeatForever
		}
		show = false
		built, painted := mk(false), mk(true)
		for _, tt := range []*Tester{built, painted} {
			tt.SetScale(2)
			tt.SetRefreshRate(120)
			if reduce {
				tt.SetPreferences(Preferences{ReduceMotion: true})
			}
		}
		painted.now = built.now
		show = true
		built.Frame()
		painted.Frame()
		var first []byte
		moved := false
		for step := range 200 {
			a, b := built.Image().Pix, painted.Image().Pix
			if !bytes.Equal(a, b) {
				t.Fatalf("%+v: at step %d painted otherwise than built", run, step)
			}
			if first == nil {
				first = bytes.Clone(a)
			} else if !bytes.Equal(first, a) {
				moved = true
			}
			built.Advance(13 * time.Millisecond)
			painted.Advance(13 * time.Millisecond)
		}
		if moved == reduce {
			t.Errorf("%+v: moved %v", run, moved)
		}
		if (reduce || !run.forever) && painted.FramePending() {
			t.Errorf("%+v: the painted bob, at rest, asks for frames", run)
		}
		if !run.forever {
			continue
		}
		// Alone, the endless one bobs on the grid without building.
		b0, pp0 := builds, painted.rt.partPaints
		painted.Advance(time.Second)
		if builds != b0 {
			t.Errorf("%+v: the painted bob built the view %d times in a second", run, builds-b0)
		}
		if n := painted.rt.partPaints - pp0; !reduce && (n < loopFPS-2 || n > loopFPS+2) {
			t.Errorf("the endless bob painted alone %d times in a second, want about %d", n, loopFPS)
		}
	}
}

func TestZeroElementPaintAnimFuncs(t *testing.T) {
	var zero Element
	cases := []struct {
		name string
		fn   func(*Painter) float32
	}{
		{"PaintKeyframes", zero.PaintKeyframes("k", nil)},
		{"PaintLoop", zero.PaintLoop("k", time.Second, EaseInOut)},
		{"PaintSpin", zero.PaintSpin("k", time.Second)},
	}
	for _, tc := range cases {
		if tc.fn == nil {
			t.Fatalf("%s on zero Element returned nil", tc.name)
		}
		if got := tc.fn(nil); got != 0 {
			t.Fatalf("%s on zero Element returned %v, want 0", tc.name, got)
		}
	}
}
