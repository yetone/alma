package app

// origin src/lib/herdr/rowPitch.test.ts and screenFollow.test.ts.

import (
	"fmt"
	"math"
	"reflect"
	"testing"
)

func TestGa1RowPitchOnDevicePixels(t *testing.T) {
	sizes := []float32{5, 9.7, 11, 12, 13, 13.4, 14, 15, 17.3, 22}
	for _, dpr := range []float32{1, 1.25, 1.5, 1.75, 2} {
		t.Run(fmt.Sprint(dpr), func(t *testing.T) {
			for _, size := range sizes {
				pitch := float64(ga1RowPitch(size, dpr, ga1LineHeight))
				// 200 rows down, still on a whole device pixel.
				for _, row := range []float64{1, 2, 3, 7, 24, 200} {
					edge := row * pitch * float64(dpr)
					if d := math.Abs(edge - math.Round(edge)); d > 1e-3 {
						t.Errorf("size %v: row %v edge %v off the device pixel by %v", size, row, edge, d)
					}
				}
				// Within half a device pixel of the 1.25 line.
				if d := math.Abs(pitch - float64(size)*ga1LineHeight); d > 0.5/float64(dpr)+1e-6 {
					t.Errorf("size %v: pitch %v is %v from the 1.25 line", size, pitch, d)
				}
			}
		})
	}
}

func TestGa1RowPitchRounds(t *testing.T) {
	near := func(got, want float32) bool { return math.Abs(float64(got-want)) < 1e-5 }
	cases := []struct{ size, dpr, want float32 }{
		{13, 1.25, 16},
		{14, 1.25, 22 / 1.25},
		{14, 1.5, 26 / 1.5},
		{14, 1.75, 31 / 1.75},
		// Never under one device pixel; an unknown scale is 1x.
		{0.1, 1.5, 1 / 1.5},
		{13, 0, 16},
		{13, float32(math.NaN()), 16},
	}
	for _, c := range cases {
		if got := ga1RowPitch(c.size, c.dpr, ga1LineHeight); !near(got, c.want) {
			t.Errorf("rowPitch(%v, %v) = %v, want %v", c.size, c.dpr, got, c.want)
		}
	}
}

func TestGa1ChangedRows(t *testing.T) {
	cases := []struct {
		prev, next []string
		want       []int // nil: none
	}{
		{[]string{"a", "b", "c"}, []string{"a", "b", "c"}, nil},
		{[]string{"a", "› b", "c", "1 / 7"}, []string{"a", "b", "› c", "2 / 7"}, []int{1, 3}},
		{[]string{"$ "}, []string{"$ ", "out", "$ "}, []int{1, 2}},
		{[]string{"x", "y", "z"}, []string{"x"}, []int{1, 2}},
		// A row gone and a row now empty differ.
		{[]string{"x", ""}, []string{"x"}, []int{1, 1}},
	}
	for _, c := range cases {
		f, l, ok := ga1ChangedRows(c.prev, c.next)
		var got []int
		if ok {
			got = []int{f, l}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("changedRows(%q, %q) = %v, want %v", c.prev, c.next, got, c.want)
		}
	}
}

func TestGa1ScrollToShow(t *testing.T) {
	const row, view = 20, 200 // ten rows
	// Rows already in view are left alone.
	if _, ok := ga1ScrollToShow(400, 420, 300, view, 0); ok {
		t.Error("scrolled to rows in view")
	}
	// A 40-row picker that opened on a pane taller than the view shows from its top.
	if to, ok := ga1ScrollToShow(0, 40*row, 40*row-view, view, row); !ok || to != 0 {
		t.Errorf("picker: %v %v, want 0", to, ok)
	}
	// A selection moving above the view.
	if to, ok := ga1ScrollToShow(5*row, 6*row, 30*row, view, row); !ok || to != 4*row {
		t.Errorf("above: %v %v, want %v", to, ok, 4*row)
	}
	// Below the view, with as little scroll as it can.
	if to, ok := ga1ScrollToShow(20*row, 21*row, 0, view, row); !ok || to != 21*row-view+row {
		t.Errorf("below: %v %v, want %v", to, ok, 21*row-view+row)
	}
}

func TestGa1HiddenUnshown(t *testing.T) {
	s := &artState{}
	for p, want := range map[string]bool{".scratch/run/report.html": true, "a/.git/x": true, ".env": true, "src/main.ts": false, "./src/a.ts": false} {
		if got := ga1HiddenUnshown(s, p); got != want {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
	s.wsHidden = true
	if ga1HiddenUnshown(s, ".scratch/a") {
		t.Error("hidden shown, still counted unshown")
	}
}
