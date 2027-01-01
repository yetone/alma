package turns

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/provider"
)

func toolResultMsg(id, toolName string, size int) ai.ModelMessage {
	return ai.ModelMessage{
		Role: "tool",
		Parts: []ai.ModelPart{{
			Type:       "tool-result",
			ToolCallID: id,
			ToolName:   toolName,
			Output:     &provider.ToolResultOutput{Type: "text", Value: strings.Repeat("x", size)},
		}},
	}
}

func assistantCallMsg(id string) ai.ModelMessage {
	return ai.ModelMessage{
		Role: "assistant",
		Parts: []ai.ModelPart{{
			Type:       "tool-call",
			ToolCallID: id,
			ToolName:   "Bash",
			Input:      map[string]any{"command": "ls"},
		}},
	}
}

// historyWithResults builds a user/assistant/tool history with n tool results
// of the given size, mirroring a long tool-heavy turn.
func historyWithResults(n, size int) []ai.ModelMessage {
	msgs := []ai.ModelMessage{{Role: "user", Content: "go"}}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("call_%d", i)
		msgs = append(msgs, assistantCallMsg(id), toolResultMsg(id, "Bash", size))
	}
	return msgs
}

func TestPruneStaleToolResultsKeepsRecentVerbatim(t *testing.T) {
	const n = 10
	msgs := historyWithResults(n, 2000)
	out := pruneStaleToolResults(msgs)

	if len(out) != len(msgs) {
		t.Fatalf("message count changed: %d -> %d", len(msgs), len(out))
	}
	// The 4 oldest results (n - keepRecent) become placeholders, the last 6
	// stay verbatim.
	var resultIdx []int
	for i := range out {
		for _, p := range out[i].Parts {
			if p.Type == "tool-result" {
				resultIdx = append(resultIdx, i)
			}
		}
	}
	if len(resultIdx) != n {
		t.Fatalf("tool results lost: %d -> %d", n, len(resultIdx))
	}
	pruned, kept := 0, 0
	for k, idx := range resultIdx {
		p := out[idx].Parts[0]
		if k < n-toolPruneKeepRecent {
			if got := p.Output.Value.(string); got != toolPruneNote("Bash", 2000) {
				t.Errorf("result %d not pruned: %.60q", k, got)
			}
			pruned++
		} else {
			if got := p.Output.Value.(string); len(got) != 2000 {
				t.Errorf("recent result %d was pruned (len %d)", k, len(got))
			}
			kept++
		}
	}
	if pruned != n-toolPruneKeepRecent || kept != toolPruneKeepRecent {
		t.Errorf("pruned=%d kept=%d, want %d/%d", pruned, kept, n-toolPruneKeepRecent, toolPruneKeepRecent)
	}
}

func TestPruneStaleToolResultsDoesNotMutateInput(t *testing.T) {
	msgs := historyWithResults(9, 1000)
	// msgs[2] is the first tool-result message (after the user + assistant call).
	before := msgs[2].Parts[0].Output.Value.(string)
	_ = pruneStaleToolResults(msgs)
	if got := msgs[2].Parts[0].Output.Value.(string); got != before {
		t.Fatal("input message was mutated")
	}
}

func TestPruneStaleToolResultsLeavesSmallOutputs(t *testing.T) {
	// Below toolPruneMinChars: replaced by a placeholder that is nearly as
	// long, so it is not worth touching.
	msgs := historyWithResults(9, toolPruneMinChars-1)
	out := pruneStaleToolResults(msgs)
	for i := range out {
		for _, p := range out[i].Parts {
			if p.Type == "tool-result" {
				if got := p.Output.Value.(string); len(got) != toolPruneMinChars-1 {
					t.Fatalf("small result was rewritten: %.40q", got)
				}
			}
		}
	}
}

func TestPruneStaleToolResultsNoChangeReturnsSameSlice(t *testing.T) {
	msgs := historyWithResults(toolPruneKeepRecent, 5000)
	out := pruneStaleToolResults(msgs)
	if len(out) == 0 || &out[0] != &msgs[0] {
		t.Fatal("expected the input slice back when nothing is old enough to prune")
	}
}

func TestPruneStaleToolResultsIdempotent(t *testing.T) {
	msgs := historyWithResults(12, 800)
	once := pruneStaleToolResults(msgs)
	twice := pruneStaleToolResults(once)
	if len(once) != len(twice) {
		t.Fatalf("length changed on second prune")
	}
	for i := range once {
		for j := range once[i].Parts {
			a, b := once[i].Parts[j], twice[i].Parts[j]
			if a.Type == "tool-result" {
				if a.Output.Value != b.Output.Value {
					t.Fatalf("prune is not idempotent at message %d part %d", i, j)
				}
			}
		}
	}
}

// Appending a new tool result must not rewrite anything before the previous
// boundary: the prompt prefix stays byte-stable so provider prompt caching is
// preserved (issue #670).
func TestPruneStaleToolResultsPrefixStableAcrossAppend(t *testing.T) {
	msgs := historyWithResults(10, 900)
	first := pruneStaleToolResults(msgs)

	// Next step: model called the tool again.
	grown := append(append([]ai.ModelMessage(nil), msgs...),
		assistantCallMsg("call_extra"),
		toolResultMsg("call_extra", "Bash", 900),
	)
	second := pruneStaleToolResults(grown)

	// Every message before the last tool result that changed in the first
	// pass must be identical in the second pass.
	changedAt := -1
	for i := range msgs {
		diff := false
		for j := range msgs[i].Parts {
			if msgs[i].Parts[j].Type != "tool-result" {
				continue
			}
			if msgs[i].Parts[j].Output.Value != first[i].Parts[j].Output.Value {
				diff = true
			}
		}
		if diff {
			changedAt = i
		}
	}
	if changedAt < 0 {
		t.Fatal("first pass changed nothing")
	}
	for i := 0; i <= changedAt; i++ {
		if len(first[i].Parts) != len(second[i].Parts) {
			t.Fatalf("message %d shape changed", i)
		}
		for j := range first[i].Parts {
			a, b := first[i].Parts[j], second[i].Parts[j]
			if a.Type == "tool-result" && a.Output.Value != b.Output.Value {
				t.Fatalf("prefix not stable at message %d part %d", i, j)
			}
		}
	}
}

func TestPruneStaleToolResultsNonTextOutputUntouched(t *testing.T) {
	msgs := historyWithResults(9, 1000)
	// Structured output (not a plain string) must be left alone.
	msgs[2].Parts[0].Output = &provider.ToolResultOutput{
		Type:  "json",
		Value: map[string]any{"rows": strings.Repeat("y", 2000)},
	}
	out := pruneStaleToolResults(msgs)
	if _, ok := out[2].Parts[0].Output.Value.(map[string]any); !ok {
		t.Fatalf("structured tool output was rewritten to %T", out[2].Parts[0].Output.Value)
	}
}

func assistantCallMsgWithInput(id string, size int) ai.ModelMessage {
	return ai.ModelMessage{
		Role: "assistant",
		Parts: []ai.ModelPart{{
			Type:       "tool-call",
			ToolCallID: id,
			ToolName:   "Bash",
			Input:      map[string]any{"command": strings.Repeat("z", size)},
		}},
	}
}

func historyWithLargeInputs(n, size int) []ai.ModelMessage {
	msgs := []ai.ModelMessage{{Role: "user", Content: "go"}}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("call_%d", i)
		msgs = append(msgs, assistantCallMsgWithInput(id, size), toolResultMsg(id, "Bash", 10))
	}
	return msgs
}

func TestPruneStaleToolInputsKeepsRecentVerbatim(t *testing.T) {
	const n = 10
	msgs := historyWithLargeInputs(n, 1000)
	out := pruneStaleToolInputs(msgs)

	var idx []int
	for i := range out {
		for j := range out[i].Parts {
			if out[i].Parts[j].Type == "tool-call" {
				idx = append(idx, i)
			}
		}
	}
	if len(idx) != n {
		t.Fatalf("tool calls lost: %d -> %d", n, len(idx))
	}
	pruned, kept := 0, 0
	for k, mi := range idx {
		in := out[mi].Parts[0].Input
		if k < n-toolPruneKeepRecent {
			m, ok := in.(map[string]any)
			if !ok {
				t.Errorf("input %d not pruned to a map: %T", k, in)
				continue
			}
			if _, ok := m["_elided"]; !ok {
				t.Errorf("input %d has no _elided note: %v", k, m)
			}
			pruned++
		} else {
			if m, ok := in.(map[string]any); ok {
				if _, bad := m["_elided"]; bad {
					t.Errorf("recent input %d was pruned", k)
				}
			}
			if sz := toolInputSize(in); sz < 1000 {
				t.Errorf("recent input %d shrank to %d bytes", k, sz)
			}
			kept++
		}
	}
	if pruned != n-toolPruneKeepRecent || kept != toolPruneKeepRecent {
		t.Errorf("pruned=%d kept=%d, want %d/%d", pruned, kept, n-toolPruneKeepRecent, toolPruneKeepRecent)
	}
}

func TestPruneStaleToolInputsSmallUntouched(t *testing.T) {
	msgs := historyWithLargeInputs(9, 100) // JSON size ~116 < toolPruneMinChars
	out := pruneStaleToolInputs(msgs)
	for i := range out {
		for _, p := range out[i].Parts {
			if p.Type != "tool-call" {
				continue
			}
			if m, ok := p.Input.(map[string]any); ok {
				if _, bad := m["_elided"]; bad {
					t.Fatalf("small input at msg %d was rewritten", i)
				}
			}
		}
	}
}

func TestPruneStaleToolInputsDoesNotMutateInput(t *testing.T) {
	msgs := historyWithLargeInputs(9, 1000)
	before := toolInputSize(msgs[1].Parts[0].Input)
	_ = pruneStaleToolInputs(msgs)
	if after := toolInputSize(msgs[1].Parts[0].Input); after != before {
		t.Fatalf("input message was mutated: %d -> %d", before, after)
	}
}

func TestPruneStaleToolInputsNoChangeReturnsSameSlice(t *testing.T) {
	msgs := historyWithLargeInputs(toolPruneKeepRecent, 5000)
	out := pruneStaleToolInputs(msgs)
	if len(out) == 0 || &out[0] != &msgs[0] {
		t.Fatal("expected the input slice back when nothing is old enough to prune")
	}
}

func TestPruneStaleToolInputsIdempotent(t *testing.T) {
	msgs := historyWithLargeInputs(12, 800)
	once := pruneStaleToolInputs(msgs)
	twice := pruneStaleToolInputs(once)
	for i := range once {
		for j := range once[i].Parts {
			if once[i].Parts[j].Type != "tool-call" {
				continue
			}
			if toolInputSize(once[i].Parts[j].Input) != toolInputSize(twice[i].Parts[j].Input) {
				t.Fatalf("input prune is not idempotent at message %d part %d", i, j)
			}
		}
	}
}

func TestToolPrunePolicyFromSettings(t *testing.T) {
	// Default: half of the default auto-compact threshold (80%) = 0.4.
	if got := toolPrunePolicyFromSettings(nil).TriggerRatio; got != 0.4 {
		t.Fatalf("nil settings trigger = %v, want 0.4", got)
	}
	// The user's auto-compact threshold 40% -> trigger 0.2, so pruning fires
	// before compaction would.
	if got := toolPrunePolicyFromSettings(json.RawMessage(`{"enabled":true,"threshold":40}`)).TriggerRatio; got != 0.2 {
		t.Fatalf("threshold 40 trigger = %v, want 0.2", got)
	}

	t.Setenv("ALMA_TOOL_PRUNE_TRIGGER_RATIO", "0.7")
	t.Setenv("ALMA_TOOL_PRUNE_CLEAR_AT_LEAST_TOKENS", "2500")
	t.Setenv("ALMA_TOOL_PRUNE_EXCLUDE_TOOLS", "Bash, Read")
	pol := toolPrunePolicyFromSettings(nil)
	if pol.TriggerRatio != 0.7 || pol.ClearAtLeastTokens != 2500 {
		t.Fatalf("env knobs not read: %+v", pol)
	}
	if !pol.ExcludeTools["Bash"] || !pol.ExcludeTools["Read"] || len(pol.ExcludeTools) != 2 {
		t.Fatalf("exclude tools not split: %v", pol.ExcludeTools)
	}
	if pol.KeepRecent != toolPruneKeepRecent || pol.MinChars != toolPruneMinChars {
		t.Fatalf("defaults changed: %+v", pol)
	}

	t.Setenv("ALMA_TOOL_PRUNE_TRIGGER_RATIO", "abc")
	t.Setenv("ALMA_TOOL_PRUNE_CLEAR_AT_LEAST_TOKENS", "-3")
	t.Setenv("ALMA_TOOL_PRUNE_EXCLUDE_TOOLS", "")
	bad := toolPrunePolicyFromSettings(nil)
	if bad.TriggerRatio != 0.4 || bad.ClearAtLeastTokens != 0 || bad.ExcludeTools != nil {
		t.Fatalf("malformed env should keep defaults: %+v", bad)
	}
}

func TestPruneStaleToolContextExcludeTools(t *testing.T) {
	msgs := []ai.ModelMessage{{Role: "user", Content: "go"}}
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("call_%d", i)
		name := "Bash"
		if i%2 == 0 {
			name = "Read"
		}
		msgs = append(msgs,
			ai.ModelMessage{Role: "assistant", Parts: []ai.ModelPart{{Type: "tool-call", ToolCallID: id, ToolName: name, Input: map[string]any{"command": "ls"}}}},
			toolResultMsg(id, name, 2000))
	}
	pol := defaultToolPrunePolicy()
	pol.ExcludeTools = map[string]bool{"Bash": true}
	out := pruneStaleToolContext(msgs, pol)

	readPruned, bashPruned := 0, 0
	for i := range out {
		for _, p := range out[i].Parts {
			if p.Type != "tool-result" {
				continue
			}
			text, _ := p.Output.Value.(string)
			if !strings.HasPrefix(text, "[Older ") {
				continue
			}
			if p.ToolName == "Bash" {
				bashPruned++
			} else {
				readPruned++
			}
		}
	}
	if bashPruned != 0 {
		t.Fatalf("excluded tool was pruned %d time(s)", bashPruned)
	}
	if readPruned == 0 {
		t.Fatal("expected the non-excluded old results to be pruned")
	}
}

func TestPruneStaleToolContextClearAtLeast(t *testing.T) {
	msgs := historyWithResults(10, 1000)

	high := defaultToolPrunePolicy()
	high.ClearAtLeastTokens = 1 << 20 // unreachable
	if out := pruneStaleToolContext(msgs, high); &out[0] != &msgs[0] {
		t.Fatal("clear_at_least floor ignored: messages changed")
	}

	low := defaultToolPrunePolicy()
	low.ClearAtLeastTokens = 100 // the 4 oldest results free ~3.5k chars = ~900 tokens
	if out := pruneStaleToolContext(msgs, low); &out[0] == &msgs[0] {
		t.Fatal("expected pruning when the saving clears the floor")
	}
}

func TestToolPruneTrigger(t *testing.T) {
	msgs := historyWithResults(10, 2000)
	pol := defaultToolPrunePolicy()
	if pol.triggered(msgs, 1e9, 0) {
		t.Fatal("a huge window should not trigger pruning")
	}
	if !pol.triggered(msgs, 100, 0) {
		t.Fatal("a tiny window should trigger pruning")
	}
	if !defaultToolPrunePolicy().triggered(msgs, 0, 0) {
		t.Fatal("an unknown window should mean always on")
	}
	pol.TriggerRatio = 0
	if !pol.triggered(msgs, 1e9, 0) {
		t.Fatal("ratio 0 should mean always on")
	}
	// The fixed part (system prompt + active tool definitions) counts toward
	// the prompt: set the threshold just above the messages alone, then the
	// same window triggers once the fixed overhead is added.
	tiny := historyWithResults(toolPruneKeepRecent, 10)
	est := estimateMessagesTokens(tiny)
	window := float64(est+100) * 2 // threshold = est + 100 tokens
	pol.TriggerRatio = 0.5
	if pol.triggered(tiny, window, 0) {
		t.Fatal("messages alone are below the threshold, should not trigger")
	}
	if !pol.triggered(tiny, window, 200) {
		t.Fatal("fixed overhead should count toward the trigger")
	}
}
