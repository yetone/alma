package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Every Element.Tooltip is origin's TooltipContent (ui/tooltip.tsx), the
// one look all of its tips have: bg-popover text-popover-foreground
// border rounded-md px-3 py-1.5 text-xs shadow-md, side top with
// sideOffset 6 (below where there is no room), delayDuration 0, fading
// and zooming in from 95%. The palette's UI theme hands it every tip.
func init() { theme.Tooltip = themeTip }

func themeTip(c *ui.Context, p *theme.Palette, anchor ui.Element, label string) {
	mrTipBase(c, anchor, "tip:"+label, 0.5, 1, 0, slide, func(tip ui.Element) { // mr_tips.go: enter and exit
		tipShadow(tip.AttachTo(tipAnchorProxy(c, anchor), ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 6, 0).MaxWidth(320).
			Padding(4.875, 9.75).Radius(radiusMd).Background(p.Popover).Border(1, p.Border), p)
		tip.Children(func() {
			ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).TextColor(p.PopoverForeground)
		})
	})
}
