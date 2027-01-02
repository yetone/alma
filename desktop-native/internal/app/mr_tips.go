package app

// Motion residuals (d5): Radix tooltip exits, and the app's tooltip for
// the composer's Action buttons.

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// mrTipState is one TooltipBase tip's presence: live while mygo shows it,
// leaving while its ghost plays Radix's exit, v the last progress drawn.
// It lives on the anchor (ui.Local), not under the tip's label: several
// anchors share a label (every file link is "Preview in sidebar"), and one
// shared state let a resting anchor mark the hovered one's tip as leaving
// and gave two ghosts the same key. n tells the ghosts apart.
type mrTipState struct {
	live, leaving bool
	v             float32
	n             uint64
}

type mrTipStateKey struct{}

var mrTipSerial uint64

type mrTipKey struct{}

// mrTipPose is tw-animate-css on TooltipContent at progress v: fade and
// zoom from 95% around (ox, oy), and while entering the slide-in from
// (dx, dy); the exit (fade-out-0 zoom-out-95) has no slide.
func mrTipPose(tip ui.Element, v, ox, oy, dx, dy float32, entering bool) {
	if v >= 1 {
		return
	}
	sc := .95 + .05*v
	tip.TransformOrigin(ox, oy).Opacity(v).Scale(sc, sc)
	if entering {
		tip.Translate(dx*(1-v), dy*(1-v))
	}
}

// mrTipBase is ui.TooltipBase with Radix's enter and exit: 150ms ease in
// (fade, zoom 95, slide from (dx, dy)), and once mygo hides the tip a
// ghost built by the same fn fades and zooms out over 150ms ease. fn sets
// the tip's place, look and children only. Call it every frame the anchor
// is built, not only while hovered, so the exit can play; id names the tip.
func mrTipBase(c *ui.Context, anchor ui.Element, id string, ox, oy, dx, dy float32, fn func(tip ui.Element)) {
	st := ui.Local(anchor, mrTipStateKey{}, func() mrTipState {
		mrTipSerial++
		return mrTipState{n: mrTipSerial}
	})
	if st == nil {
		return
	}
	shown := false
	ui.TooltipBaseDelay(c, anchor, 0, func(tip ui.Element) { // ui/tooltip.tsx: each Tooltip has its own provider, delayDuration 0
		shown = true
		if !st.live {
			// A new tip node: start from where the exit left it (0 once gone).
			tip.Jump(mrTipKey{}, st.v)
		}
		fn(tip)
		st.v = tip.AnimateWith(mrTipKey{}, 1, radixDuration, cssEase)
		mrTipPose(tip, st.v, ox, oy, dx, dy, true)
	})
	if shown {
		st.live, st.leaving = true, false
		return
	}
	start := st.live
	if start {
		st.live, st.leaving = false, true
	}
	if !st.leaving {
		return
	}
	ui.Overlay(c, func() {
		g := ui.Box(c.Key(fmt.Sprintf("mrtip:%s#%d", id, st.n))).Absolute().PassThrough().IgnoreInput(true) // as ui.TooltipBase's tip: the wheel goes through
		if start {
			g.Jump(mrTipKey{}, st.v)
		}
		fn(g)
		st.v = g.AnimateWith(mrTipKey{}, 0, radixDuration, cssEase)
		mrTipPose(g, st.v, ox, oy, dx, dy, false)
		if st.v <= 0 || g.Settled(mrTipKey{}) {
			st.v, st.leaving = 0, false
		}
	})
}

// mrSide is the side a composer tip opens on.
type mrSide int

const (
	mrTop mrSide = iota
	mrBottom
)

// mrCmpTip is one composer Tooltip's state: cvTip (delay 0, presence) and
// whether a press shut it until the pointer leaves (Radix closes the tip on
// pointerdown and opens it again only on a new hover).
type mrCmpTip struct {
	t    cvTip
	shut bool
}

var mrCmpTips = map[string]*mrCmpTip{}

// mrTooltip is components/ui/tooltip.tsx's Tooltip on anchor, as the
// composer's Actions use it: its own TooltipProvider (delayDuration 0),
// TooltipContent with sideOffset 6 (bg-popover, border, rounded-md,
// px-3 py-1.5, text-xs, shadow-md), fade/zoom-95 plus slide-in-from the
// side on enter, fade/zoom-95 out, 150ms ease. enabled is false for a
// disabled button, which takes no pointer events and so opens no tip.
// maxW > 0 caps the width. fn builds the content.
func (a *App) mrTooltip(c *ui.Context, p *theme.Palette, anchor ui.Element, key string, side mrSide, maxW float32, enabled bool, fn func()) {
	st := mrCmpTips[key]
	if st == nil {
		st = &mrCmpTip{}
		mrCmpTips[key] = st
	}
	hovered := enabled && anchor.Hovered()
	if !hovered {
		st.shut = false
	} else if anchor.Pressed() || anchor.Clicked() {
		st.shut = true
	}
	st.t.hover(c, hovered && !st.shut, cvTipDelay)
	if !st.t.pres.shown(st.t.open) {
		return
	}
	ui.Overlay(c, func() {
		tip := tipShadow(ui.Row(c.Key("mrtt:"+key)).Padding(4.875, 9.75).Radius(radiusMd).Background(p.Popover).Border(1, p.Border).AlignItems(ui.Center), p).PassThrough()
		if maxW > 0 {
			tip.MaxWidth(maxW)
		}
		at := tipAnchorProxy(c, anchor)
		if side == mrBottom {
			tip.AttachTo(at, ui.AnchorBottom, ui.AnchorTop).Margin(6, 0, 0, 0)
			st.t.pres.radix(tip, st.t.open, 0, -slide, 0.5, 0)
		} else {
			tip.AttachTo(at, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 6, 0)
			st.t.pres.radix(tip, st.t.open, 0, slide, 0.5, 1)
		}
		tip.Children(fn)
	})
}

// mrTipText is a TooltipContent's <p>: text-xs in popover-foreground.
func mrTipText(c *ui.Context, p *theme.Palette, s string) {
	ui.Text(c, s).FontSize(textXs).LineHeight(lhXs).TextColor(p.PopoverForeground).NoWrap()
}

// mrWsLockedTip is WorkspaceSelectorAction's locked TooltipContent: the
// artifacts line (Blocks icon, text-sm), or the project's name
// (font-medium), path (text-xs muted, truncated), (Temp) and the amber
// disconnected line, then the muted "cannot change" line over a border-t.
func mrWsLockedTip(c *ui.Context, p *theme.Palette, cur *api.CmpWorkspace, artifacts, hostDown bool, hostErr string) {
	xs := func(s string, col ui.Color) ui.Element {
		return ui.Text(c, s).FontSize(textXs).LineHeight(lhXs).TextColor(col)
	}
	ui.Column(c).MinWidth(0).Children(func() {
		if artifacts {
			ui.Row(c).Gap(3.25).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, siProvBlocks).Size(11.375, 11.375).TextColor(p.PopoverForeground)
				ui.Text(c, i18n.T("workspace.artifacts.enabled", "Artifacts mode enabled")).FontSize(textSm).LineHeight(lhSm).TextColor(p.PopoverForeground)
			})
		} else {
			xs(cmpWsName(cur), p.PopoverForeground).FontWeight(500)
			xs(cur.Path, p.MutedForeground).MaxLines(1).Ellipsis("…")
			if cur.IsTemporary {
				xs("("+i18n.T("workspace.temporary", "Temp")+")", p.MutedForeground).Margin(3.25, 0, 0, 0)
			}
			if hostDown {
				s := i18n.T("workspace.remote.disconnected", "Remote host disconnected")
				if hostErr != "" {
					s += " — " + hostErr
				}
				xs(s, cmpAmber500).Margin(3.25, 0, 0, 0)
			}
		}
		ui.Box(c).Height(1).Background(p.Border).Margin(3.25, 0, 0, 0)
		xs(i18n.T("workspace.cannotChange", "Project cannot be changed after sending messages"), p.MutedForeground).Margin(3.25, 0, 0, 0)
	})
}
