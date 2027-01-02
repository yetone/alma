package app

// Select Mode favorites the picked threads together, beside Delete: before,
// a batch could only be deleted, and starring ten threads took ten context
// menus (Discord: Lifesign). When every picked thread is a favorite already
// the button takes them all out instead.

import (
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"

	"github.com/egoist/mygo/ui"
)

// sbAllFavorited reports whether every thread in ids is a favorite.
func (a *App) sbAllFavorited(ids []string) bool {
	if len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		if t := a.threadByID(id); t != nil && !t.IsFavorited {
			return false
		}
	}
	return true
}

// sbFavoriteSelected stars every thread in ids, or, when all of them are
// starred, unstars them all (which also takes them off the project card).
func (a *App) sbFavoriteSelected(ids []string) {
	all := a.sbAllFavorited(ids)
	for _, id := range ids {
		if t := a.threadByID(id); t != nil && t.IsFavorited == all {
			a.sbToggleFavorite(id)
		}
	}
}

func sbSelFavLabel(allFavorited bool) string {
	if allFavorited {
		return i18n.T("sidebar.selectionMode.unfavorite", "Unfavorite")
	}
	return i18n.T("sidebar.selectionMode.favorite", "Favorite")
}

// sbSelFavButton is the select bar's Favorite (mgBtn ghost), beside its
// Delete; both are words alone, so the bar fits the narrowest sidebar.
func (a *App) sbSelFavButton(c *ui.Context, p *theme.Palette) {
	ids := a.sbSelectedIDs()
	n := len(ids)
	all := a.sbAllFavorited(ids)
	label := sbSelFavLabel(all)
	opt := btnOpt{V: btnGhost, Sm: true, Label: label, Disabled: n == 0}
	if touchMode() {
		opt.IconOnly, opt.Icon = true, luStar
		if all {
			opt.Icon = sbIStarFill
		}
	}
	b := mgBtn(c.Key("sbSelFav"), p, opt).Shrink(0)
	if touchMode() {
		b.Size(sbTouchButton, sbTouchButton)
	}
	if b.Clicked() && n > 0 {
		a.sbFavoriteSelected(ids)
	}
}

// sbSelDelButton is the select bar's Delete (mgBtn danger); it reports a
// click with something selected.
func (a *App) sbSelDelButton(c *ui.Context, p *theme.Palette, n int) bool {
	label := i18n.T("common.delete", "Delete")
	opt := btnOpt{V: btnDanger, Sm: true, Label: label, Disabled: n == 0}
	if touchMode() {
		opt.IconOnly, opt.Icon = true, luTrash2
	}
	b := mgBtn(c.Key("sbSelDel"), p, opt).Shrink(0)
	if touchMode() {
		b.Size(sbTouchButton, sbTouchButton)
	}
	return b.Clicked() && n > 0
}
