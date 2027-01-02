package ui

import (
	"testing"
	"time"
)

func TestTouchButtonFeedback(t *testing.T) {
	var highlight, pressed, hovered bool
	var clicks, right int
	tt := NewTester(func(c *Context) {
		button := ButtonBase(c.Key("approve")).Size(120, 80)
		highlight = button.TouchHighlighted()
		pressed = button.Pressed()
		hovered = button.Hovered()
		if button.Clicked() {
			clicks++
		}
		if button.RightClicked() {
			right++
		}
	}, 200, 160)
	tt.TouchBegin(30, 40)
	tt.TouchMove(32, 42)
	if !highlight || pressed || hovered || clicks+right != 0 {
		t.Fatalf("pending tap: highlight=%t pressed=%t hovered=%t actions=%d", highlight, pressed, hovered, clicks+right)
	}
	tt.TouchMove(30, 32)
	if highlight || pressed || hovered {
		t.Fatal("swipe kept the button highlighted, pressed or hovered")
	}
	tt.TouchEnd(30, 32)
	tt.TouchBegin(30, 40)
	tt.TouchCancel()
	if highlight || clicks+right != 0 {
		t.Fatal("swipe or cancellation activated the button")
	}
	tt.TouchBegin(30, 40)
	tt.TouchEnd(30, 40)
	if clicks != 1 || right != 0 || pressed || hovered || highlight {
		t.Fatalf("tap: %d clicks, %d context actions, pressed=%t hovered=%t highlight=%t", clicks, right, pressed, hovered, highlight)
	}
	tt.TouchBegin(30, 40)
	tt.Advance(500 * time.Millisecond)
	tt.TouchEnd(30, 40)
	if clicks != 1 || right != 1 {
		t.Fatal("hold did not trigger exactly one context action")
	}
	tt.Press(30, 40)
	if !pressed || !hovered || highlight {
		t.Error("mouse press did not retain normal feedback")
	}
	tt.Release(30, 40)
	if clicks != 2 || !hovered {
		t.Fatal("mouse click or hover broken after touch")
	}
	tt.Key(0, KeySpace)
	if clicks != 3 {
		t.Fatal("keyboard activation broken after touch")
	}
}

func TestTouchReplacedAndAdjacentButton(t *testing.T) {
	var clicks, version int
	tt := NewTester(func(c *Context) {
		Row(c).Size(200, 60).Children(func() {
			for i := range 2 {
				if ButtonBase(c.Key(2*version+i)).Size(100, 60).Clicked() {
					clicks++
				}
			}
		})
	}, 420, 200)
	tt.SetZoom(2)
	tt.TouchBegin(198, 40)
	tt.TouchEnd(201, 40) // small jitter into the nearby button
	tt.TouchBegin(80, 40)
	version++
	tt.Frame()
	tt.TouchEnd(80, 40)
	if clicks != 0 {
		t.Fatal("a different button took a stale press")
	}
	tt.TouchBegin(198, 40)
	tt.TouchEnd(196, 40)
	if clicks != 1 {
		t.Fatal("zoomed target missed the tap")
	}
}

func TestTouchResizeHandle(t *testing.T) {
	var dragged float32
	var clicked, held bool
	tt := NewTester(func(c *Context) {
		handle := Box(c.Key("splitter")).Size(100, 80).Cursor(CursorResizeColumn)
		if dx, _, ok := handle.Dragged(); ok {
			dragged += dx
		}
		if handle.Clicked() {
			clicked = true
		}
		held = handle.Pressed()
	}, 200, 100)
	tt.TouchBegin(10, 40)
	tt.TouchMove(25, 40)
	if dragged != 15 || !held {
		t.Fatalf("grip moved %g, held=%t", dragged, held)
	}
	tt.TouchCancel()
	tt.TouchEnd(25, 40)
	if held || clicked || tt.rt.buttonHeld || tt.rt.pressed != nil {
		t.Fatal("capture or click survived cancellation")
	}
	tt.TouchBegin(10, 40)
	tt.TouchMove(40, 40)
	tt.TouchEnd(10, 40)
	if held || clicked {
		t.Fatal("drag back onto a splitter caused a click")
	}
}

func TestTouchListFling(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		tt, side, chat := gestureFixture(t)
		tt.SetPreferences(Preferences{ReduceMotion: reduce})
		start, other := chat.Offset(), side.Offset()
		tt.TouchBegin(210, 220)
		tt.Advance(10 * time.Millisecond)
		tt.TouchMove(210, 200)
		tt.Advance(10 * time.Millisecond)
		tt.TouchMove(199, 180)
		tt.Advance(10 * time.Millisecond)
		tt.TouchEnd(199, 160)
		lifted := chat.Offset()
		if lifted != start+60 || side.Offset() != other {
			t.Fatalf("gesture crossed lists: chat %.1f -> %.1f, sidebar %.1f -> %.1f", start, lifted, other, side.Offset())
		}
		tt.Advance(100 * time.Millisecond)
		stopped := chat.Offset()
		if (reduce && stopped != lifted) || (!reduce && stopped <= lifted) || side.Offset() != other {
			t.Fatalf("reduce motion=%t: chat %.1f -> %.1f, sidebar %.1f -> %.1f", reduce, lifted, stopped, other, side.Offset())
		}
		tt.TouchBegin(100, 120)
		tt.TouchEnd(100, 120)
		tt.Advance(time.Second)
		if chat.Offset() != stopped || side.Offset() != other {
			t.Error("touch did not brake coasting")
		}
		tt.TouchBegin(100, 120)
		tt.TouchEnd(100, 100)
		if side.Offset() != other+20 || chat.Offset() != stopped {
			t.Error("new gesture stayed latched to the old list")
		}
	}
}

func TestTouchCannotStealMouseCapture(t *testing.T) {
	var clicks [2]int
	tt := NewTester(func(c *Context) {
		Row(c).Size(200, 60).Children(func() {
			for i := range 2 {
				if ButtonBase(c.Key(i)).Size(100, 60).Clicked() {
					clicks[i]++
				}
			}
		})
	}, 200, 60)
	tt.Press(50, 20)
	tt.TouchBegin(150, 20)
	tt.TouchEnd(150, 20)
	tt.Release(50, 20)
	if clicks != [2]int{1, 0} {
		t.Fatalf("touch stole the mouse press: %v", clicks)
	}
	tt.TouchBegin(150, 20)
	tt.Press(50, 20)
	tt.TouchEnd(150, 20)
	tt.Release(50, 20)
	if clicks != [2]int{2, 0} {
		t.Fatalf("mouse did not cancel the tap: %v", clicks)
	}
}

func TestTouchScrollingFromDraggableRows(t *testing.T) {
	var list ListState
	var clicked, pressed, dragged bool
	tt := NewTester(func(c *Context) {
		List(c.Key("threads"), &list, 50, func(i int) {
			row := ButtonBase(c.Key(i)).Drag(i).Height(48).FillWidth()
			if row.Pressed() {
				pressed = true
			}
			if row.Clicked() {
				clicked = true
			}
			if _, _, ok := row.Dragged(); ok {
				dragged = true
			}
		}).Size(200, 240)
	}, 200, 240)
	tt.TouchBegin(40, 155)
	tt.TouchMove(40, 100)
	tt.TouchEnd(40, 95)
	if tt.rt.drag != nil || dragged || pressed || clicked || list.Offset() != 60 {
		t.Fatalf("row swipe: offset %.1f, pressed %v dragged %v clicked %v", list.Offset(), pressed, dragged, clicked)
	}
}

func TestTouchTextFocusAndComposition(t *testing.T) {
	var text string
	tt := NewTester(func(c *Context) {
		Column(c).Size(300, 200).Children(func() {
			TextArea(c.Key("composer"), &text).Size(300, 100)
			ButtonBase(c.Key("outside")).Size(300, 80)
		})
	}, 300, 200)
	tt.TouchBegin(40, 40)
	tt.TouchMove(40, 20)
	tt.TouchEnd(40, 20)
	if active, _ := tt.TextInputActive(); active {
		t.Fatal("a swipe activated the keyboard")
	}
	tt.TouchBegin(40, 40)
	if active, _ := tt.TextInputActive(); active {
		t.Fatal("a pending tap activated the keyboard")
	}
	tt.TouchEnd(40, 40)
	caret, ok := tt.TextCaret()
	if !ok || caret.H <= 0 || caret.Y < 0 || caret.Y+caret.H > 100 {
		t.Fatalf("missing composer caret: %+v active=%t", caret, ok)
	}
	tt.Compose("nihao", 5)
	if text != "" {
		t.Fatalf("committed preedit %q", text)
	}
	tt.Type("你好😀")
	if text != "你好😀" {
		t.Fatalf("committed %q", text)
	}
	tt.TouchBegin(40, 145)
	tt.TouchEnd(40, 145)
	if active, _ := tt.TextInputActive(); active {
		t.Fatal("focus outside the composer left a text client active")
	}
	tt.TouchBegin(40, 40)
	tt.TouchEnd(40, 40)
	if active, noIME := tt.TextInputActive(); !active || noIME {
		t.Fatal("the composer lost its IME after refocus")
	}
}
