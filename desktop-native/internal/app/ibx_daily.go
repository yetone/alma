package app

import (
	"cmp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The inbox's daily reminder (docs/inbox.md): off unless a time is set. The
// server keeps the time and says when it has come; the card counts what the
// inbox lists here, every connected computer's.

const (
	ibxDailyPath   = "general.inboxReminder"
	ibxDailyAnchor = "settings-general-inbox-reminder"
)

// ibxDailyRow is the setting.
func (a *App) ibxDailyRow(c *ui.Context, p *theme.Palette) {
	if !a.ibxOn() {
		return
	}
	s := &a.sw
	a2Mark(c, p, ibxDailyAnchor, sRowOf(c.Key(ibxDailyPath), p, sRowSpec{
		title: i18n.T("settings.general.inboxReminder", "Daily inbox reminder"),
		reset: s.resetFor(ibxDailyPath),
		control: func() {
			cur := s.str(ibxDailyPath)
			times := updTimeOpts(cmp.Or(cur, updDefaultTime)) // every hour, and one set elsewhere
			opts := append([]selOpt{{"", i18n.T("settings.general.agentSleep.off", "Off")}}, times...)
			if v, ok := s.rowSelect(c, p, "inbox-reminder", cur, opts); ok && v != cur {
				s.set(ibxDailyPath, v)
			}
		},
	}))
}

// ibxDaily shows how much waits. The card stays until it is closed or the
// inbox is on show (qwNtRouteSync): it comes once a day, and maybe before the
// user does.
func (a *App) ibxDaily() {
	if !a.ibxOn() || a.ibxShown() && a.win != nil && a.win.IsFocused() {
		return
	}
	secs := ibxLists(a.ibxAll(), a.ibx.gone, nowMs())
	says := ibxDailyWords(len(secs[ibxSecDecide]), ibxNews(secs[ibxSecReview]))
	if says == "" {
		return
	}
	a.qwNtNotify(qwNtNotification{
		Title: i18n.T("inbox.title", "Inbox"), Message: says, Sticky: true, Route: ibxRoute,
		OnClick: func() {
			a.menusShowWindow()
			a.rcRoot().navigate(ibxRoute)
		},
	})
}

func ibxDailyWords(decide, review int) string {
	var says []string
	if decide > 0 {
		says = append(says, i18n.T("inbox.waiting", "{{count}} waiting for you", "count", strconv.Itoa(decide)))
	}
	if review > 0 {
		says = append(says, i18n.T("inbox.toRead", "{{count}} to read", "count", strconv.Itoa(review)))
	}
	return strings.Join(says, " · ")
}
