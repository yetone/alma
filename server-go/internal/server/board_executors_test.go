package server

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/board"
	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lead"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/userquestion"
)

// Keep the native bot registry, room store, chat threads, dispatch and
// completion hook. Stop at the provider boundary and finish turns by hand.
type boardBotHost struct {
	*personal.NodeHost
	s     *Server
	turns chan boardBotTurn
}

type boardBotTurn struct{ thread, model, text, bot string }

func (h *boardBotHost) CreateThread(ctx context.Context, title, model string, meta *jsonx.Object) (string, error) {
	return h.s.createThreadForBots(ctx, title, model, meta)
}

func (h *boardBotHost) StartTurn(_ context.Context, thread, model, text, _ string, meta *jsonx.Object, _ string) error {
	h.turns <- boardBotTurn{thread, model, text, strField(meta, "botId")}
	return nil
}

func (*boardBotHost) MessageText(_ context.Context, id string) string { return "reply " + id }

func (h *boardBotHost) next(t *testing.T) boardBotTurn {
	t.Helper()
	select {
	case turn := <-h.turns:
		return turn
	case <-time.After(2 * time.Second):
		t.Fatal("no Bot Ask turn")
	}
	return boardBotTurn{}
}

func boardBots(t *testing.T) (boardExecutors, *boardBotHost, *bots.BotProfile) {
	t.Helper()
	db, dir := openBotsServerTestDB(t)
	db.SetMaxOpenConns(1)
	t.Setenv("ALMA_USER_DATA_DIR", dir)
	s := &Server{db: db, cfg: Config{DataDir: dir}, Registry: router.New("")}
	host := &boardBotHost{s: s, turns: make(chan boardBotTurn, 8), NodeHost: &personal.NodeHost{
		DB: s.DB, Call: func(context.Context, any, bool) (any, error) { return nil, nil },
	}}
	s.Personal = &personal.Service{Agent: personal.New(t.TempDir(), host)}
	s.initBots(nil, nil)
	if _, err := s.Bots.Registry.EnsureDefaultBot(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	model := "test:review"
	b, err := s.Bots.Registry.CreateBot(t.Context(), bots.CreateBotInput{Slug: "reviewer", Name: "Design critic", Model: &model})
	if err != nil {
		t.Fatal(err)
	}
	return boardExecutors{s}, host, b
}

func boardFinish(s *Server, thread, reply string) {
	event := jsonx.NewObject()
	event.Set("threadId", thread)
	event.Set("source", "dispatch")
	kind := "generation_stopped"
	if reply != "" {
		event.Set("assistantMessageId", reply)
		kind = "generation_completed"
	}
	s.personalAgentNow().ThreadEvent(context.Background(), kind, event)
}

func boardAsk(t *testing.T, s *Server, worker string, shown ...string) func() {
	t.Helper()
	s.Questions = &userquestion.Dispatcher{}
	t.Cleanup(s.Questions.Subscribe(func([]byte) {}))
	host := &leadHost{s: s}
	ref := lead.ParseRef("alma:" + worker)
	if len(shown) > 0 {
		s.Questions.ShownThread = func(string) string { return shown[0] }
		ref = lead.ParseRef("alma:" + shown[0])
	}
	data := leadAskObj(t, `{"questions":[{"header":"File","question":"Which one?","options":[{"label":"A"},{"label":"B"}]}]}`)
	data.Set("threadId", worker)
	in := userquestion.InputFrom(data)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		s.Questions.Request(t.Context(), in)
	}()
	ask := waitAsk(t, host, ref)
	return func() {
		if err := host.AnswerChild(t.Context(), ref, ask, []lead.AskAnswer{{Selected: []int{1}}}); err != nil {
			t.Fatal(err)
		}
		<-finished
	}
}

func TestBoardBotAsk(t *testing.T) {
	ctx := t.Context()
	e, h, b := boardBots(t)
	var target board.Executor
	for _, key := range []string{b.Slug, b.ID, "design CRITIC"} {
		var err error
		target, err = e.Resolve(ctx, board.Executor{Kind: "bot", ID: key})
		if err != nil || target.ID != b.ID || target.Name != b.Name {
			t.Fatalf("resolve %s: %+v, %v", key, target, err)
		}
	}
	req := board.ExecutionRequest{Target: target, Task: "Review typography\n\nMockup /tmp/home.png"}
	run, err := e.Start(ctx, req)
	if err != nil || run.Status != "running" || run.RunID == "" || run.ThreadID == "" {
		t.Fatalf("start: %+v, %v", run, err)
	}
	turn := h.next(t)
	if turn.thread != run.ThreadID || turn.bot != b.ID || turn.model != *b.Model || !strings.Contains(turn.text, req.Task) {
		t.Fatalf("turn %+v", turn)
	}
	for _, ref := range []board.Execution{{Kind: "bot", ThreadID: run.ThreadID}, {Kind: "bot", RunID: run.RunID}} {
		if got, err := e.Inspect(ctx, ref); err != nil || got != run {
			t.Fatalf("adopt: %+v, %v", got, err)
		}
	}
	if _, err := e.Inspect(ctx, board.Execution{Kind: "bot", RunID: run.RunID[:len(run.RunID)-1]}); err == nil {
		t.Fatal("prefix became a permanent link")
	}
	answer := boardAsk(t, e.s, turn.thread)
	if x, err := e.Inspect(ctx, run); err != nil || x.Status != "waiting" {
		t.Fatalf("ask: %+v %v", x, err)
	}
	answer()
	if x, err := e.Inspect(ctx, run); err != nil || x.Status != "running" {
		t.Fatalf("answered: %+v %v", x, err)
	}
	boardFinish(e.s, turn.thread, "")
	fail, err := e.Inspect(ctx, run)
	if err != nil || fail.Status != "failed" || fail.Error != "Stopped" {
		t.Fatalf("stop: %+v, %v", fail, err)
	}
	req.Previous, req.Note = &fail, "check CJK"
	retry, err := e.Start(ctx, req)
	if err != nil || retry.RunID == run.RunID || retry.ThreadID == run.ThreadID {
		t.Fatalf("retry: %+v %v", retry, err)
	}
	turn = h.next(t)
	if !strings.Contains(turn.text, req.Note) || turn.thread != retry.ThreadID {
		t.Fatalf("retry ignored feedback: %+v", turn)
	}
	boardFinish(e.s, turn.thread, "letter spacing")
	review, err := e.Inspect(ctx, retry)
	if err != nil || review.Status != "review" || review.Result != "reply letter spacing" {
		t.Fatalf("review: %+v %v", review, err)
	}
	if old, err := e.Inspect(ctx, run); err != nil || old != fail {
		t.Fatalf("prior attempt changed: %+v %v", old, err)
	}
	// The CLI can reopen the very same native run before the board has
	// processed the change event.
	if _, _, err := e.s.personalAgentNow().Send(ctx, personal.SendInput{RunID: review.RunID, Text: "Check the logo"}); err != nil {
		t.Fatal(err)
	}
	h.next(t)
	req.Previous, req.Note = &review, "also check headings"
	if _, err := e.Start(ctx, req); err == nil {
		t.Fatal("restarted a resumed Ask")
	}
	if err := e.Approve(ctx, review); err == nil {
		t.Fatal("accepted a resumed Ask")
	}
	boardFinish(e.s, review.ThreadID, "logo")
	latest, err := e.Inspect(ctx, review)
	if err != nil || latest.Result != "reply logo" {
		t.Fatalf("resumed Ask %+v %v", latest, err)
	}
	req.Previous = &latest
	rework, err := e.Start(ctx, req)
	if err != nil || rework.ThreadID != latest.ThreadID || rework.RunID != latest.RunID {
		t.Fatalf("rework left the work thread %+v %v", rework, err)
	}
	if turn := h.next(t); !strings.Contains(turn.text, req.Note) {
		t.Fatalf("missing feedback %+v", turn)
	}
	boardFinish(e.s, rework.ThreadID, "headings")
	final, err := e.Inspect(ctx, rework)
	if err != nil || final.Result != "reply headings" {
		t.Fatalf("rework result %+v %v", final, err)
	}
	if err := e.Approve(ctx, final); err != nil {
		t.Fatal(err)
	}
	final.RunID = "expired"
	if got, err := e.Inspect(ctx, final); err != nil || got != final {
		t.Fatalf("expired result dropped %+v %v", got, err)
	}
	if len(h.turns) > 0 {
		t.Fatal("inspecting or approving a bot started extra work")
	}
}

func TestBoardBotDisabledBeforeStart(t *testing.T) {
	ctx := t.Context()
	e, h, b := boardBots(t)
	target, err := e.Resolve(ctx, board.Executor{Kind: "bot", ID: b.Slug})
	if err != nil {
		t.Fatal(err)
	}
	enabled := false
	if _, err := e.s.Bots.Registry.UpdateBot(ctx, b.ID, bots.UpdateBotInput{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Start(ctx, board.ExecutionRequest{Target: target, Task: "Review"}); err == nil || len(h.turns) > 0 {
		t.Fatal("a disabled bot received a saved task")
	}
	if _, err := e.Resolve(ctx, target); err == nil {
		t.Fatal("disabled bot was selectable")
	}
}

func TestBoardBotRetryUndeliveredFeedback(t *testing.T) {
	ctx := t.Context()
	e, h, b := boardBots(t)
	first, err := e.Start(ctx, board.ExecutionRequest{Target: board.Executor{Kind: "bot", ID: b.ID}, Task: "Review typography"})
	if err != nil {
		t.Fatal(err)
	}
	boardFinish(e.s, h.next(t).thread, "first draft")
	opts := board.Options{Executors: e, File: filepath.Join(t.TempDir(), "boards.json")}
	svc := board.New(opts)
	defer svc.Stop()
	project, err := svc.CreateBoard(leadAskObj(t, `{"name":"Design"}`))
	if err != nil {
		t.Fatal(err)
	}
	link := jsonx.NewObject()
	link.Set("runId", first.RunID)
	in := leadAskObj(t, `{"title":"Review typography"}`)
	in.Set("link", link)
	added, err := svc.AddCard(ctx, strField(project, "id"), in, board.From{})
	if err != nil {
		t.Fatal(err)
	}
	card, _ := jsonx.AsObject(added.Val("card"))
	id := strField(card, "id")
	enable := func(on bool) {
		t.Helper()
		if _, err := e.s.Bots.Registry.UpdateBot(ctx, b.ID, bots.UpdateBotInput{Enabled: &on}); err != nil {
			t.Fatal(err)
		}
	}
	enable(false)
	res, err := svc.SendCard(id, leadAskObj(t, `{"text":"Check headers again"}`), board.From{})
	if err != nil || !strings.Contains(strField(res, "error"), "disabled") || len(h.turns) != 0 {
		t.Fatalf("feedback while disabled: %v %v", res, err)
	}
	// The pending feedback and the completed Ask survive a board restart.
	enable(true)
	reopened := board.New(opts)
	defer reopened.Stop()
	res, err = reopened.RunCard(id, jsonx.NewObject(), board.From{})
	if err != nil || res.Has("error") {
		t.Fatalf("retry: %v %v", res, err)
	}
	card, _ = jsonx.AsObject(res.Val("card"))
	run, _ := jsonx.AsObject(card.Val("execution"))
	turn := h.next(t)
	if strField(run, "runId") != first.RunID || turn.thread != first.ThreadID || !strings.Contains(turn.text, "Check headers again") {
		t.Fatalf("feedback left the original Ask: %+v %v", turn, run)
	}
	if runs := e.s.personalAgentNow().ListRuns(10, "dispatch"); len(runs) != 1 {
		t.Fatalf("retry started another Ask: %d runs", len(runs))
	}
}

func TestBoardBotRetryDeletedThread(t *testing.T) {
	ctx := t.Context()
	e, h, b := boardBots(t)
	req := board.ExecutionRequest{Target: board.Executor{Kind: "bot", ID: b.ID}, Task: "Review typography"}
	first, err := e.Start(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	boardFinish(e.s, h.next(t).thread, "draft")
	review, err := e.Inspect(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.DB().ExecContext(ctx, "DELETE FROM chat_threads WHERE id = ?", first.ThreadID); err != nil {
		t.Fatal(err)
	}
	req.Previous, req.Note = &review, "Check headers again"
	if _, err := e.Start(ctx, req); err == nil || len(h.turns) != 0 {
		t.Fatal("replaced a deleted thread before the user requested a retry")
	}
	review.Status, review.LaunchFailed = "failed", true
	next, err := e.Start(ctx, req)
	if err != nil || next.RunID == first.RunID || next.ThreadID == first.ThreadID {
		t.Fatalf("retry after deletion: %+v %v", next, err)
	}
	if turn := h.next(t); turn.thread != next.ThreadID || !strings.Contains(turn.text, req.Note) {
		t.Fatalf("missing feedback after deletion: %+v", turn)
	}
}

func TestBoardBotChat(t *testing.T) {
	ctx := t.Context()
	e, h, b := boardBots(t)
	s := e.s
	idle, wakes := watchServer(t, t.TempDir())
	s.Child = idle.Child
	s.early.Store(true)
	gen := &genreg.Registry{}
	s.Threads = threads.New(func() string { return "" }, "", nil, nil, nil)
	s.Threads.EnableControls(&threads.Controls{Gen: gen})
	s.Registry.Handle(http.MethodGet, "/api/threads/:threadId/run-status", g22IdleGroup, false, s.runStatusIdle)
	meta := leadAskObj(t, `{"botDm":{}}`)
	dm, _ := jsonx.AsObject(meta.Val("botDm"))
	dm.Set("botId", b.ID)
	id, err := s.createThreadForBots(ctx, "Design chat", *b.Model, meta)
	if err != nil {
		t.Fatal(err)
	}
	linked, err := e.Inspect(ctx, board.Execution{Kind: "bot", ThreadID: id})
	if err != nil || linked.ID != b.ID || linked.Status != "todo" || linked.RunID != "" {
		t.Fatalf("direct chat %+v %v", linked, err)
	}
	gen.Claim(id, "turn-1", "turn")
	if got, err := e.Inspect(ctx, linked); err != nil || got.Status != "running" {
		t.Fatalf("running %+v %v", got, err)
	}
	gen.Release("turn-1", "done")
	if _, err := s.db.Exec(`INSERT INTO chat_messages (id,thread_id,slot_id,depth,message,timestamp,metadata,created_at,updated_at)
		 VALUES ('answer', ?, 'answer', 0, '{"role":"assistant","parts":[{"type":"text","text":"Use violet."}]}', 1, '{}', 1, 1)`, id); err != nil {
		t.Fatal(err)
	}
	meta.Set("activePath", []any{"answer"})
	if _, err := s.db.Exec(`UPDATE chat_threads SET metadata = ? WHERE id = ?`, jsonx.MarshalString(meta), id); err != nil {
		t.Fatal(err)
	}
	if got, err := e.Inspect(ctx, linked); err != nil || got.Status != "review" || got.Result != "Use violet." {
		t.Fatalf("reply %+v %v", got, err)
	} else {
		gen.Claim(id, "turn-2", "turn")
		if err := e.Approve(ctx, got); err == nil {
			t.Fatal("accepted a resumed DM")
		}
		gen.Release("turn-2", "done")
	}
	if len(h.turns) != 0 || len(wakes()) != 0 {
		t.Fatal("linking woke another service or sent a message")
	}
}

func TestBoardRoomGoal(t *testing.T) {
	ctx := t.Context()
	e, h, b := boardBots(t)
	o := e.s.Bots
	completed := make(chan struct{}, 1)
	a := e.s.personalAgentNow()
	hook := a.OnRunFinished
	a.OnRunFinished = func(ctx context.Context, run *jsonx.Object) {
		hook(ctx, run)
		completed <- struct{}{}
	}
	room, err := o.CreateRoom(ctx, bots.CreateRoomInput{Title: "Design team", MemberBotIDs: []string{b.ID, bots.DefaultBotID}})
	if err != nil {
		t.Fatal(err)
	}
	id := room.ThreadID
	target, err := e.Resolve(ctx, board.Executor{Kind: "room", ID: "design team"})
	if err != nil || target.ID != id {
		t.Fatalf("resolve %+v %v", target, err)
	}
	roomRef := board.Execution{Kind: "room", ThreadID: id}
	discussion, err := e.Inspect(ctx, roomRef)
	if err != nil || discussion.GoalID != "" || discussion.Status != "todo" {
		t.Fatalf("discussion %+v %v", discussion, err)
	}
	reply := boardAsk(t, e.s, "hidden-room-lane", id)
	if got, err := e.Inspect(ctx, discussion); err != nil || got.Status != "waiting" {
		t.Fatalf("lane question %+v %v", got, err)
	}
	reply()
	req := board.ExecutionRequest{Target: target, Task: "Review signup\n\nCheck keyboard navigation"}
	first, err := e.Start(ctx, req)
	if err != nil || first.Status != "running" || first.ThreadID != id || first.GoalID == "" || first.RunID == "" || first.RunThreadID == "" {
		t.Fatalf("start %+v %v", first, err)
	}
	turn := h.next(t)
	if turn.thread != first.RunThreadID || turn.bot != b.ID || !strings.Contains(turn.text, req.Task) || !strings.Contains(turn.text, "@alma") {
		t.Fatalf("coordinator %+v", turn)
	}
	if _, err := e.Start(ctx, req); err == nil {
		t.Fatal("another card replaced the active objective")
	}
	if got, err := e.Inspect(ctx, discussion); err != nil || got.GoalID != "" {
		t.Fatalf("discussion switched to goal: %+v %v", got, err)
	}
	for _, ref := range []board.Execution{roomRef, {Kind: "room", GoalID: first.GoalID}} {
		if x, err := e.Inspect(ctx, ref); err != nil || x != first {
			t.Fatalf("adopt %+v %v", x, err)
		}
	}
	if _, err := e.Inspect(ctx, board.Execution{Kind: "bot", RunID: first.RunID}); err == nil {
		t.Fatal("room task adopted as standalone Bot Ask")
	}
	goal, err := o.Goals.GetGoalByID(ctx, first.GoalID)
	if err != nil || len(goal.Tasks) != 1 {
		t.Fatalf("goal %+v %v", goal, err)
	}
	task, err := e.Inspect(ctx, board.Execution{Kind: "room", TaskID: goal.Tasks[0].ID})
	if err != nil || task.RunID != first.RunID || task.ThreadID != id || task.RunThreadID != turn.thread {
		t.Fatalf("task %+v %v", task, err)
	}
	answer := boardAsk(t, e.s, turn.thread)
	for _, ref := range []board.Execution{first, task} {
		if x, err := e.Inspect(ctx, ref); err != nil || x.Status != "waiting" {
			t.Fatalf("worker waiting %+v %v", x, err)
		}
	}
	answer()
	// Pause room chatter while completing a run. The normal Personal
	// completion hook is asynchronous and should advance the right goal.
	finish := func(turn boardBotTurn, reply string) {
		t.Helper()
		if _, err := o.PauseRoom(ctx, id, "test"); err != nil {
			t.Fatal(err)
		}
		boardFinish(e.s, turn.thread, reply)
		select {
		case <-completed:
		case <-time.After(2 * time.Second):
			t.Fatal("no room completion")
		}
		if g, err := o.Goals.GetGoalByID(ctx, first.GoalID); err != nil || g.Status != "review" {
			t.Fatalf("not in review %+v %v", g, err)
		}
		paused := false
		if _, err := o.UpdateRoom(ctx, id, bots.UpdateRoomInput{Paused: &paused, ClearPauseReason: true}); err != nil {
			t.Fatal(err)
		}
	}
	finish(turn, "")
	fail, err := e.Inspect(ctx, first)
	if err != nil || fail.Status != "failed" || fail.Error != "Stopped" {
		t.Fatalf("failure %+v %v", fail, err)
	}
	req.Previous, req.Note = &fail, "repeat with tabs"
	req.Task += "\n\nSee the new mockup /tmp/tabs.png"
	retry, err := e.Start(ctx, req)
	if err != nil || retry.Status != "running" || retry.RunID == fail.RunID || retry.GoalID != fail.GoalID {
		t.Fatalf("retry %+v %v", retry, err)
	}
	turn = h.next(t)
	if !strings.Contains(turn.text, req.Note) || !strings.Contains(turn.text, "/tmp/tabs.png") {
		t.Fatal("retry missing feedback or card edits")
	}
	o.OnBackgroundRunFinished(ctx, id, task.TaskID, first.RunID, first.RunThreadID, "done", "stale", "")
	if got, err := e.Inspect(ctx, task); err != nil || got.RunID != retry.RunID || got.Status != "running" {
		t.Fatalf("late completion changed the task %+v %v", got, err)
	}
	finish(turn, "13 tab stops")
	review, err := e.Inspect(ctx, retry)
	if err != nil || review.Status != "review" || review.Result != "reply 13 tab stops" {
		t.Fatalf("review %+v %v", review, err)
	}
	if _, _, err := a.Send(ctx, personal.SendInput{RunID: review.RunID, Text: "check tab order"}); err != nil {
		t.Fatal(err)
	}
	turn = h.next(t)
	if got, err := e.Inspect(ctx, review); err != nil || got.Status != "running" {
		t.Fatalf("room worker resumed %+v %v", got, err)
	}
	if err := e.Approve(ctx, review); err == nil {
		t.Fatal("approved a resumed worker")
	}
	finish(turn, "logical order")
	review, err = e.Inspect(ctx, retry)
	if err != nil || review.Result != "reply logical order" {
		t.Fatalf("new result %+v %v", review, err)
	}
	req.Previous, req.Note = &review, "also test Shift+Tab"
	rework, err := e.Start(ctx, req)
	if err != nil || rework.GoalID != review.GoalID || rework.Status != "running" {
		t.Fatalf("rework %+v %v", rework, err)
	}
	if err := e.Approve(ctx, review); err == nil {
		t.Fatal("stale approval completed active rework")
	}
	turn = h.next(t)
	if !strings.Contains(turn.text, req.Note) || !strings.Contains(turn.text, review.Result) {
		t.Fatal("missing prior review context")
	}
	finish(turn, "reverse traversal works")
	final, err := e.Inspect(ctx, rework)
	if err != nil || final.Status != "review" || !strings.Contains(final.Result, "reverse traversal works") {
		t.Fatalf("final %+v %v", final, err)
	}
	if err := e.Approve(ctx, final); err != nil {
		t.Fatal(err)
	}
	if g, err := o.Goals.GetActiveGoal(ctx, id); err != nil || g.Status != "done" {
		t.Fatalf("not accepted %+v %v", g, err)
	}
	if next, err := e.Inspect(ctx, roomRef); err != nil || next.GoalID != "" {
		t.Fatalf("terminal goal displaced room discussion %+v %v", next, err)
	}
	req.Previous = nil
	next, err := e.Start(ctx, req)
	if err != nil || next.GoalID == first.GoalID {
		t.Fatalf("new objective %+v %v", next, err)
	}
	h.next(t)
	if old, err := e.Inspect(ctx, final); err != nil || old != final {
		t.Fatalf("old goal changed %+v %v", old, err)
	}
}

func TestBoardRoomLiveWorkerWins(t *testing.T) {
	ctx := t.Context()
	e, h, b := boardBots(t)
	// A restart can leave the run persisted while its completion didn't
	// reach the Room database. Model that gap without a provider or timer.
	e.s.personalAgentNow().OnRunFinished = nil
	o := e.s.Bots
	room, err := o.CreateRoom(ctx, bots.CreateRoomInput{Title: "Writers", MemberBotIDs: []string{b.ID}})
	if err != nil {
		t.Fatal(err)
	}
	id := room.ThreadID
	req := board.ExecutionRequest{Target: board.Executor{Kind: "room", ID: id}, Task: "Write a guide"}
	run, err := e.Start(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	turn := h.next(t)
	goal, err := o.Goals.GetActiveGoal(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	task := goal.Tasks[0]
	change := func(status string) {
		t.Helper()
		if _, err := o.Goals.UpdateTask(ctx, task.ID, bots.UpdateGoalTaskInput{Status: &status}); err != nil {
			t.Fatal(err)
		}
	}
	change("failed")
	if got, err := e.Inspect(ctx, run); err != nil || got.Status != "running" {
		t.Fatalf("task edit stopped worker %+v %v", got, err)
	}
	for _, status := range []string{"cancelled", "done"} {
		if _, err := o.Goals.SetGoalStatus(ctx, id, status); err != nil {
			t.Fatal(err)
		}
		if got, err := e.Inspect(ctx, run); err != nil || got.Status != "waiting" || got.Result == "" {
			t.Fatalf("closed goal lost live worker %+v %v", got, err)
		}
		if _, err := e.Start(ctx, req); err == nil {
			t.Fatal("closed goal launched two concurrent workers")
		}
		if err := e.Approve(ctx, run); err == nil {
			t.Fatal("accepted a live worker")
		}
	}
	change("running")
	if _, err := o.Goals.SetGoalStatus(ctx, id, "executing"); err != nil {
		t.Fatal(err)
	}
	boardFinish(e.s, turn.thread, "finished")
	if got, err := e.Inspect(ctx, run); err != nil || got.Status != "waiting" || !strings.Contains(got.Result, "Confirm") {
		t.Fatalf("interrupted callback %+v %v", got, err)
	}
	g, err := o.Goals.GetActiveGoal(ctx, id)
	if err != nil || g.Tasks[0].Status != "running" || len(h.turns) > 0 {
		t.Fatalf("inspection replayed completion %+v %v", g, err)
	}
	// Manually fixing the task leaves its parent goal open. The board
	// should direct the user to the room until the goal is reviewed.
	change("done")
	if got, err := e.Inspect(ctx, run); err != nil || got.Status != "waiting" || !strings.Contains(got.Result, "goal") {
		t.Fatalf("unfinished goal after manual recovery %+v %v", got, err)
	}
	if err := e.Approve(ctx, run); err == nil {
		t.Fatal("accepted a goal still executing in its room")
	}
	if _, err := o.Goals.SetGoalStatus(ctx, id, "review"); err != nil {
		t.Fatal(err)
	}
	review, err := e.Inspect(ctx, run)
	if err != nil || review.Status != "review" || len(h.turns) > 0 {
		t.Fatalf("recovered room %+v %v", review, err)
	}
	if err := e.Approve(ctx, review); err != nil {
		t.Fatal(err)
	}
}

func TestBoardRoomWaitingForTaskReview(t *testing.T) {
	ctx := t.Context()
	e, h, b := boardBots(t)
	o := e.s.Bots
	room, err := o.CreateRoom(ctx, bots.CreateRoomInput{Title: "Delivery", MemberBotIDs: []string{b.ID}})
	if err != nil {
		t.Fatal(err)
	}
	id := room.ThreadID
	goal, err := o.Goals.UpsertGoal(ctx, id, bots.UpsertGoalInput{Title: "Release", Status: "executing"})
	if err != nil {
		t.Fatal(err)
	}
	one, err := o.Goals.AddTask(ctx, id, bots.AddGoalTaskInput{Title: "Draft", OwnerBotID: b.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.Goals.AddTask(ctx, id, bots.AddGoalTaskInput{Title: "Publish", OwnerBotID: b.ID, DependsOn: []string{one.ID}}); err != nil {
		t.Fatal(err)
	}
	review, summary := "review", "Ready to publish"
	if _, err := o.Goals.UpdateTask(ctx, one.ID, bots.UpdateGoalTaskInput{Status: &review, ResultSummary: &summary}); err != nil {
		t.Fatal(err)
	}
	ref := board.Execution{Kind: "room", GoalID: goal.ID}
	if got, err := e.Inspect(ctx, ref); err != nil || got.Status != "waiting" || !strings.Contains(got.Result, summary) || len(h.turns) != 0 {
		t.Fatalf("waiting for review %+v %v", got, err)
	}
	task, err := e.Inspect(ctx, board.Execution{Kind: "room", TaskID: one.ID})
	if err != nil || task.Status != "review" || task.Result != summary {
		t.Fatalf("individual task %+v %v", task, err)
	}
	if err := e.Approve(ctx, task); err != nil {
		t.Fatal(err)
	}
	h.next(t)
	if got, err := e.Inspect(ctx, ref); err != nil || got.Status != "running" || len(h.turns) != 0 {
		t.Fatalf("after task approval %+v %v", got, err)
	}
}

func TestBoardRoomRetryClosedTask(t *testing.T) {
	ctx := t.Context()
	e, h, b := boardBots(t)
	o := e.s.Bots
	room, err := o.CreateRoom(ctx, bots.CreateRoomInput{Title: "Design", MemberBotIDs: []string{bots.DefaultBotID, b.ID}})
	if err != nil {
		t.Fatal(err)
	}
	id := room.ThreadID
	goal, err := o.Goals.UpsertGoal(ctx, id, bots.UpsertGoalInput{Title: "Design release"})
	if err != nil {
		t.Fatal(err)
	}
	one, err := o.Goals.AddTask(ctx, id, bots.AddGoalTaskInput{Title: "Check contrast", Description: "Review the search field", OwnerBotID: b.ID})
	if err != nil {
		t.Fatal(err)
	}
	two, err := o.Goals.AddTask(ctx, id, bots.AddGoalTaskInput{Title: "Publish release", DependsOn: []string{one.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.Goals.SetGoalStatus(ctx, id, "cancelled"); err != nil {
		t.Fatal(err)
	}
	linked, err := e.Inspect(ctx, board.Execution{Kind: "room", TaskID: one.ID})
	if err != nil || linked.Status != "failed" {
		t.Fatalf("linked %+v %v", linked, err)
	}
	req := board.ExecutionRequest{Target: board.Executor{Kind: "room", ID: id}, Previous: &linked, Task: "Retry contrast check", Note: "Use the blue variant"}
	got, err := e.Start(ctx, req)
	if err != nil || got.GoalID == goal.ID || got.TaskID == one.ID || got.Status != "running" {
		t.Fatalf("retry %+v %v", got, err)
	}
	turn := h.next(t)
	if turn.bot != b.ID || !strings.Contains(turn.text, one.Description) || !strings.Contains(turn.text, req.Note) {
		t.Fatalf("wrong owner or instructions %+v", turn)
	}
	old, err := o.Goals.GetGoalByID(ctx, goal.ID)
	if err != nil || old.Status != "cancelled" || len(old.Tasks) != 2 {
		t.Fatalf("reopened goal %+v %v", old, err)
	}
	if sibling, err := o.Goals.GetTaskByID(ctx, two.ID); err != nil || sibling.RunID != nil || sibling.Status != "todo" {
		t.Fatalf("restarted sibling %+v %v", sibling, err)
	}
}

func TestBoardExecutionEvent(t *testing.T) {
	for _, kind := range []string{"thread_generating", "generation_completed", "room_state_changed", "personal_state_changed", "legion_changed"} {
		if !boardExecutionEvent([]byte(`{"type":"` + kind + `","data":{}}`)) {
			t.Fatal(kind)
		}
	}
	for _, frame := range []string{`{"type":"message_delta","data":{"type":"generation_completed"}}`, `{"type":"board_changed"}`, `{"type":`} {
		if boardExecutionEvent([]byte(frame)) {
			t.Fatal(frame)
		}
	}
}
