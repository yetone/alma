// Package mdtikz compiles a practical subset of TikZ into standalone SVG.
package mdtikz

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type nodeBox struct {
	center       [2]float64
	halfW, halfH float64
}

type seg struct {
	op  byte // M, L, C, Z
	pts [3][2]float64
}

type shape struct {
	segs          []seg
	fill, stroke  string
	fillOpacity   float64
	strokeOpacity float64
	strokeWidth   float64
	dash          string
}

type textItem struct {
	x, y, size float64
	text       string
	color      string
	weight     int
}

type drawing struct {
	shapes     []shape
	texts      []textItem
	minX, minY float64
	maxX, maxY float64
	has        bool
}

type style struct {
	draw, fill               bool
	drawColor, fillColor     string
	textColor                string
	lineWidth                float64
	dash                     string
	arrowStart, arrowEnd     bool
	fillOpacity, drawOpacity float64
	step                     float64
}

type ctx struct {
	nodes   map[string]nodeBox
	colors  map[string]string
	scaleX  float64
	scaleY  float64
	style   style
	drawing drawing
	work    int
}

func defaultStyle() style {
	return style{
		drawColor: "currentColor", fillColor: "currentColor", textColor: "currentColor",
		lineWidth: 0.6, fillOpacity: 1, drawOpacity: 1, step: cm,
	}
}

func (d *drawing) addPoint(x, y float64) {
	if !d.has {
		d.minX, d.maxX, d.minY, d.maxY, d.has = x, x, y, y, true
		return
	}
	d.minX, d.maxX = min(d.minX, x), max(d.maxX, x)
	d.minY, d.maxY = min(d.minY, y), max(d.maxY, y)
}

func (d *drawing) addShape(s shape) {
	if len(s.segs) == 0 {
		return
	}
	for _, g := range s.segs {
		switch g.op {
		case 'M', 'L':
			d.addPoint(g.pts[0][0], g.pts[0][1])
		case 'C':
			for i := range 3 {
				d.addPoint(g.pts[i][0], g.pts[i][1])
			}
		}
	}
	d.shapes = append(d.shapes, s)
}

func (d *drawing) addText(t textItem) {
	n := float64(utf8.RuneCountInString(t.text))
	d.addPoint(t.x-t.size*n*0.28, t.y-t.size*0.65)
	d.addPoint(t.x+t.size*n*0.28, t.y+t.size*0.75)
	d.texts = append(d.texts, t)
}

// Render compiles a TikZ source block into SVG. It fails closed when the
// source uses unsupported commands or malformed syntax.
func Render(src string) (string, bool) {
	src = stripComments(src)
	if unsupported(src) {
		return "", false
	}
	body, opts, ok := picture(src)
	if !ok || strings.TrimSpace(body) == "" {
		return "", false
	}
	body, ok = expandForeach(body, 0)
	if !ok {
		return "", false
	}
	c := &ctx{
		nodes: map[string]nodeBox{}, colors: map[string]string{},
		scaleX: 1, scaleY: 1, style: defaultStyle(),
	}
	applyPictureOpts(c, opts)
	if !c.run(body) {
		return "", false
	}
	out := svg(&c.drawing)
	return out, out != ""
}

// LooksLikeMath reports whether a latex fence holds math rather than prose.
func LooksLikeMath(code string) bool {
	trim := strings.TrimSpace(code)
	if trim == "" {
		return false
	}
	if strings.Contains(trim, `\begin{tikzpicture}`) || strings.Contains(trim, `\tikz`) {
		return false
	}
	for _, doc := range []string{`\documentclass`, `\begin{document}`, `\section{`, `\chapter{`, `\usepackage`} {
		if strings.Contains(trim, doc) {
			return false
		}
	}
	return true
}

func stripComments(src string) string {
	var b strings.Builder
	escaped, inComment := false, false
	for _, r := range src {
		if inComment {
			if r == '\n' {
				inComment = false
				b.WriteRune(r)
			}
			continue
		}
		if r == '%' && !escaped {
			inComment = true
			continue
		}
		escaped = r == '\\' && !escaped
		b.WriteRune(r)
	}
	return b.String()
}

func unsupported(src string) bool {
	for _, env := range []string{"axis", "semilogxaxis", "semilogyaxis", "loglogaxis", "polaraxis", "groupplot", "tikzcd", "circuitikz"} {
		if strings.Contains(src, `\begin{`+env+`}`) {
			return true
		}
	}
	return strings.Contains(src, "pgfplots") || strings.Contains(src, "tikz-cd") || strings.Contains(src, "circuitikz")
}

func skipSpaces(s string, i int) int {
	for i < len(s) && unicode.IsSpace(rune(s[i])) {
		i++
	}
	return i
}

func group(s string, i int, open, close byte) (string, int, bool) {
	if i >= len(s) || s[i] != open {
		return "", i, false
	}
	depth := 0
	for j := i; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return s[i+1 : j], j + 1, true
			}
		}
	}
	return "", i, false
}

func splitTop(s string, sep byte) []string {
	var out []string
	start, depth := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '{', '[', '(':
			depth++
		case '}', ']', ')':
			depth--
		default:
			if s[i] == sep && depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

func picture(src string) (body, opts string, ok bool) {
	const begin, end = `\begin{tikzpicture}`, `\end{tikzpicture}`
	if at := strings.Index(src, begin); at >= 0 {
		i := skipSpaces(src, at+len(begin))
		if i < len(src) && src[i] == '[' {
			if o, next, ok := group(src, i, '[', ']'); ok {
				opts, i = o, next
			}
		}
		start, depth := i, 0
		for i < len(src) {
			if strings.HasPrefix(src[i:], begin) {
				depth++
				i += len(begin)
				continue
			}
			if strings.HasPrefix(src[i:], end) {
				if depth == 0 {
					return src[start:i], opts, true
				}
				depth--
				i += len(end)
				continue
			}
			i++
		}
		return src[start:], opts, true
	}
	trimmed := strings.TrimSpace(src)
	if strings.HasPrefix(trimmed, `\tikz`) && (len(trimmed) == 5 || !unicode.IsLetter(rune(trimmed[5]))) {
		i := skipSpaces(trimmed, 5)
		if i < len(trimmed) && trimmed[i] == '[' {
			if o, next, ok := group(trimmed, i, '[', ']'); ok {
				opts, i = o, next
			}
		}
		i = skipSpaces(trimmed, i)
		if i < len(trimmed) && trimmed[i] == '{' {
			if b, _, ok := group(trimmed, i, '{', '}'); ok {
				return b, opts, true
			}
		}
		return trimmed[i:], opts, true
	}
	return src, "", true
}

func expandForeach(body string, depth int) (string, bool) {
	if depth > 12 {
		return "", false
	}
	if !strings.Contains(body, `\foreach`) {
		return body, true
	}
	var out strings.Builder
	for i := 0; i < len(body); {
		at := strings.Index(body[i:], `\foreach`)
		if at < 0 {
			out.WriteString(body[i:])
			break
		}
		at += i
		next := at + len(`\foreach`)
		if next < len(body) && unicode.IsLetter(rune(body[next])) {
			out.WriteString(body[i:next])
			i = next
			continue
		}
		out.WriteString(body[i:at])
		name, items, loopBody, next, ok := parseForeach(body, next)
		if !ok {
			return "", false
		}
		for _, item := range items {
			sub := substituteVar(loopBody, name, item)
			expanded, ok := expandForeach(sub, depth+1)
			if !ok {
				return "", false
			}
			out.WriteString(expanded)
		}
		i = next
	}
	return out.String(), true
}

func parseForeach(body string, j int) (name string, items []string, loopBody string, next int, ok bool) {
	j = skipSpaces(body, j)
	if j < len(body) && body[j] == '[' {
		_, n, gok := group(body, j, '[', ']')
		if !gok {
			return "", nil, "", 0, false
		}
		j = n
	}
	j = skipSpaces(body, j)
	varStart := j
	for j < len(body) && (unicode.IsLetter(rune(body[j])) || body[j] == '\\' || body[j] == '/' || body[j] == '_') {
		j++
	}
	vars := strings.Fields(body[varStart:j])
	if len(vars) != 1 || strings.Contains(vars[0], "/") {
		return "", nil, "", 0, false
	}
	j = skipSpaces(body, j)
	if !strings.HasPrefix(body[j:], "in") {
		return "", nil, "", 0, false
	}
	j = skipSpaces(body, j+2)
	listText, n, gok := group(body, j, '{', '}')
	if !gok {
		return "", nil, "", 0, false
	}
	j = skipSpaces(body, n)
	if j < len(body) && body[j] == '{' {
		b, n, gok := group(body, j, '{', '}')
		if !gok {
			return "", nil, "", 0, false
		}
		loopBody, j = b, n
	} else {
		start, depth := j, 0
	scan:
		for j < len(body) {
			switch {
			case body[j] == '{' || body[j] == '[' || body[j] == '(':
				depth++
			case body[j] == '}' || body[j] == ']' || body[j] == ')':
				depth--
			case body[j] == ';' && depth == 0:
				j++
				break scan
			}
			j++
		}
		loopBody = body[start:j]
	}
	items = foreachItems(listText)
	if len(items) == 0 || len(items) > 2000 {
		return "", nil, "", 0, false
	}
	return vars[0], items, loopBody, j, true
}

func substituteVar(s, name, value string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], name) {
			next := i + len(name)
			if next == len(s) || !unicode.IsLetter(rune(s[next])) {
				b.WriteString(value)
				i = next
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func foreachItems(list string) []string {
	parts := splitTop(list, ',')
	if len(parts) == 1 {
		if p := strings.TrimSpace(parts[0]); p != "" {
			return []string{p}
		}
		return nil
	}
	dots := -1
	for i, p := range parts {
		if strings.TrimSpace(p) == "..." {
			dots = i
			break
		}
	}
	if dots < 0 {
		var out []string
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	first, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	last, err2 := strconv.ParseFloat(strings.TrimSpace(parts[len(parts)-1]), 64)
	if err1 != nil || err2 != nil {
		return nil
	}
	step := 1.0
	if dots >= 2 {
		if second, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64); err == nil && second != first {
			step = second - first
		}
	}
	if step == 0 || (last-first)/step < 0 {
		step = 1
		if last < first {
			step = -1
		}
	}
	var out []string
	for v, n := first, 0; n < 2000; v, n = v+step, n+1 {
		if step > 0 && v > last+1e-9 || step < 0 && v < last-1e-9 {
			break
		}
		out = append(out, formatFloat(v))
		if math.Abs(v-last) < 1e-9 {
			break
		}
	}
	return out
}

func formatFloat(v float64) string {
	if v == 0 {
		return "0"
	}
	if v > -1e12 && v < 1e12 && v == float64(int64(v)) {
		return strconv.FormatInt(int64(v), 10)
	}
	s := strings.TrimRight(strings.TrimRight(strconv.FormatFloat(v, 'f', 2, 64), "0"), ".")
	if s == "-0" {
		return "0"
	}
	return s
}

func readStatement(s string, i int) (string, int) {
	start, depth := i, 0
	for i < len(s) {
		switch s[i] {
		case '\\':
			i++
		case '{', '[', '(':
			depth++
		case '}', ']', ')':
			depth--
		case ';':
			if depth == 0 {
				return strings.TrimSpace(s[start:i]), i + 1
			}
		}
		i++
	}
	return strings.TrimSpace(s[start:i]), i
}

func skipGroups(s string, i int) int {
	for {
		i = skipSpaces(s, i)
		if i >= len(s) || s[i] != '{' && s[i] != '[' {
			return i
		}
		open, close := s[i], byte('}')
		if open == '[' {
			close = ']'
		}
		_, next, ok := group(s, i, open, close)
		if !ok {
			return i
		}
		i = next
	}
}

func scopeUnsupported(opts string) bool {
	for _, o := range parseOpts(opts) {
		switch strings.ToLower(strings.TrimSpace(o.k)) {
		case "shift", "xshift", "yshift", "scale", "xscale", "yscale", "rotate",
			"cm", "transform", "transform canvas", "transform shape", "reset cm",
			"local bounding box", "name prefix", "name suffix":
			return true
		}
	}
	return false
}

var ignoredCommands = map[string]bool{
	"relax": true, "par": true, "noindent": true, "centering": true,
	"raggedright": true, "raggedleft": true, "strut": true,
	"usetikzlibrary": true, "tikzset": true, "tikzstyle": true, "selectfont": true,
	"tiny": true, "scriptsize": true, "footnotesize": true, "small": true, "normalsize": true,
	"large": true, "Large": true, "LARGE": true, "huge": true, "Huge": true,
	"bfseries": true, "mdseries": true, "itshape": true, "upshape": true,
	"rmfamily": true, "sffamily": true, "ttfamily": true, "color": true,
}

func (c *ctx) run(body string) bool {
	for i := 0; i < len(body); {
		c.work++
		if c.work > 20000 {
			return false
		}
		for i < len(body) && (unicode.IsSpace(rune(body[i])) || body[i] == '{' || body[i] == '}') {
			i++
		}
		if i >= len(body) {
			break
		}
		if body[i] != '\\' {
			i++
			continue
		}
		i++
		start := i
		for i < len(body) && unicode.IsLetter(rune(body[i])) {
			i++
		}
		next, ok := c.command(body[start:i], body, i)
		if !ok {
			return false
		}
		i = next
	}
	return true
}

func (c *ctx) command(name, body string, i int) (int, bool) {
	switch name {
	case "draw", "fill", "filldraw", "path", "shade", "shadedraw", "clip", "useasboundingbox", "pattern":
		stmt, next := readStatement(body, i)
		if !c.path(name, stmt) {
			return i, false
		}
		return next, true
	case "node":
		stmt, next := readStatement(body, i)
		return next, nodeCommand(c, stmt)
	case "coordinate":
		stmt, next := readStatement(body, i)
		return next, coordinateCommand(c, stmt)
	case "begin", "end":
		return c.env(name, body, i)
	case "colorlet", "definecolor":
		return c.colorCommand(name, body, i), true
	case "tikz":
		return c.tikzBlock(body, i)
	default:
		if ignoredCommands[name] {
			return skipGroups(body, i), true
		}
		return i, false
	}
}

func (c *ctx) env(name, body string, i int) (int, bool) {
	i = skipSpaces(body, i)
	env := ""
	if i < len(body) && body[i] == '{' {
		if inner, next, ok := group(body, i, '{', '}'); ok {
			env, i = strings.TrimSpace(inner), next
		}
	}
	i = skipSpaces(body, i)
	opts := ""
	if i < len(body) && body[i] == '[' {
		if inner, next, ok := group(body, i, '[', ']'); ok {
			opts, i = inner, next
		}
	}
	if name == "begin" {
		switch env {
		case "scope":
			if scopeUnsupported(opts) {
				return i, false
			}
		case "pgfonlayer":
		default:
			return i, false
		}
	} else if env != "scope" && env != "pgfonlayer" {
		return i, false
	}
	return i, true
}

func (c *ctx) colorCommand(name, body string, i int) int {
	i = skipSpaces(body, i)
	if i >= len(body) || body[i] != '{' {
		return i
	}
	cname, next, ok := group(body, i, '{', '}')
	if !ok {
		return i
	}
	i = skipSpaces(body, next)
	if i >= len(body) || body[i] != '{' {
		return i
	}
	spec, next, ok := group(body, i, '{', '}')
	if !ok {
		return i
	}
	if name == "colorlet" {
		if col, ok := color(spec, c.colors); ok {
			c.colors[strings.TrimSpace(cname)] = col
		}
		return next
	}
	i = skipSpaces(body, next)
	if i >= len(body) || body[i] != '{' {
		return i
	}
	spec, next, ok = group(body, i, '{', '}')
	if !ok {
		return i
	}
	if col, ok := color(spec, c.colors); ok {
		c.colors[strings.TrimSpace(cname)] = col
	}
	return next
}

func (c *ctx) tikzBlock(body string, i int) (int, bool) {
	i = skipSpaces(body, i)
	if i < len(body) && body[i] == '[' {
		if o, next, ok := group(body, i, '[', ']'); ok {
			applyPictureOpts(c, o)
			i = next
		}
	}
	i = skipSpaces(body, i)
	if i < len(body) && body[i] == '{' {
		if b, next, ok := group(body, i, '{', '}'); ok {
			if !c.run(b) {
				return i, false
			}
			i = next
		}
	}
	return i, true
}

func labelText(s string) string {
	s = strings.TrimSpace(s)
	for _, cmd := range []string{"textbf", "textit", "textrm", "textsf", "texttt", "mathrm", "mathbf", "text"} {
		s = strings.ReplaceAll(s, `\`+cmd+`{`, "")
	}
	s = strings.ReplaceAll(s, "$", "")
	s = strings.ReplaceAll(s, "\\\\", " ")
	s = strings.NewReplacer(`\,`, " ", `\;`, " ", `\:`, " ", `\!`, "", `{`, "", `}`, "").Replace(s)
	return strings.TrimSpace(s)
}

var fontSizes = []struct {
	name string
	size float64
}{
	{"tiny", 5}, {"scriptsize", 7}, {"footnotesize", 8}, {"small", 9},
	{"large", 12}, {"Large", 14.4}, {"huge", 20.7},
}

func nodeOpts(c *ctx, opts string, st *style) (shape string, minW, minH, innerSep, fontSize float64, placement, anchor string) {
	shape, innerSep, fontSize, anchor = "rectangle", 3, 10, "center"
	for _, o := range parseOpts(opts) {
		k, v := strings.ToLower(o.k), o.v
		switch k {
		case "circle":
			shape = "circle"
		case "ellipse":
			shape = "ellipse"
		case "rectangle":
			shape = "rectangle"
		case "diamond":
			shape = "diamond"
		case "draw", "fill", "text", "color", "thick", "thin", "very thick", "dashed", "dotted", "->", "<-", "<->":
			opt := o.k
			if o.v != "true" {
				opt = o.k + "=" + o.v
			}
			applyStyle(st, opt, c.colors)
		case "minimum width":
			minW, _ = length(v)
		case "minimum height":
			minH, _ = length(v)
		case "inner sep":
			innerSep, _ = length(v)
		case "font":
			for _, f := range fontSizes {
				if strings.Contains(v, f.name) {
					fontSize = f.size
				}
			}
		case "above", "below", "left", "right", "above left", "above right", "below left", "below right":
			placement = k
		case "anchor":
			anchor = strings.ToLower(v)
		default:
			if col, ok := color(o.k, c.colors); ok {
				st.drawColor, st.fillColor, st.textColor = col, col, col
			}
		}
	}
	return
}

func placeAt(at [2]float64, hw, hh float64, placement, anchor string) [2]float64 {
	switch placement {
	case "above":
		at[1] += hh + 3
	case "below":
		at[1] -= hh + 3
	case "left":
		at[0] -= hw + 3
	case "right":
		at[0] += hw + 3
	case "above left":
		at[0], at[1] = at[0]-hw-3, at[1]+hh+3
	case "above right":
		at[0], at[1] = at[0]+hw+3, at[1]+hh+3
	case "below left":
		at[0], at[1] = at[0]-hw-3, at[1]-hh-3
	case "below right":
		at[0], at[1] = at[0]+hw+3, at[1]-hh-3
	}
	switch anchor {
	case "north":
		at[1] -= hh
	case "south":
		at[1] += hh
	case "east":
		at[0] -= hw
	case "west":
		at[0] += hw
	case "north east":
		at[0], at[1] = at[0]-hw, at[1]-hh
	case "north west":
		at[0], at[1] = at[0]+hw, at[1]-hh
	case "south east":
		at[0], at[1] = at[0]-hw, at[1]+hh
	case "south west":
		at[0], at[1] = at[0]+hw, at[1]+hh
	}
	return at
}

func nodeShape(sh string, at [2]float64, hw, hh float64) []seg {
	switch sh {
	case "circle":
		r := max(hw, hh)
		return circleSegs(at[0], at[1], r, r)
	case "ellipse":
		return circleSegs(at[0], at[1], hw, hh)
	case "diamond":
		return []seg{
			{'M', [3][2]float64{{at[0], at[1] + hh}}},
			{'L', [3][2]float64{{at[0] + hw, at[1]}}},
			{'L', [3][2]float64{{at[0], at[1] - hh}}},
			{'L', [3][2]float64{{at[0] - hw, at[1]}}},
			{'Z', [3][2]float64{}},
		}
	default:
		return []seg{
			{'M', [3][2]float64{{at[0] - hw, at[1] - hh}}},
			{'L', [3][2]float64{{at[0] + hw, at[1] - hh}}},
			{'L', [3][2]float64{{at[0] + hw, at[1] + hh}}},
			{'L', [3][2]float64{{at[0] - hw, at[1] + hh}}},
			{'Z', [3][2]float64{}},
		}
	}
}

func placeNode(c *ctx, name, label, opts string, at [2]float64) {
	st := c.style
	shape, minW, minH, innerSep, fontSize, placement, anchor := nodeOpts(c, opts, &st)
	label = labelText(label)
	n := float64(utf8.RuneCountInString(label))
	w, h := max(n*fontSize*0.56+2*innerSep, minW), max(fontSize*1.25+2*innerSep, minH)
	hw, hh := w/2, h/2
	at = placeAt(at, hw, hh, placement, anchor)
	if name != "" {
		c.nodes[name] = nodeBox{center: at, halfW: hw, halfH: hh}
	}
	if st.draw || st.fill {
		emitPath(c, nodeShape(shape, at, hw, hh), st)
	}
	if label != "" {
		c.drawing.addText(textItem{x: at[0], y: at[1], size: fontSize, text: label, color: st.textColor, weight: 400})
	}
}

func nodeCommand(c *ctx, args string) bool {
	name, opts, label := "", "", ""
	var at [2]float64
	for i := 0; i < len(args); {
		i = skipSpaces(args, i)
		if i >= len(args) {
			break
		}
		switch args[i] {
		case '[':
			o, next, ok := group(args, i, '[', ']')
			if !ok {
				return false
			}
			opts, i = o, next
		case '(':
			inner, next, ok := group(args, i, '(', ')')
			if !ok {
				return false
			}
			if name == "" {
				name = strings.TrimSpace(inner)
			} else if p, ok := parseCoord(c, inner, [2]float64{}); ok {
				at = p
			}
			i = next
		case '{':
			b, next, ok := group(args, i, '{', '}')
			if !ok {
				return false
			}
			label, i = b, next
		default:
			if strings.HasPrefix(args[i:], "at") {
				i = skipSpaces(args, i+2)
				if i < len(args) && args[i] == '(' {
					inner, next, ok := group(args, i, '(', ')')
					if !ok {
						return false
					}
					if p, ok := parseCoord(c, inner, [2]float64{}); ok {
						at = p
					}
					i = next
					continue
				}
			}
			i++
		}
	}
	placeNode(c, name, label, opts, at)
	return true
}

func coordinateCommand(c *ctx, args string) bool {
	name, coord := "", ""
	for i := 0; i < len(args); {
		i = skipSpaces(args, i)
		if i >= len(args) {
			break
		}
		if args[i] == '(' && name == "" {
			inner, next, ok := group(args, i, '(', ')')
			if !ok {
				return false
			}
			name, i = strings.TrimSpace(inner), next
			continue
		}
		if strings.HasPrefix(args[i:], "at") {
			i = skipSpaces(args, i+2)
			if i < len(args) && args[i] == '(' {
				inner, next, ok := group(args, i, '(', ')')
				if !ok {
					return false
				}
				coord, i = inner, next
				continue
			}
		}
		i++
	}
	if name == "" || coord == "" {
		return false
	}
	pt, ok := parseCoord(c, coord, [2]float64{})
	if !ok {
		return false
	}
	c.nodes[name] = nodeBox{center: pt}
	return true
}
