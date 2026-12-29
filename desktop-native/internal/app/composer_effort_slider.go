package app

// The model picker's effort slider: the chosen model's reasoning levels
// under its list, on a track whose filled part is a field of small square
// dots that drift from the thumb to the left edge and flicker, in the
// level's color and livelier the higher the level.
//
// The field (its density, flicker and flow) is ported from DeepSeek
// Harness's effort_slider.rs (MIT, see THIRD_PARTY_NOTICES.md).

import (
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cmpEffTrackH  = 30
	cmpEffThumbW  = 34
	cmpEffThumbH  = 24
	cmpEffInset   = (cmpEffTrackH - cmpEffThumbH) / 2
	cmpEffEdge    = cmpEffInset + cmpEffThumbW/2 // from the track's end to the first and last stop
	cmpEffLabelH  = 20
	cmpEffLabelW  = 2 * cmpEffEdge // so the end stops' names center on them too
	cmpEffPadX    = 13
	cmpEffFooterH = 1 + 9.75 + 17.5 + 3.25 + cmpEffLabelH + cmpEffTrackH + 11.375

	cmpEffDot    = 2.5
	cmpEffPitch  = 3.5
	cmpEffFlow   = 24  // px a second at the lowest level
	cmpEffSettle = 22  // how fast the thumb and the color settle, a second
	cmpEffFPS    = 30  // the field's drift
	cmpEffHalos  = 48  // the most flaring dots that glow in a frame
	cmpEffMaxDT  = .05 // a frame after a pause moves no more than this
)

// cmpEffortSlide is the slider's state while the picker is open.
type cmpEffortSlide struct {
	key  string        // the composer it is for
	m    *api.CmpModel // the model it sets, nil without a slider
	from string        // the level as the picker opened (cmpEffortAside)

	held bool    // the pointer has the thumb: the level is taken on release
	v    float64 // the level under it, an index into the levels

	ready     bool // the rest was set from the level shown first
	last      time.Time
	pos       float32 // the thumb, 0..1 of its travel
	color     ui.Color
	intensity float32
	flow      float64 // px drifted and flicker phase so far, so a change of speed never jumps
	blink     float64
	surge     float32 // 1 right after a change of level, then fades
	level     string
}

// cmpEffTone is a level's color, in Alma's softened hues, and how lively
// its field is, 0..1.
func cmpEffTone(level string, dark bool) (ui.Color, float32) {
	pick := func(d, l string) ui.Color {
		if dark {
			return ui.Hex(d)
		}
		return ui.Hex(l)
	}
	switch level {
	case "off":
		return pick("#8a8a8a", "#9a9a9a"), 0
	case "low":
		return pick("#a3a8ad", "#84898e"), .35
	case "medium":
		return pick("#dcb45c", "#c6922b"), .55
	case "high":
		return pick("#df8f57", "#cf7436"), .72
	case "xhigh":
		return pick("#dc6b60", "#c94f44"), .87
	case "max":
		return pick("#6ea3dc", "#3f7fc4"), 1
	case "ultra":
		return pick("#a48be0", "#7d60c9"), 1
	case "persistent":
		return pick("#62c2b3", "#2f9c8b"), 1
	}
	return pick("#a3a8ad", "#84898e"), .35
}

// step moves the state on to now, toward the thumb at to and level's look.
// With still it is there at once. It says whether it is still settling.
func (s *cmpEffortSlide) step(now time.Time, to float32, level string, dark, still bool) bool {
	color, intensity := cmpEffTone(level, dark)
	dt := float32(min(now.Sub(s.last).Seconds(), cmpEffMaxDT))
	s.last = now
	if !s.ready || still {
		s.ready, s.pos, s.color, s.intensity, s.surge, s.level = true, to, color, intensity, 0, level
		return false
	}
	if level != s.level {
		if level != "off" {
			s.surge = 1
		}
		s.level = level
	}
	k := 1 - float32(math.Exp(-float64(dt)*cmpEffSettle))
	if s.held {
		s.pos = to
	} else {
		s.pos += (to - s.pos) * k
	}
	s.color = s.color.Mix(color, k)
	s.intensity += (intensity - s.intensity) * k
	s.surge *= float32(math.Exp(-float64(dt) * 3.2))
	boost := 1 + 1.5*float64(s.surge)
	s.flow += float64(dt) * cmpEffFlow * (1 + 3*float64(s.intensity)) * boost
	s.blink += float64(dt) * (.7 + 2.6*float64(s.intensity)) * boost
	if abs32f(to-s.pos) < .001 && abs32f(intensity-s.intensity) < .005 && s.surge < .02 {
		s.pos, s.color, s.intensity, s.surge = to, color, intensity, 0
		return false
	}
	return true
}

// cmpEffNoise is a cell's own number, 0..1, the same every time.
func cmpEffNoise(x, y int, salt uint32) float32 {
	h := uint32(int32(x))*0x9E3779B1 ^ uint32(int32(y))*0x85EBCA77 ^ salt*0xC2B2AE3D
	h ^= h >> 15
	h *= 0x2C1B3C6D
	h ^= h >> 12
	return float32(h&0xFFFF) / 65535
}

// cmpEffFlare is a short bright flare once a cycle: 0 most of the time.
func cmpEffFlare(phase float64) float32 {
	x := 1 - math.Abs(phase-math.Floor(phase)-.5)*2
	return float32(math.Pow(x, 6))
}

// cmpEffTravel is the thumb's center on a track w wide, pos of the way.
func cmpEffTravel(w, pos float32) float32 { return cmpEffEdge + pos*max(w-2*cmpEffEdge, 1) }

// paint draws the track, the dots up to the thumb and the thumb in r.
func (s *cmpEffortSlide) paint(pt *ui.Painter, r ui.Rect, p *theme.Palette) {
	const radius = cmpEffTrackH / 2
	pt.Fill(r, p.Foreground.Alpha(.06), radius)
	cx := cmpEffTravel(r.W, s.pos)
	pt.Clip(r, radius, func() {
		if s.pos > .005 {
			s.field(pt, r, cx, p.Dark)
		}
	})
	pt.Stroke(r, p.Foreground.Alpha(.08), radius, 1)

	th := ui.Rect{X: r.X + cx - cmpEffThumbW/2, Y: r.Y + cmpEffInset, W: cmpEffThumbW, H: cmpEffThumbH}
	face := ui.Hex("#ffffff")
	if p.Dark {
		face = ui.Hex("#dcdcdc")
	}
	pt.Shadow(th, cmpEffThumbH/2, 0, 1, 4, 0, ui.RGBA(0, 0, 0, .28))
	pt.Fill(th, face, cmpEffThumbH/2)
	pt.FillCircle(r.X+cx, r.Y+r.H/2, 2.75, s.color)
}

// field draws the dots from the track's left edge to the thumb's center,
// sparse and dim at the edge, dense and bright by the thumb. Cells and
// dots are whole device pixels, so every dot is as large as the next.
func (s *cmpEffortSlide) field(pt *ui.Painter, r ui.Rect, end float32, dark bool) {
	lively := min(s.intensity+.5*s.surge, 1.3)
	none := s.color.Alpha(0)
	// The wash ends in a round cap about the thumb.
	pt.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: end + cmpEffThumbW/2 + cmpEffInset, H: r.H},
		ui.LinearGradient{From: none, To: s.color.Alpha(.1 + .16*min(lively, 1)), Angle: 90}, r.H/2)

	scale := pt.Scale()
	px := func(v float32) float32 { return float32(math.Round(float64(v*scale))) / scale }
	dot, pitch := max(px(cmpEffDot), 1/scale), px(cmpEffPitch)
	if pitch <= dot {
		pitch = dot + 1/scale
	}
	rows := int((r.H - 4) / pitch)
	top := px((r.H - float32(rows)*pitch + pitch - dot) / 2)
	drift := math.Floor(s.flow / float64(pitch))
	shift := px(float32(s.flow - drift*float64(pitch)))
	halos := 0
	white := ui.Hex("#ffffff")
	for c := 1; ; c++ {
		x := float32(c)*pitch - shift
		if x+dot > end {
			break
		}
		if x < 3 {
			continue
		}
		d := x / end
		visible := .48 + .52*float32(math.Pow(float64(d), 1.3))
		edge := max(0, min((d-.82)/.18, 1))
		// The dots move left; the drift keeps each one's own numbers.
		id := c + int(drift)
		for row := range rows {
			if cmpEffNoise(id, row, 7) > visible {
				continue
			}
			flare := cmpEffFlare(s.blink*float64(.6+.8*cmpEffNoise(id, row, 11)) + float64(cmpEffNoise(id, row, 13)))
			lit := (.26 + .6*d + .25*edge) * (.6 + .4*cmpEffNoise(id, row, 17))
			lit = min(lit+flare*(.35+.65*lively)*(.4+.6*d), 1)
			cell := ui.Rect{X: r.X + x, Y: r.Y + top + float32(row)*pitch, W: dot, H: dot}
			if glow := flare * lively * d; glow > .3 && halos < cmpEffHalos {
				halos++
				pt.Shadow(cell, .8, 0, 0, 2+4*glow, .5, s.color.Alpha(min(glow*.6, .6)))
			}
			col := s.color
			if dark { // on a light track a whiter dot would fade, not flare
				col = col.Mix(white, min(flare*.45*lively, .7))
			}
			pt.Fill(cell, col.Alpha(lit), .8)
		}
	}
}

// cmpEffortFooter is the picker's foot: the levels of m, the model in use,
// on a slider. A drag takes the level on release, so the thread is written
// once and not at every stop on the way.
func (a *App) cmpEffortFooter(c *ui.Context, p *theme.Palette, key string, m *api.CmpModel) {
	opts := cmpEffortStops(m)
	cur := max(slices.Index(opts, a.cmpEffort(key, m)), 0)
	last := len(opts) - 1
	s := &a.cmp.effortSl
	v := float64(cur)
	if s.held {
		v = min(s.v, float64(last))
	}
	label := i18n.T("reasoning.button", "Reasoning")
	ui.Column(c).Shrink(0).Padding(9.75, cmpEffPadX, 11.375, cmpEffPadX).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		head := ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(0, 0, 3.25, 0)
		edge := float32(cmpEffEdge)
		if w3On() {
			edge = 5.5 // half the retro thumb (z6r_slider.go)
		}
		sl := ui.SliderBase(c.Key("effort-slider"), &v, 0, float64(last)).Step(1).Label(label).
			PaddingX(edge).Height(cmpEffLabelH + cmpEffTrackH).FillWidth()
		at := max(0, min(int(math.Round(v)), last))
		level := opts[at]
		to := float32(at) / float32(last)
		w := sl.Bounds().W
		if sl.Pressed() {
			s.held, s.v = true, float64(at)
			// The thumb is under the pointer until it is let go.
			if x, _, _ := sl.PointerPosition(); w > 2*edge {
				to = max(0, min((x-edge)/(w-2*edge), 1))
			}
		} else if s.held || at != cur {
			if s.held {
				a.cmp.modelRefocus = true // typing goes to the search field again
				c.AnimationFrame()
			}
			s.held = false
			if at != cur {
				a.cmpSetEffort(key, level)
			}
		}
		head.Children(func() {
			ui.Text(c, label).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, i18n.T("reasoning.effortDesc."+level, "")).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
				TextAlign(ui.End).MaxLines(1).Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
		})
		still := c.Preferences().ReduceMotion
		sl.Draw(func(pt *ui.Painter, r ui.Rect) {
			track := ui.Rect{X: r.X, Y: r.Y + cmpEffLabelH, W: r.W, H: cmpEffTrackH}
			if w3On() {
				z6rSliderTrack(pt, ui.Rect{X: r.X, Y: track.Y + track.H/2 - 1, W: r.W, H: 2})
				return
			}
			settling := s.step(pt.Now(), to, level, p.Dark, still)
			s.paint(pt, track, p)
			switch {
			case settling:
				pt.AnimationFrame()
			case !still && level != "off" && pt.Accelerated():
				pt.AnimationFrameRate(cmpEffFPS)
			}
		})
		sl.Children(func() {
			for i, o := range opts {
				fg, wt := p.MutedForeground, 400
				if i == at {
					fg, wt = p.Foreground, 500
				}
				x := edge
				if last > 0 {
					x += float32(i) / float32(last) * max(w-2*edge, 0)
				}
				ui.Text(c.Key("lv-"+o), cmpEffortShort[o]).Absolute().Left(min(max(x-cmpEffLabelW/2, 0), max(w-cmpEffLabelW, 0))).Top(0).Width(cmpEffLabelW).
					TextAlign(cmpEffLabelAlign(i, last, edge)).FontSize(textXs).LineHeight(lhXs).FontWeight(wt).TextColor(fg).NoWrap().PassThrough()
			}
			if w3On() {
				thumb := z6rThumb98
				if w3Cur.name == "winxp" {
					thumb = z6rThumbXP
				}
				ui.Icon(c, thumb).Absolute().Left(edge+to*max(w-2*edge, 0)-5.5).Top(cmpEffLabelH+(cmpEffTrackH-21)/2).Size(11, 21).PassThrough()
			}
		})
	})
}

// cmpEffortAside is how far to set the picker from its button's start for
// it to stay where it opened: the Reasoning button before that one is as
// wide as its level's name, so each step of the slider moves the anchor.
func (a *App) cmpEffortAside(c *ui.Context, key string, m *api.CmpModel) float32 {
	if m == nil {
		return 0
	}
	s, level := &a.cmp.effortSl, a.cmpEffort(key, m)
	if s.from == "" {
		s.from = level
	}
	if s.from == level {
		return 0
	}
	fast := a.cmpSupportsFast(m) && a.cmpFast(key, m)
	width := func(level string) float32 { // as cmpReasoning lays it out
		w := float32(13 + 2*4.875)
		if level != "off" {
			tw, _ := c.MeasureText(0, ui.Span{Text: cmpEffortShort[level], Size: 11, Weight: 500})
			w += 4.875 + tw
		}
		if fast {
			return w + 4.875 + 9.75
		}
		return max(w, 26)
	}
	return width(s.from) - width(level)
}

// cmpEffLabelAlign sets the first and last names against the slider's
// edges where the end stops are too near them to center a name on.
func cmpEffLabelAlign(i, last int, edge float32) ui.Align {
	if edge < cmpEffLabelW/2 {
		switch i {
		case 0:
			return ui.Start
		case last:
			return ui.End
		}
	}
	return ui.Center
}

// cmpEffortStops is what the slider offers for m: Off, then its levels.
func cmpEffortStops(m *api.CmpModel) []string {
	return append([]string{"off"}, cmpAllowedEfforts(m)...)
}

// cmpStepEffort moves the level d stops, staying at either end: ← and → in
// the picker's empty search field.
func (a *App) cmpStepEffort(key string, m *api.CmpModel, d int) {
	opts := cmpEffortStops(m)
	i := slices.Index(opts, a.cmpEffort(key, m))
	if n := max(0, min(i+d, len(opts)-1)); n != i {
		a.cmpSetEffort(key, opts[n])
	}
}
