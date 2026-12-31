package telegrambridge

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/chanbind"
	"github.com/yetone/alma/server-go/internal/schema"
	"github.com/yetone/alma/server-go/internal/store"
)

// A Telegram chat bound to a bot continues the bot's DM thread instead of
// getting a thread of its own (X: Ari_Yin_).
func TestBoundChatUsesBotDMThread(t *testing.T) {
	path := filepath.Join(t.TempDir(), store.DBFile)
	if _, err := schema.Migrate(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, created_at, updated_at) VALUES ('dm_mira', 'Mira', 'c', 'u')`); err != nil {
		t.Fatal(err)
	}
	bound := map[string]bool{"42": true}
	s := New(Config{Logf: func(string, ...any) {}, DB: func() *sql.DB { return db },
		BoundChannel: func(_ context.Context, p, chat string) (chanbind.Binding, bool) {
			if p != "telegram" || !bound[chat] {
				return chanbind.Binding{}, false
			}
			return chanbind.Binding{BotID: "bot_mira", BotName: "Mira", ThreadID: "dm_mira"}, true
		}})
	b := newBot(s, "p")
	for i := 0; i < 2; i++ {
		id, isNew, _, err := b.getOrCreateMapping("42", "42", nil, nil)
		if err != nil || id != "dm_mira" || isNew {
			t.Fatalf("bound chat #%d → %q new=%v err=%v", i, id, isNew, err)
		}
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM chat_threads`).Scan(&n)
	if n != 1 {
		t.Fatalf("a bound chat made a thread: %d", n)
	}
	if bd, ok := b.binding("42"); !ok || bd.BotName != "Mira" {
		t.Fatal("binding")
	}
	if _, ok := b.binding("7"); ok {
		t.Fatal("unbound chat has a binding")
	}
}
