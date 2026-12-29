package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestBdTodayCards(t *testing.T) {
	today := "2026-12-28"
	st := bdState{
		boardID:  "board",
		cardsFor: "board",
		cards: []bdCard{
			{ID: "today", BoardID: "board", Manual: true, Column: "todo", Plan: bdPlan{Date: today}},
			{ID: "doing", BoardID: "board", Manual: true, Column: "doing", Plan: bdPlan{Date: today}},
			{ID: "done", BoardID: "board", Manual: true, Column: "done", Plan: bdPlan{Date: today}},
			{ID: "agent", BoardID: "board", Column: "todo", Plan: bdPlan{Date: today}},
			{ID: "tomorrow", BoardID: "board", Manual: true, Column: "todo", Plan: bdPlan{Date: "2026-12-29"}},
			{ID: "stale-board", BoardID: "other", Manual: true, Column: "todo", Plan: bdPlan{Date: today}},
		},
	}
	cards := st.bdTodayCards(today)
	if len(cards) != 2 || cards[0].ID != "today" || cards[1].ID != "doing" {
		t.Fatalf("Today 筛选错误 %#v", cards)
	}
	st.cardsFor = "other"
	if got := st.bdTodayCards(today); got != nil {
		t.Fatalf("其他看板的任务不应出现在 Today %#v", got)
	}
}

func TestBdTodayCardColor(t *testing.T) {
	if got := bdTodayCardColor(&bdCard{ID: "unused", Plan: bdPlan{Project: "abc"}}); got != ui.Hex("#2f9faa") {
		t.Fatalf("项目颜色哈希错误 %#v", got)
	}
	if got := bdTodayCardColor(&bdCard{ID: "x"}); got != ui.Hex("#90b9a7") {
		t.Fatalf("空项目应使用卡片 ID %#v", got)
	}
}

func TestBdTodayNewTaskIsManual(t *testing.T) {
	st := bdState{
		boardID: "board",
		boards:  []bdBoard{{ID: "board", SupportsPlanning: true}},
		view:    bdViewToday,
	}
	st.newTask(0)
	if !st.planOpen || !st.planForm.manual {
		t.Fatalf("Today 新建任务必须是个人记录 %+v", st.planForm)
	}
	if st.planForm.plan.Date != time.Now().Format(time.DateOnly) {
		t.Fatalf("Today 新建任务日期错误 %q", st.planForm.plan.Date)
	}
}
