package app

// The mermaid block's Expand and Annotate actions (mermaid-block.tsx
// handleExpand / handleAnnotate), after Copy in the hover toolbar.
//
// Expand opens the diagram as artifact `mermaid-inline-<hash>` in preview
// mode. The native artifact panel is another area's work: when it is
// wired, it sets polMerExpandHook and Expand routes there; until then a
// right-side panel here shows the diagram with the same zoom and pan.
//
// Annotate rasterizes the diagram on the reply's background at 2x and
// opens the Lightbox in Annotate & Edit with the source attached
// (mermaidSource), so the edit request rewrites the code. It shows only
// with a thread open (the TSX's threadId), with a spinner while busy.

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strconv"
	"time"
	"unicode/utf16"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// polMerExpandHook, when set by the artifact panel, opens a mermaid
// artifact (id, title, code) in preview mode and reports true.
var polMerExpandHook func(a *App, id, title, code string) bool

// polMerExpandState is the fallback panel's state.
type polMerExpandState struct {
	open       bool
	code       string
	dark       bool
	d          *merDiagram
	pres       presence
	zoom       float32
	panX, panY float32
}

type polMerKey struct{ n int }

// polMerHash is mermaid-block.tsx hashCode: djb2-xor over UTF-16 units,
// base 36.
func polMerHash(s string) string {
	h := int32(5381)
	for _, u := range utf16.Encode([]rune(s)) {
		h = int32(uint32(int64(h)*33)) ^ int32(u)
	}
	return strconv.FormatUint(uint64(uint32(h)), 36)
}

// polMerToolbar adds Expand and Annotate to the block's toolbar.
func (a *App) polMerToolbar(c *ui.Context, p *theme.Palette, d *merDiagram, code string, dark bool) {
	if merToolBtn(c, p, polMaximize2, i18n.T("infographic.expandDiagram", "Expand diagram"), false) {
		a.polMerExpand(code, dark)
	}
	if a.current == "" {
		if a.artHdMode() { // a herdr chat: shown, with why it can't (art_conv.go)
			_, why := a.artConv().supports(artActAnnotate)
			b := ui.ButtonBase(c).Size(19.5, 19.5).Radius(3.25).Label(i18n.T("chat.mermaidAnnotate.buttonTitle", "Annotate & Edit")).
				Justify(ui.Center).AlignItems(ui.Center)
			b.Children(func() { ui.Icon(c, polWand2).Size(11.375, 11.375).TextColor(p.MutedForeground) })
			a.artUnsupported(b, why)
		}
		return
	}
	st := a.pol()
	key := polMerHash(code)
	busy := st.merBusy[key]
	label := i18n.T("chat.mermaidAnnotate.buttonTitle", "Annotate & Edit")
	if busy {
		b := ui.ButtonBase(c).Size(19.5, 19.5).Radius(3.25).Label(label).Tooltip(label).Disabled(true).
			Justify(ui.Center).AlignItems(ui.Center).Opacity(0.4)
		b.Children(func() {
			ic := ui.Icon(c, polLoader2).Size(11.375, 11.375).TextColor(p.MutedForeground)
			ic.TransformOrigin(0.5, 0.5).Spinning("spin", time.Second)
		})
		return
	}
	if merToolBtn(c, p, polWand2, label, false) {
		a.polMerAnnotate(d, code, p.Background)
	}
}

func (a *App) polMerExpand(code string, dark bool) {
	id := "mermaid-inline-" + polMerHash(code)
	if polMerExpandHook != nil && polMerExpandHook(a, id, "Mermaid Diagram", code) {
		return
	}
	ex := &a.pol().merExp
	ex.open, ex.code, ex.dark, ex.d = true, code, dark, nil
	ex.zoom, ex.panX, ex.panY = 1, 0, 0
	a.update(func() {})
}

// polMerRaster draws d on bg at 2x with a 16px margin, as a PNG data URL.
func polMerRaster(d *merDiagram, bg ui.Color) string {
	const pad = 16
	w, h := int(d.w+2*pad+0.5), int(d.h+2*pad+0.5)
	img := ui.Render(func(c *ui.Context) {
		ui.Box(c).Size(float32(w), float32(h)).Background(bg).Draw(func(pt *ui.Painter, r ui.Rect) {
			d.draw(pt, r.X+pad, r.Y+pad)
		})
	}, w, h, 2)
	if img == nil {
		return ""
	}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func (a *App) polMerAnnotate(d *merDiagram, code string, bg ui.Color) {
	st := a.pol()
	key := polMerHash(code)
	if d == nil || st.merBusy[key] {
		return
	}
	st.merBusy[key] = true
	threadID := a.current
	// Off this frame, as the TSX's async rasterize.
	time.AfterFunc(0, func() {
		a.update(func() {
			defer delete(a.pol().merBusy, key)
			url := polMerRaster(d, bg)
			if url == "" {
				return
			}
			a.gwOpenLightboxAnnotate([]api.GwImage{{
				ID: "mermaid-" + key, MediaType: "image/png", Filename: "mermaid-diagram.png",
				ThreadID: threadID, URL: url, MermaidSource: code,
			}}, 0)
		})
	})
}

// polOverlays are this area's main-window overlays.
func (a *App) polOverlays(c *ui.Context, p *theme.Palette) {
	a.polMerPanel(c, p)
}

// polMerPanel is the fallback for the artifact panel's mermaid preview:
// a right-side sheet, the header ("Mermaid Diagram", close) over the
// diagram, dragging to pan, wheel-free zoom buttons as the inline block.
func (a *App) polMerPanel(c *ui.Context, p *theme.Palette) {
	ex := &a.pol().merExp
	if !ex.pres.shown(ex.open) {
		return
	}
	if ex.d == nil && ex.code != "" {
		ex.d, _ = merParse(ex.code, merPalette(p))
	}
	if ex.open && c.Shortcut(0, ui.KeyEscape) {
		ex.open = false
	}
	panel := ui.Column(c.Key(polMerKey{0})).Absolute().Top(0).Right(0).Bottom(0).Width(520).
		Background(p.Background).BorderWidth(0, 0, 0, 1).BorderColor(p.Border).AlignItems(ui.Stretch)
	v := ex.pres.progress(panel, ex.open, dialogDuration, twEaseOut)
	panel.Opacity(v).Translate(40*(1-v), 0)
	panel.Shadow(0, 10, 15, -3, ui.RGBA(0, 0, 0, 0.1))
	panel.Children(func() {
		ui.Row(c).Height(42.25).Padding(0, 9.75, 0, 13).AlignItems(ui.Center).Gap(6.5).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, i18n.T("nativeUi.mermaid.title", "Mermaid Diagram")).FontSize(textSm).FontWeight(500).TextColor(p.Foreground).MaxLines(1).Grow(1).TextAlign(ui.Start)
			const minZ, maxZ = 0.25, 4
			if merToolBtn(c, p, mdIcZoomOut, i18n.T("infographic.zoomOut", "Zoom out"), ex.zoom <= minZ) {
				ex.zoom = max(minZ, ex.zoom-0.25)
			}
			ui.Text(c, strconv.Itoa(int(ex.zoom*100+0.5))+"%").FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
				MinWidth(32.5).TextAlign(ui.Center).Unselectable()
			if merToolBtn(c, p, mdIcZoomIn, i18n.T("infographic.zoomIn", "Zoom in"), ex.zoom >= maxZ) {
				ex.zoom = min(maxZ, ex.zoom+0.25)
			}
			if merToolBtn(c, p, msgIcRotateCcw, i18n.T("infographic.resetView", "Reset view"), ex.zoom == 1 && ex.panX == 0 && ex.panY == 0) {
				ex.zoom, ex.panX, ex.panY = 1, 0, 0
			}
			mdDivider(c, p, 1.625)
			if merToolBtn(c, p, polX, i18n.T("common.close", "Close"), false) {
				ex.open = false
			}
		})
		body := ui.Column(c.Key(polMerKey{1})).Grow(1).Clip().Justify(ui.Center).AlignItems(ui.Center).Padding(19.5).
			Background(p.Background).Cursor(ui.CursorGrab)
		if dx, dy, ok := body.Dragged(); ok {
			ex.panX += dx
			ex.panY += dy
			body.Cursor(ui.CursorGrabbing)
		}
		d := ex.d
		body.Children(func() {
			if d == nil {
				ui.Text(c, ex.code).Font(theme.FontMono).FontSize(textXs).TextColor(p.MutedForeground)
				return
			}
			ui.Box(c).Width(d.w).Shrink(1).MinWidth(0).AspectRatio(d.w / d.h).Draw(func(pt *ui.Painter, r ui.Rect) {
				s := r.W / d.w
				view := ui.Scaling(s*ex.zoom, s*ex.zoom).Then(ui.Translation(ex.panX, ex.panY))
				pt.Transform(view, r.X+r.W/2, r.Y+r.H/2, func() {
					d.draw(pt, r.X+r.W/2-d.w/2, r.Y+r.H/2-d.h/2)
				})
			})
		})
	})
}
