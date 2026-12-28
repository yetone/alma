package app

// Inline quick-filter bar, one-click "+ Group" button, and colored group
// filter chips for the Alma sidebar.

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func (a *App) sbThreadActive(t *api.Thread) bool {
	if t == nil {
		return false
	}
	if a.generating != nil && a.generating[t.ID] {
		return true
	}
	if a.unread != nil && a.unread[t.ID] {
		return true
	}
	return false
}

func (a *App) sbActiveCount() int {
	n := 0
	for i := range a.threads {
		t := &a.threads[i]
		if hiddenFromThreadList(*t) {
			continue
		}
		if a.sbThreadActive(t) {
			n++
		}
	}
	return n
}

const sbCompactPref = "alma.sidebar.compact"

func (a *App) sbCompact() bool {
	if !a.sb.compactLoaded {
		a.sb.compactLoaded = true
		var v bool
		if artPrefGet(sbCompactPref, &v) {
			a.sb.compact = v
		}
	}
	return a.sb.compact
}

func (a *App) sbToggleCompact() {
	a.sb.compact = !a.sbCompact()
	artPrefSet(sbCompactPref, a.sb.compact)
	a.sb.ver++
	a.sb.proj.rev++
	a.sb.gtdRev++
}

func (a *App) sbThreadMatchesColor(t *api.Thread, colorID string) bool {
	if t == nil || colorID == "" {
		return true
	}
	if id, _, ok := a.sbThreadHighlight(t.ID); ok && id == colorID {
		return true
	}
	if g := sbGroupOf(t); g != nil {
		if id, _, ok := a.sbGroupColor(g.ID); ok && id == colorID {
			return true
		}
	}
	if t.WorkspaceID != nil && *t.WorkspaceID != "" {
		if id, _, ok := a.sbProjectHighlight(*t.WorkspaceID); ok && id == colorID {
			return true
		}
	}
	return false
}

func (a *App) sbUsedHighlightColors() []sbColorOpt {
	used := map[string]bool{}
	for _, cid := range a.sbThreadHighlightsMap() {
		if cid != "" {
			used[cid] = true
		}
	}
	for _, cid := range a.sbGroupColorsMap() {
		if cid != "" {
			used[cid] = true
		}
	}
	for _, cid := range a.sbProjectHighlightsMap() {
		if cid != "" {
			used[cid] = true
		}
	}
	if a.sb.qfColor != "" {
		used[a.sb.qfColor] = true
	}
	if len(used) == 0 {
		return nil
	}
	out := make([]sbColorOpt, 0, len(used))
	for _, opt := range sbColorPalette {
		if used[opt.ID] {
			out = append(out, opt)
		}
	}
	return out
}

func (a *App) sbQuickFilterMatch(t *api.Thread) bool {
	if a.sb.qfActive && !a.sbThreadActive(t) {
		return false
	}
	if a.sb.qfGroup != "" {
		g := sbGroupOf(t)
		if g == nil || g.ID != a.sb.qfGroup {
			return false
		}
	}
	if a.sb.qfColor != "" && !a.sbThreadMatchesColor(t, a.sb.qfColor) {
		return false
	}
	q := strings.TrimSpace(a.sb.qf)
	if q == "" {
		return true
	}
	return strings.Contains(strings.ToLower(t.Title), strings.ToLower(q))
}

func (a *App) sbQuickFilterBar(c *ui.Context, p *theme.Palette) {
	if len(a.threads) == 0 && a.sb.qf == "" && !a.sb.qfActive && a.sb.qfGroup == "" {
		return
	}
	activeCount := a.sbActiveCount()
	groups := a.sbAllThreadGroups()
	// Clear stale group filter if that group was dissolved.
	if a.sb.qfGroup != "" {
		found := false
		for _, g := range groups {
			if g.ID == a.sb.qfGroup {
				found = true
				break
			}
		}
		if !found {
			a.sb.qfGroup = ""
		}
	}

	ui.Column(c.Key("sb-qf-wrap")).Shrink(0).FillWidth().Padding(2, 8, 4.875, 8).Gap(4).Children(func() {
		ui.Row(c.Key("sb-qf")).Shrink(0).FillWidth().Gap(4.875).AlignItems(ui.Center).Children(func() {
			box := ui.Row(c.Key("sb-qf-box")).Grow(1).Shrink(1).MinWidth(0).Height(25).Radius(8).
				Padding(0, 6.5).Gap(4.5).AlignItems(ui.Center).
				Background(p.Foreground.Alpha(.045)).Border(0.5, p.Border.Alpha(.55))
			box.Children(func() {
				ui.TextInputBase(c.Key("sb-qf-in"), &a.sb.qf).
					Placeholder(i18n.T("sidebar.quickFilter", "Filter chats…")).
					PlaceholderColor(p.MutedForeground).
					FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).
					Grow(1).Shrink(1).MinWidth(0)
				if a.sb.qf != "" {
					clr := ui.ButtonBase(c.Key("sb-qf-clr")).Size(16, 16).Shrink(0).Radius(radiusSm).
						AlignItems(ui.Center).Justify(ui.Center).Label(i18n.T("common.clear", "Clear"))
					fg := p.MutedForeground
					if clr.Hovered() {
						fg = p.Foreground
						clr.Background(p.Foreground.Alpha(.08))
					}
					clr.Children(func() {
						ui.Text(c, "×").FontSize(11).LineHeight(1).TextColor(fg).SingleLine()
					})
					if clr.Clicked() {
						a.sb.qf = ""
					}
				}
			})
			if activeCount > 0 || a.sb.qfActive {
				label := i18n.T("sidebar.activeFilter", "Active")
				btn := ui.ButtonBase(c.Key("sb-qf-active")).Height(25).Shrink(0).Padding(0, 7).Gap(4).Radius(8).
					AlignItems(ui.Center).Label(label)
				fg := p.MutedForeground
				switch {
				case a.sb.qfActive:
					fg = p.Foreground
					btn.Background(p.Primary.Alpha(.16)).Border(0.5, p.Primary.Alpha(.4))
				case btn.Hovered():
					fg = p.Foreground
					btn.Background(p.Foreground.Alpha(.06))
				default:
					btn.Background(p.Foreground.Alpha(.04))
				}
				btn.Transition(colorFade(hoverDuration))
				sbTactilePress(btn)
				w := 400
				if a.sb.qfActive {
					w = 500
				}
				btn.Children(func() {
					ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).FontWeight(w).TextColor(fg).SingleLine()
					if activeCount > 0 {
						ui.Text(c, strconv.Itoa(activeCount)).FontSize(11).LineHeight(lhXs).FontFeatures("tnum").
							TextColor(p.MutedForeground).SingleLine()
					}
				})
				if btn.Clicked() {
					a.sb.qfActive = !a.sb.qfActive
				}
			}
			// One-click "+ Group" button
			addGrp := ui.ButtonBase(c.Key("sb-qf-newgrp")).Size(25, 25).Shrink(0).Radius(8).
				AlignItems(ui.Center).Justify(ui.Center).
				Label(i18n.T("sidebar.groups.newGroup", "New group…")).
				Tooltip(i18n.T("sidebar.groups.newGroup", "New group…"))
			addFg := p.MutedForeground
			if addGrp.Hovered() {
				addFg = p.Foreground
				addGrp.Background(p.Foreground.Alpha(.08))
			} else {
				addGrp.Background(p.Foreground.Alpha(.04))
			}
			addGrp.Children(func() {
				ui.Icon(c, luFolderPlus).Size(13, 13).TextColor(addFg)
			})
			if addGrp.Clicked() {
				var ids []string
				if a.selectMode && len(a.selected) > 0 {
					ids = a.sbSelectedIDs()
				}
				a.sbOpenGroupDialog("new", ids, sbThreadGroup{})
			}
			// Compact / Cozy density toggle
			compact := a.sbCompact()
			denTip := i18n.T("sidebar.density.compact", "Compact sidebar rows")
			if compact {
				denTip = i18n.T("sidebar.density.cozy", "Cozy sidebar rows")
			}
			denBtn := ui.ButtonBase(c.Key("sb-qf-density")).Size(25, 25).Shrink(0).Radius(8).
				AlignItems(ui.Center).Justify(ui.Center).Label(denTip).Tooltip(denTip)
			denFg := p.MutedForeground
			switch {
			case compact:
				denFg = p.Primary
				denBtn.Background(p.Primary.Alpha(.14)).Border(0.5, p.Primary.Alpha(.38))
			case denBtn.Hovered():
				denFg = p.Foreground
				denBtn.Background(p.Foreground.Alpha(.08))
			default:
				denBtn.Background(p.Foreground.Alpha(.04))
			}
			sbTactilePress(denBtn)
			denBtn.Children(func() {
				ui.Icon(c, luList).Size(12.5, 12.5).TextColor(denFg)
			})
			if denBtn.Clicked() {
				a.sbToggleCompact()
			}
		})

		// Color highlight filter dots when any thread, group, or project is color-tagged.
		if usedCols := a.sbUsedHighlightColors(); len(usedCols) > 0 {
			ui.Row(c.Key("sb-qf-colors")).Shrink(0).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
				for _, opt := range usedCols {
					opt := opt
					col := ui.Hex(opt.Hex)
					on := a.sb.qfColor == opt.ID
					btn := ui.ButtonBase(c.Key("qfc-"+opt.ID)).Size(18, 18).Radius(9).Shrink(0).
						AlignItems(ui.Center).Justify(ui.Center).Label(opt.Label).Tooltip(opt.Label)
					if on {
						btn.Background(col.Alpha(0.24)).Border(1.5, col)
					} else if btn.Hovered() {
						btn.Background(col.Alpha(0.14))
					}
					sbTactilePress(btn)
					btn.Children(func() {
						sz := float32(9)
						if on {
							sz = 8
						}
						ui.Box(c.Key("d")).Size(sz, sz).Radius(sz / 2).Background(col)
					})
					if btn.Clicked() {
						if on {
							a.sb.qfColor = ""
						} else {
							a.sb.qfColor = opt.ID
						}
					}
				}
				if a.sb.qfColor != "" {
					clr := ui.ButtonBase(c.Key("qfc-clear")).Height(18).Padding(0, 5).Radius(9).Shrink(0).
						AlignItems(ui.Center).Justify(ui.Center).Label(i18n.T("common.clear", "Clear"))
					fg := p.MutedForeground
					if clr.Hovered() {
						fg = p.Foreground
						clr.Background(p.Foreground.Alpha(0.08))
					}
					clr.Children(func() {
						ui.Text(c, "×").FontSize(11).LineHeight(1).TextColor(fg).SingleLine()
					})
					if clr.Clicked() {
						a.sb.qfColor = ""
					}
				}
			})
		}

		// Colored group filter chips when at least one group exists.
		if len(groups) > 0 {
			ui.Row(c.Key("sb-qf-chips")).Shrink(0).FillWidth().Gap(4).AlignItems(ui.Center).Wrap().Children(func() {
				allOn := a.sb.qfGroup == ""
				allBtn := ui.ButtonBase(c.Key("chip-all")).Height(20).Shrink(0).Padding(0, 7).Radius(10).
					AlignItems(ui.Center).Label(i18n.T("common.all", "All"))
				allFg := p.MutedForeground
				if allOn {
					allFg = p.Foreground
					allBtn.Background(p.Foreground.Alpha(.10))
				} else if allBtn.Hovered() {
					allFg = p.Foreground
					allBtn.Background(p.Foreground.Alpha(.06))
				}
				allBtn.Children(func() {
					ui.Text(c, i18n.T("common.all", "All")).FontSize(11).LineHeight(1.2).TextColor(allFg).SingleLine()
				})
				if allBtn.Clicked() {
					a.sb.qfGroup = ""
				}
				for _, g := range groups {
					g := g
					on := a.sb.qfGroup == g.ID
					_, gCol, hasCol := a.sbGroupColor(g.ID)
					chip := ui.ButtonBase(c.Key("chip-"+g.ID)).Height(20).Shrink(0).Padding(0, 7).Gap(4).Radius(10).
						AlignItems(ui.Center).Label(g.Name)
					fg := p.MutedForeground
					switch {
					case on && hasCol:
						fg = p.Foreground
						chip.Background(gCol.Alpha(.20)).Border(0.5, gCol.Alpha(.55))
					case on:
						fg = p.Foreground
						chip.Background(p.Primary.Alpha(.16)).Border(0.5, p.Primary.Alpha(.4))
					case chip.Hovered():
						fg = p.Foreground
						if hasCol {
							chip.Background(gCol.Alpha(.12))
						} else {
							chip.Background(p.Foreground.Alpha(.06))
						}
					default:
						if hasCol {
							chip.Background(gCol.Alpha(.07))
						} else {
							chip.Background(p.Foreground.Alpha(.035))
						}
					}
					sbTactilePress(chip)
					chip.Children(func() {
						if hasCol {
							ui.Box(c.Key("cd")).Size(6, 6).Radius(3).Background(gCol).Shrink(0)
						}
						ui.Text(c, g.Name).FontSize(11).LineHeight(1.2).TextColor(fg).MaxLines(1).Ellipsis("…")
					})
					if chip.Clicked() {
						if on {
							a.sb.qfGroup = ""
						} else {
							a.sb.qfGroup = g.ID
						}
					}
				}
			})
		}
	})
}
