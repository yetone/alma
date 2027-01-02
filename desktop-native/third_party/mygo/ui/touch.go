package ui

import "github.com/egoist/mygo/internal/platform"

// TouchHighlighted is for visual feedback while a finger may still tap
// this element. It neither presses the control nor captures the pointer.
// Use Clicked to perform the action once the finger has lifted.
func (e Element) TouchHighlighted() bool {
	return e.node().touchHighlighted()
}

func (n *node) touchHighlighted() bool {
	return n.hasState() && n.id != 0 && n.c.rt.touchHighlight == n.id && !n.disabled()
}

// ConsumeOutsideTouch makes an outside tap dismiss this overlay via
// PressedOutside without also activating whatever is behind the panel.
// Call it while the menu is open. Its anchor and attached popovers are
// already inside. Pass any separate panels, e.g. a sibling submenu, as
// alsoInside. Mouse presses and keyboard events are unchanged.
func (e Element) ConsumeOutsideTouch(alsoInside ...Element) Element {
	n := e.node()
	if !n.hasState() || n.c.inert {
		return e
	}
	for parent := n.parent; parent != nil; parent = parent.parent {
		if parent != n.c.overlay {
			continue
		}
		rt := n.c.rt
		p := touchPanel{panel: n}
		for _, extra := range alsoInside {
			if x := extra.node(); x.hasState() && x.c.rt == rt {
				p.inside = append(p.inside, x)
			}
		}
		rt.touchPanels = append(rt.touchPanels, p)
		break
	}
	return e
}

// Like the view's hit list, these refer only to the current frame. Drop
// them before the next build reuses the view's element arena.
type touchPanel struct {
	panel  *node
	inside []*node
}

func (rt *engine) outsideTouch(chain []uint64) uint64 {
	if len(rt.touchPanels) == 0 {
		return 0
	}
	var id uint64
	if len(chain) > 0 {
		id = chain[0]
	}
	// Walk the actual paint order. Hidden, inert, ignored and unbuilt
	// panels have no hit. A dialog above a menu still takes its taps.
	for i := len(rt.hits) - 1; i >= 0; i-- {
		s := rt.hits[i].st
		if s.id == id {
			return 0
		}
		for _, p := range rt.touchPanels {
			if p.panel.st != s || s.vw <= 0 || s.vh <= 0 || p.panel.fadedOut() {
				continue
			}
			if rt.pressedWithin(id, p.panel) {
				return 0
			}
			for _, other := range p.inside {
				if rt.pressedWithin(id, other) {
					return 0
				}
			}
			return s.id
		}
	}
	return 0
}

// A finger has no hover. Scrolling and zooming should not reveal an
// accessory or call a row's pointer-move handler.
func (rt *engine) fingerAt(x, y float32) {
	rt.pointerX, rt.pointerY, rt.pointerIn = x, y, false
	rt.setHover(nil)
}

// touchTarget follows pointerDown's hit order without changing keyboard
// focus, opening menus or starting the mouse drag a row may support.
func (rt *engine) touchTarget(x, y float32) platform.TouchTarget {
	if rt.buttonHeld || rt.pressed != nil || rt.drag != nil || rt.downing != 0 {
		return platform.TouchTarget{Busy: true}
	}
	chain := rt.hitChain(x, y)
	if panel := rt.outsideTouch(chain); panel != 0 {
		return platform.TouchTarget{Dismiss: panel}
	}
	for _, id := range chain {
		s := rt.states[id]
		if s == nil || !s.barsShown || s.hideScrollbars || s.flags&(flagScrollX|flagScrollY) == 0 {
			continue
		}
		lx, ly := s.local(x, y)
		g := scrollBars(Rect{s.x, s.y, s.w, s.h}, s.barInset, float32(s.contentW), float32(s.contentH), float32(s.scrollX), float32(s.scrollY), s.flags, s.barWidth, s.rtl, s.barStart, s.barGutter)
		if g.vertical && g.v.Contains(lx+s.x, ly+s.y) || g.horizontal && g.h.Contains(lx+s.x, ly+s.y) {
			return platform.TouchTarget{ID: id, Handle: true}
		}
	}
	for _, id := range chain {
		s := rt.states[id]
		if s == nil || s.flags&interactive == 0 && s.input == nil {
			continue
		}
		t := platform.TouchTarget{ID: id, Disabled: s.flags&flagDisabled != 0}
		if !t.Disabled {
			t.Text = s.flags&(flagEditable|flagSelectable) != 0 || s.selectThrough
			t.Window = s.flags&interactive == flagDragWindow
			t.Handle = s.role == RoleSlider || s.dragRec != nil
			switch s.cursor - 1 {
			case CursorResizeEW, CursorResizeNS, CursorResizeNWSE, CursorResizeNESW,
				CursorResizeN, CursorResizeE, CursorResizeS, CursorResizeW,
				CursorResizeColumn, CursorResizeRow, CursorGrabbing, CursorGrab:
				t.Handle = true
			}
		}
		return t
	}
	return platform.TouchTarget{}
}

// cancelTouchDrag clears capture without sending a click or dropping a
// value. In particular the originating control may no longer be visible.
func (rt *engine) cancelTouchDrag() {
	rt.buttonHeld = false
	rt.scrollDrag = scrollDrag{}
	rt.barHold = barHold{}
	rt.selection.dragging = false
	rt.through = 0
	rt.dragCancel()
	rt.dragEnd()
	if p := rt.pressed; p != nil {
		if p.editor != nil {
			p.editor.release()
		}
		if p.input != nil {
			rt.deliver(p, InputEvent{Kind: InputPointerUp, Button: rt.pressButton, Mods: rt.mods, Clicks: rt.pressClicks})
		}
		p.pressed = false
		rt.pressed = nil
	}
	rt.requestFrame()
}
