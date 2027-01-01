package bots

import (
	"encoding/json"
	"testing"
)

// roomReasoning collects the room_reasoning_delta broadcasts sent for room.
func (f *fakeHost) roomReasoning(room string) []map[string]any {
	f.evMu.Lock()
	defer f.evMu.Unlock()
	var out []map[string]any
	for _, e := range f.events {
		if m, ok := e.data.(map[string]any); ok && e.typ == "room_reasoning_delta" && m["threadId"] == room {
			out = append(out, m)
		}
	}
	return out
}

// TestRoomReasoningRelayed: a member thinks in its hidden lane, and that
// thinking is relayed to the room as room_reasoning_delta (#360), so the
// capsule above the composer can show it while the same member's answer
// still posts to the room. Only the reasoning of a live lane crosses over:
// an idle thread's message_delta stays its own, and a turn's buffer starts
// empty.
func TestRoomReasoningRelayed(t *testing.T) {
	g := newGroupFixture(t)
	g.host.smallFn = gateFn(`{"responseMode":"each"}`, `{"actionable": false, "reason": "chatter"}`)
	release := make(chan struct{})
	g.host.turnFn = func(opts StartBotTurnOpts, stop <-chan struct{}) (string, string) {
		select {
		case <-release:
		case <-stop:
			return "", ""
		}
		return "好的，收到", ""
	}

	g.owner(t, "大家看下这个")
	g.waitTurns(t, 1)

	// Find the lane of a member that is thinking, and feed its reasoning the
	// way the turn pipeline streams it.
	g.host.mu.Lock()
	lane, botID := "", ""
	for id, rb := range g.host.lanes {
		if rb[0] == g.room.ThreadID {
			lane, botID = id, rb[1]
			break
		}
	}
	g.host.mu.Unlock()
	if lane == "" {
		t.Fatal("no lane was started for the room")
	}

	feed := func(deltas ...map[string]any) {
		ds := make([]any, len(deltas))
		for i := range deltas {
			ds[i] = deltas[i]
		}
		frame, _ := json.Marshal(map[string]any{
			"type": "message_delta",
			"data": map[string]any{"threadId": lane, "messageId": "m1", "deltas": ds},
		})
		g.orch.ObserveThreadEvent(frame)
	}
	hunk := func(text string) map[string]any {
		return map[string]any{"type": "text_append", "partType": "reasoning", "text": text}
	}

	feed(hunk("先看"), hunk("一眼"))
	feed(hunk("再说"))
	// A member's answer text and a tool arg are not thinking.
	feed(map[string]any{"type": "text_append", "partType": "text", "text": "ANSWER_TEXT"})
	feed(map[string]any{"type": "tool_input_append", "text": "TOOL_ARG_TEXT"})

	got := g.host.roomReasoning(g.room.ThreadID)
	// Two frames of reasoning: the first frame's two hunks arrive as one
	// broadcast, the second as another.
	if len(got) != 2 {
		t.Fatalf("%d room_reasoning_delta broadcasts, want 2: %v", len(got), got)
	}
	if b, _ := got[0]["botId"].(string); b != botID {
		t.Errorf("broadcast names bot %q, want %q", b, botID)
	}
	if d, _ := got[0]["delta"].(string); d != "先看一眼" {
		t.Errorf("first delta = %q, want 先看一眼", d)
	}
	// Each broadcast carries the whole thought so far, so a capsule opened
	// mid-turn shows it at once.
	if full, _ := got[1]["text"].(string); full != "先看一眼再说" {
		t.Errorf("accumulated text = %q, want 先看一眼再说", full)
	}

	// An idle thread's reasoning is not the room's.
	other, _ := json.Marshal(map[string]any{
		"type": "message_delta",
		"data": map[string]any{"threadId": "some_idle_thread", "messageId": "x", "deltas": []any{hunk("别再想了")}},
	})
	g.orch.ObserveThreadEvent(other)
	if n := len(g.host.roomReasoning(g.room.ThreadID)); n != 2 {
		t.Errorf("a non-lane delta added %d broadcasts, want 0", n-2)
	}

	close(release)
	g.settle(t)
	// The same member's answer still reached the room.
	posted := postTexts(g.posts())
	if len(posted) == 0 {
		t.Fatal("no member posted its answer to the room")
	}

	// A new turn starts from a clean buffer: after the reset the lane's next
	// hunk is its own, not the last turn's thought carried over.
	g.orch.resetLaneReasoning(lane)
	feed(hunk("新一轮"))
	got = g.host.roomReasoning(g.room.ThreadID)
	last := got[len(got)-1]
	if full, _ := last["text"].(string); full != "新一轮" {
		t.Errorf("after a turn reset the text = %q, want 新一轮", full)
	}
	if d, _ := last["delta"].(string); d != "新一轮" {
		t.Errorf("after a turn reset the delta = %q, want 新一轮", d)
	}
}
