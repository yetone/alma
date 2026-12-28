package mdtikz

import (
	"encoding/xml"
	"math"
	"strings"
	"testing"
)

type svgRoot struct {
	XMLName xml.Name
	Width   float64 `xml:"width,attr"`
	Height  float64 `xml:"height,attr"`
}

type svgPath struct {
	D string `xml:"d,attr"`
}

type svgText struct {
	Value string `xml:",chardata"`
}

type svgContent struct {
	Paths []svgPath `xml:"path"`
	Texts []svgText `xml:"text"`
}

func decodeSVG(t *testing.T, src string) svgRoot {
	t.Helper()
	var root svgRoot
	if err := xml.Unmarshal([]byte(src), &root); err != nil {
		t.Fatalf("SVG did not parse: %v\n%s", err, src)
	}
	if root.XMLName.Local != "svg" {
		t.Fatalf("root element = %q, want svg", root.XMLName.Local)
	}
	return root
}

func decodeContent(t *testing.T, src string) svgContent {
	t.Helper()
	var c svgContent
	if err := xml.Unmarshal([]byte(src), &c); err != nil {
		t.Fatalf("SVG did not parse: %v\n%s", err, src)
	}
	return c
}

func renderPath(t *testing.T, body string) (string, svgContent) {
	t.Helper()
	out, ok := Render(`\begin{tikzpicture}` + body + `\end{tikzpicture}`)
	if !ok {
		t.Fatalf("render failed: %s", body)
	}
	return out, decodeContent(t, out)
}

func TestRenderFixture(t *testing.T) {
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
	out, ok := Render(tikz)
	if !ok || !strings.HasPrefix(out, "<svg") {
		t.Fatalf("TikZ SVG = %q, %v", out, ok)
	}
	if !strings.Contains(out, "<path") || !strings.Contains(out, "<text") {
		t.Fatalf("TikZ SVG lacks drawing: %s", out)
	}
	if n := strings.Count(out, "<text"); n < 4 {
		t.Fatalf("foreach did not expand: %d texts", n)
	}
	root := decodeSVG(t, out)
	if root.Width < 200 || root.Height < 200 || root.Width > 450 || root.Height > 292 {
		t.Fatalf("TikZ fixture size = %.1fx%.1f, want a fitted panel-sized picture", root.Width, root.Height)
	}
	doc := decodeContent(t, out)
	if len(doc.Texts) != 4 {
		t.Fatalf("fixture texts = %+v, want 4", doc.Texts)
	}
	for i, want := range []string{"x", "1", "2", "3"} {
		if doc.Texts[i].Value != want {
			t.Fatalf("text %d = %q, want %q", i, doc.Texts[i].Value, want)
		}
	}
}

func TestLineScaleAndAspect(t *testing.T) {
	line := `\begin{tikzpicture}\draw (0,0) -- (2,1);\end{tikzpicture}`
	out, ok := Render(line)
	if !ok {
		t.Fatal("simple line TikZ failed")
	}
	root := decodeSVG(t, out)
	if root.Width < 150 || root.Height < 80 {
		t.Fatalf("line (0,0)--(2,1) rendered tiny: %.1fx%.1f", root.Width, root.Height)
	}
	if ratio := (root.Width - 8) / (root.Height - 8); math.Abs(ratio-2) > 0.05 {
		t.Fatalf("line (0,0)--(2,1) aspect = %.3f, want 2", ratio)
	}
}

func TestExtraTikz(t *testing.T) {
	extra := `\begin{tikzpicture}
  \draw[<->] (30:1) -- (0:2);
  \draw[<-] (0,0) circle[radius=0.3];
  \foreach \x in {1,...,3} { \node[draw=red, fill=blue!20] at (\x,0) {A}; }
\end{tikzpicture}`
	out, ok := Render(extra)
	if !ok || strings.Count(out, "<text") != 3 {
		t.Fatalf("extra TikZ failed: ok=%v svg=%s", ok, out)
	}
	doc := decodeContent(t, out)
	if len(doc.Paths) < 5 {
		t.Fatalf("extra TikZ paths = %d, want arrows, circle, and node shapes", len(doc.Paths))
	}
}

func TestLengthUnitsAndStyle(t *testing.T) {
	if v, ok := length("2"); !ok || math.Abs(v-2*cm) > 1e-6 {
		t.Fatalf("bare 2 = %v, %v, want 2cm", v, ok)
	}
	if v, ok := lengthPt("1"); !ok || v != 1 {
		t.Fatalf("bare line width 1 = %v, %v, want 1pt", v, ok)
	}
	for _, tc := range []struct {
		in   string
		want float64
	}{
		{"2cm", 2 * cm}, {"20mm", 2 * cm}, {"72.27pt", 72.27},
		{"1in", 72.27}, {"10em", 100}, {"1ex", 4.3},
	} {
		if v, ok := length(tc.in); !ok || math.Abs(v-tc.want) > 1e-6 {
			t.Fatalf("length(%q) = %v, %v, want %v", tc.in, v, ok, tc.want)
		}
	}
	st := defaultStyle()
	applyStyle(&st, "line width=2", nil)
	if math.Abs(st.lineWidth-2) > 1e-6 {
		t.Fatalf("line width=2 = %v, want 2pt", st.lineWidth)
	}
	applyStyle(&st, "step=0.5", nil)
	if math.Abs(st.step-0.5*cm) > 1e-6 {
		t.Fatalf("step=0.5 = %v, want 0.5cm", st.step)
	}
}

func TestEvalExpressions(t *testing.T) {
	good := []struct {
		in   string
		want float64
	}{
		{"min(2,1)", 1}, {"max(2,1)", 2}, {"2+3*4", 14}, {"(2+3)*4", 20},
		{"2^3", 8}, {"-3+5", 2}, {"sqrt(9)", 3}, {"abs(-2.5)", 2.5},
		{"sin(30)", 0.5}, {"cos(60)", 0.5}, {"pi", math.Pi},
	}
	for _, tc := range good {
		v, ok := eval(tc.in)
		if !ok || math.Abs(v-tc.want) > 1e-9 {
			t.Fatalf("eval(%q) = %v, %v, want %v", tc.in, v, ok, tc.want)
		}
	}
	for _, bad := range []string{
		"min(1)", "max(1)", "sqrt(1,2)", "sqrt()", "min()",
		"foo(1)", "1/0", "2+", "", "  ", "1.2.3",
	} {
		if v, ok := eval(bad); ok {
			t.Fatalf("eval(%q) = %v, want failure", bad, v)
		}
	}
}

func TestUnsupportedFailsClosed(t *testing.T) {
	if _, ok := Render(`\begin{tikzpicture}\begin{axis}\draw (0,0)--(1,1);\end{axis}\end{tikzpicture}`); ok {
		t.Fatal("pgfplots axis should be unsupported")
	}
	bad := []string{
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
	}
	for _, src := range bad {
		if _, ok := Render(src); ok {
			t.Errorf("unsupported TikZ did not fail closed: %s", src)
		}
	}
	good := []string{
		`\begin{tikzpicture}\draw (min(2,1),0) -- (1,1);\end{tikzpicture}`,
		`\begin{tikzpicture}\tikzset{every node/.style={draw}}\draw (0,0)--(1,1);\end{tikzpicture}`,
		`\begin{tikzpicture}\color{red}\draw (0,0)--(1,1);\end{tikzpicture}`,
		`\begin{tikzpicture}\begin{scope}[red]\draw (0,0)--(1,1);\end{scope}\end{tikzpicture}`,
	}
	for _, src := range good {
		if _, ok := Render(src); !ok {
			t.Errorf("supported TikZ failed: %s", src)
		}
	}
}

func TestForeachExpansion(t *testing.T) {
	cases := []struct {
		src    string
		labels []string
	}{
		{`\foreach \x in {1,2,3} { \node at (\x,2) {$\x$}; }`, []string{"1", "2", "3"}},
		{`\foreach \x in {1,...,3} { \node at (\x,0) {A}; }`, []string{"A", "A", "A"}},
		{`\foreach \x in {1,3,...,5} { \node at (\x,0) {$\x$}; }`, []string{"1", "3", "5"}},
	}
	for _, tc := range cases {
		_, doc := renderPath(t, tc.src)
		if len(doc.Texts) != len(tc.labels) {
			t.Fatalf("%s: texts = %+v, want %v", tc.src, doc.Texts, tc.labels)
		}
		for i, want := range tc.labels {
			if doc.Texts[i].Value != want {
				t.Fatalf("%s: text %d = %q, want %q", tc.src, i, doc.Texts[i].Value, want)
			}
		}
	}
}

func TestPathFeatures(t *testing.T) {
	_, curve := renderPath(t, `\draw (0,0) .. controls (1,1) and (2,1) .. (3,0);`)
	if len(curve.Paths) != 1 || strings.Count(curve.Paths[0].D, "C") != 1 {
		t.Fatalf("curve path = %+v", curve.Paths)
	}
	_, rect := renderPath(t, `\draw (0,0) rectangle (1.5,1);`)
	if len(rect.Paths) != 1 || strings.Count(rect.Paths[0].D, "L") != 3 || !strings.HasSuffix(rect.Paths[0].D, "Z") {
		t.Fatalf("rectangle path = %+v", rect.Paths)
	}
	out, circle := renderPath(t, `\fill[green!20] (0,0) circle (0.4);`)
	if len(circle.Paths) != 1 || strings.Count(circle.Paths[0].D, "C") != 4 {
		t.Fatalf("circle path = %+v", circle.Paths)
	}
	if !strings.Contains(out, `fill="#33ff33"`) {
		t.Fatalf("green!20 fill missing: %s", out)
	}
	_, ellipse := renderPath(t, `\draw (2,0) ellipse (0.5 and 0.25);`)
	if len(ellipse.Paths) != 1 || strings.Count(ellipse.Paths[0].D, "C") != 4 {
		t.Fatalf("ellipse path = %+v", ellipse.Paths)
	}
	_, arc := renderPath(t, `\draw (0,2) arc (0:90:0.8);`)
	if len(arc.Paths) != 1 || strings.Count(arc.Paths[0].D, "L") < 2 {
		t.Fatalf("arc path = %+v", arc.Paths)
	}
	_, grid := renderPath(t, `\draw[step=0.5] (0,0) grid (1,1);`)
	if len(grid.Paths) != 6 {
		t.Fatalf("grid paths = %d, want 6", len(grid.Paths))
	}
}

func TestNodesAndArrows(t *testing.T) {
	out, doc := renderPath(t, `\node[draw, circle] at (1.5,1.5) {$x$};`)
	if len(doc.Paths) != 1 || len(doc.Texts) != 1 || doc.Texts[0].Value != "x" {
		t.Fatalf("node drawing = paths %+v texts %+v", doc.Paths, doc.Texts)
	}
	if strings.Count(doc.Paths[0].D, "C") != 4 {
		t.Fatalf("circle node path = %q", doc.Paths[0].D)
	}
	out, doc = renderPath(t, `\draw[->, thick, red] (0,0) -- (1,0);`)
	if len(doc.Paths) != 2 {
		t.Fatalf("arrow paths = %d, want line and arrowhead", len(doc.Paths))
	}
	if !strings.Contains(out, `stroke="#ff0000"`) || !strings.HasSuffix(doc.Paths[1].D, "Z") {
		t.Fatalf("arrow output = %s", out)
	}
	out, doc = renderPath(t, `\draw[blue, dashed] (0,0) rectangle (1.5,1);`)
	if !strings.Contains(out, `stroke="#0000ff"`) || !strings.Contains(out, `stroke-dasharray="6 4"`) {
		t.Fatalf("dashed style missing: %s", out)
	}
	out, _ = renderPath(t, `\colorlet{brand}{red}\draw[brand] (0,0)--(1,1);`)
	if !strings.Contains(out, `stroke="#ff0000"`) {
		t.Fatalf("colorlet alias missing: %s", out)
	}
}

func TestColorMapping(t *testing.T) {
	cases := []struct {
		spec string
		want string
		ok   bool
	}{
		{"red", "#ff0000", true},
		{"red!50", "#ff8080", true},
		{"blue!20", "#3333ff", true},
		{"red!50!black", "#800000", true},
		{"black!30", "currentColor", true},
		{"#abc", "#abc", true},
		{"#12345678", "#12345678", true},
		{"#12", "", false},
		{"nope", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := color(tc.spec, nil)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("color(%q) = %q, %v, want %q, %v", tc.spec, got, ok, tc.want, tc.ok)
		}
	}
	if got, ok := color("brand", map[string]string{"brand": "#123456"}); !ok || got != "#123456" {
		t.Fatalf("alias color = %q, %v", got, ok)
	}
}

func TestLooksLikeMath(t *testing.T) {
	for _, src := range []string{
		"x^2 + y^2 = z^2", `\frac{a}{b}`, `\alpha + \beta`,
		"  E = mc^2 \n", `\sum_{i=1}^{n} i`,
	} {
		if !LooksLikeMath(src) {
			t.Errorf("LooksLikeMath(%q) = false, want true", src)
		}
	}
	for _, src := range []string{
		"", " \n\t ",
		`\begin{tikzpicture}\draw (0,0)--(1,1);\end{tikzpicture}`,
		`\tikz \draw (0,0)--(1,1);`,
		`\tikzset{every node/.style={draw}}`,
		`\documentclass{article}`, `\begin{document}x\end{document}`,
		`\section{Intro}`, `\chapter{Intro}`, `\usepackage{amsmath}`,
	} {
		if LooksLikeMath(src) {
			t.Errorf("LooksLikeMath(%q) = true, want false", src)
		}
	}
}

func TestPictureFormsAndComments(t *testing.T) {
	for _, src := range []string{
		`\tikz \draw (0,0) -- (1,1);`,
		`\tikz[scale=2]{\draw (0,0) -- (1,1);}`,
		"% leading comment\n\\begin{tikzpicture} % inline\n\\draw (0,0) -- (1,1);\\end{tikzpicture}",
	} {
		out, ok := Render(src)
		if !ok || !strings.HasPrefix(out, "<svg") {
			t.Errorf("Render(%q) = %q, %v", src, out, ok)
		}
	}
}
