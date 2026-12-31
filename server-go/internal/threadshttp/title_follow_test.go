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

// With Settings → General → Title follows the conversation on, a turn Go
// finishes on its own (Node's finalizeTurn, which ran followThreadTitle,
// never sees it) checks every four user turns whether the title the model
// chose still fits, and renames the thread when the topic moved on. Before,
// such a turn never ran the check and titles stayed on the first message
// (Discord: ɴᴇᴋᴏ).
func TestFollowTitleRenamesWhenTheTopicMoves(t *testing.T) {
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
	setFollow := func(on bool) {
		exec(t, db, `INSERT OR REPLACE INTO app_settings (id, settings_data) VALUES ('default', ?)`,
			fmt.Sprintf(`{"toolModel":{"model":"p1:fast"},"quickReplyModel":{"model":"p1:busy"},"chat":{"titleFollowsConversation":%v}}`, on))
	}
	setFollow(true)

	var sent []string
	dbf := func() *sql.DB { return db }
	s := &Service{DB: dbf, ThreadSync: func(_ context.Context, typ string, data any) error {
		sent = append(sent, typ+" "+string(jsonx.Marshal(data)))
		return nil
	}}
	s.Titles = &Titles{
		Gen: &toolgen.Service{DB: dbf, Net: &providers.Streamer{DB: dbf},
			Internal: ai.Internal{RetrySleep: func(context.Context, time.Duration) error { return nil }}},
		Generic: func(s string) bool { return s == "Continue" },
	}

	n := 0
	addTurns := func(id string, k int, topic string) {
		for i := 0; i < k; i++ {
			for _, role := range []string{"user", "assistant"} {
				n++
				mid := fmt.Sprintf("%s-m%d", id, n)
				msg := fmt.Sprintf(`{"id":%q,"role":%q,"parts":[{"type":"text","text":"%s %d"}]}`, mid, role, topic, n)
				ts := time.Date(2026, 12, 21, 0, 0, n, 0, time.UTC).Format(time.RFC3339Nano)
				exec(t, db, `INSERT INTO chat_messages (id, thread_id, message, timestamp, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`, mid, id, msg, ts, ts, ts)
			}
		}
	}
	thread := func(id, title, meta string) {
		exec(t, db, `INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES (?, ?, ?, 'c', '2026-12-01T00:00:00.000Z')`, id, title, meta)
	}
	row := func(id string) (string, *jsonx.Object, string) {
		var title, raw, updated string
		if err := db.QueryRow(`SELECT title, metadata, updated_at FROM chat_threads WHERE id = ?`, id).Scan(&title, &raw, &updated); err != nil {
			t.Fatal(err)
		}
		v, _ := jsonx.Parse([]byte(raw))
		o, _ := jsonx.AsObject(v)
		return title, o, updated
	}
	follow := func(id string) {
		s.FollowTitle(t.Context(), id)
		for i := 0; i < 500; i++ {
			s.Titles.mu.Lock()
			busy := s.Titles.inFlight[id]
			s.Titles.mu.Unlock()
			if !busy {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("the title check never finished")
	}
	calls := func() int { return len(llm.RequestsOf(mockllm.KindChat)) }

	// The topic moved on: renamed, quietly (no "generating" spinner), and
	// the thread does not jump to the top of the list.
	thread("t1", "Kyoto trip", `{"autoTitle":"Kyoto trip","autoTitleTurns":1}`)
	addTurns("t1", 2, "plan a trip to Kyoto")
	addTurns("t1", 3, "find ramen in Tokyo")
	llm.SetDefault(mockllm.Reply{Text: "Tokyo ramen guide"})
	follow("t1")
	if calls() != 1 {
		t.Fatalf("%d tool-model calls, want 1", calls())
	}
	req := llm.RequestsOf(mockllm.KindChat)[0]
	if req.Model != "fast" {
		t.Fatalf("title used %q, want tool model", req.Model)
	}
	body := string(req.Body)
	if !strings.Contains(body, "Current title: Kyoto trip") || !strings.Contains(body, "output the current title exactly as it is") {
		t.Fatalf("not asked to keep or replace the title: %s", body)
	}
	title, meta, updated := row("t1")
	if title != "Tokyo ramen guide" || meta.Val("autoTitle") != "Tokyo ramen guide" || meta.Val("autoTitleTurns") != float64(5) {
		t.Fatalf("title %q, metadata %s", title, jsonx.Marshal(meta))
	}
	if updated != "2026-12-01T00:00:00.000Z" {
		t.Fatalf("updated_at moved to %s", updated)
	}
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "title_generated ") || !strings.Contains(sent[0], "Tokyo ramen guide") {
		t.Fatalf("broadcasts %q", sent)
	}

	// Too soon after the last check: nothing asked.
	addTurns("t1", 3, "find ramen in Tokyo")
	follow("t1")
	if calls() != 1 {
		t.Fatalf("checked after 3 more turns (%d calls)", calls())
	}

	// Still fits: the title stays, only the turn count moves.
	addTurns("t1", 1, "find ramen in Tokyo")
	follow("t1")
	if calls() != 2 {
		t.Fatalf("%d calls after 4 more turns, want 2", calls())
	}
	title, meta, _ = row("t1")
	if title != "Tokyo ramen guide" || meta.Val("autoTitleTurns") != float64(9) || len(sent) != 1 {
		t.Fatalf("title %q, metadata %s, broadcasts %q", title, jsonx.Marshal(meta), sent)
	}

	// A filler title never replaces one that names the topic.
	llm.SetDefault(mockllm.Reply{Text: "Continue"})
	addTurns("t1", 4, "find ramen in Tokyo")
	follow("t1")
	if title, _, _ = row("t1"); title != "Tokyo ramen guide" || calls() != 3 {
		t.Fatalf("title %q after a filler (%d calls)", title, calls())
	}

	// A title a person chose is theirs.
	thread("t2", "My own name", `{"autoTitle":"Kyoto trip","autoTitleTurns":1}`)
	addTurns("t2", 6, "anything")
	follow("t2")
	if calls() != 3 {
		t.Fatal("asked about a title a person chose")
	}

	// The setting off: nothing.
	setFollow(false)
	thread("t3", "Kyoto trip", `{"autoTitle":"Kyoto trip","autoTitleTurns":1}`)
	addTurns("t3", 6, "anything")
	follow("t3")
	if calls() != 3 {
		t.Fatal("asked with the setting off")
	}
}
