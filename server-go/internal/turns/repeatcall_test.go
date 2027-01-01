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

// A model re-wording the description between identical commands is the same
// call. Observed: one grep ran 73 times in a turn, each with a fresh
// description, and the guard's run never got past 1.
func TestRepeatGuardIgnoresDescription(t *testing.T) {
	const cmd = "grep -n target notes.txt"
	out := map[string]any{"stdout": "grep: notes.txt: No such file or directory", "exitCode": 0}
	part := func(id, description string) ai.UIMessagePart {
		return ai.UIMessagePart{
			Type: "tool-Bash", ToolCallID: id, State: ai.ToolStateOutputAvailable,
			Input:  map[string]any{"command": cmd, "description": description, "run_in_background": false},
			Output: out,
		}
	}
	var g repeatGuard
	var parts []ai.UIMessagePart
	for i := 0; i < repeatCallMax-1; i++ {
		parts = append(parts, part("d"+strconv.Itoa(i), "look for target, attempt "+strconv.Itoa(i)))
		if err := g.check(parts); err != nil {
			t.Fatalf("stopped after %d", i+1)
		}
	}
	err := g.check([]ai.UIMessagePart{part("d-last", "find the target again")})
	if err == nil || err.Name != "RepeatedToolCallError" || !strings.Contains(err.Message, "same Bash call") {
		t.Fatalf("re-worded descriptions escaped the guard: %+v", err)
	}

	// The same through the runtime shape: input decoded from JSON keeps its
	// key order in a jsjson.Object, which must not make a difference either.
	g = repeatGuard{}
	parts = nil
	for i := 0; i < repeatCallMax-1; i++ {
		input, decErr := jsjson.DecodeString(`{"command":"grep -n target notes.txt","description":"try ` + strconv.Itoa(i) + `","run_in_background":false}`)
		if decErr != nil {
			t.Fatal(decErr)
		}
		parts = append(parts, ai.UIMessagePart{Type: "tool-Bash", ToolCallID: "j" + strconv.Itoa(i), State: ai.ToolStateOutputAvailable, Input: input, Output: out})
		if err := g.check(parts); err != nil {
			t.Fatalf("runtime shape stopped after %d: %+v", i+1, err)
		}
	}
	input, _ := jsjson.DecodeString(`{"description":"once more","run_in_background":false,"command":"grep -n target notes.txt"}`)
	err = g.check([]ai.UIMessagePart{ai.UIMessagePart{Type: "tool-Bash", ToolCallID: "j-last", State: ai.ToolStateOutputAvailable, Input: input, Output: out}})
	if err == nil || err.Name != "RepeatedToolCallError" {
		t.Fatalf("runtime shape with other key order escaped the guard: %+v", err)
	}

	// The description is the only thing ignored: a different command under
	// one description is still a different call.
	g = repeatGuard{}
	parts = nil
	for i := 0; i < repeatCallMax*2; i++ {
		p := part("x"+strconv.Itoa(i), "read a note")
		p.Input = map[string]any{"command": "cat note-" + strconv.Itoa(i) + ".txt", "description": "read a note"}
		parts = append(parts, p)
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
