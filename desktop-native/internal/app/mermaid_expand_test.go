package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const merExpandCode = "graph TD\n A[Start]-->B[Middle]\n B-->C[End]"
const merExpandDoc = "# Flow\n\n```mermaid\n" + merExpandCode + "\n```\n"

// merExpandBlock is the state of the one diagram drawn, and a point on it.
func merExpandBlock(t *testing.T, tt *ui.Tester) (*msgMdBlock, float32, float32) {
	t.Helper()
	r, ok := tt.Find("Expand diagram")
	if !ok {
		t.Fatalf("no Expand button: %q", tt.Texts())
	}
	var st *msgMdBlock
	for _, b := range msgMdBlocks {
		if b.mer != nil && strings.TrimSpace(b.merCode) == merExpandCode {
			st = b
			break
		}
	}
	if st == nil {
		t.Fatal("no diagram drawn")
	}
	return st, r.X - 120, r.Y + 90
}

// Closing a fence keeps that diagram's zoom without changing a sibling
// Markdown view's diagram at the same block index.
func TestMermaidFenceCloseKeepsIndependentZoom(t *testing.T) {
	fxWithLang(t, "en")
	a := New()
	defer a.Close()
	o := markdown.Options{
		Code:   map[string]func(*ui.Context, *markdown.CodeBlockView){"mermaid": a.msgMermaidBlock(false)},
		Reveal: &markdown.Reveal{Unit: markdown.AtOnce},
	}
	const src = "```mermaid\n" + merExpandCode + "\n"
	open := true
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().Children(func() {
			if open {
				markdown.Stream(c.Key("first"), src, &o)
			} else {
				markdown.View(c.Key("first"), src+"```", &o)
			}
			markdown.View(c.Key("second"), src+"```", &o)
		})
	}, 800, 900)
	tt.Frame()
	if len(tt.FindAll("100%")) != 2 {
		t.Fatalf("both diagrams must be visible before zoom: %q", tt.Texts())
	}
	if err := tt.Click("Zoom in"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("125%"); !ok {
		t.Fatalf("first diagram did not zoom before fence close: %q", tt.Texts())
	}
	open = false
	tt.Frame()
	if len(tt.FindAll("125%")) != 1 || len(tt.FindAll("100%")) != 1 {
		t.Fatalf("want one zoomed diagram and one unchanged after fence close; got %q", tt.Texts())
	}
}

// A click on a chat's diagram, or its Expand button, opens it full screen
// at once, and Escape or Close goes back to the chat (X: @4swYgvF1v935664).
func TestMermaidOpensFullScreenInOneStep(t *testing.T) {
	fxWithLang(t, "en")
	msgMdBlocksLRU.clear()
	a, tt := mdDock(merExpandDoc)
	s := a.apS()
	open := func() bool { return s.open && s.full }
	_, x, y := merExpandBlock(t, tt)

	tt.Move(x, y)
	tt.Frame()
	if tt.Cursor() != ui.CursorZoomIn {
		t.Errorf("the cursor over the diagram is %v, not zoom-in", tt.Cursor())
	}
	mermaidDrawn(t, tt)
	mdShot(t, tt, "mermaid-chat")
	tt.ClickAt(x, y)
	mdSettle(tt)
	if !open() {
		t.Fatal("a click on the diagram did not open it full screen")
	}
	mermaidDrawn(t, tt)
	mdShot(t, tt, "mermaid-full")
	tt.Key(0, ui.KeyEscape)
	mdSettle(tt)
	if s.open || s.full || len(s.arts) != 0 {
		t.Fatalf("after Escape: open %v full %v, %d artifacts left", s.open, s.full, len(s.arts))
	}

	if err := tt.Click("Expand diagram"); err != nil {
		t.Fatal(err)
	}
	mdSettle(tt)
	if !open() {
		t.Fatal("Expand did not open the diagram full screen")
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	mdSettle(tt)
	if s.open || s.full || len(s.arts) != 0 {
		t.Fatalf("after Close: open %v full %v, %d artifacts left", s.open, s.full, len(s.arts))
	}

	// Leaving full screen by its own button keeps the side panel.
	if err := tt.Click("Expand diagram"); err != nil {
		t.Fatal(err)
	}
	mdSettle(tt)
	if err := tt.Click("Exit fullscreen"); err != nil {
		t.Fatal(err)
	}
	mdSettle(tt)
	if !s.open || s.full {
		t.Fatalf("after Exit fullscreen: open %v full %v", s.open, s.full)
	}
}

// Drags move a diagram only once it is zoomed in, and never open it.
func TestMermaidDragMovesOnlyWhenZoomed(t *testing.T) {
	fxWithLang(t, "en")
	msgMdBlocksLRU.clear()
	a, tt := mdDock(merExpandDoc)
	s := a.apS()
	drag := func() (float32, float32) {
		st, x, y := merExpandBlock(t, tt)
		tt.Move(x, y)
		tt.Frame()
		tt.Press(x, y)
		tt.Frame()
		for i := range 5 {
			tt.Move(x-float32(i+1)*8, y+float32(i+1)*4)
			tt.Frame()
		}
		tt.Release(x-40, y+20)
		tt.Frame()
		tt.Frame()
		if s.open {
			t.Fatal("a drag opened the diagram")
		}
		return st.panX, st.panY
	}
	if px, py := drag(); px != 0 || py != 0 {
		t.Errorf("at its own size a drag moved the diagram by %v,%v", px, py)
	}
	if err := tt.Click("Zoom in"); err != nil {
		t.Fatal(err)
	}
	mdSettle(tt)
	if px, py := drag(); px > -30 || py < 10 {
		t.Errorf("zoomed in, a drag of -40,20 moved the diagram by %v,%v", px, py)
	}
	// A press that stays put still opens it, also after a drag.
	_, x, y := merExpandBlock(t, tt)
	tt.Advance(time.Second)
	tt.ClickAt(x, y)
	mdSettle(tt)
	if !s.open || !s.full {
		t.Error("a click on the zoomed diagram did not open it")
	}
}

// Leaving a diagram goes back to the artifact that was open in the side
// panel before it.
func TestMermaidGoesBackToTheOpenArtifact(t *testing.T) {
	fxWithLang(t, "en")
	msgMdBlocksLRU.clear()
	a, tt := mdDock(merExpandDoc)
	s := a.apS()
	a.apOpenArtifact(apArtifact{id: "x", typ: "code", title: "main.go", lang: "go", content: "package main"})
	mdSettle(tt)
	a.apExpandMermaid("graph TD\n A-->B")
	mdSettle(tt)
	if !s.full || len(s.arts) != 2 || s.active == "x" {
		t.Fatalf("full %v, %d artifacts, active %q", s.full, len(s.arts), s.active)
	}
	tt.Key(0, ui.KeyEscape)
	mdSettle(tt)
	if !s.open || s.full || s.active != "x" || s.mode != "code" || len(s.arts) != 1 {
		t.Fatalf("open %v full %v active %q mode %q, %d artifacts", s.open, s.full, s.active, s.mode, len(s.arts))
	}
}

// A side chat draws in the page's own panel: its diagram stays open there.
func TestMermaidFromASideChatStaysOpen(t *testing.T) {
	fxWithLang(t, "en")
	ux34Sides = map[string]*ux34Side{}
	defer func() { ux34Sides = nil }()
	a, _ := liveApp()
	a.post = func(func()) {}
	tt := ui.NewTester(a.View, 1400, 820)
	mdSettle(tt)
	d, _ := liveApp()
	d.rc.dock, d.rc.parent, d.current = true, a, "side"
	d.apExpandMermaid("graph TD\n A-->B")
	mdSettle(tt)
	if s := a.apS(); !s.open || !s.full || len(s.arts) != 1 {
		t.Fatalf("open %v full %v, %d artifacts", s.open, s.full, len(s.arts))
	}
	if !d.apLeaveFull() || a.apS().open {
		t.Error("it did not go back to the chat")
	}
}

// mermaidDrawn waits until the renderer's own drawing has come in.
func mermaidDrawn(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); m2BmPending() > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the diagram isn't drawn")
		}
	}
	mdSettle(tt)
}
