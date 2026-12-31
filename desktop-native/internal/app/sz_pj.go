package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// szPjEmojiView is the project card icon popover's first page, as
// ProjectIdentity.tsx: EmojiPicker at 320×360 in the app's theme, no
// preview, its border transparent and radius 0, the popover colour behind
// it and its labels, then the footer (border-t border/60 px-2 py-1.5) of
// rounded-md px-2 py-1 text-xs muted rows.
func (a *App) szPjEmojiView(c *ui.Context, p *theme.Palette, ws *api.Workspace, hasIcon bool) {
	st := &a.pj().card.ident
	T := i18n.T
	if !st.emojiF { // opened, or back from a sub-page: focus the search again
		st.emojiF = true
		st.emoji.focused = false
		if st.view == "" && !st.pres.leaving {
			st.emoji.Q = ""
		}
	}
	bg := p.Popover
	szEmojiPicker(c, &st.emoji, szEmojiOpts{W: 320, H: 360, Dark: p.Dark, BG: &bg, LabelBG: &bg, Borderless: true,
		Placeholder: T("projectCard.searchEmoji", "Search emoji")}, func(e string) { a.pjSetIcon(ws, e) })
	ui.Column(c).Shrink(0).Padding(4.875, 6.5).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
		row := func(key string, icon *ui.SVG, label string) bool {
			b := ui.ButtonBase(c.Key(key)).FillWidth().Height(19.5).Padding(0, 6.5).Gap(6.5).Radius(radiusMd).AlignItems(ui.Center).Label(label)
			fg, bgc := p.MutedForeground, ui.Transparent
			if b.Hovered() {
				fg, bgc = p.Foreground, p.Muted
			}
			b.Background(bgc).Transition(colorFade(hoverDuration))
			fg = fadeColor(b, fgKey{}, fg, hoverDuration)
			b.Children(func() {
				if icon != nil {
					ui.Icon(c, icon).Size(13, 13).Shrink(0).TextColor(fg)
				}
				ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).TextColor(fg).Grow(1).TextAlign(ui.Start).MaxLines(1)
			})
			return b.Clicked()
		}
		if row("file", luImage, T("projectCard.fromPicture", "Choose a picture")) {
			st.pop = false
			a.pjPickIconFile(ws.ID) // pj_sideicon.go
		}
		if st.appsOK && row("apps", pjiAppWindow, T("projectCard.fromApp", "Choose from installed apps")) {
			st.view, st.appsQ, st.appsF = "apps", "", false
		}
		if row("site", pjiGlobe, T("projectCard.fromWebsite", "Use a website’s icon")) {
			st.view, st.siteF = "site", false
		}
		if hasIcon && row("reset", luRotateCcw, T("herdr.menu.resetIcon", "Reset icon")) { // the project's own again
			a.pjSetIcon(ws, "")
		}
	})
}
