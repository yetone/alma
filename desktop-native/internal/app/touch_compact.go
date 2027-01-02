package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Keep this per draft. Both the context meter and picker use the same guard.
// Never retain the closure for a session that has since become busy or gone.
type touchCompactConfirm struct {
	open bool
	pres presence
}

func (s *touchCompactConfirm) guard(c *ui.Context, p *theme.Palette, action func()) func() {
	if !touchMode() {
		return action
	}
	if action == nil {
		s.open = false
	}
	dismiss := func() { s.open = false }
	touchConfirmPanel(c, p, "touch-compact-dialog", &s.pres, s.open, dismiss, i18n.T("herdr.info.compactLabel", "Compact context"), i18n.T("chat.compact.commandDescription", "Compress conversation history to save tokens"), false, action)
	if action == nil {
		return nil
	}
	return func() { s.open = true }
}

func touchConfirmPanel(c *ui.Context, p *theme.Palette, key string, pres *presence, open bool, dismiss func(), title, detail string, danger bool, action func()) {
	cvDialog(c, p, key, pres, open, dismiss, func() {
		style := btnPrimary
		if danger {
			style = btnDestructive
		}
		ui.Column(c.Key("body")).FillWidth().Gap(10).Padding(22).Children(func() {
			ui.Text(c.Key("title"), title).FontSize(18).FontWeight(600).TextColor(p.Foreground)
			ui.Text(c.Key("detail"), detail).MaxLines(4).Ellipsis("…").FontSize(15).LineHeight(1.45).TextColor(p.MutedForeground)
			ui.Row(c.Key("actions")).FillWidth().Margin(12, 0, 0, 0).Gap(16).AlignItems(ui.Center).Children(func() {
				cancel := sButton(c.Key("cancel"), p, btnOutline, i18n.T("common.cancel", "Cancel"), false).MinWidth(96).Height(touchTarget).Radius(12)
				ui.Spacer(c)
				confirm := sButton(c.Key("ok"), p, style, title, action == nil).MinWidth(112).Height(touchTarget).Radius(12)
				if cancel.Clicked() {
					dismiss()
				} else if open && confirm.Clicked() && action != nil {
					dismiss()
					action()
				}
			})
		})
	})
}
