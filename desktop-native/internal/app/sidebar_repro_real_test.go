package app

import (
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// A chat set as the personal agent's main conversation, filed under a real
// project (a worktree's root included), is a row in that project's group —
// the project must not read empty while its only chat hides behind the
// card — and the card still shows it: ti is set wherever the chat sits.
func TestSidebarPersonalMainUnderProjectStaysListed(t *testing.T) {
	a := New()
	a.settingsTree = map[string]any{}
	at := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	proj, wt, def := "ws-proj", "ws-wt", "ws-def"
	a.sb.workspaces = []api.Workspace{
		{ID: def, Name: "Default", Path: "/default", IsDefault: true, CreatedAt: at, UpdatedAt: at},
		{ID: proj, Name: "proj", Path: "/repo", CreatedAt: at, UpdatedAt: at},
		{ID: wt, Name: "proj (wt)", Path: "/wt", IsWorktree: true,
			ParentWorkspaceID: &proj, CreatedAt: at, UpdatedAt: at},
	}
	a.threads = []api.Thread{
		{ID: "main", Title: "a chat", WorkspaceID: &wt, UpdatedAt: at},
	}
	// The personal agent's main conversation.
	a.sb.pers.id = "main"
	a.threadsReady = true
	a.sb.projKey = sbProjKey{}
	a.sb.proj.rev++
	a.sbProjBuild()

	// The chat is a row under its project.
	found := false
	for _, g := range a.sb.proj.groups {
		for _, ti := range g.threads {
			if th := a.sbThread(ti); th != nil && th.ID == "main" && g.id == proj {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("the main conversation under a project must stay listed in the project group")
	}
	// And her card still points at it.
	if a.sb.pers.ti != 0 {
		t.Fatalf("pers.ti = %d, want 0: the card must still show the main conversation", a.sb.pers.ti)
	}
}

// In the default workspace the card stands in for the main conversation:
// no row, as before.
func TestSidebarPersonalMainInDefaultStaysBehindCard(t *testing.T) {
	a := New()
	a.settingsTree = map[string]any{}
	at := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	def := "ws-def"
	a.sb.workspaces = []api.Workspace{
		{ID: def, Name: "Default", Path: "/default", IsDefault: true, CreatedAt: at, UpdatedAt: at},
	}
	a.threads = []api.Thread{
		{ID: "main", Title: "a chat", WorkspaceID: &def, UpdatedAt: at},
	}
	a.sb.pers.id = "main"
	a.threadsReady = true
	vis := a.sbVisible()
	if len(vis) != 0 {
		t.Fatalf("visible %v, want none: the default-workspace card stands in for the row", vis)
	}
	if a.sb.pers.ti != 0 {
		t.Fatalf("pers.ti = %d, want 0", a.sb.pers.ti)
	}
}

// An answer computed before the workspaces loaded is not kept: the key
// changes when they land.
func TestSidebarVisKeyChangesWhenWorkspacesLoad(t *testing.T) {
	a := New()
	a.settingsTree = map[string]any{}
	before := a.sbVisKeyNow()
	a.sb.workspaces = []api.Workspace{{ID: "w", Name: "w", Path: "/w"}}
	after := a.sbVisKeyNow()
	if before == after {
		t.Fatalf("sbVisKey unchanged after workspaces loaded: %+v", after)
	}
}
