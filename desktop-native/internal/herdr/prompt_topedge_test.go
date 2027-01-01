package herdr

import (
	"slices"
	"strings"
	"testing"
)

// Claude Code opens a panel with a row of ▔ now (the user, 2027-01-01). It
// was no rule to the reader, so the chat over the usage-limit menu read as
// what the menu was about.
func TestPromptUnderATopEdge(t *testing.T) {
	p := ParsePrompt(strings.Join([]string{
		"⏺ The three releases are out and checked.",
		"",
		"> Continue",
		"  ⎿  You've hit your weekly limit · resets Jan 7 at 2pm",
		"",
		"✻ Cogitated for 3s · done 6:56 PM",
		strings.Repeat("▔", 60),
		"  What do you want to do?",
		"",
		"  ❯ 1. Stop and wait for limit to reset",
		"    2. Wait here, then continue automatically at Jan 7 at 2pm",
		"    3. Switch to usage credits",
		"",
		"  enter to confirm · esc to cancel",
	}, "\n"))
	if p == nil || derefStr(p.Question) != "What do you want to do?" || len(p.Options) != 3 {
		t.Fatalf("%+v", p)
	}
	if p.Context != nil {
		t.Fatalf("the chat over the menu came along: %+v", *p.Context)
	}
	p = ParsePrompt(strings.Join([]string{
		"⏺ The three releases are out and checked.",
		strings.Repeat("▔", 60),
		" Bash command",
		" Remove the build folder",
		strings.Repeat("╌", 60),
		" │ rm -rf build",
		strings.Repeat("╌", 60),
		" Do you want to proceed?",
		" ❯ 1. Yes",
		"   2. No",
		"",
		" Esc to cancel",
	}, "\n"))
	if p == nil || derefStr(p.Question) != "Do you want to proceed?" || p.Context == nil {
		t.Fatalf("%+v", p)
	}
	if c := p.Context; c.Title != "Bash command" || c.Clipped || derefStr(c.Command) != "rm -rf build" || !slices.Equal(c.Detail, []string{"Remove the build folder"}) {
		t.Fatalf("%+v", *c)
	}
}
