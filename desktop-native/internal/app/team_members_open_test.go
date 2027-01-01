package app

import "testing"

// The Team page's members panel remembers whether it was open: hiding it and
// showing it again must leave it open after a restart. toggleMembers stores
// "0"/"1" (TeamPage's format), not "true"/"false".
func TestTeamMembersPanelPrefSurvivesRestart(t *testing.T) {
	lsDelayed(t, 0)
	restart := func() {
		cvLocal.mu.Lock()
		cvLocal.loaded, cvLocal.from, cvLocal.m = false, "", nil
		cvLocal.mu.Unlock()
	}
	load := func() bool {
		restart()
		st := &cvTeamState{}
		cvTeamPaneLoad(st)
		return st.membersOpen
	}

	if !load() {
		t.Fatal("no stored preference: the members panel should start open")
	}
	a := &App{}
	st := &cvTeamState{membersOpen: true}
	a.cvTeamToggleMembers(st)
	if st.membersOpen {
		t.Fatal("the toggle should hide the members panel")
	}
	if load() {
		t.Fatal("the hidden members panel opened again after a restart")
	}
	a.cvTeamToggleMembers(st)
	if !st.membersOpen {
		t.Fatal("the toggle should show the members panel again")
	}
	if !load() {
		t.Fatal("the open members panel was hidden again after a restart")
	}
}
