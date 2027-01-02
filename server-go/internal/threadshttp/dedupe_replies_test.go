package threadshttp

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func insertDedupeMsg(t *testing.T, db *sql.DB, id, threadID, parentID, msgJSON, metaJSON, stamp string) {
	t.Helper()
	var p any
	if parentID != "" {
		p = parentID
	}
	if metaJSON == "" {
		metaJSON = "{}"
	}
	exec(t, db,
		`INSERT INTO chat_messages (id, thread_id, parent_id, slot_id, depth, message, timestamp, metadata, created_at, updated_at) VALUES (?, ?, ?, ?, 0, ?, ?, ?, ?, ?)`,
		id, threadID, p, id, msgJSON, stamp, metaJSON, stamp, stamp)
}

func textMsgJSON(role, text string) string {
	b, _ := json.Marshal(map[string]any{
		"id":    "ui",
		"role":  role,
		"parts": []map[string]any{{"type": "text", "text": text}},
	})
	return string(b)
}

func dedupeCall(t *testing.T, reg *router.Registry, threadID, body string, wantCode int) map[string]any {
	t.Helper()
	rec, err := routetest.Do(t, reg, http.MethodPost, "/api/threads/"+threadID+"/dedupe-replies", body)
	if err != nil {
		t.Fatalf("dedupe-replies err: %v", err)
	}
	if rec.Code != wantCode {
		t.Fatalf("dedupe-replies status = %d, want %d; body=%s", rec.Code, wantCode, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return out
}

func TestDedupeRepliesBulkThreadWideAndRelink(t *testing.T) {
	db, reg, events := setup(t)
	const dupCount = 150
	const dupText = "PFW 双审全量完成，没有待审的论断了，守护退出"
	thread(t, db, "t1", "Alma", `{}`)

	path := make([]string, 0, dupCount+4)
	insertDedupeMsg(t, db, "u1", "t1", "", textMsgJSON("user", "start"), "{}", "2026-01-01T02:00:00.000Z")
	path = append(path, "u1")

	prev := "u1"
	for i := 0; i < dupCount; i++ {
		id := fmt.Sprintf("a%03d", i)
		text := dupText
		if i%5 == 0 {
			text = "  " + dupText + "\n"
		}
		stamp := fmt.Sprintf("2026-01-01T02:20:%02d.%03dZ", i/10, (i%10)*100)
		insertDedupeMsg(t, db, id, "t1", prev, textMsgJSON("assistant", text), "{}", stamp)
		exec(t, db, `INSERT INTO gallery_images (id, message_id) VALUES (?, ?)`, "g-"+id, id)
		exec(t, db, `INSERT INTO reference_links (id, message_id) VALUES (?, ?)`, "r-"+id, id)
		path = append(path, id)
		prev = id
	}
	insertDedupeMsg(t, db, "u2", "t1", prev, textMsgJSON("user", "stop"), "{}", "2026-01-01T02:25:00.000Z")
	path = append(path, "u2")
	insertDedupeMsg(t, db, "a_after", "t1", "u2", textMsgJSON("assistant", dupText), "{}", "2026-01-01T02:25:01.000Z")
	path = append(path, "a_after")
	// Off-path branch child pointing at one of the deleted copies must be re-linked cleanly.
	insertDedupeMsg(t, db, "branch_child", "t1", "a042", textMsgJSON("user", "branched"), "{}", "2026-01-01T02:21:00.000Z")

	metaBytes, _ := json.Marshal(map[string]any{
		"activePath": path,
		"savedTails": map[string]any{"u1": []string{"a000", "a001", "u2"}, "a005": []string{"u2"}},
	})
	exec(t, db, `UPDATE chat_threads SET metadata = ? WHERE id = 't1'`, string(metaBytes))

	out := dedupeCall(t, reg, "t1", `{}`, http.StatusOK)
	if out["success"] != true {
		t.Fatalf("success = %v", out)
	}
	data := out["data"].(map[string]any)
	if int(data["removed"].(float64)) != dupCount-1 || int(data["kept"].(float64)) != 4 {
		t.Fatalf("data = %v, want removed=%d kept=4", data, dupCount-1)
	}

	// Verify activePath and surviving parent_id chain: u1 -> a000 -> u2 -> a_after.
	var metaRaw string
	if err := db.QueryRow(`SELECT metadata FROM chat_threads WHERE id = 't1'`).Scan(&metaRaw); err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(metaRaw), &meta); err != nil {
		t.Fatal(err)
	}
	ap := meta["activePath"].([]any)
	wantPath := []string{"u1", "a000", "u2", "a_after"}
	if len(ap) != len(wantPath) {
		t.Fatalf("activePath len=%d (%v), want %v", len(ap), ap, wantPath)
	}
	for i, w := range wantPath {
		if ap[i].(string) != w {
			t.Fatalf("activePath[%d] = %v, want %s", i, ap[i], w)
		}
	}

	var u2Parent, branchParent string
	if err := db.QueryRow(`SELECT parent_id FROM chat_messages WHERE id = 'u2'`).Scan(&u2Parent); err != nil {
		t.Fatal(err)
	}
	if u2Parent != "a000" {
		t.Fatalf("u2 parent_id = %q, want a000", u2Parent)
	}
	if err := db.QueryRow(`SELECT parent_id FROM chat_messages WHERE id = 'branch_child'`).Scan(&branchParent); err != nil {
		t.Fatal(err)
	}
	if branchParent != "a000" {
		t.Fatalf("branch_child parent_id = %q, want a000", branchParent)
	}

	// Verify walkPath (tree health) agrees with surviving activePath.
	all, err := lightRows(db, "t1")
	if err != nil {
		t.Fatal(err)
	}
	rebuilt, reliable, err := walkPath(all, wantPath)
	if err != nil || !reliable || strings.Join(rebuilt, ",") != strings.Join(wantPath, ",") {
		t.Fatalf("walkPath = (%v, %v, %v), want %v", rebuilt, reliable, err, wantPath)
	}

	// Verify derived tables cleaned for deleted rows, preserved for kept row.
	var gCount, rCount int
	_ = db.QueryRow(`SELECT COUNT(*) FROM gallery_images`).Scan(&gCount)
	_ = db.QueryRow(`SELECT COUNT(*) FROM reference_links`).Scan(&rCount)
	if gCount != 1 || rCount != 1 {
		t.Fatalf("gallery=%d refs=%d, want 1 each for a000", gCount, rCount)
	}

	// Verify single batched broadcast (thread_updated + thread_messages_reloaded), never 149 message_deleted frames.
	if len(*events) != 2 || (*events)[0].typ != "thread_updated" || (*events)[1].typ != "thread_messages_reloaded" {
		t.Fatalf("events = %+v, want [thread_updated, thread_messages_reloaded]", *events)
	}
}

func TestDedupeRepliesTargetedMessageID(t *testing.T) {
	db, reg, events := setup(t)
	thread(t, db, "t1", "T", `{"activePath":["u1","a1","a2","a3","a4","u2","a5","a6"]}`)
	// Assistant block 1: a1("done"), a2("other"), a3("done"), a4("done")
	// User turn u2 separates block 2: a5("done"), a6("done")
	insertDedupeMsg(t, db, "u1", "t1", "", textMsgJSON("user", "go"), "{}", "2026-01-01T00:00:01.000Z")
	insertDedupeMsg(t, db, "a1", "t1", "u1", textMsgJSON("assistant", "done"), "{}", "2026-01-01T00:00:02.000Z")
	insertDedupeMsg(t, db, "a2", "t1", "a1", textMsgJSON("assistant", "other"), "{}", "2026-01-01T00:00:03.000Z")
	insertDedupeMsg(t, db, "a3", "t1", "a2", textMsgJSON("assistant", "done"), "{}", "2026-01-01T00:00:04.000Z")
	insertDedupeMsg(t, db, "a4", "t1", "a3", textMsgJSON("assistant", "done"), "{}", "2026-01-01T00:00:05.000Z")
	insertDedupeMsg(t, db, "u2", "t1", "a4", textMsgJSON("user", "again"), "{}", "2026-01-01T00:00:06.000Z")
	insertDedupeMsg(t, db, "a5", "t1", "u2", textMsgJSON("assistant", "done"), "{}", "2026-01-01T00:00:07.000Z")
	insertDedupeMsg(t, db, "a6", "t1", "a5", textMsgJSON("assistant", "done"), "{}", "2026-01-01T00:00:08.000Z")

	// Target the LAST copy (a4) in block 1 -> keeps earliest (a1), deletes a3 & a4, preserves a2 and block 2!
	out := dedupeCall(t, reg, "t1", `{"messageId":"a4"}`, http.StatusOK)
	data := out["data"].(map[string]any)
	if int(data["removed"].(float64)) != 2 || int(data["kept"].(float64)) != 6 {
		t.Fatalf("data = %v, want removed=2 kept=6", data)
	}
	var u2Parent string
	_ = db.QueryRow(`SELECT parent_id FROM chat_messages WHERE id = 'u2'`).Scan(&u2Parent)
	if u2Parent != "a2" {
		t.Fatalf("u2 parent_id = %q, want a2", u2Parent)
	}
	if len(*events) != 2 {
		t.Fatalf("events = %d, want 2", len(*events))
	}
}

func TestDedupeRepliesPreservesProtectedRowsAndNoOp(t *testing.T) {
	db, reg, events := setup(t)
	thread(t, db, "t1", "T", `{"activePath":["u1","u2","a_tool1","a_tool2","a_file1","a_file2","c1","c2","v1","v2"]}`)
	insertDedupeMsg(t, db, "u1", "t1", "", textMsgJSON("user", "same"), "{}", "2026-01-01T00:00:01.000Z")
	insertDedupeMsg(t, db, "u2", "t1", "u1", textMsgJSON("user", "same"), "{}", "2026-01-01T00:00:02.000Z")
	toolMsg := `{"id":"t","role":"assistant","parts":[{"type":"tool-Bash","toolCallId":"c1","state":"output-available"},{"type":"text","text":"ok"}]}`
	insertDedupeMsg(t, db, "a_tool1", "t1", "u2", toolMsg, "{}", "2026-01-01T00:00:03.000Z")
	insertDedupeMsg(t, db, "a_tool2", "t1", "a_tool1", toolMsg, "{}", "2026-01-01T00:00:04.000Z")
	fileMsg := `{"id":"f","role":"assistant","parts":[{"type":"file","mediaType":"image/png","url":"x"},{"type":"text","text":"img"}]}`
	insertDedupeMsg(t, db, "a_file1", "t1", "a_tool2", fileMsg, "{}", "2026-01-01T00:00:05.000Z")
	insertDedupeMsg(t, db, "a_file2", "t1", "a_file1", fileMsg, "{}", "2026-01-01T00:00:06.000Z")
	insertDedupeMsg(t, db, "c1", "t1", "a_file2", textMsgJSON("assistant", "summary"), `{"isCompactionIndicator":true}`, "2026-01-01T00:00:07.000Z")
	insertDedupeMsg(t, db, "c2", "t1", "c1", textMsgJSON("assistant", "summary"), `{"isCompactionSummary":true}`, "2026-01-01T00:00:08.000Z")
	insertDedupeMsg(t, db, "v1", "t1", "c2", textMsgJSON("assistant", "spoken"), `{"voice":{"url":"/v.m4a"}}`, "2026-01-01T00:00:09.000Z")
	insertDedupeMsg(t, db, "v2", "t1", "v1", textMsgJSON("assistant", "spoken"), `{"voice":{"url":"/v2.m4a"}}`, "2026-01-01T00:00:10.000Z")

	// Empty body also accepted, 0-duplicate no-op produces zero broadcasts.
	out := dedupeCall(t, reg, "t1", "", http.StatusOK)
	data := out["data"].(map[string]any)
	if int(data["removed"].(float64)) != 0 || int(data["kept"].(float64)) != 10 {
		t.Fatalf("data = %v, want removed=0 kept=10", data)
	}
	if len(*events) != 0 {
		t.Fatalf("no-op broadcast %d events, want 0", len(*events))
	}

	// Missing thread and missing messageId return 404.
	dedupeCall(t, reg, "no-such-thread", `{}`, http.StatusNotFound)
	dedupeCall(t, reg, "t1", `{"messageId":"missing-id"}`, http.StatusNotFound)

	// Generating thread returns 409.
	exec(t, db, `UPDATE chat_threads SET is_generating = 1 WHERE id = 't1'`)
	dedupeCall(t, reg, "t1", `{}`, http.StatusConflict)
}

func TestNotifyBurstDedupGuard(t *testing.T) {
	node, _, svc, obj, _ := setupB29(t)
	db := svc.DB()
	gate := &b30Gate{}
	svc.BeginWrite = gate.begin

	origNow := noticeBurstNow
	defer func() { noticeBurstNow = origNow }()
	base := time.Now().UTC()
	noticeBurstNow = func() time.Time { return base }

	// First notify inserts a new row without deduplicated key.
	first := obj("POST", "/api/threads/t/notify", `{"text":"PFW 完成，守护退出"}`, 200)
	firstID := first.Val("messageId").(string)
	if first.Val("deduplicated") != nil {
		t.Fatalf("first notify unexpectedly deduplicated: %s", jsonx.Marshal(first))
	}
	nodeCallsAfterFirst := node.count()

	// 20 rapid identical repeats within 60s are all coalesced cleanly!
	for i := 0; i < 20; i++ {
		noticeBurstNow = func() time.Time { return base.Add(time.Duration(i+1) * time.Second) }
		dup := obj("POST", "/api/threads/t/notify", `{"text":"  PFW 完成，守护退出  "}`, 200)
		if dup.Val("ok") != true || dup.Val("messageId") != firstID || dup.Val("deduplicated") != true {
			t.Fatalf("repeat %d = %s, want deduplicated messageId=%s", i, jsonx.Marshal(dup), firstID)
		}
	}
	if node.count() != nodeCallsAfterFirst {
		t.Fatalf("deduplicated notices triggered extra notice-added broadcasts: %d vs %d", node.count(), nodeCallsAfterFirst)
	}
	var count int
	_ = db.QueryRow(`SELECT COUNT(*) FROM chat_messages WHERE thread_id = 't'`).Scan(&count)
	if count != 3 { // u, a, and 1 notice
		t.Fatalf("message count = %d, want 3", count)
	}

	// Different text passes through immediately.
	diff := obj("POST", "/api/threads/t/notify", `{"text":"another message"}`, 200)
	if diff.Val("deduplicated") != nil || diff.Val("messageId") == firstID {
		t.Fatalf("different text = %s", jsonx.Marshal(diff))
	}

	// Slow runaway loop (>60s apart) is capped at 3 consecutive copies within 15m.
	now := base.Add(2 * time.Minute)
	noticeBurstNow = func() time.Time { return now }
	s1 := obj("POST", "/api/threads/t/notify", `{"text":"loop msg"}`, 200).Val("messageId").(string)
	// Backdate s1 by 90s so 2nd copy passes 60s window.
	exec(t, db, `UPDATE chat_messages SET created_at = ?, timestamp = ? WHERE id = ?`,
		now.Add(-90*time.Second).Format("2006-01-02T15:04:05.000Z"),
		now.Add(-90*time.Second).Format("2006-01-02T15:04:05.000Z"), s1)
	s2 := obj("POST", "/api/threads/t/notify", `{"text":"loop msg"}`, 200).Val("messageId").(string)
	if s2 == s1 {
		t.Fatalf("expected 2nd slow copy to insert, got %s", s2)
	}
	exec(t, db, `UPDATE chat_messages SET created_at = ?, timestamp = ? WHERE id = ?`,
		now.Add(-90*time.Second).Format("2006-01-02T15:04:05.000Z"),
		now.Add(-90*time.Second).Format("2006-01-02T15:04:05.000Z"), s2)
	s3 := obj("POST", "/api/threads/t/notify", `{"text":"loop msg"}`, 200).Val("messageId").(string)
	if s3 == s2 {
		t.Fatalf("expected 3rd slow copy to insert, got %s", s3)
	}
	exec(t, db, `UPDATE chat_messages SET created_at = ?, timestamp = ? WHERE id = ?`,
		now.Add(-90*time.Second).Format("2006-01-02T15:04:05.000Z"),
		now.Add(-90*time.Second).Format("2006-01-02T15:04:05.000Z"), s3)
	// 4th consecutive identical notice within 15m is suppressed!
	s4 := obj("POST", "/api/threads/t/notify", `{"text":"loop msg"}`, 200)
	if s4.Val("deduplicated") != true || s4.Val("messageId") != s3 {
		t.Fatalf("4th consecutive slow copy = %s, want deduplicated %s", jsonx.Marshal(s4), s3)
	}
}

func TestG167NoticePostBurstGuard(t *testing.T) {
	db, _, svc := setupB26(t)
	thread(t, db, "t", "T", `{"activePath":["a1"]}`)
	message(t, db, "a1", "t", "", "2026-01-01T00:00:01.000Z", "2026-01-01T00:00:01.000Z")
	svc.Busy = func(string) bool { return false }
	svc.BeginWrite = func(string) (func(), bool) { return func() {}, true }
	svc.Reindex = func(context.Context, *sql.DB, string) (bool, error) { return true, nil }
	var pushed int
	push := func(context.Context, string, any) error {
		pushed++
		return nil
	}
	origNow := noticeBurstNow
	defer func() { noticeBurstNow = origNow }()
	noticeBurstNow = func() time.Time { return time.Now().UTC() }

	id1, created1, err := svc.NoticePost(context.Background(), "t", "daemon done", "", nil, nil, push)
	if err != nil || !created1 || id1 == "" || pushed != 1 {
		t.Fatalf("first NoticePost: id=%q created=%v err=%v pushed=%d", id1, created1, err, pushed)
	}
	// Second unkeyed NoticePost with identical text within 60s returns existing id with created=false without pushing again.
	id2, created2, err := svc.NoticePost(context.Background(), "t", "daemon done", "", nil, nil, push)
	if err != nil || created2 || id2 != id1 || pushed != 1 {
		t.Fatalf("burst NoticePost: id2=%q want %q created=%v err=%v pushed=%d", id2, id1, created2, err, pushed)
	}
}
