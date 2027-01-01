package turns

import (
	"encoding/json"
	"strings"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// A model can get stuck issuing one tool call over and over: the same Bash
// command, each time with a new call ID and the same successful result,
// for hundreds of steps and across every auto-continue (Discord: Jerry, a
// single rm run 290 times in a row). The guard stops the turn once the
// same call with the same result has finished repeatCallMax times in a
// row. Polling that sees its target change (a different output) is a new
// call, so it is left alone. The count lives on the turn, so it carries
// over auto-continue. Mirrored by electron/repeatedToolCall.ts.
const repeatCallMax = 20

// repeatCallError is the error the turn fails with: no digits or network
// words, so the retry shell never takes it for a transient error.
func repeatCallError(tool string) *nodebridge.TurnError {
	return &nodebridge.TurnError{
		Message: "The model kept making the same " + tool + " call with the same result without moving on, so the reply was stopped. Tell it what to do differently, or pick another model.",
		Name:    "RepeatedToolCallError",
	}
}

// repeatGuard watches a turn's finished tool calls, in order.
type repeatGuard struct {
	seen map[string]bool // tool call IDs already counted
	last string          // the previous finished call's key
	run  int             // how many finished calls in a row had that key
}

// check returns the turn's error once one call has repeated repeatCallMax
// times in a row.
func (g *repeatGuard) check(parts []ai.UIMessagePart) *nodebridge.TurnError {
	for i := range parts {
		p := &parts[i]
		if !isToolType(p.Type) || p.ToolCallID == "" || (p.State != ai.ToolStateOutputAvailable && p.State != ai.ToolStateOutputError) {
			continue
		}
		if g.seen == nil {
			g.seen = map[string]bool{}
		}
		if g.seen[p.ToolCallID] {
			continue
		}
		g.seen[p.ToolCallID] = true
		key, ok := repeatCallKey(p)
		if !ok {
			g.last, g.run = "", 0
			continue
		}
		if key == g.last {
			g.run++
		} else {
			g.last, g.run = key, 1
		}
		if g.run >= repeatCallMax {
			return repeatCallError(repeatCallTool(p))
		}
	}
	return nil
}

func repeatCallTool(p *ai.UIMessagePart) string {
	if p.Type == "dynamic-tool" && p.ToolName != "" {
		return p.ToolName
	}
	return strings.TrimPrefix(p.Type, "tool-")
}

// repeatCallKey is the call's tool, input and result, without the result's
// timings (Bash's durationMs, a finishedAt), which differ on every run.
// Returns ok=false when a succeeded call has neither input arguments nor a
// recorded output (e.g. an ACP adapter such as pi-acp omitting rawInput and
// rawOutput), so consecutive distinct calls are not collapsed into one key
// (GitHub: #1244).
func repeatCallKey(p *ai.UIMessagePart) (string, bool) {
	in, _ := json.Marshal(p.Input)
	var out []byte
	if p.State == ai.ToolStateOutputError {
		if p.ErrorText != nil {
			out = []byte(*p.ErrorText)
		}
	} else {
		out, _ = json.Marshal(p.Output)
		if (string(in) == "null" || string(in) == "{}") && (string(out) == "null" || string(out) == `""`) {
			return "", false
		}
		var obj map[string]any
		if json.Unmarshal(out, &obj) == nil && obj != nil {
			for k := range obj {
				if strings.HasSuffix(k, "Ms") || strings.HasSuffix(k, "At") {
					delete(obj, k)
				}
			}
			out, _ = json.Marshal(obj)
		}
	}
	return repeatCallTool(p) + "\x00" + string(in) + "\x00" + p.State + "\x00" + string(out), true
}
