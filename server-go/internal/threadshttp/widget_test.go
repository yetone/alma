package threadshttp

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestWidgetRoute(t *testing.T) {
	node, busy, svc, obj, _ := setupB29(t)
	db := svc.DB()
	gate := &b30Gate{}
	svc.BeginWrite = gate.begin

	// Validation and missing thread are answered directly in Go.
	obj("POST", "/api/threads/t/widget", `{}`, 400)
	obj("POST", "/api/threads/t/widget", `{"title":"  ","html":"<b>x</b>"}`, 400)
	obj("POST", "/api/threads/t/widget", `{"title":"t","description":7,"html":"<b>x</b>"}`, 400)
	obj("POST", "/api/threads/t/widget", `{"title":"t","html":"   "}`, 400)
	obj("POST", "/api/threads/t/widget", `{"title":"`+strings.Repeat("x", 201)+`","html":"<b>x</b>"}`, 400)
	obj("POST", "/api/threads/t/widget", `{"title":"t","html":"`+strings.Repeat("a", widgetMaxHTMLBytes+1)+`"}`, 400)
	obj("POST", "/api/threads/t/widget", `{"title":"t","html":"<b>x</b>","messageId":"   "}`, 400)
	obj("POST", "/api/threads/t/widget", `{"title":"t","html":"<b>x</b>","messageId":7}`, 400)
	obj("POST", "/api/threads/t/widget", `{"title":"t","html":"<b>x</b>","toolCallId":7}`, 400)
	obj("POST", "/api/threads/missing/widget", `{"title":"t","html":"<b>x</b>"}`, 404)
	if node.count() != 0 {
		t.Fatalf("Node called %d times for 400/404", node.count())
	}

	// Idle write persists a finished tool-widgetRenderer part and notifies Node to index/broadcast.
	got := obj("POST", "/api/threads/t/widget", `{"title":"  Demo  ","description":"  Summary  ","html":"  <div>ok</div>\n"}`, 200)
	if strings.Join(got.Keys(), ",") != "ok,messageId" || got.Val("ok") != true {
		t.Fatalf("answer = %s", jsonx.Marshal(got))
	}
	id := got.Val("messageId").(string)
	ui, ok := strings.CutPrefix(id, "t--")
	if !ok || len(ui) < 9 {
		t.Fatalf("id = %q", id)
	}
	var message, metadata, slot string
	var parent sql.NullString
	var depth int
	if err := db.QueryRow(`SELECT message, metadata, parent_id, slot_id, depth FROM chat_messages WHERE id = ?`, id).
		Scan(&message, &metadata, &parent, &slot, &depth); err != nil {
		t.Fatal(err)
	}
	rawParsed, err := jsonx.Parse([]byte(message))
	if err != nil {
		t.Fatalf("message JSON: %v (%s)", err, message)
	}
	parsed, ok := jsonx.AsObject(rawParsed)
	if !ok {
		t.Fatalf("message not object: %s", message)
	}
	if parsed.Val("id") != ui || parsed.Val("role") != "assistant" {
		t.Fatalf("message = %s", message)
	}
	parts, _ := parsed.Val("parts").([]any)
	if len(parts) != 1 {
		t.Fatalf("parts = %s", message)
	}
	part, _ := jsonx.AsObject(parts[0])
	if part.Val("type") != "tool-widgetRenderer" || part.Val("state") != "output-available" {
		t.Fatalf("part = %s", jsonx.Marshal(part))
	}
	if tc, _ := part.Val("toolCallId").(string); !strings.HasPrefix(tc, "widget_") {
		t.Fatalf("toolCallId = %q", tc)
	}
	inObj, _ := jsonx.AsObject(part.Val("input"))
	if inObj.Val("title") != "Demo" || inObj.Val("description") != "Summary" || inObj.Val("html") != "<div>ok</div>" {
		t.Fatalf("input = %s", jsonx.Marshal(inObj))
	}
	outObj, _ := jsonx.AsObject(part.Val("output"))
	if outObj.Val("rendered") != true {
		t.Fatalf("output = %s", jsonx.Marshal(outObj))
	}
	if metadata != "{}" || parent.String != "a" || slot != id || depth != 0 {
		t.Fatalf("row: metadata=%s parent=%v slot=%s depth=%d", metadata, parent, slot, depth)
	}
	var meta string
	if err := db.QueryRow(`SELECT metadata FROM chat_threads WHERE id = 't'`).Scan(&meta); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(meta, `"activePath":["u","a","`+id+`"]`) {
		t.Fatalf("thread metadata = %s", meta)
	}
	op := node.last(t)
	if op.Val("op") != "notice-added" || op.Val("threadId") != "t" || op.Val("messageId") != id {
		t.Fatalf("op = %s", jsonx.Marshal(op))
	}

	// Description is omitted from input when absent/blank.
	got2 := obj("POST", "/api/threads/t/widget", `{"title":"Minimal","description":"  ","html":"<b>hi</b>"}`, 200)
	id2 := got2.Val("messageId").(string)
	var msg2 string
	if err := db.QueryRow(`SELECT message FROM chat_messages WHERE id = ?`, id2).Scan(&msg2); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(msg2, `"description"`) {
		t.Fatalf("blank description leaked: %s", msg2)
	}

	// Live Node-less Go turn: splices inline with afterToolCallId (or null when omitted).
	var injectedThread, injectedMsg string
	var injectedRaw []byte
	injectOK := true
	injectCalls := 0
	liveStorage := "t--live"
	localGen := false
	svc.NodeLessTurn = func(threadID string) (string, bool) {
		if threadID == "t" && liveStorage != "" {
			return liveStorage, true
		}
		return "", false
	}
	svc.LocalGen = func(threadID string) bool { return threadID == "t" && localGen }
	svc.InjectParts = func(threadID, storageID string, raw []byte) bool {
		injectCalls++
		if !injectOK {
			return false
		}
		injectedThread, injectedMsg, injectedRaw = threadID, storageID, raw
		return true
	}
	busy["t"] = true
	n := node.count()
	inj := obj("POST", "/api/threads/t/widget", `{"title":"Live","html":"<div>card</div>","messageId":"t--live","toolCallId":"call_bash_1"}`, 200)
	if inj.Val("ok") != true || inj.Val("messageId") != "t--live" || inj.Val("injected") != true {
		t.Fatalf("inject answer = %s", jsonx.Marshal(inj))
	}
	if injectedThread != "t" || injectedMsg != "t--live" || node.count() != n {
		t.Fatalf("thread=%q msg=%q nodeCalls=%d", injectedThread, injectedMsg, node.count()-n)
	}
	arrRaw, err := jsonx.Parse(injectedRaw)
	if err != nil {
		t.Fatalf("injected json: %v", err)
	}
	arr := arrRaw.([]any)
	if len(arr) != 1 {
		t.Fatalf("injected len = %d", len(arr))
	}
	entry, _ := jsonx.AsObject(arr[0])
	if entry.Val("afterToolCallId") != "call_bash_1" {
		t.Fatalf("afterToolCallId = %v", entry.Val("afterToolCallId"))
	}
	wPart, _ := jsonx.AsObject(entry.Val("part"))
	if wPart.Val("type") != "tool-widgetRenderer" || wPart.Val("state") != "output-available" {
		t.Fatalf("part = %s", jsonx.Marshal(wPart))
	}
	if tc, _ := wPart.Val("toolCallId").(string); tc == "call_bash_1" || !strings.HasPrefix(tc, "widget_") {
		t.Fatalf("widget part toolCallId collided or invalid: %q", tc)
	}

	// Missing messageId still attaches to the active turn at the tail (afterToolCallId: null).
	obj("POST", "/api/threads/t/widget", `{"title":"Tail","html":"<div>tail</div>"}`, 200)
	arrRaw, _ = jsonx.Parse(injectedRaw)
	entry, _ = jsonx.AsObject(arrRaw.([]any)[0])
	if entry.Val("afterToolCallId") != nil {
		t.Fatalf("expected null afterToolCallId, got %v", entry.Val("afterToolCallId"))
	}

	// Stale messageId while a different turn is active -> 409 without calling InjectParts or Node.
	prevCalls := injectCalls
	stale := obj("POST", "/api/threads/t/widget", `{"title":"Old","html":"<div>old</div>","messageId":"t--old"}`, 409)
	if stale.Val("error") != "Widget turn is no longer active" || injectCalls != prevCalls || node.count() != n {
		t.Fatalf("stale: %s calls=%d node=%d", jsonx.Marshal(stale), injectCalls-prevCalls, node.count()-n)
	}

	// Non-streaming Go turn (finalizing/stopping) -> 409 with exact message.
	liveStorage, localGen = "", true
	if r := obj("POST", "/api/threads/t/widget", `{"title":"X","html":"<b>x</b>","messageId":"t--live"}`, 409); r.Val("error") != "Widget turn is no longer active" {
		t.Fatalf("localGen w/ msgId: %s", jsonx.Marshal(r))
	}
	if r := obj("POST", "/api/threads/t/widget", `{"title":"X","html":"<b>x</b>"}`, 409); r.Val("error") != "Assistant message is not ready for delivery" {
		t.Fatalf("localGen w/o msgId: %s", jsonx.Marshal(r))
	}
	localGen = false

	// Node-owned busy turn -> delegates to Node with goBusy=true and relays injected response.
	node.resp = func(*jsonx.Object) *jsonx.Object {
		return statusBody(200, map[string]any{"ok": true, "messageId": "t--node-live", "injected": true})
	}
	relayed := obj("POST", "/api/threads/t/widget", `{"title":"NodeLive","html":"<b>x</b>","messageId":"t--node-live"}`, 200)
	if relayed.Val("injected") != true || relayed.Val("messageId") != "t--node-live" {
		t.Fatalf("relayed = %s", jsonx.Marshal(relayed))
	}
	if op := node.last(t); op.Val("op") != "widget" || op.Val("goBusy") != true {
		t.Fatalf("op = %s", jsonx.Marshal(op))
	}

	// Race: Node-less turn ends between NodeLessTurn and InjectParts -> falls back to standalone row.
	liveStorage, injectOK, busy["t"] = "t--ending", false, false
	node.resp = func(*jsonx.Object) *jsonx.Object { return statusBody(200, map[string]any{"ok": true}) }
	fallback := obj("POST", "/api/threads/t/widget", `{"title":"AfterRace","html":"<b>ok</b>","messageId":"t--ending"}`, 200)
	if fallback.Val("injected") != nil || !strings.HasPrefix(fallback.Val("messageId").(string), "t--") {
		t.Fatalf("fallback = %s", jsonx.Marshal(fallback))
	}
	liveStorage, injectOK = "", true

	// Busy write gate -> delegates to Node with goBusy=true.
	gate.busy = true
	node.resp = func(*jsonx.Object) *jsonx.Object {
		return statusBody(409, map[string]any{"error": "Assistant message is not ready for delivery"})
	}
	obj("POST", "/api/threads/t/widget", `{"title":"t","html":"<b>x</b>"}`, 409)
	if op := node.last(t); op.Val("op") != "widget" || op.Val("goBusy") != true {
		t.Fatalf("op = %s", jsonx.Marshal(op))
	}
	gate.busy = false

	// is_generating set (Node started a turn) -> falls through to Node's widget handler.
	exec(t, db, `UPDATE chat_threads SET is_generating = 1`)
	node.resp = func(*jsonx.Object) *jsonx.Object {
		return statusBody(409, map[string]any{"error": "Assistant message is not ready for delivery"})
	}
	obj("POST", "/api/threads/t/widget", `{"title":"t","html":"<b>x</b>"}`, 409)
	if op := node.last(t); op.Val("op") != "widget" || op.Val("goBusy") != false {
		t.Fatalf("op = %s", jsonx.Marshal(op))
	}
}
