package bots

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/llmsession"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/store"
)

func openTestDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS workspaces (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL DEFAULT ''
		);
		CREATE TABLE IF NOT EXISTS chat_threads (
			id TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
	`); err != nil {
		t.Fatal(err)
	}
	return db, dir
}

func TestRegistryCRUDTemplatesProposalsGroupsAndSpend(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)

	// Default Alma bot seeded automatically.
	alma, err := reg.EnsureDefaultBot(ctx, "th_main")
	if err != nil {
		t.Fatalf("EnsureDefaultBot: %v", err)
	}
	if alma.ID != DefaultBotID || alma.Slug != "alma" || !alma.IsDefault {
		t.Fatalf("unexpected default bot: %+v", alma)
	}
	if alma.DmThreadID == nil || *alma.DmThreadID != "th_main" {
		t.Fatalf("expected dmThreadId=th_main, got %v", alma.DmThreadID)
	}

	// Templates exist.
	tpls := reg.ListTemplates()
	if len(tpls) < 6 {
		t.Fatalf("expected >=6 templates, got %d", len(tpls))
	}

	// Create from template + SOUL isolation.
	designer, err := reg.CreateBotFromTemplate(ctx, "designer", CreateBotInput{})
	if err != nil {
		t.Fatalf("CreateBotFromTemplate: %v", err)
	}
	if designer.Slug != "designer" || !strings.Contains(designer.SoulPath, designer.ID) {
		t.Fatalf("unexpected designer: %+v", designer)
	}
	if _, err := os.Stat(designer.SoulPath); err != nil {
		t.Fatalf("expected SOUL.md at %s: %v", designer.SoulPath, err)
	}
	if err := reg.WriteSoul(designer, "# Custom Designer Soul"); err != nil {
		t.Fatalf("WriteSoul: %v", err)
	}
	if got := reg.ReadSoul(designer); got != "# Custom Designer Soul" {
		t.Fatalf("ReadSoul got %q", got)
	}

	// Explicit duplicate slug returns 409; auto-derived slug from Name suffixes -2.
	if _, err := reg.CreateBot(ctx, CreateBotInput{Name: "Designer", Slug: "designer"}); err == nil {
		t.Fatal("expected 409 on explicit duplicate slug")
	}
	designer2, err := reg.CreateBot(ctx, CreateBotInput{Name: "Designer"})
	if err != nil {
		t.Fatalf("CreateBot auto-derived slug: %v", err)
	}
	if designer2.Slug != "designer-2" {
		t.Fatalf("expected slug designer-2, got %q", designer2.Slug)
	}

	// Cannot delete default bot.
	if err := reg.DeleteBot(ctx, DefaultBotID); err == nil {
		t.Fatal("expected error deleting default bot")
	}

	// Proposals: bot proposes, user approves -> creates bot.
	prop, err := reg.ProposeBot(designer.ID, CreateBotInput{Name: "QA Lead", Slug: "qa"}, "Need verification", "th_room")
	if err != nil {
		t.Fatalf("ProposeBot: %v", err)
	}
	if prop.Status != "pending" {
		t.Fatalf("expected pending proposal, got %q", prop.Status)
	}
	decided, created, err := reg.DecideProposal(ctx, prop.ID, true)
	if err != nil {
		t.Fatalf("DecideProposal approve: %v", err)
	}
	if decided.Status != "approved" || created == nil || created.Slug != "qa" {
		t.Fatalf("unexpected proposal approval: %+v, %+v", decided, created)
	}

	// Spend & daily budget check.
	budget := 1.0
	designer, err = reg.UpdateBot(ctx, designer.ID, UpdateBotInput{DailyBudgetUsd: &budget})
	if err != nil {
		t.Fatalf("UpdateBot budget: %v", err)
	}
	reg.RecordSpend(designer.ID, 0.4)
	if reg.IsOverBudget(designer) || reg.SpentToday(designer.ID) < 0.39 {
		t.Fatalf("unexpected budget state: over=%v used=%v", reg.IsOverBudget(designer), reg.SpentToday(designer.ID))
	}
	reg.RecordSpend(designer.ID, 0.7)
	if !reg.IsOverBudget(designer) {
		t.Fatal("expected designer to be over daily budget")
	}

	// Group memberships & external routing.
	tName := "Product Chat"
	mem, err := reg.JoinGroup(ctx, designer.ID, JoinGroupInput{
		TargetKind: "external_group",
		Platform:   "telegram",
		TargetID:   "-100123",
		TargetName: &tName,
		Mode:       "on_mention",
	})
	if err != nil {
		t.Fatalf("JoinGroup: %v", err)
	}
	if mem.Mode != "on_mention" || mem.TargetID != "-100123" {
		t.Fatalf("unexpected membership: %+v", mem)
	}

	// Mention matching.
	triggered := reg.ResolveExternalGroupBots(ctx, "telegram", "-100123", "hey @designer review this mockup", "", 2)
	if len(triggered) != 1 || triggered[0].ID != designer.ID {
		t.Fatalf("expected designer triggered, got %+v", triggered)
	}
	formatted := FormatExternalBotReply(designer, "Looks clean!")
	if !strings.HasPrefix(formatted, "[Designer] ") {
		t.Fatalf("unexpected prefix for face avatar: %q", formatted)
	}
	guardEmoji := "🛡️"
	if got := FormatExternalBotReply(&BotProfile{Name: "Guard", Avatar: &guardEmoji}, "All clear."); got != "[🛡️ Guard] All clear." {
		t.Fatalf("unexpected prefix for emoji avatar: %q", got)
	}

	// Active mode triggers without mention.
	_, err = reg.JoinGroup(ctx, created.ID, JoinGroupInput{
		TargetKind: "external_group", Platform: "telegram", TargetID: "-100123", Mode: "active",
	})
	if err != nil {
		t.Fatalf("JoinGroup active: %v", err)
	}
	triggered2 := reg.ResolveExternalGroupBots(ctx, "telegram", "-100123", "anyone checking tests?", "", 2)
	if len(triggered2) != 1 || triggered2[0].ID != created.ID {
		t.Fatalf("expected active qa bot triggered, got %+v", triggered2)
	}

	// Mentioning @all triggers every member.
	allBots, err := reg.ListBots(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	mentioned := ExtractMentionedBots("@all check in", allBots, "", len(allBots), false)
	if len(mentioned) != len(allBots) {
		t.Fatalf("@all got %d, want %d", len(mentioned), len(allBots))
	}

	// Cleanup group & delete bot.
	if ok, err := reg.LeaveGroup(ctx, designer.ID, mem.ID); err != nil || !ok {
		t.Fatalf("LeaveGroup failed: ok=%v err=%v", ok, err)
	}
	if err := reg.DeleteBot(ctx, designer2.ID); err != nil {
		t.Fatalf("DeleteBot designer2: %v", err)
	}
}

func TestGoalBoardDAGAndCycleDetection(t *testing.T) {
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
	roomID := "room_dag_1"
	_, _ = db.Exec(`INSERT INTO chat_threads (id, title, created_at, updated_at) VALUES (?, 'DAG Room', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, roomID)
	_, _ = db.Exec(`INSERT INTO bot_rooms (thread_id, title, mode, created_at, updated_at) VALUES (?, 'DAG Room', 'lead', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, roomID)

	goal, err := gb.UpsertGoal(ctx, roomID, UpsertGoalInput{
		Title:              "Ship Landing Page",
		Objective:          "Design and build responsive landing page",
		AcceptanceCriteria: []string{"Mobile responsive", "Lighthouse > 95"},
		HasCriteria:        true,
		Status:             "executing",
	})
	if err != nil {
		t.Fatalf("UpsertGoal: %v", err)
	}
	if goal.Status != "executing" || len(goal.AcceptanceCriteria) != 2 {
		t.Fatalf("unexpected goal: %+v", goal)
	}

	t1, err := gb.AddTask(ctx, roomID, AddGoalTaskInput{Title: "Design mockup", OwnerBotID: des.ID})
	if err != nil {
		t.Fatalf("AddTask t1: %v", err)
	}
	t2, err := gb.AddTask(ctx, roomID, AddGoalTaskInput{Title: "Build HTML", OwnerBotID: dev.ID, DependsOn: []string{t1.ID}})
	if err != nil {
		t.Fatalf("AddTask t2: %v", err)
	}
	t3, err := gb.AddTask(ctx, roomID, AddGoalTaskInput{Title: "Write copy", OwnerBotID: DefaultBotID})
	if err != nil {
		t.Fatalf("AddTask t3: %v", err)
	}

	// Cycle check: making t1 depend on t2 must fail.
	if _, err := gb.UpdateTask(ctx, t1.ID, UpdateGoalTaskInput{DependsOn: []string{t2.ID}, HasDependsOn: true}); err == nil {
		t.Fatal("expected cycle rejection when setting t1 -> t2")
	}

	// Ready tasks: t1 and t3 (not t2).
	ready := gb.FindReadyTasks(ctx, goal.ID)
	if len(ready) != 2 {
		t.Fatalf("expected 2 ready tasks, got %d (%+v)", len(ready), ready)
	}

	// Mark t1 done -> t2 becomes ready.
	done := "done"
	if _, err := gb.UpdateTask(ctx, t1.ID, UpdateGoalTaskInput{
		Status:      &done,
		AddArtifact: &BotGoalArtifact{Label: "Figma", URI: "https://figma.example/1"},
	}); err != nil {
		t.Fatal(err)
	}
	ready2 := gb.FindReadyTasks(ctx, goal.ID)
	if len(ready2) != 2 { // t2 and t3
		t.Fatalf("expected 2 ready tasks after t1 done, got %d", len(ready2))
	}

	// Decision & prompt formatting.
	_, err = gb.AddDecision(ctx, roomID, "Use Tailwind CSS", dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	allBots, _ := reg.ListBots(ctx, true)
	byID := map[string]BotProfile{}
	for _, b := range allBots {
		byID[b.ID] = b
	}
	block := gb.FormatPromptBlock(ctx, roomID, byID)
	if !strings.Contains(block, "Ship Landing Page") || !strings.Contains(block, "Use Tailwind CSS") || !strings.Contains(block, "Figma") {
		t.Fatalf("prompt block missing expected sections:\n%s", block)
	}

	// Deleting t1 strips it from t2.dependsOn.
	if ok, err := gb.DeleteTask(ctx, t1.ID); err != nil || !ok {
		t.Fatalf("DeleteTask: ok=%v err=%v", ok, err)
	}
	t2Fresh, err := gb.GetTaskByID(ctx, t2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(t2Fresh.DependsOn) != 0 {
		t.Fatalf("expected t2 dependsOn cleaned up, got %v", t2Fresh.DependsOn)
	}
	_ = t3
}

type fakeHost struct {
	mu           sync.Mutex
	threadErr    error // what RenameThread and DeleteThread fail with
	db           *sql.DB
	startedTurns []StartBotTurnOpts
	posted       []postedMsg
	dispatched   []DispatchGoalTaskInput
	dispatchFn   func(ctx context.Context, in DispatchGoalTaskInput) (*DispatchedRunInfo, error)
	msgTexts     map[string]string
	msgSeq       int
	nextCost     float64
	smallReply   string
	smallCalls   int
	smallPrompt  string
	smallSession string
	smallByModel map[string]string                 // replies when SmallText names a model
	smallModels  []string                          // the model each SmallText call named
	smallFn      func(prompt, model string) string // overrides both when set
	generating   bool
	stops        int
	hidden       map[string]string
	log          []RoomLine
	seq          int64

	// Room lanes: each member's hidden thread. A turn started in one runs
	// turnFn on its own goroutine and ends with the frame the thread
	// pipeline would broadcast; with no turnFn it waits for finishLane.
	orch      *Orchestrator
	lanes     map[string][2]string // lane → {room, bot}
	laneStops map[string]chan struct{}
	laneTexts map[string][]string // every user message a lane was given
	turnFn    func(opts StartBotTurnOpts, stop <-chan struct{}) (text, errText string)
	laneStopN int
	notified  []string
	// stopFn, when set, decides whether a stop of a lane's turn is carried
	// out (n: how many stops that lane has had, this one included).
	stopFn   func(lane string, n int) bool
	laneAsks map[string]int
	// startErr fails a lane's turn before it starts.
	startErr func(lane string) error
	// unstored: a turn's message is not in the lane yet when it is stopped.
	unstored bool

	// Every broadcast, under its own lock: the orchestrator may broadcast
	// while a test holds mu.
	evMu   sync.Mutex
	events []fakeEvent
}

type fakeEvent struct {
	typ  string
	data any
}

// roomGenerating is every thread_generating sent for threadID.
func (f *fakeHost) roomGenerating(threadID string) []map[string]any {
	f.evMu.Lock()
	defer f.evMu.Unlock()
	var out []map[string]any
	for _, e := range f.events {
		if m, ok := e.data.(map[string]any); ok && e.typ == "thread_generating" && m["id"] == threadID {
			out = append(out, m)
		}
	}
	return out
}

func (f *fakeHost) clearEvents() {
	f.evMu.Lock()
	f.events = nil
	f.evMu.Unlock()
}

// human appends a human message to the fake room log.
func (f *fakeHost) human(text string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgSeq++
	f.seq++
	id := "h_" + strconv.Itoa(f.msgSeq)
	f.log = append(f.log, RoomLine{ID: id, Kind: "human", Text: text, Seq: f.seq, At: time.Now()})
	return id
}

// say records a finished bot turn's reply under id, as the thread would.
func (f *fakeHost) say(id, botID, slug, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.msgTexts == nil {
		f.msgTexts = map[string]string{}
	}
	f.msgTexts[id] = text
	f.seq++
	f.log = append(f.log, RoomLine{ID: id, Kind: "bot", BotID: botID, Name: slug, Slug: slug, Text: text, Seq: f.seq, At: time.Now()})
}

type postedMsg struct {
	threadID string
	text     string
	botID    string
	source   string
	model    string // what the author says it was written with
}

func (f *fakeHost) CreateRoomThread(ctx context.Context, title, _, _ string) (string, error) {
	f.mu.Lock()
	f.msgSeq++
	id := "room_th_" + strconv.Itoa(f.msgSeq)
	f.mu.Unlock()
	_, err := f.db.ExecContext(ctx, `INSERT INTO chat_threads (id, title, created_at, updated_at) VALUES (?, ?, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, id, title)
	return id, err
}

func (f *fakeHost) RenameThread(_ context.Context, _, _ string) error { return f.threadErr }
func (f *fakeHost) DeleteThread(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.threadErr != nil {
		return f.threadErr
	}
	delete(f.lanes, id)
	return nil
}
func (f *fakeHost) ThreadModel(_ context.Context, _ string) string { return "p:m" }
func (f *fakeHost) DefaultModel(_ context.Context) string          { return "p:m" }
func (f *fakeHost) IsGenerating(threadID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, lane := f.lanes[threadID]; lane {
		return f.laneStops[threadID] != nil
	}
	return f.generating
}
func (f *fakeHost) StopGeneration(threadID string) {
	f.mu.Lock()
	stop, lane := f.laneStops[threadID]
	if lane && f.stopFn != nil {
		if f.laneAsks == nil {
			f.laneAsks = map[string]int{}
		}
		f.laneAsks[threadID]++
		if !f.stopFn(threadID, f.laneAsks[threadID]) {
			f.mu.Unlock()
			return // the turn runs on, as Node's did when the stop never got there
		}
	}
	if lane {
		delete(f.laneStops, threadID)
		close(stop)
		f.laneStopN++
	} else {
		f.stops++
		f.generating = false
	}
	orch := f.orch
	f.mu.Unlock()
	if lane && orch != nil {
		frame, _ := json.Marshal(map[string]any{"type": "generation_stopped", "data": map[string]any{"threadId": threadID}})
		orch.ObserveThreadEvent(frame)
	}
}
func (f *fakeHost) StartBotTurn(_ context.Context, opts StartBotTurnOpts) error {
	f.mu.Lock()
	_, lane := f.lanes[opts.ThreadID]
	if lane && f.startErr != nil {
		if err := f.startErr(opts.ThreadID); err != nil {
			f.mu.Unlock()
			return err
		}
	}
	if lane {
		if _, busy := f.laneStops[opts.ThreadID]; busy {
			f.mu.Unlock()
			return fmt.Errorf("thread %s is busy", opts.ThreadID)
		}
		if f.laneStops == nil {
			f.laneStops = map[string]chan struct{}{}
		}
		if f.laneTexts == nil {
			f.laneTexts = map[string][]string{}
		}
		f.laneStops[opts.ThreadID] = make(chan struct{})
		if !f.unstored {
			f.laneTexts[opts.ThreadID] = append(f.laneTexts[opts.ThreadID], opts.UserText)
		}
	}
	f.startedTurns = append(f.startedTurns, opts)
	fn := f.turnFn
	stop := f.laneStops[opts.ThreadID]
	f.mu.Unlock()
	if lane && fn != nil {
		go func() {
			text, errText := fn(opts, stop)
			f.endLane(opts.ThreadID, stop, text, errText)
		}()
	}
	return nil
}

// finishLane ends the turn running in botID's lane in room with text.
func (f *fakeHost) finishLane(room, botID, text string) bool {
	f.mu.Lock()
	lane := ""
	for id, rb := range f.lanes {
		if rb[0] == room && rb[1] == botID {
			lane = id
		}
	}
	stop := f.laneStops[lane]
	f.mu.Unlock()
	if stop == nil {
		return false
	}
	f.endLane(lane, stop, text, "")
	return true
}

// endLane is the lane thread's end of turn, unless it was stopped.
func (f *fakeHost) endLane(lane string, stop chan struct{}, text, errText string) {
	f.mu.Lock()
	if f.laneStops[lane] != stop {
		f.mu.Unlock()
		return // stopped: generation_stopped went out instead
	}
	delete(f.laneStops, lane)
	f.msgSeq++
	id := "lane_msg_" + strconv.Itoa(f.msgSeq)
	if f.msgTexts == nil {
		f.msgTexts = map[string]string{}
	}
	f.msgTexts[id] = text
	orch := f.orch
	f.mu.Unlock()
	typ := "generation_completed"
	data := map[string]any{"threadId": lane, "assistantMessageId": id, "model": "p:m", "usage": map[string]any{"inputTokens": 100, "outputTokens": 50}}
	if errText != "" {
		typ, data = "generation_error", map[string]any{"threadId": lane, "error": errText}
	}
	frame, _ := json.Marshal(map[string]any{"type": typ, "data": data})
	if orch != nil {
		orch.ObserveThreadEvent(frame)
	}
}

// laneOf is botID's lane thread in room ("" before its first turn).
func (f *fakeHost) laneOf(room, botID string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, rb := range f.lanes {
		if rb[0] == room && rb[1] == botID {
			return id
		}
	}
	return ""
}

func (f *fakeHost) RoomLanes(_ context.Context, room string) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]string{}
	for id, rb := range f.lanes {
		if rb[0] == room {
			out[rb[1]] = id
		}
	}
	return out
}

func (f *fakeHost) CreateRoomLane(_ context.Context, room, botID, _, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lanes == nil {
		f.lanes = map[string][2]string{}
	}
	f.msgSeq++
	id := "lane_" + strconv.Itoa(f.msgSeq)
	f.lanes[id] = [2]string{room, botID}
	return id, nil
}

func (f *fakeHost) ThreadMessageCount(_ context.Context, threadID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.laneTexts[threadID])
}

func (f *fakeHost) NotifyRoomReply(_ context.Context, _, messageID string) {
	f.mu.Lock()
	f.notified = append(f.notified, messageID)
	f.mu.Unlock()
}

func (f *fakeHost) PostRoomMessage(_ context.Context, threadID, text string, author *BotAuthorMeta, _ map[string]any, source string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgSeq++
	bid, ran := "", ""
	if author != nil {
		bid, ran = author.BotID, author.Model
	}
	id := "msg_" + strconv.Itoa(f.msgSeq)
	f.posted = append(f.posted, postedMsg{threadID: threadID, text: text, botID: bid, source: source, model: ran})
	if f.msgTexts == nil {
		f.msgTexts = map[string]string{}
	}
	f.msgTexts[id] = text
	kind := "bot"
	if source == "room-system" {
		kind = "system"
	}
	slug := ""
	if author != nil {
		slug = author.Slug
	}
	f.seq++
	f.log = append(f.log, RoomLine{ID: id, Kind: kind, BotID: bid, Name: slug, Slug: slug, Text: text, Seq: f.seq, At: time.Now()})
	return id
}

func (f *fakeHost) MessageText(_ context.Context, messageID string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.msgTexts[messageID]
}

func (f *fakeHost) RecentTranscript(_ context.Context, _ string, _ int) string { return "" }
func (f *fakeHost) RoomLog(_ context.Context, _ string, limit int) []RoomLine {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []RoomLine
	for _, l := range f.log {
		if _, gone := f.hidden[l.ID]; !gone {
			out = append(out, l)
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}
func (f *fakeHost) RepeatOf(_ context.Context, _, _ string) string { return "" }
func (f *fakeHost) HideMessage(_ context.Context, id, reason string) {
	f.mu.Lock()
	if f.hidden == nil {
		f.hidden = map[string]string{}
	}
	f.hidden[id] = reason
	f.mu.Unlock()
}
func (f *fakeHost) SmallText(ctx context.Context, _, prompt, model string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.smallCalls++
	f.smallSession = llmsession.From(ctx)
	f.smallPrompt = prompt
	f.smallModels = append(f.smallModels, model)
	if f.smallFn != nil {
		return f.smallFn(prompt, model)
	}
	if model != "" {
		return f.smallByModel[model]
	}
	return f.smallReply
}
func (f *fakeHost) CostOf(_ context.Context, _ string, _ map[string]any) float64 {
	return f.nextCost
}
func (f *fakeHost) Broadcast(_ context.Context, typ string, data any) {
	f.evMu.Lock()
	f.events = append(f.events, fakeEvent{typ, data})
	f.evMu.Unlock()
}
func (f *fakeHost) DispatchTask(ctx context.Context, in DispatchGoalTaskInput) (*DispatchedRunInfo, error) {
	f.mu.Lock()
	f.dispatched = append(f.dispatched, in)
	fn := f.dispatchFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, in)
	}
	return &DispatchedRunInfo{ID: "run_" + in.GoalTaskID, ThreadID: "th_" + in.GoalTaskID, Status: "running"}, nil
}

func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}

func TestOrchestratorSchedulingMentionsCircuitBreakersAndGoalDispatch(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	_, _ = reg.EnsureDefaultBot(ctx, "")
	des, err := reg.CreateBotFromTemplate(ctx, "designer", CreateBotInput{})
	if err != nil {
		t.Fatal(err)
	}
	dev, err := reg.CreateBotFromTemplate(ctx, "developer", CreateBotInput{})
	if err != nil {
		t.Fatal(err)
	}

	host := &fakeHost{db: db, nextCost: 0.25, msgTexts: map[string]string{}}
	orch := NewOrchestrator(reg)
	orch.Attach(host)

	budget := 0.50
	room, err := orch.CreateRoom(ctx, CreateRoomInput{
		Title:               "Launch War Room",
		Mode:                "lead", // ignored: new rooms are group chats
		MemberBotIDs:        []string{DefaultBotID, des.ID, dev.ID},
		LeadBotID:           DefaultBotID,
		MaxConsecutiveTurns: 2,
		BudgetUsd:           &budget,
	})
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	if len(room.Members) != 3 {
		t.Fatalf("expected 3 members, got %d", len(room.Members))
	}

	if room.Mode != "group" {
		t.Fatalf("new room mode = %q, want group", room.Mode)
	}

	// 1. A human message wakes every member at once: each thinks in a lane
	// of its own, so all three turns are running before any of them ends.
	fastRoomTiming(t, orch)
	host.mu.Lock()
	host.orch = orch
	release := make(chan struct{})
	host.turnFn = func(opts StartBotTurnOpts, stop <-chan struct{}) (string, string) {
		select {
		case <-release:
		case <-stop:
			return "", ""
		}
		return "Plan from " + opts.BotID, ""
	}
	host.mu.Unlock()
	host.human("Let's plan the launch.")
	if err := orch.OnUserMessage(ctx, room.ThreadID, "", "Let's plan the launch."); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		host.mu.Lock()
		defer host.mu.Unlock()
		return len(host.startedTurns) == 3
	})
	host.mu.Lock()
	lanes := map[string]bool{}
	for _, st := range host.startedTurns {
		if st.ThreadID == room.ThreadID || st.RoomThreadID != room.ThreadID {
			t.Fatalf("turn ran on %s for room %s, want a lane of the room", st.ThreadID, st.RoomThreadID)
		}
		lanes[st.ThreadID] = true
	}
	host.mu.Unlock()
	if len(lanes) != 3 {
		t.Fatalf("turns shared lanes: %v", lanes)
	}
	if rt, _ := orch.GetRoom(ctx, room.ThreadID); rt == nil || len(rt.Runtime.ThinkingBotIDs) != 3 {
		t.Fatalf("runtime = %+v, want three thinking", rt.Runtime)
	}

	// 2-3. They finish; each turn costs 0.25 and the 0.50 budget is spent
	// by the second reply: the room pauses, and the rest is stopped.
	close(release)
	waitForCondition(t, 2*time.Second, func() bool {
		updated, err := orch.GetRoom(ctx, room.ThreadID)
		return err == nil && updated != nil && updated.Paused
	})
	waitForCondition(t, 2*time.Second, func() bool {
		r, _ := orch.GetRoom(ctx, room.ThreadID)
		return r != nil && len(r.Runtime.ThinkingBotIDs) == 0
	})

	// 4. Goal DAG parallel dispatch + completion cascade.
	_, err = orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{
		Title:           "Build Hero",
		Objective:       "Design then code hero",
		RequireApproval: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t1, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Mockup", OwnerBotID: des.ID})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Implement", OwnerBotID: dev.ID, DependsOn: []string{t1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	goal, dispatched, err := orch.ApproveAndStartGoal(ctx, room.ThreadID)
	if err != nil {
		t.Fatalf("ApproveAndStartGoal: %v", err)
	}
	if goal.Status != "executing" || len(dispatched) != 1 {
		t.Fatalf("expected 1 task dispatched, got status=%s dispatched=%d", goal.Status, len(dispatched))
	}

	// Complete t1 -> automatically dispatches t2!
	orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, "run_"+t1.ID, "th_"+t1.ID, "done", "Hero mockup exported", "")
	host.mu.Lock()
	if len(host.dispatched) != 2 || host.dispatched[1].GoalTaskID != t2.ID {
		t.Fatalf("expected t2 dispatched after t1 finished, got %+v", host.dispatched)
	}
	host.mu.Unlock()

	// Complete t2 -> goal moves to review!
	orch.OnBackgroundRunFinished(ctx, room.ThreadID, t2.ID, "run_"+t2.ID, "th_"+t2.ID, "done", "Hero implemented", "")
	gFinal, err := orch.Goals.GetActiveGoal(ctx, room.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	if gFinal.Status != "review" {
		t.Fatalf("expected goal status=review once all tasks done, got %q", gFinal.Status)
	}
}

func TestGoalFailedDependencyWakesRoomBotsWhenBlocked(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	_, _ = reg.EnsureDefaultBot(ctx, "th_main")
	des, err := reg.CreateBot(ctx, CreateBotInput{Name: "Des", Slug: "des"})
	if err != nil {
		t.Fatal(err)
	}
	dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	orch := NewOrchestrator(reg)
	fastRoomTiming(t, orch)
	host := &fakeHost{db: db}
	orch.Attach(host)

	room, err := orch.CreateRoom(ctx, CreateRoomInput{
		Title:        "Blocked DAG Room",
		MemberBotIDs: []string{des.ID, dev.ID},
		LeadBotID:    des.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: "Ship", LeadBotID: des.ID}); err != nil {
		t.Fatal(err)
	}
	t1, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Design", OwnerBotID: des.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Build", OwnerBotID: dev.ID, DependsOn: []string{t1.ID}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := orch.ApproveAndStartGoal(ctx, room.ThreadID); err != nil {
		t.Fatal(err)
	}

	orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, "run_"+t1.ID, "th_"+t1.ID, "failed", "", "Interrupted (Alma quit while it ran)")

	orch.mu.Lock()
	st := orch.rooms[room.ThreadID]
	woke := st != nil && st.activeLocked()
	orch.mu.Unlock()
	if !woke {
		t.Fatal("expected room bots to wake when remaining todo tasks are blocked on a failed dependency")
	}
}

func TestRoutesAndTurnTokenAntiSpoofing(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	_, _ = reg.EnsureDefaultBot(ctx, "th_main")
	orch := NewOrchestrator(reg)
	host := &fakeHost{db: db}
	orch.Attach(host)

	r := router.New("")
	Register(r, RoutesDeps{
		Orchestrator: orch,
		EnsureDMThread: func(_ context.Context, bot *BotProfile) (string, error) {
			tid := "dm_" + bot.ID
			_, _ = reg.UpdateBot(ctx, bot.ID, UpdateBotInput{DmThreadID: &tid})
			return tid, nil
		},
		MainThreadID: func(context.Context) string { return "th_main2" },
		NewDMThread: func(context.Context, *BotProfile) (string, string, bool, error) {
			return "dm_new", "dm_old", true, nil
		},
		PastDMThreads: func(context.Context, *BotProfile) ([]any, error) {
			return []any{map[string]any{"threadId": "dm_old"}}, nil
		},
		OpenChat: func(_ context.Context, _ *BotProfile, replace string) (string, bool, error) {
			return "chat_after_" + replace, true, nil
		},
		ConsultBot: func(_ context.Context, target *BotProfile, question, _ string) (string, error) {
			return "Answer from " + target.Slug + ": " + question, nil
		},
	})

	doReq := func(method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		var raw []byte
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
			raw = buf.Bytes()
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		rt := r.Lookup(req)
		if rt == nil {
			t.Fatalf("route not found: %s %s", method, path)
		}
		if err := rt.Handler(rec, req, raw, false); err != nil {
			t.Fatalf("handler error on %s %s: %v", method, path, err)
		}
		return rec
	}

	// User creates a bot from template -> 200.
	rec := doReq("POST", "/api/bots/from-template", map[string]any{"templateId": "designer"}, nil)
	if rec.Code != 200 {
		t.Fatalf("POST /api/bots/from-template: %d %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	desID, _ := created["id"].(string)
	if desID == "" {
		t.Fatalf("expected created bot id, got %s", rec.Body.String())
	}

	// Issue a turn token for Alma.
	almaTok := orch.Tokens.Issue(TurnTokenIdentity{BotID: DefaultBotID, ThreadID: "th_1"})

	// Tool turn trying to create a bot -> 403!
	rec = doReq("POST", "/api/bots", map[string]any{"name": "Rogue"}, map[string]string{
		"X-Alma-Turn-Token": almaTok,
	})
	if rec.Code != 403 {
		t.Fatalf("expected 403 when bot tries to create bot, got %d %s", rec.Code, rec.Body.String())
	}

	// Tool turn trying to edit another bot's SOUL -> 403!
	rec = doReq("PUT", "/api/bots/"+desID+"/soul", map[string]any{"content": "hijacked"}, map[string]string{
		"X-Alma-Turn-Token": almaTok,
	})
	if rec.Code != 403 {
		t.Fatalf("expected 403 when alma edits designer SOUL, got %d %s", rec.Code, rec.Body.String())
	}

	// Starting over is the user's to do, not a turn's -> 403!
	rec = doReq("POST", "/api/bots/"+desID+"/dm/new", map[string]any{}, map[string]string{
		"X-Alma-Turn-Token": almaTok,
	})
	if rec.Code != 403 {
		t.Fatalf("expected 403 when a turn starts a bot's chat over, got %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq("POST", "/api/bots/"+desID+"/chats", map[string]any{}, map[string]string{
		"X-Alma-Turn-Token": almaTok,
	})
	if rec.Code != 403 {
		t.Fatalf("expected 403 when a turn opens a chat with a bot, got %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq("POST", "/api/bots/"+desID+"/chats", map[string]any{"replace": "x"}, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"threadId":"chat_after_x"`) {
		t.Fatalf("opening a chat with a bot: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq("POST", "/api/bots/"+desID+"/dm/new", map[string]any{}, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"threadId":"dm_new"`) || !strings.Contains(rec.Body.String(), `"previousThreadId":"dm_old"`) {
		t.Fatalf("new chat: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq("GET", "/api/bots/"+desID+"/dm/past", nil, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"threadId":"dm_old"`) {
		t.Fatalf("past chats: %d %s", rec.Code, rec.Body.String())
	}
	// The default bot's chat is Alma's main conversation, wherever that is now.
	if rec = doReq("GET", "/api/bots", nil, nil); !strings.Contains(rec.Body.String(), `"dmThreadId":"th_main2"`) {
		t.Fatalf("the default bot stayed in the chat left behind: %s", rec.Body.String())
	}

	// Designer editing its OWN SOUL with valid token -> 200!
	desTok := orch.Tokens.Issue(TurnTokenIdentity{BotID: desID, ThreadID: "th_2"})
	rec = doReq("PUT", "/api/bots/"+desID+"/soul", map[string]any{"content": "# Designer Evolved"}, map[string]string{
		"X-Alma-Turn-Token": desTok,
	})
	if rec.Code != 200 {
		t.Fatalf("expected 200 when designer edits own SOUL, got %d %s", rec.Code, rec.Body.String())
	}

	// Its own USER.md is the user's to write; saved blank it is gone.
	if rec = doReq("GET", "/api/bots/"+desID, nil, nil); !strings.Contains(rec.Body.String(), `"user":""`) {
		t.Fatalf("a bot says whether it has a USER.md of its own: %s", rec.Body.String())
	}
	if rec = doReq("PUT", "/api/bots/"+desID+"/user", map[string]any{"content": "x"}, map[string]string{"X-Alma-Turn-Token": desTok}); rec.Code != 403 {
		t.Fatalf("a turn rewrote who the bot talks with: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq("PUT", "/api/bots/"+desID+"/user", map[string]any{"content": "Sam, my partner"}, nil)
	if rec.Code != 200 {
		t.Fatalf("USER.md: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doReq("GET", "/api/bots/"+desID, nil, nil); !strings.Contains(rec.Body.String(), `"user":"Sam, my partner"`) {
		t.Fatalf("USER.md didn't stay: %s", rec.Body.String())
	}
	if rec = doReq("PUT", "/api/bots/"+desID+"/user", map[string]any{"content": " \n"}, nil); rec.Code != 200 {
		t.Fatalf("blank USER.md: %d %s", rec.Code, rec.Body.String())
	}
	des, err := reg.GetBot(context.Background(), desID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(des.SoulPath), "USER.md")); !os.IsNotExist(err) {
		t.Fatalf("a blank USER.md was kept (%v)", err)
	}
	if rec = doReq("PUT", "/api/bots/"+DefaultBotID+"/user", map[string]any{"content": "x"}, nil); rec.Code != 400 {
		t.Fatalf("the default bot's USER.md is the shared one: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doReq("GET", "/api/bots/"+DefaultBotID, nil, nil); strings.Contains(rec.Body.String(), `"user":`) {
		t.Fatalf("the default bot offers a USER.md of its own: %s", rec.Body.String())
	}

	// Forged/invalid token on tool call -> 401 on resolveCallerBotID!
	rec = doReq("POST", "/api/bots/proposals", map[string]any{"name": "Ghost"}, map[string]string{
		"X-Alma-Turn-Token": "invalid-token",
	})
	if rec.Code != 401 {
		t.Fatalf("expected 401 on invalid turn token, got %d %s", rec.Code, rec.Body.String())
	}

	// Valid token proposing a bot -> 200!
	rec = doReq("POST", "/api/bots/proposals", map[string]any{"name": "Copywriter", "reason": "Need docs"}, map[string]string{
		"X-Alma-Turn-Token": desTok,
	})
	if rec.Code != 200 {
		t.Fatalf("expected 200 on bot proposal, got %d %s", rec.Code, rec.Body.String())
	}

	// Consult endpoint -> 200.
	rec = doReq("POST", "/api/bots/"+desID+"/consult", map[string]any{"question": "Red or blue?"}, map[string]string{
		"X-Alma-Turn-Token": almaTok,
	})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Red or blue?") {
		t.Fatalf("consult failed: %d %s", rec.Code, rec.Body.String())
	}

	// Room creation accepts both memberBotIds and memberIds.
	rec = doReq("POST", "/api/rooms", map[string]any{
		"title":        "Design Sync",
		"mode":         "roundtable",
		"memberBotIds": []string{DefaultBotID, desID},
	}, nil)
	if rec.Code != 200 {
		t.Fatalf("POST /api/rooms failed: %d %s", rec.Code, rec.Body.String())
	}
	var roomResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &roomResp)
	roomID, _ := roomResp["threadId"].(string)
	if roomID == "" {
		t.Fatalf("expected room threadId, got %s", rec.Body.String())
	}

	// Tool turn trying to raise room budget -> 403!
	rec = doReq("PUT", "/api/rooms/"+roomID, map[string]any{"budgetUsd": 999}, map[string]string{
		"X-Alma-Turn-Token": desTok,
	})
	if rec.Code != 403 {
		t.Fatalf("expected 403 when bot changes room budget, got %d %s", rec.Code, rec.Body.String())
	}

	// Tool turn posting to room -> 200 with verified bot identity.
	rec = doReq("POST", "/api/rooms/"+roomID+"/post", map[string]any{"text": "Uploaded wireframes"}, map[string]string{
		"X-Alma-Turn-Token": desTok,
	})
	if rec.Code != 200 {
		t.Fatalf("expected 200 on room post, got %d %s", rec.Code, rec.Body.String())
	}
}

// A shell Node runs for a plain chat's turn has no turn token; `alma bot
// propose` from it speaks as Alma (Discord: jujuxia). A room, another bot's
// thread, an unknown thread or a wrong token is still refused.
func TestPlainChatToolCallSpeaksAsAlma(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	_, _ = reg.EnsureDefaultBot(ctx, "th_main")
	orch := NewOrchestrator(reg)
	orch.Attach(&fakeHost{db: db})
	threads := map[string][2]string{ // id → bot, room
		"th_plain": {"", ""},
		"th_alma":  {DefaultBotID, ""},
		"th_room":  {"", "room"},
		"th_other": {"b_designer", ""},
	}
	r := router.New("")
	Register(r, RoutesDeps{
		Orchestrator: orch,
		ThreadBot: func(_ context.Context, id string) (string, bool, bool) {
			v, ok := threads[id]
			return v[0], v[1] != "", ok
		},
	})
	propose := func(headers map[string]string) int {
		raw, _ := json.Marshal(map[string]any{"name": "Helper", "reason": "try"})
		req := httptest.NewRequest("POST", "/api/bots/proposals", bytes.NewReader(raw))
		req.Header.Set("X-Alma-Tool-Call-Id", "call_1")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		if err := r.Lookup(req).Handler(rec, req, raw, false); err != nil {
			t.Fatal(err)
		}
		return rec.Code
	}
	for _, c := range []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"plain chat", map[string]string{"X-Alma-Thread-Id": "th_plain"}, 200},
		{"Alma's chat", map[string]string{"X-Alma-Thread-Id": "th_alma"}, 200},
		{"no thread", nil, 401},
		{"unknown thread", map[string]string{"X-Alma-Thread-Id": "th_gone"}, 401},
		{"room", map[string]string{"X-Alma-Thread-Id": "th_room"}, 401},
		{"another bot's thread", map[string]string{"X-Alma-Thread-Id": "th_other"}, 401},
		{"wrong token", map[string]string{"X-Alma-Thread-Id": "th_plain", "X-Alma-Turn-Token": "forged"}, 401},
	} {
		if got := propose(c.headers); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestGoalReviewTransitionOnAddAndUpdateTask(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	_, _ = reg.EnsureDefaultBot(ctx, "th_main")
	des, err := reg.CreateBot(ctx, CreateBotInput{Name: "Des", Slug: "des"})
	if err != nil {
		t.Fatal(err)
	}
	dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	orch := NewOrchestrator(reg)
	fastRoomTiming(t, orch)
	host := &fakeHost{db: db, msgTexts: map[string]string{}}
	orch.Attach(host)

	r := router.New("")
	Register(r, RoutesDeps{Orchestrator: orch})
	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		var raw []byte
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
			raw = buf.Bytes()
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		rt := r.Lookup(req)
		if rt == nil {
			t.Fatalf("route not found: %s %s", method, path)
		}
		if err := rt.Handler(rec, req, raw, false); err != nil {
			t.Fatalf("handler error on %s %s: %v", method, path, err)
		}
		return rec
	}

	room, err := orch.CreateRoom(ctx, CreateRoomInput{
		Title:        "Review Transition Room",
		MemberBotIDs: []string{des.ID, dev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: "Ship v2"}); err != nil {
		t.Fatal(err)
	}

	// AddTask boundary preservation: planning, awaiting_plan_ok, done, cancelled stay unchanged;
	// review flips to executing.
	for _, tc := range []struct {
		startStatus string
		wantStatus  string
	}{
		{"planning", "planning"},
		{"awaiting_plan_ok", "awaiting_plan_ok"},
		{"review", "executing"},
		{"done", "done"},
		{"cancelled", "cancelled"},
	} {
		if _, err := orch.Goals.SetGoalStatus(ctx, room.ThreadID, tc.startStatus); err != nil {
			t.Fatalf("SetGoalStatus(%s): %v", tc.startStatus, err)
		}
		if _, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{
			Title:      "Task from " + tc.startStatus,
			OwnerBotID: dev.ID,
		}); err != nil {
			t.Fatalf("AddTask from %s: %v", tc.startStatus, err)
		}
		g, err := orch.Goals.GetActiveGoal(ctx, room.ThreadID)
		if err != nil {
			t.Fatal(err)
		}
		if g.Status != tc.wantStatus {
			t.Errorf("AddTask when goal=%s: got goal status %q, want %q", tc.startStatus, g.Status, tc.wantStatus)
		}
	}

	// POST /api/rooms/:threadId/goal/tasks on review flips to executing and dispatches immediately.
	room2, err := orch.CreateRoom(ctx, CreateRoomInput{
		Title:        "POST Dispatch Room",
		MemberBotIDs: []string{des.ID, dev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orch.Goals.UpsertGoal(ctx, room2.ThreadID, UpsertGoalInput{Title: "Post Test", Status: "review"}); err != nil {
		t.Fatal(err)
	}
	host.mu.Lock()
	host.dispatched = nil
	host.mu.Unlock()
	rec := doReq("POST", "/api/rooms/"+room2.ThreadID+"/goal/tasks", map[string]any{
		"title":      "Follow-up Fix",
		"ownerBotId": dev.ID,
	})
	if rec.Code != 200 {
		t.Fatalf("POST /goal/tasks: %d %s", rec.Code, rec.Body.String())
	}
	var postTask BotGoalTask
	if err := json.Unmarshal(rec.Body.Bytes(), &postTask); err != nil {
		t.Fatalf("unmarshal POST task: %v", err)
	}
	if postTask.Status != "running" || postTask.RunID == nil || *postTask.RunID == "" {
		t.Errorf("POST /goal/tasks on review goal: got status=%q runId=%v, want running with runId", postTask.Status, postTask.RunID)
	}
	g2, _ := orch.Goals.GetActiveGoal(ctx, room2.ThreadID)
	if g2 == nil || g2.Status != "executing" {
		t.Errorf("POST /goal/tasks on review goal: got goal status=%v, want executing", g2)
	}
	host.mu.Lock()
	if len(host.dispatched) != 1 || host.dispatched[0].GoalTaskID != postTask.ID {
		t.Errorf("POST /goal/tasks on review goal: dispatched=%+v, want 1 dispatch for %s", host.dispatched, postTask.ID)
	}
	host.mu.Unlock()

	// UpdateTask on review goal: metadata-only, finished statuses, or invalid status keep review;
	// unfinished statuses flip review -> executing.
	doneSt := "done"
	if _, err := orch.Goals.UpdateTask(ctx, postTask.ID, UpdateGoalTaskInput{Status: &doneSt}); err != nil {
		t.Fatal(err)
	}
	if _, err := orch.Goals.SetGoalStatus(ctx, room2.ThreadID, "review"); err != nil {
		t.Fatal(err)
	}

	newTitle := "Renamed Follow-up"
	if _, err := orch.Goals.UpdateTask(ctx, postTask.ID, UpdateGoalTaskInput{
		Title:       &newTitle,
		AddArtifact: &BotGoalArtifact{Label: "Doc", URI: "https://example.com/doc"},
	}); err != nil {
		t.Fatal(err)
	}
	if g, _ := orch.Goals.GetActiveGoal(ctx, room2.ThreadID); g.Status != "review" {
		t.Errorf("metadata-only UpdateTask flipped review goal to %q", g.Status)
	}

	for _, keepSt := range []string{"done", "failed", "review", "invalid_status"} {
		st := keepSt
		if _, err := orch.Goals.UpdateTask(ctx, postTask.ID, UpdateGoalTaskInput{Status: &st}); err != nil {
			t.Fatal(err)
		}
		if g, _ := orch.Goals.GetActiveGoal(ctx, room2.ThreadID); g.Status != "review" {
			t.Errorf("UpdateTask(status=%q) flipped review goal to %q", keepSt, g.Status)
		}
	}

	for _, flipSt := range []string{"todo", "running", "waiting_approval", "blocked"} {
		if _, err := orch.Goals.SetGoalStatus(ctx, room2.ThreadID, "review"); err != nil {
			t.Fatal(err)
		}
		st := flipSt
		if _, err := orch.Goals.UpdateTask(ctx, postTask.ID, UpdateGoalTaskInput{Status: &st}); err != nil {
			t.Fatal(err)
		}
		if g, _ := orch.Goals.GetActiveGoal(ctx, room2.ThreadID); g.Status != "executing" {
			t.Errorf("UpdateTask(status=%q) on review goal: got goal status=%q, want executing", flipSt, g.Status)
		}
	}

	// UpdateTask with unfinished status must NOT flip planning/awaiting_plan_ok/done/cancelled.
	for _, boundary := range []string{"planning", "awaiting_plan_ok", "done", "cancelled"} {
		if _, err := orch.Goals.SetGoalStatus(ctx, room2.ThreadID, boundary); err != nil {
			t.Fatal(err)
		}
		st := "todo"
		if _, err := orch.Goals.UpdateTask(ctx, postTask.ID, UpdateGoalTaskInput{Status: &st}); err != nil {
			t.Fatal(err)
		}
		if g, _ := orch.Goals.GetActiveGoal(ctx, room2.ThreadID); g.Status != boundary {
			t.Errorf("UpdateTask(status=todo) when goal=%q: got %q, want unchanged", boundary, g.Status)
		}
	}

	// PUT /api/rooms/:threadId/goal/tasks/:taskId with status="todo" flips review -> executing,
	// dispatches immediately, and returns re-read running task.
	if _, err := orch.Goals.UpdateTask(ctx, postTask.ID, UpdateGoalTaskInput{Status: &doneSt}); err != nil {
		t.Fatal(err)
	}
	if _, err := orch.Goals.SetGoalStatus(ctx, room2.ThreadID, "review"); err != nil {
		t.Fatal(err)
	}
	host.mu.Lock()
	host.dispatched = nil
	host.mu.Unlock()

	rec = doReq("PUT", "/api/rooms/"+room2.ThreadID+"/goal/tasks/"+postTask.ID, map[string]any{
		"status": "todo",
	})
	if rec.Code != 200 {
		t.Fatalf("PUT /goal/tasks/:id status=todo: %d %s", rec.Code, rec.Body.String())
	}
	var putTask BotGoalTask
	if err := json.Unmarshal(rec.Body.Bytes(), &putTask); err != nil {
		t.Fatalf("unmarshal PUT task: %v", err)
	}
	if putTask.Status != "running" || putTask.RunID == nil || *putTask.RunID == "" {
		t.Errorf("PUT /goal/tasks/:id status=todo on review goal: got status=%q runId=%v, want running with runId", putTask.Status, putTask.RunID)
	}
	if g, _ := orch.Goals.GetActiveGoal(ctx, room2.ThreadID); g.Status != "executing" {
		t.Errorf("PUT /goal/tasks/:id status=todo: got goal status=%q, want executing", g.Status)
	}
	host.mu.Lock()
	if len(host.dispatched) != 1 || host.dispatched[0].GoalTaskID != postTask.ID {
		t.Errorf("PUT /goal/tasks/:id status=todo: dispatched=%+v, want 1 dispatch for %s", host.dispatched, postTask.ID)
	}
	host.mu.Unlock()

	// PUT /goal/tasks/:id updating dependsOn=[] unblocks a waiting todo task and dispatches it.
	depTask, err := orch.Goals.AddTask(ctx, room2.ThreadID, AddGoalTaskInput{
		Title:      "Blocked By PostTask",
		OwnerBotID: des.ID,
		DependsOn:  []string{postTask.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	host.mu.Lock()
	host.dispatched = nil
	host.mu.Unlock()
	rec = doReq("PUT", "/api/rooms/"+room2.ThreadID+"/goal/tasks/"+depTask.ID, map[string]any{
		"dependsOn": []string{},
	})
	if rec.Code != 200 {
		t.Fatalf("PUT /goal/tasks/:id dependsOn=[]: %d %s", rec.Code, rec.Body.String())
	}
	var unblocked BotGoalTask
	if err := json.Unmarshal(rec.Body.Bytes(), &unblocked); err != nil {
		t.Fatal(err)
	}
	if unblocked.Status != "running" || unblocked.RunID == nil || *unblocked.RunID == "" {
		t.Errorf("PUT /goal/tasks/:id dependsOn=[]: got status=%q runId=%v, want running with runId", unblocked.Status, unblocked.RunID)
	}
	host.mu.Lock()
	if len(host.dispatched) != 1 || host.dispatched[0].GoalTaskID != depTask.ID {
		t.Errorf("PUT /goal/tasks/:id dependsOn=[]: dispatched=%+v, want 1 dispatch for %s", host.dispatched, depTask.ID)
	}
	host.mu.Unlock()
}

func TestOnBackgroundRunFinishedGuardsAndBlockedTask(t *testing.T) {
	ctx := context.Background()

	t.Run("ignores_stale_runID", func(t *testing.T) {
		db, dir := openTestDB(t)
		reg := NewRegistry(func() *sql.DB { return db }, dir)
		_, _ = reg.EnsureDefaultBot(ctx, "th_main")
		dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
		if err != nil {
			t.Fatal(err)
		}
		orch := NewOrchestrator(reg)
		fastRoomTiming(t, orch)
		host := &fakeHost{db: db, msgTexts: map[string]string{}}
		orch.Attach(host)

		room, err := orch.CreateRoom(ctx, CreateRoomInput{Title: "Stale Run Room", MemberBotIDs: []string{dev.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: "Goal", Status: "executing"}); err != nil {
			t.Fatal(err)
		}
		t1, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Build", OwnerBotID: dev.ID})
		if err != nil {
			t.Fatal(err)
		}
		running := "running"
		curRun := "run_current"
		if _, err := orch.Goals.UpdateTask(ctx, t1.ID, UpdateGoalTaskInput{Status: &running, RunID: &curRun}); err != nil {
			t.Fatal(err)
		}

		// Stale run completion must be completely ignored.
		orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, "run_stale", "th_stale", "done", "stale result", "")

		gotTask, err := orch.Goals.GetTaskByID(ctx, t1.ID)
		if err != nil {
			t.Fatal(err)
		}
		if gotTask.Status != "running" || gotTask.RunID == nil || *gotTask.RunID != "run_current" {
			t.Errorf("stale run mutated task: status=%q runID=%v, want running/run_current", gotTask.Status, gotTask.RunID)
		}
		g, _ := orch.Goals.GetActiveGoal(ctx, room.ThreadID)
		if g.Status != "executing" {
			t.Errorf("stale run flipped goal to %q, want executing", g.Status)
		}
		host.mu.Lock()
		postedCount := len(host.posted)
		host.mu.Unlock()
		if postedCount != 0 {
			t.Errorf("stale run posted %d message(s), want 0", postedCount)
		}

		// Matching runID completes normally and moves goal to review.
		orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, "run_current", "th_current", "done", "real result", "")
		gotTask, _ = orch.Goals.GetTaskByID(ctx, t1.ID)
		if gotTask.Status != "done" {
			t.Errorf("matching run did not complete task: got %q", gotTask.Status)
		}
		g, _ = orch.Goals.GetActiveGoal(ctx, room.ThreadID)
		if g.Status != "review" {
			t.Errorf("matching run did not flip goal to review: got %q", g.Status)
		}
	})

	t.Run("ignores_non_matching_task_goalID", func(t *testing.T) {
		db, dir := openTestDB(t)
		reg := NewRegistry(func() *sql.DB { return db }, dir)
		_, _ = reg.EnsureDefaultBot(ctx, "th_main")
		dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
		if err != nil {
			t.Fatal(err)
		}
		orch := NewOrchestrator(reg)
		fastRoomTiming(t, orch)
		host := &fakeHost{db: db, msgTexts: map[string]string{}}
		orch.Attach(host)

		room, err := orch.CreateRoom(ctx, CreateRoomInput{Title: "Goal Match Room", MemberBotIDs: []string{dev.ID}})
		if err != nil {
			t.Fatal(err)
		}
		g1, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: "Old Goal", Status: "executing"})
		if err != nil {
			t.Fatal(err)
		}
		oldTask, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Old Task", OwnerBotID: dev.ID})
		if err != nil {
			t.Fatal(err)
		}
		running := "running"
		oldRun := "run_old_goal"
		if _, err := orch.Goals.UpdateTask(ctx, oldTask.ID, UpdateGoalTaskInput{Status: &running, RunID: &oldRun}); err != nil {
			t.Fatal(err)
		}
		if _, err := orch.Goals.SetGoalStatus(ctx, room.ThreadID, "done"); err != nil {
			t.Fatal(err)
		}

		// Create a new active goal in the same room with a finished task, currently still executing.
		g2, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: "New Goal", Status: "executing"})
		if err != nil {
			t.Fatal(err)
		}
		if g2.ID == g1.ID {
			t.Fatal("expected distinct new goal ID")
		}
		newTask, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "New Task", OwnerBotID: dev.ID})
		if err != nil {
			t.Fatal(err)
		}
		done := "done"
		if _, err := orch.Goals.UpdateTask(ctx, newTask.ID, UpdateGoalTaskInput{Status: &done}); err != nil {
			t.Fatal(err)
		}

		// Finishing oldTask (from g1) must NOT flip active goal g2 to review.
		orch.OnBackgroundRunFinished(ctx, room.ThreadID, oldTask.ID, oldRun, "th_old", "done", "late old goal finish", "")

		gActive, err := orch.Goals.GetActiveGoal(ctx, room.ThreadID)
		if err != nil {
			t.Fatal(err)
		}
		if gActive.ID != g2.ID || gActive.Status != "executing" {
			t.Errorf("non-matching task goalID flipped active goal: id=%s status=%q, want id=%s status=executing", gActive.ID, gActive.Status, g2.ID)
		}
	})

	t.Run("keeps_executing_and_wakes_room_on_blocked_task", func(t *testing.T) {
		db, dir := openTestDB(t)
		reg := NewRegistry(func() *sql.DB { return db }, dir)
		_, _ = reg.EnsureDefaultBot(ctx, "th_main")
		des, err := reg.CreateBot(ctx, CreateBotInput{Name: "Des", Slug: "des"})
		if err != nil {
			t.Fatal(err)
		}
		dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
		if err != nil {
			t.Fatal(err)
		}
		orch := NewOrchestrator(reg)
		fastRoomTiming(t, orch)
		host := &fakeHost{db: db, msgTexts: map[string]string{}}
		orch.Attach(host)

		room, err := orch.CreateRoom(ctx, CreateRoomInput{Title: "Blocked Task Room", MemberBotIDs: []string{des.ID, dev.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: "Blocked Goal", Status: "executing"}); err != nil {
			t.Fatal(err)
		}
		t1, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Step 1", OwnerBotID: des.ID})
		if err != nil {
			t.Fatal(err)
		}
		t2, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Step 2", OwnerBotID: dev.ID})
		if err != nil {
			t.Fatal(err)
		}
		running, blocked := "running", "blocked"
		run1 := "run_step1"
		if _, err := orch.Goals.UpdateTask(ctx, t1.ID, UpdateGoalTaskInput{Status: &running, RunID: &run1}); err != nil {
			t.Fatal(err)
		}
		if _, err := orch.Goals.UpdateTask(ctx, t2.ID, UpdateGoalTaskInput{Status: &blocked}); err != nil {
			t.Fatal(err)
		}

		orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, run1, "th_1", "done", "Step 1 complete", "")

		g, err := orch.Goals.GetActiveGoal(ctx, room.ThreadID)
		if err != nil {
			t.Fatal(err)
		}
		if g.Status != "executing" {
			t.Errorf("blocked task present: got goal status=%q, want executing", g.Status)
		}
		orch.mu.Lock()
		st := orch.rooms[room.ThreadID]
		woke := st != nil && st.activeLocked()
		orch.mu.Unlock()
		if !woke {
			t.Error("expected room bots to wake when remaining task is blocked and no active tasks remain")
		}
	})
}

func TestGoalConcurrencyNoTornReviewAndNoDoubleDispatch(t *testing.T) {
	ctx := context.Background()

	t.Run("race_finish_with_add_task", func(t *testing.T) {
		db, dir := openTestDB(t)
		reg := NewRegistry(func() *sql.DB { return db }, dir)
		_, _ = reg.EnsureDefaultBot(ctx, "th_main")
		dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
		if err != nil {
			t.Fatal(err)
		}
		orch := NewOrchestrator(reg)
		fastRoomTiming(t, orch)
		host := &fakeHost{db: db, msgTexts: map[string]string{}}
		orch.Attach(host)

		room, err := orch.CreateRoom(ctx, CreateRoomInput{Title: "Race AddTask", MemberBotIDs: []string{dev.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := orch.PauseRoom(ctx, room.ThreadID, "db race only"); err != nil {
			t.Fatal(err)
		}

		for i := range 25 {
			if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: fmt.Sprintf("Iter %d", i), Status: "done"}); err != nil {
				t.Fatal(err)
			}
			goal, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: fmt.Sprintf("Goal %d", i), Status: "executing"})
			if err != nil {
				t.Fatal(err)
			}
			t1, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "T1", OwnerBotID: dev.ID})
			if err != nil {
				t.Fatal(err)
			}
			running := "running"
			rid := fmt.Sprintf("run_%d", i)
			if _, err := orch.Goals.UpdateTask(ctx, t1.ID, UpdateGoalTaskInput{Status: &running, RunID: &rid}); err != nil {
				t.Fatal(err)
			}

			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(2)
			var addErr error
			go func() {
				defer wg.Done()
				<-start
				orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, rid, "th_1", "done", "done", "")
			}()
			go func() {
				defer wg.Done()
				<-start
				if d := time.Duration(i%6) * time.Millisecond; d > 0 {
					time.Sleep(d)
				}
				_, addErr = orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "T2", OwnerBotID: dev.ID})
			}()
			close(start)
			wg.Wait()
			if addErr != nil {
				t.Fatalf("iter %d AddTask: %v", i, addErr)
			}

			g, err := orch.Goals.GetGoalByID(ctx, goal.ID)
			if err != nil {
				t.Fatal(err)
			}
			hasUnfinished := false
			for _, task := range g.Tasks {
				switch task.Status {
				case "todo", "running", "waiting_approval", "blocked":
					hasUnfinished = true
				}
			}
			if !hasUnfinished {
				t.Fatalf("iter %d: expected newly added task to remain unfinished, tasks=%+v", i, g.Tasks)
			}
			if g.Status == "review" {
				t.Fatalf("iter %d: torn state! unfinished task exists while goal status=review (tasks=%+v)", i, g.Tasks)
			}
		}
	})

	t.Run("race_finish_with_update_task_running", func(t *testing.T) {
		db, dir := openTestDB(t)
		reg := NewRegistry(func() *sql.DB { return db }, dir)
		_, _ = reg.EnsureDefaultBot(ctx, "th_main")
		dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
		if err != nil {
			t.Fatal(err)
		}
		orch := NewOrchestrator(reg)
		fastRoomTiming(t, orch)
		host := &fakeHost{db: db, msgTexts: map[string]string{}}
		orch.Attach(host)

		room, err := orch.CreateRoom(ctx, CreateRoomInput{Title: "Race UpdateTask", MemberBotIDs: []string{dev.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := orch.PauseRoom(ctx, room.ThreadID, "db race only"); err != nil {
			t.Fatal(err)
		}

		for i := range 25 {
			if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: fmt.Sprintf("Done %d", i), Status: "done"}); err != nil {
				t.Fatal(err)
			}
			goal, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: fmt.Sprintf("Goal %d", i), Status: "executing"})
			if err != nil {
				t.Fatal(err)
			}
			t1, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "T1", OwnerBotID: dev.ID})
			if err != nil {
				t.Fatal(err)
			}
			t2, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "T2", OwnerBotID: dev.ID})
			if err != nil {
				t.Fatal(err)
			}
			running, done := "running", "done"
			rid := fmt.Sprintf("run_u_%d", i)
			if _, err := orch.Goals.UpdateTask(ctx, t1.ID, UpdateGoalTaskInput{Status: &running, RunID: &rid}); err != nil {
				t.Fatal(err)
			}
			if _, err := orch.Goals.UpdateTask(ctx, t2.ID, UpdateGoalTaskInput{Status: &done}); err != nil {
				t.Fatal(err)
			}

			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(2)
			var updErr error
			go func() {
				defer wg.Done()
				<-start
				orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, rid, "th_1", "done", "done", "")
			}()
			go func() {
				defer wg.Done()
				<-start
				st := "running"
				_, updErr = orch.Goals.UpdateTask(ctx, t2.ID, UpdateGoalTaskInput{Status: &st})
			}()
			close(start)
			wg.Wait()
			if updErr != nil {
				t.Fatalf("iter %d UpdateTask: %v", i, updErr)
			}

			g, err := orch.Goals.GetGoalByID(ctx, goal.ID)
			if err != nil {
				t.Fatal(err)
			}
			if g.Status == "review" {
				t.Fatalf("iter %d: torn state! task t2 is running while goal status=review (tasks=%+v)", i, g.Tasks)
			}
		}
	})

	t.Run("race_dispatch_ready_no_double_dispatch", func(t *testing.T) {
		db, dir := openTestDB(t)
		reg := NewRegistry(func() *sql.DB { return db }, dir)
		_, _ = reg.EnsureDefaultBot(ctx, "th_main")
		dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
		if err != nil {
			t.Fatal(err)
		}
		orch := NewOrchestrator(reg)
		fastRoomTiming(t, orch)
		host := &fakeHost{db: db, msgTexts: map[string]string{}}
		orch.Attach(host)

		room, err := orch.CreateRoom(ctx, CreateRoomInput{Title: "Race Dispatch", MemberBotIDs: []string{dev.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: "Parallel Ready", Status: "executing"}); err != nil {
			t.Fatal(err)
		}
		var taskIDs []string
		for i := range 4 {
			tk, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: fmt.Sprintf("Ready %d", i), OwnerBotID: dev.ID})
			if err != nil {
				t.Fatal(err)
			}
			taskIDs = append(taskIDs, tk.ID)
		}

		const workers = 8
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				<-start
				orch.DispatchReadyGoalTasks(ctx, room.ThreadID)
			}()
		}
		close(start)
		wg.Wait()

		host.mu.Lock()
		dispatched := append([]DispatchGoalTaskInput(nil), host.dispatched...)
		host.mu.Unlock()

		counts := map[string]int{}
		for _, d := range dispatched {
			counts[d.GoalTaskID]++
		}
		if len(dispatched) != len(taskIDs) {
			t.Fatalf("expected exactly %d total dispatches, got %d (counts=%v)", len(taskIDs), len(dispatched), counts)
		}
		for _, id := range taskIDs {
			if counts[id] != 1 {
				t.Errorf("task %s dispatched %d times, want 1", id, counts[id])
			}
		}
	})
}

func TestTryMarkGoalReviewAndClaimTaskForDispatch(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	_, _ = reg.EnsureDefaultBot(ctx, "th_main")
	dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
	if err != nil {
		t.Fatal(err)
	}

	gb := NewGoalBoard(reg)
	var emits []string
	gb.SetOnChange(func(roomThreadID string) {
		emits = append(emits, roomThreadID)
	})
	roomID := "room_atomic_goal"
	_, _ = db.Exec(`INSERT INTO chat_threads (id, title, created_at, updated_at) VALUES (?, 'Atomic Room', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, roomID)
	_, _ = db.Exec(`INSERT INTO bot_rooms (thread_id, title, mode, created_at, updated_at) VALUES (?, 'Atomic Room', 'group', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, roomID)

	// Canonical unfinished status predicate.
	for _, st := range []string{"todo", "running", "waiting_approval", "blocked"} {
		if !isUnfinishedGoalTaskStatus(st) {
			t.Errorf("isUnfinishedGoalTaskStatus(%q) = false, want true", st)
		}
	}
	for _, st := range []string{"done", "review", "failed", ""} {
		if isUnfinishedGoalTaskStatus(st) {
			t.Errorf("isUnfinishedGoalTaskStatus(%q) = true, want false", st)
		}
	}

	goal, err := gb.UpsertGoal(ctx, roomID, UpsertGoalInput{Title: "Atomic Goal", Status: "executing"})
	if err != nil {
		t.Fatal(err)
	}

	// Empty goalID or goal with 0 tasks refuses to flip and does not emit.
	emits = nil
	if flipped, err := gb.TryMarkGoalReview(ctx, roomID, ""); err != nil || flipped {
		t.Fatalf("TryMarkGoalReview(empty) = %v, %v", flipped, err)
	}
	if flipped, err := gb.TryMarkGoalReview(ctx, roomID, goal.ID); err != nil || flipped {
		t.Fatalf("TryMarkGoalReview(0 tasks) = %v, %v", flipped, err)
	}
	if len(emits) != 0 {
		t.Fatalf("expected 0 emits on no-op TryMarkGoalReview, got %d", len(emits))
	}

	t1, err := gb.AddTask(ctx, roomID, AddGoalTaskInput{Title: "T1", OwnerBotID: dev.ID})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := gb.AddTask(ctx, roomID, AddGoalTaskInput{Title: "T2", OwnerBotID: dev.ID})
	if err != nil {
		t.Fatal(err)
	}
	t3, err := gb.AddTask(ctx, roomID, AddGoalTaskInput{Title: "T3", OwnerBotID: dev.ID})
	if err != nil {
		t.Fatal(err)
	}
	done, rev, fail := "done", "review", "failed"
	if _, err := gb.UpdateTask(ctx, t1.ID, UpdateGoalTaskInput{Status: &done}); err != nil {
		t.Fatal(err)
	}
	if _, err := gb.UpdateTask(ctx, t2.ID, UpdateGoalTaskInput{Status: &rev}); err != nil {
		t.Fatal(err)
	}

	// Any unfinished task status blocks TryMarkGoalReview without emitting.
	for _, unfinished := range []string{"todo", "running", "waiting_approval", "blocked"} {
		st := unfinished
		if _, err := gb.UpdateTask(ctx, t3.ID, UpdateGoalTaskInput{Status: &st}); err != nil {
			t.Fatal(err)
		}
		emits = nil
		flipped, err := gb.TryMarkGoalReview(ctx, roomID, goal.ID)
		if err != nil {
			t.Fatalf("TryMarkGoalReview(%s): %v", unfinished, err)
		}
		if flipped {
			t.Errorf("TryMarkGoalReview flipped while t3=%q", unfinished)
		}
		if len(emits) != 0 {
			t.Errorf("TryMarkGoalReview emitted on refused flip (t3=%q)", unfinished)
		}
		g, _ := gb.GetGoalByID(ctx, goal.ID)
		if g.Status != "executing" {
			t.Errorf("goal status=%q while t3=%q, want executing", g.Status, unfinished)
		}
	}

	// Once all tasks are in {done, review, failed}, TryMarkGoalReview flips and emits once.
	if _, err := gb.UpdateTask(ctx, t3.ID, UpdateGoalTaskInput{Status: &fail}); err != nil {
		t.Fatal(err)
	}
	emits = nil
	flipped, err := gb.TryMarkGoalReview(ctx, roomID, goal.ID)
	if err != nil || !flipped {
		t.Fatalf("TryMarkGoalReview(all finished) = %v, %v, want true, nil", flipped, err)
	}
	if len(emits) != 1 || emits[0] != roomID {
		t.Errorf("expected 1 emit for %s, got %v", roomID, emits)
	}
	if g, _ := gb.GetGoalByID(ctx, goal.ID); g.Status != "review" {
		t.Errorf("goal status=%q, want review", g.Status)
	}

	// Repeating TryMarkGoalReview when already in review (or non-executing) is a no-op with no emit.
	emits = nil
	if flipped, err := gb.TryMarkGoalReview(ctx, roomID, goal.ID); err != nil || flipped {
		t.Fatalf("second TryMarkGoalReview = %v, %v, want false, nil", flipped, err)
	}
	if len(emits) != 0 {
		t.Errorf("expected 0 emits on second TryMarkGoalReview, got %d", len(emits))
	}

	// ClaimTaskForDispatch atomically claims todo -> running once, clears stale run refs, and emits iff claimed.
	todo := "todo"
	oldRun, oldTh := "run_prev", "th_prev"
	if _, err := gb.UpdateTask(ctx, t3.ID, UpdateGoalTaskInput{Status: &todo, RunID: &oldRun, RunThreadID: &oldTh}); err != nil {
		t.Fatal(err)
	}
	emits = nil
	if ok, err := gb.ClaimTaskForDispatch(ctx, roomID, "wrong_goal", t3.ID); err != nil || ok {
		t.Fatalf("ClaimTaskForDispatch(wrong goal) = %v, %v", ok, err)
	}
	if len(emits) != 0 {
		t.Fatalf("expected 0 emits on wrong goal claim, got %d", len(emits))
	}
	if ok, err := gb.ClaimTaskForDispatch(ctx, roomID, goal.ID, t3.ID); err != nil || !ok {
		t.Fatalf("ClaimTaskForDispatch(first) = %v, %v, want true, nil", ok, err)
	}
	if len(emits) != 1 {
		t.Errorf("expected 1 emit on successful claim, got %d", len(emits))
	}
	claimedTask, _ := gb.GetTaskByID(ctx, t3.ID)
	if claimedTask.Status != "running" || claimedTask.RunID != nil || claimedTask.RunThreadID != nil {
		t.Errorf("claimed task = %+v, want status=running and cleared run refs", claimedTask)
	}
	emits = nil
	if ok, err := gb.ClaimTaskForDispatch(ctx, roomID, goal.ID, t3.ID); err != nil || ok {
		t.Fatalf("ClaimTaskForDispatch(second) = %v, %v, want false, nil", ok, err)
	}
	if len(emits) != 0 {
		t.Errorf("expected 0 emits on duplicate claim, got %d", len(emits))
	}

	// ClaimTaskForDispatch refuses to claim a todo task unless parent goal is executing.
	if _, err := gb.UpdateTask(ctx, t3.ID, UpdateGoalTaskInput{Status: &todo}); err != nil {
		t.Fatal(err)
	}
	for _, nonExec := range []string{"cancelled", "done", "planning", "awaiting_plan_ok", "review"} {
		if _, err := gb.SetGoalStatus(ctx, roomID, nonExec); err != nil {
			t.Fatalf("SetGoalStatus(%s): %v", nonExec, err)
		}
		emits = nil
		ok, err := gb.ClaimTaskForDispatch(ctx, roomID, goal.ID, t3.ID)
		if err != nil {
			t.Fatalf("ClaimTaskForDispatch(%s): %v", nonExec, err)
		}
		if ok {
			t.Errorf("ClaimTaskForDispatch claimed task while goal status=%q, want false", nonExec)
		}
		if len(emits) != 0 {
			t.Errorf("expected 0 emits when goal status=%q, got %d", nonExec, len(emits))
		}
		tk, _ := gb.GetTaskByID(ctx, t3.ID)
		if tk == nil || tk.Status != "todo" {
			t.Errorf("task status mutated when goal=%q: got %+v, want todo", nonExec, tk)
		}
	}
	if _, err := gb.SetGoalStatus(ctx, roomID, "executing"); err != nil {
		t.Fatal(err)
	}
	if ok, err := gb.ClaimTaskForDispatch(ctx, roomID, goal.ID, t3.ID); err != nil || !ok {
		t.Fatalf("ClaimTaskForDispatch(back to executing) = %v, %v, want true, nil", ok, err)
	}
}

func TestGoalTaskAtomicRunLifecycleAndOverrides(t *testing.T) {
	ctx := context.Background()

	t.Run("fast_failing_run_set_task_run_info_no_torn_review", func(t *testing.T) {
		db, dir := openTestDB(t)
		reg := NewRegistry(func() *sql.DB { return db }, dir)
		_, _ = reg.EnsureDefaultBot(ctx, "th_main")
		dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
		if err != nil {
			t.Fatal(err)
		}
		orch := NewOrchestrator(reg)
		fastRoomTiming(t, orch)
		host := &fakeHost{db: db, msgTexts: map[string]string{}}
		orch.Attach(host)

		room, err := orch.CreateRoom(ctx, CreateRoomInput{Title: "Fast Fail Room", MemberBotIDs: []string{dev.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := orch.PauseRoom(ctx, room.ThreadID, "db state check"); err != nil {
			t.Fatal(err)
		}
		if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: "Fast Fail Goal"}); err != nil {
			t.Fatal(err)
		}
		task, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Flaky Task", OwnerBotID: dev.ID})
		if err != nil {
			t.Fatal(err)
		}

		// Simulate a background run failing and reporting completion BEFORE DispatchTask returns.
		host.dispatchFn = func(dctx context.Context, in DispatchGoalTaskInput) (*DispatchedRunInfo, error) {
			orch.OnBackgroundRunFinished(context.WithoutCancel(dctx), room.ThreadID, in.GoalTaskID, "run_fast", "th_fast", "failed", "", "fast fail boom")
			return &DispatchedRunInfo{ID: "run_fast", ThreadID: "th_fast", Status: "running"}, nil
		}

		goal, dispatched, err := orch.ApproveAndStartGoal(ctx, room.ThreadID)
		if err != nil {
			t.Fatalf("ApproveAndStartGoal: %v", err)
		}
		if len(dispatched) != 1 {
			t.Fatalf("expected 1 dispatched run, got %d", len(dispatched))
		}
		if goal == nil || goal.Status != "review" {
			t.Fatalf("expected goal status=review, got %+v", goal)
		}
		gotTask, err := orch.Goals.GetTaskByID(ctx, task.ID)
		if err != nil || gotTask == nil {
			t.Fatalf("GetTaskByID: %v", err)
		}
		if gotTask.Status != "failed" {
			t.Fatalf("SetTaskRunInfo overwrote failed task status to %q (torn review state)", gotTask.Status)
		}
		if gotTask.ResultSummary == nil || *gotTask.ResultSummary != "fast fail boom" {
			t.Errorf("resultSummary = %v, want fast fail boom", gotTask.ResultSummary)
		}
		if gotTask.RunID == nil || *gotTask.RunID != "run_fast" {
			t.Errorf("runID = %v, want run_fast", gotTask.RunID)
		}

		// Direct SetTaskRunInfo guard checks: succeeds once on running+empty run_id,
		// no-op on already-attached run_id or finished status.
		var emits int
		orch.Goals.SetOnChange(func(string) { emits++ })
		t2, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Direct RunInfo", OwnerBotID: dev.ID})
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := orch.Goals.ClaimTaskForDispatch(ctx, room.ThreadID, goal.ID, t2.ID); err != nil || !ok {
			t.Fatalf("ClaimTaskForDispatch: %v, %v", ok, err)
		}
		emits = 0
		if ok, err := orch.Goals.SetTaskRunInfo(ctx, room.ThreadID, t2.ID, "run_1", "th_1"); err != nil || !ok {
			t.Fatalf("SetTaskRunInfo(first) = %v, %v, want true, nil", ok, err)
		}
		if emits != 1 {
			t.Errorf("expected 1 emit on first SetTaskRunInfo, got %d", emits)
		}
		emits = 0
		if ok, err := orch.Goals.SetTaskRunInfo(ctx, room.ThreadID, t2.ID, "run_2", "th_2"); err != nil || ok {
			t.Fatalf("SetTaskRunInfo(second) = %v, %v, want false, nil", ok, err)
		}
		if emits != 0 {
			t.Errorf("expected 0 emits on duplicate SetTaskRunInfo, got %d", emits)
		}
		gotT2, _ := orch.Goals.GetTaskByID(ctx, t2.ID)
		if gotT2.RunID == nil || *gotT2.RunID != "run_1" {
			t.Errorf("second SetTaskRunInfo mutated runID to %v, want run_1", gotT2.RunID)
		}
		emits = 0
		if ok, err := orch.Goals.SetTaskRunInfo(ctx, room.ThreadID, task.ID, "run_late", "th_late"); err != nil || ok {
			t.Fatalf("SetTaskRunInfo(failed task) = %v, %v, want false, nil", ok, err)
		}
		if emits != 0 {
			t.Errorf("expected 0 emits on SetTaskRunInfo for failed task, got %d", emits)
		}
	})

	t.Run("concurrent_metadata_update_vs_claim_and_complete", func(t *testing.T) {
		db, dir := openTestDB(t)
		reg := NewRegistry(func() *sql.DB { return db }, dir)
		_, _ = reg.EnsureDefaultBot(ctx, "th_main")
		dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
		if err != nil {
			t.Fatal(err)
		}
		orch := NewOrchestrator(reg)
		fastRoomTiming(t, orch)
		host := &fakeHost{db: db, msgTexts: map[string]string{}}
		orch.Attach(host)

		room, err := orch.CreateRoom(ctx, CreateRoomInput{Title: "Metadata Race Room", MemberBotIDs: []string{dev.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := orch.PauseRoom(ctx, room.ThreadID, "db race only"); err != nil {
			t.Fatal(err)
		}

		// Race UpdateTask(AddArtifact) against DispatchReadyGoalTasks/ClaimTaskForDispatch:
		// status must never revert to todo and task must never double-dispatch.
		for i := range 25 {
			if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: fmt.Sprintf("DoneC %d", i), Status: "done"}); err != nil {
				t.Fatal(err)
			}
			if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: fmt.Sprintf("ClaimRace %d", i), Status: "executing"}); err != nil {
				t.Fatal(err)
			}
			tk, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "ClaimTask", OwnerBotID: dev.ID})
			if err != nil {
				t.Fatal(err)
			}
			host.mu.Lock()
			host.dispatched = nil
			host.mu.Unlock()

			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(2)
			var updErr error
			go func() {
				defer wg.Done()
				<-start
				_, updErr = orch.Goals.UpdateTask(ctx, tk.ID, UpdateGoalTaskInput{
					AddArtifact: &BotGoalArtifact{Label: "Spec", URI: fmt.Sprintf("https://example.com/spec-%d", i)},
				})
			}()
			go func() {
				defer wg.Done()
				<-start
				orch.DispatchReadyGoalTasks(ctx, room.ThreadID)
			}()
			close(start)
			wg.Wait()
			if updErr != nil {
				t.Fatalf("iter %d UpdateTask: %v", i, updErr)
			}

			// A second dispatch pass must NOT re-dispatch the task.
			orch.DispatchReadyGoalTasks(ctx, room.ThreadID)

			host.mu.Lock()
			dispatchCount := len(host.dispatched)
			host.mu.Unlock()
			if dispatchCount != 1 {
				t.Fatalf("iter %d: task dispatched %d times, want 1", i, dispatchCount)
			}
			got, err := orch.Goals.GetTaskByID(ctx, tk.ID)
			if err != nil || got == nil {
				t.Fatalf("iter %d GetTaskByID: %v", i, err)
			}
			if got.Status != "running" {
				t.Fatalf("iter %d: status=%q after metadata race with claim, want running", i, got.Status)
			}
			if len(got.Artifacts) != 1 {
				t.Fatalf("iter %d: artifacts=%+v, want 1 preserved artifact", i, got.Artifacts)
			}
		}

		// Race UpdateTask(AddArtifact) against OnBackgroundRunFinished/CompleteTaskRun:
		// status must never revert to running and goal must reach review cleanly.
		for i := range 25 {
			if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: fmt.Sprintf("DoneF %d", i), Status: "done"}); err != nil {
				t.Fatal(err)
			}
			goal, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: fmt.Sprintf("CompleteRace %d", i), Status: "executing"})
			if err != nil {
				t.Fatal(err)
			}
			tk, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "FinishTask", OwnerBotID: dev.ID})
			if err != nil {
				t.Fatal(err)
			}
			rid := fmt.Sprintf("run_meta_%d", i)
			running := "running"
			if _, err := orch.Goals.UpdateTask(ctx, tk.ID, UpdateGoalTaskInput{Status: &running, RunID: &rid}); err != nil {
				t.Fatal(err)
			}

			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(2)
			var updErr error
			go func() {
				defer wg.Done()
				<-start
				_, updErr = orch.Goals.UpdateTask(ctx, tk.ID, UpdateGoalTaskInput{
					AddArtifact: &BotGoalArtifact{Label: "Log", URI: fmt.Sprintf("https://example.com/log-%d", i)},
				})
			}()
			go func() {
				defer wg.Done()
				<-start
				orch.OnBackgroundRunFinished(ctx, room.ThreadID, tk.ID, rid, "th_1", "done", "all good", "")
			}()
			close(start)
			wg.Wait()
			if updErr != nil {
				t.Fatalf("iter %d UpdateTask: %v", i, updErr)
			}

			got, err := orch.Goals.GetTaskByID(ctx, tk.ID)
			if err != nil || got == nil {
				t.Fatalf("iter %d GetTaskByID: %v", i, err)
			}
			if got.Status != "done" {
				t.Fatalf("iter %d: status=%q after metadata race with CompleteTaskRun, want done", i, got.Status)
			}
			if len(got.Artifacts) != 1 {
				t.Fatalf("iter %d: artifacts=%+v, want 1 preserved artifact", i, got.Artifacts)
			}
			g, err := orch.Goals.GetGoalByID(ctx, goal.ID)
			if err != nil || g == nil {
				t.Fatalf("iter %d GetGoalByID: %v", i, err)
			}
			if g.Status != "review" {
				t.Fatalf("iter %d: goal status=%q, want review", i, g.Status)
			}
		}

		// Verify single-connection SQLite pool (SetMaxOpenConns(1)) never deadlocks.
		db1, dir1 := openTestDB(t)
		db1.SetMaxOpenConns(1)
		reg1 := NewRegistry(func() *sql.DB { return db1 }, dir1)
		_, _ = reg1.EnsureDefaultBot(ctx, "th_main")
		botA, err := reg1.CreateBot(ctx, CreateBotInput{Name: "BotA", Slug: "bota"})
		if err != nil {
			t.Fatal(err)
		}
		botB, err := reg1.CreateBot(ctx, CreateBotInput{Name: "BotB", Slug: "botb"})
		if err != nil {
			t.Fatal(err)
		}
		gb1 := NewGoalBoard(reg1)
		room1 := "room_single_conn"
		_, _ = db1.Exec(`INSERT INTO chat_threads (id, title, created_at, updated_at) VALUES (?, 'SingleConn', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, room1)
		_, _ = db1.Exec(`INSERT INTO bot_rooms (thread_id, title, mode, created_at, updated_at) VALUES (?, 'SingleConn', 'group', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, room1)
		g1, err := gb1.UpsertGoal(ctx, room1, UpsertGoalInput{Title: "SingleConn Goal", Status: "executing"})
		if err != nil {
			t.Fatal(err)
		}
		tA, err := gb1.AddTask(ctx, room1, AddGoalTaskInput{Title: "Task A", OwnerBotID: botA.ID})
		if err != nil {
			t.Fatal(err)
		}
		tB, err := gb1.AddTask(ctx, room1, AddGoalTaskInput{Title: "Task B", OwnerBotID: botA.ID})
		if err != nil {
			t.Fatal(err)
		}
		tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		newOwner := botB.ID
		updatedB, err := gb1.UpdateTask(tctx, tB.ID, UpdateGoalTaskInput{
			OwnerBotID:   &newOwner,
			HasDependsOn: true,
			DependsOn:    []string{tA.ID},
			AddArtifact:  &BotGoalArtifact{Label: "A", URI: "https://example.com/a"},
		})
		if err != nil {
			t.Fatalf("UpdateTask under SetMaxOpenConns(1): %v", err)
		}
		if updatedB.OwnerBotID != botB.ID || len(updatedB.DependsOn) != 1 || updatedB.DependsOn[0] != tA.ID {
			t.Fatalf("unexpected UpdateTask result under SetMaxOpenConns(1): %+v", updatedB)
		}
		if ok, err := gb1.ClaimTaskForDispatch(tctx, room1, g1.ID, tA.ID); err != nil || !ok {
			t.Fatalf("ClaimTaskForDispatch under SetMaxOpenConns(1): %v, %v", ok, err)
		}
		if ok, err := gb1.SetTaskRunInfo(tctx, room1, tA.ID, "run_sc", "th_sc"); err != nil || !ok {
			t.Fatalf("SetTaskRunInfo under SetMaxOpenConns(1): %v, %v", ok, err)
		}
		if doneA, ok, err := gb1.CompleteTaskRun(tctx, room1, tA.ID, "run_sc", "th_sc", "done", "ok"); err != nil || !ok || doneA == nil || doneA.Status != "done" {
			t.Fatalf("CompleteTaskRun under SetMaxOpenConns(1): %+v, %v, %v", doneA, ok, err)
		}
	})

	t.Run("manual_status_override_and_empty_run_id_not_clobbered", func(t *testing.T) {
		for _, override := range []string{"done", "blocked", "todo"} {
			t.Run("override_"+override, func(t *testing.T) {
				db, dir := openTestDB(t)
				reg := NewRegistry(func() *sql.DB { return db }, dir)
				_, _ = reg.EnsureDefaultBot(ctx, "th_main")
				dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
				if err != nil {
					t.Fatal(err)
				}
				orch := NewOrchestrator(reg)
				fastRoomTiming(t, orch)
				host := &fakeHost{db: db, msgTexts: map[string]string{}}
				orch.Attach(host)

				room, err := orch.CreateRoom(ctx, CreateRoomInput{Title: "Override " + override, MemberBotIDs: []string{dev.ID}})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: "Override Goal", Status: "executing"}); err != nil {
					t.Fatal(err)
				}
				t1, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Parent", OwnerBotID: dev.ID})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Child", OwnerBotID: dev.ID, DependsOn: []string{t1.ID}}); err != nil {
					t.Fatal(err)
				}
				running := "running"
				origRun := "run_orig"
				if _, err := orch.Goals.UpdateTask(ctx, t1.ID, UpdateGoalTaskInput{Status: &running, RunID: &origRun}); err != nil {
					t.Fatal(err)
				}

				st := override
				manualSum := "manual override " + override
				if _, err := orch.Goals.UpdateTask(ctx, t1.ID, UpdateGoalTaskInput{Status: &st, ResultSummary: &manualSum}); err != nil {
					t.Fatal(err)
				}
				host.mu.Lock()
				host.posted = nil
				host.dispatched = nil
				host.mu.Unlock()

				orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, origRun, "th_orig", "failed", "", "late old run error")

				got, err := orch.Goals.GetTaskByID(ctx, t1.ID)
				if err != nil || got == nil {
					t.Fatal(err)
				}
				if got.Status != override {
					t.Errorf("manual override %q clobbered to %q", override, got.Status)
				}
				if got.ResultSummary == nil || *got.ResultSummary != manualSum {
					t.Errorf("manual resultSummary clobbered to %v, want %q", got.ResultSummary, manualSum)
				}
				host.mu.Lock()
				postedN := len(host.posted)
				dispN := len(host.dispatched)
				host.mu.Unlock()
				if postedN != 0 {
					t.Errorf("expected 0 posted reports on overridden task, got %d", postedN)
				}
				if dispN != 0 {
					t.Errorf("expected 0 downstream dispatches on overridden task, got %d", dispN)
				}
				g, _ := orch.Goals.GetActiveGoal(ctx, room.ThreadID)
				if g == nil || g.Status != "executing" {
					t.Errorf("goal status=%+v, want executing", g)
				}
			})
		}

		// Empty runID must NOT bypass run_id guard when task already has a run_id attached,
		// and duplicate completion of the matching runID must be ignored.
		db, dir := openTestDB(t)
		reg := NewRegistry(func() *sql.DB { return db }, dir)
		_, _ = reg.EnsureDefaultBot(ctx, "th_main")
		dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
		if err != nil {
			t.Fatal(err)
		}
		orch := NewOrchestrator(reg)
		fastRoomTiming(t, orch)
		host := &fakeHost{db: db, msgTexts: map[string]string{}}
		orch.Attach(host)

		room, err := orch.CreateRoom(ctx, CreateRoomInput{Title: "Empty RunID Guard", MemberBotIDs: []string{dev.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: "Guard Goal", Status: "executing"}); err != nil {
			t.Fatal(err)
		}
		t1, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Work", OwnerBotID: dev.ID})
		if err != nil {
			t.Fatal(err)
		}
		running := "running"
		activeRun := "run_active"
		if _, err := orch.Goals.UpdateTask(ctx, t1.ID, UpdateGoalTaskInput{Status: &running, RunID: &activeRun}); err != nil {
			t.Fatal(err)
		}

		orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, "", "th_empty", "done", "empty runID spoof", "")

		got, _ := orch.Goals.GetTaskByID(ctx, t1.ID)
		if got.Status != "running" || got.RunID == nil || *got.RunID != activeRun {
			t.Fatalf("empty runID bypassed guard: status=%q runID=%v, want running/%s", got.Status, got.RunID, activeRun)
		}
		host.mu.Lock()
		if len(host.posted) != 0 {
			t.Fatalf("empty runID posted %d report(s), want 0", len(host.posted))
		}
		host.mu.Unlock()
		if g, _ := orch.Goals.GetActiveGoal(ctx, room.ThreadID); g.Status != "executing" {
			t.Fatalf("empty runID flipped goal to %q, want executing", g.Status)
		}

		// Matching runID succeeds once; duplicate completion is ignored.
		orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, activeRun, "th_active", "done", "first result", "")
		orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, activeRun, "th_active", "failed", "", "duplicate late error")
		got, _ = orch.Goals.GetTaskByID(ctx, t1.ID)
		if got.Status != "done" || got.ResultSummary == nil || *got.ResultSummary != "first result" {
			t.Fatalf("duplicate completion clobbered task: status=%q summary=%v", got.Status, got.ResultSummary)
		}
		host.mu.Lock()
		if len(host.posted) != 1 {
			t.Errorf("expected exactly 1 posted report across duplicate completion, got %d", len(host.posted))
		}
		host.mu.Unlock()
	})

	t.Run("dispatch_canceled_ctx_and_nil_info_rollback", func(t *testing.T) {
		db, dir := openTestDB(t)
		reg := NewRegistry(func() *sql.DB { return db }, dir)
		_, _ = reg.EnsureDefaultBot(ctx, "th_main")
		dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
		if err != nil {
			t.Fatal(err)
		}
		orch := NewOrchestrator(reg)
		fastRoomTiming(t, orch)
		host := &fakeHost{db: db, msgTexts: map[string]string{}}
		orch.Attach(host)

		room, err := orch.CreateRoom(ctx, CreateRoomInput{Title: "Dispatch Rollback Room", MemberBotIDs: []string{dev.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: "Rollback Goal", Status: "executing"}); err != nil {
			t.Fatal(err)
		}

		// 1. Caller ctx cancels during DispatchTask failure -> task cleanly rolls back to failed.
		tCancelErr, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Cancel Fail", OwnerBotID: dev.ID})
		if err != nil {
			t.Fatal(err)
		}
		reqCtx1, cancel1 := context.WithCancel(ctx)
		host.dispatchFn = func(_ context.Context, _ DispatchGoalTaskInput) (*DispatchedRunInfo, error) {
			cancel1()
			return nil, reqCtx1.Err()
		}
		started := orch.DispatchReadyGoalTasks(reqCtx1, room.ThreadID)
		if len(started) != 0 {
			t.Fatalf("expected 0 started runs on canceled error, got %d", len(started))
		}
		got1, err := orch.Goals.GetTaskByID(ctx, tCancelErr.ID)
		if err != nil || got1 == nil {
			t.Fatal(err)
		}
		if got1.Status != "failed" {
			t.Fatalf("canceled dispatch left task in status=%q, want failed", got1.Status)
		}
		if got1.ResultSummary == nil || !strings.Contains(*got1.ResultSummary, "context canceled") {
			t.Errorf("canceled dispatch summary=%v, want context canceled", got1.ResultSummary)
		}

		// 2. Caller ctx cancels after DispatchTask succeeds -> SetTaskRunInfo still persists run IDs.
		tCancelOK, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Cancel After Start", OwnerBotID: dev.ID})
		if err != nil {
			t.Fatal(err)
		}
		reqCtx2, cancel2 := context.WithCancel(ctx)
		host.dispatchFn = func(_ context.Context, _ DispatchGoalTaskInput) (*DispatchedRunInfo, error) {
			cancel2()
			return &DispatchedRunInfo{ID: "run_after_cancel", ThreadID: "th_after_cancel", Status: "running"}, nil
		}
		started = orch.DispatchReadyGoalTasks(reqCtx2, room.ThreadID)
		if len(started) != 1 {
			t.Fatalf("expected 1 started run on cancel-after-start, got %d", len(started))
		}
		got2, err := orch.Goals.GetTaskByID(ctx, tCancelOK.ID)
		if err != nil || got2 == nil {
			t.Fatal(err)
		}
		if got2.Status != "running" || got2.RunID == nil || *got2.RunID != "run_after_cancel" || got2.RunThreadID == nil || *got2.RunThreadID != "th_after_cancel" {
			t.Fatalf("cancel-after-start failed to persist run info: %+v", got2)
		}

		// 3. DispatchTask returns (nil, nil) -> task cleanly rolls back to failed instead of wedging in running.
		tNilInfo, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Nil Info", OwnerBotID: dev.ID})
		if err != nil {
			t.Fatal(err)
		}
		host.dispatchFn = func(_ context.Context, _ DispatchGoalTaskInput) (*DispatchedRunInfo, error) {
			return nil, nil
		}
		started = orch.DispatchReadyGoalTasks(ctx, room.ThreadID)
		if len(started) != 0 {
			t.Fatalf("expected 0 started runs on (nil, nil), got %d", len(started))
		}
		got3, err := orch.Goals.GetTaskByID(ctx, tNilInfo.ID)
		if err != nil || got3 == nil {
			t.Fatal(err)
		}
		if got3.Status != "failed" || got3.ResultSummary == nil || *got3.ResultSummary == "" {
			t.Fatalf("(nil, nil) dispatch left task wedged: %+v", got3)
		}
	})

	t.Run("put_task_route_safe_when_task_deleted_mid_dispatch", func(t *testing.T) {
		db, dir := openTestDB(t)
		reg := NewRegistry(func() *sql.DB { return db }, dir)
		_, _ = reg.EnsureDefaultBot(ctx, "th_main")
		dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
		if err != nil {
			t.Fatal(err)
		}
		orch := NewOrchestrator(reg)
		fastRoomTiming(t, orch)
		host := &fakeHost{db: db, msgTexts: map[string]string{}}
		orch.Attach(host)

		r := router.New("")
		Register(r, RoutesDeps{Orchestrator: orch})
		doReq := func(method, path string, body any) *httptest.ResponseRecorder {
			var buf bytes.Buffer
			var raw []byte
			if body != nil {
				_ = json.NewEncoder(&buf).Encode(body)
				raw = buf.Bytes()
			}
			req := httptest.NewRequest(method, path, bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			rt := r.Lookup(req)
			if rt == nil {
				t.Fatalf("route not found: %s %s", method, path)
			}
			if err := rt.Handler(rec, req, raw, false); err != nil {
				t.Fatalf("handler error on %s %s: %v", method, path, err)
			}
			return rec
		}

		room, err := orch.CreateRoom(ctx, CreateRoomInput{Title: "Route Nil Guard", MemberBotIDs: []string{dev.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: "Route Goal", Status: "executing"}); err != nil {
			t.Fatal(err)
		}
		t1, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "T1", OwnerBotID: dev.ID})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "T2", OwnerBotID: dev.ID, DependsOn: []string{t1.ID}}); err != nil {
			t.Fatal(err)
		}

		// Delete t1 while downstream t2 is dispatched so GetTaskByID(taskID) returns nil on re-read.
		host.dispatchFn = func(dctx context.Context, in DispatchGoalTaskInput) (*DispatchedRunInfo, error) {
			_, _ = orch.Goals.DeleteTask(context.WithoutCancel(dctx), t1.ID)
			return &DispatchedRunInfo{ID: "run_" + in.GoalTaskID, ThreadID: "th_" + in.GoalTaskID, Status: "running"}, nil
		}

		rec := doReq("PUT", "/api/rooms/"+room.ThreadID+"/goal/tasks/"+t1.ID, map[string]any{"status": "done"})
		if rec.Code != 200 {
			t.Fatalf("PUT /goal/tasks/:id status=done: %d %s", rec.Code, rec.Body.String())
		}
		var out BotGoalTask
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal PUT response: %v", err)
		}
		if out.ID != t1.ID || out.Status != "done" {
			t.Errorf("unexpected PUT response: %+v", out)
		}

		// Nonexistent task returns 404 cleanly without panic.
		rec404 := doReq("PUT", "/api/rooms/"+room.ThreadID+"/goal/tasks/gtask_missing", map[string]any{"status": "done"})
		if rec404.Code != 404 {
			t.Errorf("PUT nonexistent task: got %d, want 404", rec404.Code)
		}
	})
}
