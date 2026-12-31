package app

// Settings → General → Notifications: "Mute Lead child threads" (X:
// @liukaybee). A lead runs many children at once and reports each one's
// stop to its lead, so a desktop notification for every child's finished
// round is noise. The relation is read when a notification is decided
// (the lead hub, a chat's metadata.leadParentId), so children attached
// later are covered with nothing written per thread. The top lead is
// never muted, and only the notification is: the child runs, reports and
// keeps its unread mark (lead_unread.go) as before.
//
// Mirrors server-go/internal/server/lead_mute.go (phone pushes) and
// electron/lead/notifyMute.ts.

import (
	"strings"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

const (
	// leadMutePath is on unless set false.
	leadMutePath = "ui.muteLeadChildNotifications"
	// leadNeedsYouPath is on unless set false: a muted child still
	// notifies when it waits on the user (approval, question, a blocked
	// agent).
	leadNeedsYouPath = "ui.notifyLeadChildNeedsYou"
)

func init() {
	settingsDefaults[leadMutePath] = true
	settingsDefaults[leadNeedsYouPath] = true
}

// leadChildNotifyMuted: a lead child's notification is dropped unless it
// waits on the user and those are kept.
func leadChildNotifyMuted(mute, keepNeedsYou, child, needsYou bool) bool {
	return mute && child && !(needsYou && keepNeedsYou)
}

// leadSettingOn reads a boolean setting that is on unless set false.
func (a *App) leadSettingOn(path string) bool {
	v, ok := a.rcRoot().settingAt(path).(bool)
	return !ok || v
}

// leadMutesThread: the notification for Alma chat id is muted.
func (a *App) leadMutesThread(id string, needsYou bool) bool {
	mute, keep := a.leadSettingOn(leadMutePath), a.leadSettingOn(leadNeedsYouPath)
	if !mute || (needsYou && keep) {
		return false
	}
	return leadChildNotifyMuted(mute, keep, a.isLeadChildThread(id), needsYou)
}

// leadMutesHerdr: the alert for herdr pane on hostID is muted.
func (a *App) leadMutesHerdr(hostID, pane string, needsYou bool) bool {
	mute, keep := a.leadSettingOn(leadMutePath), a.leadSettingOn(leadNeedsYouPath)
	if !mute || (needsYou && keep) || pane == "" {
		return false
	}
	return leadChildNotifyMuted(mute, keep, a.isLeadChildRef(leadHerdrRef(hostID, hostID != "" && hostID != herdr.LocalHostID, pane)), needsYou)
}

// isLeadChildRef reports whether ref ("alma:<id>", "herdr:<pane>" or
// "herdr:<host>/<pane>") is a child of any lead but itself, as the lead
// hub last read the leads; a lead under another lead counts.
func (a *App) isLeadChildRef(ref string) bool {
	if id, ok := strings.CutPrefix(ref, "alma:"); ok {
		return a.isLeadChildThread(id)
	}
	h := a.leadHubPeek()
	if h == nil || ref == "" {
		return false
	}
	return leadHubHasChild(h, ref)
}

func leadHubHasChild(h *leadHub, ref string) bool {
	for lr, s := range h.all {
		if lr == ref {
			continue
		}
		for _, cr := range s.Children {
			if cr == ref {
				return true
			}
		}
	}
	for lr, r := range h.refs {
		if lr == ref || r == nil || r.links == nil {
			continue
		}
		for _, ch := range r.links.Children {
			if ch.Ref == ref {
				return true
			}
		}
	}
	return false
}
