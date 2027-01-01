package app

import (
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// Archive and delete the open conversation from the keyboard (Discord:
// edc): an Alma thread the way its sidebar menu does it (Archive with
// Undo, Delete with Undo), a herdr agent chat the way its row's menu does
// it (Archive, Delete… asking first).

// convHerdrOpen is the herdr chat the main area shows, when the route is
// one.
func (a *App) convHerdrOpen() (hdsSel, bool) {
	_, pane, _ := hdsRouteOf(a.cvRoute())
	if pane == "" || pane != a.hds.shownPane {
		return hdsSel{}, false
	}
	sel := a.hdsSelected()
	if sel.Host == nil || sel.Store == nil || sel.Pane == nil || sel.Pane.ID != pane {
		return hdsSel{}, false
	}
	return sel, true
}

// convArchiveKey is archiveConversation.
func (a *App) convArchiveKey() {
	if a.current != "" {
		if t := a.threadByID(a.current); t != nil && ux38Archived(t) {
			a.ux38Unarchive(a.current)
			return
		}
		a.ux38Archive(a.current)
		return
	}
	sel, ok := a.convHerdrOpen()
	if !ok {
		return
	}
	pane := ""
	if sel.State.CanArchive {
		pane = a.hdsArchivable(sel, sel.Pane.TabID)
	}
	if pane == "" {
		a.showToast(i18n.T("herdr.archive.cant", "This chat can't be archived"))
		return
	}
	a.hdsArchivePane(sel, pane)
}

// convDeleteKey is deleteConversation.
func (a *App) convDeleteKey() {
	if a.current != "" {
		a.deleteThread(a.current)
		return
	}
	sel, ok := a.convHerdrOpen()
	if !ok || !sel.State.CanArchive {
		return
	}
	tab := sel.State.Snapshot.FindTab(sel.Pane.TabID)
	if tab == nil {
		return
	}
	a.hdsAsk(&hdsPending{kind: "deleteChat", tab: *tab, pane: *sel.Pane})
}
