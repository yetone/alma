package app

// WindowCaptureDialog's view: the header, the editor toolbar, the
// pan / zoom / redact frame, the background / padding / shadow / privacy
// controls, the colour pickers and the footer.

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	gwcPanelW    = 728    // max-w-4xl
	gwcControlsW = 182    // w-56
	gwcToolSz    = 19.5   // size icon-xs
	gwcSwatch    = 22.75  // w-7 h-7
	gwcFrameR    = 8.125  // rounded-lg
	gwcHint      = 11     // text-[11px]
	gwcLhSnug    = 1.375  // leading-snug
	gwcGap       = 6.5    // gap-2
	gwcPadX      = 16.25  // px-5
	gwcHeaderTop = 13     // pt-4
	gwcHeaderBot = 9.75   // pb-3
	gwcCellW     = 31.2   // (w-56 - 4 × gap-2) / 5
	gwcBadge     = 13     // h-4 w-4
	gwcFrameVH   = 0.5    // h-[50vh]
	gwcRegionR   = 3      // rounded-[3px]
	gwcZoomStep  = 1.25   // the zoom buttons' factor
	gwcWheelK    = 0.0016 // exp(-deltaY × k)
)

// gwcPop is one colour Popover: HexColorPicker + HexColorInput.
type gwcPop struct {
	open           bool
	pres           presence
	h, s, v        float64
	hex            string
	input, shownIn string
	ph             float32
}

type (
	gwcPanelKey struct{}
	gwcFgKey    struct{}
)

// gwcPanelColors are the dialog's own bg-white / dark:bg-neutral-800,
// border-gray-200/60 / neutral-700/50 and text-gray-800 / gray-100.
func gwcPanelColors(p *theme.Palette) (bg, border, fg ui.Color) {
	if p.Dark {
		return ui.Hex("#262626"), ui.Hex("#404040").Alpha(0.5), ui.Hex("#f3f4f6")
	}
	return ui.Hex("#ffffff"), ui.Hex("#e5e7eb").Alpha(0.6), ui.Hex("#1e2939")
}

// gwcOverlay builds the dialog, and drives a pending grab.
func (a *App) gwcOverlay(c *ui.Context, p *theme.Palette) {
	st := gwcStates[a]
	if st == nil {
		return
	}
	st.svc = c.Services()
	a.gwcGrabFrame(c)
	// [data-capture-hide]: the dialog is not in the pixels it grabs.
	if !st.open || st.grab.active {
		return
	}
	a.gwcSchedulePreview(c)
	a.gwcLoadThumbs(c)
	ww, wh := c.Size()
	bg, border, fg := gwcPanelColors(p)
	ui.Overlay(c, func() {
		root := ui.Box(c.Key("gwc-root")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal()
		a.gwcKeys(root, st)
		root.Children(func() {
			back := ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0)
			frost(back, p, true, 3, ui.RGBA(0, 0, 0, 0.3))
			if back.Clicked() {
				a.gwcClose()
			}
			ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Justify(ui.Center).AlignItems(ui.Center).PassThrough().Children(func() {
				panel := ui.Column(c.Key(gwcPanelKey{})).Width(min(gwcPanelW, ww-26)).Radius(radiusXl).Border(1, border).Background(bg).Clip()
				if p.Dark {
					panel.Shadow(n1DlgShadow(p.Dark))
				} else {
					panel.Shadow(n1DlgShadow(p.Dark))
				}
				panel.Label(i18n.T("capture.title", "Capture Window"))
				panel.Children(func() {
					a.gwcHeader(c, p, fg)
					ui.Row(c).Padding(0, gwcPadX, 13, gwcPadX).Gap(gwcPadX).AlignItems(ui.Start).Children(func() {
						ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(gwcGap).Children(func() {
							a.gwcToolbar(c, p, fg)
							a.gwcFrame(c, p, wh*gwcFrameVH)
						})
						a.gwcControls(c, p, fg)
					})
					a.gwcFooter(c, p)
				})
			})
		})
	})
}

// gwcKeys: Escape closes (unless a colour popover takes it); ⌘/Ctrl+Z,
// ⇧⌘/Ctrl+Z and Ctrl+Y undo and redo; ⌘/Ctrl+C copies.
func (a *App) gwcKeys(root ui.Element, st *gwcState) {
	popOpen := st.solidPop.open || st.redactPop.open
	if root.OverlayShortcut(0, ui.KeyEscape) && !popOpen {
		a.gwcClose()
	}
	if root.OverlayShortcut(ui.Cmd, ui.KeyZ) || (ui.Cmd != ui.Ctrl && root.OverlayShortcut(ui.Ctrl, ui.KeyZ)) {
		st.undo()
	}
	if root.OverlayShortcut(ui.Cmd|ui.Shift, ui.KeyZ) || (ui.Cmd != ui.Ctrl && root.OverlayShortcut(ui.Ctrl|ui.Shift, ui.KeyZ)) ||
		root.OverlayShortcut(ui.Ctrl, ui.KeyY) {
		st.redo()
	}
	if root.OverlayShortcut(ui.Cmd, ui.KeyC) || (ui.Cmd != ui.Ctrl && root.OverlayShortcut(ui.Ctrl, ui.KeyC)) {
		a.gwcCopy()
	}
}

func (a *App) gwcHeader(c *ui.Context, p *theme.Palette, fg ui.Color) {
	ui.Row(c).Padding(gwcHeaderTop, gwcPadX, gwcHeaderBot, gwcPadX).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Gap(gwcGap).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, gwciCamera).Size(15, 15).TextColor(p.MutedForeground)
			ui.Text(c, i18n.T("capture.title", "Capture Window")).FontSize(13).FontWeight(500).LineHeight(1).LetterSpacing(-0.325).TextColor(fg)
		})
		if (ghostIcon{w: iconBtn, radius: radiusXl, icon: 14, fg: fg}).build(c, p, gwciX, i18n.T("common.close", "Close")).Clicked() {
			a.gwcClose()
		}
	})
}

// gwcToolBtn is Button ghost size=icon-xs rounded-full, bg-muted
// text-foreground while active, hover:bg-muted/50.
func gwcToolBtn(c *ui.Context, p *theme.Palette, fg ui.Color, icon *ui.SVG, label, title string, active, disabled bool, inner func()) bool {
	b := ui.ButtonBase(c).Size(gwcToolSz, gwcToolSz).Radius(gwcToolSz / 2).Justify(ui.Center).AlignItems(ui.Center).
		Label(label).Tooltip(title).Disabled(disabled).Shrink(0)
	switch {
	case active:
		b.Background(p.Muted)
		fg = p.Foreground
	case b.Hovered() && !disabled:
		b.Background(rowHover(p))
	}
	// m3: disabled:opacity-50 is Disabled's own half alpha (mygo ownAlpha); an Opacity here dimmed it twice
	b.Transition(colorFade(hoverDuration))
	fg = fadeColor(b, gwcFgKey{}, fg, hoverDuration)
	b.Children(func() {
		if inner != nil {
			inner()
		} else {
			ui.Icon(c, icon).Size(12, 12).TextColor(fg)
		}
	})
	return b.Clicked() && !disabled
}

// gwcSep is w-px h-4 bg-border/70 mx-0.5.
func gwcSep(c *ui.Context, p *theme.Palette) {
	ui.Box(c).Size(1, 13).Margin(0, 1.625).Background(p.Border.Alpha(0.7)).Shrink(0)
}

func (a *App) gwcToolbar(c *ui.Context, p *theme.Palette, fg ui.Color) {
	st := a.gwc()
	ui.Row(c).Height(22.75).Shrink(0).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(gwcGap).Children(func() {
		hint := ""
		if st.mode == "redact" {
			if st.source == "auto" {
				hint = i18n.T("capture.regionHint", "Click a dashed suggestion, or drag to redact an area")
			} else {
				hint = i18n.T("capture.regionHintDraw", "Drag to mask any area — detected areas stay out of the way")
			}
		}
		ui.Text(c, hint).FontSize(gwcHint).LineHeight(16.5 / 11).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…").
			Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start)
		ui.Row(c).Shrink(0).Gap(1.625).AlignItems(ui.Center).Children(func() {
			pan, red := i18n.T("capture.panTool", "Move"), i18n.T("capture.redactTool", "Redact areas")
			if gwcToolBtn(c, p, fg, gwciHand, pan, pan, st.mode == "pan", false, nil) {
				st.mode, st.drag, st.draft = "pan", gwcDrag{}, nil
			}
			if gwcToolBtn(c, p, fg, gwciSquareDashed, red, red, st.mode == "redact", false, nil) {
				st.mode = "redact"
			}
			if st.mode == "redact" {
				gwcSep(c, p)
				if gwcToolBtn(c, p, fg, gwciScanSearch, i18n.T("capture.sourceAuto", "Detected areas"),
					i18n.T("capture.sourceAutoHint", "Click a detected area to mask it"), st.source == "auto", false, nil) {
					st.source = "auto"
				}
				if gwcToolBtn(c, p, fg, gwciPenLine, i18n.T("capture.sourceDraw", "Draw"),
					i18n.T("capture.sourceDrawHint", "Drag to mask any area, including part of a detected one"), st.source == "draw", false, nil) {
					st.source, st.hoverRegion = "draw", ""
				}
				gwcSep(c, p)
				for _, s := range []struct {
					id   string
					icon *ui.SVG
					key  string
					def  string
				}{{"mosaic", gwciGrid3X3, "capture.styleMosaic", "Mosaic"}, {"blur", gwciDroplet, "capture.styleBlur", "Blur"}} {
					l := i18n.T(s.key, s.def)
					if gwcToolBtn(c, p, fg, s.icon, l, l, st.style == s.id, false, nil) {
						st.style = s.id
					}
				}
				sl := i18n.T("capture.styleSolid", "Blackout")
				// <Square size=12 fill={redactColor} text-transparent>: the
				// lucide rect (18/24 of the box, rx 2) filled.
				if gwcToolBtn(c, p, fg, gwciSquare, sl, sl, st.style == "solid", false, func() {
					ui.Box(c).Size(9, 9).Radius(1).Background(tcC(st.redactColor))
				}) {
					st.style = "solid"
				}
				if st.style == "solid" {
					cl := i18n.T("capture.solidColor", "Bar color")
					trig := ui.ButtonBase(c.Key("gwc-redact-color")).Size(gwcToolSz, gwcToolSz).Radius(gwcToolSz / 2).
						Justify(ui.Center).AlignItems(ui.Center).Label(cl).Tooltip(cl).Shrink(0)
					ring := ui.RGBA(0, 0, 0, 0.2)
					if p.Dark {
						ring = ui.RGBA(255, 255, 255, 0.25)
					}
					trig.Children(func() {
						ui.Box(c).Size(11.375, 11.375).Radius(5.6875).Border(1, ring).Background(tcC(st.redactColor))
					})
					if trig.Clicked() {
						st.redactPop.open = !st.redactPop.open
						st.redactPop.input = st.redactColor
					}
					if hex, ok := a.gwcPicker(c, p, trig, &st.redactPop, st.redactColor); ok {
						st.redactColor = hex
					}
				} else {
					st.redactPop.open = false
				}
			}
			gwcSep(c, p)
			if gwcToolBtn(c, p, fg, gwciUndo2, i18n.T("capture.undo", "Undo"), i18n.T("capture.undo", "Undo"), false, st.idx == 0, nil) {
				st.undo()
			}
			if gwcToolBtn(c, p, fg, gwciRedo2, i18n.T("capture.redo", "Redo"), i18n.T("capture.redo", "Redo"), false, st.idx >= len(st.hist)-1, nil) {
				st.redo()
			}
			gwcSep(c, p)
			zo, zi, zr := i18n.T("capture.zoomOut", "Zoom out"), i18n.T("capture.zoomIn", "Zoom in"), i18n.T("capture.zoomReset", "Reset view")
			if gwcToolBtn(c, p, fg, gwciZoomOut, zo, zo, false, false, nil) {
				a.gwcZoomBy(1 / gwcZoomStep)
			}
			pct := ui.ButtonBase(c).Height(19.5).MinWidth(32.5).Padding(0, 3.25).Justify(ui.Center).AlignItems(ui.Center).
				Label(zr).Tooltip(zr).Shrink(0)
			pf := p.MutedForeground
			if pct.Hovered() {
				pf = p.Foreground
			}
			pf = fadeColor(pct, gwcFgKey{}, pf, hoverDuration)
			pct.Children(func() {
				ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(float64(st.zoom)*100)))).FontSize(10).LineHeight(1.5).
					FontFeatures("tnum").TextColor(pf)
			})
			if pct.Clicked() {
				a.gwcResetView()
			}
			if gwcToolBtn(c, p, fg, gwciZoomIn, zi, zi, false, false, nil) {
				a.gwcZoomBy(gwcZoomStep)
			}
			if gwcToolBtn(c, p, fg, gwciMaximize, zr, zr, false, false, nil) {
				a.gwcResetView()
			}
		})
	})
}

// ---- the frame ----

// gwcGeo is the preview's geometry in the frame: the composed canvas
// fitted into it (fit), and where the window's viewport lands in that
// canvas (the placement).
type gwcGeo struct {
	ok           bool
	fit          float32
	dispW, dispH float32
	pl           gwcPlace
}

func (st *gwcState) geo() gwcGeo {
	if st.raw == nil || st.frameW <= 0 || st.frameH <= 0 {
		return gwcGeo{}
	}
	pl := gwcPlacement(st.raw, st.opts.Padding, true)
	if pl.cw <= 0 || pl.ch <= 0 {
		return gwcGeo{}
	}
	fit := min(st.frameW/pl.cw, st.frameH/pl.ch)
	return gwcGeo{ok: true, fit: fit, dispW: pl.cw * fit, dispH: pl.ch * fit, pl: pl}
}

// toFrame is regionToCss: a viewport region in frame coordinates.
func (st *gwcState) toFrame(g gwcGeo, r gwcRegion) ui.Rect {
	k := g.fit * st.zoom
	return ui.Rect{
		X: st.panX + (g.pl.offX+r.X*g.pl.sx)*k,
		Y: st.panY + (g.pl.offY+r.Y*g.pl.sy)*k,
		W: r.W * g.pl.sx * k,
		H: r.H * g.pl.sy * k,
	}
}

// toViewport is clientToViewport: a frame point in viewport DIPs,
// clamped to the viewport.
func (st *gwcState) toViewport(g gwcGeo, x, y float32) (float32, float32) {
	k := g.fit * st.zoom
	vx := ((x-st.panX)/k - g.pl.offX) / g.pl.sx
	vy := ((y-st.panY)/k - g.pl.offY) / g.pl.sy
	return max(0, min(st.raw.vw, vx)), max(0, min(st.raw.vh, vy))
}

func (a *App) gwcResetView() {
	st := a.gwc()
	g := st.geo()
	st.zoom = 1
	if g.ok {
		st.panX, st.panY = (st.frameW-g.dispW)/2, (st.frameH-g.dispH)/2
	}
}

// gwcZoomAt zooms keeping the frame point (cx, cy) in place.
func (a *App) gwcZoomAt(cx, cy, next float32) {
	st := a.gwc()
	next = max(gwcMinZoom, min(gwcMaxZoom, next))
	if next == st.zoom || st.zoom <= 0 {
		return
	}
	st.panX = cx - (cx-st.panX)/st.zoom*next
	st.panY = cy - (cy-st.panY)/st.zoom*next
	st.zoom = next
}

func (a *App) gwcZoomBy(f float32) {
	st := a.gwc()
	a.gwcZoomAt(st.frameW/2, st.frameH/2, st.zoom*f)
}

// gwcHit is the region under a frame point, topmost first: a drawn
// region ("u:i"), a picked suggestion ("p:key"), or an open suggestion
// ("c:key"). Only the detected-areas source takes the pointer.
func (st *gwcState) hit(g gwcGeo, x, y float32) string {
	if st.mode != "redact" || st.source != "auto" || st.raw == nil || !g.ok {
		return ""
	}
	in := func(r ui.Rect) bool { return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H }
	s := st.snap()
	for i := len(s.custom) - 1; i >= 0; i-- {
		if in(st.toFrame(g, s.custom[i])) {
			return fmt.Sprintf("u:%d", i)
		}
	}
	for i := len(st.raw.cands) - 1; i >= 0; i-- {
		cd := st.raw.cands[i]
		if _, ok := s.picked[cd.Key]; ok && in(st.toFrame(g, cd.gwcRegion)) {
			return "p:" + cd.Key
		}
	}
	for i := len(st.raw.cands) - 1; i >= 0; i-- {
		cd := st.raw.cands[i]
		if _, ok := s.picked[cd.Key]; !ok && in(st.toFrame(g, cd.gwcRegion)) {
			return "c:" + cd.Key
		}
	}
	return ""
}

// clickRegion is a region's onClick: pick a suggestion with the current
// style, or remove a picked or drawn one.
func (st *gwcState) clickRegion(key string) {
	s := st.snap()
	switch {
	case strings.HasPrefix(key, "c:"):
		picked := make(map[string]gwcPick, len(s.picked)+1)
		for k, v := range s.picked {
			picked[k] = v
		}
		picked[key[2:]] = st.styleInfo()
		st.push(gwcSnap{custom: s.custom, picked: picked})
	case strings.HasPrefix(key, "p:"):
		picked := make(map[string]gwcPick, len(s.picked))
		for k, v := range s.picked {
			if k != key[2:] {
				picked[k] = v
			}
		}
		st.push(gwcSnap{custom: s.custom, picked: picked})
	case strings.HasPrefix(key, "u:"):
		var i int
		fmt.Sscanf(key[2:], "%d", &i)
		var custom []gwcRegion
		for j, r := range s.custom {
			if j != i {
				custom = append(custom, r)
			}
		}
		st.push(gwcSnap{custom: custom, picked: s.picked})
	}
}

func (a *App) gwcFrame(c *ui.Context, p *theme.Palette, h float32) {
	st := a.gwc()
	frame := ui.Box(c.Key("gwc-frame")).FillWidth().Height(h).Radius(gwcFrameR).Border(1, p.Border.Alpha(0.5)).Clip()
	if b := frame.Bounds(); b.W > 2 {
		st.frameW, st.frameH = b.W-2, b.H-2
		st.frameX, st.frameY = b.X+1, b.Y+1
	}
	g := st.geo()
	// resetView on a new grab and whenever the display size changes.
	if g.ok && (st.resetRaw != st.raw.seq || math.Abs(float64(st.resetW-g.dispW)) > 0.5 || math.Abs(float64(st.resetH-g.dispH)) > 0.5) {
		st.resetRaw, st.resetW, st.resetH = st.raw.seq, g.dispW, g.dispH
		a.gwcResetView()
	}
	if !frame.Hovered() && st.drag.kind == 0 {
		st.hoverRegion = ""
	}
	switch {
	case st.mode == "pan" && st.panning:
		frame.Cursor(ui.CursorGrabbing)
	case st.mode == "pan":
		frame.Cursor(ui.CursorGrab)
	case st.hoverRegion != "":
		frame.Cursor(ui.CursorPointer)
	default:
		frame.Cursor(ui.CursorCrosshair)
	}
	a.lzCapRegionTip(c, frame, st, g) // lz_gwcap.go
	frame.HandleInput(func(ev ui.InputEvent) bool {
		x, y := ev.X-1, ev.Y-1 // the padding box, inside the 1px border
		g := st.geo()
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button == 2 || (ev.Button == 0 && st.mode == "pan") {
				st.drag = gwcDrag{kind: 1, sx: x, sy: y, px: st.panX, py: st.panY}
				st.panning = true
				return true
			}
			if ev.Button != 0 || st.mode != "redact" || !g.ok {
				return false
			}
			if k := st.hit(g, x, y); k != "" {
				st.press = k
				st.drag = gwcDrag{kind: 3}
				return true
			}
			vx, vy := st.toViewport(g, x, y)
			st.drag = gwcDrag{kind: 2, sx: vx, sy: vy}
			st.draft = &gwcRegion{X: vx, Y: vy}
			return true
		case ui.InputPointerMove:
			switch st.drag.kind {
			case 1:
				st.panX, st.panY = st.drag.px+(x-st.drag.sx), st.drag.py+(y-st.drag.sy)
				return true
			case 2:
				if !g.ok {
					return true
				}
				vx, vy := st.toViewport(g, x, y)
				st.draft = &gwcRegion{X: min(st.drag.sx, vx), Y: min(st.drag.sy, vy), W: float32(math.Abs(float64(vx - st.drag.sx))), H: float32(math.Abs(float64(vy - st.drag.sy)))}
				return true
			case 3:
				st.hoverRegion = st.hit(g, x, y)
				return true
			}
			if k := st.hit(g, x, y); k != st.hoverRegion {
				st.hoverRegion = k
				return true
			}
			return false
		case ui.InputPointerUp:
			kind := st.drag.kind
			st.drag, st.panning = gwcDrag{}, false
			switch kind {
			case 1:
				return true
			case 2:
				if d := st.draft; d != nil && d.W >= gwcMinRegionEdge && d.H >= gwcMinRegionEdge {
					si := st.styleInfo()
					r := *d
					r.Style, r.Color = si.Style, si.Color
					s := st.snap()
					custom := append(append([]gwcRegion(nil), s.custom...), r)
					st.push(gwcSnap{custom: custom, picked: s.picked})
				}
				st.draft = nil
				return true
			case 3:
				if k := st.hit(g, x, y); k != "" && k == st.press {
					st.clickRegion(k)
				}
				st.hoverRegion = st.hit(g, x, y)
				return true
			}
			return false
		case ui.InputScroll:
			if !g.ok {
				return false
			}
			a.gwcZoomAt(x, y, st.zoom*float32(math.Exp(-float64(ev.DY)*gwcWheelK)))
			return true
		case ui.InputZoom:
			if !g.ok || ev.Scale <= 0 {
				return false
			}
			a.gwcZoomAt(x, y, st.zoom*ev.Scale)
			return true
		}
		return false
	})
	// What the frame shows, captured for the painters.
	zoom, panX, panY, prev := st.zoom, st.panX, st.panY, st.prev
	frame.Draw(func(pp *ui.Painter, r ui.Rect) {
		in := ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}
		pp.Clip(in, gwcFrameR-1, func() {
			a.gwcPaintChecker(pp, in)
			if prev != nil && g.ok {
				pp.Image(prev, ui.Rect{X: in.X + panX, Y: in.Y + panY, W: g.dispW * zoom, H: g.dispH * zoom}, ui.FillBox)
			}
		})
	})
	if st.mode != "redact" || !g.ok || st.raw == nil {
		return
	}
	s := st.snap()
	cands, hover, auto, draft := st.raw.cands, st.hoverRegion, st.source == "auto", st.draft
	frame.DrawOver(func(pp *ui.Painter, r ui.Rect) {
		in := ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}
		at := func(rg gwcRegion) ui.Rect {
			f := st.toFrame(g, rg)
			f.X += in.X
			f.Y += in.Y
			return f
		}
		pp.Clip(in, gwcFrameR-1, func() {
			// Suggestions: dashed primary/55, hover border-primary bg-primary/10.
			for _, cd := range cands {
				if _, ok := s.picked[cd.Key]; ok {
					continue
				}
				f := at(cd.gwcRegion)
				col := p.Primary.Alpha(0.55)
				if !auto {
					col = col.Alpha(0.6)
				} else if hover == "c:"+cd.Key {
					pp.Fill(f, p.Primary.Alpha(0.1), gwcRegionR)
					col = p.Primary
				}
				pp.StrokeDashed(f, col, gwcRegionR, 1)
			}
			badge := func(f ui.Rect) {
				pp.Stroke(f, p.Primary.Alpha(0.7), gwcRegionR, 1)
				// -top-2 -right-2
				b := ui.Rect{X: f.X + f.W + 6.5 - gwcBadge, Y: f.Y - 6.5, W: gwcBadge, H: gwcBadge}
				pp.Fill(b, p.Background, gwcBadge/2)
				pp.Stroke(b, p.Border, gwcBadge/2, 1)
				pp.Icon(gwciX, ui.Rect{X: b.X + 2, Y: b.Y + 2, W: 9, H: 9}, p.MutedForeground)
			}
			if auto {
				for _, cd := range cands {
					if _, ok := s.picked[cd.Key]; ok && hover == "p:"+cd.Key {
						badge(at(cd.gwcRegion))
					}
				}
				for i, rg := range s.custom {
					if hover == fmt.Sprintf("u:%d", i) {
						badge(at(rg))
					}
				}
			}
			if draft != nil && draft.W > 0 && draft.H > 0 {
				f := at(*draft)
				pp.Fill(f, p.Primary.Alpha(0.1), gwcRegionR)
				pp.StrokeDashed(f, p.Primary, gwcRegionR, 1)
			}
		})
	})
}

// gwcPaintChecker is CHECKER_STYLE: 8px squares of rgba(128,128,128,.16).
func (a *App) gwcPaintChecker(pp *ui.Painter, r ui.Rect) {
	st := a.gwc()
	s := pp.Scale()
	w, h := int(math.Ceil(float64(r.W*s))), int(math.Ceil(float64(r.H*s)))
	if w <= 0 || h <= 0 {
		return
	}
	if st.checker == nil || st.checkerW != w || st.checkerH != h {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		sq := 8 * float64(s)
		c := color.RGBA{20, 20, 20, 41} // rgba(128,128,128,.16), premultiplied
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if (int(float64(x)/sq)+int(float64(y)/sq))%2 == 0 {
					img.SetRGBA(x, y, c)
				}
			}
		}
		st.checker, st.checkerW, st.checkerH = ui.NewBitmap(img), w, h
	}
	pp.Image(st.checker, ui.Rect{X: r.X, Y: r.Y, W: float32(w) / s, H: float32(h) / s}, ui.FillBox)
}

// ---- controls ----

func gwcLabel(c *ui.Context, p *theme.Palette, s string) ui.Element {
	return ui.Text(c, s).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.MutedForeground).TextAlign(ui.Start)
}

// gwcSwatchBox is a w-7 h-7 rounded-full swatch; selected rings it
// with ring-2 ring-primary ring-offset-2 ring-offset-background.
func gwcSwatchBox(c *ui.Context, p *theme.Palette, key any, label string, selected bool, paint func(pp *ui.Painter, r ui.Rect)) ui.Element {
	cell := ui.Box(c).Width(gwcCellW).Height(gwcSwatch).Shrink(0)
	var b ui.Element
	cell.Children(func() {
		b = ui.ButtonBase(c.Key(key)).Size(gwcSwatch, gwcSwatch).Radius(gwcSwatch / 2).Label(label).Tooltip(label).
			Justify(ui.Center).AlignItems(ui.Center)
		edge := ui.RGBA(0, 0, 0, 0.1)
		if p.Dark {
			edge = ui.RGBA(255, 255, 255, 0.15)
		}
		b.Draw(func(pp *ui.Painter, r ui.Rect) {
			if selected {
				pp.Fill(ui.Rect{X: r.X - 4, Y: r.Y - 4, W: r.W + 8, H: r.H + 8}, p.Primary, r.W/2+4)
				pp.Fill(ui.Rect{X: r.X - 2, Y: r.Y - 2, W: r.W + 4, H: r.H + 4}, p.Background, r.W/2+2)
			}
			pp.Clip(r, r.W/2, func() { paint(pp, r) })
		})
		if paint != nil {
			b.Border(1, edge)
		}
	})
	return b
}

// gwcLoadThumbs decodes the preset swatches once, off the UI thread.
func (a *App) gwcLoadThumbs(c *ui.Context) {
	st := a.gwc()
	if st.thumbs != nil {
		return
	}
	st.thumbs = lzCapThumbs() // lz_gwcap.go: there on the first frame
	if len(st.thumbs) == len(gwcPresetIDs) {
		return
	}
	go func() {
		for _, id := range gwcPresetIDs {
			img := gwcPresetImage(id)
			if img == nil {
				continue
			}
			th := gwcThumb(img, 64)
			a.update(func() { st.thumbs[id] = ui.NewBitmap(th) })
		}
	}()
}

func (st *gwcState) setBg(bg gwcBackground) {
	st.opts.Background = bg
	gwcSavePrefs(st.opts)
}

func (a *App) gwcControls(c *ui.Context, p *theme.Palette, fg ui.Color) {
	st := a.gwc()
	ui.Column(c).Width(gwcControlsW).Shrink(0).Gap(gwcPadX).Padding(3.25, 0).Children(func() {
		// Background
		ui.Column(c).Children(func() {
			gwcLabel(c, p, i18n.T("capture.background", "Background")).Margin(0, 0, gwcGap, 0)
			bg := st.opts.Background
			var cells []func()
			for _, id := range gwcPresetIDs {
				cells = append(cells, func() {
					th := st.thumbs[id]
					sel := bg.Kind == "preset" && bg.ID == id
					b := gwcSwatchBox(c, p, "gwc-sw-"+id, id, sel, func(pp *ui.Painter, r ui.Rect) {
						if th != nil {
							pp.Image(th, r, ui.Cover)
						} else {
							pp.Fill(r, p.Muted, 0)
						}
					})
					if b.Clicked() {
						st.setBg(gwcBackground{Kind: "preset", ID: id})
					}
				})
			}
			solid := st.lastSolid
			if bg.Kind == "solid" {
				solid = bg.Color
			}
			cells = append(cells, func() {
				isSolid := bg.Kind == "solid"
				l := i18n.T("capture.customColor", "Custom color")
				col := tcC(solid)
				b := gwcSwatchBox(c, p, "gwc-sw-solid", l, isSolid, func(pp *ui.Painter, r ui.Rect) { pp.Fill(r, col, 0) })
				if !isSolid {
					b.Children(func() {
						// text-white/80 mix-blend-difference: light over dark
						// colours, dark over light ones.
						ic := lzCapPipette(col) // lz_gwcap.go
						ui.Icon(c, gwciPipette).Size(11, 11).TextColor(ic)
					})
				}
				if b.Clicked() {
					st.setBg(gwcBackground{Kind: "solid", Color: solid})
					st.solidPop.open = !st.solidPop.open
					st.solidPop.input = solid
				}
				if hex, ok := a.gwcPicker(c, p, b, &st.solidPop, solid); ok {
					st.lastSolid = hex
					st.setBg(gwcBackground{Kind: "solid", Color: hex})
				}
			})
			cells = append(cells, func() {
				l := i18n.T("capture.transparent", "Transparent")
				b := gwcSwatchBox(c, p, "gwc-sw-transparent", l, bg.Kind == "transparent", func(pp *ui.Painter, r ui.Rect) {
					sq := float32(8)
					for y := float32(0); y < r.H; y += sq {
						for x := float32(0); x < r.W; x += sq {
							if int(x/sq+y/sq)%2 == 0 {
								pp.Fill(ui.Rect{X: r.X + x, Y: r.Y + y, W: min(sq, r.W-x), H: min(sq, r.H-y)}, ui.RGBA(128, 128, 128, 0.16), 0)
							}
						}
					}
				})
				if b.Clicked() {
					st.setBg(gwcBackground{Kind: "transparent"})
				}
			})
			cells = append(cells, func() {
				l := i18n.T("capture.customImage", "Custom image")
				sel := bg.Kind == "wallpaper"
				th := st.wallThumb
				cell := ui.Box(c).Width(gwcCellW).Height(gwcSwatch).Shrink(0)
				cell.Children(func() {
					b := ui.ButtonBase(c.Key("gwc-sw-wall")).Size(gwcSwatch, gwcSwatch).Radius(gwcSwatch/2).Label(l).Tooltip(l).
						Justify(ui.Center).AlignItems(ui.Center).Border(1, p.MutedForeground.Alpha(0.4))
					if !sel {
						b.BorderStyle(ui.BorderDashed)
					}
					icFg := p.MutedForeground
					if b.Hovered() {
						icFg = p.Foreground
					}
					icFg = fadeColor(b, gwcFgKey{}, icFg, hoverDuration)
					b.Draw(func(pp *ui.Painter, r ui.Rect) {
						if sel {
							pp.Fill(ui.Rect{X: r.X - 4, Y: r.Y - 4, W: r.W + 8, H: r.H + 8}, p.Primary, r.W/2+4)
							pp.Fill(ui.Rect{X: r.X - 2, Y: r.Y - 2, W: r.W + 4, H: r.H + 4}, p.Background, r.W/2+2)
						}
						if th != nil {
							pp.Clip(r, r.W/2, func() { pp.Image(th, r, ui.Cover) })
						}
					})
					if th == nil {
						b.Children(func() { ui.Icon(c, gwciImagePlus).Size(13, 13).TextColor(icFg) })
					}
					switch {
					case b.DoubleClicked():
						a.gwcPickWallpaper()
					case b.Clicked():
						if st.wallpaper != nil {
							st.setBg(gwcBackground{Kind: "wallpaper"})
						} else {
							a.gwcPickWallpaper()
						}
					}
				})
			})
			ui.Column(c).Gap(gwcGap).Children(func() {
				for i := 0; i < len(cells); i += 5 {
					ui.Row(c).Gap(gwcGap).Children(func() {
						for _, f := range cells[i:min(i+5, len(cells))] {
							f()
						}
					})
				}
			})
			if st.wallpaper != nil && bg.Kind == "wallpaper" {
				lb := ui.ButtonBase(c).Margin(gwcGap, 0, 0, 0).AlignSelf(ui.Start).Label(i18n.T("capture.changeImage", "Change image…"))
				lf := p.MutedForeground
				if lb.Hovered() {
					lf = p.Foreground
				}
				lb.Children(func() {
					ui.Text(c, i18n.T("capture.changeImage", "Change image…")).FontSize(gwcHint).LineHeight(16.5 / 11).Underline().TextColor(lf)
				})
				if lb.Clicked() {
					a.gwcPickWallpaper()
				}
			}
		})
		// Padding
		ui.Column(c).Children(func() {
			ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Margin(0, 0, gwcGap, 0).Children(func() {
				gwcLabel(c, p, i18n.T("capture.padding", "Padding"))
				ui.Text(c, fmt.Sprintf("%dpx", st.opts.Padding)).FontSize(gwcHint).LineHeight(16.5 / 11).FontFeatures("tnum").
					TextColor(p.MutedForeground.Alpha(0.7))
			})
			if v, ok := g2Slider(c, p, float64(st.opts.Padding), gwcMinPadding, gwcMaxPadding, 4); ok {
				st.opts.Padding = min(gwcMaxPadding, max(gwcMinPadding, int(math.Round(v))))
				gwcSavePrefs(st.opts)
			}
		})
		// Shadow
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			gwcLabel(c, p, i18n.T("capture.shadow", "Shadow"))
			if sSwitch(c, p, i18n.T("capture.shadow", "Shadow"), st.opts.Shadow) {
				st.opts.Shadow = !st.opts.Shadow
				gwcSavePrefs(st.opts)
			}
		})
		// Privacy
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Column(c).MinWidth(0).Shrink(1).Padding(0, gwcGap, 0, 0).Children(func() {
				gwcLabel(c, p, i18n.T("capture.privacy", "Privacy"))
				ui.Text(c, i18n.T("capture.privacyHint", "Redact thread titles in the sidebar")).FontSize(gwcHint).LineHeight(gwcLhSnug).
					TextColor(p.MutedForeground.Alpha(0.6)).Margin(1.625, 0, 0, 0).TextAlign(ui.Start)
			})
			sw := ui.Box(c).Shrink(0)
			if st.capturing {
				sw.Opacity(0.5)
			}
			sw.Children(func() {
				if sSwitch(c, p, i18n.T("capture.privacy", "Privacy"), st.opts.Redact) && !st.capturing {
					st.opts.Redact = !st.opts.Redact
					gwcSavePrefs(st.opts)
					// Redaction is in the pixels, so a toggle needs a fresh grab.
					r := st.opts.Redact
					a.gwcRetake(&r)
				}
			})
		})
	})
}

func (a *App) gwcFooter(c *ui.Context, p *theme.Palette) {
	st := a.gwc()
	ui.Row(c).Padding(3.25, gwcPadX, 13, gwcPadX).Gap(gwcGap).AlignItems(ui.Center).Children(func() {
		if g5Button(c, p, g5Btn{v: g5Ghost, sm: true, icon: gwciRefreshCw, iconSize: 13, spin: st.capturing, disabled: st.capturing},
			i18n.T("capture.retake", "Retake")).Clicked() && !st.capturing {
			a.gwcRetake(nil)
		}
		ui.Box(c).Grow(1)
		off := st.exporting || st.raw == nil
		if g5Button(c, p, g5Btn{v: g5Outline, sm: true, icon: gwciSave, iconSize: 13, disabled: off}, i18n.T("capture.save", "Save…")).Clicked() && !off {
			a.gwcSave()
		}
		if g5Button(c, p, g5Btn{v: g5Primary, sm: true, icon: gwciCopy, iconSize: 13, disabled: off}, i18n.T("capture.copy", "Copy")).Clicked() && !off {
			a.gwcCopy()
		}
	})
}

// ---- colour popover ----

// gwcPicker is the Popover align="end" p-3 holding HexColorPicker
// (200×200: saturation over a 24px hue strip) and HexColorInput
// (h-8 w-full font-mono) gap-3 below. It returns a picked colour.
func (a *App) gwcPicker(c *ui.Context, p *theme.Palette, trig ui.Element, pk *gwcPop, value string) (string, bool) {
	if !strings.EqualFold(pk.hex, value) {
		h, s, v := tcHexToHSV(value)
		if s == 0 || v == 0 {
			h = pk.h
		}
		if v == 0 {
			s = pk.s
		}
		pk.h, pk.s, pk.v, pk.hex = h, s, v, value
	}
	out, changed := "", false
	emit := func(hex string) {
		out, changed = hex, true
		pk.hex = hex
	}
	shown := pk.pres.shown(pk.open)
	if !shown {
		return out, changed
	}
	open := pk.open
	ui.PopoverBase(c, trig, &shown, func(panel ui.Element) {
		_, wh := c.Size()
		ab := trig.Bounds()
		below := !(pk.ph > 0 && ab.Y+ab.H+4+pk.ph > wh)
		if below {
			panel.AttachTo(trig, ui.AnchorBottomRight, ui.AnchorTopRight).Margin(4, 0, 0, 0)
		} else {
			panel.AttachTo(trig, ui.AnchorTopRight, ui.AnchorBottomRight).Margin(0, 0, 4, 0)
		}
		popShadow(panel.Padding(9.75).Radius(radiusMd).Background(p.Popover).Border(1, p.Border).Gap(9.75).Column(), p)
		if h := panel.Bounds().H; h > 0 {
			pk.ph = h
		}
		if below {
			pk.pres.radix(panel, open, 0, -slide, 1, 0)
		} else {
			pk.pres.radix(panel, open, 0, slide, 1, 1)
		}
		panel.Children(func() {
			ui.Column(c).Width(200).Children(func() {
				sat := ui.Box(c.Key("sat")).Size(200, 176).Cursor(ui.CursorPointer)
				if sat.Pressed() && open {
					x, y, _ := sat.PointerPosition()
					pk.s, pk.v = float64(clamp01(x/200)), float64(1-clamp01(y/176))
					emit(tcHSVToHex(pk.h, pk.s, pk.v))
				}
				hue := tcHSVToHex(pk.h, 1, 1)
				sat.Children(func() {
					ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Radius(8, 8, 0, 0).Background(tcC(hue)).PassThrough()
					ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Radius(8, 8, 0, 0).PassThrough().
						LinearGradient(ui.LinearGradient{From: ui.RGBA(255, 255, 255, 1), To: ui.RGBA(255, 255, 255, 0), Angle: 90})
					ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Radius(8, 8, 0, 0).PassThrough().
						LinearGradient(ui.LinearGradient{From: ui.RGBA(0, 0, 0, 0), To: ui.RGBA(0, 0, 0, 1), Angle: 180})
					tcPointer(c, float32(pk.s)*200, (1-float32(pk.v))*176, 30.8, 26.4, tcC(tcHSVToHex(pk.h, pk.s, pk.v)))
				})
				hb := ui.Box(c.Key("hue")).Size(200, 24).Cursor(ui.CursorPointer)
				if hb.Pressed() && open {
					x, _, _ := hb.PointerPosition()
					pk.h = float64(clamp01(x/200)) * 360
					if pk.h >= 360 {
						pk.h = 359.999
					}
					emit(tcHSVToHex(pk.h, pk.s, pk.v))
				}
				var stops []ui.GradientStop
				for i, h := range []string{"#ff0000", "#ffff00", "#00ff00", "#00ffff", "#0000ff", "#ff00ff", "#ff0000"} {
					stops = append(stops, ui.GradientStop{Color: tcC(h), At: float32(i) / 6})
				}
				hb.Children(func() {
					ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Radius(0, 0, 8, 8).PassThrough().
						LinearGradient(ui.LinearGradient{Angle: 90, Stops: stops})
					tcPointer(c, float32(pk.h/360)*200, 12, 28, 24, tcC(hue))
				})
			})
			in := ui.TextInputBase(c.Key("hex"), &pk.input).Width(200).Height(26).Padding(3.25, 9.75).
				Font(theme.FontMono).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).
				Radius(radiusMd).Border(1, p.Input).Background(p.Background)
			if in.Focused() {
				in.BorderColor(p.Ring).InsetShadow(0, 0, 0, 2, p.Ring)
				if pk.input != pk.shownIn && tcHexInputRe.MatchString(pk.input) {
					emit("#" + strings.TrimPrefix(pk.input, "#"))
				}
			} else {
				pk.input = pk.hex
			}
			pk.shownIn = pk.input
		})
	})
	if open && !shown {
		pk.open = false
	}
	return out, changed
}
