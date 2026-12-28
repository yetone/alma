package telegrambridge

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/routetest"
)

// The /continue list's inline buttons: a press (callback_data "ct:<thread
// id>") switches the chat's thread in place, answers with a toast, moves
// the ✅ and says so in chat, without a web page.
func TestContinueListButtons(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	db := routetest.DB(t, `
CREATE TABLE chat_threads (id TEXT PRIMARY KEY, title TEXT NOT NULL, metadata TEXT, prompt_app_id TEXT, is_incognito INTEGER DEFAULT 0, updated_at TEXT);
CREATE TABLE chat_messages (id TEXT PRIMARY KEY, thread_id TEXT NOT NULL, role TEXT, message TEXT NOT NULL DEFAULT '{}', parent_tool_call_id TEXT, created_at TEXT);
CREATE TABLE channel_mappings (id TEXT PRIMARY KEY, platform TEXT, external_chat_id TEXT, external_user_id TEXT, thread_id TEXT, is_active INTEGER DEFAULT 0, attached INTEGER DEFAULT 0, created_at TEXT, updated_at TEXT);
INSERT INTO chat_threads (id, title, updated_at) VALUES ('t1', 'Alpha', '2026-12-28T04:00:00Z'), ('t2', 'Beta', '2026-12-28T03:00:00Z'), ('t3', 'Empty title', '2026-12-28T02:00:00Z');
UPDATE chat_threads SET title = '' WHERE id = 't3';
INSERT INTO chat_messages (id, thread_id, role, created_at) VALUES ('m1', 't1', 'user', 'x'), ('m2', 't2', 'user', 'x'), ('m3', 't3', 'user', 'x');
INSERT INTO channel_mappings (id, platform, external_chat_id, external_user_id, thread_id, is_active, attached, created_at, updated_at) VALUES ('x', 'telegram', '1001', '1001', 't1', 1, 1, 'c', 'u');
`)
	rec := &sendRec{reply: func(method string) (any, error) {
		if method == "sendMessage" {
			return parsed(t, `{"ok":true,"result":{"message_id":77}}`), nil
		}
		return parsed(t, `{"ok":true,"result":true}`), nil
	}}
	s := New(Config{Logf: func(string, ...any) {}, Send: rec.send, RT: (&rtLog{}).rt, DB: func() *sql.DB { return db }})
	b := newBot(s, "br")
	t.Cleanup(b.cancel)
	active := func() string {
		t.Helper()
		var id string
		if err := db.QueryRow(`SELECT thread_id FROM channel_mappings WHERE platform='telegram' AND is_active=1`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	// /continue list carries one callback button per thread, ✅ on the active one.
	if err := b.command(1001, 1001, "continue", "list"); err != nil {
		t.Fatal(err)
	}
	calls := rec.take()
	if len(calls) != 1 || (!strings.HasPrefix(calls[0], "br sendMessage") && !strings.HasPrefix(calls[0], "br sendRichMessage")) {
		t.Fatalf("/continue list calls %v", calls)
	}
	if !strings.Contains(calls[0], `"reply_markup":{"inline_keyboard":[[{"text":"1. Alpha ✅","callback_data":"ct:t1"}],[{"text":"2. Beta","callback_data":"ct:t2"}],[{"text":"3. Untitled","callback_data":"ct:t3"}]]}`) {
		t.Fatalf("/continue list markup: %s", calls[0])
	}
	if !strings.Contains(calls[0], `Alma 桌面上最近的对话`) {
		t.Fatalf("/continue list text: %s", calls[0])
	}
	if active() != "t1" {
		t.Fatal("list attached")
	}

	// Press 2: attaches t2, toasts, moves ✅ in the list message, confirms in chat.
	b.handleCallbackQuery("q1", 1001, 1001, "ct:t2", 24)
	calls = rec.take()
	joined := strings.Join(calls, "\n")
	if active() != "t2" {
		t.Fatalf("after ct:t2 active is %s", active())
	}
	if !strings.Contains(joined, `br answerCallbackQuery {"callback_query_id":"q1","text":"已切到「Beta」"}`) {
		t.Fatalf("toast: %s", joined)
	}
	if !strings.Contains(joined, `br editMessageText {"chat_id":1001,"message_id":24,"text":"Alma 桌面上最近的对话：`) ||
		!strings.Contains(joined, `[{"text":"1. Alpha","callback_data":"ct:t1"}],[{"text":"2. Beta ✅","callback_data":"ct:t2"}]`) {
		t.Fatalf("edit: %s", joined)
	}
	if !strings.Contains(joined, `br sendMessage {"chat_id":1001,"text":"✅ 已切到「Beta」"}`) {
		t.Fatalf("confirm: %s", joined)
	}

	// Press 2 again: already current, only the toast, no new message.
	b.handleCallbackQuery("q2", 1001, 1001, "ct:t2", 24)
	calls = rec.take()
	if len(calls) != 1 || !strings.Contains(calls[0], `"text":"已在「Beta」"`) {
		t.Fatalf("pressing the current one: %v", calls)
	}

	// A thread not in the list: refused, nothing attached.
	b.handleCallbackQuery("q3", 1001, 1001, "ct:nope", 24)
	calls = rec.take()
	if len(calls) != 1 || !strings.Contains(calls[0], `"callback_query_id":"q3","text":"这个对话已不在最近列表里`) {
		t.Fatalf("unknown thread: %v", calls)
	}
	if active() != "t2" {
		t.Fatal("unknown thread attached")
	}

	// /continue 1 still attaches without buttons; /continue list in a group
	// is refused by Run, as before.
	if err := b.command(1001, 1001, "continue", "1"); err != nil {
		t.Fatal(err)
	}
	calls = rec.take()
	if active() != "t1" || len(calls) != 1 || !strings.Contains(calls[0], "已接上桌面对话") || strings.Contains(calls[0], "callback_data") {
		t.Fatalf("/continue 1: active=%s calls=%v", active(), calls)
	}
	if err := b.command(-100, 1001, "continue", "list"); err != nil {
		t.Fatal(err)
	}
	calls = rec.take()
	if len(calls) != 1 || !strings.Contains(calls[0], "只能在和机器人的私聊里用") {
		t.Fatalf("group: %v", calls)
	}
}
