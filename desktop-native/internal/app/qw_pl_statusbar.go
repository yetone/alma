package app

import (
	"math"
	"sort"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// PluginStatusBarInline (components/PluginStatusBar.tsx), rendered in the
// composer's tools row after the ContextGauge as Chat.tsx's
// composerToolsExtras does, and PluginNotificationListener.
//
// FEED: alma-server's /ws/plugins host channel (br_pl_channel.go,
// server-patches/plugins-channel.patch) calls qwPlSetStatusBar and
// qwPlNotify; against a server without the patch nothing does.

// qwPlStatusItem is StatusBarItemState.
type qwPlStatusItem struct {
	ID        string
	PluginID  string
	Text      string
	Tooltip   string
	Command   string
	Alignment string // "left" | "right"
	Priority  int
	Visible   bool
	ThreadID  string // the thread the plugin's hook was about when it set the text
	Icon      string // SVG markup
	Button    bool   // a toolbar button: the icon alone, with Tooltip as its name
}

var (
	qwPlItems []qwPlStatusItem
	qwPlTips  = map[string]*cvTip{}
)

// qwPlSetStatusBar is usePluginStatusBar's setItems(event.items): the
// manager's visible items, already ordered (it sorts left-before-right,
// priority descending); this keeps that order for a feed that does not.
// Call on the UI thread, through a.update so the window redraws.
func qwPlSetStatusBar(items []qwPlStatusItem) {
	var out []qwPlStatusItem
	for _, it := range items {
		if it.Visible {
			out = append(out, it)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		li, lj := out[i].Alignment != "right", out[j].Alignment != "right"
		if li != lj {
			return li
		}
		return out[i].Priority > out[j].Priority
	})
	qwPlItems = out
}

// qwPlExecuteCommand is window.pluginStatusBar.executeCommand.
// POST /api/plugins/statusbar/execute (br_pl_channel.go).
func (a *App) qwPlExecuteCommand(pluginID, command, threadID string) {
	a.brPlExecute(pluginID, command, threadID)
}

// qwPlStatusBar is PluginStatusBarInline: flex items-center gap-1
// text-[11px] select-none; nothing when there are no items.
//
// A plugin's item is one text for the whole app, about the thread whose
// hook last set it (thread.activated, a reply). Every split pane's composer
// showed it, so both panes had the same tokens and cost (Discord:
// tangcuyu). It shows beside the thread it is about, and in the routed
// conversation when that thread is not on screen or it names none. A
// toolbar button is about no thread, so every pane has it.
func (a *App) qwPlStatusBar(c *ui.Context, p *theme.Palette) {
	if len(qwPlItems) == 0 {
		return
	}
	routed := a.current
	if a.routed != "" {
		routed = a.routed
	}
	var panes []string
	if t := cvSplitTreeOf(a.cvs.trees, routed); t != nil {
		panes = cvSplitLeaves(cvSplitNode{br: t}, nil)
	}
	var shown []qwPlStatusItem
	for _, it := range qwPlItems {
		if it.Button || qwPlItemHere(it.ThreadID, a.current, routed, panes) {
			shown = append(shown, it)
		}
	}
	a.qwPlStatusBarRender(c, p, shown, ghostIcon{w: 29.3, radius: radiusMd, icon: iconSize, fg: p.MutedForeground}, false, a.current)
}

// qwPlStatusBarHdc renders plugin toolbar buttons and status bar items in a
// Herdr chat composer's tools row, matching Herdr's 22.75px icon geometry.
// Toolbar buttons show in every pane; status bar text items show only in the
// primary routed Herdr pane (a.hdg().over == nil) so they never duplicate in
// secondary Herdr split panes.
func (a *App) qwPlStatusBarHdc(c *ui.Context, p *theme.Palette) {
	if len(qwPlItems) == 0 {
		return
	}
	secondary := a.hdg().over != nil
	var shown []qwPlStatusItem
	for _, it := range qwPlItems {
		if it.Button || !secondary {
			shown = append(shown, it)
		}
	}
	a.qwPlStatusBarRender(c, p, shown, ghostIcon{w: 22.75, radius: 11.375, icon: 13, fg: p.MutedForeground}, true, "")
}

func (a *App) qwPlStatusBarRender(c *ui.Context, p *theme.Palette, shown []qwPlStatusItem, btn ghostIcon, clip bool, threadID string) {
	if len(shown) == 0 {
		return
	}
	row := ui.Row(c.Key("qw-pl-status")).AlignItems(ui.Center).Gap(3.25)
	if clip {
		row.MinWidth(0).Shrink(1).Clip().Padding(cmpRingRoom).Margin(-cmpRingRoom)
	}
	row.Children(func() {
		for _, it := range shown {
			if it.Button {
				b := btn.build(c.Key(it.ID), p, plpSVG(it.Icon), it.Tooltip).Shrink(0)
				if b.Clicked() {
					a.qwPlExecuteCommand(it.PluginID, it.Command, threadID)
				}
				continue
			}
			a.qwPlStatusItem(c, p, it, threadID)
		}
	})
}

// qwPlItemHere is whether an item about thread shows in the composer of
// current, with routed the window's conversation and panes its split's
// threads: in its own thread's pane, else in the routed one.
func qwPlItemHere(thread, current, routed string, panes []string) bool {
	if thread == current {
		return true
	}
	if current != routed {
		return false
	}
	for _, id := range panes {
		if id == thread {
			return false
		}
	}
	return true
}

// qwPlStatusItem is StatusBarItem: px-1.5 py-0.5 text-muted-foreground/60
// hover:text-muted-foreground transition-colors whitespace-nowrap
// cursor-default (a pointer and a hover fill when it has a command), with a side="top" max-w-xs whitespace-pre-wrap text-xs
// tooltip.
func (a *App) qwPlStatusItem(c *ui.Context, p *theme.Palette, it qwPlStatusItem, threadID string) {
	span := ui.Row(c.Key(it.ID)).AlignItems(ui.Center).Gap(3.25).Padding(1.625, 4.875).Shrink(0)
	fg := p.MutedForeground.Alpha(0.6)
	if span.Hovered() {
		fg = p.MutedForeground
	}
	if it.Command != "" {
		// An item with a command is a button: it reads as one (pointer, a
		// hover fill), where plain text left plugin authors thinking a
		// click could not be wired up (Discord: fan).
		span.Cursor(ui.CursorPointer).Radius(radiusMd)
		if span.Hovered() {
			span.Background(p.Muted)
		}
		if span.Clicked() {
			a.qwPlExecuteCommand(it.PluginID, it.Command, threadID)
		}
	}
	span.Children(func() {
		if it.Icon != "" {
			ic := ui.Icon(c, plpSVG(it.Icon)).Size(11.375, 11.375)
			ic.TextColor(fadeColor(ic, "fg", fg, hoverDuration))
			if it.Text == "" {
				return
			}
		}
		tx := ui.Text(c, it.Text).FontSize(11).LineHeight(1.5).NoWrap()
		tx.TextColor(fadeColor(tx, "fg", fg, hoverDuration))
	})
	if it.Tooltip == "" {
		return
	}
	t := qwPlTips[it.ID]
	if t == nil {
		t = &cvTip{}
		qwPlTips[it.ID] = t
	}
	t.hover(c, span.Hovered(), cvTipDelay)
	if !t.pres.shown(t.open) {
		return
	}
	ui.Overlay(c, func() {
		// TooltipContent side top, sideOffset 6, slide-in-from-bottom-2.
		tip := tipShadow(ui.Row(c.Key("qw-pl-tip-"+it.ID)).AttachTo(span, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 6, 0).
			Padding(4.875, 9.75).Radius(radiusMd).Background(p.Popover).Border(1, p.Border).MaxWidth(260), p).PassThrough()
		t.pres.radix(tip, t.open, 0, slide, 0.5, 1)
		tip.Children(func() {
			ui.Text(c, it.Tooltip).FontSize(textXs).LineHeight(lhXs).TextColor(p.PopoverForeground)
		})
	})
}

// qwPlNotify is PluginNotificationListener: a sonner toast of the type,
// for duration (0 stays until closed, unset is 5s).
func (a *App) qwPlNotify(message, kind string, duration *time.Duration) {
	if a.w7PlNotifySettings(message, kind, duration) { // w7_plugin_ui.go: the focused Settings window
		return
	}
	it := a.pushToast(szPlToastKind(kind), message, "") // sz_pl.go
	switch {
	case duration == nil:
		it.left = 5 * time.Second
	case *duration == 0:
		it.left = time.Duration(math.MaxInt64 / 2)
	default:
		it.left = *duration
	}
}
