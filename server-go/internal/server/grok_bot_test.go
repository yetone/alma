package server

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestGrokBotAutoProvisionRenameAndDeleteSync(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	wsRoot := filepath.Join(dir, "bot-workspaces")
	t.Setenv("ALMA_GROK_BOT_MODE", "1")
	t.Setenv("ALMA_BOT_WORKSPACES_ROOT", wsRoot)

	reg := bots.NewRegistry(func() *sql.DB { return db }, dir)
	orch := bots.NewOrchestrator(reg)
	s := &Server{
		cfg:  Config{DataDir: dir},
		db:   db,
		Bots: orch,
	}
	if _, err := reg.EnsureDefaultBot(ctx, "th_main"); err != nil {
		t.Fatalf("EnsureDefaultBot: %v", err)
	}

	// 1. Thread creation auto-provisions bot + isolated folder + metadata.botDm.
	now := "2026-12-29T12:00:00.000Z"
	if _, err := db.ExecContext(ctx, `INSERT INTO chat_threads (id, title, reasoning_effort, metadata, created_at, updated_at) VALUES ('th_alpha', 'Alpha Helper', 'low', '{}', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	row := jsonx.NewObject()
	row.Set("id", "th_alpha")
	row.Set("title", "Alpha Helper")
	row.Set("reasoningEffort", "low")
	row.Set("metadata", jsonx.NewObject())

	updated := s.onThreadCreatedForGrokBot(ctx, row)
	if updated == nil {
		t.Fatal("expected updated thread row")
	}
	wsID, _ := updated.Val("workspaceId").(string)
	if wsID == "" {
		t.Fatal("expected non-empty workspaceId on provisioned thread")
	}
	meta, _ := jsonx.AsObject(updated.Val("metadata"))
	botDm, _ := jsonx.AsObject(meta.Val("botDm"))
	botID, _ := botDm.Val("botId").(string)
	slug, _ := botDm.Val("slug").(string)
	if botID == "" || slug == "" {
		t.Fatalf("expected botDm metadata, got %v", meta)
	}
	botFolder := filepath.Join(wsRoot, slug)
	if st, err := os.Stat(botFolder); err != nil || !st.IsDir() {
		t.Fatalf("expected bot folder %s to exist: %v", botFolder, err)
	}
	bot, err := reg.GetBot(ctx, botID)
	if err != nil || bot == nil || bot.WorkspaceID == nil || *bot.WorkspaceID != wsID {
		t.Fatalf("bot not linked to workspace: %+v err=%v", bot, err)
	}
	if got := s.botWorkspacePathIfIsolated(ctx, bot); got != botFolder {
		t.Fatalf("expected isolated path %q, got %q", botFolder, got)
	}

	// 2. Thread rename syncs to bot name.
	s.onThreadRenamedForGrokBot(ctx, "th_alpha", "Alpha Renamed")
	bot, _ = reg.GetBot(ctx, botID)
	if bot.Name != "Alpha Renamed" {
		t.Fatalf("expected bot name 'Alpha Renamed', got %q", bot.Name)
	}

	// 3. Bot rename syncs back to thread title.
	before := *bot
	after := *bot
	after.Name = "Alpha From Bot"
	s.syncBotNameToThread(ctx, &before, &after)
	var threadTitle string
	if err := db.QueryRowContext(ctx, `SELECT title FROM chat_threads WHERE id = 'th_alpha'`).Scan(&threadTitle); err != nil {
		t.Fatal(err)
	}
	if threadTitle != "Alpha From Bot" {
		t.Fatalf("expected thread title 'Alpha From Bot', got %q", threadTitle)
	}

	// 3b. Node-broadcast title_generated event syncs back to bot name.
	s.observeGrokBotThreadEvent([]byte(`{"type":"title_generated","data":{"threadId":"th_alpha","title":"Alpha Auto Title","isGenerating":false}}`))
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		bot, _ = reg.GetBot(ctx, botID)
		if bot != nil && bot.Name == "Alpha Auto Title" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if bot == nil || bot.Name != "Alpha Auto Title" {
		t.Fatalf("expected observeGrokBotThreadEvent to rename bot to 'Alpha Auto Title', got %+v", bot)
	}

	// 4. Thread delete cascades to bot deletion and workspace archival.
	if _, err := db.ExecContext(ctx, `DELETE FROM chat_threads WHERE id = 'th_alpha'`); err != nil {
		t.Fatal(err)
	}
	s.onThreadDeletedForGrokBot(ctx, "th_alpha", botID)
	if gone, _ := reg.GetBot(ctx, botID); gone != nil {
		t.Fatalf("expected bot %s to be deleted", botID)
	}
	if _, err := os.Stat(botFolder); !os.IsNotExist(err) {
		t.Fatalf("expected bot folder %s to be archived, err=%v", botFolder, err)
	}
	if entries, err := os.ReadDir(filepath.Join(wsRoot, ".deleted")); err != nil || len(entries) != 1 {
		t.Fatalf("expected archived folder under .deleted, entries=%v err=%v", entries, err)
	}

	// 5. Bot creation + deletion cascades to DM thread deletion and workspace archival.
	beta, err := reg.CreateBot(ctx, bots.CreateBotInput{Name: "Beta Bot", Slug: "beta-bot"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ensureWorkspaceForBot(ctx, beta); err != nil {
		t.Fatal(err)
	}
	betaDM := "th_beta"
	if _, err := db.ExecContext(ctx, `INSERT INTO chat_threads (id, title, workspace_id, metadata, created_at, updated_at) VALUES (?, 'Beta Bot', ?, ?, ?, ?)`,
		betaDM, *beta.WorkspaceID, `{"botDm":{"botId":"`+beta.ID+`","slug":"beta-bot"}}`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.UpdateBot(ctx, beta.ID, bots.UpdateBotInput{DmThreadID: &betaDM}); err != nil {
		t.Fatal(err)
	}
	beta, _ = reg.GetBot(ctx, beta.ID)
	if err := reg.DeleteBot(ctx, beta.ID); err != nil {
		t.Fatal(err)
	}
	s.onBotDeletedForGrokBot(ctx, beta)
	var cnt int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM chat_threads WHERE id = ?`, betaDM).Scan(&cnt); err != nil || cnt != 0 {
		t.Fatalf("expected beta DM thread deleted, count=%d err=%v", cnt, err)
	}
	if _, err := os.Stat(filepath.Join(wsRoot, "beta-bot")); !os.IsNotExist(err) {
		t.Fatalf("expected beta folder archived, err=%v", err)
	}
}

func TestBotIdentityPromptPixBrand(t *testing.T) {
	bot := &bots.BotProfile{ID: "bot_1", Slug: "helper", Name: "Helper", SoulPath: "/tmp/SOUL.md"}
	t.Setenv("ALMA_GROK_BOT_MODE", "")
	if got := botIdentityPromptWithDir(bot, "/tmp/mem", ""); !strings.Contains(got, "inside Alma alongside the default Alma agent") {
		t.Fatalf("expected default mode prompt to reference Alma, got %q", got)
	}
	t.Setenv("ALMA_GROK_BOT_MODE", "1")
	got := botIdentityPromptWithDir(bot, "/tmp/mem", "")
	if !strings.Contains(got, "inside Pix alongside the default Pix agent") {
		t.Fatalf("expected grok bot mode prompt to reference Pix, got %q", got)
	}
	if !strings.Contains(got, "default Pix") {
		t.Fatalf("expected grok bot mode prompt to reference default Pix, got %q", got)
	}
	if !strings.Contains(got, "BRAND NAME") {
		t.Fatalf("expected grok bot mode prompt to contain BRAND NAME rule, got %q", got)
	}
	if strings.Contains(got, "default Alma") || strings.Contains(got, "inside Alma") {
		t.Fatalf("expected grok bot mode prompt not to reference Alma identity, got %q", got)
	}
}
