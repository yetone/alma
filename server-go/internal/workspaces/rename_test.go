package workspaces

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func TestWorkspaceRenameAPI(t *testing.T) {
	db := turnProjectDB(t)
	if _, err := db.Exec(`INSERT INTO workspaces (
		id, path, name, is_temporary, show_in_list, is_session, is_worktree, auto_worktree,
		pinned_references, project_card, project_config, additional_paths, created_at, updated_at
	) VALUES (
		'ws_1', '/tmp/proj-alpha', 'Alpha', 0, 1, 0, 0, 0,
		'[{"uri":"alma://thread/t1","label":"t1"}]', '{"brief":"Original brief"}',
		'{"defaultModel":"openai:gpt-5"}', '["/tmp/proj-extra"]', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z'
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, workspace_id, metadata, updated_at) VALUES
		('t1', 'First', 'ws_1', '{}', '2026-01-01T00:00:00.000Z'),
		('t2', 'Second', 'ws_1', '{}', '2026-01-01T00:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}

	s := &Service{DB: func() *sql.DB { return db }}
	r := router.New("")
	s.Register(r)

	// Rename trims whitespace and preserves path, additional paths, card/config/pins, and threads.
	renamed := routetest.Obj(t, r, http.MethodPut, "/api/workspaces/ws_1", `{"name":"  Beta Platform  "}`, 200)
	if renamed.Val("id") != "ws_1" || renamed.Val("name") != "Beta Platform" || renamed.Val("path") != "/tmp/proj-alpha" {
		t.Fatalf("unexpected renamed workspace: %s", jsonx.MarshalString(renamed))
	}
	if renamed.Val("additionalPaths") != `["/tmp/proj-extra"]` {
		t.Fatalf("additionalPaths altered: %v", renamed.Val("additionalPaths"))
	}
	if renamed.Val("projectCard") != `{"brief":"Original brief"}` || renamed.Val("projectConfig") != `{"defaultModel":"openai:gpt-5"}` {
		t.Fatalf("card/config altered: card=%v cfg=%v", renamed.Val("projectCard"), renamed.Val("projectConfig"))
	}

	got := routetest.Obj(t, r, http.MethodGet, "/api/workspaces/ws_1", "", 200)
	if got.Val("name") != "Beta Platform" || got.Val("threadCount") != float64(2) {
		t.Fatalf("GET after rename: %s", jsonx.MarshalString(got))
	}

	// Empty, whitespace-only, or non-string names return 400 and leave the name unchanged.
	for _, body := range []string{`{"name":""}`, `{"name":"   "}`, `{"name":null}`} {
		errObj := routetest.Obj(t, r, http.MethodPut, "/api/workspaces/ws_1", body, 400)
		if errObj.Val("error") != "Project name cannot be empty" {
			t.Fatalf("%s: unexpected error %s", body, jsonx.MarshalString(errObj))
		}
	}
	if after := routetest.Obj(t, r, http.MethodGet, "/api/workspaces/ws_1", "", 200); after.Val("name") != "Beta Platform" {
		t.Fatalf("rejected rename mutated name: %s", jsonx.MarshalString(after))
	}

	// Unknown workspace ID returns 404.
	if errObj := routetest.Obj(t, r, http.MethodPut, "/api/workspaces/missing", `{"name":"Ghost"}`, 404); errObj.Val("error") != "Workspace not found" {
		t.Fatalf("missing workspace error: %s", jsonx.MarshalString(errObj))
	}
}

func TestProjectRenameCLIEndToEnd(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	cliPath, err := filepath.Abs(filepath.Join("..", "..", "..", "bin", "alma"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cliPath); err != nil {
		t.Skipf("bin/alma not found: %v", err)
	}

	db := turnProjectDB(t)
	if _, err := db.Exec(`INSERT INTO workspaces (
		id, path, name, is_temporary, show_in_list, is_session, is_worktree, auto_worktree,
		additional_paths, created_at, updated_at
	) VALUES (
		'ws_proj', '/tmp/my-project', 'Original Name', 0, 1, 0, 0, 0,
		'["/tmp/docs"]', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z'
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, workspace_id, metadata, updated_at) VALUES
		('th_in_proj', 'Work', 'ws_proj', '{}', '2026-01-01T00:00:00.000Z'),
		('th_no_proj', 'Loose', NULL, '{}', '2026-01-01T00:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}

	s := &Service{DB: func() *sql.DB { return db }}
	r := router.New("")
	s.Register(r)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet && strings.HasPrefix(req.URL.Path, "/api/threads/") {
			tid := strings.TrimPrefix(req.URL.Path, "/api/threads/")
			var wsID sql.NullString
			if err := db.QueryRow(`SELECT workspace_id FROM chat_threads WHERE id = ?`, tid).Scan(&wsID); err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(404)
				_, _ = w.Write([]byte(`{"error":"Thread not found"}`))
				return
			}
			resp := map[string]any{"id": tid}
			if wsID.Valid {
				resp["workspaceId"] = wsID.String
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		raw, _ := io.ReadAll(req.Body)
		rt := r.Lookup(req)
		if rt == nil {
			http.NotFound(w, req)
			return
		}
		if err := rt.Handler(w, req, raw, false); err != nil {
			http.Error(w, err.Error(), 500)
		}
	}))
	t.Cleanup(srv.Close)

	runCLI := func(extraEnv []string, args ...string) (string, string, error) {
		cmd := exec.Command(node, append([]string{cliPath}, args...)...)
		env := make([]string, 0, len(os.Environ())+len(extraEnv)+1)
		for _, e := range os.Environ() {
			if !strings.HasPrefix(e, "ALMA_THREAD_ID=") && !strings.HasPrefix(e, "ALMA_API_URL=") {
				env = append(env, e)
			}
		}
		env = append(env, "ALMA_API_URL="+srv.URL)
		env = append(env, extraEnv...)
		cmd.Env = env
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		err := cmd.Run()
		return outBuf.String(), errBuf.String(), err
	}

	// Rename by ID with multi-word unquoted name.
	stdout, stderr, err := runCLI(nil, "project", "rename", "ws_proj", "Release", "Dashboard", "v2")
	if err != nil {
		t.Fatalf("alma project rename by id failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, `ws_proj`) || !strings.Contains(stdout, `"Release Dashboard v2"`) {
		t.Fatalf("unexpected stdout: %q", stdout)
	}

	// Rename via "current" using ALMA_THREAD_ID.
	stdout, stderr, err = runCLI([]string{"ALMA_THREAD_ID=th_in_proj"}, "project", "rename", "current", "Current Project Title")
	if err != nil {
		t.Fatalf("alma project rename current failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, `ws_proj`) || !strings.Contains(stdout, `"Current Project Title"`) {
		t.Fatalf("unexpected stdout for current: %q", stdout)
	}

	// Verify DB kept ID, path, additional_paths, and thread linkage intact.
	var gotName, gotPath, gotExtra string
	if err := db.QueryRow(`SELECT name, path, additional_paths FROM workspaces WHERE id = 'ws_proj'`).Scan(&gotName, &gotPath, &gotExtra); err != nil {
		t.Fatal(err)
	}
	if gotName != "Current Project Title" || gotPath != "/tmp/my-project" || gotExtra != `["/tmp/docs"]` {
		t.Fatalf("workspace fields corrupted: name=%q path=%q extra=%q", gotName, gotPath, gotExtra)
	}
	var threadCnt int
	if err := db.QueryRow(`SELECT COUNT(*) FROM chat_threads WHERE workspace_id = 'ws_proj'`).Scan(&threadCnt); err != nil || threadCnt != 1 {
		t.Fatalf("thread linkage broken: count=%d err=%v", threadCnt, err)
	}

	// Reject empty/whitespace names, missing args, missing ALMA_THREAD_ID, uncategorized thread, and 404.
	failCases := []struct {
		name string
		env  []string
		args []string
	}{
		{"missing all args", nil, []string{"project", "rename"}},
		{"missing new name", nil, []string{"project", "rename", "ws_proj"}},
		{"empty name", nil, []string{"project", "rename", "ws_proj", ""}},
		{"whitespace name", nil, []string{"project", "rename", "ws_proj", "   "}},
		{"current without env", nil, []string{"project", "rename", "current", "Nope"}},
		{"current uncategorized thread", []string{"ALMA_THREAD_ID=th_no_proj"}, []string{"project", "rename", "current", "Nope"}},
		{"unknown project id", nil, []string{"project", "rename", "ws_missing", "Nope"}},
	}
	for _, tc := range failCases {
		stdout, stderr, err := runCLI(tc.env, tc.args...)
		if err == nil {
			t.Fatalf("%s: expected failure, got exit 0 (stdout=%q stderr=%q)", tc.name, stdout, stderr)
		}
	}

	// Name remains unchanged after all rejected invocations.
	if err := db.QueryRow(`SELECT name FROM workspaces WHERE id = 'ws_proj'`).Scan(&gotName); err != nil || gotName != "Current Project Title" {
		t.Fatalf("rejected calls mutated name: %q %v", gotName, err)
	}
}
