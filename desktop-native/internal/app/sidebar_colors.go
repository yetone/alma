package app

// Sidebar group colors, manual thread highlights, and live-state row accents.
// Stored locally in artPref so colors and highlights work immediately across
// all threads and groups without requiring backend schema changes.

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type sbPressScaleKey struct{}

// sbTactilePress gives sidebar rows, folder headers, and filter chips a crisp
// 90ms tactile press scale (1.0 -> 0.985) with zero transform overhead at rest.
func sbTactilePress(el ui.Element) {
	target := float32(1)
	if el.Pressed() {
		target = 0.985
	}
	sc := el.AnimateWith(sbPressScaleKey{}, target, 90*time.Millisecond, twEaseOut)
	if sc < 0.999 {
		el.TransformOrigin(0.5, 0.5).Scale(sc, sc)
	}
}

// sbPulseAlpha returns a smooth breathing sine wave in [minA, maxA] and
// requests the next animation frame.
func sbPulseAlpha(c *ui.Context, minA, maxA float32, period time.Duration) float32 {
	if period <= 0 {
		return maxA
	}
	phase := float64(c.Now().UnixNano()%int64(period)) / float64(period)
	t := float32(0.5 - 0.5*math.Cos(2*math.Pi*phase))
	c.AnimationFrame()
	return minA + (maxA-minA)*t
}

// sbDrawAccentBar renders the colored left accent bar on a sidebar row,
// adding a gentle breathing glow when the thread is live (waiting/busy).
func sbDrawAccentBar(c *ui.Context, barCol ui.Color, hasBar, pulsing bool, insetY float32) {
	if !hasBar {
		return
	}
	bar := ui.Box(c.Key("hl-bar")).Absolute().Left(2).Top(insetY).Bottom(insetY).Width(2.5).Radius(1.25).Background(barCol)
	if pulsing {
		pulse := sbPulseAlpha(c, 0.45, 1.0, 1400*time.Millisecond)
		bar.Opacity(pulse).Shadow(0, 0, 6, 0, barCol.Alpha(0.38*pulse))
	}
}

const (
	sbGroupColorsPref      = "alma.sidebar.groupColors"
	sbThreadHighlightsPref = "alma.sidebar.threadHighlights"
)

type sbColorOpt struct {
	ID    string
	Label string
	Hex   string
}

var sbColorPalette = []sbColorOpt{
	{ID: "blue", Label: "Blue", Hex: "#3B82F6"},
	{ID: "emerald", Label: "Emerald", Hex: "#10B981"},
	{ID: "amber", Label: "Amber", Hex: "#F59E0B"},
	{ID: "rose", Label: "Rose", Hex: "#F43F5E"},
	{ID: "violet", Label: "Violet", Hex: "#8B5CF6"},
	{ID: "cyan", Label: "Cyan", Hex: "#06B6D4"},
	{ID: "slate", Label: "Slate", Hex: "#64748B"},
}

func sbColorByID(id string) (ui.Color, bool) {
	for _, opt := range sbColorPalette {
		if opt.ID == id {
			return ui.Hex(opt.Hex), true
		}
	}
	return ui.Color{}, false
}

func (a *App) sbGroupColorsMap() map[string]string {
	s := &a.sb
	if s.groupColors != nil {
		return s.groupColors
	}
	m := map[string]string{}
	_ = artPrefGet(sbGroupColorsPref, &m)
	s.groupColors = m
	return m
}

func (a *App) sbGroupColor(groupID string) (string, ui.Color, bool) {
	if groupID == "" {
		return "", ui.Color{}, false
	}
	id := a.sbGroupColorsMap()[groupID]
	if id == "" {
		return "", ui.Color{}, false
	}
	col, ok := sbColorByID(id)
	return id, col, ok
}

func (a *App) sbSetGroupColor(groupID, colorID string) {
	if groupID == "" {
		return
	}
	m := a.sbGroupColorsMap()
	if colorID == "" {
		delete(m, groupID)
	} else if _, ok := sbColorByID(colorID); ok {
		m[groupID] = colorID
	}
	artPrefSet(sbGroupColorsPref, m)
	a.sb.ver++
	a.sb.proj.rev++
	a.sb.gtdRev++
}

func (a *App) sbThreadHighlightsMap() map[string]string {
	s := &a.sb
	if s.threadHighlights != nil {
		return s.threadHighlights
	}
	m := map[string]string{}
	_ = artPrefGet(sbThreadHighlightsPref, &m)
	s.threadHighlights = m
	return m
}

func (a *App) sbThreadHighlight(threadID string) (string, ui.Color, bool) {
	if threadID == "" {
		return "", ui.Color{}, false
	}
	id := a.sbThreadHighlightsMap()[threadID]
	if id == "" {
		return "", ui.Color{}, false
	}
	col, ok := sbColorByID(id)
	return id, col, ok
}

func (a *App) sbSetThreadHighlight(ids []string, colorID string) {
	m := a.sbThreadHighlightsMap()
	for _, tid := range ids {
		if tid == "" {
			continue
		}
		if colorID == "" {
			delete(m, tid)
		} else if _, ok := sbColorByID(colorID); ok {
			m[tid] = colorID
		}
	}
	artPrefSet(sbThreadHighlightsPref, m)
	a.sb.ver++
	a.sb.proj.rev++
	a.sb.gtdRev++
}

func (a *App) sbAnyHighlighted(ids []string) bool {
	m := a.sbThreadHighlightsMap()
	for _, tid := range ids {
		if m[tid] != "" {
			return true
		}
	}
	return false
}

// sbRowAccent computes the left accent bar and subtle background tint for a
// sidebar thread row, combining manual highlights, live states (waiting for
// approval, generating, unread), and parent group color.
func (a *App) sbRowAccent(p *theme.Palette, t *api.Thread, waiting, busy, unread bool) (bar ui.Color, bg ui.Color, hasBar bool, hasBg bool) {
	if t == nil {
		return ui.Color{}, ui.Color{}, false, false
	}
	tintA := float32(0.14)
	if p.Dark {
		tintA = 0.20
	}
	if _, col, ok := a.sbThreadHighlight(t.ID); ok {
		return col, col.Alpha(tintA), true, true
	}
	if waiting {
		amber := ui.Hex("#F59E0B")
		return amber, amber.Alpha(tintA * 0.8), true, true
	}
	if busy {
		return p.Primary, p.Primary.Alpha(tintA * 0.55), true, true
	}
	if unread {
		return a.ux26DotColor(p, t.ID), ui.Color{}, true, false
	}
	if g := sbGroupOf(t); g != nil {
		if _, col, ok := a.sbGroupColor(g.ID); ok {
			return col.Alpha(0.75), ui.Color{}, true, false
		}
	}
	return ui.Color{}, ui.Color{}, false, false
}

// sbColorDotRow renders a compact horizontal row of color swatches + clear button.
func sbColorDotRow(c *ui.Context, p *theme.Palette, key, current string, onPick func(string)) {
	ui.Row(c.Key(key)).Gap(6).AlignItems(ui.Center).Children(func() {
		for _, opt := range sbColorPalette {
			opt := opt
			col := ui.Hex(opt.Hex)
			selected := current == opt.ID
			btn := ui.ButtonBase(c.Key("sw-"+opt.ID)).Size(18, 18).Radius(9).Shrink(0).
				AlignItems(ui.Center).Justify(ui.Center).Label(opt.Label)
			if selected {
				btn.Background(col.Alpha(0.22)).Border(1.5, col)
			} else if btn.Hovered() {
				btn.Background(col.Alpha(0.14))
			}
			btn.Children(func() {
				dotSz := float32(10)
				if selected {
					dotSz = 9
				}
				ui.Box(c.Key("d")).Size(dotSz, dotSz).Radius(dotSz / 2).Background(col)
			})
			if btn.Clicked() {
				onPick(opt.ID)
			}
		}
		if current != "" {
			clr := ui.ButtonBase(c.Key("sw-clear")).Size(18, 18).Radius(9).Shrink(0).
				AlignItems(ui.Center).Justify(ui.Center).Label(i18n.T("common.clear", "Clear"))
			fg := p.MutedForeground
			if clr.Hovered() {
				fg = p.Foreground
				clr.Background(p.Foreground.Alpha(0.08))
			}
			clr.Children(func() {
				ui.Text(c, "×").FontSize(11).LineHeight(1).TextColor(fg).SingleLine()
			})
			if clr.Clicked() {
				onPick("")
			}
		}
	})
}

// sbHighlightSubMenuItems renders the "Highlight ›" submenu for one or more threads.
func (a *App) sbHighlightSubMenuItems(c *ui.Context, p *theme.Palette, ids []string, fs func(ui.Element) ui.Element, close func()) {
	cur := ""
	if len(ids) == 1 {
		cur, _, _ = a.sbThreadHighlight(ids[0])
	}
	check := func() {
		ui.Icon(c, sbICircleCheck).Size(12, 12).TextColor(p.Primary).Shrink(0).MarginStart(6.5)
	}
	for _, opt := range sbColorPalette {
		opt := opt
		col := ui.Hex(opt.Hex)
		on := cur != "" && cur == opt.ID
		b := ui.ButtonBase(c.Key("hl-"+opt.ID)).MinHeight(26).Radius(radiusSm).Padding(4.875, sbMenuItemPadX).
			Gap(sbMenuItemGap).AlignItems(ui.Center).Label(opt.Label).Margin(0, 0, 1.625, 0).FocusRing(false)
		if b.Hovered() || b.FocusVisible() {
			b.Background(p.Muted)
		}
		b.Children(func() {
			ui.Box(c.Key("dot")).Size(10, 10).Radius(5).Background(col).Shrink(0)
			ui.Text(c, opt.Label).Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start).
				FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).SingleLine()
			if on {
				check()
			}
		})
		if fs(b).Clicked() {
			a.sbSetThreadHighlight(ids, opt.ID)
			close()
		}
	}
	if a.sbAnyHighlighted(ids) {
		menuSeparator(c, p)
		if fs(sbMenuItem(c, p, "hl-clear", luX, p.MutedForeground, i18n.T("sidebar.highlight.clear", "Clear highlight"), p.Foreground, nil)).Margin(0).Clicked() {
			a.sbSetThreadHighlight(ids, "")
			close()
		}
	}
}
