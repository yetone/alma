package mdmesh

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"strings"
)

type gltfDoc struct {
	Scene       *int             `json:"scene"`
	Scenes      []gltfScene      `json:"scenes"`
	Nodes       []gltfNode       `json:"nodes"`
	Meshes      []gltfMesh       `json:"meshes"`
	Accessors   []gltfAccessor   `json:"accessors"`
	BufferViews []gltfBufferView `json:"bufferViews"`
	Buffers     []gltfBuffer     `json:"buffers"`
}

type gltfScene struct {
	Nodes []int `json:"nodes"`
}

type gltfNode struct {
	Mesh        *int      `json:"mesh"`
	Children    []int     `json:"children"`
	Matrix      []float64 `json:"matrix"`
	Translation []float64 `json:"translation"`
	Rotation    []float64 `json:"rotation"`
	Scale       []float64 `json:"scale"`
}

type gltfMesh struct {
	Primitives []gltfPrimitive `json:"primitives"`
}

type gltfPrimitive struct {
	Attributes map[string]int `json:"attributes"`
	Indices    *int           `json:"indices"`
	Mode       *int           `json:"mode"`
}

type gltfAccessor struct {
	BufferView    *int        `json:"bufferView"`
	ByteOffset    int         `json:"byteOffset"`
	ComponentType int         `json:"componentType"`
	Count         int         `json:"count"`
	Type          string      `json:"type"`
	Normalized    bool        `json:"normalized"`
	Sparse        *gltfSparse `json:"sparse"`
}

type gltfSparse struct {
	Count   int `json:"count"`
	Indices struct {
		BufferView    int `json:"bufferView"`
		ByteOffset    int `json:"byteOffset"`
		ComponentType int `json:"componentType"`
	} `json:"indices"`
	Values struct {
		BufferView int `json:"bufferView"`
		ByteOffset int `json:"byteOffset"`
	} `json:"values"`
}

type gltfBufferView struct {
	Buffer     int  `json:"buffer"`
	ByteOffset int  `json:"byteOffset"`
	ByteLength int  `json:"byteLength"`
	ByteStride *int `json:"byteStride"`
}

type gltfBuffer struct {
	URI        string `json:"uri"`
	ByteLength int    `json:"byteLength"`
}

func gltfCompSize(ct int) int {
	switch ct {
	case 5120, 5121:
		return 1
	case 5122, 5123:
		return 2
	case 5125, 5126:
		return 4
	}
	return 0
}

func gltfComps(t string) int {
	switch t {
	case "SCALAR":
		return 1
	case "VEC2":
		return 2
	case "VEC3":
		return 3
	case "VEC4", "MAT2":
		return 4
	case "MAT3":
		return 9
	case "MAT4":
		return 16
	}
	return 0
}

func gltfComp(b []byte, ct int, norm bool) float64 {
	var v, scale float64
	switch ct {
	case 5120:
		v, scale = float64(int8(b[0])), 127
	case 5121:
		v, scale = float64(b[0]), 255
	case 5122:
		v, scale = float64(int16(binary.LittleEndian.Uint16(b))), 32767
	case 5123:
		v, scale = float64(binary.LittleEndian.Uint16(b)), 65535
	case 5125:
		v, scale = float64(binary.LittleEndian.Uint32(b)), 4294967295
	case 5126:
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
	}
	if norm && scale > 0 {
		if v < -1 {
			v = -1
		}
		v /= scale
	}
	return v
}

func gltfView(g *gltfDoc, bufs [][]byte, vi int) (*gltfBufferView, []byte, bool) {
	if vi < 0 || vi >= len(g.BufferViews) {
		return nil, nil, false
	}
	bv := &g.BufferViews[vi]
	if bv.Buffer < 0 || bv.Buffer >= len(bufs) || bufs[bv.Buffer] == nil {
		return nil, nil, false
	}
	return bv, bufs[bv.Buffer], true
}

func gltfViewBytes(g *gltfDoc, bufs [][]byte, vi, off, length int) ([]byte, bool) {
	bv, buf, ok := gltfView(g, bufs, vi)
	if !ok {
		return nil, false
	}
	start := bv.ByteOffset + off
	if start < 0 || length < 0 || start+length > len(buf) {
		return nil, false
	}
	return buf[start : start+length], true
}

func gltfReadAccessor(g *gltfDoc, bufs [][]byte, idx int) ([]float64, int, bool) {
	if idx < 0 || idx >= len(g.Accessors) {
		return nil, 0, false
	}
	a := g.Accessors[idx]
	comps, size := gltfComps(a.Type), gltfCompSize(a.ComponentType)
	if comps == 0 || size == 0 || a.Count < 0 || a.Count > 200000 {
		return nil, 0, false
	}
	vals := make([]float64, a.Count*comps)
	if a.BufferView != nil {
		bv, buf, ok := gltfView(g, bufs, *a.BufferView)
		if !ok {
			return nil, 0, false
		}
		stride := size * comps
		if bv.ByteStride != nil && *bv.ByteStride > 0 {
			stride = *bv.ByteStride
		}
		base := bv.ByteOffset + a.ByteOffset
		if stride < size*comps || base < 0 || (a.Count > 0 && base+(a.Count-1)*stride+size*comps > len(buf)) {
			return nil, 0, false
		}
		for i := 0; i < a.Count; i++ {
			for c := 0; c < comps; c++ {
				vals[i*comps+c] = gltfComp(buf[base+i*stride+c*size:], a.ComponentType, a.Normalized)
			}
		}
	}
	if sp := a.Sparse; sp != nil && sp.Count > 0 {
		isize := gltfCompSize(sp.Indices.ComponentType)
		if isize == 0 || sp.Count < 0 || sp.Count > a.Count {
			return nil, 0, false
		}
		ib, ok := gltfViewBytes(g, bufs, sp.Indices.BufferView, sp.Indices.ByteOffset, sp.Count*isize)
		if !ok {
			return nil, 0, false
		}
		vb, ok := gltfViewBytes(g, bufs, sp.Values.BufferView, sp.Values.ByteOffset, sp.Count*comps*size)
		if !ok {
			return nil, 0, false
		}
		for k := 0; k < sp.Count; k++ {
			at := int(gltfComp(ib[k*isize:], sp.Indices.ComponentType, false))
			if at < 0 || at >= a.Count {
				return nil, 0, false
			}
			for c := 0; c < comps; c++ {
				vals[at*comps+c] = gltfComp(vb[(k*comps+c)*size:], a.ComponentType, a.Normalized)
			}
		}
	}
	return vals, comps, true
}

func gltfBuffers(g *gltfDoc, bin []byte) ([][]byte, bool) {
	out := make([][]byte, len(g.Buffers))
	for i, b := range g.Buffers {
		switch {
		case b.URI == "":
			if i != 0 || len(bin) == 0 {
				return nil, false
			}
			out[i] = bin
		case strings.HasPrefix(b.URI, "data:"):
			comma := strings.IndexByte(b.URI, ',')
			if comma < 0 || !strings.Contains(b.URI[:comma], ";base64") {
				return nil, false
			}
			raw, err := base64.StdEncoding.DecodeString(b.URI[comma+1:])
			if err != nil {
				return nil, false
			}
			out[i] = raw
		default:
			return nil, false // external buffers are never fetched
		}
	}
	return out, true
}

func gltfNodeMatrix(n *gltfNode) mat4 {
	if len(n.Matrix) == 16 {
		var m mat4
		for r := range 4 {
			for c := range 4 {
				m[r*4+c] = n.Matrix[c*4+r] // glTF stores column-major
			}
		}
		return m
	}
	t := n.Translation
	if len(t) != 3 {
		t = []float64{0, 0, 0}
	}
	s := n.Scale
	if len(s) != 3 {
		s = []float64{1, 1, 1}
	}
	q := n.Rotation
	if len(q) != 4 {
		q = []float64{0, 0, 0, 1}
	}
	m := matMul(matTranslate(t[0], t[1], t[2]), matRotQuat(q[0], q[1], q[2], q[3]))
	return matMul(m, matScale(s[0], s[1], s[2]))
}

func gltfAddMesh(g *gltfDoc, bufs [][]byte, m *Mesh, mi int, world mat4) bool {
	for _, prim := range g.Meshes[mi].Primitives {
		mode := 4
		if prim.Mode != nil {
			mode = *prim.Mode
		}
		if mode != 4 && mode != 5 && mode != 6 {
			continue
		}
		posIdx, ok := prim.Attributes["POSITION"]
		if !ok {
			continue
		}
		pos, comps, ok := gltfReadAccessor(g, bufs, posIdx)
		if !ok {
			return false
		}
		if comps != 3 {
			continue
		}
		nv := len(pos) / 3
		if nv == 0 || len(m.Verts)+nv > MaxVerts {
			return false
		}
		var idx []int
		if prim.Indices != nil {
			iv, ic, ok := gltfReadAccessor(g, bufs, *prim.Indices)
			if !ok {
				return false
			}
			if ic != 1 {
				continue
			}
			idx = make([]int, len(iv))
			for i, v := range iv {
				idx[i] = int(math.Round(v))
			}
		} else {
			idx = make([]int, nv)
			for i := range idx {
				idx[i] = i
			}
		}
		base := len(m.Verts)
		for i := 0; i < nv; i++ {
			x, y, z := matPoint(world, pos[i*3], pos[i*3+1], pos[i*3+2])
			m.Verts = append(m.Verts, [3]float32{float32(x), float32(y), float32(z)})
		}
		add := func(a, b, c int) bool {
			if a < 0 || b < 0 || c < 0 || a >= nv || b >= nv || c >= nv {
				return true
			}
			if len(m.Faces) >= MaxFaces {
				return false
			}
			m.Faces = append(m.Faces, [3]int{base + a, base + b, base + c})
			return true
		}
		if !gltfEmit(mode, idx, add) {
			return false
		}
	}
	return true
}

// gltfEmit fans indexed triangles, strips and fans through add.
func gltfEmit(mode int, idx []int, add func(a, b, c int) bool) bool {
	switch mode {
	case 4:
		for i := 0; i+2 < len(idx); i += 3 {
			if !add(idx[i], idx[i+1], idx[i+2]) {
				return false
			}
		}
	case 5:
		for i := 0; i+2 < len(idx); i++ {
			a, b := idx[i], idx[i+1]
			if i%2 == 1 {
				a, b = b, a
			}
			if !add(a, b, idx[i+2]) {
				return false
			}
		}
	case 6:
		for i := 1; i+1 < len(idx); i++ {
			if !add(idx[0], idx[i], idx[i+1]) {
				return false
			}
		}
	}
	return true
}

// gltfGLB splits a binary glTF container into its JSON and BIN chunks.
func gltfGLB(raw []byte) (jsonBytes, bin []byte, ok bool) {
	if binary.LittleEndian.Uint32(raw[4:8]) != 2 {
		return nil, nil, false
	}
	end := int(binary.LittleEndian.Uint32(raw[8:12]))
	if end < 12 || end > len(raw) {
		end = len(raw)
	}
	for off := 12; off+8 <= end; {
		clen := int(binary.LittleEndian.Uint32(raw[off : off+4]))
		ctype := binary.LittleEndian.Uint32(raw[off+4 : off+8])
		off += 8
		if clen < 0 || off+clen > len(raw) {
			return nil, nil, false
		}
		switch ctype {
		case 0x4E4F534A:
			jsonBytes = raw[off : off+clen]
		case 0x004E4942:
			bin = raw[off : off+clen]
		}
		off += clen
		if pad := (4 - clen%4) % 4; off+pad <= len(raw) {
			off += pad
		}
	}
	return jsonBytes, bin, true
}

func parseGLTF(src string) (*Mesh, bool) {
	raw := []byte(src)
	jsonBytes, bin := raw, []byte(nil)
	if len(raw) >= 12 && string(raw[:4]) == "glTF" {
		var ok bool
		if jsonBytes, bin, ok = gltfGLB(raw); !ok {
			return nil, false
		}
	} else if len(raw) == 0 || len(raw) > MaxSourceBytes {
		return nil, false
	}
	if len(jsonBytes) == 0 || len(jsonBytes) > MaxSourceBytes {
		return nil, false
	}
	var g gltfDoc
	if err := json.Unmarshal(jsonBytes, &g); err != nil {
		return nil, false
	}
	if len(g.Meshes) == 0 || len(g.Nodes) == 0 {
		return nil, false
	}
	bufs, ok := gltfBuffers(&g, bin)
	if !ok {
		return nil, false
	}
	m := &Mesh{}
	var walk func(ni int, parent mat4, depth int) bool
	walk = func(ni int, parent mat4, depth int) bool {
		if ni < 0 || ni >= len(g.Nodes) || depth > 64 {
			return true
		}
		n := &g.Nodes[ni]
		world := matMul(parent, gltfNodeMatrix(n))
		if n.Mesh != nil && *n.Mesh >= 0 && *n.Mesh < len(g.Meshes) {
			if !gltfAddMesh(&g, bufs, m, *n.Mesh, world) {
				return false
			}
		}
		for _, ch := range n.Children {
			if !walk(ch, world, depth+1) {
				return false
			}
		}
		return true
	}
	var roots []int
	switch {
	case g.Scene != nil && *g.Scene >= 0 && *g.Scene < len(g.Scenes):
		roots = g.Scenes[*g.Scene].Nodes
	case len(g.Scenes) > 0:
		roots = g.Scenes[0].Nodes
	default:
		child := make([]bool, len(g.Nodes))
		for _, n := range g.Nodes {
			for _, c := range n.Children {
				if c >= 0 && c < len(child) {
					child[c] = true
				}
			}
		}
		for i := range g.Nodes {
			if !child[i] {
				roots = append(roots, i)
			}
		}
	}
	for _, r := range roots {
		if !walk(r, matI(), 0) {
			return nil, false
		}
	}
	return m, len(m.Verts) > 0 && len(m.Faces) > 0
}
