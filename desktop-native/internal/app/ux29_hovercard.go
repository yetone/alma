package app

// T3Code's ThreadHoverCard: a sidebar row, rested on, shows its thread at a
// glance beside it — the whole title, its project and model, and what it
// is waiting on — so a cut-off title or a dot is read without opening it.
// It replaces the plain full-title tip (ux9TitleTip). The row's own buttons
// keep their tips: the innermost anchor's shows.

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ux29Line is one row of the card: an icon and a text, in a tone.
type ux29Line struct {
	icon *ui.SVG
	text string
	bot  *api.BotProfile
	// ptype/picon, for the model line: the provider's logo instead of
	// icon, as the model picker shows it (after T3Code #31527).
	ptype, picon string
	tone         int // 0 muted, 1 warning, 2 error
}

// ux29Lines is what the card says about t under its title.
func (a *App) ux29Lines(t *api.Thread, now time.Time) []ux29Line {
	var out []ux29Line
	if bot := a.botChatForThread(t); bot != nil {
		out = append(out, ux29Line{bot: bot, text: bot.Name})
	}
	if t.WorkspaceID != nil && *t.WorkspaceID != "" {
		out = append(out, ux29Line{icon: luFolder, text: a.sbWsDisplayName(t.WorkspaceID)})
	}
	if m := a.ux29ModelName(t.Model); m != "" {
		l := ux29Line{icon: sbISparkles, text: m}
		for i := range a.cmp.models {
			if cm := &a.cmp.models[i]; cm.Key() == t.Model {
				l.ptype, l.picon = cm.ProviderType, cmpIcon(cm)
				break
			}
		}
		out = append(out, l)
	}
	ap, q := sbWaitingCounts(a, t.ID)
	switch {
	case ap > 0:
		out = append(out, ux29Line{icon: luCircleAlert, text: i18n.T("sidebar.card.approval", "Waiting for your approval"), tone: 1})
	case q > 0:
		out = append(out, ux29Line{icon: luCircleAlert, text: i18n.T("sidebar.card.question", "Waiting for your answer"), tone: 1})
	case t.IsGenerating:
		txt := i18n.T("sidebar.card.working", "Working")
		if at, ok := ux50Since[t.ID]; ok {
			txt = i18n.T("activity.focus.workingForDuration", "Working for {{duration}}", "duration", fmtElapsed(int64(now.Sub(at)/time.Second)))
		}
		out = append(out, ux29Line{icon: sbILoader, text: txt})
	case a.ux26Failed(t.ID):
		out = append(out, ux29Line{icon: luCircleAlert, text: i18n.T("sidebar.card.failed", "The last turn failed"), tone: 2})
	}
	if at := ux28Until(t); at.After(now) {
		out = append(out, ux29Line{icon: sbIClock, text: i18n.T("sidebar.snooze.snoozed", "Snoozed until {{when}}", "when", ux28When(at, now))})
	}
	return out
}

// ux29ModelName is the model's label as the picker shows it, or the id
// without its provider when the model is not listed.
func (a *App) ux29ModelName(key string) string {
	if key == "" {
		return ""
	}
	for i := range a.cmp.models {
		if m := &a.cmp.models[i]; m.Key() == key {
			return cmpModelLabel(m)
		}
	}
	for _, m := range a.models {
		if m.Key() == key {
			return m.DisplayName()
		}
	}
	if i := strings.IndexByte(key, ':'); i >= 0 {
		return key[i+1:]
	}
	return key
}

// ux29Card hangs t's card on row, to its right.
func (a *App) ux29Card(c *ui.Context, p *theme.Palette, row ui.Element, t *api.Thread, title string) {
	lines := a.ux29Lines(t, time.Now())
	ui.TooltipBase(c, row, func(tip ui.Element) {
		tip.AttachTo(row, ui.AnchorTopStart, ui.AnchorTopEnd).MarginStart(8)
		tipShadow(tip.MaxWidth(320).Padding(8, 10).Radius(radiusMd).Background(p.Popover).Border(1, p.Border), p)
		tip.Children(func() {
			if at, ok := ux50Since[t.ID]; ok && t.IsGenerating {
				c.After(time.Second - time.Since(at)%time.Second) // the clock ticks while the card shows
			}
			ui.Column(c).Gap(6).Children(func() {
				ui.Text(c, title).FontSize(textXs).LineHeight(lhXs).FontWeight(500).TextColor(p.PopoverForeground).MaxLines(3).Ellipsis("…")
				if len(lines) == 0 {
					return
				}
				ui.Column(c).Gap(5).PaddingStart(2).Children(func() {
					for _, l := range lines {
						fg := p.MutedForeground
						switch l.tone {
						case 1:
							fg = cvIndAmber(p)
						case 2:
							fg = p.Destructive
						}
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							if l.bot != nil {
								sbBotFace(c, p, l.bot, 12)
							} else if l.ptype != "" {
								provLogo(c, p, l.ptype, l.picon, 12, fg)
							} else {
								ui.Icon(c, l.icon).Size(12, 12).Shrink(0).TextColor(fg)
							}
							tx := fg
							if l.tone == 0 {
								tx = p.PopoverForeground.Alpha(0.75)
							}
							ui.Text(c, l.text).FontSize(textXs).LineHeight(lhXs).TextColor(tx).MaxLines(1).Ellipsis("…")
						})
					}
				})
			})
		})
	})
}

// ---- ux50: how long a thread has been working ----
//
// T3Code's sidebar row says how long a working thread has been at it. The
// hover card's Working now reads "Working for 1m 05s", ticking while it
// shows, from when this window saw the turn start.

var ux50Since = map[string]time.Time{}
