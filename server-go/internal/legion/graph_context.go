package legion

import "github.com/yetone/alma/server-go/internal/jsonx"

// graphMemberRef includes previous attempts so a late command from a
// retired child cannot act on its replacement or on a different graph.
// The caller holds s.mu.
func (s *Service) graphMemberRef(ref string) bool {
	if ref == "" {
		return false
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
