package app

// SidebarSideToggle: which sidebar the card shows, Alma's threads or the
// agents in herdr. The side follows the route (/agents… is herdr).

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const hdsThumbDur = 280 * time.Millisecond

var hdsThumbEase = ui.CubicBezier(.32, .72, 0, 1)

type (
	hdsSegScaleKey struct{}
	hdsBadgeKey    struct{}
)

// Sides of the toggle: Alma's chats, Herdr's agents, and Remote Desktop,
// a side of its own rather than a page inside Herdr's (Discord: Alex), and
// the inbox, what waits for the user in all of them (ibx_list.go).
const (
	hdsSideAlma = iota
	hdsSideHerdr
	hdsSideScreen
	hdsSideInbox
	hdsSides
)

// hdsBadgeDot is a tab with something new but nothing to count.
const hdsBadgeDot = -1

// hdsSideOf is the side a route shows.
func hdsSideOf(route string) int {
	if route == ibxRoute {
		return hdsSideInbox
	}
	if !herdr.IsAgentsPath(route) {
		return hdsSideAlma
	}
	if _, _, screen := hdsRouteOf(route); screen {
		return hdsSideScreen
	}
	return hdsSideHerdr
}

// hdsHasOtherComputer says whether a computer other than this one is
// remembered, whose screen the Remote Desktop side could show: not a
// server, which has none (hds_nodisplay.go). A machine of one's mesh counts
// as well, once its own Alma has answered (hd_far_screen.go).
func (a *App) hdsHasOtherComputer() bool {
	if a.hds.reg == nil {
		return false
	}
	for _, h := range a.hds.reg.State().Hosts {
		if h.Remote && !a.hdsNoDisplay(h.ID) {
			return true
		}
		for _, id := range a.hdFarScreens(h.ID) {
			if !a.hdsNoDisplay(id) {
				return true
			}
		}
	}
	return false
}

// hdsThumbAt is where the thumb is now, 0 on the first tab (Alma) to the
// last (Remote Desktop); side is the tab's place.
// Kept on the app, not the element: each sidebar builds its own toggle,
// and the one a switch mounts slides on from where the last one was.
func (a *App) hdsThumbAt(c *ui.Context, side int) float32 {
	s := &a.hds
	target := float32(side)
	now := c.Now()
	if !s.thumbInit {
		s.thumbInit, s.thumbSide, s.thumbFrom = true, side, target
		return target
	}
	cur := func() float32 {
		end := float32(s.thumbSide)
		t := float32(now.Sub(s.thumbStart)) / float32(hdsThumbDur)
		if t >= 1 {
			return end
		}
		return s.thumbFrom + (end-s.thumbFrom)*hdsThumbEase(max(t, 0))
	}
	if side != s.thumbSide {
		s.thumbFrom = cur()
		s.thumbSide = side
		s.thumbStart = now
	}
	v := cur()
	if v != target {
		c.Invalidate()
	}
	return v
}

// hdsTrackDefault: no capsule track by default, on any system: two quiet
// tabs, the one shown on a soft fill, as Amp's sidebar tabs (the user,
// after Amp: the track and its raised thumb were one box too many).
// Settings > User Interface > Advanced brings the capsule back.
var hdsTrackDefault = false

// hdsTrackOn is ui.sidebarSwitcherTrack (Settings > User Interface >
// Advanced), whether the toggle draws its capsule background.
func (a *App) hdsTrackOn() bool {
	if v := a.settingAt("ui.sidebarSwitcherTrack"); v != nil {
		return truthy(v)
	}
	return hdsTrackDefault
}

// hdsToggle is the toggle under the drag strip; top is the room over it.
// Every sidebar passes 0 under a 39pt strip, so the tabs stand still on a
// switch (sb_tabs_line_test.go).
func (a *App) hdsToggle(c *ui.Context, p *theme.Palette, top float32) {
	r := a.rcRoot() // a remote chat's toggle is this computer's (rc_host.go)
	if r.hds.reg == nil {
		return
	}
	hdsBitmaps()
	side := r.hdsShownSide() // an agent opened from Alma's sidebar keeps it (hds_merge.go)
	waiting := 0
	if side != hdsSideHerdr {
		if sel := r.hdsSelected(); sel.Store != nil {
			act := sel.Activity.State()
			waiting = herdr.AttentionCount(sel.State.Snapshot, &act)
		}
	}
	almaUnread := 0
	if side != hdsSideAlma {
		almaUnread = r.rcUnread(r.rc.sel)
	}
	// One side alone has nothing to switch to, and no capsule either: drawn
	// around no tabs, it was a bare line under the drag strip (Discord:
	// Wakkana). Herdr's row still holds its filter icon then.
	tabs := r.hdsTabsOn()
	if !tabs && side != hdsSideHerdr {
		ui.Box(c.Key("hds-toggle")).Shrink(0).Height(top + 4.875)
		return
	}
	// 4.5 + the group's 2 + a tab's 9.5 puts the first word on the 16pt line
	// the rows and the group labels start on, and the fill behind the tab
	// shown on the rows' own left edge.
	start := float32(8)
	if tabs && !a.hdsTrackOn() {
		start = 16 - 2 - hdsSegPad
	}
	ui.Column(c.Key("hds-toggle")).Shrink(0).Padding(top, 8, 4.875, 8).PaddingStart(start).Children(func() {
		ui.Row(c.Key("hds-tabs")).FillWidth().Gap(2).AlignItems(ui.Center).Children(func() {
			var sel hdsSel
			if side == hdsSideHerdr {
				sel = r.hdsSelected()
			}
			switch ws := r.hdsOneSpace(sel); {
			case tabs:
				a.hdsTabs(c, p, r, side, waiting, almaUnread)
			case ws != nil:
				r.hdsHeaderName(c, p, sel, ws)
			default:
				ui.Box(c).Grow(1)
			}
			if side == hdsSideHerdr && sel.Reg != nil {
				r.hdsFilterButton(c, p, sel) // hds_filter.go
			} else if _, herdrOn := a.hdsShownUse(); herdrOn {
				// Its room is kept on the other sides: the tabs must not
				// move on a switch (Discord: sukkk).
				ui.Box(c.Key("filter-room")).Size(sbTouchTarget(mgIconBtn), sbTouchTarget(mgIconBtn)).Shrink(0)
			}
		})
	})
}

// hdsTabsOn is whether there is more than one side to switch between.
func (a *App) hdsTabsOn() bool {
	r := a.rcRoot()
	if r.hds.reg == nil {
		return false
	}
	almaOn, herdrOn := a.hdsShownUse()
	n := 0
	for _, on := range []bool{r.ibxOn(), almaOn, herdrOn, r.hdsShownSide() == hdsSideScreen || r.hdsHasOtherComputer()} {
		if on {
			n++
		}
	}
	return n > 1
}

// hdsTabs are the sides' tabs, with as much of the row as they are given.
func (a *App) hdsTabs(c *ui.Context, p *theme.Palette, r *App, side, waiting, almaUnread int) {
	group := ui.Row(c.Key("group")).Grow(1).Shrink(1).MinWidth(0).Padding(2).Radius(10).Label(i18n.T("herdr.toggle.label", "Sidebar"))
	track := a.hdsTrackOn()
	gw := group.LayoutBounds().W
	if gw > 0 {
		a.hds.togW = gw
	} else if a.hds.togW > 0 { // mounted this frame: as the last toggle was
		gw = a.hds.togW
	}
	inbox := 0
	if side != hdsSideInbox { // on show, its own list says what is in it
		inbox = r.ibxBadge()
	}
	segs := []hdsSegDef{ // hdsTabsOn counts them too
		{hdsSideInbox, "Inbox", i18n.T("inbox.title", "Inbox"), sbIInbox, inbox},
		{hdsSideAlma, "Alma", "Alma", nil, almaUnread},
		{hdsSideHerdr, "Herdr", "Herdr", nil, waiting},
		{hdsSideScreen, "Desktop", i18n.T("herdr.toggle.desktop", "Desktop"), hdsIMonitor, 0},
	}
	// Only this computer: Remote Desktop would show the screen in front of
	// you, so its tab waits for a second computer (Discord: Kayphoon). Kept
	// while it is the side shown.
	screenOn := side == hdsSideScreen || r.hdsHasOtherComputer()
	// hds_off.go: Use Alma only drops Herdr's tab, Herdr only Alma's.
	almaOn, herdrOn := a.hdsShownUse()
	shows := [hdsSides]bool{hdsSideInbox: r.ibxOn(), hdsSideAlma: almaOn, hdsSideHerdr: herdrOn, hdsSideScreen: screenOn}
	kept := segs[:0]
	for _, d := range segs {
		if shows[d.side] {
			kept = append(kept, d)
		}
	}
	segs = kept
	if track {
		group.Background(p.Foreground.Alpha(0.045)).InsetShadow(0, 0, 0, 1, p.Foreground.Alpha(0.04))
	}
	szTitleTip(c, p, group, a.hdsToggleTip()) // z6: title=, the system tooltip
	n := len(segs)
	pos := 0 // the shown side's place among the tabs
	for i, d := range segs {
		if d.side == side {
			pos = i
		}
	}
	thumbAt := r.hdsThumbAt(c, pos)
	// The tabs hug their words from the left edge, as the rows under them;
	// the capsule shares its width out among them.
	avail := gw - 4
	if gw <= 0 { // nothing measured yet
		avail = 1e4
	}
	fit := hdsTabsFit(segs, avail, track)
	rects := &a.hds.togRects
	group.Children(func() {
		// The segments sit over the thumb: absolute children paint
		// above the ones in flow, so they are a layer of their own
		// over a spacer that gives the group its height.
		ui.Box(c.Key("room")).FillWidth().Height(sbTouchTarget(22.75))
		tx, tW := hdsThumbSpan(rects, n, thumbAt)
		thumb := ui.Box(c.Key("thumb")).Absolute().Left(2).Top(2).Bottom(2).Width(tW).Radius(8)
		switch {
		case qq2006On(): // a raised page tab
			thumb.ForceRadius(3).LinearGradient(ui.LinearGradient{Angle: 180, From: w3Re(qqC.white), To: w3Re(ui.Hex("#e8f3ff"))}).
				BorderWidth(1, 1, 1, 1).BorderColor(w3Re(qqC.drawerBorder))
		case !track: // a soft fill, flat
			thumb.Background(hdsThumbFill(p))
		case p.Dark:
			thumb.Background(ui.RGBA(255, 255, 255, 0.09)).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.3)).
				InsetShadow(0, 0.5, 0, 0, ui.RGBA(255, 255, 255, 0.06))
		default:
			thumb.Background(p.Background).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.08)).
				Shadow(0, 0, 0, 0.5, ui.RGBA(0, 0, 0, 0.06))
		}
		if tW <= 0 { // the first frame, before the tabs are measured
			thumb.Opacity(0)
		}
		thumb.Translate(tx, 0)
		row := ui.Row(c.Key("segs")).Absolute().Left(2).Top(2).Right(2).Bottom(2)
		if !track && !touchMode() {
			// Closer together, the words still start on the rows' line.
			row.Gap(hdsSegGap).PaddingStart(hdsSegPad - fit.pad)
		}
		ox := row.LayoutBounds().X
		row.Children(func() {
			for i, d := range segs {
				if !track && hdsBadgeRoom(d.badge)+2 > 2*fit.pad+hdsSegGap+hdsBadgeOver(d.badge) {
					d.badge = hdsBadgeDot // no room to count this far
				}
				b := a.hdsSegment(c, p, side, d, fit.pad, fit.bare[i])
				switch {
				case touchMode():
					// Keep equal tap areas even with long translated labels.
					b.Grow(1).Shrink(1).Basis(0).PaddingX(2)
				case track && fit.even:
					b.Grow(1).Basis(0)
				case track:
					b.Grow(1)
				case n == 2:
					// Two tabs (no Desktop tab yet, or Herdr off) share the
					// row in halves, each from its left edge: hugging, they
					// left the room Desktop's tab had standing empty
					// (Discord: Alex).
					b.Grow(1).Basis(0).Justify(ui.Start)
				}
				lb := b.LayoutBounds()
				lb.X -= ox
				if lb.W > 0 && (rects[i].X != lb.X || rects[i].W != lb.W) { // not laid out yet: keep the last toggle's
					rects[i] = ui.Rect{X: lb.X, W: lb.W}
					c.Invalidate()
				}
			}
		})
	})
}

// hdsThumbFill is behind the tab shown, and the inbox's open row under it.
func hdsThumbFill(p *theme.Palette) ui.Color {
	if p.Dark {
		return ui.RGBA(255, 255, 255, 0.075)
	}
	return ui.RGBA(0, 0, 0, 0.055)
}

const (
	// hdsSegGap is the room between tabs that hug their words.
	hdsSegGap = 4
	// hdsSegPad is a tab's room either side of its word, hdsSegPadMin the
	// least of it before a word goes.
	hdsSegPad    = 9.5
	hdsSegPadMin = 6
)

// hdsSegDef is one tab of the toggle: a word, with nothing before it. Four
// pictures of four kinds stood there (an outline, two portraits, a monitor)
// and pushed the words together (the user: 「这一坨巨丑」). glyph stands in for
// the word where there is no room for it.
type hdsSegDef struct {
	side       int
	key, label string
	glyph      *ui.SVG
	badge      int
}

// wordW is about how wide the tab's word is: wide characters (CJK) count
// double.
func (d hdsSegDef) wordW() float32 {
	n := float32(0)
	for _, r := range d.label {
		if r > 0x2e80 {
			n += 12.5
		} else {
			n += 6.75
		}
	}
	return n
}

// hdsSegFit is how the tabs share the row.
type hdsSegFit struct {
	pad  float32        // either side of a word
	bare [hdsSides]bool // the tab's glyph in place of its word
	even bool           // every word fits an even part
}

// hdsTabsFit gives every tab its word while they can stand apart; short of
// that Desktop keeps just its monitor, then the inbox just its tray. In the
// capsule the parts are even while every word fits one.
func hdsTabsFit(segs []hdsSegDef, avail float32, track bool) (f hdsSegFit) {
	n := float32(len(segs))
	if !track {
		avail -= hdsSegGap * (n - 1)
	}
	for wordless := range 3 {
		sum, least := float32(0), float32(hdsSegPadMin)
		f.even = true
		for i, d := range segs {
			f.bare[i] = d.side == hdsSideScreen && wordless > 0 || d.side == hdsSideInbox && wordless > 1
			w := d.wordW()
			if f.bare[i] {
				w = hdsSegGlyph
			}
			if !track {
				w += hdsBadgeOver(d.badge)
			}
			sum += w
			f.even = f.even && w+2*hdsSegPadMin <= avail/n
			// A count to 99 stands in the room between two words: it never
			// moves them, and never touches the next one.
			least = min(max(least, (hdsBadgeRoom(d.badge)+4-hdsSegGap)/2), hdsSegPad)
		}
		if f.pad = (avail - sum) / (2 * n); !track {
			// The first word stays on its line (hdsTabs): what its padding
			// gives up stands before the tab.
			f.pad = (avail - sum - hdsSegPad) / (2*n - 1)
		}
		if f.pad >= least {
			break
		}
	}
	f.pad = min(max(f.pad, 3), hdsSegPad)
	return f
}

// hdsThumbSpan is the thumb's x and width at at (0 on the first of the n
// tabs to n-1 on the last), between the measured tabs on either side.
func hdsThumbSpan(rects *[hdsSides]ui.Rect, n int, at float32) (x, w float32) {
	if n < 2 {
		return rects[0].X, rects[0].W
	}
	at = min(max(at, 0), float32(n-1))
	i := int(at)
	if i >= n-1 {
		i = n - 2
	}
	t := at - float32(i)
	a, b := rects[i], rects[i+1]
	if a.W <= 0 || b.W <= 0 {
		return 0, 0
	}
	return a.X + (b.X-a.X)*t, a.W + (b.W-a.W)*t
}

// hdsSegment is one side's tab: its word, or where that has no room (bare)
// its glyph, with the word as the tooltip.
func (a *App) hdsSegment(c *ui.Context, p *theme.Palette, cur int, d hdsSegDef, pad float32, bare bool) ui.Element {
	side, badge := d.side, d.badge
	on := cur == side
	over := hdsBadgeOver(badge)
	if a.hdsTrackOn() {
		over = 0
	}
	b := ui.ButtonBase(c.Key(d.key)).Height(sbTouchTarget(22.75)).MinWidth(0).Shrink(0).Padding(0, pad+over, 0, pad).Justify(ui.Center).AlignItems(ui.Center).
		Radius(8).Label(d.label)
	if bare {
		szTitleTip(c, p, b, d.label) // z6: title=, the system tooltip
	}
	hovered := b.Hovered()
	if b.Clicked() && !on {
		r := a.rcRoot()
		hold := r.hdsSideHold()
		switch {
		case side == hdsSideHerdr && (r.hdsMergeHeld() || hold == hdsHoldAlma):
			r.hds.mergeStay = false // its chat is shown: the sidebar turns to Herdr's (hds_merge.go)
			r.hds.sideHold = hdsHoldNone
		case side == hdsSideAlma && hold == hdsHoldHerdr:
			r.hds.sideHold = hdsHoldNone // its chat is shown: the sidebar turns to Alma's
		case side == hdsSideScreen:
			r.hds.sideHold = hdsHoldNone
			r.navigate(r.hdsScreenPath())
		case side == hdsSideInbox:
			r.hds.sideHold = hdsHoldNone
			r.navigate(ibxRoute)
		default:
			r.hds.sideHold = hdsHoldNone
			r.navigate(r.hdsSidePath(side == hdsSideHerdr))
		}
	}
	sc := float32(1)
	if b.Pressed() {
		sc = .97
	}
	if sc = b.AnimateWith(hdsSegScaleKey{}, sc, 200*time.Millisecond, twDefault); sc != 1 {
		b.TransformOrigin(.5, .5).Scale(sc, sc)
	}
	fg := p.MutedForeground
	if on || hovered {
		fg = p.Foreground
	}
	fg = b.AnimateColor(fgKey{}, fg, ui.Animation{Duration: 200 * time.Millisecond, Ease: twDefault})
	b.Children(func() {
		if bare {
			ui.Icon(c, d.glyph).Size(hdsSegGlyph, hdsSegGlyph).Shrink(0).TextColor(fg)
		} else {
			ui.Text(c, d.label).FontSize(12.5).FontWeight(500).LetterSpacing(-0.0625).LineHeight(1.4).TextColor(fg).NoWrap()
		}
		// The count stands off the word's end in the tab's own padding and
		// takes no room: the tabs stay where they are when one comes or
		// goes, as on every switch (the side shown has none).
		bd := ui.Row(c.Key("badge"))
		shown := ui.Local(bd, hdsBadgeKey{}, func() int { return 0 })
		if badge != 0 {
			*shown = badge
		}
		v := float32(0)
		if badge != 0 {
			v = 1
		}
		v = bd.AnimateWith(hdsBadgeKey{}, v, 200*time.Millisecond, twDefault)
		if v <= 0 || *shown == 0 {
			return
		}
		bd.Width(0).Shrink(0).Height(13).AlignItems(ui.Center).Opacity(v)
		if *shown < 0 {
			// Up by the word's top: on its middle the dot read as one
			// between two words.
			bd.Children(func() {
				ui.Box(c).Size(hdsDotW, hdsDotW).Shrink(0).Margin(-9, 0, 0, 0).MarginStart(hdsBadgeIn).Radius(hdsDotW / 2).Background(p.MutedForeground)
			})
			return
		}
		nc := p.MutedForeground // a count is bare --muted figures (Magpie has no count chips)
		if w3On() {
			nc = p.Foreground.Alpha(0.8)
		}
		bd.Children(func() {
			ui.Text(c, hdsBadgeText(*shown)).FontSize(10).FontWeight(600).LineHeight(1.3).
				TextColor(nc).FontFeatures("tnum").NoWrap().Shrink(0).MarginStart(hdsBadgeIn)
		})
	})
	return b
}

const (
	hdsSegGlyph = 14
	hdsDotW     = 4.5
	hdsBadgeIn  = 3 // from the word to its count
)

func hdsBadgeText(n int) string {
	if n > 99 {
		return "99+"
	}
	return strconv.Itoa(n)
}

// hdsBadgeRoom is how far a count, or its dot, reaches past the word.
func hdsBadgeRoom(badge int) float32 {
	switch {
	case badge < 0:
		return hdsBadgeIn + hdsDotW
	case badge == 0:
		return 0
	}
	return hdsBadgeIn + 6.5*float32(len(hdsBadgeText(badge)))
}

// hdsBadgeOver is what a count needs past the most room there is between two
// words: three signs, no less.
func hdsBadgeOver(badge int) float32 {
	return max(0, hdsBadgeRoom(badge)+4-hdsSegGap-2*hdsSegPad)
}

// hdsToggleTip is the toggle's tooltip, with the keys Switch Sidebar is
// bound to in Settings → Keybindings, none when it is cleared.
func (a *App) hdsToggleTip() string {
	tip := i18n.T("herdr.toggle.shortcut", "Switch sidebar (⌘⇧A)")
	v, ok := a.palBinding("switchSidebar")
	if !ok {
		for _, keys := range []string{" (⌘⇧A)", "（⌘⇧A）", "(⌘⇧A)"} {
			tip = strings.Replace(tip, keys, "", 1)
		}
		return tip
	}
	return strings.Replace(tip, "⌘⇧A", kbLabel(v), 1)
}
