package livetranslate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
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

func str(s string) *string { return &s }

func strs(v []*string) []any {
	out := make([]any, len(v))
	for i, s := range v {
		if s != nil {
			out[i] = *s
		}
	}
	return out
}

func eq(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: got %#v, want %#v", what, got, want)
	}
}

type rigT struct {
	tr    *Translator
	db    *sql.DB
	mu    sync.Mutex
	calls [][]string
	lines []string
}

// rig is the etest's rig: settings {target zh-Hans, model p:cheap}, the
// model answering answer(blocks) (nil answer: it throws).
func rig(t *testing.T, answer func([]string) []any) *rigT {
	r := &rigT{db: routetest.DB(t, "")}
	r.tr = &Translator{
		DB:       func() *sql.DB { return r.db },
		Settings: func() (Settings, error) { return Settings{Target: "zh-Hans", Model: "p:cheap"}, nil },
		Prepare: func(_ context.Context, model string) (Call, error) {
			if model != "p:cheap" {
				t.Errorf("model %q", model)
			}
			return func(_ context.Context, _, prompt string) (*string, *string, error) {
				v, err := jsonx.Parse([]byte(prompt))
				if err != nil {
					t.Fatal(err)
				}
				var blocks []string
				for _, b := range v.([]any) {
					blocks = append(blocks, b.(string))
				}
				r.mu.Lock()
				r.calls = append(r.calls, blocks)
				r.mu.Unlock()
				a := answer(blocks)
				if a == nil {
					return nil, nil, errors.New("provider down")
				}
				return str(jsonx.MarshalString(a)), str("p:cheap"), nil
			}, nil
		},
		Logf: func(f string, args ...any) {
			r.mu.Lock()
			r.lines = append(r.lines, fmt.Sprintf(f, args...))
			r.mu.Unlock()
		},
	}
	return r
}

func prefixed(p string) func([]string) []any {
	return func(blocks []string) []any {
		out := make([]any, len(blocks))
		for i, b := range blocks {
			out[i] = p + b
		}
		return out
	}
}

func (r *rigT) last() string { return r.lines[len(r.lines)-1] }

func TestG192CacheAndBatch(t *testing.T) {
	r := rig(t, prefixed("译:"))
	ctx := context.Background()
	first, err := r.tr.Translate(ctx, []string{"Hello there.", "## Plan", "Hello there."}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "first", strs(first.Translations), []any{"译:Hello there.", "译:## Plan", "译:Hello there."})
	if first.Hits != 0 || first.Model == nil || *first.Model != "p:cheap" {
		t.Fatalf("hits %d model %v", first.Hits, first.Model)
	}
	eq(t, "calls", r.calls, [][]string{{"Hello there.", "## Plan"}})
	again, _ := r.tr.Translate(ctx, []string{"## Plan", "Hello there."}, "", "")
	eq(t, "again", strs(again.Translations), []any{"译:## Plan", "译:Hello there."})
	if again.Hits != 2 || len(r.calls) != 1 || again.Model != nil {
		t.Fatalf("hits %d calls %d", again.Hits, len(r.calls))
	}
	if !strings.Contains(r.last(), "2 block(s) auto → zh-Hans: 0 not to translate, 2 cache hit(s), 0 translated, 0 shared, 0 failed, ") {
		t.Fatalf("log: %s", r.last())
	}
	var model string
	if err := r.db.QueryRow(`SELECT model FROM live_translations WHERE key = ?`, CacheKey("zh-Hans", "## Plan")).Scan(&model); err != nil || model != "p:cheap" {
		t.Fatalf("row: %q %v", model, err)
	}
}

func TestG192SharesARunningCall(t *testing.T) {
	gate, started := make(chan struct{}), make(chan struct{}, 2)
	var mu sync.Mutex
	calls := 0
	db := routetest.DB(t, "")
	tr := &Translator{
		DB:       func() *sql.DB { return db },
		Settings: func() (Settings, error) { return Settings{}, nil },
		Prepare: func(_ context.Context, model string) (Call, error) {
			return func(_ context.Context, _, prompt string) (*string, *string, error) {
				mu.Lock()
				calls++
				mu.Unlock()
				started <- struct{}{}
				<-gate
				return str(`["T One block."]`), nil, nil
			}, nil
		},
		Logf: func(string, ...any) {},
	}
	var wg sync.WaitGroup
	res := make([]*Result, 2)
	run := func(n int) {
		defer wg.Done()
		r, err := tr.Translate(context.Background(), []string{"One block."}, "", "")
		if err != nil {
			t.Error(err)
		}
		res[n] = r
	}
	wg.Add(1)
	go run(0)
	<-started
	wg.Add(1)
	go run(1)
	// The second request finds the first's call in flight.
	for {
		tr.mu.Lock()
		n := len(tr.inflight)
		tr.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	close(gate)
	wg.Wait()
	for _, r := range res {
		eq(t, "shared", strs(r.Translations), []any{"T One block."})
	}
	if calls != 1 {
		t.Fatalf("%d calls", calls)
	}
}

func TestG192FailureAndLength(t *testing.T) {
	fail := true
	r := rig(t, func(b []string) []any {
		if fail {
			return nil
		}
		return prefixed("ok ")(b)
	})
	ctx := context.Background()
	got, _ := r.tr.Translate(ctx, []string{"Some prose."}, "", "")
	eq(t, "fail", strs(got.Translations), []any{nil})
	fail = false
	got, _ = r.tr.Translate(ctx, []string{"Some prose."}, "", "")
	eq(t, "ok", strs(got.Translations), []any{"ok Some prose."})
	if len(r.calls) != 2 {
		t.Fatalf("%d calls", len(r.calls))
	}

	short := rig(t, func([]string) []any { return []any{"only one"} })
	got, _ = short.tr.Translate(ctx, []string{"First.", "Second."}, "", "")
	eq(t, "short", strs(got.Translations), []any{nil, nil})
	var n int
	if err := short.db.QueryRow(`SELECT COUNT(*) FROM live_translations`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows %d %v", n, err)
	}
}

func TestG192KeysAndParsing(t *testing.T) {
	if CacheKey("zh-Hans", " Hi. ") != CacheKey("zh-Hans", "Hi.") || CacheKey("ja", "Hi.") == CacheKey("zh-Hans", "Hi.") {
		t.Fatal("cache key")
	}
	// The same digest as node:crypto.
	if k := CacheKey("zh-Hans", "Hi."); k != "20496079078ae7993a09e6df00bcbcc6b970c4f5" {
		t.Fatal(k)
	}
	eq(t, "fenced", strs(ParseTranslations(str("```json\n[\"a\",\"b\"]\n```"), 2)), []any{"a", "b"})
	eq(t, "chatty", strs(ParseTranslations(str(`Here you go: ["a","b"]`), 2)), []any{"a", "b"})
	if ParseTranslations(str(`["a"]`), 2) != nil || ParseTranslations(nil, 1) != nil || ParseTranslations(str(`[1`), 2) != nil {
		t.Fatal("strict")
	}
	eq(t, "blank", strs(ParseTranslations(str(`["a", ""]`), 2)), []any{"a", nil})
	eq(t, "plain", strs(ParseTranslations(str("Just this."), 1)), []any{"Just this."})
	if TargetName("xx") != targets["zh-Hans"] || TargetName("ja") != "Japanese" {
		t.Fatal("target name")
	}
}

func TestG192SkipsAndSources(t *testing.T) {
	r := rig(t, prefixed("译:"))
	ctx := context.Background()
	got, _ := r.tr.Translate(ctx, []string{"I fixed the flaky test.", "我已经修好了这个测试，原因是菜单动画还没结束。", "```ts\nfoo()\n```"}, "", "")
	eq(t, "translations", strs(got.Translations), []any{"译:I fixed the flaky test.", nil, nil})
	eq(t, "skipped", got.Skipped, []bool{false, true, true})
	eq(t, "calls", r.calls, [][]string{{"I fixed the flaky test."}})
	if !strings.Contains(r.last(), "3 block(s) auto → zh-Hans: 2 not to translate, 0 cache hit(s), 1 translated by p:cheap, 0 shared, 0 failed") {
		t.Fatalf("log: %s", r.last())
	}

	r = rig(t, prefixed("訳:"))
	mixed := []string{"The menu animates in for a quarter second.", "这一段是中文说明。", "La prueba falla porque el menú no está listo."}
	en, _ := r.tr.Translate(ctx, mixed, "ja", "en")
	eq(t, "en", en.Skipped, []bool{false, true, true})
	eq(t, "calls", r.calls, [][]string{{"The menu animates in for a quarter second."}})
	same, _ := r.tr.Translate(ctx, mixed, "zh-Hans", "zh-Hans")
	eq(t, "same", same.Skipped, []bool{true, true, true})
	if len(r.calls) != 1 {
		t.Fatalf("%d calls", len(r.calls))
	}
	if _, err := r.tr.Translate(ctx, mixed, "constructor", ""); !errors.Is(err, httpx.ErrDefer) {
		t.Fatalf("proto target: %v", err)
	}
}

const schema = `
CREATE TABLE providers (id TEXT PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL, models TEXT NOT NULL DEFAULT '[]',
 available_models TEXT NOT NULL DEFAULT '[]', api_key TEXT NOT NULL, base_url TEXT, api_version TEXT, is_response_api INTEGER,
 use_max_completion_tokens INTEGER, custom_headers TEXT, enabled INTEGER NOT NULL DEFAULT 1, acp_args TEXT,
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

func setup(t *testing.T, settings string) *fixture {
	t.Helper()
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	t.Setenv("ALMA_PLUGINS_DIR", t.TempDir())
	f := &fixture{db: routetest.DB(t, schema), reg: router.New(""), llm: mockllm.New()}
	t.Cleanup(f.llm.Close)
	dbf := func() *sql.DB { return f.db }
	(&Service{DB: dbf, Gen: &toolgen.Service{DB: dbf, Net: &providers.Streamer{DB: dbf},
		Internal: ai.Internal{RetrySleep: func(context.Context, time.Duration) error { return nil }}}}).Register(f.reg)
	if _, err := f.db.Exec(`INSERT INTO providers (id, name, type, api_key, base_url, created_at, updated_at) VALUES ('p1', 'Mock', 'custom', 'k', ?, 'c', 'u')`, f.llm.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	if settings != "" {
		if _, err := f.db.Exec(`INSERT INTO app_settings (id, settings_data) VALUES ('default', ?)`, settings); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func TestG192ModelRoute(t *testing.T) {
	for _, c := range []struct{ settings, want string }{
		{`{"liveTranslation":{"model":"p1:fast"}}`, `{"model":"p1:fast","from":"liveTranslation","label":"Mock:fast"}`},
		{`{"liveTranslation":{"model":""},"toolModel":{"model":"p1:m"}}`, `{"model":"p1:m","from":"toolModel","label":"Mock:m"}`},
		{`{"toolModel":{"model":"ghost:m"}}`, `{"model":"ghost:m","from":"toolModel","label":"ghost:m"}`},
		{`{"toolModel":{"model":"nocolon"}}`, `{"model":"nocolon","from":"toolModel","label":null}`},
	} {
		f := setup(t, c.settings)
		if got := jsonx.MarshalString(routetest.Obj(t, f.reg, "GET", "/api/translate/live/model", "", 200)); got != c.want {
			t.Errorf("%s: %s", c.settings, got)
		}
	}
	f := setup(t, `{"liveTranslation":{"model":7}}`)
	if _, err := routetest.Do(t, f.reg, "GET", "/api/translate/live/model", ""); !errors.Is(err, httpx.ErrDefer) {
		t.Fatalf("non-string model: %v", err)
	}
}

const live = "/api/translate/live"

func TestG192TranslateRoute(t *testing.T) {
	f := setup(t, `{"liveTranslation":{"target":"ja"},"toolModel":{"model":"p1:m"}}`)
	f.llm.SetDefault(mockllm.Reply{Text: "```json\n[\"こんにちは。\",\"計画\",\"\"]\n```"})
	got := routetest.Obj(t, f.reg, "POST", live, `{"segments":["Hello there.","## Plan","这是中文。"]}`, 200)
	if s := jsonx.MarshalString(got); s != `{"translations":["こんにちは。","計画",null],"skipped":[false,false,false],"hits":0,"model":"p1:m"}` {
		t.Fatalf("answer: %s", s)
	}
	reqs := f.llm.RequestsOf(mockllm.KindChat)
	if len(reqs) != 1 {
		t.Fatalf("%d requests", len(reqs))
	}
	body := string(reqs[0].Body)
	if !strings.Contains(body, `into Japanese for a reader`) || !strings.Contains(body, `[\"Hello there.\",\"## Plan\",\"这是中文。\"]`) {
		t.Fatalf("request: %s", body)
	}
	// Again: all three from the cache but the one the model gave nothing for.
	f.llm.SetDefault(mockllm.Reply{Text: "中文的翻訳"})
	got = routetest.Obj(t, f.reg, "POST", live, `{"segments":["## Plan","这是中文。"," Hello there. "]}`, 200)
	if s := jsonx.MarshalString(got); s != `{"translations":["計画","中文的翻訳","こんにちは。"],"skipped":[false,false,false],"hits":2,"model":"p1:m"}` {
		t.Fatalf("again: %s", s)
	}

	// The model failing: nulls, nothing cached.
	f.llm.SetDefault(mockllm.Reply{Status: 500, ErrorMessage: "down"})
	got = routetest.Obj(t, f.reg, "POST", live, `{"segments":["Brand new prose."],"target":" ja "}`, 200)
	if s := jsonx.MarshalString(got); s != `{"translations":[null],"skipped":[false],"hits":0,"model":null}` {
		t.Fatalf("failure: %s", s)
	}
}

func TestG192NoModel(t *testing.T) {
	f := setup(t, `{"toolModel":{"model":"ghost:m"}}`)
	got := routetest.Obj(t, f.reg, "POST", live, `{"segments":["Some prose."]}`, 200)
	if s := jsonx.MarshalString(got); s != `{"translations":[null],"skipped":[false],"hits":0,"model":"ghost:m"}` {
		t.Fatalf("missing provider: %s", s)
	}
	if n := len(f.llm.RequestsOf(mockllm.KindChat)); n != 0 {
		t.Fatalf("%d requests", n)
	}
}

func TestG192BadRequests(t *testing.T) {
	f := setup(t, `{"toolModel":{"model":"p1:m"}}`)
	for _, body := range []string{``, `{}`, `{"segments":[]}`, `{"segments":"x"}`, `{"segments":["a"," "]}`, `{"segments":["a",3]}`} {
		if e := routetest.Obj(t, f.reg, "POST", live, body, 400); e.Val("error") != "segments must be non-empty strings" {
			t.Errorf("%q: %s", body, jsonx.MarshalString(e))
		}
	}
	many := `{"segments":[` + strings.TrimSuffix(strings.Repeat(`"a",`, MaxSegments+1), ",") + `]}`
	big := `{"segments":["` + strings.Repeat("好", MaxChars/2) + `","` + strings.Repeat("好", MaxChars/2+1) + `"]}`
	for _, body := range []string{many, big} {
		if e := routetest.Obj(t, f.reg, "POST", live, body, 413); e.Val("error") != "too much text in one request" {
			t.Errorf("413: %s", jsonx.MarshalString(e))
		}
	}
}

func TestG192Defers(t *testing.T) {
	f := setup(t, `{"toolModel":{"model":"plugin:pl:prov:m"}}`)
	for _, body := range []string{`nope`, `[1]`, `{"segments":["\ud83d x"]}`, `{"segments":["Some prose."]}`,
		`{"segments":["Some prose."],"target":"` + strings.Repeat("a", 15) + `😀"}`} {
		if _, err := routetest.Do(t, f.reg, "POST", live, body); !errors.Is(err, httpx.ErrDefer) {
			t.Errorf("%q: want defer, got %v", body, err)
		}
	}
	// Already-Chinese blocks never reach the model: answered in Go even
	// with a plugin model.
	got := routetest.Obj(t, f.reg, "POST", live, `{"segments":["这是中文。"]}`, 200)
	if s := jsonx.MarshalString(got); s != `{"translations":[null],"skipped":[true],"hits":0,"model":null}` {
		t.Fatalf("skipped: %s", s)
	}
	g := setup(t, `{"liveTranslation":{"target":5}}`)
	if _, err := routetest.Do(t, g.reg, "POST", live, `{"segments":["Some prose."]}`); !errors.Is(err, httpx.ErrDefer) {
		t.Errorf("non-string target: %v", err)
	}
}

func TestG192ModelOverrideFreshForce(t *testing.T) {
	f := setup(t, `{"toolModel":{"model":"p1:default"}}`)
	f.llm.SetDefault(mockllm.Reply{Text: `["默认译文"]`})
	first := routetest.Obj(t, f.reg, "POST", live, `{"segments":["Hello world."]}`, 200)
	if s := jsonx.MarshalString(first); s != `{"translations":["默认译文"],"skipped":[false],"hits":0,"model":"p1:default"}` {
		t.Fatalf("first: %s", s)
	}

	// Explicit model + fresh bypasses default cache and calls the requested model.
	f.llm.SetDefault(mockllm.Reply{Text: `["快速模型译文"]`})
	second := routetest.Obj(t, f.reg, "POST", live, `{"segments":["Hello world."],"model":"p1:fast","fresh":true}`, 200)
	if s := jsonx.MarshalString(second); s != `{"translations":["快速模型译文"],"skipped":[false],"hits":0,"model":"p1:fast"}` {
		t.Fatalf("override: %s", s)
	}

	// force: true translates code/identifier blocks instead of skipping them.
	f.llm.SetDefault(mockllm.Reply{Text: `["强制译文"]`})
	forced := routetest.Obj(t, f.reg, "POST", live, `{"segments":["needs_extension_load: false"],"model":"p1:fast","fresh":true,"force":true}`, 200)
	if s := jsonx.MarshalString(forced); s != `{"translations":["强制译文"],"skipped":[false],"hits":0,"model":"p1:fast"}` {
		t.Fatalf("forced: %s", s)
	}

	// Default cache was not overwritten by explicit model override.
	cached := routetest.Obj(t, f.reg, "POST", live, `{"segments":["Hello world."]}`, 200)
	if s := jsonx.MarshalString(cached); s != `{"translations":["默认译文"],"skipped":[false],"hits":1,"model":null}` {
		t.Fatalf("cached default: %s", s)
	}
	reqs := f.llm.RequestsOf(mockllm.KindChat)
	if len(reqs) != 3 {
		t.Fatalf("want 3 LLM requests, got %d", len(reqs))
	}
	if !strings.Contains(string(reqs[0].Body), `"model":"default"`) || !strings.Contains(string(reqs[1].Body), `"model":"fast"`) || !strings.Contains(string(reqs[2].Body), `"model":"fast"`) {
		t.Fatalf("unexpected model bodies: [0]=%s [1]=%s [2]=%s", reqs[0].Body, reqs[1].Body, reqs[2].Body)
	}
}
