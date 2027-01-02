package threadshttp

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestG167NoticePost(t *testing.T) {
	db, _, svc := setupB26(t)
	thread(t, db, "t", "T", `{"activePath":["a1"]}`)
	message(t, db, "a1", "t", "", "2026-01-01T00:00:01.000Z", "2026-01-01T00:00:01.000Z")
	busy := map[string]bool{}
	svc.Busy = func(id string) bool { return busy[id] }
	svc.BeginWrite = func(string) (func(), bool) { return func() {}, true }
	var reindexed []string
	svc.Reindex = func(_ context.Context, _ *sql.DB, id string) (bool, error) {
		reindexed = append(reindexed, id)
		return true, nil
	}
	var log []string
	push := func(_ context.Context, typ string, data any) error {
		log = append(log, typ+" "+string(jsonx.Marshal(data)))
		return nil
	}
	meta, _ := jsonx.AsObject(parseAny(t, `{"type":"notification","app":"Mail"}`))
	reply := parseAny(t, `{"messageId":"m0","threadId":"t","role":"user","excerpt":"hi"}`)
	ctx := context.Background()

	id, created, err := svc.NoticePost(ctx, "t", "New mail", "abcdef0123456789", meta, reply, push)
	if err != nil || !created || id != "t--pn-abcdef0123456789" {
		t.Fatalf("keyed: %q created=%v %v", id, created, err)
	}
	var msg, md, parent string
	if err := db.QueryRow(`SELECT message, metadata, parent_id FROM chat_messages WHERE id = ?`, id).Scan(&msg, &md, &parent); err != nil {
		t.Fatal(err)
	}
	if msg != `{"id":"pn-abcdef0123456789","role":"assistant","parts":[{"type":"text","text":"New mail"}]}` ||
		md != `{"personal":{"type":"notification","app":"Mail"},"replyTo":{"messageId":"m0","threadId":"t","role":"user","excerpt":"hi"}}` ||
		parent != "a1" {
		t.Fatalf("row: %s %s %s", msg, md, parent)
	}
	var tmeta string
	db.QueryRow(`SELECT metadata FROM chat_threads WHERE id = 't'`).Scan(&tmeta)
	if tmeta != `{"activePath":["a1","`+id+`"]}` {
		t.Fatalf("thread metadata %s", tmeta)
	}
	if len(reindexed) != 1 || len(log) != 1 || !strings.HasPrefix(log[0], `message_added {"id":"`+id+`","threadId":"t",`) {
		t.Fatalf("reindexed %v log %q", reindexed, log)
	}

	// The same key again: the saved message, nothing posted, created=false.
	log = nil
	if again, created, err := svc.NoticePost(ctx, "t", "New mail", "abcdef0123456789", meta, nil, push); err != nil || created || again != id || len(log) != 0 {
		t.Fatalf("again: %q created=%v %v %q", again, created, err, log)
	}
	// A key noticeMessageId refuses: a fresh id under the last one, created=true.
	id2, created2, err := svc.NoticePost(ctx, "t", "x", "short", nil, nil, push)
	if err != nil || !created2 || !strings.HasPrefix(id2, "t--") || strings.HasPrefix(id2, "t--pn-") {
		t.Fatalf("unkeyed: %q created=%v %v", id2, created2, err)
	}
	db.QueryRow(`SELECT metadata, parent_id FROM chat_messages WHERE id = ?`, id2).Scan(&md, &parent)
	if md != `{"personal":{}}` || parent != id {
		t.Fatalf("unkeyed row: %s %s", md, parent)
	}

	count := func() (n int) {
		db.QueryRow(`SELECT COUNT(*) FROM chat_messages`).Scan(&n)
		return
	}
	before := count()
	busy["t"] = true
	if id, created, err := svc.NoticePost(ctx, "t", "x", "", meta, nil, push); id != "" || created || err != nil {
		t.Fatalf("busy: %q created=%v %v", id, created, err)
	}
	busy["t"] = false
	if id, created, err := svc.NoticePost(ctx, "gone", "x", "", meta, nil, push); id != "" || created || err != nil {
		t.Fatalf("gone: %q created=%v %v", id, created, err)
	}
	// The column says generating while no Go turn runs: Node's registry decides.
	exec(t, db, `UPDATE chat_threads SET is_generating = 1 WHERE id = 't'`)
	if _, created, err := svc.NoticePost(ctx, "t", "x", "", meta, nil, push); created || !errors.Is(err, ErrCronPostDefer) {
		t.Fatalf("generating: created=%v %v", created, err)
	}
	exec(t, db, `UPDATE chat_threads SET is_generating = 0 WHERE id = 't'`)
	if _, created, err := svc.NoticePost(ctx, "t", "x", "", meta, parseAny(t, `{"messageId":"m","excerpt":"a\ufffd"}`), push); created || !errors.Is(err, ErrCronPostDefer) {
		t.Fatalf("excerpt: created=%v %v", created, err)
	}
	if n := count(); n != before {
		t.Fatalf("rows %d, want %d", n, before)
	}
}

func TestG167NoticeStamps(t *testing.T) {
	db, _, svc := setupB26(t)
	var log []string
	svc.ThreadSync = func(_ context.Context, typ string, data any) error {
		log = append(log, typ+" "+string(jsonx.Marshal(data)))
		return nil
	}
	thread(t, db, "t", "T", `{"activePath":["r1"]}`)
	message(t, db, "r1", "t", "", "2026-01-01T00:00:01.000Z", "2026-01-01T00:00:01.000Z")
	exec(t, db, `UPDATE chat_messages SET message = '{"id":"r1","role":"assistant","parts":[{"type":"text","text":"hi"}]}', metadata = '{"personal":{"a":1}}' WHERE id = 'r1'`)
	md := func() (s string) {
		db.QueryRow(`SELECT metadata FROM chat_messages WHERE id = 'r1'`).Scan(&s)
		return
	}
	ctx := context.Background()

	m, _ := jsonx.AsObject(parseAny(t, `{"b":2}`))
	if err := svc.NoticeMeta(ctx, "r1", m); err != nil || md() != `{"personal":{"b":2}}` || len(log) != 1 || !strings.HasPrefix(log[0], "message_updated ") {
		t.Fatalf("meta: %v %s %q", err, md(), log)
	}
	if err := svc.NoticeMeta(ctx, "r1", nil); !errors.Is(err, ErrCronPostDefer) {
		t.Fatalf("nil meta: %v", err)
	}

	log = nil
	q := parseAny(t, `{"messageId":"u1","threadId":"t","role":"user","excerpt":"q"}`)
	if err := svc.NoticeReplyTo(ctx, "r1", q); err != nil || md() != `{"personal":{"b":2},"replyTo":{"messageId":"u1","threadId":"t","role":"user","excerpt":"q"}}` || len(log) != 1 {
		t.Fatalf("replyTo: %v %s %q", err, md(), log)
	}
	// A quote already there is never overwritten.
	log = nil
	if err := svc.NoticeReplyTo(ctx, "r1", parseAny(t, `{"messageId":"u2"}`)); err != nil || !strings.Contains(md(), `"u1"`) || len(log) != 0 {
		t.Fatalf("kept replyTo: %v %s %q", err, md(), log)
	}
	if err := svc.NoticeReplyTo(ctx, "r1", nil); err != nil || len(log) != 0 {
		t.Fatalf("no quote: %v %q", err, log)
	}

	if err := svc.NoticeHideRepeat(ctx, "r1", "r0"); err != nil || !strings.HasSuffix(md(), `,"personalDuplicateOf":"r0"}`) || len(log) != 1 {
		t.Fatalf("hide: %v %s %q", err, md(), log)
	}
	if err := svc.NoticeHideRepeat(ctx, "r1", "rX"); err != nil || !strings.Contains(md(), `"r0"`) || len(log) != 1 {
		t.Fatalf("hide kept: %v %s %q", err, md(), log)
	}
	// A row that is gone: nothing written, nothing for Node either.
	if err := svc.NoticeHideRepeat(ctx, "nope", "r0"); err != nil || len(log) != 1 {
		t.Fatalf("gone: %v %q", err, log)
	}
}

// What an ACP agent says between turns is a plain message of its own at the
// end of the chat; a busy or missing chat takes nothing.
func TestAgentPost(t *testing.T) {
	db, _, svc := setupB26(t)
	thread(t, db, "t", "T", `{"activePath":["a1"]}`)
	message(t, db, "a1", "t", "", "2026-01-01T00:00:01.000Z", "2026-01-01T00:00:01.000Z")
	busy := true
	svc.Busy = func(string) bool { return busy }
	svc.BeginWrite = func(string) (func(), bool) { return func() {}, true }
	svc.Reindex = func(context.Context, *sql.DB, string) (bool, error) { return true, nil }
	var sent []string
	push := func(_ context.Context, typ string, data any) error { sent = append(sent, typ); return nil }
	ctx := context.Background()
	if id, err := svc.AgentPost(ctx, "t", "Done.", push); id != "" || err != nil {
		t.Fatalf("busy: %q %v", id, err)
	}
	busy = false
	if id, err := svc.AgentPost(ctx, "gone", "Done.", push); id != "" || err != nil {
		t.Fatalf("gone: %q %v", id, err)
	}
	for range 2 { // the same words again are said again
		id, err := svc.AgentPost(ctx, "t", "Done.", push)
		if err != nil || id == "" {
			t.Fatalf("post: %q %v", id, err)
		}
		var msg, md string
		if err := db.QueryRow(`SELECT message, metadata FROM chat_messages WHERE id = ?`, id).Scan(&msg, &md); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(msg, `"role":"assistant","parts":[{"type":"text","text":"Done."}]`) || md != `{}` {
			t.Fatalf("row %s %s", msg, md)
		}
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM chat_messages WHERE thread_id = 't'`).Scan(&n)
	if n != 3 || len(sent) != 2 || sent[0] != "message_added" {
		t.Fatalf("rows %d, sent %v", n, sent)
	}
}
