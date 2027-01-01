package app

// The launch target (electron/main.ts, "Launch target: this computer's
// Alma, a remembered host, or (client-only) only hosts"): what opens when
// Alma starts, and on a Dock click / second launch with no window open. A
// host opens in the main window's native chat (rc_open.go) only after it
// answered, so a launch never shows an empty window; an unreachable host
// falls back to this computer's chat with a notice (or, client-only, to a
// dialog that can always leave). The main window is main.go's, created
// hidden unless the launch shows it.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/sidecar"
)

// gd1State is the launch state. mu guards it: the launch runs on its own
// goroutine (the dialogs and the probe block), window events on the UI.
type gd1State struct {
	mu         sync.Mutex
	on         bool // Gd1Start ran (a real app, not a test view)
	clientOnly bool // clientOnlyMode
	localShown bool // the local window was opened (Electron: win exists)
	launching  bool
	ready      bool    // apiServerReady || clientOnlyMode
	settings   *string // the settings JSON read before the window, for the first launch
	lastNoted  string  // lastNotedWindow
	saves      chan map[string]any
	writes     gd1Writes // the settings row's, client-only (gd1_client_settings.go)

	// Tests swap these.
	openFn     func(id string) bool // rcOpenHostWait
	showFn     func()               // showLocalWindow
	relaunchFn func(args []string)
	quitFn     func()

	// startMin is how the first launch shows this computer's window when
	// Start minimized is on (startMinimizedMode), until it has shown.
	startMin string

	// afterLaunch runs once the first launch target has opened (client-only:
	// initializeAutoUpdater after openLaunchTarget).
	afterLaunch func()
}

var (
	// gd1ProbeFn is probeRemoteHost.
	gd1ProbeFn = func(ctx context.Context, link string) error { return hdmRemote().Gd1Probe(ctx, link) }
	// gd1DialogFn is dialog.showMessageBox.
	gd1DialogFn = mygo.Dialog.Message
	// gd1ClipboardFn is clipboard.readText.
	gd1ClipboardFn = func() string {
		b, _ := mygo.Clipboard.ReadFormat(transfer.Text)
		return string(b)
	}
	// gd1ReadDirect and gd1PatchDirect are remoteLaunchStore.ts;
	// gd1MergeDirect is gd1_client_settings.go.
	gd1ReadDirect  = func() string { return gd1StoreFn().readJSON() }
	gd1PatchDirect = func(patch map[string]any) bool { return gd1StoreFn().patch(patch) }
	gd1MergeDirect = func(patch map[string]any) (bool, error) { return gd1StoreFn().merge(patch) }
	// gd1Argv is process.argv.
	gd1Argv = func() []string { return os.Args }
	// gd1Locale is app.getLocale().
	gd1Locale = func() string { return mygo.App.Locale() }
	// gd1InstallCLI is installCliWrapper, which origin runs before the
	// client-only check.
	gd1InstallCLI = sidecar.Fa6InstallCLI
)

// Gd1Prefetch starts reading the settings row as the process starts, so
// the launch decision (Gd1ClientOnly) rarely waits for it.
func Gd1Prefetch() func() string {
	ch := make(chan string, 1)
	go func() { ch <- gd1ReadDirect() }()
	var once sync.Once
	var js string
	return func() string {
		once.Do(func() { js = <-ch })
		return js
	}
}

// Gd1ClientOnly is clientOnlyRequested(process.argv, readRemoteLaunch()),
// decided before any window: true means no backend, no ports and no local
// database writes. It keeps the settings read for the first launch.
func (a *App) Gd1ClientOnly(settingsJSON string) bool {
	s := &a.gd1
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings = &settingsJSON
	s.clientOnly = gd1ClientOnlyRequested(gd1Argv(), gd1RemoteLaunchFromJSON(settingsJSON))
	return s.clientOnly
}

// Gd1OpensLocal reports whether the first launch target is this computer's
// window, so main.go creates it shown (no hidden window, no flash).
func (a *App) Gd1OpensLocal() bool {
	s := &a.gd1
	s.mu.Lock()
	clientOnly := s.clientOnly
	js := ""
	if s.settings != nil {
		js = *s.settings
	}
	s.mu.Unlock()
	if clientOnly {
		return false
	}
	return gd1DecideLaunchTarget(gd1RemoteLaunchFromJSON(js), gd1HostRefs(), false).Kind == "local"
}

// Gd1Start wires the launch into the attached main window and opens the
// launch target. Client-only it also installs the client-only menu and
// the Dock / second-instance handling, which SetupSystem does otherwise.
func (a *App) Gd1Start(shown bool) {
	s := &a.gd1
	s.mu.Lock()
	s.on = true
	s.localShown = shown
	clientOnly := s.clientOnly
	s.mu.Unlock()
	if w := a.win; w != nil {
		w.OnShow(func() {
			a.gd1SetLocalShown()
			a.updRestoreOnWindowShow()
		})
		w.OnFocus(func() { a.gd1NoteFocused("local", "") })
	}
	a.updRestoreArm()
	if clientOnly {
		go gd1InstallCLI() // main.go's go sidecar.Fa6InstallCLI(), which the backend path runs
		log.Printf("[RemoteLaunch] Client-only mode: not starting the local backend")
		gd1ClientOnlySystem(a)
		a.hdsConnectClientOnly() // hds_state.go: the hosts' chats, with no local server
		s.mu.Lock()
		s.afterLaunch = a.gd1ClientOnlyUpdater
		s.mu.Unlock()
		a.Gd1Launch()
	}
}

// gd1ClientOnlyUpdater is initializeAutoUpdater for client-only: the
// native updater needs no backend; the settings it follows (the network
// proxy, general.autoDownloadUpdates) come from the settings row, as
// auto-updater.ts reads them from the database.
func (a *App) gd1ClientOnlyUpdater() {
	var data struct {
		Network json.RawMessage `json:"network"`
	}
	if js := gd1ReadDirect(); js != "" && json.Unmarshal([]byte(js), &data) == nil && len(data.Network) > 0 {
		fxNetSetProxy(data.Network)
	}
	a.update(a.cvUpdaterStart)
}

// gd1IsClientOnly reports whether this process runs client-only.
func (a *App) gd1IsClientOnly() bool {
	a.gd1.mu.Lock()
	defer a.gd1.mu.Unlock()
	return a.gd1.clientOnly
}

// gd1AutoDownload is isAutoDownloadEnabled from the settings row (a
// client-only process has no settings tree).
func gd1AutoDownload() bool {
	var data struct {
		General struct {
			AutoDownloadUpdates any `json:"autoDownloadUpdates"`
		} `json:"general"`
	}
	js := gd1ReadDirect()
	if js == "" || json.Unmarshal([]byte(js), &data) != nil {
		return true // ux_autoupd.go: unset is on
	}
	return uxAutoDownload(data.General.AutoDownloadUpdates)
}

// gd1ClientOnlySystem is the client-only menu and the Dock click / second
// launch, which SetupSystem does otherwise (tests swap it).
var gd1ClientOnlySystem = func(a *App) {
	a.gd1ClientOnlyMenu()
	mygo.App.OnActivate(func(bool) { a.gd1OnActivate() })
	mygo.App.OnSecondInstance(func([]string, string) { a.update(func() { a.gd1OnActivate() }) })
}

// Gd1Boot wires the launch into the attached main window and reports
// whether this is a client-only process, where app.whenReady stops: it
// opens a host and never starts the backend (no API server, no ports, no
// local database writes) or the tray. Otherwise main.go starts the rest,
// and calls Gd1Launch once the server is up.
func (a *App) Gd1Boot(shown bool) bool {
	a.Gd1Start(shown)
	a.gd1.mu.Lock()
	defer a.gd1.mu.Unlock()
	return a.gd1.clientOnly
}

// Gd1Launch opens the launch target once the backend runs (startServer()
// .then(openLaunchTarget)); client-only, at once.
func (a *App) Gd1Launch() {
	a.gd1.mu.Lock()
	a.gd1.ready = true
	a.gd1.mu.Unlock()
	a.gd1Launch()
}

// Gd1ShowLocal opens this computer's window (the backend failed: its
// error shows there, Start minimized or not).
func (a *App) Gd1ShowLocal() {
	a.gd1.mu.Lock()
	a.gd1.startMin = ""
	a.gd1.mu.Unlock()
	a.gd1ShowLocal()
}

func (a *App) gd1SetLocalShown() {
	a.gd1.mu.Lock()
	a.gd1.localShown = true
	a.gd1.mu.Unlock()
}

// gd1OnActivate is the activate / second-instance handler for when no
// local window is open: a host window comes forward, else the launch
// target opens again. It reports whether it handled the event; false
// leaves it to menusShowWindow (the local window exists).
func (a *App) gd1OnActivate() bool {
	a.updRestoreCancelOSWorkspace("activate")
	s := &a.gd1
	s.mu.Lock()
	s.startMin = "" // asked for the window: Start minimized is over
	on, local, ready := s.on, s.localShown, s.ready
	s.mu.Unlock()
	if !on || (local && a.win != nil && !a.win.IsDestroyed()) {
		return false
	}
	if ready {
		a.gd1Launch()
	}
	return true
}

func gd1FocusWindow(w *mygo.Window) {
	if w.IsMinimized() {
		w.Restore()
	}
	winBringOnScreen(w) // win_onscreen.go
	w.Show()
	w.Focus()
}

// gd1HostRefs is the remembered hosts, most recently opened first.
func gd1HostRefs() []gd1HostRef {
	var out []gd1HostRef
	for _, h := range hoStoreFn().list() {
		out = append(out, gd1HostRef{ID: h.ID, Label: h.Label})
	}
	return out
}

func gd1LabelOf(hosts []gd1HostRef, id string) string {
	for _, h := range hosts {
		if h.ID == id {
			return h.Label
		}
	}
	return ""
}

// gd1ReadSettings is readStoredSettingsJson: through the backend once it
// runs, else straight from the settings row.
func (a *App) gd1ReadSettings() string {
	if c := a.gd1Client(); c != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if m, err := c.Settings(ctx); err == nil {
			b, _ := json.Marshal(m)
			return string(b)
		}
	}
	return gd1ReadDirect()
}

// gd1LaunchCopy is launchCopy.
func (a *App) gd1Copy(js string) gd1Copy {
	lang := gd1LanguageFromJSON(js)
	if lang == "" {
		lang = gd1Locale()
	}
	return gd1LaunchCopy(lang)
}

// gd1Launch is openLaunchTarget, single-flight: a Dock click while the
// launch runs does nothing more.
func (a *App) gd1Launch() {
	s := &a.gd1
	s.mu.Lock()
	if s.launching {
		s.mu.Unlock()
		return
	}
	s.launching = true
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			s.launching = false
			s.mu.Unlock()
		}()
		a.gd1OpenLaunchTarget()
		s.mu.Lock()
		after := s.afterLaunch
		s.afterLaunch = nil
		s.mu.Unlock()
		if after != nil {
			after()
		}
	}()
}

func (a *App) gd1OpenLaunchTarget() {
	defer a.update(func() { a.updRestoreNoteLaunchDone() })
	s := &a.gd1
	s.mu.Lock()
	clientOnly := s.clientOnly
	var js string
	if s.settings != nil {
		js, s.settings = *s.settings, nil
		s.mu.Unlock()
	} else {
		s.mu.Unlock()
		js = a.gd1ReadSettings()
	}
	hosts := gd1HostRefs()
	target := gd1DecideLaunchTarget(gd1RemoteLaunchFromJSON(js), hosts, clientOnly)
	if clientOnly {
		id := ""
		if target.Kind == "remote" {
			id = target.HostID
		}
		if active, rHost, _ := a.updRestoreLaunchSession(); active && rHost != "" && rHost != "local" {
			id = rHost
		}
		a.gd1ConnectClientOnly(id, "")
		return
	}
	if a.openPathHasPending() {
		a.gd1ShowLocal()
		return
	}
	if active, _, _ := a.updRestoreLaunchSession(); active {
		a.gd1ShowLocal()
		return
	}
	hostID := ""
	switch target.Kind {
	case "remote":
		hostID = target.HostID
	case "ask":
		if picked := a.gd1PickHost(a.gd1Copy(js).askMessage, true, js); picked != "local" {
			hostID = picked
		}
	}
	if hostID == "" {
		a.gd1ShowLocal()
		return
	}
	if err := a.gd1OpenRemoteHost(hostID); err != nil {
		log.Printf("[RemoteLaunch] %s unreachable, opening this computer's Alma: %v", hostID, err)
		a.gd1ShowLocal()
		host := gd1LabelOf(hosts, hostID)
		if host == "" {
			host = hostID
		}
		msg := err.Error()
		a.update(func() { a.gd1Notice(hostID, host, msg, false) })
	}
}

// gd1ShowLocal is showLocalWindow. With Start minimized the first launch
// leaves the window in the tray (or the Dock), or minimizes it where there
// is no tray icon to bring it back from; it shows from there as ever.
func (a *App) gd1ShowLocal() {
	a.gd1.mu.Lock()
	mode := a.gd1.startMin
	a.gd1.startMin = ""
	a.gd1.mu.Unlock()
	if mode == startMinHide {
		a.updRestoreCancelOSWorkspace("start-minimized")
		log.Printf("[Startup] Start minimized: the window stays hidden")
		return
	}
	a.gd1SetLocalShown()
	a.update(func() {
		if fn := a.gd1.showFn; fn != nil {
			fn()
			return
		}
		if a.updRestoreIsSilentLaunch() {
			a.menusShowWindowSilent()
		} else {
			a.menusShowWindow()
		}
		if mode == startMinMinimize && a.win != nil && !a.win.IsDestroyed() {
			a.win.Minimize()
		}
	})
}

// gd1OpenRemoteHost is openRemoteHost: it shows a remembered host's chat
// in the main window (rc_open.go), only once the host is reachable. It
// blocks; not on the UI thread.
func (a *App) gd1OpenRemoteHost(id string) error {
	store := hoStoreFn()
	link, err := store.hdmLink(id)
	if err != nil {
		return err
	}
	if err := gd1ProbeFn(context.Background(), link); err != nil {
		return err
	}
	if _, err := store.open(id); err != nil {
		return err
	}
	open := a.rcOpenHostWait
	if fn := a.gd1.openFn; fn != nil {
		open = fn
	} else if active, _, agents := a.updRestoreLaunchSession(); active {
		open = func(hostID string) bool { return a.rcOpenHostRestoreWait(hostID, agents) }
	}
	if !open(id) {
		return errors.New(gd1LaunchCopy(gd1Locale()).chatUnavailable)
	}
	a.gd1NoteFocused("remote", id)
	return nil
}

func (a *App) gd1Quit() {
	if fn := a.gd1.quitFn; fn != nil {
		fn()
		return
	}
	mygo.App.Quit()
}

// gd1NoteFocused is noteFocusedWindow: it remembers which window the user
// is in, so the next launch / Dock click reopens it.
func (a *App) gd1NoteFocused(kind, hostID string) {
	if a.menus.sys.quitting {
		return // windows closing on quit move focus around
	}
	s := &a.gd1
	s.mu.Lock()
	if !s.on || (kind == "local" && s.clientOnly) {
		s.mu.Unlock()
		return
	}
	key := "local"
	if kind == "remote" {
		key = "remote:" + hostID
	}
	if key == s.lastNoted {
		s.mu.Unlock()
		return
	}
	s.lastNoted = key
	s.mu.Unlock()
	if kind == "remote" {
		var last any
		if hostID != "" {
			last = hostID
		}
		a.gd1Save(map[string]any{"lastWindow": "remote", "lastHostId": last})
	} else {
		a.gd1Save(map[string]any{"lastWindow": "local"})
	}
}

// gd1Save is saveRemoteLaunch: through the backend (POST /api/remote-launch,
// APIServer.patchRemoteLaunch under the settings lock) once it runs, else
// (client-only, or a backend without the route) a small write to the
// existing settings row. Saves go out in order.
func (a *App) gd1Save(patch map[string]any) {
	s := &a.gd1
	s.mu.Lock()
	if s.saves == nil {
		s.saves = make(chan map[string]any, 64)
		go a.gd1Saver(s.saves)
	}
	ch := s.saves
	s.mu.Unlock()
	select {
	case ch <- patch:
	default:
		log.Printf("[RemoteLaunch] save dropped: queue full")
	}
}

func (a *App) gd1Saver(ch chan map[string]any) {
	for patch := range ch {
		client := a.gd1Client()
		if client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err := client.Gd1PatchRemoteLaunch(ctx, patch)
			cancel()
			if err == nil {
				continue
			}
			var ae *api.Error
			if !errors.As(err, &ae) || ae.Status != 404 {
				log.Printf("[RemoteLaunch] save failed: %v", err)
				continue
			}
		}
		gd1PatchDirect(patch)
	}
}

// gd1Client is the backend's client when apiServerReady.
func (a *App) gd1Client() *api.Client {
	if a.gd1.clientOnly {
		return nil
	}
	ch := make(chan *api.Client, 1)
	a.update(func() { ch <- a.client })
	select {
	case c := <-ch:
		return c
	case <-time.After(5 * time.Second):
		return nil
	}
}

// gd1PickHost is pickHost: the native host picker. It returns a host id,
// "local", or "" when cancelled.
func (a *App) gd1PickHost(message string, includeLocal bool, js string) string {
	copy := a.gd1Copy(js)
	hosts := gd1HostRefs()
	if len(hosts) > 8 {
		hosts = hosts[:8]
	}
	var buttons []string
	for _, h := range hosts {
		buttons = append(buttons, h.Label)
	}
	if includeLocal {
		buttons = append(buttons, copy.thisComputer)
	}
	buttons = append(buttons, copy.cancel)
	res, err := gd1DialogFn(mygo.MessageOptions{Type: mygo.MessageQuestion, Title: copy.askTitle, Message: message,
		Buttons: buttons, CancelButton: len(buttons) - 1, DefaultButton: 0})
	if err != nil {
		return ""
	}
	switch {
	case res.Button >= 0 && res.Button < len(hosts):
		return hosts[res.Button].ID
	case includeLocal && res.Button == len(hosts):
		return "local"
	}
	return ""
}

// gd1HostFromClipboard is hostFromClipboard: a pairing link the user
// copied, remembered as a host.
func gd1HostFromClipboard() string {
	link := strings.TrimSpace(gd1ClipboardFn())
	store := hoStoreFn()
	if _, ok := hoParsePairing(link); !ok || !store.canRemember() {
		return ""
	}
	h, err := store.remember(link, "")
	if err != nil {
		return ""
	}
	_ = hdmRemote().Relink(h.ID) // its link may name another relay now
	return h.ID
}

// gd1ConnectClientOnly is connectClientOnly: keep trying hosts until one
// opens, the user chooses to run Alma locally, or quits. Never a dead
// end; every dialog can leave client-only mode. It blocks.
func (a *App) gd1ConnectClientOnly(hostID, firstErr string) {
	errMsg := firstErr
	for {
		js := gd1ReadDirect()
		copy := a.gd1Copy(js)
		if hostID != "" && errMsg == "" {
			err := a.gd1OpenRemoteHost(hostID)
			if err == nil {
				return
			}
			errMsg = err.Error()
		}
		hosts := gd1HostRefs()
		_, linkOK := hoParsePairing(strings.TrimSpace(gd1ClipboardFn()))
		clipboardOK := linkOK && hoStoreFn().canRemember()
		label := gd1LabelOf(hosts, hostID)
		type action struct {
			label string
			run   func() bool // true: done
		}
		var actions []action
		if hostID != "" {
			actions = append(actions, action{copy.retry, func() bool { return false }})
		}
		others := 0
		if hostID != "" {
			others = 1
		}
		if len(hosts) > others {
			actions = append(actions, action{copy.otherHost, func() bool {
				if picked := a.gd1PickHost(copy.chooseHost, false, js); picked != "" && picked != "local" {
					hostID = picked
				}
				return false
			}})
		}
		if clipboardOK {
			actions = append(actions, action{copy.useClipboardLink, func() bool {
				if id := gd1HostFromClipboard(); id != "" {
					hostID = id
				}
				return false
			}})
		}
		actions = append(actions, action{copy.runLocally, func() bool {
			a.gd1RunLocally()
			return true
		}})
		actions = append(actions, action{copy.quit, func() bool {
			lcNoteQuit("remote-launch-notice:quit", nil)
			a.gd1Quit()
			return true
		}})
		opts := mygo.MessageOptions{Type: mygo.MessageInfo, Title: "Alma", Message: copy.noHostMessage, Detail: copy.noHostDetail,
			DefaultButton: 0, CancelButton: len(actions) - 1}
		if hostID != "" {
			if label == "" {
				label = hostID
			}
			opts.Type, opts.Message = mygo.MessageWarning, copy.cannotReach(label)
			opts.Detail = strings.TrimSpace(errMsg + "\n\n" + copy.clientOnlyDetail)
		}
		for _, ac := range actions {
			opts.Buttons = append(opts.Buttons, ac.label)
		}
		res, err := gd1DialogFn(opts)
		pick := len(actions) - 1 // dismissed: the cancel button (Quit)
		if err == nil && res.Button >= 0 && res.Button < len(actions) {
			pick = res.Button
		}
		if actions[pick].run() {
			return
		}
		errMsg = ""
	}
}

// gd1RunLocally is runAlmaLocally: the setting goes off for good and Alma
// restarts with its own backend, opening this computer's window. Client-only
// noted the host it was in as lastWindow "remote", and with openOnLaunch
// "lastRemote" (the default) the restart would open that host again and keep
// this computer's window hidden: running locally could never be reached.
func (a *App) gd1RunLocally() {
	gd1PatchDirect(map[string]any{"clientOnly": false, "lastWindow": "local"})
	var args []string
	for _, arg := range gd1Argv()[1:] {
		if arg != gd1ClientOnlyFlag {
			args = append(args, arg)
		}
	}
	a.gd1Relaunch(args)
}

// gd1Relaunch is relaunchAlma: start again with args, then quit.
func (a *App) gd1Relaunch(args []string) {
	if fn := a.gd1.relaunchFn; fn != nil {
		fn(args)
		return
	}
	lcNoteQuit("relaunch:remote-launch", nil)
	if u := pkgNativeUpdater(); u != nil && ge1RelaunchStaged(u, a.gd1Quit) { // ge1_update_onquit.go
		return
	}
	os.Args = append([]string{os.Args[0]}, args...) // mygo relaunches with os.Args[1:]
	mygo.App.Relaunch()
}

// gd1ClientOnlyMenu is installClientOnlyMenu: the remembered hosts, and
// the way back to running Alma locally.
func (a *App) gd1ClientOnlyMenu() {
	copy := a.gd1Copy(gd1ReadDirect())
	var items []*mygo.MenuItem
	for _, h := range gd1HostRefs() {
		id := h.ID
		items = append(items, &mygo.MenuItem{Label: h.Label, Click: func(*mygo.MenuItem, *mygo.Window) {
			go a.gd1ConnectClientOnly(id, "")
		}})
	}
	if len(items) > 0 {
		items = append(items, mygo.Separator())
	}
	items = append(items, &mygo.MenuItem{Label: copy.runLocally, Click: func(*mygo.MenuItem, *mygo.Window) { go a.gd1RunLocally() }})
	hosts := &mygo.MenuItem{Label: copy.hostsMenu, Submenu: items}
	var top []*mygo.MenuItem
	if runtime.GOOS == "darwin" {
		top = []*mygo.MenuItem{a.menusAlmaMenu(), {Role: mygo.RoleEditMenu}, {Role: mygo.RoleViewMenu}, hosts, {Role: mygo.RoleWindowMenu}}
	} else {
		top = []*mygo.MenuItem{{Role: mygo.RoleFileMenu}, {Role: mygo.RoleEditMenu}, {Role: mygo.RoleViewMenu}, hosts}
	}
	mygo.App.SetMenu(mygo.NewMenu(top))
}
