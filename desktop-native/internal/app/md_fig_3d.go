package app

// 3D model fences (OBJ, STL, PLY, glTF/GLB, VRML/X3D, USD): a bounded
// mesh preview drawn with an interactive orbit camera, depth-sorted flat
// shading and backface culling.

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/mdmesh"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type figure3DState struct {
	fig        figureState
	yaw, pitch float32
	wireframe  bool
	interacted bool
}

func (a *App) figure3DBlock(p *theme.Palette, lang string, fallback func(c *ui.Context, b *markdown.CodeBlockView)) func(c *ui.Context, b *markdown.CodeBlockView) {
	return func(c *ui.Context, b *markdown.CodeBlockView) {
		m, ok := parseMeshCached(lang, b.Code())
		if !ok {
			fallbackCode(c, b, fallback)
			return
		}
		box := figureFrame(c, p)
		st := ui.Local(box, "figure-3d-"+lang, func() figure3DState {
			return figure3DState{fig: *newFigureState(), yaw: -0.65, pitch: 0.42}
		})
		box.Children(func() {
			stats := strconv.Itoa(len(m.Verts)) + "v · " + strconv.Itoa(len(m.Faces)) + "f"
			head := figureHeaderTagged(c, p, strings.ToUpper(lang)+" model", stats)
			head.Children(func() {
				active := 0
				if st.fig.source {
					active = 1
				}
				if clicked := segmented(c, p, []string{"Preview", "Source"}, active); clicked >= 0 && clicked != active {
					st.fig.source = clicked == 1
					c.Invalidate()
				}
				if copyButton(c, p, figCopied(c, &st.fig)) {
					copyAction(c, b, &st.fig)
				}
			})
			if st.fig.source {
				sourceBody(c, b)
				return
			}
			stage := ui.Box(c).AlignSelf(ui.Stretch).MinWidth(0).Height(290).Clip()
			stage.Children(func() {
				canvas := figureCanvas(c, p, "3D model", 290)
				azZoomInput(canvas, &st.fig.zoom, 0.5, 3, 0.1, true)
				if dx, dy, ok := canvas.Dragged(); ok {
					st.yaw += dx * 0.012
					st.pitch = max(float32(-1.45), min(float32(1.45), st.pitch+dy*0.012))
					st.interacted = true
				}
				if canvas.Pressed() {
					canvas.Cursor(ui.CursorGrabbing)
				}
				canvas.Draw(func(pt *ui.Painter, r ui.Rect) {
					paintMesh(pt, r, p, m, st.yaw, st.pitch, st.fig.zoom, st.wireframe)
				})
				if !st.interacted {
					ui.Box(c).Absolute().Bottom(10).Left(10).Padding(3, 8).Radius(6).
						Background(p.Popover.Alpha(0.86)).Border(1, p.Border.Alpha(0.75)).IgnoreInput(true).Children(func() {
						ui.Text(c, "Drag to orbit · Scroll to zoom").FontSize(10.5).TextColor(p.MutedForeground).Unselectable()
					})
				}
				floatingHUD(c, p).Children(func() {
					if headerButton(c, p, icWire, "Wireframe", st.wireframe, false) {
						st.wireframe = !st.wireframe
						c.Invalidate()
					}
					if headerButton(c, p, icReset, "Reset View", false, false) {
						st.yaw, st.pitch, st.fig.zoom = -0.65, 0.42, 1
						c.Invalidate()
					}
				})
			})
		})
	}
}

func paintMesh(pt *ui.Painter, r ui.Rect, p *theme.Palette, m *mdmesh.Mesh, yaw, pitch, zoom float32, wireframe bool) {
	cy, sy := float32(math.Cos(float64(yaw))), float32(math.Sin(float64(yaw)))
	cp, sp := float32(math.Cos(float64(pitch))), float32(math.Sin(float64(pitch)))
	rot := make([][3]float32, len(m.Verts))
	for i, v := range m.Verts {
		x1 := v[0]*cy + v[2]*sy
		z1 := -v[0]*sy + v[2]*cy
		y2 := v[1]*cp - z1*sp
		z2 := v[1]*sp + z1*cp
		rot[i] = [3]float32{x1, y2, z2}
	}
	type face struct {
		i    [3]int
		z    float32
		norm [3]float32
		vis  bool
	}
	faces := make([]face, 0, len(m.Faces))
	for _, f := range m.Faces {
		if f[0] < 0 || f[1] < 0 || f[2] < 0 || f[0] >= len(rot) || f[1] >= len(rot) || f[2] >= len(rot) {
			continue
		}
		a, b, c := rot[f[0]], rot[f[1]], rot[f[2]]
		u := [3]float32{b[0] - a[0], b[1] - a[1], b[2] - a[2]}
		v := [3]float32{c[0] - a[0], c[1] - a[1], c[2] - a[2]}
		n := [3]float32{u[1]*v[2] - u[2]*v[1], u[2]*v[0] - u[0]*v[2], u[0]*v[1] - u[1]*v[0]}
		l := float32(math.Sqrt(float64(n[0]*n[0] + n[1]*n[1] + n[2]*n[2])))
		if l > 1e-8 {
			n[0], n[1], n[2] = n[0]/l, n[1]/l, n[2]/l
		}
		faces = append(faces, face{i: f, z: (a[2] + b[2] + c[2]) / 3, norm: n, vis: n[2] > 0})
	}
	if len(faces) == 0 {
		return
	}
	anyVis := false
	for _, f := range faces {
		anyVis = anyVis || f.vis
	}
	out := faces[:0]
	for _, f := range faces {
		if f.vis || !anyVis {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].z < out[j].z })
	// Normalize by m.Radius so models at any coordinate scale fit the stage.
	rad := max(m.Radius, float32(1e-4))
	scale := min(r.W, r.H) * 0.38 * zoom / rad
	cx, cy2 := r.X+r.W/2, r.Y+r.H*0.47

	// Soft studio ground shadow underneath the mesh.
	shW := min(r.W*0.5, min(r.W, r.H)*0.42*zoom)
	shH := shW * 0.22
	shRect := ui.Rect{X: cx - shW/2, Y: cy2 + min(r.W, r.H)*0.33*zoom, W: shW, H: shH}
	shCol := ui.RGBA(0, 0, 0, 0.14)
	if p.Dark {
		shCol = ui.RGBA(0, 0, 0, 0.32)
	}
	pt.FillRadialGradient(shRect, ui.RadialGradient{
		Center: ui.Point{X: 0.5, Y: 0.5},
		Radius: shW * 0.5,
		Stops:  []ui.GradientStop{{Color: shCol, At: 0}, {Color: shCol.Alpha(0), At: 1}},
	}, shH/2)

	base := seriesColors(p)[0]
	rimCol := seriesColors(p)[2]
	key := [3]float32{-0.38, 0.62, 0.69}
	rim := [3]float32{0.62, -0.22, 0.75}
	half := [3]float32{-0.19, 0.31, 0.93}
	edgeAlpha := float32(0.14)
	if wireframe {
		edgeAlpha = 0.55
	}
	edge := p.Foreground.Alpha(edgeAlpha)
	for _, f := range out {
		var pts [3][2]float32
		for k, vi := range f.i {
			pts[k] = [2]float32{cx + rot[vi][0]*scale, cy2 - rot[vi][1]*scale}
		}
		var path ui.Path
		path.MoveTo(pts[0][0], pts[0][1]).LineTo(pts[1][0], pts[1][1]).LineTo(pts[2][0], pts[2][1]).Close()
		if !wireframe {
			nd := f.norm
			if !f.vis {
				nd = [3]float32{-nd[0], -nd[1], -nd[2]}
			}
			diff := max(float32(0), nd[0]*key[0]+nd[1]*key[1]+nd[2]*key[2])
			rimL := max(float32(0), nd[0]*rim[0]+nd[1]*rim[1]+nd[2]*rim[2])
			spec := float32(math.Pow(float64(max(float32(0), nd[0]*half[0]+nd[1]*half[1]+nd[2]*half[2])), 14))
			col := base.Mix(p.Card, 0.32*(1-diff)).Mix(rimCol, 0.14*rimL)
			if spec > 0.02 {
				col = col.Mix(ui.Hex("#ffffff"), min(float32(0.32), spec*0.35))
			}
			pt.FillPath(&path, col)
		} else {
			pt.FillPath(&path, base.Alpha(0.08))
		}
		pt.Line(pts[0][0], pts[0][1], pts[1][0], pts[1][1], 0.85, edge)
		pt.Line(pts[1][0], pts[1][1], pts[2][0], pts[2][1], 0.85, edge)
		pt.Line(pts[2][0], pts[2][1], pts[0][0], pts[0][1], 0.85, edge)
	}
}
