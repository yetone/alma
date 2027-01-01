package app

// Deleting a chat (Delete… in a chat row's menu; Discord: flydreamu2, #898):
// its pane closes and Alma forgets it — off the archive and the past
// sessions. "Also delete the session", off by default, deletes the agent's
// own record of it too (Claude Code, Antigravity, pi), so it can't be
// resumed afterwards.

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func (a *App) hdsDeleteDialog(c *ui.Context, p *theme.Palette, sel hdsSel, pd hdsPending, open bool) {
	s := &a.hds
	name := herdr.TabDisplayName(pd.tab)
	desc := i18n.T("herdr.delete.description", "The agent quits and the chat leaves Alma, its archive and past sessions included.")
	// On another computer its record is deleted by the Alma there.
	record := herdr.HasSessionRecord(pd.pane) && !a.hdsNoAlma(sel, pd.pane)
	cancel := func() { s.pending = nil }
	g3AlertDialog(c, p, "hds-delete", &s.deletePres, open, cancel, i18n.T("herdr.delete.title", "Delete {{name}}?", "name", name), desc, func() {
		if record {
			ui.Row(c).Grow(1).AlignSelf(ui.Center).Children(func() {
				label := i18n.T("herdr.delete.sessionRecord", "Also delete {{agent}}'s session", "agent", herdr.PaneAgentName(pd.pane))
				if sCheckbox(c, p, label, s.deleteRecord, false) {
					s.deleteRecord = !s.deleteRecord
				}
			})
		}
		if g3AlertButton(c.Key("cancel"), p, false, i18n.T("common.cancel", "Cancel")).Clicked() && open {
			cancel()
		}
		if g3AlertButton(c.Key("ok"), p, true, i18n.T("herdr.delete.action", "Delete")).Clicked() && open {
			s.pending = nil
			a.hdsDeletePane(sel, pd.pane.ID, record && s.deleteRecord)
		}
	})
}

// hdsDeletePane deletes the chat; deleting the one on screen goes back to /agents.
func (a *App) hdsDeletePane(sel hdsSel, paneID string, record bool) {
	if sel.Store == nil || paneID == "" {
		return
	}
	one := hdsPicked{sel: sel}
	one.pane.ID = paneID
	a.hdsDeletePanes([]hdsPicked{one}, record)
}

// hdsDeletePanes deletes ones, one after another. Each is dimmed at once and
// goes as its own answer comes; what couldn't be deleted is told once.
func (a *App) hdsDeletePanes(ones []hdsPicked, record bool) {
	if a.hds.deleting == nil {
		a.hds.deleting = map[string]bool{}
	}
	delKey := func(sel hdsSel, paneID string) string {
		host := ""
		if sel.Host != nil {
			host = sel.Host.ID
		}
		return hdsHostKey(host, paneID)
	}
	todo := make([]hdsPicked, 0, len(ones))
	snaps := map[*herdr.Store]herdr.Snapshot{}
	for _, k := range ones {
		key := delKey(k.sel, k.pane.ID)
		if k.sel.Store == nil || a.hds.deleting[key] {
			continue
		}
		a.hds.deleting[key] = true
		if _, ok := snaps[k.sel.Store]; !ok {
			snaps[k.sel.Store] = k.sel.Store.State().Snapshot
		}
		todo = append(todo, k)
	}
	if len(todo) == 0 {
		return
	}
	a.uxCommitHaptic()
	shown := a.hds.shownPane
	go func() {
		var first error
		for _, k := range todo {
			st, paneID := k.sel.Store, k.pane.ID
			key := delKey(k.sel, paneID)
			// Deleting a Lead's chat can close the agents under it: one that
			// has left meanwhile needs no more.
			gone := len(todo) > 1 && st.State().Live && st.State().Snapshot.FindPane(paneID) == nil
			var err error
			if !gone {
				ctx, cancel := context.WithTimeout(a.ctxOrBg(), 20*time.Second)
				err = st.DeletePane(ctx, paneID, record)
				cancel()
			}
			if err != nil && first == nil {
				first = err
			}
			a.update(func() {
				delete(a.hds.deleting, key)
				if err != nil {
					return
				}
				if k.sel.Host != nil {
					a.hdsUnpinArchived(k.sel.Host.ID, snaps[st], paneID)
				}
				if shown == paneID && a.hds.shownPane == paneID {
					a.navigate("/agents")
				}
			})
		}
		if first != nil {
			a.update(func() {
				headline, _ := uxSplitError(first.Error())
				a.showToast(i18n.T("herdr.delete.failed", "Couldn't delete it: {{error}}", "error", headline))
			})
		}
	}()
}
