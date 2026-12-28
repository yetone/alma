package mdmesh

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"
)

// gltfTriBuffer builds the binary buffer for a unit triangle: three float32
// positions followed by three uint16 indices.
func gltfTriBuffer() []byte {
	b := make([]byte, 42)
	for i, v := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(v))
	}
	for i, v := range []uint16{0, 1, 2} {
		binary.LittleEndian.PutUint16(b[36+i*2:], v)
	}
	return b
}

func dataURI(b []byte) string {
	return "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(b)
}

func float32Bytes(vals ...float32) []byte {
	b := make([]byte, len(vals)*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(v))
	}
	return b
}

func gltfJSON(uri string) string {
	return fmt.Sprintf(`{
		"asset":{"version":"2.0"},
		"scene":0,
		"scenes":[{"nodes":[0]}],
		"nodes":[{"mesh":0,"translation":[2,0,0],"children":[1]},{"mesh":0,"translation":[0,3,0],"scale":[0.5,0.5,0.5]}],
		"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":1}]}],
		"accessors":[
			{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3"},
			{"bufferView":1,"componentType":5123,"count":3,"type":"SCALAR"}
		],
		"bufferViews":[
			{"buffer":0,"byteOffset":0,"byteLength":36},
			{"buffer":0,"byteOffset":36,"byteLength":6}
		],
		"buffers":[{"byteLength":42,"uri":%q}]
	}`, uri)
}

func glb(js string) string {
	jsPadded := js + strings.Repeat(" ", (4-len(js)%4)%4)
	bin := gltfTriBuffer()
	binPadded := append(append([]byte{}, bin...), make([]byte, (4-len(bin)%4)%4)...)
	total := 12 + 8 + len(jsPadded) + 8 + len(binPadded)
	hdr := make([]byte, 12)
	copy(hdr, "glTF")
	binary.LittleEndian.PutUint32(hdr[4:], 2)
	binary.LittleEndian.PutUint32(hdr[8:], uint32(total))
	out := append([]byte{}, hdr...)
	chunk := make([]byte, 8)
	binary.LittleEndian.PutUint32(chunk, uint32(len(jsPadded)))
	binary.LittleEndian.PutUint32(chunk[4:], 0x4E4F534A)
	out = append(out, chunk...)
	out = append(out, jsPadded...)
	binary.LittleEndian.PutUint32(chunk, uint32(len(binPadded)))
	binary.LittleEndian.PutUint32(chunk[4:], 0x004E4942)
	out = append(out, chunk...)
	out = append(out, binPadded...)
	return string(out)
}

func TestGLTF(t *testing.T) {
	m, ok := Parse("gltf", gltfJSON(dataURI(gltfTriBuffer())))
	if !ok || len(m.Verts) != 6 || len(m.Faces) != 2 {
		t.Fatalf("gltf mesh = %+v, %v", m, ok)
	}
	// The first node is translated +2 in x and carries a second, scaled and
	// y-translated instance as a child: the two triangles must sit 3 apart
	// in y after centering.
	var minY, maxY float32 = m.Verts[0][1], m.Verts[0][1]
	for _, v := range m.Verts {
		minY, maxY = min(minY, v[1]), max(maxY, v[1])
	}
	if maxY-minY < 2 {
		t.Fatalf("node transforms not applied: y range [%g, %g]", minY, maxY)
	}
	glbSrc := glb(strings.Replace(gltfJSON(""), `,"uri":""`, "", 1))
	if m, ok := Parse("GLB", glbSrc); !ok || len(m.Verts) != 6 || len(m.Faces) != 2 {
		t.Fatalf("glb mesh = %+v, %v", m, ok)
	}
	// A .gltf with an external buffer fails closed.
	if _, ok := Parse("gltf", gltfJSON("model.bin")); ok {
		t.Fatal("gltf with external buffer should fail")
	}
	for _, tc := range []struct {
		mode  int
		pts   []float32
		faces int
	}{
		{5, []float32{0, 0, 0, 1, 0, 0, 0, 1, 0, 1, 1, 0}, 2},
		{6, []float32{0, 0, 0, 1, 0, 0, 1, 1, 0, 0, 1, 0, 0.5, 2, 0}, 3},
	} {
		raw := float32Bytes(tc.pts...)
		src := fmt.Sprintf(`{
			"scenes":[{"nodes":[0]}],
			"nodes":[{"mesh":0}],
			"meshes":[{"primitives":[{"attributes":{"POSITION":0},"mode":%d}]}],
			"accessors":[{"bufferView":0,"componentType":5126,"count":%d,"type":"VEC3"}],
			"bufferViews":[{"buffer":0,"byteLength":%d}],
			"buffers":[{"byteLength":%d,"uri":%q}]
		}`, tc.mode, len(tc.pts)/3, len(raw), len(raw), dataURI(raw))
		if m, ok := Parse("gltf", src); !ok || len(m.Faces) != tc.faces {
			t.Fatalf("mode %d: ok=%v mesh=%+v", tc.mode, ok, m)
		}
	}
	// Sparse accessor overrides a zero base with the unit triangle.
	buf := make([]byte, 42)
	for i, v := range []uint16{0, 1, 2} {
		binary.LittleEndian.PutUint16(buf[i*2:], v)
	}
	copy(buf[6:], float32Bytes(0, 0, 0, 1, 0, 0, 0, 1, 0))
	sparse := fmt.Sprintf(`{
		"scenes":[{"nodes":[0]}],
		"nodes":[{"mesh":0}],
		"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}],
		"accessors":[{"componentType":5126,"count":3,"type":"VEC3","sparse":{"count":3,"indices":{"bufferView":0,"componentType":5123},"values":{"bufferView":1}}}],
		"bufferViews":[{"buffer":0,"byteOffset":0,"byteLength":6},{"buffer":0,"byteOffset":6,"byteLength":36}],
		"buffers":[{"byteLength":42,"uri":%q}]
	}`, dataURI(buf))
	if m, ok := Parse("gltf", sparse); !ok || len(m.Verts) != 3 || len(m.Faces) != 1 {
		t.Fatalf("sparse mesh = %+v, %v", m, ok)
	}
}

func TestVRML(t *testing.T) {
	scene := `#VRML V2.0 utf8
Transform {
  translation 1 2 3
  children [
    Shape {
      geometry IndexedFaceSet {
        coord Coordinate { point [ 0 0 0, 1 0 0, 0 1 0 ] }
        coordIndex [ 0 1 2 -1 ]
      }
    }
    DEF BoxShape Shape { geometry Box { size 2 4 6 } }
  ]
}
`
	m, ok := Parse("wrl", scene)
	if !ok || len(m.Verts) != 11 || len(m.Faces) != 13 {
		t.Fatalf("vrml mesh = %+v, %v", m, ok)
	}
	x3d := `#X3D V3.3 utf8
PROFILE Interchange
Shape {
  geometry Sphere { radius 1 }
}
`
	if m, ok := Parse("x3dv", x3d); !ok || len(m.Faces) == 0 {
		t.Fatalf("x3d mesh = %+v, %v", m, ok)
	}
	// Transform scales then translates; vertex 0 lands at (-1, -1, 0) after
	// centering.
	tr := `#VRML V2.0 utf8
Transform {
  translation 1 2 3
  scale 2 2 2
  children [ Shape { geometry IndexedFaceSet { coord Coordinate { point [ 0 0 0, 1 0 0, 0 1 0 ] } coordIndex [ 0 1 2 ] } } ]
}
`
	tm, ok := Parse("vrml", tr)
	if !ok || len(tm.Verts) != 3 || len(tm.Faces) != 1 {
		t.Fatalf("vrml transform mesh = %+v, %v", tm, ok)
	}
	if v := tm.Verts[0]; math.Abs(float64(v[0]+1)) > 1e-4 || math.Abs(float64(v[1]+1)) > 1e-4 {
		t.Fatalf("vrml transform not applied: vertex 0 = %v", v)
	}
	// DEF/USE resolves through Switch; the DEF root renders once and the
	// Switch child once more.
	use := `#VRML V2.0 utf8
DEF B Shape { geometry Box {} }
Switch { whichChoice 0 children [ USE B ] }
`
	if m, ok := Parse("vrml", use); !ok || len(m.Verts) != 16 || len(m.Faces) != 24 {
		t.Fatalf("vrml USE mesh = %+v, %v", m, ok)
	}
	for _, tc := range []struct {
		name, geom   string
		verts, faces int
	}{
		{"box", `Box {}`, 8, 12},
		{"sphere", `Sphere {}`, 187, 320},
		{"cylinder", `Cylinder {}`, 34, 64},
		{"cone", `Cone {}`, 18, 32},
		{"elevation", `ElevationGrid { xDimension 2 zDimension 2 height [ 0 0 0 0 ] }`, 4, 2},
		{"indexed", `IndexedFaceSet { coord Coordinate { point [ 0 0 0, 1 0 0, 1 1 0, 0 1 0 ] } coordIndex [ 0 1 2 3 -1 ] }`, 4, 2},
	} {
		m, ok := Parse("wrl", "#VRML V2.0 utf8\nShape { geometry "+tc.geom+" }")
		if !ok || len(m.Verts) != tc.verts || len(m.Faces) != tc.faces {
			t.Fatalf("%s: ok=%v mesh=%+v", tc.name, ok, m)
		}
	}
	if _, ok := Parse("vrml", "#VRML V1.0 ascii\nShape { geometry Box {} }\n"); ok {
		t.Fatal("VRML 1.0 should fail")
	}
}

func TestUSD(t *testing.T) {
	src := `#usda 1.0
(
    upAxis = "Z"
    metersPerUnit = 1
)

def Xform "Root"
{
    float3 xformOp:translate = (0, 0, 10)
    uniform token[] xformOpOrder = ["xformOp:translate"]

    def Mesh "Tri"
    {
        int[] faceVertexCounts = [3]
        int[] faceVertexIndices = [0, 1, 2]
        point3f[] points = [(0, 0, 0), (1, 0, 0), (0, 1, 0)]
    }
}
`
	m, ok := Parse("usda", src)
	if !ok || len(m.Verts) != 3 || len(m.Faces) != 1 {
		t.Fatalf("usda mesh = %+v, %v", m, ok)
	}
	// The translate (0,0,10) applies first, then Z-up turns Y-up (x,z,-y);
	// after centering vertex 0 sits at (-0.5, 0, 0.5).
	v0 := m.Verts[0]
	if math.Abs(float64(v0[0]+0.5)) > 1e-4 || math.Abs(float64(v0[1])) > 1e-4 || math.Abs(float64(v0[2]-0.5)) > 1e-4 {
		t.Fatalf("usda transform/upAxis not applied: vertex 0 = %v", v0)
	}
	// Default Y-up, with an inverted translate applied through xformOpOrder:
	// (0,0,0) shifts to (-1,0,0) and centers to (-1,-1,0).
	yup := `#usda 1.0
def Mesh "M"
{
    float3 xformOp:translate = (1, 0, 0)
    uniform token[] xformOpOrder = ["!invert!xformOp:translate"]
    int[] faceVertexCounts = [3]
    int[] faceVertexIndices = [0, 1, 2]
    point3f[] points = [(0, 0, 0), (2, 0, 0), (0, 2, 0)]
}
`
	ym, ok := Parse("usd", yup)
	if !ok || len(ym.Verts) != 3 || len(ym.Faces) != 1 {
		t.Fatalf("usd yup mesh = %+v, %v", ym, ok)
	}
	if v := ym.Verts[0]; math.Abs(float64(v[0]+1)) > 1e-4 || math.Abs(float64(v[1]+1)) > 1e-4 {
		t.Fatalf("usd invert transform not applied: vertex 0 = %v", v)
	}
	if _, ok := Parse("usd", "PXR-USDC\x00\x01binary"); ok {
		t.Fatal("usdc binary should fall back")
	}
}

func TestOBJSTLPLY(t *testing.T) {
	obj := "v 0 0 0\nv 1 0 0\nv 0 1 0\nv 0 0 1\nf 1 2 3\nf 1 2 4\nf 2 3 4\nf 1 3 4\n"
	stl := "solid s\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid s\n"
	ply := "ply\nformat ascii 1.0\nelement vertex 4\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nend_header\n0 0 0\n1 0 0\n1 1 0\n0 1 0\n4 0 1 2 3\n"
	for _, tc := range []struct {
		lang, src    string
		verts, faces int
	}{
		{"obj", obj, 4, 4},
		{"OBJ", obj, 4, 4},
		{"stl", stl, 3, 1},
		{"ply", ply, 4, 2},
	} {
		m, ok := Parse(tc.lang, tc.src)
		if !ok || len(m.Verts) != tc.verts || len(m.Faces) != tc.faces || m.Radius <= 0 {
			t.Fatalf("%s mesh = %+v, %v", tc.lang, m, ok)
		}
	}
	// OBJ quads with negative and slashed indices triangulate.
	quad := "v 0 0 0\nv 1 0 0\nv 1 1 0\nv 0 1 0\nf -4/-4 -3/-3 -2/-2 -1/-1\n"
	if m, ok := Parse("obj", quad); !ok || len(m.Faces) != 2 {
		t.Fatalf("obj quad = %+v, %v", m, ok)
	}
	// Bad OBJ vertex lines are skipped rather than failing the mesh.
	if m, ok := Parse("obj", "v 1 2\nv NaN 0 0\nv 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n"); !ok || len(m.Verts) != 3 {
		t.Fatalf("obj bad vertex lines = %+v, %v", m, ok)
	}
}

func TestOBJScaleInvariance(t *testing.T) {
	obj := func(scale float64) string {
		return fmt.Sprintf("v 0 0 0\nv %g 0 0\nv 0 %g 0\nv 0 0 %g\nf 1 2 3\nf 1 2 4\nf 2 3 4\nf 1 3 4\n", scale, scale, scale)
	}
	base, ok := Parse("obj", obj(1))
	if !ok {
		t.Fatal("obj scale 1 failed")
	}
	if want := float32(math.Sqrt(0.75)); math.Abs(float64(base.Radius-want)) > 1e-5 {
		t.Fatalf("radius = %g, want %g", base.Radius, want)
	}
	for _, scale := range []float64{0.001, 1, 1000} {
		m, ok := Parse("obj", obj(scale))
		if !ok {
			t.Fatalf("obj scale %g failed", scale)
		}
		if math.Abs(float64(m.Radius-base.Radius*float32(scale))) > float64(base.Radius)*1e-4*math.Abs(scale) {
			t.Fatalf("scale %g radius = %g, want %g", scale, m.Radius, base.Radius*float32(scale))
		}
		for i := range m.Verts {
			for k := range 3 {
				if math.Abs(float64(m.Verts[i][k]-base.Verts[i][k]*float32(scale))) > 1e-4*math.Abs(scale) {
					t.Fatalf("scale %g vert %d = %v", scale, i, m.Verts[i])
				}
			}
		}
	}
}

func TestMat4(t *testing.T) {
	m := matMul(matTranslate(1, 2, 3), matMul(matRotQuat(0, 0, math.Sin(math.Pi/4), math.Cos(math.Pi/4)), matScale(2, 2, 2)))
	x, y, z := matPoint(m, 1, 0, 0)
	// Scale 2 → (2,0,0); rotate 90° around Z → (0,2,0); translate → (1,4,3).
	if math.Abs(x-1) > 1e-9 || math.Abs(y-4) > 1e-9 || math.Abs(z-3) > 1e-9 {
		t.Fatalf("point = %g %g %g", x, y, z)
	}
	px, py, pz := matPoint(matInvAffine(m), x, y, z)
	if math.Abs(px-1) > 1e-9 || math.Abs(py) > 1e-9 || math.Abs(pz) > 1e-9 {
		t.Fatalf("inverse point = %g %g %g", px, py, pz)
	}
}

func TestFailClosed(t *testing.T) {
	cases := []struct{ name, lang, src string }{
		{"empty", "obj", ""},
		{"whitespace", "obj", " \n\t "},
		{"unknown lang", "fbx", "v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n"},
		{"obj no faces", "obj", "v 0 0 0\nv 1 0 0\nv 0 1 0\n"},
		{"obj degenerate", "obj", "v 1 1 1\nv 1 1 1\nv 1 1 1\nf 1 2 3\n"},
		{"obj bad face", "obj", "v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 9\n"},
		{"stl binary", "stl", "solid x\x00facet vertex 0 0 0 vertex 1 0 0 vertex 0 1 0"},
		{"stl no facet", "stl", "solid x\nendsolid x\n"},
		{"stl bad vertex", "stl", "solid x\nfacet\nvertex 0 0 nope\n"},
		{"ply binary", "ply", "ply\nformat binary_little_endian 1.0\nelement vertex 1\nend_header\n"},
		{"ply not ply", "ply", "obj\n"},
		{"ply bad face index", "ply", "ply\nformat ascii 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nend_header\n0 0 0\n1 0 0\n0 1 0\n3 0 1 7\n"},
		{"gltf invalid json", "gltf", "not json"},
		{"gltf no meshes", "gltf", `{"nodes":[]}`},
		{"gltf not base64", "gltf", gltfJSON("data:application/octet-stream,abc")},
		{"gltf bad base64", "gltf", gltfJSON("data:application/octet-stream;base64,!!!")},
		{"gltf bad accessor", "gltf", `{"nodes":[{"mesh":0}],"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}],"accessors":[{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3"}],"bufferViews":[],"buffers":[]}`},
		{"glb bad version", "glb", "glTF\x01\x00\x00\x00\x0c\x00\x00\x00"},
		{"vrml 1.0", "vrml", "#VRML V1.0 ascii\nShape { geometry Box {} }\n"},
		{"vrml no header", "wrl", "Shape { geometry Box {} }\n"},
		{"vrml empty scene", "wrl", "#VRML V2.0 utf8\n"},
		{"usdc binary", "usd", "PXR-USDC\x00\x01binary"},
		{"usda no geometry", "usda", "#usda 1.0\n"},
		{"oversize", "obj", "v 0 0 0\n" + strings.Repeat(" ", MaxSourceBytes)},
		{"obj too many verts", "obj", strings.Repeat("v 0 0 0\n", MaxVerts+1) + "f 1 2 3\n"},
		{"obj too many faces", "obj", "v 0 0 0\nv 1 0 0\nv 0 1 0\n" + strings.Repeat("f 1 2 3\n", MaxFaces+1)},
		{"ply too many verts", "ply", fmt.Sprintf("ply\nformat ascii 1.0\nelement vertex %d\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nend_header\n", MaxVerts+1)},
		{"ply too many faces", "ply", fmt.Sprintf("ply\nformat ascii 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face %d\nproperty list uchar int vertex_indices\nend_header\n", MaxFaces+1)},
	}
	for _, tc := range cases {
		if m, ok := Parse(tc.lang, tc.src); ok {
			t.Errorf("%s: unexpectedly parsed %+v", tc.name, m)
		}
	}
}
