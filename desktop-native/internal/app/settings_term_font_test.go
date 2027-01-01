package app

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// JetBrains Mono comes with the app (Discord: fengweilin): registered as a
// monospaced family, drawn when a terminal's font setting names it, and
// shipped with its license.
func TestTerminalFontBundled(t *testing.T) {
	theme.RegisterFonts()
	i := slices.IndexFunc(ui.FontFamilies(), func(f ui.FontFamily) bool { return f.Name == theme.FontTerminal })
	if i < 0 {
		t.Fatalf("%s is not a font family", theme.FontTerminal)
	}
	if f := ui.FontFamilies()[i]; !f.Registered || !f.Monospaced {
		t.Fatalf("%s: %+v, want registered and monospaced", theme.FontTerminal, f)
	}
	// Its advance is 600/1000 em; Menlo's, the default, 1233/2048.
	for _, family := range []string{theme.FontTerminal, herdr.TerminalFontStack(theme.FontTerminal, nil)} {
		for _, s := range []string{"W", "i", "m"} {
			g := ui.Shape(s, ui.Font{Family: family, Size: 100})
			if len(g) != 1 || math.Abs(float64(g[0].Advance)-60) > .05 {
				t.Fatalf("%q in %q: %+v, want one glyph 60 wide", s, family, g)
			}
		}
		if g := ui.Shape("W", ui.Font{Family: family, Size: 100, Weight: 700}); len(g) != 1 || math.Abs(float64(g[0].Advance)-60) > .05 {
			t.Fatalf("bold W in %q: %+v", family, g)
		}
	}
	for _, want := range []string{"SIL OPEN FONT LICENSE Version 1.1", "The JetBrains Mono Project Authors"} {
		if !strings.Contains(theme.JetBrainsMonoLicense, want) {
			t.Fatalf("the bundled license lacks %q", want)
		}
	}
}

func TestUISFontList(t *testing.T) {
	got := uiSFontList([]string{"JetBrains Mono"}, []string{"Andale Mono", "jetbrains mono", "Menlo"})
	if want := []string{"JetBrains Mono", "Andale Mono", "Menlo"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	sys := []string{"Menlo"}
	if got := uiSFontList(nil, sys); !slices.Equal(got, sys) {
		t.Fatalf("no bundled: %q", got)
	}
}

// Settings → Terminal → Font Family offers JetBrains Mono, which the
// system's list doesn't have, and picking it sets terminal.fontFamily.
func TestTerminalFontPicker(t *testing.T) {
	sh := newSettingsHarness(t, "ui", 4200)
	s := &sh.a.sw
	s.set("terminal.fontFamily", "Courier New")
	sh.frames(20)
	if err := sh.tt.Click("Courier New"); err != nil {
		t.Fatalf("no terminal font picker: %v (%q)", err, sh.tt.Texts())
	}
	sh.frames(20)
	if err := sh.tt.Click(theme.FontTerminal); err != nil {
		t.Fatalf("%s is not offered: %v (%q)", theme.FontTerminal, err, sh.tt.Texts())
	}
	sh.frames(10)
	if v := s.str("terminal.fontFamily"); v != theme.FontTerminal {
		t.Fatalf("terminal.fontFamily = %q after picking %s", v, theme.FontTerminal)
	}
}

func TestTerminalLineHeightPicker(t *testing.T) {
	sh := newSettingsHarness(t, "ui", 2400)
	sh.tt.SetRendering(false)
	sh.frames(5)
	if !sh.tt.HasText("Line height") || !sh.a.sw.atDefault("terminal.lineHeight") {
		t.Fatal("missing automatic terminal line height")
	}
	sh.click(t, "Auto")
	sh.frames(10)
	sh.click(t, "1.5×")
	sh.waitPut(t, 1)
	sh.frames(5)
	if got := sh.a.artTermSetting("lineHeight"); got != 1.5 {
		t.Fatalf("saved line height = %v, want 1.5", got)
	}
	r, ok := resetNear(sh, "Line height")
	if !ok {
		t.Fatal("no reset after choosing a line height")
	}
	sh.tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	sh.waitPut(t, 2)
	sh.frames(5)
	if !sh.a.sw.atDefault("terminal.lineHeight") || sh.a.n3bFace().lineHeight != ga1LineHeight {
		t.Fatal("reset did not restore automatic spacing")
	}
}

// Changing only the vertical pitch must also update an already-open
// terminal. In particular an old row cache must not keep the previous grid.
func TestTerminalLineHeightWorkspace(t *testing.T) {
	a := New()
	term := map[string]any{"fontSize": 13.0}
	a.settingsTree = map[string]any{"terminal": term}
	var st artTermState
	auto := *a.artTermMetrics(&st, 1.25)
	for _, v := range []any{0.0, 0.9, 2.1, math.NaN(), "bad"} {
		term["lineHeight"] = v
		if m := a.artTermMetrics(&st, 1.25); m.ch != auto.ch || a.n3bFace().lineHeight != ga1LineHeight {
			t.Fatalf("line height %v did not fall back to automatic", v)
		}
	}
	cols, _ := artTermFit(800, 480, &auto)
	term["lineHeight"] = 1.5
	m := a.artTermMetrics(&st, 1.25)
	// 13 × 1.5 at 125% gives 24 device pixels, 19.2 DIP.
	if got, rows := artTermFit(800, 480, m); got != cols || rows != 25 || m.ch != 19.2 || m.cw != auto.cw || m.font.Size != 13 {
		t.Fatalf("grid %dx%d, metrics %+v, want %dx25 at 13px", got, rows, m, cols)
	}
	if _, rows := artTermFit(800, 479, m); rows != 24 {
		t.Fatalf("short viewport holds %d rows, want 24", rows)
	}
	ss := &artTermSession{vt: newVT(cols, 25)}
	ss.vt.Write([]byte("first\r\n中文\r\nlast"))
	a.artTermPointer(&st, ss, m, ui.InputEvent{Kind: ui.InputPointerDown, Y: 1.9 * m.ch, Clicks: 3})
	if got := ss.selText(); got != "中文" {
		t.Fatalf("selected %q, want second row", got)
	}
	if got := a.artTermMetrics(&st, 2).ch; got != 19.5 {
		t.Fatalf("row height after switching displays = %v, want 19.5", got)
	}
	term["lineHeight"] = 0.0
	if got := a.artTermMetrics(&st, 2); got.ch != auto.ch || got.baseline != auto.baseline {
		t.Fatal("Auto did not restore the font's metrics")
	}
}

func TestTerminalLineHeightHerdr(t *testing.T) {
	const size, scale = 13, 1.25
	fs := herdr.ScreenState{Text: "first\n中文\nlast", Cols: 80, Rows: 3,
		Cursor: &herdr.TerminalCursor{Row: 2, Col: 1, Visible: true}}
	st := hdtScreenState{top: hdtPadTop, cellW: 8}
	lay := hdtLay{mode: "original", columns: 80, family: theme.FontTerminal, size: size}
	for _, h := range []float64{1, 1.25, 1.5, 2} {
		lay.pitch = ga1RowPitch(size, scale, h)
		st.lay(lay, fs.Text, fs) // same screen and font, only the row pitch changes
		y := st.top + 2.5*lay.pitch
		rect, visible := st.cursorCaret(300)
		_, row, ok := st.mouseCell(hdtPadX+4, y)
		if !ok || row != 3 || st.pos(hdtPadX+4, y)[0] != 2 || !visible || rect.Y != st.top+2*lay.pitch || rect.H != lay.pitch {
			t.Fatalf("line height %v: mouse row %d and caret %+v should both be on the last line", h, row, rect)
		}
	}
}
