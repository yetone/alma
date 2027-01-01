package board

import "time"

// Waiting is a card that waits for the user: an agent finished it, or its
// autopilot run stopped for them.
type Waiting struct {
	ID, BoardID, Board, Title, Body string
	// Agent names the executor, Reply its last words. Only Herdr chats have a Pane.
	Agent, Pane, Reply string
	// Review is when an agent finished it, Unix ms; 0 for one not in review.
	Review int64
	// Run is why its run stopped for the user, "" for a run that didn't.
	Run      string
	RunAt    int64
	RunPanes []string
}

// Waiting is the cards that wait for the user, as the boards are now: nothing
// is synced for it. One put in review by hand is not among them, nor one whose
// run still goes on: other agents are checking it.
func (s *Service) Waiting() []Waiting {
	s.lock()
	defer s.unlock()
	var out []Waiting
	for _, c := range s.cards {
		if !s.shown(c) || c.Column == "done" {
			continue
		}
		w := s.waitingOf(c)
		busy := false
		if s.ap != nil {
			if r := s.ap.SummaryOf(c.ID); r != nil {
				busy = r.Status == "running" || r.Status == "paused"
				if r.Status == "needs_you" {
					w.Run, w.RunAt, w.RunPanes = r.StatusReason, isoToMs(r.UpdatedAt), s.ap.PanesOf(c.ID)
					if w.Run == "" {
						w.Run = r.Status
					}
				}
			}
		}
		// A bot, room or squad can finish a card without a Herdr chat.
		delivered := c.Chat != nil || c.Execution != nil && c.Execution.Status == "review"
		if c.Column == "review" && delivered && !busy {
			w.Review = isoToMs(c.FinishedAt)
		}
		if w.Review == 0 && w.Run == "" {
			continue
		}
		out = append(out, w)
	}
	return out
}

// AnyCard is a card as Waiting has it, one that waits for nothing (any more) too;
// nil for one that is not there.
func (s *Service) AnyCard(id string) *Waiting {
	s.lock()
	defer s.unlock()
	for _, c := range s.cards {
		if c.ID == id && s.shown(c) {
			w := s.waitingOf(c)
			return &w
		}
	}
	return nil
}

func (s *Service) waitingOf(c *Card) Waiting {
	w := Waiting{ID: c.ID, BoardID: c.BoardID, Title: c.Title, Body: c.Body, Agent: c.Agent}
	if c.Chat != nil {
		w.Pane = c.Chat.PaneID
		if c.Chat.Agent != "" {
			w.Agent = c.Chat.Agent
		}
	} else if c.Execution != nil {
		w.Agent = c.Execution.Name
	}
	if c.LastReply != nil {
		w.Reply = *c.LastReply
	}
	if b := s.boardOf(c); b != nil {
		w.Board = b.Name
	}
	return w
}

func isoToMs(s string) int64 {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}
