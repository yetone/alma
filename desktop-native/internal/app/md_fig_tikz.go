package app

// TikZ and LaTeX fences. A practical TikZ subset is interpreted into SVG
// and rendered through ui.ParseSVG with a bounded cache; LaTeX fences
// without a picture render through the native KaTeX-metrics math block.

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/mdtikz"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type svgCacheVal struct {
	svg *ui.SVG
	ok  bool
}

var svgCache = newFigureSourceCache[string, svgCacheVal](64)

func cachedSVG(src string) (*ui.SVG, bool) {
	v := svgCache.cached(src, func() svgCacheVal {
		svg, err := ui.ParseSVG([]byte(src))
		if err != nil {
			return svgCacheVal{}
		}
		return svgCacheVal{svg: svg, ok: true}
	})
	return v.svg, v.ok
}

func mathFenceBlock(size float32, fg, muted ui.Color, mono string) func(c *ui.Context, b *markdown.CodeBlockView) {
	return func(c *ui.Context, b *markdown.CodeBlockView) {
		msgMathBlock(c, strings.TrimSpace(b.Code()), size, fg, muted, mono)
	}
}

func (a *App) tikzBlock(p *theme.Palette, size float32, fg, muted ui.Color, mono string, latex bool, fallback func(c *ui.Context, b *markdown.CodeBlockView)) func(c *ui.Context, b *markdown.CodeBlockView) {
	return func(c *ui.Context, b *markdown.CodeBlockView) {
		code := b.Code()
		if latex && !strings.Contains(code, `\begin{tikzpicture}`) && !strings.Contains(code, `\tikz`) {
			if mdtikz.LooksLikeMath(code) {
				msgMathBlock(c, strings.TrimSpace(code), size, fg, muted, mono)
				return
			}
			fallbackCode(c, b, fallback)
			return
		}
		svgSrc, ok := tikzRenderCached(code)
		if !ok {
			fallbackCode(c, b, fallback)
			return
		}
		svg, ok := cachedSVG(svgSrc)
		if !ok {
			fallbackCode(c, b, fallback)
			return
		}
		box := figureFrame(c, p)
		st := ui.Local(box, "figure-tikz", func() figureState {
			return *newFigureState()
		})
		box.Children(func() {
			title := "TikZ"
			if latex {
				title = "LaTeX · TikZ"
			}
			head := figureHeaderTagged(c, p, title, "Vector")
			head.Children(func() {
				active := 0
				if st.source {
					active = 1
				}
				if clicked := segmented(c, p, []string{"Preview", "Source"}, active); clicked >= 0 && clicked != active {
					st.source = clicked == 1
					c.Invalidate()
				}
				if copyButton(c, p, figCopied(c, st)) {
					copyAction(c, b, st)
				}
			})
			if st.source {
				sourceBody(c, b)
				return
			}
			stage := ui.Box(c).AlignSelf(ui.Stretch).MinWidth(0).Height(320).Clip()
			stage.Children(func() {
				sc := ui.ScrollBoth(c).AlignSelf(ui.Stretch).Height(320)
				azZoomInput(sc, &st.zoom, 0.5, 4, 0.25, true)
				sc.Children(func() {
					ui.Column(c).AlignItems(ui.Center).Justify(ui.Center).Padding(18).TextColor(fg).Children(func() {
						w, h := svg.Size()
						ui.Image(c, svg).Width(w * st.zoom).Height(h * st.zoom).Fit(ui.Contain)
					})
				})
				zoomHUD(c, p, &st.zoom, 0.5, 4, 0.25, st.zoom == 1, nil)
			})
		})
	}
}
