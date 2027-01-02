package bots

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func noticeMeta(kv ...any) *jsonx.Object {
	o := jsonx.NewObject()
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

func setupNoticeRoom(t *testing.T) *groupFixture {
	t.Helper()
	g := newGroupFixture(t)
	g.host.smallFn = gateFn("", `{"actionable": true, "reason": "teammate notice"}`)
	g.host.turnFn = func(StartBotTurnOpts, <-chan struct{}) (string, string) {
		return "(no output)", ""
	}
	return g
}

func TestOnRoomNoticePostedWakesTeammatesAndExcludesSender(t *testing.T) {
	g := setupNoticeRoom(t)
	g.host.say("pn-1", g.dev.ID, g.dev.Slug, "Herdr build finished, @designer please review")

	g.orch.OnRoomNoticePosted(g.ctx, g.room.ThreadID, noticeMeta(
		"type", "message",
		"kind", "dispatch",
		"status", "done",
		"botId", g.dev.ID,
		"herdrPaneId", "w1:p1",
	))

	g.waitTurns(t, 2)
	g.settle(t)

	got := g.started()
	slices.Sort(got)
	want := []string{DefaultBotID, g.des.ID}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("woken bots = %v, want %v (sender %s must not self-wake)", got, want, g.dev.ID)
	}
}

func TestOnRoomNoticePostedEmptyBotIDExcludesDefaultAgent(t *testing.T) {
	cases := []struct {
		name string
		meta *jsonx.Object
	}{
		{
			name: "empty_botId",
			meta: noticeMeta("type", "message", "kind", "dispatch", "status", "done", "botId", ""),
		},
		{
			name: "omitted_botId",
			meta: noticeMeta("type", "message", "kind", "dispatch", "status", "done"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := setupNoticeRoom(t)
			g.host.say("pn-2", DefaultBotID, "alma", "Herdr follow-up done, @developer @designer take a look")

			g.orch.OnRoomNoticePosted(g.ctx, g.room.ThreadID, tc.meta)

			g.waitTurns(t, 2)
			g.settle(t)

			got := g.started()
			slices.Sort(got)
			want := []string{g.des.ID, g.dev.ID}
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("woken bots = %v, want %v (default agent %s must not self-wake)", got, want, DefaultBotID)
			}
		})
	}
}

func TestOnRoomNoticePostedSkipsProgress(t *testing.T) {
	g := setupNoticeRoom(t)
	g.host.say("pn-prog", g.dev.ID, g.dev.Slug, "Still running tests...")

	g.orch.OnRoomNoticePosted(g.ctx, g.room.ThreadID, noticeMeta(
		"type", "message",
		"kind", "dispatch",
		"status", "progress",
		"botId", g.dev.ID,
	))

	time.Sleep(30 * time.Millisecond)
	g.settle(t)
	if got := g.started(); len(got) != 0 {
		t.Fatalf("progress notice woke bots %v, want none", got)
	}
}

func TestOnRoomNoticePostedSkipsNilOrNonMessageMeta(t *testing.T) {
	g := setupNoticeRoom(t)
	g.host.say("pn-other", g.dev.ID, g.dev.Slug, "Needs approval")

	cases := []*jsonx.Object{
		nil,
		noticeMeta(),
		noticeMeta("type", "approval", "status", "pending", "botId", g.dev.ID),
		noticeMeta("type", "report", "status", "skipped", "botId", g.dev.ID),
		noticeMeta("type", "notification", "status", "done", "botId", g.dev.ID),
	}
	for _, meta := range cases {
		g.orch.OnRoomNoticePosted(g.ctx, g.room.ThreadID, meta)
	}

	time.Sleep(30 * time.Millisecond)
	g.settle(t)
	if got := g.started(); len(got) != 0 {
		t.Fatalf("nil/non-message notices woke bots %v, want none", got)
	}
}

func TestOnRoomNoticePostedNonRoomAndNilHostNoOp(t *testing.T) {
	g := setupNoticeRoom(t)
	g.host.clearEvents()

	// Plain 1:1 thread (not in bot_rooms) must be a silent no-op.
	g.orch.OnRoomNoticePosted(g.ctx, "plain_dm_thread", noticeMeta(
		"type", "message",
		"status", "done",
		"botId", g.dev.ID,
	))

	time.Sleep(30 * time.Millisecond)
	if got := g.started(); len(got) != 0 {
		t.Fatalf("non-room thread woke bots %v, want none", got)
	}
	g.host.evMu.Lock()
	evCount := len(g.host.events)
	g.host.evMu.Unlock()
	if evCount != 0 {
		t.Fatalf("non-room thread emitted %d events, want 0", evCount)
	}

	// Orchestrator with host == nil must also be a silent no-op.
	detached := NewOrchestrator(g.orch.Registry)
	detached.OnRoomNoticePosted(context.Background(), g.room.ThreadID, noticeMeta(
		"type", "message",
		"status", "done",
		"botId", g.dev.ID,
	))
}

func TestOnRoomNoticePostedPausedRoomSkipsWake(t *testing.T) {
	g := setupNoticeRoom(t)
	if _, err := g.orch.PauseRoom(g.ctx, g.room.ThreadID, "Manual pause"); err != nil {
		t.Fatal(err)
	}
	g.host.say("pn-paused", g.dev.ID, g.dev.Slug, "Finished while paused")

	g.orch.OnRoomNoticePosted(g.ctx, g.room.ThreadID, noticeMeta(
		"type", "message",
		"status", "done",
		"botId", g.dev.ID,
	))

	time.Sleep(30 * time.Millisecond)
	g.settle(t)
	if got := g.started(); len(got) != 0 {
		t.Fatalf("paused room woke bots %v, want none", got)
	}
}

func TestOnRoomNoticePostedOverBudgetAutoPausesWithoutWake(t *testing.T) {
	g := setupNoticeRoom(t)
	budget := 1.0
	if _, err := g.orch.UpdateRoom(g.ctx, g.room.ThreadID, UpdateRoomInput{BudgetUsd: &budget}); err != nil {
		t.Fatal(err)
	}
	g.orch.recordRoomSpend(g.ctx, g.room.ThreadID, 1.0)
	g.host.say("pn-budget", g.dev.ID, g.dev.Slug, "Herdr done after hitting budget")

	g.orch.OnRoomNoticePosted(g.ctx, g.room.ThreadID, noticeMeta(
		"type", "message",
		"status", "done",
		"botId", g.dev.ID,
	))

	time.Sleep(30 * time.Millisecond)
	g.settle(t)

	if got := g.started(); len(got) != 0 {
		t.Fatalf("over-budget room woke bots %v, want none", got)
	}
	fresh, err := g.orch.GetRoom(g.ctx, g.room.ThreadID)
	if err != nil || fresh == nil {
		t.Fatalf("GetRoom: %v %v", fresh, err)
	}
	if !fresh.Paused || fresh.PauseReason == nil || *fresh.PauseReason == "" {
		t.Fatalf("over-budget room should be auto-paused, got paused=%v reason=%v", fresh.Paused, fresh.PauseReason)
	}
	g.host.mu.Lock()
	var sawBudgetMsg bool
	for _, p := range g.host.posted {
		if p.threadID == g.room.ThreadID && p.source == "room-system" {
			sawBudgetMsg = true
		}
	}
	g.host.mu.Unlock()
	if !sawBudgetMsg {
		t.Fatal("expected room-system budget notice to be posted when over budget")
	}
}
