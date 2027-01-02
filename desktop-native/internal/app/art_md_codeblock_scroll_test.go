package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// Long lines inside a fenced code block in the artifact Markdown preview must
// scroll sideways instead of being clipped at the right edge.
func TestArtMdCodeBlockScrollsHorizontally(t *testing.T) {
	a, _ := liveApp()
	s := &artState{}
	src := "```powershell\n" +
		`$env:PATH = "C:\Program Files\CMake\bin;$env:PATH"` + "\n" +
		`cargo test --offline --manifest-path src-tauri/Cargo.toml --features desktop -- --nocapture` + "\n" +
		"```\n"

	tt := ui.NewTester(func(c *ui.Context) {
		o := markdown.Options{
			CodeBlock: func(c *ui.Context, b *markdown.CodeBlockView) {
				a.artMdCodeBlock(c, b, s, false)
			},
		}
		ui.Column(c).Width(320).Padding(13).Children(func() {
			markdown.View(c, src, &o)
		})
	}, 400, 300)

	for i := 0; i < 4; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}

	lineNumBefore, ok := tt.Find("2")
	if !ok {
		t.Fatalf("line number 2 not found in %v", tt.Texts())
	}

	scrollX := lineNumBefore.X + 80
	scrollY := lineNumBefore.Y + lineNumBefore.H/2
	for i := 0; i < 20; i++ {
		tt.Scroll(scrollX, scrollY, 40, 0)
		tt.Frame()
	}

	lineNumAfter, ok := tt.Find("2")
	if !ok {
		t.Fatalf("line number 2 not found after scrolling in %v", tt.Texts())
	}
	if lineNumAfter.X >= lineNumBefore.X {
		t.Fatalf("code block did not scroll horizontally: line 2 X stayed at %v (before %v)", lineNumAfter.X, lineNumBefore.X)
	}
}
