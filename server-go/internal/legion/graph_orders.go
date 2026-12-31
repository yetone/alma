package legion

import (
	"context"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// An operation can spend while waiting for a briefing, a rework
// decision or a restart. Refresh before a command can release new work.
// Host cost lookups yield the lock, so always check the operation again.
func (s *Service) refreshGraphBudget(op *Op) error {
	if op.Graph == nil || s.host.CostOf == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	changed := s.pollCost(ctx, op)
	if op.State != "active" {
		return lerr(409, "this operation has ended")
	}
	if changed {
		return s.save()
	}
	return nil
}

// A retrospective records an experience for the deployed unit. It must
// neither change the outcome nor schedule rework on a finished graph.
func (s *Service) graphLesson(op *Op, b *jsonx.Object) (any, error) {
	id := op.Graph.CommanderID
	if id == "" || strings.ToLower(str(b.Val("callsign"))) != op.Graph.Commander {
		m, err := s.member(op, b.Val("callsign"))
		if err != nil {
			return nil, err
		}
		id = m.UnitID
	}
	u := s.unit(id)
	if u == nil {
		return nil, lerr(404, "the deployed unit is no longer in the barracks")
	}
	text, err := bodyText(b)
	if err != nil {
		return nil, err
	}
	before := u.Lessons
	s.recordLesson(op, u, text)
	if err := s.save(); err != nil {
		u.Lessons = before
		return nil, err
	}
	return s.opView(op), nil
}

// The standing order asks whether to withdraw the member. By the time the
// user answers it may already be working on a different, independent node.
// Keep approved inputs but revoke every unfinished assignment together.
func (s *Service) withdrawGraphMember(op *Op, callsign string, m *Member) []string {
	if m != nil {
		s.withdrawMember(op, m, false)
	}
	var refs []string
	for i := range op.Graph.Nodes {
		n := &op.Graph.Nodes[i]
		if n.Callsign != callsign {
			continue
		}
		if n.Ref != "" && !n.Commander {
			refs = append(refs, n.Ref)
		}
		if n.State != "approved" {
			n.decline(s.now())
		}
	}
	return refs
}

func (n *GraphStep) decline(now int64) {
	n.State, n.Why, n.UpdatedAt = "failed", "the user declined another attempt", now
	n.Result = nil
}

// A budget increase modifies the standing orders as well as the
// operation. Restore both if the new decision cannot be persisted.
func (s *Service) graphAnswerRollback(op *Op, a *Ask) func() {
	restore := s.graphRollback(op)
	x := s.squadOf(op)
	if a.Kind != "budget" || x == nil {
		return restore
	}
	before := x.Orders.Budget
	return func() {
		x.Orders.Budget = before
		restore()
	}
}

// Stop only matching native turns after the decision has been persisted.
// Submitted and approved nodes can still have a worker finishing a turn.
func (s *Service) stopGraphTurns(lead string, refs []string) {
	if len(refs) > 0 && s.host.StopTurn != nil {
		s.goBg(func() {
			active, unknown := s.activeGraphRefs(lead, refs)
			s.endTurns(context.Background(), active)
			if len(unknown) > 0 {
				// An ended operation has no more ticks. Give local Herdr
				// the same second look as a user's Stop all.
				time.Sleep(s.stopAgain)
				active, _ = s.activeGraphRefs(lead, unknown)
				s.endTurns(context.Background(), active)
			}
		})
	}
}
