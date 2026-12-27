package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

func botDeleteServer(t *testing.T) (*Server, *sql.DB, func() []string, string) {
	t.Helper()
	db, dir := openBotsServerTestDB(t)
	t.Setenv("ALMA_USER_DATA_DIR", dir)
	var mu sync.Mutex
	var sent []string
	s := &Server{cfg: Config{DataDir: dir}, db: db, Registry: router.New("")}
	ths := &threadshttp.Service{
		DB:       s.DB,
		NodeIdle: func() bool { return true },
		ThreadSync: func(_ context.Context, typ string, data any) error {
			if o, ok := jsonx.AsObject(data); ok {
				id, _ := o.Val("id").(string)
				mu.Lock()
				sent = append(sent, typ+" "+id)
				mu.Unlock()
			}
			return nil
		},
	}
	s.initBots(ths, nil)
	return s, db, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), sent...)
	}, dir
}

func botDeleteDo(t *testing.T, s *Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	rt := s.Registry.Lookup(req)
	if rt == nil {
		t.Fatalf("route not found: %s %s", method, path)
	}
	if err := rt.Handler(rec, req, raw, false); err != nil {
		t.Fatalf("handler error on %s %s: %v", method, path, err)
	}
	return rec
}

func botDeleteCreate(t *testing.T, s *Server, name string) (id, dm string) {
	t.Helper()
	rec := botDeleteDo(t, s, "POST", "/api/bots", map[string]any{"name": name})
	if rec.Code != 200 {
		t.Fatalf("POST /api/bots %s: %d %s", name, rec.Code, rec.Body.String())
	}
	var out struct {
		ID         string `json:"id"`
		DmThreadID string `json:"dmThreadId"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.ID == "" || out.DmThreadID == "" {
		t.Fatalf("POST /api/bots %s: %s (%v)", name, rec.Body.String(), err)
	}
	return out.ID, out.DmThreadID
}

func botDeleteThread(t *testing.T, db *sql.DB, id, title, meta string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES (?, ?, ?, '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z')`, id, title, meta); err != nil {
		t.Fatal(err)
	}
}

func botDeleteMsg(t *testing.T, db *sql.DB, id, threadID string) {
	t.Helper()
	msg := `{"id":"` + id + `","role":"user","parts":[{"type":"text","text":"hello"}]}`
	if _, err := db.Exec(`INSERT INTO chat_messages (id, thread_id, depth, message, timestamp, created_at, updated_at) VALUES (?, ?, 0, ?, '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z')`, id, threadID, msg); err != nil {
		t.Fatal(err)
	}
}

func botDeleteCount(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// Deleting a bot takes its chats with it: an empty DM thread is deleted for
// good (not in Recently Deleted), a thread with messages goes to Recently
// Deleted, botChat/botRoutine/botDm threads are handled too, hidden room
// lanes are deleted for good, another bot's chats stay, and the bot's folder
// goes with it. The default bot stays.
func TestDeleteBotCleansItsChatsAndSoulDir(t *testing.T) {
	s, db, sent, dir := botDeleteServer(t)

	// Empty DM thread: deleted permanently, no trash entry.
	emptyID, emptyDM := botDeleteCreate(t, s, "Empty Bot")
	if botDeleteCount(t, db, `SELECT COUNT(*) FROM chat_threads WHERE id = ?`, emptyDM) != 1 {
		t.Fatalf("empty bot DM thread %s not created", emptyDM)
	}
	if _, err := os.Stat(filepath.Join(dir, "bots", emptyID)); err != nil {
		t.Fatalf("empty bot folder before delete: %v", err)
	}
	if rec := botDeleteDo(t, s, "DELETE", "/api/bots/"+emptyID, nil); rec.Code != 200 {
		t.Fatalf("DELETE empty bot: %d %s", rec.Code, rec.Body.String())
	}
	if botDeleteCount(t, db, `SELECT COUNT(*) FROM chat_threads WHERE id = ?`, emptyDM) != 0 {
		t.Fatal("empty DM thread still in chat_threads")
	}
	if botDeleteCount(t, db, `SELECT COUNT(*) FROM thread_trash WHERE thread_id = ?`, emptyDM) != 0 {
		t.Fatal("empty DM thread went to Recently Deleted")
	}
	if _, err := os.Stat(filepath.Join(dir, "bots", emptyID)); !os.IsNotExist(err) {
		t.Fatalf("empty bot folder after delete: %v", err)
	}
	if got := sent(); !containsLine(got, "thread_deleted "+emptyDM) {
		t.Fatalf("no thread_deleted for %s: %v", emptyDM, got)
	}

	// A bot with messages in its DM, a branch, a routine run and an old DM.
	botID, dm := botDeleteCreate(t, s, "Writer Bot")
	botDeleteMsg(t, db, "m_dm1", dm)
	botDeleteMsg(t, db, "m_dm2", dm)
	botDeleteThread(t, db, "branch1", "Branch of Writer Bot", `{"branchOf":"`+dm+`","botChat":{"botId":"`+botID+`"}}`)
	botDeleteMsg(t, db, "m_branch", "branch1")
	botDeleteThread(t, db, "branch_empty", "Empty branch", `{"botChat":{"botId":"`+botID+`"}}`)
	botDeleteThread(t, db, "routine1", "Routine run", `{"isCron":true,"botRoutine":{"botId":"`+botID+`"}}`)
	botDeleteMsg(t, db, "m_routine", "routine1")
	botDeleteThread(t, db, "old_dm", "Writer Bot · old", `{"gtdStatus":"archived","botDm":{"botId":"`+botID+`","slug":"writer-bot"}}`)
	botDeleteMsg(t, db, "m_old", "old_dm")
	botDeleteThread(t, db, "lane1", "Room lane · Writer Bot · Team", `{"teamChannel":true,"botLane":{"botId":"`+botID+`","roomThreadId":"room1"}}`)
	botDeleteMsg(t, db, "m_lane", "lane1")

	// Another bot's DM thread and messages stay.
	otherID, otherDM := botDeleteCreate(t, s, "Other Bot")
	botDeleteMsg(t, db, "m_other", otherDM)

	if rec := botDeleteDo(t, s, "DELETE", "/api/bots/"+botID, nil); rec.Code != 200 {
		t.Fatalf("DELETE writer bot: %d %s", rec.Code, rec.Body.String())
	}
	for _, id := range []string{dm, "branch1", "routine1", "old_dm"} {
		if botDeleteCount(t, db, `SELECT COUNT(*) FROM chat_threads WHERE id = ?`, id) != 0 {
			t.Fatalf("thread %s still in chat_threads", id)
		}
		if botDeleteCount(t, db, `SELECT COUNT(*) FROM thread_trash WHERE thread_id = ?`, id) != 1 {
			t.Fatalf("thread %s not in thread_trash", id)
		}
		if botDeleteCount(t, db, `SELECT COUNT(*) FROM chat_messages WHERE thread_id = ?`, id) != 0 {
			t.Fatalf("messages of %s still in chat_messages", id)
		}
		if got := sent(); !containsLine(got, "thread_deleted "+id) {
			t.Fatalf("no thread_deleted for %s: %v", id, got)
		}
	}
	if n := botDeleteCount(t, db, `SELECT message_count FROM thread_trash WHERE thread_id = ?`, dm); n != 2 {
		t.Fatalf("DM trash message_count = %d, want 2", n)
	}
	for _, id := range []string{"branch_empty", "lane1"} {
		if botDeleteCount(t, db, `SELECT COUNT(*) FROM chat_threads WHERE id = ?`, id) != 0 {
			t.Fatalf("thread %s still in chat_threads", id)
		}
		if botDeleteCount(t, db, `SELECT COUNT(*) FROM thread_trash WHERE thread_id = ?`, id) != 0 {
			t.Fatalf("thread %s went to Recently Deleted", id)
		}
	}
	if botDeleteCount(t, db, `SELECT COUNT(*) FROM chat_threads WHERE id = ?`, otherDM) != 1 ||
		botDeleteCount(t, db, `SELECT COUNT(*) FROM chat_messages WHERE thread_id = ?`, otherDM) != 1 {
		t.Fatal("another bot's chat was touched")
	}
	if _, err := os.Stat(filepath.Join(dir, "bots", botID)); !os.IsNotExist(err) {
		t.Fatalf("writer bot folder after delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bots", otherID)); err != nil {
		t.Fatalf("other bot folder was removed: %v", err)
	}

	// The default bot stays, and so does its chat.
	rec := botDeleteDo(t, s, "DELETE", "/api/bots/alma", nil)
	if rec.Code != 400 {
		t.Fatalf("DELETE default bot: %d %s", rec.Code, rec.Body.String())
	}
	if botDeleteCount(t, db, `SELECT COUNT(*) FROM bots WHERE id = 'alma'`) != 1 {
		t.Fatal("default bot was deleted")
	}
}

func containsLine(lines []string, want string) bool {
	for _, l := range lines {
		if strings.TrimSpace(l) == want {
			return true
		}
	}
	return false
}
