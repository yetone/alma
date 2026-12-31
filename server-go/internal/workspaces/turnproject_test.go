package workspaces

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/agentprofile"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func turnProjectDB(t *testing.T) *sql.DB {
	cols := make([]string, len(columns))
	for i, c := range columns {
		cols[i] = `"` + c.col + `"`
	}
	return routetest.DB(t, `CREATE TABLE workspaces (`+strings.Join(cols, ", ")+`);
CREATE TABLE chat_threads (id TEXT PRIMARY KEY, title TEXT, workspace_id TEXT, metadata TEXT, updated_at TEXT)`)
}

func addWS(t *testing.T, db *sql.DB, id, name, path string, temp int, card, cfg any) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO workspaces (id, path, name, is_temporary, show_in_list, is_session, is_worktree, auto_worktree, project_card, project_config, created_at, updated_at)
VALUES (?, ?, ?, ?, 1, 0, 0, 0, ?, ?, 'c', 'u')`, id, path, name, temp, card, cfg); err != nil {
		t.Fatal(err)
	}
}

const tpUpdates = "Card updates: the confirmed card is the user's. To suggest changes run `alma project card propose %ID% --focus \"...\" [--brief \"...\"] [--resume alma://kind/id \"<title>\" ...] --reason \"...\"` — it becomes a pending proposal the user confirms in the project card UI. Never present a proposal as applied."

func TestTurnProjectRender(t *testing.T) {
	db := turnProjectDB(t)
	ctx := context.Background()
	addWS(t, db, "w1", "Alma", "/p/alma", 0,
		`{"brief":" The app ","focus":"Go port","resume":[{"uri":"alma://thread/t9","label":"Plan","note":"start here"},{"uri":"alma://thread/t8","label":" "},{"uri":"bad"}],"proposal":{"focus":"next"}}`,
		`{"preferredAgents":["codex"," ",3,"claude"],"preferredSkills":["pdf"],"restricted":{"tools":["Bash","Read"],"skills":["pdf"]},"completionTemplates":[{"name":"ship","condition":"released"},{"name":"x"}]}`)
	addWS(t, db, "w2", "", "/p/two", 0, nil, `{}`)
	addWS(t, db, "w3", "Temp", "/p/t", 1, `{"brief":"b"}`, nil)
	addWS(t, db, "w4", "Bare", "/p/b", 0, `not json`, ``)
	addWS(t, db, "w5", "Null", "/p/n", 0, `null`, `null`)
	db.Exec(`INSERT INTO chat_threads (id, workspace_id) VALUES ('t1','w1'), ('t2','w2'), ('t3','w3'), ('t4','w4'), ('t5','w5'), ('t6',NULL), ('t7','gone')`)

	got, err := RenderProjectContext(ctx, db, "t1", false)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		`<project_card project="Alma" uri="alma://project/w1">`,
		"What this project is: The app",
		"Current focus: Go port",
		"Resume from:",
		"- Plan → alma://thread/t9 (start here)",
		"- alma://thread/t8 → alma://thread/t8",
		`Resident collaborators (delegation PREFERENCE, not a mandate): "codex", "claude". When this turn needs delegation and the user has not named an agent, prefer these (Task agent_id). A user-named agent this turn always wins; simple questions need no delegation at all.`,
		"Preferred skills here: pdf.",
		"PROJECT BOUNDARY (enforced): only the following are available in this project — tools: Bash, Read; skills: pdf. Subagents inherit this boundary. If the work genuinely needs more, say so and ask the user to adjust the project settings; do not try to route around it.",
		`Saved completion templates (enable one on request, never automatically): "ship".`,
		strings.ReplaceAll(tpUpdates, "%ID%", "w1"),
		"(A card update proposal is already pending the user's confirmation — do not stack another unless something material changed.)",
		"</project_card>",
	}, "\n")
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	// A config alone ({}), named by its path.
	got, _ = RenderProjectContext(ctx, db, "t2", false)
	if got != `<project_card project="/p/two" uri="alma://project/w2">`+"\n"+strings.ReplaceAll(tpUpdates, "%ID%", "w2")+"\n</project_card>" {
		t.Fatalf("config only: %q", got)
	}
	for _, id := range []string{"t3", "t4", "t5", "t6", "t7", "nope"} {
		if got, err := RenderProjectContext(ctx, db, id, false); err != nil || got != "" {
			t.Errorf("%s: %q %v", id, got, err)
		}
	}

	// What Node reads differently is Node's.
	addWS(t, db, "w8", "S", "/p/s", 0, `{"brief":"\ud800"}`, nil)
	db.Exec(`INSERT INTO chat_threads (id, workspace_id) VALUES ('t8','w8')`)
	if _, err := RenderProjectContext(ctx, db, "t8", false); err == nil {
		t.Fatal("lone surrogate rendered in Go")
	}

	// Isolated blind-review threads suppress project card injection even when attached to a workspace.
	if _, err := db.Exec(`INSERT INTO chat_threads (id, workspace_id, metadata) VALUES ('t_iso', 'w1', '{"isolated":true}')`); err != nil {
		t.Fatal(err)
	}
	if isoGot, err := RenderProjectContext(ctx, db, "t_iso", false); err != nil || isoGot != "" {
		t.Fatalf("isolated thread should suppress project context, got %q (err=%v)", isoGot, err)
	}
}

func TestTurnProjectBridge(t *testing.T) {
	db := turnProjectDB(t)
	addWS(t, db, "w1", "Alma", "/p", 0, `{"focus":"f"}`, nil)
	db.Exec(`INSERT INTO chat_threads (id, workspace_id) VALUES ('t1','w1')`)
	s := &Service{DB: func() *sql.DB { return db }}
	w := httptest.NewRecorder()
	s.ServeTurnProject(w, httptest.NewRequest(http.MethodPost, TurnProjectPath, strings.NewReader(`{"threadId":"t1"}`)))
	if !strings.HasPrefix(w.Body.String(), `{"result":"<project_card project=\"Alma\" uri=\"alma://project/w1\">\nCurrent focus: f\n`) {
		t.Fatal(w.Body.String())
	}
	s.DB = func() *sql.DB { return nil }
	w = httptest.NewRecorder()
	s.ServeTurnProject(w, httptest.NewRequest(http.MethodPost, TurnProjectPath, strings.NewReader(`{"threadId":"t1"}`)))
	if strings.TrimSpace(w.Body.String()) != `{"fallback":"turnproject: node"}` {
		t.Fatal(w.Body.String())
	}
	t.Setenv("ALMA_NODE_TURN_PROJECT", "")
	if got := TurnProjectChildEnv([]string{"A=1", TurnProjectEnv + "=old"}, "u"); strings.Join(got, " ") != "A=1 "+TurnProjectEnv+"=u" {
		t.Fatalf("%v", got)
	}
	t.Setenv("ALMA_NODE_TURN_PROJECT", "1")
	if got := TurnProjectChildEnv([]string{TurnProjectEnv + "=old"}, "u"); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestTurnProjectThinContext(t *testing.T) {
	db := turnProjectDB(t)
	ctx := context.Background()
	addWS(t, db, "w1", "SecretProject", "/abs/secret/repo/path", 0,
		`{"brief":"Ship DSH optimization","focus":"Keep thin prompts clean","resume":[{"uri":"alma://thread/t9","label":"Old Plan","note":"resume note"}],"proposal":{"focus":"pending"}}`,
		`{"preferredAgents":["codex-collab","claude-collab"],"preferredSkills":["secret-skill-alpha"],"restricted":{"tools":["Bash","Read"],"models":["example-1m/test-model"]},"completionTemplates":[{"name":"ship-tpl","condition":"released"}]}`)
	addWS(t, db, "w_long", "LongProject", "/abs/long/repo", 0,
		`{"brief":"`+strings.Repeat("g", 5000)+`","focus":"Keep boundary intact"}`,
		`{"restricted":{"tools":["Read"]}}`)
	addWS(t, db, "w_temp", "TempProject", "/abs/temp/repo", 1,
		`{"brief":"Temp brief","focus":"Temp focus"}`,
		`{"restricted":{"tools":["Read"]}}`)
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, workspace_id, metadata) VALUES
		('t1', 'DSH Task', 'w1', NULL),
		('t_long', 'Long Task', 'w_long', NULL),
		('t_iso', 'Isolated Task', 'w1', '{"isolated":true}'),
		('t_temp', 'Temp Task', 'w_temp', NULL),
		('t_none', 'No Workspace', NULL, NULL)`); err != nil {
		t.Fatal(err)
	}

	got, err := RenderThinProjectContext(ctx, db, "t1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"What this project is: Ship DSH optimization",
		"Current focus: Keep thin prompts clean",
		"PROJECT BOUNDARY (enforced): only the following are available in this project — tools: Bash, Read; models: example-1m/test-model.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	for _, forbid := range []string{
		"<project_card", "Card updates:", "alma://project/", "/abs/secret/repo/path",
		"SecretProject", "codex-collab", "claude-collab", "Resident collaborators",
		"secret-skill-alpha", "Preferred skills", "Resume from:", "alma://thread/t9",
		"Old Plan", "ship-tpl", "completion templates", "proposal",
	} {
		if strings.Contains(got, forbid) {
			t.Fatalf("thin project context leaked forbidden %q:\n%s", forbid, got)
		}
	}

	// Long goal must be capped while keeping the enforced boundary intact.
	longGot, err := RenderThinProjectContext(ctx, db, "t_long")
	if err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(longGot)); n > 4000 {
		t.Fatalf("long thin project context exceeded 4000 runes: %d", n)
	}
	if !strings.Contains(longGot, "PROJECT BOUNDARY (enforced): only the following are available in this project — tools: Read.") {
		t.Fatalf("long thin project context dropped boundary:\n%s", longGot)
	}

	// Isolated thread, temporary project, and workspace-less thread return empty.
	for _, id := range []string{"t_iso", "t_temp", "t_none", "missing"} {
		empty, err := RenderThinProjectContext(ctx, db, id)
		if err != nil || empty != "" {
			t.Fatalf("thread %s: expected empty thin context, got %q (err=%v)", id, empty, err)
		}
	}

	// End-to-end with agentprofile.ThinSystemPrompt: normal thread keeps title/goal/boundary,
	// isolated thread emits no <project_context>.
	thinPrompt := agentprofile.ThinSystemPrompt(agentprofile.Dsh, "DSH Task", got)
	if !strings.Contains(thinPrompt, `Alma thread "DSH Task".`) ||
		!strings.Contains(thinPrompt, "What this project is: Ship DSH optimization") ||
		!strings.Contains(thinPrompt, "PROJECT BOUNDARY (enforced):") {
		t.Fatalf("unexpected ThinSystemPrompt:\n%s", thinPrompt)
	}
	isoCtx, _ := RenderThinProjectContext(ctx, db, "t_iso")
	isoPrompt := agentprofile.ThinSystemPrompt(agentprofile.Dsh, "Isolated Task", isoCtx)
	if strings.Contains(isoPrompt, "<project_context>") || strings.Contains(isoPrompt, "Ship DSH optimization") {
		t.Fatalf("isolated ThinSystemPrompt leaked project context:\n%s", isoPrompt)
	}
}
