package turns

import (
	"crypto/sha256"
	"encoding/json"
	"strings"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// A model can get stuck issuing one tool call over and over: the same Bash
// command, each time with a new call ID and the same successful result,
// for hundreds of steps and across every auto-continue (Discord: Jerry, a
// single rm run 290 times in a row). It can also repeat a short multi-tool
// cycle. The guard keeps exact repeats, same-tool drift, and stable-result
// cycles separate so changing polling output and normal multi-tool work stay
// live. The count lives on the turn, so it carries over auto-continue.
// Mirrored by electron/repeatedToolCall.ts.
const repeatCallMax = 20

// A model can avoid the exact-call guard by changing a command or its
// arguments on every iteration. This looser backstop stops a turn that spends
// an entire budget on one tool without making progress.
const sameToolCallMax = 100

// The hard backstop needs repeated-result evidence too. A normal exploration
// can use one tool for a long time when each result is different.
const sameToolRepeatedResultMin = 64

// Exact cycles are strong evidence after three repetitions. When inputs drift
// but each cycle returns the same results, require eight cycles so ordinary
// polling and repeated multi-step work have room to progress.
const crossToolCycleMax = 8
const crossToolCycleRepeats = 3
const crossToolStableResultRepeats = 8
const crossToolHistoryMax = crossToolCycleMax * crossToolStableResultRepeats * 2

// repeatCallError is the error the turn fails with: no digits or network
// words, so the retry shell never takes it for a transient error.
type repeatCallReason string

const (
	repeatCallSameCall  repeatCallReason = "same-call"
	repeatCallSameTool  repeatCallReason = "same-tool"
	repeatCallCrossTool repeatCallReason = "cross-tool"
)

func repeatCallError(tool string, reason repeatCallReason) *nodebridge.TurnError {
	message := "The model kept making the same " + tool + " call with the same result without moving on, so the reply was stopped. Tell it what to do differently, or pick another model."
	if reason == repeatCallSameTool {
		message = "The model kept making " + tool + " calls without making progress, so the reply was stopped. Tell it what to do differently, or pick another model."
	} else if reason == repeatCallCrossTool {
		message = "The model kept repeating a multi-tool sequence without making progress, so the reply was stopped. Tell it what to do differently, or pick another model."
	}
	return &nodebridge.TurnError{
		Message: message,
		Name:    "RepeatedToolCallError",
	}
}

// repeatGuard watches a turn's finished tool calls, in order.
type repeatGuard struct {
	seen        map[string]bool // tool call IDs already counted
	finished    []finishedCall  // bounded tail for multi-tool cycle detection
	last        [32]byte        // hash of the previous finished call's key
	run         int             // how many finished calls in a row had that key
	lastTool    string          // the previous finished call's tool
	sameToolRun int             // how many finished calls in a row used that tool
	resultSet   map[[32]byte]struct{}
	repeated    int // repeated results in the current same-tool run
}

type finishedCall struct {
	tool   string
	key    [32]byte
	result [32]byte
}

// check returns the turn's error once one exact call has repeated
// repeatCallMax times in a row, one tool has consumed the looser backstop, or
// a multi-tool cycle has repeated without changing results.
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
		tool := repeatCallTool(p)
		in, _ := json.Marshal(p.Input)
		result := repeatCallResult(p)
		inputHash := repeatCallHash(string(in))
		resultHash := repeatCallHash(result)
		// Compose the call key from fixed-size summaries so a large output
		// never needs to be retained or joined into another key.
		keyHash := repeatCallHash(tool + "\x00" + string(inputHash[:]) + "\x00" + string(resultHash[:]))
		g.finished = append(g.finished, finishedCall{tool: tool, key: keyHash, result: resultHash})
		if len(g.finished) > crossToolHistoryMax {
			g.finished = g.finished[1:]
		}
		if g.run > 0 && keyHash == g.last {
			g.run++
		} else {
			g.last, g.run = keyHash, 1
		}
		if tool == g.lastTool {
			g.sameToolRun++
			if _, ok := g.resultSet[resultHash]; ok {
				g.repeated++
			} else {
				g.resultSet[resultHash] = struct{}{}
			}
		} else {
			g.lastTool, g.sameToolRun = tool, 1
			g.resultSet = map[[32]byte]struct{}{resultHash: {}}
			g.repeated = 0
		}
		if g.run >= repeatCallMax {
			return repeatCallError(tool, repeatCallSameCall)
		}
		if g.sameToolRun >= sameToolCallMax && g.repeated >= sameToolRepeatedResultMin {
			return repeatCallError(tool, repeatCallSameTool)
		}
		if hasCrossToolCycle(g.finished) {
			return repeatCallError(tool, repeatCallCrossTool)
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

// repeatCallResult is the call's state and result, without timings.
func repeatCallResult(p *ai.UIMessagePart) string {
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
	return p.State + "\x00" + string(out)
}

func repeatCallHash(value string) [32]byte { return sha256.Sum256([]byte(value)) }

func hasDistinctTools(calls []finishedCall) bool {
	seen := map[string]bool{}
	for _, call := range calls {
		seen[call.tool] = true
	}
	return len(seen) > 1
}

// hasCrossToolCycle detects a repeated multi-tool sequence at the tail of a
// turn. Exact call cycles need three repetitions. Cycles whose inputs drift
// need eight repetitions with the same result at every position.
func hasCrossToolCycle(calls []finishedCall) bool {
	for _, repeats := range []int{crossToolCycleRepeats, crossToolStableResultRepeats} {
		exact := repeats == crossToolCycleRepeats
		maxPeriod := len(calls) / repeats
		if maxPeriod > crossToolCycleMax {
			maxPeriod = crossToolCycleMax
		}
		for period := 2; period <= maxPeriod; period++ {
			start := len(calls) - period*repeats
			base := calls[start : start+period]
			if !hasDistinctTools(base) {
				continue
			}
			matches := true
			for repetition := 1; repetition < repeats && matches; repetition++ {
				for offset := 0; offset < period; offset++ {
					current := calls[start+repetition*period+offset]
					expected := base[offset]
					if current.tool != expected.tool || (exact && current.key != expected.key) || (!exact && current.result != expected.result) {
						matches = false
						break
					}
				}
			}
			if matches {
				return true
			}
		}
	}
	return false
}
