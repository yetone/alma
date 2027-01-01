package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/herdr"
	"github.com/yetone/alma/server-go/internal/mockllm"
	"github.com/yetone/alma/server-go/internal/routetest"
)

const g140Schema = `
CREATE TABLE providers (id TEXT PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL, models TEXT NOT NULL DEFAULT '[]',
 available_models TEXT NOT NULL DEFAULT '[]', api_key TEXT NOT NULL, base_url TEXT, api_version TEXT, is_response_api INTEGER,
 api_format TEXT, use_max_completion_tokens INTEGER, custom_headers TEXT, enabled INTEGER NOT NULL DEFAULT 1, acp_args TEXT,
 acp_mcp_server_ids TEXT, acp_model_mapping TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL, created_at TEXT, updated_at TEXT);
CREATE TABLE aux_usage_records (id TEXT PRIMARY KEY, purpose TEXT NOT NULL, model TEXT, provider_id TEXT, thread_id TEXT,
 date TEXT NOT NULL, input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0,
 cached_input_tokens INTEGER NOT NULL DEFAULT 0, cache_write_input_tokens INTEGER NOT NULL DEFAULT 0,
 reasoning_tokens INTEGER NOT NULL DEFAULT 0, total_tokens INTEGER NOT NULL DEFAULT 0, timestamp TEXT NOT NULL,
 created_at TEXT NOT NULL);`

// G140: herdr's turn titles and recaps ask the tool model (server.ts
// summarizeTurn and writeRecap), here against mockllm.
func TestG140HerdrToolModel(t *testing.T) {
	llm := mockllm.New()
	defer llm.Close()
	db := routetest.DB(t, g140Schema)
	mustExec(t, db, `INSERT INTO providers (id, name, type, api_key, base_url, created_at, updated_at) VALUES ('p1', 'P', 'custom', 'k', ?, 'c', 'u')`, llm.URL+"/v1")
	mustExec(t, db, `INSERT INTO app_settings (id, settings_data) VALUES ('default', '{"toolModel":{"model":"p1:small"}}')`)
	s := &Server{db: db}
	var o herdr.RuntimeOptions
	s.herdrToolModel(&o)
	if o.SummarizeTurn == nil || o.WriteRecap == nil {
		t.Fatal("not wired")
	}
	title := func(turn string) (string, error) {
		type answer struct {
			text string
			err  error
		}
		got := make(chan answer, 1)
		o.SummarizeTurn(turn, func(raw string, err error) { got <- answer{raw, err} })
		select {
		case a := <-got:
			return a.text, a.err
		case <-time.After(30 * time.Second):
			t.Fatal("no answer")
			return "", nil
		}
	}
	system := func(r mockllm.Request) string {
		msgs, _ := r.JSON["messages"].([]any)
		if len(msgs) == 0 {
			return ""
		}
		m, _ := msgs[0].(map[string]any)
		c, _ := m["content"].(string)
		return c
	}

	llm.SetDefault(mockllm.Reply{Text: "  修好登录页的光标 \n"})
	if text, err := title("user: 登录页没有光标\nassistant: fixed"); err != nil || text != "修好登录页的光标" {
		t.Fatalf("%q %v", text, err)
	}
	reqs := llm.RequestsOf(mockllm.KindChat)
	if len(reqs) != 1 || reqs[0].Model != "small" || system(reqs[0]) != herdrTurnTitleSystem || !strings.Contains(string(reqs[0].Body), "登录页没有光标") {
		t.Fatalf("%d %s", len(reqs), reqs[0].Body)
	}
	llm.SetDefault(mockllm.Reply{Text: "You were fixing the cursor."})
	if text, err := o.WriteRecap("the conversation"); err != nil || text != "You were fixing the cursor." {
		t.Fatalf("%q %v", text, err)
	}
	if reqs = llm.RequestsOf(mockllm.KindChat); len(reqs) != 2 || system(reqs[1]) != herdr.RecapSystem {
		t.Fatal(len(reqs))
	}
	// A failed call is the error herdr logs.
	llm.SetDefault(mockllm.Reply{Status: 400, ErrorMessage: "bad request from mock"})
	if text, err := o.WriteRecap("x"); err == nil || text != "" {
		t.Fatalf("%q %v", text, err)
	}
	// No tool model: null, nothing asked.
	n := len(llm.Requests())
	mustExec(t, db, `DELETE FROM app_settings`)
	if text, err := title("x"); err != nil || text != "" || len(llm.Requests()) != n {
		t.Fatalf("%q %v", text, err)
	}

	// Hooks the options bring stay theirs.
	mine := func(string) (string, error) { return "mine", nil }
	o = herdr.RuntimeOptions{WriteRecap: mine}
	s.herdrToolModel(&o)
	if o.SummarizeTurn == nil {
		t.Fatal("no title")
	}
	if text, _ := o.WriteRecap(""); text != "mine" {
		t.Fatal(text)
	}
}

func TestG140HerdrToolModelNodeSource(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "electron", "server.ts"))
	if err != nil {
		t.Skip(err)
	}
	for _, line := range []string{
		"system: `" + herdrTurnTitleSystem + "`,",
		"abortSignal: AbortSignal.timeout(20_000),",
		"abortSignal: AbortSignal.timeout(40_000),",
		"system: HERDR_RECAP_SYSTEM,",
		"return result.text?.trim() || null;",
		"import { RECAP_SYSTEM as HERDR_RECAP_SYSTEM } from './herdr/recap';",
	} {
		if !strings.Contains(string(src), line) {
			t.Errorf("server.ts no longer has %q", line)
		}
	}
}
