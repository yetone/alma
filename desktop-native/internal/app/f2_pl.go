package app

// The plugin UI host's v2 additions (server-patches/plugins-channel.patch):
// showQuickPick({canSelectMany}) answers an array of the checked values,
// and window.withProgress shows its task as a sonner loading toast that
// follows report({message, increment}) and, when cancellable, carries a
// Cancel that cancels the plugin's token. A closed channel takes the status
// bar items and progress toasts it put up with it, so a dead or restarted
// server leaves nothing stale behind.

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// f2PlCommandsTTL is usePluginCommands' refreshInterval: a command a
// plugin registers at runtime shows in the slash picker within 5s.
const f2PlCommandsTTL = 5 * time.Second

// ---- Status bar and progress on channel close ----

// f2PlReset runs (through a.update) when Connect starts a new channel: the
// old backend's status bar items go with it.
func (a *App) f2PlReset() {
	a.setPluginBots(nil)
	qwPlSetStatusBar(nil)
	a.plpReset() // plp_panel.go
}

// f2PlClosed runs on the UI thread when ch's socket session ends: the
// server died, restarted or was replaced. Its status bar items and its
// progress toasts are cleared; the next hello re-sends what is still live.
// The panels stay: that hello has the list, and the pages of those still in
// it keep what is on them.
func (a *App) f2PlClosed(ch *brPlChannel) {
	brPlMu.Lock()
	live := brPlChannels[a] == ch
	brPlMu.Unlock()
	if live {
		a.setPluginBots(nil)
		qwPlSetStatusBar(nil)
	}
	for id := range f2PlProgress[ch] {
		f2PlProgressEnd(ch, id)
	}
}

// ---- withProgress ----

// f2ToastLoading is toast.loading: sonner's spinner in the icon slot.
const f2ToastLoading toastKind = 200

type f2PlProgressShow struct {
	ProgressID  string   `json:"progressId"`
	PluginID    string   `json:"pluginId"`
	Title       string   `json:"title"`
	Cancellable bool     `json:"cancellable"`
	Message     string   `json:"message"`
	Percent     *float64 `json:"percent"`
}

type f2PlProgressToast struct {
	toast     *toastItem
	cancelled bool // the user pressed Cancel: later reports stay hidden
}

// f2PlProgress is each channel's live progress toasts by progressId (UI
// thread only).
var f2PlProgress = map[*brPlChannel]map[string]*f2PlProgressToast{}

// f2PlHandle takes the frames brPlHandle does not know.
func (a *App) f2PlHandle(ctx context.Context, ch *brPlChannel, ev api.Event) {
	switch ev.Type {
	case "plugin_progress_show":
		var d f2PlProgressShow
		if json.Unmarshal(ev.Data, &d) != nil || d.ProgressID == "" {
			return
		}
		a.f2PlProgressShow(ctx, ch, d)
	case "plugin_progress_end":
		var d struct {
			ProgressID string `json:"progressId"`
		}
		if json.Unmarshal(ev.Data, &d) != nil {
			return
		}
		f2PlProgressEnd(ch, d.ProgressID)
	default:
		a.plpHandle(ev) // plp_panel.go: the plugins' own pages
	}
}

func f2PlProgressDesc(d f2PlProgressShow) string {
	desc := d.Message
	if d.Percent != nil {
		pct := fmt.Sprintf("%d%%", int(math.Round(math.Max(0, math.Min(100, *d.Percent)))))
		if desc == "" {
			desc = pct
		} else {
			desc += " · " + pct
		}
	}
	return desc
}

func (a *App) f2PlProgressShow(ctx context.Context, ch *brPlChannel, d f2PlProgressShow) {
	m := f2PlProgress[ch]
	if m == nil {
		m = map[string]*f2PlProgressToast{}
		f2PlProgress[ch] = m
	}
	title := d.Title
	if title == "" {
		title = i18n.T("plugins.working", "Working…")
	}
	desc := f2PlProgressDesc(d)
	if pt := m[d.ProgressID]; pt != nil {
		if pt.cancelled {
			return
		}
		if pt.toast.removed.IsZero() {
			pt.toast.title, pt.toast.desc = title, desc
			return
		}
	}
	it := a.pushToast(f2ToastLoading, title, desc)
	it.left = time.Duration(math.MaxInt64 / 2) // until plugin_progress_end
	pt := &f2PlProgressToast{toast: it}
	m[d.ProgressID] = pt
	if d.Cancellable {
		id := d.ProgressID
		it.action = i18n.T("common.cancel", "Cancel")
		it.onAction = func() {
			pt.cancelled = true
			go func() {
				cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				_, _ = ch.client.F2PlCancelProgress(cctx, id)
			}()
		}
	}
}

// f2PlProgressEnd dismisses a task's toast (sonner's exit plays).
func f2PlProgressEnd(ch *brPlChannel, id string) {
	m := f2PlProgress[ch]
	pt := m[id]
	if pt == nil {
		return
	}
	delete(m, id)
	if len(m) == 0 {
		delete(f2PlProgress, ch)
	}
	if pt.toast.removed.IsZero() {
		pt.toast.removed = time.Now()
	}
}

// f2ToastLoader is sonner's .sonner-loading-wrapper in a toast's 16×16
// [data-icon] box: twelve 24%×8% bars at rotate(30°·i) translate(146%),
// each fading from 1 to .15 over 1.2s, a twelfth of a turn behind the
// previous one, in --gray11.
func f2ToastLoader(c *ui.Context, dark bool) {
	fg := ui.Hex("#6f6f6f") // hsl(0, 0%, 43.5%)
	if dark {
		fg = ui.Hex("#b4b4b4") // hsl(0, 0%, 70.6%)
	}
	box := ui.Box(c.Key("f2-loader")).Size(toastIconWidth, toastIconWidth).Shrink(0)
	// Each bar fades as it paints (no build a frame).
	t := box.PaintLoop("f2-spin", 1200*time.Millisecond, ui.Linear)
	box.Children(func() {
		const size = float32(toastIconWidth)
		bw, bh := size*0.24, size*0.08
		// left -10%, top -3.9% of a spinner whose corner is the box's
		// centre.
		cx, cy := size/2-size*0.10+bw/2, size/2-size*0.039+bh/2
		r := bw * 1.46
		for i := range 12 {
			th := float64(i) * math.Pi / 6
			x := cx + r*float32(math.Cos(th))
			y := cy + r*float32(math.Sin(th))
			// A twelfth of a turn behind the previous bar.
			fade := func(p *ui.Painter) float32 {
				ph := t(p) - float32(i)/12
				if ph < 0 {
					ph++
				}
				return 1 - 0.85*ph
			}
			ui.Box(c.Key(i)).Absolute().Left(x-bw/2).Top(y-bh/2).Size(bw, bh).Radius(bh/2).Background(fg).
				TransformOrigin(0.5, 0.5).Rotate(float32(i) * 30).PaintAlpha(fade)
		}
	})
}

// ---- showQuickPick({canSelectMany}) ----

type f2PlPickManyState struct {
	req     *qwPlQuickPickRequest
	last    qwPlQuickPickRequest
	respond func(values []any, ok bool)
	checked map[int]bool
	hovered int
	pres    presence
}

var f2PlPickMany f2PlPickManyState

// f2PlShowPickMany is brPlHandle's quick pick when canSelectMany is set.
func (a *App) f2PlShowPickMany(ctx context.Context, ch *brPlChannel, d brPlQuickPickShow) {
	req := qwPlQuickPickRequest{RequestID: d.RequestID, Title: d.Title, Placeholder: d.Placeholder}
	for _, it := range d.Items {
		req.Items = append(req.Items, qwPlQuickPickItem{Label: it.Label, Description: it.Description, Detail: it.Detail, Value: it.Value})
	}
	ch.shown[d.RequestID] = true
	st := &f2PlPickMany
	st.req, st.last, st.checked, st.hovered = &req, req, map[int]bool{}, -1
	st.respond = func(values []any, ok bool) {
		var v any
		if ok {
			v = values
		}
		a.brPlRespond(ctx, ch, d.RequestID, v)
	}
}

// f2PlPickManyDismiss is qwPlDismiss for the multi-select modal.
func f2PlPickManyDismiss(requestID string) {
	if r := f2PlPickMany.req; r != nil && r.RequestID == requestID {
		f2PlPickMany.req = nil
	}
}

// f2PlPickManyModal is the single-select modal of qw_pl_dialogs.go with a
// checkbox on each row and an OK footer: a click or Space toggles the
// highlighted row, Enter or OK answers the checked values in item order
// (an empty array when none is checked), Escape cancels (null).
func (a *App) f2PlPickManyModal(c *ui.Context, p *theme.Palette) {
	st := &f2PlPickMany
	open := st.req != nil
	r := st.last
	finish := func(ok bool) {
		if st.req == nil {
			return
		}
		if st.respond != nil {
			values := []any{}
			for i, it := range r.Items {
				if st.checked[i] {
					values = append(values, it.Value)
				}
			}
			st.respond(values, ok)
		}
		st.req = nil
		c.AnimationFrame() // play the exit
	}
	toggle := func(i int) {
		if st.checked == nil {
			st.checked = map[int]bool{}
		}
		st.checked[i] = !st.checked[i]
	}
	g3Dialog(c, p, "f2-pl-pick-many", &st.pres, open, func() { finish(false) }, func() {
		// The list holds the focus, not Cancel (the first button): Space
		// and Enter are the list's, not a button press.
		holder := ui.Column(c.Key("f2-pl-pick-many-body")).Focusable().AutoFocus()
		if open {
			// Every key is asked for each frame, so none waits on another.
			n := len(r.Items)
			down, up := holder.OverlayShortcut(0, ui.KeyDown), holder.OverlayShortcut(0, ui.KeyUp)
			space, enter := holder.OverlayShortcut(0, ui.KeySpace), holder.OverlayShortcut(0, ui.KeyEnter)
			switch {
			case n > 0 && down:
				st.hovered = (st.hovered + 1) % n
			case n > 0 && up:
				st.hovered = (st.hovered - 1 + n) % n
			case space && st.hovered >= 0 && st.hovered < n:
				toggle(st.hovered)
			case enter:
				finish(true)
			}
		}
		holder.Children(func() {
			ui.Column(c).Padding(13, 13, 6.5, 13).Gap(4.875).Children(func() {
				title := r.Title
				if title == "" {
					title = "Select options"
				}
				qwPlDialogTitle(c, p, title)
				if r.Placeholder != "" {
					qwPlDialogDesc(c, p, r.Placeholder)
				}
			})
			ui.Scroll(c.Key("f2-pl-pick-many-list")).MaxHeight(300).Children(func() {
				for i, it := range r.Items {
					row := ui.Row(c.Key(i)).Padding(6.5, 13).Gap(9.75).AlignItems(ui.Start).Cursor(ui.CursorPointer).
						Transition(colorFade(hoverDuration)).Label(it.Label)
					if row.Hovered() && open && st.hovered != i {
						st.hovered = i
					}
					if st.hovered == i || row.Hovered() {
						row.Background(p.Muted)
					}
					if open && row.Clicked() {
						toggle(i)
					}
					on := st.checked[i]
					row.Children(func() {
						box := ui.Box(c).Size(13, 13).Radius(4).Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
							Margin(2.5, 0, 0, 0)
						if on {
							box.Background(p.Primary).Border(1, p.Primary)
						} else {
							box.Border(1, p.Foreground.Alpha(0.5))
							if p.Dark {
								box.Background(p.Input.Alpha(0.3))
							}
						}
						box.Children(func() {
							if on {
								ui.Icon(c, siCheck).Size(11.375, 11.375).TextColor(p.PrimaryForeground)
							}
						})
						ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
							ui.Text(c, it.Label).FontSize(13).FontWeight(500).LineHeight(1.4).TextColor(g3DialogFg(p))
							if it.Description != "" {
								ui.Text(c, it.Description).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground)
							}
							if it.Detail != "" {
								ui.Text(c, it.Detail).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Margin(3.25, 0, 0, 0)
							}
						})
					})
				}
			})
			g3DialogFooter(c, func() {
				if g3Button(c, p, false, i18n.T("common.cancel", "Cancel"), false).Clicked() && open {
					finish(false)
				}
				if sButton(c, p, btnPrimary, i18n.T("common.ok", "OK"), false).Clicked() && open {
					finish(true)
				}
			})
		})
	})
}
