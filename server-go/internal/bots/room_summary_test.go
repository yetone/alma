package bots

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// A round is closed by one member reading what the others said and posting the
// conclusion as its own message; the route answers with that message's id, so
// a client never has to guess it from the timeline (GitHub: #284).
func TestRoomSummaryClosesTheRound(t *testing.T) {
	g := newGroupFixture(t)
	g.host.human("这轮把收口定下来")
	g.host.say("b1", g.des.ID, g.des.Slug, "我建议同步一次性调用，路由当场回 messageId")
	g.host.say("b2", g.dev.ID, g.dev.Slug, "同意，锁用进程内 map，defer 释放")
	g.host.mu.Lock()
	g.host.smallFn = func(prompt, _ string) string {
		return "本轮结论：\n- 收口走同步一次性调用（设计师）\n- 并发锁用进程内 map（开发者）"
	}
	g.host.mu.Unlock()

	res, err := g.orch.SummarizeRoom(g.ctx, g.room.ThreadID, "")
	if err != nil {
		t.Fatalf("SummarizeRoom: %v", err)
	}
	if res.Kind != "summary" || res.MessageID == "" || strings.TrimSpace(res.Text) == "" {
		t.Fatalf("result = %+v, want kind=summary with a message id and text", res)
	}
	if !res.Defaulted {
		t.Fatalf("defaulted = false, want true when the caller named no bot")
	}
	if res.BotID != res.EffectiveSummarizerID || res.BotName == "" {
		t.Fatalf("result = %+v, want the effective summarizer named", res)
	}

	var posted *postedMsg
	for i, p := range g.host.posted {
		if p.source == "room-summary" {
			posted = &g.host.posted[i]
			break
		}
	}
	if posted == nil {
		t.Fatalf("no room-summary message posted, got %+v", g.host.posted)
	}
	if posted.text != res.Text || posted.botID != res.BotID {
		t.Fatalf("posted = %+v, want the result's text and bot", posted)
	}
	// The desktop reads metadata.kind at the top level to know a message is
	// the close of a round (PR2), so it has to be handed over as kind.
	if posted.meta["kind"] != SummaryKind {
		t.Fatalf("meta = %+v, want kind=%s", posted.meta, SummaryKind)
	}
}

// A named bot closes when it exists and is enabled.
func TestRoomSummaryUsesTheNamedBot(t *testing.T) {
	g := newGroupFixture(t)
	g.host.human("收口")
	g.host.say("b1", g.des.ID, g.des.Slug, "甲")
	g.host.say("b2", g.dev.ID, g.dev.Slug, "乙")
	g.host.mu.Lock()
	g.host.smallFn = func(_, _ string) string { return "结论" }
	g.host.mu.Unlock()

	res, err := g.orch.SummarizeRoom(g.ctx, g.room.ThreadID, g.dev.ID)
	if err != nil {
		t.Fatalf("SummarizeRoom: %v", err)
	}
	if res.BotID != g.dev.ID || res.Defaulted {
		t.Fatalf("result = %+v, want %s and defaulted=false", res, g.dev.ID)
	}
}

// One voice is not a round: the route refuses instead of summarizing one bot
// talking to itself.
func TestRoomSummaryNeedsTwoSpeakers(t *testing.T) {
	g := newGroupFixture(t)
	g.host.human("只有一个人在说")
	g.host.say("b1", g.des.ID, g.des.Slug, "我先说一句")

	_, err := g.orch.SummarizeRoom(g.ctx, g.room.ThreadID, "")
	var se *SummaryError
	if !errors.As(err, &se) || se.Code != SummaryTooFewSpeakers {
		t.Fatalf("err = %v, want too_few_speakers", err)
	}
	if g.host.smallCalls != 0 {
		t.Fatalf("model called %d times, want 0 when the round is too thin", g.host.smallCalls)
	}
}

// A failed close leaves nothing locked: the room can be closed again at once.
func TestRoomSummaryReleasesTheLockOnFailure(t *testing.T) {
	g := newGroupFixture(t)
	g.host.human("收口")
	g.host.say("b1", g.des.ID, g.des.Slug, "甲")
	g.host.say("b2", g.dev.ID, g.dev.Slug, "乙")

	g.host.mu.Lock()
	g.host.smallErr = errors.New("upstream exploded")
	g.host.mu.Unlock()

	_, err := g.orch.SummarizeRoom(g.ctx, g.room.ThreadID, "")
	var se *SummaryError
	if !errors.As(err, &se) || se.Code != SummaryFailed {
		t.Fatalf("err = %v, want summary_failed", err)
	}
	if !strings.Contains(se.Message, "可以重试") {
		t.Fatalf("message = %q, want the retry sentence", se.Message)
	}

	g.host.mu.Lock()
	g.host.smallErr = nil
	g.host.smallFn = func(_, _ string) string { return "结论" }
	g.host.mu.Unlock()
	if _, err := g.orch.SummarizeRoom(g.ctx, g.room.ThreadID, ""); err != nil {
		t.Fatalf("retry after failure: %v (the in-flight lock was not released)", err)
	}
}

// A bot from another room cannot be borrowed: naming it is refused outright,
// not quietly redirected to someone else, so it can never post here in a
// stranger's name and the caller is told what went wrong.
func TestRoomSummaryRefusesABotFromAnotherRoom(t *testing.T) {
	g := newGroupFixture(t)
	outsider, err := g.orch.Registry.CreateBotFromTemplate(g.ctx, "researcher", CreateBotInput{})
	if err != nil {
		t.Fatal(err)
	}
	g.host.human("收口")
	g.host.say("b1", g.des.ID, g.des.Slug, "甲")
	g.host.say("b2", g.dev.ID, g.dev.Slug, "乙")
	g.host.mu.Lock()
	g.host.smallFn = func(_, _ string) string { return "结论" }
	g.host.mu.Unlock()

	_, err = g.orch.SummarizeRoom(g.ctx, g.room.ThreadID, outsider.ID)
	var se *SummaryError
	if !errors.As(err, &se) || se.Code != SummaryBotNotInRoom {
		t.Fatalf("err = %v, want bot_not_in_room", err)
	}
	if se.Message == "" {
		t.Fatalf("message = %q, want one sentence a person can read", se.Message)
	}
	if g.host.smallCalls != 0 {
		t.Fatalf("model called %d times, want 0 for a refused close", g.host.smallCalls)
	}
	for _, p := range g.host.posted {
		if p.source == "room-summary" {
			t.Fatalf("posted a summary anyway: %+v", p)
		}
	}
	if roomHasMember(g.room, outsider.ID) {
		t.Fatalf("fixture broken: %s counts as an enabled member", outsider.Name)
	}
}

// When the owner's last word has slid out of the window, the close still runs
// on the whole window but says so: the caller learns this round may include
// earlier chatter instead of the server pretending it delimited exactly.
func TestRoomSummaryMarksALostRoundStart(t *testing.T) {
	g := newGroupFixture(t)
	g.host.say("b1", g.des.ID, g.des.Slug, "很久以前的一句")
	g.host.say("b2", g.dev.ID, g.dev.Slug, "也是很久以前的一句")
	var seenPrompt string
	g.host.mu.Lock()
	g.host.smallFn = func(prompt, _ string) string { seenPrompt = prompt; return "结论" }
	g.host.mu.Unlock()

	res, err := g.orch.SummarizeRoom(g.ctx, g.room.ThreadID, "")
	if err != nil {
		t.Fatalf("SummarizeRoom: %v", err)
	}
	if !res.RoundStartFallback {
		t.Fatalf("roundStartFallback = false, want true when the human's line is gone")
	}
	if !strings.Contains(seenPrompt, "很久以前的一句") {
		t.Fatalf("prompt = %q, want the whole window when the round start is unknown", seenPrompt)
	}

	// A delimited round never wears the flag.
	g2 := newGroupFixture(t)
	g2.host.human("收口")
	g2.host.say("b1", g2.des.ID, g2.des.Slug, "甲")
	g2.host.say("b2", g2.dev.ID, g2.dev.Slug, "乙")
	g2.host.mu.Lock()
	g2.host.smallFn = func(_, _ string) string { return "结论" }
	g2.host.mu.Unlock()
	res2, err := g2.orch.SummarizeRoom(g2.ctx, g2.room.ThreadID, "")
	if err != nil {
		t.Fatalf("SummarizeRoom: %v", err)
	}
	if res2.RoundStartFallback {
		t.Fatalf("roundStartFallback = true on a delimited round")
	}
}

// The route answers with the message id and the closed failure shape.
func TestRoomSummaryRouteShape(t *testing.T) {
	g := newGroupFixture(t)
	doReq := roomRouteCaller(t, g.orch)
	g.host.human("收口")
	g.host.say("b1", g.des.ID, g.des.Slug, "甲")
	g.host.say("b2", g.dev.ID, g.dev.Slug, "乙")
	g.host.mu.Lock()
	g.host.smallFn = func(_, _ string) string { return "本轮结论：定了" }
	g.host.mu.Unlock()

	rec := doReq("POST", "/api/rooms/"+g.room.ThreadID+"/summarize", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body: %v", err)
	}
	for _, k := range []string{"botId", "botName", "messageId", "effectiveSummarizerId", "defaulted", "kind", "text"} {
		if _, ok := body[k]; !ok {
			t.Fatalf("body missing %q: %s", k, rec.Body.String())
		}
	}
	if body["kind"] != "summary" {
		t.Fatalf("kind = %v, want summary", body["kind"])
	}

	g2 := newGroupFixture(t)
	doReq2 := roomRouteCaller(t, g2.orch)
	g2.host.human("还没开始")
	thin := doReq2("POST", "/api/rooms/"+g2.room.ThreadID+"/summarize", nil, nil)
	if thin.Code == 200 {
		t.Fatalf("thin round answered 200: %s", thin.Body.String())
	}
	var fail map[string]any
	if err := json.Unmarshal(thin.Body.Bytes(), &fail); err != nil {
		t.Fatalf("failure body: %v", err)
	}
	if fail["error"] != SummaryTooFewSpeakers || fail["message"] == "" {
		t.Fatalf("failure body = %s, want code + message", thin.Body.String())
	}

	g3 := newGroupFixture(t)
	doReq3 := roomRouteCaller(t, g3.orch)
	outsider, err := g3.orch.Registry.CreateBotFromTemplate(g3.ctx, "researcher", CreateBotInput{})
	if err != nil {
		t.Fatal(err)
	}
	g3.host.human("收口")
	g3.host.say("b1", g3.des.ID, g3.des.Slug, "甲")
	g3.host.say("b2", g3.dev.ID, g3.dev.Slug, "乙")
	foreign := doReq3("POST", "/api/rooms/"+g3.room.ThreadID+"/summarize", map[string]any{"botId": outsider.ID}, nil)
	if foreign.Code != 400 {
		t.Fatalf("status = %d body = %s, want 400", foreign.Code, foreign.Body.String())
	}
	var denied map[string]any
	if err := json.Unmarshal(foreign.Body.Bytes(), &denied); err != nil {
		t.Fatalf("refusal body: %v", err)
	}
	if denied["error"] != SummaryBotNotInRoom {
		t.Fatalf("refusal body = %s, want bot_not_in_room", foreign.Body.String())
	}
}

// Closing a round spends real tokens: the room's spent_usd grows by what the
// call cost, not by 0 (the "记 0" this replaces).
func TestRoomSummaryBillsTheRoom(t *testing.T) {
	g := newGroupFixture(t)
	g.host.human("收口")
	g.host.say("b1", g.des.ID, g.des.Slug, "甲")
	g.host.say("b2", g.dev.ID, g.dev.Slug, "乙")
	g.host.mu.Lock()
	g.host.smallFn = func(_, _ string) string { return "本轮结论：定了" }
	g.host.nextCost = 0.0123
	g.host.mu.Unlock()

	if _, err := g.orch.SummarizeRoom(g.ctx, g.room.ThreadID, ""); err != nil {
		t.Fatalf("SummarizeRoom: %v", err)
	}

	var spent float64
	if err := g.host.db.QueryRowContext(g.ctx, `SELECT spent_usd FROM bot_rooms WHERE thread_id = ?`, g.room.ThreadID).Scan(&spent); err != nil {
		t.Fatalf("reading the room's spend: %v", err)
	}
	if spent <= 0 {
		t.Fatalf("the room's spent_usd = %v, want it billed for the close (not 0)", spent)
	}
}

// A close that runs out of time is a timeout a person can retry, never a bare
// failure.
func TestRoomSummaryTimesOut(t *testing.T) {
	g := newGroupFixture(t)
	g.host.human("收口")
	g.host.say("b1", g.des.ID, g.des.Slug, "甲")
	g.host.say("b2", g.dev.ID, g.dev.Slug, "乙")
	g.host.mu.Lock()
	g.host.smallErr = context.DeadlineExceeded
	g.host.mu.Unlock()

	_, err := g.orch.SummarizeRoom(g.ctx, g.room.ThreadID, "")
	var se *SummaryError
	if !errors.As(err, &se) || se.Code != SummaryTimeout {
		t.Fatalf("err = %v, want summary_timeout", err)
	}
	if se.Message == "" {
		t.Fatalf("message = %q, want one sentence a person can read", se.Message)
	}
}

// A close already running is refused with summary_in_flight; the running one
// is untouched and finishes cleanly.
func TestRoomSummaryRefusesACloseInFlight(t *testing.T) {
	g := newGroupFixture(t)
	g.host.human("收口")
	g.host.say("b1", g.des.ID, g.des.Slug, "甲")
	g.host.say("b2", g.dev.ID, g.dev.Slug, "乙")

	// Hold the first close inside its model call until we let it go.
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	g.host.mu.Lock()
	g.host.smallFn = func(_, _ string) string {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return "结论"
	}
	g.host.mu.Unlock()

	firstErr := make(chan error, 1)
	go func() {
		_, err := g.orch.SummarizeRoom(g.ctx, g.room.ThreadID, "")
		firstErr <- err
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the first close never reached its model call")
	}

	_, err := g.orch.SummarizeRoom(g.ctx, g.room.ThreadID, "")
	var se *SummaryError
	if !errors.As(err, &se) || se.Code != SummaryInFlight {
		t.Fatalf("second close err = %v, want summary_in_flight", err)
	}

	close(release)
	if err := <-firstErr; err != nil {
		t.Fatalf("the in-flight close finished with %v, want nil", err)
	}
}
