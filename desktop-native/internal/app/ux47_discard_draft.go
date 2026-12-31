package app

// ux47. T3Code discards a thread's unsent draft from its sidebar row.
// Alma marked such a row with a pen (ux2_drafts.go) but the text could
// only go by opening the thread and clearing the composer. The thread
// menu's Discard draft drops it; the toast's Undo brings it back.

import (
	"strings"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// ux47Offer reports whether t's menu offers Discard draft: a draft the
// row's pen shows, so not the open thread's, whose text is in sight.
func (a *App) ux47Offer(t *api.Thread) bool {
	return t.ID != a.current && a.sbHasDraft(t.ID)
}

// ux47Text is t's unsent text, as sbHasDraft reads it.
func (a *App) ux47Text(id string) string {
	if d := a.uxDrafts(); !d.seen[id] {
		return d.all[id].Text
	}
	return a.draft[id]
}

// ux47Discard drops id's draft, with Undo.
func (a *App) ux47Discard(id string) {
	text := a.ux47Text(id)
	if strings.TrimSpace(text) == "" {
		return
	}
	a.uxDraftForget(id)
	a.sbTouch()
	it := a.pushToast(toastPlain, i18n.T("sidebar.contextMenu.draftDiscarded", "Draft discarded"), "")
	it.action = i18n.T("common.undo", "Undo")
	it.onAction = func() { a.ux47Restore(id, text) }
}

// ux47Restore puts text back as id's draft, unless something new was
// typed there since.
func (a *App) ux47Restore(id, text string) {
	if strings.TrimSpace(a.ux47Text(id)) != "" {
		return
	}
	a.poCancel("chat:"+id, true)
	d := a.uxDrafts()
	d.seen[id] = true
	a.draft[id] = text
	sub, edit := a.cmp.submitting, a.cmp.editID
	a.cmp.submitting, a.cmp.editID = false, ""
	a.uxDraftSave(id, text)
	a.cmp.submitting, a.cmp.editID = sub, edit
	a.sbTouch()
}
