package acpsession

import (
	"bytes"
	"unicode/utf8"
)

// Keep the tail, where a long command usually prints its error.
const terminalLimit = 64 * 1024

type terminalTail struct {
	bytes.Buffer
	truncated bool
}

func (b *terminalTail) append(data string) {
	if len(data) > terminalLimit {
		data = data[len(data)-terminalLimit:]
		b.truncated = true
	}
	if excess := b.Len() + len(data) - terminalLimit; excess > 0 {
		b.Next(excess)
		b.truncated = true
	}
	b.WriteString(data)
}

func terminalData(u map[string]any) string {
	if delta := str(dig(u, "_meta", "terminal_output_delta", "data")); delta != "" {
		return delta
	}
	return str(dig(u, "_meta", "terminal_output", "data"))
}

// codex-acp may send all output before the exit packet, or on that packet.
// Work on observeUpdate's private copy. Both the callback and the stream must
// see the same result, even when there is no callback.
func (s *Session) mergeTerminalOutput(sessionID string, u map[string]any, redact func(string) string) bool {
	kind, id := str(u["sessionUpdate"]), str(u["toolCallId"])
	if (kind != "tool_call" && kind != "tool_call_update") || id == "" {
		return false
	}
	data := terminalData(u)
	done := u["status"] == "completed" || u["status"] == "failed"
	key := [2]string{sessionID, id}
	s.mu.Lock()
	if kind == "tool_call" {
		delete(s.terminalOutput, key)
	}
	tail := s.terminalOutput[key]
	if data != "" {
		if tail == nil {
			tail = &terminalTail{}
		}
		tail.append(data)
	}
	if done {
		delete(s.terminalOutput, key)
	} else if tail != nil {
		if s.terminalOutput == nil {
			s.terminalOutput = make(map[[2]string]*terminalTail)
		}
		s.terminalOutput[key] = tail
	}
	s.mu.Unlock()
	if !done || tail == nil {
		return false
	}

	// A final result can repeat or supersede the stream. Some commands only
	// have an exit code in rawOutput; keep that code alongside the text.
	raw := u["rawOutput"]
	obj, _ := rec(raw)
	if raw != nil && raw != "" && (obj == nil || objectText(obj) != "") {
		return false
	}
	text := blocksText(u["content"])
	if text == "" {
		for tail.Len() > 0 && !utf8.RuneStart(tail.Bytes()[0]) {
			tail.Next(1)
		}
		text = tail.String()
		if tail.truncated {
			text = "…\n" + text
		}
	} else if raw == nil {
		return false
	}
	if redact != nil {
		text = redact(text)
	}
	if obj != nil {
		obj["output"] = text
	} else {
		u["rawOutput"] = text
	}
	return true
}
