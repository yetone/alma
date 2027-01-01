package app

// The Settings window's computer: the name over the section list, next
// to the traffic lights, says whose settings these are and switches
// them. A pick opens that computer's Settings on the same section (or
// General when that section is this computer's own) in the window's
// place, and closes this one; the main window keeps the computer it
// shows.

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// swHostShown reports whether a's Settings window names its computer:
// always on another computer's, and on this one's once another computer
// is remembered (there is something to switch to).
func (a *App) swHostShown() bool {
	if a.rcRemote() {
		return true
	}
	if a.rc.parent != nil || a.hds.reg == nil {
		return false
	}
	for _, h := range a.rcHosts().Hosts {
		if h.Remote {
			return true
		}
	}
	return false
}

// swHostPick draws the computer button and its menu.
func (a *App) swHostPick(c *ui.Context, p *theme.Palette) {
	s := &a.sw
	st := a.rcHosts()
	name := a.rcHostName()
	b := ui.ButtonBase(c.Key("sw-host")).Height(24).MinWidth(0).Shrink(1).MaxWidth(swSidebarW-90).Gap(4).Radius(6).Padding(0, 6).
		AlignItems(ui.Center).Label(i18n.T("herdr.host.computers", "Computers") + ": " + name)
	if b.Hovered() || s.hostMenu {
		b.Background(rowHover(p))
	}
	b.Transition(colorFade(hoverDuration))
	b.Children(func() {
		ui.Text(c, name).FontSize(textXs).LineHeight(lhXs).FontWeight(500).TextColor(p.MutedForeground).
			MinWidth(0).Shrink(1).MaxLines(1).Ellipsis("…")
		ui.Icon(c, hdsIChevronDown).Size(10, 10).Shrink(0).TextColor(p.MutedForeground)
	})
	if b.Clicked() {
		s.hostMenu = !s.hostMenu
		if s.hostMenu {
			a.rcPreload()
		}
	}
	hdsPopover(c, p, b, &s.hostMenu, &s.hostPres, 208, true, func() {
		hdsSection(c, p, i18n.T("herdr.host.computers", "Computers"), 4.875)
		mine := a.swHostID()
		for i := range st.Hosts {
			h := st.Hosts[i]
			row := ui.ButtonBase(c.Key("sw-host-"+h.ID)).FillWidth().MinHeight(26).Padding(3.25, 6.5).Gap(6.5).Radius(radiusSm).
				AlignItems(ui.Center).Label(hdsHostName(&h))
			if row.Hovered() {
				row.Background(p.Muted)
			}
			row.Children(func() {
				dot := ui.Box(c).Size(4.875, 4.875).Shrink(0).Radius(4)
				if h.ID == mine {
					dot.Background(p.Foreground)
				}
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					ui.Text(c, hdsHostName(&h)).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).TextAlign(ui.Start).
						MaxLines(1).Ellipsis("…")
					hdsRouteLine(c, p, &h)
				})
			})
			if row.Clicked() && s.hostMenu {
				s.hostMenu = false
				a.swSwitchHost(h.ID)
			}
		}
	})
}

// swHostID is the computer in the menu whose Settings a's are: "" for those of
// a machine, which it doesn't list.
func (a *App) swHostID() string {
	if a.rc.machine != "" {
		return ""
	}
	return a.rcHostID()
}

// swSwitchHost opens the computer id's Settings in place of a's.
func (a *App) swSwitchHost(id string) { a.swSwitchTo(id, a.sw.tab, "") }

// swSwitchTo is swSwitchHost for a section and a card of it.
func (a *App) swSwitchTo(id, tab, anchor string) {
	if id == a.swHostID() {
		return
	}
	r := a.rcRoot()
	t := r
	if id != herdr.LocalHostID {
		if t = r.rcKid(id); t == nil {
			return // not remembered any more, or the list not read yet
		}
	}
	if t.rcRemote() && !rcSettingsTabs[tab] {
		tab, anchor = "general", "" // a section of this computer's app only
	}
	old := a.sw.win
	if t.sw.win != nil || old == nil {
		t.showSettings(tab, anchor) // already open: brought forward
		if old != nil {
			old.Close()
		}
		return
	}
	t.sw.replaces = old // closed once the new window is up, in its place
	t.showSettings(tab, anchor)
}

// swMineTabs are this computer's own sections, which a remote chat's
// Settings lists last, under this computer's name: its window, theme and
// keys are not the other computer's, so they were missing from its
// Settings without a word on where they are (Discord: Kayphoon).
var swMineTabs = []string{"ui", "themeConfig", "keybindings", "whisper", "network"}

// swMineTab reports whether a remote chat's Settings lists id as this
// computer's.
func (a *App) swMineTab(id string) bool {
	return a.rcRemote() && slices.Contains(swMineTabs, id) && a.rcRoot().swTabShown(id)
}

// swMineRows is that part of the list; a row opens this computer's
// Settings on its section, in the window's place.
func (a *App) swMineRows(c *ui.Context, p *theme.Palette) {
	if !slices.ContainsFunc(swMineTabs, a.swMineTab) {
		return
	}
	settingsNavHeading(c.Key("mine"), p, hdsHostName(nil))
	for _, id := range swMineTabs {
		if t, ok := settingsTabByID(id); ok && a.swMineTab(id) {
			a.settingsNavRow(c, p, t)
		}
	}
}
