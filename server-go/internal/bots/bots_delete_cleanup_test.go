package bots

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Deleting a bot releases the chats bound to its DM thread (each goes back
// to the thread it had before the binding) and removes its folder (SOUL.md,
// USER.md, memory).
func TestDeleteBotReleasesChannelsAndRemovesSoulDir(t *testing.T) {
	ctx := context.Background()
	db, dir := migratedDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	if _, err := reg.EnsureDefaultBot(ctx, "th_main"); err != nil {
		t.Fatal(err)
	}
	mira, err := reg.CreateBot(ctx, CreateBotInput{Name: "Mira"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(mira.SoulPath)); err != nil {
		t.Fatalf("SOUL dir before delete: %v", err)
	}
	for _, id := range []string{"dm_mira", "own_prev"} {
		if _, err := db.Exec(`INSERT INTO chat_threads (id, title, created_at, updated_at) VALUES (?, ?, 'c', 'u')`, id, id); err != nil {
			t.Fatal(err)
		}
	}
	dm := "dm_mira"
	if _, err := reg.UpdateBot(ctx, mira.ID, UpdateBotInput{DmThreadID: &dm}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.BindChannel(ctx, mira.ID, "telegram", "c1", ""); err != nil {
		t.Fatal(err)
	}
	for _, m := range []struct {
		id, thread string
		active     int
		attached   int
		updated    string
	}{
		{"m_prev", "own_prev", 0, 0, "2026-01-01T00:00:00.000Z"},
		{"m_att", "dm_mira", 1, 1, "2026-01-02T00:00:00.000Z"},
	} {
		if _, err := db.Exec(`INSERT INTO channel_mappings (id, platform, external_chat_id, external_user_id, thread_id, is_active, attached, created_at, updated_at) VALUES (?, 'telegram', 'c1', 'u1', ?, ?, ?, 'c', ?)`,
			m.id, m.thread, m.active, m.attached, m.updated); err != nil {
			t.Fatal(err)
		}
	}

	if err := reg.DeleteBot(ctx, mira.ID); err != nil {
		t.Fatalf("DeleteBot: %v", err)
	}
	if b, _ := reg.GetBot(ctx, mira.ID); b != nil {
		t.Fatalf("deleted bot still there: %+v", b)
	}
	if _, err := os.Stat(filepath.Dir(mira.SoulPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("SOUL dir after delete: %v", err)
	}
	var attActive, prevActive int
	if err := db.QueryRow(`SELECT is_active FROM channel_mappings WHERE id = 'm_att'`).Scan(&attActive); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT is_active FROM channel_mappings WHERE id = 'm_prev'`).Scan(&prevActive); err != nil {
		t.Fatal(err)
	}
	if attActive != 0 || prevActive != 1 {
		t.Fatalf("mappings after delete: attached=%d previous=%d, want 0 and 1", attActive, prevActive)
	}
	// The default bot stays.
	if err := reg.DeleteBot(ctx, DefaultBotID); err == nil {
		t.Fatal("default bot was deleted")
	}
}

// A failing delete hook rolls the bot delete back: the bot and its folder
// stay, and the after func does not run.
func TestDeleteBotHookFailureRollsBack(t *testing.T) {
	ctx := context.Background()
	db, dir := migratedDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	bot, err := reg.CreateBot(ctx, CreateBotInput{Name: "Mira"})
	if err != nil {
		t.Fatal(err)
	}
	afterRan := false
	reg.SetDeleteBotHook(func(ctx context.Context, tx *sql.Tx, b *BotProfile) (func(), error) {
		return func() { afterRan = true }, errors.New("boom")
	})
	if err := reg.DeleteBot(ctx, bot.ID); err == nil {
		t.Fatal("DeleteBot succeeded despite hook error")
	}
	if b, _ := reg.GetBot(ctx, bot.ID); b == nil {
		t.Fatal("bot was deleted despite hook error")
	}
	if _, err := os.Stat(filepath.Dir(bot.SoulPath)); err != nil {
		t.Fatalf("SOUL dir removed despite rollback: %v", err)
	}
	if afterRan {
		t.Fatal("after func ran despite rollback")
	}
}
