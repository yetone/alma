package cron

import (
	"context"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func withBots(h *harness) {
	h.s.Bot = func(_ context.Context, id string) (RoutineBot, bool) {
		if id == "designer" || id == "bot_d" {
			return RoutineBot{ID: "bot_d", DMThreadID: "dm-designer", Model: "bot:model", ReasoningEffort: "high", WorkspaceID: "ws-d"}, true
		}
		return RoutineBot{}, false
	}
	h.s.ThreadBot = func(_ context.Context, tid string) string {
		if tid == "dm-designer" {
			return "bot_d"
		}
		return ""
	}
}

func TestRoutineOwnerEdit(t *testing.T) {
	h := newHarness(t)
	withBots(h)
	j := h.mustAdd(`{"name":"digest","scheduleType":"every","schedule":"1h","payload":{"botId":"designer","agentTurn":"review","threadId":"private","deliverTo":"old","deliveryPlatform":"discord","sourceThreadId":"dm-designer"}}`)
	id := j.Val("id")
	if _, err := h.update(id, `{"name":"invalid","payload":{"botId":"missing"}}`); err == nil || h.job(j).Val("name") != "digest" {
		t.Fatal("unknown owner changed the job")
	}
	// An explicit return to Alma must not infer the bot from sourceThreadId.
	next, err := h.update(id, `{"payload":{"botId":"alma"}}`)
	if err != nil || jobBotID(next) != "" || truthy(get(next.Val("payload"), "threadId")) || truthy(get(next.Val("payload"), "deliverTo")) {
		t.Fatal("the old destination survived reassignment", err, jsonx.MarshalString(next))
	}
	next, err = h.update(id, `{"payload":{"botId":"designer","deliverTo":"new","deliveryPlatform":"discord"}}`)
	if err != nil || jobBotID(next) != "bot_d" || get(next.Val("payload"), "deliverTo") != "new" || len(h.s.BotRoutines("bot_d")) != 1 {
		t.Fatal("a new assignment must retain its explicit destination and stable bot ID", err)
	}
	next, err = h.update(id, `{"payload":{"botId":"designer","agentTurn":"updated"}}`)
	if err != nil || get(next.Val("payload"), "deliverTo") != "new" {
		t.Fatal("saving the same owner lost its destination", err)
	}
	for _, flag := range []string{"viaAgent", "personalCheckIn", "botCheckIn"} {
		payload := `{"` + flag + `":true}`
		owner := "designer"
		if flag == "botCheckIn" {
			payload = `{"botId":"designer","botCheckIn":true}`
			owner = "alma"
		}
		job := h.mustAdd(`{"name":"managed","scheduleType":"every","schedule":"1h","payload":` + payload + `}`)
		if _, err := h.update(job.Val("id"), `{"payload":{"botId":"`+owner+`"}}`); err == nil {
			t.Fatalf("reassigned a managed %s job", flag)
		}
	}
}

func TestBotRoutineWithoutRegistry(t *testing.T) {
	h := newHarness(t)
	if _, err := h.add(`{"name":"digest","scheduleType":"every","schedule":"1h","payload":{"botId":"bot_d"}}`); err == nil {
		t.Fatal("created a bot job without the bot service")
	}
	// Jobs written before the registry was disabled can still be on disk.
	if _, _, err := h.s.routineBot(mkObj("botId", "bot_d")); err == nil {
		t.Fatal("a saved bot routine would run as the personal agent")
	}
	if _, owned, err := h.s.routineBot(mkObj("botId", "alma")); err != nil || owned {
		t.Fatal("a normal job should still work", err)
	}
}

// A bot's routine is a cron job with payload.botId: a slug is stored as
// the bot's id, a job asked for in the bot's DM is the bot's, an unknown
// bot is refused, and the default agent's jobs carry none.
func TestBotRoutineTagging(t *testing.T) {
	h := newHarness(t)
	withBots(h)
	j := h.mustAdd(`{"name":"standup","scheduleType":"cron","schedule":"0 9 * * *","executionMode":"main","payload":{"botId":"designer","agentTurn":"plan the day"}}`)
	if got := get(get(j, "payload"), "botId"); got != "bot_d" {
		t.Fatalf("slug kept: %v", got)
	}
	j = h.mustAdd(`{"name":"asked in DM","scheduleType":"every","schedule":"1h","payload":{"sourceThreadId":"dm-designer","agentTurn":"x"}}`)
	if got := get(get(j, "payload"), "botId"); got != "bot_d" {
		t.Fatalf("a job asked for in the bot's DM is not the bot's: %v", got)
	}
	j = h.mustAdd(`{"name":"alma's","scheduleType":"every","schedule":"1h","payload":{"sourceThreadId":"main-chat","agentTurn":"x"}}`)
	if get(j, "payload").(*jsonx.Object).Has("botId") {
		t.Fatalf("the default agent's job got a bot: %s", jsonx.MarshalString(j))
	}
	j = h.mustAdd(`{"name":"explicit alma","scheduleType":"every","schedule":"1h","payload":{"botId":"alma","agentTurn":"x"}}`)
	if get(j, "payload").(*jsonx.Object).Has("botId") {
		t.Fatalf("botId alma kept: %s", jsonx.MarshalString(j))
	}
	if _, err := h.add(`{"name":"ghost","scheduleType":"every","schedule":"1h","payload":{"botId":"nobody","agentTurn":"x"}}`); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unknown bot: %v", err)
	}
	if n := len(h.s.BotRoutines("bot_d")); n != 2 {
		t.Fatalf("bot routines = %d, want 2", n)
	}
	if n := len(h.s.BotRoutines("")); n != 2 {
		t.Fatalf("alma routines = %d, want 2", n)
	}
	// What GET /api/bots/:id/routines sends: the list inside a map. Each
	// job keeps its id, name, schedule and next run (it once went out as
	// {}, a Routines list of empty rows).
	out := jsonx.MarshalString(map[string]any{"routines": h.s.BotRoutines("bot_d")})
	for _, want := range []string{`"name":"standup"`, `"schedule":"0 9 * * *"`, `"enabled":true`, `"nextRunAt":`, `"id":"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("routines JSON lacks %s: %s", want, out)
		}
	}
	if n := h.s.RemoveBotRoutines("bot_d"); n != 2 {
		t.Fatalf("removed %d, want 2", n)
	}
	if n := len(h.s.BotRoutines("bot_d")); n != 0 || len(h.s.BotRoutines("")) != 2 {
		t.Fatalf("after delete: bot %d, alma %d", n, len(h.s.BotRoutines("")))
	}
}

// A bot's main-session routine runs in the bot's DM, its run thread speaks
// as the bot, and its card is the bot's.
func TestBotRoutineRunsInBotDM(t *testing.T) {
	h := newHarness(t)
	h.s.MainThread = func(context.Context) string { return "main-chat" }
	withBots(h)
	job := h.mustAdd(`{"name":"standup","scheduleType":"at","schedule":"2026-09-12T16:07:27Z","executionMode":"main","payload":{"botId":"designer","systemEvent":"plan the day"}}`)
	h.due(job)
	h.eventually("the prepare", func() bool { return len(h.opsOf("main-prepare")) == 1 })
	if tid := h.opsOf("main-prepare")[0].Val("threadId"); tid != "dm-designer" {
		t.Fatalf("ran in %v, want the bot's DM", tid)
	}
	h.eventually("the run thread", func() bool { return len(h.opsOf("thread")) == 1 })
	md := get(h.opsOf("thread")[0], "metadata")
	if get(get(md, "botRoutine"), "botId") != "bot_d" || get(md, "cronFor") != "dm-designer" {
		t.Fatalf("run thread metadata: %s", jsonx.MarshalString(md))
	}
	if e := h.opsOf("thread")[0].Val("reasoningEffort"); e != "high" {
		t.Fatalf("effort %v, want the bot's", e)
	}
	h.eventually("active", func() bool { return h.active(job) != nil })
	h.complete(job)
	h.eventually("the post", func() bool { return len(h.opsOf("post")) == 1 })
	post := h.opsOf("post")[0]
	if post.Val("threadId") != "dm-designer" || get(post.Val("meta"), "botId") != "bot_d" {
		t.Fatalf("post: %s", jsonx.MarshalString(post))
	}
}

// A bot's isolated routine (a channel delivery) runs in a thread that
// speaks as the bot, with the bot's model and workspace.
func TestBotIsolatedRoutineSpeaksAsBot(t *testing.T) {
	h := newHarness(t)
	withBots(h)
	job := h.mustAdd(`{"name":"digest","scheduleType":"at","schedule":"2026-09-12T16:07:27Z","executionMode":"isolated","payload":{"botId":"bot_d","agentTurn":"digest"}}`)
	h.due(job)
	h.eventually("the run thread", func() bool { return len(h.opsOf("thread")) == 1 })
	th := h.opsOf("thread")[0]
	if get(get(th.Val("metadata"), "botRoutine"), "botId") != "bot_d" || th.Val("model") != "bot:model" || th.Val("workspaceId") != "ws-d" {
		t.Fatalf("isolated thread: %s", jsonx.MarshalString(th))
	}
	// A routine of a bot that is gone fails instead of running as Alma.
	h2 := newHarness(t)
	withBots(h2)
	h2.s.Bot = func(context.Context, string) (RoutineBot, bool) { return RoutineBot{}, false }
	h2.do(func(t *task) {
		if err := h2.s.executeIsolated(t, mkObj("id", "x", "name", "x", "payload", mkObj("botId", "bot_gone")), 0); err == nil {
			h2.t.Errorf("a deleted bot's routine ran")
		}
	})
}

// A bot's isolated routine with no channel answers in the bot's DM.
func TestBotIsolatedRoutineWithoutChannelPostsInDM(t *testing.T) {
	h := newHarness(t)
	withBots(h)
	job := h.mustAdd(`{"name":"digest","scheduleType":"at","schedule":"2026-09-12T16:07:27Z","executionMode":"isolated","payload":{"botId":"bot_d","agentTurn":"digest"}}`)
	h.due(job)
	h.eventually("active", func() bool { return h.active(job) != nil })
	if a := h.active(job); a.deliverThreadID != "dm-designer" {
		t.Fatalf("deliver thread %q", a.deliverThreadID)
	}
	h.complete(job)
	h.eventually("the post", func() bool { return len(h.opsOf("post")) == 1 })
	if p := h.opsOf("post")[0]; p.Val("threadId") != "dm-designer" || get(p.Val("meta"), "botId") != "bot_d" {
		t.Fatalf("post: %s", jsonx.MarshalString(p))
	}
}
