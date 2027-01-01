package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSourceLRUOrderEvictAndReuse(t *testing.T) {
	var evicted []string
	c := newSourceLRU[string, int](3, func(k string, v int) { evicted = append(evicted, fmt.Sprintf("%s=%d", k, v)) })
	for _, k := range []string{"a", "b", "c"} {
		c.put(k, len(evicted)+len(k))
	}
	if _, ok := c.get("a"); !ok {
		t.Fatal("a missing")
	}
	c.put("d", 4) // evicts b (least recently used)
	if len(evicted) != 1 || evicted[0] != "b=1" {
		t.Fatalf("evicted %v, want [b=1]", evicted)
	}
	if _, ok := c.get("b"); ok {
		t.Fatal("b still present after eviction")
	}
	for _, k := range []string{"a", "c", "d"} {
		if _, ok := c.get(k); !ok {
			t.Fatalf("%s missing after eviction", k)
		}
	}
	if c.len() != 3 {
		t.Fatalf("len %d, want 3", c.len())
	}
	c.put("a", 10) // update in place, no eviction
	if len(evicted) != 1 {
		t.Fatalf("update evicted: %v", evicted)
	}
	if v, _ := c.get("a"); v != 10 {
		t.Fatalf("a=%d, want 10", v)
	}
	c.clear()
	if c.len() != 0 || len(evicted) != 4 {
		t.Fatalf("clear: len=%d evicted=%v", c.len(), evicted)
	}
	// Reuse after clear works.
	c.put("x", 1)
	if v, ok := c.get("x"); !ok || v != 1 {
		t.Fatalf("reuse after clear: %v %v", v, ok)
	}
}

// refDiffDP is the old O(N*M) LCS implementation, kept as the
// differential reference for the Myers fast path.
func refDiffDP(a, b string) []msgDiffLine {
	var x, y []string
	if a != "" {
		x = strings.Split(a, "\n")
	}
	if b != "" {
		y = strings.Split(b, "\n")
	}
	n, m := len(x), len(y)
	t := make([][]int32, n+1)
	for i := range t {
		t[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if x[i] == y[j] {
				t[i][j] = t[i+1][j+1] + 1
			} else {
				t[i][j] = max(t[i+1][j], t[i][j+1])
			}
		}
	}
	var out []msgDiffLine
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && x[i] == y[j]:
			out = append(out, msgDiffLine{op: ' ', old: int32(i + 1), new: int32(j + 1), text: x[i]})
			i++
			j++
		case j < m && (i == n || t[i][j+1] > t[i+1][j]):
			out = append(out, msgDiffLine{op: '+', new: int32(j + 1), text: y[j]})
			j++
		default:
			out = append(out, msgDiffLine{op: '-', old: int32(i + 1), text: x[i]})
			i++
		}
	}
	return out
}

func diffCheckInvariants(t *testing.T, a, b string, got []msgDiffLine) {
	t.Helper()
	var oldLines, newLines []string
	oldWant, newWant := 1, 1
	seenPlus := false
	for i, l := range got {
		switch l.op {
		case ' ':
			if int(l.old) != oldWant || int(l.new) != newWant {
				t.Fatalf("%q -> %q: line %d space numbered (%d,%d), want (%d,%d)", a, b, i, l.old, l.new, oldWant, newWant)
			}
			oldWant++
			newWant++
			oldLines = append(oldLines, l.text)
			newLines = append(newLines, l.text)
			seenPlus = false
		case '-':
			if int(l.old) != oldWant || l.new != 0 {
				t.Fatalf("%q -> %q: line %d delete numbered (%d,%d), want (%d,0)", a, b, i, l.old, l.new, oldWant)
			}
			if seenPlus {
				t.Fatalf("%q -> %q: insertion before deletion in one change hunk: %+v", a, b, got)
			}
			oldWant++
			oldLines = append(oldLines, l.text)
		case '+':
			if int(l.new) != newWant || l.old != 0 {
				t.Fatalf("%q -> %q: line %d insert numbered (%d,%d), want (0,%d)", a, b, i, l.old, l.new, newWant)
			}
			seenPlus = true
			newWant++
			newLines = append(newLines, l.text)
		default:
			t.Fatalf("%q -> %q: bad op %q", a, b, l.op)
		}
	}
	if gotOld, gotNew := strings.Join(oldLines, "\n"), strings.Join(newLines, "\n"); gotOld != a || gotNew != b {
		t.Fatalf("%q -> %q reconstructed %q -> %q", a, b, gotOld, gotNew)
	}
}

func TestLineDiffExhaustiveReference(t *testing.T) {
	words := []string{"a", "b", "c"}
	var seqs []string
	var build func(prefix []string, left int)
	build = func(prefix []string, left int) {
		seqs = append(seqs, strings.Join(prefix, "\n"))
		if left == 0 {
			return
		}
		for _, w := range words {
			build(append(prefix, w), left-1)
		}
	}
	build(nil, 3) // lengths 0..3 => 40 sequences, 1600 pairs
	for _, a := range seqs {
		for _, b := range seqs {
			got := msgLineDiff(a, b)
			diffCheckInvariants(t, a, b, got)
			ref := refDiffDP(a, b)
			gotSpaces, refSpaces := 0, 0
			for _, l := range got {
				if l.op == ' ' {
					gotSpaces++
				}
			}
			for _, l := range ref {
				if l.op == ' ' {
					refSpaces++
				}
			}
			if gotSpaces != refSpaces {
				t.Fatalf("%q -> %q: LCS %d, want %d", a, b, gotSpaces, refSpaces)
			}
			if allUnique(a, b) {
				if len(got) != len(ref) {
					t.Fatalf("%q -> %q: len %d, want %d", a, b, len(got), len(ref))
				}
				for i := range got {
					if got[i] != ref[i] {
						t.Fatalf("%q -> %q: line %d got %+v, want %+v", a, b, i, got[i], ref[i])
					}
				}
			}
		}
	}
}

// allUnique reports that neither input repeats a line, where the
// reference LCS tie order is unambiguous.
func allUnique(a, b string) bool {
	seen := map[string]bool{}
	for _, s := range strings.Split(a, "\n") {
		if seen[s] {
			return false
		}
		seen[s] = true
	}
	seen = map[string]bool{}
	for _, s := range strings.Split(b, "\n") {
		if seen[s] {
			return false
		}
		seen[s] = true
	}
	return true
}

func TestLineDiffEdges(t *testing.T) {
	bigOld, bigNew := benchDiffPair()
	cases := [][2]string{
		{"", ""},
		{"a", "a"},
		{"a", ""},
		{"", "a"},
		{"a\nb\nc", "a\nb\nc"},
		{"a\nb\nc", "a\nx\nb\nc"},
		{"a\nb\nc", "a\nb\nc\nd"},
		{"a\nb\nc", "a\nc"},
		{"a\n\nb", "a\nb"},
		{"a\nb", "a\nb\n"},
		{"a\na\na", "a\na"},
		{"a\na", "a\na\na"},
		{"x\na\ny\na\nz", "a\nq\na\nz"},
		{"one\ntwo\nthree\nfour", "one\nTWO\nthree\nfour\nfive"},
		{bigOld, bigNew},
	}
	for _, c := range cases {
		got := msgLineDiff(c[0], c[1])
		diffCheckInvariants(t, c[0], c[1], got)
		ref := refDiffDP(c[0], c[1])
		gotSpaces, refSpaces := 0, 0
		for _, l := range got {
			if l.op == ' ' {
				gotSpaces++
			}
		}
		for _, l := range ref {
			if l.op == ' ' {
				refSpaces++
			}
		}
		if gotSpaces != refSpaces {
			t.Fatalf("LCS mismatch for %q -> %q: %d vs %d", c[0], c[1], gotSpaces, refSpaces)
		}
	}
	if lines := msgLineDiff(bigOld, bigNew); len(lines) != 1204 {
		t.Fatalf("1200-line diff has %d lines, want 1204", len(lines))
	}
}

func TestM2BmLatestBounded(t *testing.T) {
	latest := map[string]uint64{}
	for i := range m2BmLatestMax + 20 {
		m2BmRememberLatest(latest, fmt.Sprintf("block-%d", i), uint64(i+1))
	}
	if len(latest) > m2BmLatestMax {
		t.Fatalf("latest has %d entries, want <= %d", len(latest), m2BmLatestMax)
	}
	before := len(latest)
	var block string
	for b := range latest {
		block = b
		break
	}
	m2BmRememberLatest(latest, block, 999999) // update in place
	if len(latest) != before {
		t.Fatalf("update changed size from %d to %d", before, len(latest))
	}
	m2BmForgetLatest(latest, &m2BmEntry{block: block, seq: 999999, streaming: true})
	if _, ok := latest[block]; ok {
		t.Fatal("forget left the evicted block behind")
	}
}

func TestMermaidStreamingSupersedesStale(t *testing.T) {
	prefix := "graph TD\n  A[Start] --> B[Build]\n"
	base := prefix + "  B --> S[Shared]\n"
	code1 := base + "  B --> C[One]\n"
	code2 := base + "  B --> C[Two]\n  C --> D[Done]\n"
	// Hold the worker until all snapshots and their consumers are registered.
	release := make(chan struct{})
	blocker := m2BmRequest(fmt.Sprintf("graph TD\n  X[Warm %p] --> Y[Warm]\n", release), false, func() { <-release })
	other := m2BmRequestFor("md-other-block", prefix, true, nil)
	shared := m2BmRequestFor("md-test-block", base, true, nil)
	m2BmRequestFor("md-peer-block", base, true, nil)
	e1 := m2BmRequestFor("md-test-block", code1, true, nil)
	e2 := m2BmRequestFor("md-test-block", code2, true, nil)
	close(release)
	for _, e := range []*m2BmEntry{blocker, other, shared, e1, e2} {
		select {
		case <-e.done:
		case <-time.After(20 * time.Second):
			t.Fatal("render timed out")
		}
	}
	if blocker.doc == nil || e2.doc == nil {
		t.Fatalf("render failed: blocker=%v e2=%v err=%v", blocker.doc != nil, e2.doc != nil, m2BmErr)
	}
	if other.doc == nil || shared.doc == nil {
		t.Fatalf("another block lost its render: prefix=%v shared=%v", other.doc != nil, shared.doc != nil)
	}
	if e1.doc != nil {
		t.Fatal("superseded streaming render was not skipped")
	}
}

func TestMdFigBlockEvictionCleansAuxState(t *testing.T) {
	const lang = "evict-lang"
	st0 := mdBlockState(lang, "code-0")
	azIgs[st0] = &azIg{}
	msSvgStates[st0] = &msSvgState{}
	for i := 1; i <= msgMdBlocksMax+8; i++ {
		mdBlockState(lang, fmt.Sprintf("code-%d", i))
	}
	if _, ok := azIgs[st0]; ok {
		t.Fatal("azIgs kept evicted block state")
	}
	if _, ok := msSvgStates[st0]; ok {
		t.Fatal("msSvgStates kept evicted block state")
	}
	if _, ok := msgMdBlocks[mdBlockKey(lang, "code-0")]; ok {
		t.Fatal("msgMdBlocks mirror kept evicted block")
	}
	if _, ok := msgMdBlocksLRU.get(mdBlockKey(lang, "code-0")); ok {
		t.Fatal("LRU kept evicted block")
	}
}

func TestMathGlyphCacheHitsDoNotDrift(t *testing.T) {
	// Distinct formulas miss mathCache but reuse the same shaped glyph.
	// A cache hit must start from the pristine glyph template: shifting a
	// shared items slice would compound the axis offset every layout.
	cases := []struct {
		name string
		tex  func(i int) string
	}{
		{"int", func(i int) string { return fmt.Sprintf(`\int x^{%d}\,dx`, i) }},
		{"oint", func(i int) string { return fmt.Sprintf(`\oint y^{%d}\,dy`, i) }},
		{"sum", func(i int) string { return fmt.Sprintf(`\sum_{k=1}^{%d} a_k`, i) }},
		{"prod", func(i int) string { return fmt.Sprintf(`\prod_{k=1}^{%d} b_k`, i) }},
		{"paren", func(i int) string { return fmt.Sprintf(`\left( c_{%d} \right)`, i) }},
		{"bracket", func(i int) string { return fmt.Sprintf(`\left[ d_{%d} \right]`, i) }},
	}
	for _, c := range cases {
		var first float32
		for i := range 6 {
			box, ok := mathLayout(c.tex(i), 15, true)
			if !ok || box == nil || len(box.items) == 0 {
				t.Fatalf("%s[%d]: layout failed", c.name, i)
			}
			y := box.items[0].y
			if i == 0 {
				first = y
				continue
			}
			if y != first {
				t.Fatalf("%s: glyph y drifted from %g to %g on layout %d", c.name, first, y, i)
			}
		}
	}
}

func TestMermaidNativeFirstAndDraws(t *testing.T) {
	code := benchMermaidFlowchart()
	col := merPalette(paletteDark)
	a := New()
	defer a.Close()
	d, ok := a.m2MerParse(code, col, false)
	if !ok || d == nil || d.w <= 0 || d.h <= 0 || d.draw == nil {
		t.Fatalf("native mermaid layout failed: ok=%v d=%+v", ok, d)
	}
	if n := m2BmPending(); n != 0 {
		t.Fatalf("native layout queued %d JS renders", n)
	}
	d2, ok := a.m2MerParse(code, col, false)
	if !ok || d2 != d {
		t.Fatal("native mermaid cache missed on repeated layout")
	}
	paints := 0
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Size(d.w, d.h).Draw(func(p *ui.Painter, r ui.Rect) {
			paints++
			d.draw(p, r.X, r.Y)
		})
	}, 320, 240)
	tt.Frame()
	if paints == 0 {
		t.Fatal("diagram draw callback never ran")
	}
}
