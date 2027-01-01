package workspaces

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"
)

func TestIsolatedProjectBoundary(t *testing.T) {
	ctx := context.Background()
	db := turnProjectDB(t)
	s := &Service{DB: func() *sql.DB { return db }}
	const card = `{"brief":"project-brief-marker"}`
	const cfg = `{"restricted":{"models":["demo:allowed"],"agents":["reviewer"],"skills":["notes"],"tools":["Read"],"mcpServers":["docs"]}}`
	addWS(t, db, "w", "Project", t.TempDir(), 0, card, cfg)
	addWS(t, db, "tmp", "Temporary", t.TempDir(), 1, card, cfg)
	addWS(t, db, "open", "Open", t.TempDir(), 0, card, `{"restricted":{"models":[],"agents":[],"tools":[],"skills":[],"mcpServers":[]}}`)
	const blind = `{"isolated":true,"leadParentId":"parent"}`
	for _, tc := range []struct {
		id         string
		workspace  any
		metadata   string
		restricted bool
		showCard   bool
	}{
		{"parent", "w", `{}`, true, true},
		{"ordinary", "w", `{"isolated":false}`, true, true},
		{"blind", "w", blind, true, false},
		{"unattached", nil, blind, false, false},
		{"temporary", "tmp", blind, false, false},
		{"empty", "open", blind, false, false},
	} {
		if _, err := db.Exec(`INSERT INTO chat_threads (id, workspace_id, metadata) VALUES (?, ?, ?)`, tc.id, tc.workspace, tc.metadata); err != nil {
			t.Fatal(err)
		}
		t.Run(tc.id, func(t *testing.T) {
			for _, acp := range []bool{false, true} {
				got, err := RenderProjectContext(ctx, db, tc.id, acp)
				if err != nil || (tc.showCard && !strings.Contains(got, "project-brief-marker")) || (!tc.showCard && got != "") {
					t.Errorf("acp=%t: project context %q, err=%v", acp, got, err)
				}
			}
			check := func(axis, name string, got []string, err error, item string) {
				t.Helper()
				var want []string
				var label string
				if tc.restricted {
					want, label = []string{item}, "Project"
				}
				if err != nil || name != label || !slices.Equal(got, want) {
					t.Errorf("%s: got %q %v (err=%v), want %q %v", axis, name, got, err, label, want)
				}
			}
			name, list, err := s.ModelsBoundary(ctx, tc.id)
			check("models", name, list, err, "demo:allowed")
			name, list, err = s.AgentBoundary(ctx, tc.id)
			check("agents", name, list, err, "reviewer")
			name, list, err = s.SkillsBoundary(ctx, tc.id)
			check("skills", name, list, err, "notes")
			restricted, name, tools, mcp, err := s.ToolBoundary(ctx, tc.id)
			if restricted != tc.restricted {
				t.Errorf("restricted=%t, want %t", restricted, tc.restricted)
			}
			check("tools", name, tools, err, "Read")
			check("mcpServers", name, mcp, err, "docs")
		})
	}
}
