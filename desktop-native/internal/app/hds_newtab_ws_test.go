package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestHdsNewTabLazyFollowsMainViewPreference(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

	if !hdsNewTabStartsLazy(herdr.AgentKind("claude")) {
		t.Fatal("chat-capable new tabs should be lazy in the default Chat view")
	}
	if hdsNewTabStartsLazy(herdr.AgentKind("")) {
		t.Fatal("plain terminal tabs should never be lazy")
	}

	hdcViewModeSet("terminal")
	if hdsNewTabStartsLazy(herdr.AgentKind("claude")) {
		t.Fatal("chat-capable new tabs should start immediately in Terminal view")
	}

	hdcViewModeSet("chat")
	if !hdsNewTabStartsLazy(herdr.AgentKind("claude")) {
		t.Fatal("switching back to Chat should restore lazy new tabs")
	}
}

// With no project picked, the New Tab menu starts the tab in the active
// tab's workspace, and lists the agents installed there: a WSL
// workspace's, not Windows' (Discord: jym).
func TestHdsNewTabWs(t *testing.T) {
	snap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "w1", Label: "win"}, {ID: "w2", Label: "wsl"}},
		Panes:      []herdr.Pane{{ID: "p1", WorkspaceID: "w1"}, {ID: "p2", WorkspaceID: "w2"}},
	}
	if w := hdsNewTabWs(snap, nil, "p2"); w == nil || w.ID != "w2" {
		t.Errorf("active tab in w2: %v", w)
	}
	if w := hdsNewTabWs(snap, &snap.Workspaces[0], "p2"); w == nil || w.ID != "w1" {
		t.Errorf("picked project w1: %v", w)
	}
	if w := hdsNewTabWs(snap, nil, "gone"); w == nil || w.ID != "w1" {
		t.Errorf("no active tab: %v", w)
	}
	if w := hdsNewTabWs(herdr.Snapshot{}, nil, ""); w != nil {
		t.Errorf("no workspaces: %v", w)
	}
}

func TestHdsRecentFoldersPrefersWorkspaceRoot(t *testing.T) {
	snap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{
			{ID: "hc:sp1", Label: "project", Folder: "/Users/me/project"},
			{ID: "w-legacy", Label: "legacy"},
		},
		Panes: []herdr.Pane{
			{ID: "hc:p1", WorkspaceID: "hc:sp1", Cwd: "/Users/me/project/output"},
			{ID: "p-leg", WorkspaceID: "w-legacy", Cwd: "/Users/me/legacy"},
		},
	}
	got := hdsRecentFolders(snap)
	if len(got) != 2 || got[0] != "/Users/me/legacy" || got[1] != "/Users/me/project" {
		t.Fatalf("recent folders = %v, want [/Users/me/legacy /Users/me/project]", got)
	}
}

// Creating a new terminal or agent tab uses the workspace's configured folder
// instead of a child process's transient pane cwd, and follows an explicit
// workspace folder edit (Discord: humorce).
func TestHdsNewTabUsesAnchoredWorkspaceFolder(t *testing.T) {
	gotCwd := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Method == "tab.create" {
			cwd, _ := body.Params["cwd"].(string)
			gotCwd <- cwd
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":{"tab":{"tab_id":"hc:tb2"},"root_pane":{"pane_id":"hc:p2"}}}`))
	}))
	defer srv.Close()

	a := New()
	a.ctx = context.Background()
	st := herdr.NewStore(herdr.BackendFor(herdr.LocalHostID, srv.URL, ""))
	host := &herdr.Host{ID: herdr.LocalHostID, Label: "This computer"}
	makeSel := func(folder string) hdsSel {
		snap := herdr.Snapshot{
			Workspaces: []herdr.Workspace{{ID: "hc:sp1", Label: "project", Folder: folder}},
			Tabs:       []herdr.Tab{{ID: "hc:tb1", WorkspaceID: "hc:sp1", Number: 1}},
			Panes:      []herdr.Pane{{ID: "hc:p1", TabID: "hc:tb1", WorkspaceID: "hc:sp1", Cwd: "/Users/me/project/output"}},
		}
		return hdsSel{Host: host, Store: st, State: herdr.State{Connected: true, HerdrOnline: true, Snapshot: snap}}
	}

	// 1. Agent tab defaults to /Users/me/project (not drifted /Users/me/project/output).
	sel := makeSel("/Users/me/project")
	a.hdsNewTab(sel, sel.State.Snapshot.Workspaces[0], herdr.AgentKind("claude"))
	if a.hds.creating == nil || a.hds.creating.cwd != "/Users/me/project" {
		t.Fatalf("agent tab creating cwd = %+v, want /Users/me/project", a.hds.creating)
	}
	a.hds.creating = nil

	// 2. Terminal tab sends tab.create with cwd=/Users/me/project.
	a.hdsNewTab(sel, sel.State.Snapshot.Workspaces[0], "")
	select {
	case cwd := <-gotCwd:
		if cwd != "/Users/me/project" {
			t.Fatalf("terminal tab.create cwd = %q, want /Users/me/project", cwd)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for terminal tab.create")
	}
	a.hds.starting = false

	// 3. After editing the workspace's folder explicitly, both agent and terminal tabs follow it.
	edited := makeSel("/Users/me/project-v2")
	a.hdsNewTab(edited, edited.State.Snapshot.Workspaces[0], herdr.AgentKind("claude"))
	if a.hds.creating == nil || a.hds.creating.cwd != "/Users/me/project-v2" {
		t.Fatalf("edited agent tab creating cwd = %+v, want /Users/me/project-v2", a.hds.creating)
	}
	a.hds.creating = nil

	a.hdsNewTab(edited, edited.State.Snapshot.Workspaces[0], "")
	select {
	case cwd := <-gotCwd:
		if cwd != "/Users/me/project-v2" {
			t.Fatalf("edited terminal tab.create cwd = %q, want /Users/me/project-v2", cwd)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for edited terminal tab.create")
	}
}

// Settings opens this computer's when the herdr side shows it, or the
// window isn't on the herdr side.
func TestSettingsAppLocal(t *testing.T) {
	a := New()
	if a.settingsApp() != a {
		t.Error("no herdr side: not this computer's Settings")
	}
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	a.navigate("/agents")
	if a.settingsApp() != a {
		t.Error("herdr side on this computer: not this computer's Settings")
	}
}
