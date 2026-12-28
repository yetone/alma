package app

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/mdchart"
	"github.com/yetone/alma/desktop-native/internal/mdmesh"
	"github.com/yetone/alma/desktop-native/internal/mdtikz"
)

func benchMermaidFlowchart() string {
	var sb strings.Builder
	sb.WriteString("flowchart TD\n")
	for i := 0; i < 24; i++ {
		fmt.Fprintf(&sb, "  N%d[\"Service Node %d\"] --> N%d[\"Service Node %d\"]\n", i, i, i+1, i+1)
	}
	return sb.String()
}

func benchDiffPair() (string, string) {
	var oldB, newB strings.Builder
	for i := 0; i < 1200; i++ {
		if i == 300 || i == 750 || i == 1100 {
			fmt.Fprintf(&oldB, "func handler_%d() error { return errLegacy }\n", i)
			fmt.Fprintf(&newB, "func handler_%d() error { return handleFast(%d) }\n", i, i)
			continue
		}
		fmt.Fprintf(&oldB, "func handler_%d() int { return %d * 2 }\n", i, i)
		fmt.Fprintf(&newB, "func handler_%d() int { return %d * 2 }\n", i, i)
	}
	return oldB.String(), newB.String()
}

// TestPerfGateControl verifies our benchmark gate fails on planted broken output.
func TestPerfGateControl(t *testing.T) {
	oldS, newS := benchDiffPair()
	lines := msgLineDiff(oldS, newS)
	if os.Getenv("TERN_GATE_PLANT_FAIL") == "1" {
		lines = nil
	}
	adds, dels := 0, 0
	for _, l := range lines {
		switch l.op {
		case '+':
			adds++
		case '-':
			dels++
		}
	}
	if adds != 3 || dels != 3 || len(lines) != 1204 {
		t.Fatalf("diff gate mismatch: got len=%d (+%d/-%d), want len=1204 (+3/-3)", len(lines), adds, dels)
	}
}

// BenchmarkTernTarget_MermaidClosedCold measures cold closed-block Mermaid layout
// (what a user waits on when a fresh Mermaid diagram finishes streaming).
func BenchmarkTernTarget_MermaidClosedCold(b *testing.B) {
	a := New()
	base := benchMermaidFlowchart()
	col := merPalette(paletteDark)
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		i++
		code := fmt.Sprintf("%s  N24 --> End%d[\"Done %d\"]\n", base, i, i)
		d, ok := a.m2MerParse(code, col, false)
		if !ok || d == nil || d.w <= 0 || d.h <= 0 {
			b.Fatalf("mermaid layout failed at %d", i)
		}
	}
}

// BenchmarkTernTarget_LineDiff1200 measures line diffing on a 1,200-line file with 3 edits.
func BenchmarkTernTarget_LineDiff1200(b *testing.B) {
	oldS, newS := benchDiffPair()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		lines := msgLineDiff(oldS, newS)
		if len(lines) != 1204 {
			b.Fatalf("unexpected diff len: %d", len(lines))
		}
	}
}

// BenchmarkTernTarget_MathColdEvict measures cold TeX math layout under cache pressure (>512 unique formulas).
func BenchmarkTernTarget_MathColdEvict(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		i++
		tex := fmt.Sprintf(`\frac{\sum_{k=1}^{%d} x_k^2}{\sqrt{1 + \alpha_{%d}}}`, (i%2048)+1, i)
		box, ok := mathLayout(tex, 15, true)
		if !ok || box == nil || box.w <= 0 {
			b.Fatalf("math layout failed for %s", tex)
		}
	}
}

// BenchmarkTernTarget_MathWarmHit measures the O(1) LRU hit path.
func BenchmarkTernTarget_MathWarmHit(b *testing.B) {
	tex := `\frac{\sum_{k=1}^{10} x_k^2}{\sqrt{1 + \alpha_7}}`
	if box, ok := mathLayout(tex, 15, true); !ok || box == nil {
		b.Fatal("warm-up layout failed")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		box, ok := mathLayout(tex, 15, true)
		if !ok || box == nil || box.w <= 0 {
			b.Fatal("math layout failed")
		}
	}
}

func benchInfographic() string {
	var sb strings.Builder
	sb.WriteString("infographic chart-column-simple\ndata\n  title Quarterly Metrics\n  desc Revenue and growth across regions\n  items\n")
	for i := range 40 {
		fmt.Fprintf(&sb, "    - label Region %d\n      desc Quarterly performance summary for region %d\n      value %d\n", i, i, (i+1)*125)
	}
	return sb.String()
}

// BenchmarkTernTarget_InfographicPerFrameCached measures a cached
// per-frame infographic parse (compare BenchmarkBaseline_D3_IgParse_PerFrame).
func BenchmarkTernTarget_InfographicPerFrameCached(b *testing.B) {
	src := benchInfographic()
	if doc, perr := igParseCached(src); perr != "" || len(doc.items) == 0 {
		b.Fatalf("igParseCached failed: %s", perr)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		doc, perr := igParseCached(src)
		if perr != "" || len(doc.items) == 0 {
			b.Fatalf("igParseCached failed: %s", perr)
		}
	}
}

// BenchmarkTernTarget_MarkdownStream120Hz measures one frame building a
// realistic streaming reply: prose, inline and display math, a code block
// and a native Mermaid diagram.
func BenchmarkTernTarget_MarkdownStream120Hz(b *testing.B) {
	a := New()
	defer a.Close()
	p := paletteLight
	s := a.msgMarkdown(p)
	var sb strings.Builder
	sb.WriteString("# Streaming reply\n\n")
	for i := range 40 {
		fmt.Fprintf(&sb, "Paragraph %d with **bold**, `inline code`, and inline math $a_%d^2 + b_%d = c$.\n\n", i, i, i)
	}
	sb.WriteString("$$\n\\frac{\\sum_{k=1}^{n} x_k^2}{\\sqrt{1+\\alpha}}\n$$\n\n")
	sb.WriteString("```go\n" + strings.Repeat("func compute(x int) int { return x * 2 }\n", 20) + "```\n\n")
	sb.WriteString("```mermaid\n" + benchMermaidFlowchart() + "```\n")
	src := sb.String()
	tt := ui.NewTester(func(c *ui.Context) {
		markdown.View(c, src, &s.prose)
	}, 760, 1200)
	tt.Frame() // warm mermaid native layout, math and highlighting caches
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tt.Frame()
	}
}

func benchFenceSources() map[string]string {
	return map[string]string{
		"chart": `{"kind":"bars","title":"Bars","labels":["A","B","C"],"series":[{"label":"api","values":[10,20,15]},{"label":"web","values":[7,12,9]}]}`,
		"dot":   "digraph G {\n  a [label=\"API\"];\n  b [label=\"DB\"];\n  a -> b [label=\"uses\"];\n}",
		"tikz":  `\begin{tikzpicture}\draw (0,0) -- (2,1);\draw[blue, dashed] (0,0) rectangle (1.5,1);\node at (1,1.5) {$x$};\end{tikzpicture}`,
		"obj":   "v 0 0 0\nv 1 0 0\nv 0 1 0\nv 0 0 1\nf 1 2 3\nf 1 2 4\nf 2 3 4\nf 1 3 4\n",
		"diff":  "--- a/a.go\n+++ b/a.go\n@@ -1,3 +1,3 @@\n context\n-old line\n+new line\n",
	}
}

// BenchmarkTernMdFenceParseCached measures one per-frame fence lookup after
// the parse caches: the work an unchanged visible Tern block does each frame.
// The -uncached pairs show what those frames did before the caches.
func BenchmarkTernMdFenceParseCached(b *testing.B) {
	src := benchFenceSources()
	checks := map[string]func(uncached bool){
		"chart": func(u bool) {
			var spec *mdchart.Spec
			var ok bool
			if u {
				spec, ok = mdchart.Parse(src["chart"])
			} else {
				spec, ok = parseChartCached(src["chart"])
			}
			if !ok || spec == nil {
				b.Fatal("chart parse failed")
			}
		},
		"dot": func(u bool) {
			var mer string
			var ok bool
			if u {
				mer, ok = dotToMermaid(src["dot"])
			} else {
				mer, ok = dotMermaidCached(src["dot"])
			}
			if !ok || mer == "" {
				b.Fatal("dot transpile failed")
			}
		},
		"tikz": func(u bool) {
			var svg string
			var ok bool
			if u {
				svg, ok = mdtikz.Render(src["tikz"])
			} else {
				svg, ok = tikzRenderCached(src["tikz"])
			}
			if !ok || svg == "" {
				b.Fatal("tikz render failed")
			}
		},
		"3d": func(u bool) {
			var m *mdmesh.Mesh
			var ok bool
			if u {
				m, ok = mdmesh.Parse("obj", src["obj"])
			} else {
				m, ok = parseMeshCached("obj", src["obj"])
			}
			if !ok || m == nil {
				b.Fatal("mesh parse failed")
			}
		},
		"diff": func(u bool) {
			var files []diffFile
			if u {
				files = parseDiff("", src["diff"])
			} else {
				files = parseDiffCached("", src["diff"])
			}
			if len(files) == 0 {
				b.Fatal("diff parse failed")
			}
		},
	}
	for _, name := range []string{"chart", "dot", "tikz", "3d", "diff"} {
		check := checks[name]
		b.Run(name, func(b *testing.B) {
			check(false) // warm the cache
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				check(false)
			}
		})
		b.Run(name+"-uncached", func(b *testing.B) {
			check(true)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				check(true)
			}
		})
	}
}

// BenchmarkTernMdFenceFrame measures rebuilding a view with every Tern
// fence kind per frame, warm (as while scrolling a thread or idle).
func BenchmarkTernMdFenceFrame(b *testing.B) {
	a := New()
	defer a.Close()
	p := paletteLight
	s := a.msgMarkdown(p)
	src := benchFenceSources()
	md := "# Tern blocks\n\n```chart\n" + src["chart"] + "\n```\n\n```dot\n" + src["dot"] + "\n```\n\n```tikz\n" + src["tikz"] + "\n```\n\n```obj\n" + src["obj"] + "```\n\n```diff\n" + src["diff"] + "```\n"
	tt := ui.NewTester(func(c *ui.Context) {
		markdown.View(c, md, &s.prose)
	}, 760, 1400)
	tt.Frame() // warm the caches and the view's state
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tt.Frame()
	}
}
