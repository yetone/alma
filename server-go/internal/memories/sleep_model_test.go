package memories

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/internal/mockllm"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/toolmodel"
)

// Memory Sleep merges with the model picked for it, else with the memory tool
// model. What retrieval and extraction ask (toolmodel.Resolve) stays the same.
func TestSleepModel(t *testing.T) {
	for _, tc := range []struct{ name, settings, sleep, rest string }{
		{"its own", `{"memory":{"toolModel":"p:mem","sleep":{"model":"q:strong:thinking"}}}`, "q strong:thinking", "p:mem"},
		{"plugin provider", `{"memory":{"toolModel":"p:mem","sleep":{"model":"plugin:auth:codex:gpt-5.4"}}}`, "plugin:auth:codex gpt-5.4", "p:mem"},
		{"never picked", `{"memory":{"toolModel":"p:mem","sleep":{"llmEnabled":true}}}`, "p mem", "p:mem"},
		{"cleared", `{"memory":{"toolModel":"p:mem","sleep":{"model":""}}}`, "p mem", "p:mem"},
		{"cleared, general tool model", `{"toolModel":{"model":"p:tool"},"memory":{"sleep":{"model":""}}}`, "p tool", "p:tool"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newSimEnv(t)
			exec(t, e.db, `UPDATE app_settings SET settings_data = ?`, tc.settings)
			asked := ""
			e.s.NodeMerge = func(_ context.Context, providerID, modelID, _ string) (*nodebridge.MemorySleepMergeResult, error) {
				asked = providerID + " " + modelID
				return &nodebridge.MemorySleepMergeResult{Text: `{"delete":[],"synthesize":[]}`}, nil
			}
			e.add(t, "a", metaTop, at(1)...)
			e.add(t, "b", metaLow, at(0.8)...)
			e.run(t, nil)
			if asked != tc.sleep {
				t.Errorf("Memory Sleep asked %q, want %q", asked, tc.sleep)
			}
			tm, err := toolmodel.Resolve(e.db, true)
			if err != nil {
				t.Fatal(err)
			}
			if m := tm.Val("model"); m != tc.rest {
				t.Errorf("the memory tool model is %v, want %s", m, tc.rest)
			}
		})
	}
}

// Through Go's own toolgen (s.Gen != nil, InGo() true): a DB sleep model runs
// in Go against its provider, empty falls back to the memory tool model, and a
// plugin sleep model defers to NodeMerge with its full providerId intact.
func TestSleepModelInGo(t *testing.T) {
	t.Setenv("ALMA_NODE_GEN_MEMORY", "")
	t.Setenv("ALMA_NODE_GEN_OWNER", "")
	t.Setenv("ALMA_NODE_GEN_REGISTRY", "")

	for _, tc := range []struct {
		name      string
		settings  string
		wantPath  string
		wantModel string
		wantNode  string
	}{
		{"sleep db model", `{"memory":{"toolModel":"p_mem:fast","sleep":{"model":"p_sleep:strong"}}}`, "/sleep/v1/chat/completions", "strong", ""},
		{"empty falls back to memory tool model", `{"memory":{"toolModel":"p_mem:fast","sleep":{"model":""}}}`, "/mem/v1/chat/completions", "fast", ""},
		{"sleep plugin model defers to node", `{"memory":{"toolModel":"p_mem:fast","sleep":{"model":"plugin:auth:codex:gpt-5.4"}}}`, "", "", "plugin:auth:codex gpt-5.4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			llm := mockllm.New()
			t.Cleanup(llm.Close)
			llm.SetDefault(mockllm.Reply{Text: `{"delete":[],"synthesize":[]}`})

			e := newSimEnv(t)
			exec(t, e.db, `
CREATE TABLE providers (id TEXT PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL, models TEXT NOT NULL DEFAULT '[]',
 available_models TEXT NOT NULL DEFAULT '[]', api_key TEXT NOT NULL, base_url TEXT, custom_headers TEXT,
 use_max_completion_tokens INTEGER, enabled INTEGER NOT NULL DEFAULT 1, acp_args TEXT, acp_mcp_server_ids TEXT,
 acp_model_mapping TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE aux_usage_records (id TEXT PRIMARY KEY, purpose TEXT NOT NULL, model TEXT, provider_id TEXT, thread_id TEXT,
 date TEXT NOT NULL, input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0,
 cached_input_tokens INTEGER NOT NULL DEFAULT 0, cache_write_input_tokens INTEGER NOT NULL DEFAULT 0,
 reasoning_tokens INTEGER NOT NULL DEFAULT 0, total_tokens INTEGER NOT NULL DEFAULT 0, timestamp TEXT NOT NULL,
 created_at TEXT NOT NULL);`)
			exec(t, e.db, `INSERT INTO providers (id, name, type, api_key, base_url, created_at, updated_at) VALUES ('p_mem', 'Mem', 'custom', 'k_mem', ?, 'c', 'u')`, llm.URL+"/mem/v1")
			exec(t, e.db, `INSERT INTO providers (id, name, type, api_key, base_url, created_at, updated_at) VALUES ('p_sleep', 'Sleep', 'custom', 'k_sleep', ?, 'c', 'u')`, llm.URL+"/sleep/v1")
			exec(t, e.db, `UPDATE app_settings SET settings_data = ?`, tc.settings)

			dbf := func() *sql.DB { return e.db }
			e.s.Gen = &toolgen.Service{
				DB:       dbf,
				Net:      &providers.Streamer{DB: dbf},
				Internal: ai.Internal{RetrySleep: func(context.Context, time.Duration) error { return nil }},
			}
			nodeAsked := ""
			e.s.NodeMerge = func(_ context.Context, providerID, modelID, _ string) (*nodebridge.MemorySleepMergeResult, error) {
				nodeAsked = providerID + " " + modelID
				return &nodebridge.MemorySleepMergeResult{Text: `{"delete":[],"synthesize":[]}`}, nil
			}

			e.add(t, "a", metaTop, at(1)...)
			e.add(t, "b", metaLow, at(0.8)...)
			e.run(t, nil)

			reqs := llm.RequestsOf(mockllm.KindChat)
			if tc.wantNode != "" {
				if nodeAsked != tc.wantNode {
					t.Errorf("NodeMerge got %q, want %q", nodeAsked, tc.wantNode)
				}
				if len(reqs) != 0 {
					t.Errorf("Go LLM received %d requests, want 0", len(reqs))
				}
			} else {
				if nodeAsked != "" {
					t.Errorf("NodeMerge unexpectedly called with %q", nodeAsked)
				}
				if len(reqs) != 1 {
					t.Fatalf("Go LLM received %d requests, want 1", len(reqs))
				}
				if reqs[0].Path != tc.wantPath || reqs[0].Model != tc.wantModel {
					t.Errorf("Go LLM asked (%q, %q), want (%q, %q)", reqs[0].Path, reqs[0].Model, tc.wantPath, tc.wantModel)
				}
			}
			tm, err := toolmodel.Resolve(e.db, true)
			if err != nil {
				t.Fatal(err)
			}
			if m := tm.Val("model"); m != "p_mem:fast" {
				t.Errorf("the memory tool model is %v, want p_mem:fast", m)
			}
		})
	}
}
