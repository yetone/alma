package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The manager rows are HTML5 draggable (PromptAppsManager.tsx), so while
// one is dragged Chromium draws its drag image: the row as it was painted
// when the drag started (hovered, its actions shown), at 75% opacity
// (kDragImageAlpha), held at the point where it was grabbed and following
// the pointer, above everything; the row left in the list fades to
// opacity-50 bg-muted/30.

type szPaGhost struct {
	x0, y0, w, h float32 // the row's bounds as the press started
	dx           float32 // the pointer's horizontal travel since
}

func (g *szPaGhost) begin(row ui.Element) {
	b := row.Bounds()
	*g = szPaGhost{x0: b.X, y0: b.Y, w: b.W, h: b.H}
}

// szPaDragGhost draws the drag image of the dragged row.
func (a *App) szPaDragGhost(c *ui.Context, p *theme.Palette, s *qwPaState) {
	g := &s.dragGhost
	if s.dragID == "" || g.w <= 0 {
		return
	}
	var app *api.QwPaApp
	for i := range s.apps {
		if s.apps[i].ID == s.dragID {
			app = &s.apps[i]
		}
	}
	if app == nil {
		return
	}
	T := i18n.T
	ui.Overlay(c, func() {
		ghost := ui.Row(c.Key("sz-pa-ghost")).Absolute().Left(g.x0+g.dx).Top(g.y0+s.dragDY).Width(g.w).Height(g.h).
			Gap(9.75).Padding(9.75, 0).AlignItems(ui.Center).Radius(radiusMd).Background(p.Muted.Alpha(0.3)).
			Opacity(0.75).PassThrough()
		ghost.Children(func() {
			ui.Icon(c, qwPaGripVertical).Size(16, 16).TextColor(p.MutedForeground).Shrink(0)
			ui.Box(c).Size(22.75, 22.75).Justify(ui.Center).AlignItems(ui.Center).Shrink(0).Children(func() {
				a.polEmoji(c, qwPaIcon(app.Icon), 16.25)
			})
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, app.Name).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).MaxLines(1).Ellipsis("…").TextAlign(ui.Start)
				if d := qwPaStr(app.Description); d != "" {
					ui.Text(c, d).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…").TextAlign(ui.Start)
				}
			})
			ui.Row(c).Gap(1.625).AlignItems(ui.Center).Shrink(0).Children(func() {
				qwPaGhost(c.Key("hist"), p, qwPaHistory, 14, 22.75, T("promptApps.history.title", "History"), p.Foreground, false)
				qwPaGhost(c.Key("edit"), p, qwPaPencil, 14, 22.75, T("common.edit", "Edit"), p.Foreground, false)
				qwPaGhost(c.Key("del"), p, qwPaTrash2, 14, 22.75, T("common.delete", "Delete"), p.Destructive, false)
			})
			sSwitch(c.Key("sw"), p, app.Name, app.Enabled)
		})
	})
}
