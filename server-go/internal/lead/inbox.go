package lead

// What the inbox (internal/inbox) reads of the leads: an ask in the shape
// the clients draw, the answers to it, and whose thread is whose.

// JSON is the ask as the clients get it, nil for none.
func (a *Ask) JSON() any { return a.json() }

// ReadAnswers reads a body's answers for a: one per question, each picking
// what the question has.
func ReadAnswers(a *Ask, v any) ([]AskAnswer, error) { return answersOf(a, v) }

// Leads is each thread still on a lead's list, by its ref, with the ref of
// that lead: what a lead's threads ask, the user sees in the lead's row.
func (s *Service) Leads() map[string]string {
	s.lock()
	defer s.mu.Unlock()
	up := map[string]string{}
	for _, k := range s.order {
		l := s.leads[k]
		if l == nil {
			continue
		}
		ref := canonicalRef(l.Ref)
		for _, c := range l.Children {
			if kid := canonicalRef(c.Ref); !c.Archived && kid != "" && kid != ref && up[kid] == "" {
				up[kid] = ref
			}
		}
	}
	return up
}
