package acpsession

// What an agent says by itself, between the prompts (yetone/alma#1586). A
// background job ends after the turn, the agent hears of it and reports what
// came out of it; with no prompt running there was no stream to carry the
// words, and they were dropped. They are kept here instead and join the chat
// as a message of the agent's (UpdateHooks.OnAside) once it has finished:
// Claude Code marks that with a usage update that has a cost, other agents
// fall quiet. A prompt that starts first takes the words along at the head of
// its reply, so they are neither lost nor out of place.

import (
	"strings"
	"sync"
	"time"
)

var (
	// asideTail: words this soon after a prompt are the rest of the reply that
	// just ended (or was stopped), sent late, not something new.
	asideTail = 2 * time.Second
	// asideQuiet: an agent without an end mark has finished when it neither
	// spoke nor used a tool for this long; Claude Code, whose mark can only be
	// missing in an old adapter, gets asideQuietClaude.
	asideQuiet       = 15 * time.Second
	asideQuietClaude = 10 * time.Minute
)

// asideTries is how often words the chat could not take are offered again, a
// quiet time apart.
const asideTries = 20

type asideWords struct {
	mu    sync.Mutex
	text  string
	timer *time.Timer
	tries int
	// tail: the late end of a reply is coming in; it lasts until the agent
	// pauses for asideTail.
	tail time.Time
	post sync.Mutex // one message after the other
}

func (a *asideWords) held() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.text
}

// take empties the words.
func (a *asideWords) take() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.text
	a.text = ""
	if a.timer != nil {
		a.timer.Stop()
		a.timer = nil
	}
	return t
}

// unprompted reports whether s is between prompts, with one already
// behind it, and since when.
func (s *Session) unprompted() (since time.Time, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastActiveAt, s.activePrompts == 0 && s.sessionBaseline != nil
}

// aside takes one update of the agent's in. It returns the words that belong
// before this one: said between prompts and not in the chat yet, now that a
// reply streams that can carry them.
func (m *Manager) aside(s *Session, h UpdateHooks, plain, update map[string]any) string {
	if h.OnAside == nil || s.ThreadID != s.AlmaThreadID || s.requestThread() != s.ThreadID {
		return "" // a session of Alma's own (a summary, a probe), not a chat's
	}
	kind := str(update["sessionUpdate"])
	// A subagent's words are its parent's to report.
	if str(dig(update, "_meta", "claudeCode", "parentToolUseId")) != "" {
		return ""
	}
	text := ""
	if kind == "agent_message_chunk" && str(dig(update, "content", "type")) == "text" {
		text = str(dig(update, "content", "text"))
	}
	since, ok := s.unprompted()
	if !ok {
		if text != "" && h.streams != nil && h.streams() {
			if held := strings.TrimSpace(s.said.take()); held != "" {
				return held + "\n\n"
			}
		}
		return ""
	}
	claude := IsClaudeCodeAcp(s.Config.Command, s.Config.Args)
	a := &s.said
	switch {
	case text != "":
		// Nobody watches this chat: its turn ends at the reply on purpose,
		// and so do the words (TurnHooks.EndAtReply).
		if claude && m.d.EndAtReply != nil && m.d.EndAtReply(s.ThreadID) || !m.isCurrentSession(s) {
			return ""
		}
		now := m.d.Now()
		a.mu.Lock()
		if a.text == "" && !claude {
			last := since
			if a.tail.After(last) {
				last = a.tail
			}
			if now.Sub(last) < asideTail {
				a.tail = now
				a.mu.Unlock()
				return ""
			}
		}
		a.text += text
		a.mu.Unlock()
		m.asideLater(s, h, claude)
	case kind == "tool_call":
		// What it says after the call is a new paragraph.
		a.mu.Lock()
		if a.text != "" && !strings.HasSuffix(a.text, "\n\n") {
			a.text = strings.TrimRight(a.text, "\n") + "\n\n"
		}
		held := a.text != ""
		a.mu.Unlock()
		if held {
			m.asideLater(s, h, claude)
		}
	case speaks(update):
		if a.held() != "" {
			m.asideLater(s, h, claude)
		}
	case kind == "usage_update":
		if _, cost := update["cost"].(map[string]any); cost && a.held() != "" {
			go m.postAside(s, h, claude)
		}
	}
	return ""
}

// asideLater posts the words once the agent has been quiet long enough.
func (m *Manager) asideLater(s *Session, h UpdateHooks, claude bool) {
	d := asideQuiet
	if claude {
		d = asideQuietClaude
	}
	a := &s.said
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.timer != nil {
		a.timer.Stop()
	}
	a.timer = time.AfterFunc(d, func() { m.postAside(s, h, claude) })
}

// noAnswer is what Claude Code writes when a notice needs no answer.
const noAnswer = "No response requested."

func (m *Manager) postAside(s *Session, h UpdateHooks, claude bool) {
	a := &s.said
	a.post.Lock()
	defer a.post.Unlock()
	if _, ok := s.unprompted(); !ok {
		return // the reply that streams now takes them
	}
	held := a.take()
	text := strings.TrimSpace(held)
	if text == "" || text == noAnswer {
		return
	}
	if m.d.Redact != nil {
		text = m.d.Redact(text)
	}
	if h.OnAside(s.ThreadID, text) {
		m.d.Log("[ACP] %s spoke between prompts (%d bytes): added to the chat", s.Key, len(text))
		a.mu.Lock()
		a.tries = 0
		a.mu.Unlock()
		return
	}
	a.mu.Lock()
	a.tries++
	again := a.tries < asideTries
	if again {
		a.text = held + a.text
	} else {
		a.tries = 0
	}
	a.mu.Unlock()
	if !again {
		m.d.Log("[ACP] %s spoke between prompts (%d bytes): the chat did not take it", s.Key, len(text))
		return
	}
	m.asideLater(s, h, false)
}
