package app

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Bind confirmations to the displayed conversation, even if a shortcut or
// a server update changes the route while a sheet is visible.
type touchAction struct {
	pres                         presence
	route, thread, title, detail string
	danger                       bool
	run                          func()
}

func (a *App) touchVerify(title, detail string, danger bool, run func()) {
	if !touchMode() {
		run()
		return
	}
	s := &a.touchCheck
	if s.run != nil {
		return
	}
	s.route, s.thread, s.title, s.danger, s.run = a.cvRoute(), a.current, title, danger, run
	detail = strings.TrimSpace(detail)
	// Bound layout cost when a long code block is involved.
	if len(detail) > 720 {
		r := []rune(detail[:720])
		detail = string(r[:min(180, len(r))]) + "…"
	}
	s.detail = detail
}

func (a *App) touchCheckPanel(c *ui.Context, p *theme.Palette) {
	s := &a.touchCheck
	if s.run == nil && !s.pres.was && !s.pres.leaving {
		return
	}
	close := func() { s.run = nil }
	if a.current != s.thread || a.cvRoute() != s.route {
		close()
	}
	touchConfirmPanel(c, p, "touch-message-dialog", &s.pres, s.run != nil, close, s.title, s.detail, s.danger, s.run)
	if s.run == nil && !s.pres.was && !s.pres.leaving {
		*s = touchAction{}
	}
}

// A suggested reply is editable. Keep an existing draft, including its
// attachments, and place the insertion point after the proposed text.
func (a *App) touchDraft(key, suggestion string) {
	if strings.TrimSpace(suggestion) == "" {
		return
	}
	prior := a.draft[key]
	if prior != "" && !strings.HasSuffix(prior, "\n") {
		prior += "\n"
	}
	a.draft[key] = prior + suggestion
	a.cmp.caret, a.cmp.caretKey, a.cmp.refFocus = utf8.RuneCountInString(a.draft[key]), key, &key
	a.update(func() {})
}
