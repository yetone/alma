package app

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A project's icon set from the sidebar, as an agent workspace's is
// (hds_wsicons.go): Change icon… in the project's menu opens the project
// card's icon popover under its header, and a picture from disk is one of
// the choices.

// pjSideIconOpen is Change icon… of a sidebar project's menu.
func (a *App) pjSideIconOpen(id string) {
	a.pj().card.ident = pjIdentState{pop: true, side: id}
}

// pjSideIconClose closes id's popover; false when it isn't open.
func (a *App) pjSideIconClose(id string) bool {
	st := &a.pj().card.ident
	if !st.pop || st.side != id {
		return false
	}
	st.pop = false
	return true
}

// pjSideIcon draws the popover at its project's header.
func (a *App) pjSideIcon(c *ui.Context, p *theme.Palette, ws *api.Workspace, header ui.Element) {
	if ws == nil || a.pj().card.ident.side != ws.ID {
		return
	}
	a.pjIconPopover(c, p, ws, header, ws.Icon != nil && *ws.Icon != "")
}

// pjIconPickHook stands in for the file picker in tests.
var pjIconPickHook func() string

// pjPickIconFile has the user pick a picture from disk as a project's icon.
func (a *App) pjPickIconFile(id string) {
	win, hook := a.win, pjIconPickHook
	go func() {
		path := ""
		if hook != nil {
			path = hook()
		} else {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Filters: []mygo.FileFilter{{Name: "Images", Extensions: hdsWsIconExts}}})
			if err != nil {
				log.Printf("project icon: %v", err)
			}
			if len(paths) > 0 {
				path = paths[0]
			}
		}
		if path == "" {
			return
		}
		raw, err := os.ReadFile(path)
		icon := ""
		if err == nil {
			icon, err = pjIconURL(raw, strings.EqualFold(filepath.Ext(path), ".svg"))
		}
		if err != nil {
			a.hdsFail("herdr.menu.iconFailed", "Couldn't change the icon: {{error}}", err)
			return
		}
		a.update(func() {
			if ws := a.sbWorkspace(id); ws != nil {
				a.pjSetIcon(ws, icon)
			}
		})
	}()
}

// pjIconPx is a kept icon's side: 16 points on any screen, 23 in the card.
const pjIconPx = 96

// pjIconURL is a picture as a project's icon: the whole of it in a small
// square PNG, a data: URL. An SVG goes as it is, for the server to draw.
func pjIconURL(raw []byte, svg bool) (string, error) {
	if svg {
		if img, err := ui.DecodeImage(raw); err != nil || img == nil {
			return "", errors.Join(err, image.ErrFormat)
		}
		return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(raw), nil
	}
	if b, ok := ux55ICO(raw); ok {
		raw = b
	}
	src, _, err := ui.DecodeUpright(raw)
	if err != nil {
		return "", err
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	side := max(w, h)
	if side <= 0 {
		return "", image.ErrFormat
	}
	if side > pjIconPx {
		w, h, side = max(1, w*pjIconPx/side), max(1, h*pjIconPx/side), pjIconPx
	}
	sq := image.NewRGBA(image.Rect(0, 0, side, side))
	at := image.Pt((side-w)/2, (side-h)/2)
	draw.Draw(sq, image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}, cmpScale(src, w, h), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, sq); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes()), nil
}
