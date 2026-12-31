package app

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// scrubRig is the agents list with room beside it for the scrubber's grid,
// its chats spread over the last months.
type scrubRig struct {
	*testing.T
	a  *App
	tt *ui.Tester
	// outside counts the clicks that reached what is under the panel.
	outside int
	// folded leaves the sidebar out.
	folded bool
}

func newScrubRig(t *testing.T) *scrubRig {
	l := newHdsCullList(t, 60, hdsCullMargin)
	now := time.Now()
	for i := range 60 {
		l.pane(i)["last_active"] = now.Add(-time.Duration(i*i) * time.Hour).UnixMilli()
	}
	l.changed()
	r := &scrubRig{T: t, a: l.a}
	p := theme.Dark()
	r.tt = ui.NewTester(func(c *ui.Context) {
		r.a.ux3Begin()
		ui.Row(c).Fill().Background(p.Background).Children(func() {
			if !r.folded {
				ui.Column(c.Key("side")).Width(280).FillHeight().Background(p.Sidebar).Children(func() { r.a.hdsNav(c, p, l.sel) })
			}
			if ui.Box(c.Key("chat")).Grow(1).FillHeight().Clicked() {
				r.outside++
			}
		})
	}, 820, 700)
	r.tt.SetAccessibility(false)
	r.settle()
	if sc := &r.a.hds.scrub; !sc.on || len(sc.grid.Cols) < 3 || len(sc.grid.Rows) < 3 {
		t.Fatalf("scrubber on %v, %d columns, %d rows", sc.on, len(sc.grid.Cols), len(sc.grid.Rows))
	}
	return r
}

func (r *scrubRig) settle() {
	r.tt.Frame()
	r.tt.Advance(time.Second)
	r.tt.Frame()
}

func (r *scrubRig) handle() (x, y float32) {
	h := r.a.hds.scrub.handle
	return h.X + h.W/2, h.Y + h.H/2
}

func (r *scrubRig) clickHandle() {
	x, y := r.handle()
	r.tt.Press(x, y)
	r.tt.Advance(80 * time.Millisecond)
	r.tt.Release(x, y)
	r.settle()
}

// cell is the middle of a filled cell in column col, and its row.
func (r *scrubRig) cell(col int) (row int, x, y float32) {
	sc := &r.a.hds.scrub
	row = sc.grid.nearestFilled(len(sc.grid.Rows)-1, col)
	return row, sc.frame.X + hdsScrubColX(col) + hdsScrubColW/2, sc.frame.Y + hdsScrubPad + hdsScrubHead(sc.grid) + (float32(row)+.5)*sc.rowH
}

func (r *scrubRig) wantOpen(when string, open bool) {
	r.Helper()
	sc := &r.a.hds.scrub
	if sc.open != open {
		r.Fatalf("%s: open %v, want %v", when, sc.open, open)
	}
	if !open && sc.pres.leaving {
		r.Fatalf("%s: the panel never went", when)
	}
}

func (r *scrubRig) wantUnmoved(when string) {
	r.Helper()
	if got := r.a.hdsProject(herdr.LocalHostID); got != "" || r.a.hds.land != nil {
		r.Fatalf("%s: the list moved (project %q, land %v)", when, got, r.a.hds.land)
	}
}

// TestScrubClickOpensAndStays: a click on the handle opens the grid and
// leaves it open; the cell under the pointer is lit, and a click on it goes
// there.
func TestScrubClickOpensAndStays(t *testing.T) {
	r := newScrubRig(t)
	sc := &r.a.hds.scrub
	r.clickHandle()
	r.wantOpen("after a click", true)
	r.wantUnmoved("after a click")
	if sc.row != -1 {
		t.Fatalf("a cell is lit with the pointer on the handle: %d", sc.row)
	}
	row, x, y := r.cell(1)
	hx, hy := r.handle()
	for i := range 9 {
		k := float32(i) / 8
		r.tt.Move(hx+(x-hx)*k, hy+(y-hy)*k)
	}
	if sc.row != row || sc.col != 1 || sc.shownR != row {
		t.Fatalf("lit (%d, %d), shown %d, want (%d, 1)", sc.row, sc.col, sc.shownR, row)
	}
	r.wantOpen("with the pointer on a cell", true)
	r.wantUnmoved("with the pointer on a cell")
	// Off the panel nothing is lit, and it stays.
	r.tt.Move(810, 690)
	r.tt.Advance(time.Second)
	if sc.row != -1 {
		t.Fatalf("a cell is lit with the pointer gone: %d", sc.row)
	}
	r.wantOpen("with the pointer gone", true)
	space := sc.grid.Cols[1].Space
	r.tt.Move(x, y)
	r.tt.ClickAt(x, y)
	r.settle()
	r.wantOpen("after a pick", false)
	if got := r.a.hdsProject(herdr.LocalHostID); got != space {
		t.Fatalf("picked project %q, want %q", got, space)
	}
	if r.outside != 0 {
		t.Fatal("the click went through the panel")
	}
}

// TestScrubCloses: the handle again, a press elsewhere and Escape each
// close the grid, and go nowhere.
func TestScrubCloses(t *testing.T) {
	r := newScrubRig(t)
	for _, tc := range []struct {
		name string
		do   func()
	}{
		{"the handle again", r.clickHandle},
		{"a press elsewhere", func() { r.tt.ClickAt(810, 690) }},
		{"Escape", func() { r.tt.Key(0, ui.KeyEscape) }},
	} {
		r.clickHandle()
		r.wantOpen("before "+tc.name, true)
		tc.do()
		r.settle()
		r.wantOpen("after "+tc.name, false)
		r.wantUnmoved("after " + tc.name)
	}
	// Opened again while it still leaves, it stays open.
	r.clickHandle()
	x, y := r.handle()
	r.tt.ClickAt(x, y)
	r.tt.Advance(20 * time.Millisecond)
	if sc := &r.a.hds.scrub; sc.open || !sc.pres.leaving {
		t.Fatalf("open %v, leaving %v just after it was closed", sc.open, sc.pres.leaving)
	}
	r.tt.ClickAt(x, y)
	r.settle()
	r.wantOpen("opened again while leaving", true)
	// The sidebar folded away with it open, and brought back: closed.
	r.folded = true
	r.settle()
	r.folded = false
	r.settle()
	r.wantOpen("the sidebar brought back", false)
	r.wantUnmoved("the sidebar brought back")
}

// TestScrubPressAndDrag: a hand not quite still is a click all the same; a
// press dragged to a cell picks it as it lets go.
func TestScrubPressAndDrag(t *testing.T) {
	r := newScrubRig(t)
	sc := &r.a.hds.scrub
	x, y := r.handle()
	for _, dy := range []float32{4, 30} {
		r.tt.Press(x, y)
		r.tt.Move(x+1, y+dy/2)
		r.tt.Move(x+2, y+dy)
		r.tt.Release(x+2, y+dy)
		r.settle()
		r.wantOpen("after a click that shook", true)
		r.wantUnmoved("after a click that shook")
		r.tt.Key(0, ui.KeyEscape)
		r.settle()
	}

	r.tt.Press(x, y)
	r.tt.Advance(16 * time.Millisecond)
	row, cx, cy := r.cell(2)
	for i := range 9 {
		k := float32(i) / 8
		r.tt.Move(x+(cx-x)*k, y+(cy-y)*k)
	}
	if sc.row != row || sc.col != 2 {
		t.Fatalf("dragged to (%d, %d), want (%d, 2)", sc.row, sc.col, row)
	}
	space := sc.grid.Cols[2].Space
	r.tt.Release(cx, cy)
	r.settle()
	r.wantOpen("after a drag", false)
	if got := r.a.hdsProject(herdr.LocalHostID); got != space {
		t.Fatalf("dragged to project %q, want %q", got, space)
	}
}

// TestScrubLogos: over its column a project wears its logo; one without
// keeps a short name, not a letter's tile.
func TestScrubLogos(t *testing.T) {
	r := newScrubRig(t)
	sc := &r.a.hds.scrub
	r.clickHandle()
	top := func(col int) (has bool) {
		f := sc.frame
		x := f.X + hdsScrubColX(col)
		img := r.tt.Image()
		k := float32(img.Bounds().Dx()) / 820
		for y := f.Y + hdsScrubPad; y < f.Y+hdsScrubPad+hdsScrubHead(sc.grid); y++ {
			for dx := range hdsScrubColW {
				if c, _, b, _ := img.At(int((x+float32(dx))*k), int(y*k)).RGBA(); c > 0xc000 && b < 0x4000 {
					return true
				}
			}
		}
		return false
	}
	name := func(col int) bool { return slices.Contains(r.tt.Texts(), hdsShortName(sc.grid.Cols[col].Title)) }
	for col := 1; col < len(sc.grid.Cols); col++ {
		if !name(col) || top(col) {
			t.Fatalf("column %d before any logo: named %v, logo %v", col, name(col), top(col))
		}
	}

	red := image.NewRGBA(image.Rect(0, 0, 64, 64))
	draw.Draw(red, red.Bounds(), image.NewUniform(color.RGBA{R: 255, A: 255}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, red); err != nil {
		t.Fatal(err)
	}
	h := r.a.hdsIconHostOf(herdr.LocalHostID)
	h.byWs, h.looks = map[string]string{sc.grid.Cols[1].Space: "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}, nil
	r.tt.Invalidate()
	r.settle()
	if !top(1) || top(2) || !name(2) {
		t.Fatalf("one logo known: over its column %v, over the next %v, the next named %v", top(1), top(2), name(2))
	}
}
