package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestHdtContinuousBackground(t *testing.T) {
	// Same SGR fill under default text, white, blue, dim blue and padding.
	spans := herdr.ParseAnsi("\x1b[48;2;50;50;50mdefault\x1b[38;2;255;255;255mwhite\x1b[38;2;117;181;255mblue\x1b[2mdim\x1b[0;48;2;50;50;50m  ")
	if len(spans) != 5 {
		t.Fatalf("unexpected spans: %+v", spans)
	}
	panel := ui.RGB(50, 50, 50)
	blue := ui.RGB(117, 181, 255)
	for _, p := range []*theme.Palette{
		{Foreground: ui.RGB(20, 20, 20), Background: ui.RGB(255, 255, 255)},
		{Dark: true, Foreground: ui.RGB(230, 230, 230), Background: ui.RGB(20, 20, 20)},
	} {
		canvas := hdtCanvas{original: hdtLightPanel([][]herdr.AnsiSpan{spans}), bg: p.Background}
		want := panel
		for i, sp := range spans {
			_, bg, _ := herdr.SpanColors(sp.Style)
			if got, ok := canvas.background(p, bg); !ok || got != want {
				t.Fatalf("run %d: background %v want %v", i, got, want)
			}
			fg := canvas.foreground(p, sp.Style, p.Foreground)
			switch i {
			case 0, 4:
				if termRatio(fg, want) < artTermMinContrast {
					t.Fatalf("inherited text %v unreadable on %v", fg, want)
				}
			case 1:
				if fg != ui.RGB(255, 255, 255) {
					t.Fatalf("white changed: %v", fg)
				}
			case 2:
				if fg != blue {
					t.Fatalf("blue changed: %v", fg)
				}
			case 3:
				if fg != blue.Alpha(.6) {
					t.Fatalf("dim blue: %v", fg)
				}
			}
		}
	}
}

func TestHdtPanelFallback(t *testing.T) {
	const fill = "\x1b[48;2;59;63;70m"
	for _, tc := range []struct {
		screen string
		light  bool
	}{
		{fill + "Approve?\x1b[2m details", true},
		{fill + "\x1b[38;2;147;147;147m unfocused", true},
		{fill + "default text and padding  \x1b[38;2;255;255;255mX", false},
		{fill + "one\x1b[48;2;40;40;40mtwo", false},
	} {
		if got := hdtLightPanel(herdr.AnsiLines(tc.screen)).Set(); got != tc.light {
			t.Fatalf("fallback %v for %q", got, tc.screen)
		}
	}
}

func TestHdtDistinctBackgroundAndInverse(t *testing.T) {
	p := &theme.Palette{Foreground: ui.RGB(20, 20, 20), Background: ui.RGB(255, 255, 255)}
	style := herdr.AnsiStyle{Fg: herdr.Color{Kind: herdr.ColorRGB, R: 147, G: 147, B: 147}, Bg: herdr.Color{Kind: herdr.ColorRGB, R: 40, G: 40, B: 40}}
	canvas := hdtCanvas{original: herdr.Color{Kind: herdr.ColorRGB, R: 50, G: 50, B: 50}, bg: p.Background}
	for _, inv := range []bool{false, true} {
		style.Inverse = inv
		_, b, _ := herdr.SpanColors(style)
		bg, ok := canvas.background(p, b)
		fg := canvas.foreground(p, style, p.Foreground)
		if inv {
			fg, bg = bg, fg
		}
		if !ok || fg != ui.RGB(147, 147, 147) || bg != ui.RGB(40, 40, 40) {
			t.Fatalf("inverse %v: got %v on %v", inv, fg, bg)
		}
	}
}

// Grok Build paints its entire screen #141414 with explicit bright text and
// borders. In Light Mode paintColors must keep Grok's dark canvas instead of
// turning blank/muted cells white while leaving bright/border runs black.
func TestHdtPaintColorsGrokDarkCanvasLightTheme(t *testing.T) {
	light := &theme.Palette{Background: ui.RGB(255, 255, 255), Foreground: ui.RGB(20, 20, 20)}
	grokScreen := "\x1b[48;2;20;20;20m\x1b[38;2;51;51;51m╭──────────────────────────────╮\x1b[0m\n" +
		"\x1b[48;2;20;20;20m\x1b[38;2;225;225;225m  Do you trust this directory? \x1b[0m\n" +
		"\x1b[48;2;20;20;20m\x1b[38;2;120;120;120m  /private/tmp/app             \x1b[0m\n" +
		"\x1b[48;2;20;20;20m\x1b[38;2;224;175;104m  Grok Build may modify files  \x1b[0m\n" +
		"\x1b[48;2;20;20;20m\x1b[38;2;51;51;51m╰──────────────────────────────╯\x1b[0m"
	lines := herdr.AnsiLines(grokScreen)
	bg, fg, ok := herdr.ScreenBackground(lines)
	if !ok {
		t.Fatal("expected ScreenBackground ok for Grok screen")
	}
	st := &hdtScreenState{paintBg: bg, paintFg: fg, paintOK: ok, panel: hdtLightPanel(lines)}
	if st.panel.Set() {
		t.Fatal("expected ScreenOwnsDarkText true for Grok dark canvas")
	}
	gotBg, gotFg, gotOK := st.paintColors(light)
	if !gotOK || gotBg != ui.RGB(20, 20, 20) || gotFg != ui.RGB(230, 230, 230) {
		t.Fatalf("grok paintColors = (%v, %v, %v), want (#141414, #e6e6e6, true)", gotBg, gotFg, gotOK)
	}

	// Codex's tall composer uses default-color text on dark grey: still becomes light panel.
	codexScreen := "\x1b[48;2;59;63;70m  line one  \x1b[0m\n\x1b[48;2;59;63;70m  line two  \x1b[0m\n\x1b[48;2;59;63;70m  line three  \x1b[0m"
	clines := herdr.AnsiLines(codexScreen)
	cbg, cfg, cok := herdr.ScreenBackground(clines)
	cst := &hdtScreenState{paintBg: cbg, paintFg: cfg, paintOK: cok, panel: hdtLightPanel(clines)}
	if !cst.panel.Set() {
		t.Fatal("expected ScreenOwnsDarkText false for Codex default-fg composer")
	}
	cGotBg, cGotFg, _ := cst.paintColors(light)
	wantPanel := light.Background.Mix(light.Foreground, 0.06)
	if cGotBg != wantPanel || cGotFg != light.Foreground {
		t.Fatalf("codex paintColors = (%v, %v), want (%v, %v)", cGotBg, cGotFg, wantPanel, light.Foreground)
	}
}

func TestHdsWsMachineTag(t *testing.T) {
	localOnly := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:1", Label: "alma"}},
	}
	if got := hdsWsMachine(localOnly, nil, &localOnly.Workspaces[0]); got != "" {
		t.Fatalf("single machine should omit tag, got %q", got)
	}
	mixed := herdr.Snapshot{
		Workspaces: []herdr.Workspace{
			{ID: "hc:1", Label: "alma"},
			{ID: "hc:2", Label: "alma", Machine: "mac2"},
		},
	}
	host := &herdr.Host{ID: "h1", Label: "HQ", Remote: true}
	if got := hdsWsTitle(mixed, host, &mixed.Workspaces[0]); got != "alma · HQ" {
		t.Fatalf("local colliding ws title = %q, want alma · HQ", got)
	}
	if got := hdsWsTitle(mixed, host, &mixed.Workspaces[1]); got != "alma · mac2" {
		t.Fatalf("remote ws title = %q, want alma · mac2", got)
	}
}
