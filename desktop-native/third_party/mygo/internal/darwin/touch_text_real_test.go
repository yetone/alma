//go:build darwin && bkreal

package darwin

import (
	"testing"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo/internal/platform"
)

// A real but unordered window is enough for screen-coordinate conversion.
// It never becomes key. Read only the input context owned by this view.
func TestRealTouchText(t *testing.T) {
	done := make(chan struct{})
	supported := false
	bkMain <- func() {
		defer close(done)
		supported = sendBool(class("NSScreen"), "instancesRespondToSelector:", uintptr(sel("touchCapabilities")))
		if !supported {
			return
		}
		withPool(func() { checkTouchText(t) })
	}
	<-done
	if !supported {
		t.Skip("requires macOS 27")
	}
}

func checkTouchText(t *testing.T) {
	b := theBackend
	theBackend = New()
	defer func() { theBackend = b }()
	frame := NSRect{Origin: NSPoint{120, 280}, Size: NSSize{320, 250}}
	win := msgInitWindow(send(class("NSWindow"), "alloc"), sel("initWithContentRect:styleMask:backing:defer:"), frame, 0, nsBackingStoreBuffered, false)
	send(win, "setReleasedWhenClosed:", 0)
	defer release(win)
	view := send(send(class("MyGoSurfaceView"), "alloc"), "init")
	defer release(view)
	h := &bkHandler{}
	s := &surface{view: view, w: &window{h: h, b: theBackend, win: win}}
	theBackend.bySurface[view] = s
	send(win, "setContentView:", uintptr(view))
	if sendBool(win, "isVisible") {
		t.Error("window unexpectedly visible")
		return
	}
	if send(view, "inputContext") == 0 {
		t.Error("desktop view lost its default input context")
	}
	s.touch = newMacTouch(s)
	if s.touch == nil {
		t.Error("missing recognizer")
		return
	}
	defer s.touch.close()
	var firstRect func(id, objc.SEL, nsRange, *nsRange) cgRect
	var selected func(id, objc.SEL) nsRange
	purego.RegisterFunc(&firstRect, msgSendAddr)
	purego.RegisterFunc(&selected, msgSendAddr)
	rect := func() cgRect { return firstRect(view, sel("firstRectForCharacterRange:actualRange:"), nsRange{}, nil) }
	checkIdle := func() {
		if send(view, "inputContext") != 0 {
			t.Error("view advertises a text input context with no editable field")
		}
		if got := rect(); got != (cgRect{}) {
			t.Errorf("idle view advertises a screen caret: %+v", got)
		}
		if r := selected(view, sel("selectedRange")); r.Location != nsNotFound {
			t.Errorf("selection without a field: %+v", r)
		}
	}
	checkIdle()
	st := platform.TextInputState{Active: true, Text: "😀中", Start: 2, End: 2, Caret: platform.RectF{X: 48, Y: 187, W: 1, H: 24}}
	s.SetTextInput(st)
	if ctx := send(view, "inputContext"); ctx == 0 || send(ctx, "client") != view {
		t.Error("focused field has no active text input client")
	}
	if r := selected(view, sel("selectedRange")); r.Location != 3 || r.Length != 0 {
		t.Errorf("bad UTF-16 selection: %+v", r)
	}
	p := msgRect(win, sel("frame")).Origin
	want := cgRect{X: p.X + 48, Y: p.Y + 250 - 187 - 24, W: 1, H: 24}
	if got := rect(); got != want {
		t.Errorf("wrong screen caret: %+v, want %+v", got, want)
	}
	// A composition that follows a surrogate pair is measured in UTF-16
	// by AppKit, including when a finger placed the insertion point.
	s.setMarkedText("ni", nsRange{Location: 2}, nsRange{Location: nsNotFound})
	if r := selected(view, sel("markedRange")); r.Location != 3 || r.Length != 2 {
		t.Errorf("wrong marked range: %+v", r)
	}
	if r := selected(view, sel("selectedRange")); r.Location != 5 || r.Length != 0 {
		t.Errorf("wrong preedit selection: %+v", r)
	}
	send(view, "unmarkText")
	s.SetTextInput(platform.TextInputState{})
	checkIdle()
	s.SetTextInput(st)
	if send(view, "inputContext") == 0 || rect() != want || sendBool(view, "hasMarkedText") {
		t.Error("refocus lost the caret or carried over preedit")
	}
}
