package app

// A computer that is only a client (gd1_launch.go) runs no backend, so
// nothing answered for its own settings: its Settings window loaded for
// ever, and a fold or a theme picked there was gone at the next launch.
// What was left was the other computer's Settings, which lists only what
// belongs to that computer (Discord: Kayphoon). Its settings are the row
// read at launch (launchTree), written straight back to the row
// (gd1Script "merge", as PUT /api/settings merges), and its Settings
// lists what works without a backend.

import (
	"encoding/json"
	"errors"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// gd1ClientTabs are the sections of a client-only computer's own
// Settings: the window, its theme and keys, the proxy its updates go
// through, in the sidebar's order. The rest is about the Alma it doesn't
// run.
var gd1ClientTabs = []string{"general", "ui", "themeConfig", "keybindings", "network", "about"}

// gd1ClientAnchors are the cards those sections draw there, of the ones
// whose sections drop some.
var gd1ClientAnchors = map[string]map[string]bool{
	"general": {
		"settings-general-confirm-delete": true, "settings-general-confirm-tab-close": true,
		"settings-general-confirm-quit": true, "settings-general-language": true,
		"settings-general-startup":  true,
		"settings-general-app-icon": true, "settings-general-logs": true,
		hiddenFeaturesAnchor: true,
	},
	"network": {"settings-network-proxy": true, "settings-network-remote-routes": true},
}

// swAnchorShown reports whether the card anchor of the section tab is drawn
// in a's Settings.
func (a *App) swAnchorShown(tab, anchor string) bool {
	if anchor == "" || !a.rcRoot().swClientOnly() || !a.swClientOnly() && !a.swMineTab(tab) {
		return true
	}
	only := gd1ClientAnchors[tab]
	return only == nil || only[anchor]
}

// swClientOnly reports whether a's Settings window is a client-only
// computer's own.
func (a *App) swClientOnly() bool {
	return a.rc.parent == nil && a.client == nil && a.settingsTree == nil && a.gd1IsClientOnly()
}

// localTree is this computer's settings: the backend's, or on a computer
// that is only a client the row's. nil while there are none.
func (a *App) localTree() map[string]any {
	if a.settingsTree == nil && a.swClientOnly() {
		return a.launchTree
	}
	return a.settingsTree
}

// gd1TakeTree makes tree the row as the windows read it.
func (a *App) gd1TakeTree(tree map[string]any) {
	a.launchTree = tree
	a.menusSyncSettingsKey() // Client-only mode skips menusSync.
	a.launchTC, _ = tree["themeConfig"].(map[string]any)
	a.launchUI, _ = tree["ui"].(map[string]any)
}

// localTreeSet puts v at a top-level key of localTree.
func (a *App) localTreeSet(k string, v any) {
	t := a.localTree()
	if t == nil {
		return
	}
	t[k] = v
	if a.settingsTree == nil {
		a.gd1TakeTree(t)
	}
}

// settingsWrite is the write of patch into this App's settings, to be run
// off the UI thread: its backend's PUT, or the row on a client-only
// computer. nil while there is neither.
func (a *App) settingsWrite(patch map[string]any) func() error {
	if c := a.client; c != nil {
		return func() error { return c.UpdateSettings(a.ctx, patch) }
	}
	if a.swClientOnly() {
		return a.gd1.writes.add(patch)
	}
	return nil
}

// gd1ApplyNetwork gives the row's network to what reads it here, as the
// settings the backend sends do (fetchSettings).
func (a *App) gd1ApplyNetwork() {
	b, err := json.Marshal(a.launchTree["network"])
	if err != nil {
		return
	}
	fxNetSetProxy(b)
	fxNetSetRoutes(b)
	a.x3NetChanged(b)
}

// errGd1NoRow: the row is made by the backend's first run; without one
// there is nothing to keep a setting in.
var errGd1NoRow = errors.New("this computer has no saved settings yet: run Alma on it once")

func gd1NoRowText() string {
	return i18n.T("settings.generalClient.noRow", "No settings are saved on this computer yet")
}

// gd1Writes are the row's writes, in the order they were made: each starts
// a Node, so two could end the wrong way round. What is added while one
// runs goes out together with the next.
type gd1Writes struct {
	run     sync.Mutex // held over a write
	mu      sync.Mutex
	pending map[string]any
	err     error // the last write's
}

func (w *gd1Writes) add(patch map[string]any) func() error {
	p, _ := deepCopy(patch).(map[string]any)
	w.mu.Lock()
	w.pending = gd1Merge(w.pending, p)
	w.mu.Unlock()
	return w.flush
}

func (w *gd1Writes) flush() error {
	w.run.Lock()
	defer w.run.Unlock()
	w.mu.Lock()
	p := w.pending
	w.pending = nil
	w.mu.Unlock()
	if p == nil { // went out with the write before
		return w.err
	}
	ok, err := gd1MergeDirect(p)
	if err == nil && !ok {
		err = errGd1NoRow
	}
	w.err = err
	return err
}

// gd1Merge is the server's deepMerge: objects key by key, anything else
// replaced.
func gd1Merge(target, source map[string]any) map[string]any {
	out := make(map[string]any, len(target)+len(source))
	for k, v := range target {
		out[k] = v
	}
	for k, v := range source {
		sm, sok := v.(map[string]any)
		tm, tok := out[k].(map[string]any)
		if sok && tok {
			out[k] = gd1Merge(tm, sm)
		} else {
			out[k] = v
		}
	}
	return out
}

// gd1Reload reads the row again, for the Settings window's Retry.
func (a *App) gd1Reload() {
	if a.settingsLoading {
		return
	}
	a.settingsLoading = true
	go func() {
		js := gd1ReadDirect()
		a.update(func() {
			a.settingsLoading = false
			a.Gd1LaunchTheme(js)
			a.invalidateAll()
		})
	}()
}

// settingsGeneralClient is General on a client-only computer.
func (a *App) settingsGeneralClient(c *ui.Context, p *theme.Palette) {
	T := i18n.T
	sgStack(c, func() {
		sGroup(c.Key("client"), p, T("remoteHandoff.clientOnly", "Use this computer only as a client"), func() {
			sRow(c.Key("run-locally"), p, T("settings.generalClient.runLocally", "Run Alma on this computer"),
				T("settings.generalClient.runLocallyDesc", "Restarts Alma with its own chats, agents and all of its settings"), func() {
					if sButton(c.Key("run-locally-now"), p, btnOutlineSm, T("remoteHandoff.restart", "Restart now"), false).Shrink(0).Clicked() {
						go a.gd1RunLocally()
					}
				})
		})
		sGroup(c.Key("behavior"), p, T("settings.generalGroups.behavior", "Behavior"), func() {
			a.featuresRow(c, p) // features_shown.go
			a.generalConfirmRows(c, p, true)
		})
		sGroup(c.Key("system"), p, T("settings.generalGroups.system", "System"), func() {
			a.generalLanguageRow(c, p)
			a.sw.toggleRow(c, p, "settings-general-startup", "general.autoStart",
				T("settings.startup.autoStart", "Launch at login"), "", false)
			a.generalAppIconRow(c, p)
			a.generalLogsRow(c, p)
		})
	})
}
