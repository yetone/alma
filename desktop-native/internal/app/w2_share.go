package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// w2SharePic is one attachment image fetched for the share export.
type w2SharePic struct {
	bmp  *ui.Bitmap
	done bool
}

// w2SharePics caches the export's non-data images by address;
// w2ShareGen counts arrivals, so the preview's signature changes and it
// is drawn again once an image is in.
var (
	w2SharePics = map[string]*w2SharePic{}
	w2ShareGen  int
)

// w2ShareImage is ExportMessage's <img src={url}> for any address: a
// data: URL decodes at once; a server route (/api/attachments/…), a web
// address or a file on disk is fetched once (msgFetchImage) and is nil
// until it is in.
func (a *App) w2ShareImage(u string) *ui.Bitmap {
	if b := qwShareDataImage(u); b != nil {
		return b
	}
	if pic := w2SharePics[u]; pic != nil {
		return pic.bmp
	}
	pic := &w2SharePic{}
	w2SharePics[u] = pic
	ws := ""
	if w := a.cvThreadWorkspace(); w != nil {
		ws = w.Path
	}
	client, ctx := a.client, a.ctx
	go func() {
		var bmp *ui.Bitmap
		if raw, err := msgFetchImage(ctx, client, u, ws); err == nil {
			if src, err := ui.DecodeImage(raw); err == nil {
				bmp, _ = src.(*ui.Bitmap)
			}
		}
		a.qwShareUpdate(func() {
			pic.bmp, pic.done = bmp, true
			if bmp != nil {
				w2ShareGen++
			}
		})
	}()
	return nil
}

// w2ShareUserMD is the user branch's <Response>: the conversation's
// markdown in the bubble's colour.
var w2ShareUserMD struct {
	o    markdown.Options
	th   markdown.Theme
	from *markdown.Theme
	fg   ui.Color
}

func (a *App) w2ShareUserOptions(p *theme.Palette, md *markdown.Options) *markdown.Options {
	u := &w2ShareUserMD
	if u.from == md.Theme && u.fg == p.ChatUserFg && md.Theme != nil {
		return &u.o
	}
	msgCopyOptions(&u.o, md)
	u.o.Reveal, u.o.Block, u.o.Overlay = nil, nil, nil
	if md.Theme != nil {
		u.th = *md.Theme
		u.th.Text, u.th.Strong = p.ChatUserFg, p.ChatUserFg
		u.o.Theme = &u.th
	}
	fg, muted, codeFont := p.ChatUserFg, p.MutedForeground, a.uiCodeFont()
	u.o.Math = func(c *ui.Context, tex string) { msgMathBlock(c, tex, textBody, fg, muted, codeFont) }
	u.o.InlineMath = msgInlineMath(fg)
	u.from, u.fg = md.Theme, p.ChatUserFg
	return &u.o
}

// w2ShareUserText draws the user bubble with its text as markdown.
func (a *App) w2ShareUserText(c *ui.Context, p *theme.Palette, md *markdown.Options, text string) {
	o := a.w2ShareUserOptions(p, md)
	ui.Column(c).Padding(9.75, 13).Radius(24, 4, 24, 24).
		Background(p.ChatUserBg).TextColor(p.ChatUserFg).MaxWidthPercent(80).Children(func() { markdown.View(c, text, o) })
}
