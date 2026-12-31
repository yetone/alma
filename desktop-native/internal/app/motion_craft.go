package app

// Event-driven motion primitives shared across desktop-native, modeled on
// physical Motion springs (hdsFramerSpring) while staying monochrome,
// zero-gradient, and strictly zero-cost at rest (no idle loops). Every
// helper honors ReduceMotion and steps aside for retro skins (w3On).

import (
	"math"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

var (
	// mcSpringSnappy drives compact stateful controls (segmented thumbs,
	// dock tab pills) with zero overshoot, aligned with
	// hdcSpring's Framer envelope so slides read smoothly across frames.
	mcSpringSnappy = hdsFramerSpring(340*time.Millisecond, 0)
	// mcSpringSoft drives progress rings and toast elevation so rapid toggles reverse smoothly with preserved momentum.
	mcSpringSoft = hdsFramerSpring(360*time.Millisecond, 0)
	// mcSpringSwitch gives toggle thumbs a crisp, slight tactile settle.
	mcSpringSwitch = hdsFramerSpring(280*time.Millisecond, 0.14)
	// mcSpringPop gives small confirmations (checkmarks, icon morphs) a
	// subtle spring landing without loud bounce.
	mcSpringPop = hdsFramerSpring(340*time.Millisecond, 0.16)
)

const (
	mcBlurSwapDur    = 160 * time.Millisecond
	mcContentSwapDur = 180 * time.Millisecond
	mcIconMaxLife    = 500 * time.Millisecond

	mcSweepCascade  = 340 * time.Millisecond
	mcSweepLineFade = 110 * time.Millisecond
	mcSweepHold     = 200 * time.Millisecond
	mcSweepOut      = 420 * time.Millisecond
	mcSweepTotal    = mcSweepCascade + mcSweepHold + mcSweepOut
	mcSweepMaxBands = 48
)

type (
	mcIconSwapKey      struct{}
	mcIconProgKey      struct{}
	mcIconSpinKey      struct{}
	mcBlurStateKey     struct{}
	mcBlurProgKey      struct{}
	mcContentStateKey  struct{}
	mcContentProgKey   struct{}
	mcCheckKey         struct{}
	mcSwitchStretchKey struct{}
	mcPillStKey        struct{}
	mcPillX            struct{}
	mcPillY            struct{}
	mcPillW            struct{}
	mcPillH            struct{}
	mcGtdLastCountKey  struct{}
	mcRingProgKey      struct{}
	mcRingDoneKey      struct{}
	mcCtxGaugeKey      struct{}
)

// mcSweepFill returns a calm flat wash (no gradient, no chroma) painted
// briefly over a copied code block or table to confirm the clipboard write.
func mcSweepFill(p *theme.Palette) ui.Color {
	if p.Dark {
		return p.Foreground.Alpha(0.125)
	}
	return p.Foreground.Alpha(0.105)
}

// mcCopySweepAlpha returns the normalized opacity [0, 1] for band idx of n
// at elapsed duration el since Copy was triggered.
func mcCopySweepAlpha(el time.Duration, idx, n int, reduce bool) float32 {
	if el < 0 || n <= 0 {
		return 0
	}
	if reduce {
		const reduceDur = 320 * time.Millisecond
		if el >= reduceDur {
			return 0
		}
		k := float32(el) / float32(reduceDur)
		return 0.55 * (1 - hdcEaseOut(k))
	}
	if el >= mcSweepTotal {
		return 0
	}
	inWindow := mcSweepCascade - mcSweepLineFade
	var start time.Duration
	if n > 1 && inWindow > 0 {
		start = time.Duration(int64(inWindow) * int64(idx) / int64(n-1))
	}
	if el <= start {
		return 0
	}
	in := float32(1)
	if el < start+mcSweepLineFade {
		in = hdcEaseOut(float32(el-start) / float32(mcSweepLineFade))
	}
	fadeStart := mcSweepCascade + mcSweepHold
	if el <= fadeStart {
		return in
	}
	out := 1 - hdcEaseOut(float32(el-fadeStart)/float32(mcSweepOut))
	return in * out
}

// mcCopySweep overlays a calm top-to-bottom line cascade across el right
// after a copy action stamped copiedAt, stopping once settled.
func mcCopySweep(c *ui.Context, el ui.Element, copiedAt time.Time, fill ui.Color, padY, linePitch float32) {
	if copiedAt.IsZero() || w3On() {
		return
	}
	elDur := c.Now().Sub(copiedAt)
	reduce := c.Preferences().ReduceMotion
	limit := mcSweepTotal
	if reduce {
		limit = 320 * time.Millisecond
	}
	if elDur < 0 || elDur >= limit {
		return
	}
	c.AnimationFrame()
	baseA := float32(fill.A) / 255
	el.DrawOver(func(pt *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		if reduce {
			if a := mcCopySweepAlpha(elDur, 0, 1, true); a > 0.004 {
				pt.Fill(r, fill.Alpha(baseA*a), 0)
			}
			return
		}
		usableH := r.H - 2*padY
		top := r.Y + padY
		if usableH < 12 {
			usableH = r.H
			top = r.Y
		}
		pitch := max(linePitch, 16)
		n := max(1, int(math.Ceil(float64(usableH/pitch))))
		if n > mcSweepMaxBands {
			n = mcSweepMaxBands
		}
		bandH := usableH / float32(n)
		padX := min(float32(8), r.W*0.04)
		w := r.W - 2*padX
		gap := float32(1)
		if bandH <= 6 {
			gap = 0
		}
		for i := range n {
			a := mcCopySweepAlpha(elDur, i, n, false)
			if a <= 0.004 {
				continue
			}
			y := top + float32(i)*bandH
			h := min(bandH-gap, top+usableH-y)
			if h <= 0 {
				continue
			}
			pt.Fill(ui.Rect{X: r.X + padX, Y: y, W: w, H: h}, fill.Alpha(baseA*a), 4)
		}
	})
}

type mcIconSwapState struct {
	cur, prev     *ui.SVG
	curFg, prevFg ui.Color
	curSz, prevSz float32
	curDX, curDY  float32
	prevDX        float32
	prevDY        float32
	curSpin       time.Duration // how fast cur turns, 0 for not
	prevDeg       float32
	at            time.Time
}

// mcIconSwap renders icon inside a fixed size×size slot and cross-morphs
// (scale, opacity, slight blur) whenever the SVG pointer changes on an
// already-mounted control. Pass spinDur > 0 to spin the active icon.
func mcIconSwap(c *ui.Context, key any, icon *ui.SVG, size float32, fg ui.Color, dx, dy float32, spinDur time.Duration) ui.Element {
	host := ui.Box(c.Key(key)).Size(size, size).Shrink(0).Justify(ui.Center).AlignItems(ui.Center)
	st := ui.Local(host, mcIconSwapKey{}, func() mcIconSwapState {
		return mcIconSwapState{cur: icon, curFg: fg, curSz: size, curDX: dx, curDY: dy}
	})
	now := c.Now()
	reduce := c.Preferences().ReduceMotion || w3On()
	if icon != st.cur {
		if reduce {
			st.prev, st.at = nil, time.Time{}
		} else {
			// prev holds the angle it turned to as it goes.
			st.prevDeg = 0
			if st.curSpin > 0 {
				st.prevDeg = host.Spin(mcIconSpinKey{}, st.curSpin)
			}
			st.prev, st.prevFg, st.prevSz, st.prevDX, st.prevDY = st.cur, st.curFg, st.curSz, st.curDX, st.curDY
			st.at = now
			host.Jump(mcIconProgKey{}, 0)
		}
		st.cur = icon
	}
	st.curFg, st.curSz, st.curDX, st.curDY = fg, size, dx, dy

	st.curSpin = spinDur

	// The current glyph spins with spinDur > 0: the spin loop anchored on
	// host (which stays mounted across the morph->settled transition) so
	// rotation phase never jumps back to 0° when the temporary curBox
	// wrapper unmounts, and read as the icon paints (ui SpinningOf), so a
	// spinning button does not build the window on every frame of its turn.
	paintGlyph := func(k string, svg *ui.SVG, sz float32, col ui.Color, ox, oy float32, deg float32) {
		ic := ui.Icon(c.Key(k), svg).Size(sz, sz).TextColor(col)
		if ox != 0 || oy != 0 {
			ic.Translate(ox, oy)
		}
		if deg != 0 {
			ic.Rotate(deg)
		}
		if k == "cur" && spinDur > 0 {
			ic.SpinningOf(host, mcIconSpinKey{}, spinDur)
		}
	}

	if st.at.IsZero() || reduce {
		return host.Children(func() {
			paintGlyph("cur", st.cur, st.curSz, st.curFg, st.curDX, st.curDY, 0)
		})
	}

	prog := host.Spring(mcIconProgKey{}, 1, mcSpringPop)
	if host.Settled(mcIconProgKey{}) || now.Sub(st.at) >= mcIconMaxLife {
		st.prev, st.at = nil, time.Time{}
		return host.Children(func() {
			paintGlyph("cur", st.cur, st.curSz, st.curFg, st.curDX, st.curDY, 0)
		})
	}
	inOp := min(max(prog, 0), 1)
	inSc := max(0.5, 0.65+0.35*prog)
	out := 1 - min(max(prog*1.35, 0), 1)

	return host.Children(func() {
		if st.prev != nil && out > 0.02 {
			prevBox := ui.Box(c.Key("prev")).Absolute().Left(0).Top(0).Size(size, size).
				Justify(ui.Center).AlignItems(ui.Center).PassThrough().
				TransformOrigin(0.5, 0.5).Scale(0.65+0.35*out, 0.65+0.35*out).Opacity(out)
			if b := (1 - out) * 1.8; b > 0.1 {
				prevBox.Blur(b)
			}
			prevBox.Children(func() {
				paintGlyph("g", st.prev, st.prevSz, st.prevFg, st.prevDX, st.prevDY, st.prevDeg)
			})
		}
		curBox := ui.Box(c.Key("in")).Size(size, size).Justify(ui.Center).AlignItems(ui.Center).
			TransformOrigin(0.5, 0.5).Scale(inSc, inSc).Opacity(inOp)
		if b := (1 - inOp) * 1.8; b > 0.1 {
			curBox.Blur(b)
		}
		curBox.Children(func() {
			paintGlyph("cur", st.cur, st.curSz, st.curFg, st.curDX, st.curDY, 0)
		})
	})
}

type mcTextState struct {
	cur    string
	active bool
}

// mcIsCountdownTick reports whether prev and cur represent the same text
// stepping only in numeric digits near a time unit (such as "Resend in 29s"
// to "Resend in 28s" or "12s" to "13s"), so periodic tickers don't blur.
func mcIsCountdownTick(prev, cur string) bool {
	if prev == cur || prev == "" || cur == "" {
		return false
	}
	strip := func(s string) string {
		var b strings.Builder
		b.Grow(len(s))
		for _, r := range s {
			if !unicode.IsDigit(r) {
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	sp, sc := strip(prev), strip(cur)
	if sp != sc {
		return false
	}
	return strings.Contains(cur, ":") || strings.HasSuffix(sc, "s") || strings.HasSuffix(sc, "秒")
}

// mcBlurSettle softly settles el (opacity, tiny blur, 2px upward drift) when
// label changes on an already-mounted element. It preserves el's layout box,
// truncation and accessibility text verbatim.
func mcBlurSettle(c *ui.Context, el ui.Element, label string, skipCountdown bool) {
	st := ui.Local(el, mcBlurStateKey{}, func() mcTextState { return mcTextState{cur: label} })
	reduce := c.Preferences().ReduceMotion || w3On()
	if label != st.cur {
		if !reduce && !(skipCountdown && mcIsCountdownTick(st.cur, label)) {
			el.Jump(mcBlurProgKey{}, 0)
			st.active = true
		}
		st.cur = label
	}
	if !st.active || reduce {
		st.active = false
		return
	}
	t := el.AnimateWith(mcBlurProgKey{}, 1, mcBlurSwapDur, hdcEaseOut)
	if el.Settled(mcBlurProgKey{}) || t >= 1 {
		st.active = false
		return
	}
	el.Opacity(0.2 + 0.8*t).Translate(0, 2*(1-t))
	if b := (1 - t) * 1.8; b > 0.08 {
		el.Blur(b)
	}
}

// mcContentSwap runs a brief blur-to-sharp fade on el whenever stateKey
// flips (for example switching a panel between Preview and Code).
func mcContentSwap(c *ui.Context, el ui.Element, stateKey string) {
	st := ui.Local(el, mcContentStateKey{}, func() mcTextState { return mcTextState{cur: stateKey} })
	if stateKey != st.cur {
		el.Jump(mcContentProgKey{}, 0)
		st.active = true
		st.cur = stateKey
	}
	if !st.active {
		return
	}
	reduce := c.Preferences().ReduceMotion || w3On()
	dur := mcContentSwapDur
	if reduce {
		dur = 100 * time.Millisecond
	}
	t := el.AnimateWith(mcContentProgKey{}, 1, dur, hdcEaseOut)
	if el.Settled(mcContentProgKey{}) || t >= 1 {
		st.active = false
		return
	}
	el.Opacity(0.15 + 0.85*t)
	if !reduce {
		if b := (1 - t) * 2.4; b > 0.08 {
			el.Blur(b)
		}
	}
}

// mcChevron turns a disclosure icon over while what is under it is open, as
// everything that folds turns its arrow (fold.go).
func mcChevron(c *ui.Context, el ui.Element, open bool) { foldTurn(c, el, open, 0, 180) }

// mcCheckMark animates a checkbox tick glyph smoothly in and out with
// mcSpringPop while staying still on initial mount and under reduced motion.
func mcCheckMark(c *ui.Context, box ui.Element, icon *ui.SVG, size float32, fg ui.Color, on bool) {
	t := boolf(on)
	if c.Preferences().ReduceMotion || w3On() {
		t = box.Jump(mcCheckKey{}, t)
	} else {
		t = box.Spring(mcCheckKey{}, t, mcSpringPop)
	}
	box.Children(func() {
		if t > 0.02 {
			sc := max(0.45, 0.45+0.55*t)
			ui.Icon(c, icon).Size(size, size).TextColor(fg).TransformOrigin(0.5, 0.5).Scale(sc, sc).Opacity(min(max(t, 0), 1))
		}
	})
}

// mcPillState tracks a single segmented control's spring-sliding active pill
// in track-relative coordinates so scrolling never disturbs it and zero
// duplicate label elements are mounted.
type mcPillState struct {
	init      bool
	painted   bool
	lastRel   ui.Rect
	target    ui.Element
	hasTarget bool
	rx, ry    float32
	rw, rh    float32
	radius    float32
	fill      ui.Color
	shadow    bool
}

// mcBeginPill prepares track's sliding pill for the current frame.
func mcBeginPill(track ui.Element, radius float32, fill ui.Color, shadow bool) *mcPillState {
	st := ui.Local(track, mcPillStKey{}, func() mcPillState { return mcPillState{} })
	st.radius, st.fill, st.shadow = radius, fill, shadow
	st.hasTarget, st.target = false, ui.Element{}
	return st
}

// item registers a segment button; the active segment skips painting its own
// solid resting fill while glideOn() is true.
func (s *mcPillState) item(btn ui.Element, active bool) bool {
	if !glideOn() {
		return false
	}
	if active {
		s.target, s.hasTarget = btn, true
		return true
	}
	return false
}

// end updates the track-relative spring toward the active segment and draws
// the pill beneath the track's children.
func (s *mcPillState) end(c *ui.Context, track ui.Element) {
	if !s.hasTarget || !glideOn() {
		s.init, s.painted = false, false
		return
	}
	tb, rb := s.target.LayoutBounds(), track.LayoutBounds()
	if tb.W > 0 && rb.W > 0 {
		tx, ty, tw, th := tb.X-rb.X, tb.Y-rb.Y, tb.W, tb.H
		instant := c.Preferences().ReduceMotion || w3On()
		if !s.init {
			seedX, seedY, seedW, seedH := tx, ty, tw, th
			if s.painted && !instant {
				seedX, seedY, seedW, seedH = s.lastRel.X, s.lastRel.Y, s.lastRel.W, s.lastRel.H
			}
			s.rx = track.Jump(mcPillX{}, seedX)
			s.ry = track.Jump(mcPillY{}, seedY)
			s.rw = track.Jump(mcPillW{}, seedW)
			s.rh = track.Jump(mcPillH{}, seedH)
			s.init = true
		}
		if instant {
			s.rx = track.Jump(mcPillX{}, tx)
			s.ry = track.Jump(mcPillY{}, ty)
			s.rw = track.Jump(mcPillW{}, tw)
			s.rh = track.Jump(mcPillH{}, th)
		} else {
			s.rx = track.Spring(mcPillX{}, tx, mcSpringSnappy)
			s.ry = track.Spring(mcPillY{}, ty, mcSpringSnappy)
			s.rw = track.Spring(mcPillW{}, tw, mcSpringSnappy)
			s.rh = track.Spring(mcPillH{}, th, mcSpringSnappy)
		}
	}
	track.Draw(func(pt *ui.Painter, box ui.Rect) {
		if !s.hasTarget {
			return
		}
		var r ui.Rect
		if s.init {
			r = ui.Rect{X: box.X + s.rx, Y: box.Y + s.ry, W: s.rw, H: s.rh}
		} else {
			r = s.target.LayoutBounds()
		}
		if r.W <= 0 || r.H <= 0 {
			return
		}
		s.lastRel = ui.Rect{X: r.X - box.X, Y: r.Y - box.Y, W: r.W, H: r.H}
		s.painted = true
		if s.shadow {
			pt.Shadow(r, s.radius, 0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.08))
		}
		pt.Fill(r, s.fill, s.radius)
	})
}

// mcProgressRing draws a compact segmented circular indicator (continuous
// when total > 8) whose segments spring forward as done advances. Reaching
// total closes the inter-segment gaps into a solid ring tinted with doneCol
// and scales in a subtle center checkmark.
func mcProgressRing(c *ui.Context, key any, size float32, done, total int, trackCol, fillCol, doneCol ui.Color) ui.Element {
	if total <= 0 {
		return ui.Box(c.Key(key)).Size(0, 0)
	}
	done = min(max(done, 0), total)
	box := ui.Box(c.Key(key)).Size(size, size).Shrink(0)
	targetProg := float32(done) / float32(total)
	targetDone := boolf(done == total)
	var prog, complete float32
	if c.Preferences().ReduceMotion || w3On() {
		prog = box.Jump(mcRingProgKey{}, targetProg)
		complete = box.Jump(mcRingDoneKey{}, targetDone)
	} else {
		prog = box.Spring(mcRingProgKey{}, targetProg, mcSpringSoft)
		complete = box.Spring(mcRingDoneKey{}, targetDone, mcSpringPop)
	}
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		rad := (min(r.W, r.H) - 2.5) / 2
		if rad <= 1 {
			return
		}
		comp := min(max(complete, 0), 1)
		activeCol := fillCol.Mix(doneCol, comp)
		if total <= 8 {
			gap := float32(0)
			if total > 1 {
				gap = 18 * (1 - comp)
			}
			slot := 360 / float32(total)
			arcMax := max(4, slot-gap)
			filled := prog * float32(total)
			for i := range total {
				start := float32(i)*slot + gap/2
				ring(pt, cx, cy, rad, start, arcMax, trackCol)
				if seg := min(max(filled-float32(i), 0), 1); seg > 0.01 {
					ring(pt, cx, cy, rad, start, arcMax*seg, activeCol)
				}
			}
		} else {
			ring(pt, cx, cy, rad, 0, 360, trackCol)
			if clamped := min(max(prog, 0), 1); clamped > 0.005 {
				ring(pt, cx, cy, rad, 0, clamped*360, activeCol)
			}
		}
		if comp > 0.05 {
			sc := rad * (0.45 + 0.55*max(0.5, complete))
			checkCol := doneCol.Alpha(float32(doneCol.A) / 255 * comp)
			pts := [][2]float32{
				{cx - 0.52*sc, cy + 0.02*sc},
				{cx - 0.14*sc, cy + 0.42*sc},
				{cx + 0.56*sc, cy - 0.36*sc},
			}
			pt.StrokePolyline(pts, 1.5, checkCol)
		}
	})
	return box
}
