package turns

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
)

func bashPart(id, cmd, stdout string, ms int) ai.UIMessagePart {
	return ai.UIMessagePart{
		Type: "tool-Bash", ToolCallID: id, State: ai.ToolStateOutputAvailable,
		Input:  map[string]any{"command": cmd},
		Output: map[string]any{"stdout": stdout, "exitCode": 0, "durationMs": ms},
	}
}

func readPart(id, path, content string) ai.UIMessagePart {
	return ai.UIMessagePart{
		Type: "tool-Read", ToolCallID: id, State: ai.ToolStateOutputAvailable,
		Input: map[string]any{"path": path}, Output: map[string]any{"content": content},
	}
}

func TestRepeatGuard(t *testing.T) {
	var g repeatGuard
	var parts []ai.UIMessagePart
	for i := 0; i < repeatCallMax-1; i++ {
		parts = append(parts, bashPart("c"+strconv.Itoa(i), "rm -f out.txt", "", 10+i))
		if err := g.check(parts); err != nil {
			t.Fatalf("stopped after %d", i+1)
		}
	}
	// The same snapshot again (a later stream event): nothing counted twice.
	if err := g.check(parts); err != nil {
		t.Fatal("recounted")
	}
	// Across an auto-continue: a new stream's parts only.
	err := g.check([]ai.UIMessagePart{bashPart("next", "rm -f out.txt", "", 3)})
	if err == nil || err.Name != "RepeatedToolCallError" || !strings.Contains(err.Message, "same Bash call") {
		t.Fatalf("%+v", err)
	}
	if strings.ContainsAny(err.Message, "0123456789") {
		t.Fatal("digits in", err.Message)
	}
}

func TestRepeatGuardLeavesChangingInputsForOneTool(t *testing.T) {
	var g repeatGuard
	for i := 0; i < sameToolCallMax*2; i++ {
		if err := g.check([]ai.UIMessagePart{bashPart("drift"+strconv.Itoa(i), "echo "+strconv.Itoa(i), "result "+strconv.Itoa(i), 1)}); err != nil {
			t.Fatalf("stopped at %d", i+1)
		}
	}
	if g.repeated != 0 {
		t.Fatalf("changing results counted as repeated: %d", g.repeated)
	}
}

func TestRepeatGuardStopsChangingInputsWithRepeatedResults(t *testing.T) {
	var g repeatGuard
	for i := 0; i < sameToolCallMax-1; i++ {
		if err := g.check([]ai.UIMessagePart{bashPart("stable"+strconv.Itoa(i), "echo "+strconv.Itoa(i), "same "+strconv.Itoa(i%5), 1)}); err != nil {
			t.Fatalf("stopped after %d", i+1)
		}
	}
	err := g.check([]ai.UIMessagePart{bashPart("stable-last", "echo final", "same 0", 1)})
	if err == nil || !strings.Contains(err.Message, "making Bash calls without making progress") {
		t.Fatalf("%+v", err)
	}
}

func TestRepeatGuardAllowsLongDistinctReadExploration(t *testing.T) {
	var g repeatGuard
	for i := 0; i < sameToolCallMax*2; i++ {
		p := ai.UIMessagePart{
			Type: "tool-Read", ToolCallID: "read" + strconv.Itoa(i), State: ai.ToolStateOutputAvailable,
			Input:  map[string]any{"path": "file-" + strconv.Itoa(i) + ".ts"},
			Output: map[string]any{"content": "content " + strconv.Itoa(i)},
		}
		if err := g.check([]ai.UIMessagePart{p}); err != nil {
			t.Fatalf("read exploration stopped at %d: %v", i+1, err)
		}
	}
}

func TestRepeatGuardResetsSameToolBudget(t *testing.T) {
	var g repeatGuard
	for i := 0; i < sameToolCallMax-1; i++ {
		if err := g.check([]ai.UIMessagePart{bashPart("before"+strconv.Itoa(i), "echo "+strconv.Itoa(i), "result "+strconv.Itoa(i), 1)}); err != nil {
			t.Fatalf("stopped before reset after %d", i+1)
		}
	}
	write := ai.UIMessagePart{Type: "tool-Write", ToolCallID: "write", State: ai.ToolStateOutputAvailable, Input: map[string]any{"path": "out.txt"}, Output: map[string]any{}}
	if err := g.check([]ai.UIMessagePart{write}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < sameToolCallMax-1; i++ {
		if err := g.check([]ai.UIMessagePart{bashPart("after"+strconv.Itoa(i), "echo "+strconv.Itoa(i), "result "+strconv.Itoa(i), 1)}); err != nil {
			t.Fatalf("stopped after reset at %d", i+1)
		}
	}
}

func TestRepeatGuardStopsExactCrossToolCycle(t *testing.T) {
	var g repeatGuard
	for i := 0; i < crossToolCycleRepeats-1; i++ {
		parts := []ai.UIMessagePart{
			bashPart("cycle-bash-"+strconv.Itoa(i), "git status --short", "clean", 1),
			readPart("cycle-read-"+strconv.Itoa(i), "README.md", "title"),
		}
		if err := g.check(parts); err != nil {
			t.Fatalf("stopped after %d cycle(s): %v", i+1, err)
		}
	}
	err := g.check([]ai.UIMessagePart{
		bashPart("cycle-bash-last", "git status --short", "clean", 1),
		readPart("cycle-read-last", "README.md", "title"),
	})
	if err == nil || !strings.Contains(err.Message, "multi-tool sequence") || strings.ContainsAny(err.Message, "0123456789") {
		t.Fatalf("%+v", err)
	}
}

func TestRepeatGuardStopsStableCrossToolCycleWithDriftingInputs(t *testing.T) {
	var g repeatGuard
	for i := 0; i < crossToolStableResultRepeats-1; i++ {
		parts := []ai.UIMessagePart{
			bashPart("stable-bash-"+strconv.Itoa(i), "git status --path "+strconv.Itoa(i), "clean", 1),
			readPart("stable-read-"+strconv.Itoa(i), "file-"+strconv.Itoa(i), "same"),
		}
		if err := g.check(parts); err != nil {
			t.Fatalf("stopped after %d cycle(s): %v", i+1, err)
		}
	}
	err := g.check([]ai.UIMessagePart{
		bashPart("stable-bash-last", "git status --path final", "clean", 1),
		readPart("stable-read-last", "file-final", "same"),
	})
	if err == nil || !strings.Contains(err.Message, "multi-tool sequence") {
		t.Fatalf("%+v", err)
	}
}

func TestRepeatGuardLeavesProgressingMultiToolWorkAlone(t *testing.T) {
	var g repeatGuard
	for i := 0; i < 610; i++ {
		parts := []ai.UIMessagePart{
			bashPart("normal-bash-"+strconv.Itoa(i), "git status --path "+strconv.Itoa(i), "changed "+strconv.Itoa(i), 1),
			readPart("normal-read-"+strconv.Itoa(i), "file-"+strconv.Itoa(i), "line "+strconv.Itoa(i)),
		}
		if err := g.check(parts); err != nil {
			t.Fatalf("progressing work stopped at cycle %d: %v", i, err)
		}
	}
}

// The public #547 report gives the count and representative Bash command
// families, but not the private raw parts payload. Keep the same redacted
// incident shape here so the Node and Go guards both replay it.
func reported547Replay() []ai.UIMessagePart {
	parts := make([]ai.UIMessagePart, 0, 610)
	for i := 0; i < 610; i++ {
		target := 1
		if i%2 != 0 {
			target = 2
		}
		var command, stdout string
		switch i % 3 {
		case 0:
			command = fmt.Sprintf(`alma lead read %d --limit 400 2>&1 | grep -c "PASS"`, target)
			stdout = "0"
		case 1:
			if i%4 == 1 {
				command = `alma lead status 2>&1 | grep -c "done"`
			} else {
				command = "alma lead status 2>&1 | tail -2"
			}
			stdout = "idle"
		default:
			command = fmt.Sprintf("alma lead read %d --limit 400 2>&1 | sed -n '%dp'", target, 600-(i%17))
			stdout = fmt.Sprintf("line %d", i%17)
		}
		parts = append(parts, bashPart(fmt.Sprintf("issue-547-%d", i), command, stdout, 1+i%9))
	}
	return parts
}

func TestRepeatGuardReplaysPublic547Incident(t *testing.T) {
	parts := reported547Replay()
	var g repeatGuard
	stoppedAt := -1
	for end := 1; end <= len(parts); end++ {
		if g.check(parts[:end]) != nil {
			stoppedAt = end
			break
		}
	}
	if len(parts) != 610 || stoppedAt != sameToolCallMax {
		t.Fatalf("parts=%d stoppedAt=%d", len(parts), stoppedAt)
	}
}

func TestRepeatGuardLeavesChangingResultsAlone(t *testing.T) {
	var g repeatGuard
	var parts []ai.UIMessagePart
	for i := 0; i < repeatCallMax*2; i++ {
		// Polling whose output moves on.
		parts = append(parts, bashPart("p"+strconv.Itoa(i), "gh run view", "step "+strconv.Itoa(i), 5))
		// Unfinished calls never count.
		parts = append(parts, ai.UIMessagePart{Type: "tool-Bash", ToolCallID: "s" + strconv.Itoa(i), State: "input-available", Input: map[string]any{"command": "ls"}})
	}
	if err := g.check(parts); err != nil {
		t.Fatal(err)
	}
	// Another call in between breaks the run.
	g = repeatGuard{}
	parts = nil
	for i := 0; i < repeatCallMax*2; i++ {
		cmd := "rm -f out.txt"
		if i%(repeatCallMax-1) == 0 {
			cmd = "ls"
		}
		parts = append(parts, bashPart("r"+strconv.Itoa(i), cmd, "", 1))
	}
	if err := g.check(parts); err != nil {
		t.Fatal(err)
	}
}

func TestHasFinishedStep(t *testing.T) {
	text := ai.UIMessagePart{Type: "text", Text: "Writing the file now"}
	streaming := ai.UIMessagePart{Type: "tool-Write", ToolCallID: "w", State: "input-streaming"}
	if hasFinishedStep([]ai.UIMessagePart{text, streaming}) {
		t.Fatal("a half-written reply is no step")
	}
	if !hasFinishedStep([]ai.UIMessagePart{text, bashPart("b", "ls", "", 1)}) {
		t.Fatal("a finished call is a step")
	}
	failed := ai.UIMessagePart{Type: "tool-Write", ToolCallID: "w", State: ai.ToolStateOutputError}
	if !hasFinishedStep([]ai.UIMessagePart{failed}) {
		t.Fatal("a failed call is a step too")
	}
}
