package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// pickerSize reserves room on the larger side of the trigger. PopoverBase
// chooses which side to use. On a short display the list scrolls, so the
// last option is reachable even with the keyboard up. A zero height leaves
// the desktop menu's existing sizing alone.
func pickerSize(c *ui.Context, trigger ui.Element, desktopWidth, touchWidth float32) (float32, float32) {
	if !touchMode() {
		return desktopWidth, 0
	}
	w, h := c.Size()
	return pickerRoom(w, h, trigger.Bounds(), touchWidth)
}

func pickerRoom(w, h float32, trigger ui.Rect, width float32) (float32, float32) {
	above := trigger.Y
	below := h - (trigger.Y + trigger.H)
	return min(width, max(1, w-16)), max(touchTarget, min(h, max(above, below))-20)
}

// Apply the same press feedback to chips, command rows and icon buttons.
func pickerHighlight(b ui.Element, p *theme.Palette, hover bool) {
	if touchMode() && touchPressed(b) {
		b.Background(p.Primary.Alpha(.22))
	} else if hover {
		b.Background(hoverFill(p))
	}
}

// A touched row must be distinguishable from the currently selected row.
// A hover alone never changes selection or opens a nested list.
func pickerTouchChoice(row ui.Element, p *theme.Palette, selected bool) {
	row.Role(ui.RoleRadio).Checked(selected).MinHeight(touchTarget).AlignItems(ui.Center)
	switch {
	case touchPressed(row):
		row.Background(p.Primary.Alpha(.22))
	case selected:
		row.Background(p.Primary.Alpha(.12))
	}
}

// Return focus to the search field so a corrected query can be typed
// without tapping the field again.
func pickerClear(c *ui.Context, p *theme.Palette, field ui.Element, query *string) bool {
	if !touchMode() || *query == "" {
		return false
	}
	button := ui.ButtonBase(c.Key("clear")).Size(touchTarget, touchTarget).Radius(radiusMd).
		Label(i18n.T("common.clear", "Clear"))
	pickerHighlight(button, p, button.Hovered())
	button.Children(func() {
		ui.Icon(c, luX).Size(16, 16).TextColor(p.MutedForeground)
	})
	if !button.Clicked() {
		return false
	}
	*query = ""
	field.Focus()
	return true
}

// On touch the speed controls share the effort card's vertical scroll.
// Keep the usage warning visible; on desktop it's a segment's tooltip.
func (a *App) cmpTouchSpeed(c *ui.Context, p *theme.Palette, key string, m *api.CmpModel, disabled, fast, ultra bool) {
	ui.Column(c.Key("speed")).Padding(6.5, 13).Gap(6.5).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Text(c, i18n.T("reasoning.speed", "Speed")).FontSize(textSm).FontWeight(500).TextColor(p.Foreground)
		choice := func(id, label, hint string, selectFast, selectUltra bool) {
			selected := fast == selectFast && ultra == selectUltra
			row := ui.ButtonBase(c.Key(id)).Label(label).Disabled(disabled).Margin(0, -6.5).
				Padding(5, 6.5).Gap(10).Radius(radiusMd)
			pickerTouchChoice(row, p, selected)
			row.Children(func() {
				cmpCheckBox(c, p, selected)
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					ui.Text(c, label).FontSize(textSm).FontWeight(500).LineHeight(1.25).TextColor(p.Foreground)
					if hint != "" {
						ui.Text(c, hint).FontSize(textXs).LineHeight(1.375).TextColor(p.MutedForeground)
					}
				})
			})
			if row.Clicked() && !disabled && !selected {
				a.cmpSetSpeed(key, selectFast, selectUltra)
			}
		}
		choice("standard", i18n.T("reasoning.standard", "Standard"), "", false, false)
		choice("fast", i18n.T("reasoning.fast", "Fast"),
			i18n.T("reasoning.fastDesc", "About 1.5× faster, uses plan limits faster. Subagents follow it."), true, false)
		if cmpSupportsUltra(m) {
			choice("ultra", i18n.T("reasoning.ultrafast", "Ultrafast"),
				i18n.T("reasoning.ultrafastDesc", "The fastest there is, for work that can't wait."), true, true)
		}
	})
}
