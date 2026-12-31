package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/schema"
	"github.com/yetone/alma/server-go/internal/settings"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/turnprep"
)

func openBotsServerTestDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "chat_threads.db")
	if _, err := schema.Migrate(context.Background(), dbPath); err != nil {
		t.Fatalf("schema.Migrate: %v", err)
	}
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, dir
}

func TestServerBotPromptOverridesBashEnvAndExternalGroups(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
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
	model := "openai:gpt-5"
	avatar := "🎨"
	des, err := reg.CreateBot(ctx, bots.CreateBotInput{
		Name:        "Designer",
		Slug:        "designer",
		Avatar:      &avatar,
		Description: "UI craft specialist",
		Model:       &model,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	// Custom bot DM turn gets custom SoulPath + identity prompt; no room perspective tagging.
	bp := s.botPromptOverrides(ctx, "th_dm", turnprep.EnteredSend{
		BotID: des.ID,
	})
	soul, idPrompt, persp, tagUser := bp.SoulPath, bp.IdentityPrompt, bp.PerspectiveBotID, bp.TagUser
	if soul != des.SoulPath {
		t.Fatalf("expected soulPath %q, got %q", des.SoulPath, soul)
	}
	if want := filepath.Dir(des.SoulPath); bp.MemoryDir != want {
		t.Fatalf("expected the bot's own memory folder %q, got %q", want, bp.MemoryDir)
	}
	if !strings.Contains(idPrompt, "Designer (@designer") || !strings.Contains(idPrompt, bp.MemoryDir+"/: MEMORY.md") ||
		!strings.Contains(idPrompt, "--bot designer") || strings.Contains(idPrompt, "bot:"+des.ID) {
		t.Fatalf("unexpected identityPrompt: %q", idPrompt)
	}
	if persp != "" || tagUser {
		t.Fatalf("expected non-room turn to skip perspective projection, got persp=%q tagUser=%v", persp, tagUser)
	}

	// Bot author metadata stamped for custom bot.
	ba := s.botAuthorForThread(ctx, "th_dm")
	if ba == nil || ba.Val("botId") != des.ID || ba.Val("slug") != "designer" {
		t.Fatalf("unexpected botAuthorForThread: %v", ba)
	}
	genMap := s.botAuthorMapForGenerating(ctx, "th_dm")
	if genMap == nil || genMap["botId"] != des.ID || genMap["avatar"] != "🎨" {
		t.Fatalf("unexpected botAuthorMapForGenerating: %v", genMap)
	}

	// Bash env gets ALMA_BOT_ID + valid ALMA_TURN_TOKEN.
	bashBlock := &nodebridge.TurnNativeBash{Env: map[string]string{}}
	s.injectBotBashEnv(ctx, "th_dm", bashBlock)
	if bashBlock.Env["ALMA_BOT_ID"] != des.ID {
		t.Fatalf("expected ALMA_BOT_ID=%q, got %q", des.ID, bashBlock.Env["ALMA_BOT_ID"])
	}
	tok := bashBlock.Env["ALMA_TURN_TOKEN"]
	ident, okTok := orch.Tokens.Verify(tok)
	if !okTok || ident.BotID != des.ID || ident.ThreadID != "th_dm" {
		t.Fatalf("expected valid TurnToken for designer on th_dm, got ok=%v %+v", okTok, ident)
	}

	// Room turn enables perspective projection + ALMA_ROOM_ID env.
	rbp := s.botPromptOverrides(ctx, "th_room", turnprep.EnteredSend{
		BotID:        des.ID,
		RoomThreadID: "th_room",
		Facts:        nodebridge.TurnEnteredFacts{Source: "bot-room", HasSource: true},
	})
	rPersp, owner, rTag := rbp.PerspectiveBotID, rbp.OwnerName, rbp.TagUser
	if rPersp != des.ID || !rTag || owner == "" {
		t.Fatalf("expected room perspective projection for %s, got persp=%q tag=%v owner=%q", des.ID, rPersp, rTag, owner)
	}
	roomBash := &nodebridge.TurnNativeBash{Env: map[string]string{}}
	s.injectBotBashEnv(ctx, "th_room", roomBash)
	if roomBash.Env["ALMA_ROOM_ID"] != "th_room" {
		t.Fatalf("expected ALMA_ROOM_ID=th_room, got %q", roomBash.Env["ALMA_ROOM_ID"])
	}

	// External group bot resolution + badge formatting.
	tName := "Design Guild"
	if _, err := reg.JoinGroup(ctx, des.ID, bots.JoinGroupInput{
		TargetKind: "external_group",
		Platform:   "telegram",
		TargetID:   "-100999",
		TargetName: &tName,
		Mode:       "on_mention",
	}); err != nil {
		t.Fatalf("JoinGroup: %v", err)
	}
	gotID, gotModel, gotBadge, ok := s.resolveExternalGroupBot(ctx, "telegram", "-100999", "Hey @designer check the colors")
	if !ok || gotID != des.ID || gotModel != model || gotBadge != "[🎨 Designer]" {
		t.Fatalf("resolveExternalGroupBot = (%q,%q,%q,%v)", gotID, gotModel, gotBadge, ok)
	}
	if _, _, _, ok2 := s.resolveExternalGroupBot(ctx, "telegram", "-100999", "unrelated human chatter"); ok2 {
		t.Fatalf("expected unrelated message not to match on_mention bot")
	}

	// Default bot non-room turn produces nil botAuthor and empty soul override.
	s.turnBots.clear("th_plain")
	dbp := s.botPromptOverrides(ctx, "th_plain", turnprep.EnteredSend{})
	soulDef, idDef := dbp.SoulPath, dbp.IdentityPrompt
	if soulDef != "" || idDef != "" || dbp.MemoryDir != "" {
		t.Fatalf("expected empty overrides for default non-room turn, got soul=%q id=%q", soulDef, idDef)
	}
	if s.botAuthorForThread(ctx, "th_plain") != nil {
		t.Fatalf("expected nil botAuthor for plain default turn")
	}

	// Verify enteredSends parses botId and roomThreadId from generate_response frames.
	var es enteredSends
	frame, _ := json.Marshal(map[string]any{
		"type": "generate_response",
		"data": map[string]any{
			"threadId":     "th_room",
			"model":        model,
			"source":       "bot-room",
			"botId":        des.ID,
			"roomThreadId": "th_room",
		},
	})
	es.note("th_room", frame, true)
	got, took := es.take("th_room")
	if !took || got.BotID != des.ID || got.RoomThreadID != "th_room" || got.Source() != "bot-room" {
		t.Fatalf("enteredSends lost bot fields: took=%v got=%+v", took, got)
	}
	_ = jsonx.NewObject()
}

func TestServerBotAssignedAgentPromptAndFallbackModel(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	reg := bots.NewRegistry(func() *sql.DB { return db }, dir)
	orch := bots.NewOrchestrator(reg)
	svcSettings := &settings.Service{DB: func() *sql.DB { return db }}
	if _, err := svcSettings.Mutate(ctx, func(st *jsonx.Object) error {
		parsed, err := jsonx.Parse([]byte(`{
			"enabled": true,
			"profiles": [
				{"id":"developer","name":"Developer","executionMode":"coder","summary":"Writes clean code","focus":["Go"],"prompt":"Always test changes.","model":"magpie:local/model-a","reasoningEffort":"low","enabled":true},
				{"id":"researcher","name":"Researcher","executionMode":"general-purpose","summary":"Finds facts","focus":["research"],"prompt":"Cite primary sources.","enabled":true}
			]
		}`))
		if err != nil {
			return err
		}
		st.Set("agents", parsed)
		return nil
	}); err != nil {
		t.Fatalf("seed settings.agents: %v", err)
	}

	s := &Server{
		cfg:      Config{DataDir: dir},
		db:       db,
		Bots:     orch,
		Settings: svcSettings,
	}
	if _, err := reg.EnsureDefaultBot(ctx, "th_main"); err != nil {
		t.Fatalf("EnsureDefaultBot: %v", err)
	}
	devID := "developer"
	custom, err := reg.CreateBot(ctx, bots.CreateBotInput{
		Name:    "Code Buddy",
		Slug:    "code-buddy",
		AgentID: &devID,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	dmID := "th_code_dm"
	if _, err := db.ExecContext(ctx, `INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES (?, ?, ?, '2026-12-29T00:00:00.000Z', '2026-12-29T00:00:00.000Z')`,
		dmID, "Code Buddy", `{"botDm":{"botId":"`+custom.ID+`","slug":"code-buddy"}}`); err != nil {
		t.Fatal(err)
	}

	bp := s.botPromptOverrides(ctx, dmID, turnprep.EnteredSend{BotID: custom.ID})
	if !strings.Contains(bp.IdentityPrompt, "ACTIVE BOT IDENTITY") || !strings.Contains(bp.IdentityPrompt, "ASSIGNED AGENT PROFILE") || !strings.Contains(bp.IdentityPrompt, "Always test changes.") {
		t.Fatalf("custom bot prompt missing agent block: %q", bp.IdentityPrompt)
	}
	soul, _, tbID := s.threadBotPrompt(ctx, dmID)
	if soul != custom.SoulPath || !strings.Contains(tbID, "ASSIGNED AGENT PROFILE") || !strings.Contains(tbID, "Always test changes.") {
		t.Fatalf("threadBotPrompt missing agent block: soul=%q id=%q", soul, tbID)
	}

	gotModel, gotEffort := s.botAssignedModelAndEffort(ctx, custom)
	if gotModel != "magpie:local/model-a" || gotEffort != "low" {
		t.Fatalf("expected fallback agent model/effort, got model=%q effort=%q", gotModel, gotEffort)
	}

	resID := "researcher"
	almaBot, err := reg.UpdateBot(ctx, bots.DefaultBotID, bots.UpdateBotInput{AgentID: &resID})
	if err != nil {
		t.Fatalf("UpdateBot alma: %v", err)
	}
	if almaBot.AgentID == nil || *almaBot.AgentID != "researcher" {
		t.Fatalf("expected alma agentId=researcher, got %+v", almaBot.AgentID)
	}
	s.turnBots.clear("th_main")
	almaBP := s.botPromptOverrides(ctx, "th_main", turnprep.EnteredSend{BotID: bots.DefaultBotID})
	if almaBP.SoulPath != "" || almaBP.MemoryDir != "" {
		t.Fatalf("expected default alma SoulPath/MemoryDir empty, got soul=%q mem=%q", almaBP.SoulPath, almaBP.MemoryDir)
	}
	if !strings.Contains(almaBP.IdentityPrompt, "ASSIGNED AGENT PROFILE") || !strings.Contains(almaBP.IdentityPrompt, "Cite primary sources.") {
		t.Fatalf("expected default alma prompt to carry assigned agent, got %q", almaBP.IdentityPrompt)
	}
	aSoul, aMem, aID := s.threadBotPrompt(ctx, "th_main")
	if aSoul != "" || aMem != "" || !strings.Contains(aID, "Cite primary sources.") {
		t.Fatalf("threadBotPrompt for alma unexpected: soul=%q mem=%q id=%q", aSoul, aMem, aID)
	}
}
