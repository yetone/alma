package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The project card's "More folders": the folders a project spans besides
// its own (electron/projectFolders.ts). The agent works in the project's
// folder and is handed these as additional directories (--add-dir). Each
// change is saved at once, apart from the card's Save.

type pjFoldersState struct {
	in   string // a remote project's folder, typed
	busy bool
}

func (a *App) pjFoldersSection(c *ui.Context, p *theme.Palette, ws *api.Workspace) {
	st := &a.pj().card.folders
	T := i18n.T
	folders := ws.Folders()
	remote := ws.RemoteHostID != nil && *ws.RemoteHostID != ""
	ui.Column(c.Key("folders")).Children(func() {
		szPjLabel(c, p, T("projectCard.folders", "More folders")).Margin(0, 0, 9.75, 0)
		if len(folders) > 0 {
			ui.Column(c).Margin(0, -6.5, 6.5, -6.5).Children(func() {
				for i, f := range folders {
					row := ui.Row(c.Key(fmt.Sprint("f", i, f))).Height(26).Padding(0, 6.5).Gap(6.5).Radius(radiusMd).AlignItems(ui.Center)
					hov := row.Hovered()
					if hov {
						row.Background(p.Muted)
					}
					row.Children(func() {
						ui.Icon(c, pjiFolder).Size(12, 12).Shrink(0).TextColor(p.MutedForeground)
						ui.Text(c, f).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).MaxLines(1).Ellipsis("…").Shrink(1).Grow(1).MinWidth(0)
						del := pjIconBtn(c.Key("del"), p, pjiTrash2, 13, T("common.remove", "Remove"), st.busy)
						del.Opacity(fadeValue(del, fgKey{}, map[bool]float32{true: 1, false: 0}[hov], hoverDuration))
						if del.Clicked() {
							a.pjSetFolders(ws.ID, slices.DeleteFunc(slices.Clone(folders), func(x string) bool { return x == f }))
						}
					})
				}
			})
		}
		if remote {
			ui.Row(c).Gap(6.5).AlignItems(ui.Center).Children(func() {
				submit := func() {
					if dir := strings.TrimSpace(st.in); dir != "" && !st.busy {
						st.in = ""
						a.pjSetFolders(ws.ID, append(slices.Clone(folders), dir))
					}
				}
				in := g3Input(c.Key("in"), p, &st.in, T("projectCard.folderPathPlaceholder", "")).Grow(1).FontSize(textSm)
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter && k.Mods == 0 {
						submit()
						return true
					}
					return false
				})
				if pjOutlineSm(c.Key("add"), p, pjiPlus, T("projectCard.addFolder", "Add folder"), st.busy || strings.TrimSpace(st.in) == "").Height(swControlH).Clicked() {
					submit()
				}
			})
			return
		}
		add := pjOutlineSm(c.Key("add"), p, pjiPlus, T("projectCard.addFolder", "Add folder"), st.busy)
		add.AlignSelf(ui.Start)
		if add.Clicked() {
			a.pjPickFolder(ws.ID, folders)
		}
	})
}

// pjPickFolder asks for a folder on the project's computer — the system
// picker for this computer, or the folder browser (rc_browse.go) on another
// computer or in the web build — and adds it to the project's folders.
func (a *App) pjPickFolder(id string, folders []string) {
	a.rcPickDir(func(path string) { // rc_browse.go: the chat's computer's folders
		a.update(func() {
			cur := folders
			if ws := a.sbWorkspace(id); ws != nil {
				cur = ws.Folders()
			}
			a.pjSetFolders(id, append(slices.Clone(cur), path))
		})
	}, nil)
}

// pjSetFolders saves the project's more folders and takes the server's
// answer (it drops repeats and the project's own folder).
func (a *App) pjSetFolders(id string, folders []string) {
	st := &a.pj().card.folders
	if a.client == nil || st.busy {
		return
	}
	st.busy = true
	cl := a.client
	go func() {
		w, err := cl.SetWorkspaceFolders(a.ctx, id, folders)
		a.update(func() {
			st.busy = false
			if err != nil {
				a.showError(pjErr(err))
				return
			}
			if cur := a.sbWorkspace(id); cur != nil {
				cur.AdditionalPaths = w.AdditionalPaths
			}
		})
	}()
}
