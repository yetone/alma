package app

import (
	"encoding/base64"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// pjIdentState is ProjectIdentity: the icon popover (emoji / installed
// apps / website icon) and inline rename.
type pjIdentState struct {
	renaming, nameFocused bool
	name                  string

	pop     bool
	pres    presence
	view    string // "", "apps", "site"
	emojiQ  string
	emojiF  bool
	emoji   szEmojiState // the emoji-picker-react clone (sz_emojipicker.go)
	sz      szPjSubState // the sub-pages' state (sz_pj_sub.go)
	appsQ   string
	appsF   bool
	apps    []api.PjInstalledApp
	appsOK  bool // supported
	appsSt  int  // 0 idle, 1 loading, 2 loaded
	appIcon map[string]ui.ImageSource
	appReq  map[string]bool
	// appsLocal: the list came from this computer (pjLocalApps), so the
	// icons are drawn here too, kept as PNG bytes in appPNG for the pick.
	appsLocal bool
	appPNG    map[string][]byte
	site      string
	siteF     bool
	siteURL   string // fetched data URL
	siteSt    int    // 0 hint, 1 loading, 2 found, 3 none
	siteFor   string
}

// pjImgCache holds decoded data-URL icons.
var pjImgCache = map[string]ui.ImageSource{}

// pjDataImage decodes a data:image/...;base64 URL (cached).
func pjDataImage(u string) (ui.ImageSource, bool) {
	if src, ok := pjImgCache[u]; ok {
		return src, src != nil
	}
	var src ui.ImageSource
	if i := strings.Index(u, ","); strings.HasPrefix(u, "data:") && i > 0 {
		meta, data := u[:i], u[i+1:]
		var b []byte
		var err error
		if strings.Contains(meta, ";base64") {
			b, err = base64.StdEncoding.DecodeString(data)
		} else {
			var s string
			s, err = url.PathUnescape(data)
			b = []byte(s)
		}
		if err == nil {
			src, _ = ui.DecodeImage(b)
			if src == nil {
				if png, ok := ux55ICO(b); ok { // ux55_project_favicon.go
					src, _ = ui.DecodeImage(png)
				}
			}
		}
	}
	pjImgCache[u] = src
	return src, src != nil
}

// pjIdentity is the dialog header's ProjectIdentity row.
func (a *App) pjIdentity(c *ui.Context, p *theme.Palette, ws *api.Workspace) {
	st := &a.pj().card.ident
	T := i18n.T
	name := sbWsName(ws)
	icon := ""
	if ws.Icon != nil {
		icon = *ws.Icon
	}
	ui.Row(c.Key("ident")).AlignItems(ui.Center).Gap(6.5).Children(func() {
		// Icon trigger: a 28px tile (an image goes without the tile).
		trig := ui.ButtonBase(c.Key("icon")).Size(22.75, 22.75).Radius(6.5).Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
			Label(T("projectCard.changeIcon", "Change icon")).Tooltip(T("projectCard.changeIcon", "Change icon"))
		img, isImg := pjDataImage(icon)
		if !isImg && icon == "" { // ux55: the project's own favicon
			img = a.ux55Image(ws)
			isImg = img != nil
		}
		if !isImg {
			trig.Border(1, p.Foreground.Alpha(0.08)).Background(p.Foreground.Alpha(0.04))
			if trig.Hovered() {
				trig.Background(p.Foreground.Alpha(0.08))
			}
		}
		trig.Transition(colorFade(hoverDuration)).Children(func() {
			projSVG, projIconID, projManual := a.sbProjectIconSVG(ws)
			_, hlCol, hasHl := a.sbProjectHighlight(ws.ID)
			iconFg := p.MutedForeground
			if hasHl {
				iconFg = hlCol
			}
			if projManual {
				ui.Icon(c.Key("pj-ic-"+projIconID), projSVG).Size(14, 14).TextColor(iconFg)
				return
			}
			if isImg {
				ui.Image(c, img).Size(22.75, 22.75).Fit(ui.Contain).Radius(4.875)
				return
			}
			g, emoji := sbGlyph(ws, name)
			if emoji {
				ui.Text(c, g).FontSize(12.2).LineHeight(1)
			} else if projIconID != "folder" {
				ui.Icon(c.Key("pj-ic-"+projIconID), projSVG).Size(14, 14).TextColor(iconFg)
			} else {
				ui.Text(c, g).FontSize(9.75).FontWeight(600).LineHeight(1).TextColor(iconFg)
			}
		})
		if trig.Clicked() {
			st.pop = !st.pop
			st.view, st.emojiQ, st.emojiF, st.appsF, st.siteF = "", "", false, false, false
		}
		a.pjIconPopover(c, p, ws, trig, icon != "")

		if st.renaming {
			in := ui.TextInputBase(c.Key("rename"), &st.name).Height(22.75).Padding(0, 4.875).Radius(radiusSm).
				Border(1, p.Ring).Background(p.Background).TextColor(pjTitleColor(p)).FontSize(13).FontWeight(500).Grow(1)
			if !st.nameFocused {
				in.Focus()
				st.nameFocused = true
			}
			commit := func() {
				st.renaming = false
				if n := strings.TrimSpace(st.name); n != "" && n != ws.Name {
					a.pjPatchWorkspace(ws.ID, map[string]any{"name": n}, func(w *api.Workspace) { w.Name = n })
				}
			}
			in.OnTextKey(func(k ui.TextKey) bool {
				switch k.Key {
				case ui.KeyEnter:
					commit()
				case ui.KeyEscape:
					st.renaming = false
				default:
					return false
				}
				return true
			})
			if !in.Focused() && st.nameFocused && st.renaming && in.Bounds().W > 0 {
				commit()
			}
			return
		}
		nb := ui.ButtonBase(c.Key("name")).AlignItems(ui.Center).Gap(4.875).Shrink(1).Label(T("projectCard.rename", "Rename")).
			Tooltip(T("projectCard.rename", "Rename (the folder stays as it is)"))
		nb.Children(func() {
			ui.Text(c, name).FontSize(13).FontWeight(500).LineHeight(1.25).LetterSpacing(-0.325).TextColor(pjTitleColor(p)).
				MaxLines(1).Ellipsis("…").Shrink(1)
			ic := ui.Icon(c, pjiPencil).Size(9.75, 9.75).Shrink(0).TextColor(p.MutedForeground)
			ic.Opacity(fadeValue(ic, fgKey{}, map[bool]float32{true: 1, false: 0}[nb.Hovered()], hoverDuration))
		})
		if nb.Clicked() {
			st.renaming, st.nameFocused, st.name = true, false, name
		}
	})
}

// pjPatchWorkspace applies a workspace patch optimistically.
func (a *App) pjPatchWorkspace(id string, patch map[string]any, apply func(*api.Workspace)) {
	var old api.Workspace
	if w := a.sbWorkspace(id); w != nil {
		old = *w
		apply(w)
	}
	if a.client == nil {
		return
	}
	cl := a.client
	go func() {
		if err := cl.WSUpdateWorkspace(a.ctx, id, patch); err != nil {
			a.update(func() {
				if w := a.sbWorkspace(id); w != nil {
					*w = old
				}
				a.showError(pjErr(err))
			})
		}
	}()
}

func (a *App) pjSetIcon(ws *api.Workspace, v string) {
	st := &a.pj().card.ident
	st.pop = false
	var val any = v
	if v == "" {
		val = nil
	}
	a.pjPatchWorkspace(ws.ID, map[string]any{"icon": val}, func(w *api.Workspace) {
		if v == "" {
			w.Icon = nil
		} else {
			s := v
			w.Icon = &s
		}
	})
}

func (a *App) pjIconPopover(c *ui.Context, p *theme.Palette, ws *api.Workspace, trig ui.Element, hasIcon bool) {
	st := &a.pj().card.ident
	open := st.pop
	shown := st.pres.shown(open)
	if !shown {
		return
	}
	if open && st.appsSt == 0 && a.client != nil {
		st.appsSt = 1
		cl := a.client
		go func() {
			ok, apps, err := cl.PjInstalledApps(a.ctx)
			local := false
			if !ok || err != nil {
				if la, lerr := pjLocalApps(); lerr == nil && len(la) > 0 {
					ok, apps, err, local = true, la, nil, true
				}
			}
			a.update(func() {
				st.appsSt, st.appsOK, st.apps, st.appsLocal = 2, ok && err == nil, apps, local
			})
		}()
	}
	w, h := float32(322), float32(0) // 320 + the popover's border; the picker sets the height
	if st.view != "" {
		w, h = szPjSubW+2, szPjSubH+2 // sz_pj_sub.go
	}
	ui.PopoverBase(c, trig, &shown, func(panel ui.Element) {
		panel.AttachTo(trig, ui.AnchorTopStart, ui.AnchorBottomStart)
		pjPopPanel(panel, p, &st.pres, open, w)
		if h > 0 {
			panel.Height(h)
		}
		panel.Margin(6, 0, 0, 0).Children(func() { // sideOffset 6
			switch st.view {
			case "apps":
				a.szPjAppsView(c, p, ws) // sz_pj_sub.go
			case "site":
				a.szPjSiteView(c, p, ws) // sz_pj_sub.go
			default:
				a.szPjEmojiView(c, p, ws, hasIcon) // sz_pj.go
			}
		})
	})
	if st.pop && !shown {
		st.pop = false
	}
}
