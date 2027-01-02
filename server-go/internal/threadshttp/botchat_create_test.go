package threadshttp

import (
	"database/sql"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func addBotsTable(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS "bots" (
		"id" TEXT PRIMARY KEY,
		"slug" TEXT NOT NULL,
		"name" TEXT NOT NULL,
		"is_default" INTEGER NOT NULL DEFAULT 0,
		"model" TEXT,
		"reasoning_effort" TEXT,
		"enabled" INTEGER NOT NULL DEFAULT 1
	)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO "bots" ("id","slug","name","is_default","model","reasoning_effort","enabled") VALUES
		('alma', 'alma', 'Alma', 1, 'openai:gpt-5', 'medium', 1),
		('bot_study', 'priestess', 'Priestess', 0, 'openai:gpt-6.1', 'high', 1),
		('bot_off', 'disabled', 'Disabled', 0, 'openai:gpt-6.1', 'high', 0)`)
	if err != nil {
		t.Fatal(err)
	}
}

func TestCreateThreadWithBotId(t *testing.T) {
	db, reg, _ := setup(t)
	addBotsTable(t, db)

	// Valid non-default enabled bot stamps metadata.botChat and inherits model & effort.
	row := routetest.Obj(t, reg, "POST", "/api/threads", `{"title":"Exam review","botId":"bot_study"}`, 201)
	if got := row.Val("model"); got != "openai:gpt-6.1" {
		t.Fatalf("model = %v, want openai:gpt-6.1", got)
	}
	if got := row.Val("reasoningEffort"); got != "high" {
		t.Fatalf("reasoningEffort = %v, want high", got)
	}
	meta, ok := jsonx.AsObject(row.Val("metadata"))
	if !ok || meta == nil {
		t.Fatalf("expected metadata object, got %T", row.Val("metadata"))
	}
	bc, ok := jsonx.AsObject(meta.Val("botChat"))
	if !ok || bc == nil || bc.Val("botId") != "bot_study" {
		t.Fatalf("metadata.botChat = %v, want {botId: bot_study}", meta.Val("botChat"))
	}

	// Explicit model/effort overrides bot defaults while preserving botChat binding.
	row2 := routetest.Obj(t, reg, "POST", "/api/threads",
		`{"title":"Override","botId":"bot_study","model":"anthropic:claude-4","reasoningEffort":"low"}`, 201)
	if got := row2.Val("model"); got != "anthropic:claude-4" {
		t.Fatalf("explicit model = %v, want anthropic:claude-4", got)
	}
	if got := row2.Val("reasoningEffort"); got != "low" {
		t.Fatalf("explicit effort = %v, want low", got)
	}
	meta2, _ := jsonx.AsObject(row2.Val("metadata"))
	bc2, _ := jsonx.AsObject(meta2.Val("botChat"))
	if bc2 == nil || bc2.Val("botId") != "bot_study" {
		t.Fatalf("override metadata.botChat = %v, want bot_study", meta2.Val("botChat"))
	}

	// Default bot, disabled bot, and unknown bot are ignored cleanly (no botChat).
	for _, bad := range []string{"alma", "bot_off", "bot_missing"} {
		r := routetest.Obj(t, reg, "POST", "/api/threads", `{"title":"Plain","botId":"`+bad+`"}`, 201)
		m, _ := jsonx.AsObject(r.Val("metadata"))
		if m != nil && m.Val("botChat") != nil {
			t.Fatalf("botId=%q unexpectedly wrote botChat=%v", bad, m.Val("botChat"))
		}
	}
}
