package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The GTD Set Status submenu lines up as Radix's SubContent (side right,
// align start, no offsets): its top on the trigger's top, so its first
// item sits the panel's border + p-1 below the trigger's text
// (recorded: m1-out/ref/motion.json, submenu y 322.5 = trigger y 322.5).
func TestM1SubMenuAlignsWithTrigger(t *testing.T) {
	a, _ := liveApp()
	a.sidebarMode = "gtd"
	tt := ui.NewTester(a.View, 1280, 820)
	tt.Frame()
	a.sbOpenMenu("t1", 80, 120)
	a.sb.subOpen = "status"
	for i := 0; i < 6; i++ {
		tt.Frame()
		tt.Advance(100 * time.Millisecond)
	}
	tt.Frame()
	trig, ok := tt.Find("Set Status")
	if !ok {
		t.Fatalf("no trigger: %v", tt.Texts())
	}
	var first ui.Rect
	for _, r := range tt.FindAll("Unsorted") {
		if r.X > trig.X+trig.W && (first.W == 0 || r.Y < first.Y) {
			first = r
		}
	}
	if first.W == 0 {
		t.Fatalf("no submenu item: %v", tt.Texts())
	}
	if d := first.Y - trig.Y; d < 3.5 || d > 5 {
		t.Fatalf("first item %v below the trigger text, want ≈4.06 (border + p-1)", d)
	}
}

// Closing the submenu (another item hovered) plays animate-out: it stays
// for radixDuration, fading, then goes.
func TestM1SubMenuExit(t *testing.T) {
	a, _ := liveApp()
	a.sidebarMode = "gtd"
	tt := ui.NewTester(a.View, 1280, 820)
	tt.Frame()
	a.sbOpenMenu("t1", 80, 120)
	a.sb.subOpen = "status"
	for i := 0; i < 6; i++ {
		tt.Frame()
		tt.Advance(100 * time.Millisecond)
	}
	tt.Frame()
	trig, _ := tt.Find("Set Status")
	inSub := func() bool {
		for _, r := range tt.FindAll("To Do") {
			if r.X > trig.X+trig.W {
				return true
			}
		}
		return false
	}
	if !inSub() {
		t.Fatal("submenu not open")
	}
	far := tt.Image().RGBAAt(900, int(trig.Y)+20)
	a.sb.subOpen = ""
	tt.Frame()
	tt.Advance(75 * time.Millisecond)
	tt.Frame()
	if st := m1Subs["sb"]; st == nil || st.ghost != "status" || !st.ghostPres.leaving || !inSub() {
		t.Fatal("the submenu went at once, with no animate-out")
	}
	mid := m1SubPixels(tt, trig)
	for i := 0; i < 4; i++ {
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	if st := m1Subs["sb"]; st.ghost != "" || inSub() {
		t.Fatal("the submenu stayed after its exit")
	}
	if c := tt.Image().RGBAAt(900, int(trig.Y)+20); c != far {
		t.Fatalf("the open submenu reached x 900 (%v, closed %v): Width(ui.Auto) must size it to its items", far, c)
	}
	if gone := m1SubPixels(tt, trig); gone == mid {
		t.Fatal("nothing was painted where the leaving submenu was")
	}
	// Reopened: it enters again, from opacity 0.
	a.sb.subOpen = "status"
	tt.Frame()
	tt.Frame()
	if st := m1Subs["sb"]; st.ghost != "" || !st.pres.was {
		t.Fatalf("reopen %+v", st)
	}
}

// m1SubPixels sums the pixels right of the trigger, where the submenu is.
func m1SubPixels(tt *ui.Tester, trig ui.Rect) int {
	img := tt.Image()
	sc := float32(img.Bounds().Dx()) / 1280
	sum := 0
	for y := int((trig.Y - 4) * sc); y < int((trig.Y+100)*sc); y++ {
		for x := int((trig.X + trig.W + 10) * sc); x < int((trig.X+trig.W+90)*sc); x++ {
			o := img.PixOffset(x, y)
			sum += int(img.Pix[o]) + int(img.Pix[o+1]) + int(img.Pix[o+2])
		}
	}
	return sum
}

// An open submenu stays put while the pointer rests on it. The app still
// draws now and then (the composer's caret blinks every 530ms), and those
// frames, coming more than 250ms apart, must not be taken for a menu that
// was closed and opened again: each replayed the submenu's enter from
// opacity 0, so Snooze's times (and Move to project's list) flashed twice
// a second for as long as they were open (Lifesign, 0.4.854).
func TestM1SubMenuStaysAfterIdle(t *testing.T) {
	a, _ := liveApp()
	tt := ui.NewTester(a.View, 1100, 760)
	frames := func() {
		for i := 0; i < 20; i++ {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	frames()
	if err := tt.RightClick("Hello"); err != nil {
		t.Fatalf("%v; texts %v", err, tt.Texts())
	}
	frames()
	sn := tt.FindAll("Snooze") // the row's hover clock first; the menu's entry last
	if len(sn) == 0 {
		t.Fatalf("no Snooze: %v", tt.Texts())
	}
	trig := sn[len(sn)-1]
	tt.Move(trig.X+trig.W/2, trig.Y+trig.H/2)
	frames()
	frames() // the popover's settle is magpie's .42s (mgPopDur): sample after it
	if a.sb.subOpen != "snooze" {
		t.Fatalf("hovering Snooze opened %q", a.sb.subOpen)
	}
	first, ok := tt.Find("In 1 hour")
	if !ok {
		t.Fatalf("no submenu: %v", tt.Texts())
	}
	custom, ok := tt.Find("Custom…")
	if !ok {
		t.Fatalf("no Custom…: %v", tt.Texts())
	}
	label := func() int { // the first item's label, never hovered here
		img := tt.Image()
		sc := float32(img.Bounds().Dx()) / 1100
		sum := 0
		for y := int(first.Y * sc); y < int((first.Y+first.H)*sc); y++ {
			for x := int(first.X * sc); x < int((first.X+first.W)*sc); x++ {
				o := img.PixOffset(x, y)
				sum += int(img.Pix[o]) + int(img.Pix[o+1]) + int(img.Pix[o+2])
			}
		}
		return sum
	}
	settled := label()
	rest := func(where string) {
		for i := 0; i < 60; i++ { // 3s, looked at every 50ms
			tt.Advance(50 * time.Millisecond)
			if got := label(); got != settled {
				t.Fatalf("the submenu replayed its enter %v after the pointer came to rest %s (label pixels %d, settled %d)", time.Duration(i+1)*50*time.Millisecond, where, got, settled)
			}
		}
	}
	rest("on Snooze")
	tt.Move(custom.X+custom.W/2, custom.Y+custom.H/2)
	tt.Frame()
	if a.sb.subOpen != "snooze" {
		t.Fatalf("moving into the submenu closed it: %q", a.sb.subOpen)
	}
	rest("in the submenu")
}
