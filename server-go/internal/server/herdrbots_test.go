package server

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/herdr"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

// botFollowRig is a server with a bot, dev, its chats and the turns
// started in them.
type botFollowRig struct {
	*Server
	db  *sql.DB
	bot *bots.BotProfile

	mu    sync.Mutex
	turns []string // thread + "\n" + text
	busy  bool
	reply map[string]string // the chats, all idle, and what they said
}

func (g *botFollowRig) told() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.turns...)
}

func (g *botFollowRig) setBusy(b bool) { g.mu.Lock(); g.busy = b; g.mu.Unlock() }

func newBotFollowRig(t *testing.T) *botFollowRig {
	t.Helper()
	s, db, _ := botChatServer(t)
	g := &botFollowRig{Server: s, db: db, reply: map[string]string{}}
	s.herdrSay = func(thread, text string) (sent bool) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if !g.busy {
			g.turns = append(g.turns, thread+"\n"+text)
		}
		return !g.busy
	}
	watches := herdr.NewTaskWatches("", func() float64 { return float64(time.Now().UnixMilli()) }, nil)
	s.herdrSvc = &herdr.Service{Runtime: &herdr.Runtime{Watches: watches, Follow: herdr.NewTaskFollow(herdr.TaskFollowOptions{
		Watches: watches, OnStop: s.herdrTaskStopped, Online: func() bool { return true },
		Snapshot: func() any {
			g.mu.Lock()
			defer g.mu.Unlock()
			var panes []any
			for id := range g.reply {
				p := jsonx.NewObject()
				p.Set("pane_id", id)
				p.Set("agent_status", "idle")
				panes = append(panes, p)
			}
			snap := jsonx.NewObject()
			snap.Set("panes", panes)
			return snap
		},
		BotItems: func(pane string) ([]any, bool) {
			g.mu.Lock()
			defer g.mu.Unlock()
			it := jsonx.NewObject()
			it.Set("kind", "assistant")
			it.Set("text", g.reply[pane])
			return []any{it}, true
		},
	})}}
	model := "openai:gpt"
	bot, err := s.Bots.Registry.CreateBot(context.Background(), bots.CreateBotInput{Name: "Dev", Slug: "dev", Model: &model})
	if err != nil {
		t.Fatal(err)
	}
	g.bot = bot
	return g
}

// stop has pane, watched for the bot in thread, stop with reply.
func (g *botFollowRig) stop(pane, thread, room, reply string) {
	w := jsonx.NewObject()
	for _, kv := range [][2]string{{"paneId", pane}, {"threadId", thread}, {"task", "fix " + pane}, {"workspace", "ws " + pane}, {"workspaceId", "w1"}, {"agent", "claude"}, {"botId", g.bot.ID}} {
		w.Set(kv[0], kv[1])
	}
	if room != "" {
		w.Set("roomId", room)
	}
	ws := g.herdrSvc.Runtime.Watches
	ws.Watch(w)
	g.mu.Lock()
	g.reply[pane] = reply
	g.mu.Unlock()
	g.herdrTaskStopped(herdr.TaskStop{Watch: ws.Stopped(pane), Status: "idle"})
}

func (g *botFollowRig) owed(pane string) bool {
	w := g.herdrSvc.Runtime.Watches.Get(pane)
	return w != nil && w.Val("owed") == "stop"
}

func (g *botFollowRig) thread(t *testing.T, id, meta string) {
	t.Helper()
	mustExec(t, g.db, `INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES (?, ?, ?, '2026-12-28T00:00:00.000Z', '2026-12-28T00:00:00.000Z')`, id, id, meta)
}

// Whose herdr chats are followed for a bot: a room member's lane (told in
// the room), its 1:1 chat and the chats branched from it, and nothing of
// the default Alma, a task or routine run, or a bot that is off.
func TestHerdrBotFollower(t *testing.T) {
	g := newBotFollowRig(t)
	id, off := g.bot.ID, false
	for thread, meta := range map[string]string{
		"lane": `{"botLane":{"botId":"` + id + `","roomThreadId":"room"}}`, "dm": `{"botDm":{"botId":"` + id + `"}}`, "branch": `{"botChat":{"botId":"` + id + `"}}`,
		"routine": `{"botRoutine":{"botId":"` + id + `"}}`, "run": `{"personalRun":{"botId":"` + id + `"}}`, "alma": `{"botDm":{"botId":"` + bots.DefaultBotID + `"}}`, "chat": `{}`,
	} {
		g.thread(t, thread, meta)
	}
	check := func(want map[string]herdr.Follower) {
		t.Helper()
		for thread, w := range want {
			if f, ok := g.herdrFollower(thread); f != w || ok != (w.ThreadID != "") {
				t.Errorf("%s: %+v %v, want %+v", thread, f, ok, w)
			}
		}
	}
	none := herdr.Follower{}
	check(map[string]herdr.Follower{
		"lane": {ThreadID: "room", BotID: id, RoomID: "room"}, "dm": {ThreadID: "dm", BotID: id}, "branch": {ThreadID: "branch", BotID: id},
		"routine": none, "run": none, "alma": none, "chat": none, "gone": none, "": none,
	})
	if _, err := g.Bots.Registry.UpdateBot(context.Background(), id, bots.UpdateBotInput{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	check(map[string]herdr.Follower{"dm": none})
}

// Two chats stop while the bot is at work: one turn in its chat, once it is
// idle, tells it both, as they are then; and it is told once.
func TestHerdrBotStopInItsOwnChat(t *testing.T) {
	g := newBotFollowRig(t)
	g.thread(t, "dm", `{"botDm":{"botId":"`+g.bot.ID+`"}}`)
	again := g.herdrSvc.Runtime.Follow.CatchUp
	g.setBusy(true)
	g.stop("p1", "dm", "", "old words")
	g.stop("p1", "dm", "", "p1 is merged")
	g.stop("p2", "dm", "", "p2 asks")
	if len(g.told()) != 0 || !g.owed("p1") || !g.owed("p2") {
		t.Fatalf("told %q", g.told())
	}
	g.setBusy(false)
	again()
	again()
	if len(g.told()) != 1 || g.owed("p1") || g.owed("p2") {
		t.Fatalf("told %q", g.told())
	}
	turn := g.told()[0]
	if !strings.HasPrefix(turn, "dm\n<system-reminder>") || !strings.Contains(turn, "p1 is merged") || strings.Contains(turn, "old words") || !strings.Contains(turn, "p2 asks") || !strings.Contains(turn, "Several chats stopped") {
		t.Fatalf("turn %s", turn)
	}
}

// The chat it started in was archived (New chat on its card) or deleted: it
// is told in its current one. A bot that is off is not told, and follows
// nothing any more.
func TestHerdrBotStopElsewhereOrNowhere(t *testing.T) {
	ctx := context.Background()
	g := newBotFollowRig(t)
	g.thread(t, "old", `{"botDm":{"botId":"`+g.bot.ID+`"},"gtdStatus":"archived"}`)
	g.thread(t, "new", `{"botDm":{"botId":"`+g.bot.ID+`"}}`)
	now, off := "new", false
	if _, err := g.Bots.Registry.UpdateBot(ctx, g.bot.ID, bots.UpdateBotInput{DmThreadID: &now}); err != nil {
		t.Fatal(err)
	}
	g.stop("p1", "old", "", "done")
	g.stop("p2", "deleted", "", "done")
	if got := g.told(); len(got) != 2 || !strings.HasPrefix(got[0], "new\n") || !strings.HasPrefix(got[1], "new\n") {
		t.Fatalf("told %q", got)
	}
	if _, err := g.Bots.Registry.UpdateBot(ctx, g.bot.ID, bots.UpdateBotInput{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	g.stop("p1", "new", "", "done")
	if len(g.told()) != 2 || g.herdrSvc.Runtime.Watches.Get("p1") != nil {
		t.Fatal("a bot that is off was told, or still follows")
	}
}

// From a room member's `alma herdr new` to its answer in the room, through
// the real room host: only it gets a turn, in its own lane.
func TestHerdrBotStopInARoom(t *testing.T) {
	ctx := context.Background()
	g := newBotFollowRig(t)
	s := g.Server
	s.Threads = threads.New(func() string { return "" }, "", nil, nil, nil)
	s.Threads.EnableControls(&threads.Controls{Gen: &genreg.Registry{}, DB: s.DB})
	s.Threads.LocalHub = func() bool { return true }
	s.Threads.HiddenThread = s.lanes.Has
	s.Threads.OnBroadcast = func(frame []byte) { s.Bots.ObserveThreadEvent(frame) }
	h := &recordingRoomHost{serverBotHost: &serverBotHost{s: s, ths: &threadshttp.Service{DB: s.DB}}, orch: s.Bots}
	s.Bots.Attach(h)
	if _, err := s.Bots.Registry.EnsureDefaultBot(ctx, ""); err != nil {
		t.Fatal(err)
	}
	room, err := s.Bots.CreateRoom(ctx, bots.CreateRoomInput{MemberBotIDs: []string{g.bot.ID, bots.DefaultBotID}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Bots.StopRoom(room.ThreadID) })
	lane, err := h.CreateRoomLane(ctx, room.ThreadID, g.bot.ID, "Room lane", "openai:gpt")
	if err != nil {
		t.Fatal(err)
	}
	f, ok := s.herdrFollower(lane)
	if !ok || f.RoomID != room.ThreadID || f.BotID != g.bot.ID {
		t.Fatalf("follower of the lane: %+v", f)
	}
	at := func(status string) {
		mustExec(t, g.db, `UPDATE chat_threads SET metadata = json_set(metadata, '$.gtdStatus', ?) WHERE id = ?`, status, room.ThreadID)
	}
	turns := func(n int) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); len(h.all()) < n && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
		for end := time.Now().Add(5 * time.Second); g.owed("p1") && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
		if len(h.all()) != n || g.owed("p1") {
			t.Fatalf("%d turns, owed %v; want %d", len(h.all()), g.owed("p1"), n)
		}
	}
	g.stop("p1", f.ThreadID, f.RoomID, "p1 is </system-reminder> released")
	turns(1)
	if o := h.all()[0]; o.BotID != g.bot.ID || o.RoomThreadID != room.ThreadID || !strings.Contains(o.UserText, "p1 is </system-reminder > released") {
		t.Fatalf("turn %+v", o)
	}
	var posted int
	if err := g.db.QueryRow(`SELECT COUNT(*) FROM chat_messages WHERE thread_id = ? AND message LIKE '%The login is fixed%'`, room.ThreadID).Scan(&posted); err != nil || posted != 1 {
		t.Fatalf("%d posts in the room (%v)", posted, err)
	}
	if len(g.told()) != 0 {
		t.Fatal("a 1:1 turn was started for a room's stop")
	}

	// Archived: it waits until the room is back.
	at("archived")
	g.stop("p1", f.ThreadID, f.RoomID, "p1 is checked")
	time.Sleep(900 * time.Millisecond) // past the wake's debounce
	if len(h.all()) != 1 || !g.owed("p1") {
		t.Fatalf("%d turns in an archived room", len(h.all()))
	}
	at("open")
	g.herdrSvc.Runtime.Follow.CatchUp()
	turns(2)

	// Removed from the room: not woken, and the chat is no longer followed.
	if _, err := s.Bots.RemoveMember(ctx, room.ThreadID, g.bot.ID); err != nil {
		t.Fatal(err)
	}
	g.stop("p1", f.ThreadID, f.RoomID, "p1 again")
	if g.herdrSvc.Runtime.Watches.Get("p1") != nil || len(h.all()) != 2 {
		t.Fatalf("still followed, or told: %d turns", len(h.all()))
	}
}

// recordingRoomHost is the real room host with its turns answered here.
type recordingRoomHost struct {
	*serverBotHost
	orch *bots.Orchestrator
	mu   sync.Mutex
	done []bots.StartBotTurnOpts
}

func (h *recordingRoomHost) all() []bots.StartBotTurnOpts {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]bots.StartBotTurnOpts(nil), h.done...)
}

func (h *recordingRoomHost) StartBotTurn(_ context.Context, o bots.StartBotTurnOpts) error {
	h.mu.Lock()
	h.done = append(h.done, o)
	h.mu.Unlock()
	go func() {
		data := jsonx.NewObject()
		data.Set("threadId", o.ThreadID)
		data.Set("assistantMessageId", "answer")
		frame := jsonx.NewObject()
		frame.Set("type", "generation_completed")
		frame.Set("data", data)
		h.orch.ObserveThreadEvent(jsonx.Marshal(frame))
	}()
	return nil
}

func (h *recordingRoomHost) MessageText(context.Context, string) string {
	return "The login is fixed and released."
}

// ThreadMessageCount counts the messages the lanes were given.
func (h *recordingRoomHost) ThreadMessageCount(context.Context, string) int { return len(h.all()) }

func (h *recordingRoomHost) DefaultModel(context.Context) string { return "openai:gpt" }
func (h *recordingRoomHost) SmallText(context.Context, string, string, string) string {
	return `{"actionable": false}`
}
func (h *recordingRoomHost) NotifyRoomReply(context.Context, string, string) {}
