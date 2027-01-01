package app

// Coordinates on disk are in canvas points. The viewport belongs to the
// dialog, so panning and zooming don't dirty the squad or enter undo history.
import (
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type lgGraphCanvas struct {
	w, h, zoom, ox, oy float32
	drag               *lgGraphDrag
	horizontal         bool
}

type lgGraphDrag struct {
	id                   string // empty pans the canvas
	port                 int    // -1 input, 0 move, 1 output
	x, y, startX, startY float32
	moved                bool
}

func (v *lgGraphCanvas) fit(graph api.LegionGraph) {
	v.drag = nil
	v.zoom, v.ox, v.oy = 1, 0, 0
	if len(graph.Nodes) == 0 || v.w <= 0 || v.h <= 0 {
		return
	}
	left, top := graph.Nodes[0].X, graph.Nodes[0].Y
	right, bottom := left, top
	for _, n := range graph.Nodes {
		left, top = min(left, n.X), min(top, n.Y)
		right, bottom = max(right, n.X+lgGraphW), max(bottom, n.Y+lgGraphH)
	}
	v.zoom = min(1, max(v.w-52, 1)/(right-left), max(v.h-64, 1)/(bottom-top))
	v.ox, v.oy = (v.w-(right+left)*v.zoom)/2, (v.h-(bottom+top)*v.zoom)/2
}

// A new card can push the canvas away from the rest of a small graph.
// Frame the whole group after adding or removing a node, but preserve a
// close-up of a large graph or the user's deliberate zoom-in.
func (v *lgGraphCanvas) reframe(graph api.LegionGraph) {
	if v.zoom > 1 || v.w <= 0 || v.h <= 0 {
		return
	}
	next := *v
	next.fit(graph)
	if next.zoom >= .55 {
		*v = next
	}
}

func (v *lgGraphCanvas) scaleAt(x, y, factor float32) {
	if factor <= 0 || v.zoom <= 0 {
		return
	}
	next := min(2, max(min(.1, v.zoom), v.zoom*factor))
	r := next / v.zoom
	v.ox, v.oy, v.zoom = x+(v.ox-x)*r, y+(v.oy-y)*r, next
}

func (v *lgGraphCanvas) rect(n api.LegionGraphNode) ui.Rect {
	return ui.Rect{X: n.X*v.zoom + v.ox, Y: n.Y*v.zoom + v.oy, W: lgGraphW * v.zoom, H: lgGraphH * v.zoom}
}

// Keep top and bottom ports for ordinary layouts, including wide vertical
// trees. Switch only if every dependency has space to go right and at least
// one joins overlapping rows or comes from below.
func lgGraphSidePorts(edges []api.LegionGraphEdge, pos map[string]ui.Rect) bool {
	sideways := false
	for _, e := range edges {
		from, hasFrom := pos[e.From]
		to, hasTo := pos[e.To]
		dx, dy := to.X-from.X, to.Y-from.Y
		if !hasFrom || !hasTo || dx < lgGraphW+20 {
			return false
		}
		if dy < lgGraphH && abs32f(dy) < dx {
			sideways = true
		}
	}
	return sideways
}

func (v *lgGraphCanvas) arrowRects(graph api.LegionGraph) map[string]ui.Rect {
	pos := make(map[string]ui.Rect, len(graph.Nodes))
	// Choose ports in saved coordinates, independent of zoom and pan. Keep
	// them in place until the pointer is released.
	if v.drag == nil {
		for _, n := range graph.Nodes {
			pos[n.ID] = ui.Rect{X: n.X, Y: n.Y}
		}
		v.horizontal = lgGraphSidePorts(graph.Edges, pos)
	}
	// The router works top to bottom. Swap only its axes for side ports.
	for _, n := range graph.Nodes {
		r := v.rect(n)
		if v.horizontal {
			r = ui.Rect{X: r.Y, Y: r.X, W: r.H, H: r.W}
		}
		pos[n.ID] = r
	}
	return pos
}

func (v *lgGraphCanvas) port(r ui.Rect, out bool) (float32, float32) {
	if v.horizontal {
		if out {
			r.X += r.W
		}
		return r.X, r.Y + r.H/2
	}
	if out {
		r.Y += r.H
	}
	return r.X + r.W/2, r.Y
}

// Selecting in the inspector brings a distant node back into view. Keep
// the rest of the layout still for nodes already visible in the viewport.
func (v *lgGraphCanvas) reveal(n api.LegionGraphNode) {
	if v.w <= 0 || v.h <= 0 {
		return
	}
	r := v.rect(n)
	if v.zoom >= .55 && r.X >= 8 && r.Y >= 12 && r.X+r.W <= v.w-8 && r.Y+r.H <= v.h-12 {
		return
	}
	if v.zoom >= .55 && r.W+32 <= v.w && r.H+40 <= v.h {
		v.ox += max(16, min(r.X, v.w-16-r.W)) - r.X
		v.oy += max(20, min(r.Y, v.h-20-r.H)) - r.Y
		return
	}
	v.zoom = max(.85, v.zoom)
	v.ox = v.w/2 - (n.X+lgGraphW/2)*v.zoom
	v.oy = v.h/2 - (n.Y+lgGraphH/2)*v.zoom
}

// User-visible ports are small; their grab area is larger. Prefer the
// selected card when two cards overlap, matching their paint order.
func (g *lgGraphEditor) hit(x, y float32) (string, int) {
	v := &g.canvas
	radius := min(12, lgGraphH*v.zoom*.33)
	for pass := 0; pass < 2; pass++ {
		for i := len(g.graph.Nodes) - 1; i >= 0; i-- {
			n := g.graph.Nodes[i]
			if (n.ID == g.selected) != (pass == 0) {
				continue
			}
			r := v.rect(n)
			for _, port := range []int{-1, 1} {
				px, py := v.port(r, port > 0)
				if abs32f(x-px) <= radius && abs32f(y-py) <= radius {
					return n.ID, port
				}
			}
			if x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
				return n.ID, 0
			}
		}
	}
	return "", 0
}

// HandleInput owns the press through release, including when the pointer
// leaves the window. Commit a dragged connection only over another card;
// following the pointer without a target never changes dependencies.
func (g *lgGraphEditor) canvasInput(ev ui.InputEvent) bool {
	v := &g.canvas
	x, y := ev.X, ev.Y
	switch ev.Kind {
	case ui.InputZoom:
		if v.drag == nil {
			v.scaleAt(x, y, ev.Scale)
		}
		return true
	case ui.InputScroll:
		if v.drag == nil {
			if ev.Precise && ev.Mods&ui.Ctrl == 0 {
				v.ox -= ev.DX
				v.oy -= ev.DY
			} else {
				v.scaleAt(x, y, float32(math.Exp(float64(max(-.35, min(.35, -ev.DY*.003))))))
			}
		}
		return true
	case ui.InputPointerDown:
		if ev.Button != 0 && ev.Button != 2 {
			return false
		}
		d := &lgGraphDrag{x: x, y: y, startX: v.ox, startY: v.oy}
		if ev.Button == 0 && len(g.waves) == 0 {
			d.id, d.port = g.hit(x, y)
			if n := g.node(d.id); n != nil {
				g.selected, g.typing, g.err = n.ID, "", ""
				d.startX, d.startY = n.X, n.Y
			}
		}
		v.drag = d
		return true
	case ui.InputPointerMove, ui.InputPointerUp:
		d := v.drag
		if d == nil {
			return false
		}
		dx, dy := x-d.x, y-d.y
		if !d.moved && dx*dx+dy*dy >= 9 {
			d.moved = true
			if d.id != "" && d.port == 0 {
				g.remember("")
			}
		}
		if d.moved {
			switch {
			case d.id == "":
				v.ox, v.oy = d.startX+dx, d.startY+dy
			case d.port == 0:
				if n := g.node(d.id); n != nil {
					n.X = min(lgGraphBound, max(-lgGraphBound, d.startX+dx/v.zoom))
					n.Y = min(lgGraphBound, max(-lgGraphBound, d.startY+dy/v.zoom))
				}
			case ev.Kind == ui.InputPointerUp && x >= 0 && y >= 0 && x <= v.w && y <= v.h:
				if id, _ := g.hit(x, y); id != "" {
					from, to := d.id, id
					if d.port < 0 {
						from, to = to, from
					}
					g.connect(from, to)
					if g.err == "" {
						g.selected = to
					}
				}
			}
		}
		if ev.Kind == ui.InputPointerUp {
			if !d.moved && d.id != "" {
				g.selectNode(d.id)
			}
			v.drag = nil
		}
		return true
	case ui.InputKeyDown, ui.InputCommand:
		if v.drag != nil || len(g.waves) != 0 || ev.Repeat {
			return false
		}
		switch {
		case ev.Kind == ui.InputCommand && ev.Text == "undo", ev.Key == ui.KeyZ && (ev.Mods == ui.Cmd || ev.Mods == ui.Ctrl):
			g.undo()
			return true
		case ev.Mods == 0 && (ev.Key == ui.KeyDelete || ev.Key == ui.KeyBackspace):
			g.remove(g.selected)
			return true
		}
	}
	return false
}

// A dependency can skip levels. A direct curve down a column would hide
// behind intermediate cards and look identical to the shorter dependencies.
// Use the central gap if clear, otherwise pass on the nearer outside edge.
func lgGraphLane(from, to ui.Rect, positions map[string]ui.Rect) (float32, bool) {
	start, end := from.Y+from.H, to.Y
	// Allow room for one intervening card and a gap on either side.
	// With swapped axes the card is tall and the gaps are still small.
	if end-start < from.H+min(from.W, from.H)/2 {
		return 0, false
	}
	x0, x1 := from.X+from.W/2, to.X+to.W/2
	mid := (x0 + x1) / 2
	left, right := mid, mid
	blocked, center := false, false
	above := 0
	pad := from.W / 12
	for _, r := range positions {
		if r.Y < from.Y {
			above++
		}
		if r.Y < start+pad || r.Y+r.H > end-pad {
			continue
		}
		a, b := r.X-pad, r.X+r.W+pad
		blocked = blocked || a < max(x0, x1) && b > min(x0, x1)
		center = center || a < mid && b > mid
		left, right = min(left, a), max(right, b)
	}
	if !center {
		return mid, blocked
	}
	// In a single column alternate sides to separate successive skips.
	delta := (mid - left) - (right - mid)
	if delta < -1 || abs32f(delta) <= 1 && above%2 == 1 {
		return left, true
	}
	return right, true
}

// lgGraphArrow leaves the output pointing down and enters the input from
// above, even for an edge routed beside two nodes in the same row.
func lgGraphArrow(pt *ui.Painter, bounds, from, to ui.Rect, zoom float32, ink ui.Color, positions map[string]ui.Rect, pending bool) {
	x0, y0 := bounds.X+from.X+from.W/2, bounds.Y+from.Y+from.H
	x1, y1 := bounds.X+to.X+to.W/2, bounds.Y+to.Y
	k := min(1.5, zoom)
	y1 -= 7 * k
	var line ui.Path
	line.MoveTo(x0, y0)
	if lane, bypass := lgGraphLane(from, to, positions); bypass {
		lane += bounds.X
		d := min(44*k, (y1-y0)*.45)
		line.CubeTo(x0, y0+.8*d, lane, y0+.2*d, lane, y0+d).
			LineTo(lane, y1-d).CubeTo(lane, y1-.2*d, x1, y1-.8*d, x1, y1)
	} else if y1-y0 >= 12*k || pending {
		d := max(12*k, (y1-y0)*.55)
		line.CubeTo(x0, y0+d, x1, y1-d, x1, y1)
	} else {
		// Turn in the gap if it is wide enough, otherwise around the cards.
		d := 20 * k
		mid := (x0 + x1) / 2
		if abs32f(x1-x0) < (from.W+to.W)/2+12*k {
			mid = max(x0+from.W/2, x1+to.W/2) + d
		}
		line.CubeTo(x0, y0+2*d, mid, y0+2*d, mid, y0+d).
			LineTo(mid, y1-d).CubeTo(mid, y1-2*d, x1, y1-2*d, x1, y1)
	}
	if pending {
		line.Dash(0, 4, 3)
	}
	pt.StrokePath(&line, max(.8, 1.45*k), ink)
	if k > .22 {
		var head ui.Path
		head.MoveTo(x1-3.6*k, y1-4*k).LineTo(x1, y1).LineTo(x1+3.6*k, y1-4*k)
		pt.StrokePath(&head, max(1, 1.65*k), ink)
	}
}

func (g *lgGraphEditor) canvasView(c *ui.Context, p *theme.Palette, states map[string]string) {
	v := &g.canvas
	box := ui.Box(c.Key("graph-canvas")).Grow(1).MinWidth(0).MinHeight(0).FillWidth().Clip().Focusable().Label(lgFormation("graph"))
	r := box.LayoutBounds()
	if r.W <= 0 || r.H <= 0 {
		c.AnimationFrame()
		return
	}
	if v.w != r.W || v.h != r.H {
		v.w, v.h = r.W, r.H
		v.fit(g.graph)
	}
	pos := v.arrowRects(g.graph)
	box.HandleInput(g.canvasInput)
	x, y, over := box.PointerPosition()
	hover, port := "", 0
	if over && states == nil {
		hover, port = g.hit(x, y)
	}
	drag := v.drag
	switch {
	case drag != nil && drag.port != 0, port != 0:
		box.Cursor(ui.CursorCrosshair)
	case drag != nil:
		box.Cursor(ui.CursorGrabbing)
	default:
		box.Cursor(ui.CursorGrab)
	}
	// The free end of a drag uses the same axes as the cards in arrowRects.
	if v.horizontal {
		x, y = y, x
	}
	box.Draw(func(pt *ui.Painter, bounds ui.Rect) {
		pt.Clip(bounds, 0, func() {
			// A faint point grid moves with the canvas.
			gap := max(17, 22*v.zoom)
			ox, oy := float32(math.Mod(float64(v.ox), float64(gap))), float32(math.Mod(float64(v.oy), float64(gap)))
			for xx := ox; xx < bounds.W; xx += gap {
				for yy := oy; yy < bounds.H; yy += gap {
					pt.FillCircle(bounds.X+xx, bounds.Y+yy, .82, p.Foreground.Alpha(.13))
				}
			}
			drawEdges := func() {
				for _, e := range g.graph.Edges {
					from, hasFrom := pos[e.From]
					to, hasTo := pos[e.To]
					if !hasFrom || !hasTo {
						continue
					}
					ink := p.Foreground.Alpha(.32)
					if states[e.From] == "approved" || (states == nil && (e.From == g.selected || e.To == g.selected)) {
						ink = p.Foreground.Alpha(.72)
					}
					lgGraphArrow(pt, bounds, from, to, v.zoom, ink, pos, false)
				}
				if drag != nil && drag.port != 0 {
					from, to := pos[drag.id], ui.Rect{X: x, Y: y}
					var obstacles map[string]ui.Rect
					if hover != "" && hover != drag.id {
						to = pos[hover]
						if v.horizontal {
							obstacles = pos
						}
					}
					if drag.port < 0 {
						from, to = to, from
					}
					lgGraphArrow(pt, bounds, from, to, v.zoom, p.Primary, obstacles, true)
				}
			}
			if v.horizontal {
				pt.Transform(ui.Scaling(1, -1).Then(ui.Rotation(90)), bounds.X, bounds.Y, drawEdges)
			} else {
				drawEdges()
			}
		})
	})
	box.Children(func() {
		// Draw the active card last, including when dragged across a sibling.
		for pass := 0; pass < 2; pass++ {
			for i, n := range g.graph.Nodes {
				if (n.ID == g.selected) != (pass == 1) {
					continue
				}
				node := v.rect(n)
				if node.X+node.W < -10 || node.Y+node.H < -10 || node.X > v.w+10 || node.Y > v.h+10 {
					continue
				}
				g.canvasNode(c, p, i, n, node, hover == n.ID, states[n.ID])
			}
		}
		if len(g.graph.Nodes) == 0 {
			ui.Text(c, i18n.T("legion.graph.empty", "Add a node to begin.")).AlignSelf(ui.Center).TextAlign(ui.Center).
				FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).Margin(r.H/2-12, 0, 0, 0)
		}
	})
}

func (g *lgGraphEditor) canvasNode(c *ui.Context, p *theme.Palette, i int, n api.LegionGraphNode, rect ui.Rect, hover bool, state string) {
	z := g.canvas.zoom
	active := n.ID == g.selected && state == "" || state == "running"
	ink, bg, edge := p.Foreground, p.Card, p.Border
	if active {
		edge, bg = p.Primary, p.Card.Mix(p.Foreground, .04)
	} else if hover || state == "approved" {
		edge = p.Foreground.Alpha(.58)
	}
	if state == "blocked" {
		ink = p.MutedForeground
	}
	name := strings.TrimSpace(n.Title)
	if name == "" {
		name = n.ID
	}
	u := lgGraphUnit(g.squad, n.UnitID)
	member := n.UnitID
	if u != nil {
		agent := u.Agent
		if n.Agent != "" {
			agent = n.Agent
		}
		member = lgCallsign(u.Callsign) + " · " + lgAgent(agent)
	} else {
		edge = p.Destructive
	}
	tile := ui.Column(c.Key("node-"+n.ID)).Absolute().Left(rect.X).Top(rect.Y).Size(rect.W, rect.H).
		Radius(lgCardR*z).Background(bg).Border(1, edge).PassThrough().Label(name)
	if active {
		tile.Shadow(0, 0, 0, 2, p.Foreground.Alpha(.10))
	}
	tile.Children(func() {
		if z >= .32 {
			ui.Row(c).FillWidth().FillHeight().Padding(0, 12*z).Gap(9 * z).AlignItems(ui.Center).Children(func() {
				fg, fill := ink, p.Foreground.Alpha(.065)
				if active || state == "approved" {
					fg, fill = p.PrimaryForeground, p.Primary
				}
				ui.Row(c).Size(24*z, 24*z).Radius(7 * z).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Background(fill).Children(func() {
					if state == "approved" {
						ui.Icon(c, bdICheck).Size(13*z, 13*z).TextColor(fg)
					} else {
						ui.Text(c, strconv.Itoa(i+1)).FontSize(11 * z).FontWeight(600).TextColor(fg).FontFeatures("tnum")
					}
				})
				ui.Column(c).Grow(1).MinWidth(0).Shrink(1).Gap(3 * z).Children(func() {
					ui.Text(c, name).FontSize(13 * z).LineHeight(1.25).FontWeight(600).TextColor(ink).SingleLine().Ellipsis("…")
					ui.Text(c, member).FontSize(11.5 * z).LineHeight(1.25).TextColor(p.MutedForeground).SingleLine().Ellipsis("…")
				})
			})
		}
		if state != "" {
			return
		}
		for _, out := range []bool{false, true} {
			// Input rings are hollow; output ports are solid.
			a := min(1.45, z)
			radius := 4.5 * a
			if hover {
				radius = 6 * a
			}
			left, top := g.canvas.port(ui.Rect{W: rect.W, H: rect.H}, out)
			fg := p.Card
			if out {
				fg = p.Primary
			}
			ui.Box(c.Key(out)).Absolute().Left(left-radius-1).Top(top-radius-1).Size(2*radius, 2*radius).
				Radius(radius).Background(fg).Border(max(1, 1.4*a), p.Primary)
		}
	})
}
