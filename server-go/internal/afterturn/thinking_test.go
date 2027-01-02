package afterturn

import (
	"context"
	"database/sql"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/mockllm"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/toolmodel"
)

func TestAfterTurnCallsRespectToolModelThinking(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	t.Setenv("ALMA_PLUGINS_DIR", t.TempDir())
	toolmodel.SetPluginsEmpty(func() bool { return true })
	t.Cleanup(func() { toolmodel.SetPluginsEmpty(nil) })

	db := routetest.DB(t, `
CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL, created_at TEXT, updated_at TEXT);
CREATE TABLE providers (id TEXT PRIMARY KEY, name TEXT, type TEXT, api_key TEXT, base_url TEXT, custom_headers TEXT, models TEXT,
 available_models TEXT, use_max_completion_tokens INTEGER, enabled INTEGER, created_at TEXT, updated_at TEXT);
`)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	llm := mockllm.New()
	t.Cleanup(llm.Close)
	exec(`INSERT INTO providers (id, name, type, api_key, base_url, available_models, enabled, created_at, updated_at) VALUES ('p1', 'P', 'openai', 'k', ?, '[]', 1, 'c', 'u')`, llm.URL+"/v1")

	dbf := func() *sql.DB { return db }
	svc := &Service{
		DB:  dbf,
		Gen: &toolgen.Service{DB: dbf, Net: &providers.Streamer{DB: dbf}},
	}

	msg := jsonx.NewObject()
	msg.Set("role", "assistant")
	part := jsonx.NewObject()
	part.Set("type", "text")
	part.Set("text", "Here are two options: 1. Add tests 2. Refactor the handler. Which would you like?")
	msg.Set("parts", []any{part})

	analysis := jsonx.NewObject()
	analysis.Set("skillName", "sample-skill")
	analysis.Set("skillDescription", "Sample skill description")

	for _, tc := range []struct{ thinking, want string }{{"least", "low"}, {"high", "high"}, {"model", ""}} {
		exec(`INSERT OR REPLACE INTO app_settings (id, settings_data) VALUES ('default', ?)`,
			`{"toolModel":{"model":"p1:gpt-6-luna","thinking":"`+tc.thinking+`"}}`)
		llm.Reset()
		var asked []string
		llm.On(func(r *mockllm.Request) bool {
			o, _ := r.JSON["reasoning"].(map[string]any)
			effort, _ := o["effort"].(string)
			asked = append(asked, effort)
			return true
		}, mockllm.Reply{Text: `{"worthy":false,"skillName":"","reasoning":"n/a","suggestions":[],"resources":[]}`})

		if _, err := svc.generateSuggestions(context.Background(), msg); err != nil {
			t.Fatalf("%s suggestions: %v", tc.thinking, err)
		}
		if _, err := svc.extractEndResources(context.Background(), msg, ""); err != nil {
			t.Fatalf("%s endresources: %v", tc.thinking, err)
		}
		if _, err := svc.analyzeForSkill(context.Background(), db, "user: hi\nassistant: done", 5, nil, func(string, string, *jsonx.Object) {}); err != nil {
			t.Fatalf("%s analyzeForSkill: %v", tc.thinking, err)
		}
		_ = svc.generateSkillContent(context.Background(), db, "user: hi\nassistant: done", analysis, "", func(string, string, *jsonx.Object) {})

		if len(asked) != 4 {
			t.Fatalf("%s: expected 4 tool-model calls, got %d (%v)", tc.thinking, len(asked), asked)
		}
		for i, got := range asked {
			if got != tc.want {
				t.Errorf("%s call #%d: reasoning effort = %q, want %q", tc.thinking, i+1, got, tc.want)
			}
		}
	}
}
