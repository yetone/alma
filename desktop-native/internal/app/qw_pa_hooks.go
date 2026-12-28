package app

import (
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Prompt Apps (src/components/prompt-apps/*, src/pages/PromptAppRunnerWindow.tsx):
// the manager, editor and history dialogs over the main window, and one
// runner window per app (qw_pa_runner.go).

func init() {
	palHooks["open-prompt-apps-manager"] = func(a *App) { a.qwPaOpenManager() }
	palPromptAppRunner = func(a *App, app api.PalPromptApp) { a.qwPaOpenRunner(app.ID) }
}

// qwPaState is the main window's Prompt Apps state. It lives beside App
// (keyed by it) so the port adds no field to the shared App struct.
type qwPaState struct {
	mgrOpen bool
	mgrPres presence
	apps    []api.QwPaApp
	loaded  bool
	loading bool
	err     string

	// drag reorder: the dragged id, where the press started, how far the
	// pointer moved, and the order when it started.
	dragID    string
	dragStart int
	dragDY    float32
	dragOrig  []string
	dragSeen  bool
	dragGhost szPaGhost // the drag image (sz_pa_manager.go)

	ed     *qwPaEditor
	edOpen bool
	edPres presence

	hist     *qwPaHist
	histOpen bool
	histPres presence

	runners map[string]*qwPaRunner
}

var (
	qwPaMu     sync.Mutex
	qwPaStates = map[*App]*qwPaState{}
)

func (a *App) qwPa() *qwPaState {
	qwPaMu.Lock()
	defer qwPaMu.Unlock()
	s := qwPaStates[a]
	if s == nil {
		s = &qwPaState{runners: map[string]*qwPaRunner{}}
		qwPaStates[a] = s
	}
	return s
}

// qwPaOverlays draws the main window's Prompt Apps dialogs.
func (a *App) qwPaOverlays(c *ui.Context, p *theme.Palette) {
	qwPaMu.Lock()
	s := qwPaStates[a]
	qwPaMu.Unlock()
	if s == nil {
		return
	}
	a.qwPaManager(c, p, s)
	a.qwPaEditorDialog(c, p, s)
	if s.hist != nil {
		h := s.hist
		qwPaHistoryDialog(c, p, a, a.rcRoot(), h, &s.histPres, s.histOpen, func() { s.histOpen = false }, func(threadID string) {
			// In the manager: close the dialog and open the chat.
			s.histOpen = false
			a.navigate(threadID)
		}, nil)
	}
}

// qwPaRefresh reloads the manager's list and the menus' copy, which
// re-registers the global prompt-app shortcuts (menusAppsChanged) — the
// promptAppRunner.registerShortcut IPC's job.
func (a *App) qwPaRefresh() {
	s := a.qwPa()
	cl := a.client
	if cl == nil || s.loading {
		a.pmLoadApps(true)
		return
	}
	s.loading = true
	go func() {
		apps, err := cl.QwPaList(a.ctx)
		a.update(func() {
			s.loading = false
			s.loaded = true
			if err != nil {
				s.err = err.Error()
				return
			}
			s.err = ""
			if s.dragID == "" {
				s.apps = apps
			}
		})
	}()
	a.pmLoadApps(true)
}

func (a *App) qwPaOpenManager() {
	s := a.qwPa()
	s.mgrOpen = true
	a.qwPaRefresh()
	a.cmpLoadModels()
}

// ---- dialog kit ----

type qwPaDialogKey struct{}

// qwPaDialog is ui/dialog.tsx's DialogContent (g3Dialog) at a given
// max-w and max-h (vh fraction). fn builds the panel's column.
func qwPaDialog(c *ui.Context, p *theme.Palette, key string, pres *presence, open bool, width, maxH float32, onClose func(), fn func()) {
	if !pres.shown(open) {
		return
	}
	ww, wh := c.Size()
	ui.Overlay(c, func() {
		root := ui.Box(c.Key(key)).Absolute().Left(0).Top(0).Right(0).Bottom(0)
		if open {
			root.Modal()
		} else {
			root.PassThrough()
		}
		v := pres.progress(root, open, dialogDuration, cssEaseOut)
		if open && root.OverlayShortcut(0, ui.KeyEscape) {
			onClose()
		}
		root.Children(func() {
			back := ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0)
			dnFrostFade(back, v, 3, ui.RGBA(0, 0, 0, 0.3)) // dn_modal.go: the panel fades, not the root
			if open && back.Clicked() {
				onClose()
			}
			w := min(width, ww-26)
			bg, fg, edge := ui.Hex("#ffffff"), ui.Hex("#1e2939"), ui.Hex("#e5e7eb").Alpha(0.6)
			shadow := ui.RGBA(0, 0, 0, 0.25)
			if p.Dark {
				bg, fg, edge = ui.Hex("#262626"), ui.Hex("#f3f4f6"), ui.Hex("#404040").Alpha(0.5)
				shadow = ui.RGBA(0, 0, 0, 0.3)
			}
			panel := ui.Column(c.Key("panel"))
			h := panel.LayoutBounds().H
			panel.Absolute().Left((ww-w)/2).Top((wh-h)/2).Width(w).MaxHeight(wh*maxH).Radius(radiusXl).Border(1, edge).Background(bg).
				TextColor(fg).Shadow(n1DlgShadow(p.Dark, shadow)).TransformOrigin(0.5, 0.5).Clip()
			pres.dialogPanel(panel, open)
			panel.Children(fn)
		})
	})
}

// qwPaConfirm is window.confirm: a native OK / Cancel question on win.
func qwPaConfirm(a *App, win *mygo.Window, msg string, fn func()) {
	go func() {
		r, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent:  win,
			Type:    mygo.MessageQuestion,
			Message: msg,
			Buttons: []string{i18n.T("common.ok", "OK"), i18n.T("common.cancel", "Cancel")},
		})
		if err != nil || r.Button != 0 {
			return
		}
		a.update(fn)
	}()
}

// qwPaGhost is Button variant="ghost" size="sm" className="h-7 w-7 p-0"
// holding one icon (hover bg-muted/50).
func qwPaGhost(c *ui.Context, p *theme.Palette, icon *ui.SVG, iconSize, box float32, label string, fg ui.Color, disabled bool) ui.Element {
	b := ui.ButtonBase(c).Size(box, box).Radius(swCardRadius).Justify(ui.Center).AlignItems(ui.Center).Label(label).Shrink(0).Disabled(disabled)
	if label != "" {
		b.Tooltip(label)
	}
	if b.Hovered() && !disabled {
		b.Background(rowHover(p))
	}
	if disabled {
		b.Opacity(0.3)
	}
	b.Transition(colorFade(hoverDuration))
	return b.Children(func() { ui.Icon(c, icon).Size(iconSize, iconSize).TextColor(fg) })
}

// qwPaSmallGhost is Button variant="ghost" size="sm" className="gap-1 h-7
// text-xs": an icon and a label.
func qwPaSmallGhost(c *ui.Context, p *theme.Palette, icon *ui.SVG, label string) ui.Element {
	b := ui.ButtonBase(c).Height(22.75).Padding(0, 8.45).Radius(swCardRadius).Gap(3.25).AlignItems(ui.Center).Label(label).Shrink(0)
	if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Transition(colorFade(hoverDuration))
	return b.Children(func() {
		ui.Icon(c, icon).Size(12, 12).TextColor(p.Foreground).Shrink(0)
		if label != "" {
			ui.Text(c, label).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.Foreground).MaxLines(1)
		}
	})
}

// qwPaDots are the three bouncing dots (animate-bounce, staggered -0.3s
// and -0.15s): size s, color col.
func qwPaDots(c *ui.Context, s, gap float32, col ui.Color) {
	ui.Row(c).Gap(gap).AlignItems(ui.Center).Height(s * 2).Children(func() {
		for i := 0; i < 3; i++ {
			d := ui.Box(c.Key(i)).Size(s, s).Radius(s / 2).Background(col)
			// Each dot on its own phase, moved as it paints (no build a
			// frame).
			l := d.PaintLoop("bounce", time.Second, ui.Linear)
			d.PaintTranslate(func(p *ui.Painter, _ ui.Rect) (float32, float32) {
				t := l(p) + float32(2-i)*0.15
				for t >= 1 {
					t--
				}
				// bounce: translateY(-25%) at 0/100%, 0 at 50%.
				k := float32(0)
				if t < .5 {
					k = 1 - t*2
				} else {
					k = (t - .5) * 2
				}
				return 0, -s * 0.25 * k
			})
		}
	})
}
