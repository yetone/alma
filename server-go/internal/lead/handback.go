package lead

// handback.go is what a handoff says of a conversation, its record, and
// handing work over to a conversation that already shares it.

import (
	"context"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// handedMessages is how many of a conversation's latest messages a handoff
// reads.
const handedMessages = 100

// handedFrom is what the next agent, on computer toComp, is told of a
// conversation: its last turns word for word, and what came before them in
// short. since leaves out what that conversation was told by since's own
// handoff, and all before it.
func (s *Service) handedFrom(ctx context.Context, ref string, p *Ref, d desc, note, toComp, since string) (*handed, error) {
	out := &handed{ref: ref, title: d.title, agent: d.agent, note: note}
	var messages []Message
	if conv, err := s.conversationOf(ctx, p, handedMessages); err == nil && conv != nil {
		messages, out.file = conv.messages, conv.file
	}
	if since != "" {
		for i := len(messages) - 1; i >= 0; i-- {
			if messages[i].Role == "user" && handoffSource(messages[i].Text) == canonicalRef(since) {
				messages = messages[i+1:]
				break
			}
		}
	}
	if len(messages) == 0 && note == "" {
		if since != "" {
			return nil, errf(400, "nothing to hand over: nothing was said since this work came here, and there is no note")
		}
		return nil, errf(400, "nothing to hand off: the conversation is empty and there is no note")
	}
	before, recent := lastWords(messages)
	out.recent, out.earlier = recent, len(before) > 0
	if out.earlier {
		clipped := make([]Message, len(before))
		for i, m := range before {
			clipped[i] = Message{Role: m.Role, Text: clip(m.Text, 4000)}
		}
		// The next agent can read the rest itself when this fails.
		if sum, err := s.host().Summarize(ctx, clipEnds(transcriptText(clipped), 60_000)); err == nil {
			out.summary = jsonx.TrimJS(sum)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// The session file is read where it lies: named with its computer when the next agent runs on another.
	fromComp := ""
	if p.Kind == "herdr" {
		fromComp = p.ComputerID
	}
	if fromComp != toComp {
		out.fileOn = "the computer it was handed off from"
		if fromComp != "" {
			s.computers(ctx) // for its name
			s.lock()
			out.fileOn = s.computerLabel(fromComp).Label
			s.mu.Unlock()
		}
	}
	return out, nil
}

// recordHandoff links the two conversations, moves the work inside the lead
// that holds its source, and is the handoff's answer. back is whether the
// target was there before.
func (s *Service) recordHandoff(ctx context.Context, fromP *Ref, h *handoffRec, back bool) (*jsonx.Object, error) {
	s.lock()
	h.At = s.now()
	s.handoffs = append(s.handoffs, h)
	if n := len(s.handoffs); n > handoffsMax {
		s.handoffs = append([]*handoffRec(nil), s.handoffs[n-handoffsMax:]...)
	}
	// A thread of a lead hands its work on inside that lead.
	var child any
	lead, source := s.childHolding(h.From)
	if lead != nil && back {
		// The lead itself, or one above it, is no thread of its own.
		if at := canonicalRef(h.To); at == canonicalRef(lead.Ref) || s.hasAncestor(canonicalRef(lead.Ref), at) {
			lead = nil
		}
	}
	var linkLeadID, linkChildID string
	if lead != nil {
		rec, err := s.addChild(lead, &childRec{Ref: h.To, Agent: h.Agent, Computer: h.Computer, Title: h.Title, Origin: "handoff", Brief: h.Note}, "")
		switch {
		case err == nil:
			source.Archived = true
			if back {
				rec.ReportedState = ""
				rec.backToWork()
			}
			if lp, tp := ParseRef(lead.Ref), ParseRef(h.To); lp != nil && lp.Kind == "alma" && tp != nil && tp.Kind == "alma" {
				linkLeadID, linkChildID = lp.ThreadID, tp.ThreadID
			}
			child = s.view(ctx, rec)
		case back:
			lead = nil // full; the work is over there all the same
		default:
			s.mu.Unlock()
			return nil, err
		}
	}
	s.save()
	s.mu.Unlock()
	if linkLeadID != "" && linkChildID != "" {
		if linker, ok := s.host().(ChildLinker); ok {
			linker.LinkLeadChild(ctx, linkChildID, linkLeadID)
		}
	}
	if fromP.Kind == "alma" {
		where := "another Alma chat"
		if h.Agent != "alma" {
			where = AgentLabel(h.Agent)
			if h.Computer != nil {
				where += " on " + h.Computer.Label
			}
		}
		s.host().Notice(ctx, fromP.ThreadID, "Handed off to "+where+" ("+h.To+").")
	}
	refs := []string{h.From, h.To}
	if lead != nil {
		refs = append(refs, lead.Ref)
	}
	s.changed(refs...)
	out := jsonx.NewObject()
	out.Set("target", s.linkOf(ctx, h.To, h.Agent, h.Computer, h.Title, h.At))
	out.Set("child", child)
	return out, nil
}

// childHolding is the lead ref is a thread of, and that thread; nil for
// none. s.mu held.
func (s *Service) childHolding(ref string) (*leadRec, *childRec) {
	for _, k := range s.order {
		for _, c := range s.leads[k].Children {
			if c.Ref == ref {
				return s.leads[k], c
			}
		}
	}
	return nil, nil
}

// linkedChat is a conversation another one shares its work with: it was
// handed off from it, or to it.
type linkedChat struct {
	*handoffRec      // the last handoff between the two
	sent        bool // whether that one went to it
	ref         string
	agent       string
	title       string
	computer    *Computer
}

// linked is the conversations ref shares its work with, the last handed
// over first. s.mu held.
func (s *Service) linked(ref string) []linkedChat {
	self := canonicalRef(ref)
	seen := map[string]bool{self: true}
	var out []linkedChat
	for i := len(s.handoffs) - 1; i >= 0; i-- {
		h := s.handoffs[i]
		from, to := canonicalRef(h.From), canonicalRef(h.To)
		c := linkedChat{handoffRec: h, sent: self == from}
		switch self {
		case from:
			c.ref, c.agent, c.title, c.computer = h.To, h.Agent, h.Title, h.Computer
		case to:
			c.ref, c.agent, c.title, c.computer = h.From, h.FromAgent, h.FromTitle, s.remoteComputerOf(h.From)
		default:
			continue
		}
		if at := canonicalRef(c.ref); !seen[at] {
			seen[at] = true
			out = append(out, c)
		}
	}
	return out
}

// reach is whether a linked conversation is in the middle of a turn; an
// error when it can't be gone on in: it is closed, or its tab runs another
// agent by now.
func (s *Service) reach(ctx context.Context, c linkedChat) (busy bool, err error) {
	p := ParseRef(c.ref)
	switch {
	case p == nil:
		return false, errf(404, "that conversation is gone")
	case p.Kind == "alma":
		if s.host().Thread(ctx, p.ThreadID) == nil {
			return false, errf(404, "that conversation is gone")
		}
		return false, nil // a message joins the turn it is in
	case p.ComputerID != "":
		chats := s.remotePanes(ctx, p.ComputerID)
		if chats == nil {
			return false, errf(503, "the computer that conversation is on does not answer")
		}
		chat, ok := chats[p.Pane]
		if !ok || chat.agent != c.agent {
			return false, errf(404, "that conversation is closed")
		}
		return chat.status == "working", nil
	}
	panes := s.snapPanes()
	if panes == nil {
		return false, errf(503, "herdr is not running")
	}
	pn := panes[p.Pane]
	if pn == nil || pn.Agent != c.agent {
		return false, errf(404, "that conversation is closed")
	}
	return pn.AgentStatus == "working", nil
}

// backTargetsMax is how many linked conversations the Hand off dialog offers.
const backTargetsMax = 4

// backTargets is the conversations ref shares its work with that are still
// open, as LinkRef.
func (s *Service) backTargets(ctx context.Context, ref string) []any {
	s.lock()
	linked := s.linked(ref)
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, remoteAgentsOtherTimeout)
	defer cancel()
	out := []any{}
	for _, c := range linked {
		if _, err := s.reach(ctx, c); err != nil {
			continue
		}
		s.lock()
		out = append(out, s.linkOf(ctx, c.ref, c.agent, c.computer, c.title, c.At))
		s.mu.Unlock()
		if len(out) == backTargetsMax {
			break
		}
	}
	return out
}

// handBack goes on with a conversation's work in one that shares it: it is
// told what was said here since it last heard of it.
func (s *Service) handBack(ctx context.Context, fromRef string, fromP *Ref, to any, note string) (*jsonx.Object, error) {
	toRef, toP, err := s.ref(to, "to.ref")
	if err != nil {
		return nil, err
	}
	if fromP.ComputerID != "" || toP.ComputerID != "" {
		s.computers(ctx) // for their names
	}
	s.lock()
	var c *linkedChat
	for _, x := range s.linked(fromRef) {
		if canonicalRef(x.ref) == canonicalRef(toRef) {
			c = &x
			break
		}
	}
	s.mu.Unlock()
	if c == nil {
		return nil, errf(400, "to.ref must be a conversation this one was handed off from or to")
	}
	if toP.Kind == "herdr" && toP.ComputerID == "" {
		if h := s.host().Herdr(); h == nil || !h.EnsureOnline(ctx) {
			return nil, errf(503, "herdr is not running")
		}
	}
	busy, err := s.reach(ctx, *c)
	if err != nil {
		return nil, err
	}
	if busy {
		return nil, errf(409, "that conversation is in the middle of a turn; hand over when it stops")
	}
	toComp := ""
	if toP.Kind == "herdr" {
		toComp = toP.ComputerID
	}
	d := s.describeRef(ctx, fromP)
	h, err := s.handedFrom(ctx, fromRef, fromP, d, note, toComp, c.ref)
	if err != nil {
		return nil, err
	}
	if toP.Kind == "alma" {
		t := s.host().Thread(ctx, toP.ThreadID)
		if t == nil {
			return nil, errf(404, "that conversation is gone")
		}
		c.title = t.Title
		if status, body := s.host().SendAlma(ctx, toP.ThreadID, h.back(), "", "", t.Effort); status >= 400 {
			return nil, errf(status, "%s", orHTTP(errorOf(body), status))
		}
	} else if err := s.sendHerdr(ctx, toP, h.back()); err != nil {
		return nil, err
	}
	s.lock()
	next := &liveRec{State: "working", Updated: s.now()}
	if lv := s.live[c.ref]; lv != nil {
		next.LastReply, next.Report, next.Title = lv.LastReply, lv.Report, lv.Title
	}
	s.live[c.ref] = next
	if toP.Kind == "herdr" {
		s.freshAt[c.ref] = s.now()
	}
	s.mu.Unlock()
	return s.recordHandoff(ctx, fromP, &handoffRec{From: fromRef, To: c.ref, Agent: c.agent, FromAgent: d.agent, Computer: c.computer,
		Title: c.title, FromTitle: d.title, Note: clip(note, 500)}, true)
}
