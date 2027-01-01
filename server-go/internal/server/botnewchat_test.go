package server

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lead"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

func botChatServer(t *testing.T) (*Server, *sql.DB, *[]string) {
	t.Helper()
	db, dir := openBotsServerTestDB(t)
	t.Setenv("ALMA_USER_DATA_DIR", dir)
	var sent []string
	s := &Server{db: db, Bots: bots.NewOrchestrator(bots.NewRegistry(func() *sql.DB { return db }, dir))}
	s.cfg.DataDir = dir
	s.botThreads = &threadshttp.Service{
		DB: func() *sql.DB { return db },
		ThreadSync: func(_ context.Context, typ string, data any) error {
			if o, ok := jsonx.AsObject(data); ok {
				id, _ := o.Val("id").(string)
				sent = append(sent, typ+" "+id)
			}
			return nil
		},
	}
	return s, db, &sent
}

func sayInChat(t *testing.T, db *sql.DB, thread, id, role, text, at string) {
	t.Helper()
	msg := `{"id":"` + id + `","role":"` + role + `","parts":[{"type":"text","text":"` + text + `"}]}`
	if _, err := db.Exec(`INSERT INTO chat_messages (id, thread_id, depth, message, timestamp, created_at, updated_at) VALUES (?, ?, 0, ?, ?, ?, ?)`,
		id, thread, msg, at, at, at); err != nil {
		t.Fatal(err)
	}
}

// A bot's /new (Discord: stir98): a fresh chat takes the place of the
// current one with its model, workspace and settings; the old one goes to
// Archived, whole, under a name that tells it apart, and is listed under
// the bot. A chat with nothing in it is already the new one.
func TestBotNewChatTakesThePlaceOfTheOldOne(t *testing.T) {
	ctx := context.Background()
	s, db, sent := botChatServer(t)
	model := "openai:gpt-5"
	bot, err := s.Bots.Registry.CreateBot(ctx, bots.CreateBotInput{Name: "Designer", Slug: "designer", Model: &model})
	if err != nil {
		t.Fatal(err)
	}
	fresh := func() *bots.BotProfile {
		b, err := s.Bots.Registry.GetBot(ctx, bot.ID)
		if err != nil || b == nil {
			t.Fatal(b, err)
		}
		return b
	}

	// None yet: the first one is made, nothing is archived.
	first, prev, created, err := s.newBotChat(ctx, bot)
	if err != nil || first == "" || prev != "" || !created {
		t.Fatal(first, prev, created, err)
	}
	// Still empty: it stays, however often it is asked for.
	for i := 0; i < 2; i++ {
		if id, prev, created, err := s.newBotChat(ctx, bot); err != nil || id != first || prev != "" || created {
			t.Fatal(id, prev, created, err)
		}
	}

	if _, err := db.Exec(`INSERT INTO workspaces (id, path, name, created_at, updated_at) VALUES ('wsP', '/w/p', 'P', 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	const old = "2026-12-01T00:00:00.000Z"
	if _, err := db.Exec(`UPDATE chat_threads SET model = 'anthropic:opus', workspace_id = 'wsP', reasoning_effort = 'high', fast_mode = 1, updated_at = ? WHERE id = ?`, old, first); err != nil {
		t.Fatal(err)
	}
	sayInChat(t, db, first, "m1", "user", "  Draw the   login page for the shop, with two buttons and a logo", old)
	sayInChat(t, db, first, "m2", "assistant", "Here it is", old)

	*sent = nil
	second, prev, created, err := s.newBotChat(ctx, bot) // the profile from before: the current one is read again
	if err != nil || second == "" || second == first || prev != first || !created {
		t.Fatal(second, prev, created, err)
	}
	if b := fresh(); b.DmThreadID == nil || *b.DmThreadID != second {
		t.Fatal(b.DmThreadID)
	}
	if got, err := s.ensureBotDMThread(ctx, fresh()); err != nil || got != second {
		t.Fatal(got, err)
	}
	row := func(id string) (title, model, ws, effort, updated string, fast bool, md string) {
		t.Helper()
		if err := db.QueryRow(`SELECT title, model, workspace_id, reasoning_effort, updated_at, COALESCE(fast_mode, 0), metadata FROM chat_threads WHERE id = ?`, id).
			Scan(&title, &model, &ws, &effort, &updated, &fast, &md); err != nil {
			t.Fatal(id, err)
		}
		return
	}
	title, m, ws, effort, _, fast, md := row(second)
	if title != "Designer" || m != "anthropic:opus" || ws != "wsP" || effort != "high" || !fast || !strings.Contains(md, `"botId":"`+bot.ID+`"`) || strings.Contains(md, "archived") {
		t.Fatal(title, m, ws, effort, fast, md)
	}
	title, _, _, _, updated, _, md := row(first)
	if title != "Designer · Draw the login page for the shop, with t…" || updated != old {
		t.Fatal(title, updated)
	}
	if !strings.Contains(md, `"gtdStatus":"archived"`) || !strings.Contains(md, `"archivedFrom":"inbox"`) || !strings.Contains(md, `"botDm"`) {
		t.Fatal(md)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM chat_messages WHERE thread_id = ?`, first).Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if got := strings.Join(*sent, ","); !strings.Contains(got, "thread_updated "+first) || !strings.Contains(got, "thread_updated "+second) {
		t.Fatal(got)
	}
	// Both still speak as the bot.
	for _, id := range []string{first, second} {
		if b, _ := s.resolveTurnBot(ctx, id, "", ""); b == nil || b.ID != bot.ID {
			t.Fatal(id, b)
		}
	}

	past, err := s.pastBotChats(ctx, fresh())
	if err != nil || len(past) != 1 {
		t.Fatal(past, err)
	}
	p, _ := jsonx.AsObject(past[0])
	if p.Val("threadId") != first || p.Val("until") != old || p.Val("title") != title {
		t.Fatal(string(jsonx.Marshal(p)))
	}
	// Another bot's chats are not among them, nor is a chat whose metadata
	// is broken in the way.
	other, err := s.Bots.Registry.CreateBot(ctx, bots.CreateBotInput{Name: "Writer", Slug: "writer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('bad', 'Bad', '{', 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	if past, err := s.pastBotChats(ctx, other); err != nil || len(past) != 0 {
		t.Fatal(past, err)
	}
}

// A chat the person named keeps its name when it is archived, and one with
// only a picture in it keeps the bot's.
func TestBotNewChatKeepsANameGivenByHand(t *testing.T) {
	ctx := context.Background()
	s, db, _ := botChatServer(t)
	bot, err := s.Bots.Registry.CreateBot(ctx, bots.CreateBotInput{Name: "Designer", Slug: "designer"})
	if err != nil {
		t.Fatal(err)
	}
	const at = "2026-12-01T00:00:00.000Z"
	for i, c := range []struct{ title, text, want string }{
		{"Shop redesign", "Draw it", "Shop redesign"},
		{"", "", "Designer"},
		{"", "短一点", "Designer · 短一点"},
	} {
		id, _, _, err := s.newBotChat(ctx, bot)
		if err != nil {
			t.Fatal(i, err)
		}
		if c.title != "" {
			if _, err := db.Exec(`UPDATE chat_threads SET title = ? WHERE id = ?`, c.title, id); err != nil {
				t.Fatal(err)
			}
		}
		sayInChat(t, db, id, "m"+id, "user", c.text, at)
		if _, prev, _, err := s.newBotChat(ctx, bot); err != nil || prev != id {
			t.Fatal(i, prev, err)
		}
		var title string
		if err := db.QueryRow(`SELECT title FROM chat_threads WHERE id = ?`, id).Scan(&title); err != nil || title != c.want {
			t.Fatalf("%d: %q, want %q (%v)", i, title, c.want, err)
		}
	}
}

// The default bot is Alma: its chat is her main conversation, also after
// that moved on from the card, and its /new moves both on together, the
// old one staying under her past conversations.
func TestBotNewChatOfAlmaMovesHerMainOn(t *testing.T) {
	ctx := context.Background()
	s, db, _ := botChatServer(t)
	for _, id := range []string{"left", "main"} {
		if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES (?, ?, '{}', 'x', 'x')`, id, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Bots.Registry.EnsureDefaultBot(ctx, "left"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"settings":{"threadId":"main"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &personal.NodeHost{DB: func() *sql.DB { return db }, Call: func(context.Context, any, bool) (any, error) { return nil, nil }}
	s.Personal = &personal.Service{Node: h}
	s.Personal.Agent = personal.New(dir, h)
	sayInChat(t, db, "main", "m1", "user", "plan the week", "2026-12-24T00:00:00.000Z")

	bot, err := s.Bots.Registry.GetBot(ctx, bots.DefaultBotID)
	if err != nil || bot == nil {
		t.Fatal(bot, err)
	}
	if id, err := s.ensureBotDMThread(ctx, bot); err != nil || id != "main" {
		t.Fatalf("Alma's bot opens %q (%v), want her main conversation", id, err)
	}
	tid, prev, created, err := s.newBotChat(ctx, bot)
	if err != nil || prev != "main" || !created || tid == "" || tid == "main" {
		t.Fatal(tid, prev, created, err)
	}
	if got := s.Personal.MainThreadID(ctx); got != tid {
		t.Fatalf("her main conversation is %q, want %q", got, tid)
	}
	b, _ := s.Bots.Registry.GetBot(ctx, bots.DefaultBotID)
	if b == nil || b.DmThreadID == nil || *b.DmThreadID != tid {
		t.Fatalf("the bot's chat: %+v", b)
	}
	past, err := s.pastBotChats(ctx, b)
	if err != nil || len(past) != 1 {
		t.Fatal(past, err)
	}
	if o, ok := jsonx.AsObject(past[0]); !ok || o.Val("threadId") != "main" {
		t.Fatalf("past: %v", past[0])
	}
}

// Legacy non-default bot DMs missing metadata.botDm or carrying a legacy
// archive mark are healed on open without writing gtdStatus "inbox", and /new
// stops lead mode on the archived DM so children no longer wake or revive it.
func TestBotNewChatHealsLegacyDMAndStopsLeadOnArchivedDM(t *testing.T) {
	ctx := context.Background()
	s, db, _ := botChatServer(t)
	s.leads = lead.New(lead.Options{
		File:    filepath.Join(t.TempDir(), "leads.json"),
		Host:    &leadHost{s: s},
		Tick:    time.Hour,
		NoHooks: true,
	})
	t.Cleanup(s.leads.Stop)

	bot, err := s.Bots.Registry.CreateBot(ctx, bots.CreateBotInput{Name: "Quant Architect", Slug: "quant-architect"})
	if err != nil {
		t.Fatal(err)
	}
	const oldID = "qa-legacy-dm"
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES (?, 'Quant Architect', '{"gtdStatus":"archived","archivedFrom":"inbox"}', '2026-12-01T00:00:00.000Z', '2026-12-01T00:00:00.000Z')`, oldID); err != nil {
		t.Fatal(err)
	}
	dm := oldID
	if _, err := s.Bots.Registry.UpdateBot(ctx, bot.ID, bots.UpdateBotInput{DmThreadID: &dm}); err != nil {
		t.Fatal(err)
	}
	bot, _ = s.Bots.Registry.GetBot(ctx, bot.ID)

	// Opening the active legacy DM backfills botDm and clears "archived" without setting "inbox".
	if got, err := s.ensureBotDMThread(ctx, bot); err != nil || got != oldID {
		t.Fatalf("ensureBotDMThread = %q, %v", got, err)
	}
	var md string
	if err := db.QueryRow(`SELECT metadata FROM chat_threads WHERE id = ?`, oldID).Scan(&md); err != nil {
		t.Fatal(err)
	}
	if v, err := jsonx.Parse([]byte(md)); err != nil {
		t.Fatal(err)
	} else if o, _ := jsonx.AsObject(v); o.Val("gtdStatus") != nil || o.Val("botDm") == nil {
		t.Fatalf("healed legacy DM metadata = %s, want botDm present and nil gtdStatus", md)
	}

	// Put the active DM into lead mode, add a message, then rotate with /new.
	sayInChat(t, db, oldID, "m1", "user", "backtest factor A", "2026-12-02T00:00:00.000Z")
	startBody := jsonx.NewObject()
	startBody.Set("ref", lead.AlmaRef(oldID))
	if _, err := s.leads.StartLead(ctx, startBody); err != nil {
		t.Fatal(err)
	}
	if !s.leads.IsLeadThread(oldID) {
		t.Fatal("expected old DM to be an active lead before /new")
	}

	newID, prev, created, err := s.newBotChat(ctx, bot)
	if err != nil || !created || prev != oldID || newID == "" || newID == oldID {
		t.Fatalf("newBotChat = %q, %q, %v, %v", newID, prev, created, err)
	}
	if s.leads.IsLeadThread(oldID) {
		t.Fatal("archived old DM is still an active lead after /new")
	}
	// Old DM stays archived under Past chats, still resolves to Quant Architect,
	// and sending in it never revives gtdStatus back to "inbox".
	if !s.botThreads.ReviveOnSend(ctx, oldID, true) {
		t.Fatal("ReviveOnSend on past DM failed")
	}
	if err := db.QueryRow(`SELECT metadata FROM chat_threads WHERE id = ?`, oldID).Scan(&md); err != nil {
		t.Fatal(err)
	}
	if v, err := jsonx.Parse([]byte(md)); err != nil {
		t.Fatal(err)
	} else if o, _ := jsonx.AsObject(v); o.Val("gtdStatus") != "archived" {
		t.Fatalf("past DM gtdStatus = %v after send, want archived (meta=%s)", o.Val("gtdStatus"), md)
	}
	if resolved, _ := s.resolveTurnBot(ctx, oldID, "", ""); resolved == nil || resolved.ID != bot.ID {
		t.Fatalf("past DM resolved bot = %+v, want %s", resolved, bot.ID)
	}
	fresh, _ := s.Bots.Registry.GetBot(ctx, bot.ID)
	past, err := s.pastBotChats(ctx, fresh)
	if err != nil || len(past) != 1 {
		t.Fatalf("pastBotChats = %+v, %v", past, err)
	}
}
