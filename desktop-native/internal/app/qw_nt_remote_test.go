package app

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// qwNtRemoteTestSetup takes the notification panel over and makes this
// computer's App plus one paired computer's chat App.
func qwNtRemoteTestSetup(t *testing.T) (*App, *App) {
	t.Helper()
	chime, speak, use, maxVis := qwNtChime, qwNtSpeak, hdnUseSystem, qwNtMaxVisible
	qwNtChime, qwNtSpeak = func() {}, func(*App, string) {}
	hdnUseSystem = func() bool { return false }
	qwNtMaxVisible = 5
	qwNt, ux31Cards = qwNtManager{}, map[ux31CardKey]string{}
	t.Cleanup(func() {
		qwNtChime, qwNtSpeak, hdnUseSystem, qwNtMaxVisible = chime, speak, use, maxVis
		qwNt, ux31Cards = qwNtManager{}, map[ux31CardKey]string{}
	})

	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	r := New()
	r.settingsTree = map[string]any{}
	r.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", rcFakeRemote{[]herdr.RemoteHost{{ID: "pc", Label: "mac-mini"}}}, hdsPrefs{})
	r.hds.reg.Refresh()
	t.Cleanup(func() { r.hds.reg.Close() })
	k := r.rcMake("pc")
	k.connected, k.threadsReady = true, true
	r.rc.kids = map[string]*App{"pc": k}
	return r, k
}

// TestQwNtRemoteAndLocalBothNotify: a paired computer's chat and this
// computer's chat raise cards whichever finishes first, and the remote
// card names its computer as herdr's alerts do (#1097).
func TestQwNtRemoteAndLocalBothNotify(t *testing.T) {
	for _, order := range []string{"remote-first", "local-first"} {
		t.Run(order, func(t *testing.T) {
			r, k := qwNtRemoteTestSetup(t)
			note := func(a *App, title string) string {
				return a.qwNtNotify(qwNtNotification{Title: title, Message: "done"})
			}
			var remoteID, localID string
			if order == "remote-first" {
				remoteID, localID = note(k, "Remote chat"), note(r, "Local chat")
			} else {
				localID, remoteID = note(r, "Local chat"), note(k, "Remote chat")
			}
			if remoteID == "" || localID == "" {
				t.Fatalf("%s: remote id %q, local id %q", order, remoteID, localID)
			}
			if qwNt.owner != r {
				t.Fatalf("%s: owner = %p, want main App %p", order, qwNt.owner, r)
			}
			all := append(append([]*qwNtItem{}, qwNt.visible...), qwNt.queue...)
			if len(all) != 2 {
				t.Fatalf("%s: %d cards, want 2", order, len(all))
			}
			for _, it := range all {
				switch it.n.Title {
				case "Remote chat":
					if it.n.Subtitle != "mac-mini" {
						t.Errorf("%s: remote subtitle = %q, want mac-mini", order, it.n.Subtitle)
					}
				case "Local chat":
					if it.n.Subtitle != "" {
						t.Errorf("%s: local subtitle = %q, want empty", order, it.n.Subtitle)
					}
				default:
					t.Errorf("%s: unexpected card %q", order, it.n.Title)
				}
			}
		})
	}
}

// TestQwNtRemoteReplyHoldsAfterLocalClaim: a conversation on either
// computer still schedules its held reply after the other computer's App
// claimed the panel.
func TestQwNtRemoteReplyHoldsAfterLocalClaim(t *testing.T) {
	for _, order := range []string{"local-first", "remote-first"} {
		t.Run(order, func(t *testing.T) {
			r, k := qwNtRemoteTestSetup(t)
			const localID, remoteID = "qwnr-lt1", "qwnr-rt1"
			r.threads = []api.Thread{{ID: localID, Title: "Local"}}
			k.threads = []api.Thread{{ID: remoteID, Title: "Remote"}}
			t.Cleanup(func() {
				qwNtDropHeld(localID)
				qwNtDropHeld(remoteID)
			})
			fire := func(a *App, id string) {
				d, _ := json.Marshal(map[string]any{"threadId": id, "assistantMessageId": "m1"})
				a.qwNtOnEvent(api.Event{Type: "generation_completed", Data: d})
			}
			if order == "local-first" {
				fire(r, localID)
				fire(k, remoteID)
			} else {
				fire(k, remoteID)
				fire(r, localID)
			}
			if qwNtHeld[localID] == nil {
				t.Fatal("local reply did not wait out the grace")
			}
			if qwNtHeld[remoteID] == nil {
				t.Fatal("remote reply did not wait out the grace")
			}
		})
	}
}

// TestQwNtRemoteApprovalCardsStayScoped: approvals on this computer and a
// paired computer both notify, carry their own computer, and settle only
// their own cards even when the request ids match.
func TestQwNtRemoteApprovalCardsStayScoped(t *testing.T) {
	r, k := qwNtRemoteTestSetup(t)
	r.threads = []api.Thread{{ID: "t1", Title: "Local build"}}
	k.threads = []api.Thread{{ID: "t1", Title: "Remote build"}}
	rs, ks := r.msgPending(), k.msgPending()
	rr := api.ApprovalRequest{RequestID: "req-1", ThreadID: "t1", Title: "Allow Bash?"}
	kr := api.ApprovalRequest{RequestID: "req-1", ThreadID: "t1", Title: "Allow Bash?"}
	k.ux31ApprovalShown(ks, kr)
	r.ux31ApprovalShown(rs, rr)
	all := append(append([]*qwNtItem{}, qwNt.visible...), qwNt.queue...)
	if len(all) != 2 {
		t.Fatalf("%d approval cards, want 2", len(all))
	}
	for _, it := range all {
		switch it.n.Title {
		case "Remote build":
			if it.n.Subtitle != "Needs your OK · mac-mini" {
				t.Errorf("remote approval subtitle = %q", it.n.Subtitle)
			}
			if it.n.Route != "rc:pc:t1" {
				t.Errorf("remote approval route = %q, want rc:pc:t1", it.n.Route)
			}
		case "Local build":
			if it.n.Subtitle != "Needs your OK" {
				t.Errorf("local approval subtitle = %q", it.n.Subtitle)
			}
			if it.n.Route != "t1" {
				t.Errorf("local approval route = %q, want t1", it.n.Route)
			}
		default:
			t.Errorf("unexpected approval card %q", it.n.Title)
		}
	}
	// The remote pending state settles only its own card.
	k.ux31Settle(ks)
	if len(qwNt.visible)+len(qwNt.queue) != 1 {
		t.Fatalf("remote settle left %d cards, want the local one", len(qwNt.visible)+len(qwNt.queue))
	}
	if top := qwNtTop(); top == nil || top.n.Title != "Local build" {
		t.Fatalf("remote settle removed the local card: %+v", top)
	}
	r.ux31Settle(rs)
	if len(qwNt.visible)+len(qwNt.queue) != 0 {
		t.Fatalf("local settle left %d cards", len(qwNt.visible)+len(qwNt.queue))
	}
}

// TestQwNtRemoteRouteAndClick: a remote card's route is scoped to its
// computer, and clicking it shows that computer's thread in this window.
func TestQwNtRemoteRouteAndClick(t *testing.T) {
	r, k := qwNtRemoteTestSetup(t)
	r.threads = []api.Thread{{ID: "t1", Title: "Local"}}
	k.threads = []api.Thread{{ID: "t1", Title: "Remote"}}
	k.qwNtNotify(qwNtNotification{Title: "Remote", Route: k.qwNtRoute("t1")})
	r.qwNtNotify(qwNtNotification{Title: "Local", Route: r.qwNtRoute("t1")})
	if len(qwNt.visible) != 2 {
		t.Fatalf("visible = %d, want 2", len(qwNt.visible))
	}
	// Entering the remote thread puts away only the remote card, even
	// though the local chat has the same thread id.
	k.qwNtDismissRoute(k.qwNtRoute("t1"))
	if len(qwNt.visible) != 1 || qwNt.visible[0].n.Title != "Local" {
		t.Fatalf("remote route dismissed the wrong card: %+v", qwNt.visible)
	}
	// A click opens the remote computer and its thread.
	k.nwOpenThread("t1")
	if r.rc.sel != "pc" || k.current != "t1" {
		t.Fatalf("click left sel=%q current=%q, want pc/t1", r.rc.sel, k.current)
	}
}

// TestQwNtRemoteSettingsFollowMain: a remote chat that is not on screen
// still reads this computer's notification settings, not a stale copy.
func TestQwNtRemoteSettingsFollowMain(t *testing.T) {
	r, k := qwNtRemoteTestSetup(t)
	r.settingsTree = map[string]any{"general": map[string]any{"chatNotifications": false}}
	k.settingsTree = map[string]any{"general": map[string]any{"chatNotifications": true}}
	if k.d1ChatNotificationsEnabled() {
		t.Fatal("remote chat read its stale chatNotifications setting")
	}
	r.settingsTree = map[string]any{"ui": map[string]any{"muteLeadChildNotifications": false}}
	k.settingsTree = map[string]any{"ui": map[string]any{"muteLeadChildNotifications": true}}
	if k.leadSettingOn(leadMutePath) {
		t.Fatal("remote chat read its stale lead notification setting")
	}
}
