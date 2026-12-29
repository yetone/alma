package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A system note (a <system-reminder> in a user message, such as "a
// background task you started has finished") is drawn as the recovery
// pill is (recovery_chip.go): same box, same colours, a chevron that
// turns, the note in a card under it. A user message that is nothing but
// notes has no bubble; its pills sit centred in the column, as the
// recovery and compaction pills do.

// snNoteBodies is the notes of a user message that carries nothing else:
// no words of its own, no attachment, no picked elements or image edit.
func snNoteBodies(m *api.Message) []string {
	if _, ok := m.Voice(); ok || m.Role() != "user" {
		return nil
	}
	var out []string
	for k := range m.Message.Parts {
		pt := &m.Message.Parts[k]
		switch pt.Type {
		case "file":
			return nil
		case "text":
			for _, sg := range msgSplitReminders(pt.Text) {
				if !sg.reminder {
					if strings.TrimSpace(sg.text) != "" {
						return nil
					}
					continue
				}
				if msgParsePicked(sg.text) != nil || msgParseImageEdit(sg.text) != nil {
					return nil
				}
				out = append(out, sg.text)
			}
		}
	}
	return out
}

// snShown is a sent message as a list names it: one that begins with a note
// by the words after it, or by what a note is called. The server cuts a long
// one off before its end.
func snShown(s string) string {
	if !strings.HasPrefix(s, "<system-reminder>") {
		return s
	}
	if at := strings.LastIndex(s, "</system-reminder>"); at >= 0 {
		if words := strings.TrimSpace(s[at+len("</system-reminder>"):]); words != "" {
			return words
		}
	}
	return i18n.T("chat.systemNote", "System note")
}

// snNotes draws a notes-only user message: each note's pill, centred.
func (a *App) snNotes(c *ui.Context, p *theme.Palette, m *api.Message, notes []string) {
	ui.Column(c).AlignSelf(ui.Stretch).Padding(13, 13, 0, 13).Gap(6.5).AlignItems(ui.Center).Children(func() {
		for i, n := range notes {
			cc := c.Key(m.ID + ":sn:" + itoa(i))
			ui.Column(cc).AlignSelf(ui.Stretch).AlignItems(ui.Center).Children(func() {
				a.snNotePill(c, p, m.ID+":n"+itoa(i), n, true)
			})
		}
	})
}

// snNotePill is msgRecovery's pill and card for one note.
// center: the card under it is centred (a notes-only row) or starts at
// the bubble's edge.
func (a *App) snNotePill(c *ui.Context, p *theme.Palette, key, content string, center bool) {
	s := a.msgTools()
	open := s.open["rem:"+key]
	body := strings.TrimSpace(msgAnsiRe.ReplaceAllString(content, ""))
	first := ""
	for _, l := range strings.Split(body, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			first = l
			break
		}
	}
	title := i18n.T("chat.systemNote", "System note")
	b := ui.ButtonBase(c).Height(28).Padding(0, 13).Gap(9.75).AlignItems(ui.Center).Radius(999).
		Border(1, p.Border.Alpha(.5)).Label(title)
	if first != "" && !open {
		b.Tooltip(first)
	}
	bg := p.Muted.Alpha(.5)
	if b.Hovered() {
		bg = p.Muted
	}
	b.Background(bg).Transition(colorFade(hoverDuration))
	if b.Clicked() {
		s.open["rem:"+key] = !open
	}
	b.Children(func() {
		ui.Row(c).Gap(4.875).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, msgIcInfo).Size(9.75, 9.75).TextColor(p.Primary)
			ui.Text(c, title).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap().Unselectable()
		})
		ic := ui.Icon(c, msgIcChevronDown).Size(9.75, 9.75).TextColor(p.MutedForeground)
		ic.Rotate(180 * ic.AnimateWith("rot", boolf(open), hoverDuration, twDefault))
	})
	ui.Column(c).AlignSelf(ui.Stretch).Children(func() {
		a.msgCollapse(c, "rem:"+key, open, func() {
			row := ui.Row(c)
			if center {
				row.Justify(ui.Center)
			}
			row.Children(func() {
				ui.Column(c).Margin(6.5, 0, 0, 0).MaxWidth(546).Radius(8.125).Clip().
					Border(1, p.Border.Alpha(.5)).Background(p.Muted.Alpha(.2)).Children(func() {
					ui.Scroll(c).MaxHeight(234).Children(func() {
						ui.Text(c, body).Font(theme.FontMono).FontSize(11).LineHeight(1.625).TextColor(p.MutedForeground).Padding(9.75, 13).Selectable()
					})
				})
			})
		})
	})
}
