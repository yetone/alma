package turns

import (
	"testing"

	"github.com/yetone/alma/server-go/ai"
)

func TestSubagentCompactDue(t *testing.T) {
	n := func(v int) *int { return &v }
	step := func(in, out int) []*ai.StepResult {
		return []*ai.StepResult{{Usage: ai.Usage{InputTokens: n(in), OutputTokens: n(out)}}}
	}
	gate := &subagentCompactGate{ContextWindow: 40000, Threshold: 80, Overhead: 500}
	msgs := []ai.ModelMessage{ai.UserMessage("hello")}
	cases := []struct {
		name string
		g    *subagentCompactGate
		o    ai.PrepareStepOptions
		want bool
	}{
		{"no gate asks Node", nil, ai.PrepareStepOptions{StepNumber: 1, Steps: step(100, 20), Messages: msgs}, true},
		{"far under the trigger", gate, ai.PrepareStepOptions{StepNumber: 1, Steps: step(100, 20), Messages: msgs}, false},
		{"over the trigger", gate, ai.PrepareStepOptions{StepNumber: 2, Steps: step(9000, 30), Messages: msgs}, true},
		{"near the trigger asks Node", gate, ai.PrepareStepOptions{StepNumber: 2, Steps: step(7800, 0), Messages: msgs}, true},
		{"overflowed", &subagentCompactGate{ContextWindow: 40000, Threshold: 95, Overhead: 0}, ai.PrepareStepOptions{StepNumber: 2, Steps: step(8500, 0), Messages: msgs}, true},
		{"cached handoff prices full history", &subagentCompactGate{ContextWindow: 40000, Threshold: 80, Overhead: 7990},
			ai.PrepareStepOptions{StepNumber: 1, Steps: []*ai.StepResult{cachedToolHandoffStep()}, Messages: msgs}, true},
		{"no usage: the heuristic", gate, ai.PrepareStepOptions{StepNumber: 1, Steps: []*ai.StepResult{{}}, Messages: msgs}, false},
		{"no usage, big overhead", &subagentCompactGate{ContextWindow: 40000, Threshold: 80, Overhead: 7990}, ai.PrepareStepOptions{StepNumber: 1, Messages: msgs}, true},
		{"zero threshold is 80", &subagentCompactGate{ContextWindow: 40000, Overhead: 0}, ai.PrepareStepOptions{StepNumber: 1, Steps: step(100, 0), Messages: msgs}, false},
	}
	for _, c := range cases {
		if got := subagentCompactDue("t", c.g, c.o); got != c.want {
			t.Errorf("%s: due=%v, want %v", c.name, got, c.want)
		}
	}
}

func TestSubagentCompactGateExplicitReserve(t *testing.T) {
	n := func(v int) *int { return &v }
	usage := ai.Usage{InputTokens: n(575_000), OutputTokens: n(0)}
	explicit := &subagentCompactGate{ContextWindow: 606_784, OutputLimit: fptr(393_216), OutputReserve: 393_216, OutputExplicit: true, Threshold: 95}
	g := explicit.toCompactGate()
	if g.trigger() != 576_444 {
		t.Fatalf("explicit trigger=%v want 576444", g.trigger())
	}
	if v := g.decide(usage, nil); v.compact {
		t.Fatalf("explicit input-budget window double-subtracted the reserve: %+v", v)
	}
	// Without the flag the same window still reserves the 32k default.
	implicit := &subagentCompactGate{ContextWindow: 606_784, OutputLimit: fptr(393_216), Threshold: 95}
	g = implicit.toCompactGate()
	if g.trigger() != 574_784 {
		t.Fatalf("implicit trigger=%v want 574784", g.trigger())
	}
	if v := g.decide(usage, nil); !v.compact {
		t.Fatalf("implicit window should compact at 575k: %+v", v)
	}
}

func TestSubagentReactiveWindowExplicitReserve(t *testing.T) {
	gate := &subagentCompactGate{ContextWindow: 606_784, OutputLimit: fptr(393_216), OutputReserve: 393_216}
	if got := subagentReactiveWindow(gate, 1_103_946, 0); got != 545_138 {
		t.Fatalf("explicit reserve: got %v want 545138", got)
	}
	gate = &subagentCompactGate{ContextWindow: 1_000_000, OutputLimit: fptr(393_216)}
	if got := subagentReactiveWindow(gate, 1_103_946, 0); got != 938_354 {
		t.Fatalf("no explicit reserve: got %v want 938354", got)
	}
}

func TestSubagentNothingToCompact(t *testing.T) {
	n := func(v int) *int { return &v }
	f := func(v float64) *float64 { return &v }
	over := []*ai.StepResult{{Usage: ai.Usage{InputTokens: n(9000), OutputTokens: n(30)}}}
	under := []*ai.StepResult{{Usage: ai.Usage{InputTokens: n(100), OutputTokens: n(30)}}}
	gate := &subagentCompactGate{ContextWindow: 40000, Threshold: 80, Overhead: 500, KeepRecent: f(4)}
	oneTurn := []ai.ModelMessage{ai.UserMessage("task"), ai.AssistantMessage("working"), ai.UserMessage("more")}
	var many []ai.ModelMessage
	for i := 0; i < 8; i++ {
		many = append(many, ai.UserMessage("turn"), ai.AssistantMessage("reply"))
	}
	cases := []struct {
		name string
		g    *subagentCompactGate
		o    ai.PrepareStepOptions
		want bool
	}{
		{"within the kept turns", gate, ai.PrepareStepOptions{StepNumber: 3, Steps: over, Messages: oneTurn}, true},
		{"zero keepRecent is 4", &subagentCompactGate{ContextWindow: 40000, Threshold: 80, Overhead: 500, KeepRecent: f(0)}, ai.PrepareStepOptions{StepNumber: 3, Steps: over, Messages: oneTurn}, true},
		{"older turns to compact ask Node", gate, ai.PrepareStepOptions{StepNumber: 3, Steps: over, Messages: many}, false},
		{"under the trigger", gate, ai.PrepareStepOptions{StepNumber: 3, Steps: under, Messages: oneTurn}, false},
		{"no keepRecent asks Node", &subagentCompactGate{ContextWindow: 40000, Threshold: 80, Overhead: 500}, ai.PrepareStepOptions{StepNumber: 3, Steps: over, Messages: oneTurn}, false},
		{"no gate", nil, ai.PrepareStepOptions{StepNumber: 3, Steps: over, Messages: oneTurn}, false},
	}
	for _, c := range cases {
		if got := subagentNothingToCompact("t", c.g, c.o); got != c.want {
			t.Errorf("%s: nothing=%v, want %v", c.name, got, c.want)
		}
	}
}
