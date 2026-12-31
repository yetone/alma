package app

import (
	"strconv"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// c2PaRunnerTitle is PromptAppRunnerWindow's document.title:
// "<emoji> <name> - Alma", 📝 when the app has no icon.
func c2PaRunnerTitle(app *api.QwPaApp) string {
	return qwPaIcon(app.Icon) + " " + app.Name + " - Alma"
}

var c2PaSeq struct {
	sync.Mutex
	last int64
}

// c2PaRunnerKey is main.ts's windowId `${id}-${Date.now()}`: every
// launch gets a window of its own (two in one millisecond still differ).
func c2PaRunnerKey(id string) string {
	c2PaSeq.Lock()
	defer c2PaSeq.Unlock()
	ms := time.Now().UnixMilli()
	if ms <= c2PaSeq.last {
		ms = c2PaSeq.last + 1
	}
	c2PaSeq.last = ms
	return id + "-" + strconv.FormatInt(ms, 10)
}

// ---- shortcuts ----

var c2PaSaved struct {
	sync.Mutex
	m map[string]string
}

// c2PaMarkSaved is PromptAppEditor's save: registerShortcut(id) whenever
// the saved app has a shortcut, enabled or not, for the rest of the run
// (main.ts registers only enabled apps at startup).
func c2PaMarkSaved(app *api.QwPaApp) {
	if app == nil {
		return
	}
	c2PaSaved.Lock()
	defer c2PaSaved.Unlock()
	if c2PaSaved.m == nil {
		c2PaSaved.m = map[string]string{}
	}
	if app.Shortcut != nil && *app.Shortcut != "" {
		c2PaSaved.m[app.ID] = *app.Shortcut
	} else {
		delete(c2PaSaved.m, app.ID)
	}
}

// c2PaKeepShortcut reports whether a disabled app's shortcut stays
// registered because the editor saved it this run.
func c2PaKeepShortcut(id, acc string) bool {
	c2PaSaved.Lock()
	defer c2PaSaved.Unlock()
	return c2PaSaved.m[id] == acc
}

// ---- load error ----

// c2PaErrorWindow is PromptAppRunnerWindow's error state: a runner window
// titled "Prompt App" holding text-destructive "Failed to load prompt
// app" over an outline Close button (flex-col centred, gap-4).
func (a *App) c2PaErrorWindow() {
	a.c2().paErrors++
	if a.win == nil { // headless: no window to open
		return
	}
	msg := a.w8PaErrText() // z5: each window keeps its own load's error
	var win *mygo.Window
	win = mygo.NewWindow(mygo.WindowOptions{
		Title:             "Prompt App",
		Width:             qwPaRunW,
		Height:            qwPaRunH,
		MinWidth:          qwPaRunMinW,
		MinHeight:         qwPaRunMinH,
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		BackgroundColor:   "light-dark(#ffffff, #282c34)",
		Content: ui.View(func(c *ui.Context) {
			a.c2PaErrorView(c, msg, func() {
				if win != nil {
					win.Close()
				}
			})
		}),
	})
	win.Show()
	win.Focus()
}

// c2PaErrorView is the error window's page.
func (a *App) c2PaErrorView(c *ui.Context, msg string, onClose func()) {
	p := a.palette(c)
	ui.Column(c).Fill().Background(p.Background).Justify(ui.Center).AlignItems(ui.Center).Gap(13).Children(func() {
		e2PaErrorDragStrip(c) // e2_pa.go: the runner's h-12 drag bar
		ui.Text(c, msg).FontSize(textBody).LineHeight(19.5).TextColor(p.Destructive)
		if sButton(c.Key("close"), p, btnOutline, i18n.T("common.close", "Close"), false).Clicked() {
			onClose()
		}
	})
}

// ---- reply notifications ----

// c2FocusedShowsThread is notifyIfWindowNotFocused's check: the main
// window is focused and its chat is the thread (not a page over it).
// Quick Chat and runner Apps defer to the main window.
func c2FocusedShowsThread(a *App, threadID string) bool {
	root := a
	for root.qw.parent != nil {
		root = root.qw.parent
	}
	// The window shows the front App's chat: another computer's chat on
	// screen does not make this computer's (or another computer's) thread
	// on screen. Read the already-made remote chat: checking focus must
	// not create or connect one.
	front := root.rcRoot()
	if sel := front.rc.sel; sel != "" && !front.hdsOn() {
		if k := front.rc.kids[sel]; k != nil {
			front = k
		}
	}
	if a.rc.parent != nil {
		if front != a {
			return false
		}
	} else if front != root {
		return false
	}
	return root.win != nil && root.win.IsFocused() && root.current == threadID && root.cv.page == ""
}
