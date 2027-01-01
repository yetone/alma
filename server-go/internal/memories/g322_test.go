package memories

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/mockllm"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/toolgen"
)

const g322Schema = writeSchema + `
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

var errG322Node = errors.New("node's model")

type g322Env struct {
	db     *sql.DB
	llm    *mockllm.Server
	ready  bool
	embeds []string
	failOn map[string]error
	toNode []string
	push   func(ctx context.Context, body json.RawMessage) error
}

func g322Setup(t *testing.T) *g322Env {
	t.Helper()
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	t.Setenv("ALMA_PLUGINS_DIR", t.TempDir())
	e := &g322Env{db: routetest.DB(t, g322Schema), llm: mockllm.New(), ready: true, failOn: map[string]error{}}
	t.Cleanup(e.llm.Close)
	dbf := func() *sql.DB { return e.db }
	if _, err := e.db.Exec(`INSERT INTO providers (id, name, type, api_key, base_url, created_at, updated_at) VALUES ('p1', 'P', 'custom', 'k', ?, 'c', 'u')`, e.llm.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	s := &Service{
		DB:    dbf,
		Ready: func(context.Context) (bool, error) { return e.ready, nil },
		Gen: &toolgen.Service{DB: dbf, Net: &providers.Streamer{DB: dbf},
			Internal: ai.Internal{RetrySleep: func(context.Context, time.Duration) error { return nil }}},
	}
	// A fake local model: a one-hot 4-dim vector from the text's first
	// byte, so texts with the same first letter are the same memory.
	embed := func(_ context.Context, text string) ([]float32, error) {
		e.embeds = append(e.embeds, text)
		if err := e.failOn[text]; err != nil {
			return nil, err
		}
		v := make([]float32, 4)
		v[text[0]%4] = 1
		return v, nil
	}
	node := func(_ context.Context, body json.RawMessage) error {
		e.toNode = append(e.toNode, string(body))
		return nil
	}
	e.push = s.ActivityMemoryPush(embed, func(err error) bool { return errors.Is(err, errG322Node) }, node)
	return e
}

func (e *g322Env) rows(t *testing.T) []string {
	t.Helper()
	rows, err := e.db.Query(`SELECT content, metadata, coalesce(thread_id, '-'), coalesce(message_id, '-'), coalesce(user_id, '-') FROM memories ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c, m, th, msg, u string
		if err := rows.Scan(&c, &m, &th, &msg, &u); err != nil {
			t.Fatal(err)
		}
		out = append(out, strings.Join([]string{c, m, th, msg, u}, " | "))
	}
	return out
}

const g322Push = `{"sessionId":"s1","project":" alma ","model":"p1:m","candidates":[` +
	`{"type":"feedback","content":"  Fact one  ","why":" lasts "},` +
	`{"type":"user","content":"   "},` +
	`{"type":"project","content":"Other fact","why":"  "}]}`

// G322: the push stores each candidate with pushActivityMemory's metadata.
func TestG322Stores(t *testing.T) {
	e := g322Setup(t)
	if err := e.push(context.Background(), json.RawMessage(g322Push)); err != nil {
		t.Fatal(err)
	}
	got := e.rows(t)
	want := []string{
		`Fact one | {"source":"auto","tags":["feedback","project:alma"],"importance":0.8,"accessCount":0,"rationale":"lasts","activitySource":"activity_session","activitySessionId":"s1"} | - | - | -`,
		`Other fact | {"source":"auto","tags":["project","project:alma"],"importance":0.7,"accessCount":0,"activitySource":"activity_session","activitySessionId":"s1"} | - | - | -`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows:\n%s", strings.Join(got, "\n"))
	}
	if strings.Join(e.embeds, ",") != "Fact one,Other fact" || len(e.toNode) != 0 {
		t.Fatalf("embeds %q, node %q", e.embeds, e.toNode)
	}
	var id string
	e.db.QueryRow(`SELECT id FROM memories WHERE content = 'Fact one'`).Scan(&id)
	if v := vecOf(t, e.db, id); v != "[0.000000,0.000000,1.000000,0.000000]" {
		t.Fatalf("vector %s", v)
	}
	// F and O are orthogonal here: no similar memory, so no LLM call.
	if n := len(e.llm.RequestsOf(mockllm.KindChat)); n != 0 {
		t.Fatalf("%d LLM requests", n)
	}
}

// A similar memory goes to the tool model; a duplicate is not stored.
func TestG322Dedup(t *testing.T) {
	e := g322Setup(t)
	one := `{"sessionId":"s2","project":null,"model":"p1:m","candidates":[{"type":"reference","content":"Fact again"}]}`
	if err := e.push(context.Background(), json.RawMessage(`{"sessionId":"s1","project":null,"model":"p1:m","candidates":[{"type":"user","content":"Fact one"}]}`)); err != nil {
		t.Fatal(err)
	}
	e.llm.Enqueue(mockllm.Reply{Text: "```json\n{\"isDuplicate\": true, \"reason\": \"same fact\", \"duplicateOf\": 1}\n```"})
	if err := e.push(context.Background(), json.RawMessage(one)); err != nil {
		t.Fatal(err)
	}
	if got := e.rows(t); len(got) != 1 {
		t.Fatalf("rows %q", got)
	}
	reqs := e.llm.RequestsOf(mockllm.KindChat)
	if len(reqs) != 1 {
		t.Fatalf("%d requests", len(reqs))
	}
	body := string(reqs[0].Body)
	for _, s := range []string{`New memory to add: \"Fact again\" [Memory saved-at: `, `1. [permanent] Fact one [Memory saved-at: `, `Prefer keeping the store clean`} {
		if !strings.Contains(body, s) {
			t.Fatalf("prompt lacks %q: %s", s, body)
		}
	}
	e.llm.Enqueue(mockllm.Reply{Text: `{"isDuplicate": false}`})
	if err := e.push(context.Background(), json.RawMessage(one)); err != nil {
		t.Fatal(err)
	}
	got := e.rows(t)
	if len(got) != 2 || got[1] != `Fact again | {"source":"auto","tags":["reference"],"importance":0.7,"accessCount":0,"activitySource":"activity_session","activitySessionId":"s2"} | - | - | -` {
		t.Fatalf("rows %q", got)
	}
	// A failed dedup call still adds, as Node does.
	e.llm.Enqueue(mockllm.Reply{Status: 400})
	if err := e.push(context.Background(), json.RawMessage(one)); err != nil {
		t.Fatal(err)
	}
	if got := e.rows(t); len(got) != 3 {
		t.Fatalf("rows %q", got)
	}
	if r := dupReason(jsonx.NewObject(), nil); r != "LLM marked as duplicate" {
		t.Fatal(r)
	}
}

// What Go leaves to Node, and what both drop.
func TestG322Leaves(t *testing.T) {
	ctx := context.Background()
	e := g322Setup(t)
	// The local model is Node's from the second candidate on: the rest go
	// to Node, the first is stored here.
	e.failOn["Other fact"] = errG322Node
	if err := e.push(ctx, json.RawMessage(g322Push)); err != nil {
		t.Fatal(err)
	}
	if len(e.rows(t)) != 1 || len(e.toNode) != 1 ||
		e.toNode[0] != `{"sessionId":"s1","project":" alma ","model":"p1:m","candidates":[{"type":"project","content":"Other fact","why":"  "}]}` {
		t.Fatalf("rows %q, node %q", e.rows(t), e.toNode)
	}

	// Any other embedding failure ends the push, as Node's return.
	e = g322Setup(t)
	e.failOn["Fact one"] = errors.New("broken")
	if err := e.push(ctx, json.RawMessage(g322Push)); err != nil || len(e.rows(t)) != 0 || len(e.toNode) != 0 || len(e.embeds) != 1 {
		t.Fatalf("%v %q %q", err, e.rows(t), e.toNode)
	}

	// Dropped: an unknown provider, a bad model string, a store not ready.
	e = g322Setup(t)
	for _, m := range []string{"px:m", "nocolon"} {
		if err := e.push(ctx, json.RawMessage(strings.Replace(g322Push, `"p1:m"`, `"`+m+`"`, 1))); err != nil {
			t.Fatal(err)
		}
	}
	e.ready = false
	if err := e.push(ctx, json.RawMessage(g322Push)); err != nil {
		t.Fatal(err)
	}
	if len(e.rows(t)) != 0 || len(e.toNode) != 0 || len(e.embeds) != 0 {
		t.Fatalf("%q %q %q", e.rows(t), e.toNode, e.embeds)
	}

	// Whole pushes to Node.
	plugin := strings.Replace(g322Push, `"p1:m"`, `"plugin:x:y:m"`, 1)
	odd := strings.Replace(g322Push, `"feedback"`, `"other"`, 1)
	lone := strings.Replace(g322Push, "Fact one", "\\"+"ud800", 1)
	for _, b := range []string{plugin, odd, lone, `[]`} {
		e = g322Setup(t)
		if err := e.push(ctx, json.RawMessage(b)); err != nil || len(e.toNode) != 1 || e.toNode[0] != b || len(e.embeds) != 0 {
			t.Fatalf("%s: %v %q", b, err, e.toNode)
		}
	}
	e = g322Setup(t)
	t.Setenv("ALMA_NODE_ACTIVITY_MEMORY", "1")
	if err := e.push(ctx, json.RawMessage(g322Push)); err != nil || len(e.toNode) != 1 || len(e.rows(t)) != 0 {
		t.Fatalf("kill switch: %v %q", err, e.toNode)
	}
}

// When the user configures an embedding model with a different dimension than
// the local default (e.g. 3072-dim gemini-embedding-2 vs 384-dim MiniLM),
// ActivityMemoryPush must use s.Embed rather than the local fallback so searchTx
// does not fail with "Vector dimension mistmatch".
func TestG322UsesConfiguredEmbeddingModel(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	t.Setenv("ALMA_PLUGINS_DIR", t.TempDir())
	db := routetest.DB(t, g322Schema)
	llm := mockllm.New()
	t.Cleanup(llm.Close)
	dbf := func() *sql.DB { return db }
	if _, err := db.Exec(`INSERT INTO providers (id, name, type, api_key, base_url, created_at, updated_at) VALUES ('p1', 'P', 'custom', 'k', ?, 'c', 'u')`, llm.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	// Seed an existing 8-dim memory (simulating a configured 3072-dim model).
	if _, err := db.Exec(`DROP TABLE memory_embeddings; CREATE VIRTUAL TABLE memory_embeddings USING vec0(memory_id TEXT PRIMARY KEY, embedding FLOAT[8])`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO memories (id, content, metadata, created_at, updated_at) VALUES ('m-existing', 'Existing fact', '{"source":"manual","tags":[],"importance":0.8,"accessCount":0}', '2026-01-01', '2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO memory_embeddings (memory_id, embedding) VALUES ('m-existing', '[0,0,0,0,0,0,0,1]')`); err != nil {
		t.Fatal(err)
	}
	localCalled := 0
	embedCalled := 0
	s := &Service{
		DB:    dbf,
		Ready: func(context.Context) (bool, error) { return true, nil },
		Embed: func(_ context.Context, text *string) (*nodebridge.MemoryEmbedding, error) {
			embedCalled++
			return &nodebridge.MemoryEmbedding{JSON: "[1,0,0,0,0,0,0,0]", Dims: 8}, nil
		},
		Gen: &toolgen.Service{DB: dbf, Net: &providers.Streamer{DB: dbf},
			Internal: ai.Internal{RetrySleep: func(context.Context, time.Duration) error { return nil }}},
	}
	localEmbed := func(_ context.Context, _ string) ([]float32, error) {
		localCalled++
		return []float32{1, 0, 0, 0}, nil // mismatched 4-dim local vector
	}
	push := s.ActivityMemoryPush(localEmbed, nil, func(context.Context, json.RawMessage) error {
		t.Fatal("unexpected defer to Node")
		return nil
	})
	body := `{"sessionId":"s1","project":"alma","model":"p1:m","candidates":[{"type":"project","content":"Configured model fact"}]}`
	if err := push(context.Background(), json.RawMessage(body)); err != nil {
		t.Fatal(err)
	}
	if embedCalled != 1 || localCalled != 0 {
		t.Fatalf("embedCalled=%d localCalled=%d, want 1 and 0", embedCalled, localCalled)
	}
	var cnt int
	if err := db.QueryRow(`SELECT COUNT(*) FROM memories WHERE content = 'Configured model fact'`).Scan(&cnt); err != nil || cnt != 1 {
		t.Fatalf("expected stored memory with configured embedding, cnt=%d err=%v", cnt, err)
	}
}
