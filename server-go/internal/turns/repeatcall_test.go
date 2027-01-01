package turns

import (
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/jsjson"
)

func bashPart(id, cmd, stdout string, ms int) ai.UIMessagePart {
	return ai.UIMessagePart{
		Type: "tool-Bash", ToolCallID: id, State: ai.ToolStateOutputAvailable,
		Input:  map[string]any{"command": cmd},
		Output: map[string]any{"stdout": stdout, "exitCode": 0, "durationMs": ms},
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

func TestRepeatGuardIgnoresEmptyInputAndMissingOutput(t *testing.T) {
	cases := []struct {
		name string
		part ai.UIMessagePart
	}{
		{"lowercase bash empty obj + JSNull", ai.UIMessagePart{Type: "tool-bash", State: ai.ToolStateOutputAvailable, Input: jsjson.NewObject(), Output: ai.JSNull}},
		{"capitalized Bash empty map + nil", ai.UIMessagePart{Type: "tool-Bash", State: ai.ToolStateOutputAvailable, Input: map[string]any{}, Output: nil}},
		{"empty obj + empty string", ai.UIMessagePart{Type: "tool-bash", State: ai.ToolStateOutputAvailable, Input: map[string]any{}, Output: ""}},
		{"nil input + nil output", ai.UIMessagePart{Type: "tool-bash", State: ai.ToolStateOutputAvailable, Input: nil, Output: nil}},
		{"dynamic-tool bash", ai.UIMessagePart{Type: "dynamic-tool", ToolName: "bash", State: ai.ToolStateOutputAvailable, Input: jsjson.NewObject(), Output: ai.JSNull}},
		{"dynamic-tool Bash", ai.UIMessagePart{Type: "dynamic-tool", ToolName: "Bash", State: ai.ToolStateOutputAvailable, Input: map[string]any{}, Output: nil}},
	}
	for _, c := range cases {
		var g repeatGuard
		parts := make([]ai.UIMessagePart, repeatCallMax+10)
		for i := range parts {
			p := c.part
			p.ToolCallID = "e" + strconv.Itoa(i)
			parts[i] = p
		}
		if err := g.check(parts); err != nil {
			t.Errorf("%s: tripped on unobservable calls: %+v", c.name, err)
		}
	}
}

func TestRepeatGuardEmptyCallBreaksStreakButKeepsRealLoops(t *testing.T) {
	// An unobservable call between two streaks of 19 real calls breaks the streak.
	var g repeatGuard
	var parts []ai.UIMessagePart
	for i := 0; i < repeatCallMax-1; i++ {
		parts = append(parts, bashPart("a"+strconv.Itoa(i), "rm -f out.txt", "", 1))
	}
	parts = append(parts, ai.UIMessagePart{Type: "tool-bash", ToolCallID: "empty", State: ai.ToolStateOutputAvailable, Input: jsjson.NewObject(), Output: ai.JSNull})
	for i := 0; i < repeatCallMax-1; i++ {
		parts = append(parts, bashPart("b"+strconv.Itoa(i), "rm -f out.txt", "", 1))
	}
	if err := g.check(parts); err != nil {
		t.Fatalf("empty call did not break streak: %+v", err)
	}

	// Explicit input with missing output still trips at repeatCallMax.
	g = repeatGuard{}
	var withInput []ai.UIMessagePart
	for i := 0; i < repeatCallMax; i++ {
		withInput = append(withInput, ai.UIMessagePart{
			Type: "tool-bash", ToolCallID: "i" + strconv.Itoa(i), State: ai.ToolStateOutputAvailable,
			Input: map[string]any{"command": "printf same"}, Output: ai.JSNull,
		})
	}
	if err := g.check(withInput); err == nil || err.Name != "RepeatedToolCallError" {
		t.Fatalf("expected trip with explicit input, got %+v", err)
	}

	// Empty input with repeated non-empty output still trips at repeatCallMax.
	g = repeatGuard{}
	var withOutput []ai.UIMessagePart
	for i := 0; i < repeatCallMax; i++ {
		withOutput = append(withOutput, ai.UIMessagePart{
			Type: "tool-status", ToolCallID: "o" + strconv.Itoa(i), State: ai.ToolStateOutputAvailable,
			Input: map[string]any{}, Output: map[string]any{"ok": true},
		})
	}
	if err := g.check(withOutput); err == nil || err.Name != "RepeatedToolCallError" {
		t.Fatalf("expected trip with non-empty output, got %+v", err)
	}

	// Repeated errors with empty input still trip at repeatCallMax.
	g = repeatGuard{}
	errMsg := "command failed"
	var errParts []ai.UIMessagePart
	for i := 0; i < repeatCallMax; i++ {
		errParts = append(errParts, ai.UIMessagePart{
			Type: "tool-bash", ToolCallID: "err" + strconv.Itoa(i), State: ai.ToolStateOutputError,
			Input: map[string]any{}, ErrorText: &errMsg,
		})
	}
	if err := g.check(errParts); err == nil || err.Name != "RepeatedToolCallError" {
		t.Fatalf("expected trip on repeated errors, got %+v", err)
	}
}
