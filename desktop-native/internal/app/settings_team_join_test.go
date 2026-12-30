package app

import "testing"

// Settings → Team accepts the invite link the way a teammate sent it: bare,
// inside a chat message, with full-width punctuation, or with LAN hints —
// the same forms the Team page and the host's /api/team/join accept.
func TestTeamInviteLinkSettingsAcceptsPastedText(t *testing.T) {
	for _, link := range []string{
		"https://relay.alma.now/c/abc#kkkkkkkkkkkk",
		"https://relay.alma.now/c/abc#kkkkkkkkkkkk,192.168.1.4:23111",
		"https://relay.alma.now/c/abc#kkkkkkkkkkkk，192.168.1.4:23111",
		"加入团队：https://relay.alma.now/c/abc＃kkkkkkkkkkkk。",
		"我的邀请链接是 https://relay.alma.now/c/abc#kkkkkkkkkkkk ，请查收",
		"  https://relay.alma.now/c/abc#kkkkkkkkkkkk  ",
	} {
		if !teamInviteLinkOK(link) {
			t.Errorf("teamInviteLinkOK(%q) = false, want true", link)
		}
	}
	for _, link := range []string{
		"",
		"hello",
		"https://relay.alma.now/c/abc",
		"https://relay.alma.now/c/abc#",
	} {
		if teamInviteLinkOK(link) {
			t.Errorf("teamInviteLinkOK(%q) = true, want false", link)
		}
	}
}
