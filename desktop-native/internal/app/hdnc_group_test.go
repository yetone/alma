package app

import (
	"testing"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestHdncInheritsDisplayedGroup(t *testing.T) {
	r := newHdsTreeRig(t, false)
	a := r.a
	a.current = ""
	group := herdr.ThreadGroup{ID: "g", Name: "Quality"}
	a.hdsLocalGroups("local")["t5"] = group
	a.cv.page = herdr.PaneRoute("local", "hc:t5")
	ws, g := a.hdncTarget(r.sel)
	if ws.ID != "w2" || g == nil || *g != group {
		t.Fatalf("selected %q, %v", ws.ID, g)
	}
	a.hdncNewChatIn(r.sel, ws, g)
	if !a.hds.nc.open || a.hds.nc.group == nil || *a.hds.nc.group != group {
		t.Fatalf("picker lost the group: %+v", a.hds.nc)
	}
	a.hds.creating = &hdsCreating{id: "draft", host: "local", ws: ws, group: g}
	a.cv.page = herdr.PaneRoute("local", "draft")
	if w, v := a.hdncTarget(r.sel); w.ID != "w2" || v == nil || *v != group {
		t.Fatalf("draft %v, %v", w.ID, v)
	}
	for _, route := range []string{herdr.PaneRoute("remote", "hc:t5"), herdr.PaneRoute("local", "hc:t1"), herdr.PaneRoute("local", "closed"), ""} {
		a.cv.page = route
		if _, v := a.hdncTarget(r.sel); v != nil {
			t.Fatalf("inherited group outside the current tab on %q", route)
		}
	}
	a.cv.page = herdr.PaneRoute("local", "hc:t5")
	a.hds.wsStyle = ""
	a.hdsSetProject("local", "w1")
	if w, v := a.hdncTarget(r.sel); w.ID != "w1" || v != nil {
		t.Fatalf("different workspace: %q %v", w.ID, v)
	}
}

func TestHdncExplicitGroupFollowsWorkspace(t *testing.T) {
	r := newHdsTreeRig(t, false)
	group := herdr.ThreadGroup{ID: "g", Name: "Quality"}
	r.a.hdncNewChatIn(r.sel, r.sel.State.Snapshot.Workspaces[0], &group)
	r.a.hds.nc.step(r.sel.State.Snapshot.Workspaces, 1)
	r.a.hdncStart(r.sel, "claude")
	if cr := r.a.hds.creating; cr == nil || cr.ws.ID != "w2" || cr.group == nil || *cr.group != group {
		t.Fatal("explicit New chat in group lost its group on a workspace change")
	}
}
