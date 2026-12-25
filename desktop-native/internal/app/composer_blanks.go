package app

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cmpBlank is a prompt's {{blank}} still in the composer, in runes.
type cmpBlank struct {
	start, end int
	name       string
}

// cmpNoteBlanks remembers the blanks a picked prompt brought into key's
// composer. Only these are guided: Tab keeps its meaning over a {{ x }}
// typed or pasted by hand.
func (a *App) cmpNoteBlanks(key, body string) {
	found := cmpSlotRe.FindAllString(body, -1)
	if len(found) == 0 {
		return
	}
	if a.cmp.blanks == nil {
		a.cmp.blanks = map[string][]string{}
	}
	a.cmp.blanks[key] = append(a.cmp.blanks[key], found...)
}

// cmpBlanksIn finds the blanks left in text. They are looked up in the text
// each time, so edits, a filled blank and undo need no bookkeeping.
func (a *App) cmpBlanksIn(key, text string) []cmpBlank {
	known := a.cmp.blanks[key]
	if len(known) == 0 {
		return nil
	}
	var out []cmpBlank
	for _, m := range cmpSlotRe.FindAllStringIndex(text, -1) {
		tok := text[m[0]:m[1]]
		if !slices.Contains(known, tok) {
			continue
		}
		start := utf8.RuneCountInString(text[:m[0]])
		out = append(out, cmpBlank{
			start: start,
			end:   start + utf8.RuneCountInString(tok),
			name:  strings.TrimSpace(tok[2 : len(tok)-2]),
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

// cmpBlankCut takes b out of text, and one of the two spaces that would
// otherwise meet where it was.
func cmpBlankCut(text string, b cmpBlank) string {
	head, rest := cmpSlashSplit(text, b.start)
	_, tail := cmpSlashSplit(rest, b.end-b.start)
	if r, _ := utf8.DecodeLastRuneInString(head); head == "" || unicode.IsSpace(r) {
		tail = strings.TrimPrefix(tail, " ")
	}
	return head + tail
}

// cmpSelectBlank has the next frame select b in key's composer.
func (a *App) cmpSelectBlank(key string, b cmpBlank) {
	a.cmp.caret, a.cmp.caretEnd, a.cmp.caretKey = b.start, b.end, key
}

// cmpSkipBlank takes b out of the draft and goes on to the blank after it,
// or leaves the caret where b was. It returns the new text.
func (a *App) cmpSkipBlank(key, text string, b cmpBlank) string {
	text = cmpBlankCut(text, b)
	a.draft[key] = text
	next, ok := cmpBlankAfter(a.cmpBlanksIn(key, text), b.start)
	if !ok {
		next = cmpBlank{start: b.start, end: b.start}
	}
	a.cmpSelectBlank(key, next)
	return text
}

// cmpBlankKey moves between a prompt's blanks with Tab and Shift+Tab, and
// skips the selected one with Backspace or Delete. Past the last blank Tab
// is not taken, so the keyboard can still leave the composer.
func (a *App) cmpBlankKey(key string, k ui.TextKey) bool {
	blanks := a.cmpBlanksIn(key, k.Text())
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
		a.cmpSelectBlank(key, b)
	case (k.Key == ui.KeyBackspace || k.Key == ui.KeyDelete) && k.Mods == 0:
		i := slices.IndexFunc(blanks, func(b cmpBlank) bool { return b.start == st && b.end == en })
		if i < 0 {
			return false
		}
		k.SetText(a.cmpSkipBlank(key, k.Text(), blanks[i]))
	default:
		return false
	}
	a.update(func() {})
	return true
}

// cmpBlankBar lists the blanks left to fill in over the text: a click on a
// name selects that blank, its × skips it.
func (a *App) cmpBlankBar(c *ui.Context, p *theme.Palette, key string, text *string) {
	if *text == "" {
		delete(a.cmp.blanks, key) // sent or cleared: the next draft starts without them
		return
	}
	blanks := a.cmpBlanksIn(key, *text)
	if len(blanks) == 0 {
		return
	}
	bar := ui.Row(c.Key("cmp-blanks")).Wrap().Gap(4.875).Padding(6.5, 9.75, 0, 9.75).AlignItems(ui.Center)
	bar.Children(func() {
		for i, b := range blanks {
			pick, skip := a.cmpBlankChip(c.Key(i), p, b)
			switch {
			case skip:
				*text = a.cmpSkipBlank(key, *text, b)
			case pick:
				a.cmpSelectBlank(key, b)
			default:
				continue
			}
			a.cmp.refFocus = &key
		}
		ui.Text(c.Key("hint"), i18n.T("chat.blanks.hint", "Tab next · ⌫ skip")).
			FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1)
	})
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
