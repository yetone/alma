package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// ⌘⇧S marks the open thread Done and opens the next that isn't; ⌘⇧S on
// a Done thread puts it back, as the toast's Undo does.
func TestUx17Settle(t *testing.T) {
	a, _ := liveApp()
	now := time.Now().UTC().Format(time.RFC3339)
	done, _ := json.Marshal(map[string]any{"gtdStatus": "done"})
	todo, _ := json.Marshal(map[string]any{"gtdStatus": "todo"})
	a.threads[0].Metadata = todo
	a.threads = append(a.threads,
		api.Thread{ID: "t2", Title: "Second", UpdatedAt: now, Metadata: done},
		api.Thread{ID: "t3", Title: "Third", UpdatedAt: now})
	a.goneThreads = map[string]bool{}
	status := func(id string) string { return sbThreadMeta(a.threadByID(id)).GtdStatus }
	tt := ui.NewTester(a.View, 1100, 760)
	frames := func() {
		for i := 0; i < 3; i++ {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	frames()

	tt.Key(ui.Cmd|ui.Shift, ui.KeyS)
	frames()
	if status("t1") != "done" || a.current != "t3" {
		t.Fatalf("⌘⇧S: t1 %q, open %q (want done, t3: t2 is Done already)", status("t1"), a.current)
	}
	// Undo puts it back and returns to it.
	var undo *toastItem
	for _, it := range a.toasts {
		if it.onAction != nil {
			undo = it
		}
	}
	if undo == nil {
		t.Fatal("no Undo")
	}
	undo.onAction()
	if status("t1") != "todo" || a.current != "t1" {
		t.Fatalf("Undo: t1 %q, open %q", status("t1"), a.current)
	}

	// The last open thread: nothing to go to, it stays.
	a.navigate("t3")
	frames()
	a.ux17Settle()
	a.navigate("t1")
	frames()
	a.ux17Settle()
	if a.current != "t1" || status("t1") != "done" {
		t.Fatalf("no next: open %q, t1 %q", a.current, status("t1"))
	}
	// Again on the Done thread: back to To Do.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyS)
	frames()
	if status("t1") != "todo" {
		t.Fatalf("⌘⇧S on Done: t1 %q", status("t1"))
	}
}

func TestUx17NewChatDefaultProject(t *testing.T) {
	for _, tc := range []struct {
		name   string
		want   string
		custom bool
	}{
		{"from another project", "w1", false},
		{"no default", "", false},
		{"custom binding", "w1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, ts := liveApp()
			a.sidebarMode = "project"
			other := "w2"
			a.sb.workspaces = []api.Workspace{{ID: "w1"}, {ID: other}}
			a.threads[0].WorkspaceID, ts.data.WorkspaceID = &other, &other
			a.settingsTree = map[string]any{}
			if tc.want != "" {
				a.settingsTree["general"] = map[string]any{"defaultWorkspaceId": tc.want}
			}
			key := ui.KeyN
			if tc.custom {
				a.settingsTree["keybindings"] = map[string]any{"newChatWithoutProject": "Ctrl+Alt+Y"}
				key = ui.KeyY
			}
			a.cmpWsPatch("", map[string]any{
				"workspaceId":     "draft",
				"enableArtifacts": true,
				"metadata":        map[string]any{"useWorktree": true},
			})
			tt := ui.NewTester(a.View, 1100, 760)
			tt.Frame()
			tt.Key(ui.Cmd|ui.Alt, key)
			tt.Frame()
			if got := a.cmpWsSelection(""); a.current != "" || got != (cmpWsSel{id: tc.want}) {
				t.Fatalf("open %q, selection %+v, want new chat with project %q only", a.current, got, tc.want)
			}
			body, patch := map[string]any{}, map[string]any{}
			a.cmpWsCreateFields(body, patch)
			for _, fields := range []map[string]any{body, patch} {
				id, present := fields["workspaceId"]
				if present != (tc.want != "") || (present && id != tc.want) {
					t.Fatalf("first send: workspaceId in %v, want %q", fields, tc.want)
				}
			}
		})
	}
}

func TestUx17MobileRelaySetupWithoutProject(t *testing.T) {
	a, _ := liveApp()
	a.settingsTree = map[string]any{"general": map[string]any{"defaultWorkspaceId": "w1"}}
	a.mobileRelaySetupWithAlma()
	if got := a.cmpWsSelection("").id; a.current != "" || got != "" {
		t.Fatalf("Relay setup: open %q, project %q, want new chat without a project", a.current, got)
	}
}
