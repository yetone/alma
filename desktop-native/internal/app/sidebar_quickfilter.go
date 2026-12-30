package app

// Inline quick-filter bar for the Alma sidebar: filter visible chats by
// title in place or toggle "Active" to jump straight to generating/unread
// threads without opening a separate search dialog.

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

func (a *App) sbQuickFilterMatch(t *api.Thread) bool {
	if a.sb.qfActive && !a.sbThreadActive(t) {
		return false
	}
	q := strings.TrimSpace(a.sb.qf)
	if q == "" {
		return true
	}
	return strings.Contains(strings.ToLower(t.Title), strings.ToLower(q))
}

func (a *App) sbQuickFilterBar(c *ui.Context, p *theme.Palette) {
	if len(a.threads) == 0 && a.sb.qf == "" && !a.sb.qfActive {
		return
	}
	activeCount := a.sbActiveCount()
	ui.Row(c.Key("sb-qf")).Shrink(0).FillWidth().Padding(2, 8, 4.875, 8).Gap(4.875).AlignItems(ui.Center).Children(func() {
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
	})
}
