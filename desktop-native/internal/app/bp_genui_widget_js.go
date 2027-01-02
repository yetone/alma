//go:build js

package app

import (
	"fmt"
	"math"
	"sync/atomic"
	"syscall/js"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A completed widget needs a real browsing context. MyGo's Web backend
// paints the chat on a canvas and has no native WebViews.
type bpgFrame struct {
	el       js.Value
	resize   js.Func
	load     js.Func
	app      *App
	token    string
	zoom     float32
	verified atomic.Bool
	gone     bool
}

const (
	// bpgVerifyTimeout bounds how long a loaded but unverified widget document
	// may stay hidden before the frame is dropped as an unexpected navigation.
	bpgVerifyTimeout = time.Second
	// bpgReadyTimeout bounds a widget document that never reaches
	// DOMContentLoaded/load (e.g. a hanging blocking script).
	bpgReadyTimeout = 10 * time.Second
)

func (f *bpgFrame) destroy() {
	if f == nil || f.gone {
		return
	}
	f.gone = true
	el := f.el
	el.Call("removeEventListener", "load", f.load)
	f.load.Release()
	js.Global().Call("removeEventListener", "message", f.resize)
	f.resize.Release()
	el.Call("remove")
}

// Only a box painted this frame may cover the canvas. Keep its document
// alive across scrolls until the normal widget sweep destroys it.
func (a *App) bpgHideFrames() {
	st := a.bpg()
	st.framesOK = false
	for _, w := range st.widgets {
		if w.frame != nil {
			w.frame.el.Get("style").Set("visibility", "hidden")
		}
	}
}

// bpgShowFrames allows the main window's frames to show when nothing is
// layered above the canvas: not a modal, menu, popover, toast, content
// overlay or the Settings window. Called at the end of the main View build,
// after every overlay of the frame has been built.
func (a *App) bpgShowFrames(c *ui.Context) {
	if c == nil || c.OverlayVisible() || a.bpgOverlayUp() || a.sw.win != nil {
		return
	}
	a.bpg().framesOK = true
}

func (a *App) bpgWebPage(c *ui.Context, p *theme.Palette, key, owner, title, html string, t bpgThemeSnap) {
	w := a.bpgWidget(key, owner)
	if w.blocked {
		h := a.bpg().heights[key]
		if h == 0 {
			h = 200
		}
		msg := i18n.T("chat.widgetBlocked", "Widget blocked: it tried to open another page.")
		ui.Column(c.Key("bpg-view")).Height(h).Padding(13).Gap(8).Justify(ui.Center).AlignItems(ui.Center).
			Radius(12.125).Border(1, p.Border.Alpha(0.6)).Background(p.Muted.Alpha(0.3)).Role(ui.RoleStatus).Label(msg).
			Children(func() {
				ui.Text(c, msg).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).TextAlign(ui.Center)
				if ui.ButtonBase(c.Key("bpg-retry")).Padding(4, 10).Radius(radiusMd).Border(1, p.Border).
					Label(i18n.T("common.retry", "Retry")).Clicked() {
					w.blocked, w.fullHTML, w.frame = false, "", nil
					a.update(func() {})
				}
			})
		return
	}
	if w.frame == nil || w.fullHTML != html {
		w.frame.destroy()
		w.fullHTML, w.theme = html, t
		w.frame = w.newFrame(bpgFullDoc(html, t), title, c.Zoom(), bpgNonce())
	} else if w.theme != t {
		w.theme = t
		w.frame.sendTheme(t) // same document, updated in place: keep its state
	}
	z := c.Zoom()
	if z <= 0 {
		z = 1
	}
	w.frame.zoom = z
	h := a.bpg().heights[key]
	if h == 0 {
		h = 200
	}
	ui.Box(c.Key("bpg-view")).Height(h).Draw(w.frame.draw)
}

func (w *bpgWidget) newFrame(doc, title string, zoom float32, token string) *bpgFrame {
	win := js.Global()
	d := win.Get("document")
	el := d.Call("createElement", "iframe")
	el.Call("setAttribute", "sandbox", "allow-scripts")
	el.Set("referrerPolicy", "no-referrer")
	if title == "" {
		title = "Widget"
	}
	el.Set("title", title)
	el.Get("style").Set("cssText", "position:fixed;border:0;visibility:hidden")
	f := &bpgFrame{el: el, app: w.a, token: token, zoom: zoom}
	// No native bridge, navigation or prompt dispatch from untrusted HTML.
	f.resize = js.FuncOf(func(_ js.Value, args []js.Value) any {
		e := args[0]
		data := e.Get("data")
		if data.Type() != js.TypeObject {
			return nil
		}
		typ := data.Get("type").String()
		// pagehide fires while the frame is leaving; its source may no longer
		// compare equal, so its secret token alone identifies the document.
		if typ == "alma-leave" {
			if tk := data.Get("token"); tk.Type() == js.TypeString && tk.String() == f.token {
				bpgBlockFrame(w, f)
			}
			return nil
		}
		if !e.Get("source").Equal(el.Get("contentWindow")) || e.Get("origin").String() != "null" {
			return nil
		}
		switch typ {
		case "widget-resize":
			height := data.Get("height")
			if height.Type() != js.TypeNumber || math.IsNaN(height.Float()) || math.IsInf(height.Float(), 0) {
				return nil
			}
			if el.Get("style").Get("visibility").String() == "hidden" {
				return nil
			}
			h := float32(max(50, min(height.Float()+8, 4000)))
			w.a.updateIf(func() bool {
				if w.gone || w.frame != f || !f.verified.Load() || !w.a.bpg().framesOK || w.a.bpg().heights[w.key] == h {
					return false
				}
				w.a.bpg().setHeight(w.key, h)
				return true
			})
		case "alma-ready", "alma-checked":
			if tk := data.Get("token"); tk.Type() != js.TypeString || tk.String() != f.token {
				return nil
			}
			if f.verified.CompareAndSwap(false, true) {
				w.a.updateIf(func() bool {
					return !w.gone && w.frame == f && !w.blocked
				})
			}
			if typ == "alma-ready" {
				w.a.updateIf(func() bool {
					if w.gone || w.frame != f {
						return false
					}
					f.sendTheme(w.theme)
					return false
				})
			}
		}
		return nil
	})
	// A sandboxed frame may navigate itself; CSP does not survive that
	// navigation. The boot script reports pagehide with its secret token
	// (removed from the DOM before widget scripts run), and a load without a
	// verified srcdoc is challenged for that token and dropped on timeout.
	var loads atomic.Int32
	f.load = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if loads.Add(1) > 1 {
			bpgBlockFrame(w, f)
			return nil
		}
		if f.verified.Load() {
			return nil
		}
		el.Get("style").Set("visibility", "hidden")
		el.Get("contentWindow").Call("postMessage", map[string]any{"type": "alma-check"}, "*")
		time.AfterFunc(bpgVerifyTimeout, func() {
			w.a.updateIf(func() bool {
				if w.gone || w.frame != f || f.verified.Load() || w.blocked {
					return false
				}
				w.blocked = true
				w.frame = nil
				f.destroy()
				return true
			})
		})
		return nil
	})
	// A document that never reaches DOMContentLoaded or load must not stay
	// invisible forever.
	time.AfterFunc(bpgReadyTimeout, func() {
		w.a.updateIf(func() bool {
			if w.gone || w.frame != f || f.verified.Load() || w.blocked {
				return false
			}
			w.blocked = true
			w.frame = nil
			f.destroy()
			return true
		})
	})
	win.Call("addEventListener", "message", f.resize)
	el.Call("addEventListener", "load", f.load)
	el.Set("srcdoc", bpgWebDoc(doc, token))
	// Keep frames in the main window's stack position: above its canvas but
	// below any other .mygo-window appended later (quick chat, new windows).
	if main := d.Call("querySelector", ".mygo-window"); !main.IsNull() {
		if parent := main.Get("parentNode"); !parent.IsNull() {
			parent.Call("insertBefore", el, main.Get("nextSibling"))
			return f
		}
	}
	d.Get("body").Call("appendChild", el)
	return f
}

// bpgBlockFrame removes a frame whose widget tried to leave its document and
// replaces it with a blocked placeholder.
func bpgBlockFrame(w *bpgWidget, f *bpgFrame) {
	f.el.Call("remove")
	w.a.updateIf(func() bool {
		if w.gone || w.frame != f || w.blocked {
			return false
		}
		w.blocked = true
		w.frame = nil
		f.destroy()
		return true
	})
}

// bpgNonce is the secret a widget document's boot script keeps to prove it
// is still the original srcdoc document after a load or pagehide.
func bpgNonce() string {
	win := js.Global()
	b := win.Get("Uint8Array").New(16)
	win.Get("crypto").Call("getRandomValues", b)
	const hex = "0123456789abcdef"
	out := make([]byte, 32)
	for i := 0; i < 16; i++ {
		v := b.Index(i).Int()
		out[i*2], out[i*2+1] = hex[v>>4], hex[v&15]
	}
	return string(out)
}

func (f *bpgFrame) sendTheme(t bpgThemeSnap) {
	if f == nil || f.gone || f.el.IsUndefined() {
		return
	}
	f.el.Get("contentWindow").Call("postMessage", map[string]any{
		"type": "alma-theme",
		"dark": t.dark,
		"css":  bpgThemeRules(t),
	}, "*")
}

func (f *bpgFrame) draw(p *ui.Painter, r ui.Rect) {
	if f == nil || f.gone {
		return
	}
	style := f.el.Get("style")
	if f.app == nil || !f.app.bpg().framesOK || !f.verified.Load() {
		style.Set("visibility", "hidden")
		return
	}
	z := f.zoom
	if z <= 0 {
		z = 1
	}
	v := p.Visible()
	style.Set("cssText", fmt.Sprintf("position:fixed;border:0;left:%gpx;top:%gpx;width:%gpx;height:%gpx;transform:scale(%g);transform-origin:0 0;clip-path:inset(%gpx %gpx %gpx %gpx)",
		r.X*z, r.Y*z, r.W, r.H, z, max(0, v.Y-r.Y), max(0, r.X+r.W-v.X-v.W), max(0, r.Y+r.H-v.Y-v.H), max(0, v.X-r.X)))
}
