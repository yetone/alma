package server

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/personal"
)

// The Proactive switch on default Alma's bot page turns her check-ins on
// and off: they follow the personal agent's setting, which the bot row
// never reached (#635). Another bot's switch leaves hers alone.
func TestAlmaBotProactiveReachesPersonal(t *testing.T) {
	ctx := context.Background()
	s, db, _ := botChatServer(t)
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('main', 'main', '{}', 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Bots.Registry.EnsureDefaultBot(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"settings":{"threadId":"main","proactive":true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &personal.NodeHost{DB: func() *sql.DB { return db }, Call: func(context.Context, any, bool) (any, error) { return nil, nil }}
	s.Personal = &personal.Service{Node: h}
	s.Personal.Agent = personal.New(dir, h)

	edit := func(id string, on bool) {
		t.Helper()
		before, err := s.Bots.Registry.GetBot(ctx, id)
		if err != nil || before == nil {
			t.Fatal(before, err)
		}
		after, err := s.Bots.Registry.UpdateBot(ctx, id, bots.UpdateBotInput{Proactive: &on})
		if err != nil {
			t.Fatal(err)
		}
		s.onBotEdited(ctx, before, after)
	}
	proactive := func() bool { return s.Personal.Agent.Settings().Proactive }

	// Line the bot row up with her setting first, the way it starts.
	edit(bots.DefaultBotID, true)
	if !proactive() {
		t.Fatal("turning it on turned her check-ins off")
	}
	edit(bots.DefaultBotID, false)
	if proactive() {
		t.Fatal("Alma still texts first after her switch went off")
	}
	edit(bots.DefaultBotID, true)
	if !proactive() {
		t.Fatal("Alma does not text first after her switch went on")
	}

	other, err := s.Bots.Registry.CreateBot(ctx, bots.CreateBotInput{Name: "Designer", Slug: "designer"})
	if err != nil {
		t.Fatal(err)
	}
	edit(other.ID, true)
	edit(other.ID, false)
	if !proactive() {
		t.Fatal("another bot's switch turned Alma's check-ins off")
	}
}
