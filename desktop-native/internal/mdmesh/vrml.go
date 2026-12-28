package mdmesh

import (
	"math"
	"strconv"
	"strings"
)

type vrmlNode struct {
	typ    string
	fields map[string]any
}

var vrmlFieldArity = map[string]int{
	"translation": 3, "center": 3, "scale": 3, "rotation": 4, "scaleOrientation": 4,
	"size": 3, "radius": 1, "height": 1, "bottomRadius": 1, "creaseAngle": 1,
	"ambientIntensity": 1, "diffuseColor": 3, "emissiveColor": 3, "specularColor": 3,
	"shininess": 1, "transparency": 1, "xDimension": 1, "zDimension": 1,
	"xSpacing": 1, "zSpacing": 1, "fieldOfView": 1, "jump": 1, "visibilityLimit": 1,
	"speed": 1, "headlight": 1, "whichChoice": 1, "bboxCenter": 3, "bboxSize": 3,
	"colorPerVertex": 1, "normalPerVertex": 1, "solid": 1, "convex": 1,
	"beginCap": 1, "endCap": 1, "ccw": 1, "closed": 1, "startIndex": 1,
	"position": 3, "direction": 3, "intensity": 1, "on": 1, "attenuation": 3,
	"location": 3, "cutOffAngle": 1, "beamWidth": 1, "maxBack": 1, "maxFront": 1,
	"minBack": 1, "minFront": 1, "maxAngle": 1, "minAngle": 1, "diskAngle": 1,
	"focalDistance": 1, "skyColor": 3, "groundColor": 3, "color": 3,
}

type vrmlParser struct {
	cursor
	defs map[string]*vrmlNode
}

func (p *vrmlParser) skipExternProto() {
	p.next() // name
	if p.peek().kind == 'p' && p.peek().text == "[" {
		skipBalanced(p.toks, &p.at, "[", "]")
	}
	if p.peek().kind == 's' {
		p.next()
	} else if p.peek().kind == 'p' && p.peek().text == "[" {
		skipBalanced(p.toks, &p.at, "[", "]")
	}
}

func (p *vrmlParser) parseNode() *vrmlNode {
	if p.acceptWord("PROTO") {
		skipBalanced(p.toks, &p.at, "{", "}")
		return nil
	}
	if p.acceptWord("EXTERNPROTO") {
		p.skipExternProto()
		return nil
	}
	if p.acceptWord("DEF") {
		name := p.next().text
		n := p.parseNode()
		if n != nil && name != "" {
			p.defs[name] = n
		}
		return n
	}
	if p.acceptWord("USE") {
		return p.defs[p.next().text]
	}
	t := p.peek()
	if t.kind != 'w' {
		return nil
	}
	p.next()
	if !p.acceptPunct("{") {
		return nil
	}
	n := &vrmlNode{typ: t.text, fields: map[string]any{}}
	for {
		ft := p.peek()
		if ft.kind == 'e' {
			break
		}
		if ft.kind == 'p' && ft.text == "}" {
			p.next()
			break
		}
		if ft.kind == 'p' {
			p.next()
			continue
		}
		fname := p.next().text
		if fname == "IS" {
			p.next()
			continue
		}
		n.fields[fname] = p.parseValue(fname)
	}
	return n
}

func (p *vrmlParser) parseValue(field string) any {
	t := p.peek()
	if t.kind == 'p' && t.text == "[" {
		return p.parseList()
	}
	if t.kind == 'w' {
		switch t.text {
		case "TRUE":
			p.next()
			return true
		case "FALSE":
			p.next()
			return false
		case "NULL":
			p.next()
			return nil
		}
		if p.nodeAhead() {
			return p.parseNode()
		}
		if _, err := strconv.ParseFloat(t.text, 64); err != nil {
			p.next()
			return t.text
		}
	}
	n := vrmlFieldArity[field]
	if n <= 0 {
		n = 1
	}
	var vals []float64
	for len(vals) < n {
		nt := p.peek()
		if nt.kind != 'w' {
			break
		}
		f, err := strconv.ParseFloat(nt.text, 64)
		if err != nil {
			break
		}
		p.next()
		vals = append(vals, f)
	}
	if n == 1 && len(vals) == 1 {
		return vals[0]
	}
	return vals
}

// nodeAhead reports whether the next value is a node: DEF/USE, or a node
// type name followed by "{".
func (p *vrmlParser) nodeAhead() bool {
	t := p.peek()
	if t.kind != 'w' {
		return false
	}
	if t.text == "DEF" || t.text == "USE" {
		return true
	}
	return p.at+1 < len(p.toks) && p.toks[p.at+1].kind == 'p' && p.toks[p.at+1].text == "{"
}

func (p *vrmlParser) parseList() any {
	p.next() // [
	var out []any
	for {
		t := p.peek()
		if t.kind == 'e' {
			break
		}
		if t.kind == 'p' && t.text == "]" {
			p.next()
			break
		}
		if t.kind == 'p' && (t.text == "," || t.text == ";") {
			p.next()
			continue
		}
		if p.nodeAhead() {
			out = append(out, p.parseNode())
			continue
		}
		if t.kind == 's' {
			p.next()
			out = append(out, t.text)
			continue
		}
		p.next()
		if f, err := strconv.ParseFloat(t.text, 64); err == nil {
			out = append(out, f)
		} else {
			out = append(out, t.text)
		}
	}
	return out
}

func vrmlFloat(v any, def float64) float64 {
	if f := floats(v); len(f) > 0 {
		return f[0]
	}
	return def
}

func vrmlVec3(v any, dx, dy, dz float64) (float64, float64, float64) {
	f := floats(v)
	if len(f) >= 3 {
		return f[0], f[1], f[2]
	}
	return dx, dy, dz
}

func vrmlNodes(v any) []*vrmlNode {
	switch x := v.(type) {
	case *vrmlNode:
		if x != nil {
			return []*vrmlNode{x}
		}
	case []any:
		var out []*vrmlNode
		for _, it := range x {
			if n, ok := it.(*vrmlNode); ok && n != nil {
				out = append(out, n)
			}
		}
		return out
	}
	return nil
}

type vrmlEval struct {
	m *Mesh
}

func (e *vrmlEval) addMesh(verts [][3]float64, faces [][3]int, m mat4) {
	if len(verts) == 0 || len(faces) == 0 || len(e.m.Verts)+len(verts) > MaxVerts || len(e.m.Faces)+len(faces) > MaxFaces {
		return
	}
	base := len(e.m.Verts)
	for _, v := range verts {
		x, y, z := matPoint(m, v[0], v[1], v[2])
		e.m.Verts = append(e.m.Verts, [3]float32{float32(x), float32(y), float32(z)})
	}
	for _, f := range faces {
		if f[0] >= 0 && f[1] >= 0 && f[2] >= 0 && f[0] < len(verts) && f[1] < len(verts) && f[2] < len(verts) {
			e.m.Faces = append(e.m.Faces, [3]int{base + f[0], base + f[1], base + f[2]})
		}
	}
}

func (e *vrmlEval) eval(n *vrmlNode, parent mat4, depth int) {
	if n == nil || depth > 64 || e.m.full() {
		return
	}
	switch n.typ {
	case "Transform":
		tx, ty, tz := vrmlVec3(n.fields["translation"], 0, 0, 0)
		cx, cy, cz := vrmlVec3(n.fields["center"], 0, 0, 0)
		sx, sy, sz := vrmlVec3(n.fields["scale"], 1, 1, 1)
		rot := floats(n.fields["rotation"])
		so := floats(n.fields["scaleOrientation"])
		m := matTranslate(tx, ty, tz)
		m = matMul(m, matTranslate(cx, cy, cz))
		if len(rot) == 4 {
			m = matMul(m, matRotAxis(rot[0], rot[1], rot[2], rot[3]))
		}
		soM := matI()
		if len(so) == 4 {
			soM = matRotAxis(so[0], so[1], so[2], so[3])
		}
		m = matMul(m, soM)
		m = matMul(m, matScale(sx, sy, sz))
		m = matMul(m, matTranspose(soM))
		m = matMul(m, matTranslate(-cx, -cy, -cz))
		e.evalChildren(n, matMul(parent, m), depth+1)
	case "Group", "Anchor", "Collision", "Billboard":
		e.evalChildren(n, parent, depth+1)
	case "Switch":
		which := int(vrmlFloat(n.fields["whichChoice"], -1))
		kids := vrmlNodes(n.fields["children"])
		if which >= 0 && which < len(kids) {
			e.eval(kids[which], parent, depth+1)
		}
	case "LOD":
		kids := vrmlNodes(n.fields["level"])
		if len(kids) == 0 {
			kids = vrmlNodes(n.fields["children"])
		}
		if len(kids) > 0 {
			e.eval(kids[0], parent, depth+1)
		}
	case "Shape":
		if g, ok := n.fields["geometry"].(*vrmlNode); ok {
			e.evalGeometry(g, parent, depth+1)
		}
	}
}

func (e *vrmlEval) evalChildren(n *vrmlNode, m mat4, depth int) {
	for _, ch := range vrmlNodes(n.fields["children"]) {
		e.eval(ch, m, depth)
	}
}

func (e *vrmlEval) evalGeometry(g *vrmlNode, m mat4, depth int) {
	if g == nil || depth > 64 {
		return
	}
	var verts [][3]float64
	var faces [][3]int
	switch g.typ {
	case "IndexedFaceSet":
		verts, faces = vrmlIndexedFaceSet(g)
	case "Box":
		verts, faces = vrmlBox(g)
	case "Sphere":
		verts, faces = vrmlSphere(g)
	case "Cylinder":
		verts, faces = vrmlCylinder(g)
	case "Cone":
		verts, faces = vrmlCone(g)
	case "ElevationGrid":
		verts, faces = vrmlElevationGrid(g)
	default:
		return
	}
	e.addMesh(verts, faces, m)
}

func vrmlIndexedFaceSet(g *vrmlNode) ([][3]float64, [][3]int) {
	coord, _ := g.fields["coord"].(*vrmlNode)
	if coord == nil {
		return nil, nil
	}
	pts := floats(coord.fields["point"])
	nv := len(pts) / 3
	if nv == 0 || nv > MaxVerts {
		return nil, nil
	}
	verts := make([][3]float64, nv)
	for i := range verts {
		verts[i] = [3]float64{pts[i*3], pts[i*3+1], pts[i*3+2]}
	}
	var faces [][3]int
	first, prev, count := 0, 0, 0
	for _, v := range floats(g.fields["coordIndex"]) {
		n := int(v)
		if n < 0 {
			count = 0
			continue
		}
		if n >= nv {
			continue
		}
		if count > 0 {
			if count > 1 {
				faces = append(faces, [3]int{first, prev, n})
			}
			prev = n
		} else {
			first = n
		}
		count++
	}
	return verts, faces
}

func vrmlBox(g *vrmlNode) ([][3]float64, [][3]int) {
	sx, sy, sz := vrmlVec3(g.fields["size"], 2, 2, 2)
	hx, hy, hz := sx/2, sy/2, sz/2
	return [][3]float64{
		{-hx, -hy, -hz}, {hx, -hy, -hz}, {hx, hy, -hz}, {-hx, hy, -hz},
		{-hx, -hy, hz}, {hx, -hy, hz}, {hx, hy, hz}, {-hx, hy, hz},
	}, [][3]int{
		{4, 5, 6}, {4, 6, 7}, {1, 0, 3}, {1, 3, 2},
		{5, 1, 2}, {5, 2, 6}, {0, 4, 7}, {0, 7, 3},
		{3, 7, 6}, {3, 6, 2}, {0, 1, 5}, {0, 5, 4},
	}
}

func vrmlSphere(g *vrmlNode) ([][3]float64, [][3]int) {
	r := vrmlFloat(g.fields["radius"], 1)
	const lat, lon = 10, 16
	verts := make([][3]float64, 0, (lat+1)*(lon+1))
	for i := 0; i <= lat; i++ {
		theta := math.Pi * float64(i) / lat
		y, rr := r*math.Cos(theta), r*math.Sin(theta)
		for j := 0; j <= lon; j++ {
			phi := 2 * math.Pi * float64(j) / lon
			verts = append(verts, [3]float64{rr * math.Cos(phi), y, rr * math.Sin(phi)})
		}
	}
	var faces [][3]int
	for i := 0; i < lat; i++ {
		for j := 0; j < lon; j++ {
			a := i*(lon+1) + j
			c := a + lon + 2
			faces = append(faces, [3]int{a, a + 1, c}, [3]int{a, c, a + lon + 1})
		}
	}
	return verts, faces
}

func vrmlCylinder(g *vrmlNode) ([][3]float64, [][3]int) {
	r := vrmlFloat(g.fields["radius"], 1)
	h := vrmlFloat(g.fields["height"], 2)
	const seg = 16
	var verts [][3]float64
	for j := 0; j < seg; j++ {
		phi := 2 * math.Pi * float64(j) / seg
		x, z := r*math.Cos(phi), r*math.Sin(phi)
		verts = append(verts, [3]float64{x, -h / 2, z}, [3]float64{x, h / 2, z})
	}
	topC := len(verts)
	verts = append(verts, [3]float64{0, h / 2, 0})
	botC := len(verts)
	verts = append(verts, [3]float64{0, -h / 2, 0})
	var faces [][3]int
	for j := 0; j < seg; j++ {
		bj, tj := 2*j, 2*j+1
		nj := (j + 1) % seg
		bj1, tj1 := 2*nj, 2*nj+1
		faces = append(faces, [3]int{bj, tj, tj1}, [3]int{bj, tj1, bj1})
		if g.fields["endCap"] != false {
			faces = append(faces, [3]int{topC, tj1, tj})
		}
		if g.fields["beginCap"] != false {
			faces = append(faces, [3]int{botC, bj, bj1})
		}
	}
	return verts, faces
}

func vrmlCone(g *vrmlNode) ([][3]float64, [][3]int) {
	r := vrmlFloat(g.fields["bottomRadius"], 1)
	h := vrmlFloat(g.fields["height"], 2)
	const seg = 16
	verts := make([][3]float64, 0, seg+2)
	for j := 0; j < seg; j++ {
		phi := 2 * math.Pi * float64(j) / seg
		verts = append(verts, [3]float64{r * math.Cos(phi), -h / 2, r * math.Sin(phi)})
	}
	apex := len(verts)
	verts = append(verts, [3]float64{0, h / 2, 0})
	botC := len(verts)
	verts = append(verts, [3]float64{0, -h / 2, 0})
	var faces [][3]int
	for j := 0; j < seg; j++ {
		bj, bj1 := j, (j+1)%seg
		faces = append(faces, [3]int{bj, apex, bj1})
		if g.fields["beginCap"] != false {
			faces = append(faces, [3]int{botC, bj, bj1})
		}
	}
	return verts, faces
}

func vrmlElevationGrid(g *vrmlNode) ([][3]float64, [][3]int) {
	xd := int(vrmlFloat(g.fields["xDimension"], 0))
	zd := int(vrmlFloat(g.fields["zDimension"], 0))
	dx := vrmlFloat(g.fields["xSpacing"], 1)
	dz := vrmlFloat(g.fields["zSpacing"], 1)
	hs := floats(g.fields["height"])
	if xd < 2 || zd < 2 || xd > 256 || zd > 256 || len(hs) < xd*zd {
		return nil, nil
	}
	verts := make([][3]float64, xd*zd)
	for i := 0; i < zd; i++ {
		for j := 0; j < xd; j++ {
			verts[i*xd+j] = [3]float64{float64(j) * dx, hs[i*xd+j], float64(i) * dz}
		}
	}
	var faces [][3]int
	for i := 0; i+1 < zd; i++ {
		for j := 0; j+1 < xd; j++ {
			a := i*xd + j
			d := a + xd
			faces = append(faces, [3]int{a, d, d + 1}, [3]int{a, d + 1, a + 1})
		}
	}
	return verts, faces
}

func parseVRML(src string) (*Mesh, bool) {
	trim := strings.TrimSpace(strings.TrimPrefix(src, "\ufeff"))
	if strings.HasPrefix(trim, "#VRML V1") || (!strings.HasPrefix(trim, "#VRML") && !strings.HasPrefix(trim, "#X3D")) {
		return nil, false
	}
	p := &vrmlParser{cursor: cursor{toks: sceneLex(src, "{}[](),", false)}, defs: map[string]*vrmlNode{}}
	e := &vrmlEval{m: &Mesh{}}
	for p.peek().kind != 'e' {
		if t := p.peek(); t.kind == 'w' {
			switch t.text {
			case "PROFILE", "COMPONENT":
				p.skip(2)
				continue
			case "UNIT":
				p.skip(4)
				continue
			case "META":
				p.skip(3)
				continue
			case "IMPORT":
				p.skip(2)
				p.acceptWord("AS")
				p.next()
				continue
			case "EXPORT":
				p.next()
				p.acceptWord("AS")
				p.next()
				continue
			case "ROUTE":
				p.skip(2)
				p.acceptWord("TO")
				p.next()
				continue
			case "PROTO", "EXTERNPROTO":
				p.parseNode()
				continue
			}
		}
		if p.acceptPunct(";") || p.acceptPunct(",") {
			continue
		}
		if n := p.parseNode(); n != nil {
			e.eval(n, matI(), 0)
		}
	}
	return e.m, len(e.m.Verts) > 0 && len(e.m.Faces) > 0
}
