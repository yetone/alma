package app

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// e1TermCache keeps the last theme built per App, keyed by palette and
// scheme, so the grid does not rebuild it every frame.
var e1TermCache = map[*App]*e1TermCached{}

type e1TermCached struct {
	key string
	th  *artTermTheme
}

// e1TermDarkBase16 / e1TermLightBase16 are shiki-theme.ts's
// DEFAULT_DARK_BASE16 / DEFAULT_LIGHT_BASE16.
var e1TermDarkBase16 = map[string]string{
	"base00": "#282c34", "base02": "#3e4451", "base03": "#7f848e", "base08": "#e06c75",
	"base0A": "#e5c07b", "base0B": "#98c379", "base0C": "#56b6c2", "base0D": "#61afef", "base0E": "#c678dd",
}

var e1TermLightBase16 = map[string]string{
	"base00": "#fafafa", "base02": "#e5e5e6", "base03": "#a0a1a7", "base08": "#e45649",
	"base0A": "#c18401", "base0B": "#50a14f", "base0C": "#0184bc", "base0D": "#4078f2", "base0E": "#a626a4",
}

// e1TermScheme is the base_16 of the base46 or custom scheme picked for
// this mode (applyBase46Theme sets the --syntax-* vars only for those),
// with its type; nil when the built-in or a plugin theme is active.
func (a *App) e1TermScheme(dark bool) (map[string]string, string, string) {
	d := a.tcStore()
	var plugin, name string
	if d.preview != nil {
		name = *d.preview
	} else if cfg := a.tcConfig(); cfg != nil {
		plugin, name = a.tcModeTheme(cfg, dark)
	}
	if plugin != "" || name == "" {
		return nil, "", ""
	}
	if strings.HasPrefix(name, "custom:") {
		for _, t := range d.customs {
			if t.Name == strings.TrimPrefix(name, "custom:") {
				return t.Base16, t.Type, name + fmt.Sprint(d.gen)
			}
		}
		return nil, "", ""
	}
	if b := tcThemes[name]; b != nil {
		return b.Base16, b.Type, name
	}
	return nil, "", ""
}

// e1TermTheme is TerminalContainer's buildTerminalThemeFromCSS: the
// background and foreground follow the app palette, the ANSI colors the
// active scheme's base16 (getSyntaxCSSVariables), with the component's
// own fallbacks when no scheme sets them.
func (a *App) e1TermTheme(p *theme.Palette) *artTermTheme {
	b16, typ, name := a.e1TermScheme(p.Dark)
	key := fmt.Sprint(p.Dark, p.Background, p.TerminalBg, p.Foreground, name)
	if ce := e1TermCache[a]; ce != nil && ce.key == key {
		return ce.th
	}
	fb := artTermThemeFor(p.Dark)
	t := &artTermTheme{bg: p.TerminalBackground(), fg: p.Foreground, sel: fb.sel}
	red, green, yellow, blue := fb.ansi[1], fb.ansi[2], fb.ansi[3], fb.ansi[4]
	magenta, cyan, comment := fb.ansi[5], fb.ansi[6], fb.ansi[8]
	if b16 != nil {
		def := e1TermLightBase16
		isDark := typ == "dark"
		if isDark {
			def = e1TermDarkBase16
		}
		get := func(k string) string {
			if v := b16[k]; v != "" {
				return v
			}
			return def[k]
		}
		h := ui.Hex
		t.sel = h(get("base02"))
		red, green, yellow, blue = h(get("base08")), h(get("base0B")), h(get("base0A")), h(get("base0D"))
		magenta, cyan = h(get("base0E")), h(get("base0C"))
		comment = e1TermCommentContrast(h(get("base03")), t.bg, isDark)
	}
	// The scheme's selection is drawn on the app's background, not the
	// scheme's base00: where the two are near, the selection vanished
	// (Discord: tangcuyu). It is the text's color over the background then.
	t.sel = termSelOn(t.sel, t.bg, t.fg)
	black := ui.Hex("#000000")
	if p.Dark {
		black = t.bg
	}
	t.ansi = [16]ui.Color{black, red, green, yellow, blue, magenta, cyan, t.fg,
		comment, red, green, yellow, blue, magenta, cyan, ui.Hex("#ffffff")}
	e1TermCache[a] = &e1TermCached{key: key, th: t}
	return t
}

// termSelOn is sel, or the text's color a quarter over bg when sel is too
// near bg to be seen.
func termSelOn(sel, bg, fg ui.Color) ui.Color {
	if termRatio(sel, bg) < 1.2 {
		return bg.Mix(fg, 0.25)
	}
	return sel
}

// e1TermCommentContrast is ensureCommentContrast: the comment color
// lightened (dark) or darkened (light) by 15% steps until it reaches a
// 3.5:1 contrast with the background.
func e1TermCommentContrast(c, bg ui.Color, dark bool) ui.Color {
	lum := func(c ui.Color) float64 {
		ch := func(v uint8) float64 {
			s := float64(v) / 255
			if s <= 0.03928 {
				return s / 12.92
			}
			return math.Pow((s+0.055)/1.055, 2.4)
		}
		return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
	}
	ratio := func(a, b ui.Color) float64 {
		l1, l2 := lum(a), lum(b)
		return (max(l1, l2) + 0.05) / (min(l1, l2) + 0.05)
	}
	clamp := func(v float64) uint8 { return uint8(math.Round(max(0, min(255, v)))) }
	for i := 0; i < 20 && ratio(c, bg) < 3.5; i++ {
		r, g, b := float64(c.R), float64(c.G), float64(c.B)
		if dark {
			c = ui.RGBA(clamp(r+(255-r)*0.15), clamp(g+(255-g)*0.15), clamp(b+(255-b)*0.15), 1)
		} else {
			c = ui.RGBA(clamp(r*0.85), clamp(g*0.85), clamp(b*0.85), 1)
		}
	}
	return c
}
