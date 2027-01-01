package personal

import (
	"context"
	"strings"
	"testing"
)

// NotifyHerdrCascade is the one line about a conversation's herdr handouts
// that went along with it (Node's threadDisposal ran the cascade): nothing
// when there is nothing to say, singular and plural, the conversation's
// name from the host when the title did not come, the still-open count,
// and the user's language.
func TestNotifyHerdrCascade(t *testing.T) {
	a, h, _ := newTurnAgent(t, `{"settings":{"threadId":"main","reportResults":true},"runs":[]}`)
	ctx := context.Background()
	h.mu.Lock()
	h.threads["t1"] = true // the conversation's name comes from the host when no title came
	h.mu.Unlock()

	// Nothing taken, nothing left open: no notice.
	a.NotifyHerdrCascade(ctx, "t1", "archived", "Project A", 0, 0)
	h.mu.Lock()
	n := len(h.notices)
	h.mu.Unlock()
	if n != 0 {
		t.Fatalf("quiet cascade posted: %v", h.notices)
	}

	// Two chats went with a deletion, one stayed open.
	a.NotifyHerdrCascade(ctx, "t1", "deleted", "Project A", 2, 1)
	h.mu.Lock()
	n, notices := len(h.notices), append([]string(nil), h.notices...)
	h.mu.Unlock()
	if n != 1 || !strings.HasPrefix(notices[0], `main|2 herdr chats deleted along with “Project A”; 1 still open was left alone.|`) {
		t.Fatalf("notices: %v", notices)
	}
	if !strings.Contains(notices[0], `"title":"herdr"`) {
		t.Fatalf("notice meta: %s", notices[0])
	}

	// One chat, and the title from the host when none came.
	a.NotifyHerdrCascade(ctx, "t1", "archived", "", 1, 0)
	h.mu.Lock()
	n, notices = len(h.notices), append([]string(nil), h.notices...)
	h.mu.Unlock()
	if n != 2 || !strings.Contains(notices[1], `1 herdr chat archived along with “T t1”.`) {
		t.Fatalf("notices: %v", notices)
	}

	// Only chats left open, none taken: still said.
	a.NotifyHerdrCascade(ctx, "t1", "deleted", "", 0, 3)
	h.mu.Lock()
	n, notices = len(h.notices), append([]string(nil), h.notices...)
	h.mu.Unlock()
	if n != 3 || !strings.Contains(notices[2], "; 3 still open were left alone.") {
		t.Fatalf("notices: %v", notices)
	}

	// The user reads Chinese: the line follows.
	h.mu.Lock()
	h.recentText = "帮我看看这个"
	h.mu.Unlock()
	a.NotifyHerdrCascade(ctx, "t1", "archived", "", 1, 2)
	h.mu.Lock()
	n, notices = len(h.notices), append([]string(nil), h.notices...)
	h.mu.Unlock()
	if n != 4 || !strings.Contains(notices[3], `随「T t1」归档了 1 个 herdr 对话，另有 2 个仍打开的未动。`) {
		t.Fatalf("notices: %v", notices)
	}
}

// With no main conversation the notice has nowhere to land, and the phone
// still hears it (notifyPhone's no-destination branch) — never dropped:
// the line names the conversation, the count and the ones left open.
func TestNotifyHerdrCascadeNoMainPhones(t *testing.T) {
	a, h, _ := newTurnAgent(t, `{"settings":{"threadId":"","reportResults":true},"runs":[]}`)
	ctx := context.Background()
	h.mu.Lock()
	h.threads["t1"] = true
	h.mu.Unlock()

	a.NotifyHerdrCascade(ctx, "t1", "archived", "", 2, 1)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.notices) != 0 {
		t.Fatalf("no main: a notice was queued %v", h.notices)
	}
	if len(h.phones) != 1 {
		t.Fatalf("no main: phone pushes %v", h.phones)
	}
	// threadID "" (nothing to open), title "Alma", the body naming the
	// conversation, both chats and the one still open.
	want := `|Alma|2 herdr chats archived along with “T t1”; 1 still open was left alone.`
	if h.phones[0] != want {
		t.Fatalf("phone: %q, want %q", h.phones[0], want)
	}
}
