package server

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/schema"
	"github.com/yetone/alma/server-go/internal/store"
)

func setupPersonalMainProvisionEnv(t *testing.T, mainThreadID string) (*Server, *sql.DB, string, *[]string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("ALMA_USER_DATA_DIR", filepath.Join(dir, "userData"))
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)

	dbPath := filepath.Join(dir, "chat_threads.db")
	if _, err := schema.Migrate(context.Background(), dbPath); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	pdir := filepath.Join(dir, "personal")
	if err := os.MkdirAll(pdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pdir, "state.json"), jsonx.Marshal(map[string]any{
		"settings": map[string]any{"threadId": mainThreadID},
	}), 0o644); err != nil {
		t.Fatal(err)
	}

	userData := filepath.Join(dir, "userData")
	var synced []string
	s := &Server{cfg: Config{DataDir: userData}}
	s.Bridge = &nodebridge.Client{
		Idle:     func() bool { return true },
		IdleSync: func(typ string, _ any) { synced = append(synced, typ) },
	}
	h := &personal.NodeHost{
		DB:   func() *sql.DB { return db },
		Call: func(context.Context, any, bool) (any, error) { return nil, nil },
	}
	s.Personal = &personal.Service{Node: h, Agent: personal.New(pdir, h)}
	return s, db, dir, &synced
}

// GitHub #344: personal.mainThreadId must bind to the stable default workspace
// rather than provisioning a one-off per-chat session folder (Documents/Alma/<date>/<slug>).
func TestIdleProvisionPersonalMainThreadUsesDefaultWorkspace(t *testing.T) {
	s, db, dir, synced := setupPersonalMainProvisionEnv(t, "main-t")
	const at = "2026-12-27T00:00:00.000Z"
	for _, id := range []string{"main-t", "other-t"} {
		if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES (?, 'New Chat', '{}', ?, ?)`, id, at, at); err != nil {
			t.Fatal(err)
		}
	}
	sessionRoot := filepath.Join(dir, "sessions")
	settingsJSON := jsonx.Marshal(map[string]any{"general": map[string]any{"sessionWorkspaceRoot": sessionRoot}})
	if _, err := db.Exec(`INSERT INTO app_settings (id, settings_data, created_at, updated_at) VALUES ('default', ?, ?, ?)`, string(settingsJSON), at, at); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	// Include user text to prove no tool-model slug call is attempted (s.titles is nil).
	frame := []byte(`{"type":"generate_response","data":{"threadId":"main-t","userMessage":{"role":"user","parts":[{"type":"text","text":"Check my local network status"}]}}}`)

	if why := s.idleProvision(ctx, db, "main-t", frame); why != "" {
		t.Fatalf("idleProvision(main-t) = %q, want empty", why)
	}

	var wsID, wsPath, wsName string
	var isSession, isTemp int
	if err := db.QueryRow(`SELECT w.id, w.path, w.name, w.is_session, w.is_temporary FROM chat_threads t JOIN workspaces w ON w.id = t.workspace_id WHERE t.id = 'main-t'`).Scan(&wsID, &wsPath, &wsName, &isSession, &isTemp); err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(dir, "userData", "workspaces", "default")
	if wsPath != wantPath || wsName != "Default" || isSession != 0 || isTemp != 0 {
		t.Fatalf("main-t workspace = (%q, %q, session=%d, temp=%d), want Default at %q", wsName, wsPath, isSession, isTemp, wantPath)
	}
	if _, err := os.Stat(sessionRoot); !os.IsNotExist(err) {
		t.Fatalf("session workspace root %q should not be created for personal.mainThreadId", sessionRoot)
	}
	if got := strings.Join(*synced, ","); got != "thread_workspace_set,workspace_created" {
		t.Fatalf("first provision broadcasts = %q, want thread_workspace_set,workspace_created", got)
	}

	// Re-provisioning when Default already exists only emits thread_workspace_set.
	if _, err := db.Exec(`UPDATE chat_threads SET workspace_id = NULL WHERE id = 'main-t'`); err != nil {
		t.Fatal(err)
	}
	*synced = nil
	if why := s.idleProvision(ctx, db, "main-t", frame); why != "" {
		t.Fatalf("second idleProvision(main-t) = %q", why)
	}
	if got := strings.Join(*synced, ","); got != "thread_workspace_set" {
		t.Fatalf("existing default broadcasts = %q, want thread_workspace_set", got)
	}

	// A normal (non-main) thread still creates a per-chat session workspace.
	*synced = nil
	otherFrame := []byte(`{"type":"generate_response","data":{"threadId":"other-t","userMessage":{"role":"user","parts":[{"type":"file","url":"x"}]}}}`)
	if why := s.idleProvision(ctx, db, "other-t", otherFrame); why != "" {
		t.Fatalf("idleProvision(other-t) = %q", why)
	}
	var otherPath string
	var otherSession int
	if err := db.QueryRow(`SELECT w.path, w.is_session FROM chat_threads t JOIN workspaces w ON w.id = t.workspace_id WHERE t.id = 'other-t'`).Scan(&otherPath, &otherSession); err != nil {
		t.Fatal(err)
	}
	if otherSession != 1 || !strings.HasPrefix(otherPath, sessionRoot) {
		t.Fatalf("other-t workspace = (%q, session=%d), want session workspace under %q", otherPath, otherSession, sessionRoot)
	}
}

func TestIdleProvisionPersonalMainThreadHonorsConfiguredLocalDefault(t *testing.T) {
	s, db, dir, synced := setupPersonalMainProvisionEnv(t, "main-t")
	const at = "2026-12-27T00:00:00.000Z"
	localDir := filepath.Join(dir, "my-default")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('main-t', 'New Chat', '{}', ?, ?)`, at, at); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO workspaces (id, path, name, is_temporary, show_in_list, is_session, created_at, updated_at) VALUES ('ws-local', ?, 'My Default', 0, 1, 0, ?, ?)`, localDir, at, at); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO workspaces (id, path, name, remote_host_id, is_temporary, show_in_list, is_session, created_at, updated_at) VALUES ('ws-remote', '/remote/proj', 'Remote', 'host-1', 0, 1, 0, ?, ?)`, at, at); err != nil {
		t.Fatal(err)
	}
	settingsJSON := jsonx.Marshal(map[string]any{"general": map[string]any{"defaultWorkspaceId": "ws-local"}})
	if _, err := db.Exec(`INSERT INTO app_settings (id, settings_data, created_at, updated_at) VALUES ('default', ?, ?, ?)`, string(settingsJSON), at, at); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	frame := []byte(`{"type":"generate_response","data":{"threadId":"main-t","userMessage":{"role":"user","parts":[{"type":"text","text":"Hello"}]}}}`)
	if why := s.idleProvision(ctx, db, "main-t", frame); why != "" {
		t.Fatalf("idleProvision(local default) = %q", why)
	}
	var gotWS string
	if err := db.QueryRow(`SELECT workspace_id FROM chat_threads WHERE id = 'main-t'`).Scan(&gotWS); err != nil || gotWS != "ws-local" {
		t.Fatalf("workspace_id = %q (%v), want ws-local", gotWS, err)
	}
	if got := strings.Join(*synced, ","); got != "thread_workspace_set" {
		t.Fatalf("broadcasts = %q, want thread_workspace_set", got)
	}

	// A remote defaultWorkspaceId is skipped in favor of the local built-in Default workspace.
	remoteSettings := jsonx.Marshal(map[string]any{"general": map[string]any{"defaultWorkspaceId": "ws-remote"}})
	if _, err := db.Exec(`UPDATE app_settings SET settings_data = ? WHERE id = 'default'`, string(remoteSettings)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE chat_threads SET workspace_id = NULL WHERE id = 'main-t'`); err != nil {
		t.Fatal(err)
	}
	if why := s.idleProvision(ctx, db, "main-t", frame); why != "" {
		t.Fatalf("idleProvision(remote default fallback) = %q", why)
	}
	var fallbackPath string
	if err := db.QueryRow(`SELECT w.path FROM chat_threads t JOIN workspaces w ON w.id = t.workspace_id WHERE t.id = 'main-t'`).Scan(&fallbackPath); err != nil {
		t.Fatal(err)
	}
	wantDefault := filepath.Join(dir, "userData", "workspaces", "default")
	if fallbackPath != wantDefault {
		t.Fatalf("fallback workspace path = %q, want %q", fallbackPath, wantDefault)
	}
}
