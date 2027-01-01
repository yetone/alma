package dictation

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/mockllm"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/toolgen"
)

// The cases of electron/dictationPolish.test.ts.
func TestG191Input(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{"  嗯 明天提醒我  ", "嗯 明天提醒我"},
		{"   ", ""},
		{nil, ""},
		{float64(3), ""},
	} {
		if got, ok := Input(c.in); !ok || got != c.want {
			t.Errorf("Input(%#v) = %q %v", c.in, got, ok)
		}
	}
	if got, _ := Input(strings.Repeat("a", MaxChars+10)); len(got) != MaxChars {
		t.Fatalf("capped to %d", len(got))
	}
	// The cap counts UTF-16 units; one that would split a pair is Node's.
	if got, ok := Input(strings.Repeat("好", MaxChars-1) + "😀"); ok || got != "" {
		t.Fatalf("split pair: %v", ok)
	}
	if got, ok := Input(strings.Repeat("好", MaxChars-2) + "😀x"); !ok || utf16Len(got) != MaxChars || !strings.HasSuffix(got, "😀") {
		t.Fatalf("whole pair: %v", ok)
	}
}

func TestG191Output(t *testing.T) {
	for _, c := range [][3]string{
		{`"Remind me tomorrow."`, "um remind me tomorrow", "Remind me tomorrow."},
		{"“明天提醒我。”", "明天 提醒我", "明天提醒我。"},
		{"「明天提醒我。」", "明天 提醒我", "明天提醒我。"},
		{"```\nHello there.\n```", "hello there", "Hello there."},
		{"```text\n a \n b \n```", "a b", "a \n b"},
		{`"Quoted" is fine`, `"quoted" is fine`, `"Quoted" is fine`},
		{`"Hi," he said, "bye"`, `"hi" he said "bye"`, `"Hi," he said, "bye"`},
		{"  ", "keep me", "keep me"},
		{`""`, "keep me", "keep me"},
		{`"`, "x", `"`},
		{`" 'a' "`, "x", "a"},
	} {
		if got := Output(c[0], c[1]); got != c[2] {
			t.Errorf("Output(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

const schema = `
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

type fixture struct {
	db  *sql.DB
	reg *router.Registry
	llm *mockllm.Server
}

func setup(t *testing.T, toolModel string) *fixture {
	t.Helper()
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	t.Setenv("ALMA_PLUGINS_DIR", t.TempDir())
	f := &fixture{db: routetest.DB(t, schema), reg: router.New(""), llm: mockllm.New()}
	t.Cleanup(f.llm.Close)
	dbf := func() *sql.DB { return f.db }
	(&Service{DB: dbf, Gen: &toolgen.Service{DB: dbf, Net: &providers.Streamer{DB: dbf},
		Internal: ai.Internal{RetrySleep: func(context.Context, time.Duration) error { return nil }}}}).Register(f.reg)
	if _, err := f.db.Exec(`INSERT INTO providers (id, name, type, api_key, base_url, created_at, updated_at) VALUES ('p1', 'P', 'custom', 'k', ?, 'c', 'u')`, f.llm.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	if toolModel != "" {
		if _, err := f.db.Exec(`INSERT INTO app_settings (id, settings_data) VALUES ('default', ?)`, `{"toolModel":{"model":"`+toolModel+`"}}`); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

const path = "/api/dictation/polish"

func TestG191Polish(t *testing.T) {
	f := setup(t, "p1:m")
	f.llm.SetDefault(mockllm.Reply{Text: "  “Remind me tomorrow.”  "})
	got := routetest.Obj(t, f.reg, "POST", path, `{"text":"  um remind me tomorrow  "}`, 200)
	if s := jsonx.MarshalString(got); s != `{"text":"Remind me tomorrow."}` {
		t.Fatalf("answer: %s", s)
	}
	reqs := f.llm.RequestsOf(mockllm.KindChat)
	if len(reqs) != 1 {
		t.Fatalf("%d requests", len(reqs))
	}
	body := string(reqs[0].Body)
	if !strings.Contains(body, `"um remind me tomorrow"`) || !strings.Contains(body, "You clean up text that was dictated by voice") {
		t.Fatalf("request: %s", body)
	}

	// The model failing is the 500 with its message.
	f.llm.SetDefault(mockllm.Reply{Status: 400, ErrorMessage: "bad request from mock"})
	if e := routetest.Obj(t, f.reg, "POST", path, `{"text":"x"}`, 500); !strings.Contains(e.Val("error").(string), "bad request from mock") {
		t.Fatalf("500: %s", jsonx.MarshalString(e))
	}

	// Past 45 s: the abort's message.
	old := polishTimeout
	polishTimeout = 50 * time.Millisecond
	t.Cleanup(func() { polishTimeout = old })
	f.llm.SetDefault(mockllm.Reply{Text: "late", Stall: true})
	if e := routetest.Obj(t, f.reg, "POST", path, `{"text":"x"}`, 500); e.Val("error") != timeoutMessage {
		t.Fatalf("timeout: %s", jsonx.MarshalString(e))
	}
}

func TestG191BadRequests(t *testing.T) {
	f := setup(t, "p1:m")
	for _, body := range []string{``, `{}`, `{"text":"  \n "}`, `{"text":3}`} {
		if e := routetest.Obj(t, f.reg, "POST", path, body, 400); e.Val("error") != "text is required" {
			t.Errorf("%q: %s", body, jsonx.MarshalString(e))
		}
	}
	for _, model := range []string{"nocolon", "ghost:m"} {
		g := setup(t, model)
		if e := routetest.Obj(t, g.reg, "POST", path, `{"text":"x"}`, 400); e.Val("error") != noToolModel {
			t.Errorf("%s: %s", model, jsonx.MarshalString(e))
		}
		if n := len(g.llm.RequestsOf(mockllm.KindChat)); n != 0 {
			t.Errorf("%s: %d requests", model, n)
		}
	}
}

func TestG191Defers(t *testing.T) {
	f := setup(t, "plugin:pl:prov:m")
	for _, body := range []string{`nope`, `[1]`, `{"text":"\ud83d"}`, `{"text":"x"}`} {
		if _, err := routetest.Do(t, f.reg, "POST", path, body); !errors.Is(err, httpx.ErrDefer) {
			t.Errorf("%q: want defer, got %v", body, err)
		}
	}
	// No tool model set: auto-detection with no database provider is Node's.
	g := setup(t, "")
	if _, err := g.db.Exec(`DELETE FROM providers`); err != nil {
		t.Fatal(err)
	}
	if _, err := routetest.Do(t, g.reg, "POST", path, `{"text":"x"}`); !errors.Is(err, httpx.ErrDefer) {
		t.Errorf("auto-detect: %v", err)
	}
}
