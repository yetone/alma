package legion

import (
	"context"
	"slices"

	"github.com/yetone/alma/server-go/internal/lead"
)

// A member can submit inside its running turn, or the panel can submit on
// its behalf. Keep the slot until Lead confirms that turn has settled.
// Only a unit used more than once needs this check.
func (s *Service) waitForGraphTurn(op *Op, n *GraphStep) bool {
	if s.host.LeadStatus == nil || n.Commander || n.Ref == "" {
		return false
	}
	m := memberAt(op, n.Ref)
	return m != nil && m.State != "withdrawn" && slices.ContainsFunc(op.Graph.Nodes, func(other GraphStep) bool {
		return other.UnitID == n.UnitID && other.ID != n.ID
	})
}

// Snapshot only the approved refs known before polling. A response that
// predates a new assignment cannot release it, even if a rework raced it.
func (g *GraphRun) finishingRefs() []string {
	var refs []string
	for _, n := range g.Nodes {
		if n.Finishing {
			refs = append(refs, n.Ref)
		}
	}
	return refs
}

// Check once promptly on approval, restart or resume. Unrelated members
// are already dispatched. The ordinary Tick handles still-busy turns
// and retries a temporarily unavailable Lead without another timer.
func (s *Service) checkGraphTurns(op *Op) {
	refs := op.Graph.finishingRefs()
	status, lead := s.host.LeadStatus, op.Lead
	if len(refs) == 0 || status == nil {
		return
	}
	s.goBg(func() {
		ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
		defer cancel()
		kids, known := status(ctx, lead)
		if !known {
			return
		}
		refs = s.finishedGraphRefs(ctx, refs, kids)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.finishGraphTurns(op, refs)
	})
}

// Only local Herdr panes have a direct StateOf check for an idle or
// unavailable Lead snapshot.
func (s *Service) canCheckGraphPane(ref string) bool {
	if s.host.LeadState == nil {
		return false
	}
	p := lead.ParseRef(ref)
	return p != nil && p.Kind == "herdr" && p.ComputerID == ""
}

// Lead may report idle when local Herdr is offline. Releasing a unit
// and interrupting a superseded turn both need the actual pane state.
// Consult the host outside mu. An empty state means Lead was unavailable.
func (s *Service) graphTurnState(ctx context.Context, c LeadChild) (string, bool) {
	if (c.State == "idle" || c.State == "") && s.canCheckGraphPane(c.Ref) {
		return s.host.LeadState(ctx, c.Ref)
	}
	return c.State, true
}

// A successful Lead snapshot omits deleted conversations. A failed
// snapshot never reaches here. Keep approved results even when the old
// turn later ends in an error, just as for a single-assignment unit.
func (s *Service) finishedGraphRefs(ctx context.Context, refs []string, kids []LeadChild) []string {
	return slices.DeleteFunc(refs, func(ref string) bool {
		i := slices.IndexFunc(kids, func(c LeadChild) bool { return c.Ref == ref })
		if i < 0 {
			return false
		}
		state, known := s.graphTurnState(ctx, kids[i])
		return !known || slices.Contains(liveStates, memberState(state))
	})
}

// Revalidate under the lock: another poll, a rework or cancellation
// could have landed while Lead was answering.
func (s *Service) finishGraphTurns(op *Op, refs []string) {
	if len(refs) == 0 || s.closed || op.State != "active" {
		return
	}
	// A worker can incur additional cost after its delivery was accepted.
	if err := s.refreshGraphBudget(op); err != nil {
		return
	}
	var rollback func()
	for i := range op.Graph.Nodes {
		n := &op.Graph.Nodes[i]
		if !n.Finishing || !slices.Contains(refs, n.Ref) {
			continue
		}
		if rollback == nil {
			rollback = s.graphRollback(op)
		}
		n.Finishing = false
	}
	if rollback != nil {
		if err := s.advanceGraph(op); err != nil {
			rollback() // the next Tick retries the same release
		}
	}
}
