package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The composer's + menu, first in the toolbar: all that goes with a message
// or steers the chat — files, the chat's project, keep this thread working
// (goal / loop), Tools & Skills, Incognito and, in development, the debug
// panel. The row itself keeps what is read or reached for on every message
// (model, reasoning, mic, send), and whatever is picked or on shows there
// too: a project, a goal parked for the next chat, a tools pick, Incognito,
// a project's host that is down. A glance at the composer tells its state.

const cmpMoreW = 240

// cmpMoreFor is what a composer's + menu offers.
type cmpMoreFor struct {
	home     bool // a new chat's composer
	tools    bool // the model can use tools
	project  bool // the chat works in a project
	noFiles  bool // nothing to attach to: no model, or a send under way
	disabled bool
}

// cmpMore is the trigger and its menu; it returns the trigger, which the
// goal and Tools & Skills cards hang from when the menu opened them.
func (a *App) cmpMore(c *ui.Context, p *theme.Palette, key string, f cmpMoreFor) ui.Element {
	h := &a.cmp.moreP
	h.top = true
	// The menu is one composer's (owner): with a side chat open, the main
	// thread's composer and the side chat's both build a More, and the
	// shared state opened both menus at once (Discord: Blues).
	mine := h.owner == key
	g := ghostIcon{w: 29.3, radius: radiusMd, icon: iconSize, fg: p.MutedForeground}
	if h.open && mine {
		g.fg, g.hoverBg = p.Foreground, p.Muted
	}
	b := g.build(c, p, artXIPlus, i18n.T("chat.addMenu", "Add files and more"))
	if h.open && mine {
		b.Background(p.Muted)
	}
	if b.Clicked() {
		switch {
		case a.cmp.moreSkipClick && mine:
			a.cmp.moreSkipClick = false
		case !mine:
			a.cmp.moreSkipClick = false
			h.owner, h.open = key, true
			h.gen++
		default:
			h.open = !h.open
			h.gen++
		}
	}
	if h.owner != key {
		return b
	}
	wasOpen := h.open
	a.cmpCard(c, p, b, h, cmpMoreW, 6, func(panel ui.Element) {
		panel.Padding(4).Gap(1).Children(func() {
			a.cmpMoreBody(c, p, key, f)
		})
	})
	if wasOpen && !h.open && b.Hovered() {
		// the press on the trigger already closed it as an outside press
		a.cmp.moreSkipClick = true
	}
	return b
}

func (a *App) cmpMoreClose() {
	a.cmp.moreP.open = false
	a.cmp.moreP.gen++
}

func (a *App) cmpMoreBody(c *ui.Context, p *theme.Palette, key string, f cmpMoreFor) {
	home, tools, disabled := f.home, f.tools, f.disabled
	if cmpMoreItem(c, p, luPaperclip, i18n.T("chat.attachFiles", "Attach files"), "", false, f.noFiles).Clicked() && !f.noFiles {
		a.cmpMoreClose()
		a.cmpPickFiles(key)
	}
	if !a.cmpWsLockedRow(c, p, key) && f.project { // composer_workspace.go
		a.cmpWsMoreRow(c, p, key, disabled)
	}
	menuSeparator(c, p)
	// A goal and a scheduled send stay open while a reply streams: the
	// server holds both until the turn ends (goal.ts startGoalTurn,
	// scheduledSend.ts), which is when they are wanted (Discord: xiaoyumuxi).
	if a.featOn(featGoals) && cmpMoreItem(c, p, luTarget, i18n.T("goalLoop.keepWorking", "Keep this thread working"), "", false, false).Clicked() {
		a.cmpMoreClose()
		a.cmp.goalP.open, a.cmp.goalP.owner = true, key
		a.cmp.goalP.gen++
	}
	if !home && key != "" {
		// ss_scheduled_send.go: "继续" at 15:00, when a usage limit resets
		set := api.ThreadScheduledSend(a.threadByID(key)) != nil
		if (set || a.featOn(featSchedule)) && cmpMoreItem(c, p, sbIClock, i18n.T("chat.scheduledSend.menu", "Schedule a send…"), "", set, false).Clicked() {
			a.cmpMoreClose()
			a.ssOpen(key)
		}
		if cmpMoreItem(c, p, luLayers, i18n.T("chat.dedupeReplies.menu", "Remove duplicate replies"), "", false, a.generating[key]).Clicked() && !a.generating[key] {
			a.cmpMoreClose()
			a.dedupeReplies(key, "")
		}
	}
	if tools {
		n := ""
		if total, _, _ := a.cmpCapsCounts(key); total > 0 {
			n = itoa(total)
		}
		if cmpMoreItem(c, p, luSlidersHorizontal, i18n.T("chat.capabilities.button", "Tools & Skills"), n, false, disabled).Clicked() && !disabled {
			a.cmpMoreClose()
			a.cmp.capsP.open, a.cmp.capsP.want, a.cmp.capsP.owner = true, false, key
			a.cmp.capsP.gen++
			a.cmp.capsPinned = true
		}
	}
	if tools {
		a.cmpPermRow(c, p, key) // composer_perm.go
	}
	on := a.cmpIncognito(key)
	icon := luEye
	if on {
		icon = cmpEyeOff
	}
	if cmpMoreItem(c, p, icon, i18n.T("chat.incognito.button", "Incognito Mode"), "", on, disabled).Clicked() && !disabled {
		a.cmpMoreClose()
		a.cmpSetIncognito(key, !on)
	}
	if !home && cvDebugEnabled() {
		menuSeparator(c, p)
		if cmpMoreItem(c, p, cvdiBug, i18n.T("Debug", "Debug"), "", cvDbg.visible, false).Clicked() {
			a.cmpMoreClose()
			cvDbg.visible = !cvDbg.visible
		}
	}
}

// cmpMoreItem is menuItem with what trails the label: a muted count, or
// a check when the item is on.
func cmpMoreItem(c *ui.Context, p *theme.Palette, icon *ui.SVG, label, count string, on, disabled bool) ui.Element {
	b := ui.ButtonBase(c).Height(mgRowH).Radius(mgRowRadius).PaddingStart(8).PaddingEnd(8).Gap(9).AlignItems(ui.Center).
		Label(label).Disabled(disabled)
	fg := p.Foreground
	if disabled {
		b.Opacity(0.5)
	} else if b.Hovered() {
		b.Background(menuHover(p))
		fg = w3MenuHover(b, fg) // w3_retro.go
	}
	return b.Children(func() {
		ui.Icon(c, icon).Size(15, 15).TextColor(fg)
		ui.Text(c, label).Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start).FontSize(mgTextMenu).LineHeight(1.4).TextColor(fg).MaxLines(1).Ellipsis("…")
		if count != "" {
			ui.Text(c, count).FontSize(11).FontWeight(500).LineHeight(1).FontFeatures("tnum").TextColor(p.MutedForeground)
		}
		if on {
			ui.Icon(c, luCheck).Size(13, 13).TextColor(fg)
		}
	})
}
