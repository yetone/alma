package app

// Another computer's screen, full screen (X: @Star_Wind_1221): the window
// goes full screen and shows the picture alone, on black, as large as it
// fits; none of Alma's chrome. Every key still goes there, Esc included:
// the way out is the bar that shows at the top edge, the toolbar's
// shortcut (⌃⌘F, the View menu's, on macOS; F11 elsewhere, while the
// picture doesn't have the keys), or the window's own (the green button).
// Leaving puts the window and the page back as they were.

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdtFullWin is what full screen needs of the window (a *mygo.Window).
type hdtFullWin interface {
	IsFullScreen() bool
	SetFullScreen(bool)
	OnEnterFullScreen(func()) (off func())
	OnLeaveFullScreen(func()) (off func())
}

// hdtFullWindow is a's window, nil without one; tests put their own.
var hdtFullWindow = func(a *App) hdtFullWin {
	if w := a.rcRoot().win; w != nil {
		return w
	}
	return nil
}

// hdtIconMinimize is lucide minimize (the way out).
var hdtIconMinimize = lucide(`<path d="M8 3v3a2 2 0 0 1-2 2H3"></path><path d="M21 8h-3a2 2 0 0 1-2-2V3"></path><path d="M3 16h3a2 2 0 0 1 2 2v3"></path><path d="M16 21v-3a2 2 0 0 1 2-2h3"></path>`)

var hdtFullEase = ui.CubicBezier(.23, 1, .32, 1)

// hdtFullTip is a tooltip with the shortcut beside it.
func hdtFullTip(s string) string {
	if runtime.GOOS == "darwin" {
		return s + "  ⌃⌘F"
	}
	return s + "  F11"
}

// hdtFullPeek is a's state if it has one, without making it.
func (a *App) hdtFullPeek() *hdtState {
	hdtMu.Lock()
	defer hdtMu.Unlock()
	return hdtStates[a]
}

// hdtFullHost is the computer whose screen is full screen, "" for none.
func (a *App) hdtFullHost() string {
	if s := a.hdtFullPeek(); s != nil {
		return s.full
	}
	return ""
}

// hdtSetFull puts host's screen full screen, or back (on false, whichever
// is). The window goes full screen with it, unless it already was: then it
// stays so after.
func (a *App) hdtSetFull(hostID string, on bool) {
	a.hdtSetFullWin(hostID, on, true)
}

// hdtSetFullWin is hdtSetFull; win false leaves the window as it is (it is
// on its way already).
func (a *App) hdtSetFullWin(hostID string, on, win bool) {
	s := a.hdt()
	w := hdtFullWindow(a)
	if on {
		if s.full == hostID {
			return
		}
		a.hdtFullHook()
		if s.full == "" {
			s.fullKept = w != nil && w.IsFullScreen()
		}
		// The keys go there at once: from the picture full screen draws,
		// not the page's this frame may still draw.
		s.full, s.fullBar, s.fullFocus = hostID, false, true
		if win && w != nil && !s.fullKept {
			w.SetFullScreen(true)
		}
		a.hdtRedraw()
		return
	}
	if s.full == "" {
		return
	}
	was := s.full
	s.full, s.fullBar, s.fullFocus = "", false, false
	kept := s.fullKept
	s.fullKept = false
	if st := s.remotes[was]; st != nil {
		st.focusReq = true
	}
	if win && w != nil && !kept && w.IsFullScreen() {
		w.SetFullScreen(false)
	}
	a.hdtRedraw()
}

// hdtFullHook watches the window going full screen and back, once: the
// window's own way (the green button, the View menu's ⌃⌘F) on a computer's
// screen takes the picture with it, and leaving takes it back.
func (a *App) hdtFullHook() {
	s := a.hdt()
	if s.fullHooked {
		return
	}
	w := hdtFullWindow(a)
	if w == nil {
		return
	}
	s.fullHooked = true
	w.OnEnterFullScreen(func() { a.update(func() { a.hdtFullWindowChanged(true) }) })
	w.OnLeaveFullScreen(func() { a.update(func() { a.hdtFullWindowChanged(false) }) })
}

// hdtFullWindowChanged is the window gone full screen, or back.
func (a *App) hdtFullWindowChanged(full bool) {
	s := a.hdtFullPeek()
	if s == nil {
		return
	}
	if !full {
		if s.full != "" {
			a.hdtSetFullWin(s.full, false, false)
		}
		return
	}
	if s.full == "" {
		if host := a.hdtFullCandidate(); host != "" {
			a.hdtSetFullWin(host, true, false)
			s.fullKept = false // it was this that made the window full screen
		}
	}
}

// hdtFullCandidate is the computer whose screen the page shows, live and
// with a picture, that full screen would take; "" for none.
func (a *App) hdtFullCandidate() string {
	host := hdsScreenOf(a.cvRoute())
	if host == "" || a.hds.screenOff == host {
		return ""
	}
	s := a.hdtFullPeek()
	if s == nil || s.remoteOpening[host] != "" || s.remoteTab[host] > 0 || s.outs[host] != nil {
		return ""
	}
	st := s.remotes[host]
	if st == nil || st.self || st.img == nil || st.live == nil || st.live.State().Phase != herdr.ScreenLivePhase {
		return ""
	}
	return host
}

// hdtFullFrame draws the window full screen when a computer's screen is;
// false when none is, and then the window draws as ever. A page that no
// longer shows that screen (gone, disconnected, another route) leaves.
func (a *App) hdtFullFrame(c *ui.Context, p *theme.Palette) bool {
	host := a.hdtFullHost()
	if host == "" {
		return false
	}
	on, machine := hdFarSplit(host)
	sel := a.hdsSelected()
	if hdsScreenOf(a.cvRoute()) != host || a.hds.screenOff == host || sel.Host == nil || sel.Host.ID != on ||
		sel.Store == nil || sel.Store.Backend == nil {
		a.hdtSetFull(host, false)
		return false
	}
	if !a.hdtFullScreen(c, p, a.hdsScreenPane(sel, machine)) {
		a.hdtSetFull(host, false)
		return false
	}
	return true
}

// hdtFullScreen is pane's screen alone, filling the window; false when it
// can't show there (it isn't another computer's, or it ended).
func (a *App) hdtFullScreen(c *ui.Context, p *theme.Palette, pane *hdtPane) bool {
	s := a.hdt()
	if !pane.Remote || s.remoteOpening[pane.HostID] != "" || s.remoteTab[pane.HostID] > 0 || s.outs[pane.HostID] != nil {
		return false
	}
	st, ls := a.hdtRemoteTick(c, pane)
	if st.self || ls.Phase == herdr.ScreenUnbound || (ls.Phase == herdr.ScreenError && st.img == nil) {
		return false
	}
	hostID := pane.HostID
	uiFont, _ := a.uiSSetting("fontFamily").(string)
	root := ui.Box(c.Key("hdt-full")).Fill().Background(ui.RGB(0, 0, 0))
	cgDocRootFont(root, cgRootFont(c, uiFont))
	if !st.focused && runtime.GOOS != "darwin" && c.Shortcut(0, ui.KeyF11) {
		// Only while the picture hasn't the keys (a click on the black
		// around it): with them, F11 is the remote's (hdtRemoteScreen).
		a.hdtSetFull(hostID, false)
		return true
	}
	// The way out shows with the pointer at the top edge, and stays while
	// it is near it.
	_, py, over := root.PointerPosition()
	switch {
	case !over:
		s.fullBar = false
	case py <= 6:
		s.fullBar = true
	case py > hdtFullBarTop+60:
		s.fullBar = false
	}
	b := a.hdtRoom(root)
	root.Children(func() {
		if st.img == nil {
			ui.Box(c).Fill().Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				pjSpinner(c, 18, ui.RGBA(255, 255, 255, 0.6))
			})
		} else if b.W <= 0 || b.H <= 0 {
			c.Invalidate() // not laid out yet: the next frame is
		} else {
			fw, fh := hdtFit(b.W, b.H, st.imgW, st.imgH)
			if s.fullFocus {
				st.focusReq, s.fullFocus = true, false
			}
			a.hdtRemoteSurface(c, p, st, fw, fh, (b.W-fw)/2, (b.H-fh)/2, true)
		}
		if s.fullBar {
			hdtFullBar(c, func() { a.hdtSetFull(hostID, false) })
		}
	})
	return true
}

// hdtFullBarTop is where the way out sits: under macOS's menu bar, which
// comes down over the window at the same edge.
var hdtFullBarTop float32 = func() float32 {
	if runtime.GOOS == "darwin" {
		return 34
	}
	return 12
}()

// hdtFullBar is the way out: a quiet pill at the top edge.
func hdtFullBar(c *ui.Context, leave func()) {
	ui.Row(c.Key("hdt-full-bar")).Absolute().Left(0).Right(0).Top(hdtFullBarTop).Justify(ui.Center).PassThrough().
		Transition(ui.ElementTransition{Duration: 160 * time.Millisecond, Ease: hdtFullEase, Enter: &ui.Motion{Y: -6}, Exit: &ui.Motion{Y: -4}}).
		Children(func() {
			label := i18n.T("herdr.remoteScreen.exitFullScreen", "Exit Full Screen")
			b := ui.ButtonBase(c.Key("hdt-full-exit")).Height(28).Padding(0, 12, 0, 10).Gap(6).AlignItems(ui.Center).
				Radius(14).Background(ui.RGBA(24, 24, 24, 0.86)).Border(0.5, ui.RGBA(255, 255, 255, 0.14)).Label(label)
			fg := ui.RGBA(255, 255, 255, 0.78)
			if b.Hovered() {
				fg = ui.RGB(255, 255, 255)
				b.Background(ui.RGBA(40, 40, 40, 0.92))
			}
			b.Transition(colorFade(hoverDuration))
			if b.Pressed() {
				b.TransformOrigin(.5, .5).Scale(.97, .97)
			}
			b.Children(func() {
				ui.Icon(c, hdtIconMinimize).Size(13, 13).TextColor(fg)
				ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(fg).MaxLines(1)
			})
			if b.Clicked() {
				leave()
			}
		})
}
