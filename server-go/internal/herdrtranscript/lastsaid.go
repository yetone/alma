package herdrtranscript

import (
	"bytes"
	"context"
	"encoding/json"
	"time"
)

// lastSaidBytes is the most of a session's end ClaudeLastSaid reads.
const lastSaidBytes = 32 * mb

// ClaudeLastSaid is when the last user or assistant line of a Claude Code
// session was written, in ms; ok false when none is found. The file's own
// time doesn't say: Claude Code touches it hourly while the session is
// open, and adds lines about the session itself on opening and quitting.
func ClaudeLastSaid(path string) (ms float64, ok bool) {
	t := &Transcript{Path: path, Format: Claude}
	_, err := t.LinesBack(context.Background(), lastSaidBytes, func(line []byte) bool {
		if !bytes.Contains(line, userWord) && !bytes.Contains(line, agentWord) {
			return true
		}
		var e struct {
			Type      string    `json:"type"`
			IsMeta    bool      `json:"isMeta"`
			Timestamp time.Time `json:"timestamp"`
		}
		if json.Unmarshal(line, &e) != nil || e.IsMeta || (e.Type != "user" && e.Type != "assistant") || e.Timestamp.IsZero() {
			return true
		}
		ms, ok = float64(e.Timestamp.UnixMilli()), true
		return false
	})
	if err != nil {
		return 0, false
	}
	return ms, ok
}
