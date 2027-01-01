package cron

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/store"
)

// postBackDB is a conversation ("home"), a routine's run thread that belongs
// to it ("run"), and what each holds.
func postBackDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "threads.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`CREATE TABLE chat_threads (id TEXT PRIMARY KEY, title TEXT, is_generating INTEGER, metadata TEXT)`,
		`CREATE TABLE chat_messages (id TEXT PRIMARY KEY, thread_id TEXT, message TEXT, metadata TEXT)`,
		`INSERT INTO chat_threads VALUES ('home', 'Trip', 0, NULL)`,
		`INSERT INTO chat_threads VALUES ('run', '⏰ Cron: Daily news (Retry 1)', 0, '{"isCron":true,"cronFor":"home"}')`,
		`INSERT INTO chat_threads VALUES ('orphan', '⏰ Cron: Old', 0, '{"isCron":true,"cronFor":"deleted"}')`,
		`INSERT INTO chat_threads VALUES ('channel', '⏰ Cron: Channel', 0, '{"isCron":true}')`,
		`INSERT INTO chat_threads VALUES ('plain', 'Chat', 0, '{"cronFor":"home"}')`,
		`INSERT INTO chat_messages VALUES ('q1', 'run', '{}', NULL)`,
		`INSERT INTO chat_messages VALUES ('first', 'run', '{}', NULL)`,
		`INSERT INTO chat_messages VALUES ('more', 'run', '{}', NULL)`,
		// The run's own result, as the end of the run posts it.
		`INSERT INTO chat_messages VALUES ('result', 'home', '{"parts":[{"type":"text","text":"Three stories today."}]}',
			'{"personal":{"type":"routine","runId":"r1","title":"Daily news","threadId":"run"}}')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

// postBackHarness answers "response" from msgs and stores what "post" posts.
func postBackHarness(t *testing.T, db *sql.DB, msgs map[string]*jsonx.Object) *harness {
	h := newHarnessDB(t, t.TempDir(), db)
	h.handle("response", func(b *jsonx.Object) (any, error) {
		if m := msgs[toStr(b.Val("messageId"))]; m != nil {
			return m, nil
		}
		return mkObj("found", false), nil
	})
	h.handle("post", func(b *jsonx.Object) (any, error) {
		id := "posted-" + toStr(get(b.Val("meta"), "sourceMessageId"))
		msg := mkObj("parts", []any{mkObj("type", "text", "text", b.Val("text"))})
		if _, err := db.Exec(`INSERT INTO chat_messages VALUES (?, ?, ?, ?)`, id, b.Val("threadId"),
			jsonx.MarshalString(msg), jsonx.MarshalString(mkObj("personal", b.Val("meta")))); err != nil {
			return nil, err
		}
		return mkObj("id", id), nil
	})
	return h
}

func postBackReply(thread, role, text string, cards ...any) *jsonx.Object {
	return mkObj("found", true, "threadId", thread, "role", role, "finalText", text, "responseText", text, "cards", append([]any{}, cards...))
}

func (h *harness) postBack(messageID string) (int, *jsonx.Object) {
	h.t.Helper()
	body := jsonx.MarshalString(mkObj("messageId", messageID))
	r := httptest.NewRequest(http.MethodPost, "/api/cron/post-back", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Content-Length", strconv.Itoa(len(body)))
	w := httptest.NewRecorder()
	if err := h.s.routePostBack(w, r, []byte(body), false); err != nil {
		h.t.Fatal(err)
	}
	v, err := jsonx.Parse(w.Body.Bytes())
	if err != nil {
		h.t.Fatalf("%s: %v", w.Body, err)
	}
	o, _ := jsonx.AsObject(v)
	return w.Code, o
}

// TestPostBack: a follow-up reply in a routine's own thread goes to the
// conversation the routine belongs to with its cards and the routine's mark,
// once, and without a notification (X: bxgz233).
func TestPostBack(t *testing.T) {
	db := postBackDB(t)
	card := mkObj("type", "tool-Card", "toolCallId", "c1")
	h := postBackHarness(t, db, map[string]*jsonx.Object{
		"first": postBackReply("run", "assistant", "Three stories today."),
		"more":  postBackReply("run", "assistant", "The second one, in full.", card),
	})
	code, o := h.postBack("more")
	if code != 200 || o.Val("threadId") != "home" || o.Val("messageId") != "posted-more" || o.Val("already") != false {
		t.Fatalf("%d %s", code, jsonx.MarshalString(o))
	}
	posts := h.opsOf("post")
	if len(posts) != 1 {
		t.Fatalf("%d posts", len(posts))
	}
	p := posts[0]
	if p.Val("threadId") != "home" || p.Val("text") != "The second one, in full." || p.Val("silent") != true {
		t.Errorf("post = %s", jsonx.MarshalString(p))
	}
	if cards, _ := p.Val("cards").([]any); len(cards) != 1 || get(cards[0], "toolCallId") != "c1" {
		t.Errorf("cards = %v", p.Val("cards"))
	}
	if got, want := jsonx.MarshalString(p.Val("meta")), `{"type":"routine","title":"Daily news","threadId":"run","sourceMessageId":"more"}`; got != want {
		t.Errorf("meta = %s\nwant   %s", got, want)
	}

	// Pressed again: where it is already.
	if code, o := h.postBack("more"); code != 200 || o.Val("messageId") != "posted-more" || o.Val("already") != true {
		t.Errorf("again: %d %s", code, jsonx.MarshalString(o))
	}
	// The run's own result was posted when the run ended.
	if code, o := h.postBack("first"); code != 200 || o.Val("messageId") != "result" || o.Val("already") != true {
		t.Errorf("the result: %d %s", code, jsonx.MarshalString(o))
	}
	if n := len(h.opsOf("post")); n != 1 {
		t.Errorf("%d posts", n)
	}
}

// A follow-up belongs to the run's original conversation and author,
// even when the routine has since been renamed or given to another bot.
func TestPostBackNamesTheRun(t *testing.T) {
	for _, tc := range []struct{ name, before, after string }{
		{"same bot", "bot_d", "bot_d"},
		{"different bot", "bot_d", "bot_w"},
		{"back to Alma", "bot_d", ""},
		{"from Alma", "", "bot_d"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := postBackDB(t)
			h := postBackHarness(t, db, map[string]*jsonx.Object{
				"reply:run": postBackReply("run", "assistant", "Today's news."),
				"more":      postBackReply("run", "assistant", "More."),
			})
			h.s.Bot = func(_ context.Context, id string) (RoutineBot, bool) {
				return RoutineBot{ID: id, DMThreadID: "dm-" + id}, true
			}
			// Persist the real dispatch metadata, as the thread service does.
			h.handle("thread", func(b *jsonx.Object) (any, error) {
				_, err := db.Exec(`UPDATE chat_threads SET metadata = ? WHERE id = 'run'`, jsonx.MarshalString(b.Val("metadata")))
				return mkObj("id", "run"), err
			})
			job := h.mustAdd(`{"name":"Daily news","scheduleType":"every","schedule":"1h","executionMode":"main","payload":{"threadId":"home","botId":"` + tc.before + `"}}`)
			h.runNow(job)
			h.eventually("active run", func() bool { return h.active(job) != nil })
			runID := h.active(job).runID
			h.complete(job)
			h.eventually("first reply", func() bool { return h.active(job) == nil })
			if _, err := h.update(job.Val("id"), `{"name":"News, renamed","payload":{"botId":"`+tc.after+`"}}`); err != nil {
				t.Fatal(err)
			}
			if code, o := h.postBack("more"); code != 200 {
				t.Fatalf("%d %s", code, jsonx.MarshalString(o))
			}
			posts := h.opsOf("post")
			if len(posts) != 2 {
				t.Fatalf("%d posts", len(posts))
			}
			for _, p := range posts {
				m := p.Val("meta")
				if p.Val("threadId") != "home" || get(m, "jobId") != job.Val("id") || get(m, "runId") != runID || routineBotID(m) != tc.before {
					t.Errorf("post = %s", jsonx.MarshalString(p))
				}
			}
			if get(posts[1].Val("meta"), "title") != "News, renamed" {
				t.Errorf("meta = %s", jsonx.MarshalString(posts[1].Val("meta")))
			}
		})
	}
}

// The job and its run record can be gone while the conversation survives.
func TestPostBackWithoutRunRecord(t *testing.T) {
	db := postBackDB(t)
	if _, err := db.Exec(`UPDATE chat_threads SET metadata = '{"isCron":true,"cronFor":"home","botRoutine":{"botId":"bot_d"}}' WHERE id = 'run'`); err != nil {
		t.Fatal(err)
	}
	h := postBackHarness(t, db, map[string]*jsonx.Object{"more": postBackReply("run", "assistant", "More.")})
	if code, o := h.postBack("more"); code != 200 {
		t.Fatalf("%d %s", code, jsonx.MarshalString(o))
	}
	m := h.opsOf("post")[0].Val("meta")
	if get(m, "botId") != "bot_d" || get(m, "title") != "Daily news" || !isUndef(get(m, "jobId")) || !isUndef(get(m, "runId")) {
		t.Errorf("meta = %s", jsonx.MarshalString(m))
	}
}

func TestPostBackRefuses(t *testing.T) {
	db := postBackDB(t)
	h := postBackHarness(t, db, map[string]*jsonx.Object{
		"q1":      postBackReply("run", "user", "Tell me more"),
		"more":    postBackReply("run", "assistant", "More."),
		"blank":   postBackReply("run", "assistant", "  "),
		"orphan":  postBackReply("orphan", "assistant", "Hi"),
		"channel": postBackReply("channel", "assistant", "Hi"),
		"plain":   postBackReply("plain", "assistant", "Hi"),
	})
	for _, tc := range []struct {
		id   string
		code int
	}{{"", 400}, {"nope", 404}, {"q1", 400}, {"blank", 422}, {"orphan", 404}, {"channel", 400}, {"plain", 400}} {
		if code, o := h.postBack(tc.id); code != tc.code || toStr(o.Val("error")) == "undefined" {
			t.Errorf("%q: %d %s, want %d", tc.id, code, jsonx.MarshalString(o), tc.code)
		}
	}

	// The last reply of a thread that is writing isn't whole yet.
	if _, err := db.Exec(`UPDATE chat_threads SET is_generating = 1 WHERE id = 'run'`); err != nil {
		t.Fatal(err)
	}
	if code, _ := h.postBack("more"); code != 409 {
		t.Errorf("still being written: %d", code)
	}
	if _, err := db.Exec(`UPDATE chat_threads SET is_generating = 0 WHERE id = 'run'`); err != nil {
		t.Fatal(err)
	}
	if n := len(h.opsOf("post")); n != 0 {
		t.Errorf("%d posts", n)
	}

	// A busy conversation takes no post: try again, and nothing is recorded.
	h.handle("post", func(*jsonx.Object) (any, error) { return mkObj("id", nil), nil })
	if code, _ := h.postBack("more"); code != 409 {
		t.Errorf("busy: %d", code)
	}
}
