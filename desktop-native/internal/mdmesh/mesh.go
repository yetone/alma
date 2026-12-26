// Package mdmesh parses bounded 3D model sources into a small centered
// triangle mesh.
//
// Supported languages: OBJ, ASCII STL, ASCII PLY, glTF 2.0 JSON/GLB,
// VRML97/X3D ClassicVRML and USD ASCII. Each parser accepts a practical
// subset and fails closed on anything outside it.
package mdmesh

import (
	"math"
	"strconv"
	"strings"
)

const (
	MaxSourceBytes = 2 << 20
	MaxVerts       = 20000
	MaxFaces       = 40000
)

// Mesh is a centered triangle mesh; Radius is the farthest vertex distance
// from the origin.
type Mesh struct {
	Verts  [][3]float32
	Faces  [][3]int
	Radius float32
}

// Parse parses src according to lang (case-insensitive).
func Parse(lang, src string) (*Mesh, bool) {
	if len(src) > MaxSourceBytes || strings.TrimSpace(src) == "" {
		return nil, false
	}
	var m *Mesh
	var ok bool
	switch strings.ToLower(lang) {
	case "obj":
		m, ok = parseOBJ(src)
	case "stl":
		m, ok = parseSTL(src)
	case "ply":
		m, ok = parsePLY(src)
	case "gltf", "glb":
		m, ok = parseGLTF(src)
	case "wrl", "vrml", "x3dv":
		m, ok = parseVRML(src)
	case "usda", "usd":
		m, ok = parseUSD(src)
	default:
		return nil, false
	}
	if !ok || len(m.Verts) == 0 || len(m.Faces) == 0 || m.full() {
		return nil, false
	}
	minV, maxV := m.Verts[0], m.Verts[0]
	for _, v := range m.Verts[1:] {
		for k := range 3 {
			minV[k] = min(minV[k], v[k])
			maxV[k] = max(maxV[k], v[k])
		}
	}
	var center [3]float32
	for k := range 3 {
		center[k] = (minV[k] + maxV[k]) / 2
	}
	var radius float32
	for i, v := range m.Verts {
		for k := range 3 {
			v[k] -= center[k]
		}
		m.Verts[i] = v
		radius = max(radius, float32(math.Sqrt(float64(v[0]*v[0]+v[1]*v[1]+v[2]*v[2]))))
	}
	if radius <= 1e-6 {
		return nil, false
	}
	m.Radius = radius
	return m, true
}

func (m *Mesh) full() bool {
	return len(m.Verts) > MaxVerts || len(m.Faces) > MaxFaces
}

// lines splits src into lines, normalizing CRLF.
func lines(src string) []string {
	return strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
}

// vec3 parses three finite floats from f using the given bit size.
func vec3(f []string, bits int) ([3]float64, bool) {
	if len(f) < 3 {
		return [3]float64{}, false
	}
	var v [3]float64
	for i := range v {
		x, err := strconv.ParseFloat(f[i], bits)
		if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
			return [3]float64{}, false
		}
		v[i] = x
	}
	return v, true
}

func parseOBJ(src string) (*Mesh, bool) {
	m := &Mesh{}
	for _, line := range lines(src) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		f := strings.Fields(line)
		switch f[0] {
		case "v":
			if v, ok := vec3(f[1:], 32); ok {
				m.Verts = append(m.Verts, [3]float32{float32(v[0]), float32(v[1]), float32(v[2])})
			}
		case "f":
			if len(f) < 4 {
				continue
			}
			var idx []int
			for _, tok := range f[1:] {
				if at := strings.IndexByte(tok, '/'); at >= 0 {
					tok = tok[:at]
				}
				n, err := strconv.Atoi(tok)
				if err != nil || n == 0 {
					continue
				}
				if n < 0 {
					n = len(m.Verts) + n + 1
				}
				if n < 1 || n > len(m.Verts) {
					continue
				}
				idx = append(idx, n-1)
			}
			for k := 1; k+1 < len(idx); k++ {
				m.Faces = append(m.Faces, [3]int{idx[0], idx[k], idx[k+1]})
			}
		}
		if m.full() {
			return nil, false
		}
	}
	return m, len(m.Verts) > 0 && len(m.Faces) > 0
}

func parseSTL(src string) (*Mesh, bool) {
	if strings.ContainsRune(src, 0) {
		return nil, false
	}
	lower := strings.ToLower(src)
	if !strings.Contains(lower, "solid") || !strings.Contains(lower, "facet") {
		return nil, false
	}
	m := &Mesh{}
	seen := map[[3]int64]int{}
	add := func(v [3]float64) int {
		key := [3]int64{int64(math.Round(v[0] * 1e5)), int64(math.Round(v[1] * 1e5)), int64(math.Round(v[2] * 1e5))}
		if i, ok := seen[key]; ok {
			return i
		}
		i := len(m.Verts)
		m.Verts = append(m.Verts, [3]float32{float32(v[0]), float32(v[1]), float32(v[2])})
		seen[key] = i
		return i
	}
	var tri []int
	for _, line := range lines(src) {
		f := strings.Fields(line)
		if len(f) >= 4 && strings.EqualFold(f[0], "vertex") {
			v, ok := vec3(f[1:], 64)
			if !ok {
				return nil, false
			}
			tri = append(tri, add(v))
			if len(tri) == 3 {
				m.Faces = append(m.Faces, [3]int{tri[0], tri[1], tri[2]})
				tri = tri[:0]
			}
		}
		if m.full() {
			return nil, false
		}
	}
	return m, len(m.Verts) > 0 && len(m.Faces) > 0
}

func parsePLY(src string) (*Mesh, bool) {
	ls := lines(src)
	if len(ls) == 0 || strings.TrimSpace(ls[0]) != "ply" {
		return nil, false
	}
	ascii, nv, nf, headerEnd := false, 0, 0, -1
	inFace := false
	for i, line := range ls {
		t := strings.TrimSpace(line)
		switch {
		case t == "format ascii 1.0":
			ascii = true
		case strings.HasPrefix(t, "format "):
			return nil, false
		case strings.HasPrefix(t, "element vertex "):
			nv, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(t, "element vertex ")))
			inFace = false
		case strings.HasPrefix(t, "element face "):
			nf, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(t, "element face ")))
			inFace = true
		case strings.HasPrefix(t, "element "):
			inFace = false
		case strings.HasPrefix(t, "property ") && inFace:
			if !strings.Contains(t, "vertex_indices") && !strings.Contains(t, "vertex_index") {
				return nil, false
			}
		case t == "end_header":
			headerEnd = i
		}
		if headerEnd >= 0 {
			break
		}
	}
	if !ascii || headerEnd < 0 || nv <= 0 || nf <= 0 || nv > MaxVerts || nf > MaxFaces || headerEnd+nv+nf >= len(ls) {
		return nil, false
	}
	m := &Mesh{}
	for i := 0; i < nv; i++ {
		v, ok := vec3(strings.Fields(ls[headerEnd+1+i]), 32)
		if !ok {
			return nil, false
		}
		m.Verts = append(m.Verts, [3]float32{float32(v[0]), float32(v[1]), float32(v[2])})
	}
	for i := 0; i < nf; i++ {
		f := strings.Fields(ls[headerEnd+1+nv+i])
		if len(f) < 4 {
			return nil, false
		}
		count, err := strconv.Atoi(f[0])
		if err != nil || count < 3 || len(f) < 1+count {
			return nil, false
		}
		var idx []int
		for k := 0; k < count; k++ {
			n, err := strconv.Atoi(f[1+k])
			if err != nil || n < 0 || n >= nv {
				return nil, false
			}
			idx = append(idx, n)
		}
		for k := 1; k+1 < len(idx); k++ {
			m.Faces = append(m.Faces, [3]int{idx[0], idx[k], idx[k+1]})
		}
		if len(m.Faces) > MaxFaces {
			return nil, false
		}
	}
	return m, true
}
