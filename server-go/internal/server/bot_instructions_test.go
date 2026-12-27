package server

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/settings"
	"github.com/yetone/alma/server-go/internal/turnprep"
	"github.com/yetone/alma/server-go/internal/turnprompt"
)

func TestBotInstructionsInTurnPrompt(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	reg := bots.NewRegistry(func() *sql.DB { return db }, dir)
	s := &Server{cfg: Config{DataDir: dir}, db: db, Bots: bots.NewOrchestrator(reg), nodeEnv: []string{turnprompt.Env + "=on"}}
	s.Settings = &settings.Service{DB: s.DB}
	if _, err := reg.EnsureDefaultBot(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	bot, err := reg.CreateBot(ctx, bots.CreateBotInput{Name: "Writer", Slug: "writer"})
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.WriteSoul(bot, "Writer-specific SOUL text"); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for id, meta := range map[string]string{
		"main": `{}`, "plain": `{}`, "room": `{}`,
		"chat":  `{"botChat":{"botId":"` + bot.ID + `"}}`,
		"blind": `{"isolated":true,"botDm":{"botId":"` + bot.ID + `"}}`,
	} {
		exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES (?, 't', ?, 1, 1)`, id, meta)
	}
	// Both the Go-alone driver and a Node-built request go through the real
	// prompt section. Inspect what comes out, including the ACP short head.
	prompt := func(thread, speaker string, node, acp bool) string {
		t.Helper()
		var body any
		if node {
			body = map[string]any{"threadId": thread, "botId": speaker, "acp": acp, "nowMs": 1, "isolated": thread == "blind"}
		} else {
			in := s.buildPromptBodies(ctx, db, thread, "", turnprep.EnteredSend{BotID: speaker}, nil).bodies["prompt"]
			if in.Value == nil {
				t.Fatalf("prompt unavailable: %+v", in)
			}
			body = in.Value
		}
		out := s.turnPromptSection(ctx, "prompt", body)
		result, ok := jsonx.AsObject(out.Val("result"))
		if !ok {
			t.Fatalf("fallback: %s", jsonx.Marshal(out))
		}
		return result.Val("systemPrompt").(string)
	}
	plain := prompt("plain", "", true, false)
	before := prompt("chat", "", true, true)
	exec(`INSERT INTO bot_instructions VALUES ('shared','label','v1-body'), ('private','name','private-body'), ('off','off','disabled-body')`)
	exec(`INSERT INTO bot_instruction_bindings VALUES (?, 'shared', 1, 1), (?, 'private', 0, 1), (?, 'off', 2, 0), ('alma', 'shared', 0, 1)`, bot.ID, bot.ID, bot.ID)
	for _, text := range []string{"v1-body", strings.Repeat("  new\n", 2048) + "end-body", "v1-body"} {
		exec(`UPDATE bot_instructions SET content = ? WHERE id = 'shared'`, text)
		for _, node := range []bool{false, true} {
			for _, got := range []string{prompt("chat", "", node, node), prompt("room", bot.ID, node, false)} {
				if !strings.Contains(got, "private-body\n\n"+text+"\n</alma-bot-instructions>") || strings.Count(got, text) != 1 || strings.Contains(got, "disabled-body") || !strings.Contains(got, "Writer-specific SOUL text") {
					t.Fatalf("node=%v: wrong prompt suffix %.500q", node, got[max(0, len(got)-500):])
				}
			}
			if got := prompt("main", "", node, false); !strings.Contains(got, text) || strings.Contains(got, "private-body") {
				t.Fatalf("node=%v: main bot got wrong instructions", node)
			}
			if got := prompt("blind", bot.ID, node, node); strings.Contains(got, "alma-bot-instructions") || strings.Contains(got, "Writer-specific") {
				t.Fatal("isolated turn received bot context")
			}
		}
	}
	exec(`DELETE FROM bot_instruction_bindings WHERE bot_id = ?`, bot.ID)
	if prompt("chat", "", true, true) != before || prompt("plain", "", true, false) != plain {
		t.Fatal("an unbound or unowned conversation changed")
	}
}
