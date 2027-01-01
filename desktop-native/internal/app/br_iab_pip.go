package app

// IabManager.maybeAutoShowPip: when the agent browses and that workspace's
// Browser panel is not on screen, the floating PiP mirror comes up on its
// own (chat.browserAutoPip, on unless false), without taking focus. A
// mirror the user closed stays closed for automatic shows until it has been
// quiet for ten minutes (pipStack's DISMISS_LAPSE_MS); when the panel comes
// on screen, that workspace's mirror goes away (main.ts
// iab:browser-visible -> hidePreviewPipFor).

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const brIabPipDismissLapse = 10 * time.Minute

var (
	// brIabPipQuiet makes the next PiP window open without focus
	// (bpPipShow's hook).
	brIabPipQuiet atomic.Bool

	brIabPipMu        sync.Mutex
	brIabPipDismissed = map[string]time.Time{} // item id -> last quiet refresh
	brIabPanelWas     = map[*App]string{}      // workspace key whose panel was on screen
)

// brIabPipTakeQuiet reports (once) whether the PiP being opened is an
// automatic one.
func brIabPipTakeQuiet() bool { return brIabPipQuiet.Swap(false) }

// brIabPanelVisible: the artifact dock is open on its Browser tab for that
// workspace (the renderer's iab:browser-visible).
func (a *App) brIabPanelVisible(key string) bool {
	s := a.artS()
	return a.artOwner() != "" && s.open && s.tab == artTabPreview && bpWsKey(s.stripID()) == key
}

// brIabMaybeAutoPip runs on the UI thread after the agent opened a fresh tab
// and after each navigation.
func (a *App) brIabMaybeAutoPip(key string, t *bpTab) {
	if t == nil || (!t.creating && a.brIabPageOf(t) == nil) {
		return
	}
	if a.brIabPanelVisible(key) || !a.bpPipAutoShow() {
		return
	}
	w := a.bpS().ws[key]
	if w == nil {
		return
	}
	id := a.c4PipID(w, t) // c4_pip.go
	for _, it := range a.bpS().pip.items {
		if it.id == id && a.bpPipOpen() {
			return // already mirrored
		}
	}
	brIabPipMu.Lock()
	if at, ok := brIabPipDismissed[id]; ok {
		if time.Since(at) <= brIabPipDismissLapse {
			brIabPipDismissed[id] = time.Now()
			brIabPipMu.Unlock()
			return
		}
		delete(brIabPipDismissed, id)
	}
	brIabPipMu.Unlock()
	if !a.bpPipOpen() {
		brIabPipQuiet.Store(true)
		a.bpS().pip.autoShown = true
	}
	a.bpPipOpenTab(w, t)
}

// brIabPipNoteClose records the user's close (the panel's × button): only
// automatic shows respect it.
func (a *App) brIabPipNoteClose(it *bpPipItem) {
	ps := &a.bpS().pip
	brIabPipMu.Lock()
	defer brIabPipMu.Unlock()
	if len(ps.items) > 1 && it != nil {
		brIabPipDismissed[it.id] = time.Now()
		return
	}
	for _, x := range ps.items {
		brIabPipDismissed[x.id] = time.Now()
	}
}

// brIabPipManual clears the record when the user asks for the mirror by
// hand (upsertPresentation without auto).
func brIabPipManual(t *bpTab) {
	if t == nil {
		return
	}
	brIabPipMu.Lock()
	delete(brIabPipDismissed, c4PipTabID(t)) // c4_pip.go
	brIabPipMu.Unlock()
}

// brIabPipFrame runs once per main-window frame: when a workspace's Browser
// panel comes on screen, its browser mirrors are retired.
func (a *App) brIabPipFrame() {
	key := ""
	if s := a.artS(); a.artOwner() != "" && s.open && s.tab == artTabPreview {
		key = bpWsKey(s.stripID())
	}
	brIabPipMu.Lock()
	was := brIabPanelWas[a]
	brIabPanelWas[a] = key
	brIabPipMu.Unlock()
	if key == was || key == "" {
		return
	}
	w := a.bpS().ws[key]
	if w == nil {
		return
	}
	var ids []string
	for _, it := range a.bpS().pip.items {
		if it.kind == "browser" && it.ws == w {
			ids = append(ids, it.id)
		}
	}
	for _, id := range ids {
		a.bpPipRetire(id)
	}
}

// brIabPipBrowserWorkspace returns the workspace key of the active (or first)
// browser mirror in the PiP stack, or "".
func (a *App) brIabPipBrowserWorkspace() string {
	ps := &a.bpS().pip
	if it := a.bpPipActive(); it != nil && it.kind == "browser" && it.ws != nil {
		return a.c4PipKeyOf(it.ws)
	}
	for _, it := range ps.items {
		if it.kind == "browser" && it.ws != nil {
			return a.c4PipKeyOf(it.ws)
		}
	}
	return ""
}

// brIabPipResolveTarget picks the workspace and tab to mirror for an explicit
// PiP show/toggle call (UI thread), falling back to a background tab with a
// URL even when the dock is closed or the tab's view needs revival.
func (a *App) brIabPipResolveTarget(ws string) (string, *bpWs, *bpTab, error) {
	if b, err := a.brIabResolve1(ws); err == nil {
		if w := a.bpS().ws[b.key]; w != nil && b.tab != nil {
			return b.key, w, b.tab, nil
		}
	}
	if ws != "" {
		k := bpWsKey(ws)
		if w := a.bpS().ws[k]; w != nil {
			if t := c4PipBound(w); t != nil && t.url != "" {
				return k, w, t, nil
			}
			for _, cand := range w.tabs {
				if cand.url != "" {
					return k, w, cand, nil
				}
			}
		}
		return "", nil, nil, fmt.Errorf("No in-app browser bound for workspace %s. Open the Preview panel first.", ws)
	}
	keys := make([]string, 0, len(a.bpS().ws))
	for k := range a.bpS().ws {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	type cand struct {
		key string
		w   *bpWs
		t   *bpTab
	}
	var cands []cand
	for _, k := range keys {
		w := a.bpS().ws[k]
		if t := c4PipBound(w); t != nil && t.url != "" {
			cands = append(cands, cand{k, w, t})
			continue
		}
		for _, t := range w.tabs {
			if t.url != "" {
				cands = append(cands, cand{k, w, t})
				break
			}
		}
	}
	if len(cands) == 1 {
		return cands[0].key, cands[0].w, cands[0].t, nil
	}
	if len(cands) > 1 {
		if cur := bpWsKey(a.artS().wsID); cur != "" {
			for _, c := range cands {
				if c.key == cur {
					return c.key, c.w, c.t, nil
				}
			}
		}
		return cands[0].key, cands[0].w, cands[0].t, nil
	}
	return "", nil, nil, errors.New("No in-app browser is open. Open the artifact Preview panel first.")
}

// brIabPipAction answers /api/iab/pip/{show,hide,toggle,status} from the
// native desktop host so PiP state reflects the real floating panel and
// failures return real errors instead of silently reporting "PIP closed".
func (a *App) brIabPipAction(action, ws string) (int, any) {
	var (
		status = 200
		out    map[string]any
	)
	if !a.brIabUI(func() {
		resp := func(open bool, wsKey string) map[string]any {
			m := map[string]any{"open": open}
			if wsKey != "" && wsKey != bpNoWorkspace {
				m["workspace"] = wsKey
			}
			return m
		}
		if action == "toggle" {
			if a.bpPipOpen() && a.bpPipHasBrowser() {
				action = "hide"
			} else {
				action = "show"
			}
		}
		switch action {
		case "status":
			open := a.bpPipOpen() && a.bpPipHasBrowser()
			wsKey := ""
			if open {
				wsKey = a.brIabPipBrowserWorkspace()
			}
			out = resp(open, wsKey)
		case "hide":
			a.bpPipRetireBrowser()
			open := a.bpPipOpen() && a.bpPipHasBrowser()
			out = resp(open, "")
		case "show":
			key, w, t, err := a.brIabPipResolveTarget(ws)
			if err != nil {
				status = 500
				out = map[string]any{"open": false, "error": err.Error()}
				return
			}
			if t.view == nil && !t.creating {
				a.bpEnsureView(w, t)
			}
			if a.win == nil {
				status = 500
				out = map[string]any{"open": false, "error": "No desktop window available to open Picture-in-Picture."}
				return
			}
			brIabPipManual(t)
			a.bpS().pip.autoShown = false
			a.bpPipOpenTab(w, t)
			open := a.bpPipOpen() && a.bpPipHasBrowser()
			if !open {
				status = 500
				out = map[string]any{"open": false, "error": "Picture-in-Picture window failed to open."}
				return
			}
			out = resp(true, key)
		default:
			status = 400
			out = map[string]any{"open": a.bpPipOpen() && a.bpPipHasBrowser(), "error": fmt.Sprintf("Unknown PiP action: %s", action)}
		}
	}) {
		return 500, map[string]any{"open": false, "error": "The app did not answer in time."}
	}
	return status, out
}
