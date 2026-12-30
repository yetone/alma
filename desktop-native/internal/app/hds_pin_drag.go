package app

// Pinned chats reorder by dragging: a chat, or a group by its header, goes
// above or below another one of the same computer. The order is the pins'
// own (hds_pinned.go), kept by that computer for every client.

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdsPinBlock is what moves as one: a chat's tab, or a group.
type hdsPinBlock struct {
	host, tab, group string
}

// hdsPinDrag is a pinned block pressed, and where its drag would drop it.
type hdsPinDrag struct {
	block  hdsPinBlock
	dx, dy float32
	moved  bool // past the few DIPs that start a drag
	// The block under the pointer, as of frame.
	over  hdsPinBlock
	after bool
	frame uint64
}

// hdsPinnedPlace is whether keyPrefix is one of the Pinned section's lists.
func hdsPinnedPlace(keyPrefix string) bool {
	return keyPrefix == "pn" || strings.HasPrefix(keyPrefix, "pn:")
}

// hdsPinGrab follows a press on handle, the row or header that drags block.
func (a *App) hdsPinGrab(handle ui.Element, block hdsPinBlock) {
	s := &a.hds
	dx, dy, pressed := handle.Dragged()
	if !pressed {
		return
	}
	if s.pinDrag == nil || s.pinDrag.block != block {
		s.pinDrag = &hdsPinDrag{block: block}
	}
	d := s.pinDrag
	d.dx += dx
	d.dy += dy
	d.moved = d.moved || d.dx*d.dx+d.dy*d.dy >= 16
}

// hdsPinTarget offers block, drawn in el, to the drag: a line shows on the
// side it would drop. Called in el's children.
func (a *App) hdsPinTarget(c *ui.Context, p *theme.Palette, el ui.Element, block hdsPinBlock) {
	d := a.hds.pinDrag
	if d == nil || !d.moved || d.block == block || d.block.host != block.host {
		return
	}
	_, y, over := el.PointerPosition()
	if !over {
		return
	}
	d.over, d.after, d.frame = block, y >= el.Bounds().H/2, c.Frame()
	line := ui.Box(c.Key("pin-drop")).Absolute().PassThrough().Left(0).Right(0).Height(2).Radius(1).Background(p.Primary)
	if d.after {
		line.Bottom(0)
	} else {
		line.Top(0)
	}
}

// hdsPinDragEnd drops the block as the button is let go. It comes after the
// section's rows: each has seen where the pointer is in this frame.
func (a *App) hdsPinDragEnd(c *ui.Context) {
	s := &a.hds
	d := s.pinDrag
	if d == nil || c.PointerHeld() {
		return
	}
	s.pinDrag = nil
	if !d.moved {
		return
	}
	s.dragged = time.Now()
	if d.frame != c.Frame() { // let go elsewhere
		return
	}
	groups := a.hdsTabGroups(d.block.host)
	in := func(b hdsPinBlock) func(string) bool {
		return func(tab string) bool {
			if b.group != "" {
				return groups[tab].ID == b.group
			}
			return tab == b.tab
		}
	}
	if next := hdsMovePins(a.hdsPinnedTabs(d.block.host), in(d.block), in(d.over), d.after); next != nil {
		a.hdsSetPinOrder(d.block.host, next)
	}
}

// hdsMovePins is pins with the moving ones beside the anchor's, nil when
// that changes nothing. A group shows where its first pin is.
func hdsMovePins(pins []string, moving, anchor func(tab string) bool, after bool) []string {
	var block, next []string
	for _, id := range pins {
		if moving(id) {
			block = append(block, id)
		} else {
			next = append(next, id)
		}
	}
	at := slices.IndexFunc(next, anchor)
	if at < 0 || len(block) == 0 {
		return nil
	}
	if after {
		at++
	}
	next = slices.Insert(next, at, block...)
	if slices.Equal(next, pins) {
		return nil
	}
	return next
}

// hdsSetPinOrder keeps host's pins in the order of tabs.
func (a *App) hdsSetPinOrder(host string, tabs []string) {
	st, _ := a.hdsPinStore(host)
	if st == nil {
		a.hdsSaveLocalPins(host, tabs)
		return
	}
	go func() {
		ctx, cancel := hdsPinCtx()
		defer cancel()
		if err := st.SetPins(ctx, tabs); err != nil {
			a.hdsFail("herdr.menu.pinFailed", "Couldn't change pinned chats: {{error}}", err)
		}
	}()
}
