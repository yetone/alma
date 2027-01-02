//go:build !js

package mygo

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/internal/platform"
)

// Window state is what WindowOptions.StateKey remembers of a window, kept
// by the WindowStateStore, in window-state.json in PathUserData unless the
// app set its own. It is captured shortly after the window moves, resizes
// or changes state, when it settled (maximizing and full screen
// transitions resize the window on the way), and when it closes; it is
// saved when a window closes and when the app quits.

const windowStateFile = "window-state.json"

// How long a window's state must stay unchanged to be captured.
var windowStateDelay = 300 * time.Millisecond

// windowStates are the states of the store, loaded on first use. Main
// thread only.
var windowStates struct {
	loaded bool
	byKey  map[string]WindowState
	dirty  bool
}

func loadWindowStates() {
	if windowStates.loaded {
		return
	}
	windowStates.loaded = true
	states, err := App.windowStateStore().LoadWindowStates()
	if err != nil || states == nil { // without states, windows get their options
		states = map[string]WindowState{}
	}
	windowStates.byKey = states
}

// saveWindowStates saves the states if they changed. A save that fails
// keeps them for the next one, at the latest when the app quits.
func saveWindowStates() {
	if !windowStates.dirty {
		return
	}
	windowStates.dirty = App.windowStateStore().SaveWindowStates(maps.Clone(windowStates.byKey)) != nil
}

// windowStateStore is the store of App.SetWindowStateStore, or the file.
func (a *Application) windowStateStore() WindowStateStore {
	a.mu.Lock()
	s := a.stateStore
	a.mu.Unlock()
	if s == nil {
		return stateFile{}
	}
	return s
}

// stateFile is the default WindowStateStore: window-state.json in
// PathUserData.
type stateFile struct{}

func (stateFile) path() (string, error) {
	dir, err := App.Path(PathUserData)
	return filepath.Join(dir, windowStateFile), err
}

func (f stateFile) LoadWindowStates() (map[string]WindowState, error) {
	path, err := f.path()
	if err != nil {
		return nil, err
	}
	data, err := readAppFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var states map[string]WindowState
	if err := json.Unmarshal(data, &states); err != nil {
		return nil, err // a damaged file is ignored, and replaced by the next save
	}
	return states, nil
}

func (f stateFile) SaveWindowStates(states map[string]WindowState) error {
	path, err := f.path()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(states, "", "  ")
	if err != nil {
		return err
	}
	// An error, as Windows still reporting the file in use after rename's
	// retries, keeps the states for the next save.
	if err := os.WriteFile(path+".tmp", data, 0o644); err != nil {
		return err
	}
	return rename(path+".tmp", path)
}

// restoreWindowState applies the state saved under key to p. The saved
// bounds are kept inside the work area of a connected display
// (placeRestored), so a window saved on a display that is gone, or moved,
// or larger than the one it opens on, still shows whole, below the menu
// bar and above the Dock or taskbar.
func restoreWindowState(key string, p *platform.WindowOptions) {
	loadWindowStates()
	st, ok := windowStates.byKey[key]
	if !ok || st.Width <= 0 || st.Height <= 0 {
		return
	}
	r := placeRestored(Rectangle{st.X, st.Y, st.Width, st.Height}, Size{p.Width, p.Height}, backend().Screen().Displays())
	p.UseContentSize = false
	// Full screen only where the window still has it: one saved before the
	// app took it away would open filling the screen, with no button to
	// leave it.
	p.Maximized, p.FullScreen = st.Maximized, st.FullScreen && p.Fullscreenable
	p.X, p.Y, p.Width, p.Height = r.X, r.Y, r.Width, r.Height
	p.Center = false
}

// placeRestored returns where a window whose normal bounds were saved as r
// shows again. It keeps its place and size inside the work area of the
// display it shows on most, or is centered in the primary display's when it
// shows on none. Bounds as large as the work area are not normal bounds
// but a maximized or full-screen frame that was saved as them (by an older
// version, or Electron's, which saved the bounds of a full-screen window):
// a window given them would cover the display, be taken for a maximized
// one that cannot become smaller again, and, where the menu bar and the
// Dock hide, run under the menu bar with its edges out of reach. It gets
// def, its size of a first launch, centered on that display instead.
func placeRestored(r Rectangle, def Size, displays []platform.Display) Rectangle {
	if len(displays) == 0 {
		return r
	}
	pr := platform.Rect{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height}
	wa, shows := platform.PrimaryWorkArea(displays), false
	for _, d := range displays {
		if overlapArea(d.WorkArea, pr) > 0 {
			wa, shows = platform.WorkAreaFor(pr, displays), true
			break
		}
	}
	if wa.Width <= 0 || wa.Height <= 0 {
		return r
	}
	if fillsWorkArea(r, wa) {
		c := platform.Centered(platform.Size{Width: min(def.Width, wa.Width*9/10), Height: min(def.Height, wa.Height*9/10)}, wa)
		return Rectangle{c.X, c.Y, c.Width, c.Height}
	}
	if !shows {
		c := platform.Centered(platform.Size{Width: r.Width, Height: r.Height}, wa)
		return Rectangle{c.X, c.Y, c.Width, c.Height}
	}
	w, h := min(r.Width, wa.Width), min(r.Height, wa.Height)
	x := min(max(r.X, wa.X), wa.X+wa.Width-w)
	y := min(max(r.Y, wa.Y), wa.Y+wa.Height-h)
	return Rectangle{x, y, w, h}
}

// fillsWorkArea reports whether r is as large as the work area wa.
func fillsWorkArea(r Rectangle, wa platform.Rect) bool {
	return r.Width >= wa.Width && r.Height >= wa.Height
}

func overlapArea(a, b platform.Rect) int {
	w := min(a.X+a.Width, b.X+b.Width) - max(a.X, b.X)
	h := min(a.Y+a.Height, b.Y+b.Height) - max(a.Y, b.Y)
	if w <= 0 || h <= 0 {
		return 0
	}
	return w * h
}

// initState records the state of a window just created with the options
// p. A window that starts maximized or full screen has not shown its normal
// bounds yet, so they are the requested ones.
func (w *Window) initState(p *platform.WindowOptions) {
	if _, ok := windowStates.byKey[w.stateKey]; !ok && (p.Maximized || p.FullScreen) {
		st := WindowState{X: p.X, Y: p.Y, Width: p.Width, Height: p.Height, Maximized: p.Maximized, FullScreen: p.FullScreen}
		if p.Center {
			for _, d := range backend().Screen().Displays() {
				if d.Primary {
					st.X = d.WorkArea.X + (d.WorkArea.Width-st.Width)/2
					st.Y = d.WorkArea.Y + (d.WorkArea.Height-st.Height)/2
				}
			}
		}
		windowStates.byKey[w.stateKey] = st
		windowStates.dirty = true
		return
	}
	w.captureState()
}

// stateChanged captures the window's state once it stopped changing.
func (w *Window) stateChanged() {
	if w.stateKey == "" {
		return
	}
	if w.stateTimer != nil {
		w.stateTimer.Reset(windowStateDelay)
		return
	}
	w.stateTimer = time.AfterFunc(windowStateDelay, func() { postMain(w.captureState) })
}

// captureState records the window's current state under its key.
func (w *Window) captureState() {
	n := w.native
	if w.stateKey == "" || n == nil {
		return
	}
	loadWindowStates()
	prev := windowStates.byKey[w.stateKey]
	st := nextWindowState(prev, n.IsMaximized(), n.IsFullScreen(), n.IsMinimized(), Rectangle(n.Bounds()), backend().Screen().Displays())
	if st.Width <= 0 || st.Height <= 0 {
		return
	}
	if prev, ok := windowStates.byKey[w.stateKey]; !ok || prev != st {
		windowStates.byKey[w.stateKey] = st
		windowStates.dirty = true
	}
}

// nextWindowState is the state of a window that was prev, now maximized,
// full screen or minimized as told, with the bounds b. Only bounds of the
// normal state are kept as the normal bounds. Bounds as large as the work
// area of the display the window is on are a maximized or full-screen
// frame whatever the window says: one on its way out of full screen, whose
// style may say it left before its frame shrank back, or one filling the
// display as macOS's tiling does, which AppKit need not call zoomed. The window is kept as maximized, with
// the normal bounds it had before, so that it gets back to them.
func nextWindowState(prev WindowState, maximized, full, minimized bool, b Rectangle, displays []platform.Display) WindowState {
	st := prev
	st.Maximized, st.FullScreen = maximized, full
	if maximized || full || minimized || b.Width <= 0 || b.Height <= 0 {
		return st
	}
	if len(displays) > 0 {
		wa := platform.WorkAreaFor(platform.Rect{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height}, displays)
		if wa.Width > 0 && wa.Height > 0 && fillsWorkArea(b, wa) {
			st.Maximized = true
			return st
		}
	}
	st.X, st.Y, st.Width, st.Height = b.X, b.Y, b.Width, b.Height
	return st
}

// closeState captures the state of a closing window for the last time,
// and writes the states.
func (w *Window) closeState() {
	if w.stateTimer != nil {
		w.stateTimer.Stop()
		w.stateTimer = nil
	}
	w.captureState()
	saveWindowStates()
}

// fitNewWindow fits a new window's options to the displays (fitInWorkArea).
func fitNewWindow(p *platform.WindowOptions) {
	fitInWorkArea(p, backend().Screen().Displays())
}

// fitInWorkArea keeps a new window inside the work area of the display it
// opens on. Options larger than a small screen (Settings' 980 by 740 on a
// 1366 by 768 laptop at 125%) ran off its bottom with the window's edge and
// buttons out of reach, and a window opened 30 points from a maximized one
// ran off two edges; a minimum size larger than the work area kept it there.
func fitInWorkArea(p *platform.WindowOptions, displays []platform.Display) {
	if len(displays) == 0 || p.Maximized || p.FullScreen || p.Width <= 0 || p.Height <= 0 {
		return
	}
	wa := platform.PrimaryWorkArea(displays)
	if !p.Center {
		wa = platform.WorkAreaFor(platform.Rect{X: p.X, Y: p.Y, Width: p.Width, Height: p.Height}, displays)
	}
	if wa.Width <= 0 || wa.Height <= 0 {
		return
	}
	p.Width, p.Height = min(p.Width, wa.Width), min(p.Height, wa.Height)
	p.MinSize.Width, p.MinSize.Height = min(p.MinSize.Width, p.Width), min(p.MinSize.Height, p.Height)
	if !p.Center {
		p.X = min(max(p.X, wa.X), wa.X+wa.Width-p.Width)
		p.Y = min(max(p.Y, wa.Y), wa.Y+wa.Height-p.Height)
	}
}
