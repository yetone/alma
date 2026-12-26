package mdmesh

import "math"

// mat4 is a row-major 4x4 matrix acting on column vectors: p' = M·p.
type mat4 [16]float64

func matI() mat4 {
	return mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
}

func matMul(a, b mat4) mat4 {
	var o mat4
	for r := range 4 {
		for c := range 4 {
			o[r*4+c] = a[r*4]*b[c] + a[r*4+1]*b[4+c] + a[r*4+2]*b[8+c] + a[r*4+3]*b[12+c]
		}
	}
	return o
}

func matPoint(m mat4, x, y, z float64) (float64, float64, float64) {
	return m[0]*x + m[1]*y + m[2]*z + m[3],
		m[4]*x + m[5]*y + m[6]*z + m[7],
		m[8]*x + m[9]*y + m[10]*z + m[11]
}

func matTranslate(x, y, z float64) mat4 {
	m := matI()
	m[3], m[7], m[11] = x, y, z
	return m
}

func matScale(x, y, z float64) mat4 {
	m := matI()
	m[0], m[5], m[10] = x, y, z
	return m
}

func matRotX(a float64) mat4 {
	c, s := math.Cos(a), math.Sin(a)
	return mat4{1, 0, 0, 0, 0, c, -s, 0, 0, s, c, 0, 0, 0, 0, 1}
}

func matRotY(a float64) mat4 {
	c, s := math.Cos(a), math.Sin(a)
	return mat4{c, 0, s, 0, 0, 1, 0, 0, -s, 0, c, 0, 0, 0, 0, 1}
}

func matRotZ(a float64) mat4 {
	c, s := math.Cos(a), math.Sin(a)
	return mat4{c, -s, 0, 0, s, c, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
}

func matRotAxis(ax, ay, az, angle float64) mat4 {
	l := math.Sqrt(ax*ax + ay*ay + az*az)
	if l < 1e-12 || angle == 0 {
		return matI()
	}
	x, y, z := ax/l, ay/l, az/l
	c, s, t := math.Cos(angle), math.Sin(angle), 1-math.Cos(angle)
	return mat4{
		t*x*x + c, t*x*y - s*z, t*x*z + s*y, 0,
		t*x*y + s*z, t*y*y + c, t*y*z - s*x, 0,
		t*x*z - s*y, t*y*z + s*x, t*z*z + c, 0,
		0, 0, 0, 1,
	}
}

func matRotQuat(x, y, z, w float64) mat4 {
	l := math.Sqrt(x*x + y*y + z*z + w*w)
	if l < 1e-12 {
		return matI()
	}
	x, y, z, w = x/l, y/l, z/l, w/l
	return mat4{
		1 - 2*(y*y+z*z), 2 * (x*y - z*w), 2 * (x*z + y*w), 0,
		2 * (x*y + z*w), 1 - 2*(x*x+z*z), 2 * (y*z - x*w), 0,
		2 * (x*z - y*w), 2 * (y*z + x*w), 1 - 2*(x*x+y*y), 0,
		0, 0, 0, 1,
	}
}

func matTranspose(m mat4) mat4 {
	var o mat4
	for r := range 4 {
		for c := range 4 {
			o[r*4+c] = m[c*4+r]
		}
	}
	return o
}

// matInvAffine inverts an affine matrix (rotation/scale + translation);
// singular matrices come back unchanged.
func matInvAffine(m mat4) mat4 {
	a, b, c := m[0], m[1], m[2]
	d, e, f := m[4], m[5], m[6]
	g, h, i := m[8], m[9], m[10]
	det := a*(e*i-f*h) - b*(d*i-f*g) + c*(d*h-e*g)
	if math.Abs(det) < 1e-12 {
		return m
	}
	id := 1 / det
	inv := mat4{
		(e*i - f*h) * id, (c*h - b*i) * id, (b*f - c*e) * id, 0,
		(f*g - d*i) * id, (a*i - c*g) * id, (c*d - a*f) * id, 0,
		(d*h - e*g) * id, (b*g - a*h) * id, (a*e - b*d) * id, 0,
		0, 0, 0, 1,
	}
	tx, ty, tz := m[3], m[7], m[11]
	inv[3] = -(inv[0]*tx + inv[1]*ty + inv[2]*tz)
	inv[7] = -(inv[4]*tx + inv[5]*ty + inv[6]*tz)
	inv[11] = -(inv[8]*tx + inv[9]*ty + inv[10]*tz)
	return inv
}
