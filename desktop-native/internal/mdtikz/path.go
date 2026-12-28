package mdtikz

import (
	"math"
	"strings"
	"unicode"
)

type pathState struct {
	ctx          *ctx
	args         string
	i            int
	st           style
	cur, start   [2]float64
	haveCur      bool
	segs         []seg
	pending      byte
	ctrl1, ctrl2 [2]float64
}

func (c *ctx) path(cmd, args string) bool {
	st := c.style
	switch cmd {
	case "draw":
		st.draw = true
	case "fill":
		st.fill = true
	case "filldraw":
		st.draw, st.fill = true, true
	case "shade", "shadedraw":
		st.fill = true
		if cmd == "shadedraw" {
			st.draw = true
		}
	case "clip", "useasboundingbox", "pattern":
		return false
	}
	if strings.HasPrefix(args, "[") {
		if opts, next, ok := group(args, 0, '[', ']'); ok {
			applyStyle(&st, opts, c.colors)
			args = strings.TrimSpace(args[next:])
		}
	}
	p := &pathState{ctx: c, args: args, st: st}
	return p.run() && p.finish()
}

func (p *pathState) run() bool {
	for p.i < len(p.args) {
		p.ctx.work++
		if p.ctx.work > 20000 {
			return false
		}
		p.skipSpace()
		if p.i >= len(p.args) {
			break
		}
		if p.args[p.i] == '[' {
			if !p.bracket() {
				return false
			}
			continue
		}
		if handled, ok := p.coord(); handled {
			if !ok {
				return false
			}
			continue
		}
		switch {
		case strings.HasPrefix(p.args[p.i:], "--"):
			if !p.dash() {
				return false
			}
		case strings.HasPrefix(p.args[p.i:], "-|"), strings.HasPrefix(p.args[p.i:], "|-"):
			if !p.hv() {
				return false
			}
		case strings.HasPrefix(p.args[p.i:], ".."):
			if !p.curve() {
				return false
			}
		case p.args[p.i] == '\\':
			return false
		case unicode.IsLetter(rune(p.args[p.i])):
			if !p.word() {
				return false
			}
		default:
			p.i++
		}
	}
	if p.pending != 0 {
		return false
	}
	return true
}

func (p *pathState) skipSpace() {
	p.i = skipSpaces(p.args, p.i)
}

func (p *pathState) add(op byte, pts ...[2]float64) {
	var s seg
	s.op = op
	for k, pt := range pts {
		if k < 3 {
			s.pts[k] = pt
		}
	}
	p.segs = append(p.segs, s)
}

func (p *pathState) readWord() string {
	p.skipSpace()
	start := p.i
	for p.i < len(p.args) && unicode.IsLetter(rune(p.args[p.i])) {
		p.i++
	}
	return p.args[start:p.i]
}

func (p *pathState) bracket() bool {
	opts, next, ok := group(p.args, p.i, '[', ']')
	if !ok {
		return false
	}
	if p.pending == 't' && pathGeometryOpts(opts) {
		return false
	}
	applyStyle(&p.st, opts, p.ctx.colors)
	p.i = next
	return true
}

func (p *pathState) coord() (handled, ok bool) {
	rel, relUpdate := false, false
	j := p.i
	if strings.HasPrefix(p.args[p.i:], "++") {
		rel, relUpdate, j = true, true, p.i+2
	} else if p.args[p.i] == '+' && p.i+1 < len(p.args) && p.args[p.i+1] == '(' {
		rel, j = true, p.i+1
	}
	if j >= len(p.args) || p.args[j] != '(' {
		return false, true
	}
	inner, next, ok := group(p.args, j, '(', ')')
	if !ok {
		return true, false
	}
	if rel {
		inner = "+" + inner
	}
	pt, ok := parseCoord(p.ctx, inner, p.cur)
	if !ok {
		return true, false
	}
	p.i = next
	if p.pending == 0 {
		p.cur, p.start, p.haveCur = pt, pt, true
		p.add('M', pt)
		return true, true
	}
	switch p.pending {
	case '-':
		p.add('L', pt)
		p.cur = pt
	case 'h':
		p.add('L', [2]float64{pt[0], p.cur[1]})
		p.add('L', pt)
		p.cur = pt
	case 'v':
		p.add('L', [2]float64{p.cur[0], pt[1]})
		p.add('L', pt)
		p.cur = pt
	case 'r':
		p.add('M', p.cur)
		p.add('L', [2]float64{pt[0], p.cur[1]})
		p.add('L', pt)
		p.add('L', [2]float64{p.cur[0], pt[1]})
		p.add('Z')
		p.cur = pt
	case 'c':
		p.add('C', p.ctrl1, p.ctrl2, pt)
		p.cur = pt
	case 't':
		p.add('L', pt)
		p.cur = pt
	}
	p.pending = 0
	if relUpdate {
		p.cur = pt
	}
	return true, true
}

func (p *pathState) dash() bool {
	if !p.haveCur {
		return false
	}
	p.i += 2
	p.skipSpace()
	if strings.HasPrefix(p.args[p.i:], "cycle") {
		p.i += 5
		p.add('Z')
		p.cur = p.start
	} else {
		p.pending = '-'
	}
	return true
}

func (p *pathState) hv() bool {
	if !p.haveCur {
		return false
	}
	if p.args[p.i] == '-' {
		p.pending = 'h'
	} else {
		p.pending = 'v'
	}
	p.i += 2
	return true
}

func (p *pathState) curve() bool {
	p.i += 2
	p.skipSpace()
	if !strings.HasPrefix(p.args[p.i:], "controls") {
		return false
	}
	p.i += len("controls")
	p.skipSpace()
	c1, ok := p.groupCoord()
	if !ok {
		return false
	}
	p.skipSpace()
	c2 := c1
	if strings.HasPrefix(p.args[p.i:], "and") {
		p.i += 3
		p.skipSpace()
		c2, ok = p.groupCoord()
		if !ok {
			return false
		}
	}
	p.skipSpace()
	if !strings.HasPrefix(p.args[p.i:], "..") {
		return false
	}
	p.i += 2
	p.ctrl1, p.ctrl2, p.pending = c1, c2, 'c'
	return true
}

func (p *pathState) groupCoord() ([2]float64, bool) {
	if p.i >= len(p.args) || p.args[p.i] != '(' {
		return [2]float64{}, false
	}
	inner, next, ok := group(p.args, p.i, '(', ')')
	if !ok {
		return [2]float64{}, false
	}
	pt, ok := parseCoord(p.ctx, inner, p.cur)
	if !ok {
		return [2]float64{}, false
	}
	p.i = next
	return pt, true
}

func (p *pathState) word() bool {
	switch strings.ToLower(p.readWord()) {
	case "rectangle":
		p.pending = 'r'
	case "to", "edge":
		p.pending = 't'
	case "cycle":
		if p.haveCur {
			p.add('Z')
			p.cur = p.start
		}
	case "circle":
		return p.circle()
	case "ellipse":
		return p.ellipse()
	case "arc":
		return p.arc()
	case "grid":
		return p.grid()
	case "node":
		p.nodeOnPath()
	default:
		return false
	}
	return true
}

func (p *pathState) opts() (string, bool) {
	p.skipSpace()
	if p.i >= len(p.args) || p.args[p.i] != '[' {
		return "", true
	}
	opts, next, ok := group(p.args, p.i, '[', ']')
	if !ok {
		return "", false
	}
	p.i = next
	return opts, true
}

func (p *pathState) circle() bool {
	opts, ok := p.opts()
	if !ok {
		return false
	}
	p.skipSpace()
	r := 0.0
	for _, o := range parseOpts(opts) {
		if strings.EqualFold(o.k, "radius") {
			if r, ok = length(o.v); !ok {
				return false
			}
		}
	}
	if p.i < len(p.args) && p.args[p.i] == '(' {
		inner, next, ok := group(p.args, p.i, '(', ')')
		if !ok {
			return false
		}
		if r, ok = length(inner); !ok {
			return false
		}
		p.i = next
	}
	cst := p.st
	applyStyle(&cst, opts, p.ctx.colors)
	if r <= 0 {
		return false
	}
	emitPath(p.ctx, circleSegs(p.cur[0], p.cur[1], r, r), cst)
	return true
}

func (p *pathState) ellipse() bool {
	opts, ok := p.opts()
	if !ok {
		return false
	}
	rx, ry := 0.0, 0.0
	for _, o := range parseOpts(opts) {
		switch strings.ToLower(o.k) {
		case "x radius":
			if rx, ok = length(o.v); !ok {
				return false
			}
		case "y radius":
			if ry, ok = length(o.v); !ok {
				return false
			}
		case "radius":
			if rx, ok = length(o.v); !ok {
				return false
			}
			ry = rx
		}
	}
	p.skipSpace()
	if p.i < len(p.args) && p.args[p.i] == '(' {
		inner, next, ok := group(p.args, p.i, '(', ')')
		if !ok {
			return false
		}
		parts := strings.SplitN(inner, " and ", 2)
		if rx, ok = length(parts[0]); !ok {
			return false
		}
		if len(parts) == 2 {
			if ry, ok = length(parts[1]); !ok {
				return false
			}
		} else {
			ry = rx
		}
		p.i = next
	}
	if rx <= 0 || ry <= 0 {
		return false
	}
	cst := p.st
	applyStyle(&cst, opts, p.ctx.colors)
	emitPath(p.ctx, circleSegs(p.cur[0], p.cur[1], rx, ry), cst)
	return true
}

func (p *pathState) arc() bool {
	startA, endA, rad, ok := p.arcOpts()
	if !ok {
		return false
	}
	p.skipSpace()
	if p.i < len(p.args) && p.args[p.i] == '(' {
		inner, next, ok := group(p.args, p.i, '(', ')')
		if !ok {
			return false
		}
		parts := strings.Split(inner, ":")
		if len(parts) != 3 {
			return false
		}
		if startA, ok = eval(parts[0]); !ok {
			return false
		}
		if endA, ok = eval(parts[1]); !ok {
			return false
		}
		if rad, ok = length(parts[2]); !ok {
			return false
		}
		p.i = next
	}
	if rad <= 0 || !p.haveCur {
		return false
	}
	sx, sy := math.Cos(startA*math.Pi/180), math.Sin(startA*math.Pi/180)
	cx, cy := p.cur[0]-rad*sx, p.cur[1]-rad*sy
	steps := max(2, int(math.Abs(endA-startA)/6))
	for k := 1; k <= steps; k++ {
		a := (startA + (endA-startA)*float64(k)/float64(steps)) * math.Pi / 180
		pt := [2]float64{cx + rad*math.Cos(a), cy + rad*math.Sin(a)}
		p.add('L', pt)
		p.cur = pt
	}
	return true
}

func (p *pathState) arcOpts() (startA, endA, rad float64, ok bool) {
	opts, ok := p.opts()
	if !ok {
		return 0, 0, 0, false
	}
	for _, o := range parseOpts(opts) {
		switch strings.ToLower(o.k) {
		case "start angle":
			if startA, ok = eval(o.v); !ok {
				return 0, 0, 0, false
			}
		case "end angle":
			if endA, ok = eval(o.v); !ok {
				return 0, 0, 0, false
			}
		case "radius":
			if rad, ok = length(o.v); !ok {
				return 0, 0, 0, false
			}
		}
	}
	return startA, endA, rad, true
}

func (p *pathState) grid() bool {
	p.skipSpace()
	if p.i < len(p.args) && p.args[p.i] == '[' {
		o, next, ok := group(p.args, p.i, '[', ']')
		if !ok {
			return false
		}
		applyStyle(&p.st, o, p.ctx.colors)
		p.i = next
	}
	p.skipSpace()
	if p.i >= len(p.args) || p.args[p.i] != '(' {
		return false
	}
	inner, next, ok := group(p.args, p.i, '(', ')')
	if !ok {
		return false
	}
	to, ok := parseCoord(p.ctx, inner, p.cur)
	if !ok || !p.haveCur || p.st.step <= 0 {
		return false
	}
	for x := min(p.cur[0], to[0]); x <= max(p.cur[0], to[0])+1e-9; x += p.st.step {
		emitPath(p.ctx, []seg{{'M', [3][2]float64{{x, p.cur[1]}}}, {'L', [3][2]float64{{x, to[1]}}}}, p.st)
	}
	for y := min(p.cur[1], to[1]); y <= max(p.cur[1], to[1])+1e-9; y += p.st.step {
		emitPath(p.ctx, []seg{{'M', [3][2]float64{{p.cur[0], y}}}, {'L', [3][2]float64{{to[0], y}}}}, p.st)
	}
	p.cur = to
	p.i = next
	return true
}

func (p *pathState) nodeOnPath() {
	p.skipSpace()
	opts := ""
	if p.i < len(p.args) && p.args[p.i] == '[' {
		if o, next, ok := group(p.args, p.i, '[', ']'); ok {
			opts, p.i = o, next
		}
	}
	p.skipSpace()
	label := ""
	if p.i < len(p.args) && p.args[p.i] == '{' {
		if b, next, ok := group(p.args, p.i, '{', '}'); ok {
			label, p.i = b, next
		}
	}
	placeNode(p.ctx, "", label, opts, p.cur)
}

func (p *pathState) finish() bool {
	emitPath(p.ctx, p.segs, p.st)
	if p.st.draw && (p.st.arrowStart || p.st.arrowEnd) {
		var pts [][2]float64
		for _, s := range p.segs {
			switch s.op {
			case 'M', 'L':
				pts = append(pts, s.pts[0])
			case 'C':
				pts = append(pts, s.pts[2])
			}
		}
		if len(pts) >= 2 {
			if p.st.arrowEnd {
				last, prev := pts[len(pts)-1], pts[len(pts)-2]
				arrow(p.ctx, last, [2]float64{last[0] - prev[0], last[1] - prev[1]}, p.st)
			}
			if p.st.arrowStart {
				arrow(p.ctx, pts[0], [2]float64{pts[0][0] - pts[1][0], pts[0][1] - pts[1][1]}, p.st)
			}
		}
	}
	return true
}

func pathGeometryOpts(opts string) bool {
	for _, o := range parseOpts(opts) {
		switch strings.ToLower(strings.TrimSpace(o.k)) {
		case "bend", "bend left", "bend right", "out", "in", "looseness", "relative", "controls", "distance":
			return true
		}
	}
	return false
}

func circleSegs(cx, cy, rx, ry float64) []seg {
	const k = 0.5522847498307936
	return []seg{
		{'M', [3][2]float64{{cx + rx, cy}}},
		{'C', [3][2]float64{{cx + rx, cy + ry*k}, {cx + rx*k, cy + ry}, {cx, cy + ry}}},
		{'C', [3][2]float64{{cx - rx*k, cy + ry}, {cx - rx, cy + ry*k}, {cx - rx, cy}}},
		{'C', [3][2]float64{{cx - rx, cy - ry*k}, {cx - rx*k, cy - ry}, {cx, cy - ry}}},
		{'C', [3][2]float64{{cx + rx*k, cy - ry}, {cx + rx, cy - ry*k}, {cx + rx, cy}}},
		{'Z', [3][2]float64{}},
	}
}

func emitPath(c *ctx, segs []seg, st style) {
	if len(segs) == 0 || !st.draw && !st.fill {
		return
	}
	drawable := false
	for _, s := range segs {
		if s.op == 'L' || s.op == 'C' || s.op == 'Z' {
			drawable = true
			break
		}
	}
	if !drawable {
		return
	}
	s := shape{segs: segs, strokeWidth: st.lineWidth, dash: st.dash}
	if st.fill {
		s.fill, s.fillOpacity = st.fillColor, st.fillOpacity
	}
	if st.draw {
		s.stroke, s.strokeOpacity = st.drawColor, st.drawOpacity
	}
	c.drawing.addShape(s)
}

func arrow(c *ctx, at, dir [2]float64, st style) {
	l := math.Hypot(dir[0], dir[1])
	if l < 1e-9 {
		return
	}
	ux, uy := dir[0]/l, dir[1]/l
	px, py := -uy, ux
	length := 5.5 + st.lineWidth*2
	width := length * 0.55
	base := [2]float64{at[0] - ux*length, at[1] - uy*length}
	p1 := [2]float64{base[0] + px*width/2, base[1] + py*width/2}
	p2 := [2]float64{base[0] - px*width/2, base[1] - py*width/2}
	segs := []seg{
		{'M', [3][2]float64{at}},
		{'L', [3][2]float64{p1}},
		{'L', [3][2]float64{p2}},
		{'Z', [3][2]float64{}},
	}
	c.drawing.addShape(shape{segs: segs, fill: st.drawColor, fillOpacity: st.drawOpacity, strokeWidth: 0})
}
