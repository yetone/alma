package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/internal/scene"
	"github.com/egoist/mygo/internal/text"
)

// TestSpanPaintBoxesSkipsOrphanObjectPad checks that spanPaint.boxes does not
// paint a standalone rounded background sliver when a line break separates a
// U+FFFC codePad object span from its inline-code text glyphs, while still
// merging pad objects with adjacent code text and keeping the text free of
// U+2060 word joiners.
func TestSpanPaintBoxesSkipsOrphanObjectPad(t *testing.T) {
	bg := RGBA(128, 128, 128, 0.1)
	const (
		padW  = 5
		padY  = 1.5
		rad   = 3.25
		size  = 12
		glyph = 7
	)
	spans := []Span{
		{Text: "中文"},
		{Text: "\uFFFC", Size: size, ObjectWidth: padW, ObjectHeight: 1, Background: bg, Radius: rad, BackgroundPadding: padY},
		{Text: "foo", Size: size, Background: bg, Radius: rad, BackgroundPadding: padY},
		{Text: "\uFFFC", Size: size, ObjectWidth: padW, ObjectHeight: 1, Background: bg, Radius: rad, BackgroundPadding: padY},
		{Text: "测试"},
	}
	for i, s := range spans {
		if strings.ContainsRune(s.Text, '\u2060') {
			t.Fatalf("span %d unexpectedly contains U+2060: %q", i, s.Text)
		}
	}
	sp := newSpanPaint(spans)
	font := &text.Font{Ascent: 9, Descent: 3}

	t.Run("orphaned leading pad at line end emits no fill", func(t *testing.T) {
		p := &Painter{s: &scene.Scene{}, scale: 1, opacity: 1}
		line := &text.Line{
			Baseline: 14,
			Glyphs: []text.Glyph{
				{Font: font, Size: size, X: 0, Advance: 12, Cluster: 0, Runes: 1},
				{Font: font, Size: size, X: 12, Advance: 12, Cluster: 1, Runes: 1},
				{Size: size, X: 24, Advance: padW, Cluster: 2, Runes: 1, Object: true},
			},
		}
		sp.boxes(p, line, 0, 0, false)
		if len(p.s.Ops) != 0 {
			t.Fatalf("got %d fill ops for orphaned leading pad, want 0: %+v", len(p.s.Ops), p.s.Ops)
		}
	})

	t.Run("orphaned trailing pad at line start emits no fill", func(t *testing.T) {
		p := &Painter{s: &scene.Scene{}, scale: 1, opacity: 1}
		line := &text.Line{
			Baseline: 14,
			Glyphs: []text.Glyph{
				{Size: size, X: 0, Advance: padW, Cluster: 6, Runes: 1, Object: true},
				{Font: font, Size: size, X: padW, Advance: 12, Cluster: 7, Runes: 1},
				{Font: font, Size: size, X: padW + 12, Advance: 12, Cluster: 8, Runes: 1},
			},
		}
		sp.boxes(p, line, 0, 0, false)
		if len(p.s.Ops) != 0 {
			t.Fatalf("got %d fill ops for orphaned trailing pad, want 0: %+v", len(p.s.Ops), p.s.Ops)
		}
	})

	t.Run("code text with trailing pad merges into one box", func(t *testing.T) {
		p := &Painter{s: &scene.Scene{}, scale: 1, opacity: 1}
		line := &text.Line{
			Baseline: 14,
			Glyphs: []text.Glyph{
				{Font: font, Size: size, X: 0, Advance: glyph, Cluster: 3, Runes: 1},
				{Font: font, Size: size, X: glyph, Advance: glyph, Cluster: 4, Runes: 1},
				{Font: font, Size: size, X: 2 * glyph, Advance: glyph, Cluster: 5, Runes: 1},
				{Size: size, X: 3 * glyph, Advance: padW, Cluster: 6, Runes: 1, Object: true},
				{Font: font, Size: size, X: 3*glyph + padW, Advance: 12, Cluster: 7, Runes: 1},
			},
		}
		sp.boxes(p, line, 0, 0, false)
		if len(p.s.Ops) != 1 {
			t.Fatalf("got %d fill ops, want 1: %+v", len(p.s.Ops), p.s.Ops)
		}
		got := p.s.Ops[0]
		if got.Kind != scene.OpFill {
			t.Fatalf("got op kind %v, want OpFill", got.Kind)
		}
		wantW := float32(3*glyph + padW)
		if got.Rect.X != 0 || got.Rect.W != wantW {
			t.Fatalf("got rect %+v, want X=0 W=%v", got.Rect, wantW)
		}
	})

	t.Run("full inline code with both pads merges into one box", func(t *testing.T) {
		p := &Painter{s: &scene.Scene{}, scale: 1, opacity: 1}
		line := &text.Line{
			Baseline: 14,
			Glyphs: []text.Glyph{
				{Font: font, Size: size, X: 0, Advance: 12, Cluster: 0, Runes: 1},
				{Size: size, X: 12, Advance: padW, Cluster: 2, Runes: 1, Object: true},
				{Font: font, Size: size, X: 12 + padW, Advance: glyph, Cluster: 3, Runes: 1},
				{Font: font, Size: size, X: 12 + padW + glyph, Advance: glyph, Cluster: 4, Runes: 1},
				{Font: font, Size: size, X: 12 + padW + 2*glyph, Advance: glyph, Cluster: 5, Runes: 1},
				{Size: size, X: 12 + padW + 3*glyph, Advance: padW, Cluster: 6, Runes: 1, Object: true},
			},
		}
		sp.boxes(p, line, 0, 0, false)
		if len(p.s.Ops) != 1 {
			t.Fatalf("got %d fill ops, want 1: %+v", len(p.s.Ops), p.s.Ops)
		}
		got := p.s.Ops[0]
		wantW := float32(padW + 3*glyph + padW)
		if got.Rect.X != 12 || got.Rect.W != wantW {
			t.Fatalf("got rect %+v, want X=12 W=%v", got.Rect, wantW)
		}
	})

	t.Run("nil font text glyphs still use fallback metrics", func(t *testing.T) {
		p := &Painter{s: &scene.Scene{}, scale: 1, opacity: 1}
		line := &text.Line{
			Baseline: 14,
			Glyphs: []text.Glyph{
				{Size: size, X: 0, Advance: padW, Cluster: 2, Runes: 1, Object: true},
				{Font: nil, Size: size, X: padW, Advance: glyph, Cluster: 3, Runes: 1},
				{Size: size, X: padW + glyph, Advance: padW, Cluster: 6, Runes: 1, Object: true},
			},
		}
		sp.boxes(p, line, 0, 0, false)
		if len(p.s.Ops) != 1 {
			t.Fatalf("got %d fill ops for nil-font code span, want 1", len(p.s.Ops))
		}
		if p.s.Ops[0].Rect.H <= 0 {
			t.Fatalf("expected positive box height, got %+v", p.s.Ops[0].Rect)
		}
	})

	t.Run("orphaned pad does not bleed into a separated code box on the same line", func(t *testing.T) {
		p := &Painter{s: &scene.Scene{}, scale: 1, opacity: 1}
		line := &text.Line{
			Baseline: 14,
			Glyphs: []text.Glyph{
				{Size: size, X: 0, Advance: padW, Cluster: 6, Runes: 1, Object: true},
				{Font: font, Size: size, X: 20, Advance: glyph, Cluster: 3, Runes: 1},
				{Size: size, X: 20 + glyph, Advance: padW, Cluster: 6, Runes: 1, Object: true},
			},
		}
		sp.boxes(p, line, 0, 0, false)
		if len(p.s.Ops) != 1 {
			t.Fatalf("got %d fill ops, want 1: %+v", len(p.s.Ops), p.s.Ops)
		}
		got := p.s.Ops[0]
		if got.Rect.X != 20 || got.Rect.W != glyph+padW {
			t.Fatalf("got rect %+v, want X=20 W=%v", got.Rect, float32(glyph+padW))
		}
	})
}
