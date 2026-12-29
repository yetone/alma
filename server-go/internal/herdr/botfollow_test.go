package herdr

import (
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func botWatch(pane, thread, task, bot, room string) *jsonx.Object {
	w := obj("paneId", pane, "threadId", thread, "task", task, "workspace", "ws", "workspaceId", "w1", "agent", "claude")
	if bot != "" {
		w.Set("botId", bot)
	}
	if room != "" {
		w.Set("roomId", room)
	}
	return w
}

// The runtime Alma runs gives no Items or ReadScreen: a bot is still told
// what its chat said. The personal agent's stop is as it was.
func TestBotStopReadsTheChat(t *testing.T) {
	r := newFollowRig(t)
	r.f.o.BotItems, r.f.o.Items = r.f.o.Items, nil
	r.set("p1", "idle", obj("kind", "assistant", "text", "Merged."))
	for bot, want := range map[string]string{"dev": "Merged.", "": ""} {
		if s := r.f.stopOf(botWatch("p1", "t", "x", bot, ""), "idle"); s.LastReply != want {
			t.Errorf("%q is told %q", bot, s.LastReply)
		}
	}
	rt := NewRuntime(RuntimeOptions{DataDir: t.TempDir(), NoCore: true, Home: t.TempDir(), Getenv: func(string) string { return "" }})
	if rt.Follow.o.BotItems == nil || rt.Follow.o.BotScreen == nil {
		t.Error("the runtime reads nothing for bots")
	}
}

// Who a watch is for goes from the command's conversation into the file. The
// last to send to a chat follows it, as before; two bots of one room are two.
func TestBotWatch(t *testing.T) {
	f := newHub()
	f.snap = testSnap()
	f.stops = true
	f.follower["lane"] = "room"
	f.bot = map[string]string{"lane": "dev"}
	f.calls["agent.prompt"] = func(*jsonx.Object) (any, *jsonx.Object) { return map[string]any{}, nil }
	reg, _ := hubReg(f)
	if got := routetest.Obj(t, reg, "POST", "/api/herdr/task", `{"pane":"p1","text":"fix it","thread_id":"lane"}`, 200); got.Val("followed") != true || got.Has("notFollowed") {
		t.Fatalf("send: %s", js(got))
	}
	file := filepath.Join(t.TempDir(), "task-watches.json")
	r := &Runtime{Watches: NewTaskWatches(file, func() float64 { return 1_800_000_000_000 }, nil)}
	if _, err := r.hubOp(RuntimeHubOptions{}, "watch", f.argsOf("watch")); err != nil {
		t.Fatal(err)
	}
	who := func() Follower { return FollowerOf(NewTaskWatches(file, r.Watches.now, nil).Get("p1")) }
	if who() != (Follower{"room", "dev", "room"}) {
		t.Fatalf("for %+v", who())
	}
	r.Watches.Watch(botWatch("p1", "room", "check it", "iris", "room"))
	if w := r.Watches.Get("p1"); who().BotID != "iris" || w.Val("task") != "check it" {
		t.Fatalf("watch %s", js(w))
	}
	r.Watches.Watch(botWatch("p1", "main", "release it", "", ""))
	if w := r.Watches.Get("p1"); who() != (Follower{ThreadID: "main"}) || w.Has("owed") {
		t.Fatalf("watch %s", js(w))
	}
}

// A bot is told of a stop until it is known that it was, also one no change
// was seen for; the personal agent's are left to CheckIdle.
func TestBotStopsAreOwedUntilTold(t *testing.T) {
	r := newFollowRig(t)
	ws, who := r.f.o.Watches, Follower{"room", "dev", "room"}
	ws.Watch(botWatch("p1", "room", "fix it", "dev", "room"))
	r.watch("p2") // the personal agent's
	r.set("p1", "idle", obj("kind", "assistant", "text", "all done"))
	r.set("p2", "idle")
	pass := func(ms float64) { r.mu.Lock(); r.now += ms; r.mu.Unlock() }
	catchUp := func(what string, want int) {
		t.Helper()
		r.f.CatchUp()
		if len(r.stops) != want {
			t.Fatalf("%s: %d stops handed on, want %d", what, len(r.stops), want)
		}
	}
	catchUp("before the chat had time to begin", 0)
	pass(missedAfterMS)
	catchUp("a stop nobody saw", 1)
	catchUp("not told yet", 2)
	if n := ws.Get("p1").Val("stops"); n != 1.0 {
		t.Errorf("counted as %v stops", n)
	}
	news := r.f.BotStops(who)
	if len(news) != 1 || news[0].LastReply != "all done" || len(r.f.BotStops(Follower{ThreadID: "dm", BotID: "dev"})) != 0 {
		t.Fatalf("news %v", news)
	}
	// It is sent more while it is being told: the next stop is news again.
	pass(1)
	ws.Watch(botWatch("p1", "room", "release it", "dev", "room"))
	ws.Told(news[0].Watch)
	if len(r.f.BotStops(who)) != 0 {
		t.Fatal("news while it works")
	}
	pass(missedAfterMS)
	catchUp("the next stop", 3)
	ws.Told(r.f.BotStops(who)[0].Watch)
	catchUp("told", 3)
	// Works again, and stops while nobody looks.
	r.set("p1", "working")
	r.change("p1", "idle", "working")
	pass(missedAfterMS)
	catchUp("at work", 3)
	r.set("p1", "blocked")
	catchUp("blocked", 4)
	ws.Told(r.f.BotStops(who)[0].Watch)
	// One about to be told the usual way is not handed on beside it.
	r.set("p1", "working")
	r.change("p1", "blocked", "working")
	r.set("p1", "idle")
	r.change("p1", "working", "idle")
	pass(missedAfterMS)
	catchUp("settling", 4)
	// A told chat that then sits idle is news once more.
	ws.Told(ws.Stopped("p1"))
	pass(StallMS)
	r.f.CheckIdle()
	if news := r.f.BotStops(who); len(news) != 1 || news[0].IdleMinutes == nil || *news[0].IdleMinutes != 30 {
		t.Fatalf("idle %v", news)
	}
}

// A chat that stopped too many times is told of the last time, then left.
func TestBotStopsEnd(t *testing.T) {
	ws := NewTaskWatches("", func() float64 { return 1_800_000_000_000 }, nil)
	ws.Watch(botWatch("p1", "room", "x", "dev", "room"))
	var w *jsonx.Object
	for range MaxStops {
		w = ws.Stopped("p1")
	}
	if ws.Get("p1") == nil {
		t.Fatal("dropped untold")
	}
	if ws.Told(w); ws.Get("p1") != nil {
		t.Fatal("still followed")
	}
}
