package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestHdtMouseCell(t *testing.T) {
	st := &hdtScreenState{cellW: 8, metrics: hdtMetrics{lh: 16}, top: hdtPadTop, mouseCols: 80, mouseRows: 24}
	col, row, ok := st.mouseCell(hdtPadX+8*11+1, hdtPadTop+16*2+1)
	if !ok || col != 12 || row != 3 {
		t.Fatalf("cell %d,%d %v", col, row, ok)
	}
	if col, row, _ := st.mouseCell(hdtPadX+8*500, hdtPadTop+16*500); col != 80 || row != 24 {
		t.Fatalf("clamped %d,%d", col, row)
	}
	if _, _, ok := st.mouseCell(0, 0); ok && hdtPadX > 0 {
		t.Fatal("left of the screen is no cell")
	}
}

func TestHdtMouseTakes(t *testing.T) {
	st := &hdtScreenState{}
	if st.takesMouse(0) {
		t.Fatal("no mouse asked for")
	}
	st.appMouse = &herdr.TerminalMouse{Tracking: "drag", SGR: true}
	if !st.takesMouse(0) || st.takesMouse(ui.Shift) || st.takesMouse(ui.Alt) {
		t.Fatal("Shift and Option select instead")
	}
	if hdtMouseButton(0) != 0 || hdtMouseButton(1) != 2 || hdtMouseButton(2) != 1 {
		t.Fatal("buttons")
	}
}

func TestHdtMouseHoverAfterSelection(t *testing.T) {
	old := hdtCtrlCopies
	t.Cleanup(func() { hdtCtrlCopies = old })
	hdtCtrlCopies = true
	a, pane := &App{}, &hdtPane{}
	st := &hdtScreenState{
		appMouse: &herdr.TerminalMouse{Tracking: "any", SGR: true},
		cellW:    8,
		metrics:  hdtMetrics{lh: 16},
		viewW:    320,
		rows:     []*hdtRow{{text: []rune("abc"), xs: []float32{0, 8, 16, 24}}},
		sending:  true, // keep the pane's input in the queue
	}
	pointer := func(kind ui.InputKind, button int, mods ui.Modifiers, x float32) {
		a.hdtScreenInput(st, pane, ui.InputEvent{Kind: kind, Button: button, Mods: mods, X: hdtPadX + x, Y: 8})
	}
	pointer(ui.InputPointerDown, 0, ui.Shift, 0)
	pointer(ui.InputPointerMove, 0, ui.Shift, 16)
	pointer(ui.InputPointerUp, 0, ui.Shift, 16)
	if got := st.selText(); got != "ab" || len(st.queue) != 0 {
		t.Fatalf("Shift-drag selected %q, sent %v", got, st.queue)
	}
	pointer(ui.InputPointerMove, -1, 0, 8)
	a.hdtScreenInput(st, pane, ui.InputEvent{Kind: ui.InputKeyDown, Mods: ui.Ctrl, Key: ui.KeyC})
	if !st.copyReq || st.selText() != "ab" || len(st.queue) != 1 || st.queue[0].Text != "\x1b[<35;2;1M" {
		t.Fatalf("copy=%v selection=%q pane input=%+v", st.copyReq, st.selText(), st.queue)
	}
}

func TestHdtWheelToTrackingProgram(t *testing.T) {
	zero, some := 0, 120
	st := &hdtScreenState{}
	if st.wheelTracked(&zero) {
		t.Fatal("no mouse asked for: the view scrolls")
	}
	st.appMouse = &herdr.TerminalMouse{Tracking: "press", SGR: true}
	if !st.wheelTracked(&zero) || st.wheelTracked(&some) || st.wheelTracked(nil) {
		t.Fatal("only a full-screen program (no scrollback) takes the wheel")
	}
	if got := hdtWheelText(*st.appMouse, -2, 5, 7, herdr.MouseMods{}); got != "\x1b[<64;5;7M\x1b[<64;5;7M" {
		t.Fatalf("up %q", got)
	}
	if got := hdtWheelText(herdr.TerminalMouse{Tracking: "press"}, 1, 1, 1, herdr.MouseMods{}); got != "\x1b[M"+string([]byte{32 + 65, 33, 33}) {
		t.Fatalf("x10 down %q", got)
	}
	if got := hdtWheelText(*st.appMouse, 50, 1, 1, herdr.MouseMods{}); len(got) != 10*len("\x1b[<65;1;1M") {
		t.Fatalf("capped %d", len(got))
	}
}

// herdr-core reports no scrollback; its alternate-screen flag stands for
// the old herdr's 0, so omp's wheel goes to omp (X: @Orz_C).
func TestHdtScrollbackFromAlt(t *testing.T) {
	if hdtScrollback(nil, false) != nil {
		t.Fatal("unknown stays unknown on the main screen")
	}
	sb := hdtScrollback(nil, true)
	if sb == nil || *sb != 0 {
		t.Fatalf("alternate screen: %v", sb)
	}
	if !herdr.WheelGoesToApp("omp", sb) || !(&hdtScreenState{appMouse: &herdr.TerminalMouse{Tracking: "press", SGR: true}}).wheelTracked(sb) {
		t.Fatal("the wheel is the full-screen app's")
	}
	n := 120
	if got := hdtScrollback(&n, true); got != &n {
		t.Fatal("a reported scrollback wins")
	}
}
