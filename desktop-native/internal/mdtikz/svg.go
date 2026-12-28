package mdtikz

import (
	"fmt"
	"html"
	"strconv"
	"strings"
)

var namedColors = map[string]string{
	"white": "#ffffff", "red": "#ff0000", "green": "#00ff00", "blue": "#0000ff",
	"cyan": "#00ffff", "magenta": "#ff00ff", "yellow": "#ffff00", "gray": "#808080",
	"grey": "#808080", "darkgray": "#404040", "lightgray": "#c0c0c0", "brown": "#804000",
	"lime": "#bfff00", "olive": "#808000", "orange": "#ff8000", "pink": "#ffbfbf",
	"purple": "#800080", "teal": "#008080", "violet": "#8000ff",
}

type kv struct{ k, v string }

func parseOpts(s string) []kv {
	var out []kv
	for _, part := range splitTop(s, ',') {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if k, v, ok := strings.Cut(part, "="); ok {
			out = append(out, kv{strings.TrimSpace(k), strings.TrimSpace(v)})
		} else {
			out = append(out, kv{part, "true"})
		}
	}
	return out
}

func validHex(s string) bool {
	s = strings.TrimSpace(s)
	if (len(s) != 4 && len(s) != 7 && len(s) != 9) || s[0] != '#' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func hexRGB(s string) (uint8, uint8, uint8) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return 0, 0, 0
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, 0, 0
	}
	return uint8(v >> 16), uint8(v >> 8), uint8(v)
}

func mix(a, b string, t float32) string {
	t = max(0, min(t, 1))
	ar, ag, ab := hexRGB(a)
	br, bg, bb := hexRGB(b)
	f := func(x, y uint8) uint8 { return uint8(float32(x)*(1-t) + float32(y)*t + 0.5) }
	return fmt.Sprintf("#%02x%02x%02x", f(ar, br), f(ag, bg), f(ab, bb))
}

func color(spec string, aliases map[string]string) (string, bool) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", false
	}
	if c, ok := aliases[spec]; ok {
		return c, true
	}
	if strings.HasPrefix(spec, "#") {
		if validHex(spec) {
			return spec, true
		}
		return "", false
	}
	parts := strings.Split(spec, "!")
	baseName := parts[0]
	if strings.HasPrefix(baseName, "black") {
		return "currentColor", true
	}
	base, ok := namedColors[strings.ToLower(baseName)]
	if !ok {
		return "", false
	}
	if len(parts) == 1 {
		return base, true
	}
	pct, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err != nil {
		pct = 50
	}
	t := float32(max(0, min(100, pct)) / 100)
	other := "#ffffff"
	if len(parts) >= 3 && strings.TrimSpace(parts[2]) != "" {
		if strings.EqualFold(strings.TrimSpace(parts[2]), "black") {
			other = "#000000"
		} else if c, ok := namedColors[strings.ToLower(strings.TrimSpace(parts[2]))]; ok {
			other = c
		}
	}
	return mix(base, other, t), true
}

var lineWidths = map[string]float64{
	"thin": 0.4, "semithick": 0.6, "thick": 0.8, "very thick": 1.2, "ultra thick": 1.6,
}

func isDash(k string) bool {
	switch k {
	case "dashed", "densely dashed", "loosely dashed",
		"dotted", "densely dotted", "loosely dotted",
		"dash dot", "dashdotted", "dash dot dot":
		return true
	}
	return false
}

func applyStyle(st *style, opts string, colors map[string]string) {
	for _, o := range parseOpts(opts) {
		applyStyleOpt(st, o, colors)
	}
}

func applyStyleOpt(st *style, o kv, colors map[string]string) {
	k, v := strings.ToLower(o.k), o.v
	switch k {
	case "draw":
		st.draw = !strings.EqualFold(v, "none")
		if c, ok := color(v, colors); st.draw && ok {
			st.drawColor = c
		}
	case "fill":
		st.fill = !strings.EqualFold(v, "none")
		if c, ok := color(v, colors); st.fill && ok {
			st.fillColor = c
		}
	case "text":
		if c, ok := color(v, colors); ok {
			st.textColor = c
		}
	case "color":
		if c, ok := color(v, colors); ok {
			st.drawColor, st.fillColor, st.textColor = c, c, c
		}
	case "line width":
		if n, ok := lengthPt(v); ok {
			st.lineWidth = n
		}
	case "opacity", "draw opacity", "fill opacity":
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			break
		}
		switch k {
		case "opacity":
			st.drawOpacity, st.fillOpacity = n, n
		case "draw opacity":
			st.drawOpacity = n
		case "fill opacity":
			st.fillOpacity = n
		}
	case "step":
		if n, ok := length(v); ok {
			st.step = n
		}
	case "solid":
		st.dash = ""
	case "->", "-latex", "-stealth":
		st.arrowEnd = true
	case "<-", "latex-", "stealth-":
		st.arrowStart = true
	case "<->":
		st.arrowStart, st.arrowEnd = true, true
	default:
		switch {
		case strings.HasPrefix(k, ">="):
		case lineWidths[k] != 0:
			st.lineWidth = lineWidths[k]
		case isDash(k):
			st.dash = k
		default:
			if c, ok := color(o.k, colors); ok {
				st.drawColor, st.fillColor, st.textColor = c, c, c
			}
		}
	}
}

func applyPictureOpts(c *ctx, opts string) {
	for _, o := range parseOpts(opts) {
		k, v := strings.ToLower(o.k), o.v
		switch k {
		case "scale":
			if n, ok := eval(v); ok && n != 0 {
				c.scaleX, c.scaleY = n, n
			}
		case "xscale":
			if n, ok := eval(v); ok && n != 0 {
				c.scaleX = n
			}
		case "yscale":
			if n, ok := eval(v); ok && n != 0 {
				c.scaleY = n
			}
		}
	}
	applyStyle(&c.style, opts, c.colors)
}

func svg(d *drawing) string {
	if !d.has {
		return ""
	}
	w, h := d.maxX-d.minX, d.maxY-d.minY
	if w <= 0 || h <= 0 {
		w, h = max(w, 1), max(h, 1)
	}
	const boxW, boxH = 440.0, 280.0
	scale := min(4.0, min(boxW/w, boxH/h))
	const pad = 4.0
	W, H := w*scale+2*pad, h*scale+2*pad
	px := func(x float64) float64 { return (x-d.minX)*scale + pad }
	py := func(y float64) float64 { return (d.maxY-y)*scale + pad }
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%.2f" height="%.2f" viewBox="0 0 %.2f %.2f">`, W, H, W, H)
	for _, s := range d.shapes {
		writeShape(&b, s, scale, px, py)
	}
	for _, t := range d.texts {
		writeText(&b, t, scale, px, py)
	}
	b.WriteString("</svg>")
	return b.String()
}

func pathData(segs []seg, px, py func(float64) float64) string {
	var b strings.Builder
	for _, g := range segs {
		switch g.op {
		case 'M':
			fmt.Fprintf(&b, "M%.2f %.2f", px(g.pts[0][0]), py(g.pts[0][1]))
		case 'L':
			fmt.Fprintf(&b, "L%.2f %.2f", px(g.pts[0][0]), py(g.pts[0][1]))
		case 'C':
			fmt.Fprintf(&b, "C%.2f %.2f %.2f %.2f %.2f %.2f",
				px(g.pts[0][0]), py(g.pts[0][1]),
				px(g.pts[1][0]), py(g.pts[1][1]),
				px(g.pts[2][0]), py(g.pts[2][1]))
		case 'Z':
			b.WriteByte('Z')
		}
	}
	return b.String()
}

func writeShape(b *strings.Builder, s shape, scale float64, px, py func(float64) float64) {
	b.WriteString(`<path d="` + pathData(s.segs, px, py) + `" fill="`)
	if s.fill == "" {
		b.WriteString("none")
	} else {
		b.WriteString(html.EscapeString(s.fill))
	}
	b.WriteByte('"')
	if s.fill != "" && s.fillOpacity < 1 {
		fmt.Fprintf(b, ` fill-opacity="%.3f"`, s.fillOpacity)
	}
	if s.stroke != "" {
		b.WriteString(` stroke="` + html.EscapeString(s.stroke) + `"`)
		fmt.Fprintf(b, ` stroke-width="%.2f" stroke-linecap="round" stroke-linejoin="round"`, s.strokeWidth*scale)
		if s.strokeOpacity < 1 {
			fmt.Fprintf(b, ` stroke-opacity="%.3f"`, s.strokeOpacity)
		}
		if s.dash != "" {
			b.WriteString(` stroke-dasharray="` + dashArray(s.dash) + `"`)
		}
	}
	b.WriteString("/>")
}

func dashArray(dash string) string {
	switch dash {
	case "dotted", "densely dotted":
		return "1 4"
	case "loosely dotted":
		return "1 7"
	case "densely dashed":
		return "4 3"
	case "loosely dashed":
		return "7 7"
	case "dash dot", "dashdotted", "dash dot dot":
		return "6 3 1 3"
	}
	return "6 4"
}

func writeText(b *strings.Builder, t textItem, scale float64, px, py func(float64) float64) {
	color := t.color
	if color == "" {
		color = "currentColor"
	}
	fmt.Fprintf(b, `<text x="%.2f" y="%.2f" font-family="sans-serif" font-size="%.2f" font-weight="%d" fill="%s" text-anchor="middle">%s</text>`,
		px(t.x), py(t.y)+t.size*scale*0.34, t.size*scale, t.weight, html.EscapeString(color), html.EscapeString(t.text))
}
