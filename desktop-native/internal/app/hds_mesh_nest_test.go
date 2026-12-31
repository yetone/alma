package app

import (
	"reflect"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// A computer this one reaches over SSH has its chats in this computer's own
// list, as hc:<machine>/<terminal>: the slash is not a computer of the
// relay's.
func TestHdsLeadPaneOfAMachine(t *testing.T) {
	for _, c := range []struct{ ref, host, pane string }{
		{"herdr:hc:t5", herdr.LocalHostID, "hc:t5"},
		{"herdr:hc:box/t5", herdr.LocalHostID, "hc:box/t5"},
		{"herdr:w1:p2", herdr.LocalHostID, "w1:p2"},
		{"herdr:0123456789abcdef/hc:t9", "0123456789abcdef", "hc:t9"},
		{"herdr:0123456789abcdef/hc:box/t9", "0123456789abcdef", "hc:box/t9"},
	} {
		if host, pane := hdsLeadPane(c.ref); host != c.host || pane != c.pane {
			t.Errorf("hdsLeadPane(%q) = %q, %q; want %q, %q", c.ref, host, pane, c.host, c.pane)
		}
	}
	all := map[string]api.LeadSummary{"herdr:hc:t1": {Children: []string{"herdr:hc:box/t5", "herdr:0123456789abcdef/hc:t9"}}}
	want := []hdsSwarmTeam{{Lead: "hc:t1", Panes: []string{"hc:box/t5"}}}
	if got := hdsLeadTeams(all, herdr.LocalHostID); !reflect.DeepEqual(got, want) {
		t.Fatalf("teams = %+v, want %+v", got, want)
	}
}

// The agents another computer's coordinator started are listed under its row
// by This computer and by All computers alike: no swarm of theirs is known
// here, only the parents in the snapshot.
func TestHdsMachineWorkersNestInEveryView(t *testing.T) {
	r := newHdsComputersRig(t, false)
	st := &r.sel.State
	add := func(id, parent string) {
		st.Snapshot.Tabs = append(st.Snapshot.Tabs, herdr.Tab{ID: id, WorkspaceID: "w4", Label: id, AgentStatus: herdr.StatusIdle})
		st.Snapshot.Panes = append(st.Snapshot.Panes, herdr.Pane{ID: "hc:build-box/" + id, TabID: id, WorkspaceID: "w4", Agent: "claude", AgentStatus: herdr.StatusIdle, Parent: parent})
	}
	add("lead", "")
	add("kid1", "hc:build-box/lead")
	add("kid2", "hc:build-box/lead")
	st.Seq++
	want := map[string]string{"kid1": "lead", "kid2": "lead"}
	check := func(view string, list []herdr.Conversation) {
		t.Helper()
		got := map[string]string{}
		for _, c := range list {
			if c.Under != "" {
				got[c.Tab.ID] = c.Under
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: under = %v, want %v", view, got, want)
		}
		for _, u := range hdsUnits(list) {
			if id := u.Lead.Tab.ID; id == "kid1" || id == "kid2" {
				t.Errorf("%s: %s is a row of its own", view, id)
			}
		}
	}
	act := r.sel.Activity.State()
	check("This computer", r.a.hdsConversations(r.sel, &act, ""))
	check("All computers", r.a.hdsAllRowsOf(r.sel, 1).list)
}
