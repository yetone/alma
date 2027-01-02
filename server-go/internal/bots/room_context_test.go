package bots

import (
	"strings"
	"testing"
)

// A complete review document and its handoff can both be beyond the old
// 2,000-rune per-message limit. Preserve the body, including its layout.
func longRoomReview() string {
	return "# 完整方案 v3\n\n" + strings.Repeat("## 事务要求\n先读取任务编号和版本号，再执行到期结算；写入失败时回滚，不能误报成功。\n\n", 70) +
		"## 第八节：验收表\n| 编号 | 验收要求 |\n| E04-C | 旧页面不能重置新任务 |\n| V05 | 临界重置后显示完成提示 |\n\n"
}

func TestRoomDeltaPreservesCompleteReview(t *testing.T) {
	room := &BotRoomSummary{ThreadID: "room", Title: "Review"}
	bot := &BotProfile{ID: "engineer", Slug: "review-engineer"}
	body := longRoomReview() + "@review-engineer 请核对第八节后独立签字。"
	line := RoomLine{ID: "v3", Kind: "bot", BotID: "host", Name: "主持", Slug: "review-host", Text: body, Seq: 2, FileParts: []any{"acceptance-table"}}
	log := []RoomLine{{ID: "h", Kind: "human", Text: "只审查同一份完整方案", Seq: 1}, line}
	for _, fresh := range []bool{false, true} {
		name := "existing lane"
		if fresh {
			name = "fresh lane"
		}
		t.Run(name, func(t *testing.T) {
			text, newest, files := roomDelta(room, bot, log, 1, fresh)
			if !strings.Contains(text, body) {
				t.Errorf("complete review did not reach the lane: got %d runes, body has %d", len([]rune(text)), len([]rune(body)))
			}
			if newest != line.Seq || len(files) != 1 || files[0] != "acceptance-table" {
				t.Errorf("review delivery lost its cursor or attachment: newest=%d files=%v", newest, files)
			}
		})
	}
}

func TestRoomCalledLaneReadsCompleteReview(t *testing.T) {
	g := newGroupFixture(t)
	g.host.smallReply = `{"actionable":false,"reason":"agents only"}`
	g.host.turnFn = func(StartBotTurnOpts, <-chan struct{}) (string, string) { return "(no output)", "" }
	body := longRoomReview() + "@" + g.dev.Slug + " 请核对第八节后独立签字。"
	if _, err := g.orch.OnBotPost(g.ctx, g.room.ThreadID, g.des.ID, body, nil); err != nil {
		t.Fatal(err)
	}
	g.waitTurns(t, 1)
	g.settle(t)
	turns := g.turns()
	if len(turns) != 1 || turns[0].BotID != g.dev.ID {
		t.Fatalf("explicit handoff started %v, want only %s", g.started(), g.dev.Slug)
	}
	if !strings.Contains(turns[0].UserText, body) {
		t.Fatalf("called lane started without the complete review: got %d runes, body has %d", len([]rune(turns[0].UserText)), len([]rune(body)))
	}
}

func TestRoomHeldFollowPreservesCompleteNewMessages(t *testing.T) {
	bot := &BotProfile{ID: "engineer", Slug: "review-engineer"}
	first := RoomLine{ID: "v3", Seq: 1, Kind: "bot", BotID: "host", Name: "主持", Slug: "review-host", Text: longRoomReview() + "这是完整 v3。"}
	later := RoomLine{ID: "review", Seq: 2, Kind: "bot", BotID: "verifier", Name: "验收", Slug: "review-verifier", Text: longRoomReview() + "@review-engineer 请核对以上全部用例。", FileParts: []any{"cases"},
		Quotes: []RoomQuote{{Kind: "bot", BotID: "host", Name: "主持", Slug: "review-host", Text: "第八节：验收表", Note: "请保留完整上下文。"}}}
	peer := RoomLine{Kind: "bot", BotID: "host", Name: "主持", Slug: "review-host", Text: "这条回复已经发布。"}
	for _, repeat := range []bool{false, true} {
		name := "newer messages"
		hold := &roomHold{newer: []RoomLine{first}, held: 1}
		if repeat {
			name = "duplicate with later messages"
			hold = &roomHold{peer: &peer, held: 1}
		}
		t.Run(name, func(t *testing.T) {
			runner := &roomRunner{seen: 1}
			text, files := (&Orchestrator{}).roomHeldFollow(runner, bot, hold, []RoomLine{first, later})
			if !repeat && !strings.Contains(text, first.Text) {
				t.Error("HELD reply omitted part of the message that caused the hold")
			}
			if !strings.Contains(text, later.Text) || !strings.Contains(text, "第八节：验收表") || !strings.Contains(text, "请保留完整上下文。") {
				t.Error("HELD reply omitted part of a later message or its quote context")
			}
			if runner.seen != later.Seq || len(files) != 1 || files[0] != "cases" {
				t.Errorf("HELD delivery lost its cursor or attachment: seen=%d files=%v", runner.seen, files)
			}
		})
	}
}
