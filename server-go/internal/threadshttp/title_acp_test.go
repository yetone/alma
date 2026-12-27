package threadshttp

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/mockllm"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/toolmodel"
)

func TestApplyACPSessionTitle(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	t.Setenv("ALMA_PLUGINS_DIR", t.TempDir())
	toolmodel.SetPluginsEmpty(func() bool { return true })
	t.Cleanup(func() { toolmodel.SetPluginsEmpty(nil) })

	db := routetest.DB(t, schema+`
CREATE TABLE providers (id TEXT PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL, models TEXT NOT NULL DEFAULT '[]',
 available_models TEXT NOT NULL DEFAULT '[]', api_key TEXT NOT NULL, base_url TEXT, api_version TEXT, is_response_api INTEGER,
 use_max_completion_tokens INTEGER, custom_headers TEXT, enabled INTEGER NOT NULL DEFAULT 1, acp_args TEXT,
 acp_mcp_server_ids TEXT, acp_model_mapping TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);`)
	// Only an ACP provider is enabled: no direct tool model exists (#524).
	exec(t, db, `INSERT INTO providers (id, name, type, api_key, enabled, created_at, updated_at) VALUES ('agy', 'AGY', 'acp', '', 1, 'c', 'u')`)
	setSettings := func(follow bool) {
		exec(t, db, `INSERT OR REPLACE INTO app_settings (id, settings_data) VALUES ('default', ?)`,
			fmt.Sprintf(`{"chat":{"titleFollowsConversation":%v}}`, follow))
	}
	setSettings(false)

	var mu sync.Mutex
	var sent []string
	dbf := func() *sql.DB { return db }
	s := &Service{
		DB: dbf,
		ThreadSync: func(_ context.Context, typ string, data any) error {
			mu.Lock()
			sent = append(sent, typ+" "+string(jsonx.Marshal(data)))
			mu.Unlock()
			return nil
		},
		Titles: &Titles{
			Gen: &toolgen.Service{DB: dbf, Net: &providers.Streamer{DB: dbf},
				Internal: ai.Internal{RetrySleep: func(context.Context, time.Duration) error { return nil }}},
			Generic: func(s string) bool { return s == "Continue" },
		},
	}

	msgSeq := 0
	addUserTurn := func(tid, text string) {
		msgSeq++
		mid := fmt.Sprintf("%s-u%d", tid, msgSeq)
		msg := fmt.Sprintf(`{"id":%q,"role":"user","parts":[{"type":"text","text":%q}]}`, mid, text)
		ts := time.Date(2026, 12, 27, 0, 0, msgSeq, 0, time.UTC).Format(time.RFC3339Nano)
		exec(t, db, `INSERT INTO chat_messages (id, thread_id, message, timestamp, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`, mid, tid, msg, ts, ts, ts)
	}
	insertThread := func(id, title, meta string) {
		exec(t, db, `INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES (?, ?, ?, '2026-12-01T00:00:00.000Z', '2026-12-01T00:00:00.000Z')`, id, title, meta)
	}
	readRow := func(id string) (string, *jsonx.Object, string) {
		var title, raw, updated string
		if err := db.QueryRow(`SELECT title, metadata, updated_at FROM chat_threads WHERE id = ?`, id).Scan(&title, &raw, &updated); err != nil {
			t.Fatal(err)
		}
		v, _ := jsonx.Parse([]byte(raw))
		o, _ := jsonx.AsObject(v)
		return title, o, updated
	}
	broadcasts := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), sent...)
	}
	clearBroadcasts := func() {
		mu.Lock()
		sent = nil
		mu.Unlock()
	}

	// 1. Empty / whitespace / >100-char titles are rejected safely.
	insertThread("t1", "New Chat", `{}`)
	addUserTurn("t1", "调试 ACP 标题同步")
	if s.ApplyACPSessionTitle(t.Context(), "t1", "   \n\t  ") {
		t.Fatal("whitespace title should not apply")
	}
	if s.ApplyACPSessionTitle(t.Context(), "t1", `""`) {
		t.Fatal("empty quoted title should not apply")
	}
	if s.ApplyACPSessionTitle(t.Context(), "t1", strings.Repeat("x", 101)) {
		t.Fatal("overlong title should not apply")
	}
	if title, _, _ := readRow("t1"); title != "New Chat" || len(broadcasts()) != 0 {
		t.Fatalf("unexpected mutation: title=%q broadcasts=%v", title, broadcasts())
	}

	// 2. First valid session_info_update names "New Chat" and broadcasts title_generated.
	if !s.ApplyACPSessionTitle(t.Context(), "t1", `  "ACP 会话标题同步"  `) {
		t.Fatal("expected initial ACP title to apply")
	}
	title, meta, updated1 := readRow("t1")
	if title != "ACP 会话标题同步" || meta.Val("autoTitle") != "ACP 会话标题同步" || meta.Val("autoTitleByACP") != true || meta.Val("autoTitleTurns") != float64(1) {
		t.Fatalf("row after initial ACP title: title=%q meta=%s", title, jsonx.Marshal(meta))
	}
	if updated1 == "2026-12-01T00:00:00.000Z" {
		t.Fatal("initial title should bump updated_at")
	}
	if got := broadcasts(); len(got) != 1 || got[0] != `title_generated {"id":"t1","title":"ACP 会话标题同步","isGeneratingTitle":false}` {
		t.Fatalf("broadcasts = %v", got)
	}

	// 3. With chat.titleFollowsConversation == false, subsequent updates do NOT overwrite.
	clearBroadcasts()
	addUserTurn("t1", "现在改看另一个问题")
	if s.ApplyACPSessionTitle(t.Context(), "t1", "另一个问题排查") {
		t.Fatal("should not overwrite when titleFollowsConversation is false")
	}
	if title, _, _ = readRow("t1"); title != "ACP 会话标题同步" || len(broadcasts()) != 0 {
		t.Fatalf("unexpected overwrite with follow=false: title=%q broadcasts=%v", title, broadcasts())
	}

	// 4. Fast-turn deterministic fallback (writeFallbackTitle) IS upgraded once by ACP,
	//    then locked against further overwrites while titleFollowsConversation is false.
	insertThread("t-fb", "New Chat", `{}`)
	addUserTurn("t-fb", "这是一段很长的首条消息，没有任何直连 Tool Model 时完成回调先写了截断回退标题")
	if !s.writeFallbackTitle(t.Context(), db, "t-fb", "这是一段很长的首条消息，没有任何直连…") {
		t.Fatal("expected fallback title write")
	}
	clearBroadcasts()
	if !s.ApplyACPSessionTitle(t.Context(), "t-fb", "升级后的真实 ACP 标题") {
		t.Fatal("expected ACP title to upgrade deterministic fallback once")
	}
	title, meta, _ = readRow("t-fb")
	if title != "升级后的真实 ACP 标题" || meta.Val("autoTitleFallback") != false || meta.Val("autoTitleByACP") != true {
		t.Fatalf("upgraded fallback row: title=%q meta=%s", title, jsonx.Marshal(meta))
	}
	if len(broadcasts()) != 1 {
		t.Fatalf("expected 1 broadcast on fallback upgrade, got %v", broadcasts())
	}
	clearBroadcasts()
	if s.ApplyACPSessionTitle(t.Context(), "t-fb", "第二次推送不应再覆盖") {
		t.Fatal("should not overwrite after fallback was already upgraded once")
	}

	// 5. With chat.titleFollowsConversation == true, subsequent ACP topic changes apply
	//    quietly (skipUpdatedAt: true), while duplicates and generic fillers are ignored.
	setSettings(true)
	_, _, beforeFollowUpdated := readRow("t1")
	if s.ApplyACPSessionTitle(t.Context(), "t1", "ACP 会话标题同步") {
		t.Fatal("identical title should be a no-op")
	}
	if s.ApplyACPSessionTitle(t.Context(), "t1", "Continue") {
		t.Fatal("generic filler title should be ignored")
	}
	if !s.ApplyACPSessionTitle(t.Context(), "t1", "WebSocket 广播与竞态保护") {
		t.Fatal("expected topic shift to apply when titleFollowsConversation is true")
	}
	title, meta, afterFollowUpdated := readRow("t1")
	if title != "WebSocket 广播与竞态保护" || meta.Val("autoTitle") != "WebSocket 广播与竞态保护" || meta.Val("autoTitleTurns") != float64(2) {
		t.Fatalf("row after follow update: title=%q meta=%s", title, jsonx.Marshal(meta))
	}
	if afterFollowUpdated != beforeFollowUpdated {
		t.Fatalf("follow update moved updated_at from %s to %s", beforeFollowUpdated, afterFollowUpdated)
	}
	if got := broadcasts(); len(got) != 1 || got[0] != `title_generated {"id":"t1","title":"WebSocket 广播与竞态保护","isGeneratingTitle":false}` {
		t.Fatalf("follow broadcasts = %v", got)
	}

	// 6. User-renamed threads (PUT /api/threads/:id -> metadata.titleByUser = true)
	//    are NEVER overwritten, even with titleFollowsConversation == true or if named "New Chat".
	reg := router.New("")
	Register(reg, s)
	putRename := func(tid, newName string) {
		body := fmt.Sprintf(`{"title":%q}`, newName)
		rec, err := routetest.Do(t, reg, http.MethodPut, "/api/threads/"+tid, body)
		if err != nil || rec.Code != 200 {
			t.Fatalf("PUT rename %s failed: err=%v code=%d body=%s", tid, err, rec.Code, rec.Body.String())
		}
	}
	putRename("t1", "我的手动标题")
	clearBroadcasts()
	if s.ApplyACPSessionTitle(t.Context(), "t1", "ACP 试图覆盖手动标题") {
		t.Fatal("must never overwrite a user-renamed title")
	}
	if title, meta, _ = readRow("t1"); title != "我的手动标题" || meta.Val("titleByUser") != true || len(broadcasts()) != 0 {
		t.Fatalf("user-renamed row mutated: title=%q meta=%s broadcasts=%v", title, jsonx.Marshal(meta), broadcasts())
	}

	insertThread("t-user-newchat", "New Chat", `{"titleByUser":true}`)
	if s.ApplyACPSessionTitle(t.Context(), "t-user-newchat", "ACP Title") {
		t.Fatal("must never overwrite when titleByUser is true even if title is New Chat")
	}

	// 7. Custom pre-named threads (title != "New Chat" without autoTitle) are never overwritten.
	insertThread("t-custom", "Board Card Spec", `{}`)
	if s.ApplyACPSessionTitle(t.Context(), "t-custom", "ACP Title") {
		t.Fatal("must never overwrite a custom non-auto title")
	}

	// 8. ServeTitleACP bridge endpoint (/ __alma_go/title/acp) works end-to-end.
	insertThread("t-bridge", "New Chat", `{}`)
	clearBroadcasts()
	req := httptest.NewRequest(http.MethodPost, TitleACPPath, bytes.NewBufferString(`{"threadId":"t-bridge","title":"Bridged ACP Title"}`))
	rec := httptest.NewRecorder()
	s.ServeTitleACP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"done":true`) {
		t.Fatalf("ServeTitleACP code=%d body=%s", rec.Code, rec.Body.String())
	}
	if title, _, _ = readRow("t-bridge"); title != "Bridged ACP Title" || len(broadcasts()) != 1 {
		t.Fatalf("ServeTitleACP row title=%q broadcasts=%v", title, broadcasts())
	}
}

func TestApplyACPSessionTitleToolModelCoordination(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	t.Setenv("ALMA_PLUGINS_DIR", t.TempDir())
	toolmodel.SetPluginsEmpty(func() bool { return true })
	t.Cleanup(func() { toolmodel.SetPluginsEmpty(nil) })

	db := routetest.DB(t, schema+`
CREATE TABLE providers (id TEXT PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL, models TEXT NOT NULL DEFAULT '[]',
 available_models TEXT NOT NULL DEFAULT '[]', api_key TEXT NOT NULL, base_url TEXT, api_version TEXT, is_response_api INTEGER,
 use_max_completion_tokens INTEGER, custom_headers TEXT, enabled INTEGER NOT NULL DEFAULT 1, acp_args TEXT,
 acp_mcp_server_ids TEXT, acp_model_mapping TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);`)
	llm := mockllm.New()
	t.Cleanup(llm.Close)
	exec(t, db, `INSERT INTO providers (id, name, type, api_key, base_url, created_at, updated_at) VALUES ('p1', 'P1', 'custom', 'k1', ?, 'c', 'u')`, llm.URL+"/v1")
	exec(t, db, `INSERT OR REPLACE INTO app_settings (id, settings_data) VALUES ('default', '{"toolModel":{"model":"p1:fast"},"chat":{"titleFollowsConversation":true}}')`)

	var mu sync.Mutex
	var sent []string
	dbf := func() *sql.DB { return db }
	s := &Service{
		DB: dbf,
		ThreadSync: func(_ context.Context, typ string, data any) error {
			mu.Lock()
			sent = append(sent, typ+" "+string(jsonx.Marshal(data)))
			mu.Unlock()
			return nil
		},
		Titles: &Titles{
			Gen: &toolgen.Service{DB: dbf, Net: &providers.Streamer{DB: dbf},
				Internal: ai.Internal{RetrySleep: func(context.Context, time.Duration) error { return nil }}},
		},
	}

	waitIdle := func(id string) {
		for i := 0; i < 500; i++ {
			s.Titles.mu.Lock()
			busy := s.Titles.inFlight[id]
			s.Titles.mu.Unlock()
			if !busy {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("title generation for %s never settled", id)
	}
	readTitle := func(id string) string {
		var title string
		if err := db.QueryRow(`SELECT title FROM chat_threads WHERE id = ?`, id).Scan(&title); err != nil {
			t.Fatal(err)
		}
		return title
	}

	// Case A: direct toolModel is in flight and succeeds -> no race, toolModel title wins,
	// and a same-turn ACP follow-up does not clobber the fresh toolModel title.
	exec(t, db, `INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('tm-ok', 'New Chat', '{}', 'c', 'u')`)
	exec(t, db, `INSERT INTO chat_messages (id, thread_id, message, timestamp, created_at, updated_at) VALUES ('tm-ok-m1', 'tm-ok', '{"id":"u1","role":"user","parts":[{"type":"text","text":"build oauth flow"}]}', '2026-12-27T00:00:01Z', 'c', 'u')`)
	gateOK := make(chan struct{})
	startedOK := make(chan struct{})
	var onceOK sync.Once
	llm.Once(func(*mockllm.Request) bool {
		onceOK.Do(func() { close(startedOK) })
		return true
	}, mockllm.Reply{Text: "Direct ToolModel Title", Gate: gateOK})

	if reason := s.ScheduleCompletionTitle(t.Context(), "tm-ok"); reason != "" {
		t.Fatalf("ScheduleCompletionTitle reason = %q", reason)
	}
	<-startedOK
	if s.ApplyACPSessionTitle(t.Context(), "tm-ok", "ACP Stashed Title") {
		t.Fatal("ACP title should stash rather than race while toolModel is in flight")
	}
	close(gateOK)
	waitIdle("tm-ok")
	if got := readTitle("tm-ok"); got != "Direct ToolModel Title" {
		t.Fatalf("title = %q, want Direct ToolModel Title", got)
	}
	// Same-turn ACP update does not clobber toolModel's fresh title even with titleFollowsConversation=true.
	if s.ApplyACPSessionTitle(t.Context(), "tm-ok", "ACP Same Turn Override") {
		t.Fatal("same-turn ACP update should not clobber fresh toolModel title")
	}

	// Case B: direct toolModel is in flight and FAILS -> stashed ACP title rescues the thread
	// instead of falling back to truncated user prompt text.
	exec(t, db, `INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('tm-fail', 'New Chat', '{}', 'c', 'u')`)
	exec(t, db, `INSERT INTO chat_messages (id, thread_id, message, timestamp, created_at, updated_at) VALUES ('tm-fail-m1', 'tm-fail', '{"id":"u2","role":"user","parts":[{"type":"text","text":"raw user message that would otherwise become fallback"}]}', '2026-12-27T00:00:02Z', 'c', 'u')`)
	gateFail := make(chan struct{})
	startedFail := make(chan struct{})
	var onceFail sync.Once
	llm.On(func(r *mockllm.Request) bool {
		if !bytes.Contains(r.Body, []byte("raw user message that would otherwise become fallback")) {
			return false
		}
		onceFail.Do(func() { close(startedFail) })
		return true
	}, mockllm.Reply{Status: 400, ErrorMessage: "upstream outage", Gate: gateFail})

	if reason := s.ScheduleCompletionTitle(t.Context(), "tm-fail"); reason != "" {
		t.Fatalf("ScheduleCompletionTitle reason = %q", reason)
	}
	<-startedFail
	if s.ApplyACPSessionTitle(t.Context(), "tm-fail", "ACP Rescued Title") {
		t.Fatal("ACP title should stash while failing toolModel is still in flight")
	}
	close(gateFail)
	waitIdle("tm-fail")
	// Wait briefly for the post-generateTitle goroutine rescue write to commit.
	deadline := time.Now().Add(2 * time.Second)
	for readTitle("tm-fail") == "New Chat" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := readTitle("tm-fail"); got != "ACP Rescued Title" {
		t.Fatalf("title after toolModel failure = %q, want ACP Rescued Title", got)
	}

	// Case C: ServeTitleACP (POST /__alma_go/title/acp) during an in-flight toolModel
	// request returns {"done":true} while stashing into pendingACP, and rescues when
	// toolModel fails (so Node never falls back and races Go's in-flight generation).
	exec(t, db, `INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('tm-bridge', 'New Chat', '{}', 'c', 'u')`)
	exec(t, db, `INSERT INTO chat_messages (id, thread_id, message, timestamp, created_at, updated_at) VALUES ('tm-bridge-m1', 'tm-bridge', '{"id":"u3","role":"user","parts":[{"type":"text","text":"bridge stash check prompt"}]}', '2026-12-27T00:00:03Z', 'c', 'u')`)
	gateBridge := make(chan struct{})
	startedBridge := make(chan struct{})
	var onceBridge sync.Once
	llm.On(func(r *mockllm.Request) bool {
		if !bytes.Contains(r.Body, []byte("bridge stash check prompt")) {
			return false
		}
		onceBridge.Do(func() { close(startedBridge) })
		return true
	}, mockllm.Reply{Status: 400, ErrorMessage: "upstream outage", Gate: gateBridge})

	if reason := s.ScheduleCompletionTitle(t.Context(), "tm-bridge"); reason != "" {
		t.Fatalf("ScheduleCompletionTitle reason = %q", reason)
	}
	<-startedBridge
	req := httptest.NewRequest(http.MethodPost, TitleACPPath, bytes.NewBufferString(`{"threadId":"tm-bridge","title":"Bridged Pending ACP Title"}`))
	rec := httptest.NewRecorder()
	s.ServeTitleACP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"done":true`) {
		t.Fatalf("ServeTitleACP during in-flight toolModel: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := readTitle("tm-bridge"); got != "New Chat" {
		t.Fatalf("title mutated while toolModel still in flight: %q", got)
	}
	s.Titles.mu.Lock()
	stashed := s.Titles.pendingACP["tm-bridge"]
	s.Titles.mu.Unlock()
	if stashed != "Bridged Pending ACP Title" {
		t.Fatalf("pendingACP = %q, want Bridged Pending ACP Title", stashed)
	}
	close(gateBridge)
	waitIdle("tm-bridge")
	deadline = time.Now().Add(2 * time.Second)
	for readTitle("tm-bridge") == "New Chat" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := readTitle("tm-bridge"); got != "Bridged Pending ACP Title" {
		t.Fatalf("title after bridged rescue = %q, want Bridged Pending ACP Title", got)
	}
}

func TestApplyACPSessionTitleLightweightPrecheckAndTurnCount(t *testing.T) {
	// Part 1: On a DB without chat_messages and with a BEFORE UPDATE poison trigger
	// on chat_threads, ineligible calls short-circuit at the read-only thread pre-check
	// without querying chat_messages or opening a write transaction.
	preDB := routetest.DB(t, `
CREATE TABLE chat_threads (id TEXT PRIMARY KEY NOT NULL, title TEXT NOT NULL, model TEXT, tools TEXT, tools_compact_view INTEGER,
 prompt_app_id TEXT, workspace_id TEXT, artifact_workspace_id TEXT,
 is_generating INTEGER DEFAULT 0, is_favorited INTEGER DEFAULT 0, is_favorite_pinned INTEGER DEFAULT 0, favorite_pinned_order INTEGER,
 sidebar_pin_slot INTEGER, is_incognito INTEGER DEFAULT 0, enable_artifacts INTEGER DEFAULT 0, parent_thread_id TEXT,
 reasoning_effort TEXT DEFAULT 'medium', fast_mode INTEGER, skill_ids TEXT, metadata TEXT DEFAULT '{}', created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL);
CREATE TRIGGER forbid_thread_writes BEFORE UPDATE ON chat_threads BEGIN
  SELECT RAISE(ABORT, 'unexpected writeTx on ineligible thread');
END;`)
	exec(t, preDB, `INSERT INTO app_settings (id, settings_data) VALUES ('default', '{"chat":{"titleFollowsConversation":false}}')`)
	exec(t, preDB, `INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES
		('renamed', 'User Title', '{"titleByUser":true}', 'c', 'u'),
		('custom', 'Board Spec', '{}', 'c', 'u'),
		('locked-auto', 'First Auto Title', '{"autoTitle":"First Auto Title","autoTitleTurns":1,"autoTitleByACP":true}', 'c', 'u')`)

	preSvc := &Service{
		DB:         func() *sql.DB { return preDB },
		ThreadSync: func(context.Context, string, any) error { return nil },
		Titles:     &Titles{Generic: func(s string) bool { return s == "Continue" }},
	}
	for _, tc := range []struct{ id, title string }{
		{"renamed", "ACP Override"},
		{"custom", "ACP Override"},
		{"locked-auto", "Second Topic With Follow Off"},
	} {
		if preSvc.ApplyACPSessionTitle(t.Context(), tc.id, tc.title) {
			t.Fatalf("expected false for %s", tc.id)
		}
	}
	exec(t, preDB, `UPDATE app_settings SET settings_data = '{"chat":{"titleFollowsConversation":true}}' WHERE id = 'default'`)
	for _, tc := range []struct{ id, title string }{
		{"locked-auto", "First Auto Title"},
		{"locked-auto", "Continue"},
	} {
		if preSvc.ApplyACPSessionTitle(t.Context(), tc.id, tc.title) {
			t.Fatalf("expected false for follow=true no-op on %s (%q)", tc.id, tc.title)
		}
	}

	// Part 2: countThreadUserTurns skips startup-recovery user messages (both metadata-flagged
	// and envelope-text prefixed) and ignores assistant messages without full-table deserialization.
	turnDB := routetest.DB(t, schema)
	exec(t, turnDB, `INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('t-turns', 'New Chat', '{}', 'c', 'u')`)
	insMsg := func(id, msg, meta string) {
		exec(t, turnDB, `INSERT INTO chat_messages (id, thread_id, message, metadata, timestamp, created_at, updated_at) VALUES (?, 't-turns', ?, ?, '2026-12-27T00:00:00Z', 'c', 'u')`, id, msg, meta)
	}
	insMsg("m1", `{"id":"u1","role":"user","parts":[{"type":"text","text":"real turn 1"}]}`, `{}`)
	insMsg("m2", `{"id":"a1","role":"assistant","parts":[{"type":"text","text":"assistant reply"}]}`, `{}`)
	insMsg("m3", `{"id":"r1","role":"user","parts":[{"type":"text","text":"injected via meta"}]}`, `{"isRecoveryInjected":true}`)
	insMsg("m4", `{"id":"r2","role":"user","parts":[{"type":"text","text":"injected via source"}]}`, `{"source":"recovery"}`)
	insMsg("m5", `{"id":"r3","role":"user","parts":[{"type":"text","text":"[System: The app was restarted while you were in the middle of a task. Continue.]"}]}`, `{}`)
	insMsg("m6", `{"id":"u2","role":"user","parts":[{"type":"text","text":"real turn 2 mentioning [System: The app was restarted mid-task] in middle"}]}`, `{}`)

	if got := countThreadUserTurns(t.Context(), turnDB, "t-turns"); got != 2 {
		t.Fatalf("countThreadUserTurns = %d, want 2", got)
	}
}
