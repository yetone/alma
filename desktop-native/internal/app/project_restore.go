package app

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A deleted project that has chats is archived by the server: it and its
// chats leave the sidebar. The way back was to add the same folder again,
// which nothing on screen said afterwards. Its toast has Undo, and
// Settings → Projects lists the archived ones with Restore
// (GitHub: alma-releases#1191).

// wsRestore brings a deleted project back: an archived one as it was, one
// that had no chats and is gone as a new project for its folder.
func wsRestore(ctx context.Context, cl *api.Client, w api.WSWorkspace) error {
	err := cl.WSUpdateWorkspace(ctx, w.ID, map[string]any{"archivedAt": nil, "showInList": true})
	var we *api.WSError
	if errors.As(err, &we) && we.Status == http.StatusNotFound {
		host := ""
		if w.RemoteHostID != nil {
			host = *w.RemoteHostID
		}
		_, err = cl.WSCreateWorkspace(ctx, w.Path, w.Name, host)
	}
	return err
}

// projectDeletedToast says a project was deleted, with the way back.
func (a *App) projectDeletedToast(cl *api.Client, w api.WSWorkspace) {
	it := a.pushToast(toastSuccess, i18n.T("workspace.deleted", "Project deleted"), w.Name)
	if w.IsTemporary { // gone with its folder
		return
	}
	it.action = i18n.T("common.undo", "Undo")
	it.left = toastLifetime + time.Second // a little longer to reach Undo
	it.onAction = func() { a.projectRestore(cl, w) }
}

// projectRestore restores w and shows it where projects are listed.
func (a *App) projectRestore(cl *api.Client, w api.WSWorkspace) {
	go func() {
		err := wsRestore(a.ctx, cl, w)
		a.update(func() {
			if err != nil {
				a.showError(wsErrMsg(err))
			}
			a.sbFetchWorkspaces()
			a.fetchThreads()
			a.wsSettingsReload()
		})
	}()
}

// wsSettingsReload reads the Projects page's list again, if it was read.
func (a *App) wsSettingsReload() {
	if st, ok := a.sw.pages["workspace"].(*wsState); ok && st.asked {
		a.wsLoadWorkspaces(st)
	}
}

// wsArchivedFold lists the archived projects, folded, while there are any.
func (a *App) wsArchivedFold(c *ui.Context, p *theme.Palette, st *wsState) {
	if len(st.archived) == 0 {
		return
	}
	T := i18n.T
	sFold(c, p, "workspace-archived", T("workspace.archivedProjects", "Archived projects"), nil, false, func() {
		sGroup(c.Key("n1ws-archived"), p, "", func() {
			for _, w := range st.archived {
				icon := siWsFolder
				if w.RemoteHostID != nil && *w.RemoteHostID != "" {
					icon = siWsServer
				}
				sItemRow(c, p, "n1ws-arch-"+w.ID, sItem{icon: icon, name: w.Name, sub: w.Path, subMono: true, tail: func() {
					if w.ThreadCount > 0 {
						ui.Text(c, T("workspace.archivedChats", "{{count}} conversations", "count", w.ThreadCount)).
							FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Shrink(0)
					}
					if sActText(c.Key("restore"), p, btnOutlineSm, nil, T("workspace.restore", "Restore"), false) {
						id := w.ID
						st.archived = wsFilter(st.archived, func(x api.WSWorkspace) bool { return x.ID != id })
						a.projectRestore(a.client, w)
					}
				}})
			}
		})
	})
}
