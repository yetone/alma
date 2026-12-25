package app

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cmpBlank is a prompt's {{blank}} still in the composer, in runes.
type cmpBlank struct {
	start, end int
	name       string
}

// cmpBlanksIn finds the blanks left in text: the {{…}} a saved prompt has in
// its content, so any other one, typed or pasted, stays plain text. They are
// looked up each time, so an edit, undo or a restored draft needs no
// bookkeeping.
func (a *App) cmpBlanksIn(text string) []cmpBlank {
	var out []cmpBlank
	for _, m := range cmpSlotRe.FindAllStringIndex(text, -1) {
		tok := text[m[0]:m[1]]
		if !slices.ContainsFunc(a.cmp.prompts, func(pr api.Prompt) bool { return strings.Contains(pr.Content, tok) }) {
			continue
		}
		start := utf8.RuneCountInString(text[:m[0]])
		out = append(out, cmpBlank{
			start: start,
			end:   start + utf8.RuneCountInString(tok),
			name:  cmp.Or(strings.TrimSpace(tok[2:len(tok)-2]), tok),
		})
	}
	return out
}

// cmpBlankAfter is the first blank at or after rune at.
func cmpBlankAfter(blanks []cmpBlank, at int) (cmpBlank, bool) {
	for _, b := range blanks {
		if b.start >= at {
			return b, true
		}
	}
	return cmpBlank{}, false
}

// cmpBlankBefore is the last blank that ends at or before rune at.
func cmpBlankBefore(blanks []cmpBlank, at int) (cmpBlank, bool) {
	for _, b := range slices.Backward(blanks) {
		if b.end <= at {
			return b, true
		}
	}
	return cmpBlank{}, false
}

// cmpBlankCut is the range that skipping b takes out of text: b, and one of
// the two spaces that would otherwise meet where it was.
func cmpBlankCut(text string, b cmpBlank) (start, end int) {
	head, rest := cmpSlashSplit(text, b.start)
	_, tail := cmpSlashSplit(rest, b.end-b.start)
	r, _ := utf8.DecodeLastRuneInString(head)
	if (head == "" || unicode.IsSpace(r)) && strings.HasPrefix(tail, " ") {
		return b.start, b.end + 1
	}
	return b.start, b.end
}

// cmpBlankFrom is what to select once the blank at rune at was skipped: the
// blank after it, or the caret where it was.
func (a *App) cmpBlankFrom(text string, at int) (start, end int) {
	if b, ok := cmpBlankAfter(a.cmpBlanksIn(text), at); ok {
		return b.start, b.end
	}
	return at, at
}

// cmpBlankKey moves between a prompt's blanks with Tab and Shift+Tab, and
// skips the selected one with Backspace or Delete. Past the last blank Tab
// is not taken, so the keyboard can still leave the composer.
func (a *App) cmpBlankKey(k ui.TextKey) bool {
	blanks := a.cmpBlanksIn(k.Text())
	if len(blanks) == 0 {
		return false
	}
	st, en := k.Selection()
	switch {
	case k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0:
		b, ok := cmpBlankAfter(blanks, en)
		if k.Mods == ui.Shift {
			b, ok = cmpBlankBefore(blanks, st)
		}
		if !ok {
			return false
		}
		k.Select(b.start, b.end)
	case (k.Key == ui.KeyBackspace || k.Key == ui.KeyDelete) && k.Mods == 0:
		i := slices.IndexFunc(blanks, func(b cmpBlank) bool { return b.start == st && b.end == en })
		if i < 0 {
			return false
		}
		start, end := cmpBlankCut(k.Text(), blanks[i])
		k.ReplaceText(start, end, "")
		k.Select(a.cmpBlankFrom(k.Text(), start))
	default:
		return false
	}
	return true
}

// cmpBlankBar lists the blanks left to fill in over the text. A click on a
// name selects that blank; for one on a × it returns the blank's index, for
// cmpBlankSkip once the text field is built, else -1.
func (a *App) cmpBlankBar(c *ui.Context, p *theme.Palette, key, text string) (skipped int) {
	skipped = -1
	blanks := a.cmpBlanksIn(text)
	if len(blanks) == 0 {
		return skipped
	}
	ui.Row(c.Key("cmp-blanks")).Wrap().Gap(4.875).Padding(6.5, 9.75, 0, 9.75).AlignItems(ui.Center).Children(func() {
		for i, b := range blanks {
			pick, skip := a.cmpBlankChip(c.Key(i), p, b)
			switch {
			case skip:
				skipped = i
			case pick:
				a.cmp.caret, a.cmp.caretEnd, a.cmp.caretKey = b.start, b.end, key
				a.cmp.refFocus = &key
			}
		}
		ui.Text(c.Key("hint"), i18n.T("chat.blanks.hint", "Tab next · ⌫ skip")).
			FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1)
	})
	return skipped
}

// cmpBlankSkip takes the i-th blank out of ta's text, bound to text, as an
// edit undo takes back, and goes on to the blank after it.
func (a *App) cmpBlankSkip(ta ui.Element, text *string, i int) {
	blanks := a.cmpBlanksIn(*text)
	if i < 0 || i >= len(blanks) {
		return
	}
	start, end := cmpBlankCut(*text, blanks[i])
	ta.ReplaceText(start, end, "").Focus().SetTextSelection(a.cmpBlankFrom(*text, start))
}

// cmpBlankChip draws one blank and reports a click on its name or its ×.
func (a *App) cmpBlankChip(c *ui.Context, p *theme.Palette, b cmpBlank) (pick, skip bool) {
	ui.Row(c).Radius(radiusMd).Background(p.Muted.Alpha(0.6)).Border(1, p.Border.Alpha(0.5)).
		AlignItems(ui.Center).MaxWidth(260).Children(func() {
		name := ui.ButtonBase(c.Key("name")).Shrink(1).MinWidth(0).Padding(1.625, 3.25, 1.625, 6.5).
			Label(i18n.T("chat.blanks.fill", "Fill in {{name}}", "name", b.name))
		name.Children(func() {
			ui.Text(c, b.name).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
		})
		pick = name.Clicked()
		x := ghostIcon{w: 16.25, radius: radiusSm, icon: 9.75, fg: p.MutedForeground, hoverFg: p.Foreground, hoverBg: p.Muted}
		skip = x.build(c.Key("skip"), p, luX, i18n.T("chat.blanks.skip", "Skip {{name}}", "name", b.name)).Clicked()
	})
	return pick, skip
}
