package markdown

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func absDiff(a, b float32) float32 {
	if a > b {
		return a - b
	}
	return b - a
}

func directiveView(t *testing.T, src *string, w, h int) *ui.Tester {
	t.Helper()
	return ui.NewTester(func(c *ui.Context) {
		th := DefaultTheme(ui.LightTheme())
		ui.Column(c).Fill().Padding(20).Selectable().Children(func() {
			View(c, *src, &Options{Theme: th})
		})
	}, w, h)
}

func TestDirectiveCardsGridAndAliases(t *testing.T) {
	src := ":::cards\n:::card First\nAlpha\n:::\n:::card Second\nBeta\n:::\n:::card Third\nGamma\n:::\n:::\n"
	tt := directiveView(t, &src, 900, 600)
	for _, want := range []string{"First", "Second", "Third", "Alpha", "Beta", "Gamma"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in %q", want, tt.Texts())
		}
	}
	a, ok1 := tt.Find("First")
	b, ok2 := tt.Find("Second")
	c, ok3 := tt.Find("Third")
	if !ok1 || !ok2 || !ok3 {
		t.Fatal("card titles not found")
	}
	if absDiff(a.Y, b.Y) > 1 || absDiff(b.Y, c.Y) > 1 || !(a.X < b.X && b.X < c.X) {
		t.Fatalf("cards are not in one row: %v %v %v", a, b, c)
	}

	// Consecutive sibling cards group too, and :::grid is :::cards.
	src = ":::grid\n:::card One\nx\n:::\n:::card Two\ny\n:::\n:::\n"
	tt = directiveView(t, &src, 900, 500)
	one, _ := tt.Find("One")
	two, _ := tt.Find("Two")
	if absDiff(one.Y, two.Y) > 1 || one.X >= two.X {
		t.Fatalf("grid cards not side by side: %v %v", one, two)
	}

	src = ":::card Solo\nx\n:::\n:::card Pair\ny\n:::\n"
	tt = directiveView(t, &src, 900, 500)
	solo, _ := tt.Find("Solo")
	pair, _ := tt.Find("Pair")
	if absDiff(solo.Y, pair.Y) > 1 || solo.X >= pair.X {
		t.Fatalf("sibling cards not side by side: %v %v", solo, pair)
	}
	tt = directiveView(t, &src, 300, 600)
	solo, _ = tt.Find("Solo")
	pair, _ = tt.Find("Pair")
	if pair.Y <= solo.Y {
		t.Fatalf("narrow cards did not wrap: %v %v", solo, pair)
	}
}

func TestDirectiveTabsInteractiveAndStatePreserved(t *testing.T) {
	src := ":::tabs\n:::tab First\nPanel one\n:::\n:::tab Second\nPanel two\n:::\n:::\n"
	tt := directiveView(t, &src, 700, 400)
	if !tt.HasText("Panel one") || tt.HasText("Panel two") {
		t.Fatalf("initial tab panel: %q", tt.Texts())
	}
	if err := tt.Click("Second"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Panel two") || tt.HasText("Panel one") {
		t.Fatalf("after switching tab: %q", tt.Texts())
	}
	// Streaming appends rebuild the view; the chosen tab stays chosen.
	src += "\nappended"
	tt.Frame()
	if !tt.HasText("Panel two") || tt.HasText("Panel one") || !tt.HasText("appended") {
		t.Fatalf("tab choice lost on update: %q", tt.Texts())
	}
}

func TestDirectiveSiblingTabsAndHTMLCopy(t *testing.T) {
	src := ":::tab First\none\n:::\n:::tab Second\ntwo\n:::\n"
	tt := directiveView(t, &src, 700, 400)
	if !tt.HasText("one") || tt.HasText("two") {
		t.Fatalf("sibling tabs initial: %q", tt.Texts())
	}
	if err := tt.Click("Second"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("two") || tt.HasText("one") {
		t.Fatalf("sibling tabs switch: %q", tt.Texts())
	}
	src += "\nappended"
	tt.Frame()
	if !tt.HasText("two") || tt.HasText("one") {
		t.Fatalf("sibling tab state lost: %q", tt.Texts())
	}

	d := parser.Parse(":::details Title\nbody\n:::\n")
	html := d.HTML()
	for _, want := range []string{`data-directive="details"`, "Title", "body"} {
		if !strings.Contains(html, want) {
			t.Fatalf("HTML copy missing %q: %s", want, html)
		}
	}
	st := newState()
	st.doc = d
	_ = st.copyData(nil)
}

func TestDirectiveTreeFoldAndKeyboard(t *testing.T) {
	src := ":::tree\n- src/\n  - main.go\n"
	tt := directiveView(t, &src, 700, 500)
	if !tt.HasText("main.go") {
		t.Fatalf("tree not open: %q", tt.Texts())
	}
	if err := tt.Click("src/"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("main.go") {
		t.Fatalf("directory did not fold: %q", tt.Texts())
	}
	if err := tt.Click("src/"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("main.go") {
		t.Fatalf("directory did not unfold: %q", tt.Texts())
	}
	if err := tt.Click("src/"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeySpace)
	if !tt.HasText("main.go") {
		t.Fatalf("Space did not toggle: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	if tt.HasText("main.go") {
		t.Fatalf("Enter did not toggle: %q", tt.Texts())
	}
	src += "- README.md\n:::\n"
	tt.Frame()
	if tt.HasText("main.go") || !tt.HasText("README.md") {
		t.Fatalf("tree state lost on update: %q", tt.Texts())
	}
}

func TestDirectiveDetailsToggleAndCopy(t *testing.T) {
	src := ":::details More info\nHidden body\n:::\n"
	tt := directiveView(t, &src, 600, 300)
	if tt.HasText("Hidden body") {
		t.Fatalf("details starts open: %q", tt.Texts())
	}
	if err := tt.Click("More info"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Hidden body") {
		t.Fatalf("details did not open: %q", tt.Texts())
	}
	if err := tt.Click("More info"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("Hidden body") {
		t.Fatalf("details did not close: %q", tt.Texts())
	}

	d := parser.Parse(src)
	st := newState()
	st.doc = d
	dir := 1
	if d.Block(dir).Kind != parser.Directive {
		t.Fatalf("block 1 = %v", d.Block(dir).Kind)
	}
	st.elems = []elemInfo{{id: 7, block: dir, line: -1}}
	part := ui.SelectedText{ID: 7, Text: "More info", Start: 0, End: len([]rune("More info"))}
	if got := st.copyMarkdown([]ui.SelectedText{part}); got != ":::details More info" {
		t.Fatalf("copied directive title %q", got)
	}
}

func TestDirectiveStatsDeltaMathAndRender(t *testing.T) {
	cases := []struct {
		from, to string
		want     int64
		ok       bool
	}{
		{"10 → 15", "15", 50, true},
		{"10ms → 15ms", "15ms", 50, true},
		{"10 -> 5", "5", -50, true},
		{"0 → 5", "5", 0, false},
		{"10 → 10", "10", 0, false},
		{"1,000 → 1,500", "1,500", 0, false},
		{"10ms → 15s", "15s", 0, false},
		{"NaN → 5", "5", 0, false},
	}
	for _, tc := range cases {
		from := tc.from
		if strings.Contains(from, "→") || strings.Contains(from, "->") {
			sep := " → "
			if !strings.Contains(from, sep) {
				sep = " -> "
			}
			from = strings.SplitN(from, sep, 2)[0]
		}
		got, ok := statDelta(from, tc.to)
		if ok != tc.ok || got != tc.want {
			t.Errorf("delta(%q, %q) = %d, %v; want %d, %v", tc.from, tc.to, got, ok, tc.want, tc.ok)
		}
	}
	if got := deltaText(-95); got != "−95%" {
		t.Fatalf("negative delta = %q", got)
	}
	if got := deltaText(12); got != "+12%" {
		t.Fatalf("positive delta = %q", got)
	}

	src := ":::stats\n- 10 → 15 · Throughput\n- 0 → 5 · Zero baseline\n- 1,000 → 1,500 · Grouped\n  extra\n:::\n"
	tt := directiveView(t, &src, 800, 500)
	for _, want := range []string{"Throughput", "Zero baseline", "Grouped", "+50%", "extra"} {
		if !tt.HasText(want) {
			t.Fatalf("stat %q missing: %q", want, tt.Texts())
		}
	}
}

func TestDirectiveColumns(t *testing.T) {
	src := ":::columns\n:::column Left\none\n:::\n:::column Right\ntwo\n:::\n:::\n"
	tt := directiveView(t, &src, 900, 600)
	for _, want := range []string{"Left", "Right", "one", "two"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in %q", want, tt.Texts())
		}
	}
	l, _ := tt.Find("Left")
	r, _ := tt.Find("Right")
	if absDiff(l.Y, r.Y) > 1 || l.X >= r.X {
		t.Fatalf("columns not side by side: %v %v", l, r)
	}
	tt = directiveView(t, &src, 300, 700)
	l, _ = tt.Find("Left")
	r, _ = tt.Find("Right")
	if r.Y <= l.Y {
		t.Fatalf("narrow columns did not wrap: %v %v", l, r)
	}
}
