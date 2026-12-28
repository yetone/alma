package app

// Chart fences: a small JSON/YAML chart description drawn natively
// with MyGo's scales and Painter, with hover tooltips, legends and a
// source toggle.

import (
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/mdchart"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type chartState struct {
	fig  figureState
	data bool
}

func (a *App) chartBlock(p *theme.Palette, fallback func(c *ui.Context, b *markdown.CodeBlockView)) func(c *ui.Context, b *markdown.CodeBlockView) {
	return func(c *ui.Context, b *markdown.CodeBlockView) {
		spec, ok := parseChartCached(b.Code())
		if !ok {
			fallbackCode(c, b, fallback)
			return
		}
		box := figureFrame(c, p)
		st := ui.Local(box, "figure-chart", func() chartState {
			return chartState{fig: *newFigureState()}
		})
		title := spec.Title
		if title == "" {
			title = "Chart · " + spec.Kind
		}
		box.Children(func() {
			head := figureHeaderTagged(c, p, title, spec.Kind)
			head.Children(func() {
				view := 0
				if st.fig.source {
					view = 2
				} else if st.data {
					view = 1
				}
				if clicked := segmented(c, p, []string{"Preview", "Data", "Source"}, view); clicked >= 0 && clicked != view {
					st.fig.source = clicked == 2
					st.data = clicked == 1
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
			h := float32(236)
			if spec.Kind == "spark" {
				h = 72
			}
			if st.data {
				chartDataTable(c, p, spec, max(h, 132))
			} else {
				canvas := figureCanvas(c, p, "Chart: "+spec.Kind, h)
				canvas.Cursor(ui.CursorDefault)
				canvas.Draw(func(pt *ui.Painter, r ui.Rect) { paintChart(pt, r, p, spec) })
			}
			if spec.Caption != "" {
				ui.Text(c, spec.Caption).FontSize(11).TextColor(p.MutedForeground).Padding(0, 12, 10, 12)
			}
		})
	}
}

// chartDataTable renders the chart's values as a native, keyboard-
// reachable table so values never depend on color or hover. Columns are
// user-resizable; rows are virtualized by MyGo's Table.
func chartDataTable(c *ui.Context, p *theme.Palette, spec *mdchart.Spec, height float32) ui.Element {
	labelCol := func(title string, minW float32) ui.TableColumn {
		return ui.TableColumn{Title: title, MinWidth: minW}
	}
	numCol := func(title string) ui.TableColumn {
		return ui.TableColumn{Title: title, Width: 96, Align: ui.End}
	}
	var cols []ui.TableColumn
	var rows int
	var cell func(r, ci int) string
	switch spec.Kind {
	case "bars", "line", "area", "spark":
		cols = append(cols, labelCol("Label", 96))
		n := 0
		for si, se := range spec.Series {
			name := se.Label
			if name == "" {
				if len(spec.Series) == 1 {
					name = "Value"
				} else {
					name = "Series " + strconv.Itoa(si+1)
				}
			}
			cols = append(cols, numCol(name))
			n = max(n, len(se.Values))
		}
		rows = n
		cell = func(r, ci int) string {
			if ci == 0 {
				if r < len(spec.Labels) && spec.Labels[r] != "" {
					return spec.Labels[r]
				}
				return strconv.Itoa(r)
			}
			se := spec.Series[ci-1]
			if r >= len(se.Values) {
				return "—"
			}
			v := se.Values[r]
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return "—"
			}
			return chartValueLabel(v, spec.Unit, spec.YLog)
		}
	case "donut":
		slices, total := chartDonutSlices(spec, p)
		cols = []ui.TableColumn{labelCol("Slice", 96), numCol("Value"), numCol("Share")}
		rows = len(slices)
		cell = func(r, ci int) string {
			s := slices[r]
			switch ci {
			case 0:
				return s.label
			case 1:
				return formatFloat(s.value) + spec.Unit
			default:
				if total <= 0 {
					return "—"
				}
				return formatFloat(s.value/total*100) + "%"
			}
		}
	case "heatmap":
		cols = append(cols, labelCol("Row", 96))
		for _, name := range spec.Cols {
			cols = append(cols, ui.TableColumn{Title: name, Width: 72, Align: ui.End})
		}
		rows = len(spec.Cells)
		cell = func(r, ci int) string {
			if ci == 0 {
				if r < len(spec.Rows) {
					return spec.Rows[r]
				}
				return strconv.Itoa(r)
			}
			if r < len(spec.Cells) && ci-1 < len(spec.Cells[r]) {
				v := spec.Cells[r][ci-1]
				if !math.IsNaN(v) && !math.IsInf(v, 0) {
					return formatFloat(v)
				}
			}
			return "—"
		}
	case "scatter":
		hasGroup := false
		for _, q := range spec.Points {
			if q.Group != "" || q.Token != "" {
				hasGroup = true
				break
			}
		}
		cols = []ui.TableColumn{labelCol("Point", 100), numCol("X"), numCol("Y")}
		if hasGroup {
			cols = append(cols, labelCol("Group", 96))
		}
		rows = len(spec.Points)
		cell = func(r, ci int) string {
			q := spec.Points[r]
			switch ci {
			case 0:
				if q.Label != "" {
					return q.Label
				}
				if q.ID != "" {
					return q.ID
				}
				return "Point " + strconv.Itoa(r+1)
			case 1:
				return chartValueLabel(q.X, "", spec.XLog)
			case 2:
				return chartValueLabel(q.Y, spec.Unit, spec.YLog)
			default:
				if q.Group != "" {
					return q.Group
				}
				return q.Token
			}
		}
	}
	if len(cols) == 0 {
		return ui.Box(c)
	}
	tbl := ui.Table(c, nil, cols, rows, func(r, ci int) {
		text := ui.Text(c, cell(r, ci)).FontSize(12).TextColor(p.Foreground).SingleLine().Ellipsis("…")
		if ci > 0 {
			text.FontFeatures("tnum")
		}
	})
	return tbl.Height(height).AlignSelf(ui.Stretch).MinWidth(0)
}

func paintChart(pt *ui.Painter, r ui.Rect, p *theme.Palette, spec *mdchart.Spec) {
	pt.FollowPointer()
	switch spec.Kind {
	case "bars":
		paintBars(pt, r, p, spec)
	case "line", "area":
		paintLines(pt, r, p, spec)
	case "spark":
		paintSpark(pt, r, p, spec)
	case "donut":
		paintDonut(pt, r, p, spec)
	case "heatmap":
		paintHeatmap(pt, r, p, spec)
	case "scatter":
		paintScatter(pt, r, p, spec)
	}
}

func chartLegendItems(spec *mdchart.Spec, p *theme.Palette) ([]string, []ui.Color) {
	colors := seriesColors(p)
	var labels []string
	var out []ui.Color
	switch spec.Kind {
	case "bars", "line", "area":
		for i, se := range spec.Series {
			lab := se.Label
			if lab == "" {
				lab = "Series " + strconv.Itoa(i+1)
			}
			labels, out = append(labels, lab), append(out, seriesAt(colors, p, i))
		}
	case "scatter":
		seen := map[string]int{}
		for _, pt := range mdchart.ScatterPoints(spec) {
			g := pt.Group
			if g == "" {
				g = pt.Token
			}
			if g == "" {
				continue
			}
			if _, ok := seen[g]; !ok {
				idx := len(labels)
				seen[g] = idx
				labels, out = append(labels, g), append(out, seriesAt(colors, p, idx))
			}
		}
	}
	return labels, out
}

func paintLegend(pt *ui.Painter, r ui.Rect, p *theme.Palette, labels []string, colors []ui.Color, kind string) {
	if len(labels) < 2 {
		return
	}
	x, y := r.X+12, r.Y+15
	for i, lab := range labels {
		tw := paintTextWidth(lab, 10.5, 500)
		pw := tw + 25
		if x+pw > r.X+r.W-10 {
			break
		}
		pill := ui.Rect{X: x, Y: y - 10.5, W: pw, H: 18}
		pt.Fill(pill, p.Muted.Alpha(0.55), 5)
		col := seriesAt(colors, p, i)
		kx, ky := x+7, y-1.5
		switch kind {
		case "line", "area":
			pt.Line(kx, ky, kx+8, ky, 2, col)
		case "scatter":
			pt.FillCircle(kx+4, ky, 3, col)
		default:
			pt.Fill(ui.Rect{X: kx + 0.5, Y: ky - 3.5, W: 7, H: 7}, col, 2)
		}
		paintText(pt, lab, x+18, y+2, 10.5, 500, p.Foreground.Alpha(0.82), "left")
		x += pw + 6
	}
}

func chartPlotRect(r ui.Rect, spec *mdchart.Spec, legend bool) ui.Rect {
	top, left, right, bottom := float32(10), float32(42), float32(12), float32(24)
	if legend {
		top = 28
	}
	if spec.Kind == "scatter" {
		top = 24
		if legend {
			top = 38
		}
	}
	return ui.Rect{X: r.X + left, Y: r.Y + top, W: max(20, r.W-left-right), H: max(20, r.H-top-bottom)}
}

type axisScale struct {
	log    bool
	lo, hi float64
	lin    chart.Linear
}

func (s axisScale) Valid(v float64) bool {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return false
	}
	return !s.log || v > 0
}

func (s axisScale) At(v float64) float32 {
	if s.log {
		if !s.Valid(v) || s.hi <= s.lo {
			return 0
		}
		f := (math.Log10(v) - math.Log10(s.lo)) / (math.Log10(s.hi) - math.Log10(s.lo))
		return float32(max(0, min(1, f)))
	}
	return s.lin.At(v)
}

func (s axisScale) Ticks(n int) []chart.Tick {
	if !s.log {
		return s.lin.Ticks(n)
	}
	vals := logTicks(s.lo, s.hi, n)
	out := make([]chart.Tick, len(vals))
	for i, v := range vals {
		out[i] = chart.Tick{At: s.At(v), Value: v, Label: logTickLabel(v)}
	}
	return out
}

func logTickLabel(v float64) string {
	if v > 0 && v < 0.01 {
		return strconv.FormatFloat(v, 'e', 2, 64)
	}
	return formatFloat(v)
}

func chartValueLabel(v float64, unit string, log bool) string {
	if log && v > 0 && v < 0.01 {
		return strconv.FormatFloat(v, 'e', 2, 64) + unit
	}
	return formatFloat(v) + unit
}

func logTicks(lo, hi float64, max int) []float64 {
	if !(lo > 0 && hi > lo && !math.IsInf(hi, 0)) {
		return nil
	}
	if max < 2 {
		max = 2
	}
	a, b := int(math.Floor(math.Log10(lo))), int(math.Ceil(math.Log10(hi)))
	inside := func(v float64) bool { return v >= lo*(1-1e-9) && v <= hi*(1+1e-9) }
	var steps []float64
	for e := a; e <= b; e++ {
		for _, m := range []float64{1, 2, 5} {
			v := m * math.Pow(10, float64(e))
			if inside(v) {
				steps = append(steps, v)
			}
		}
	}
	if len(steps) < 2 {
		var out []float64
		for _, t := range chart.NewLinear(lo, hi).Nice(max).Ticks(max) {
			if t.Value > 0 && inside(t.Value) {
				out = append(out, t.Value)
			}
		}
		return out
	}
	if len(steps) <= max {
		return steps
	}
	var decades []float64
	for e := a; e <= b; e++ {
		v := math.Pow(10, float64(e))
		if inside(v) {
			decades = append(decades, v)
		}
	}
	src := steps
	if len(decades) >= 2 {
		src = decades
	}
	every := (len(src) + max - 1) / max
	out := make([]float64, 0, (len(src)+every-1)/every)
	for i := 0; i < len(src); i += every {
		out = append(out, src[i])
	}
	return out
}

func chartAxisScale(spec *mdchart.Spec, values []float64, marks []mdchart.Mark, includeZero bool) (axisScale, bool) {
	lo, hi, ok := spec.YRange(values, marks, includeZero)
	if !ok {
		return axisScale{}, false
	}
	if spec.YLog {
		return axisScale{log: true, lo: lo, hi: hi}, true
	}
	y := chart.NewLinear(lo, hi)
	if !spec.HasMin && !spec.HasMax {
		y = y.Nice(5)
	}
	return axisScale{lin: y}, true
}

func chartScatterScales(spec *mdchart.Spec) (axisScale, axisScale, bool) {
	points := mdchart.ScatterPoints(spec)
	if len(points) == 0 {
		return axisScale{}, axisScale{}, false
	}
	xs, ys := make([]float64, 0, len(points)), make([]float64, 0, len(points))
	for _, pt := range points {
		xs, ys = append(xs, pt.X), append(ys, pt.Y)
	}
	var x axisScale
	if spec.XLog {
		lo, hi := chart.Extent(xs...)
		lo, hi, ok := mdchart.LogRange(lo, hi, false, false)
		if !ok {
			return axisScale{}, axisScale{}, false
		}
		x = axisScale{log: true, lo: lo, hi: hi}
	} else {
		lo, hi := chart.Extent(xs...)
		if lo == hi {
			lo, hi = lo-1, hi+1
		}
		x = axisScale{lin: chart.NewLinear(lo, hi).Nice(5)}
	}
	y, ok := chartAxisScale(spec, ys, nil, false)
	if !ok {
		return axisScale{}, axisScale{}, false
	}
	return x, y, true
}

func chartTickLabel(label, unit string) string {
	if unit != "" && len(unit) <= 3 {
		return label + unit
	}
	return label
}

func chartDrawYAxis(pt *ui.Painter, p *theme.Palette, spec *mdchart.Spec, y axisScale, plot ui.Rect) {
	for _, tick := range y.Ticks(5) {
		yp := plot.Y + (1-tick.At)*plot.H
		pt.Line(plot.X, yp, plot.X+plot.W, yp, 1, p.Border.Alpha(0.65))
		paintText(pt, chartTickLabel(tick.Label, spec.Unit), plot.X-6, yp+3.5, 10, 400, p.MutedForeground, "right")
	}
}

func chartXLabels(pt *ui.Painter, p *theme.Palette, labels []string, plot ui.Rect, at func(int) float32) {
	if len(labels) == 0 {
		return
	}
	step := max(1, (len(labels)+7)/8)
	for i, lab := range labels {
		if i%step != 0 {
			continue
		}
		x := plot.X + at(i)*plot.W
		paintText(pt, lab, x, plot.Y+plot.H+16, 10, 400, p.MutedForeground, "center")
	}
}

type tipRow struct {
	Label string
	Value string
	Col   ui.Color
	Key   byte // 0 none, 'l' line, 's' square, 'd' dot
}

// chartTooltip shows the category as a quiet title and each value as
// the leading strong element, with its series label as secondary text.
func chartTooltip(pt *ui.Painter, p *theme.Palette, r ui.Rect, x, y float32, title string, rows []tipRow) {
	if title == "" && len(rows) == 0 {
		return
	}
	w := paintTextWidth(title, 10.5, 500)
	for _, row := range rows {
		rw := float32(0)
		if row.Key != 0 {
			rw += 13
		}
		rw += paintTextWidth(row.Value, 11.5, 600)
		if row.Label != "" {
			rw += 6 + paintTextWidth(row.Label, 11, 400)
		}
		w = max(w, rw)
	}
	w += 16
	titleH := float32(0)
	if title != "" {
		titleH = 16
	}
	h := 12 + titleH + float32(len(rows))*16
	bx := min(max(x+12, r.X+4), max(r.X+4, r.X+r.W-w-4))
	by := min(max(y-h-8, r.Y+4), max(r.Y+4, r.Y+r.H-h-4))
	pt.Fill(ui.Rect{X: bx, Y: by, W: w, H: h}, p.Popover, 6)
	pt.Stroke(ui.Rect{X: bx, Y: by, W: w, H: h}, p.Border, 6, 1)
	if title != "" {
		paintText(pt, title, bx+8, by+15, 10.5, 500, p.MutedForeground, "left")
	}
	rowY := by + 6 + titleH + 11
	for _, row := range rows {
		k := bx + 8
		switch row.Key {
		case 'l':
			pt.Line(k, rowY-3.5, k+8, rowY-3.5, 2, row.Col)
		case 's':
			pt.Fill(ui.Rect{X: k, Y: rowY - 7, W: 7, H: 7}, row.Col, 2)
		case 'd':
			pt.FillCircle(k+3.5, rowY-3.5, 3, row.Col)
		}
		vx := bx + 8
		if row.Key != 0 {
			vx += 13
		}
		vw := paintTextWidth(row.Value, 11.5, 600)
		paintText(pt, row.Value, vx, rowY, 11.5, 600, p.PopoverForeground, "left")
		if row.Label != "" {
			paintText(pt, row.Label, vx+vw+6, rowY, 11, 400, p.MutedForeground, "left")
		}
		rowY += 16
	}
}

func paintDashedLine(pt *ui.Painter, x0, y0, x1, y1, width, dash, gap float32, col ui.Color) {
	dx, dy := x1-x0, y1-y0
	length := float32(math.Hypot(float64(dx), float64(dy)))
	if length <= 0 {
		return
	}
	ux, uy := dx/length, dy/length
	for d := float32(0); d < length; d += dash + gap {
		e := min(d+dash, length)
		pt.Line(x0+ux*d, y0+uy*d, x0+ux*e, y0+uy*e, width, col)
	}
}

// paintChartMarks draws reference marks as a dashed secondary-ink
// line labelled at the right edge with its name and value.
func paintChartMarks(pt *ui.Painter, p *theme.Palette, spec *mdchart.Spec, y axisScale, plot ui.Rect) {
	for _, m := range spec.Marks {
		if !y.Valid(m.Value) {
			continue
		}
		mp := plot.Y + (1-y.At(m.Value))*plot.H
		paintDashedLine(pt, plot.X, mp, plot.X+plot.W, mp, 1.5, 6, 4, p.MutedForeground)
		lab := chartValueLabel(m.Value, spec.Unit, spec.YLog)
		if m.Title != "" {
			if strings.Contains(m.Title, lab) {
				lab = m.Title
			} else {
				lab = m.Title + " " + lab
			}
		}
		ly := mp - 5
		if ly < plot.Y+10 {
			ly = mp + 13
		}
		paintText(pt, lab, plot.X+plot.W-2, ly, 10, 500, p.MutedForeground, "right")
	}
}

func chartValues(spec *mdchart.Spec) []float64 {
	var out []float64
	for _, se := range spec.Series {
		out = append(out, se.Values...)
	}
	return out
}

// barRect maps a bar spanning two y fractions to its screen rect.
// axisScale.At returns fractions from the plot's bottom (0) to its top
// (1), so the higher fraction is the rect's top edge.
func barRect(plot ui.Rect, x, w, f0, f1 float32) ui.Rect {
	lo, hi := min(f0, f1), max(f0, f1)
	return ui.Rect{X: x, Y: plot.Y + (1-hi)*plot.H, W: max(1, w), H: max(1, (hi-lo)*plot.H)}
}

// paintBar fills a bar with its data end rounded and its baseline
// square.
func paintBar(pt *ui.Painter, r ui.Rect, col ui.Color, radius float32, up bool) {
	radius = min(radius, r.W/2)
	if radius <= 0.5 || r.H <= radius+0.5 {
		pt.Fill(r, col, 0)
		return
	}
	var path ui.Path
	if up {
		path.MoveTo(r.X, r.Y+r.H).LineTo(r.X, r.Y+radius).
			QuadTo(r.X, r.Y, r.X+radius, r.Y).
			LineTo(r.X+r.W-radius, r.Y).
			QuadTo(r.X+r.W, r.Y, r.X+r.W, r.Y+radius).
			LineTo(r.X+r.W, r.Y+r.H).Close()
	} else {
		path.MoveTo(r.X, r.Y).LineTo(r.X, r.Y+r.H-radius).
			QuadTo(r.X, r.Y+r.H, r.X+radius, r.Y+r.H).
			LineTo(r.X+r.W-radius, r.Y+r.H).
			QuadTo(r.X+r.W, r.Y+r.H, r.X+r.W, r.Y+r.H-radius).
			LineTo(r.X+r.W, r.Y).Close()
	}
	pt.FillPath(&path, col)
}

func paintBars(pt *ui.Painter, r ui.Rect, p *theme.Palette, spec *mdchart.Spec) {
	legendLabels, legendColors := chartLegendItems(spec, p)
	paintLegend(pt, r, p, legendLabels, legendColors, "bars")
	plot := chartPlotRect(r, spec, len(legendLabels) > 1)
	vals := chartValues(spec)
	y, ok := chartAxisScale(spec, vals, spec.Marks, true)
	if !ok {
		return
	}
	chartDrawYAxis(pt, p, spec, y, plot)
	band := chart.NewBand(spec.Labels...).Padding(0.2, 0.1)
	chartXLabels(pt, p, spec.Labels, plot, band.At)
	colors := seriesColors(p)
	zeroFrac := y.At(0)
	if spec.YLog {
		zeroFrac = 0
	}
	zeroY := plot.Y + (1-zeroFrac)*plot.H
	pt.Line(plot.X, zeroY, plot.X+plot.W, zeroY, 1, p.Border)
	drawBar := func(x, w float32, v float64, col ui.Color) {
		if !y.Valid(v) {
			return
		}
		paintBar(pt, barRect(plot, x, w, zeroFrac, y.At(v)), col, 4, v >= 0)
	}
	nSeries := len(spec.Series)
	for i := range spec.Labels {
		span := band.Band(i)
		bx := plot.X + span.Lo*plot.W
		bw := (span.Hi - span.Lo) * plot.W
		if nSeries == 1 {
			if i < len(spec.Series[0].Values) {
				drawBar(bx+bw*0.1, bw*0.8, spec.Series[0].Values[i], seriesAt(colors, p, 0))
			}
			continue
		}
		if spec.Stacked {
			pos, neg := 0.0, 0.0
			for si, se := range spec.Series {
				if i >= len(se.Values) {
					continue
				}
				v := se.Values[i]
				if !y.Valid(v) || spec.YLog && v <= 0 {
					continue
				}
				base, top := pos, pos+v
				if v < 0 {
					base, top = neg, neg+v
					neg = top
				} else {
					pos = top
				}
				y0, y1 := y.At(base), y.At(top)
				if spec.YLog && base <= 0 {
					y0 = 0
				}
				seg := barRect(plot, bx+bw*0.15, bw*0.7, y0, y1)
				if base != 0 && seg.H > 4 {
					seg.H -= 2
					if v < 0 {
						seg.Y += 2
					}
				}
				paintBar(pt, seg, seriesAt(colors, p, si), 3, v >= 0)
			}
			continue
		}
		slot := bw / float32(nSeries)
		for si, se := range spec.Series {
			if i >= len(se.Values) {
				continue
			}
			drawBar(bx+float32(si)*slot+slot*0.12, slot*0.76, se.Values[i], seriesAt(colors, p, si))
		}
	}
	paintChartMarks(pt, p, spec, y, plot)
	if px, py, in := pt.Pointer(); in && px >= plot.X && px <= plot.X+plot.W && py >= plot.Y && py <= plot.Y+plot.H {
		if idx, ok := band.Index((px - plot.X) / plot.W); ok && idx < len(spec.Labels) {
			span := band.Band(idx)
			pt.Fill(ui.Rect{
				X: plot.X + span.Lo*plot.W, Y: plot.Y,
				W: (span.Hi - span.Lo) * plot.W, H: plot.H,
			}, p.Foreground.Alpha(0.045), 4)
			rows := []tipRow{}
			for si, se := range spec.Series {
				if idx >= len(se.Values) || !y.Valid(se.Values[idx]) {
					continue
				}
				label := se.Label
				if label == "" && len(spec.Series) > 1 {
					label = "Series " + strconv.Itoa(si+1)
				}
				rows = append(rows, tipRow{
					Label: label,
					Value: chartValueLabel(se.Values[idx], spec.Unit, spec.YLog),
					Col:   seriesAt(colors, p, si),
					Key:   's',
				})
			}
			chartTooltip(pt, p, r, px, py, spec.Labels[idx], rows)
		}
	}
}

func paintLines(pt *ui.Painter, r ui.Rect, p *theme.Palette, spec *mdchart.Spec) {
	legendLabels, legendColors := chartLegendItems(spec, p)
	paintLegend(pt, r, p, legendLabels, legendColors, spec.Kind)
	plot := chartPlotRect(r, spec, len(legendLabels) > 1)
	y, ok := chartAxisScale(spec, chartValues(spec), spec.Marks, true)
	if !ok {
		return
	}
	chartDrawYAxis(pt, p, spec, y, plot)
	n := len(spec.Labels)
	for _, se := range spec.Series {
		n = max(n, len(se.Values))
	}
	xAt := func(i int) float32 {
		if n <= 1 {
			return 0.5
		}
		return float32(i) / float32(n-1)
	}
	chartXLabels(pt, p, spec.Labels, plot, xAt)
	colors := seriesColors(p)
	for si, se := range spec.Series {
		col := seriesAt(colors, p, si)
		if spec.Kind == "area" {
			baseFrac := y.At(0)
			if spec.YLog {
				baseFrac = 0
			}
			baseY := plot.Y + (1-baseFrac)*plot.H
			var area ui.Path
			started := false
			hasArea := false
			lastX := float32(0)
			for i, v := range se.Values {
				if !y.Valid(v) {
					if started {
						area.LineTo(lastX, baseY).Close()
						started = false
					}
					continue
				}
				x, yp := plot.X+xAt(i)*plot.W, plot.Y+(1-y.At(v))*plot.H
				if !started {
					area.MoveTo(x, baseY).LineTo(x, yp)
					started = true
				} else {
					area.LineTo(x, yp)
				}
				hasArea = true
				lastX = x
			}
			if started {
				area.LineTo(lastX, baseY).Close()
			}
			if hasArea {
				pt.FillPathGradient(&area, ui.LinearGradient{
					Angle: 180,
					Stops: []ui.GradientStop{{Color: col.Alpha(0.10), At: 0}, {Color: col.Alpha(0.01), At: 1}},
				})
			}
		}
		var line ui.Path
		started := false
		hasLine := false
		for i, v := range se.Values {
			if !y.Valid(v) {
				started = false
				continue
			}
			x, yp := plot.X+xAt(i)*plot.W, plot.Y+(1-y.At(v))*plot.H
			if !started {
				line.MoveTo(x, yp)
				started = true
			} else {
				line.LineTo(x, yp)
			}
			hasLine = true
		}
		if hasLine {
			pt.StrokePath(&line, 2, col)
		}
		if len(se.Values) <= 24 {
			for i, v := range se.Values {
				if !y.Valid(v) {
					continue
				}
				mx, my := plot.X+xAt(i)*plot.W, plot.Y+(1-y.At(v))*plot.H
				pt.FillCircle(mx, my, 4.5, p.Card)
				pt.FillCircle(mx, my, 2.5, col)
			}
		}
	}
	paintChartMarks(pt, p, spec, y, plot)
	if spec.Last && len(spec.Series) == 1 {
		se := spec.Series[0]
		for i := len(se.Values) - 1; i >= 0; i-- {
			if y.Valid(se.Values[i]) {
				paintText(pt, chartValueLabel(se.Values[i], spec.Unit, spec.YLog), plot.X+plot.W-4, plot.Y+12, 11, 600, p.Foreground, "right")
				break
			}
		}
	}
	if px, py, in := pt.Pointer(); in && px >= plot.X && px <= plot.X+plot.W && py >= plot.Y && py <= plot.Y+plot.H && n > 0 {
		idx := int(math.Round(float64((px - plot.X) / plot.W * float32(max(1, n-1)))))
		idx = max(0, min(n-1, idx))
		x := plot.X + xAt(idx)*plot.W
		paintDashedLine(pt, x, plot.Y, x, plot.Y+plot.H, 1, 4, 4, p.Foreground.Alpha(0.25))
		title := ""
		if idx < len(spec.Labels) {
			title = spec.Labels[idx]
		} else {
			title = strconv.Itoa(idx)
		}
		rows := []tipRow{}
		for si, se := range spec.Series {
			if idx >= len(se.Values) || !y.Valid(se.Values[idx]) {
				continue
			}
			yp := plot.Y + (1-y.At(se.Values[idx]))*plot.H
			col := seriesAt(colors, p, si)
			pt.FillCircle(x, yp, 6, col.Alpha(0.22))
			pt.FillCircle(x, yp, 4.5, p.Card)
			pt.FillCircle(x, yp, 3, col)
			rows = append(rows, tipRow{
				Label: se.Label,
				Value: chartValueLabel(se.Values[idx], spec.Unit, spec.YLog),
				Col:   col,
				Key:   'l',
			})
		}
		chartTooltip(pt, p, r, px, py, title, rows)
	}
}

func paintSpark(pt *ui.Painter, r ui.Rect, p *theme.Palette, spec *mdchart.Spec) {
	plot := ui.Rect{X: r.X + 8, Y: r.Y + 8, W: max(10, r.W-16), H: max(10, r.H-16)}
	if len(spec.Series) == 0 || len(spec.Series[0].Values) == 0 {
		return
	}
	vals := spec.Series[0].Values
	y, ok := chartAxisScale(spec, vals, nil, true)
	if !ok {
		return
	}
	colors := seriesColors(p)
	col := seriesAt(colors, p, 0)
	n := len(vals)
	step := plot.W / float32(n)
	barW := max(1, step*0.72)
	zeroFrac := y.At(0)
	if spec.YLog {
		zeroFrac = 0
	}
	for i, v := range vals {
		if !y.Valid(v) {
			continue
		}
		pt.Fill(barRect(plot, plot.X+float32(i)*step+(step-barW)/2, barW, zeroFrac, y.At(v)), col, 2)
	}
	if px, py, in := pt.Pointer(); in && px >= plot.X && px <= plot.X+plot.W && py >= plot.Y && py <= plot.Y+plot.H {
		idx := int((px - plot.X) / max(1, step))
		if idx >= 0 && idx < n && y.Valid(vals[idx]) {
			label := ""
			if idx < len(spec.Labels) {
				label = spec.Labels[idx]
			}
			chartTooltip(pt, p, r, px, py, label, []tipRow{{
				Value: chartValueLabel(vals[idx], spec.Unit, spec.YLog),
				Col:   col,
				Key:   's',
			}})
		}
	}
}

type chartSlice struct {
	label string
	value float64
	col   ui.Color
}

func chartDonutSlices(spec *mdchart.Spec, p *theme.Palette) ([]chartSlice, float64) {
	colors := seriesColors(p)
	var segs []chartSlice
	total := 0.0
	if len(spec.Series) == 1 {
		se := spec.Series[0]
		for i, v := range se.Values {
			if math.IsNaN(v) || v < 0 {
				continue
			}
			label := ""
			if i < len(se.Titles) {
				label = se.Titles[i]
			} else if i < len(spec.Labels) {
				label = spec.Labels[i]
			} else {
				label = strconv.Itoa(i + 1)
			}
			segs = append(segs, chartSlice{label, v, seriesAt(colors, p, i)})
			total += v
		}
	} else {
		for i, se := range spec.Series {
			v := 0.0
			if len(se.Values) > 0 && !math.IsNaN(se.Values[0]) {
				v = se.Values[0]
			}
			if v < 0 {
				v = 0
			}
			label := se.Label
			if label == "" {
				label = "Series " + strconv.Itoa(i+1)
			}
			segs = append(segs, chartSlice{label, v, seriesAt(colors, p, i)})
			total += v
		}
	}
	return segs, total
}

func arcPath(cx, cy, radius, start, end float32) *ui.Path {
	path := &ui.Path{}
	steps := max(12, int(math.Ceil(math.Abs(float64(end-start))/0.06)))
	for i := 0; i <= steps; i++ {
		a := start + (end-start)*float32(i)/float32(steps)
		x := cx + radius*float32(math.Cos(float64(a)))
		y := cy + radius*float32(math.Sin(float64(a)))
		if i == 0 {
			path.MoveTo(x, y)
		} else {
			path.LineTo(x, y)
		}
	}
	return path
}

func paintDonut(pt *ui.Painter, r ui.Rect, p *theme.Palette, spec *mdchart.Spec) {
	segs, total := chartDonutSlices(spec, p)
	wide := r.W >= 360
	cx, cy := r.X+r.W/2, r.Y+r.H*0.44
	outer := min(r.W, r.H) * 0.34
	if wide {
		cx, cy = r.X+r.W*0.30, r.Y+r.H/2
		outer = min(r.H*0.39, r.W*0.20)
	}
	inner := outer * 0.68
	if spec.Pie {
		inner = 0
	}
	if total <= 0 {
		if !spec.Pie {
			pt.StrokePath(arcPath(cx, cy, (outer+inner)/2, 0, 2*math.Pi), outer-inner, p.Border.Alpha(0.4))
		} else {
			pt.FillCircle(cx, cy, outer, p.Border.Alpha(0.4))
		}
		paintText(pt, "0", cx, cy+5, 18, 600, p.Foreground, "center")
	} else {
		if !spec.Pie {
			pt.StrokePath(arcPath(cx, cy, (outer+inner)/2, 0, 2*math.Pi), outer-inner, p.Border.Alpha(0.28))
		}
		start := float32(-math.Pi / 2)
		gap := float32(0.03)
		if len(segs) == 1 {
			gap = 0
		}
		for _, s := range segs {
			sweep := float32(s.value/total) * 2 * float32(math.Pi)
			a0, a1 := start+gap/2, start+sweep-gap/2
			if a1 > a0 {
				if spec.Pie {
					path := &ui.Path{}
					path.MoveTo(cx, cy)
					steps := max(12, int(math.Ceil(math.Abs(float64(a1-a0))/0.06)))
					for i := 0; i <= steps; i++ {
						a := a0 + (a1-a0)*float32(i)/float32(steps)
						path.LineTo(cx+outer*float32(math.Cos(float64(a))), cy+outer*float32(math.Sin(float64(a))))
					}
					path.Close()
					pt.FillPath(path, s.col)
				} else {
					pt.StrokePath(arcPath(cx, cy, (outer+inner)/2, a0, a1), outer-inner, s.col)
				}
			}
			start += sweep
		}
		totalText := spec.Total
		if totalText == "" {
			totalText = formatFloat(total)
		}
		paintText(pt, totalText, cx, cy+6, 19, 600, p.Foreground, "center")
	}
	if spec.Caption != "" {
		paintText(pt, spec.Caption, cx, cy+24, 10, 400, p.MutedForeground, "center")
	}
	legX, legY := r.X+r.W*0.56, r.Y+28
	if !wide {
		legX, legY = r.X+r.W*0.60, r.Y+18
	}
	for i, s := range segs {
		if i >= 10 {
			break
		}
		y := legY + float32(i)*20
		pt.Fill(ui.Rect{X: legX, Y: y - 7, W: 7.5, H: 7.5}, s.col, 2.5)
		paintText(pt, s.label, legX+14, y, 11, 500, p.Foreground, "left")
		valStr := formatFloat(s.value) + spec.Unit
		if total > 0 {
			pct := formatFloat(s.value/total*100) + "%"
			paintText(pt, pct, r.X+r.W-12, y, 10.5, 400, p.MutedForeground, "right")
			paintText(pt, valStr, r.X+r.W-64, y, 11, 600, p.Foreground.Alpha(0.88), "right")
		} else {
			paintText(pt, valStr, r.X+r.W-12, y, 11, 500, p.MutedForeground, "right")
		}
	}
	if px, py, in := pt.Pointer(); in && total > 0 {
		dx, dy := px-cx, py-cy
		dist := float32(math.Hypot(float64(dx), float64(dy)))
		if dist <= outer+2 && (spec.Pie || dist >= inner-2) {
			ang := float32(math.Atan2(float64(dy), float64(dx)))
			rel := ang + math.Pi/2
			for rel < 0 {
				rel += 2 * math.Pi
			}
			for rel >= 2*math.Pi {
				rel -= 2 * math.Pi
			}
			cum := float32(0)
			for _, s := range segs {
				sweep := float32(s.value/total) * 2 * math.Pi
				if rel >= cum && rel <= cum+sweep {
					pct := 0.0
					if total > 0 {
						pct = s.value / total * 100
					}
					chartTooltip(pt, p, r, px, py, s.label, []tipRow{{
						Label: formatFloat(pct) + "%",
						Value: formatFloat(s.value) + spec.Unit,
						Col:   s.col,
						Key:   'd',
					}})
					break
				}
				cum += sweep
			}
		}
	}
}

func paintHeatmap(pt *ui.Painter, r ui.Rect, p *theme.Palette, spec *mdchart.Spec) {
	rows, cols, cells := len(spec.Rows), len(spec.Cols), spec.Cells
	if rows == 0 || cols == 0 {
		return
	}
	plot := ui.Rect{X: r.X + 74, Y: r.Y + 24, W: max(20, r.W-86), H: max(20, r.H-34)}
	var vals []float64
	for _, row := range cells {
		for _, v := range row {
			if !math.IsNaN(v) {
				vals = append(vals, v)
			}
		}
	}
	lo, hi := chart.Extent(vals...)
	colors := seriesColors(p)
	base := seriesAt(colors, p, 0)
	cw, ch := plot.W/float32(cols), plot.H/float32(rows)
	for ri, row := range cells {
		y := plot.Y + float32(ri)*ch
		paintText(pt, spec.Rows[ri], plot.X-8, y+ch/2+3.5, 10.5, 400, p.MutedForeground, "right")
		for ci, v := range row {
			if ci >= cols || math.IsNaN(v) {
				continue
			}
			norm := float32(0)
			if hi > lo {
				norm = float32((v - lo) / (hi - lo))
			}
			level := 0
			switch {
			case norm > 0.75:
				level = 4
			case norm > 0.5:
				level = 3
			case norm > 0.25:
				level = 2
			case norm > 0:
				level = 1
			}
			col := p.Muted.Alpha(0.3)
			if level > 0 {
				col = base.Alpha(0.18 + 0.18*float32(level))
			}
			pt.Fill(ui.Rect{X: plot.X + float32(ci)*cw + 1, Y: y + 1, W: max(1, cw-2), H: max(1, ch-2)}, col, 3)
		}
	}
	step := max(1, (cols+5)/6)
	for ci, col := range spec.Cols {
		if ci%step == 0 {
			paintText(pt, col, plot.X+(float32(ci)+0.5)*cw, plot.Y-7, 10, 400, p.MutedForeground, "center")
		}
	}
	if px, py, in := pt.Pointer(); in && px >= plot.X && px <= plot.X+plot.W && py >= plot.Y && py <= plot.Y+plot.H {
		ci := int((px - plot.X) / max(1, cw))
		ri := int((py - plot.Y) / max(1, ch))
		if ri >= 0 && ri < len(cells) && ci >= 0 && ci < len(cells[ri]) && !math.IsNaN(cells[ri][ci]) {
			chartTooltip(pt, p, r, px, py, spec.Rows[ri]+" · "+spec.Cols[ci], []tipRow{{
				Value: formatFloat(cells[ri][ci]),
			}})
		}
	}
}

func paintScatter(pt *ui.Painter, r ui.Rect, p *theme.Palette, spec *mdchart.Spec) {
	legendLabels, legendColors := chartLegendItems(spec, p)
	paintLegend(pt, r, p, legendLabels, legendColors, "scatter")
	plot := chartPlotRect(r, spec, len(legendLabels) > 1)
	x, y, ok := chartScatterScales(spec)
	if !ok {
		return
	}
	points := mdchart.ScatterPoints(spec)
	chartDrawYAxis(pt, p, spec, y, plot)
	for _, tick := range x.Ticks(5) {
		xp := plot.X + tick.At*plot.W
		pt.Line(xp, plot.Y, xp, plot.Y+plot.H, 1, p.Border.Alpha(0.55))
		paintText(pt, tick.Label, xp, plot.Y+plot.H+16, 10, 400, p.MutedForeground, "center")
	}
	colors := seriesColors(p)
	groups := map[string]int{}
	for _, q := range points {
		g := q.Group
		if g == "" {
			g = q.Token
		}
		if _, ok := groups[g]; !ok {
			groups[g] = len(groups)
		}
	}
	dim := make([]bool, len(points))
	if spec.Frontier != "" {
		for i, a := range points {
			for j, b := range points {
				if i == j {
					continue
				}
				better := false
				switch spec.Frontier {
				case "up-left":
					better = b.X <= a.X && b.Y >= a.Y && (b.X < a.X || b.Y > a.Y)
				case "up-right":
					better = b.X >= a.X && b.Y >= a.Y && (b.X > a.X || b.Y > a.Y)
				case "down-left":
					better = b.X <= a.X && b.Y <= a.Y && (b.X < a.X || b.Y < a.Y)
				case "down-right":
					better = b.X >= a.X && b.Y <= a.Y && (b.X > a.X || b.Y < a.Y)
				}
				if better {
					dim[i] = true
					break
				}
			}
		}
	}
	for i, q := range points {
		g := q.Group
		if g == "" {
			g = q.Token
		}
		gi := groups[g]
		col := seriesAt(colors, p, gi)
		if dim[i] {
			col = col.Alpha(0.35)
		}
		qx, qy := plot.X+x.At(q.X)*plot.W, plot.Y+(1-y.At(q.Y))*plot.H
		pt.FillCircle(qx, qy, 5.5, p.Card)
		pt.FillCircle(qx, qy, 3.5, col)
	}
	if px, py, in := pt.Pointer(); in && px >= plot.X-8 && px <= plot.X+plot.W+8 && py >= plot.Y-8 && py <= plot.Y+plot.H+8 {
		best, bd := -1, float32(14)
		for i, q := range points {
			qx, qy := plot.X+x.At(q.X)*plot.W, plot.Y+(1-y.At(q.Y))*plot.H
			d := float32(math.Hypot(float64(px-qx), float64(py-qy)))
			if d < bd {
				best, bd = i, d
			}
		}
		if best >= 0 {
			q := points[best]
			label := q.Label
			if label == "" {
				label = q.ID
			}
			if label == "" {
				label = "Point"
			}
			chartTooltip(pt, p, r, px, py, label, []tipRow{
				{Label: "x", Value: chartValueLabel(q.X, "", spec.XLog)},
				{Label: "y", Value: chartValueLabel(q.Y, spec.Unit, spec.YLog)},
			})
		}
	}
}
