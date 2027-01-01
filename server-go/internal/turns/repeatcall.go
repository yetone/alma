package turns

import (
	"encoding/json"
	"strings"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/jsjson"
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
//
// A call is "the same" by what it does, not by how it is labelled: a model
// re-wording Bash's `description` between identical commands is still one
// call (one grep ran 73 times in a turn, each with a fresh description,
// and the run never got past 1). repeatCallInput drops that field.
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
		key := repeatCallKey(p)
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

// repeatCallInput is the call's input without the fields that do not affect
// what it does. Bash's `description` only labels the call in the UI, so a
// model re-wording it between identical commands must not read as a new
// call. The result is a plain map, so encoding sorts the keys: the same
// input written with its keys in another order is the same call too.
func repeatCallInput(input any) any {
	switch in := input.(type) {
	case *jsjson.Object:
		if !in.Has("description") {
			return in
		}
		c := in.Clone()
		c.Delete("description")
		return c.ToMap()
	case map[string]any:
		if _, has := in["description"]; !has {
			return in
		}
		c := make(map[string]any, len(in))
		for k, v := range in {
			if k != "description" {
				c[k] = v
			}
		}
		return c
	}
	return input
}

// repeatCallKey is the call's tool, input and result, without the result's
// timings (Bash's durationMs, a finishedAt), which differ on every run.
func repeatCallKey(p *ai.UIMessagePart) string {
	in, _ := json.Marshal(repeatCallInput(p.Input))
	var out []byte
	if p.State == ai.ToolStateOutputError {
		if p.ErrorText != nil {
			out = []byte(*p.ErrorText)
		}
	} else {
		out, _ = json.Marshal(p.Output)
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
	return repeatCallTool(p) + "\x00" + string(in) + "\x00" + p.State + "\x00" + string(out)
}
