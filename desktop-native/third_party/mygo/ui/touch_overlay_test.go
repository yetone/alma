package ui

import (
	"testing"
	"time"
)

func tapTouchLabel(t *testing.T, tt *Tester, label string) {
	t.Helper()
	x, y, err := tt.targetCenter(label)
	if err != nil {
		t.Fatal(err)
	}
	tt.TouchBegin(x, y)
	tt.TouchEnd(x, y)
}

func TestTouchDismissPopover(t *testing.T) {
	var open bool
	var clicked, picks, right int
	var preview, pressed, focused bool
	var query string
	tt := NewTester(func(c *Context) {
		Row(c).Size(360, 56).Children(func() {
			toggle := ButtonBase(c.Key("toggle")).Size(120, 56).Label("toggle")
			if toggle.Clicked() {
				open = !open
			}
			send := ButtonBase(c.Key("send")).Size(120, 56).Label("send")
			if send.Clicked() {
				clicked++
			}
			if send.RightClicked() {
				right++
			}
			if send.TouchHighlighted() {
				preview = true
			}
			if send.Pressed() {
				pressed = true
			}
			if send.Focused() {
				focused = true
			}
			PopoverBase(c.Key("menu"), toggle, &open, func(panel Element) {
				panel.Size(180, 120).ConsumeOutsideTouch()
				TextInput(c.Key("query"), &query).Size(150, 48).Label("query")
				if ButtonBase(c.Key("pick")).Size(150, 48).Label("pick").Clicked() {
					picks++
				}
			})
		})
	}, 360, 300)
	tapTouchLabel(t, tt, "toggle")
	if !open {
		t.Fatal("menu did not open")
	}
	tapTouchLabel(t, tt, "query")
	tt.Type("model")
	if query != "model" || !open {
		t.Fatalf("input inside menu failed: %q open=%t", query, open)
	}
	tapTouchLabel(t, tt, "pick")
	if picks != 1 || !open {
		t.Fatal("menu item was blocked")
	}
	tapTouchLabel(t, tt, "toggle")
	if open {
		t.Fatal("second tap on the trigger did not close the menu")
	}
	tapTouchLabel(t, tt, "toggle")
	tapTouchLabel(t, tt, "send")
	if open || clicked != 0 || right != 0 || preview || pressed || focused {
		t.Fatalf("outside tap: open=%t clicks=%d right=%d preview=%t pressed=%t focused=%t", open, clicked, right, preview, pressed, focused)
	}
	tapTouchLabel(t, tt, "send")
	if clicked != 1 {
		t.Fatal("menu kept taking taps after dismissal")
	}
	tapTouchLabel(t, tt, "toggle")
	tt.TouchBegin(180, 30)
	tt.Advance(time.Second)
	tt.TouchEnd(180, 30)
	if open || clicked != 1 || right != 0 {
		t.Error("hold outside leaked a context click")
	}
	tapTouchLabel(t, tt, "toggle")
	tt.ClickAt(180, 30)
	if open || clicked != 2 {
		t.Error("the ordinary desktop mouse lost click-through dismissal")
	}
}

func TestTouchDismissOnlyVisiblePanel(t *testing.T) {
	for _, mode := range []string{"hidden", "invisible", "ignored", "transparent", "offscreen", "unmarked", "inline"} {
		t.Run(mode, func(t *testing.T) {
			var clicks int
			tt := NewTester(func(c *Context) {
				if ButtonBase(c.Key("under")).Size(100, 60).Clicked() {
					clicks++
				}
				build := func() {
					panel := Box(c.Key("panel")).Absolute().Top(90).Left(0).Size(90, 90)
					switch mode {
					case "hidden":
						panel.Hidden(true)
					case "invisible":
						panel.Invisible()
					case "ignored":
						panel.IgnoreInput(true)
					case "transparent":
						panel.Opacity(0)
					case "offscreen":
						panel.Top(300)
					case "unmarked":
						return
					}
					panel.ConsumeOutsideTouch()
				}
				if mode == "inline" {
					build()
				} else {
					Overlay(c, build)
				}
			}, 300, 200)
			tt.TouchBegin(40, 30)
			tt.TouchEnd(40, 30)
			if clicks != 1 {
				t.Errorf("%s panel blocked a valid tap", mode)
			}
		})
	}
}

func TestTouchDismissSiblingAndNewDialog(t *testing.T) {
	var sibling, above, below int
	open := true
	tt := NewTester(func(c *Context) {
		if ButtonBase(c.Key("below")).Size(100, 60).Clicked() {
			below++
		}
		if !open {
			return
		}
		Overlay(c, func() {
			sub := ButtonBase(c.Key("sub")).Absolute().Top(0).Left(130).Size(100, 60)
			if sub.Clicked() {
				sibling++
			}
			panel := Box(c.Key("panel")).Absolute().Top(80).Left(0).Size(100, 100)
			panel.ConsumeOutsideTouch(sub, Element{})
			front := ButtonBase(c.Key("front")).Absolute().Top(0).Left(240).Size(100, 60)
			if front.Clicked() {
				above++
			}
			if panel.PressedOutside() && sub.PressedOutside() && front.PressedOutside() {
				open = false
			}
		})
	}, 360, 250)
	for _, x := range []float32{170, 290} {
		tt.TouchBegin(x, 20)
		tt.TouchEnd(x, 20)
	}
	if !open || sibling != 1 || above != 1 {
		t.Fatalf("blocked sibling or front dialog: open=%t sibling=%d above=%d", open, sibling, above)
	}
	tt.TouchBegin(20, 20)
	tt.TouchMove(20, 28)
	tt.TouchEnd(20, 20)
	if !open || below != 0 {
		t.Fatal("a swipe dismissed the panel or clicked through")
	}
	tt.TouchBegin(20, 20)
	open = false
	tt.Frame()
	tt.TouchEnd(20, 20)
	if below != 0 {
		t.Fatal("a closing panel passed a held finger to the underlying button")
	}
}

func TestTouchDismissAttachedMenu(t *testing.T) {
	open, child := true, true
	var picks, clicks int
	tt := NewTester(func(c *Context) {
		anchor := ButtonBase(c.Key("anchor")).Absolute().Left(0).Top(0).Size(100, 50)
		if ButtonBase(c.Key("under")).Absolute().Left(340).Top(0).Size(100, 50).Clicked() {
			clicks++
		}
		PopoverBase(c.Key("root"), anchor, &open, func(panel Element) {
			panel.Size(130, 100).ConsumeOutsideTouch()
			trigger := ButtonBase(c.Key("more")).Size(100, 46).Label("more")
			PopoverBase(c.Key("child"), trigger, &child, func(sub Element) {
				sub.AttachTo(trigger, AnchorTopEnd, AnchorTopStart).Size(130, 100)
				if ButtonBase(c.Key("item")).Size(100, 46).Label("child item").Clicked() {
					picks++
				}
			})
		})
	}, 480, 300)
	tapTouchLabel(t, tt, "child item")
	if !open || !child || picks != 1 {
		t.Fatal("attached submenu was treated as an outside tap")
	}
	tt.TouchBegin(360, 20)
	tt.TouchEnd(360, 20)
	if open || child || clicks != 0 {
		t.Fatalf("nested dismissal leaked: parent=%t child=%t clicked=%d", open, child, clicks)
	}
}
