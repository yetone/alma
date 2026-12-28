package app

// The Outputs panel's full view of one file, in the panel itself: a
// document rendered, a picture fitted to the panel, plain text as it is;
// a page opens in the dock's browser. Reading what an agent made should not
// mean opening an editor every time (Discord: xiaoyumuxi).

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	outViewNone = iota
	outViewMarkdown
	outViewText
	outViewImage
	outViewPage
)

// outViewKind is how the panel shows a file in full; outViewNone for one it
// leaves to the editor (a PDF, a spreadsheet, an archive, code).
func outViewKind(name string) int {
	switch strings.ToLower(strings.TrimPrefix(filepath.Ext(name), ".")) {
	case "md", "markdown", "mdx":
		return outViewMarkdown
	case "txt", "rst", "csv", "tsv", "log", "json", "jsonl", "yaml", "yml", "toml", "xml":
		return outViewText
	case "png", "jpg", "jpeg", "gif", "webp":
		return outViewImage
	case "html", "htm":
		return outViewPage
	}
	return outViewNone
}

// outViewOpen shows f in full: in the panel, or a page in the dock's
// browser. False when it cannot be shown here.
func (a *App) outViewOpen(st *outPanelSt, f outFile) bool {
	if f.abs == "" {
		return false
	}
	switch outViewKind(f.abs) {
	case outViewNone:
		return false
	case outViewPage:
		if a.artOpenAbsHTML(f.abs) {
			return true
		}
		st.viewKind = outViewText // no browser here: its source
	default:
		st.viewKind = outViewKind(f.abs)
	}
	st.view, st.viewLine = f.abs, f.line
	st.viewScroll = ui.ScrollState{}
	return true
}

func outHasAbs(files []outFile, abs string) bool {
	for i := range files {
		if files[i].abs == abs {
			return true
		}
	}
	return false
}

const outFullMax = 2 << 20

type outFull struct {
	text string
	err  bool
	done bool
}

var (
	outFullsMu sync.Mutex
	outFulls   = map[string]*outFull{}
)

// outFullText is a local text file, read in the background (the first
// 2 MB); done is false until it is, ok false for one that isn't text.
func (a *App) outFullText(abs string) (text string, done, ok bool) {
	fi, err := os.Stat(abs)
	if err != nil || fi.IsDir() {
		return "", true, false
	}
	key := abs + "\x00" + strconv.FormatInt(fi.ModTime().UnixNano(), 10)
	outFullsMu.Lock()
	defer outFullsMu.Unlock()
	e := outFulls[key]
	if e == nil {
		e = &outFull{}
		outFulls[key] = e
		go func() {
			var r outFull
			f, err := os.Open(abs)
			if err == nil {
				b, _ := io.ReadAll(io.LimitReader(f, outFullMax))
				f.Close()
				for k := 0; k < 3 && len(b) == outFullMax && !utf8.Valid(b); k++ {
					b = b[:len(b)-1] // a rune cut where the read stopped
				}
				r.text, r.err = string(b), !utf8.Valid(b)
			} else {
				r.err = true
			}
			r.done = true
			outFullsMu.Lock()
			*e = r
			outFullsMu.Unlock()
			a.update(func() {})
		}()
	}
	return e.text, e.done, e.done && !e.err
}

// outMdOptions is the markdown look of the Files tab's preview, without
// what needs the dock's workspace (its links and pictures).
func (a *App) outMdOptions(p *theme.Palette, st *outPanelSt) *markdown.Options {
	codeFont := a.uiCodeFont()
	if st.mdSet && st.mdDark == p.Dark && st.mdBg == p.Background && st.md.Theme != nil && st.md.Theme.CodeFont == codeFont {
		return &st.md
	}
	st.mdSet, st.mdDark, st.mdBg = true, p.Dark, p.Background
	th := markdown.DefaultTheme(p.UI())
	th.FontSize = textBody
	th.CodeFont = codeFont
	th.LineHeight = 1.4
	th.CodeLineHeight = 16.25 / textSm
	th.Text, th.Muted, th.Link, th.Strong = p.Foreground, p.MutedForeground, p.Primary, p.Foreground
	th.StrongWeight = 600
	th.CodeSize = textSm / textBody
	th.BlockSpacing = 1
	th.ItemSpacing = 0
	th.InsideMarkers = true
	th.Marker = p.Foreground
	th.ListPadding = 0.5
	th.ListItemPadding = 0.25
	th.Headings[0] = markdown.HeadingStyle{Size: 1.5, Weight: 600, Top: 0, Bottom: 0.5}
	th.Headings[1] = markdown.HeadingStyle{Size: 1.3, Weight: 600, Top: 1.25, Bottom: 0.5}
	th.Headings[2] = markdown.HeadingStyle{Size: 1.15, Weight: 600, Top: 1, Bottom: 0.5}
	fb1StreamdownMd(th, p) // fb1_markdown.go
	fg, muted := p.Foreground, p.MutedForeground
	st.md = markdown.Options{
		Theme:      th,
		Extensions: parser.Default | parser.ExtDollarMath,
		Math:       func(c *ui.Context, tex string) { msgMathBlock(c, tex, textBody, fg, muted, codeFont) },
		InlineMath: msgInlineMath(fg),
	}
	return &st.md
}

// outViewer is the panel while a file is open in it: a bar (back, the
// name, the editor, Finder) over the file.
func (a *App) outViewer(c *ui.Context, p *theme.Palette, st *outPanelSt, ops outOps) {
	abs := st.view
	name := filepath.Base(abs)
	ui.Column(c.Key("out-view")).Grow(1).FillWidth().FillHeight().MinHeight(0).Children(func() {
		ui.Row(c.Key("bar")).FillWidth().Height(35).Shrink(0).Padding(0, 6.5).Gap(3.25).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(.6)).Children(func() {
			ghost := ghostIcon{w: 26, radius: 7, icon: 14, fg: p.MutedForeground, hoverFg: p.Foreground}
			if ghost.build(c.Key("back"), p, luChevronLeft, i18n.T("common.back", "Back")).Clicked() {
				st.view = ""
			}
			ui.Text(c, name).Grow(1).Shrink(1).MinWidth(0).FontSize(textSm).LineHeight(lhSm).FontWeight(600).
				TextColor(p.Foreground).SingleLine().Ellipsis("…").TextAlign(ui.Start)
			ghost.icon = 13
			if webFileUI {
				if ops.download != nil && ghost.build(c.Key("download"), p, apIDownload, webDownloadLabel()).Clicked() {
					ops.download(outFile{abs: abs, path: abs})
				}
			} else {
				if ghost.build(c.Key("editor"), p, artFICode, i18n.T("herdr.chat.openInEditor", "Open in editor")).Clicked() {
					edID, _ := a.edFavorite()
					if err := edOpenAt(edID, abs, st.viewLine, 0); err != nil {
						a.showError(err.Error())
					}
				}
				if ops.reveal != nil {
					if ghost.build(c.Key("reveal"), p, artFIFolderOpen, artRevealLabel()).Clicked() {
						ops.reveal(outFile{abs: abs, path: abs})
					}
				}
			}
		})
		switch st.viewKind {
		case outViewImage:
			img := a.outImage(abs)
			ui.Box(c.Key("pic")).Grow(1).FillWidth().MinHeight(0).Padding(9.75).Clip().Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				if img == nil {
					outViewSpin(c, p)
					return
				}
				ui.Image(c.Key(abs), img).FillWidth().FillHeight().Fit(ui.Contain)
			})
		default:
			text, done, ok := a.outFullText(abs)
			if !done {
				ui.Box(c.Key("wait")).Grow(1).FillWidth().Justify(ui.Center).AlignItems(ui.Center).Children(func() { outViewSpin(c, p) })
				return
			}
			if !ok {
				outEmpty(c, p, i18n.T("artifactsUi.selectFileToPreview", "Select a file to preview"))
				return
			}
			ui.Scroll(c.Key("doc")).Grow(1).FillWidth().MinHeight(0).TrackScroll(&st.viewScroll).Children(func() {
				ui.Column(c).FillWidth().Padding(11.375, 13).Children(func() {
					if st.viewKind == outViewMarkdown {
						markdown.View(c, text, a.outMdOptions(p, st))
						return
					}
					ui.Text(c, text).Selectable().Font(theme.FontMono).FontSize(11).LineHeight(1.5).TextColor(p.Foreground).TextAlign(ui.Start)
				})
			})
		}
	})
}

func outViewSpin(c *ui.Context, p *theme.Palette) {
	ic := ui.Icon(c, artFILoader2).Size(16, 16).TextColor(p.MutedForeground)
	ic.TransformOrigin(0.5, 0.5).Spinning("spin", time.Second)
}
