package board

// Adopt an existing execution without putting the card through auto-run,
// even momentarily. A link request supplies an id only. Its owner, status
// and results always come from the native service.
import (
	"context"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

type cardLink struct {
	ref  Execution
	pane *Pane
}

// Give the picker a way back to the original card, including when a room
// id resolved to a goal or the link was just made on another computer.
type linkedConflict struct {
	error
	cardID string
}

func (e *linkedConflict) Unwrap() error { return e.error }

func linkRef(o *jsonx.Object) (Execution, error) {
	var ref Execution
	for _, k := range o.Keys() {
		if k == "thread_id" || k == "title" || k == "body" {
			continue
		}
		id := trim(str(o, k))
		if ref.Kind != "" || id == "" {
			return Execution{}, bad("link needs exactly one execution id")
		}
		switch k {
		case "runId":
			ref.Kind, ref.RunID = "bot", id
		case "threadId":
			ref.Kind, ref.ThreadID = "bot", id
		case "roomId":
			ref.Kind, ref.ThreadID = "room", id
		case "goalId":
			ref.Kind, ref.GoalID = "room", id
		case "taskId":
			ref.Kind, ref.TaskID = "room", id
		case "operationId":
			ref.Kind, ref.OperationID = "squad", id
		case "paneId":
			ref.Kind, ref.PaneID = "agent", id
		default:
			return Execution{}, bad("unknown link field: " + k)
		}
	}
	if ref.Kind == "" {
		return Execution{}, bad("link needs a paneId, runId, threadId, roomId, goalId, taskId or operationId")
	}
	return ref, nil
}

// lookupLink is read-only and runs without the board lock.
func (s *Service) lookupLink(ctx context.Context, o *jsonx.Object) (*cardLink, error) {
	ref, err := linkRef(o)
	if err != nil {
		return nil, err
	}
	if ref.Kind == "agent" {
		p := s.panes()[ref.PaneID]
		if p == nil || p.Agent == "" {
			return nil, &Error{404, "not_found", "no coding agent in pane " + ref.PaneID}
		}
		ref.Name = p.TurnTitle
		if ref.Name == "" {
			ref.Name = p.TerminalTitleStripped
		}
		if ref.Name == "" {
			ref.Name = p.Agent
		}
		// Follow an active pane. An idle pane can already show its answer.
		if p.AgentStatus == "idle" || p.AgentStatus == "done" {
			if h := s.host(); h != nil {
				ref.Result, _ = h.LastReply(ref.PaneID)
			}
		}
		return &cardLink{ref: ref, pane: p}, nil
	}
	if s.o.Executors == nil {
		return nil, unavailable()
	}
	exec, err := s.o.Executors.Inspect(ctx, ref)
	if err != nil {
		return nil, executionError(err)
	}
	exec, err = exec.normalized()
	if err != nil {
		return nil, err
	}
	if exec.Kind != ref.Kind || ref.RunID != "" && exec.RunID != ref.RunID ||
		ref.ThreadID != "" && exec.ThreadID != ref.ThreadID || ref.TaskID != "" && exec.TaskID != ref.TaskID ||
		ref.GoalID != "" && exec.GoalID != ref.GoalID || ref.OperationID != "" && exec.OperationID != ref.OperationID {
		return nil, bad("the execution does not match that link")
	}
	return &cardLink{ref: exec}, nil
}

func paneStarting() error {
	return conflict("a pane is starting, wait for it to appear on its card")
}

func (s *Service) checkFreePane(pane string, c *Card) error {
	if p := s.panes()[pane]; p != nil && (p.AgentStatus == "working" || p.AgentStatus == "blocked") {
		return conflict("choose an idle pane or link the existing execution")
	}
	return s.checkPaneOwner(pane, c)
}

// A pane belongs to one unfinished card. An explicit continuation can
// reuse a coding chat after acceptance, while links reject duplicate ids.
func (s *Service) checkPaneOwner(pane string, current *Card) error {
	if current == nil || current.Column == "done" || current.Chat == nil || current.Chat.PaneID != pane {
		if s.allocatingPanes != 0 {
			return paneStarting()
		}
		if s.ap != nil && s.ap.HasPane(pane) {
			return conflict("this pane is already on an Autopilot card")
		}
	}
	for _, b := range s.boards {
		if b.Gather != nil && b.Gather.PaneID == pane {
			return conflict("this pane gathers chats for a board")
		}
	}
	for _, other := range s.cards {
		if other == current || other.paneID() != pane {
			continue
		}
		if current != nil && other.Chat != nil && other.Column == "done" && !s.starting[other.ID] {
			continue
		}
		return &linkedConflict{conflict("this pane is already on card " + other.ID), other.ID}
	}
	return nil
}

// Check again under the lock after lookup. Different tasks in one goal
// may have separate cards, but one task must not have two owners.
func (s *Service) checkLink(link *cardLink) error {
	ref := link.ref
	if link.pane != nil {
		p := s.panes()[ref.PaneID]
		if p == nil || p.Agent != link.pane.Agent || p.WorkspaceID != link.pane.WorkspaceID {
			return conflict("the pane changed while linking it")
		}
		link.pane = p
	}
	if ref.PaneID != "" {
		if err := s.checkPaneOwner(ref.PaneID, nil); err != nil {
			return err
		}
	}
	for _, other := range s.cards {
		x := other.Execution
		if x != nil && x.Kind == ref.Kind && (x.ref() == ref.ref() || x.Status == "starting" && x.ID == ref.ID) {
			return &linkedConflict{conflict("this execution is already on card " + other.ID), other.ID}
		}
	}
	return nil
}

func (s *Service) adopt(c *Card, link *cardLink) {
	c.clearAgent()
	c.Tracked, c.Hold = true, false
	c.Execution, c.Executor = nil, nil
	c.Error, c.LastReply = nil, nil
	c.StartedAt, c.FinishedAt = s.nowIso(), ""
	ref := link.ref
	s.log(c, Event{Event: "linked", PaneID: ref.PaneID, Note: ref.Kind + " " + ref.ref()})
	if p := link.pane; p != nil {
		c.Agent = p.Agent
		c.Chat = &Chat{PaneID: p.PaneID, Agent: p.Agent, WorkspaceID: p.WorkspaceID, Workspace: p.Workspace}
		if p.AgentStatus == "idle" || p.AgentStatus == "done" {
			s.toReview(c, ref.Result)
		} else {
			s.place(c, "doing", -1)
			c.UpdatedAt = c.StartedAt
		}
		return
	}
	if ref.Status == "todo" {
		c.StartedAt = ""
	}
	s.applyExecution(c, ref)
}

// LinkCard attaches a To do card to an existing execution. Reserve the
// card during lookup so a concurrent auto-run cannot start a second path.
func (s *Service) LinkCard(ctx context.Context, id string, in *jsonx.Object) (*jsonx.Object, error) {
	title, hasTitle, err := text(in, "title", titleMax)
	if err != nil {
		return nil, err
	}
	if hasTitle && trim(title) == "" {
		return nil, bad("a card needs a title")
	}
	body, hasBody, err := text(in, "body", 20_000)
	if err != nil {
		return nil, err
	}
	s.lock()
	defer s.unlock()
	s.syncProjects()
	c, err := s.findCard(id)
	if err != nil {
		return nil, err
	}
	if c.Column != "todo" || s.starting[c.ID] || s.bound(c) {
		return nil, conflict("link a To do card that has no execution")
	}
	s.starting[c.ID] = true
	s.unlock()
	link, err := s.lookupLink(ctx, in)
	s.lock()
	delete(s.starting, c.ID)
	if err != nil {
		return nil, err
	}
	if current, _ := s.findCard(c.ID); current != c || c.Column != "todo" || s.bound(c) {
		return nil, conflict("the card changed while linking it")
	}
	if err := s.checkLink(link); err != nil {
		return nil, err
	}
	if hasTitle {
		c.Title = trim(title)
	}
	if hasBody {
		c.Body = body
	}
	s.adopt(c, link)
	s.save()
	s.changed(c.BoardID)
	s.autoRun(c.BoardID)
	return s.result(c, "")
}

func (c *Card) paneID() string {
	if c.Chat != nil {
		return c.Chat.PaneID
	}
	if c.Execution != nil {
		return c.Execution.PaneID
	}
	return ""
}
