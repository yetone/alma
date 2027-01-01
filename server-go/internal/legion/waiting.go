package legion

// Waiting is a question an operation's user has not answered. Lead is the
// commander's conversation, From the member that asks ("" for the commander),
// Words that it takes the user's own words.
type Waiting struct {
	Op, Lead, From string
	Ask            Ask
	Words          bool
}

// Waiting is what every operation asks the user now. A member that waits in
// its own chat is not in it: that chat asks.
func (s *Service) Waiting() []Waiting {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Waiting
	for _, op := range s.st.Ops {
		if op.State != "active" {
			continue
		}
		for _, a := range op.Asks {
			if a.AnsweredAt != nil || a.Auto && a.Kind == "" {
				continue
			}
			w := Waiting{Op: op.ID, Lead: op.Lead, Ask: *a, Words: inWords(a)}
			w.Ask.Options = append([]string(nil), a.Options...)
			if a.From != s.commanderOf(op) {
				w.From = titleCase(a.From)
			}
			out = append(out, w)
		}
	}
	return out
}
