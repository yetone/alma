package board

// A coding agent follows the original Chat/Autopilot path. For every other
// card the service owns a reference to work in another native service. It
// never runs the work itself, or falls back to a coding agent.
import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Executor is a local, resolved target. Names are for display only.
type Executor struct {
	Kind string `json:"kind"` // bot, room, squad
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Execution is an immutable snapshot of one attempt. The native ids, not a
// title or "latest run", identify that attempt across a restart.
type Execution struct {
	Kind         string `json:"kind"`
	ID           string `json:"id"`
	Name         string `json:"name,omitempty"`
	Status       string `json:"status"` // starting, todo, running, waiting, review, failed
	RunID        string `json:"runId,omitempty"`
	ThreadID     string `json:"threadId,omitempty"`
	RunThreadID  string `json:"runThreadId,omitempty"` // Room task worker; ThreadID opens the Room
	GoalID       string `json:"goalId,omitempty"`
	TaskID       string `json:"taskId,omitempty"`
	OperationID  string `json:"operationId,omitempty"`
	PaneID       string `json:"paneId,omitempty"`
	Result       string `json:"result,omitempty"`
	Error        string `json:"error,omitempty"`
	LaunchFailed bool   `json:"launchFailed,omitempty"` // retaining the previous native id after a failed handoff
	PendingNote  string `json:"pendingNote,omitempty"`  // feedback that could not be sent
}

// ExecutionRequest carries the user's task (including attachments), plus
// feedback and the earlier attempt when retrying or sending work back.
type ExecutionRequest struct {
	CardID, BoardID, Task, Note, ThreadID string
	Target                                Executor
	Previous                              *Execution
}

// Executors is the bridge to Bot Ask, Room Goals and Legion. Calls are
// outside the board lock. Inspect looks up the exact execution supplied and
// must have no side effects. A failed run is a snapshot with status failed,
// while a lookup error means its state is unknown.
type Executors interface {
	Resolve(ctx context.Context, target Executor) (Executor, error)
	Start(ctx context.Context, req ExecutionRequest) (Execution, error)
	Inspect(ctx context.Context, ref Execution) (Execution, error)
	Approve(ctx context.Context, ref Execution) error
}

func (t Executor) valid() bool {
	return (t.Kind == "bot" || t.Kind == "room" || t.Kind == "squad") && trim(t.ID) != ""
}

func (e Execution) target() Executor {
	return Executor{Kind: e.Kind, ID: e.ID, Name: e.Name}
}

func (e Execution) ref() string {
	switch e.Kind {
	case "squad":
		return e.OperationID
	case "bot":
		if e.RunID != "" {
			return e.RunID
		}
	case "room":
		if e.TaskID != "" {
			return e.TaskID
		}
		if e.GoalID != "" {
			return e.GoalID
		}
	case "agent":
		return e.PaneID
	default:
		return ""
	}
	return e.ThreadID
}

func (e Execution) column() string {
	switch e.Status {
	case "todo", "failed":
		return "todo"
	case "running", "waiting", "starting":
		return "doing"
	case "review":
		return "review"
	default:
		return ""
	}
}

func (e Execution) normalized() (Execution, error) {
	if !e.target().valid() || e.column() == "" || e.Status == "starting" || e.ref() == "" {
		return Execution{}, bad("the executor returned no valid execution")
	}
	e.Result = clip(trim(e.Result), replyMax)
	if e.Status == "failed" {
		e.Error = clip(trim(e.Error), replyMax)
		if e.Error == "" {
			e.Error = "the execution failed"
		}
	} else {
		e.Error = ""
	}
	return e, nil
}

func conflict(msg string) *Error { return &Error{409, "execution_conflict", msg} }

func executionError(err error) error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return bad(err.Error())
}

func unavailable() *Error {
	return &Error{503, "executor_unavailable", "board executors are unavailable on this server"}
}

func checkSelectors(in *jsonx.Object) error {
	// A misspelled or misplaced selector must not silently start the default agent.
	for _, k := range []string{"execution", "bot", "room", "squad", "botId", "squadId", "roomId", "runId", "threadId", "taskId", "goalId", "operationId", "paneId"} {
		if in.Has(k) {
			return bad("use executor or link to select a card's execution")
		}
	}
	return nil
}

// Actions always use the card's saved executor. Never silently discard
// an alternate executor or an intended link in a run or send request.
func checkAction(in *jsonx.Object) error {
	if in.Has("executor") || in.Has("link") || in.Has("hold") {
		return bad("edit or link the card before starting work")
	}
	return checkSelectors(in)
}

// resolveExecutor runs without the board lock. Resolve names on input only:
// an old card with a deleted target must never run on a namesake.
func (s *Service) resolveExecutor(ctx context.Context, in *jsonx.Object) (*Executor, error) {
	if err := checkSelectors(in); err != nil {
		return nil, err
	}
	if !in.Has("executor") {
		return nil, nil
	}
	o, ok := jsonx.AsObject(in.Val("executor"))
	if !ok {
		return nil, bad("executor is an object with kind and id")
	}
	for _, k := range o.Keys() {
		if k != "kind" && k != "id" && k != "name" {
			return nil, bad("unknown executor field: " + k)
		}
	}
	t := Executor{Kind: trim(str(o, "kind")), ID: trim(str(o, "id"))}
	if t.Kind == "agent" && (!o.Has("id") || o.Val("id") == "") {
		return nil, nil
	}
	if !t.valid() {
		return nil, bad("executor needs kind bot, room or squad and its id, or kind agent")
	}
	if s.o.Executors == nil {
		return nil, unavailable()
	}
	resolved, err := s.o.Executors.Resolve(ctx, t)
	if err != nil {
		return nil, executionError(err)
	}
	if !resolved.valid() || resolved.Kind != t.Kind {
		return nil, bad("no such " + t.Kind)
	}
	return &resolved, nil
}

func (s *Service) bound(c *Card) bool {
	return c.Chat != nil || c.Execution != nil && (c.Execution.ref() != "" || c.Execution.Status != "failed") ||
		s.ap != nil && s.ap.SummaryOf(c.ID) != nil
}

func (c *Card) clearAgent() {
	c.Agent, c.Model, c.ReasoningEffort = "", "", ""
	c.Workspace, c.WorkspaceFolder, c.Cwd = "", "", ""
	c.WorktreeMode, c.WorktreePath, c.WorktreeBase = "", "", ""
	c.AccountID, c.ComputerID = "", ""
	c.Autopilot, c.Verify = nil, nil
}

func checkAgentOptions(in *jsonx.Object) error {
	for _, k := range []string{"agent", "model", "reasoningEffort", "workspace", "workspaceFolder", "cwd", "worktreeMode", "worktreePath", "worktreeBase", "accountId", "computerId", "verify", "autopilot", "pane"} {
		if v := in.Val(k); v != nil && v != "" {
			return bad(k + " is only available on coding agent cards")
		}
	}
	return nil
}

// configure validates a draft before claiming files or making any changes
// visible. Changing a To do card clears the previous path's settings.
func (s *Service) configure(c *Card, in *jsonx.Object, target *Executor, column string) error {
	if in.Has("executor") {
		same := c.Executor == nil && target == nil ||
			c.Executor != nil && target != nil && c.Executor.Kind == target.Kind && c.Executor.ID == target.ID
		if !same {
			if s.bound(c) {
				return conflict("this card already has an execution")
			}
			c.Execution, c.Error = nil, nil
			c.Executor = target
		}
	}
	hold, err := flagOf(in, "hold")
	if err != nil {
		return err
	}
	if hold != nil {
		if *hold && (column != "" && column != "todo" || column == "" && c.Column != "todo") {
			return bad("only a To do card can be held")
		}
		c.Hold, c.localHold = *hold, false
	}
	if column != "" && column != "todo" {
		c.Hold = false
	}
	if c.Executor != nil || in.Has("link") {
		if err := checkAgentOptions(in); err != nil {
			return err
		}
		c.clearAgent()
		return nil
	}
	return s.setPlace(c, in)
}

func (e *Execution) failLaunch(message string) {
	e.Status, e.Error = "failed", clip(message, replyMax)
	e.LaunchFailed = e.ref() != ""
}

// Restore the local target and its last native ids. A damaged record is
// parked for repair, never interpreted as a legacy coding-agent card.
func (c *Card) loadExecution(o *jsonx.Object) {
	c.Hold = o.Val("hold") == true
	if !o.Has("executor") && !o.Has("execution") {
		return
	}
	t := &Executor{}
	err := json.Unmarshal(jsonx.Marshal(o.Val("executor")), t)
	c.Executor = t
	c.clearAgent()
	invalid := err != nil || !t.valid() || c.Chat != nil
	if o.Has("execution") {
		e := &Execution{}
		if err := json.Unmarshal(jsonx.Marshal(o.Val("execution")), e); err != nil ||
			e.Kind != t.Kind || e.ID != t.ID || e.column() == "" || e.ref() == "" && e.Status != "failed" && e.Status != "starting" {
			invalid = true
		} else {
			c.Execution = e
			if e.Status == "starting" {
				// A previous id lets the monitor recover an in-place handoff.
				// Without one, only the user can identify an interrupted start.
				if e.ref() != "" {
					e.failLaunch("Alma stopped during launch. Check the linked execution before retrying.")
				} else {
					e.failLaunch("Alma stopped during launch. Check for an existing execution and link it before retrying.")
				}
				c.Column, c.Error = "todo", &e.Error
			}
		}
	}
	if invalid {
		msg := "Choose an executor on this computer or link an existing execution."
		c.Executor = &Executor{Kind: t.Kind}
		c.Execution, c.Error, c.Hold = nil, &msg, true
		c.localHold = true
	}
}

// ExecutionsChanged coalesces notifications from the native services. It
// can be called under their own locks, including while a start is returning.
func (s *Service) ExecutionsChanged() {
	select {
	case s.executionChanges <- struct{}{}:
	default:
	}
}

// Rooms and Bot Ask runs can resume outside the board, even after
// completion (for example through personal send). A debrief is final.
func (e *Execution) canResume() bool {
	return e != nil && e.ref() != "" && (e.Kind == "room" || e.Kind == "bot") &&
		(e.Status == "review" || e.Status == "failed")
}

func (s *Service) follows(c *Card) bool {
	e := c.Execution
	if s.o.Executors == nil || e == nil || e.ref() == "" || c.Column == "done" || s.starting[c.ID] || !s.shown(c) {
		return false
	}
	return e.Status == "todo" || e.Status == "running" || e.Status == "waiting" || e.canResume()
}

// Refresh only live references. The native services may notify while the
// board is already inspecting them; take one further pass if so.
func (s *Service) refreshExecutions() {
	if s.o.Executors == nil {
		return
	}
	select {
	case <-s.stopped:
		return
	default:
	}
	if s.refreshing {
		s.refreshAgain = true
		return
	}
	type check struct {
		card *Card
		ref  *Execution
	}
	var checks []check
	for _, c := range s.cards {
		if s.follows(c) {
			checks = append(checks, check{c, c.Execution})
		}
	}
	if len(checks) == 0 {
		return
	}
	s.refreshing = true
	s.goWork(func() {
		defer func() {
			s.lock()
			defer s.unlock()
			s.refreshing = false
			if s.refreshAgain {
				s.refreshAgain = false
				s.refreshExecutions()
			}
		}()
		for _, v := range checks {
			select {
			case <-s.stopped:
				return
			default:
			}
			s.refreshExecution(v.card, v.ref)
		}
	})
}

func (s *Service) inspectExecution(ref *Execution) (Execution, error) {
	if s.o.Executors == nil {
		return Execution{}, unavailable()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	next, err := s.o.Executors.Inspect(ctx, *ref)
	if err != nil {
		return Execution{}, executionError(err)
	}
	next, err = next.normalized()
	if err != nil {
		return Execution{}, err
	}
	if next.Kind != ref.Kind || next.ID != ref.ID || next.ref() != ref.ref() {
		return Execution{}, conflict("the execution no longer matches this card")
	}
	// A failed launch can leave the previous id in place. Its old result
	// must not clear the failure before the user can see it and retry.
	if ref.LaunchFailed && next.canResume() && next.Result == ref.Result && next.RunID == ref.RunID && next.RunThreadID == ref.RunThreadID {
		return *ref, nil
	}
	return next, nil
}

// An action may arrive before the native service's notification. Reserve
// the card and check the exact result again before approving or retrying.
func (s *Service) checkCurrent(c *Card) error {
	ref := c.Execution
	if !ref.canResume() {
		return nil
	}
	s.starting[c.ID] = true
	s.unlock()
	next, err := s.inspectExecution(ref)
	s.lock()
	delete(s.starting, c.ID)
	if err != nil {
		return err
	}
	if current, _ := s.findCard(c.ID); current != c || c.Execution != ref {
		return conflict("the card changed while checking its execution")
	}
	if next.Status == ref.Status && next.Result == ref.Result && next.RunID == ref.RunID && next.RunThreadID == ref.RunThreadID {
		return nil
	}
	s.applyExecution(c, next)
	s.save()
	s.changed(c.BoardID)
	s.autoRun(c.BoardID)
	return conflict("the execution changed, check its progress before trying again")
}

func (s *Service) refreshExecution(c *Card, ref *Execution) {
	next, err := s.inspectExecution(ref)
	if err != nil || next == *ref {
		return // lookup failure is not proof of completion or failure
	}
	s.lock()
	defer s.unlock()
	select {
	case <-s.stopped:
		return
	default:
	}
	current, _ := s.findCard(c.ID)
	// A late answer must not overwrite a retry, acceptance or deletion.
	if current != c || c.Execution != ref || s.starting[c.ID] || c.Column == "done" {
		return
	}
	s.applyExecution(c, next)
	s.save()
	s.changed(c.BoardID)
	s.autoRun(c.BoardID)
}

func (s *Service) applyExecution(c *Card, next Execution) {
	at := s.nowIso()
	c.Execution = &next
	t := next.target()
	c.Executor = &t
	c.Hold = false
	c.Error, c.LastReply = nil, nil
	if next.Error != "" {
		c.Error = &next.Error
		s.log(c, Event{Event: "error", Note: next.Error})
	}
	if next.Result != "" {
		c.LastReply = &next.Result
	}
	if to := next.column(); to != c.Column {
		s.place(c, to, -1)
	}
	c.UpdatedAt, c.FinishedAt = at, ""
	switch next.Status {
	case "failed", "review":
		c.FinishedAt = at
	case "running", "waiting":
		if c.StartedAt == "" {
			c.StartedAt = at
		}
	}
}

// checkMove keeps an active execution authoritative. Dragging a review
// back to In progress is rework on its original executor, never a new
// Herdr chat. A failed execution remains on To do until an explicit retry.
func (c *Card) checkMove(column string) error {
	if c.Executor == nil || column == "" || column == c.Column {
		return nil
	}
	if c.Execution == nil {
		if column == "doing" || column == "todo" {
			return nil
		}
		return conflict("start or link the card before reviewing it")
	}
	switch c.Execution.Status {
	case "review":
		if column == "done" || column == "doing" || column == "review" {
			return nil
		}
	case "failed":
		if column == "doing" || column == "todo" {
			return nil
		}
	}
	return conflict("this card follows its existing execution")
}

// dispatch starts a native attempt. The caller owns starting[c.ID] while
// the lock is released. Write the intent before calling the native service:
// a restart with only the intent can never dispatch it a second time.
func (s *Service) dispatch(c *Card, note string, from From) string {
	if s.o.Executors == nil {
		return s.fail(c, unavailable().Message)
	}
	t := *c.Executor
	if !t.valid() || c.Chat != nil {
		return s.fail(c, "choose an executor on this computer or link an existing execution")
	}
	if note == "" && c.Execution != nil {
		note = c.Execution.PendingNote
	}
	req := ExecutionRequest{
		CardID: c.ID, BoardID: c.BoardID, Target: t,
		Task: TaskText(c), Note: note, ThreadID: from.ThreadID,
	}
	starting := Execution{Kind: t.Kind, ID: t.ID, Name: t.Name}
	if c.Execution != nil {
		previous := *c.Execution
		req.Previous = &previous
		// Bot Ask and Room can resume in place. Persist the old ids and
		// result until Start returns a new authoritative snapshot.
		starting = previous
	}
	starting.Status, starting.PendingNote = "starting", note
	starting.Error, starting.LaunchFailed = "", false
	c.StartedAt = s.nowIso()
	s.applyExecution(c, starting)
	var next Execution
	err := s.saveLocal()
	if err == nil {
		s.changed(c.BoardID)
		if t.Kind == "squad" {
			// A Legion commander may be a Herdr pane.
			s.allocatingPanes++
			defer func() { s.allocatingPanes-- }()
		}
		s.unlock()
		next, err = s.o.Executors.Start(context.Background(), req)
		s.lock()
		if err == nil {
			next, err = next.normalized()
		}
		if err == nil && (next.Kind != t.Kind || next.ID != t.ID) {
			err = bad("the execution belongs to a different executor")
		}
	}
	if err != nil {
		next = starting
		next.failLaunch(err.Error())
	} else {
		if note != "" {
			s.log(c, Event{Event: "sent", Note: note})
		}
		s.log(c, Event{Event: "started", Note: t.Kind + " " + t.Name + " · " + next.ref()})
	}
	s.applyExecution(c, next)
	s.save()
	s.changed(c.BoardID)
	return next.Error
}

// The native goal may still require acknowledgement. Leave the card in
// Review if that acknowledgement fails.
func (s *Service) approveExecution(c *Card) error {
	if s.o.Executors == nil {
		return unavailable()
	}
	ref := *c.Execution
	s.starting[c.ID] = true
	s.unlock()
	err := s.o.Executors.Approve(context.Background(), ref)
	s.lock()
	delete(s.starting, c.ID)
	if err != nil {
		return executionError(err)
	}
	if current, _ := s.findCard(c.ID); current != c {
		return conflict("the card changed while accepting its execution")
	}
	return nil
}
