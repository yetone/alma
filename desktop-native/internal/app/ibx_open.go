package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// What a click on an unread message opens: its chat, or its row in the inbox,
// where it can be read and answered without leaving the project at hand
// (X: @Hikamous_desu). It is asked of a notification and of the sidebar's
// Unread group; a chat clicked where it is listed always opens itself.

const (
	ibxUnreadPath   = "general.unreadOpens"
	ibxUnreadAnchor = "settings-general-unread-opens"
	ibxUnreadChat   = "chat"
	ibxUnreadInbox  = "inbox"
)

func init() { settingsDefaults[ibxUnreadPath] = ibxUnreadChat }

// ibxFind is the row ref is in, by itself or as one of a lead's asks, and
// which ask it is.
func (a *App) ibxFind(ref string) (*api.InboxItem, int) {
	if it := a.ibxItem(ref); it != nil {
		return it, 0
	}
	if a.ibx.data == nil {
		return nil, 0
	}
	for i := range a.ibx.data.Items {
		it := &a.ibx.data.Items[i]
		for j := range it.Asks {
			if it.Asks[j].Ref == ref {
				return it, j
			}
		}
	}
	return nil, 0
}

// ibxOpenUnread shows ref in the inbox when that is where unread messages
// open, and reports whether it did. One that is not in the inbox (read
// meanwhile, or another computer's) opens its chat as before.
func (a *App) ibxOpenUnread(ref string) bool {
	if a.rc.parent != nil || !a.ibxOn() || a.settingAt(ibxUnreadPath) != ibxUnreadInbox {
		return false
	}
	it, ask := a.ibxFind(ref)
	if it == nil || a.ibx.gone[it.Key] > 0 {
		return false
	}
	key := it.Key
	a.navigate(ibxRoute)
	a.ibxReveal(key)
	a.ibx.ask = ask
	return true
}

// ibxReveal opens key's row, and the part of the list it is in.
func (a *App) ibxReveal(key string) {
	it := a.ibxItem(key)
	if it == nil {
		return
	}
	if sec := ibxSecOf(it, nowMs()); a.ibx.folded(sec) {
		a.ibx.open[sec] = 1
		a.ibx.folds.stop() // at once: the row is to be found
	}
	a.ibxPick(key)
	a.ibx.list.ScrollIntoView(a.ibxListRow(key))
}

// ibxUnreadRow is the setting.
func (a *App) ibxUnreadRow(c *ui.Context, p *theme.Palette) {
	if !a.ibxOn() {
		return
	}
	s := &a.sw
	a2Mark(c, p, ibxUnreadAnchor, sRowOf(c.Key(ibxUnreadPath), p, sRowSpec{
		title: i18n.T("settings.general.unreadOpens", "Clicking an unread message"),
		reset: s.resetFor(ibxUnreadPath),
		control: func() {
			cur := s.str(ibxUnreadPath)
			if v, ok := s.rowSelect(c, p, "unread-opens", cur, []selOpt{
				{ibxUnreadChat, i18n.T("settings.general.unreadOpensChat", "Opens the chat")},
				{ibxUnreadInbox, i18n.T("settings.general.unreadOpensInbox", "Shows it in the inbox")},
			}); ok && v != cur {
				s.set(ibxUnreadPath, v)
			}
		},
	}))
}
