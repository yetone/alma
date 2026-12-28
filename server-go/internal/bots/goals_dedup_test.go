package bots

import (
	"context"
	"database/sql"
	"sync"
	"testing"
)

func TestGoalBoardAddTaskDeduplicatesConcurrentWakes(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	_, _ = reg.EnsureDefaultBot(ctx, "")
	dev, err := reg.CreateBotFromTemplate(ctx, "developer", CreateBotInput{})
	if err != nil {
		t.Fatal(err)
	}
	des, err := reg.CreateBotFromTemplate(ctx, "designer", CreateBotInput{})
	if err != nil {
		t.Fatal(err)
	}
	gb := NewGoalBoard(reg)
	roomID := "room_dedup_1"
	_, _ = db.Exec(`INSERT INTO chat_threads (id, title, created_at, updated_at) VALUES (?, 'Dedup Room', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, roomID)
	_, _ = db.Exec(`INSERT INTO bot_rooms (thread_id, title, mode, created_at, updated_at) VALUES (?, 'Dedup Room', 'group', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, roomID)
	if _, err := gb.UpsertGoal(ctx, roomID, UpsertGoalInput{Title: "Ship API", Objective: "ship it", Status: "executing"}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	ids := make([]string, 8)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			title := "Build API"
			if i%2 == 1 {
				title = "  build   api  "
			}
			task, err := gb.AddTask(ctx, roomID, AddGoalTaskInput{Title: title, OwnerBotID: dev.ID})
			if err != nil {
				t.Errorf("AddTask: %v", err)
				return
			}
			ids[i] = task.ID
		}(i)
	}
	wg.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("duplicate tasks created: %v", ids)
		}
	}
	goal, err := gb.GetActiveGoal(ctx, roomID)
	if err != nil {
		t.Fatal(err)
	}
	if len(goal.Tasks) != 1 {
		t.Fatalf("stored %d tasks, want 1", len(goal.Tasks))
	}

	// Different owner and a completed task both remain addable.
	other, err := gb.AddTask(ctx, roomID, AddGoalTaskInput{Title: "Build API", OwnerBotID: des.ID})
	if err != nil || other.ID == ids[0] {
		t.Fatalf("other owner: %+v %v", other, err)
	}
	done := "done"
	if _, err := gb.UpdateTask(ctx, ids[0], UpdateGoalTaskInput{Status: &done}); err != nil {
		t.Fatal(err)
	}
	again, err := gb.AddTask(ctx, roomID, AddGoalTaskInput{Title: "Build API", OwnerBotID: dev.ID})
	if err != nil || again.ID == ids[0] {
		t.Fatalf("after done: %+v %v", again, err)
	}
}
