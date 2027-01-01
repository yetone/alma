package memories

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/mockllm"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/toolmodel"
)

func ranked(query string, contents ...string) string {
	rows := make([]wordRow, len(contents))
	for i, c := range contents {
		rows[i] = wordRow{id: string(rune('a' + i)), content: c}
	}
	var out []string
	for _, h := range rankByWords(query, rows) {
		out = append(out, h.id)
	}
	return strings.Join(out, "")
}

func TestRankByWords(t *testing.T) {
	en := []string{"User keeps bees on the roof", "User prefers dark roast coffee", "User's daughter is called Mia"}
	zh := []string{"用户在屋顶养蜜蜂", "用户喜欢喝深烘咖啡", "用户的女儿叫小米"}
	for _, c := range []struct {
		query string
		rows  []string
		want  string
	}{
		{"how are my bees doing?", en, "a"},
		{"Which coffee should I buy", en, "b"},
		{"COFFEE, bees", en, "ba"},
		{"what is the user like", en, ""}, // only words every memory has
		{"tell me about Rust lifetimes", en, ""},
		{"", en, ""},
		{"今天蜜蜂怎么样", zh, "a"},
		{"推荐一款咖啡豆", zh, "b"},
		{"我女儿几岁了", zh, "c"},
		{"用户是谁", zh, ""},
		{"大小合适吗", zh, ""}, // 小 alone is chance
	} {
		got := ranked(c.query, c.rows...)
		if c.query == "COFFEE, bees" { // either order: one word each
			if len(got) != 2 {
				t.Errorf("%q = %q", c.query, got)
			}
			continue
		}
		if got != c.want {
			t.Errorf("%q = %q, want %q", c.query, got, c.want)
		}
	}
}

func wordsService(db *sql.DB, f *fakeEmbed) *Service {
	return &Service{
		DB:    func() *sql.DB { return db },
		Ready: func(context.Context) (bool, error) { return true, nil },
		Embed: f.embed,
	}
}

func putMemory(t *testing.T, db *sql.DB, id, content, meta string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO memories (id, content, metadata, created_at, updated_at) VALUES (?, ?, ?, '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z')`, id, content, meta); err != nil {
		t.Fatal(err)
	}
}

// Without an embedding model the search goes by words, and says so.
func TestSearchByWords(t *testing.T) {
	e := rsetup(t)
	putMemory(t, e.db, "bees", "User keeps bees", `{"tags":["pets"]}`)
	putMemory(t, e.db, "tea", "User drinks green tea", `{}`)
	e.f.noProvider = true
	o := routetest.Obj(t, e.reg, "POST", "/api/memories/search", `{"query":"any news about bees"}`, 200)
	res, _ := o.Val("results").([]any)
	if len(res) != 1 || o.Val("byWords") != true || !strings.Contains(jsonx.MarshalString(res[0]), `"id":"bees"`) {
		t.Fatalf("search = %s", jsonx.MarshalString(o))
	}
	if len(e.rewrites) != 0 {
		t.Fatalf("rewrote %v", e.rewrites)
	}
}

// Recall: what shares words with the message is used, and the hint that no
// embedding model is set stays.
func TestRetrieveByWords(t *testing.T) {
	e := rsetup(t)
	putMemory(t, e.db, "bees", "User keeps bees", `{}`)
	e.f.noProvider = true
	l := e.run(t, `{"message":"are my bees fine?","threadId":"t1"}`)
	if len(l) != 2 || !strings.Contains(l[0], `"message":"Memories retrieved"`) || !strings.Contains(l[0], `"id":"bees"`) ||
		!strings.Contains(l[0], `"noEmbeddingModel":true`) || !strings.Contains(l[1], "User keeps bees") {
		t.Fatalf("by words: %v", l)
	}
	l = e.run(t, `{"message":"write a haiku","threadId":"t1"}`)
	if len(l) != 2 || !strings.Contains(l[0], `"message":"No embedding model","retrievedMemories":[],"noEmbeddingModel":true`) || l[1] != emptyResult {
		t.Fatalf("nothing shared: %v", l)
	}
	// An embedding model that fails: words too, with the failure said.
	e.f.noProvider = false
	if _, err := e.db.Exec(`INSERT INTO memory_embeddings (memory_id, embedding) VALUES ('other', ?)`, "["+strings.TrimSuffix(strings.Repeat("0,", 1536), ",")+"]"); err != nil {
		t.Fatal(err)
	}
	e.settings(t, `{"memory":{"enabled":true,"queryRewriting":false}}`)
	putMemory(t, e.db, "boom", "The boom of the crane", `{}`)
	l = e.run(t, `{"message":"boom","threadId":"t1"}`)
	if len(l) != 3 || !strings.Contains(l[1], `"error":"kaboom"`) || !strings.Contains(l[1], `"id":"boom"`) || !strings.Contains(l[2], "The boom of the crane") {
		t.Fatalf("a failing model: %v", l)
	}
}

// Memories stored without a vector get one when something can embed them.
func TestFillVectors(t *testing.T) {
	db := routetest.DB(t, writeSchema)
	f := &fakeEmbed{noProvider: true}
	s := wordsService(db, f)
	putMemory(t, db, "m1", "one", `{}`)
	putMemory(t, db, "m2", "three", `{}`)
	s.fillVectors(context.Background())
	if vecOf(t, db, "m1") != "<none>" || !s.fill.after.IsZero() {
		t.Fatal("filled without a provider, or resting after it")
	}
	f.noProvider = false
	s.fillVectors(context.Background())
	if a, b := vecOf(t, db, "m1"), vecOf(t, db, "m2"); !strings.HasPrefix(a, "[3.0") || !strings.HasPrefix(b, "[5.0") {
		t.Fatalf("vectors %s %s", a, b)
	}
	n := len(f.calls)
	s.fillVectors(context.Background())
	if len(f.calls) != n {
		t.Fatalf("asked again: %v", f.calls[n:])
	}
	// One that fails is passed over; two in a row and it rests.
	putMemory(t, db, "b1", "boom", `{}`)
	putMemory(t, db, "b2", "weird", `{}`)
	putMemory(t, db, "m3", "four", `{}`)
	s.fillVectors(context.Background())
	if s.fill.after.IsZero() {
		t.Fatal("no rest after two failures")
	}
	n = len(f.calls)
	s.fillVectors(context.Background())
	if len(f.calls) != n {
		t.Fatal("asked while resting")
	}
}

// Another model's vectors are left alone, and so is the text-only memory.
func TestFillVectorsMismatch(t *testing.T) {
	db := routetest.DB(t, writeSchema)
	f := &fakeEmbed{}
	s := wordsService(db, f)
	if _, err := db.Exec(`INSERT INTO memory_embeddings (memory_id, embedding) VALUES ('old', ?)`, "["+strings.TrimSuffix(strings.Repeat("0,", 1536), ",")+"]"); err != nil {
		t.Fatal(err)
	}
	putMemory(t, db, "m1", "one", `{}`)
	s.fillVectors(context.Background())
	if vecOf(t, db, "m1") != "<none>" || s.fill.after.IsZero() || count(t, db, `SELECT count(*) FROM memory_embeddings`) != 1 {
		t.Fatal("wrote into another model's vectors")
	}
}

// While the embeddings are rebuilt, the rebuild gives every memory its own.
func TestFillVectorsWaitsForRebuild(t *testing.T) {
	db := routetest.DB(t, writeSchema)
	f := &fakeEmbed{}
	s := wordsService(db, f)
	s.Rebuild = &Rebuild{status: "rebuilding"}
	putMemory(t, db, "m1", "one", `{}`)
	s.fillVectors(context.Background())
	if len(f.calls) != 0 {
		t.Fatalf("embedded %v", f.calls)
	}
}

func TestUpdateWithoutProvider(t *testing.T) {
	db, reg, f, _ := wsetup(t)
	o := routetest.Obj(t, reg, "POST", "/api/memories", `{"content":"old text"}`, 201)
	id, _ := o.Val("id").(string)
	f.noProvider = true
	routetest.Obj(t, reg, "PUT", "/api/memories/"+id, `{"content":"old text"}`, 200)
	if vecOf(t, db, id) == "<none>" {
		t.Fatal("the same text lost its vector")
	}
	o = routetest.Obj(t, reg, "PUT", "/api/memories/"+id, `{"content":"new text"}`, 200)
	if o.Val("content") != "new text" || vecOf(t, db, id) != "<none>" {
		t.Fatalf("changed = %s, vector %s", jsonx.MarshalString(o), vecOf(t, db, id))
	}
}

// A run that finds no embedding model, or a failing one, compares by words
// and stores the text.
func TestExtractFindByWords(t *testing.T) {
	for _, c := range []struct {
		name string
		f    *fakeEmbed
		text string
	}{{"no provider", &fakeEmbed{noProvider: true}, "User has bees"}, {"failing", &fakeEmbed{}, "boom"}} {
		db := routetest.DB(t, writeSchema)
		s := wordsService(db, c.f)
		putMemory(t, db, "m1", "User has bees", `{}`)
		putMemory(t, db, "m2", "boom", `{}`)
		r := &memoryRun{s: s, db: db, byWords: c.f.noProvider}
		emb, ms, err := r.find(context.Background(), c.text, 5, 0.3, false)
		if err != nil || emb != nil || len(ms) != 1 || ms[0].content != c.text || !r.byWords {
			t.Fatalf("%s: %v %v %v", c.name, emb, ms, err)
		}
	}
}

// The turn is not marked as extracted when no model could be asked.
func TestAfterTurnWithoutAModel(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	t.Setenv("ALMA_PLUGINS_DIR", t.TempDir())
	db := routetest.DB(t, g322Schema+`
ALTER TABLE chat_threads ADD COLUMN is_incognito INTEGER;
ALTER TABLE chat_threads ADD COLUMN model TEXT;
ALTER TABLE chat_threads ADD COLUMN updated_at TEXT;
ALTER TABLE chat_threads ADD COLUMN metadata TEXT;
CREATE TABLE chat_messages (id TEXT PRIMARY KEY, thread_id TEXT, metadata TEXT);`)
	llm := mockllm.New()
	t.Cleanup(llm.Close)
	dbf := func() *sql.DB { return db }
	s := wordsService(db, &fakeEmbed{noProvider: true})
	s.Gen = &toolgen.Service{DB: dbf, Net: &providers.Streamer{DB: dbf}}
	asked := false
	in := TurnMemory{ThreadID: "t1", MessageID: "a1", HostZone: "UTC", TimeSamples: []string{"4:05:06 AM", "3:04:05 PM"}, Messages: func(context.Context, string) ([]TurnMessage, error) {
		asked = true
		return nil, nil
	}}
	toolmodel.SetPluginsEmpty(func() bool { return true })
	t.Cleanup(func() { toolmodel.SetPluginsEmpty(nil) })
	patch, err := s.AfterTurn(context.Background(), in)
	if err != nil || patch != nil || asked {
		t.Fatalf("patch %v, err %v, asked %v", patch, err, asked)
	}
	// The chat's own model does it once its provider is there.
	if _, err := db.Exec(`INSERT INTO providers (id, name, type, api_key, base_url, created_at, updated_at) VALUES ('p1', 'P', 'custom', 'k', ?, 'c', 'u')`, llm.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE chat_threads SET model = 'p1:m' WHERE id = 't1'`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AfterTurn(context.Background(), in); !asked {
		t.Fatalf("the chat's model was not used: %v", err)
	}
}

func TestAfterTurnSkipsHiddenBotRoomLane(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	t.Setenv("ALMA_PLUGINS_DIR", t.TempDir())
	db := routetest.DB(t, g322Schema+`
ALTER TABLE chat_threads ADD COLUMN model TEXT;
ALTER TABLE chat_threads ADD COLUMN updated_at TEXT;
ALTER TABLE chat_threads ADD COLUMN metadata TEXT;
CREATE TABLE chat_messages (id TEXT PRIMARY KEY, thread_id TEXT, metadata TEXT);`)
	dbFunc := func() *sql.DB { return db }
	s := wordsService(db, &fakeEmbed{noProvider: true})
	s.Gen = &toolgen.Service{DB: dbFunc, Net: &providers.Streamer{DB: dbFunc}}
	if _, err := db.Exec(`INSERT INTO chat_threads (id, metadata) VALUES ('lane', '{"botLane":{"botId":"bot-1","roomThreadId":"room"}}')`); err != nil {
		t.Fatal(err)
	}
	asked := false
	patch, err := s.AfterTurn(context.Background(), TurnMemory{
		ThreadID: "lane", MessageID: "message", HostZone: "UTC", TimeSamples: []string{"4:05:06 AM", "3:04:05 PM"},
		Messages: func(context.Context, string) ([]TurnMessage, error) {
			asked = true
			return []TurnMessage{{Role: "user"}}, nil
		},
	})
	if err != nil || patch == nil || patch.Val("memoryExtracted") != true || asked {
		t.Fatalf("patch %v, err %v, asked %v", patch, err, asked)
	}
}
