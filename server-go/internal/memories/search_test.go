package memories

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/sqlitevec"
)

type searchEnv struct {
	db       *sql.DB
	reg      *router.Registry
	f        *fakeEmbed
	rewrites []string
	rewrite  func(q string) (string, error)
	eight    bool // embed every text as 8 dims
}

func ssetup(t *testing.T) *searchEnv {
	e := &searchEnv{db: routetest.DB(t, writeSchema+`CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL);`), f: &fakeEmbed{}, reg: router.New("")}
	e.rewrite = func(q string) (string, error) { return "rw " + q, nil }
	embed := func(ctx context.Context, text *string) (*nodebridge.MemoryEmbedding, error) {
		if e.eight && text != nil {
			e.f.calls = append(e.f.calls, *text)
			return &nodebridge.MemoryEmbedding{JSON: "[1,2,3,4,5,6,7,8]", Dims: 8}, nil
		}
		return e.f.embed(ctx, text)
	}
	(&Service{
		DB:    func() *sql.DB { return e.db },
		Ready: func(context.Context) (bool, error) { return true, nil },
		Embed: embed,
		Rewrite: func(_ context.Context, q string) (string, error) {
			e.rewrites = append(e.rewrites, q)
			return e.rewrite(q)
		},
	}).Register(e.reg)
	return e
}

func (e *searchEnv) add(t *testing.T, body string) string {
	t.Helper()
	return routetest.Obj(t, e.reg, "POST", "/api/memories", body, 201).Val("id").(string)
}

func (e *searchEnv) search(t *testing.T, body string) *jsonx.Object {
	t.Helper()
	return routetest.Obj(t, e.reg, "POST", "/api/memories/search", body, 200)
}

func resultIDs(o *jsonx.Object) []string {
	var out []string
	for _, r := range o.Val("results").([]any) {
		out = append(out, r.(*jsonx.Object).Val("id").(string))
	}
	return out
}

func TestSearchInputs(t *testing.T) {
	e := ssetup(t)
	wantErr(t, e.reg, "POST", "/api/memories/search", `{}`, 400, `{"error":"Query is required"}`)
	wantErr(t, e.reg, "POST", "/api/memories/search", `{"query":" \n"}`, 400, `{"error":"Query is required"}`)
	wantErr(t, e.reg, "POST", "/api/memories/search", `{"query":["a"]}`, 400, `{"error":"Query is required"}`)
	for _, b := range []string{
		`{"query":"x","limit":"5"}`, `{"query":"x","limit":2.5}`, `{"query":"x","threshold":"0.5"}`,
		`{"query":"x","threadId":7}`, `{"query":"x","tags":"a"}`, `{"query":"x","tags":[1]}`,
		`[]`,
	} {
		wantWriteDefer(t, e.reg, "POST", "/api/memories/search", b)
	}
	// Falsy options are Node's defaults, not deferrals.
	o := e.search(t, `{"query":"x","limit":0,"threshold":null,"threadId":"","tags":[],"rewriteQuery":false}`)
	if jsonx.MarshalString(o) != `{"results":[],"originalQuery":"x"}` {
		t.Fatalf("empty search = %s", jsonx.MarshalString(o))
	}
	wantErr(t, e.reg, "POST", "/api/memories/search", `{"query":"boom","rewriteQuery":false}`, 500, `{"error":"Failed to search memories","details":"kaboom"}`)
	wantWriteDefer(t, e.reg, "POST", "/api/memories/search", `{"query":"weird","rewriteQuery":false}`)
	// Without a provider: Node's answer while nothing is stored, else words.
	e.f.noProvider = true
	wantErr(t, e.reg, "POST", "/api/memories/search", `{"query":"x"}`, 400, `{"error":"`+noProviderMsg+`"}`)
	if len(e.rewrites) != 0 {
		t.Fatalf("rewrote before the provider check: %v", e.rewrites)
	}
}

func TestCleanupDoesNotKeepTemporaryMemoryAlive(t *testing.T) {
	e := ssetup(t)
	id := e.add(t, `{"content":"Book the ferry","metadata":{"durability":"temporary"}}`)
	if _, err := e.db.Exec(`UPDATE memories SET created_at = '2020-01-01T00:00:00.000Z' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r := &memoryRun{s: wordsService(e.db, e.f), db: e.db}
	for _, byWords := range []bool{false, true} {
		r.byWords = byWords
		_, candidates, err := r.find(ctx, "Book the ferry", 5, 0.3, false)
		if err != nil || r.byWords != byWords || len(candidates) != 1 || candidates[0].id != id {
			t.Fatalf("dedup byWords=%v: %v, %v", byWords, candidates, err)
		}
		found, err := r.deletable(ctx, "Book the ferry", 20, 0.3)
		if err != nil || len(found) != 1 || found[0].id != id {
			t.Fatalf("cleanup byWords=%v: %v, %v", byWords, found, err)
		}
	}
	sleep := &Sleep{svc: r.s, dry: &dryReport{}}
	if n, err := sleep.layer1Expired(ctx, "preview", 60); err != nil || n != 1 {
		t.Fatalf("expired after cleanup: %v, %v", n, err)
	}
	e.search(t, `{"query":"Book the ferry","rewriteQuery":false}`)
	if n, err := sleep.layer1Expired(ctx, "preview", 60); err != nil || n != 0 {
		t.Fatalf("expired after recall: %v, %v", n, err)
	}
}

func TestSearchResults(t *testing.T) {
	e := ssetup(t)
	if _, err := e.db.Exec(`INSERT INTO chat_threads (id) VALUES ('t2')`); err != nil {
		t.Fatal(err)
	}
	// Vectors are [len, .5, .25, 1]: a query of the same length scores 1.
	a := e.add(t, `{"content":"aaaa","threadId":"t1","metadata":{"tags":["x"]}}`)
	b := e.add(t, `{"content":"bbbbbbbbbbbb","threadId":"t1","metadata":{"tags":["y","x"]}}`)
	c := e.add(t, `{"content":"cc","threadId":"t2","metadata":{"tags":["y"]}}`)
	before := routetest.Obj(t, e.reg, "GET", "/api/memories/"+a, "", 200)

	o := e.search(t, `{"query":" qqqq ","rewriteQuery":false}`)
	if got := strings.Join(resultIDs(o), ","); got != strings.Join([]string{a, b, c}, ",") {
		t.Fatalf("order %s, want a b c", got)
	}
	r0 := o.Val("results").([]any)[0].(*jsonx.Object)
	if s, _ := r0.Val("score").(float64); s < 0.99999 || o.Val("originalQuery") != "qqqq" {
		t.Fatalf("first = %s", jsonx.MarshalString(o))
	}
	if jsonx.MarshalString(r0.Val("metadata")) != jsonx.MarshalString(before.Val("metadata")) {
		t.Fatalf("result metadata %s, want the row as it was", jsonx.MarshalString(r0.Val("metadata")))
	}
	// The score is the native cosine of the stored f32 vectors.
	q := []float32{4, .5, .25, 1}
	want := 1 - float64(sqlitevec.Cosine([]float32{12, .5, .25, 1}, q)) // SQL: 1 - (double)f32
	if s := o.Val("results").([]any)[1].(*jsonx.Object).Val("score"); s != want {
		t.Fatalf("b score %v, want %v", s, want)
	}
	after := routetest.Obj(t, e.reg, "GET", "/api/memories/"+a, "", 200)
	meta := after.Val("metadata").(*jsonx.Object)
	if meta.Val("accessCount") != 1.0 || meta.Val("lastAccessedAt") != after.Val("updatedAt") {
		t.Fatalf("after search: %s", jsonx.MarshalString(after))
	}
	if keys := meta.Keys(); keys[len(keys)-1] != "lastAccessedAt" {
		t.Fatalf("metadata keys %v", keys)
	}

	cases := []struct{ body, want string }{
		{`{"query":"qqqq","rewriteQuery":false,"threadId":"t2"}`, c},
		{`{"query":"qqqq","rewriteQuery":false,"tags":["nope","y"]}`, b + "," + c},
		{`{"query":"qqqq","rewriteQuery":false,"limit":1}`, a},
		{`{"query":"qqqq","rewriteQuery":false,"limit":1,"threadId":"t2"}`, ""},
		{`{"query":"qqqq","rewriteQuery":false,"threshold":0.9999}`, a},
		{`{"query":"qqqq","rewriteQuery":false,"limit":-1,"threadId":"t1"}`, a + "," + b},
	}
	for _, tc := range cases {
		if got := strings.Join(resultIDs(e.search(t, tc.body)), ","); got != tc.want {
			t.Fatalf("%s: %s, want %s", tc.body, got, tc.want)
		}
	}
	if n := routetest.Obj(t, e.reg, "GET", "/api/memories/"+a, "", 200).Val("metadata").(*jsonx.Object).Val("accessCount"); n != 4.0 {
		t.Fatalf("a accessCount %v, want 4", n)
	}

	// A stored accessCount Node would concatenate stays Node's, unwritten.
	if _, err := e.db.Exec(`UPDATE memories SET metadata = '{"accessCount":"3"}' WHERE id = ?`, c); err != nil {
		t.Fatal(err)
	}
	wantWriteDefer(t, e.reg, "POST", "/api/memories/search", `{"query":"qqqq","rewriteQuery":false}`)
	if n := routetest.Obj(t, e.reg, "GET", "/api/memories/"+a, "", 200).Val("metadata").(*jsonx.Object).Val("accessCount"); n != 4.0 {
		t.Fatalf("a accessCount after the deferred search %v, want 4", n)
	}
	// A string metadata.tags is String#includes in Node.
	if _, err := e.db.Exec(`UPDATE memories SET metadata = '{"tags":"xy"}' WHERE id = ?`, c); err != nil {
		t.Fatal(err)
	}
	wantWriteDefer(t, e.reg, "POST", "/api/memories/search", `{"query":"qqqq","rewriteQuery":false,"tags":["x"]}`)

	// Stored vectors of another length: vec_distance_cosine's error.
	e.eight = true
	wantErr(t, e.reg, "POST", "/api/memories/search", `{"query":"qqqq","rewriteQuery":false}`, 500,
		`{"error":"Failed to search memories","details":"Vector dimension mistmatch. First vector has 4 dimensions, while the second has 8 dimensions."}`)
}

func TestSearchRewrite(t *testing.T) {
	e := ssetup(t)
	a := e.add(t, `{"content":"aaaaaaa"}`) // len 7 = len("rw qqqq")
	o := e.search(t, `{"query":" qqqq "}`)
	if jsonx.MarshalString(o.Val("originalQuery")) != `"qqqq"` || o.Val("rewrittenQuery") != "rw qqqq" {
		t.Fatalf("rewrite = %s", jsonx.MarshalString(o))
	}
	if got := resultIDs(o); len(got) != 1 || got[0] != a {
		t.Fatalf("rewritten search = %s", jsonx.MarshalString(o))
	}
	if strings.Join(e.rewrites, "|") != "qqqq" || e.f.calls[len(e.f.calls)-1] != "rw qqqq" {
		t.Fatalf("rewrites %v, embeds %v", e.rewrites, e.f.calls)
	}
	// Settings: memory.queryRewriting false turns it off; rewriteQuery wins.
	if _, err := e.db.Exec(`INSERT INTO app_settings VALUES ('default', '{"memory":{"queryRewriting":false}}')`); err != nil {
		t.Fatal(err)
	}
	if o := e.search(t, `{"query":"q"}`); o.Has("rewrittenQuery") {
		t.Fatalf("queryRewriting:false still rewrote: %s", jsonx.MarshalString(o))
	}
	if o := e.search(t, `{"query":"q","rewriteQuery":1}`); o.Val("rewrittenQuery") != "rw q" {
		t.Fatalf("rewriteQuery:1 = %s", jsonx.MarshalString(o))
	}
	if o := e.search(t, `{"query":"q","rewriteQuery":null}`); o.Has("rewrittenQuery") {
		t.Fatalf("rewriteQuery:null should use the setting: %s", jsonx.MarshalString(o))
	}
	// A rewrite that is Node's defers before embedding.
	e.rewrite = func(string) (string, error) { return "", httpx.ErrDefer }
	n := len(e.f.calls)
	wantWriteDefer(t, e.reg, "POST", "/api/memories/search", `{"query":"q","rewriteQuery":true}`)
	if len(e.f.calls) != n+1 { // the provider probe only
		t.Fatalf("embedded after a deferred rewrite: %v", e.f.calls[n:])
	}
}

func TestQueryVector(t *testing.T) {
	if v, ok := queryVector(`[1,-0.5,3e38]`); !ok || len(v) != 3 || v[1] != -0.5 {
		t.Fatalf("plain = %v %v", v, ok)
	}
	for _, s := range []string{`[]`, `[1e39]`, `[1e-310]`, `["1"]`, `{}`, `[1,null]`} {
		if _, ok := queryVector(s); ok {
			t.Fatalf("%s accepted", s)
		}
	}
}
