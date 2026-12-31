package app

// A remote chat's Settings: with the Alma side on another computer,
// Settings opens that computer's settings (jym: the sidebar connected to
// B, Settings still edited this one). The remote chat gets its own
// Settings window, read from and saved to the host's alma-server through
// its client, listing only the sections that live on the host: models,
// providers, agents, tools, memory and the like. What belongs to this
// computer's app (the window, theme, keys, updates, capture, network)
// stays in this computer's Settings. Its About page, listed in the remote
// Settings only, is that computer's Alma and its updates (rc_about.go);
// About asked for by name (the menu) is still this computer's.

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// rcSettingsTabs are the sections a remote chat's Settings lists.
var rcSettingsTabs = map[string]bool{
	"general": true, "providers": true, "agents": true, "channels": true,
	"git": true, "chat": true, "imageGen": true, "prompts": true,
	"workspace": true, "rtkSavings": true,
	"memory": true, "mcp": true, "skills": true, "plugins": true,
	"hooks": true, "cron": true, "people": true, "websearch": true,
	"secrets": true, "personal": true, "bots": true, "permissions": true, "usage": true,
}

var etClientTabs = []string{"general", "computer", "secrets", "usage", "about"}

// swTabShown is settingsTabShown for a's Settings window: on a remote
// chat, only rcSettingsTabs; on a computer that is only a client, only
// gd1ClientTabs.
func (a *App) swTabShown(id string) bool {
	if a.easytierMode {
		return slices.Contains(etClientTabs, id)
	}
	if id == "computer" {
		return false
	}
	if a.rc.parent != nil && !rcSettingsTabs[id] && id != "about" {
		return false
	}
	if a.swClientOnly() && !slices.Contains(gd1ClientTabs, id) {
		return false
	}
	return settingsTabShown(id)
}

// swTree is the settings a's Settings window edits: the host's on a
// remote chat (nil until read), this computer's otherwise.
func (a *App) swTree() map[string]any {
	if a.rc.parent != nil {
		return a.rc.settings
	}
	return a.localTree()
}

// rcSettingsTab is the section a remote chat's Settings opens on, or
// false when it is not the host's (About, Keybindings…): this computer's
// Settings opens instead.
func (a *App) rcSettingsTab(tab string) (string, bool) {
	if a.client == nil || (tab != "" && !rcSettingsTabs[tab]) {
		return "", false
	}
	if tab == "" && a.settingsTab != "" && !rcSettingsTabs[a.settingsTab] {
		tab = "general"
	}
	return tab, true
}

// rcLoadSettings reads the host's whole settings tree for its Settings
// window, with bounded automatic retry on transient errors.
func (a *App) rcLoadSettings() {
	c := a.client
	if c == nil {
		return
	}
	seq, reqCtx, cancel, wake := a.beginSettingsLoad()
	a.update(func() {
		if a.client != nil && a.client != c || a.settingsFetchSeq.Load() != seq {
			return
		}
		if a.rc.settings == nil {
			a.settingsLoading = true
			a.settingsLoadErr = ""
		}
	})
	a.rcLoadSettingsRun(c, seq, reqCtx, cancel, wake)
}

func (a *App) rcLoadSettingsRun(c *api.Client, seq uint64, reqCtx context.Context, cancel context.CancelFunc, wake <-chan struct{}) {
	defer cancel()
	s, err := a.fetchSettingsWithRetry(reqCtx, wake, c, seq, "remote settings", nil)
	if err != nil {
		a.update(func() {
			if a.client != nil && a.client != c || a.settingsFetchSeq.Load() != seq {
				return
			}
			a.clearSettingsLoadHandle(seq)
			a.settingsLoading = false
			if a.rc.settings == nil {
				a.settingsLoadErr = err.Error()
			}
		})
		return
	}
	tree := map[string]any{}
	for k, raw := range s {
		var v any
		if json.Unmarshal(raw, &v) == nil {
			tree[k] = v
		}
	}
	w7NormalizeTree(tree)
	a.update(func() {
		if a.client != nil && a.client != c || a.settingsFetchSeq.Load() != seq {
			return
		}
		a.clearSettingsLoadHandle(seq)
		a.settingsLoading = false
		a.settingsLoadErr = ""
		if a.sw.dirty() {
			return // an edit not written yet stays; its save brings the tree
		}
		a.rcAdoptSettings(tree)
	})
}

// rcAdoptSettings takes a tree the host has (read, or just saved): the
// Settings window's copy, and what of it the chat reads (its models,
// the sidebar's host keys).
func (a *App) rcAdoptSettings(tree map[string]any) {
	// A new tree: the window's copy is taken from it again (begin)
	// unless an edit is waiting.
	a.rc.settings, _ = deepCopy(tree).(map[string]any)
	if chat, ok := tree["chat"].(map[string]any); ok {
		if m, ok := chat["defaultModel"].(string); ok {
			a.defaultModel = m
		}
		a.rcTakeHostIncognito(chat["incognitoByDefault"])
		a.rc.hostSelActions, _ = chat["selectionActions"].([]any)
		a.rc.hostSelKnown = true
	}
	if fav, ok := tree["favoriteModels"].([]any); ok {
		a.favoriteModel = a.favoriteModel[:0:0]
		for _, f := range fav {
			if s, ok := f.(string); ok {
				a.favoriteModel = append(a.favoriteModel, s)
			}
		}
	}
	if u, ok := tree["ui"].(map[string]any); ok {
		a.rcApplyHostUI(u)
	}
	if a.sw.win != nil {
		a.sw.win.Invalidate()
	}
	if a.win != nil {
		a.win.Invalidate()
	}
}

// settingsApp is the App whose Settings ⌘, and the herdr sidebar's gear
// open: on the herdr side with another computer picked, that computer's
// (as the Alma side does with its picked computer), so Settings follows
// what the window shows (Discord: jym). This computer's while that
// computer's chat isn't connected.
func (a *App) settingsApp() *App {
	if a.rc.parent != nil || !a.hdsOn() {
		return a
	}
	sel := a.hdsSelected()
	if sel.Host == nil || !sel.Host.Remote || sel.Host.ID == herdr.LocalHostID {
		return a
	}
	if k := a.rcKid(sel.Host.ID); k != nil && k.rcReady() {
		return k
	}
	return a
}
