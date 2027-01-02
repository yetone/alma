package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// szHoCheckbox is MobileRelaySettings.tsx's remember row: a label "flex
// w-fit items-center gap-2" around the shadcn Checkbox and a text-sm span
// (normal weight, not Label's medium), so the caption sits 6.5 from the
// box, where sCheckbox's settings rows use gap-3.
func szHoCheckbox(c *ui.Context, p *theme.Palette, label string, on bool) bool {
	row := ui.ButtonBase(c).Gap(6.5).AlignItems(ui.Center).Label(label).AlignSelf(ui.Start)
	row.Children(func() {
		box := ui.Box(c).Size(13, 13).Radius(4).Justify(ui.Center).AlignItems(ui.Center).Shrink(0)
		if on {
			box.Background(p.Primary).Border(1, p.Primary)
		} else {
			box.Border(1, p.Foreground.Alpha(0.5))
			if p.Dark {
				box.Background(p.Input.Alpha(0.3))
			}
		}
		box.Children(func() {
			if on {
				ui.Icon(c, siCheck).Size(11.375, 11.375).TextColor(p.PrimaryForeground)
			}
		})
		ui.Text(c, label).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).TextAlign(ui.Start)
	})
	return row.Clicked()
}

// szTitleTip stands in for an HTML title attribute, which Electron shows
// as the system's tooltip: macOS's look (11pt system text, a pale or dark
// translucent box with a hairline edge, small radius), hanging below the
// element's start instead of the theme's centered shadcn tip. mygo has no
// native tooltip, so the delay is mygo's 600ms, not the system's.
func szTitleTip(c *ui.Context, p *theme.Palette, anchor ui.Element, s string) {
	bg, fg, edge := ui.RGBA(246, 246, 246, 0.97), ui.RGBA(0, 0, 0, 0.85), ui.RGBA(0, 0, 0, 0.12)
	if p.Dark {
		bg, fg, edge = ui.RGBA(43, 43, 45, 0.97), ui.RGBA(255, 255, 255, 0.9), ui.RGBA(255, 255, 255, 0.14)
	}
	anchor.Description(s)
	ui.TooltipBase(c, anchor, func(tip ui.Element) {
		tip.AttachTo(tipAnchorProxy(c, anchor), ui.AnchorTopStart, ui.AnchorBottomStart).Margin(4, 0, 0, 6)
		tip.Padding(2, 6).Radius(4).Background(bg).Border(0.5, edge).Font("system-ui").
			Shadow(0, 2, 6, 0, ui.RGBA(0, 0, 0, 0.18))
		tip.Children(func() { ui.Text(c, s).FontSize(11).LineHeight(14.0 / 11).TextColor(fg) })
	})
}
