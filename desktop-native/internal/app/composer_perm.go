package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A chat's permission mode (X: @LockUrLep, GitHub #438): whether Alma's own
// tools ask in this chat, as a coding agent's chat has it (hds_perm.go). It
// is a row of the + menu; while the mode is not "Ask", its shield stands
// in the composer's row as well, so a chat that asks for nothing says so.

const cmpPermW = 236

// cmpPermModes are the choices, in the order of the agents' menus.
var cmpPermModes = []string{herdr.PermissionModeAsk, herdr.PermissionModeAuto, herdr.PermissionModeBypass}

func cmpPermDetail(mode string) string {
	switch mode {
	case herdr.PermissionModeBypass:
		return i18n.T("chat.toolPermission.bypassDetail", "Nothing asks in this chat")
	case herdr.PermissionModeAuto:
		return i18n.T("chat.toolPermission.autoDetail", "Only dangerous commands ask")
	}
	return i18n.T("chat.toolPermission.askDetail", "Tools ask before they run")
}

// cmpPermMode is the mode of key's chat; "" is the next new chat's.
func (a *App) cmpPermMode(key string) string {
	if key == "" && a.cmp.permPending != "" {
		return a.cmp.permPending
	}
	return a.cgModeOf(key)
}

// cmpPermAsks is whether a mode means anything in this chat: the server
// knows modes, and its tools can ask here.
func (a *App) cmpPermAsks(key string) bool {
	if ux34IsDraftKey(key) {
		return false // a side chat not started yet has no thread to set it on
	}
	if a.sb.toolModes == nil || a.settingAt("security.autoApproveToolRequests") == true {
		return false
	}
	if pr := a.tpProjectOf(key); pr != nil && a.tpTrusted(pr.ID) {
		return false
	}
	return a.sb.toolAsks[key]
}

// cmpPermWatch asks the server about a chat when its composer comes up, and
// again as More opens: the answer turns with a setting or a trusted project.
func (a *App) cmpPermWatch(key string) {
	if a.client == nil || ux34IsDraftKey(key) {
		return
	}
	open := a.cmp.moreP.open && a.cmp.moreP.owner == key
	if a.cmp.permSeen == nil || a.cmp.permClient != a.client {
		a.cmp.permSeen, a.cmp.permClient = map[string]bool{}, a.client
	}
	was, seen := a.cmp.permSeen[key]
	if !seen || open && !was {
		a.cgLoad(a.client, key)
	}
	if !seen || open != was {
		a.cmp.permSeen[key] = open
	}
}

// cmpPermRow is its row in More.
func (a *App) cmpPermRow(c *ui.Context, p *theme.Palette, key string) {
	if !a.featOn(featPermission) || !a.cmpPermAsks(key) {
		return
	}
	mode := a.cmpPermMode(key)
	if cmpMoreItem(c, p, hdsPermIcon(mode), i18n.T("herdr.permission.title", "Permission mode"), hdsPermShortLabel(mode), false, false).Clicked() {
		a.cmpMoreClose()
		a.cmp.permP.open, a.cmp.permP.owner = true, key
		a.cmp.permP.gen++
	}
}

type cmpPermFg struct{}

// cmpPermAction is the card with the three modes, and the shield it hangs
// from while the chat does not ask for everything; else it hangs from More.
func (a *App) cmpPermAction(c *ui.Context, p *theme.Palette, key string, showLabel bool, more ui.Element) {
	a.cmpPermWatch(key)
	h := &a.cmp.permP
	mode, b := a.cmpPermMode(key), more
	chip := mode != herdr.PermissionModeAsk && a.cmpPermAsks(key)
	if chip {
		label := hdsPermShortLabel(mode)
		mine := h.open && h.owner == key
		b = ui.ButtonBase(c.Key("cmp-perm")).Height(iconBtn).MinWidth(29.3).PaddingX(6.5).Gap(3.25).Radius(radiusMd).Shrink(0).
			Justify(ui.Center).AlignItems(ui.Center).Label(hdsPermTip(mode))
		if b.Hovered() || mine {
			b.Background(p.Muted)
		}
		b.Transition(colorFade(hoverDuration))
		a.mrTooltip(c, p, b, "perm|"+key, mrTop, 0, !mine, func() { mrTipText(c, p, hdsPermTip(mode)) })
		fg := fadeColor(b, cmpPermFg{}, hdsPermInk(p, mode, false), hoverDuration)
		b.Children(func() {
			ui.Icon(c, hdsPermIcon(mode)).Size(iconSize, iconSize).TextColor(fg).Shrink(0)
			if showLabel {
				ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).TextColor(fg).SingleLine()
			}
		})
		if b.Clicked() {
			if a.cmp.permSkipClick {
				a.cmp.permSkipClick = false
			} else {
				h.open = !h.open || h.owner != key
				h.owner = key
				h.gen++
			}
		}
	}
	if h.owner != key {
		return // another composer's card (a side chat's, or the main thread's)
	}
	wasOpen := h.open
	h.top = true
	a.cmpCard(c, p, b, h, cmpPermW, 4, func(ui.Element) {
		cmpPermBody(c, p, mode, func(next string) {
			h.open = false
			h.gen++
			if key != "" {
				a.cgSetMode(key, next)
				return
			}
			a.cmp.permPending = next
			if next == a.cgModeOf("") {
				a.cmp.permPending = ""
			}
		})
	})
	if wasOpen && !h.open && chip && b.Hovered() {
		// the press on the shield already closed it as an outside press
		a.cmp.permSkipClick = true
	}
}

// cmpPermBody is the three modes, drawn as the agents' menu draws its two.
func cmpPermBody(c *ui.Context, p *theme.Palette, current string, onPick func(mode string)) {
	ui.Column(c.Key("perm-pop")).FillWidth().Padding(4, 4).Gap(1).Children(func() {
		hdsSection(c, p, i18n.T("herdr.permission.title", "Permission mode"), 3.25)
		for _, mode := range cmpPermModes {
			b := ui.ButtonBase(c.Key("opt-"+mode)).FillWidth().Column().AlignItems(ui.Start).Gap(1.5).Radius(radiusMd).
				Padding(5, 7.5).Label(hdsPermLabel(mode))
			if b.Hovered() {
				b.Background(p.Muted)
			}
			b.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Icon(c, hdsPermIcon(mode)).Size(12, 12).Shrink(0).TextColor(hdsPermInk(p, mode, false))
					ui.Text(c, hdsPermLabel(mode)).FontSize(12.5).LineHeight(16.0 / 12.5).FontWeight(500).
						TextColor(p.Foreground).Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start).SingleLine().Ellipsis("…")
					if current == mode {
						ui.Icon(c, luCheck).Size(13, 13).Shrink(0).TextColor(p.Foreground)
					}
				})
				ui.Text(c, cmpPermDetail(mode)).FontSize(11).LineHeight(14.5 / 11).TextColor(p.MutedForeground).
					PaddingStart(18).TextAlign(ui.Start)
			})
			if b.Clicked() {
				onPick(mode)
			}
		}
	})
}

const cmpPermDefaultPath = "security.defaultToolMode"
