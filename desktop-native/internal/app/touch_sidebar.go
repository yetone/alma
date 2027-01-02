package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	sbTouchRow    = touchTarget
	sbTouchButton = 44
	sbTouchPadY   = (sbTouchRow - sbTouchButton) / 2
)

// Keep the compact layout unchanged unless the touch layout was requested.
func sbTouchTarget(normal float32) float32 {
	return touchDim(normal, max(normal, sbTouchButton))
}

func sbTouchHeight(normal float32) float32 {
	return touchDim(normal, max(normal, sbTouchRow))
}

// The last 44 points are always the same action. Hover-only destructive
// actions are instead reached through the existing context menu. This
// button participates in layout so a long title yields to it. Anchor the
// menu beside the finger, not on top of the button that opened it.
func sbTouchMore(c *ui.Context, p *theme.Palette, title string, open func(x, y float32)) bool {
	label := i18n.T("chat.messageMenu.more", "More")
	b := ui.ButtonBase(c.Key("touch-more")).Size(sbTouchButton, sbTouchButton).
		Shrink(0).Radius(radiusMd).Justify(ui.Center).AlignItems(ui.Center).
		Label(label + " · " + title)
	fg := p.MutedForeground
	switch {
	case touchPressed(b):
		b.Background(p.Primary.Alpha(.20))
		fg = p.Foreground
	case b.Hovered() || b.FocusVisible():
		b.Background(p.Foreground.Alpha(.07))
		fg = p.Foreground
	}
	b.Children(func() { ui.Icon(c, luEllipsis).Size(18, 18).TextColor(fg) })
	if !b.Clicked() {
		return false
	}
	r := b.Bounds()
	open(r.X+r.W, r.Y)
	return true
}

// Working and unread marks stay visible beside More, never underneath it.
// inst disambiguates a thread shown in several GTD sections.
func (a *App) sbTouchThreadEnd(c *ui.Context, p *theme.Palette, id, title string, unread bool, inst any) bool {
	if a.sbBusy(id) {
		p3ClockSpinner(c).FontSize(textXs).LineHeight(lhXs).Shrink(0)
	} else if unread {
		ui.Box(c).Size(6, 6).Shrink(0).Radius(3).Background(a.ux26DotColor(p, id)).Tooltip(a.ux26DotTip(id))
	}
	return sbTouchMore(c, p, title, func(x, y float32) {
		a.sbOpenMenu(id, x, y)
		if a.sb.menu != nil && a.sb.menu.threadID == id {
			a.sb.menu.inst = inst
		}
	})
}

// Keep the menu and the computer switcher on the two edges. Only the
// changing set of actions in the middle pans when it runs out of room.
func sbFooterActions(c *ui.Context, gap float32, body func()) {
	if !touchMode() {
		body()
		return
	}
	ui.ScrollHorizontal(c.Key("footer-actions")).Height(sbTouchRow).Shrink(1).MinWidth(0).Children(func() {
		ui.Row(c.Key("footer-items")).Height(sbTouchRow).Gap(gap).Shrink(0).AlignItems(ui.Center).Children(body)
	})
}

// Shelf popovers attach above the sidebar's foot. Leave the whole of the
// trigger available for dismissing the shelf even in a short window.
func sbShelfRoom(trigger ui.Element, desktop float32) float32 {
	if !touchMode() {
		return desktop
	}
	return min(desktop, max(2*sbTouchButton, trigger.Bounds().Y-2*mrCtxPad))
}

func sbShelfAction(b ui.Element) ui.Element {
	if touchMode() {
		b.MinHeight(sbTouchButton).MinWidth(sbTouchButton).AlignItems(ui.Center).Justify(ui.Center)
	}
	return b
}
