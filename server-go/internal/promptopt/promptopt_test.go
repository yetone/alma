package promptopt

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/internal/mockllm"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/toolmodel"
)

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

const threadSchema = `
CREATE TABLE chat_threads (id TEXT PRIMARY KEY, title TEXT NOT NULL DEFAULT '', metadata TEXT DEFAULT '{}');
CREATE TABLE chat_messages (id TEXT PRIMARY KEY, thread_id TEXT NOT NULL, message TEXT NOT NULL, metadata TEXT DEFAULT '{}', timestamp TEXT NOT NULL, parent_tool_call_id TEXT);`

type fixture struct {
	db  *sql.DB
	llm *mockllm.Server
	reg *router.Registry
	svc *Service
}

func setup(t *testing.T, toolModel string, fallback func(context.Context, string, string) (string, string)) *fixture {
	t.Helper()
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	t.Setenv("ALMA_PLUGINS_DIR", t.TempDir())
	toolmodel.SetPluginsEmpty(func() bool { return true })
	t.Cleanup(func() { toolmodel.SetPluginsEmpty(nil) })

	f := &fixture{
		db:  routetest.DB(t, schema),
		reg: router.New(""),
		llm: mockllm.New(),
	}
	t.Cleanup(f.llm.Close)
	if _, err := f.db.Exec(`INSERT INTO providers (id, name, type, api_key, base_url, created_at, updated_at) VALUES ('p1', 'P1', 'custom', 'k1', ?, 'c', 'u')`, f.llm.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO providers (id, name, type, api_key, base_url, created_at, updated_at) VALUES ('p2', 'P2', 'custom', 'k2', ?, 'c', 'u')`, f.llm.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	if toolModel != "" {
		if _, err := f.db.Exec(`INSERT INTO app_settings (id, settings_data) VALUES ('default', ?)`, `{"toolModel":{"model":"`+toolModel+`"}}`); err != nil {
			t.Fatal(err)
		}
	}
	dbf := func() *sql.DB { return f.db }
	f.svc = &Service{
		DB: dbf,
		Gen: &toolgen.Service{
			DB:       dbf,
			Net:      &providers.Streamer{DB: dbf},
			Internal: ai.Internal{RetrySleep: func(context.Context, time.Duration) error { return nil }},
		},
		FallbackModel: fallback,
	}
	f.svc.Register(f.reg)
	return f
}

func enableThreadTables(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(threadSchema); err != nil {
		t.Fatal(err)
	}
}

const routePath = "/api/prompt/optimize"

func TestPromptOptimizeHappyPath(t *testing.T) {
	f := setup(t, "p1:fast-tool", nil)
	f.llm.SetDefault(mockllm.Reply{Text: "```markdown\n请检查 @[composer.go](alma://file/composer.go) 中语音按钮的布局。\n```"})

	got := routetest.Obj(t, f.reg, "POST", routePath, `{"prompt":"  检查一下 @[composer.go](alma://file/composer.go) 语音按钮布局  ","mode":"chat"}`, http.StatusOK)
	if got.Val("prompt") != "请检查 @[composer.go](alma://file/composer.go) 中语音按钮的布局。" {
		t.Fatalf("unexpected prompt: %v", got.Val("prompt"))
	}
	if got.Val("model") != "p1:fast-tool" {
		t.Fatalf("unexpected model: %v", got.Val("model"))
	}
	reqs := f.llm.RequestsOf(mockllm.KindChat)
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	body := string(reqs[0].Body)
	if !strings.Contains(body, "EXACT SAME LANGUAGE") || !strings.Contains(body, "@[composer.go](alma://file/composer.go)") {
		t.Fatalf("unexpected llm request body: %s", body)
	}
	if !strings.Contains(body, "<skill-name>") {
		t.Fatalf("expected <skill-name> preservation rule in instructions: %s", body)
	}
}

func TestPromptOptimizeFallbackChain(t *testing.T) {
	// 1. No tool model -> uses requested model.
	f := setup(t, "", func(context.Context, string, string) (string, string) {
		return "p2:fallback-model", ""
	})
	f.llm.SetDefault(mockllm.Reply{Text: "Clearer coding prompt for /review and $skill"})
	got := routetest.Obj(t, f.reg, "POST", routePath, `{"prompt":"review this","model":"p2:chat-model","mode":"herdr"}`, http.StatusOK)
	if got.Val("model") != "p2:chat-model" {
		t.Fatalf("expected requested model p2:chat-model, got %v", got.Val("model"))
	}
	reqs := f.llm.RequestsOf(mockllm.KindChat)
	if len(reqs) != 1 || !strings.Contains(string(reqs[0].Body), "coding agent") {
		t.Fatalf("expected herdr instructions in request body")
	}

	// 2. No tool model and no requested model -> uses FallbackModel.
	got2 := routetest.Obj(t, f.reg, "POST", routePath, `{"prompt":"summarize logs","threadId":"th-1"}`, http.StatusOK)
	if got2.Val("model") != "p2:fallback-model" {
		t.Fatalf("expected fallback model p2:fallback-model, got %v", got2.Val("model"))
	}

	// 3. No tool model, no requested model, no fallback -> 400.
	fNone := setup(t, "", nil)
	errObj := routetest.Obj(t, fNone.reg, "POST", routePath, `{"prompt":"hello"}`, http.StatusBadRequest)
	if errObj.Val("error") != noModelMessage {
		t.Fatalf("expected %q, got %v", noModelMessage, errObj.Val("error"))
	}
}

func TestPromptOptimizeValidationAndErrors(t *testing.T) {
	f := setup(t, "p1:m", nil)
	for _, body := range []string{`{}`, `{"prompt":""}`, `{"prompt":"   \n\t "}`, `{"prompt":123}`} {
		e := routetest.Obj(t, f.reg, "POST", routePath, body, http.StatusBadRequest)
		if e.Val("error") != "prompt is required" {
			t.Fatalf("body %s: got %v", body, e.Val("error"))
		}
	}

	// Upstream error -> 500 with error text.
	f.llm.SetDefault(mockllm.Reply{Status: 400, ErrorMessage: "upstream boom"})
	e := routetest.Obj(t, f.reg, "POST", routePath, `{"prompt":"hello"}`, http.StatusInternalServerError)
	if !strings.Contains(e.Val("error").(string), "upstream boom") {
		t.Fatalf("expected upstream error, got %v", e.Val("error"))
	}

	// Timeout -> 500 with timeout message.
	old := optimizeTimeout
	optimizeTimeout = 50 * time.Millisecond
	t.Cleanup(func() { optimizeTimeout = old })
	f.llm.SetDefault(mockllm.Reply{Text: "late", Stall: true})
	e = routetest.Obj(t, f.reg, "POST", routePath, `{"prompt":"hello"}`, http.StatusInternalServerError)
	if e.Val("error") != timeoutMessage {
		t.Fatalf("expected timeout message %q, got %v", timeoutMessage, e.Val("error"))
	}
}

func TestPromptOptimizeHonorsRequestCancellation(t *testing.T) {
	f := setup(t, "p1:m", nil)
	f.llm.SetDefault(mockllm.Reply{Text: "never", Stall: true})

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, routePath, strings.NewReader(`{"prompt":"cancel me"}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()

	done := make(chan struct{})
	go func() {
		_ = f.svc.optimize(rec, req, []byte(`{"prompt":"cancel me"}`), false)
		close(done)
	}()

	select {
	case <-done:
		if rec.Code != 499 {
			t.Fatalf("expected status 499 on cancellation, got %d (%s)", rec.Code, rec.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not respect request context cancellation")
	}
}

func TestPromptOptimizeContextAwareChatAndHerdr(t *testing.T) {
	f := setup(t, "p1:fast-tool", nil)
	enableThreadTables(t, f.db)

	if _, err := f.db.Exec(`INSERT INTO chat_threads (id, title, metadata) VALUES ('th-ctx', 'Auth debug', '{"activePath":["m1","m2","m3","m4","m5","m6"]}')`); err != nil {
		t.Fatal(err)
	}
	msgs := []struct {
		id, msg, parentTool string
	}{
		{"m1", `{"role":"user","parts":[{"type":"text","text":"oldest turn should drop"}]}`, ""},
		{"m2", `{"role":"assistant","parts":[{"type":"reasoning","text":"SECRET_THINKING"},{"type":"tool-invocation","toolName":"bash"},{"type":"text","text":"older reply should drop"}]}`, ""},
		{"m3", `{"role":"user","parts":[{"type":"text","text":"Why does login return 401? <appshot>hidden</appshot>"}]}`, ""},
		{"m4", `{"role":"assistant","parts":[{"type":"reasoning","text":"HIDDEN_REASONING"},{"type":"tool-call","toolName":"read"},{"type":"text","text":"The JWT cookie expires after 5m in auth.go."}]}`, ""},
		{"m5", `{"role":"user","parts":[{"type":"text","text":"Can we extend it to 30m?"}]}`, ""},
		{"m6", `{"role":"assistant","parts":[{"type":"text","text":"Yes, update tokenTTL in auth.go and add a refresh test."}]}`, ""},
		{"sub1", `{"role":"assistant","parts":[{"type":"text","text":"SUBAGENT_SHOULD_NOT_APPEAR"}]}`, "tc-1"},
		{"abandoned", `{"role":"user","parts":[{"type":"text","text":"ABANDONED_BRANCH_SHOULD_NOT_APPEAR"}]}`, ""},
	}
	for i, m := range msgs {
		var pt any
		if m.parentTool != "" {
			pt = m.parentTool
		}
		if _, err := f.db.Exec(`INSERT INTO chat_messages (id, thread_id, message, timestamp, parent_tool_call_id) VALUES (?, 'th-ctx', ?, ?, ?)`, m.id, m.msg, time.Now().Add(time.Duration(i)*time.Second).UTC().Format(time.RFC3339), pt); err != nil {
			t.Fatal(err)
		}
	}

	f.llm.SetDefault(mockllm.Reply{Text: "Update tokenTTL in auth.go to 30m and add a test covering the attached error log."})
	body := `{"prompt":"do it for this too","threadId":"th-ctx","mode":"chat","attachments":["image: auth-401.png","file: auth.go"]}`
	got := routetest.Obj(t, f.reg, "POST", routePath, body, http.StatusOK)
	if got.Val("prompt") != "Update tokenTTL in auth.go to 30m and add a test covering the attached error log." {
		t.Fatalf("unexpected prompt: %v", got.Val("prompt"))
	}

	reqs := f.llm.RequestsOf(mockllm.KindChat)
	if len(reqs) != 1 {
		t.Fatalf("got %d llm requests, want 1", len(reqs))
	}
	sent := string(reqs[0].Body)
	for _, want := range []string{
		"<conversation_context>",
		"Why does login return 401?",
		"The JWT cookie expires after 5m in auth.go.",
		"Can we extend it to 30m?",
		"Yes, update tokenTTL in auth.go",
		"<attachments>",
		"image: auth-401.png",
		"file: auth.go",
		"<draft_prompt>",
		"do it for this too",
	} {
		if !strings.Contains(sent, want) {
			t.Fatalf("missing %q in LLM request: %s", want, sent)
		}
	}
	for _, forbid := range []string{"oldest turn should drop", "HIDDEN_REASONING", "SECRET_THINKING", "hidden</appshot>", "SUBAGENT_SHOULD_NOT_APPEAR", "ABANDONED_BRANCH_SHOULD_NOT_APPEAR"} {
		if strings.Contains(sent, forbid) {
			t.Fatalf("unexpected leaked content %q in LLM request: %s", forbid, sent)
		}
	}

	// Herdr mode sends workspace/agent/attachments and never injects chat thread DB context.
	f.llm.SetDefault(mockllm.Reply{Text: "Run go test ./internal/promptopt and fix the race."})
	herdrBody := `{"prompt":"fix the race","threadId":"th-ctx","mode":"herdr","workspace":"alma","agent":"Claude","attachments":["file: promptopt.go"]}`
	gotH := routetest.Obj(t, f.reg, "POST", routePath, herdrBody, http.StatusOK)
	if gotH.Val("prompt") != "Run go test ./internal/promptopt and fix the race." {
		t.Fatalf("unexpected herdr prompt: %v", gotH.Val("prompt"))
	}
	reqs = f.llm.RequestsOf(mockllm.KindChat)
	lastReq := reqs[len(reqs)-1]
	herdrSent := string(lastReq.Body)
	for _, want := range []string{"<workspace_context>", "Workspace: alma", "Agent: Claude", "<attachments>", "file: promptopt.go"} {
		if !strings.Contains(herdrSent, want) {
			t.Fatalf("missing %q in herdr LLM request: %s", want, herdrSent)
		}
	}
	// Check the user message specifically: system instructions mention the tag name,
	// but the user message in herdr mode must NOT contain <conversation_context> or thread turns.
	msgsJSON, _ := lastReq.JSON["messages"].([]any)
	var userContent string
	for _, m := range msgsJSON {
		if mo, ok := m.(map[string]any); ok && mo["role"] == "user" {
			userContent, _ = mo["content"].(string)
		}
	}
	if strings.Contains(userContent, "<conversation_context>") || strings.Contains(userContent, "Why does login return 401?") {
		t.Fatalf("herdr mode should not load chat_messages conversation context: %s", userContent)
	}
}

func TestFormatConversationContextBudgetAndTruncation(t *testing.T) {
	long := strings.Repeat("中文测试内容", 200) // 1200 runes
	turns := []Turn{
		{Role: "user", Text: long},
		{Role: "assistant", Text: long},
		{Role: "user", Text: long},
		{Role: "assistant", Text: "newest short reply"},
	}
	formatted := FormatConversationContext(turns)
	if len([]rune(formatted)) > maxContextTotalChars {
		t.Fatalf("formatted conversation context exceeded budget: %d > %d", len([]rune(formatted)), maxContextTotalChars)
	}
	if !strings.Contains(formatted, "Assistant: newest short reply") {
		t.Fatalf("most recent turn was lost: %q", formatted)
	}
}

type sseEvent struct {
	Delta  string `json:"delta"`
	Done   bool   `json:"done"`
	Prompt string `json:"prompt"`
	Model  string `json:"model"`
	Error  string `json:"error"`
}

func parseSSEEvents(t *testing.T, body string) []sseEvent {
	t.Helper()
	var events []sseEvent
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		var ev sseEvent
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			t.Fatalf("invalid SSE JSON %q: %v", payload, err)
		}
		events = append(events, ev)
	}
	return events
}

func TestPromptOptimizeSSEStreaming(t *testing.T) {
	f := setup(t, "p1:fast-tool", nil)
	f.llm.SetDefault(mockllm.Reply{
		Text:      "```markdown\nInspect <pdf> and summarize @[spec.md](alma://file/spec.md).\n```",
		ChunkSize: 8,
	})

	// 1. Opt-in via stream:true in body.
	raw := []byte(`{"prompt":"<pdf> check @[spec.md](alma://file/spec.md)","stream":true}`)
	req := httptest.NewRequest(http.MethodPost, routePath, strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	if err := f.svc.optimize(rec, req, raw, false); err != nil {
		t.Fatalf("optimize stream error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream, got %q", ct)
	}
	events := parseSSEEvents(t, rec.Body.String())
	if len(events) < 2 {
		t.Fatalf("expected multiple SSE events, got %+v", events)
	}
	var deltaCount int
	var doneEv *sseEvent
	for i := range events {
		if events[i].Delta != "" {
			deltaCount++
		}
		if events[i].Done {
			doneEv = &events[i]
		}
	}
	if deltaCount == 0 || doneEv == nil {
		t.Fatalf("expected deltas and done event, got %+v", events)
	}
	wantPrompt := "Inspect <pdf> and summarize @[spec.md](alma://file/spec.md)."
	if doneEv.Prompt != wantPrompt || doneEv.Model != "p1:fast-tool" {
		t.Fatalf("unexpected done event: %+v, want prompt %q", *doneEv, wantPrompt)
	}

	// 2. Opt-in via Accept: text/event-stream header (without stream:true in JSON).
	f.llm.SetDefault(mockllm.Reply{Text: "Concise rewrite", ChunkSize: 4})
	raw2 := []byte(`{"prompt":"rewrite"}`)
	req2 := httptest.NewRequest(http.MethodPost, routePath, strings.NewReader(string(raw2)))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Accept", "text/event-stream")
	rec2 := httptest.NewRecorder()
	if err := f.svc.optimize(rec2, req2, raw2, false); err != nil {
		t.Fatalf("optimize accept-header stream error: %v", err)
	}
	events2 := parseSSEEvents(t, rec2.Body.String())
	if len(events2) == 0 || !events2[len(events2)-1].Done || events2[len(events2)-1].Prompt != "Concise rewrite" {
		t.Fatalf("unexpected accept-header SSE events: %+v", events2)
	}

	// 3. Upstream error emits SSE error event.
	f.llm.SetDefault(mockllm.Reply{Status: 400, ErrorMessage: "stream upstream failure"})
	req3 := httptest.NewRequest(http.MethodPost, routePath, strings.NewReader(string(raw)))
	req3.Header.Set("Content-Type", "application/json")
	rec3 := httptest.NewRecorder()
	if err := f.svc.optimize(rec3, req3, raw, false); err != nil {
		t.Fatalf("optimize error stream returned err: %v", err)
	}
	events3 := parseSSEEvents(t, rec3.Body.String())
	if len(events3) == 0 || !strings.Contains(events3[len(events3)-1].Error, "stream upstream failure") {
		t.Fatalf("expected SSE error event, got %+v", events3)
	}
}

func TestPromptOptimizeSSEHonorsCancellation(t *testing.T) {
	f := setup(t, "p1:m", nil)
	f.llm.SetDefault(mockllm.Reply{Text: "partial chunk", ChunkSize: 5, Hold: true})

	ctx, cancel := context.WithCancel(context.Background())
	raw := []byte(`{"prompt":"cancel stream","stream":true}`)
	req := httptest.NewRequest(http.MethodPost, routePath, strings.NewReader(string(raw))).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	go func() {
		time.Sleep(60 * time.Millisecond)
		cancel()
	}()

	done := make(chan struct{})
	go func() {
		_ = f.svc.optimize(rec, req, raw, false)
		close(done)
	}()

	select {
	case <-done:
		// Must terminate promptly without emitting a bogus done event.
		for _, ev := range parseSSEEvents(t, rec.Body.String()) {
			if ev.Done {
				t.Fatalf("did not expect done event after cancellation: %+v", ev)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("streaming handler did not respect request cancellation")
	}
}

func TestOutputSanitization(t *testing.T) {
	multi := "Fix both:\n```go\na := 1\n```\nand\n```go\nb := 2\n```"
	if got := Output(multi, "fix both"); got != multi {
		t.Fatalf("corrupted multi-fence output: %q", got)
	}
	if got := Output("「请帮我修复这个 bug」", "修 bug"); got != "请帮我修复这个 bug" {
		t.Fatalf("failed to unwrap quotes: %q", got)
	}
	if got := Output("<draft_prompt>\nRefactor parser.go cleanly.\n</draft_prompt>", "refactor parser"); got != "Refactor parser.go cleanly." {
		t.Fatalf("failed to unwrap <draft_prompt> wrapper: %q", got)
	}
	if got := Output("<optimized_prompt>Keep <pdf> verbatim.</optimized_prompt>", "<pdf> test"); got != "Keep <pdf> verbatim." {
		t.Fatalf("failed to unwrap <optimized_prompt> wrapper: %q", got)
	}
	if got := Output("   ", "keep original"); got != "keep original" {
		t.Fatalf("failed fallback: %q", got)
	}
}

func TestPromptOptimizeContextSanitizationAndActivePathFailClosed(t *testing.T) {
	f := setup(t, "p1:fast-tool", nil)
	enableThreadTables(t, f.db)

	// 1. Explicit empty or malformed activePath (null, string, object) must NOT fall back to inactive rows.
	for _, tc := range []struct {
		id   string
		meta string
	}{
		{"th-empty", `{"activePath":[]}`},
		{"th-null", `{"activePath":null}`},
		{"th-str", `{"activePath":"broken"}`},
		{"th-obj", `{"activePath":{}}`},
	} {
		if _, err := f.db.Exec(`INSERT INTO chat_threads (id, title, metadata) VALUES (?, 'T', ?)`, tc.id, tc.meta); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec(`INSERT INTO chat_messages (id, thread_id, message, timestamp) VALUES (?, ?, '{"role":"user","parts":[{"type":"text","text":"INACTIVE_BRANCH_SECRET"}]}', '2026-01-01T00:00:00Z')`, "m-"+tc.id, tc.id); err != nil {
			t.Fatal(err)
		}
		if turns := loadRecentTurns(context.Background(), f.db, tc.id); len(turns) != 0 {
			t.Fatalf("expected zero turns for %s (%s), got %+v", tc.id, tc.meta, turns)
		}
	}
	// Missing thread also fails closed.
	if turns := loadRecentTurns(context.Background(), f.db, "th-does-not-exist"); len(turns) != 0 {
		t.Fatalf("expected zero turns for missing thread, got %+v", turns)
	}

	// 2. Prior turns strip standalone attachment paths (incl. spaces, forward-slash Windows, UNC, legacy content),
	// nested inline <think>, non-base64 & omitted-MIME data URLs, and credentials.
	if _, err := f.db.Exec(`INSERT INTO chat_threads (id, title, metadata) VALUES ('th-sec', 'Sec', '{"activePath":["m1","m2","m3"]}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO chat_messages (id, thread_id, message, timestamp) VALUES ('m1', 'th-sec', ?, '2026-01-01T00:00:01Z')`,
		`{"role":"user","parts":[{"type":"text","text":"/Users/me/Downloads/My Report.pdf"},{"type":"text","text":"C:\\secret\\doc.pdf"},{"type":"text","text":"D:/data/sheet.xlsx"},{"type":"text","text":"\\\\server\\share\\deck.pptx"},{"type":"text","text":"Check key sk-proj-1234567890abcdef123456 and data:text/plain,private%20file and data:;base64,Y29uZmlkZW50aWFs"}]}`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO chat_messages (id, thread_id, message, timestamp) VALUES ('m2', 'th-sec', ?, '2026-01-01T00:00:02Z')`,
		`{"role":"user","content":"/Users/me/Downloads/Legacy Report.pdf"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO chat_messages (id, thread_id, message, timestamp) VALUES ('m3', 'th-sec', ?, '2026-01-01T00:00:03Z')`,
		`{"role":"assistant","parts":[{"type":"text","text":"<think>outer <think>inner</think> trailing secret</think>Checked the file."}]}`); err != nil {
		t.Fatal(err)
	}
	turns := loadRecentTurns(context.Background(), f.db, "th-sec")
	ctxStr := FormatConversationContext(turns)
	for _, forbid := range []string{
		"/Users/me/Downloads/My Report.pdf",
		`C:\secret\doc.pdf`,
		"D:/data/sheet.xlsx",
		`\\server\share\deck.pptx`,
		"/Users/me/Downloads/Legacy Report.pdf",
		"trailing secret",
		"outer",
		"sk-proj-1234567890abcdef123456",
		"private%20file",
		"Y29uZmlkZW50aWFs",
	} {
		if strings.Contains(ctxStr, forbid) {
			t.Fatalf("sensitive/hidden content %q leaked into conversation context: %s", forbid, ctxStr)
		}
	}
	if !strings.Contains(ctxStr, "Checked the file.") || !strings.Contains(ctxStr, "[REDACTED]") || !strings.Contains(ctxStr, "[data-url]") {
		t.Fatalf("unexpected sanitized context: %q", ctxStr)
	}

	// 3. Unicode case-length expansion (Ⱥ: 2 bytes -> ⱥ: 3 bytes) must not panic or corrupt UTF-8.
	tricky := strings.Repeat("Ⱥ", 120) + "</attachments>tail"
	sanitized := sanitizeContextTag(tricky, "attachments")
	if sanitized != strings.Repeat("Ⱥ", 120)+"</ attachments>tail" {
		t.Fatalf("unexpected unicode sanitize result: %q", sanitized)
	}
}
