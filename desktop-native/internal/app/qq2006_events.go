package app

// qq2006_events: when the QQ 2006 sounds are heard by themselves. An agent or
// a chat that needs the user coughs, one that is done beeps, one that gets to
// work knocks, as a friend who comes online did. Each change makes one sound:
// the card that tells of it stays silent.

import (
	"encoding/json"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

type qq2006Change int

const (
	qq2006Started qq2006Change = iota
	qq2006Done
	qq2006Asks
)

const (
	qq2006SoundGap   = 400 * time.Millisecond // changes closer than this make one sound
	qq2006CardWait   = 500 * time.Millisecond // a card waits this long for its change to be heard
	qq2006HeardFor   = 30 * time.Second       // a card this long after its change is still about it
	qq2006ChatSettle = 2500 * time.Millisecond
)

// qq2006Preset is themeConfig.qq2006Preset: "classic", "knock" (a knock for
// what is done, a soft note for a start) or "quiet" (only the cough).
func (a *App) qq2006Preset() string {
	switch s, _ := a.settingAt("themeConfig.qq2006Preset").(string); s {
	case "knock", "quiet":
		return s
	}
	return "classic"
}

func qq2006ChangeSound(preset string, ch qq2006Change) string {
	switch {
	case ch == qq2006Asks:
		return "cough"
	case preset == "quiet":
		return ""
	case preset == "knock":
		return [...]string{qq2006Started: "input", qq2006Done: "knock"}[ch]
	}
	return [...]string{qq2006Started: "knock", qq2006Done: "msg"}[ch]
}

// qq2006Changed sounds a change of what route is: a chat's id, or
// herdr.PaneRoute.
func (a *App) qq2006Changed(route string, ch qq2006Change) {
	if !a.qq2006ThemeActive(gwmDark) || !a.d1NotificationSoundEnabled() || a.settingAt("themeConfig.qq2006Sounds") == false {
		return
	}
	st, now := a.qq2006St(), time.Now()
	if ch != qq2006Started {
		if st.heard == nil {
			st.heard = map[string]time.Time{}
		}
		for r, at := range st.heard {
			if now.Sub(at) > qq2006HeardFor {
				delete(st.heard, r)
			}
		}
		st.heard[route] = now
	}
	name := qq2006ChangeSound(a.qq2006Preset(), ch)
	if name == "" || ch != qq2006Asks && now.Sub(st.rang) < qq2006SoundGap {
		return
	}
	st.rang = now
	a.qq2006Sfx(name, false)
}

// qq2006AgentMoved is a herdr agent's change (herdr.Notifier.OnMove).
func (a *App) qq2006AgentMoved(m herdr.Move) {
	if !a.hdsHerdrOn() || !a.d1HerdrNotificationsEnabled() {
		return
	}
	ch := qq2006Started
	switch m.Now {
	case herdr.StatusBlocked:
		ch = qq2006Asks
	case herdr.StatusDone:
		ch = qq2006Done
	}
	if a.leadMutesHerdr(m.HostID, m.PaneID, ch == qq2006Asks) {
		return
	}
	a.qq2006Changed(herdr.PaneRoute(m.HostID, m.PaneID), ch)
}

// qq2006ChatChanged is an Alma chat's change.
func (a *App) qq2006ChatChanged(threadID string, ch qq2006Change) {
	if !a.hdsAlmaOn() || !a.d1ChatNotificationsEnabled() || !a.qwNtClaim() || a.leadMutesThread(threadID, ch == qq2006Asks) {
		return
	}
	a.qq2006Changed(threadID, ch)
}

// qq2006Asked is a chat that wants an OK or an answer.
func (a *App) qq2006Asked(threadID string) { a.qq2006ChatChanged(threadID, qq2006Asks) }

// qq2006OnThreadEvent hears a chat get to work. A turn that goes on within
// moments of stopping is the same work, and a "reset" only says how things
// stand (postmortem/012).
func (a *App) qq2006OnThreadEvent(ev api.Event) {
	if ev.Type != "thread_generating" || !a.qq2006ThemeActive(gwmDark) {
		return
	}
	var d struct {
		ID           string `json:"id"`
		IsGenerating bool   `json:"isGenerating"`
		Reason       string `json:"reason"`
	}
	if json.Unmarshal(ev.Data, &d) != nil || d.ID == "" {
		return
	}
	st, now := a.qq2006St(), time.Now()
	if st.typing == nil {
		st.typing = map[string]time.Time{}
	}
	stopped, seen := st.typing[d.ID]
	if !d.IsGenerating {
		if seen && stopped.IsZero() {
			st.typing[d.ID] = now
		}
		return
	}
	st.typing[d.ID] = time.Time{}
	if d.Reason == "reset" || a.threadByID(d.ID) == nil || seen && (stopped.IsZero() || now.Sub(stopped) < qq2006ChatSettle) {
		return
	}
	a.qq2006ChatChanged(d.ID, qq2006Started)
}

// qq2006CardChime takes over a notification card's chime under the theme,
// reporting whether it did. A card about a change that was heard is silent; any
// other one rings as QQ's system messages did, but not under "quiet".
func (a *App) qq2006CardChime(route string) bool {
	if !a.qq2006ThemeActive(gwmDark) || a.settingAt("themeConfig.qq2006Sounds") == false {
		return false // the switch off is Alma's own chime again
	}
	if route == "" {
		a.qq2006CardRing(route)
	} else { // the change may be told a moment after its card
		time.AfterFunc(qq2006CardWait, func() { a.onUI(func() { a.qq2006CardRing(route) }) })
	}
	return true
}

func (a *App) qq2006CardRing(route string) {
	if at, ok := a.qq2006St().heard[route]; ok && route != "" && time.Since(at) < qq2006HeardFor {
		return
	}
	if a.qq2006Preset() != "quiet" {
		a.qq2006Sfx("global", false)
	}
}

// qq2006Picked greets who puts the theme on.
func (a *App) qq2006Picked(slot string, was, now any) {
	if now == "qq2006" && was != now && (slot == "lightTheme" || slot == "darkTheme") {
		a.qq2006Sfx("knock", false)
	}
}
