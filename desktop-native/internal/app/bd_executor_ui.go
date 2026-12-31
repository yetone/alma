package app

import (
	"cmp"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func bdKindLabel(kind string) string {
	switch kind {
	case "bot":
		return i18n.T("board.executor.bot", "Bot")
	case "room":
		return i18n.T("board.executor.room", "Room")
	case "squad":
		return i18n.T("legion.title", "Legion")
	case "agent", "":
		return i18n.T("board.executor.agent", "Coding agent")
	case "unknown":
		return i18n.T("common.unknown", "Unknown")
	}
	return kind
}

func bdKindIcon(kind string) *ui.SVG {
	switch kind {
	case "bot":
		return bdIBot
	case "room":
		return cviUsers
	case "squad":
		return lgIFlag
	}
	return artFICode
}

func bdKindSelect(c *ui.Context, p *theme.Palette, key string, st *selectState, kind string, width float32) (string, bool) {
	items := []tcSelItem{}
	for _, k := range []string{"agent", "bot", "room", "squad"} {
		items = append(items, tcSelItem{value: k, label: bdKindLabel(k)})
	}
	return tcSelect(c.Key(key), p, st, cmp.Or(kind, "agent"), bdKindLabel(kind), width, items)
}

func bdTaskPlaceholder(kind string) string {
	switch kind {
	case "room":
		return i18n.T("board.executor.goal", "Shared goal")
	case "bot", "squad":
		return i18n.T("board.executor.task", "Task description")
	}
	return i18n.T("board.cardBody", "Details")
}

func bdTargetPlaceholder(kind string) string {
	switch kind {
	case "bot":
		return i18n.T("board.executor.pickBot", "Choose a bot")
	case "room":
		return i18n.T("board.executor.pickRoom", "Choose a room")
	}
	return i18n.T("board.executor.pickSquad", "Choose a squad")
}

func bdFormSwitch(c *ui.Context, p *theme.Palette, key, label string, value bool) bool {
	row := ui.ButtonBase(c.Key(key)).FillWidth().Gap(6.5).AlignItems(ui.Center).Label(label)
	row.Children(func() {
		ui.Text(c, label).Grow(1).MinWidth(0).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).TextAlign(ui.Start)
		// The row owns the click, including over the track's thumb.
		switchIn(c, p, ui.Row(c).Shrink(0).IgnoreInput(true), value)
	})
	return row.Clicked()
}

// The inline composer and a To do card use the very same picker.
func (a *App) bdExecutorField(c *ui.Context, p *theme.Palette, st *bdState, f *bdForm, id string) {
	ui.Column(c.Key("bd-executor")).FillWidth().Gap(4.875).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			bdFieldLabel(c, p, i18n.T("board.executor.label", "Assign to"))
			ui.Spacer(c).Grow(1)
			// A link adopts the selected execution. It is never a fifth
			// dispatch option and it never runs a board default first.
			lb := i18n.T("board.link.title", "Link existing work")
			text := i18n.T("board.link.action", "Link")
			if width, _ := c.Size(); id != "" && width >= 420 {
				text = lb
			}
			if g4Btn(c.Key("bd-link"), p, g4B{v: g4LinkBtn, icon: artFILink, iconSize: 12, gap: 4, label: text, tip: lb, fs: textXs, h: 21, px: 1, fg: p.MutedForeground,
				disabled: f.busy || f.uploading() || st.acting != ""}).Clicked() {
				a.bdOpenLink(st, f.executor.kind(), id, id == "")
				// Highlight an unlinked current execution without hiding
				// the other results behind an opaque ID query.
				if active := f.chosenTarget().Active; active != "" && st.linkedTarget(f.executor, active) == nil {
					st.link.prefer = active
				}
			}
		})
		if v, ok := bdKindSelect(c, p, "bd-kind", &f.kindSel, f.executor.kind(), -1); ok && v != f.executor.kind() {
			f.executor, f.targets, f.targetSel = bdExecutor{Kind: v}, nil, pjPicker{}
			f.err = ""
		}
		switch f.executor.kind() {
		case "bot", "room", "squad":
			a.bdTargetPicker(c, p, st, f)
		}
	})
	if bd := st.board(); bd != nil && (bd.Parallel > 0 || f.hold) && !f.blocked() {
		if bdFormSwitch(c, p, "bd-hold", i18n.T("board.executor.hold", "Keep in To do"), f.hold) {
			f.hold = !f.hold
		}
	}
}

// Show the native identity as well as its display name. A squad in the
// wrong folder and a bot with the same name are different choices.
func (a *App) bdTargetPicker(c *ui.Context, p *theme.Palette, st *bdState, f *bdForm) {
	if f.targets == nil {
		a.bdLoadTargets(st, f)
	}
	list, pk, x := f.targets, &f.targetSel, f.executor
	item := f.chosenTarget()
	name, detail := cmp.Or(item.Name, x.Name, x.ID), item.Note
	if name == "" {
		name = bdTargetPlaceholder(x.Kind)
	}
	ui.Row(c.Key("bd-target")).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
		empty := len(list.items) == 0
		trig := mgPick(c, p, "bd-target-pick", pickOpt{
			label: name, open: pk.open, spin: list.loading, disabled: list.loading || empty, empty: x.ID == "",
			lead: func(fg ui.Color) {
				if !list.loading {
					ui.Icon(c, bdKindIcon(x.Kind)).Size(12, 12).Shrink(0).TextColor(fg)
				}
			},
		}).Grow(1).Shrink(1)
		if trig.Clicked() && !empty {
			pk.toggle()
		}
		if !list.loading {
			g := ghostIcon{w: 22, radius: radiusSm, icon: 12, fg: p.MutedForeground, hoverFg: p.Foreground}
			if g.build(c.Key("bd-target-refresh"), p, lgIRefresh, i18n.T("common.refresh", "Refresh")).Clicked() {
				pk.open = false
				a.bdLoadTargets(st, f)
			}
		}
		bdTargetPopover(c, p, trig, pk, list.items, f)
	})
	switch {
	case list.err != "":
		g4Xs(c, list.err, p.Destructive)
	case list.loading:
	case len(list.items) == 0:
		g4Xs(c, i18n.T("board.executor.empty", "None available on this computer"), p.MutedForeground)
	case x.ID != "" && item.ID == "":
		g4Xs(c, bdTargetPlaceholder(x.Kind), p.Destructive)
	case detail != "":
		ui.Text(c, detail).FillWidth().MaxLines(2).Ellipsis("…").Tooltip(detail).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
	}
	if existing := st.linkedTarget(x, item.Active); existing != nil {
		if bdExistingCard(c, p, existing, f == &st.addForm) {
			a.bdOpenCard(existing.ID)
		}
	} else if item.Active != "" {
		g4Xs(c, i18n.T("board.executor.busy", "Already working. Link the current task or save this one for later."), p.MutedForeground)
	}
}

// Keep the current edit intact when a different card owns this task.
func bdExistingCard(c *ui.Context, p *theme.Palette, existing *bdCard, canOpen bool) bool {
	label := i18n.T("board.executor.onBoard", "On this board") + " · " + existing.Title
	if !canOpen {
		g4Xs(c, label, p.MutedForeground)
		return false
	}
	b := ui.ButtonBase(c.Key("bd-existing")).FillWidth().Gap(4).AlignItems(ui.Center).Label(label).Tooltip(label)
	b.Children(func() {
		ui.Icon(c, bdIKanban).Size(12, 12).Shrink(0).TextColor(p.MutedForeground)
		text := ui.Text(c, label).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…").FontSize(textXs).LineHeight(lhXs).TextAlign(ui.Start).TextColor(p.Foreground)
		if b.Hovered() {
			text.Underline()
		}
		ui.Icon(c, lgIOpen).Size(10, 10).Shrink(0).TextColor(p.MutedForeground)
	})
	return b.Clicked()
}

func bdTargetPopover(c *ui.Context, p *theme.Palette, trig ui.Element, pk *pjPicker, items []bdTarget, f *bdForm) {
	open := pk.open
	shown := pk.pres.shown(open)
	if !shown {
		return
	}
	choose := func(item bdTarget) {
		f.executor.ID, f.executor.Name, f.err = item.ID, item.Name, ""
		pk.open = false
	}
	q := strings.ToLower(strings.TrimSpace(pk.search))
	var rows []bdTarget
	for _, item := range items {
		if q == "" || strings.Contains(strings.ToLower(item.Name+" "+item.Note+" "+item.ID), q) {
			rows = append(rows, item)
		}
	}
	pk.hi = max(0, min(pk.hi, len(rows)-1))
	ui.PopoverBase(c, trig, &shown, func(panel ui.Element) {
		ww, wh := c.Size()
		pjPopPanel(panel, p, &pk.pres, open, min(ww-26, max(trig.Bounds().W, 252)))
		panel.Children(func() {
			if len(items) > 6 {
				pjSearchRow(c, p, pk, i18n.T("projectCard.picker.search", "Search…"), max(1, len(rows)), func() {
					if pk.hi >= 0 && pk.hi < len(rows) {
						choose(rows[pk.hi])
					}
				})
			}
			if len(rows) == 0 {
				ui.Text(c, i18n.T("projectCard.picker.empty", "No matches")).Padding(12).FontSize(textXs).TextColor(p.MutedForeground)
			}
			ui.Scroll(c.Key("list")).MaxHeight(min(254, wh*.4)).Padding(sgStep4).Children(func() {
				for i, o := range rows {
					b := ui.ButtonBase(c.Key(o.ID)).FillWidth().Padding(6.5, 8).Gap(6.5).Radius(radiusSm).AlignItems(ui.Center).Label(o.Name).Tooltip(o.Name + " · " + o.ID)
					if b.Hovered() || pk.search != "" && i == pk.hi {
						b.Background(rowMenuHover(p))
					}
					b.Children(func() {
						ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, o.Name).FontSize(textSm).LineHeight(lhSm).TextColor(p.PopoverForeground).MaxLines(1).Ellipsis("…").TextAlign(ui.Start)
							note := cmp.Or(o.Note, o.ID)
							ui.Text(c, note).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…").TextAlign(ui.Start)
						})
						if o.ID == f.executor.ID {
							ui.Icon(c, bdICheck).Size(13, 13).Shrink(0).TextColor(p.MutedForeground)
						}
					})
					if b.Clicked() && open {
						choose(o)
					}
				}
			})
		})
	})
	if !shown {
		pk.open = false
	}
}

func bdExecutorLabel(st *bdState, cd *bdCard) string {
	x := cd.executor()
	kind := bdKindLabel(x.kind())
	if x.kind() != "agent" {
		if name := cmp.Or(x.Name, x.ID); name != "" {
			return kind + " · " + name
		}
		return kind
	}
	agent := cd.Agent
	if cd.Chat != nil && cd.Chat.Agent != "" {
		agent = cd.Chat.Agent
	}
	if bd := st.board(); bd != nil && bd.ID == cd.BoardID && agent == "" {
		agent = bd.Agent
	}
	if agent != "" {
		return kind + " · " + lgAgent(agent)
	}
	return kind
}

// bdExecutorChip shows the configured target even before there is a chat.
// A click on it opens the native execution, not a fresh task.
func (a *App) bdExecutorChip(c *ui.Context, p *theme.Palette, st *bdState, cd *bdCard) bool {
	name := bdExecutorLabel(st, cd)
	action := cd.canOpen()
	var chip ui.Element
	fg := p.MutedForeground
	if action {
		chip = ui.ButtonBase(c.Key("bd-assignee")).Label(name).Tooltip(name)
		if chip.Hovered() {
			fg = p.Foreground
		}
	} else {
		chip = ui.Row(c.Key("bd-assignee"))
	}
	chip.MinWidth(0).Shrink(1).AlignItems(ui.Center).Gap(4)
	chip.Children(func() {
		ui.Icon(c, bdKindIcon(cd.executor().kind())).Size(11, 11).Shrink(0).TextColor(fg)
		ui.Text(c, name).Shrink(1).MinWidth(0).FontSize(textXs).LineHeight(lhXs).TextColor(fg).MaxLines(1).Ellipsis("…").TextAlign(ui.Start)
		if action {
			ui.Icon(c, lgIOpen).Size(9, 9).TextColor(fg).Shrink(0)
		}
	})
	if action && chip.Clicked() {
		a.bdOpenExecutor(st, cd)
		return true
	}
	return false
}

// The status dot and the executor are shared by board tiles and the dock.
func (a *App) bdTileMeta(c *ui.Context, p *theme.Palette, st *bdState, cd *bdCard, key string) bool {
	clicked := false
	ui.Row(c.Key("bd-tile-meta")).FillWidth().Gap(5.5).AlignItems(ui.Center).Children(func() {
		clicked = a.bdExecutorChip(c, p, st, cd)
		ui.Spacer(c).Grow(1)
		if label, status, ok := bdStatus(cd); ok && (!cd.NeedsYou || key == "dock:") {
			bdStatusMark(c, p, status, key+cd.ID)
			ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap().Shrink(0)
		}
	})
	return clicked
}

func (a *App) bdExecutorRow(c *ui.Context, p *theme.Palette, st *bdState, cd *bdCard, close func()) {
	ui.Row(c.Key("bd-execution")).FillWidth().Gap(9.75).AlignItems(ui.Center).Padding(8, 9.75).Radius(8).Border(1, p.Border).Children(func() {
		ui.Icon(c, bdKindIcon(cd.executor().kind())).Size(15, 15).Shrink(0).TextColor(p.MutedForeground)
		ui.Column(c).Grow(1).MinWidth(0).Gap(1.625).Children(func() {
			ui.Text(c, bdExecutorLabel(st, cd)).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
			if label, status, ok := bdStatus(cd); ok {
				ui.Row(c).Gap(5.5).AlignItems(ui.Center).Children(func() {
					bdStatusMark(c, p, status, "executor:"+cd.ID)
					ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap()
				})
			}
		})
		if cd.canOpen() && g4Btn(c.Key("bd-open-execution"), p, g4B{v: g4Outline, sm: true, icon: lgIOpen, label: i18n.T("board.executor.open", "Open")}).Clicked() {
			close()
			a.bdOpenExecutor(st, cd)
		}
	})
}
