package app

import (
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// A reply target belongs to the channel it was chosen in: switching to
// another channel drops it, so a post there never carries a replyToSlotId
// from the old channel. Syncing the channel already shown keeps it.
func TestTeamChannelSwitchDropsReplyTarget(t *testing.T) {
	a := &App{}
	quote := "quoted text"
	ask := true
	st := &cvTeamState{
		selected:   "b",
		shown:      "a",
		channels:   []api.CVTeamChannel{{ThreadID: "a", Name: "a"}, {ThreadID: "b", Name: "b"}},
		replyTo:    &api.CVTeamMessage{ID: "m1", ThreadID: "a", Role: "user"},
		replyQuote: &quote,
		replyAsk:   &ask,
	}
	a.cvTeamSyncChannel(st)
	if st.shown != "b" {
		t.Fatalf("shown = %q, want b", st.shown)
	}
	if st.replyTo != nil || st.replyQuote != nil || st.replyAsk != nil {
		t.Fatal("switching channels kept the reply target from the old channel")
	}

	st.replyTo = &api.CVTeamMessage{ID: "m2", ThreadID: "b", Role: "user"}
	a.cvTeamSyncChannel(st)
	if st.replyTo == nil {
		t.Fatal("syncing the channel already shown dropped its reply target")
	}
}
