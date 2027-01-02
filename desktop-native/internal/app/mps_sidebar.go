package app

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type mpsState struct {
	loaded, open, busy, confirm bool
	addOpen                     bool
	seq                         atomic.Uint64
	active                      string
	presets                     []api.ModelPreset
	edit                        *api.ModelPreset
}

// mpsRoleOpt is one thing a preset can name a model for: the chat, Alma,
// a managed-agent profile (settings.agents.profiles) or a bot.
type mpsRoleOpt struct{ key, label string }

// mpsRoster is the backend's list of roles: the chat, the tool model, the
// compaction summary and opencode/herdr, then Alma, the managed-agent
// profiles, then the bots (their slugs are the preset keys).
func (a *App) mpsRoster() []mpsRoleOpt {
	out := []mpsRoleOpt{
		{"thread", mpsT("thread", "Chat")},
		{"toolModel", mpsT("toolModel", "Tool model")},
		{"autoCompact", mpsT("autoCompact", "Compaction summary")},
		{"opencode", mpsT("opencode", "OpenCode / Herdr")},
		{"alma", "Alma"},
	}
	seen := map[string]bool{"thread": true, "toolModel": true, "autoCompact": true, "opencode": true, "alma": true}
	for _, pr := range agNormalize(a.settingsTree["agents"]).profiles {
		if pr.id == "" || seen[pr.id] {
			continue
		}
		seen[pr.id] = true
		name := pr.name
		if name == "" {
			name = pr.id
		}
		out = append(out, mpsRoleOpt{pr.id, name})
	}
	for _, b := range a.bots.bots {
		key := b.Slug
		if key == "" {
			key = b.ID
		}
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		name := b.Name
		if name == "" {
			name = key
		}
		out = append(out, mpsRoleOpt{key, name})
	}
	return out
}

// mpsRoleLabel names a preset key: its roster label, else the key made
// readable ("product-manager" → "Product Manager").
func (a *App) mpsRoleLabel(k string, roster []mpsRoleOpt) string {
	for _, o := range roster {
		if o.key == k {
			return o.label
		}
	}
	words := strings.FieldsFunc(k, func(r rune) bool { return r == '-' || r == '_' })
	for i, w := range words {
		if w[0] >= 'a' && w[0] <= 'z' {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	if len(words) == 0 {
		return k
	}
	return strings.Join(words, " ")
}

func mpsT(k, en string) string { return i18n.T("sidebar.modelPresets."+k, en) }

func (a *App) loadModelPresets(c *api.Client) {
	if c == nil {
		return
	}
	seq := a.mps.seq.Add(1)
	res, err := c.ModelPresets(a.ctx)
	a.update(func() {
		if a.client != c || seq != a.mps.seq.Load() {
			return
		}
		if err != nil {
			a.showError(err.Error())
			return
		}
		a.mps.loaded = true
		a.mps.presets = res.Presets
		a.mps.active = res.Active
		a.sbTouch()
	})
}

func (a *App) mpsActivate(pr api.ModelPreset) {
	c, key := a.client, a.current
	if c == nil || a.mps.busy {
		return
	}
	a.mps.busy = true
	a.mps.open = false
	id := key
	if ux34IsDraftKey(id) {
		id = ""
	}
	go func() {
		r, err := c.ActivateModelPreset(a.ctx, pr.ID, id)
		var failed []string
		if err == nil {
			for _, s := range r.Applied.Skipped {
				failed = append(failed, s.Key)
			}
			// A profile and a bot can share a slug. The server handles the profile first.
			if len(r.Applied.Profiles) > 0 {
				bots, e := c.ListBots(a.ctx, true)
				if e != nil {
					failed = append(failed, "bots")
				} else {
					for _, b := range bots.Bots {
						m := pr.Models[b.Slug]
						if m != "" && slices.Contains(r.Applied.Profiles, b.Slug) && (b.Model == nil || *b.Model != m) {
							if _, e := c.UpdateBot(a.ctx, b.ID, map[string]any{"model": m}); e != nil {
								failed = append(failed, b.Slug)
							}
						}
					}
				}
			}
		}
		a.update(func() {
			a.mps.busy = false
			if a.client != c {
				return
			}
			if err != nil {
				a.showError(err.Error())
				return
			}
			a.mps.active = r.Active
			if len(failed) > 0 {
				a.mps.active = ""
				a.showError(mpsT("partial", "Not applied") + " · " + strings.Join(failed, ", "))
			}
			if m := pr.Models["thread"]; m != "" && (id == "" || r.Applied.Thread == id) {
				if id == "" {
					if key == a.current {
						a.setThreadModel(key, m)
					}
				} else {
					if t := a.threadByID(id); t != nil {
						t.Model = m
					}
					if ts := a.states[id]; ts != nil && ts.data != nil {
						next := *ts.data
						next.Model = m
						ts.data = &next
					}
				}
				a.rememberNewChatModel(m)
			}
			a.sbTouch()
		})
		if err == nil {
			a.loadSettings(c)
		}
	}()
}

func (a *App) mpsSave(remove bool) {
	ps := &a.mps
	c := a.client
	if c == nil || ps.busy || ps.edit == nil {
		return
	}
	pr := *ps.edit
	pr.Name = strings.TrimSpace(pr.Name)
	pr.Models = maps.Clone(pr.Models)
	if !remove && (pr.Name == "" || len(pr.Models) == 0) {
		a.showError(mpsT("required", "Choose a name and a model"))
		return
	}
	body := api.ModelPresetsResponse{Active: ps.active, Presets: []api.ModelPreset{}}
	for _, v := range ps.presets {
		if v.ID != pr.ID {
			body.Presets = append(body.Presets, v)
		}
	}
	if !remove {
		body.Presets = append(body.Presets, pr)
	}
	if body.Active == pr.ID {
		body.Active = ""
	}
	ps.busy = true
	go func() {
		r, e := c.PutModelPresets(a.ctx, body)
		a.update(func() {
			ps.busy = false
			if a.client != c {
				return
			}
			if e != nil {
				a.showError(e.Error())
				return
			}
			ps.edit = nil
			ps.presets = r.Presets
			ps.active = r.Active
			a.sbTouch()
		})
	}()
}

func (a *App) mpsChip(c *ui.Context, p *theme.Palette) {
	ps := &a.mps
	title := mpsT("title", "Model presets")
	label := title
	for _, v := range ps.presets {
		if v.ID == ps.active {
			label = v.Name
		}
	}
	if ps.busy {
		label = "…"
	}
	ui.Box(c).Width(3.25).Shrink(0)
	b := ui.ButtonBase(c.Key("mpsChip")).Shrink(0).Gap(4.875).AlignItems(ui.Center).Label(label).Tooltip(title + " · " + label)
	a.sbmoPillLook(c, p, b, luSlidersHorizontal, label)
	if b.Clicked() && !ps.busy {
		if !ps.loaded {
			go a.loadModelPresets(a.client)
			return
		}
		ps.open = !ps.open
		ps.edit = nil
		ps.confirm = false
		ps.addOpen = false
		// The roles come from the backend's bot list: load it the first time.
		if ps.open && !a.bots.loaded && !a.bots.loading {
			a.botsRefresh()
		}
	}
	if !ps.open {
		if strings.HasPrefix(a.cmp.modelFor, "\x00preset/") {
			a.cmp.modelOpen = false
			a.cmpCloseSub()
			a.cmp.modelFor = ""
		}
		return
	}
	ui.PopoverBase(c, b, &ps.open, func(panel ui.Element) {
		width := float32(300)
		if ps.edit != nil {
			width = 380
		}
		ww, wh := c.Size()
		height := min(float32(360), max(0, wh-48))
		menuPanel(panel, p, min(width, max(0, ww-16))).Padding(0).MaxHeight(height)
		panel.Children(func() {
			button := func(k, s string, grow bool) bool {
				it := ui.ButtonBase(c.Key("mps."+k)).Radius(radiusSm).Padding(6, 8).Label(s)
				if grow {
					it.Grow(1).Shrink(1)
				}
				fg := p.PopoverForeground
				if k == "save" {
					it.Background(p.Primary)
					fg = p.PrimaryForeground
					if it.Hovered() {
						it.Background(p.Primary.Alpha(0.9))
					}
				} else if it.Hovered() {
					it.Background(menuHover(p))
				}
				it.Children(func() {
					ui.Text(c, s).FontSize(textSm).LineHeight(lhSm).MaxLines(1).Ellipsis("…").TextColor(fg).Shrink(1)
				})
				return it.Clicked() && !ps.busy
			}
			ui.Column(c.Key("mps.panel")).Padding(10).Gap(5).Children(func() {
				if ps.busy {
					ui.Text(c, "…")
					return
				}
				if ps.edit == nil {
					ui.Text(c, title).TextColor(p.MutedForeground).FontSize(textXs).Margin(2, 6.5, 2, 6.5)
					ui.Scroll(c.Key("mps.list")).MaxHeight(max(0, height-96)).Children(func() {
						ui.Column(c.Key("mps.rows")).Gap(2).Children(func() {
							for _, v := range ps.presets {
								a.mpsRow(c, p, v, ps)
							}
						})
					})
					menuSeparator(c, p)
					add := ui.ButtonBase(c.Key("mps.add")).Grow(1).Justify(ui.Start).AlignItems(ui.Center).Gap(6.5).
						Padding(7, 8).Radius(mgRowRadius).Label(mpsT("add", "+ New preset"))
					afg := p.PopoverForeground
					if add.Hovered() {
						add.Background(menuHover(p))
					}
					add.Children(func() {
						ui.Text(c, mpsT("add", "+ New preset")).FontSize(textSm).LineHeight(lhSm).MaxLines(1).
							Ellipsis("…").TextColor(afg).Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start)
					})
					if add.Clicked() && !ps.busy {
						// A new preset starts as a copy of the active one, so
						// every role already names a model.
						np := &api.ModelPreset{ID: fmt.Sprint(time.Now().UnixNano()), Models: map[string]string{}}
						for _, v := range ps.presets {
							if v.ID == ps.active {
								np.Models = maps.Clone(v.Models)
							}
						}
						ps.edit = np
						ps.confirm = false
					}
					return
				}
				v := ps.edit
				a.cmpLoadModels()
				ui.TextInput(c.Key("preset.name."+v.ID), &v.Name).Height(30)
				// The roles come from the backend: the managed-agent profiles
				// in settings.agents and the bots. A preset's own keys lead in
				// roster order; a key the roster no longer has still shows.
				roster := a.mpsRoster()
				inRoster := map[string]bool{}
				var rows []string
				var rest []mpsRoleOpt
				for _, o := range roster {
					inRoster[o.key] = true
					if _, ok := v.Models[o.key]; ok {
						rows = append(rows, o.key)
					} else {
						rest = append(rest, o)
					}
				}
				for _, k := range slices.Sorted(maps.Keys(v.Models)) {
					if !inRoster[k] {
						rows = append(rows, k)
					}
				}
				if ps.addOpen {
					// A picker of the roles the preset does not name yet.
					ui.Text(c, mpsT("addRoleTitle", "Add a role")).TextColor(p.MutedForeground).FontSize(textXs).Margin(2, 6.5, 2, 2)
					ui.Scroll(c.Key("mps.addlist")).MaxHeight(max(0, height-130)).Children(func() {
						ui.Column(c.Key("mps.addrows")).Gap(2).Children(func() {
							for _, o := range rest {
								o := o
								it := ui.ButtonBase(c.Key("mps.pick."+o.key)).Grow(1).Justify(ui.Start).AlignItems(ui.Center).
									Padding(7, 8).Radius(mgRowRadius).Label(o.label)
								if it.Hovered() {
									it.Background(menuHover(p))
								}
								it.Children(func() {
									ui.Text(c, o.label).FontSize(textSm).LineHeight(lhSm).MaxLines(1).Ellipsis("…").
										TextColor(p.PopoverForeground).TextAlign(ui.Start)
								})
								if it.Clicked() && !ps.busy {
									// Start from the chat's model so a new role has one.
									def := v.Models["thread"]
									if def == "" {
										for _, k := range slices.Sorted(maps.Keys(v.Models)) {
											def = v.Models[k]
											break
										}
									}
									v.Models[o.key] = def
									ps.addOpen = false
								}
							}
						})
					})
					menuSeparator(c, p)
					if button("addCancel", mpsT("back", "Back"), false) {
						ps.addOpen = false
					}
					return
				} else {
					// The right padding keeps each row's × off the overlay
					// scroll bar, which runs along the container's right edge.
					ui.Scroll(c.Key("mps.roles")).MaxHeight(max(0, height-98)).Padding(0, 10, 0, 0).Children(func() {
						for _, k := range rows {
							a.mpsRole(c, p, v, k, a.mpsRoleLabel(k, roster))
						}
					})
					if len(rest) > 0 {
						menuSeparator(c, p)
						add := ui.ButtonBase(c.Key("mps.addRole")).Grow(1).Justify(ui.Start).AlignItems(ui.Center).
							Padding(6, 8).Radius(mgRowRadius).Label(mpsT("addRole", "+ Add role"))
						afg := p.MutedForeground
						if add.Hovered() {
							afg = p.PopoverForeground
							add.Background(menuHover(p))
						}
						add.Children(func() {
							ui.Text(c, mpsT("addRole", "+ Add role")).FontSize(textSm).LineHeight(lhSm).MaxLines(1).
								Ellipsis("…").TextColor(afg).TextAlign(ui.Start)
						})
						if add.Clicked() && !ps.busy {
							ps.addOpen = true
						}
					}
				}
				menuSeparator(c, p)
				ui.Row(c.Key("mps.actions")).Gap(3.25).AlignItems(ui.Center).Children(func() {
					if button("cancel", mpsT("back", "Back"), false) {
						ps.edit = nil
						ps.addOpen = false
						return
					}
					if button("copy", mpsT("copy", "Duplicate"), false) {
						v.ID = fmt.Sprint(time.Now().UnixNano())
						v.Name += " (2)"
						ps.confirm = false
					}
					if slices.ContainsFunc(ps.presets, func(x api.ModelPreset) bool { return x.ID == v.ID }) {
						label := mpsT("delete", "Delete")
						if ps.confirm {
							label = mpsT("confirm", "Confirm deletion")
						}
						if button("delete", label, false) {
							if ps.confirm {
								a.mpsSave(true)
							} else {
								ps.confirm = true
							}
						}
					}
					ui.Box(c).Grow(1)
					if button("save", mpsT("save", "Save"), false) {
						a.mpsSave(false)
					}
				})
			})
		})
	})
}

// mpsModelName is a preset model's name as the picker writes it: the
// model list's name when it has one, else the id after the provider.
func (a *App) mpsModelName(key string) string {
	if key == "" {
		return ""
	}
	for i := range a.cmp.models {
		if m := &a.cmp.models[i]; m.Key() == key {
			return cmpModelLabel(m)
		}
	}
	if _, id, ok := strings.Cut(key, ":"); ok {
		return id
	}
	return key
}

// mpsSummary is the line under a preset's name: its chat model, so a
// preset can be told apart without opening its editor.
func (a *App) mpsSummary(v api.ModelPreset) string {
	if m := v.Models["thread"]; m != "" {
		return a.mpsModelName(m)
	}
	for _, k := range slices.Sorted(maps.Keys(v.Models)) {
		return a.mpsModelName(v.Models[k])
	}
	return ""
}

// mpsRow is one preset in the list: the row applies it, a check in a
// fixed gutter marks the active one (no text shifts), the name sits on
// the same left axis, the pencil at the end opens the editor.
func (a *App) mpsRow(c *ui.Context, p *theme.Palette, v api.ModelPreset, ps *mpsState) {
	sel := v.ID == ps.active
	row := ui.Row(c.Key("preset."+v.ID)).AlignItems(ui.Center).Gap(2).Radius(mgRowRadius).Padding(0, 2, 0, 2)
	switch {
	case sel:
		row.Background(p.Muted.Alpha(0.6))
	case row.Hovered():
		row.Background(menuHover(p))
	}
	row.Transition(colorFade(hoverDuration))
	row.Children(func() {
		apply := ui.ButtonBase(c.Key("apply."+v.ID)).Grow(1).Shrink(1).MinWidth(0).Justify(ui.Start).
			AlignItems(ui.Center).Gap(6.5).Padding(6, 6, 6, 6).Radius(mgRowRadius).Label(v.Name)
		apply.Children(func() {
			ck := ui.Icon(c, luCheck).Size(13, 13).TextColor(p.PopoverForeground).Shrink(0)
			if !sel {
				ck.Opacity(0)
			}
			ui.Column(c).Gap(0).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, v.Name).FontSize(textSm).LineHeight(lhSm).TextColor(p.PopoverForeground).
					TextAlign(ui.Start).MaxLines(1).Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				if sub := a.mpsSummary(v); sub != "" {
					ui.Text(c, sub).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
						TextAlign(ui.Start).MaxLines(1).Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				}
			})
		})
		edit := ui.ButtonBase(c.Key("edit." + v.ID)).Shrink(0).Padding(6).Radius(mgRowRadius).
			Label(mpsT("edit", "Edit")).Tooltip(mpsT("edit", "Edit"))
		efg := p.MutedForeground
		if edit.Hovered() {
			efg = p.Foreground
			edit.Background(menuHover(p))
		}
		edit.Children(func() { ui.Icon(c, luPencil).Size(13, 13).TextColor(efg) })
		switch {
		case apply.Clicked() && !ps.busy:
			a.mpsActivate(v)
		case edit.Clicked() && !ps.busy:
			v.Models = maps.Clone(v.Models)
			ps.edit = &v
			ps.confirm = false
			ps.addOpen = false
		}
	})
}

// mpsOpencodeModel is a scheme model in opencode's provider/model form.
func mpsOpencodeModel(m string) string {
	if m == "" {
		return ""
	}
	if provider, model, ok := strings.Cut(m, ":"); ok && provider != "" && model != "" {
		return provider + "/" + model
	}
	return m
}

func (a *App) mpsRole(c *ui.Context, p *theme.Palette, v *api.ModelPreset, k, label string) {
	if label == "" {
		label = k
	}
	cur := v.Models[k]
	key := "\x00preset/" + v.ID + "/" + k
	// A preset names a model for every role it has: there is no "leave
	// unchanged" choice, an unset row asks for a model instead. opencode's
	// row shows the derived provider/model, falling back to the chat's model.
	name := a.mpsModelName(cur)
	if k == "opencode" {
		src := cur
		if src == "" {
			src = v.Models["thread"]
		}
		name = mpsOpencodeModel(src)
	}
	if name == "" {
		name = mpsT("choose", "Choose a model")
	}
	ui.Row(c.Key("row." + k)).Height(30).AlignItems(ui.Center).Gap(6.5).Children(func() {
		open := a.cmp.modelOpen && a.cmp.modelFor == key
		ui.Text(c, label).Width(105).FontSize(textSm).LineHeight(lhSm).MaxLines(1).Ellipsis("…").TextColor(p.Foreground)
		b := ui.ButtonBase(c.Key("model."+k)).Grow(1).Shrink(1).MinWidth(0).Height(swControlH).Radius(swCardRadius).Padding(0, sgInputPadX).Gap(6).AlignItems(ui.Center).Label(label + " · " + name)
		border, bg := p.Input, ui.Transparent
		if p.Dark {
			bg = p.Input.Alpha(0.3)
		}
		if open {
			border = p.Primary
			bg = p.Primary.Alpha(0.1)
		} else if b.Hovered() {
			bg = hoverFill(p)
		}
		b.Border(sgRule, border).Background(bg).Children(func() {
			ui.Text(c, name).TextColor(p.Foreground).FontSize(textSm).LineHeight(lhSm).Grow(1).Shrink(1).MinWidth(0).MaxLines(1).Ellipsis("…").TextAlign(ui.Start)
			mcChevron(c, ui.Icon(c, luChevronDown).Size(13, 13).TextColor(p.MutedForeground).Shrink(0), open)
		})
		if b.Clicked() {
			a.cmpCloseSub()
			a.cmp.modelFor = key
			a.cmp.modelOpen = !open
			a.cmp.modelQ = ""
			a.cmp.modelHi = 0
		}
		// Remove this role from the preset (the preset keeps the others).
		rm := ui.ButtonBase(c.Key("rm." + k)).Shrink(0).Padding(5).Radius(mgRowRadius).
			Label(mpsT("removeRole", "Remove role")).Tooltip(mpsT("removeRole", "Remove role"))
		rfg := p.MutedForeground
		if rm.Hovered() {
			rfg = p.Foreground
			rm.Background(menuHover(p))
		}
		rm.Children(func() { ui.Icon(c, luX).Size(12, 12).TextColor(rfg) })
		if rm.Clicked() && !a.mps.busy {
			delete(v.Models, k)
			a.mps.addOpen = false
			if strings.HasPrefix(a.cmp.modelFor, key) {
				a.cmp.modelOpen = false
				a.cmpCloseSub()
				a.cmp.modelFor = ""
			}
		}
		pick := func(model string) {
			v.Models[k] = model
			a.mps.confirm = false
			a.cmp.modelOpen = false
			a.cmpCloseSub()
		}
		a.cmpModelPicker(c.Key(key), p, b, key, cur, pick, nil)
	})
}
