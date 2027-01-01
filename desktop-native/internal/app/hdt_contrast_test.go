package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestHdtLightContrast(t *testing.T) {
	white := ui.RGB(255, 255, 255)
	p := &theme.Palette{Background: white, Foreground: ui.RGB(28, 28, 33)}
	for _, tc := range []struct {
		sgr string
		min float64
	}{
		// Highlight, slash command, timing and status line from #1079.
		{"38;2;115;166;250", 4.5}, {"38;2;177;185;249", 4.5},
		{"38;2;168;168;168", 4.5}, {"38;2;102;217;230", 4.5},
		{"96", 4.5}, {"38;5;159", 4.5}, {"2;38;2;115;166;250", 3},
	} {
		s := herdr.ParseAnsi("\x1b[" + tc.sgr + "mtext")[0].Style
		for _, canvas := range []ui.Color{white, ui.RGB(230, 222, 204)} {
			got := make(hdtInk).foreground(p, p.Foreground, canvas, s, false)
			if r := termRatio(got.Over(canvas), canvas); r < tc.min {
				t.Errorf("SGR %s on %v: got %.2f, want >= %.1f", tc.sgr, canvas, r, tc.min)
			}
		}
	}
}

func TestHdtContrastUsesPaintedBackground(t *testing.T) {
	white, dark := ui.RGB(255, 255, 255), ui.RGB(20, 20, 20)
	p := &theme.Palette{Background: white, Foreground: dark}
	pale := herdr.Color{Kind: herdr.ColorRGB, R: 177, G: 185, B: 249}
	black := herdr.Color{Kind: herdr.ColorRGB}
	purple := ui.RGB(177, 185, 249)
	for _, tc := range []struct {
		name         string
		s            herdr.AnsiStyle
		canvas, want ui.Color
	}{
		{"body", herdr.AnsiStyle{}, white, dark},
		{"painted canvas", herdr.AnsiStyle{Fg: pale}, dark, purple},
		{"explicit fill", herdr.AnsiStyle{Fg: pale, Bg: black}, white, purple},
		{"inverse", herdr.AnsiStyle{Fg: black, Bg: pale, Inverse: true}, white, purple},
		{"readable dim", herdr.AnsiStyle{Fg: black, Dim: true}, white, ui.RGB(0, 0, 0).Alpha(0.6)},
	} {
		if got := make(hdtInk).foreground(p, dark, tc.canvas, tc.s, false); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
	// Dim affects both passes. Black at 60% over white is grey, not black.
	s := herdr.AnsiStyle{Fg: pale, Bg: black, Dim: true}
	bg := ui.RGB(0, 0, 0).Alpha(0.6).Over(white)
	if got := make(hdtInk).foreground(p, dark, white, s, false); termRatio(got.Over(bg), bg) < 3 {
		t.Errorf("dim on translucent fill: %v on %v", got, bg)
	}
	s = herdr.AnsiStyle{Fg: pale}
	ink := make(hdtInk)
	if got := ink.foreground(p, dark, white, s, false); termRatio(got, white) < 4.5 {
		t.Errorf("unreadable text: %v", got)
	}
	// A border sharing the text's style must bypass the cached correction.
	if got := ink.foreground(p, dark, white, s, true); got != purple {
		t.Errorf("recolored block graphics: %v", got)
	}
	p.Dark = true
	if got := make(hdtInk).foreground(p, white, white, s, false); got != purple {
		t.Errorf("recolored dark theme: %v", got)
	}
}
