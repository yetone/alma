package legion

import (
	"context"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lead/startref"
)

// reserveGraphLaunch bridges the interval between opening a native chat
// and receiving its ID from the host. Both setup and release run under mu.
// The host calls the reservation with mu released, before its first turn.
func (s *Service) reserveGraphLaunch(ctx context.Context) (context.Context, func()) {
	var opened string
	var released bool
	ctx = startref.WithReservation(ctx, func(ref string) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if released || opened != "" || ref == "" || s.startingGraphRefs[ref] {
			return lerr(409, "the graph launch already has a conversation")
		}
		for _, op := range s.st.Ops {
			if op.State == "active" && (op.Lead == ref || op.Graph != nil && op.Graph.owns(ref)) {
				return lerr(409, "this conversation belongs to operation "+op.ID)
			}
		}
		if s.startingGraphRefs == nil {
			s.startingGraphRefs = map[string]bool{}
		}
		opened = ref
		s.startingGraphRefs[ref] = true
		return nil
	})
	return ctx, func() {
		released = true
		delete(s.startingGraphRefs, opened)
	}
}

// graphMemberRef includes previous attempts so a late command from a
// retired child cannot act on its replacement or on a different graph.
// The caller holds s.mu.
func (s *Service) graphMemberRef(ref string) bool {
	if ref == "" {
		return false
	}
	if s.startingGraphRefs[ref] {
		return true
	}
	for _, op := range s.st.Ops {
		if op.Graph != nil && op.Graph.owns(ref) {
			return true
		}
	}
	return false
}

// commandTarget resolves a commander or panel action under s.mu. An
// explicit --op selects the operation, but the CLI still identifies its
// caller. User actions from the panel or a terminal need no chat ref.
// Members report progress and submit results through their own paths.
func (s *Service) commandTarget(b *jsonx.Object) (*Op, error) {
	op, err := s.findOp(b.Val("op"), str(b.Val("lead")))
	if err != nil || op.Graph == nil {
		return op, err
	}
	// Older CLIs send lead for debrief and self for stop and pause.
	for _, key := range []string{"ref", "lead", "self"} {
		if caller := str(b.Val(key)); caller != op.Lead && s.graphMemberRef(caller) {
			return nil, lerr(403, "graph members cannot command an operation")
		}
	}
	return op, nil
}
