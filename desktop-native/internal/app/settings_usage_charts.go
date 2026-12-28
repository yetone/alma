package app

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The Usage section's charts: react-activity-calendar's heatmap,
// SimpleAreaChart, SimpleDonutChart and SimpleBarChart, with
// react-tooltip's tips over the first two.

// ---- react-tooltip ----

// usSTip is a react-tooltip: dark #222 at 0.9, white 90% text, padding
// 8px 16px, 3px corners, an 8px arrow, 10px above its anchor, fading in
// 0.15s ease-out and out 0.15s ease-in.
type usSTip struct {
	pres   presence
	open   bool
	text   string
	anchor ui.Rect
}

// show points the tip at r (window DIPs) with text, as the pointer is
// over an anchor this frame.
func (t *usSTip) show(r ui.Rect, text string) {
	t.open, t.anchor, t.text = true, r, text
}

// draw builds the tip while it shows; open is reset for the next frame.
func (t *usSTip) draw(c *ui.Context, key string) {
	open := t.open
	t.open = false
	if !t.pres.shown(open) {
		return
	}
	const fs = 11.7 // font-size 90% of 13px
	tw, _ := c.MeasureText(0, ui.Span{Text: t.text, Size: fs})
	w, h := tw+32, float32(16.38+16)
	ww, _ := c.Size()
	cx := t.anchor.X + t.anchor.W/2
	x := min(max(cx-w/2, 5), ww-5-w)
	y := t.anchor.Y - 10 - h
	below := y < 5
	if below {
		y = t.anchor.Y + t.anchor.H + 10
	}
	bg := ui.Hex("#222222")
	ui.Overlay(c, func() {
		panel := ui.Box(c.Key(key)).Absolute().Left(x).Top(y).Size(w, h).PassThrough()
		ease := ui.CubicBezier(0, 0, .58, 1) // ease-out
		if !open {
			ease = ui.CubicBezier(.42, 0, 1, 1) // ease-in
		}
		v := t.pres.progress(panel, open, 150*time.Millisecond, ease)
		panel.Opacity(0.9 * v).Children(func() {
			ax := min(max(cx-x-4, 3), w-11)
			// Only the half outside the panel: opacity is per element, so
			// an overlapping half would darken the panel.
			clip := ui.Box(c).Absolute().Left(ax-2).Size(12, 6).Clip()
			ay := float32(-4)
			if below {
				clip.Top(-6)
				ay = 2
			} else {
				clip.Top(h)
			}
			clip.Children(func() {
				ui.Box(c).Absolute().Left(2).Top(ay).Size(8, 8).Background(bg).Rotate(45)
			})
			ui.Box(c).Absolute().Left(0).Top(0).Size(w, h).Radius(3).Background(bg).Padding(sgStep8, sgStep16).Children(func() {
				ui.Text(c, t.text).FontSize(fs).LineHeight(czDenLH()).TextColor(ui.Hex("#ffffff")).MaxLines(1)
			})
		})
	})
}

// ---- Activity heatmap ----

const (
	usSBlock      = 12
	usSBlockStep  = 16 // blockSize + blockMargin
	usSLabelH     = 22 // fontSize 14 + LABEL_MARGIN 8
	usSCalFont    = 14
	usSCalFooterH = 19.6
	// usSHeatBarH is the overlay scroll bar's track (ScrollbarWidth 4 +
	// 6), kept clear under the calendar's days.
	usSHeatBarH = 10
)

var (
	usSHeatLight = []ui.Color{ui.Hex("#ebedf0"), ui.Hex("#b2d3b7"), ui.Hex("#89af8e"), ui.Hex("#729476"), ui.Hex("#48664e")}
	usSHeatDark  = []ui.Color{ui.Hex("#161b22"), ui.Hex("#0e4429"), ui.Hex("#44644b"), ui.Hex("#749776"), ui.Hex("#92b994")}
	usSMonths    = []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
)

// usSWeeks is groupByWeeks: the days, holes filled with zero days, in
// Sunday-first columns, the first padded before its first day.
func usSWeeks(data []api.UsageActivity) [][]*api.UsageActivity {
	if len(data) == 0 {
		return nil
	}
	byDate := map[string]*api.UsageActivity{}
	for i := range data {
		byDate[data[i].Date] = &data[i]
	}
	first, err1 := time.Parse("2006-01-02", data[0].Date)
	last, err2 := time.Parse("2006-01-02", data[len(data)-1].Date)
	if err1 != nil || err2 != nil || last.Before(first) {
		return nil
	}
	var days []*api.UsageActivity
	for i := 0; i < int(first.Weekday()); i++ {
		days = append(days, nil)
	}
	for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
		k := d.Format("2006-01-02")
		if a := byDate[k]; a != nil {
			days = append(days, a)
		} else {
			days = append(days, &api.UsageActivity{Date: k})
		}
	}
	var weeks [][]*api.UsageActivity
	for i := 0; i < len(days); i += 7 {
		weeks = append(weeks, days[i:min(i+7, len(days))])
	}
	return weeks
}

type usSMonthLabel struct {
	week  int
	label string
}

// usSMonthLabels is getMonthLabels: a label where a week's first day
// starts a month, the first and last dropped with under three weeks.
func usSMonthLabels(weeks [][]*api.UsageActivity) []usSMonthLabel {
	var out []usSMonthLabel
	for i, w := range weeks {
		for _, d := range w {
			if d == nil {
				continue
			}
			t, err := time.Parse("2006-01-02", d.Date)
			if err != nil {
				break
			}
			m := usSMonths[t.Month()-1]
			if len(out) == 0 || out[len(out)-1].label != m {
				out = append(out, usSMonthLabel{i, m})
			}
			break
		}
	}
	var kept []usSMonthLabel
	for i, l := range out {
		switch {
		case i == 0:
			if len(out) > 1 && out[1].week-l.week >= 3 {
				kept = append(kept, l)
			}
		case i == len(out)-1:
			if len(weeks)-l.week >= 3 {
				kept = append(kept, l)
			}
		default:
			kept = append(kept, l)
		}
	}
	return kept
}

// usSHeatmap is ActivityHeatmapContainer: overflow-x-auto py-2 around the
// calendar, scrolled to its end as data comes, a tooltip on each day.
func (a *App) usSHeatmap(c *ui.Context, p *theme.Palette, st *usSState, data []api.UsageActivity) {
	weeks := usSWeeks(data)
	if len(weeks) == 0 {
		return
	}
	colors, stroke := usSHeatLight, ui.RGBA(0, 0, 0, 0.08)
	if p.Dark {
		colors, stroke = usSHeatDark, ui.RGBA(255, 255, 255, 0.04)
	}
	svgW := float32(len(weeks)*usSBlockStep - 4)
	svgH := float32(usSLabelH + 7*usSBlockStep - 4)
	var total float64
	for _, d := range data {
		total += d.Count
	}
	tokens := strings.ToLower(i18n.T("settings.usage.tokens", "Tokens"))
	if st.heatPin {
		if st.heat.MaxX > 0 {
			st.heat.X = float32(math.Floor(float64(st.heat.MaxX)))
			st.heatPin = false
		} else {
			st.heat.X = math.MaxFloat32
		}
	}
	block := func(k any, col ui.Color) ui.Element {
		// The SVG rect's 1px stroke straddles its edge: half of it
		// outside the 12px square.
		return ui.Box(c.Key(k)).Size(usSBlock+1, usSBlock+1).Radius(2.5).Background(col).Border(1, stroke)
	}
	// Only the calendar scrolls. Its scroll bar floats over the bottom of
	// what it scrolls, so a strip as tall as the bar's track is kept under
	// the days, and the footer sits outside, as wide as the window lets
	// it: with the footer inside, a narrow window drew the bar across the
	// total and the legend, and scrolled them off with the grid.
	ui.Column(c).Padding(sgStep6, 0).Children(func() {
		ui.ScrollHorizontal(c.Key("heat")).TrackScroll(&st.heat).Children(func() {
			ui.Column(c).Width(svgW).Shrink(0).Children(func() {
				// The calendar's scroll container: paddingTop for the
				// hanging month labels, then the SVG.
				ui.Box(c).Padding(sgStep2, 0, usSHeatBarH, 0).Children(func() {
					ui.Box(c).Size(svgW, svgH).Children(func() {
						for _, l := range usSMonthLabels(weeks) {
							ui.Text(c.Key("m"+l.label), l.label).Absolute().Left(float32(l.week * usSBlockStep)).Top(-1.5).
								FontSize(usSCalFont).LineHeight(1).TextColor(p.Foreground).MaxLines(1)
						}
						for wi, w := range weeks {
							for di, d := range w {
								if d == nil {
									continue
								}
								lvl := min(max(d.Level, 0), 4)
								b := block(d.Date, colors[lvl]).Absolute().
									Left(float32(wi*usSBlockStep) - 0.5).Top(float32(usSLabelH+di*usSBlockStep) - 0.5)
								if b.Hovered() {
									r := b.Bounds()
									r.X, r.Y, r.W, r.H = r.X+0.5, r.Y+0.5, r.W-1, r.H-1
									st.heatTip.show(r, fmt.Sprintf("%s: %s %s", d.Date, usSFormatNumber(d.Count), tokens))
								}
							}
						}
					})
				})
			})
		})
		// Footer: the total on the left, the legend on the right.
		ui.Row(c).FillWidth().MaxWidth(svgW).Height(usSCalFooterH).
			AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(sgStep8).Children(func() {
			ui.Text(c, usSLocale(total)+" "+i18n.T("settings.usage.tokensInPeriod", "tokens in the past year")).
				FontSize(usSCalFont).LineHeight(czDenLH()).TextColor(p.Foreground).MaxLines(1).Shrink(1).MinWidth(0)
			ui.Row(c).Gap(sgStep2).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, i18n.T("nativeUi.usage.less", "Less")).FontSize(usSCalFont).LineHeight(czDenLH()).TextColor(p.Foreground).Margin(0, sgStep6, 0, 0)
				for i, col := range colors {
					ui.Box(c.Key(i)).Size(usSBlock, usSBlock).Children(func() {
						block("s", col).Margin(-sgHalf, 0, 0, -sgHalf)
					})
				}
				ui.Text(c, i18n.T("nativeUi.usage.more", "More")).FontSize(usSCalFont).LineHeight(czDenLH()).TextColor(p.Foreground).Margin(0, 0, 0, sgStep6)
			})
		})
	})
	st.heatTip.draw(c, "heat-tip")
}

// ---- SimpleAreaChart ----

// usSAreaChart is SimpleAreaChart: one flex-1 bar a day, gap-px, 200 tall
// at the most expensive day, bg-blue-500/20 (hover /40) with a 2px
// blue-500 line along its bottom, and a tooltip of the day's cost.
func (a *App) usSAreaChart(c *ui.Context, p *theme.Palette, st *usSState, data []api.UsageByDate) {
	maxCost := 0.001
	for _, d := range data {
		maxCost = max(maxCost, d.Cost)
	}
	ui.Row(c.Key("area")).Height(200).Gap(sgBarGap).AlignItems(ui.End).Children(func() {
		for _, d := range data {
			h := float32(d.Cost / maxCost * 200)
			bar := ui.Box(c.Key(d.Date)).Grow(1).Basis(0).MinWidth(0).Height(h)
			var line ui.Element
			bar.Children(func() {
				line = ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Height(2).Background(usSBlue500)
			})
			hot := bar.Hovered() || line.Hovered()
			bg := usSBlue500.Alpha(0.2)
			if hot {
				bg = usSBlue500.Alpha(0.4)
			}
			bar.Background(bg).Transition(colorFade(hoverDuration))
			if hot {
				st.chartTip.show(bar.Bounds(), d.Date+": "+usSFormatCost(d.Cost))
			}
		}
	})
	st.chartTip.draw(c, "chart-tip")
}

// ---- SimpleDonutChart / SimpleBarChart ----

type usSBar struct {
	name   string
	value  float64
	status string
}

func usSMaxCost(bars []usSBar) float64 {
	m := 0.0
	for _, b := range bars {
		m = max(m, b.value)
	}
	return m
}

var usSDonutColors = []ui.Color{ui.Hex("#728aaf"), ui.Hex("#7aa9b6"), ui.Hex("#757ca7"), ui.Hex("#857daa"), ui.Hex("#a986ae")}

// usSDonut is SimpleDonutChart: a w-32 conic-gradient disc over its
// wrapping legend, nothing while every cost is 0.
func usSDonut(c *ui.Context, p *theme.Palette, data []usSBar) {
	total := 0.0
	for _, d := range data {
		total += d.value
	}
	if total == 0 {
		return
	}
	var stops []ui.GradientStop
	cum := 0.0
	for i, d := range data {
		col := usSDonutColors[i%len(usSDonutColors)]
		start := cum
		cum += d.value / total
		stops = append(stops, ui.GradientStop{Color: col, At: float32(start)}, ui.GradientStop{Color: col, At: float32(cum)})
	}
	ui.Column(c).AlignItems(ui.Center).Gap(sgStep12).Children(func() {
		ui.Box(c).Size(104, 104).Shrink(0).Radius(52).ConicGradient(ui.ConicGradient{Stops: stops})
		ui.Row(c).Wrap().GapX(sgStep12).GapY(sgStep4).Justify(ui.Center).Children(func() {
			for i, d := range data {
				ui.Row(c.Key(i)).Gap(sgStep4).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(8.125, 8.125).Shrink(0).Radius(radiusSm).Background(usSDonutColors[i%len(usSDonutColors)])
					ui.Text(c, d.name).MaxWidth(100).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
					ui.Text(c, fmt.Sprintf("(%.1f%%)", d.value/total*100)).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
				})
			}
		})
	})
}

var usSBarColors = []ui.Color{usSBlue500, usSCyan500, usSIndigo500, usSViolet500, usSFuchsia500}

// usSBars is SimpleBarChart: space-y-3 rows of the name and its
// CostValue over a rounded h-2 bg-muted track filled to value/max.
func (a *App) usSBars(c *ui.Context, p *theme.Palette, st *usSState, id string, data []usSBar, maxV float64) {
	ui.Column(c).Gap(sgStep10).Children(func() {
		for i, d := range data {
			ui.Column(c.Key(i)).Gap(sgStep4).Children(func() {
				ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Start).Children(func() {
					ui.Text(c, d.name).MaxWidth(200).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
					a.usSCostValue(c, p, st, fmt.Sprintf("%s-%d", id, i), d.value, d.status)
				})
				frac := float32(0)
				if maxV > 0 {
					frac = float32(d.value / maxV)
				}
				ui.Box(c).Height(6.5).Radius(3.25).Clip().Background(p.Muted).Children(func() {
					if frac > 0 {
						ui.Box(c).Height(6.5).WidthPercent(frac * 100).Radius(3.25).Background(usSBarColors[i%len(usSBarColors)])
					}
				})
			})
		}
	})
}
