package acpsession

import (
	"slices"
	"strings"
)

const (
	maxTerminalCalls = 32
	maxTerminalBytes = 16 << 10
)

type terminalTail struct {
	sessionID, callID, text string
}

// Codex identifies a terminal by its tool call ID. Never attribute another
// terminal's output or exit status to this call.
func terminalField(u map[string]any, key string) map[string]any {
	field, _ := rec(dig(u, "_meta", key))
	if id := field["terminal_id"]; id != nil && id != "" && id != str(u["toolCallId"]) {
		return nil
	}
	return field
}

func terminalChunk(u map[string]any) string {
	key := "terminal_output_delta"
	if dig(u, "_meta", key) == nil {
		key = "terminal_output"
	}
	return str(terminalField(u, key)["data"])
}

func boundedTail(text string) string {
	if len(text) <= maxTerminalBytes {
		return text
	}
	// Drop the partial first line (possibly even a partial UTF-8 rune).
	// Retain a marker so clipped output isn't reported as empty.
	start := len(text) - maxTerminalBytes
	if text[start-1] != '\n' {
		line := strings.IndexByte(text[start:], '\n')
		if line < 0 {
			return "…"
		}
		start += line + 1
	}
	if jsTrim(text[start:]) == "" {
		return "…\n"
	}
	return strings.Clone(text[start:])
}

// Codex doesn't resend streamed bytes at terminal_exit. Keep only output
// (never input) until the call ends, including on metadata-only ticks.
func (s *Session) terminalText(sessionID string, u map[string]any) string {
	kind := str(u["sessionUpdate"])
	if kind != "tool_call" && kind != "tool_call_update" {
		return ""
	}
	id, status := str(u["toolCallId"]), str(u["status"])
	data := terminalChunk(u)
	running := status == "" || status == "pending" || status == "in_progress"
	if id == "" || (running && data == "" && kind != "tool_call") {
		return boundedTail(data)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, tail := range s.terminalTails {
		if tail.sessionID == sessionID && tail.callID == id {
			if kind != "tool_call" && (running || status == "failed") && len(data) <= maxTerminalBytes {
				data = tail.text + data
			}
			s.terminalTails = slices.Delete(s.terminalTails, i, i+1)
			break
		}
	}
	data = boundedTail(data)
	if running && data != "" && !s.disposed {
		if len(s.terminalTails) == maxTerminalCalls {
			s.terminalTails = slices.Delete(s.terminalTails, 0, 1)
		}
		s.terminalTails = append(s.terminalTails, terminalTail{sessionID, id, data})
	}
	return data
}
