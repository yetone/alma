package server

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/jsonx"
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

	// When Alma's active main chat kept the stable "Alma" title, archiving it
	// via /new distinguishes the past chat by what was first said in it, while
	// the fresh main chat starts as "New Chat".
	if _, err := db.Exec(`UPDATE chat_threads SET title = 'Alma' WHERE id = ?`, tid); err != nil {
		t.Fatal(err)
	}
	sayInChat(t, db, tid, "m2", "user", "Check local network status", "2026-12-27T00:00:00.000Z")
	tid2, prev2, created2, err := s.newBotChat(ctx, b)
	if err != nil || prev2 != tid || !created2 || tid2 == "" || tid2 == tid {
		t.Fatal(tid2, prev2, created2, err)
	}
	var archivedTitle, freshTitle string
	if err := db.QueryRow(`SELECT title FROM chat_threads WHERE id = ?`, tid).Scan(&archivedTitle); err != nil || archivedTitle != "Alma · Check local network status" {
		t.Fatalf("archived Alma main title = %q (%v), want %q", archivedTitle, err, "Alma · Check local network status")
	}
	if err := db.QueryRow(`SELECT title FROM chat_threads WHERE id = ?`, tid2).Scan(&freshTitle); err != nil || freshTitle != "New Chat" {
		t.Fatalf("fresh Alma main title = %q (%v), want New Chat", freshTitle, err)
	}
}

// A new topic (personal newtopic.go): the fresh chat starts with the
// exchange that opened it, the one before keeps everything; a message still
// unanswered keeps the conversation where it is and leaves nothing behind.
func TestBotNewTopicTakesTheExchangeAlong(t *testing.T) {
	ctx := context.Background()
	s, db, _ := botChatServer(t)
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('main', 'Trip', '{}', 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"settings":{"threadId":"main"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &personal.NodeHost{DB: func() *sql.DB { return db }, Call: func(context.Context, any, bool) (any, error) { return nil, nil }}
	s.Personal = &personal.Service{Node: h}
	s.Personal.Agent = personal.New(dir, h)
	prev := ""
	for i, m := range [][3]string{{"m1", "user", "plan the trip"}, {"m2", "assistant", "here it is"}, {"m3", "user", "fix my css"}, {"m4", "assistant", "done"}} {
		sayInChat(t, db, "main", m[0], m[1], m[2], "2026-12-24T00:00:0"+string(rune('0'+i))+".000Z")
		if _, err := db.Exec(`UPDATE chat_messages SET slot_id = id, parent_id = NULLIF(?, ''), depth = ? WHERE id = ?`, prev, i, m[0]); err != nil {
			t.Fatal(err)
		}
		prev = m[0]
	}
	if _, err := db.Exec(`UPDATE chat_threads SET metadata = '{"activePath":["m1","m2","m3","m4"]}' WHERE id = 'main'`); err != nil {
		t.Fatal(err)
	}
	if got := s.lastSaid(ctx, "main"); got != "m3" {
		t.Fatalf("last said: %q", got)
	}
	texts := func(id string) string {
		rows, err := db.Query(`SELECT json_extract(message, '$.role') || ':' || json_extract(message, '$.parts[0].text') FROM chat_messages WHERE thread_id = ? ORDER BY depth`, id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var x string
			rows.Scan(&x)
			out = append(out, x)
		}
		return strings.Join(out, " / ")
	}
	count := func() (n int) {
		db.QueryRow(`SELECT COUNT(*) FROM chat_threads`).Scan(&n)
		return
	}

	// Another message came in and is not answered yet: nothing changes.
	sayInChat(t, db, "main", "m5", "user", "and the font", "2026-12-24T00:00:05.000Z")
	if _, err := db.Exec(`UPDATE chat_messages SET slot_id = id, parent_id = 'm4', depth = 4, metadata = '{"personalBusy":true}' WHERE id = 'm5'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE chat_threads SET metadata = '{"activePath":["m1","m2","m3","m4","m5"]}' WHERE id = 'main'`); err != nil {
		t.Fatal(err)
	}
	if got := s.lastSaid(ctx, "main"); got != "m3" {
		t.Fatalf("last said beside it: %q", got)
	}
	if id, err := s.newTopicChat(ctx, "main", "m3"); err != nil || id != "" {
		t.Fatal(id, err)
	}
	if n := count(); n != 1 || s.Personal.MainThreadID(ctx) != "main" {
		t.Fatalf("%d chats, main %q", n, s.Personal.MainThreadID(ctx))
	}
	if _, err := db.Exec(`UPDATE chat_messages SET metadata = '{"personalBusy":false}' WHERE id = 'm5'`); err != nil {
		t.Fatal(err)
	}

	// A conversation that is not her main one is left alone.
	if id, err := s.newTopicChat(ctx, "gone", "m3"); err != nil || id != "" {
		t.Fatal(id, err)
	}

	id, err := s.newTopicChat(ctx, "main", "m3")
	if err != nil || id == "" || id == "main" {
		t.Fatal(id, err)
	}
	if got := s.Personal.MainThreadID(ctx); got != id {
		t.Fatalf("main is %q, want %q", got, id)
	}
	if got := texts(id); got != "user:fix my css / assistant:done / user:and the font" {
		t.Fatalf("the new one says %q", got)
	}
	if got := texts("main"); got != "user:plan the trip / assistant:here it is / user:fix my css / assistant:done / user:and the font" {
		t.Fatalf("the old one says %q", got)
	}
	var meta string
	if err := db.QueryRow(`SELECT metadata FROM chat_threads WHERE id = ?`, id).Scan(&meta); err != nil {
		t.Fatal(err)
	}
	v, _ := jsonx.Parse([]byte(meta))
	o, _ := jsonx.AsObject(v)
	if path, _ := o.Val("activePath").([]any); len(path) != 3 {
		t.Fatalf("path: %s", meta)
	}
	if err := db.QueryRow(`SELECT metadata FROM chat_threads WHERE id = 'main'`).Scan(&meta); err != nil || !strings.Contains(meta, `"archived"`) {
		t.Fatal(meta, err)
	}
}

// Several things at once with one bot (X: @huangqiqiqiqiqi): another chat
// opens beside the main one, which stays where it is; each is the bot's, is
// put away on its own, and then is among its past chats.
func TestBotHasSeveralChatsOpen(t *testing.T) {
	ctx := context.Background()
	s, db, _ := botChatServer(t)
	model := "openai:gpt-5"
	bot, err := s.Bots.Registry.CreateBot(ctx, bots.CreateBotInput{Name: "Designer", Slug: "designer", Model: &model})
	if err != nil {
		t.Fatal(err)
	}
	main, _, _, err := s.newBotChat(ctx, bot)
	if err != nil {
		t.Fatal(err)
	}
	sayInChat(t, db, main, "m1", "user", "the logo", "2026-12-30T01:00:00.000Z")
	if _, err := db.Exec(`UPDATE chat_threads SET model = 'anthropic:claude-opus', reasoning_effort = 'high' WHERE id = ?`, main); err != nil {
		t.Fatal(err)
	}
	str := func(q string, args ...any) string {
		t.Helper()
		var v sql.NullString
		if err := db.QueryRow(q, args...).Scan(&v); err != nil {
			t.Fatal(q, err)
		}
		return v.String
	}
	open := func(want ...string) {
		t.Helper()
		got, err := threadshttp.OpenBotChats(ctx, db, bot.ID, main)
		if err != nil || len(got) != len(want) {
			t.Fatalf("open chats: %v, want %v (%v)", got, want, err)
		}
		for _, id := range want {
			if !slices.Contains(got, id) {
				t.Fatalf("open chats: %v, want %v", got, want)
			}
		}
	}

	a, created, err := s.openBotChat(ctx, bot, "")
	if err != nil || !created || a == main {
		t.Fatal(a, created, err)
	}
	if got := str(`SELECT dm_thread_id FROM bots WHERE id = ?`, bot.ID); got != main {
		t.Errorf("the bot's main chat moved to %s", got)
	}
	if got := str(`SELECT COALESCE(json_extract(metadata, '$.gtdStatus'), '') FROM chat_threads WHERE id = ?`, main); got == "archived" {
		t.Error("the main chat was archived")
	}
	if got := str(`SELECT model || ' ' || reasoning_effort FROM chat_threads WHERE id = ?`, a); got != "anthropic:claude-opus high" {
		t.Errorf("the new chat runs on %q", got)
	}
	if b, _ := s.resolveTurnBot(ctx, a, "", ""); b == nil || b.ID != bot.ID {
		t.Errorf("who answers in it: %+v", b)
	}
	// Not used yet: handed out again, not a second empty one.
	if id, created, err := s.openBotChat(ctx, bot, ""); err != nil || id != a || created {
		t.Fatal(id, created, err)
	}
	sayInChat(t, db, a, "a1", "user", "the website", "2026-12-30T02:00:00.000Z")
	b, created, err := s.openBotChat(ctx, bot, "")
	if err != nil || !created || b == a {
		t.Fatal(b, created, err)
	}
	open(a, b)
	if past, err := s.pastBotChats(ctx, mustBot(t, s, bot.ID)); err != nil || len(past) != 0 {
		t.Fatal(past, err)
	}

	// /new in one of them: a fresh one in its place, the others untouched.
	c, created, err := s.openBotChat(ctx, bot, a)
	if err != nil || !created || c == a || c == b {
		t.Fatal(c, created, err)
	}
	open(b, c)
	if past, err := s.pastBotChats(ctx, mustBot(t, s, bot.ID)); err != nil || len(past) != 1 {
		t.Fatal(past, err)
	}
	if id, created, err := s.openBotChat(ctx, bot, c); err != nil || id != c || created {
		t.Fatal("an empty chat is already the new one:", id, created, err)
	}
	for _, not := range []string{main, a, "nope"} {
		if _, _, err := s.openBotChat(ctx, bot, not); err == nil {
			t.Errorf("replaced %q, which is not an open chat of its", not)
		}
	}

	// Another model in Settings is for all of them.
	before := mustBot(t, s, bot.ID)
	next := "openai:gpt-6"
	after, err := s.Bots.Registry.UpdateBot(ctx, bot.ID, bots.UpdateBotInput{Model: &next})
	if err != nil {
		t.Fatal(err)
	}
	s.botModelToChat(ctx, before, after)
	for _, id := range []string{main, b, c} {
		if got := str(`SELECT model FROM chat_threads WHERE id = ?`, id); got != next {
			t.Errorf("%s runs on %q", id, got)
		}
	}
	if got := str(`SELECT model FROM chat_threads WHERE id = ?`, a); got == next {
		t.Error("an archived chat took the new model")
	}

	// Alma's own other chats are ordinary ones.
	alma, err := s.Bots.Registry.EnsureDefaultBot(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.openBotChat(ctx, alma, ""); err == nil {
		t.Error("a bot's chat was opened for Alma")
	}
}

func mustBot(t *testing.T, s *Server, id string) *bots.BotProfile {
	t.Helper()
	b, err := s.Bots.Registry.GetBot(context.Background(), id)
	if err != nil || b == nil {
		t.Fatal(b, err)
	}
	return b
}
