package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	_ "github.com/ncruces/go-sqlite3/driver"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/cron"
	"github.com/yetone/alma/server-go/internal/devices"
	"github.com/yetone/alma/server-go/internal/pixauth"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/secrets"
	"github.com/yetone/alma/server-go/internal/wshub"
)

func setupTenantTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "tenant.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	stmts := []string{
		`CREATE TABLE workspaces (
			id TEXT PRIMARY KEY,
			path TEXT NOT NULL,
			name TEXT NOT NULL,
			is_temporary INTEGER NOT NULL DEFAULT 0,
			show_in_list INTEGER NOT NULL DEFAULT 1,
			is_worktree INTEGER NOT NULL DEFAULT 0,
			parent_workspace_id TEXT,
			worktree_branch TEXT,
			is_session INTEGER NOT NULL DEFAULT 0,
			remote_host_id TEXT,
			archived_at TEXT,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE chat_threads (
			id TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			model TEXT,
			is_generating INTEGER DEFAULT 0,
			reasoning_effort TEXT DEFAULT 'medium',
			metadata TEXT DEFAULT '{}',
			workspace_id TEXT,
			artifact_workspace_id TEXT,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE chat_messages (
			id TEXT PRIMARY KEY,
			thread_id TEXT NOT NULL,
			message TEXT NOT NULL,
			timestamp TEXT NOT NULL
		)`,
		`CREATE TABLE thread_trash (
			thread_id TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			workspace_id TEXT,
			artifact_workspace_id TEXT,
			message_count INTEGER NOT NULL DEFAULT 0,
			deleted_at TEXT NOT NULL,
			payload TEXT NOT NULL
		)`,
		`CREATE TABLE thread_labels (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			color TEXT NOT NULL,
			sort_order INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE bots (
			id TEXT PRIMARY KEY,
			slug TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL,
			avatar TEXT,
			color TEXT NOT NULL DEFAULT '#1f1f23',
			description TEXT NOT NULL DEFAULT '',
			category TEXT NOT NULL DEFAULT '',
			is_default INTEGER NOT NULL DEFAULT 0,
			soul_path TEXT NOT NULL,
			dm_thread_id TEXT,
			agent_id TEXT,
			model TEXT,
			reasoning_effort TEXT,
			workspace_id TEXT,
			skill_ids TEXT,
			permissions TEXT,
			daily_budget_usd REAL,
			proactive INTEGER NOT NULL DEFAULT 0,
			routing TEXT,
			channel_config TEXT,
			enabled INTEGER NOT NULL DEFAULT 1,
			sort_order INTEGER,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE bot_rooms (
			thread_id TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			mode TEXT NOT NULL DEFAULT 'group',
			lead_bot_id TEXT REFERENCES bots(id) ON DELETE SET NULL,
			max_consecutive_turns INTEGER NOT NULL DEFAULT 8,
			budget_usd REAL,
			spent_usd REAL NOT NULL DEFAULT 0,
			paused INTEGER NOT NULL DEFAULT 0,
			pause_reason TEXT,
			active_goal_id TEXT,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE bot_room_members (
			room_thread_id TEXT NOT NULL,
			bot_id TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
			role TEXT NOT NULL DEFAULT 'member',
			joined_at TEXT NOT NULL,
			PRIMARY KEY (room_thread_id, bot_id)
		)`,
		`CREATE TABLE bot_group_memberships (
			id TEXT PRIMARY KEY,
			bot_id TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
			target_kind TEXT NOT NULL,
			platform TEXT NOT NULL,
			target_id TEXT NOT NULL,
			target_name TEXT,
			mode TEXT NOT NULL DEFAULT 'on_mention',
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE (bot_id, target_kind, platform, target_id)
		)`,
		`CREATE TABLE secrets (
			name TEXT PRIMARY KEY,
			encrypted_value TEXT NOT NULL,
			note TEXT,
			env INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE memories (
			id TEXT PRIMARY KEY,
			content TEXT NOT NULL,
			metadata TEXT NOT NULL,
			thread_id TEXT,
			message_id TEXT,
			user_id TEXT,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE memory_archive (
			id TEXT PRIMARY KEY,
			user_id TEXT,
			content TEXT NOT NULL,
			metadata TEXT NOT NULL,
			archived_at TEXT NOT NULL,
			archived_by TEXT
		)`,
		`CREATE TABLE usage_records (
			id TEXT PRIMARY KEY,
			message_id TEXT NOT NULL,
			thread_id TEXT NOT NULL,
			model TEXT,
			provider_id TEXT,
			date TEXT NOT NULL,
			input_tokens INTEGER DEFAULT 0,
			output_tokens INTEGER DEFAULT 0,
			total_tokens INTEGER DEFAULT 0,
			timestamp TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
		`CREATE TABLE aux_usage_records (
			id TEXT PRIMARY KEY,
			purpose TEXT NOT NULL,
			model TEXT,
			provider_id TEXT,
			thread_id TEXT,
			date TEXT NOT NULL,
			total_tokens INTEGER DEFAULT 0,
			timestamp TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("exec schema: %v\n%s", err, stmt)
		}
	}
	return db
}

func TestTenantMigrationBackfillAndIsolation(t *testing.T) {
	tmp := t.TempDir()
	wsRoot := filepath.Join(tmp, "bot-workspaces")
	t.Setenv("ALMA_BOT_WORKSPACES_ROOT", wsRoot)
	db := setupTenantTestDB(t)
	ctx := context.Background()

	// Seed pre-multi-tenant legacy rows.
	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO workspaces (id, path, name, created_at, updated_at) VALUES ('ws_legacy', ?, 'Legacy', '2026-01-01', '2026-01-01')`, []any{filepath.Join(wsRoot, "helper")}},
		{`INSERT INTO chat_threads (id, title, workspace_id, created_at, updated_at) VALUES ('th_legacy', 'Pix Main', 'ws_legacy', '2026-01-01', '2026-01-01')`, nil},
		{`INSERT INTO chat_messages (id, thread_id, message, timestamp) VALUES ('msg_legacy', 'th_legacy', '{}', '2026-01-01')`, nil},
		{`INSERT INTO bots (id, slug, name, is_default, soul_path, dm_thread_id, created_at, updated_at) VALUES ('alma', 'alma', 'Pix', 1, '/tmp/soul.md', 'th_legacy', '2026-01-01', '2026-01-01')`, nil},
		{`INSERT INTO bots (id, slug, name, is_default, soul_path, created_at, updated_at) VALUES ('bot_legacy_sub', 'helper', 'Helper', 0, '/tmp/h.md', '2026-01-01', '2026-01-01')`, nil},
		{`INSERT INTO chat_threads (id, title, workspace_id, created_at, updated_at) VALUES ('th_legacy_room', 'Legacy Room', 'ws_legacy', '2026-01-01', '2026-01-01')`, nil},
		{`INSERT INTO bot_rooms (thread_id, title, lead_bot_id, created_at, updated_at) VALUES ('th_legacy_room', 'Legacy Room', 'bot_legacy_sub', '2026-01-01', '2026-01-01')`, nil},
		{`INSERT INTO bot_room_members (room_thread_id, bot_id, role, joined_at) VALUES ('th_legacy_room', 'bot_legacy_sub', 'member', '2026-01-01')`, nil},
		{`INSERT INTO bot_group_memberships (id, bot_id, target_kind, platform, target_id, created_at, updated_at) VALUES ('gm_legacy', 'bot_legacy_sub', 'group', 'feishu', 'grp_1', '2026-01-01', '2026-01-01')`, nil},
		{`INSERT INTO secrets (name, encrypted_value, env, created_at, updated_at) VALUES ('ADMIN_KEY', 'plain:c2VjcmV0', 1, '2026-01-01', '2026-01-01')`, nil},
		{`INSERT INTO memories (id, content, metadata, created_at, updated_at) VALUES ('mem_legacy', 'Admin secret note', '{}', '2026-01-01', '2026-01-01')`, nil},
	} {
		if _, err := db.Exec(stmt.q, stmt.args...); err != nil {
			t.Fatalf("seed %s: %v", stmt.q, err)
		}
	}

	cfgPath := filepath.Join(tmp, "smtp.json")
	rawCfg, _ := json.Marshal(map[string]any{
		"host":          "127.0.0.1",
		"port":          2525,
		"tlsMode":       "none",
		"fromEmail":     "noreply@example.com",
		"fromName":      "Pix",
		"allowedEmails": []string{"admin@example.com", "alice@example.com"},
		"adminEmails":   []string{"admin@example.com"},
	})
	if err := os.WriteFile(cfgPath, rawCfg, 0o600); err != nil {
		t.Fatal(err)
	}

	authSvc := pixauth.NewService(pixauth.Config{
		DB:         func() *sql.DB { return db },
		ConfigPath: cfgPath,
		RequireEnv: true,
		SendFunc:   func(_ context.Context, _ pixauth.SMTPConfig, _, _ string) error { return nil },
	})
	botReg := bots.NewRegistry(func() *sql.DB { return db }, filepath.Join(tmp, "bots-cfg"))
	orch := bots.NewOrchestrator(botReg)
	cronSvc := &cron.Service{DB: func() *sql.DB { return db }}

	srv := &Server{
		db:      db,
		PixAuth: authSvc,
		Bots:    orch,
		Cron:    cronSvc,
	}
	// Ensure EnsureTenantSchema + BackfillLegacyTenantData run cleanly and idempotently.
	if err := EnsureTenantSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	var fkOn int
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fkOn); err != nil || fkOn != 1 {
		t.Fatalf("expected foreign_keys=1 after migration, got %d err=%v", fkOn, err)
	}
	var roomLead, memberBot, groupBot string
	if err := db.QueryRowContext(ctx, `SELECT lead_bot_id FROM bot_rooms WHERE thread_id = 'th_legacy_room'`).Scan(&roomLead); err != nil || roomLead != "bot_legacy_sub" {
		t.Fatalf("expected room lead_bot_id preserved, got %q err=%v", roomLead, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT bot_id FROM bot_room_members WHERE room_thread_id = 'th_legacy_room'`).Scan(&memberBot); err != nil || memberBot != "bot_legacy_sub" {
		t.Fatalf("expected bot_room_members preserved, got %q err=%v", memberBot, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT bot_id FROM bot_group_memberships WHERE id = 'gm_legacy'`).Scan(&groupBot); err != nil || groupBot != "bot_legacy_sub" {
		t.Fatalf("expected bot_group_memberships preserved, got %q err=%v", groupBot, err)
	}
	adminAcc, err := authSvc.EnsureAccountByEmail("admin@example.com")
	if err != nil || !adminAcc.IsAdmin() {
		t.Fatalf("expected admin account, got %+v err=%v", adminAcc, err)
	}
	aliceAcc, err := authSvc.EnsureAccountByEmail("alice@example.com")
	if err != nil || aliceAcc.IsAdmin() {
		t.Fatalf("expected member account alice, got %+v err=%v", aliceAcc, err)
	}
	if err := BackfillLegacyTenantData(ctx, db, adminAcc.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := EnsureTenantSchema(ctx, db); err != nil {
		t.Fatalf("second migration must be idempotent: %v", err)
	}

	adminCtx := pixauth.WithAccount(ctx, adminAcc)
	aliceCtx := pixauth.WithAccount(ctx, aliceAcc)

	// Verify legacy rows belong to admin@example.com.
	adminBots, err := botReg.ListBots(adminCtx, true)
	if err != nil || len(adminBots) != 2 {
		t.Fatalf("expected 2 legacy bots for admin, got %+v err=%v", adminBots, err)
	}

	// Alice gets her own isolated default Pix bot with slug "alma" and distinct ID.
	aliceBots, err := botReg.ListBots(aliceCtx, true)
	if err != nil || len(aliceBots) != 1 {
		t.Fatalf("expected 1 default bot for alice, got %+v err=%v", aliceBots, err)
	}
	if !aliceBots[0].IsDefault || aliceBots[0].ID == bots.DefaultBotID || aliceBots[0].Slug != bots.DefaultBotID {
		t.Fatalf("unexpected alice default bot: %+v", aliceBots[0])
	}
	if aliceBots[0].DmThreadID != nil && *aliceBots[0].DmThreadID == "th_legacy" {
		t.Fatal("alice default bot must not share admin DM thread")
	}

	// Same slug "helper" allowed in separate tenant accounts.
	aliceHelper, err := botReg.CreateBot(aliceCtx, bots.CreateBotInput{Name: "Alice Helper", Slug: "helper"})
	if err != nil || aliceHelper.AccountID != aliceAcc.ID {
		t.Fatalf("alice create same-slug bot failed: %+v err=%v", aliceHelper, err)
	}

	// Secrets isolation: Alice cannot see Admin's ADMIN_KEY and can define her own ADMIN_KEY.
	adminSecrets, err := secrets.ListForAccount(db, adminAcc.ID)
	if err != nil || len(adminSecrets) != 1 {
		t.Fatalf("expected 1 secret for admin, got %v err=%v", adminSecrets, err)
	}
	aliceSecrets, err := secrets.ListForAccount(db, aliceAcc.ID)
	if err != nil || len(aliceSecrets) != 0 {
		t.Fatalf("expected 0 secrets for alice, got %v err=%v", aliceSecrets, err)
	}
	secReg := router.New("")
	secrets.Register(secReg, func() *sql.DB { return db })
	secrets.RegisterKeyedWrites(secReg, func() *sql.DB { return db }, func(context.Context) error { return nil }, func() string { return "" })
	req := httptest.NewRequest(http.MethodPost, "/api/secrets", bytes.NewBufferString(`{"name":"ADMIN_KEY","value":"alice-val"}`)).WithContext(aliceCtx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	rt := secReg.Lookup(req)
	rawBody := []byte(`{"name":"ADMIN_KEY","value":"alice-val"}`)
	if err := rt.Handler(rec, req, rawBody, false); err != nil || rec.Code != 200 {
		t.Fatalf("alice secret write failed: code=%d err=%v body=%s", rec.Code, err, rec.Body.String())
	}
	adminVals, why := secrets.ValuesForAccount(db, nil, adminAcc.ID)
	aliceVals, why2 := secrets.ValuesForAccount(db, nil, aliceAcc.ID)
	if why != "" || why2 != "" || len(adminVals) != 1 || adminVals[0].Value != "secret" || len(aliceVals) != 1 || aliceVals[0].Value != "alice-val" {
		t.Fatalf("secret values leaked: admin=%+v (%s) alice=%+v (%s)", adminVals, why, aliceVals, why2)
	}

	// Central guard checks: cross-tenant by-ID returns 404, plugin member writes 403, host-escape 403, ws path escape 403.
	check := func(acc *pixauth.Account, method, path, body string) int {
		var r *http.Request
		if body != "" {
			r = httptest.NewRequest(method, path, bytes.NewBufferString(body))
			r.Header.Set("Content-Type", "application/json")
		} else {
			r = httptest.NewRequest(method, path, nil)
		}
		r = r.WithContext(pixauth.WithAccount(r.Context(), acc))
		rec := httptest.NewRecorder()
		if srv.checkTenantRequest(rec, r) {
			return rec.Code
		}
		return 200
	}
	cases := []struct {
		name   string
		acc    *pixauth.Account
		method string
		path   string
		body   string
		want   int
	}{
		{"alice reads admin thread", aliceAcc, "GET", "/api/threads/th_legacy", "", 404},
		{"alice reads admin message", aliceAcc, "GET", "/api/messages/msg_legacy/trace", "", 404},
		{"alice reads admin bot", aliceAcc, "GET", "/api/bots/bot_legacy_sub", "", 404},
		{"alice reads admin workspace", aliceAcc, "GET", "/api/workspaces/ws_legacy/files", "", 404},
		{"alice reads admin memory", aliceAcc, "GET", "/api/memories/mem_legacy", "", 404},
		{"alice alias alma allowed", aliceAcc, "GET", "/api/bots/alma", "", 200},
		{"alice reads own bot allowed", aliceAcc, "GET", "/api/bots/" + aliceHelper.ID, "", 200},
		{"alice GET plugins allowed", aliceAcc, "GET", "/api/plugins", "", 200},
		{"alice execute plugin command allowed", aliceAcc, "POST", "/api/plugins/execute-command", "{}", 200},
		{"alice install plugin blocked", aliceAcc, "POST", "/api/plugins", "{}", 403},
		{"alice delete plugin blocked", aliceAcc, "DELETE", "/api/plugins/hello-world", "", 403},
		{"admin install plugin allowed", adminAcc, "POST", "/api/plugins", "{}", 200},
		{"alice host files-abs blocked", aliceAcc, "GET", "/api/files-abs?path=/etc/passwd", "", 403},
		{"alice host data export blocked", aliceAcc, "GET", "/api/data/export", "", 403},
		{"alice mount other tenant workspace blocked", aliceAcc, "POST", "/api/workspaces", `{"path":"` + filepath.Join(wsRoot, "helper") + `"}`, 403},
		{"alice mount own workspace allowed", aliceAcc, "POST", "/api/workspaces", `{"path":"` + filepath.Join(wsRoot, aliceAcc.ID, "myproj") + `"}`, 200},
		{"admin reads own thread allowed", adminAcc, "GET", "/api/threads/th_legacy", "", 200},
	}
	for _, tc := range cases {
		if got := check(tc.acc, tc.method, tc.path, tc.body); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}

	// WebSocket broadcast filter delivers admin thread event ONLY to admin.
	adminReq := httptest.NewRequest("GET", "/ws/threads", nil).WithContext(adminCtx)
	aliceReq := httptest.NewRequest("GET", "/ws/threads", nil).WithContext(aliceCtx)
	adminClient := &wshub.Client{Request: adminReq}
	aliceClient := &wshub.Client{Request: aliceReq}
	frame := []byte(`{"type":"message_added","data":{"threadId":"th_legacy","id":"m1"}}`)
	if !srv.canReceiveThreadWS(adminClient, frame) {
		t.Fatal("expected admin to receive own thread WS frame")
	}
	if srv.canReceiveThreadWS(aliceClient, frame) {
		t.Fatal("alice must NOT receive admin thread WS frame")
	}
	hintFrame := []byte(`{"type":"bots_changed","data":{}}`)
	if !srv.canReceiveThreadWS(aliceClient, hintFrame) {
		t.Fatal("expected refresh-only hint to pass")
	}
	unknownFrame := []byte(`{"type":"custom_secret_event","data":{"payload":"topsecret"}}`)
	if srv.canReceiveThreadWS(aliceClient, unknownFrame) {
		t.Fatal("expected unknown event without owner to be denied by default")
	}

	// Backfill assigns isolated Pix workspace to legacy "alma" bot and its DM thread.
	var almaWsID, dmWsPath string
	if err := db.QueryRow(`SELECT COALESCE(workspace_id, '') FROM bots WHERE id = 'alma'`).Scan(&almaWsID); err != nil || almaWsID == "" {
		t.Fatalf("expected legacy alma bot linked to isolated workspace, got %q err=%v", almaWsID, err)
	}
	if err := db.QueryRow(`SELECT w.path FROM chat_threads t JOIN workspaces w ON w.id = t.workspace_id WHERE t.id = 'th_legacy'`).Scan(&dmWsPath); err != nil || !isWithinBotWorkspacesRoot(wsRoot, dmWsPath) {
		t.Fatalf("expected legacy alma DM thread moved into bot-workspaces, got %q err=%v", dmWsPath, err)
	}
}

func TestTenantLoopbackAndTurnTokenSecurity(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("ALMA_INTERNAL_ADMIN_TOKEN", "internal-admin-xyz")
	db := setupTenantTestDB(t)
	ctx := context.Background()

	cfgPath := filepath.Join(tmp, "smtp.json")
	rawCfg, _ := json.Marshal(map[string]any{
		"host":          "127.0.0.1",
		"port":          2525,
		"tlsMode":       "none",
		"fromEmail":     "noreply@example.com",
		"fromName":      "Pix",
		"allowedEmails": []string{"admin@example.com", "alice@example.com"},
		"adminEmails":   []string{"admin@example.com"},
	})
	if err := os.WriteFile(cfgPath, rawCfg, 0o600); err != nil {
		t.Fatal(err)
	}
	authSvc := pixauth.NewService(pixauth.Config{
		DB:         func() *sql.DB { return db },
		ConfigPath: cfgPath,
		RequireEnv: true,
		SendFunc:   func(_ context.Context, _ pixauth.SMTPConfig, _, _ string) error { return nil },
	})
	if err := EnsureTenantSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	adminAcc, err := authSvc.EnsureAccountByEmail("admin@example.com")
	if err != nil {
		t.Fatal(err)
	}
	aliceAcc, err := authSvc.EnsureAccountByEmail("alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	botReg := bots.NewRegistry(func() *sql.DB { return db }, filepath.Join(tmp, "bots-cfg"))
	orch := bots.NewOrchestrator(botReg)
	devHub := devices.NewHub(devices.Config{
		DB: func() *sql.DB { return db },
		AccountIDFromRequest: func(r *http.Request) string {
			if acc := pixauth.AccountFromContext(r.Context()); acc != nil {
				return acc.ID
			}
			return ""
		},
	})
	srv := &Server{
		db:       db,
		Secret:   "bridge-secret-abc",
		Registry: router.New(""),
		PixAuth:  authSvc,
		Bots:     orch,
		Devices:  devHub,
	}
	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO chat_threads (id, account_id, title, created_at, updated_at) VALUES ('th_admin', ?, 'Admin', '2026-01-01', '2026-01-01')`, []any{adminAcc.ID}},
		{`INSERT INTO bots (id, account_id, slug, name, is_default, soul_path, dm_thread_id, created_at, updated_at) VALUES ('bot_admin', ?, 'adminbot', 'AdminBot', 0, '/tmp/a.md', 'th_admin', '2026-01-01', '2026-01-01')`, []any{adminAcc.ID}},
		{`INSERT INTO secrets (account_id, name, encrypted_value, note, env, created_at, updated_at) VALUES (?, 'ADMIN_SECRET', 'plain:MQ==', 'admin only', 1, '2026-01-01', '2026-01-01')`, []any{adminAcc.ID}},
		{`INSERT INTO secrets (account_id, name, encrypted_value, note, env, created_at, updated_at) VALUES (?, 'ALICE_SECRET', 'plain:Mg==', 'alice only', 1, '2026-01-01', '2026-01-01')`, []any{aliceAcc.ID}},
	} {
		if _, err := db.Exec(stmt.q, stmt.args...); err != nil {
			t.Fatal(err)
		}
	}
	// Seed one device per account.
	_, _ = devHub.ListDevices()
	if _, err := db.Exec(`INSERT INTO pix_devices (id, account_id, name, hostname, platform, arch, app_version, exec_policy, last_seen_at, created_at, updated_at) VALUES ('dev_admin', ?, 'AdminMac', 'admin.local', 'darwin', 'arm64', '0.4.3203', 'always', 1, 1, 1)`, adminAcc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO pix_devices (id, account_id, name, hostname, platform, arch, app_version, exec_policy, last_seen_at, created_at, updated_at) VALUES ('dev_alice', ?, 'AliceMac', 'alice.local', 'darwin', 'arm64', '0.4.3203', 'ask', 1, 1, 1)`, aliceAcc.ID); err != nil {
		t.Fatal(err)
	}

	// 1. Unauthenticated loopback protected APIs must be blocked.
	for _, path := range []string{"/api/bots", "/api/devices", "/api/devices/exec", "/api/secrets", "/api/vnc/status", "/api/threads"} {
		r := httptest.NewRequest("GET", path, nil)
		if !srv.shouldBlockUnauthenticatedLoopback(r) {
			t.Errorf("expected loopback %s blocked when login required", path)
		}
	}
	// 2. Public paths stay open.
	for _, path := range []string{"/api/health", "/api/auth/config", "/api/pix-updates/pix-mac.yml"} {
		r := httptest.NewRequest("GET", path, nil)
		if srv.shouldBlockUnauthenticatedLoopback(r) {
			t.Errorf("expected public path %s allowed", path)
		}
	}
	// 3. Trusted internal headers bypass loopback block.
	for _, hdr := range [][2]string{{"X-Alma-Bridge-Secret", "bridge-secret-abc"}, {"X-Pix-Internal-Admin", "internal-admin-xyz"}} {
		r := httptest.NewRequest("GET", "/api/bots", nil)
		r.Header.Set(hdr[0], hdr[1])
		if srv.shouldBlockUnauthenticatedLoopback(r) {
			t.Errorf("expected trusted header %s allowed", hdr[0])
		}
	}
	// 4. Alice's turn token authenticates as member scoped to Alice.
	aliceTok := orch.Tokens.Issue(bots.TurnTokenIdentity{BotID: "pix_alice", ThreadID: "th_alice", AccountID: aliceAcc.ID})
	reqAlice := httptest.NewRequest("GET", "/api/bots", nil)
	reqAlice.Header.Set("X-Alma-Turn-Token", aliceTok)
	acc, ok := srv.authenticateTurnToken(reqAlice)
	if !ok || acc == nil || acc.ID != aliceAcc.ID || acc.IsAdmin() {
		t.Fatalf("expected non-admin alice turn token auth, got ok=%v acc=%+v", ok, acc)
	}
	checkTok := func(method, path string) int {
		r := httptest.NewRequest(method, path, nil).WithContext(pixauth.WithAccount(ctx, acc))
		rec := httptest.NewRecorder()
		if srv.checkTenantRequest(rec, r) {
			return rec.Code
		}
		return 200
	}
	if got := checkTok("GET", "/api/threads/th_admin"); got != 404 {
		t.Fatalf("alice token read admin thread: got %d, want 404", got)
	}
	if got := checkTok("GET", "/api/bots/bot_admin"); got != 404 {
		t.Fatalf("alice token read admin bot: got %d, want 404", got)
	}
	if got := checkTok("POST", "/api/plugins"); got != 403 {
		t.Fatalf("alice token install plugin: got %d, want 403", got)
	}
	// 5. Vault prompt & devices prompt are strictly scoped to Alice.
	vaultBlock := srv.vaultMetadataPromptBlockForAccount(ctx, aliceAcc.ID)
	if !bytes.Contains([]byte(vaultBlock), []byte("ALICE_SECRET")) || bytes.Contains([]byte(vaultBlock), []byte("ADMIN_SECRET")) {
		t.Fatalf("unexpected alice vault prompt block: %q", vaultBlock)
	}
	aliceBot, err := botReg.EnsureDefaultBot(pixauth.WithAccount(ctx, aliceAcc), "")
	if err != nil {
		t.Fatal(err)
	}
	_, _, extraPrompt := srv.threadBotPrompt(pixauth.WithAccount(ctx, aliceAcc), *func() *string { s := "th_alice_dummy"; return &s }())
	_ = aliceBot
	if bytes.Contains([]byte(extraPrompt), []byte("AdminMac")) || bytes.Contains([]byte(extraPrompt), []byte("ADMIN_SECRET")) {
		t.Fatalf("alice bot prompt leaked admin data: %q", extraPrompt)
	}
	if aliceDevs, _ := devHub.ListDevicesForAccount(aliceAcc.ID); len(aliceDevs) != 1 || aliceDevs[0].ID != "dev_alice" {
		t.Fatalf("expected only dev_alice for alice, got %+v", aliceDevs)
	}
}
