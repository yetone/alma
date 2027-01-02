package app

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The dock's fill button report (2026-11-30, "右边这个侧边栏点击放大按钮之后，
// 它就撑满了内容区，但是无法恢复到原有的宽度了"): with the sidebar dragged
// wider than its 256 default, the filled dock was laid out from a stale
// sidebar width and ran past the window's right edge, taking the Restore
// and Close buttons with it. Filled, Restore must be inside the window;
// restored, by the button, Esc or ⌥⌘F, the dock is at the width it was
// dragged to; and the fill is a preference that a restart keeps.

const dockFillWin = 1440

func dockFillSettle(tt *ui.Tester) {
	for i := 0; i < 6; i++ {
		tt.Advance(200e6)
		tt.Frame()
	}
}

func dockFillApp(t *testing.T, sidebarW, dockW float32) (*App, *ui.Tester) {
	t.Helper()
	a, tt := narrowApp(t, dockFillWin, true)
	a.sb.width = sidebarW
	a.settingsTree = map[string]any{"ui": map[string]any{"artifactPanelWidth": float64(dockW)}}
	dockFillSettle(tt)
	return a, tt
}

func dockFillButton(t *testing.T, a *App, tt *ui.Tester, filled bool) ui.Rect {
	t.Helper()
	l := a.artFillLabel(filled)
	r, ok := tt.Find(l)
	if !ok {
		t.Fatalf("%q not rendered; texts: %q", l, tt.Texts())
	}
	if r.W < 10 || r.X < 0 || r.X+r.W > dockFillWin {
		t.Fatalf("%q at %+v, not whole inside the %dpx window", l, r, dockFillWin)
	}
	return r
}

func dockFillKey(t *testing.T, a *App, tt *ui.Tester) {
	t.Helper()
	v, ok := a.palBinding("toggleDockFill")
	if !ok {
		t.Fatal("toggleDockFill has no binding")
	}
	mods, key, ok := kbSParse(v)
	if !ok {
		t.Fatalf("toggleDockFill binding %q does not parse", v)
	}
	tt.Key(mods, key)
	dockFillSettle(tt)
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 0.5 }

func TestDockFillRestoresDraggedWidth(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	a, tt := dockFillApp(t, 340, 360)
	s := a.artS()
	// The width the person drags the dock's edge to.
	a.artSaveWidth(420)
	dockFillSettle(tt)
	if s.renderedW != 420 {
		t.Fatalf("dock at %v before the fill, want 420", s.renderedW)
	}
	before := dockFillButton(t, a, tt, false)
	t.Logf("before: dock %v, fill button %+v", s.renderedW, before)

	occupied := a.artSidebarOccupied()
	if !near(occupied, 350) {
		t.Fatalf("sidebar takes %v, want 340 + 10", occupied)
	}
	for round, restore := range []string{"button", "esc", "shortcut"} {
		// Fill, by the button (the shortcut on the last round).
		if restore == "shortcut" {
			dockFillKey(t, a, tt)
		} else {
			if err := tt.Click(a.artFillLabel(false)); err != nil {
				t.Fatal(err)
			}
			dockFillSettle(tt)
		}
		if !a.bpFocusActive() {
			t.Fatalf("round %d: not filled", round)
		}
		want := float32(dockFillWin) - occupied - a.artPanelW()
		if !near(s.renderedW, want) {
			t.Errorf("round %d: filled dock %v, want %v (window %d - sidebar %v)", round, s.renderedW, want, dockFillWin, occupied)
		}
		r := dockFillButton(t, a, tt, true)
		if cl, ok := tt.Find("Close"); !ok || cl.X+cl.W > dockFillWin {
			t.Errorf("round %d: filled dock's Close at %+v, outside the window", round, cl)
		}
		if round == 0 {
			t.Logf("filled: dock %v, restore button %+v", s.renderedW, r)
			// The edge has nothing to drag while filled.
			x := occupied + 1
			tt.Press(x, 400)
			tt.Move(x-120, 400)
			tt.Release(x-120, 400)
			dockFillSettle(tt)
		}
		if s.width != 420 {
			t.Errorf("round %d: filling changed the dock's own width to %v", round, s.width)
		}
		// Restore.
		switch restore {
		case "button":
			if err := tt.Click(a.artFillLabel(true)); err != nil {
				t.Fatal(err)
			}
		case "esc":
			tt.Key(0, ui.KeyEscape)
		case "shortcut":
			dockFillKey(t, a, tt)
			tt.Frame()
		}
		dockFillSettle(tt)
		if a.bpFocusActive() {
			t.Fatalf("round %d: %s did not restore", round, restore)
		}
		if s.renderedW != 420 {
			t.Errorf("round %d: restored by %s to %v, want 420", round, restore, s.renderedW)
		}
		dockFillButton(t, a, tt, false)
		t.Logf("restored by %s: dock %v", restore, s.renderedW)
	}

	// A window resize while filled: the dock follows the window, and
	// Restore still gives 420.
	a.artSetFill(true)
	tt.SetSize(1200, 900)
	dockFillSettle(tt)
	if want := 1200 - occupied - a.artPanelW(); !near(s.renderedW, want) {
		t.Errorf("filled at 1200: dock %v, want %v", s.renderedW, want)
	}
	tt.SetSize(dockFillWin, 900)
	dockFillSettle(tt)
	a.artSetFill(false)
	dockFillSettle(tt)
	if s.renderedW != 420 {
		t.Errorf("restored after a resize: %v, want 420", s.renderedW)
	}
}

// The fill is kept in ui-prefs.json: a restart opens the dock filled, and
// Restore then gives the dock its 420 back.
func TestDockFillSurvivesRestart(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	a, tt := dockFillApp(t, 340, 420)
	if err := tt.Click(a.artFillLabel(false)); err != nil {
		t.Fatal(err)
	}
	dockFillSettle(tt)
	if !a.bpFocusActive() || !artPrefBool(artFillPref, false) {
		t.Fatal("the fill was not saved")
	}

	a2, tt2 := dockFillApp(t, 340, 420)
	s2 := a2.artS()
	if !a2.bpFocusActive() {
		t.Fatal("a restart forgot the fill")
	}
	if want := float32(dockFillWin) - a2.artSidebarOccupied() - a2.artPanelW(); !near(s2.renderedW, want) {
		t.Errorf("restarted filled dock %v, want %v", s2.renderedW, want)
	}
	dockFillButton(t, a2, tt2, true)
	if err := tt2.Click(a2.artFillLabel(true)); err != nil {
		t.Fatal(err)
	}
	dockFillSettle(tt2)
	if a2.bpFocusActive() || artPrefBool(artFillPref, true) {
		t.Fatal("Restore after a restart did not clear the fill")
	}
	if s2.renderedW != 420 {
		t.Errorf("restored after a restart to %v, want 420", s2.renderedW)
	}
	t.Logf("after restart: filled, restored to %v", s2.renderedW)
}

// A thread switch goes to the thread's own dock: the fill stays. The person
// closing the dock ends it.
func TestDockFillThreadSwitchKeepsIt(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	a, tt := dockFillApp(t, 300, 420)
	a.artSetFill(true)
	dockFillSettle(tt)
	s := a.artS()
	// To a thread whose dock nobody opened, and back.
	a.threads = append(a.threads, a.threads[0])
	a.threads[1].ID = "t2"
	a.current = "t2"
	a.artThreadSwitch()
	if s.open {
		t.Fatal("the switch to t2 kept the dock open")
	}
	a.current = "t1"
	a.artThreadSwitch()
	a.artSetOpen(true)
	dockFillSettle(tt)
	if !a.bpFocusActive() {
		t.Fatal("a thread switch's close ended the fill")
	}
	if s.width != 420 {
		t.Fatalf("width %v after the switch", s.width)
	}
	a.artSetOpen(false)
	dockFillSettle(tt)
	if a.bpFocusPref() {
		t.Fatal("closing the dock kept the fill")
	}
}
