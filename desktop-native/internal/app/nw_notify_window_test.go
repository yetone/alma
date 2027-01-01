package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// With project A in the first window and B in a New Window, a
// notification about a chat of A opened in the B window that raised it
// (Discord: jym). It opens in the window on that chat, else on its
// project, else one listing every project, else where it was raised.
func TestNotificationOpensInItsProjectsWindow(t *testing.T) {
	ws := func(id string) *string { return &id }
	mk := func(scope string) *App {
		w := New()
		w.sb.workspaces = []api.Workspace{{ID: "wsA", Name: "A"}, {ID: "wsB", Name: "B"}}
		w.threads = []api.Thread{
			{ID: "tA", WorkspaceID: ws("wsA")},
			{ID: "tB", WorkspaceID: ws("wsB")},
			{ID: "tNone"},
		}
		w.nw.scope = &nwScope{project: scope}
		return w
	}
	root, kid := mk("wsA"), mk("wsB")
	kid.nw.parent = root
	root.nw.kids = map[*App]bool{kid: true}
	root.current, kid.current = "x", "y"

	cases := []struct {
		name   string
		from   *App
		thread string
		want   *App
	}{
		{"A's chat raised in B's window", kid, "tA", root},
		{"B's chat raised in A's window", root, "tB", kid},
		{"own project", kid, "tB", kid},
		{"in no project", kid, "tNone", kid},
	}
	for _, c := range cases {
		if got := c.from.nwWindowFor(c.thread); got != c.want {
			t.Errorf("%s: opened in the wrong window", c.name)
		}
	}

	kid.current = "tA"
	if kid.nwWindowFor("tA") != kid || root.nwWindowFor("tA") != kid {
		t.Errorf("the window already on the chat was passed over")
	}
	kid.current = "y"

	kid.nw.scope.project = "" // every project
	root.nw.scope.project = "wsB"
	if root.nwWindowFor("tA") != kid {
		t.Errorf("A's chat did not go to the window listing every project")
	}
	if kid.nwWindowFor("tB") != root {
		t.Errorf("B's chat did not go to the window keeping to B")
	}
}

func TestNotificationSwitchesToItsComputer(t *testing.T) {
	setup := func(t *testing.T) (root *App, remote *App) {
		t.Helper()
		dir := t.TempDir()
		t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(dir, "prefs.json"))
		t.Cleanup(func() { _ = os.RemoveAll(dir) })

		root = New()
		t.Cleanup(root.Close)
		root.post = func(fn func()) { fn() }
		root.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", rcFakeRemote{[]herdr.RemoteHost{{ID: "pc", Label: "mac-mini"}}}, hdsPrefs{})
		t.Cleanup(root.hds.reg.Close)
		root.hds.reg.Refresh()
		root.rc.loaded = true
		root.threads = []api.Thread{{ID: "local-1", Title: "Local chat"}}

		remote = New()
		t.Cleanup(remote.Close)
		remote.post = root.post
		remote.rc.parent, remote.rc.host = root, "pc"
		remote.connected, remote.threadsReady = true, true
		remote.threads = []api.Thread{{ID: "remote-1", Title: "Remote chat"}}
		root.rc.kids = map[string]*App{"pc": remote}
		return root, remote
	}

	t.Run("local notification switches back from remote Alma side", func(t *testing.T) {
		root, _ := setup(t)
		root.rcSelect("pc")
		if root.rc.sel != "pc" {
			t.Fatalf("precondition: sel = %q, want pc", root.rc.sel)
		}

		root.nwOpenThread("local-1")
		if root.rc.sel != "" {
			t.Errorf("sel = %q, want local (empty)", root.rc.sel)
		}
		if root.rcFront() != root {
			t.Errorf("rcFront() did not return local App")
		}
		if root.current != "local-1" {
			t.Errorf("current = %q, want local-1", root.current)
		}
		if got := root.hds.reg.State().Selected; got != herdr.LocalHostID {
			t.Errorf("herdr selected = %q, want %q", got, herdr.LocalHostID)
		}
	})

	t.Run("local notification switches back from remote Herdr side", func(t *testing.T) {
		root, _ := setup(t)
		root.navigate("/agents")
		root.hds.reg.Select("pc")
		root.rcFollow("pc")
		if root.rc.sel != "pc" || !root.hdsOn() {
			t.Fatalf("precondition: sel=%q hdsOn=%v", root.rc.sel, root.hdsOn())
		}

		root.nwOpenThread("local-1")
		if root.hdsOn() {
			t.Errorf("still on Herdr route %q", root.cvRoute())
		}
		if root.rc.sel != "" || root.rcFront() != root {
			t.Errorf("still showing remote host: sel=%q frontLocal=%v", root.rc.sel, root.rcFront() == root)
		}
		if root.current != "local-1" {
			t.Errorf("current = %q, want local-1", root.current)
		}
	})

	t.Run("local notification cancels pending remote switch", func(t *testing.T) {
		root, _ := setup(t)
		slow := New()
		t.Cleanup(slow.Close)
		slow.rc.parent, slow.rc.host = root, "slow"
		root.rc.kids["slow"] = slow
		root.rcSelect("slow")
		if root.rc.pending != "slow" {
			t.Fatalf("precondition: pending = %q, want slow", root.rc.pending)
		}

		root.nwOpenThread("local-1")
		if root.rc.pending != "" || root.rc.sel != "" || root.rcFront() != root {
			t.Errorf("pending=%q sel=%q frontLocal=%v", root.rc.pending, root.rc.sel, root.rcFront() == root)
		}
	})

	t.Run("remote notification switches from local or Herdr to its host", func(t *testing.T) {
		root, remote := setup(t)
		root.navigate("/agents")
		if root.rc.sel != "" || !root.hdsOn() {
			t.Fatalf("precondition: sel=%q hdsOn=%v", root.rc.sel, root.hdsOn())
		}

		remote.nwOpenThread("remote-1")
		if root.rc.sel != "pc" || root.hdsOn() || root.rcFront() != remote {
			t.Errorf("sel=%q hdsOn=%v frontRemote=%v", root.rc.sel, root.hdsOn(), root.rcFront() == remote)
		}
		if remote.current != "remote-1" {
			t.Errorf("remote.current = %q, want remote-1", remote.current)
		}
	})

	t.Run("remote notification leaves inbox even when its host is already selected", func(t *testing.T) {
		root, remote := setup(t)
		root.rcSelect("pc")
		root.navigate(ibxRoute)
		if root.rc.sel != "pc" || root.cvRoute() != ibxRoute || root.rcFront() != root {
			t.Fatalf("precondition: sel=%q route=%q frontLocal=%v", root.rc.sel, root.cvRoute(), root.rcFront() == root)
		}

		remote.nwOpenThread("remote-1")
		if root.cvRoute() == ibxRoute || root.rcFront() != remote {
			t.Errorf("still in inbox: route=%q frontRemote=%v", root.cvRoute(), root.rcFront() == remote)
		}
		if remote.current != "remote-1" {
			t.Errorf("remote.current = %q, want remote-1", remote.current)
		}
	})

	t.Run("secondary window notification leaves main window computer unchanged", func(t *testing.T) {
		root, _ := setup(t)
		root.rcSelect("pc")
		wsB := "wsB"
		kid := New()
		t.Cleanup(kid.Close)
		kid.post = root.post
		kid.nw.parent = root
		kid.nw.scope = &nwScope{project: wsB}
		kid.threads = []api.Thread{{ID: "tB", WorkspaceID: &wsB}}
		root.nw.kids = map[*App]bool{kid: true}
		root.nw.scope = &nwScope{project: "wsA"}

		kid.nwOpenThread("tB")
		if kid.current != "tB" {
			t.Errorf("kid.current = %q, want tB", kid.current)
		}
		if root.rc.sel != "pc" {
			t.Errorf("main window sel = %q, want pc preserved", root.rc.sel)
		}
	})
}
