package app

// ---- ux55: Project icons in the sidebar ----
//
// T3Code shows each project's own favicon beside its name, found in the
// project (favicon.svg, public/favicon.ico, app/icon.png, the icon
// index.html links…). Alma's project tile showed only a letter, and even
// an app or site icon picked in the project card came out as the letter.
// The tile and the card now show the picked image, else the project's own
// icon; an emoji or the letter only when there is neither. The server finds
// it the way the Agents screen's workspace icons are found: app icons, logos
// and favicons wherever they are in the project.

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// ux55Fav holds each project's found favicon (a data: URL, "" for none),
// fetched once per path; a key present with no value is being fetched.
var ux55Fav = map[string]*string{}

// ux55FavAt is when each favicon was last asked for.
var ux55FavAt = map[string]time.Time{}

// ux55FavMu guards both maps: they are shared by every App in the
// process, and an App without a window runs its updates on the fetch
// goroutine.
var ux55FavMu sync.Mutex

const ux55FavTTL = 2 * time.Minute

// ux55Image is the picture ws's tile shows: the picked image icon, else
// the project's own favicon; nil for an emoji or the letter.
func (a *App) ux55Image(ws *api.Workspace) ui.ImageSource {
	img, _ := pjDataImage(a.ux55ImageURL(ws)) // an emoji is no image
	return img
}

// ux55ImageURL is that picture's data: URL, or the emoji picked for ws; ""
// for the letter.
func (a *App) ux55ImageURL(ws *api.Workspace) string {
	if ws == nil {
		return ""
	}
	if ws.Icon != nil && *ws.Icon != "" {
		return *ws.Icon
	}
	// The plain chats' folder is no project: a picture in it is one an agent
	// left there.
	if ws.IsTemporary || sbProjChats(ws) || ws.RemoteHostID != nil && *ws.RemoteHostID != "" || ws.Path == "" {
		return ""
	}
	key := ws.ID + "\x00" + ws.Path
	ux55FavMu.Lock()
	v, seen := ux55Fav[key]
	// An icon added to the project later shows up within ux55FavTTL,
	// without a restart; the old one stays meanwhile.
	stale := seen && v != nil && time.Since(ux55FavAt[key]) > ux55FavTTL
	if (!seen || stale) && a.client != nil {
		if !seen {
			ux55Fav[key] = nil
		}
		ux55FavAt[key] = time.Now()
		cl, ctx, id := a.client, a.ctx, ws.ID
		go func() {
			u, err := cl.WorkspaceFavicon(ctx, id)
			a.updateIf(func() bool { // the same answer as last time draws nothing
				ux55FavMu.Lock()
				defer ux55FavMu.Unlock()
				if err != nil {
					if !stale {
						delete(ux55Fav, key) // ask again next time
					}
					return false
				}
				ux55FavAt[key] = time.Now()
				shown := ""
				if old := ux55Fav[key]; old != nil {
					shown = *old
				}
				ux55Fav[key] = &u
				return shown != u
			})
		}()
	}
	ux55FavMu.Unlock()
	if v == nil {
		return ""
	}
	return *v
}

// ux55ICO is an .ico's largest picture as PNG: a PNG entry as it is, a
// 32- or 24-bit bitmap entry converted.
func ux55ICO(b []byte) ([]byte, bool) {
	if len(b) < 6 || binary.LittleEndian.Uint16(b[0:]) != 0 || binary.LittleEndian.Uint16(b[2:]) != 1 {
		return nil, false
	}
	n := int(binary.LittleEndian.Uint16(b[4:]))
	best, bestW, bestBpp := -1, 0, 0
	for i := 0; i < n && 6+16*(i+1) <= len(b); i++ {
		e := b[6+16*i:]
		w := int(e[0])
		if w == 0 {
			w = 256
		}
		bpp := int(binary.LittleEndian.Uint16(e[6:]))
		if w > bestW || w == bestW && bpp > bestBpp {
			best, bestW, bestBpp = i, w, bpp
		}
	}
	if best < 0 {
		return nil, false
	}
	e := b[6+16*best:]
	size, off := int(binary.LittleEndian.Uint32(e[8:])), int(binary.LittleEndian.Uint32(e[12:]))
	if off < 0 || size <= 0 || off+size > len(b) {
		return nil, false
	}
	d := b[off : off+size]
	if bytes.HasPrefix(d, []byte("\x89PNG")) {
		return d, true
	}
	if len(d) < 40 {
		return nil, false
	}
	hdr := int(binary.LittleEndian.Uint32(d[0:]))
	w := int(int32(binary.LittleEndian.Uint32(d[4:])))
	h := int(int32(binary.LittleEndian.Uint32(d[8:]))) / 2 // the XOR picture and the AND mask
	bpp := int(binary.LittleEndian.Uint16(d[14:]))
	if w <= 0 || h <= 0 || w > 1024 || h > 1024 || bpp != 32 && bpp != 24 || hdr < 40 {
		return nil, false
	}
	stride := (w*bpp + 31) / 32 * 4
	mstride := (w + 31) / 32 * 4
	px := d[hdr:]
	if len(px) < stride*h {
		return nil, false
	}
	mask := px[stride*h:]
	hasMask := len(mask) >= mstride*h
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	anyAlpha := false
	for y := 0; y < h; y++ {
		row := px[(h-1-y)*stride:]
		for x := 0; x < w; x++ {
			q := row[x*bpp/8:]
			a := uint8(255)
			if bpp == 32 {
				a = q[3]
				anyAlpha = anyAlpha || a != 0
			}
			img.SetNRGBA(x, y, color.NRGBA{q[2], q[1], q[0], a})
		}
	}
	if (bpp == 24 || !anyAlpha) && hasMask { // no alpha of its own: the AND mask cuts it out
		for y := 0; y < h; y++ {
			row := mask[(h-1-y)*mstride:]
			for x := 0; x < w; x++ {
				c := img.NRGBAAt(x, y)
				c.A = 255
				if row[x/8]&(0x80>>(x%8)) != 0 {
					c.A = 0
				}
				img.SetNRGBA(x, y, c)
			}
		}
	}
	var out bytes.Buffer
	if png.Encode(&out, img) != nil {
		return nil, false
	}
	return out.Bytes(), true
}
