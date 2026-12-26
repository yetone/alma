package mdmesh

import (
	"math"
	"strconv"
	"strings"
)

type usdPrim struct {
	typ      string
	attrs    map[string]any
	order    []string
	children []*usdPrim
}

type usdParser struct {
	cursor
	upAxis string
}

func (p *usdParser) defAhead() bool {
	t := p.peek()
	return t.kind == 'w' && (t.text == "def" || t.text == "over" || t.text == "class")
}

func (p *usdParser) parseLayerMeta() {
	p.next() // (
	for {
		t := p.peek()
		if t.kind == 'e' {
			return
		}
		if t.kind == 'p' && t.text == ")" {
			p.next()
			return
		}
		if t.kind == 'w' && p.at+1 < len(p.toks) && p.toks[p.at+1].kind == 'p' && p.toks[p.at+1].text == "=" {
			name := p.next().text
			p.next()
			val := p.value()
			if name == "upAxis" {
				if s, ok := val.(string); ok {
					p.upAxis = s
				}
			}
			continue
		}
		p.next()
	}
}

func (p *usdParser) value() any {
	t := p.peek()
	if t.kind == 'p' && (t.text == "[" || t.text == "(") {
		close := ")"
		if t.text == "[" {
			close = "]"
		}
		p.next()
		var out []any
		for {
			nt := p.peek()
			if nt.kind == 'e' {
				break
			}
			if nt.kind == 'p' && nt.text == close {
				p.next()
				break
			}
			if nt.kind == 'p' && (nt.text == "," || nt.text == ";") {
				p.next()
				continue
			}
			out = append(out, p.value())
		}
		return out
	}
	if t.kind == 'p' && t.text == "{" {
		skipBalanced(p.toks, &p.at, "{", "}")
		return nil
	}
	if t.kind == 'e' {
		return nil
	}
	p.next()
	if t.kind == 's' {
		return t.text
	}
	if f, err := strconv.ParseFloat(t.text, 64); err == nil {
		return f
	}
	return t.text
}

func (p *usdParser) parsePrim() *usdPrim {
	p.next() // def / over / class
	typ := ""
	if p.peek().kind == 'w' {
		typ = p.next().text
	}
	if p.peek().kind == 's' {
		p.next()
	}
	for p.peek().kind == 'p' && p.peek().text == "(" {
		skipBalanced(p.toks, &p.at, "(", ")")
	}
	if !p.acceptPunct("{") {
		return nil
	}
	pr := &usdPrim{typ: typ, attrs: map[string]any{}}
	for {
		t := p.peek()
		if t.kind == 'e' {
			break
		}
		if t.kind == 'p' && t.text == "}" {
			p.next()
			break
		}
		if p.defAhead() {
			if ch := p.parsePrim(); ch != nil {
				pr.children = append(pr.children, ch)
			}
			continue
		}
		if t.kind == 'p' && (t.text == ";" || t.text == ",") {
			p.next()
			continue
		}
		if t.kind == 'p' && t.text == "(" {
			skipBalanced(p.toks, &p.at, "(", ")")
			continue
		}
		var pre []sceneTok
		for {
			t2 := p.peek()
			if t2.kind == 'e' || (t2.kind == 'p' && (t2.text == "=" || t2.text == "{" || t2.text == "}")) {
				break
			}
			pre = append(pre, p.next())
		}
		if p.peek().kind == 'p' && p.peek().text == "{" {
			skipBalanced(p.toks, &p.at, "{", "}")
			continue
		}
		if !p.acceptPunct("=") {
			continue
		}
		val := p.value()
		if len(pre) > 0 {
			name := pre[len(pre)-1].text
			pr.attrs[name] = val
			pr.order = append(pr.order, name)
		}
	}
	return pr
}

func (p *usdParser) parseDoc() *usdPrim {
	root := &usdPrim{typ: "Root", attrs: map[string]any{}}
	for p.peek().kind != 'e' {
		t := p.peek()
		if t.kind == 'p' && t.text == "(" {
			p.parseLayerMeta()
			continue
		}
		if p.defAhead() {
			if pr := p.parsePrim(); pr != nil {
				root.children = append(root.children, pr)
			}
			continue
		}
		p.next()
	}
	return root
}

func usdStrings(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, it := range x {
			out = append(out, usdStrings(it)...)
		}
		return out
	}
	return nil
}

func usdOpMatrix(name string, v any) (mat4, bool) {
	f := floats(v)
	const rad = math.Pi / 180
	switch {
	case strings.HasSuffix(name, ":translate") && len(f) >= 3:
		return matTranslate(f[0], f[1], f[2]), true
	case strings.HasSuffix(name, ":scale") && len(f) >= 3:
		return matScale(f[0], f[1], f[2]), true
	case strings.HasSuffix(name, ":rotateX") && len(f) >= 1:
		return matRotX(f[0] * rad), true
	case strings.HasSuffix(name, ":rotateY") && len(f) >= 1:
		return matRotY(f[0] * rad), true
	case strings.HasSuffix(name, ":rotateZ") && len(f) >= 1:
		return matRotZ(f[0] * rad), true
	case strings.HasSuffix(name, ":rotateXYZ") && len(f) >= 3:
		return matMul(matRotZ(f[2]*rad), matMul(matRotY(f[1]*rad), matRotX(f[0]*rad))), true
	case strings.HasSuffix(name, ":rotateZYX") && len(f) >= 3:
		return matMul(matRotX(f[0]*rad), matMul(matRotY(f[1]*rad), matRotZ(f[2]*rad))), true
	case strings.HasSuffix(name, ":orient") && len(f) >= 4:
		return matRotQuat(f[1], f[2], f[3], f[0]), true // USD quatf is (w, x, y, z)
	case strings.HasSuffix(name, ":transform") && len(f) >= 16:
		// USD stores row-vector matrices (translation in row 3): transpose
		// into our column-vector layout.
		var m mat4
		for r := range 4 {
			for c := range 4 {
				m[r*4+c] = f[c*4+r]
			}
		}
		return m, true
	}
	return matI(), false
}

func usdXform(pr *usdPrim) mat4 {
	names := usdStrings(pr.attrs["xformOpOrder"])
	if len(names) == 0 {
		for _, n := range pr.order {
			if strings.HasPrefix(n, "xformOp:") {
				names = append(names, n)
			}
		}
	}
	m := matI()
	for _, name := range names {
		invert := false
		if rest, ok := strings.CutPrefix(name, "!invert!"); ok {
			invert, name = true, rest
		}
		if name == "resetXformStack" {
			continue
		}
		op, ok := usdOpMatrix(name, pr.attrs[name])
		if !ok {
			continue
		}
		if invert {
			op = matInvAffine(op)
		}
		m = matMul(m, op)
	}
	return m
}

func usdAddMesh(pr *usdPrim, m *Mesh, world mat4) {
	pts := floats(pr.attrs["points"])
	counts := floats(pr.attrs["faceVertexCounts"])
	indices := floats(pr.attrs["faceVertexIndices"])
	if len(pts) < 9 || len(pts)%3 != 0 || len(counts) == 0 || len(indices) == 0 {
		return
	}
	nv := len(pts) / 3
	if nv > MaxVerts || len(m.Verts)+nv > MaxVerts {
		return
	}
	base := len(m.Verts)
	for i := 0; i < nv; i++ {
		x, y, z := matPoint(world, pts[i*3], pts[i*3+1], pts[i*3+2])
		m.Verts = append(m.Verts, [3]float32{float32(x), float32(y), float32(z)})
	}
	at := 0
	for _, cf := range counts {
		n := int(math.Round(cf))
		if n < 3 || at+n > len(indices) {
			break
		}
		ids := indices[at : at+n]
		at += n
		for k := 1; k+1 < n; k++ {
			a, b, c := int(math.Round(ids[0])), int(math.Round(ids[k])), int(math.Round(ids[k+1]))
			if a < 0 || b < 0 || c < 0 || a >= nv || b >= nv || c >= nv {
				continue
			}
			if len(m.Faces) >= MaxFaces {
				return
			}
			m.Faces = append(m.Faces, [3]int{base + a, base + b, base + c})
		}
	}
}

func parseUSD(src string) (*Mesh, bool) {
	trim := strings.TrimSpace(strings.TrimPrefix(src, "\ufeff"))
	if !strings.HasPrefix(trim, "#usda") {
		return nil, false
	}
	p := &usdParser{cursor: cursor{toks: sceneLex(src, "{}[]()=,;", true)}}
	root := p.parseDoc()
	m := &Mesh{}
	var walk func(pr *usdPrim, parent mat4, depth int)
	walk = func(pr *usdPrim, parent mat4, depth int) {
		if pr == nil || depth > 64 || m.full() {
			return
		}
		world := matMul(parent, usdXform(pr))
		if pr.typ == "Mesh" {
			usdAddMesh(pr, m, world)
		}
		for _, ch := range pr.children {
			walk(ch, world, depth+1)
		}
	}
	walk(root, matI(), 0)
	if len(m.Verts) == 0 || len(m.Faces) == 0 {
		return nil, false
	}
	if strings.EqualFold(p.upAxis, "Z") {
		zUp := matRotX(-math.Pi / 2)
		for i, v := range m.Verts {
			x, y, z := matPoint(zUp, float64(v[0]), float64(v[1]), float64(v[2]))
			m.Verts[i] = [3]float32{float32(x), float32(y), float32(z)}
		}
	}
	return m, true
}
