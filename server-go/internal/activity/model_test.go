package activity

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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

// B87b: the routes that call the tool model, against mockllm.

const modelSchema = schema + `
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

type mfixture struct {
	*fixture
	svc    *Service
	llm    *mockllm.Server
	mu     sync.Mutex
	pushes []string
}

func setupModel(t *testing.T, toolModel string) *mfixture {
	t.Helper()
	llm := mockllm.New()
	t.Cleanup(llm.Close)
	f := &mfixture{fixture: &fixture{db: routetest.DB(t, modelSchema), st: &State{Store: true}, ensure: new(int)}, llm: llm}
	f.now = time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local)
	f.reg = router.New("")
	dbf := func() *sql.DB { return f.db }
	f.svc = &Service{
		DB: dbf,
		State: func(_ context.Context, ensure bool) (State, error) {
			if ensure {
				*f.ensure++
			}
			return *f.st, nil
		},
		Now: func() time.Time { return f.now },
		Model: Model{
			Tool: &toolgen.Service{DB: dbf, Net: &providers.Streamer{DB: dbf},
				Internal: ai.Internal{RetrySleep: func(context.Context, time.Duration) error { return nil }}},
			MemoryPush: func(_ context.Context, body json.RawMessage) error {
				f.mu.Lock()
				f.pushes = append(f.pushes, string(body))
				f.mu.Unlock()
				return nil
			},
		},
	}
	f.svc.Register(f.reg)
	f.exec(t, `INSERT INTO providers (id, name, type, api_key, base_url, created_at, updated_at) VALUES ('p1', 'P', 'custom', 'k', ?, 'c', 'u')`, llm.URL+"/v1")
	if toolModel != "" {
		f.exec(t, `INSERT INTO app_settings (id, settings_data) VALUES ('default', ?)`, `{"toolModel":{"model":"`+toolModel+`"}}`)
	}
	return f
}

func (f *mfixture) analyze(t *testing.T, id string) map[string]any {
	t.Helper()
	b := jsonx.Marshal(routetest.Want(t, f.reg, "POST", "/api/activity-recorder/sessions/"+id+"/analyze", "{}", 200))
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func (f *mfixture) waitPushes(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		f.mu.Lock()
		got := append([]string(nil), f.pushes...)
		f.mu.Unlock()
		if len(got) >= n || time.Now().After(deadline) {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (f *mfixture) prompts() []string {
	var out []string
	for _, r := range f.llm.RequestsOf(mockllm.KindChat) {
		out = append(out, string(r.Body))
	}
	return out
}

// t0 is 2026-11-10T10:00:00Z.
const t0 = 1794304800000

func (f *mfixture) richSession(t *testing.T, id string) {
	t.Helper()
	f.exec(t, `INSERT INTO activity_sessions (id, started_at, ended_at, duration_ms, app_names, event_count, snapshot_count, analysis_status, created_at, updated_at)
		VALUES (?, ?, ?, 120000, '["Code","Safari"]', 25, 4, 'pending', 1, 1)`, id, t0, t0+120000)
	ev := func(n int, kind, app, data string) {
		var a any
		if app != "" {
			a = app
		}
		f.exec(t, `INSERT INTO activity_events (id, session_id, timestamp, kind, app_name, data, created_at) VALUES (?, ?, ?, ?, ?, ?, 1)`,
			id+"-e"+string(rune('a'+n)), id, t0+int64(n)*1000, kind, a, data)
	}
	ev(0, "app_focus", "Code", `{}`)
	ev(1, "window_title", "Code", `{"title":"  main.go — alma  "}`)
	ev(2, "window_title", "Code", `{"title":"main.go — alma"}`) // a repeat
	ev(3, "click", "", `{}`)
	ev(4, "browser_visit", "Safari", `{"url":"https://github.com/yetone/alma/pull/42","title":" Port analyzer "}`)
	ev(5, "browser_visit", "Safari", `{"url":"https://github.com/yetone/alma/pull/42","title":"again"}`)
	ev(6, "keypress", "Code", `{}`)
	ev(7, "scroll", "Code", `{}`)
	ocr := func(n int, text string) {
		f.exec(t, `INSERT INTO activity_ocr_frames (id, snapshot_id, session_id, text, created_at) VALUES (?, 'snap', ?, ?, ?)`,
			id+"-o"+string(rune('a'+n)), id, text, n)
	}
	ocr(0, "  func processSession(ctx context.Context) error  ")
	ocr(1, "func processSession(ctx context.Context) error") // near-duplicate: dropped
	ocr(2, "   ")
	ocr(3, "PR #42 Port the analyzer to Go 端口")
}

func TestAnalyzeThresholdAndUndecidedModel(t *testing.T) {
	f := setupModel(t, "")
	f.exec(t, `DELETE FROM providers`) // nothing to auto-detect
	f.exec(t, `INSERT INTO activity_sessions (id, started_at, ended_at, duration_ms, event_count, snapshot_count, created_at, updated_at)
		VALUES ('tiny-session', 1, 2, 1000, 3, 1, 1, 1), ('big-session', 1, 60002, 60001, 3, 1, 1, 1)`)
	got := f.analyze(t, "tiny-s") // the prefix lookup
	if got["id"] != "tiny-session" || got["analysisStatus"] != "skipped" || got["analysisDescription"] != "Below threshold — not analyzed." ||
		got["analysisTitle"] != nil || got["analyzedAt"] != float64(f.now.UnixMilli()) || got["updatedAt"] != float64(f.now.UnixMilli()) {
		t.Fatalf("%v", got)
	}
	// No tool model and nothing to auto-detect: Node's plugin providers
	// decide, so Node answers, and nothing was written.
	if _, err := routetest.Do(t, f.reg, "POST", "/api/activity-recorder/sessions/big-session/analyze", "{}"); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal(err)
	}
	var st string
	_ = f.db.QueryRow(`SELECT analysis_status FROM activity_sessions WHERE id = 'big-session'`).Scan(&st)
	if st != "pending" {
		t.Fatal(st)
	}
	if b := string(jsonx.Marshal(routetest.Want(t, f.reg, "POST", "/api/activity-recorder/sessions/nope/analyze", "{}", 200))); b != "null" {
		t.Fatal(b)
	}
	if n := *f.ensure; n != 3 {
		t.Fatal("ensure", n)
	}
	if len(f.prompts()) != 0 {
		t.Fatal("a model call")
	}
	// Not initialized: Node answers.
	f.st.Store = false
	if _, err := routetest.Do(t, f.reg, "POST", "/api/activity-recorder/sessions/big-session/analyze", "{}"); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal(err)
	}
}

func TestAnalyzeWorth(t *testing.T) {
	f := setupModel(t, "p1:m1")
	f.richSession(t, "rich-session")
	title := strings.Repeat("t", 159) + "😀"    // .slice(0, 160) cuts the pair
	topic := strings.Repeat("x", 39) + "😀tail" // .slice(0, 40) cuts the pair
	reply := map[string]any{
		"worth": 1, "title": title, "description": "Ported the analyzer.", "worthKnowledge": true, "isMeeting": 0,
		"project": "  alma  ", "topics": []any{" go ", topic, 3, "", "a", "b", "c", "d"},
		"highlights": []any{"h1", "h2", "h3", "h4"},
		"entities": map[string]any{
			"prs":    []any{map[string]any{"label": " #42 ", "ref": " ", "repo": "yetone/alma", "url": " https://x"}, map[string]any{"label": "  "}, "str"},
			"people": []any{map[string]any{"handle": "@yetone", "name": " Ye "}},
			"urls":   []any{"https://alma.now", "ftp://x", " http://y "},
		},
		"memoryCandidates": []any{
			map[string]any{"type": " Project ", "content": " Alma ports its server to Go ", "why": "  "},
			map[string]any{"type": "user", "content": "Prefers terse reports", "why": " stated "},
			map[string]any{"type": "other", "content": "dropped"},
			map[string]any{"type": "user", "content": "   "},
		},
	}
	b, _ := json.Marshal(reply)
	f.llm.SetDefault(mockllm.Reply{Text: "Here:\n```json\n" + string(b) + "\n```"})
	got := f.analyze(t, "rich-session")

	// The TEXT column holds the lone \ud83d as ED A0 BD, which reads back as
	// three U+FFFD.
	wantTitle := strings.Repeat("t", 159) + "���"
	if got["analysisStatus"] != "analyzed" || got["analysisTitle"] != wantTitle || got["analysisDescription"] != "Ported the analyzer." ||
		got["analysisModel"] != "p1:m1" || got["analysisError"] != nil || got["worthMemory"] != true || got["worthKnowledge"] != true ||
		got["isMeeting"] != false || got["project"] != "  alma  " {
		t.Fatalf("%v", got)
	}
	if s := mustJSON(got["topics"]); s != `["go","`+strings.Repeat("x", 39)+"�"+`","a","b","c"]` {
		t.Fatal("topics", s)
	}
	if s := mustJSON(got["highlights"]); s != `["h1","h2","h3"]` {
		t.Fatal("highlights", s)
	}
	// The JSON columns hold JSON.stringify's spelling (a lone \ud83d).
	var dbTopics, dbTitle, dbEntities string
	if err := f.db.QueryRow(`SELECT topics, analysis_title, entities FROM activity_sessions WHERE id = 'rich-session'`).Scan(&dbTopics, &dbTitle, &dbEntities); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dbTopics, `x\ud83d"`) || dbTitle != strings.Repeat("t", 159)+"\xed\xa0\xbd" {
		t.Fatalf("db topics %s title %q", dbTopics, dbTitle)
	}
	const wantEnts = `{"prs":[{"label":"#42","repo":"yetone/alma"}],"issues":[],"commits":[],"people":[{"handle":"@yetone","name":"Ye"}],` +
		`"identifiers":[],"repos":[],"versions":[],"events":[],"decisions":[],"urls":["https://alma.now","http://y"]}`
	if dbEntities != wantEnts {
		t.Fatalf("entities\n%s\n%s", dbEntities, wantEnts)
	}

	prompts := f.prompts()
	if len(prompts) != 1 {
		t.Fatal(len(prompts))
	}
	var req struct {
		Messages []struct{ Role, Content string } `json:"messages"`
	}
	if err := json.Unmarshal([]byte(prompts[0]), &req); err != nil || len(req.Messages) != 2 {
		t.Fatal(err, prompts[0])
	}
	if req.Messages[0].Content != analyzerSystem {
		t.Fatal("system prompt")
	}
	const wantPrompt = "Session rich-session\nStarted: 2026-11-10T10:00:00.000Z\nDuration: 120s\nApps: Code, Safari\nEvents: 25  Snapshots: 4\n\n" +
		"Event sample:\n10:00:00 [Code] focus\n10:00:03  click\n10:00:06 [Code] key\n10:00:07 [Code] scroll\n\n" +
		"Window titles (frontmost app state):\n10:00 [Code] main.go — alma\n\n" +
		"Browser visits (URL + tab title):\n10:00 https://github.com/yetone/alma/pull/42  —  Port analyzer\n\n" +
		"OCR text (deduped across frames):\nfunc processSession(ctx context.Context) error\n---\nPR #42 Port the analyzer to Go 端口"
	if req.Messages[1].Content != wantPrompt {
		t.Fatalf("prompt\n%q\n%q", req.Messages[1].Content, wantPrompt)
	}

	pushes := f.waitPushes(t, 1)
	const wantPush = `{"sessionId":"rich-session","project":null,"model":"p1:m1","candidates":[` +
		`{"type":"project","content":"Alma ports its server to Go"},{"type":"user","content":"Prefers terse reports","why":"stated"}]}`
	if len(pushes) != 1 || pushes[0] != wantPush {
		t.Fatalf("pushes %v", pushes)
	}
}

func TestAnalyzeNotWorthFailedAndParse(t *testing.T) {
	f := setupModel(t, "p1:m1")
	f.richSession(t, "nw-session")
	f.llm.SetDefault(mockllm.Reply{Text: `{"worth":false,"title":"","description":"meh","memoryCandidates":[{"type":"user","content":"x"}]}`})
	got := f.analyze(t, "nw-session")
	if got["analysisStatus"] != "not_worth" || got["analysisTitle"] != nil || got["analysisDescription"] != "meh" || got["worthMemory"] != false ||
		got["project"] != nil {
		t.Fatalf("%v", got)
	}
	if p := f.waitPushes(t, 1); len(p) != 0 {
		t.Fatal("not_worth pushed", p)
	}

	f.llm.SetDefault(mockllm.Reply{Text: "no json here"})
	got = f.analyze(t, "nw-session")
	if got["analysisStatus"] != "failed" || got["analysisError"] != "LLM did not return parseable JSON" || got["analysisModel"] != "p1:m1" ||
		got["analysisDescription"] != nil || got["entities"] == nil {
		t.Fatalf("%v", got)
	}

	f.llm.SetDefault(mockllm.Reply{Status: 400, ErrorMessage: "bad request from mock"})
	got = f.analyze(t, "nw-session")
	if got["analysisStatus"] != "failed" || !strings.Contains(str(got["analysisError"]), "bad request from mock") {
		t.Fatalf("%v", got)
	}

	// An unknown provider: getAIModelByProviderId → null.
	f.exec(t, `UPDATE app_settings SET settings_data = '{"toolModel":{"model":"gone:m1"}}'`)
	got = f.analyze(t, "nw-session")
	if got["analysisStatus"] != "skipped" || got["analysisError"] != nil || got["analysisModel"] != nil {
		t.Fatalf("%v", got)
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func str(v any) string { s, _ := v.(string); return s }

func TestParseAnalysis(t *testing.T) {
	for in, ok := range map[string]bool{
		"":                  false,
		"[1]":               false,
		"{":                 false,
		"x {\"worth\":1} y": true,
		"```JSON\n[]```":    false,
		"{} [] {}":          false, // "{} [] {}" is not JSON
		"{\"a\":[]}":        true,
		"{\"a\":1}junk}":    false,
	} {
		_, got, err := parseAnalysis(in)
		if err != nil || got != ok {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	p, ok, _ := parseAnalysis(`{"entities":[1],"project":"","title":7}`)
	if !ok || p.project == nil || len(*p.project) != 0 || len(p.title) != 0 || len(p.entities.Keys()) != 10 {
		t.Fatalf("%+v", p)
	}
	p, _, _ = parseAnalysis(`{"entities":"x"}`)
	if len(p.entities.Keys()) != 0 {
		t.Fatal(p.entities.Keys())
	}
}

func TestServeNode(t *testing.T) {
	f := setupModel(t, "")
	f.exec(t, `INSERT INTO activity_sessions (id, started_at, ended_at, duration_ms, created_at, updated_at) VALUES ('loop-session', 1, 2, 1, 1, 1)`)
	call := func(body string) (int, string) {
		w := httptest.NewRecorder()
		f.svc.ServeNode(w, httptest.NewRequest(http.MethodPost, NodeBridgePath, strings.NewReader(body)))
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	if c, b := call(`{"op":"process","sessionId":"loop-session"}`); c != 200 || b != `{"result":"skipped"}` {
		t.Fatal(c, b)
	}
	// The loop passes the exact id: no prefix match, and Node handles a miss.
	if c, b := call(`{"op":"process","sessionId":"loop-s"}`); c != 200 || b != `{"defer":true}` {
		t.Fatal(c, b)
	}
	if c, _ := call(`{"op":"other"}`); c != 400 {
		t.Fatal(c)
	}
	// A row Node would read differently defers before any write.
	f.exec(t, `INSERT INTO activity_sessions (id, started_at, app_names, created_at, updated_at) VALUES ('odd-session', 1, '[1]', 1, 1)`)
	if c, b := call(`{"op":"process","sessionId":"odd-session"}`); c != 200 || b != `{"defer":true}` {
		t.Fatal(c, b)
	}
	var st string
	_ = f.db.QueryRow(`SELECT analysis_status FROM activity_sessions WHERE id = 'odd-session'`).Scan(&st)
	if st != "pending" {
		t.Fatal(st)
	}
}

func TestSuggestions(t *testing.T) {
	f := setupModel(t, "p1:m1")
	now := f.now.UnixMilli()
	f.exec(t, `INSERT INTO activity_sessions (id, started_at, analysis_status, analysis_title, analysis_description, project, topics, highlights, created_at, updated_at)
		VALUES ('s-a', ?, 'analyzed', ' Port analyzer ', ' Moved processSession to Go ', 'alma', '["go","sqlite"]', '["shipped"]', 1, 1),
		       ('s-old', ?, 'analyzed', 'Ancient', NULL, NULL, '[]', '[]', 1, 1)`, now-1000, now-4*24*3600*1000)
	f.llm.SetDefault(mockllm.Reply{Text: "```json\n[\" Review PR #42 \", 3, \"\", \"" + strings.Repeat("y", 121) + "\", \"a\", \"b\", \"c\", \"d\"]\n```"})
	get := func(q string) string { return f.get(t, "/api/activity-recorder/suggestions"+q, 200) }
	const want = `{"suggestions":["Review PR #42","a","b","c","d"]}`
	if got := get(""); got != want {
		t.Fatal(got)
	}
	prompts := f.prompts()
	if len(prompts) != 1 || !strings.Contains(prompts[0], `- [alma] Port analyzer (go, sqlite) — shipped\n  Moved processSession to Go`) ||
		strings.Contains(prompts[0], "Ancient") {
		t.Fatal(prompts)
	}
	if got := get(""); got != want || len(f.prompts()) != 1 {
		t.Fatal("not cached", got)
	}
	f.llm.SetDefault(mockllm.Reply{Text: `{"not":"an array"}`})
	if got := get("?force=1"); got != `{"suggestions":[]}` || len(f.prompts()) != 2 {
		t.Fatal(got)
	}
	// The cache expires after ten minutes.
	f.now = f.now.Add(11 * time.Minute)
	f.llm.SetDefault(mockllm.Reply{Text: `not json`})
	if got := get(""); got != `{"suggestions":[]}` || len(f.prompts()) != 3 {
		t.Fatal(got)
	}
	f.st.EnsureError = "Database not initialized"
	if got := get("?force=1"); got != `{"suggestions":[]}` || len(f.prompts()) != 3 {
		t.Fatal(got)
	}
}

// The suggestions are written in the UI language — the client's ?lang=,
// else general.language — and a language change is a cache miss
// (Discord: chasezhang.).
func TestSuggestionsLanguage(t *testing.T) {
	f := setupModel(t, "p1:m1")
	f.exec(t, `INSERT INTO activity_sessions (id, started_at, analysis_status, analysis_title, created_at, updated_at)
		VALUES ('s-a', ?, 'analyzed', 'Lark Note domain models in notes.py', 1, 1)`, f.now.UnixMilli()-1000)
	f.llm.SetDefault(mockllm.Reply{Text: `["a","b","c","d"]`})
	get := func(q string) { f.get(t, "/api/activity-recorder/suggestions"+q, 200) }
	last := func() string { p := f.prompts(); return p[len(p)-1] }

	get("")
	if p := last(); !strings.Contains(p, "Match the dominant language") || strings.Contains(p, "Write every suggestion in") {
		t.Fatal("no language should follow the activity:", p)
	}
	f.exec(t, `UPDATE app_settings SET settings_data = ? WHERE id = 'default'`, `{"toolModel":{"model":"p1:m1"},"general":{"language":"zh"}}`)
	get("")
	if n := len(f.prompts()); n != 2 || !strings.Contains(last(), "Write every suggestion in Simplified Chinese") || strings.Contains(last(), "dominant language") {
		t.Fatal("general.language zh:", n, last())
	}
	get("")
	if n := len(f.prompts()); n != 2 {
		t.Fatal("same language should be cached:", n)
	}
	get("?lang=zh-TW")
	if n := len(f.prompts()); n != 3 || !strings.Contains(last(), "Write every suggestion in Traditional Chinese") {
		t.Fatal("?lang wins over the setting:", n, last())
	}
	get("?lang=zh_Hant_TW")
	if n := len(f.prompts()); n != 3 {
		t.Fatal("zh_Hant_TW is the cached zh-TW:", n)
	}
	get("?lang=en")
	if n := len(f.prompts()); n != 4 || !strings.Contains(last(), "Write every suggestion in English") {
		t.Fatal(n, last())
	}
	for tag, want := range map[string]string{"zh": "Simplified Chinese", "zh_Hant_HK": "Traditional Chinese", "ja-JP": "Japanese", "ko": "Korean", "en-US": "English", "auto": "", "": "", "zhx": ""} {
		if got := suggestionLanguageName(tag); got != want {
			t.Errorf("%q: %q, want %q", tag, got, want)
		}
	}
	if suggestionLanguageName(5) != "" {
		t.Error("non-string")
	}
}

func TestReportNarrative(t *testing.T) {
	f := setupModel(t, "p1:m1")
	day := time.Date(2026, 11, 3, 10, 0, 0, 0, time.Local).UnixMilli()
	f.exec(t, `INSERT INTO activity_sessions (id, started_at, ended_at, duration_ms, app_names, analysis_status, analysis_title, analysis_description, project, topics, created_at, updated_at)
		VALUES ('r-1', ?, ?, 600000, '["Code"]', 'analyzed', 'Port analyzer', 'Moved it to Go', 'alma', '["go"]', 1, 1)`, day, day+600000)
	narrative := "# 2026-11-03\n\n## alma\n\n" + strings.TrimSpace(strings.Repeat("Shipped the analyzer port. ", 5))
	f.llm.SetDefault(mockllm.Reply{Text: "  " + narrative + "  "})
	b := jsonx.Marshal(routetest.Want(t, f.reg, "GET", "/api/activity-recorder/report/2026-11-03?format=json", "", 200))
	var rep map[string]any
	_ = json.Unmarshal(b, &rep)
	if rep["markdown"] != narrative || rep["model"] != "p1:m1" || rep["isPartial"] != false {
		t.Fatalf("%s", b)
	}
	prompts := f.prompts()
	if len(prompts) != 1 || !strings.Contains(prompts[0], "Here is the structured skeleton. Rewrite it into the final journal") {
		t.Fatal(prompts)
	}
	// Cached now: the same markdown, model null, no second call.
	b = jsonx.Marshal(routetest.Want(t, f.reg, "GET", "/api/activity-recorder/report/2026-11-03?format=json", "", 200))
	_ = json.Unmarshal(b, &rep)
	if rep["markdown"] != narrative || rep["model"] != nil || len(f.prompts()) != 1 {
		t.Fatalf("%s", b)
	}
	// A short narrative falls back to the skeleton; a failed call records the model.
	f.llm.SetDefault(mockllm.Reply{Status: 500, ErrorMessage: "down"})
	b = jsonx.Marshal(routetest.Want(t, f.reg, "GET", "/api/activity-recorder/report/2026-11-03?format=json&force=1", "", 200))
	_ = json.Unmarshal(b, &rep)
	if md := str(rep["markdown"]); !strings.HasPrefix(md, "# 2026-11-03") || md == narrative || rep["model"] != "p1:m1" {
		t.Fatalf("%s", b)
	}
}
