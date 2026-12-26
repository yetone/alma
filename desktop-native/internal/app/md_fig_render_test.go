package app

import (
	"fmt"
	"image"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/mdchart"
	"github.com/yetone/alma/desktop-native/internal/mdmesh"
	"github.com/yetone/alma/desktop-native/internal/mdtikz"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func chartPixelTest(t *testing.T, src string, w, h int) (*image.RGBA, *theme.Palette) {
	t.Helper()
	spec, ok := mdchart.Parse(src)
	if !ok {
		t.Fatalf("parse failed: %s", src)
	}
	a := New()
	t.Cleanup(a.Close)
	var pal *theme.Palette
	tt := ui.NewTester(func(c *ui.Context) {
		pal = a.palette(c)
		ui.Box(c).Fill().Draw(func(pt *ui.Painter, r ui.Rect) {
			paintChart(pt, r, pal, spec)
		})
	}, w, h)
	return tt.Image(), pal
}

func pixelNear(img *image.RGBA, x, y int, c ui.Color) bool {
	r, g, b, a := img.At(x, y).RGBA()
	dr, dg, db := int(r>>8)-int(c.R), int(g>>8)-int(c.G), int(b>>8)-int(c.B)
	if dr < 0 {
		dr = -dr
	}
	if dg < 0 {
		dg = -dg
	}
	if db < 0 {
		db = -db
	}
	return dr <= 12 && dg <= 12 && db <= 12 && a>>8 >= 200
}

func TestMdFigChartBarGeometry(t *testing.T) {
	plot := ui.Rect{X: 0, Y: 10, W: 200, H: 300}
	r := barRect(plot, 5, 20, 0, 1.0/3)
	if math.Abs(float64(r.Y-(10+(1-1.0/3)*300))) > 0.01 || math.Abs(float64(r.H-100)) > 0.01 {
		t.Fatalf("bar rect for 1 in 0..3 = %+v", r)
	}
	neg := barRect(plot, 5, 20, 0.5, 0.25)
	if math.Abs(float64(neg.Y-(10+150))) > 0.01 || math.Abs(float64(neg.H-75)) > 0.01 {
		t.Fatalf("negative bar rect = %+v", neg)
	}

	canvas := ui.Rect{X: 0, Y: 0, W: 400, H: 300}
	// Plain bars: series [1,3] on an explicit 0..3 axis; bar 1 fills the
	// lower third of the plot, bar 3 the whole plot.
	src := `{"kind":"bars","labels":["A","B"],"series":[1,3],"min":0,"max":3}`
	img, pal := chartPixelTest(t, src, 400, 300)
	colors := seriesColors(pal)
	spec, _ := mdchart.Parse(src)
	plot = chartPlotRect(canvas, spec, false)
	band := chart.NewBand("A", "B").Padding(0.2, 0.1)
	ax := int(plot.X + band.At(0)*plot.W)
	bx := int(plot.X + band.At(1)*plot.W)
	topA := int(plot.Y + (1-1.0/3)*plot.H)
	if !pixelNear(img, ax, topA+10, colors[0]) || !pixelNear(img, ax, int(plot.Y+plot.H)-4, colors[0]) {
		t.Fatalf("bar 1 does not fill the lower third (top=%d)", topA)
	}
	if pixelNear(img, ax, topA-10, colors[0]) || pixelNear(img, ax, int(plot.Y)+20, colors[0]) {
		t.Fatal("bar 1 drawn at the top of the plot")
	}
	if !pixelNear(img, bx, int(plot.Y)+20, colors[0]) || !pixelNear(img, bx, int(plot.Y+plot.H)-4, colors[0]) {
		t.Fatal("bar 3 does not fill the plot")
	}

	// Stacked: s1=1, s2=3 on 0..4; s1 sits on the baseline, s2 above it.
	src = `{"kind":"bars","labels":["A"],"stacked":true,"min":0,"max":4,"series":[{"label":"s1","values":[1]},{"label":"s2","values":[3]}]}`
	img, pal = chartPixelTest(t, src, 400, 300)
	colors = seriesColors(pal)
	spec, _ = mdchart.Parse(src)
	plot = chartPlotRect(canvas, spec, true)
	cx := int(plot.X + chart.NewBand("A").Padding(0.2, 0.1).At(0)*plot.W)
	if !pixelNear(img, cx, int(plot.Y+plot.H)-10, colors[0]) {
		t.Fatal("stacked bottom segment missing at baseline")
	}
	if pixelNear(img, cx, int(plot.Y+plot.H)-10, colors[1]) {
		t.Fatal("stacked bottom segment holds the upper series color")
	}
	if !pixelNear(img, cx, int(plot.Y)+60, colors[1]) || pixelNear(img, cx, int(plot.Y)+60, colors[0]) {
		t.Fatal("stacked top segment missing or flipped")
	}

	// Spark: [1,3] on 0..3; first bar fills the bottom third only.
	src = `{"kind":"spark","series":[1,3],"min":0,"max":3}`
	img, pal = chartPixelTest(t, src, 400, 300)
	colors = seriesColors(pal)
	plot = ui.Rect{X: 8, Y: 8, W: 384, H: 284}
	step := plot.W / 2
	barW := step * 0.72
	x0 := int(plot.X + (step-barW)/2 + barW/2)
	x1 := x0 + int(step)
	if !pixelNear(img, x0, int(plot.Y+(1-1.0/3)*plot.H)+10, colors[0]) || !pixelNear(img, x0, int(plot.Y+plot.H)-4, colors[0]) {
		t.Fatal("spark bar 1 does not fill the lower third")
	}
	if pixelNear(img, x0, int(plot.Y)+20, colors[0]) {
		t.Fatal("spark bar 1 drawn at the top of the plot")
	}
	if !pixelNear(img, x1, int(plot.Y)+20, colors[0]) {
		t.Fatal("spark bar 3 does not reach the top")
	}
}

func testView(t *testing.T, src string, o *markdown.Options, w, h int) *ui.Tester {
	t.Helper()
	return ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Padding(20).Selectable().Children(func() {
			markdown.View(c, src, o)
		})
	}, w, h)
}

func TestMdFigDiffParseAndRender(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\nindex 1..2\n--- a/a.go\n+++ b/a.go\n@@ -1,3 +1,3 @@\n context\n-old line\n+new line\n"
	files := parseDiff("", diff)
	if len(files) != 1 || files[0].path != "a.go" {
		t.Fatalf("files = %+v", files)
	}
	h := files[0].hunks[0]
	if h.oldStart != 1 || h.newStart != 1 || len(h.lines) != 3 {
		t.Fatalf("hunk = %+v", h)
	}
	if h.lines[0].oldNo != 1 || h.lines[1].oldNo != 2 || h.lines[1].newNo != 0 || h.lines[2].newNo != 2 {
		t.Fatalf("line numbers = %+v", h.lines)
	}
	if h.lines[1].hlStart < 0 || h.lines[2].hlStart < 0 {
		t.Fatalf("word emphasis missing: %+v", h.lines)
	}

	multi := "--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+b\n--- a/b.go\n+++ b/b.go\n@@ -2 +2 @@\n-c\n+d\n"
	if fs := parseDiff("", multi); len(fs) != 2 || fs[0].path != "a.go" || fs[1].path != "b.go" {
		t.Fatalf("multi files = %+v", fs)
	}
	if fs := parseDiff("", "just text\nno hunks\n"); fs != nil {
		t.Fatalf("non-diff parsed: %+v", fs)
	}

	a := New()
	t.Cleanup(a.Close)
	var ms *msgUIState
	_ = ui.NewTester(func(c *ui.Context) {
		ms = a.msgMarkdown(a.palette(c))
		ui.Text(c, "ok")
	}, 400, 100)
	src := "```diff\n" + diff + "```\n"
	tt := testView(t, src, &ms.prose, 800, 500)
	for _, want := range []string{"a.go", "Unified", "Split", "old line", "new line"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in %q", want, tt.Texts())
		}
	}
	if err := tt.Click("Split"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("old line") || !tt.HasText("new line") {
		t.Fatalf("split view missing text: %q", tt.Texts())
	}
	fallback := testView(t, "```diff\nnot a diff\n```\n", &ms.prose, 600, 300)
	if !fallback.HasText("not a diff") {
		t.Fatalf("fallback missing source: %q", fallback.Texts())
	}
}

func TestMdFigChartsAllKinds(t *testing.T) {
	specs := map[string]string{
		"bars":    `{"kind":"bars","title":"Bars","labels":["A","B"],"series":[1,3]}`,
		"line":    `{"kind":"line","title":"Line","labels":["A","B","C"],"series":[1,4,2]}`,
		"area":    `{"kind":"area","title":"Area","labels":["A","B"],"series":[2,5]}`,
		"donut":   `{"kind":"donut","title":"Donut","series":[{"label":"a","value":2},{"label":"b","value":3}]}`,
		"spark":   `{"kind":"spark","title":"Spark","series":[1,2,3]}`,
		"heatmap": `{"kind":"heatmap","title":"Heat","rows":["r1","r2"],"cells":[[0,2],[4,1]]}`,
		"scatter": `{"kind":"scatter","title":"Scatter","points":[{"id":"a","x":1,"y":2},{"id":"b","x":3,"y":4}]}`,
	}
	a := New()
	t.Cleanup(a.Close)
	var ms *msgUIState
	_ = ui.NewTester(func(c *ui.Context) {
		ms = a.msgMarkdown(a.palette(c))
		ui.Text(c, "ok")
	}, 400, 100)
	for kind, src := range specs {
		t.Run(kind, func(t *testing.T) {
			spec, ok := mdchart.Parse(src)
			if !ok {
				t.Fatalf("parse failed: %s", src)
			}
			if kind == "bars" && spec.Kind != "bars" || kind == "donut" && spec.Kind != "donut" {
				t.Fatalf("kind = %q", spec.Kind)
			}
			md := "```chart\n" + src + "\n```\n"
			tt := testView(t, md, &ms.prose, 700, 500)
			if !tt.HasText("Chart: " + spec.Kind) {
				t.Fatalf("chart canvas missing: %q", tt.Texts())
			}
			if !tt.HasText("Source") || !tt.HasText("Copy") {
				t.Fatalf("controls missing: %q", tt.Texts())
			}
		})
	}
	yaml := `kind: bars
title: YAML chart
labels: [Jan, Feb]
series:
  - label: API
    values: [10, 20]
`
	spec, ok := mdchart.Parse(yaml)
	if !ok || len(spec.Series) != 1 || spec.Series[0].Label != "API" || len(spec.Series[0].Values) != 2 {
		t.Fatalf("YAML chart = %+v, %v", spec, ok)
	}
	extra := []string{
		`{"kind":"line","labels":["a","b","c"],"series":[1,null,3],"marks":[2],"unit":"ms"}`,
		`{"kind":"bars","labels":["a","b"],"stacked":true,"series":[{"label":"api","values":[1,2]},{"label":"web","values":[3,4]}]}`,
		`{"kind":"pie","series":[{"label":"a","value":1},{"label":"b","value":2}]}`,
		`{"kind":"sparkline","series":[0,2,1]}`,
	}
	for _, src := range extra {
		if _, ok := mdchart.Parse(src); !ok {
			t.Errorf("parse extra chart failed: %s", src)
		}
		tt := testView(t, "```chart\n"+src+"\n```\n", &ms.prose, 700, 500)
		if !tt.HasText("Source") {
			t.Errorf("extra chart did not render: %s", src)
		}
	}
	bad := testView(t, "```chart\n{not json\n```\n", &ms.prose, 500, 300)
	if !bad.HasText("{not json") {
		t.Fatalf("invalid chart fallback = %q", bad.Texts())
	}
}

func TestMdFigChartLogAxes(t *testing.T) {
	spec, ok := mdchart.Parse(`{"kind":"line","title":"Log","labels":["a","b","c","d"],"series":[1,10,100,1000],"yLog":true}`)
	if !ok || !spec.YLog {
		t.Fatalf("yLog chart parse = %+v, %v", spec, ok)
	}
	y, ok := chartAxisScale(spec, chartValues(spec), spec.Marks, true)
	if !ok || !y.log {
		t.Fatalf("yLog scale = %+v, %v", y, ok)
	}
	if math.Abs(float64(y.At(10)-1.0/3.0)) > 0.02 || math.Abs(float64(y.At(100)-2.0/3.0)) > 0.02 {
		t.Fatalf("yLog mapping is not logarithmic: 10=%v 100=%v", y.At(10), y.At(100))
	}
	if ticks := y.Ticks(5); len(ticks) < 2 || ticks[0].Value != 1 || ticks[len(ticks)-1].Value != 1000 {
		t.Fatalf("yLog ticks = %+v", ticks)
	}

	spec, ok = mdchart.Parse(`{"kind":"bars","labels":["a","b","c"],"series":[10,0,-1],"yLog":true,"min":1,"max":100}`)
	if !ok || !spec.YLog {
		t.Fatalf("yLog bars parse = %+v, %v", spec, ok)
	}
	y, ok = chartAxisScale(spec, chartValues(spec), spec.Marks, true)
	if !ok || !y.Valid(10) || y.Valid(0) || y.Valid(-1) || math.Abs(float64(y.At(10)-0.5)) > 0.02 {
		t.Fatalf("yLog bars scale = %+v, ok=%v", y, ok)
	}

	spec, ok = mdchart.Parse(`{"kind":"scatter","xLog":true,"yLog":true,"points":[{"x":1,"y":1},{"x":10,"y":100},{"x":0,"y":5},{"x":5,"y":0}]}`)
	if !ok || !spec.XLog || !spec.YLog {
		t.Fatalf("log scatter parse = %+v, %v", spec, ok)
	}
	if pts := mdchart.ScatterPoints(spec); len(pts) != 2 {
		t.Fatalf("log scatter points = %+v", pts)
	}
	x, y, ok := chartScatterScales(spec)
	if !ok || !x.log || !y.log || math.Abs(float64(x.At(10)-1)) > 0.02 || math.Abs(float64(y.At(100)-1)) > 0.02 {
		t.Fatalf("log scatter scales = %+v %+v ok=%v", x, y, ok)
	}

	for _, src := range []string{
		`{"kind":"line","yLog":true,"series":[0,-1]}`,
		`{"kind":"line","xLog":true,"series":[1,10]}`,
		`{"kind":"donut","yLog":true,"series":[{"label":"a","value":1}]}`,
	} {
		if _, ok := mdchart.Parse(src); ok {
			t.Errorf("unsupported/invalid log chart parsed: %s", src)
		}
	}

	a := New()
	t.Cleanup(a.Close)
	var ms *msgUIState
	_ = ui.NewTester(func(c *ui.Context) {
		ms = a.msgMarkdown(a.palette(c))
		ui.Text(c, "ok")
	}, 400, 100)
	valid := testView(t, "```chart\n"+`{"kind":"line","title":"Log","labels":["a","b"],"series":[1,10],"yLog":true}`+"\n```\n", &ms.prose, 700, 500)
	if !valid.HasText("Chart: line") {
		t.Fatalf("valid yLog chart fell back: %q", valid.Texts())
	}
	fallback := testView(t, "```chart\n"+`{"kind":"line","yLog":true,"series":[0,-1]}`+"\n```\n", &ms.prose, 700, 500)
	if !fallback.HasText(`"yLog":true`) {
		t.Fatalf("invalid yLog chart did not fall back to source: %q", fallback.Texts())
	}
}

func TestMdFigDotGraphviz(t *testing.T) {
	dot := `digraph G {
  rankdir=LR;
  node [shape=box];
  subgraph cluster_core {
    a [label="API"];
    b [label="DB", shape=cylinder];
  }
  a -> b [label="uses"];
}`
	mer, ok := dotToMermaid(dot)
	if !ok {
		t.Fatal("DOT translation failed")
	}
	for _, want := range []string{"flowchart LR", "subgraph cluster_core", `["API"]`, `-->|"uses"|`} {
		if !strings.Contains(mer, want) {
			t.Fatalf("Mermaid missing %q:\n%s", want, mer)
		}
	}
	if _, ok := merParse(mer, merPalette(theme.Light())); !ok {
		t.Fatalf("merParse failed:\n%s", mer)
	}
	a := New()
	t.Cleanup(a.Close)
	var ms *msgUIState
	_ = ui.NewTester(func(c *ui.Context) {
		ms = a.msgMarkdown(a.palette(c))
		ui.Text(c, "ok")
	}, 400, 100)
	tt := testView(t, "```dot\n"+dot+"\n```\n", &ms.prose, 800, 500)
	if !tt.HasText("Graphviz") || !tt.HasText("Source") {
		t.Fatalf("DOT header missing: %q", tt.Texts())
	}
	if err := tt.Click("Source"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("rankdir=LR") {
		t.Fatalf("DOT source not shown: %q", tt.Texts())
	}
	if _, ok := dotToMermaid("graph { a -- b }"); !ok {
		t.Fatal("undirected DOT failed")
	}
}

func TestMdFigTikzAndLatexMath(t *testing.T) {
	tikz := `\begin{tikzpicture}[scale=1]
  \coordinate (A) at (0,0);
  \draw[->, thick, red!60] (A) -- (2,1);
  \draw[blue, dashed] (0,0) rectangle (1.5,1);
  \fill[green!20] (0,0) circle (0.4);
  \draw (2,0) ellipse (0.5 and 0.25);
  \draw (0,2) arc (0:90:0.8);
  \draw[step=0.5] (0,0) grid (1,1);
  \draw (0,0) .. controls (1,1) and (2,1) .. (3,0);
  \node[draw, circle] at (1.5,1.5) {$x$};
  \foreach \x in {1,2,3} { \node at (\x,2) {$\x$}; }
\end{tikzpicture}`
	svg, ok := mdtikz.Render(tikz)
	if !ok || !strings.HasPrefix(svg, "<svg") {
		t.Fatalf("TikZ SVG = %q, %v", svg, ok)
	}
	if !strings.Contains(svg, "<path") || !strings.Contains(svg, "<text") {
		t.Fatalf("TikZ SVG lacks drawing: %s", svg)
	}
	if strings.Count(svg, "<text") < 4 {
		t.Fatalf("foreach did not expand: %d texts", strings.Count(svg, "<text"))
	}
	if parsed, ok := cachedSVG(svg); !ok {
		t.Fatal("SVG did not parse")
	} else if w, h := parsed.Size(); w < 200 || h < 200 || w > 450 || h > 292 {
		t.Fatalf("TikZ fixture size = %.1fx%.1f, want a fitted panel-sized picture", w, h)
	}
	line := `\begin{tikzpicture}\draw (0,0) -- (2,1);\end{tikzpicture}`
	lineSVG, ok := mdtikz.Render(line)
	if !ok {
		t.Fatal("simple line TikZ failed")
	}
	parsed, ok := cachedSVG(lineSVG)
	if !ok {
		t.Fatal("simple line SVG did not parse")
	}
	lw, lh := parsed.Size()
	if lw < 150 || lh < 80 {
		t.Fatalf("line (0,0)--(2,1) rendered tiny: %.1fx%.1f", lw, lh)
	}
	if ratio := float64(lw-8) / float64(lh-8); math.Abs(ratio-2) > 0.05 {
		t.Fatalf("line (0,0)--(2,1) aspect = %.3f, want 2", ratio)
	}
	if _, ok := mdtikz.Render(`\begin{tikzpicture}\begin{axis}\draw (0,0)--(1,1);\end{axis}\end{tikzpicture}`); ok {
		t.Fatal("pgfplots axis should be unsupported")
	}
	extraTikz := `\begin{tikzpicture}
  \draw[<->] (30:1) -- (0:2);
  \draw[<-] (0,0) circle[radius=0.3];
  \foreach \x in {1,...,3} { \node[draw=red, fill=blue!20] at (\x,0) {A}; }
\end{tikzpicture}`
	if svg, ok := mdtikz.Render(extraTikz); !ok || strings.Count(svg, "<text") != 3 {
		t.Fatalf("extra TikZ failed: ok=%v svg=%s", ok, svg)
	}
	for _, bad := range []string{
		`\begin{tikzpicture}\draw (min(1),0) -- (1,1);\end{tikzpicture}`,
		`\begin{tikzpicture}\draw (max(1),0) -- (1,1);\end{tikzpicture}`,
		`\begin{tikzpicture}\draw (0,0) circle[radius=min(1)];\end{tikzpicture}`,
		`\begin{tikzpicture}\draw (0,0) plot coordinates {(1,1)};\end{tikzpicture}`,
		`\begin{tikzpicture}\draw (0,0) -- (1,1);\clip (0,0) rectangle (1,1);\end{tikzpicture}`,
		`\begin{tikzpicture}\useasboundingbox (0,0) rectangle (1,1);\end{tikzpicture}`,
		`\begin{tikzpicture}\matrix { \node {a}; };\end{tikzpicture}`,
		`\begin{tikzpicture}\foo;\end{tikzpicture}`,
		`\begin{tikzpicture}\foreach \x/\y in {1/a} { \node at (\x,0) {A}; }\end{tikzpicture}`,
		`\begin{tikzpicture}\begin{scope}[shift={(1,1)}]\draw (0,0)--(1,1);\end{scope}\end{tikzpicture}`,
		`\begin{tikzpicture}\draw (0,0) to[bend left] (1,0);\end{tikzpicture}`,
	} {
		if _, ok := mdtikz.Render(bad); ok {
			t.Errorf("unsupported TikZ did not fail closed: %s", bad)
		}
	}
	for _, good := range []string{
		`\begin{tikzpicture}\draw (min(2,1),0) -- (1,1);\end{tikzpicture}`,
		`\begin{tikzpicture}\tikzset{every node/.style={draw}}\draw (0,0)--(1,1);\end{tikzpicture}`,
		`\begin{tikzpicture}\color{red}\draw (0,0)--(1,1);\end{tikzpicture}`,
		`\begin{tikzpicture}\begin{scope}[red]\draw (0,0)--(1,1);\end{scope}\end{tikzpicture}`,
	} {
		if _, ok := mdtikz.Render(good); !ok {
			t.Errorf("supported TikZ failed: %s", good)
		}
	}

	a := New()
	t.Cleanup(a.Close)
	var ms *msgUIState
	_ = ui.NewTester(func(c *ui.Context) {
		ms = a.msgMarkdown(a.palette(c))
		ui.Text(c, "ok")
	}, 400, 100)
	tt := testView(t, "```tikz\n"+tikz+"\n```\n", &ms.prose, 800, 600)
	if !tt.HasText("TikZ") || !tt.HasText("Source") {
		t.Fatalf("TikZ header missing: %q", tt.Texts())
	}
	if err := tt.Click("Source"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(`\begin{tikzpicture}`) {
		t.Fatalf("TikZ source not shown: %q", tt.Texts())
	}
	latex := "```latex\n\\begin{tikzpicture}\n\\draw (0,0) -- (1,1);\n\\end{tikzpicture}\n```\n"
	lt := testView(t, latex, &ms.prose, 700, 500)
	if !lt.HasText("LaTeX · TikZ") {
		t.Fatalf("latex picture header: %q", lt.Texts())
	}
	mathFence := testView(t, "```math\nx^2 + y^2 = z^2\n```\n", &ms.prose, 600, 300)
	if !mathFence.HasText("x^2 + y^2 = z^2") {
		t.Fatalf("math fence missing: %q", mathFence.Texts())
	}
	latexMath := testView(t, "```tex\n\\frac{a}{b}\n```\n", &ms.prose, 600, 300)
	if !latexMath.HasText(`\frac{a}{b}`) {
		t.Fatalf("latex math fence missing: %q", latexMath.Texts())
	}
	unsupported := testView(t, "```tikz\n\\begin{tikzpicture}\\begin{axis}\\end{axis}\\end{tikzpicture}\n```\n", &ms.prose, 600, 300)
	if !unsupported.HasText(`\begin{axis}`) {
		t.Fatalf("unsupported TikZ fallback: %q", unsupported.Texts())
	}
	singleArg := testView(t, "```tikz\n\\begin{tikzpicture}\\draw (min(1),0) -- (1,1);\\end{tikzpicture}\n```\n", &ms.prose, 600, 300)
	if !singleArg.HasText("min(1)") {
		t.Fatalf("single-arg min did not fall back to source: %q", singleArg.Texts())
	}
	unknownPath := testView(t, "```tikz\n\\begin{tikzpicture}\\draw (0,0) plot coordinates {(1,1)};\\end{tikzpicture}\n```\n", &ms.prose, 600, 300)
	if !unknownPath.HasText("plot coordinates") {
		t.Fatalf("unknown path op did not fall back to source: %q", unknownPath.Texts())
	}
}

func TestMdFig3DMeshes(t *testing.T) {
	obj := "v 0 0 0\nv 1 0 0\nv 0 1 0\nv 0 0 1\nf 1 2 3\nf 1 2 4\nf 2 3 4\nf 1 3 4\n"
	stl := "solid s\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid s\n"
	ply := "ply\nformat ascii 1.0\nelement vertex 4\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nend_header\n0 0 0\n1 0 0\n1 1 0\n0 1 0\n4 0 1 2 3\n"
	for lang, src := range map[string]string{"obj": obj, "stl": stl, "ply": ply} {
		m, ok := mdmesh.Parse(lang, src)
		if !ok || len(m.Verts) == 0 || len(m.Faces) == 0 || m.Radius <= 0 {
			t.Fatalf("%s mesh = %+v, %v", lang, m, ok)
		}
	}
	a := New()
	t.Cleanup(a.Close)
	var ms *msgUIState
	_ = ui.NewTester(func(c *ui.Context) {
		ms = a.msgMarkdown(a.palette(c))
		ui.Text(c, "ok")
	}, 400, 100)
	for lang, src := range map[string]string{"obj": obj, "stl": stl, "ply": ply} {
		tt := testView(t, "```"+lang+"\n"+src+"```\n", &ms.prose, 700, 500)
		if !tt.HasText(strings.ToUpper(lang)+" model") || !tt.HasText("Reset View") {
			t.Fatalf("%s header missing: %q", lang, tt.Texts())
		}
		if err := tt.Click("Source"); err != nil {
			t.Fatal(err)
		}
		if !tt.HasText("facet") && !tt.HasText("end_header") && !tt.HasText("v 0 0 0") {
			t.Fatalf("%s source missing: %q", lang, tt.Texts())
		}
	}
}

func TestMdFigChartDataTable(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	var ms *msgUIState
	_ = ui.NewTester(func(c *ui.Context) {
		ms = a.msgMarkdown(a.palette(c))
		ui.Text(c, "ok")
	}, 400, 100)
	src := `{"kind":"bars","title":"Latency","labels":["Jan","Feb"],"unit":"ms","series":[{"label":"API","values":[10,20]}]}`
	tt := testView(t, "```chart\n"+src+"\n```\n", &ms.prose, 700, 500)
	if err := tt.Click("Data"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Label", "API", "Jan", "Feb", "20ms"} {
		if !tt.HasText(want) {
			t.Fatalf("data table missing %q: %q", want, tt.Texts())
		}
	}
	if tt.HasText("Chart: bars") {
		t.Fatalf("canvas still shown in Data view: %q", tt.Texts())
	}
	if err := tt.Click("Preview"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Chart: bars") {
		t.Fatalf("preview did not return: %q", tt.Texts())
	}
}

func TestMdFig3DMeshScaleInvariance(t *testing.T) {
	obj := func(scale float64) string {
		return fmt.Sprintf("v 0 0 0\nv %g 0 0\nv 0 %g 0\nv 0 0 %g\nf 1 2 3\nf 1 2 4\nf 2 3 4\nf 1 3 4\n", scale, scale, scale)
	}
	bounds := func(t *testing.T, scale float64) (int, int, int, int) {
		t.Helper()
		m, ok := mdmesh.Parse("obj", obj(scale))
		if !ok {
			t.Fatalf("parse scale %g failed", scale)
		}
		a := New()
		t.Cleanup(a.Close)
		var pal *theme.Palette
		tt := ui.NewTester(func(c *ui.Context) {
			pal = a.palette(c)
			ui.Box(c).Fill().Draw(func(pt *ui.Painter, r ui.Rect) {
				pt.Fill(r, pal.Card, 0)
				paintMesh(pt, r, pal, m, -0.65, 0.42, 1, false)
			})
		}, 320, 240)
		img := tt.Image()
		minX, minY, maxX, maxY := 320, 240, -1, -1
		for y := 0; y < 240; y++ {
			for x := 0; x < 320; x++ {
				px := img.RGBAAt(x, y)
				dr, dg, db := int(px.R)-int(pal.Card.R), int(px.G)-int(pal.Card.G), int(px.B)-int(pal.Card.B)
				if dr < 0 {
					dr = -dr
				}
				if dg < 0 {
					dg = -dg
				}
				if db < 0 {
					db = -db
				}
				if max(dr, max(dg, db)) <= 60 {
					continue
				}
				minX, maxX = min(minX, x), max(maxX, x)
				minY, maxY = min(minY, y), max(maxY, y)
			}
		}
		if maxX < 0 {
			t.Fatalf("scale %g mesh painted nothing", scale)
		}
		return minX, minY, maxX, maxY
	}
	x0, y0, x1, y1 := bounds(t, 1)
	if x1-x0 < 50 || y1-y0 < 50 {
		t.Fatalf("mesh too small: %dx%d", x1-x0, y1-y0)
	}
	if x0 <= 4 || y0 <= 4 || x1 >= 315 || y1 >= 235 {
		t.Fatalf("mesh clipped: (%d,%d)-(%d,%d)", x0, y0, x1, y1)
	}
	for _, scale := range []float64{0.001, 1000} {
		ax, ay, bx, by := bounds(t, scale)
		if absInt(ax-x0) > 1 || absInt(ay-y0) > 1 || absInt(bx-x1) > 1 || absInt(by-y1) > 1 {
			t.Fatalf("scale %g bounds (%d,%d)-(%d,%d) differ from scale 1 (%d,%d)-(%d,%d)", scale, ax, ay, bx, by, x0, y0, x1, y1)
		}
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestMdFigInlineHooks(t *testing.T) {
	for code, want := range map[string]bool{
		"f474651040": true, "abcdef0": true, "1234567": false, "deadbeef": false,
		"ABCDEF123": false, "abcdef": false, "abcdefabcdefabcdefabcdefabcdefabcdefa": false,
	} {
		if got := isCommitHash(code); got != want {
			t.Errorf("commit %q = %v, want %v", code, got, want)
		}
	}
	for code, want := range map[string]bool{
		"src/foo.ts:42": true, "foo.ts:42-50": true, "./a/b.rs:3:7": true,
		"~/x.md:9": true, "/abs/Makefile:3": true, "src/Makefile:3": true,
		"localhost:8080": false, "example.com:80": false, "0.0.0.0:3000": false,
		"https://x/y.ts:3": false, "Makefile:3": false, "foo.ts:0": false, "foo.ts:42x": false,
	} {
		if got := isFileLocation(code); got != want {
			t.Errorf("location %q = %v, want %v", code, got, want)
		}
	}
	for code, want := range map[string]bool{"#fff": true, "#ff8800": true, "#ff8800cc": true, "#abcd": false, "ff8800": false} {
		if _, got := hexColor(code); got != want {
			t.Errorf("hex %q = %v, want %v", code, got, want)
		}
	}

	a := New()
	t.Cleanup(a.Close)
	var ms *msgUIState
	_ = ui.NewTester(func(c *ui.Context) {
		ms = a.msgMarkdown(a.palette(c))
		ui.Text(c, "ok")
	}, 400, 100)
	if ms.prose.CommitLink == nil || ms.prose.CodePrefix == nil || ms.prose.Badge == nil || !ms.prose.CopyCode {
		t.Fatalf("inline hooks not wired: commit=%v prefix=%v badge=%v copy=%v",
			ms.prose.CommitLink != nil, ms.prose.CodePrefix != nil, ms.prose.Badge != nil, ms.prose.CopyCode)
	}
	if _, ok := ms.prose.CodePrefix("#ff8800", "", 13); !ok {
		t.Fatal("swatch prefix missing")
	}
	if _, ok := ms.prose.CodePrefix("src/foo.ts:42", "", 13); !ok {
		t.Fatal("file prefix missing")
	}
	if _, ok := ms.prose.CodePrefix("f474651040", "", 13); !ok {
		t.Fatal("commit prefix missing")
	}
	if _, ok := ms.prose.Badge("INFERENCE", "", 13); !ok {
		t.Fatal("inference badge missing")
	}
	if _, ok := ms.prose.Badge("high", "", 13); !ok {
		t.Fatal("severity badge missing")
	}
	src := "Run `f474651040`, edit `src/foo.ts:42`, color `#ff8800`, [INFERENCE: likely] and [INFERENCE].\n\n| Sev |\n|---|\n| high |\n\nCopy `npm install`.\n"
	tt := testView(t, src, &ms.prose, 800, 500)
	for _, want := range []string{"f474651040", "src/foo.ts:42", "#ff8800", "INFERENCE", "high", "npm install"} {
		if !tt.HasText(want) {
			t.Fatalf("inline %q missing: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("f474651040"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != "f474651040" {
		t.Fatalf("commit copy = %q", got)
	}
	if err := tt.Click("npm install"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != "npm install" {
		t.Fatalf("code copy = %q", got)
	}
	if !tt.HasText("Copied") {
		t.Fatalf("Copied indicator missing: %q", tt.Texts())
	}

	// Existing CodeLink file links are not hijacked by CopyCode.
	clicks := 0
	o := &markdown.Options{
		Theme:    markdown.DefaultTheme(ui.LightTheme()),
		CopyCode: true,
		CodeLink: func(code string) (string, string) {
			if code == "src/foo.ts:42" {
				return "file:///tmp/foo.ts", "Open"
			}
			return "", ""
		},
		OnLinkClick: func(url string, mods ui.Modifiers) bool {
			clicks++
			return true
		},
	}
	linkTT := testView(t, "See `src/foo.ts:42`.", o, 500, 200)
	if err := linkTT.Click("src/foo.ts:42"); err != nil {
		t.Fatal(err)
	}
	if clicks != 1 || linkTT.Clipboard() != "" {
		t.Fatalf("CodeLink hijacked: clicks=%d clipboard=%q", clicks, linkTT.Clipboard())
	}

	// A file link produced by hdc_filelinks (code inside a Markdown link)
	// keeps its link behavior and receives the file glyph prefix.
	explicitClicks := 0
	explicit := &markdown.Options{
		Theme:      markdown.DefaultTheme(ui.LightTheme()),
		CopyCode:   true,
		CodePrefix: ms.prose.CodePrefix,
		OnLinkClick: func(url string, mods ui.Modifiers) bool {
			explicitClicks++
			return true
		},
	}
	explicitTT := testView(t, "See [`src/foo.ts:42`](<alma-file:src%2Ffoo.ts:42>).", explicit, 500, 200)
	if !explicitTT.HasText("src/foo.ts:42") {
		t.Fatalf("explicit file link text missing: %q", explicitTT.Texts())
	}
	if err := explicitTT.Click("src/foo.ts:42"); err != nil {
		t.Fatal(err)
	}
	if explicitClicks != 1 || explicitTT.Clipboard() != "" {
		t.Fatalf("explicit file link hijacked: clicks=%d clipboard=%q", explicitClicks, explicitTT.Clipboard())
	}
}

func TestMdFigChatAndHerdrWiring(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	var ms *msgUIState
	var hm *hdcMd
	_ = ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		ms = a.msgMarkdown(p)
		hm = a.hdcMarkdown(p)
		ui.Text(c, "ok")
	}, 400, 100)
	if ms == nil || hm == nil {
		t.Fatal("markdown options not derived")
	}
	langs := []string{"diff", "patch", "chart", "charts", "vega-lite", "dot", "graphviz", "tikz", "latex", "tex", "math", "obj", "stl", "ply"}
	for _, lang := range langs {
		if ms.prose.Code[lang] == nil {
			t.Errorf("Alma chat missing code handler %q", lang)
		}
		if hm.reply.Code[lang] == nil {
			t.Errorf("Herdr chat missing code handler %q", lang)
		}
	}
	for name, o := range map[string]*markdown.Options{"alma": &ms.prose, "herdr": &hm.reply} {
		if o.CommitLink == nil || o.CodePrefix == nil || o.Badge == nil || !o.CopyCode {
			t.Errorf("%s inline hooks missing: commit=%v prefix=%v badge=%v copy=%v",
				name, o.CommitLink != nil, o.CodePrefix != nil, o.Badge != nil, o.CopyCode)
		}
	}
	if hm.user.CopyCode {
		t.Error("Herdr user message should not enable click-to-copy")
	}

	fences := map[string]string{
		"diff":      "--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+b\n",
		"patch":     "--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+b\n",
		"chart":     `{"kind":"bars","title":"Bars","series":[1,2]}`,
		"charts":    `{"kind":"line","title":"Line","series":[1,2]}`,
		"vega-lite": `{"kind":"area","title":"Area","series":[1,2]}`,
		"dot":       "digraph { a -> b }",
		"graphviz":  "graph { a -- b }",
		"tikz":      "\\begin{tikzpicture}\\draw (0,0)--(1,1);\\end{tikzpicture}",
		"latex":     "x^2",
		"tex":       "\\frac{a}{b}",
		"math":      "x^2",
		"obj":       "v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n",
		"stl":       "solid s\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid s\n",
		"ply":       "ply\nformat ascii 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nend_header\n0 0 0\n1 0 0\n0 1 0\n3 0 1 2\n",
	}
	for lang, src := range fences {
		tt := testView(t, "```"+lang+"\n"+src+"\n```\n", &hm.reply, 700, 500)
		if len(tt.Texts()) == 0 {
			t.Errorf("Herdr %s rendered no text", lang)
		}
	}
	inline := testView(t, "Run `f474651040` and `npm install`.", &hm.reply, 600, 200)
	if err := inline.Click("f474651040"); err != nil {
		t.Fatal(err)
	}
	if inline.Clipboard() != "f474651040" {
		t.Fatalf("Herdr commit copy = %q", inline.Clipboard())
	}
	if err := inline.Click("npm install"); err != nil {
		t.Fatal(err)
	}
	if inline.Clipboard() != "npm install" {
		t.Fatalf("Herdr code copy = %q", inline.Clipboard())
	}
}
