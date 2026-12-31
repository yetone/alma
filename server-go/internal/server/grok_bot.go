package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/dbrow"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/pixauth"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

var botWorkspaceSlugRE = regexp.MustCompile(`[^a-z0-9_-]+`)

func grokBotModeEnabled() bool {
	return os.Getenv("ALMA_GROK_BOT_MODE") == "1"
}

func botWorkspacesRoot() string {
	raw := strings.TrimSpace(os.Getenv("ALMA_BOT_WORKSPACES_ROOT"))
	if raw == "" {
		return ""
	}
	return filepath.Clean(raw)
}

func sanitizeBotWorkspaceSlug(slug string) string {
	s := strings.ToLower(strings.TrimSpace(slug))
	s = botWorkspaceSlugRE.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-_")
	if s == "" || s == "." || s == ".." || strings.HasPrefix(s, ".") {
		return "bot-" + dbrow.NewID()
	}
	if len(s) > 64 {
		s = strings.TrimRight(s[:64], "-_")
		if s == "" {
			return "bot-" + dbrow.NewID()
		}
	}
	return s
}

func optStrPtr(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

func (s *Server) botWorkspacePathIfIsolated(ctx context.Context, bot *bots.BotProfile) string {
	root := botWorkspacesRoot()
	if root == "" || bot == nil || bot.WorkspaceID == nil || *bot.WorkspaceID == "" {
		return ""
	}
	db := s.DB()
	if db == nil {
		return ""
	}
	var wsPath sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT "path" FROM "workspaces" WHERE "id" = ?`, *bot.WorkspaceID).Scan(&wsPath); err != nil || !wsPath.Valid {
		return ""
	}
	clean := filepath.Clean(wsPath.String)
	if isWithinBotWorkspacesRoot(root, clean) {
		return clean
	}
	return ""
}

func (s *Server) ensureBotWorkspace(ctx context.Context, accountID, slug, displayName string) (wsID, dir string, created *jsonx.Object, err error) {
	root := botWorkspacesRoot()
	if root == "" {
		return "", "", nil, nil
	}
	s.openDB()
	db := s.DB()
	if db == nil {
		return "", "", nil, errors.New("database unavailable")
	}
	safeSlug := sanitizeBotWorkspaceSlug(slug)
	if accountID != "" {
		dir = filepath.Join(root, sanitizeBotWorkspaceSlug(accountID), safeSlug)
	} else {
		dir = filepath.Join(root, safeSlug)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", nil, err
	}
	var existingID string
	err = db.QueryRowContext(ctx, `SELECT "id" FROM "workspaces" WHERE "path" = ? AND "archived_at" IS NULL ORDER BY "created_at" DESC LIMIT 1`, dir).Scan(&existingID)
	if err == nil && existingID != "" {
		if accountID != "" {
			_, _ = db.ExecContext(ctx, `UPDATE "workspaces" SET "account_id" = ? WHERE "id" = ? AND ("account_id" = '' OR "account_id" IS NULL)`, accountID, existingID)
		}
		return existingID, dir, nil, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", "", nil, err
	}
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = "bot-" + safeSlug
	}
	wsID = dbrow.NewID()
	now := dbrow.Now()
	if accountID != "" {
		_, err = db.ExecContext(ctx, `
			INSERT INTO "workspaces" ("id", "account_id", "path", "name", "remote_host_id", "is_temporary", "show_in_list", "is_session", "is_worktree", "created_at", "updated_at")
			VALUES (?, ?, ?, ?, NULL, 0, 0, 0, 0, ?, ?)`,
			wsID, accountID, dir, name, now, now)
	} else {
		_, err = db.ExecContext(ctx, `
			INSERT INTO "workspaces" ("id", "path", "name", "remote_host_id", "is_temporary", "show_in_list", "is_session", "is_worktree", "created_at", "updated_at")
			VALUES (?, ?, ?, NULL, 0, 0, 0, 0, ?, ?)`,
			wsID, dir, name, now, now)
	}
	if err != nil {
		return "", "", nil, err
	}
	obj := jsonx.NewObject()
	obj.Set("id", wsID)
	if accountID != "" {
		obj.Set("accountId", accountID)
	}
	obj.Set("path", dir)
	obj.Set("name", name)
	obj.Set("isTemporary", false)
	obj.Set("showInList", false)
	obj.Set("isSession", false)
	obj.Set("isWorktree", false)
	obj.Set("createdAt", now)
	obj.Set("updatedAt", now)
	if s.Threads != nil {
		_ = s.Threads.Broadcast(ctx, "workspace_created", json.RawMessage(jsonx.Marshal(obj)), nil)
	}
	return wsID, dir, obj, nil
}

func (s *Server) ensureWorkspaceForBot(ctx context.Context, bot *bots.BotProfile) error {
	if bot == nil || botWorkspacesRoot() == "" {
		return nil
	}
	if bot.IsDefault && bot.ID == bots.DefaultBotID {
		return nil
	}
	if bot.WorkspaceID != nil && *bot.WorkspaceID != "" {
		return nil
	}
	acct := bot.AccountID
	if acct == "" {
		if acc := pixauth.AccountFromContext(ctx); acc != nil {
			acct = acc.ID
		}
	}
	wsID, dir, _, err := s.ensureBotWorkspace(ctx, acct, bot.Slug, bot.Name)
	if err != nil {
		return err
	}
	if wsID == "" {
		return nil
	}
	if _, err := s.Bots.Registry.UpdateBot(ctx, bot.ID, bots.UpdateBotInput{WorkspaceID: &wsID}); err != nil {
		return err
	}
	bot.WorkspaceID = &wsID
	log.Printf("[GrokBot] provisioned workspace %s (%s) for bot %s (@%s)", wsID, dir, bot.ID, bot.Slug)
	return nil
}

func (s *Server) archiveBotWorkspace(ctx context.Context, wsID string) {
	root := botWorkspacesRoot()
	if root == "" || wsID == "" {
		return
	}
	s.openDB()
	db := s.DB()
	if db == nil {
		return
	}
	var wsPath sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT "path" FROM "workspaces" WHERE "id" = ?`, wsID).Scan(&wsPath); err != nil || !wsPath.Valid {
		return
	}
	clean := filepath.Clean(wsPath.String)
	if !isWithinBotWorkspacesRoot(root, clean) {
		return
	}
	var refCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM "chat_threads" WHERE "workspace_id" = ?`, wsID).Scan(&refCount); err != nil || refCount > 0 {
		return
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM "workspaces" WHERE "id" = ?`, wsID); err != nil {
		log.Printf("[GrokBot] delete workspace row %s: %v", wsID, err)
		return
	}
	if _, err := os.Stat(clean); err == nil {
		trashDir := filepath.Join(root, ".deleted")
		if err := os.MkdirAll(trashDir, 0o755); err == nil {
			dst := filepath.Join(trashDir, filepath.Base(clean)+"-"+time.Now().UTC().Format("20060102T150405.000Z"))
			if err := os.Rename(clean, dst); err != nil {
				log.Printf("[GrokBot] archive workspace folder %s -> %s: %v", clean, dst, err)
			}
		}
	}
	if s.Threads != nil {
		_ = s.Threads.Broadcast(ctx, "workspace_deleted", map[string]any{"id": wsID}, nil)
	}
}

func shouldAutoProvisionBot(row *jsonx.Object) bool {
	if row == nil {
		return false
	}
	if jsonx.Truthy(row.Val("isIncognito")) || jsonx.Truthy(row.Val("promptAppId")) || jsonx.Truthy(row.Val("parentThreadId")) {
		return false
	}
	if meta, ok := jsonx.AsObject(row.Val("metadata")); ok && meta != nil {
		for _, k := range []string{"headless", "sideChat", "leadParentId", "botDm", "botRoom", "botLane", "personalRun", "personalMain", "personal", "teamChannel", "isCron"} {
			if meta.Has(k) && meta.Val(k) != nil && meta.Val(k) != false {
				return false
			}
		}
	}
	return true
}

func (s *Server) onThreadCreatedForGrokBot(ctx context.Context, row *jsonx.Object) *jsonx.Object {
	if !grokBotModeEnabled() || s.Bots == nil || !shouldAutoProvisionBot(row) {
		return nil
	}
	s.openDB()
	db := s.DB()
	if db == nil {
		return nil
	}
	threadID, _ := row.Val("id").(string)
	if threadID == "" {
		return nil
	}
	var exists int
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM bots WHERE dm_thread_id = ? LIMIT 1`, threadID).Scan(&exists); err == nil {
		return nil
	}
	if s.Personal != nil {
		if mainID := s.Personal.MainThreadID(ctx); mainID != "" && mainID == threadID {
			return nil
		}
	}
	title, _ := row.Val("title").(string)
	name := strings.TrimSpace(title)
	if name == "" {
		name = "New Chat"
	}
	model, _ := row.Val("model").(string)
	effort, _ := row.Val("reasoningEffort").(string)

	slug := ""
	if strings.EqualFold(name, "New Chat") {
		suffix := strings.ToLower(threadID)
		if len(suffix) > 8 {
			suffix = suffix[len(suffix)-8:]
		}
		slug = "chat-" + suffix
	}

	acct := ""
	if acc := pixauth.AccountFromContext(ctx); acc != nil {
		acct = acc.ID
	}
	if acct == "" {
		_ = db.QueryRowContext(ctx, `SELECT COALESCE(account_id, '') FROM chat_threads WHERE id = ?`, threadID).Scan(&acct)
	}
	bot, err := s.Bots.Registry.CreateBot(ctx, bots.CreateBotInput{
		AccountID:       acct,
		Name:            name,
		Slug:            slug,
		Description:     "Standalone conversation bot",
		Model:           optStrPtr(model),
		ReasoningEffort: optStrPtr(effort),
	})
	if err != nil {
		log.Printf("[GrokBot] CreateBot for thread %s failed: %v", threadID, err)
		return nil
	}

	wsID, dir, _, err := s.ensureBotWorkspace(ctx, acct, bot.Slug, bot.Name)
	if err != nil {
		log.Printf("[GrokBot] ensureBotWorkspace for bot %s failed: %v", bot.ID, err)
		return nil
	}
	var updated *jsonx.Object
	err = threadshttp.WriteTx(ctx, db, func(tx *sql.Tx) error {
		md := jsonx.NewObject()
		md.Set("botDm", map[string]any{"botId": bot.ID, "slug": bot.Slug})
		u := jsonx.NewObject()
		u.Set("metadata", md)
		if wsID != "" {
			u.Set("workspaceId", wsID)
		}
		var uerr error
		updated, uerr = threadshttp.UpdateThread(tx, threadID, u, true)
		return uerr
	})
	if err != nil || updated == nil {
		log.Printf("[GrokBot] link thread %s to bot %s failed: %v", threadID, bot.ID, err)
		return nil
	}
	updateIn := bots.UpdateBotInput{DmThreadID: &threadID}
	if wsID != "" {
		updateIn.WorkspaceID = &wsID
	}
	if _, err := s.Bots.Registry.UpdateBot(ctx, bot.ID, updateIn); err != nil {
		log.Printf("[GrokBot] UpdateBot %s with dm/workspace failed: %v", bot.ID, err)
		return nil
	}
	log.Printf("[GrokBot] auto-provisioned bot %s (@%s) + folder %s for thread %s", bot.ID, bot.Slug, dir, threadID)
	return updated
}

func (s *Server) onThreadRenamedForGrokBot(ctx context.Context, threadID, newTitle string) {
	if !grokBotModeEnabled() || s.Bots == nil || threadID == "" {
		return
	}
	name := strings.TrimSpace(newTitle)
	if name == "" {
		return
	}
	s.openDB()
	db := s.DB()
	if db == nil {
		return
	}
	var botID sql.NullString
	_ = db.QueryRowContext(ctx, `SELECT json_extract("metadata", '$.botDm.botId') FROM "chat_threads" WHERE "id" = ? AND json_valid("metadata")`, threadID).Scan(&botID)
	var bot *bots.BotProfile
	if botID.Valid && botID.String != "" {
		bot, _ = s.Bots.Registry.GetBot(ctx, botID.String)
	}
	if bot == nil {
		bot, _ = s.Bots.Registry.GetBotByDMThread(ctx, threadID)
	}
	if bot == nil || bot.IsDefault || bot.Name == name {
		return
	}
	if _, err := s.Bots.Registry.UpdateBot(ctx, bot.ID, bots.UpdateBotInput{Name: &name}); err != nil {
		log.Printf("[GrokBot] rename bot %s for thread %s failed: %v", bot.ID, threadID, err)
	}
}

func (s *Server) onBotDeletedForGrokBot(ctx context.Context, bot *bots.BotProfile) {
	if !grokBotModeEnabled() || bot == nil || bot.IsDefault {
		return
	}
	if _, loaded := s.deletingBots.LoadOrStore(bot.ID, true); loaded {
		return
	}
	defer s.deletingBots.Delete(bot.ID)

	s.openDB()
	db := s.DB()
	if db != nil {
		seen := map[string]bool{}
		var tids []string
		add := func(tid string) {
			if tid != "" && !seen[tid] {
				seen[tid] = true
				tids = append(tids, tid)
			}
		}
		if bot.DmThreadID != nil {
			add(*bot.DmThreadID)
		}
		if rows, err := db.QueryContext(ctx, `SELECT "id" FROM "chat_threads" WHERE json_valid("metadata") AND json_extract("metadata", '$.botDm.botId') = ?`, bot.ID); err == nil {
			for rows.Next() {
				var tid string
				if rows.Scan(&tid) == nil {
					add(tid)
				}
			}
			rows.Close()
		}
		for _, tid := range tids {
			if _, tLoaded := s.deletingThreads.LoadOrStore(tid, true); tLoaded {
				continue
			}
			err := threadshttp.DeleteThreadForGood(ctx, db, tid)
			s.deletingThreads.Delete(tid)
			if err != nil {
				log.Printf("[GrokBot] delete thread %s for bot %s failed: %v", tid, bot.ID, err)
				continue
			}
			if s.Threads != nil {
				_ = s.Threads.Broadcast(ctx, "thread_deleted", map[string]any{"id": tid}, nil)
			}
		}
	}
	if bot.WorkspaceID != nil && *bot.WorkspaceID != "" {
		s.archiveBotWorkspace(ctx, *bot.WorkspaceID)
	}
}

func (s *Server) onThreadDeletedForGrokBot(ctx context.Context, threadID, botID string) {
	if !grokBotModeEnabled() || s.Bots == nil || botID == "" || botID == bots.DefaultBotID {
		return
	}
	if _, loaded := s.deletingThreads.LoadOrStore(threadID, true); loaded {
		return
	}
	defer s.deletingThreads.Delete(threadID)

	bot, _ := s.Bots.Registry.GetBot(ctx, botID)
	if bot == nil || bot.IsDefault {
		return
	}
	if _, bLoaded := s.deletingBots.LoadOrStore(bot.ID, true); bLoaded {
		return
	}
	defer s.deletingBots.Delete(bot.ID)

	if s.Cron != nil {
		if n := s.Cron.RemoveBotRoutines(bot.ID); n > 0 {
			log.Printf("[GrokBot] removed %d routine(s) of deleted bot %s", n, bot.ID)
		}
	}
	if err := s.Bots.Registry.DeleteBot(ctx, bot.ID); err != nil {
		log.Printf("[GrokBot] delete bot %s for thread %s failed: %v", bot.ID, threadID, err)
	}
	if bot.WorkspaceID != nil && *bot.WorkspaceID != "" {
		s.archiveBotWorkspace(ctx, *bot.WorkspaceID)
	}
}

func (s *Server) syncBotNameToThread(ctx context.Context, before, after *bots.BotProfile) {
	if !grokBotModeEnabled() || before == nil || after == nil || after.IsDefault || before.Name == after.Name {
		return
	}
	if after.DmThreadID == nil || *after.DmThreadID == "" {
		return
	}
	s.openDB()
	db := s.DB()
	if db == nil {
		return
	}
	tid := *after.DmThreadID
	now := dbrow.Now()
	if _, err := db.ExecContext(ctx, `UPDATE "chat_threads" SET "title" = ?, "updated_at" = ? WHERE "id" = ?`, after.Name, now, tid); err != nil {
		log.Printf("[GrokBot] sync bot %s name to thread %s failed: %v", after.ID, tid, err)
		return
	}
	if s.Threads != nil {
		if row, err := threadshttp.GetThreadRow(ctx, db, tid); err == nil && row != nil {
			_ = s.Threads.Broadcast(ctx, "thread_updated", json.RawMessage(jsonx.Marshal(row)), nil)
		}
	}
}

// observeGrokBotThreadEvent syncs thread titles written by the Node child
// (AI auto-title or fallback title) onto the owning standalone bot.
func (s *Server) observeGrokBotThreadEvent(frame []byte) {
	if !grokBotModeEnabled() || s.Bots == nil {
		return
	}
	if !bytes.Contains(frame, []byte("title_generated")) && !bytes.Contains(frame, []byte("thread_updated")) {
		return
	}
	var ev struct {
		Type string `json:"type"`
		Data struct {
			ID           string `json:"id"`
			ThreadID     string `json:"threadId"`
			Title        string `json:"title"`
			IsGenerating bool   `json:"isGenerating"`
		} `json:"data"`
	}
	if json.Unmarshal(frame, &ev) != nil {
		return
	}
	var tid, title string
	switch ev.Type {
	case "title_generated":
		if ev.Data.IsGenerating {
			return
		}
		tid, title = ev.Data.ThreadID, strings.TrimSpace(ev.Data.Title)
	case "thread_updated":
		tid, title = ev.Data.ID, strings.TrimSpace(ev.Data.Title)
	default:
		return
	}
	if tid == "" || title == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s.onThreadRenamedForGrokBot(ctx, tid, title)
	}()
}
func isWithinBotWorkspacesRoot(root, clean string) bool {
	rel, err := filepath.Rel(root, clean)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) == 0 || parts[0] == ".deleted" {
		return false
	}
	return len(parts) <= 2
}

