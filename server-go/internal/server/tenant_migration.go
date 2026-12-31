package server

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/yetone/alma/server-go/internal/cron"
	"github.com/yetone/alma/server-go/internal/dbrow"
)

func sqliteTableExists(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, table string) (bool, error) {
	var name string
	err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func sqliteHasColumn(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, table, col string) (bool, error) {
	var cnt int
	err := db.QueryRowContext(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM pragma_table_info('%s') WHERE name = ?`, table), col).Scan(&cnt)
	return cnt > 0, err
}

// EnsureTenantSchema idempotently adds account_id columns/indexes and relaxes
// single-tenant unique/primary keys on bots and secrets so multiple accounts
// can coexist in one SQLite database.
func EnsureTenantSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return nil
	}
	addColTables := []string{
		"chat_threads",
		"workspaces",
		"bot_rooms",
		"thread_trash",
		"thread_labels",
		"usage_records",
		"aux_usage_records",
	}
	for _, table := range addColTables {
		exists, err := sqliteTableExists(ctx, db, table)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		has, err := sqliteHasColumn(ctx, db, table, "account_id")
		if err != nil {
			return err
		}
		if !has {
			if _, err := db.ExecContext(ctx, fmt.Sprintf(`ALTER TABLE "%s" ADD COLUMN account_id TEXT NOT NULL DEFAULT ''`, table)); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
				return fmt.Errorf("add account_id to %s: %w", table, err)
			}
		}
		_, _ = db.ExecContext(ctx, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%s_account ON "%s"(account_id)`, table, table))
	}

	if err := migrateBotsTableForMultiTenancy(ctx, db); err != nil {
		return err
	}
	if err := migrateSecretsTableForMultiTenancy(ctx, db); err != nil {
		return err
	}
	return nil
}

func migrateBotsTableForMultiTenancy(ctx context.Context, db *sql.DB) error {
	exists, err := sqliteTableExists(ctx, db, "bots")
	if err != nil || !exists {
		return err
	}
	hasAccount, err := sqliteHasColumn(ctx, db, "bots", "account_id")
	if err != nil {
		return err
	}
	var createSQL string
	_ = db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'bots'`).Scan(&createSQL)
	lowerSQL := strings.ToLower(createSQL)
	hasCompositeUnique := strings.Contains(lowerSQL, "unique (account_id, slug)") || strings.Contains(lowerSQL, "unique(account_id, slug)")
	if hasAccount && hasCompositeUnique {
		_, _ = db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_bots_account ON bots(account_id)`)
		return nil
	}

	hasSort, _ := sqliteHasColumn(ctx, db, "bots", "sort_order")
	hasAgent, _ := sqliteHasColumn(ctx, db, "bots", "agent_id")
	hasCategory, _ := sqliteHasColumn(ctx, db, "bots", "category")

	accountExpr := "''"
	if hasAccount {
		accountExpr = "COALESCE(account_id, '')"
	}
	sortExpr := "NULL"
	if hasSort {
		sortExpr = "sort_order"
	}
	agentExpr := "NULL"
	if hasAgent {
		agentExpr = "agent_id"
	}
	categoryExpr := "''"
	if hasCategory {
		categoryExpr = "COALESCE(category, '')"
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Keep child rows referencing bots(id) in temp tables so the rebuild runs
	// atomically with foreign key enforcement active.
	hasRooms, err := sqliteTableExists(ctx, tx, "bot_rooms")
	if err != nil {
		return err
	}
	hasRoomMembers, err := sqliteTableExists(ctx, tx, "bot_room_members")
	if err != nil {
		return err
	}
	hasGroupMembers, err := sqliteTableExists(ctx, tx, "bot_group_memberships")
	if err != nil {
		return err
	}
	var prep []string
	if hasRooms {
		prep = append(prep,
			`DROP TABLE IF EXISTS temp._mt_bot_room_leads`,
			`CREATE TEMP TABLE _mt_bot_room_leads AS SELECT thread_id, lead_bot_id FROM bot_rooms WHERE lead_bot_id IS NOT NULL`,
			`UPDATE bot_rooms SET lead_bot_id = NULL WHERE lead_bot_id IS NOT NULL`,
		)
	}
	if hasRoomMembers {
		prep = append(prep,
			`DROP TABLE IF EXISTS temp._mt_bot_room_members`,
			`CREATE TEMP TABLE _mt_bot_room_members AS SELECT * FROM bot_room_members`,
			`DELETE FROM bot_room_members`,
		)
	}
	if hasGroupMembers {
		prep = append(prep,
			`DROP TABLE IF EXISTS temp._mt_bot_group_memberships`,
			`CREATE TEMP TABLE _mt_bot_group_memberships AS SELECT * FROM bot_group_memberships`,
			`DELETE FROM bot_group_memberships`,
		)
	}
	for _, stmt := range prep {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("prepare bots migration: %w", err)
		}
	}

	stmts := []string{
		`DROP TABLE IF EXISTS bots_mt_new`,
		`CREATE TABLE bots_mt_new (
			id TEXT PRIMARY KEY,
			account_id TEXT NOT NULL DEFAULT '',
			slug TEXT NOT NULL,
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
			workspace_id TEXT REFERENCES workspaces(id) ON DELETE SET NULL,
			skill_ids TEXT,
			permissions TEXT,
			daily_budget_usd REAL,
			proactive INTEGER NOT NULL DEFAULT 0,
			routing TEXT,
			channel_config TEXT,
			enabled INTEGER NOT NULL DEFAULT 1,
			sort_order INTEGER,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE (account_id, slug)
		)`,
		fmt.Sprintf(`INSERT INTO bots_mt_new (
			id, account_id, slug, name, avatar, color, description, category, is_default, soul_path,
			dm_thread_id, agent_id, model, reasoning_effort, workspace_id, skill_ids, permissions,
			daily_budget_usd, proactive, routing, channel_config, enabled, sort_order, created_at, updated_at
		) SELECT
			id, %s, slug, name, avatar, color, description, %s, is_default, soul_path,
			dm_thread_id, %s, model, reasoning_effort, workspace_id, skill_ids, permissions,
			daily_budget_usd, proactive, routing, channel_config, enabled, %s, created_at, updated_at
		FROM bots`, accountExpr, categoryExpr, agentExpr, sortExpr),
		`DROP TABLE bots`,
		`ALTER TABLE bots_mt_new RENAME TO bots`,
		`CREATE INDEX IF NOT EXISTS idx_bots_slug ON bots(slug)`,
		`CREATE INDEX IF NOT EXISTS idx_bots_dm_thread ON bots(dm_thread_id)`,
		`CREATE INDEX IF NOT EXISTS idx_bots_account ON bots(account_id)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate bots table: %w", err)
		}
	}

	var restore []string
	if hasRooms {
		restore = append(restore,
			`UPDATE bot_rooms SET lead_bot_id = (SELECT lead_bot_id FROM temp._mt_bot_room_leads WHERE temp._mt_bot_room_leads.thread_id = bot_rooms.thread_id) WHERE thread_id IN (SELECT thread_id FROM temp._mt_bot_room_leads)`,
			`DROP TABLE IF EXISTS temp._mt_bot_room_leads`,
		)
	}
	if hasRoomMembers {
		restore = append(restore,
			`INSERT INTO bot_room_members SELECT * FROM temp._mt_bot_room_members`,
			`DROP TABLE IF EXISTS temp._mt_bot_room_members`,
		)
	}
	if hasGroupMembers {
		restore = append(restore,
			`INSERT INTO bot_group_memberships SELECT * FROM temp._mt_bot_group_memberships`,
			`DROP TABLE IF EXISTS temp._mt_bot_group_memberships`,
		)
	}
	for _, stmt := range restore {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("restore bots references: %w", err)
		}
	}
	return tx.Commit()
}

func migrateSecretsTableForMultiTenancy(ctx context.Context, db *sql.DB) error {
	exists, err := sqliteTableExists(ctx, db, "secrets")
	if err != nil || !exists {
		return err
	}
	hasAccount, err := sqliteHasColumn(ctx, db, "secrets", "account_id")
	if err != nil {
		return err
	}
	if hasAccount {
		_, _ = db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_secrets_account ON secrets(account_id)`)
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`DROP TABLE IF EXISTS secrets_mt_new`,
		`CREATE TABLE secrets_mt_new (
			account_id TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL,
			encrypted_value TEXT NOT NULL,
			note TEXT,
			env INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY (account_id, name)
		)`,
		`INSERT INTO secrets_mt_new (account_id, name, encrypted_value, note, env, created_at, updated_at)
		 SELECT '', name, encrypted_value, note, env, created_at, updated_at FROM secrets`,
		`DROP TABLE secrets`,
		`ALTER TABLE secrets_mt_new RENAME TO secrets`,
		`CREATE INDEX IF NOT EXISTS idx_secrets_account ON secrets(account_id)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate secrets table: %w", err)
		}
	}
	return tx.Commit()
}

// BackfillLegacyTenantData assigns all pre-multi-tenant rows (account_id = ''
// or memories.user_id IS NULL / '') to adminAccountID idempotently.
func BackfillLegacyTenantData(ctx context.Context, db *sql.DB, adminAccountID string, cronSvc *cron.Service) error {
	if db == nil || strings.TrimSpace(adminAccountID) == "" {
		return nil
	}
	accountTables := []string{
		"bots",
		"bot_rooms",
		"chat_threads",
		"workspaces",
		"thread_trash",
		"thread_labels",
		"secrets",
		"usage_records",
		"aux_usage_records",
		"pix_devices",
		"pix_device_exec_log",
	}
	for _, table := range accountTables {
		exists, err := sqliteTableExists(ctx, db, table)
		if err != nil || !exists {
			continue
		}
		has, err := sqliteHasColumn(ctx, db, table, "account_id")
		if err != nil || !has {
			continue
		}
		if _, err := db.ExecContext(ctx, fmt.Sprintf(`UPDATE "%s" SET account_id = ? WHERE account_id = '' OR account_id IS NULL`, table), adminAccountID); err != nil {
			return fmt.Errorf("backfill %s: %w", table, err)
		}
	}
	for _, table := range []string{"memories", "memory_archive"} {
		exists, err := sqliteTableExists(ctx, db, table)
		if err != nil || !exists {
			continue
		}
		has, err := sqliteHasColumn(ctx, db, table, "user_id")
		if err != nil || !has {
			continue
		}
		if _, err := db.ExecContext(ctx, fmt.Sprintf(`UPDATE "%s" SET user_id = ? WHERE user_id IS NULL OR user_id = ''`, table), adminAccountID); err != nil {
			return fmt.Errorf("backfill %s: %w", table, err)
		}
	}
	if cronSvc != nil {
		cronSvc.BackfillAccountID(adminAccountID)
	}
	if err := ensureLegacyMainBotWorkspace(ctx, db, adminAccountID); err != nil {
		return err
	}
	return nil
}

func ensureLegacyMainBotWorkspace(ctx context.Context, db *sql.DB, adminAccountID string) error {
	root := botWorkspacesRoot()
	if root == "" || adminAccountID == "" {
		return nil
	}
	hasBots, err := sqliteTableExists(ctx, db, "bots")
	if err != nil || !hasBots {
		return err
	}
	var wsID, dmThreadID sql.NullString
	err = db.QueryRowContext(ctx, `SELECT workspace_id, dm_thread_id FROM bots WHERE id = 'alma' LIMIT 1`).Scan(&wsID, &dmThreadID)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	assignedWS := ""
	if wsID.Valid && wsID.String != "" {
		assignedWS = wsID.String
	} else {
		dir := filepath.Join(root, sanitizeBotWorkspaceSlug(adminAccountID), "pix")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		err = db.QueryRowContext(ctx, `SELECT id FROM workspaces WHERE path = ? AND archived_at IS NULL LIMIT 1`, dir).Scan(&assignedWS)
		if err == sql.ErrNoRows {
			assignedWS = dbrow.NewID()
			now := dbrow.Now()
			if _, err := db.ExecContext(ctx, `
				INSERT INTO "workspaces" ("id", "account_id", "path", "name", "remote_host_id", "is_temporary", "show_in_list", "is_session", "is_worktree", "created_at", "updated_at")
				VALUES (?, ?, ?, 'Pix', NULL, 0, 0, 0, 0, ?, ?)`,
				assignedWS, adminAccountID, dir, now, now); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		_, _ = db.ExecContext(ctx, `UPDATE bots SET workspace_id = ? WHERE id = 'alma'`, assignedWS)
	}
	if assignedWS != "" && dmThreadID.Valid && dmThreadID.String != "" {
		var curPath sql.NullString
		_ = db.QueryRowContext(ctx, `
			SELECT w.path FROM chat_threads t
			LEFT JOIN workspaces w ON w.id = t.workspace_id
			WHERE t.id = ? LIMIT 1`, dmThreadID.String).Scan(&curPath)
		if !curPath.Valid || !isWithinBotWorkspacesRoot(root, filepath.Clean(curPath.String)) {
			_, _ = db.ExecContext(ctx, `UPDATE chat_threads SET workspace_id = ? WHERE id = ?`, assignedWS, dmThreadID.String)
		}
	}
	return nil
}

func (s *Server) initMultiTenancy(ctx context.Context) {
	s.openDB()
	db := s.DB()
	if db == nil {
		return
	}
	if err := EnsureTenantSchema(ctx, db); err != nil {
		log.Printf("[tenant] schema migration error: %v", err)
		return
	}
	if s.PixAuth == nil {
		return
	}
	adminEmail := s.PixAuth.PrimaryAdminEmail()
	if adminEmail == "" {
		return
	}
	acc, err := s.PixAuth.EnsureAccountByEmail(adminEmail)
	if err != nil || acc == nil {
		log.Printf("[tenant] ensure primary admin account (%s): %v", adminEmail, err)
		return
	}
	if err := BackfillLegacyTenantData(ctx, db, acc.ID, s.Cron); err != nil {
		log.Printf("[tenant] legacy backfill error: %v", err)
		return
	}
	if s.VNCPool != nil {
		s.VNCPool.SetPrimaryAdminAccountID(acc.ID)
	}
	log.Printf("[tenant] multi-tenant schema ready; legacy data owned by %s (%s)", acc.Email, acc.ID)
}
