package app

// Alma's own conversation by itself (X: @T_t__biu): she starts a new one
// when the topic has changed (server-go/internal/personal/newtopic.go) and
// the windows showing the old one follow; and, with Open at launch set to
// her, the app starts in it rather than in a new chat.

import (
	"encoding/json"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	persLaunchPath   = "general.openAtLaunch"
	persLaunchAnchor = "settings-general-open-at-launch"
	persLaunchNew    = "new"
	persLaunchBot    = "bot"
)

func init() { settingsDefaults[persLaunchPath] = persLaunchNew }

// persTopicOnEvent is personal_topic_started: her conversation goes on in
// threadId. A window that shows the old one moves along with what is typed
// there; the old one is a step back, and in Past chats.
func (a *App) persTopicOnEvent(ev api.Event) {
	var d struct {
		From string `json:"fromThreadId"`
		To   string `json:"threadId"`
	}
	if json.Unmarshal(ev.Data, &d) != nil || d.From == "" || d.To == "" || d.From == d.To {
		return
	}
	s := &a.sb.pers
	s.stale, s.pastStale = true, true
	if s.id == d.From || s.id == "" {
		s.id, s.none = d.To, false
		a.sbTouch()
	}
	if text := a.draft[d.From]; text != "" && a.draft[d.To] == "" {
		a.uxDraftTake(d.To, text)
		a.uxDraftForget(d.From)
	}
	if atts := a.cmp.atts[d.From]; len(atts) > 0 && len(a.cmp.atts[d.To]) == 0 {
		a.cmp.atts[d.To] = atts
		delete(a.cmp.atts, d.From)
	}
	if a.rc.dock || a.cvRoute() != d.From {
		return
	}
	a.navigate(d.To)
	it := a.pushToast(toastPlain, i18n.T("personal.topicMoved", "New topic, new chat"), "")
	it.action = i18n.T("personal.topicBack", "Earlier chat")
	it.onAction = func() { a.navigate(d.From) }
}

// persLaunchStep opens her conversation once, as the app starts, when Open
// at launch says so: after both the settings and which conversation is hers
// were read, and only over a new chat nobody has touched. What an update's
// restart puts back (upd_restore.go) and a link the app was opened with win.
func (a *App) persLaunchStep() {
	s := &a.sb.pers
	if s.launched || !s.fresh || a.settingsTree == nil || a != a.rcRoot() || a.rc.dock || a.nwExtra() {
		return
	}
	s.launched = true
	if a.settingAt(persLaunchPath) != persLaunchBot || s.id == "" || !a.hdsShownAlmaOn() {
		return
	}
	if a.cvRoute() != "" || len(a.navBack) > 0 || a.draft[""] != "" || len(a.cmp.atts[""]) > 0 ||
		a.openPathHasPending() || a.updRestore.pending != nil {
		return
	}
	a.navigate(s.id)
}

// persLaunchRow is the setting.
func (a *App) persLaunchRow(c *ui.Context, p *theme.Palette) {
	if a.persCardOff() {
		return
	}
	s := &a.sw
	name := a.persMainName(a.sb.pers.id)
	if name == "" {
		name = persName()
	}
	a2Mark(c, p, persLaunchAnchor, sRowOf(c.Key(persLaunchPath), p, sRowSpec{
		title: i18n.T("settings.general.openAtLaunch", "Open at launch"),
		reset: s.resetFor(persLaunchPath),
		control: func() {
			cur := s.str(persLaunchPath)
			if v, ok := s.rowSelect(c, p, "open-at-launch", cur, []selOpt{
				{persLaunchNew, i18n.T("settings.general.openAtLaunchNew", "New chat")},
				{persLaunchBot, i18n.T("settings.general.openAtLaunchBot", "Chat with {{name}}", "name", name)},
			}); ok && v != cur {
				s.set(persLaunchPath, v)
			}
		},
	}))
}
