package app

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// qq2006_drawer: the buddy list's drawers. QQ 2006 kept friends in groups
// under a glossy bar with a green ball that turned as the group opened; what
// waits for a reply is a yellow bar of its own on top.

// qq2006DrawerBall is the drawer's green ball, its white arrow down while the
// drawer is open and to the right while it is shut.
func qq2006DrawerBall(c *ui.Context, key string, open bool) {
	ball := ui.Box(c.Key(key)).Size(13, 13).Shrink(0).ForceRadius(6.5).AlignItems(ui.Center).Justify(ui.Center).
		LinearGradient(ui.LinearGradient{Angle: 180, From: w3Re(ui.Hex("#8fe08a")), To: w3Re(ui.Hex("#148a2c"))}).
		BorderWidth(1, 1, 1, 1).BorderColor(w3Re(ui.Hex("#0d6b20")))
	ball.Children(func() {
		foldTurn(c, ui.Icon(c.Key("arrow"), hdsIChevronDown).Size(9, 9).Shrink(0).TextColor(ui.Hex("#ffffff")), open, -90, 0)
	})
}

// qq2006DrawerLabel is a section's name as the buddy list says it, and what
// stands at its end. All of the friends are counted against the whole list.
func (a *App) qq2006DrawerLabel(key, label string, count int) (string, string) {
	n := strconv.Itoa(count)
	switch key {
	case "ny":
		return i18n.T("qq2006.groupWaiting", "Waiting for you"), i18n.T("qq2006.newsCount", "[{{count}} new]", "count", n)
	case "wk":
		return i18n.T("qq2006.groupTyping", "Typing"), "[" + n + "]"
	case "st":
		return i18n.T("qq2006.groupFriends", "My friends (Agents)"), "[" + n + "/" + strconv.Itoa(max(count, a.qq2006St().friends)) + "]"
	}
	return label, "[" + n + "]"
}

// qq2006Drawer draws the head h of the section key, and reports a click on it
// that no action of its own took.
func (a *App) qq2006Drawer(c *ui.Context, h ui.Element, key, label string, count int, blocked, folded, hov bool, action func(hov bool) bool) bool {
	alert := key == "ny" || blocked
	h.Padding(3, 6).Gap(5)
	qq2006DrawerStyle(h, alert || hov)
	fg, end := w3Re(qqC.text), w3Re(qqC.sub)
	if alert {
		fg, end = qqC.flashText, qqC.flashText
	}
	name, n := a.qq2006DrawerLabel(key, label, count)
	acted := false
	h.Children(func() {
		qq2006DrawerBall(c, key+"-qq-ic", !folded)
		ui.Text(c, name).FontSize(12).LineHeight(16.0 / 12).TextColor(fg).Shrink(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		ui.Box(c).Grow(1)
		if action != nil && action(hov) {
			acted = true
		}
		ui.Text(c, n).FontSize(12).LineHeight(16.0 / 12).TextColor(end).NoWrap().Shrink(0)
	})
	if !h.Clicked() || acted {
		return false
	}
	a.qq2006Sfx("folder", false)
	return true
}

// qq2006GroupHead is a workspace's name in the list: one of the QQ groups.
func qq2006GroupHead(c *ui.Context, key, title string, pinned, nested bool, count int) ui.Element {
	return ui.Row(c.Key(key)).FillWidth().Shrink(0).Gap(5).Padding(4, 8, 3, 8).AlignItems(ui.Center).
		Background(w3Re(ui.Hex("#e3eefb"))).BorderWidth(0, 0, 1, 0).BorderColor(w3Re(ui.Hex("#c9dcf2"))).Children(func() {
		switch {
		case nested:
			ui.Icon(c, hdciGitBranch).Size(12, 12).Shrink(0).TextColor(w3Re(qqC.sub))
		default:
			qq2006Icon(c, "group", 14)
		}
		ui.Text(c, title).Shrink(1).MinWidth(0).FontSize(12).LineHeight(16.0 / 12).TextColor(w3Re(qqC.sub)).
			TextAlign(ui.Start).MaxLines(1).Ellipsis("…")
		if pinned {
			ui.Icon(c, sbIPinFill).Size(10, 10).Shrink(0).TextColor(w3Re(qqC.dim))
		}
		ui.Box(c).Grow(1)
		ui.Text(c, "["+strconv.Itoa(count)+"]").FontSize(12).LineHeight(16.0 / 12).TextColor(w3Re(qqC.dim)).NoWrap().Shrink(0)
	})
}

// qq2006RowInk is what a row's end is written in: QQ's own grey, near white on
// the selected row. Under any other look it is other.
func qq2006RowInk(selected bool, other ui.Color) ui.Color {
	if !qq2006On() {
		return other
	}
	if selected {
		return ui.Hex("#dcebff")
	}
	return w3Re(qqC.sub)
}
