package mdtikz

import (
	"math"
	"strconv"
	"strings"
	"unicode"
)

const cm = 72.27 / 2.54

func eval(s string) (float64, bool) {
	p := &exprParser{s: strings.TrimSpace(s)}
	v, ok := p.parseExpr()
	p.skip()
	return v, ok && p.i == len(p.s)
}

type exprParser struct {
	s string
	i int
}

func (p *exprParser) skip() { p.i = skipSpaces(p.s, p.i) }

func (p *exprParser) parseExpr() (float64, bool) {
	v, ok := p.parseTerm()
	if !ok {
		return 0, false
	}
	for {
		p.skip()
		if p.i >= len(p.s) || p.s[p.i] != '+' && p.s[p.i] != '-' {
			return v, true
		}
		op := p.s[p.i]
		p.i++
		r, ok := p.parseTerm()
		if !ok {
			return 0, false
		}
		if op == '+' {
			v += r
		} else {
			v -= r
		}
	}
}

func (p *exprParser) parseTerm() (float64, bool) {
	v, ok := p.parseFactor()
	if !ok {
		return 0, false
	}
	for {
		p.skip()
		if p.i >= len(p.s) || p.s[p.i] != '*' && p.s[p.i] != '/' {
			return v, true
		}
		op := p.s[p.i]
		p.i++
		r, ok := p.parseFactor()
		if !ok || op == '/' && r == 0 {
			return 0, false
		}
		if op == '*' {
			v *= r
		} else {
			v /= r
		}
	}
}

func (p *exprParser) parseFactor() (float64, bool) {
	p.skip()
	if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
		neg := p.s[p.i] == '-'
		p.i++
		v, ok := p.parseFactor()
		if neg {
			v = -v
		}
		return v, ok
	}
	v, ok := p.parsePrimary()
	if !ok {
		return 0, false
	}
	p.skip()
	if p.i < len(p.s) && p.s[p.i] == '^' {
		p.i++
		r, ok := p.parseFactor()
		if !ok {
			return 0, false
		}
		return math.Pow(v, r), true
	}
	return v, true
}

func (p *exprParser) parsePrimary() (float64, bool) {
	p.skip()
	if p.i >= len(p.s) {
		return 0, false
	}
	if p.s[p.i] == '(' {
		p.i++
		v, ok := p.parseExpr()
		p.skip()
		if !ok || p.i >= len(p.s) || p.s[p.i] != ')' {
			return 0, false
		}
		p.i++
		return v, true
	}
	if p.s[p.i] == '\\' || unicode.IsLetter(rune(p.s[p.i])) {
		start := p.i
		if p.s[p.i] == '\\' {
			p.i++
		}
		for p.i < len(p.s) && (unicode.IsLetter(rune(p.s[p.i])) || p.s[p.i] == '_') {
			p.i++
		}
		name := strings.TrimPrefix(p.s[start:p.i], `\`)
		if name == "pi" {
			return math.Pi, true
		}
		p.skip()
		if p.i < len(p.s) && p.s[p.i] == '(' {
			return p.call(name)
		}
		return 0, false
	}
	start := p.i
	for p.i < len(p.s) && (p.s[p.i] >= '0' && p.s[p.i] <= '9' || p.s[p.i] == '.') {
		p.i++
	}
	if p.i == start {
		return 0, false
	}
	v, err := strconv.ParseFloat(p.s[start:p.i], 64)
	return v, err == nil
}

func (p *exprParser) call(name string) (float64, bool) {
	p.i++ // '('
	var args []float64
	for {
		v, ok := p.parseExpr()
		if !ok {
			return 0, false
		}
		args = append(args, v)
		p.skip()
		if p.i < len(p.s) && p.s[p.i] == ',' {
			p.i++
			continue
		}
		break
	}
	if p.i >= len(p.s) || p.s[p.i] != ')' {
		return 0, false
	}
	p.i++
	if fn, ok := unaryFuncs[name]; ok {
		if len(args) != 1 {
			return 0, false
		}
		return fn(args[0]), true
	}
	switch name {
	case "min":
		if len(args) >= 2 {
			return math.Min(args[0], args[1]), true
		}
	case "max":
		if len(args) >= 2 {
			return math.Max(args[0], args[1]), true
		}
	}
	return 0, false
}

var unaryFuncs = map[string]func(float64) float64{
	"sqrt": math.Sqrt,
	"sin":  func(v float64) float64 { return math.Sin(v * math.Pi / 180) },
	"cos":  func(v float64) float64 { return math.Cos(v * math.Pi / 180) },
	"tan":  func(v float64) float64 { return math.Tan(v * math.Pi / 180) },
	"abs":  math.Abs,
}

var lengthUnits = []struct {
	suffix string
	factor float64
}{
	{"cm", cm}, {"mm", cm / 10}, {"in", 72.27}, {"pt", 1}, {"em", 10}, {"ex", 4.3},
}

// length parses a TikZ length into points. A bare number is a coordinate or
// dimension, which TikZ reads in its default unit of 1cm.
func length(s string) (float64, bool) { return lengthUnit(s, cm) }

// lengthPt parses a stroke-width length: a bare number stays in points
// (line width=1 is 1pt), matching TikZ's pgflinewidth.
func lengthPt(s string) (float64, bool) { return lengthUnit(s, 1) }

func lengthUnit(s string, unit float64) (float64, bool) {
	s = strings.TrimSpace(s)
	for _, u := range lengthUnits {
		if strings.HasSuffix(s, u.suffix) {
			s = strings.TrimSpace(strings.TrimSuffix(s, u.suffix))
			unit = u.factor
			break
		}
	}
	v, ok := eval(s)
	return v * unit, ok
}

func parseCoord(c *ctx, expr string, cur [2]float64) ([2]float64, bool) {
	expr = strings.TrimSpace(expr)
	relative := false
	if strings.HasPrefix(expr, "++") {
		relative, expr = true, strings.TrimSpace(expr[2:])
	} else if strings.HasPrefix(expr, "+") {
		relative, expr = true, strings.TrimSpace(expr[1:])
	}
	pt, ok := coordBase(c, expr, cur)
	if !ok {
		return [2]float64{}, false
	}
	pt[0] *= c.scaleX
	pt[1] *= c.scaleY
	if relative {
		pt[0] += cur[0]
		pt[1] += cur[1]
	}
	return pt, true
}

func coordBase(c *ctx, expr string, cur [2]float64) ([2]float64, bool) {
	if n, ok := c.nodes[expr]; ok {
		return n.center, true
	}
	if at := strings.LastIndexByte(expr, '.'); at > 0 && !strings.ContainsAny(expr, ",:") {
		n, ok := c.nodes[strings.TrimSpace(expr[:at])]
		if !ok {
			return [2]float64{}, false
		}
		return nodeAnchor(n, strings.ToLower(strings.TrimSpace(expr[at+1:]))), true
	}
	for _, op := range []string{"|-", "-|"} {
		if at := strings.Index(expr, op); at >= 0 {
			a := strings.Trim(strings.TrimSpace(expr[:at]), "()")
			b := strings.Trim(strings.TrimSpace(expr[at+2:]), "()")
			pa, ok1 := parseCoord(c, a, cur)
			pb, ok2 := parseCoord(c, b, cur)
			if !ok1 || !ok2 {
				return [2]float64{}, false
			}
			if op == "|-" {
				return [2]float64{pa[0], pb[1]}, true
			}
			return [2]float64{pb[0], pa[1]}, true
		}
	}
	if colon := strings.IndexByte(expr, ':'); colon >= 0 {
		return polarCoord(expr[:colon], expr[colon+1:])
	}
	return cartCoord(expr)
}

func nodeAnchor(n nodeBox, anchor string) [2]float64 {
	x, y, hw, hh := n.center[0], n.center[1], n.halfW, n.halfH
	switch anchor {
	case "north":
		return [2]float64{x, y + hh}
	case "south":
		return [2]float64{x, y - hh}
	case "east":
		return [2]float64{x + hw, y}
	case "west":
		return [2]float64{x - hw, y}
	case "north east":
		return [2]float64{x + hw, y + hh}
	case "north west":
		return [2]float64{x - hw, y + hh}
	case "south east":
		return [2]float64{x + hw, y - hh}
	case "south west":
		return [2]float64{x - hw, y - hh}
	}
	return n.center
}

func polarCoord(angle, radii string) ([2]float64, bool) {
	ang, ok := eval(angle)
	if !ok {
		return [2]float64{}, false
	}
	radText := strings.TrimSpace(radii)
	var rx, ry float64
	if parts := strings.SplitN(radText, " and ", 2); len(parts) == 2 {
		var ok1, ok2 bool
		rx, ok1 = length(parts[0])
		ry, ok2 = length(parts[1])
		if !ok1 || !ok2 {
			return [2]float64{}, false
		}
	} else {
		r, ok := length(radText)
		if !ok {
			return [2]float64{}, false
		}
		rx, ry = r, r
	}
	a := ang * math.Pi / 180
	return [2]float64{rx * math.Cos(a), ry * math.Sin(a)}, true
}

func cartCoord(expr string) ([2]float64, bool) {
	parts := splitTop(expr, ',')
	if len(parts) < 2 {
		return [2]float64{}, false
	}
	x, ok1 := length(parts[0])
	y, ok2 := length(parts[1])
	if !ok1 || !ok2 {
		return [2]float64{}, false
	}
	return [2]float64{x, y}, true
}
