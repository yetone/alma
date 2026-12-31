package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// botRolePick is the role file a new bot's form starts from: a markdown
// agent the computer has (~/.claude/agents and the like), picked from a
// searchable list. The file gives the name and the role to the form, and
// its text becomes the bot's personality on the server.
type botRolePick struct {
	pk   pjPicker
	list ui.ListState
	rows []api.BotRole // what list shows, for its Key
	role string        // the picked file's name, "" for none
	seen int           // the highlighted row the list was last scrolled to
}

const botRoleRowH = 26

// botRoleName is the name a bot takes from a role file: a plugin's agent is
// "plugin:name".
func botRoleName(r api.BotRole) string {
	if r.Source == "plugin" {
		if _, n, ok := strings.Cut(r.Name, ":"); ok {
			return n
		}
	}
	return r.Name
}

// pick takes r for the form, or lets go of it when it was taken.
func (rp *botRolePick) pick(r api.BotRole, name, desc *string) {
	rp.pk.open = false
	if rp.role == r.Name {
		rp.role = ""
		if *name == botRoleName(r) {
			*name = ""
		}
		if *desc == r.Description {
			*desc = ""
		}
		return
	}
	rp.role, *name, *desc = r.Name, botRoleName(r), r.Description
}

// into adds the picked role file to what the server is asked to make.
func (rp *botRolePick) into(body map[string]any) {
	if rp.role != "" {
		body["role"] = rp.role
	}
}

// botRoleRows is the role files that match the search: names first.
func botRoleRows(all []api.BotRole, search string) []api.BotRole {
	q := strings.ToLower(strings.TrimSpace(search))
	if q == "" {
		return all
	}
	var names, rest []api.BotRole
	for _, r := range all {
		switch {
		case strings.Contains(strings.ToLower(r.Name), q):
			names = append(names, r)
		case strings.Contains(strings.ToLower(r.Description), q):
			rest = append(rest, r)
		}
	}
	return append(names, rest...)
}

// botRoleChip is the last of a form's templates: "Role file", which opens
// the list of them. Nothing where the computer has none.
func (a *App) botRoleChip(c *ui.Context, p *theme.Palette, rp *botRolePick, name, desc *string, disabled bool) {
	if len(a.bots.roles) == 0 {
		return
	}
	T := i18n.T
	label := T("settings.bots.roleFile", "Role file")
	if rp.role != "" {
		label = rp.role
	}
	trig := ui.ButtonBase(c.Key("role-file")).Height(26).Radius(radiusSm).Padding(0, 8.5).MaxWidth(240).
		AlignItems(ui.Center).Gap(5).Label(label).Disabled(disabled)
	hovered := trig.Hovered() && !disabled
	bg, fg := btnColors(p, btnOutline, hovered || rp.pk.open)
	trig.Background(bg)
	fg = w3Button(trig, btnOutline, hovered, trig.Pressed() && !disabled, fg)
	mgPress(trig, .96, trig.Pressed() && !disabled)
	trig.Transition(colorFade(hoverDuration))
	trig.Children(func() {
		icon := pjiFileText
		if rp.role != "" {
			icon = pjiCheck
		}
		ui.Icon(c.Key("ic"), icon).Size(13, 13).Shrink(0).TextColor(fg)
		ui.Text(c.Key("lbl"), label).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(fg).
			Shrink(1).MinWidth(0).MaxLines(1).Ellipsis("…").Unselectable()
		ui.Icon(c.Key("chev"), pjiChevronDown).Size(11.375, 11.375).Shrink(0).TextColor(p.MutedForeground)
	})
	if trig.Clicked() {
		rp.pk.toggle()
	}
	open := rp.pk.open
	shown := rp.pk.pres.shown(open)
	if !shown {
		return
	}
	rows := botRoleRows(a.bots.roles, rp.pk.search)
	rp.pk.hi = max(min(rp.pk.hi, len(rows)-1), 0)
	rp.rows = rows
	rp.list.Key = func(i int) any {
		if i < len(rp.rows) {
			return rp.rows[i].Name
		}
		return ""
	}
	if rp.seen != rp.pk.hi {
		rp.seen = rp.pk.hi
		rp.list.ScrollIntoView(rp.seen)
	}
	ui.PopoverBase(c, trig, &shown, func(panel ui.Element) {
		pjPopPanel(panel, p, &rp.pk.pres, open, 320)
		panel.Children(func() {
			pjSearchRow(c, p, &rp.pk, T("projectCard.picker.search", "Search…"), len(rows), func() {
				if rp.pk.hi < len(rows) {
					rp.pick(rows[rp.pk.hi], name, desc)
				}
			})
			if len(rows) == 0 {
				ui.Text(c, T("projectCard.picker.empty", "No matches")).Padding(16.25, 0).TextAlign(ui.Center).
					FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
				return
			}
			ui.Box(c).Padding(3.25).Children(func() {
				ui.List(c.Key("roles"), &rp.list, len(rows), func(i int) {
					if i < len(rows) && botRoleRow(c, p, rows[i], rows[i].Name == rp.role, i == rp.pk.hi).Clicked() {
						rp.pick(rows[i], name, desc)
					}
				}).Height(float32(min(len(rows), 8)) * botRoleRowH).FillWidth()
			})
		})
	})
	if rp.pk.open && !shown {
		rp.pk.open = false
	}
}

// botRoleRow is a role file in the list: its name, then what it does.
func botRoleRow(c *ui.Context, p *theme.Palette, r api.BotRole, picked, hi bool) ui.Element {
	b := ui.ButtonBase(c.Key("role")).Height(botRoleRowH).FillWidth().Padding(0, 6.5).Gap(6.5).Radius(radiusSm).
		AlignItems(ui.Center).Label(r.Name)
	if hi || b.Hovered() {
		b.Background(p.Muted)
	}
	if r.Description != "" {
		b.Tooltip(r.Description)
	}
	return b.Children(func() {
		ui.Text(c.Key("n"), r.Name).Shrink(0).MaxWidth(190).FontSize(textXs).LineHeight(lhXs).TextColor(p.PopoverForeground).
			MaxLines(1).Ellipsis("…")
		ui.Text(c.Key("d"), r.Description).Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start).FontSize(textXs).LineHeight(lhXs).
			TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
		if picked {
			ui.Icon(c.Key("ck"), pjiCheck).Size(11.375, 11.375).Shrink(0).TextColor(p.Foreground)
		}
	})
}
