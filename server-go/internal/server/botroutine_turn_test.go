package server

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/turnprep"
)

// A bot routine's run thread (metadata.botRoutine) is a turn of that bot:
// its SOUL.md, its own memory folder and its identity, and its replies are
// authored by it.
func TestBotRoutineThreadSpeaksAsBot(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	reg := bots.NewRegistry(func() *sql.DB { return db }, dir)
	s := &Server{cfg: Config{DataDir: dir}, db: db, Bots: bots.NewOrchestrator(reg)}
	if _, err := reg.EnsureDefaultBot(ctx, "th_main"); err != nil {
		t.Fatal(err)
	}
	des, err := reg.CreateBot(ctx, bots.CreateBotInput{Name: "Designer", Slug: "designer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('th_routine', 'r', ?, 1, 1)`,
		`{"isCron":true,"botRoutine":{"botId":"`+des.ID+`"}}`); err != nil {
		t.Fatal(err)
	}
	bp := s.botPromptOverrides(ctx, "th_routine", turnprep.EnteredSend{})
	if bp.SoulPath != des.SoulPath || bp.MemoryDir == "" || !strings.Contains(bp.IdentityPrompt, "Designer") {
		t.Fatalf("routine turn did not speak as the bot: %+v", bp)
	}
	if !strings.Contains(bp.IdentityPrompt, "--bot designer") {
		t.Fatalf("identity prompt does not teach the bot its routines: %q", bp.IdentityPrompt)
	}
	if got := s.routineThreadBot(ctx, "th_routine"); got != des.ID {
		t.Fatalf("routineThreadBot = %q", got)
	}
	if id, mem := s.memoryThreadBot(ctx, "th_routine"); id != des.ID || mem != bp.MemoryDir {
		t.Fatalf("memoryThreadBot = %q %q", id, mem)
	}
	// So is a chat branched from the bot's DM (metadata.botChat).
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('th_branch', 'b', ?, 1, 1)`,
		`{"branchOf":"th_dm","botChat":{"botId":"`+des.ID+`"}}`); err != nil {
		t.Fatal(err)
	}
	if bp := s.botPromptOverrides(ctx, "th_branch", turnprep.EnteredSend{}); bp.SoulPath != des.SoulPath || !strings.Contains(bp.IdentityPrompt, "Designer") {
		t.Fatalf("a branch of the bot's DM did not speak as the bot: %+v", bp)
	}
	if a := s.botAuthorForThread(ctx, "th_branch"); a == nil || a.Val("botId") != des.ID {
		t.Fatalf("a branch's reply is authored by %v", a)
	}
	// The default agent's routine thread stays the default agent's.
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('th_alma_cron', 'r', '{"isCron":true}', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if bp := s.botPromptOverrides(ctx, "th_alma_cron", turnprep.EnteredSend{}); bp.SoulPath != "" || bp.MemoryDir != "" {
		t.Fatalf("default routine got a bot: %+v", bp)
	}
	if id, mem := s.memoryThreadBot(ctx, "th_alma_cron"); id != "" || mem != "" {
		t.Fatalf("default memoryThreadBot = %q %q", id, mem)
	}
	// routineBot resolves a slug, with its DM thread.
	rb, ok := s.routineBot(ctx, "designer")
	if !ok || rb.ID != des.ID || rb.DMThreadID == "" {
		t.Fatalf("routineBot = %+v %v", rb, ok)
	}
	if _, ok := s.routineBot(ctx, "nobody"); ok {
		t.Fatal("unknown bot resolved")
	}
	enabled := false
	if _, err := reg.UpdateBot(ctx, des.ID, bots.UpdateBotInput{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.routineBot(ctx, des.ID); ok {
		t.Fatal("a bot disabled since the routine was saved must not receive a turn")
	}
}

// A bot's DM whose prompt Node builds (a plugin with hooks kept the send in
// Node) speaks as the bot too: the prompt bridge asks threadBotPrompt
// (Discord: 命定之诗).
func TestThreadBotPromptForNodeBuiltPrompt(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	reg := bots.NewRegistry(func() *sql.DB { return db }, dir)
	s := &Server{cfg: Config{DataDir: dir}, db: db, Bots: bots.NewOrchestrator(reg)}
	if _, err := reg.EnsureDefaultBot(ctx, "th_main"); err != nil {
		t.Fatal(err)
	}
	bot, err := reg.CreateBot(ctx, bots.CreateBotInput{Name: "Poet", Slug: "poet"})
	if err != nil {
		t.Fatal(err)
	}
	poet, ok := s.routineBot(ctx, "poet")
	if !ok || poet.DMThreadID == "" {
		t.Fatalf("no DM thread: %+v", poet)
	}
	soul, mem, id := s.threadBotPrompt(ctx, poet.DMThreadID)
	if soul != bot.SoulPath || mem == "" || !strings.Contains(id, "You are Poet") {
		t.Fatalf("DM prompt is not the bot's: %q %q %q", soul, mem, id)
	}
	if soul, mem, id := s.threadBotPrompt(ctx, "th_main"); soul != "" || mem != "" || id != "" {
		t.Fatalf("default agent's thread got a bot: %q %q %q", soul, mem, id)
	}
}
