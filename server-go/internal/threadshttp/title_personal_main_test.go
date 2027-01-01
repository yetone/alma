package threadshttp

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/mockllm"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/toolmodel"
)

// GitHub #344: personal.mainThreadId skips automatic title generation and
// title-follows-conversation renames, keeping a stable "Alma" title (or any
// title the user chose) instead of naming the main conversation after its
// first message.
func TestPersonalMainThreadSkipsAutoTitleAndFollow(t *testing.T) {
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
	llm.SetDefault(mockllm.Reply{Text: "Network status check"})
	exec(t, db, `INSERT INTO providers (id, name, type, api_key, base_url, created_at, updated_at) VALUES ('p1', 'P1', 'custom', 'k1', ?, 'c', 'u')`, llm.URL+"/v1")
	exec(t, db, `INSERT OR REPLACE INTO app_settings (id, settings_data) VALUES ('default', '{"toolModel":{"model":"p1:fast"},"chat":{"titleFollowsConversation":true}}')`)

	var sent []string
	mainID := "main-1"
	dbf := func() *sql.DB { return db }
	s := &Service{
		DB:           dbf,
		MainThreadID: func(context.Context) string { return mainID },
		ThreadSync: func(_ context.Context, typ string, data any) error {
			sent = append(sent, typ+" "+string(jsonx.Marshal(data)))
			return nil
		},
	}
	s.Titles = &Titles{
		Gen: &toolgen.Service{
			DB:  dbf,
			Net: &providers.Streamer{DB: dbf},
			Internal: ai.Internal{
				RetrySleep: func(context.Context, time.Duration) error { return nil },
			},
		},
	}

	const origUpdated = "2026-12-01T00:00:00.000Z"
	exec(t, db, `INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('main-1', 'New Chat', '{}', 'c', ?)`, origUpdated)
	userMsg, _ := jsonx.Parse([]byte(`{"id":"m1","role":"user","parts":[{"type":"text","text":"Check my local network status"}]}`))
	exec(t, db, `INSERT INTO chat_messages (id, thread_id, message, timestamp, created_at, updated_at) VALUES ('m1', 'main-1', ?, '2026-12-27T00:00:01Z', 'c', 'u')`, string(jsonx.Marshal(userMsg)))

	// 1. Send-time auto-title sets "Alma" without calling the tool model or setting autoTitle.
	if reason := s.ScheduleSendTitle(t.Context(), "main-1", userMsg); reason != "" {
		t.Fatalf("ScheduleSendTitle(main-1) = %q, want empty", reason)
	}
	var title, metaRaw, updated string
	if err := db.QueryRow(`SELECT title, metadata, updated_at FROM chat_threads WHERE id = 'main-1'`).Scan(&title, &metaRaw, &updated); err != nil {
		t.Fatal(err)
	}
	if title != "Alma" {
		t.Fatalf("main-1 title = %q, want Alma", title)
	}
	if strings.Contains(metaRaw, "autoTitle") {
		t.Fatalf("main-1 metadata should not carry autoTitle: %s", metaRaw)
	}
	if updated != origUpdated {
		t.Fatalf("main-1 updated_at moved from %s to %s", origUpdated, updated)
	}
	if len(llm.RequestsOf(mockllm.KindChat)) != 0 {
		t.Fatalf("unexpected tool-model call for main-1")
	}
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "title_generated ") || !strings.Contains(sent[0], `"title":"Alma"`) {
		t.Fatalf("broadcasts = %q, want one title_generated for Alma", sent)
	}

	// 2. Completion-time pass is a no-op once title is already "Alma".
	sent = nil
	if reason := s.ScheduleCompletionTitle(t.Context(), "main-1"); reason != "" {
		t.Fatalf("ScheduleCompletionTitle(main-1) = %q", reason)
	}
	if len(sent) != 0 || len(llm.RequestsOf(mockllm.KindChat)) != 0 {
		t.Fatalf("completion pass should be a no-op: broadcasts=%q calls=%d", sent, len(llm.RequestsOf(mockllm.KindChat)))
	}

	// 3. A user-chosen title on personal.mainThreadId is preserved.
	mainID = "main-custom"
	exec(t, db, `INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('main-custom', 'My HQ', '{"autoTitle":"My HQ","autoTitleTurns":1}', 'c', ?)`, origUpdated)
	for i := 1; i <= 6; i++ {
		mid := fmt.Sprintf("mc-%d", i)
		msg := fmt.Sprintf(`{"id":%q,"role":"user","parts":[{"type":"text","text":"topic %d"}]}`, mid, i)
		ts := time.Date(2026, 12, 27, 0, 0, i, 0, time.UTC).Format(time.RFC3339Nano)
		exec(t, db, `INSERT INTO chat_messages (id, thread_id, message, timestamp, created_at, updated_at) VALUES (?, 'main-custom', ?, ?, 'c', 'u')`, mid, msg, ts)
	}
	if reason := s.ScheduleCompletionTitle(t.Context(), "main-custom"); reason != "" {
		t.Fatalf("ScheduleCompletionTitle(main-custom) = %q", reason)
	}
	s.FollowTitle(t.Context(), "main-custom")
	if err := db.QueryRow(`SELECT title FROM chat_threads WHERE id = 'main-custom'`).Scan(&title); err != nil || title != "My HQ" {
		t.Fatalf("main-custom title = %q (%v), want My HQ", title, err)
	}
	if len(llm.RequestsOf(mockllm.KindChat)) != 0 {
		t.Fatalf("FollowTitle should skip personal.mainThreadId, got %d LLM calls", len(llm.RequestsOf(mockllm.KindChat)))
	}

	// 4. Non-main threads still auto-generate titles normally.
	exec(t, db, `INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('regular-1', 'New Chat', '{}', 'c', ?)`, origUpdated)
	exec(t, db, `INSERT INTO chat_messages (id, thread_id, message, timestamp, created_at, updated_at) VALUES ('r1', 'regular-1', ?, '2026-12-27T00:00:01Z', 'c', 'u')`, string(jsonx.Marshal(userMsg)))
	if reason := s.ScheduleCompletionTitle(t.Context(), "regular-1"); reason != "" {
		t.Fatalf("ScheduleCompletionTitle(regular-1) = %q", reason)
	}
	for i := 0; i < 500; i++ {
		s.Titles.mu.Lock()
		busy := s.Titles.inFlight["regular-1"]
		s.Titles.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := db.QueryRow(`SELECT title FROM chat_threads WHERE id = 'regular-1'`).Scan(&title); err != nil || title != "Network status check" {
		t.Fatalf("regular-1 title = %q (%v), want Network status check", title, err)
	}
}
