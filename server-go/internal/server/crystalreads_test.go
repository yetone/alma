package server

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/mockllm"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/toolmodel"
)

const crystalReadsSchema = `
CREATE TABLE chat_threads (id TEXT PRIMARY KEY NOT NULL, title TEXT NOT NULL, model TEXT, tools TEXT, tools_compact_view INTEGER,
 prompt_app_id TEXT, workspace_id TEXT, artifact_workspace_id TEXT,
 is_generating INTEGER DEFAULT 0, is_favorited INTEGER DEFAULT 0, is_favorite_pinned INTEGER DEFAULT 0, favorite_pinned_order INTEGER,
 sidebar_pin_slot INTEGER, is_incognito INTEGER DEFAULT 0, enable_artifacts INTEGER DEFAULT 0, parent_thread_id TEXT,
 reasoning_effort TEXT DEFAULT 'medium', fast_mode INTEGER, skill_ids TEXT, metadata TEXT DEFAULT '{}', created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE chat_messages (id TEXT PRIMARY KEY NOT NULL, thread_id TEXT NOT NULL REFERENCES chat_threads(id) ON DELETE CASCADE, parent_id TEXT, slot_id TEXT,
 depth INTEGER NOT NULL DEFAULT 0, parent_tool_call_id TEXT, message TEXT NOT NULL, timestamp TEXT NOT NULL, metadata TEXT DEFAULT '{}',
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE crystal_processed_anchors (anchor_id TEXT PRIMARY KEY, processed_at TEXT NOT NULL);
`

const crTS = "2026-01-01T00:00:00.000Z"

// crThread is a settled thread (getThreadWithMessages reads it without
// writing) whose active path is msgs in order.
func crThread(t *testing.T, db *sql.DB, id string, generating bool, msgs ...string) {
	t.Helper()
	ids := make([]string, len(msgs))
	for i := range msgs {
		ids[i] = fmt.Sprintf(`"%s-%d"`, id, i)
	}
	gen := 0
	if generating {
		gen = 1
	}
	chron := `{"firstUserMessageAt":"` + crTS + `","lastUserMessageAt":"` + crTS + `","coverage":"active-path"}`
	mustExec(t, db, `INSERT INTO chat_threads (id, title, is_generating, metadata, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, "T "+id, gen, `{"activePath":[`+strings.Join(ids, ",")+`],"_activePathRebuilt":true,"chronology":`+chron+`}`, crTS, crTS)
	for i, m := range msgs {
		var parent any
		if i > 0 {
			parent = fmt.Sprintf("%s-%d", id, i-1)
		}
		mid := fmt.Sprintf("%s-%d", id, i)
		mustExec(t, db, `INSERT INTO chat_messages (id, thread_id, parent_id, slot_id, depth, message, timestamp, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			mid, id, parent, mid, i, m, crTS, crTS, crTS)
	}
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

func user(text string) string {
	return `{"role":"user","parts":[{"type":"text","text":"` + text + `"},{"type":"text","text":""},{"type":"file","url":"x"}]}`
}

func TestCrystalReads(t *testing.T) {
	db := routetest.DB(t, crystalReadsSchema)
	var mu sync.Mutex
	var asked []string
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		asked = append(asked, string(b))
		mu.Unlock()
		if strings.Contains(string(b), `"op":"brief-material"`) {
			io.WriteString(w, `{"found":true,"rows":[{"role":"user","text":"node"}]}`)
			return
		}
		io.WriteString(w, `{"found":true,"rows":[{"id":"node"}]}`)
	}))
	defer node.Close()
	addr := strings.TrimPrefix(node.URL, "http://")
	c := &crystalReads{Client: nodebridge.New(func() string { return addr }, "s"), DB: func() *sql.DB { return db },
		Now: func() time.Time { return time.Date(2026, 3, 4, 23, 0, 0, 0, time.FixedZone("x", -5*3600)) }}
	ctx := context.Background()

	crThread(t, db, "a", false, user("one"), `{"role":"assistant","parts":[{"type":"text","text":"hi"}]}`, user("two"), user("three"),
		`{"role":"system","parts":[]}`, user("four"), user("five"))
	mustExec(t, db, `INSERT INTO crystal_processed_anchors VALUES ('a-0', 'x')`)

	turns, err := c.CrystalTurns(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(turns.Found, turns.Rows)
	want := "true [{a-2 false  } {a-3 true three 2026-01-01} {a-5 true four 2026-01-01} {a-6 true five 2026-01-01}]"
	if got != want {
		t.Fatalf("turns: %s\nwant   %s", got, want)
	}
	rows, found, err := c.BriefMaterial(ctx, "a")
	if err != nil || !found || fmt.Sprint(rows) != "[{user one} {assistant hi} {user two} {user three} {user four} {user five}]" {
		t.Fatalf("brief: %v %v %v", rows, found, err)
	}
	// A missing thread is Node's found false, answered here.
	if turns, err := c.CrystalTurns(ctx, "gone"); err != nil || turns.Found || len(turns.Rows) != 0 {
		t.Fatalf("gone turns: %+v %v", turns, err)
	}
	if _, found, err := c.BriefMaterial(ctx, "gone"); err != nil || found {
		t.Fatalf("gone brief: %v %v", found, err)
	}
	// A null timestamp is today's UTC day.
	if d, ok := c.day(nil); !ok || d != "2026-03-05" {
		t.Fatalf("day: %s %v", d, ok)
	}
	if _, ok := c.day("é2026-01-01"); ok {
		t.Fatal("non-ASCII day sliced in Go")
	}
	if len(asked) != 0 {
		t.Fatalf("asked Node: %v", asked)
	}

	// A generating thread is read as getThreadWithMessages reads it then
	// (its stored rows, no audit): the extractor runs after one turn's end,
	// maybe while the next streams.
	crThread(t, db, "g", true, user("x"))
	if turns, err := c.CrystalTurns(ctx, "g"); err != nil || fmt.Sprint(turns.Rows) != "[{g-0 true x 2026-01-01}]" {
		t.Fatalf("generating turns: %+v %v", turns, err)
	}
	if rows, _, err := c.BriefMaterial(ctx, "g"); err != nil || fmt.Sprint(rows) != "[{user x}]" {
		t.Fatalf("generating brief: %v %v", rows, err)
	}
	if len(asked) != 0 {
		t.Fatalf("asked Node: %v", asked)
	}

	// Node's: a message ReadThread does not read, a null message
	// (row.message.role throws), a non-string text part, the kill switch.
	crThread(t, db, "s", false, user("x"), `"str"`)
	crThread(t, db, "n", false, `null`)
	crThread(t, db, "p", false, `{"role":"user","parts":[{"type":"text","text":5}]}`)
	for _, id := range []string{"s", "n", "p"} {
		if turns, err := c.CrystalTurns(ctx, id); err != nil || fmt.Sprint(turns.Rows) != "[{node false  }]" {
			t.Fatalf("%s turns: %+v %v", id, turns, err)
		}
	}
	if rows, _, err := c.BriefMaterial(ctx, "s"); err != nil || fmt.Sprint(rows) != "[{user node}]" {
		t.Fatal(rows, err)
	}
	if len(asked) != 4 || !strings.Contains(asked[3], `"op":"brief-material"`) {
		t.Fatalf("asked Node: %v", asked)
	}
	t.Setenv(CrystalReadsEnv, "1")
	c.CrystalTurns(ctx, "a")
	c.BriefMaterial(ctx, "a")
	if len(asked) != 6 {
		t.Fatalf("kill switch: %v", asked)
	}
}

func TestCrystalSmallTextFallbacks(t *testing.T) {
	db := routetest.DB(t, `
CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL, created_at TEXT, updated_at TEXT);
CREATE TABLE providers (id TEXT PRIMARY KEY, name TEXT, type TEXT, api_key TEXT, base_url TEXT, custom_headers TEXT, models TEXT,
 available_models TEXT, use_max_completion_tokens INTEGER, enabled INTEGER, acp_args TEXT, acp_mcp_server_ids TEXT, acp_model_mapping TEXT, created_at TEXT);
`)
	var asked int
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		io.WriteString(w, `{"text":"from node"}`)
	}))
	defer node.Close()
	addr := strings.TrimPrefix(node.URL, "http://")
	c := &crystalReads{Client: nodebridge.New(func() string { return addr }, "s"), DB: func() *sql.DB { return db },
		Gen: &toolgen.Service{DB: func() *sql.DB { return db }}}
	ctx := context.Background()
	set := func(model string) {
		mustExec(t, db, `INSERT OR REPLACE INTO app_settings (id, settings_data) VALUES ('default', ?)`, `{"toolModel":{"model":"`+model+`"}}`)
	}
	// Node's null, answered here: an unparsable model string, a provider
	// that does not exist, a disabled one.
	mustExec(t, db, `INSERT INTO providers (id, name, type, api_key, available_models, enabled) VALUES ('off', 'Off', 'openai', 'k', '[]', 0)`)
	for _, m := range []string{"nocolon", "gone:m", "off:m"} {
		set(m)
		if text, ok, err := c.CrystalSmallText(ctx, "s", "p"); err != nil || ok || text != "" || asked != 0 {
			t.Fatalf("%s: %q %v %v asked %d", m, text, ok, err, asked)
		}
	}
	// A plugin provider's model is Node's to build.
	set("plugin:p:x:m")
	if text, ok, err := c.CrystalSmallText(ctx, "s", "p"); err != nil || !ok || text != "from node" || asked != 1 {
		t.Fatalf("plugin: %q %v %v asked %d", text, ok, err, asked)
	}
	t.Setenv(CrystalSmallTextEnv, "1")
	set("gone:m")
	if text, _, _ := c.CrystalSmallText(ctx, "s", "p"); text != "from node" || asked != 2 {
		t.Fatalf("kill switch: %q asked %d", text, asked)
	}
}

func TestGenSmallTextRespectsToolModelThinking(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	t.Setenv("ALMA_PLUGINS_DIR", t.TempDir())
	toolmodel.SetPluginsEmpty(func() bool { return true })
	t.Cleanup(func() { toolmodel.SetPluginsEmpty(nil) })

	db := routetest.DB(t, `
CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL, created_at TEXT, updated_at TEXT);
CREATE TABLE providers (id TEXT PRIMARY KEY, name TEXT, type TEXT, api_key TEXT, base_url TEXT, custom_headers TEXT, models TEXT,
 available_models TEXT, use_max_completion_tokens INTEGER, enabled INTEGER, created_at TEXT, updated_at TEXT);
`)
	llm := mockllm.New()
	t.Cleanup(llm.Close)
	mustExec(t, db, `INSERT INTO providers (id, name, type, api_key, base_url, available_models, enabled, created_at, updated_at) VALUES
		('p1', 'P', 'openai', 'k', ?, '[]', 1, 'c', 'u'),
		('c1', 'Custom', 'custom', 'k', ?, '[{"id":"qwen-3.5-plus","capabilities":{"reasoning":true}}]', 1, 'c', 'u')`,
		llm.URL+"/v1", llm.URL+"/v1")

	dbf := func() *sql.DB { return db }
	gen := &toolgen.Service{DB: dbf, Net: &providers.Streamer{DB: dbf}}

	for _, tc := range []struct{ thinking, want string }{{"least", "low"}, {"high", "high"}, {"model", ""}} {
		mustExec(t, db, `INSERT OR REPLACE INTO app_settings (id, settings_data) VALUES ('default', ?)`,
			`{"toolModel":{"model":"p1:gpt-6-luna","thinking":"`+tc.thinking+`"}}`)
		llm.Reset()
		var got string
		llm.On(func(r *mockllm.Request) bool {
			o, _ := r.JSON["reasoning"].(map[string]any)
			got, _ = o["effort"].(string)
			return true
		}, mockllm.Reply{Text: "ok"})
		text, ok, inGo := genSmallText(context.Background(), gen, dbf, "sys", "prompt", "", "[test]")
		if !inGo || !ok || text != "ok" {
			t.Fatalf("%s: text=%q ok=%v inGo=%v", tc.thinking, text, ok, inGo)
		}
		if got != tc.want {
			t.Errorf("%s: reasoning effort = %q, want %q", tc.thinking, got, tc.want)
		}
	}

	// Custom OpenAI-compatible Qwen reasoning model disables thinking under default "least".
	mustExec(t, db, `INSERT OR REPLACE INTO app_settings (id, settings_data) VALUES ('default', ?)`,
		`{"toolModel":{"model":"c1:qwen-3.5-plus"}}`)
	llm.Reset()
	var enableThinking any
	llm.On(func(r *mockllm.Request) bool {
		enableThinking = r.JSON["enable_thinking"]
		return true
	}, mockllm.Reply{Text: "ok"})
	text, ok, inGo := genSmallText(context.Background(), gen, dbf, "sys", "prompt", "", "[test]")
	if !inGo || !ok || text != "ok" {
		t.Fatalf("custom qwen: text=%q ok=%v inGo=%v", text, ok, inGo)
	}
	if enableThinking != false {
		t.Errorf("custom qwen enable_thinking = %#v, want false", enableThinking)
	}
}
