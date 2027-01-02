package app

import (
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// bot@telestargate: a lead started on a Mac mini (`alma lead spawn` in one
// of its own herdr chats) is only in the Mac mini's leads.json. Its refs
// there are herdr:<pane>; a Mac viewing the Mac mini reads them from the
// Mac mini's GET /api/lead/all and nests them under the lead's row, as
// the Mac mini itself does.
func TestHdsRemoteLeadTeams(t *testing.T) {
	all, ok := hdsParseLeadAll([]byte(`{"leads":[
		{"ref":"herdr:hc:t3","children":["herdr:hc:t4","herdr:hc:t5","herdr:0123456789abcdef/hc:t9","alma:th1"]},
		{"ref":"herdr:0123456789abcdef/hc:t1","children":["herdr:0123456789abcdef/hc:t2"]},
		{"ref":"alma:lead1","children":["herdr:hc:t6"]}
	]}`))
	if !ok {
		t.Fatal("parse")
	}
	teams := hdsRemoteLeadTeams(all, "macmini")
	want := []hdsSwarmTeam{{Lead: "hc:t3", Panes: []string{"hc:t4", "hc:t5"}}}
	if !reflect.DeepEqual(teams, want) {
		t.Fatalf("teams = %+v, want %+v", teams, want)
	}
	if got := hdsRemoteLeadTeams(all, herdr.LocalHostID); got != nil {
		t.Fatalf("this computer's own leads come from leadHub, got %+v", got)
	}
	// The teams nest the panes: their tabs go under the lead's tab.
	snap := herdr.Snapshot{Panes: []herdr.Pane{{ID: "hc:t3", TabID: "tab-lead"}, {ID: "hc:t4", TabID: "tab-a"}, {ID: "hc:t5", TabID: "tab-b"}}}
	under := hdsSwarmUnder(snap, teams)
	if under["tab-a"] != "tab-lead" || under["tab-b"] != "tab-lead" {
		t.Fatalf("under = %v", under)
	}
}

func TestHdsParseLeadAllRejectsJunk(t *testing.T) {
	if _, ok := hdsParseLeadAll([]byte(`<html>`)); ok {
		t.Fatal("parsed junk")
	}
}

// A lead started on a machine of the list's mesh is only in that machine's
// leads.json too, and its members nest here as they do there.
func TestHdsFarLeads(t *testing.T) {
	rig := newHdFarRig(t)
	a := artConvApp(t)
	pump := remotePreviewPump(t, a)
	snap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:w1"}, {ID: "hc:mac2/w1", Machine: "mac2"}},
		Tabs: []herdr.Tab{{ID: "tab-here", WorkspaceID: "hc:w1"}, {ID: "tab-lead", WorkspaceID: "hc:mac2/w1"},
			{ID: "tab-a", WorkspaceID: "hc:mac2/w1"}},
		Panes: []herdr.Pane{{ID: "hc:t3", TabID: "tab-here"}, {ID: "hc:mac2/t3", TabID: "tab-lead"}, {ID: "hc:mac2/t4", TabID: "tab-a"}},
	}
	be := &herdr.Backend{HostID: herdr.LocalHostID, Base: rig.URL, HTTP: http.DefaultClient}
	sel := hdsSel{Host: &herdr.Host{ID: herdr.LocalHostID}, Store: &herdr.Store{Backend: be},
		State: herdr.State{Connected: true, HerdrOnline: true, Snapshot: snap}}
	const asks = "mac2 /api/lead/all"
	h := func() *hdsLeadHost { return a.hdsLeadHostOf("local/mac2") }

	rig.setNone(true)
	a.hdsPollLeads(sel)
	artConvWait(t, "mac2 asked", func() bool { pump(); return h().none })
	for range 3 {
		h().at = h().at.Add(-2 * hdsLeadEvery / 3)
		a.hdsPollLeads(sel)
	}
	if h().busy || rig.got(asks) != 1 || a.hdsRemoteLeadTeamsOf(sel) != nil {
		t.Fatal("a machine without an Alma was asked again", rig.got(asks))
	}

	// Nor is one from before leads, until it was updated: this app stays open
	// for longer than that.
	rig.setNone(false)
	rig.setOld(true)
	h().at = time.Now().Add(-hdFarNoneKeep)
	a.hdsPollLeads(sel)
	artConvWait(t, "mac2 answers 404", func() bool { pump(); return !h().busy })
	if a.hdsPollLeads(sel); h().busy || rig.got(asks) != 2 {
		t.Fatal("an Alma without leads was asked again at once", rig.got(asks))
	}
	rig.setOld(false)
	h().at = time.Now().Add(-hdFarNoneKeep)
	a.hdsPollLeads(sel)
	artConvWait(t, "mac2's leads", func() bool { pump(); return a.hdsRemoteLeadTeamsOf(sel) != nil })
	if got, want := a.hdsRemoteLeadTeamsOf(sel), []hdsSwarmTeam{{Lead: "hc:mac2/t3", Panes: []string{"hc:mac2/t4"}}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("teams = %+v, want %+v", got, want)
	}
	if under := hdsSwarmUnder(snap, a.hdsRemoteLeadTeamsOf(sel)); len(under) != 1 || under["tab-a"] != "tab-lead" {
		t.Fatal(under)
	}
	a.hdsPollLeads(sel)
	if h().busy || rig.got(asks) != 3 || rig.got("/api/lead/all") != 0 {
		t.Fatal("asked every frame, or this computer as if it were another", rig.asked)
	}
	// A tab opened there, not one here, asks again soon.
	sel.State.Snapshot.Tabs = append(snap.Tabs[:3:3], herdr.Tab{ID: "tab-b", WorkspaceID: "hc:w1"})
	h().at = h().at.Add(-2 * hdsSwarmSoon)
	if a.hdsPollLeads(sel); h().busy {
		t.Fatal("asked about a tab of this computer")
	}
	sel.State.Snapshot.Tabs = append(sel.State.Snapshot.Tabs[:4:4], herdr.Tab{ID: "tab-c", WorkspaceID: "hc:mac2/w1"})
	if a.hdsPollLeads(sel); !h().busy {
		t.Fatal("not asked about a new tab there")
	}
	artConvWait(t, "the answer", func() bool { pump(); return !h().busy })
	// Its rows gone from the list, so are its teams.
	sel.State.Snapshot = herdr.Snapshot{Workspaces: snap.Workspaces[:1], Tabs: snap.Tabs[:1]}
	if a.hdsPollLeads(sel); a.hdsRemoteLeadTeamsOf(sel) != nil {
		t.Fatal("teams of a machine that isn't in the list")
	}
}
