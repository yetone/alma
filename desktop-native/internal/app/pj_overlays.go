package app

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The more menu and the command palette emit these; Electron's global
// TimeCluesDialog / ScratchReferencesDialog listen for them.
func init() {
	palHooks["open-time-clues"] = func(a *App) { a.pjOpenTimeClues() }
	palHooks["open-references"] = func(a *App) { a.pjOpenScratch() }
}

// pjOverlays is every window-wide layer this area owns, over the main
// view: the global dialogs and the crystal dialog.
func (a *App) pjOverlays(c *ui.Context, p *theme.Palette) {
	a.pjProjectCardDialog(c, p)
	a.pjTimeCluesDialog(c, p)
	a.pjScratchDialog(c, p)
	a.pjSnippetDialog(c, p)
	a.pjBundleDialog(c, p)
	a.pjMsgRefsDialog(c, p)
	a.pjLinkDialog(c, p)
	a.pjCrystalDialog(c, p)
}

// pjOnEvent is this area's share of the thread socket.
func (a *App) pjOnEvent(ev api.Event) {
	a.pjCluesOnEvent(ev)
	a.pjScratchOnEvent(ev)
	a.pjCrystalOnEvent(ev)
	a.pjCardOnEvent(ev)
	a.cvTeamA3OnEvent(ev) // chatview_team_a3.go
	a.pjA3OnEvent(ev)     // pj_a3.go: reference_open
}

// pjOpenReference is useOpenReference: resolve, then a message or thread
// navigates, a route or settings section opens, a file shows its path.
func (a *App) pjOpenReference(uri, threadID string) {
	if a.client == nil || uri == "" {
		return
	}
	cl := a.client
	go func() {
		r, err := cl.ArtRefResolve(a.ctx, uri, threadID, false)
		a.update(func() {
			if err != nil {
				a.showError(pjErr(err))
				return
			}
			if r == nil {
				return
			}
			if !r.Exists {
				t := r.Title
				if t == "" {
					t = r.URI
				}
				a.showError(t + " no longer exists")
			}
			var nav struct {
				ThreadID        string `json:"threadId"`
				MessageID       string `json:"messageId"`
				Route           string `json:"route"`
				SettingsSection string `json:"settingsSection"`
				SettingsAnchor  string `json:"settingsAnchor"`
			}
			_ = json.Unmarshal(r.Nav, &nav)
			if nav.ThreadID != "" {
				a.srcJumpTo(nav.ThreadID, nav.MessageID) // src_overlays.go
				return
			}
			if r.Kind == "file" {
				if a.srcOpenFile(r.Payload) { // src_overlays.go
					return
				}
				if a.c2OpenRoute(nav.Route) { // c2_refs.go: nav.route before the toast
					return
				}
				if r.Exists && a.almaRefFile(r.Payload) { // alma_links.go: no workspace open here
					return
				}
				var pl struct {
					AbsolutePath string `json:"absolutePath"`
				}
				_ = json.Unmarshal(r.Payload, &pl)
				if pl.AbsolutePath != "" {
					a.showToast(pl.AbsolutePath)
				} else {
					a.showToast(r.Title)
				}
				return
			}
			if a.c2OpenRoute(nav.Route) {
				return
			}
			if nav.SettingsSection != "" {
				a.openSettingsTab(nav.SettingsSection, nav.SettingsAnchor)
				return
			}
			if strings.HasPrefix(r.URI, "alma://thread/") {
				a.navigate(strings.TrimPrefix(r.URI, "alma://thread/"))
				return
			}
			if nav.Route != "" {
				a.showToast(r.Title)
			}
		})
	}()
}
