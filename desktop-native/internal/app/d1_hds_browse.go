package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// d1HdsFolderRow is NewWorkspaceDialog's folder row (f660c43b): `flex gap-2`
// around the folder Input and, when the agents run on this computer, a
// Button variant="outline" (FolderOpen size-3.5 + "Choose…") that picks the
// folder with the native picker (window.selectDirectory). On a remembered
// computer the same button browses that computer's folders in the dialog
// (hds_folder_browse.go).
func (a *App) d1HdsFolderRow(c *ui.Context, p *theme.Palette, st *herdr.Store, local bool, input func()) {
	ui.Row(c).Gap(6.5).AlignItems(ui.Center).Children(func() {
		input()
		label := i18n.T("herdr.newWorkspace.browse", "Choose…")
		// size default: h-9 has-[>svg]:px-3, gap-2, rounded-xl, text-sm font-medium.
		b := ui.ButtonBase(c.Key("hds-browse")).Height(swControlH).Padding(0, 9.75).Gap(6.5).Radius(radiusXl).
			Justify(ui.Center).AlignItems(ui.Center).Shrink(0).Label(label)
		polDenBtn(b, swControlH, false) // ui.density (cz)
		agOutlineLook(b, p)
		b.Children(func() {
			ui.Icon(c, cmpFolderOpen).Size(11.375, 11.375).Shrink(0).TextColor(p.Foreground)
			ui.Text(c, label).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).MaxLines(1)
		})
		if b.Clicked() {
			if local {
				a.d1HdsPickFolder()
			} else if st != nil {
				a.hdsOpenBrowse(st)
			}
		}
	})
}

// d1HdsPickFolder opens the native folder picker off the UI goroutine and
// puts the picked folder in the dialog's folder field. It opens where the
// field points. Leave an empty field to the OS: forcing the busiest local
// workspace's parent can hide the last WSL location on Windows (#1065).
func (a *App) d1HdsPickFolder() {
	a.pickFolderFrom(a.hds.newWsFolder, func(path string) { a.hds.newWsFolder = path })
}

// d1HdsPickHook stands in for the OS picker in e2e tests.
var d1HdsPickHook func() string
