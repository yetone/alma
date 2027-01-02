package app

import (
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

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
	busy string        // what is under way for a GitHub link: "import", "remove"
	err  string        // why it didn't work
	of   string        // the search err is about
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

// botRoleLink is the repository ("owner/repo") a GitHub link in the search
// is for, "" for any other text.
func botRoleLink(search string) string {
	s := strings.TrimSpace(search)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Hostname()) {
	case "github.com", "www.github.com", "raw.githubusercontent.com":
	default:
		return ""
	}
	owner, rest, _ := strings.Cut(strings.Trim(u.Path, "/"), "/")
	repo, _, _ := strings.Cut(rest, "/")
	repo = strings.TrimSuffix(repo, ".git")
	if owner == "" || repo == "" {
		return ""
	}
	return owner + "/" + repo
}

// botRoleImport brings in the role files behind the link in the search, or
// takes from's off again; the list shows what there is then.
func (a *App) botRoleImport(rp *botRolePick, what, from string) {
	client := a.client
	if client == nil || rp.busy != "" {
		return
	}
	link := strings.TrimSpace(rp.pk.search)
	rp.busy, rp.err = what, ""
	go func() {
		var got api.BotRoleFiles
		var err error
		if what == "remove" {
			got, err = client.RemoveBotRoles(a.ctx, from)
		} else {
			got, err = client.ImportBotRoles(a.ctx, link)
		}
		a.update(func() {
			rp.busy = ""
			if err != nil {
				rp.err, rp.of = botRoleImportErr(err), link
				return
			}
			a.bots.roles = got
			a.bots.changedAt = time.Now() // a list on its way is older
			if strings.TrimSpace(rp.pk.search) == link {
				rp.pk.search, rp.pk.hi = "", 0
			}
			if !slices.ContainsFunc(got.Roles, func(r api.BotRole) bool { return r.Name == rp.role }) {
				rp.role = ""
			}
		})
	}()
}

func botRoleImportErr(err error) string {
	T := i18n.T
	var ae *api.Error
	if errors.As(err, &ae) {
		switch ae.Status {
		case 404:
			return T("settings.bots.roleErrMissing", "GitHub has no public repository or branch at this link")
		case 413:
			return T("settings.bots.roleErrMany", "Too many role files at once. Link to one of the folders instead.")
		case 422:
			return T("settings.bots.roleErrEmpty", "No role files behind this link")
		case 502:
			return T("settings.bots.roleErrNet", "GitHub can’t be reached")
		}
	}
	return d6ErrText(err)
}

// botRoleChip is the last of a form's templates: "Role file", which opens
// the list of them. Nothing where the computer has none and can't bring any
// in.
func (a *App) botRoleChip(c *ui.Context, p *theme.Palette, rp *botRolePick, name, desc *string, disabled bool) {
	canImport := a.bots.roles.Collections != nil
	if len(a.bots.roles.Roles) == 0 && !canImport {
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
	rows := botRoleRows(a.bots.roles.Roles, rp.pk.search)
	n, hint := len(rows), T("projectCard.picker.search", "Search…")
	var from string // the repository of a link in the search
	have := false   // its role files are here
	if canImport {
		hint = T("settings.bots.roleSearch", "Search, or paste a GitHub link…")
		if from = botRoleLink(rp.pk.search); from != "" {
			rows, n = nil, 1
			if have = slices.ContainsFunc(a.bots.roles.Collections, func(c api.BotRoleCollection) bool {
				return strings.EqualFold(c.From, from)
			}); have {
				n = 2
			}
		}
	}
	rp.pk.hi = max(min(rp.pk.hi, n-1), 0)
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
			pjSearchRow(c, p, &rp.pk, hint, n, func() {
				switch {
				case from != "" && rp.pk.hi == 1:
					a.botRoleImport(rp, "remove", from)
				case from != "":
					a.botRoleImport(rp, "import", from)
				case rp.pk.hi < len(rows):
					rp.pick(rows[rp.pk.hi], name, desc)
				}
			})
			if from != "" {
				a.botRoleLinkRows(c, p, rp, from, have)
				return
			}
			if len(rows) == 0 {
				empty := T("projectCard.picker.empty", "No matches")
				if len(a.bots.roles.Roles) == 0 {
					empty = T("settings.bots.roleNone", "Paste a GitHub link to import role files")
				}
				ui.Text(c, empty).Padding(16.25, 0).TextAlign(ui.Center).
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

// botRoleLinkRows is the list while the search is a GitHub link: bringing
// its role files in, or, when they are here, what changed since and taking
// them off again.
func (a *App) botRoleLinkRows(c *ui.Context, p *theme.Palette, rp *botRolePick, from string, have bool) {
	T := i18n.T
	row := func(i int, what string, icon *ui.SVG, label string) {
		b := ui.ButtonBase(c.Key(what)).Height(botRoleRowH).FillWidth().Padding(0, 6.5).Gap(6.5).Radius(radiusSm).
			AlignItems(ui.Center).Label(label).Disabled(rp.busy != "")
		if rp.busy == "" && (rp.pk.hi == i || b.Hovered()) {
			b.Background(p.Muted)
		}
		b.Children(func() {
			if rp.busy == what {
				ic := ui.Icon(c.Key("ic"), siLoaderCircle).Size(11.375, 11.375).Shrink(0).TextColor(p.MutedForeground)
				g4Spin(ic, ic)
			} else {
				ui.Icon(c.Key("ic"), icon).Size(11.375, 11.375).Shrink(0).TextColor(p.MutedForeground)
			}
			ui.Text(c.Key("n"), label).Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start).FontSize(textXs).LineHeight(lhXs).
				TextColor(p.PopoverForeground).MaxLines(1).Ellipsis("…")
		})
		if b.Clicked() {
			a.botRoleImport(rp, what, from)
		}
	}
	ui.Column(c.Key("link")).Padding(3.25).Children(func() {
		if have {
			row(0, "import", siSKRefreshCw, T("settings.bots.roleUpdate", "Update {{from}}", "from", from))
			row(1, "remove", pjiTrash2, T("settings.bots.roleRemove", "Remove {{from}}", "from", from))
		} else {
			row(0, "import", piDownload, T("settings.bots.roleImport", "Import {{from}}", "from", from))
		}
		if rp.err != "" && rp.of == strings.TrimSpace(rp.pk.search) {
			ui.Text(c.Key("err"), rp.err).Padding(3.25, 6.5).TextAlign(ui.Start).FontSize(textXs).LineHeight(lhXs).
				TextColor(p.Destructive)
		}
	})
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
