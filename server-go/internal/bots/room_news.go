package bots

// News for one member of a room that did not come through the room, such as
// "the herdr chat you handed work to has stopped". The host keeps it until
// told; the member is woken alone, reads it in its lane before the room's
// new messages, and owes an answer to it as to the owner's word (owed), so
// what holds for those holds here: it is not stopped or held for what the
// owner tells others, and a turn that fails is tried again and then said.

import (
	"context"
	"time"
)

// roomNewsHost is a RoomHost with news for members.
type roomNewsHost interface {
	// MemberNews is what a member has yet to be told ("": nothing); told
	// is called once it was.
	MemberNews(roomThreadID, botID string) (text string, told func())
}

// roomNewsWhy is a run's "Why you were woken" when there is news.
const roomNewsWhy = "something you set going has news for you alone; it is at the top of your message."

// roomNewsTries is how many turns in a row may fail before news is given up.
const roomNewsTries = 3

// WakeMember wakes a member, and nobody else, for news of its own; false:
// it was removed or turned off, or the room deleted. In a paused room it is
// left alone.
func (o *Orchestrator) WakeMember(ctx context.Context, roomID, botID string) (bool, error) {
	room, err := o.GetRoom(ctx, roomID)
	if err != nil {
		return true, err
	}
	if room == nil || !roomHasMember(room, botID) {
		return false, nil
	}
	if !room.Paused {
		o.wakeRunner(roomID, botID)
	}
	return true, nil
}

// memberNews is the news for the run at work ("": none). done ends it:
// answered says the turn ran to its end, posted or silent by choice.
func (o *Orchestrator) memberNews(ctx context.Context, host RoomHost, r *roomRunner) (text string, done func(answered bool)) {
	h, ok := host.(roomNewsHost)
	if !ok {
		return "", func(bool) {}
	}
	text, told := h.MemberNews(r.room, r.botID)
	if text == "" {
		return "", func(bool) {}
	}
	o.mu.Lock()
	r.news = true
	if r.owed.IsZero() && ctx.Err() == nil {
		r.owed = time.Now()
	}
	o.mu.Unlock()
	return text, func(answered bool) {
		o.mu.Lock()
		r.news = false
		if ctx.Err() == nil {
			answered = answered || r.failed >= roomNewsTries
		} else {
			// Cut off: by the owner's Stop, which is the end of it, or for a
			// pause or a newer word, after which it is told again.
			st := o.rooms[r.room]
			answered = r.owed.IsZero() && (st == nil || !st.paused)
		}
		o.mu.Unlock()
		if answered {
			told()
		}
	}
}
