package turns

import (
	"strings"
	"time"

	"github.com/yetone/alma/server-go/ai"
)

const maxSubagentTransientRetries = 3

var subagentTransientBackoffBase = 1500 * time.Millisecond

// isSubagentTransientStreamFailure reports whether a subagent step failed due
// to a transient network, relay, or upstream gateway drop (such as mid-reply
// unexpected EOF, WebSocket pong timeout, TCP reset, or HTTP 502/503/504)
// where completed prior steps remain valid in memory and the interrupted step
// can be safely re-issued from lastPreparedMsgs.
func isSubagentTransientStreamFailure(failure any) bool {
	if failure == nil {
		return false
	}
	var msg string
	var code int
	if te := toTurnError(failure); te != nil {
		msg = te.Message + "\n" + te.ResponseBody
		code = te.StatusCode
	}
	if err, ok := failure.(error); ok {
		msg += "\n" + err.Error()
	}
	low := strings.ToLower(msg)
	if strings.Contains(low, "aborted") || strings.Contains(low, "invalid_api_key") || strings.Contains(low, "unauthorized") {
		return false
	}
	if code == 502 || code == 503 || code == 504 {
		return true
	}
	for _, needle := range []string{
		"unexpected eof",
		"connection lost mid-reply",
		"connection went silent",
		"no pong in",
		"econnreset",
		"connection reset by peer",
		"etimedout",
		"broken pipe",
		"socket hang up",
		"bad gateway",
		"service unavailable",
		"gateway timeout",
		"tls handshake timeout",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

// settledSubagentParts returns the UIMessage parts that belong strictly to
// completed steps, discarding any partial parts emitted by the interrupted
// step that is about to be retried.
func settledSubagentParts(last *ai.UIMessage, priorCommitted []ai.UIMessagePart, completedInAttempt int) []ai.UIMessagePart {
	if completedInAttempt <= 0 || last == nil || len(last.Parts) <= len(priorCommitted) {
		return priorCommitted
	}
	added := last.Parts[len(priorCommitted):]
	out := make([]ai.UIMessagePart, 0, len(priorCommitted)+len(added))
	out = append(out, priorCommitted...)

	stepStarts := 0
	for _, p := range added {
		if p.Type == "step-start" {
			stepStarts++
			if stepStarts > completedInAttempt {
				break
			}
		}
		if p.State == "streaming" || p.State == "input-streaming" {
			continue
		}
		out = append(out, p)
	}
	return out
}
