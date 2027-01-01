package app

// Another computer's screen, out of its page: in a window of its own, to
// work in beside Alma, or in picture-in-picture, a small one over every
// app, to keep an eye on. There is one stream per computer and it goes
// along: the page, the window and the picture-in-picture hand it on, and
// while it is out the page says where it went. Closing the window ends it,
// as Disconnect does; Bring Back puts it back in the page.

import (
	"math"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type hdtOutKind int

const (
	hdtOutWindow hdtOutKind = iota + 1
	hdtOutPip
)

const (
	hdtOwnBarH    = 36 // the own window's title bar
	hdtOwnMinW    = 420
	hdtOwnMinH    = 240
	hdtPipLong    = 400 // the long edge it first opens at
	hdtPipMinLong = 200
	hdtPipMinW    = 168 // room for its four buttons
	hdtPipMinH    = 56
	hdtPipMargin  = 16
)

// hdtRemoteOut is one computer's screen out of its page.
type hdtRemoteOut struct {
	kind     hdtOutKind
	pane     hdtPane // its own: the page's is another computer's tomorrow
	win      *mygo.Window
	services ui.Services
	min      bool    // minimized
	ratio    float64 // the picture's width over its height, as the window is shaped
	title    string  // the window's title as last set
	short    int     // picture-in-picture's short edge, in pixels
	focus    bool    // the keys go there with the first picture drawn
	bar      bool    // full screen: the way out shows
	keepSeq  int
}

// extra is what the window has above the picture.
func (o *hdtRemoteOut) extra() int {
	if o.kind == hdtOutWindow {
		return hdtOwnBarH
	}
	return 0
}

// hidden is whether nobody can see it: its video drops to the background
// rate, its sound goes on.
func (o *hdtRemoteOut) hidden() bool { return o.min || o.win != nil && o.services.Occluded() }

// shut closes its window; what the window showed is someone else's to end.
func (o *hdtRemoteOut) shut() {
	if w := o.win; w != nil && !w.IsDestroyed() {
		go w.Close()
	}
}

func (o *hdtRemoteOut) setFull(on bool) {
	if o.win != nil {
		go o.win.SetFullScreen(on)
	}
}

// hdtOutOf is host's screen out of its page, nil when it isn't.
func (a *App) hdtOutOf(hostID string) *hdtRemoteOut {
	if s := a.hdtFullPeek(); s != nil {
		return s.outs[hostID]
	}
	return nil
}

// hdtTakeOut moves pane's screen out of its page, or from one kind of
// window to the other.
func (a *App) hdtTakeOut(pane *hdtPane, kind hdtOutKind) {
	s := a.hdt()
	host := pane.HostID
	old := s.outs[host]
	if old != nil && old.kind == kind {
		if old.win != nil {
			go old.win.Focus()
		}
		return
	}
	if s.full == host {
		a.hdtSetFull(host, false)
	}
	o := &hdtRemoteOut{kind: kind, pane: *pane, focus: kind == hdtOutWindow}
	if st := s.remotes[host]; st != nil && st.imgW > 0 && st.imgH > 0 {
		o.ratio = float64(st.imgW / st.imgH)
	}
	s.outs[host] = o
	if old != nil {
		old.shut()
	}
	a.hdtOutOpen(o)
	a.redrawAll()
}

// hdtBringBack puts host's screen back in its page, and the page in front.
func (a *App) hdtBringBack(hostID string) {
	s := a.hdt()
	o := s.outs[hostID]
	if o == nil {
		return
	}
	delete(s.outs, hostID)
	if st := s.remotes[hostID]; st != nil {
		st.seen, st.focusReq = s.gen, true // the sweep: the page builds it next
	}
	o.shut()
	a.hds.screenOff = ""
	if route := herdr.ScreenRoute(hostID); a.cvRoute() != route {
		a.navigate(route)
	}
	if a.win != nil {
		a.onUI(a.menusShowWindow)
	}
	a.redrawAll()
}

// hdtOutEnd is the window closed by the user: the stream ends with it. A
// page still on that computer offers to connect, and doesn't take up by
// itself what was just closed.
func (a *App) hdtOutEnd(o *hdtRemoteOut) {
	s := a.hdt()
	host := o.pane.HostID
	if s.outs[host] != o {
		return // brought back, or in the other kind of window
	}
	a.hdtCloseRemote(host)
	if route, _, screen := hdsRouteOf(a.cvRoute()); screen && route == host {
		a.hds.screenOff = host
	}
}

// hdtOutOpen makes o's window.
func (a *App) hdtOutOpen(o *hdtRemoteOut) {
	if a.win == nil {
		return // headless: hdtOutView is driven by the tests
	}
	go a.win.Update(func() { // not from inside a frame
		if a.hdt().outs[o.pane.HostID] != o {
			return // taken back before it was there
		}
		r := a.hdtOutPlace(o)
		mac := runtime.GOOS == "darwin"
		opts := mygo.WindowOptions{
			Title: o.pane.HostName, X: r.X, Y: r.Y, Width: r.Width, Height: r.Height, UseContentSize: true,
			Content: ui.View(func(c *ui.Context) { a.hdtOutView(c, o) }),
		}
		if o.kind == hdtOutPip {
			opts.MinWidth, opts.MinHeight = hdtPipMinW, hdtPipMinH
			opts.Frameless, opts.AlwaysOnTop, opts.SkipTaskbar = true, true, true
			opts.DisableMinimize, opts.DisableMaximize, opts.DisableFullScreen = true, true, true
			opts.BackgroundColor, opts.CornerRadius = "#000000", 10
			opts.Hidden = true // ShowInactive below: the keys stay where they are
		} else {
			opts.MinWidth, opts.MinHeight = hdtOwnMinW, hdtOwnMinH
			opts.TitleBarStyle = mygo.TitleBarHidden
			opts.HideWindowButtons = !mac
			opts.BackgroundColor = "light-dark(#ffffff, #282c34)"
			if mac {
				opts.TrafficLightPosition = &mygo.Point{X: 13, Y: (hdtOwnBarH - 12) / 2}
			}
		}
		win := mygo.NewWindow(opts)
		o.win, o.title = win, o.pane.HostName
		a.gwTrack(win)
		o.keepRatio(win)
		if o.kind == hdtOutPip {
			win.SetVisibleOnAllWorkspaces(true)
			bpPipApplyMacWindow(win, nil, true)
			win.ShowInactive()
		}
		win.OnMove(func() { a.hdtOutMoved(o) })
		win.OnResize(func() { a.hdtOutMoved(o) })
		win.OnClose(func(*mygo.CloseEvent) { hdtOutKeep(o) })
		win.OnMinimize(func() { a.update(func() { a.hdtOutMinimized(o, true) }) })
		win.OnRestore(func() { a.update(func() { a.hdtOutMinimized(o, false) }) })
		win.OnClosed(func() { a.update(func() { a.hdtOutEnd(o) }) })
	})
}

func (a *App) hdtOutMinimized(o *hdtRemoteOut, on bool) {
	o.min = on
	if st := a.hdt().remotes[o.pane.HostID]; st != nil && a.hdt().outs[o.pane.HostID] == o {
		st.dim = o.hidden()
		st.live.SetBackground(st.dim)
	}
}

// ---- where it opens ----

func hdtOutPref(o *hdtRemoteOut) string {
	if o.kind == hdtOutPip {
		return "herdr-remote-pip"
	}
	return "herdr-remote-window:" + o.pane.HostID
}

// hdtOutMoved keeps the window's place once it has settled there.
func (a *App) hdtOutMoved(o *hdtRemoteOut) {
	o.keepSeq++
	seq := o.keepSeq
	time.AfterFunc(400*time.Millisecond, func() {
		a.onUI(func() {
			if o.keepSeq == seq {
				hdtOutKeep(o)
			}
		})
	})
}

func hdtOutKeep(o *hdtRemoteOut) {
	w := o.win
	if w == nil || w.IsDestroyed() || w.IsMinimized() || w.IsMaximized() || w.IsFullScreen() {
		return
	}
	b, in := w.Bounds(), w.ContentBounds()
	if in.Width > 0 && in.Height > 0 {
		artPrefSet(hdtOutPref(o), mygo.Rectangle{X: b.X, Y: b.Y, Width: in.Width, Height: in.Height})
	}
}

// hdtOutPlace is where o's window opens: where it was left, else the
// picture-in-picture at the bottom right of Alma's display, and the window
// in the middle of it.
func (a *App) hdtOutPlace(o *hdtRemoteOut) mygo.Rectangle {
	var was mygo.Rectangle
	kept := artPrefGet(hdtOutPref(o), &was) && was.Width > 0 && was.Height > 0
	at := was
	if !kept {
		at = a.win.Bounds()
	}
	wa := mygo.Screen.DisplayMatching(at).WorkArea
	var others []mygo.Rectangle
	for _, x := range a.hdt().outs {
		if x != o && x.kind == o.kind && x.win != nil && !x.win.IsDestroyed() {
			others = append(others, x.win.Bounds())
		}
	}
	if o.kind == hdtOutPip {
		if w := a.bpS().pip.win; w != nil && !w.IsDestroyed() {
			others = append(others, w.Bounds()) // the one the agents' browser shows in
		}
		if !kept {
			was = mygo.Rectangle{}
		}
		return hdtPipPlace(was, o.ratio, wa, others)
	}
	if !kept {
		was = mygo.Rectangle{}
	}
	return hdtOwnPlace(was, o.ratio, wa, len(others))
}

// hdtOutSize is the window for a picture of ratio with extra above it, w
// wide where that fits in maxW×maxH.
func hdtOutSize(ratio float64, extra int, w, maxW, maxH float64) (int, int) {
	w = math.Min(w, maxW)
	h := w / ratio
	if h > maxH-float64(extra) {
		h = maxH - float64(extra)
		w = h * ratio
	}
	return int(math.Round(w)), int(math.Round(h)) + extra
}

func hdtOutRatio(r float64) float64 {
	if r <= 0 || math.IsNaN(r) || math.IsInf(r, 0) {
		return 16.0 / 10
	}
	return r
}

// hdtOutInside moves r inside wa.
func hdtOutInside(r, wa mygo.Rectangle, margin int) mygo.Rectangle {
	r.X = max(wa.X+margin, min(r.X, wa.X+wa.Width-r.Width-margin))
	r.Y = max(wa.Y+margin, min(r.Y, wa.Y+wa.Height-r.Height-margin))
	return r
}

// hdtOwnPlace is the own window: as wide as it was left (was), or most of
// the display, in the picture's shape; n others are open, and it opens a
// step off them.
func hdtOwnPlace(was mygo.Rectangle, ratio float64, wa mygo.Rectangle, n int) mygo.Rectangle {
	ratio = hdtOutRatio(ratio)
	size := func(w, maxW, maxH float64) (int, int) {
		wi, hi := hdtOutSize(ratio, hdtOwnBarH, w, maxW, maxH)
		if wi < hdtOwnMinW { // an upright picture: as wide as the bar needs, if the display has the height
			wi, hi = hdtOutSize(ratio, hdtOwnBarH, hdtOwnMinW, float64(wa.Width), float64(wa.Height))
		}
		return max(wi, hdtOwnMinW), max(hi, hdtOwnMinH)
	}
	if was.Width > 0 {
		w, h := size(float64(was.Width), float64(wa.Width), float64(wa.Height))
		if d := h - was.Height; w == was.Width && d >= -1 && d <= 1 {
			h = was.Height // the same, to a pixel's rounding
		}
		return hdtOutInside(mygo.Rectangle{X: was.X, Y: was.Y, Width: w, Height: h}, wa, 0)
	}
	w, h := size(float64(wa.Width)*.72, float64(wa.Width)*.72, float64(wa.Height)*.78)
	step := 28 * n
	return hdtOutInside(mygo.Rectangle{X: wa.X + (wa.Width-w)/2 + step, Y: wa.Y + (wa.Height-h)/2 + step, Width: w, Height: h}, wa, 0)
}

// hdtPipSize is the picture-in-picture for a picture of ratio, its long
// edge long where that fits in half of wa.
func hdtPipSize(ratio, long float64, wa mygo.Rectangle) (int, int) {
	w := math.Max(long, hdtPipMinLong)
	if ratio < 1 {
		w *= ratio
	}
	wi, hi := hdtOutSize(ratio, 0, w, float64(wa.Width)/2, float64(wa.Height)/2)
	return max(wi, hdtPipMinW), max(hi, hdtPipMinH)
}

// hdtPipPlace is the picture-in-picture: where it was left, else the bottom
// right, and above the others that are there already.
func hdtPipPlace(was mygo.Rectangle, ratio float64, wa mygo.Rectangle, others []mygo.Rectangle) mygo.Rectangle {
	ratio = hdtOutRatio(ratio)
	long := hdtPipLong
	if was.Width > 0 {
		long = max(was.Width, was.Height)
	}
	w, h := hdtPipSize(ratio, float64(long), wa)
	r := mygo.Rectangle{X: wa.X + wa.Width, Y: wa.Y + wa.Height, Width: w, Height: h} // hdtOutInside: the corner
	if was.Width > 0 {
		r.X, r.Y = was.X, was.Y
		if r.X+was.Width/2 > wa.X+wa.Width/2 {
			r.X += was.Width - w // another shape: the edge it sits by stays
		}
		if r.Y+was.Height/2 > wa.Y+wa.Height/2 {
			r.Y += was.Height - h
		}
	}
	r = hdtOutInside(r, wa, hdtPipMargin)
	for range 2 * len(others) {
		moved := false
		for _, x := range others {
			if r.X < x.X+x.Width && x.X < r.X+r.Width && r.Y < x.Y+x.Height && x.Y < r.Y+r.Height {
				if r.Y = x.Y - 10 - r.Height; r.Y < wa.Y+hdtPipMargin {
					r.Y = wa.Y + wa.Height - hdtPipMargin - r.Height
					r.X = max(wa.X+hdtPipMargin, x.X-10-r.Width)
				}
				moved = true
			}
		}
		if !moved {
			break
		}
	}
	return r
}

// keepRatio keeps the picture's shape as the window is resized. On Linux
// that is a hint to the window manager, and some (xfwm4) count the title
// bar as picture: a window with one is left any shape there, black beside
// the picture.
func (o *hdtRemoteOut) keepRatio(win *mygo.Window) {
	if o.ratio > 0 && (o.kind == hdtOutPip || runtime.GOOS != "linux") {
		win.SetAspectRatio(o.ratio, 0, o.extra())
	}
}

// hdtOutShape reshapes o's window when the picture took another shape (a
// display picked, a resolution set there, one window alone).
func (a *App) hdtOutShape(o *hdtRemoteOut, w, h float32) {
	if w <= 0 || h <= 0 {
		return
	}
	ratio := float64(w / h)
	if math.Abs(ratio-o.ratio) < .004 {
		return
	}
	o.ratio = ratio
	win := o.win
	if win == nil {
		return
	}
	pip := o.kind == hdtOutPip
	a.onUI(func() {
		if win.IsDestroyed() {
			return
		}
		o.keepRatio(win)
		if win.IsFullScreen() || win.IsMaximized() {
			return // on black, around it
		}
		b, in := win.Bounds(), win.ContentBounds()
		was := mygo.Rectangle{X: b.X, Y: b.Y, Width: in.Width, Height: in.Height}
		wa := mygo.Screen.DisplayMatching(b).WorkArea
		to := hdtOwnPlace(was, ratio, wa, 0)
		if pip {
			to = hdtPipPlace(was, ratio, wa, nil)
		}
		win.SetBounds(mygo.Rectangle{X: to.X, Y: to.Y, Width: to.Width + b.Width - in.Width, Height: to.Height + b.Height - in.Height})
	})
}

// ---- what it asks for ----

// hdtRemoteWant is the video to ask host for: the quality chosen, and for a
// picture-in-picture no more than it has pixels for.
func (a *App) hdtRemoteWant(hostID, quality string) herdr.ScreenQuality {
	q := *hdtRemoteQuality(quality)
	if o := a.hdt().outs[hostID]; o != nil && o.kind == hdtOutPip {
		q = hdtPipQuality(q, o.short)
	}
	return q
}

func hdtPipQuality(q herdr.ScreenQuality, short int) herdr.ScreenQuality {
	side, kbps := 720, 2500
	if short > 720 {
		side, kbps = 1080, 4000
	}
	if q.MaxShort == 0 || q.MaxShort > side {
		q.MaxShort = side
	}
	q.Kbps, q.FPS, q.Hold = min(q.Kbps, kbps), min(q.FPS, 30), false
	return q
}

// ask asks for q unless that is what was asked for last.
func (st *hdtRemoteState) ask(q herdr.ScreenQuality) {
	if st.asked != q {
		st.asked = q
		st.live.SetQuality(q)
	}
}

// ---- the views ----

// hdtOutView is o's window.
func (a *App) hdtOutView(c *ui.Context, o *hdtRemoteOut) {
	o.services = c.Services()
	p := a.palette(c)
	host := o.pane.HostID
	root := ui.Column(c.Key("hdt-out")).Fill().Background(ui.RGB(0, 0, 0))
	uiFont, _ := a.uiSSetting("fontFamily").(string)
	cgDocRootFont(root, cgRootFont(c, uiFont))
	if a.hdt().outs[host] != o {
		return // on its way out
	}
	if r := a.hds.reg; r != nil {
		hosts, known := r.State(), false
		for i := range hosts.Hosts {
			known = known || hosts.Hosts[i].ID == host
		}
		if hosts.Ready && !known { // removed from Alma
			a.onUI(func() { a.hdtCloseRemote(host) })
			return
		}
	}
	if o.win != nil && o.title != o.pane.HostName {
		o.title = o.pane.HostName
		go o.win.SetTitle(o.title)
	}
	st, ls := a.hdtRemoteTick(c, &o.pane)
	w, h := float32(ls.Width), float32(ls.Height)
	if st.imgW > 0 && st.imgH > 0 {
		w, h = st.imgW, st.imgH
	}
	a.hdtOutShape(o, w, h)
	if o.kind == hdtOutPip {
		a.hdtPipView(c, p, o, st, ls, root)
	} else {
		a.hdtOwnView(c, p, o, st, ls, root)
	}
}

// hdtOwnView is the window of its own: a title bar with what the page's
// header has, and the picture, which takes the mouse and the keys.
func (a *App) hdtOwnView(c *ui.Context, p *theme.Palette, o *hdtRemoteOut, st *hdtRemoteState, ls herdr.ScreenLiveState, root ui.Element) {
	full := o.win != nil && o.win.IsFullScreen()
	canFull := st.img != nil
	if canFull && !st.focused && gwmGOOS != "darwin" && c.Shortcut(0, ui.KeyF11) {
		o.setFull(!full)
	}
	if full {
		_, py, over := root.PointerPosition()
		switch {
		case !over:
			o.bar = false
		case py <= 6:
			o.bar = true
		case py > hdtFullBarTop+60:
			o.bar = false
		}
	} else {
		o.bar = false
	}
	root.Children(func() {
		if !full {
			a.hdtOwnBar(c, p, o, st, ls, canFull)
		}
		area := ui.Box(c.Key("area")).Grow(1).FillWidth().MinHeight(0).Clip()
		b := a.hdtRoom(area)
		area.Children(func() {
			a.hdtOutPicture(c, p, o, st, ls, b, func(fw, fh, x, y float32) {
				if o.focus {
					o.focus, st.focusReq = false, true
				}
				a.hdtRemoteSurface(c, p, st, fw, fh, x, y, true)
			})
		})
		if o.bar {
			hdtFullBar(c, func() { o.setFull(false) })
		}
		if !full {
			gwmWindowEdge(c, p, o.win)
		}
	})
}

// hdtOwnBar is the own window's title bar.
func (a *App) hdtOwnBar(c *ui.Context, p *theme.Palette, o *hdtRemoteOut, st *hdtRemoteState, ls herdr.ScreenLiveState, canFull bool) {
	ready := ls.Phase == herdr.ScreenLivePhase
	start, end := float32(14), float32(8)
	if gwmGOOS == "darwin" {
		start = 78 // the traffic lights
	}
	bar := ui.Row(c.Key("bar")).FillWidth().Height(hdtOwnBarH).Shrink(0).PaddingStart(start).PaddingEnd(end).AlignItems(ui.Center).Gap(6.5).
		Background(p.Background).BorderWidth(0, 0, 0.5, 0).BorderColor(p.Border).DragWindow()
	bar.Children(func() {
		title := o.pane.HostName
		if w := ls.Window; w != nil && st.window != 0 && w.Title != "" {
			title = w.Title
		}
		ui.Text(c, title).FontSize(13).LineHeight(16.25 / 13).FontWeight(500).TextColor(p.Foreground).MaxLines(1).MinWidth(0).Ellipsis("…").PassThrough()
		ui.Box(c).Grow(1).MinWidth(6).PassThrough()
		switch {
		case ls.Phase == herdr.ScreenConnecting:
			ui.Text(c, i18n.T("herdr.empty.connecting", "Connecting…")).FontSize(12).TextColor(p.MutedForeground).Shrink(0).PassThrough()
		case ready && st.stats.on && st.img != nil:
			ui.Text(c, hdtRemoteStatsText(st, ls, a.hdtRouteText(&o.pane))).FontSize(11.5).TextColor(p.MutedForeground).MinWidth(0).MaxLines(1).Ellipsis("…").PassThrough()
		}
		if ready && st.window == 0 {
			hdtRemoteWorkspaces(c, p, st, ls)
		}
		a.hdtSoundButton(c, p, st, ls)
		btn := func(key string, icon *ui.SVG, tip string) bool {
			return z6Title(c, p, hdtGhost(c.Key(key), icon, 26, 13, radiusMd, p.MutedForeground, p.Foreground, p.Muted, tip, false), tip).Clicked()
		}
		if st.img != nil && btn("pip", hdtIconPictureInPicture2, i18n.T("herdr.remoteScreen.pip", "Picture in Picture")) {
			a.hdtTakeOut(&o.pane, hdtOutPip)
		}
		if btn("back", hdtIconBringBack, i18n.T("herdr.remoteScreen.bringBack", "Bring Back")) {
			a.hdtBringBack(o.pane.HostID)
		}
		if canFull && btn("full", apIMaximize, hdtFullTip(i18n.T("herdr.remoteScreen.fullScreen", "Full Screen"))) {
			o.setFull(true)
		}
		if ready {
			a.hdtRemoteMenuButton(c, p, &o.pane, st, ls)
		}
		if !gwmBareCorner() {
			gwmWindowControls(c.Key("controls"), p, o.win).Shrink(0)
		}
	})
}

// hdtOutPicture is the picture fitted in b on black, drawn by draw, or what
// stands for it until there is one.
func (a *App) hdtOutPicture(c *ui.Context, p *theme.Palette, o *hdtRemoteOut, st *hdtRemoteState, ls herdr.ScreenLiveState, b ui.Rect, draw func(fw, fh, x, y float32)) {
	dim := ui.RGBA(255, 255, 255, 0.6)
	if st.img == nil {
		ui.Column(c.Key("none")).Fill().Padding(0, 18).Justify(ui.Center).AlignItems(ui.Center).PassThrough().Children(func() {
			if ls.Phase == herdr.ScreenUnbound || ls.Phase == herdr.ScreenError {
				hdtCantSee(c, &o.pane, ls, ui.RGBA(255, 255, 255, 0.92), dim, o.kind == hdtOutPip)
				return
			}
			pjSpinner(c, 18, dim)
		})
		return
	}
	if b.W <= 0 || b.H <= 0 {
		c.Invalidate() // not laid out yet: the next frame is
		return
	}
	fw, fh := hdtFit(b.W, b.H, st.imgW, st.imgH)
	if b.W-fw <= 2 && b.H-fh <= 2 {
		fw, fh = b.W, b.H // the window has its shape, to the pixel's rounding
	}
	draw(fw, fh, (b.W-fw)/2, (b.H-fh)/2)
	if ls.Phase != herdr.ScreenLivePhase { // the last picture, and that it is one
		ui.Column(c.Key("wait")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Background(ui.RGBA(0, 0, 0, 0.45)).
			Justify(ui.Center).AlignItems(ui.Center).PassThrough().Children(func() { pjSpinner(c, 18, ui.RGBA(255, 255, 255, 0.8)) })
	}
}

// hdtPipView is the picture-in-picture: the picture alone, to watch. It
// moves by any part of it, and its buttons show under the pointer.
func (a *App) hdtPipView(c *ui.Context, p *theme.Palette, o *hdtRemoteOut, st *hdtRemoteState, ls herdr.ScreenLiveState, root ui.Element) {
	st.focused = false // watched, not driven
	root.Radius(10).Clip().DragWindow()
	hover := root.Hovered()
	b := a.hdtRoom(root)
	if b.W > 0 && b.H > 0 {
		o.short = int(math.Ceil(float64(min(b.W, b.H) * c.DeviceScale())))
	}
	host := o.pane.HostID
	root.Children(func() {
		a.hdtOutPicture(c, p, o, st, ls, b, func(fw, fh, x, y float32) {
			ui.Box(c.Key("picture")).Absolute().Left(x).Top(y).Size(fw, fh).PassThrough().
				Label(i18n.T("herdr.remoteScreen.title", "Remote Screen")).
				Draw(func(pt *ui.Painter, r ui.Rect) { a.hdtPaintPicture(pt, r, 0, &st.img, st.paintTake) })
		})
		row := ui.Row(c.Key("hdt-pip-ctl")).Absolute().Top(8).Right(8).Gap(5)
		op := row.AnimateWith(hdtPipCtlKey{}, boolf(hover), 160*time.Millisecond, hdtFullEase)
		row.Opacity(op).Translate(0, -2*(1-op))
		row.Children(func() {
			if ls.Sound {
				icon, tip := hdtSoundLook(ls.Muted)
				if a.bpPipBtn(c, "hdt-pip-sound", icon, tip) {
					a.hdtSetMuted(st, !ls.Muted)
				}
			}
			if a.bpPipBtn(c, "hdt-pip-window", nwIAppWindow, i18n.T("herdr.remoteScreen.newWindow", "Open in New Window")) {
				a.hdtTakeOut(&o.pane, hdtOutWindow)
			}
			if a.bpPipBtn(c, "hdt-pip-back", hdtIconBringBack, i18n.T("herdr.remoteScreen.bringBack", "Bring Back")) {
				a.hdtBringBack(host)
			}
			if a.bpPipBtn(c, "hdt-pip-close", bpIX, i18n.T("windowControls.close", "Close")) {
				a.hdtOutEnd(o)
			}
		})
	})
}

type hdtPipCtlKey struct{}

// hdtIconBringBack is lucide picture-in-picture-2 with its arrow: back into
// the large frame.
var hdtIconBringBack = lucide(`<path d="M21 9V6a2 2 0 0 0-2-2H4a2 2 0 0 0-2 2v10c0 1.1.9 2 2 2h4"></path><rect width="10" height="7" x="12" y="13" rx="2"></rect><path d="M6 12V8h4"></path><path d="m6 8 4.5 4.5"></path>`)

// hdtOutNote stands in the page for a screen that is out: where it went,
// and the way back.
func (a *App) hdtOutNote(c *ui.Context, p *theme.Palette, pane *hdtPane, o *hdtRemoteOut, onBack func()) {
	ui.Column(c).Fill().MinHeight(0).Children(func() {
		a.hdtRemoteHeader(c, p).Children(func() {
			back := hdtGhost(c, hdtIconChevronLeft, 26, 13, radiusMd, p.MutedForeground, p.Foreground, p.Muted, i18n.T("common.back", "Back"), false)
			if back.Clicked() && onBack != nil {
				onBack()
			}
			ui.Row(c).MinWidth(0).AlignItems(ui.Center).Gap(6.5).Children(func() {
				ui.Text(c, pane.HostName).FontSize(13).LineHeight(16.25 / 13).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				ui.Text(c, "/").FontSize(12).TextColor(p.MutedForeground.Alpha(0.5)).Shrink(0)
				ui.Text(c, i18n.T("herdr.remoteScreen.title", "Remote Screen")).FontSize(13).LineHeight(16.25 / 13).FontWeight(500).
					TextColor(p.Foreground).MaxLines(1).MinWidth(0)
			})
			ui.Box(c).Grow(1)
			if pane.Disconnect != nil {
				hdtLabelButton(c.Key("disconnect"), p, hdtIconPower, i18n.T("herdr.remoteScreen.disconnect", "Disconnect"), pane.Disconnect)
			}
		})
		icon, text := nwIAppWindow, i18n.T("herdr.remoteScreen.inWindow", "Showing in its own window")
		if o.kind == hdtOutPip {
			icon, text = hdtIconPictureInPicture2, i18n.T("herdr.remoteScreen.inPip", "Showing in Picture in Picture")
		}
		ui.Column(c).Grow(1).FillWidth().MinHeight(0).Justify(ui.Center).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Icon(c, icon).Size(19.5, 19.5).TextColor(p.MutedForeground.Alpha(0.7))
			ui.Text(c, text).FontSize(14).FontWeight(500).TextColor(p.Foreground)
			if sButton(c.Key("bring-back"), p, btnPrimary, i18n.T("herdr.remoteScreen.bringBack", "Bring Back"), false).Margin(4, 0, 0, 0).Clicked() {
				a.hdtBringBack(pane.HostID)
			}
		})
	})
}

// ---- sound ----

const hdtRemoteMutedPref = "herdr-remote-screen-muted"

func hdtSoundLook(muted bool) (*ui.SVG, string) {
	if muted {
		return apIVolumeX, i18n.T("herdr.remoteBrowser.unmute", "Unmute")
	}
	return hdtIconVolume2, i18n.T("herdr.remoteBrowser.mute", "Mute")
}

func (a *App) hdtSetMuted(st *hdtRemoteState, muted bool) {
	artPrefSet(hdtRemoteMutedPref, muted)
	st.live.SetMuted(muted)
}

// hdtSoundButton is the speaker, once that computer has made a sound.
func (a *App) hdtSoundButton(c *ui.Context, p *theme.Palette, st *hdtRemoteState, ls herdr.ScreenLiveState) {
	if !ls.Sound {
		return
	}
	icon, tip := hdtSoundLook(ls.Muted)
	if z6Title(c, p, hdtGhost(c.Key("sound"), icon, 26, 13, radiusMd, p.MutedForeground, p.Foreground, p.Muted, tip, false), tip).Clicked() {
		a.hdtSetMuted(st, !ls.Muted)
	}
}

// hdtHeard is whether host's page, on a window nobody can see now, still
// plays that computer's sound: it goes on, as music does behind another app.
func (a *App) hdtHeard(hostID string, st *hdtRemoteState) bool {
	if route, _, screen := hdsRouteOf(a.cvRoute()); !screen || route != hostID || a.hds.screenOff == hostID {
		return false
	}
	ls := st.live.State()
	return ls.Sound && !ls.Muted && ls.Phase == herdr.ScreenLivePhase
}
