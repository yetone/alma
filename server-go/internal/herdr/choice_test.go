package herdr

import (
	"fmt"
	"strings"
	"testing"
)

func TestReadChoice(t *testing.T) {
	if c := ReadChoice("$ ls\nREADME.md"); c != nil {
		t.Fatalf("a shell asks: %+v", c)
	}
	c := ReadChoice(" ☐ Features\nWhich features should ship?\n❯ 1. [ ] Search\n  2. [✔] Sync\n  3. [ ] Type something\n  Submit")
	if c == nil || !c.Multi || c.Question != "Which features should ship?" {
		t.Fatalf("%+v", c)
	}
	want := "[{1 Search true false false} {2 Sync true true false} {3 Type something true false true}]"
	if got := fmt.Sprint(c.Options); got != want {
		t.Fatalf("options %s, want %s", got, want)
	}
	c = ReadChoice("Bash command\n\n  rm -rf build\n  Remove the build output\n\nDo you want to proceed?\n❯ 1. Yes\n  2. No, and tell Claude what to do differently (esc)")
	if c == nil || c.Multi || c.Question != "Do you want to proceed?" || len(c.Options) != 2 || c.Options[0].Label != "Yes" {
		t.Fatalf("%+v", c)
	}
	t.Logf("title %q detail %q code %q options %+v", c.Title, c.Detail, c.Code, c.Options)
}

// The user, 2027-01-01: Claude Code opens its usage-limit menu with a row of
// ▔ now, which was no rule to the reader: all the screen over the menu came
// along as what it was about, and the inbox's card hid the choices under it.
func TestReadChoiceUnderATopEdge(t *testing.T) {
	c := ReadChoice(strings.Join([]string{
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
	if c == nil || c.Question != "What do you want to do?" || len(c.Options) != 3 || c.Options[0].Label != "Stop and wait for limit to reset" {
		t.Fatalf("%+v", c)
	}
	if c.Title != "" || c.Detail != "" || c.Code != "" {
		t.Fatalf("the chat over the menu came along: %q, %q, %q", c.Title, c.Detail, c.Code)
	}
}
