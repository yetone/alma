package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The code colours every highlighted view shares (artifacts code viewer,
// Files preview, git and edit diffs, quotes, Strudel, herdr code), as
// shikiHighlighter.ts's highlightCode: the active base46 scheme's
// generateShikiTheme for the mode when one is picked (applyBase46ThemeForMode
// → setDarkTheme/setLightTheme), else one-light / one-dark-pro.

// x2ThemeSlot is one mode's (light, dark) scheme state.
type x2ThemeSlot struct {
	name   string // e1TermScheme's name ("" = no base46 scheme)
	b16    map[string]string
	typ    string
	pal    theme.Palette // the last palette seen for this mode
	palOK  bool
	gen    int // bumped whenever the scheme or the palette changes
	code   [artRCount]ui.Color
	codeOK bool
}

var x2Theme [2]x2ThemeSlot

func x2Slot(dark bool) *x2ThemeSlot {
	if dark {
		return &x2Theme[1]
	}
	return &x2Theme[0]
}

// x2ThemeSync records the active schemes of both modes and p; a change
// bumps that mode's generation, which the code and Markdown caches key on.
// Called from View every frame (cheap: two map lookups) and lazily by the
// views that may draw in another window.
func (a *App) x2ThemeSync(p *theme.Palette) {
	for _, dark := range [2]bool{false, true} {
		s := x2Slot(dark)
		b16, typ, name := a.e1TermScheme(dark)
		if name != s.name {
			s.name, s.b16, s.typ = name, b16, typ
			s.codeOK = false
			s.gen++
		}
	}
	if p != nil {
		if p.GlassBase != nil {
			p = p.GlassBase
		}
		// paletteLightCanvas is view.go's white surface variant of paletteLight
		// for the conversation pane; both belong to the same light theme, so
		// swapping between View (paletteLight) and main (paletteLightCanvas)
		// must not bump gen twice every frame and invalidate code/markdown/cull
		// caches.
		if p == paletteLightCanvas {
			p = paletteLight
		}
		s := x2Slot(p.Dark)
		if !s.palOK || s.pal != *p {
			s.pal, s.palOK = *p, true
			s.gen++
		}
	}
}

// x2ThemeGen is the generation of p's mode, synced first.
func (a *App) x2ThemeGen(p *theme.Palette) int {
	a.x2ThemeSync(p)
	return x2Slot(p.Dark).gen
}

// x2CodeGen is the generation of the code colours of a mode (as last
// synced); caches of highlighted spans compare it with the one they were
// built at.
func x2CodeGen(dark bool) int { return x2Slot(dark).gen }

// x2CodePal is the token colours of a mode: generateShikiTheme's
// tokenColors over the scheme's complete base16, or the bundled
// one-light / one-dark-pro (artCodeLight / artCodeDark).
func x2CodePal(dark bool) *[artRCount]ui.Color {
	s := x2Slot(dark)
	if s.codeOK {
		return &s.code
	}
	s.codeOK = true
	def := &artCodeLight
	if dark {
		def = &artCodeDark
	}
	for i, h := range def {
		s.code[i] = ui.Hex(h)
	}
	if s.b16 == nil {
		return &s.code
	}
	isDark := s.typ == "dark"
	defs := w2B16Light
	if isDark {
		defs = w2B16Dark
	}
	get := func(k string) ui.Color {
		if v := s.b16[k]; v != "" {
			return ui.Hex(v)
		}
		return ui.Hex(defs[k])
	}
	fg := get("base05")
	set := func(c ui.Color, roles ...artRole) {
		for _, r := range roles {
			s.code[r] = c
		}
	}
	// editor.foreground, keyword.operator, punctuation.
	set(fg, artRText, artRPunct, artROperator)
	set(e1TermCommentContrast(get("base03"), get("base00"), isDark), artRComment)
	// variable*, properties, meta.object-literal.key, entity.name.tag,
	// markup.deleted.
	set(get("base08"), artRVariable, artRDecl, artRObject, artRProperty, artRTag, artRDeleted)
	// constant*, entity.other.attribute-name.
	set(get("base09"), artRNumber, artRConstant, artRAttribute)
	// string*, markup.raw, markup.inserted.
	set(get("base0B"), artRString, artRCode, artRInserted)
	// constant.character.escape, string.regexp, markup.underline.link.
	set(get("base0C"), artREscape, artRLink)
	// entity.name.function, meta.function-call, markup.heading.
	set(get("base0D"), artRFunction, artRMeta, artRHeading)
	set(get("base0E"), artRKeyword)
	set(get("base0A"), artRType)
	return &s.code
}
