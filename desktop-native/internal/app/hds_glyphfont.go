package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A pane's title is the terminal's, and an agent's title often carries a
// Nerd Font icon (a private-use code point) that no UI font has, so the
// sidebar drew it as a box. A title with one is set in the UI font with
// Settings → Terminal's face behind it, where those icons are
// (Discord: sayagoodbyeplz).

// hdsHasPrivateUse reports whether s has a private-use code point.
func hdsHasPrivateUse(s string) bool {
	for _, r := range s {
		if (r >= 0xE000 && r <= 0xF8FF) || r >= 0xF0000 {
			return true
		}
	}
	return false
}

// hdsGlyphFamily is the family list for a title with Nerd Font icons: the
// UI font (ui.fontFamily, else the system's), then the terminal's face.
func hdsGlyphFamily(uiFont, terminalStack string) string {
	base := strings.TrimSpace(uiSFontName(uiFont))
	if base == "" {
		base = "system-ui"
	} else {
		base = `"` + base + `"`
	}
	if strings.TrimSpace(terminalStack) == "" {
		return base
	}
	return base + ", " + terminalStack
}

// hdsTitleFont sets t's family for text when text has a Nerd Font icon.
func (a *App) hdsTitleFont(t ui.Element, text string) ui.Element {
	if !hdsHasPrivateUse(text) {
		return t
	}
	f, _ := a.uiSSetting("fontFamily").(string)
	if f == "" && qq2006On() {
		f = theme.FontPixel
	}
	return t.Font(hdsGlyphFamily(f, a.n3bFace().family))
}
