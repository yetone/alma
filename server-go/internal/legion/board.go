package legion

import (
	"context"
	"slices"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// BoardSquad resolves a name once, when the card is written. Two projects
// may both have a squad called "Web". Never pick one by list order.
func (s *Service) BoardSquad(key string) (id, name string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if key == "" {
		return "", "", lerr(400, "a squad id or name is required")
	}
	var matches int
	for _, x := range s.st.Squads {
		if x.ID == key {
			return x.ID, x.Name, nil
		}
		if strings.EqualFold(x.Name, key) {
			id, name = x.ID, x.Name
			matches++
		}
	}
	switch matches {
	case 0:
		return "", "", lerr(404, "no squad "+key)
	case 1:
		return id, name, nil
	default:
		return "", "", lerr(409, "more than one squad named "+key+", use its id")
	}
}

// DeployForBoard is the same deployment as `alma legion deploy --new`.
// The conversation that put the task on a board is never the commander.
func (s *Service) DeployForBoard(ctx context.Context, squadID, task string) (string, error) {
	b := jsonx.NewObject()
	b.Set("squad", squadID)
	b.Set("task", task)
	out, err := s.Deploy(ctx, b)
	// Both return paths can carry a live operation, which can be
	// modified again as soon as Deploy releases the service lock.
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		return out.(*jsonx.Object).Val("op").(*Op).ID, nil
	}
	op, ok := out.(*Op)
	if !ok {
		return "", err
	}
	// An operation saved just before a failed first turn is still live.
	// Keep the card linked to it. Ask in the operation so that retrying
	// through its commander also works after either service restarts.
	if op.State == "active" && openAsk(op, func(*Ask) bool { return true }) == nil {
		s.addAsk(op, askIn{from: s.commanderOf(op), text: err.Error(), kind: "stall"})
		s.save()
	}
	return op.ID, nil
}

// BoardOp is a copy of the values a card follows. Ordinary OpView objects
// carry pointers into the live operation which changes under Service.mu.
type BoardOp struct {
	SquadID, Name, Lead, State, Result string
	Waiting                            bool
}

// BoardOperation reads the referenced operation, including after a newer
// mission starts in the same squad. Looking at a card never wakes a lead.
func (s *Service) BoardOperation(id string) (BoardOp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, err := s.findOp(id, "")
	if err != nil {
		return BoardOp{}, err
	}
	v := BoardOp{SquadID: op.SquadID, Name: op.SquadID, Lead: op.Lead, State: op.State, Result: op.Summary}
	if x := s.squadOf(op); x != nil {
		v.Name = x.Name
	}
	report := ""
	for _, item := range slices.Backward(op.Feed) {
		if item.Kind == "report" && item.Text != "" {
			report = item.Text
			break
		}
	}
	if op.State != "active" {
		if v.Result == "" {
			var runs []ObjectiveRun
			if n := len(op.Debriefs); n > 0 {
				runs = op.Debriefs[n-1].Runs
			}
			v.Result = debriefText(op, runs, op.Promotions, op.Mvp)
			if op.State == "won" && report != "" {
				v.Result = report + "\n\n" + v.Result
			}
		}
		return v, nil
	}
	if a := openAsk(op, func(*Ask) bool { return true }); a != nil {
		v.Waiting, v.Result = true, a.Text
		return v, nil
	}
	if op.Paused && op.PausedWhy == "halt" {
		// Member launch failures can precede the pause and a commander's
		// first-turn error can follow it. Ignore faults from before a resume.
		for _, item := range slices.Backward(op.Feed) {
			if item.Kind == "pause" && item.Data.has("paused") && item.Data.num("paused") == 0 {
				break
			}
			if item.Kind == "state" && item.Data.has("state") && item.Data.Val("state") == "error" && strings.TrimSpace(item.Text) != "" {
				v.Waiting, v.Result = true, item.Text
				return v, nil
			}
		}
	}
	v.Waiting = op.Paused || briefingWaits(op) ||
		slices.ContainsFunc(op.Members, func(m *Member) bool { return m.State == "needs_you" }) ||
		slices.ContainsFunc(op.Conflicts, func(c *Conflict) bool { return c.Choice == "" })
	if report != "" {
		v.Result = report
	}
	return v, nil
}
