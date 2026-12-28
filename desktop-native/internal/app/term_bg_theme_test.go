package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A custom theme's base30 terminal_bg colors the terminal panel alone;
// left out, the terminal keeps the app background.
func TestTerminalBgFromTheme(t *testing.T) {
	b30 := tcDefaultBase30()
	b30["black"], b30["white"] = "#f7f5f0", "#23211e"
	pal := tcPaletteFrom(false, tcMap("light", b30))
	tcLayTerminalBg(pal, b30)
	if pal.TerminalBackground() != pal.Background {
		t.Fatalf("unset terminal_bg: terminal %v, want the app background %v", pal.TerminalBackground(), pal.Background)
	}
	b30["terminal_bg"] = "#f0e6d2"
	pal = tcPaletteFrom(false, tcMap("light", b30))
	tcLayTerminalBg(pal, b30)
	if pal.TerminalBackground() != ui.Hex("#f0e6d2") {
		t.Fatalf("terminal_bg: %v, want #f0e6d2", pal.TerminalBackground())
	}
	if pal.Background != ui.Hex("#f7f5f0") {
		t.Fatalf("app background moved with terminal_bg: %v", pal.Background)
	}
	a, _ := liveApp()
	th := a.e1TermTheme(pal)
	if th.bg != ui.Hex("#f0e6d2") || th.fg != pal.Foreground {
		t.Fatalf("terminal theme bg/fg %v/%v, want the terminal_bg %v and the palette's fg %v",
			th.bg, th.fg, ui.Hex("#f0e6d2"), pal.Foreground)
	}
	p := theme.For(false)
	if th := a.e1TermTheme(p); th.bg != p.Background {
		t.Fatalf("default terminal bg %v, want the app background %v", th.bg, p.Background)
	}
}

// The editor's Terminal card: an unset terminal_bg shows the app
// background it follows, and setting it keeps that default.
func TestTcEditorTerminalBgDefault(t *testing.T) {
	e := &tcEditor{typ: "light", base30: tcDefaultBase30()}
	e.base30["black"] = "#f7f5f0"
	if got := e.optionalDefault("terminal_bg"); got != "#f7f5f0" {
		t.Fatalf("default terminal_bg %s, want #f7f5f0", got)
	}
	e.base30["terminal_bg"] = "#f0e6d2"
	if got := e.optionalDefault("terminal_bg"); got != "#f7f5f0" {
		t.Fatalf("the default moved with the set value: %s", got)
	}
	found := false
	for _, g := range tcBase30Groups {
		if len(g.keys) == 1 && g.keys[0] == "terminal_bg" {
			found = g.optional
		}
	}
	if !found {
		t.Fatalf("no optional Terminal group for terminal_bg in tcBase30Groups")
	}
}
