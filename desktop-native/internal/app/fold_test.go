package app

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// foldRig is a fold between a header and what is under it.
type foldRig struct {
	open bool
	opts foldOpts
	rows int     // of 20 each
	gap  float32 // the column's
	turn float32 // how far the arrow of a second clock is
	part bool    // foldPart instead: two rows shut
	low  float32
	many bool // foldPart's fn was asked for all of them
}

func (r *foldRig) view(c *ui.Context) {
	ui.Column(c).Width(300).Height(2000).Gap(r.gap).AlignItems(ui.Start).Children(func() {
		h := ui.Box(c.Key("head")).Width(200).Height(20)
		r.turn, _ = foldMove(c, h, r.open, false)
		rows := func(n int) {
			for i := range n {
				ui.Box(c.Key(i)).Width(200).Height(20).Children(func() { ui.Text(c, "R"+strconv.Itoa(i)) })
			}
		}
		if r.part {
			foldPart(c, "part", r.open, r.low, func(whole, _ bool) {
				if r.many = whole; whole {
					rows(r.rows)
					return
				}
				rows(2)
			})
		} else {
			foldBody(c, "body", r.open, r.opts, func(body ui.Element, _ bool) { body.Children(func() { rows(r.rows) }) })
		}
		ui.Box(c.Key("tail")).Width(100).Height(10).Children(func() { ui.Text(c, "TAIL") })
	})
}

func (r *foldRig) tester(t *testing.T) foldFrames {
	t.Helper()
	tt := ui.NewTester(r.view, 300, 600)
	tt.SetRefreshRate(120)
	tt.Frame()
	tt.Advance(time.Second)
	return foldFrames{t, tt}
}

// set clicks the fold and watches what is under it.
func (r *foldRig) set(f foldFrames, open bool, d time.Duration) []float32 {
	from := f.y("TAIL")
	r.open = open
	f.tt.Frame()
	return append([]float32{from}, f.watch("TAIL", d)...)
}

const foldWatch = 700 * time.Millisecond

// A body opens and shuts on the one curve, never back and never by a jump,
// at any height; one longer than the window goes the window's way.
func TestFoldBodyOneCurve(t *testing.T) {
	for _, n := range []int{1, 5, 25} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			r := &foldRig{rows: n}
			f := r.tester(t)
			ys := r.set(f, true, foldWatch)
			f.smooth("open", ys, float32(n)*20)
			f.alike("open", ys, true)
			ys = r.set(f, false, foldWatch)
			f.smooth("shut", ys, -float32(n)*20)
			f.alike("shut", ys, false)
			if _, ok := f.tt.Find("R0"); ok {
				t.Error("a shut body is still built")
			}
		})
	}
}

// The first frame after a click builds what opens and is late: the fold
// still sets out softly instead of being half way there.
func TestFoldLateFirstFrame(t *testing.T) {
	now := time.Now()
	f := foldAt(false)
	f.move(now, true, false)
	if k := f.move(now.Add(120*time.Millisecond), true, false); k > foldCurve(foldLate, true) {
		t.Errorf("a frame 120ms late put it %.0f%% open", k*100)
	}
	// One nobody watched is over.
	f = foldAt(false)
	f.move(now, true, false)
	if k := f.move(now.Add(2*time.Second), true, false); k != 1 || f.moving {
		t.Errorf("two seconds on it is %.2f open, moving %v", k, f.moving)
	}
}

// Turned around on the way it keeps its speed: no frame's step differs
// from the last by more than the spring can turn in a frame, and it never
// passes its ends.
func TestFoldTurnsAroundWithItsSpeed(t *testing.T) {
	const dt = 8 * time.Millisecond
	for _, at := range []int{2, 6, 12, 20} {
		now := time.Now()
		f := foldAt(false)
		k, step := f.move(now, true, false), float32(0)
		frame := func(open bool) {
			now = now.Add(dt)
			n := f.move(now, open, false)
			if d := (n - k) - step; d > .03 || d < -.03 {
				t.Errorf("turned at frame %d: the step went from %.3f to %.3f", at, step, n-k)
			}
			if n < 0 || n > 1 {
				t.Errorf("turned at frame %d: %.3f open", at, n)
			}
			k, step = n, n-k
		}
		for range at {
			frame(true)
		}
		for range 90 {
			frame(false)
		}
		if k != 0 || f.moving {
			t.Errorf("turned at frame %d: %.3f open at the end, moving %v", at, k, f.moving)
		}
	}
}

// What opens and the arrow by it are on one clock.
func TestFoldArrowAndBodyTogether(t *testing.T) {
	r := &foldRig{rows: 5}
	f := r.tester(t)
	for _, open := range []bool{true, false} {
		r.open = open
		f.tt.Frame()
		for i := range 60 {
			f.tt.Advance(8 * time.Millisecond)
			if d := (f.y("TAIL")-20)/100 - r.turn; i > 2 && (d > .02 || d < -.02) {
				t.Fatalf("open=%v, frame %d: the body is %.2f open, the arrow %.2f", open, i, (f.y("TAIL")-20)/100, r.turn)
			}
		}
	}
}

// The gap between a column's rows comes and goes with the body: shut it
// leaves none behind, and the end of the fold is no jump.
func TestFoldTakesItsGapAlong(t *testing.T) {
	r := &foldRig{rows: 3, gap: 12, opts: foldOpts{over: 12}}
	f := r.tester(t)
	if y := f.y("TAIL"); y != 32 {
		t.Fatalf("shut, what is under it is at %.1f, want 32", y)
	}
	f.smooth("open", r.set(f, true, foldWatch), 72)
	f.smooth("shut", r.set(f, false, foldWatch), -72)
}

// What it holds may grow or go on the way: what is below glides on.
func TestFoldChangesOnTheWay(t *testing.T) {
	r := &foldRig{rows: 3}
	f := r.tester(t)
	ys := r.set(f, true, 96*time.Millisecond)
	r.rows = 10
	f.tt.Frame()
	ys = append(ys, f.watch("TAIL", foldWatch)...)
	f.smooth("a list that came in on the way", ys, 200)

	ys = r.set(f, false, 64*time.Millisecond)
	r.rows = 1
	f.tt.Frame()
	ys = append(ys, f.watch("TAIL", foldWatch)...)
	f.smooth("a form that went on the way", ys, -200)
}

// With less motion asked for it is there with the next frame.
func TestFoldReducedMotion(t *testing.T) {
	for _, part := range []bool{false, true} {
		r := &foldRig{rows: 5, part: part}
		f := r.tester(t)
		f.tt.SetPreferences(ui.Preferences{ReduceMotion: true})
		f.tt.Frame()
		shut := f.y("TAIL")
		for _, open := range []bool{true, false} {
			r.open = open
			f.tt.Frame()
			want := shut
			if open {
				want = 120
			}
			for range 10 {
				if y := f.y("TAIL"); y != want {
					t.Fatalf("part=%v open=%v: at %.1f, want %.1f at once", part, open, y, want)
				}
				f.tt.Advance(8 * time.Millisecond)
			}
		}
	}
}

// "Show all" uncovers the rest under the first rows, which stay: told how
// tall they are, seen shut before, and shut before it ever was.
func TestFoldPart(t *testing.T) {
	for _, k := range []struct {
		name string
		low  float32
		open bool
	}{{"told", 40, false}, {"measured", 0, false}, {"first seen open", 0, true}} {
		t.Run(k.name, func(t *testing.T) {
			r := &foldRig{rows: 8, part: true, low: k.low, open: k.open}
			f := r.tester(t)
			if !k.open {
				if y := f.y("TAIL"); y != 60 || r.many {
					t.Fatalf("shut, what is under it is at %.1f, all of it built %v", y, r.many)
				}
				ys := r.set(f, true, foldWatch)
				f.smooth("open", ys, 120)
				f.alike("open", ys, true)
			}
			for range 2 {
				ys := r.set(f, false, foldWatch)
				f.smooth("shut", ys, -120)
				f.alike("shut", ys, false)
				if r.many {
					t.Error("shut, it still builds all of it")
				}
				ys = r.set(f, true, foldWatch)
				f.smooth("open again", ys, 120)
				f.alike("open again", ys, true)
			}
		})
	}
}

// foldEachRig is a lead with rows under it, some of which stay shut.
type foldEachRig struct {
	open  bool
	stays map[int]bool
	ends  [2]int // the first and last in sight
}

func (r *foldEachRig) view(c *ui.Context) {
	ui.Column(c).Width(300).Height(600).AlignItems(ui.Start).Children(func() {
		ui.Box(c.Key("head")).Width(200).Height(20)
		sbFoldEach(c, 6, hdsItem, 6, strconv.Itoa, func(i int) bool { return r.open || r.stays[i] }, func(i int, first, last bool) {
			if first {
				r.ends[0] = i
			}
			if last {
				r.ends[1] = i
			}
			ui.Box(c.Key("in")).Width(200).Height(20).Children(func() { ui.Text(c, "R"+strconv.Itoa(i)) })
		})
		ui.Box(c.Key("tail")).Width(100).Height(10).Children(func() { ui.Text(c, "TAIL") })
	})
}

// Rows that stay under a shut group part it in two, and both halves fold
// by the one motion, with the rows between them riding along.
func TestFoldEachAroundRowsThatStay(t *testing.T) {
	r := &foldEachRig{open: true, stays: map[int]bool{2: true}}
	tt := ui.NewTester(r.view, 300, 600)
	tt.SetRefreshRate(120)
	tt.Frame()
	tt.Advance(time.Second)
	f := foldFrames{t, tt}
	for range 2 {
		for _, open := range []bool{false, true} {
			tail, stay := []float32{f.y("TAIL")}, []float32{f.y("R2")}
			r.open = open
			tt.Frame()
			for range 88 {
				tail, stay = append(tail, f.y("TAIL")), append(stay, f.y("R2"))
				tt.Advance(8 * time.Millisecond)
				// No row is drawn twice, by a copy of it leaving.
				if n := len(tt.FindAll("R4")); n > 1 {
					t.Fatalf("open=%v: R4 is drawn %d times", open, n)
				}
			}
			dir := float32(-1)
			if open {
				dir = 1
			}
			f.smooth("what is under", tail, 100*dir)
			f.alike("what is under", tail, open)
			f.smooth("the row that stays", stay, 40*dir)
			f.alike("the row that stays", stay, open)
			want := [2]int{2, 2}
			if open {
				want = [2]int{0, 5}
			}
			if r.ends != want {
				t.Errorf("open=%v: first and last are %v, want %v", open, r.ends, want)
			}
		}
	}
}

// The rows of a list that knows how tall they are fold on the same curve.
func TestFoldRowsOneCurve(t *testing.T) {
	type item struct{ cut foldCut }
	var folds foldRows
	open, asked := true, false
	tall := float32(0)
	view := func(c *ui.Context) {
		if asked {
			asked = false
			open = !open
			folds.ask(c, "f", open)
		}
		folds.tick(c)
		var rows []item
		if folds.shows("f", open) {
			rows = foldCutRows(&folds, "f", 600, make([]item, 6), func(*item) float32 { return 20 }, func(i *item) *foldCut { return &i.cut })
		}
		tall = 0
		for i := range rows {
			h := float32(20)
			if rows[i].cut.on {
				h = rows[i].cut.h
			}
			tall += h
			rows[i].cut.row(c, i, func() { ui.Box(c).Height(20) })
		}
		ui.Text(c, "TAIL")
	}
	tt := ui.NewTester(view, 300, 600)
	tt.SetRefreshRate(120)
	tt.Frame()
	tt.Advance(time.Second)
	f := foldFrames{t, tt}
	for _, to := range []bool{false, true} {
		hs := []float32{tall}
		asked = true
		tt.Frame()
		hs = append(hs, tall)
		for range 88 {
			tt.Advance(8 * time.Millisecond)
			hs = append(hs, tall)
		}
		want := float32(-120)
		if to {
			want = 120
		}
		f.smooth("rows", hs, want)
		f.alike("rows", hs, to)
	}
	if len(folds.runs) != 0 {
		t.Error("still folding")
	}
}

// An arrow asks for frames while it turns, and for none after.
func TestFoldTurnEnds(t *testing.T) {
	open := false
	tt := ui.NewTester(func(c *ui.Context) {
		foldTurn(c, ui.Icon(c, luChevronDown).Size(12, 12), open, 0, 90)
	}, 40, 40)
	tt.Frame()
	open = true
	tt.Frame()
	n := 0
	for ; tt.FramePending() && n < 200; n++ {
		tt.Advance(8 * time.Millisecond)
	}
	if n == 0 || n > 100 {
		t.Errorf("it asked for %d frames", n)
	}
}
