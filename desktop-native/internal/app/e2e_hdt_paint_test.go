//go:build e2e

package app

// Origin 59ecfb21: a full-screen app's painted background fills the
// terminal view, not only the cells behind its text; a plain shell keeps
// the view's own.

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdtPaintSetup is the screen of a fake host serving screen.
func hdtPaintSetup(t *testing.T, screen string) *n3bScreenE2E {
	f := n3bScreenFixture(t)
	f.Screen, f.History = screen, screen
	h := &n3bHost{}
	srv := n3bFakeHost(t, f, h)
	sb := 200
	e := &n3bScreenE2E{h: h}
	e.pane = &hdtPane{HostID: herdr.LocalHostID, HostName: "This Mac", ID: "p1", AgentStatus: "idle", Scrollback: &sb,
		Backend: &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL}}
	e.a, e.p, e.tt = hdtE2E(t, 1014, 742, func(a *App, c *ui.Context, pal *theme.Palette) {
		e.pal = pal
		ui.Column(c).Grow(1).FillHeight().Children(func() { a.hdtScreen(c, pal, e.pane) })
	})
	e.a.post = func(fn func()) { e.p.post(func() { fn(); e.tt.Frame() }) }
	return e
}

func TestE2EHdtScreenPaintFillsView(t *testing.T) {
	painted := ui.RGB(20, 20, 20)
	// A full-screen app with a colored title and mostly inherited body
	// text must keep its dark canvas under both, right out to the gutter.
	rows := []string{"\x1b[48;2;20;20;20;38;2;255;255;255mTitle\x1b[0m"}
	for i := range 30 {
		rows = append(rows, "\x1b[48;2;20;20;20m  row "+itoa(i)+"\x1b[0m")
	}
	for _, tc := range []struct {
		name, screen string
		paint        bool
	}{
		{"painted", strings.Join(rows, "\n"), true},
		{"plain", "$ ls\na b c\n" + n3bPrompt, false},
	} {
		e := hdtPaintSetup(t, tc.screen)
		for _, scheme := range []string{"light", "dark"} {
			e.a.themeSetting = scheme
			e.tt.SetDark(scheme == "dark")
			e.ready(t)
			e.tt.Move(2, 2)
			hdtSettle(e.p, e.tt, 400*time.Millisecond)
			want := e.pal.Background
			if tc.paint {
				want = painted
			}
			img := e.tt.Image()
			// Past the rows' text, and in the view's padding below them.
			for _, at := range [][2]float32{{900, 300}, {5, 738}, {1005, 300}} {
				if c := n3bPx(img, at[0], at[1]); !n3bNear(c, want) {
					t.Errorf("%s %s: (%v, %v) = %v, want %v", tc.name, scheme, at[0], at[1], c, want)
				}
			}
			_, fg, _ := e.st().paintColors(e.pal)
			wantFg := e.pal.Foreground
			if tc.paint {
				wantFg = ui.RGB(230, 230, 230) // the text left in the default color, readable on it
			}
			if fg != wantFg {
				t.Errorf("%s %s: text color %v, want %v", tc.name, scheme, fg, wantFg)
			}
			shot(t, e.tt, "hdt-paint-"+tc.name+"-"+scheme)
		}
	}
}

// xsw on Discord: codex, believing the terminal dark, shades its approval
// panel dark grey under text in the default color; a light theme draws that
// panel light, so the text reads; a dark theme keeps codex's grey.
func TestE2EHdtCodexPanelLight(t *testing.T) {
	panel := ui.RGB(59, 63, 70)
	p := "\x1b[48;2;59;63;70m"
	screen := strings.Join([]string{
		"$ codex",
		"",
		p + "                                                            \x1b[0m",
		p + "  Would you like to run the following command?              \x1b[0m",
		p + "  \x1b[2mEnvironment: local\x1b[22m                                        \x1b[0m",
		p + "                                                            \x1b[0m",
		"\x1b[44m› 1. Yes, proceed (y)\x1b[0m",
		"  2. No, and tell Codex what to do differently (esc)",
	}, "\n")
	e := hdtPaintSetup(t, screen)
	for _, scheme := range []string{"light", "dark"} {
		e.a.themeSetting = scheme
		e.tt.SetDark(scheme == "dark")
		e.ready(t)
		e.tt.Move(2, 2)
		hdtSettle(e.p, e.tt, 400*time.Millisecond)
		img := e.tt.Image()
		b := img.Bounds()
		found := 0
		for y := b.Min.Y; y < b.Max.Y; y += 2 {
			for x := b.Min.X; x < b.Max.X; x += 2 {
				r, g, bl, _ := img.At(x, y).RGBA()
				d := func(a uint32, b uint8) bool { return max(int(a>>8)-int(b), int(b)-int(a>>8)) <= 6 }
				if d(r, panel.R) && d(g, panel.G) && d(bl, panel.B) {
					found++
				}
			}
		}
		if dark := scheme == "dark"; dark != (found > 100) {
			t.Errorf("%s: %d pixels of codex's dark panel", scheme, found)
		}
		shot(t, e.tt, "hdt-codex-panel-"+scheme)
	}
}

func TestE2EHdtContinuousPanel(t *testing.T) {
	const row = "\x1b[48;2;50;50;50mdefault  \x1b[38;2;255;255;255mwhite  \x1b[38;2;117;181;255mblue  \x1b[2mdim  \x1b[0;48;2;50;50;50m       \x1b[0m"
	e := hdtPaintSetup(t, "$ test\n"+row+"\n$")
	for _, scheme := range []string{"light", "dark"} {
		e.a.themeSetting = scheme
		e.tt.SetDark(scheme == "dark")
		e.ready(t)
		e.tt.Move(2, 2)
		hdtSettle(e.p, e.tt, 300*time.Millisecond)
		st := e.st()
		img := e.tt.Image()
		if len(st.rows) < 2 || len(st.rows[1].runs) != 5 {
			t.Fatal("missing panel runs")
		}
		for _, run := range st.rows[1].runs {
			// Sample the trailing space of each run, clear of any glyph.
			x := hdtPadX + run.x + run.w - 2
			y := st.top + st.metrics.lh*1.5 - st.scrollY
			px := n3bPx(img, x, y)
			if px.R != 50 || px.G != 50 || px.B != 50 {
				t.Errorf("%s at (%v,%v): %v, want #323232", scheme, x, y, px)
			}
		}
	}
}
