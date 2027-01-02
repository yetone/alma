package herdr

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func codexApprovalScreen(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/codex-screens/" + name + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func strOf(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// The card asks what Codex 0.180 asks on its real screens, with its reason,
// the whole command or the whole names of the files, and every word of the
// choices. approvals.json says what each reads as; the phones' tests read
// the same one.
func TestCodexApprovalReads(t *testing.T) {
	b, err := os.ReadFile("testdata/codex-screens/approvals.json")
	if err != nil {
		t.Fatal(err)
	}
	var screens map[string]struct {
		Question, Command      string
		Detail, Files, Options []string
	}
	if err := json.Unmarshal(b, &screens); err != nil {
		t.Fatal(err)
	}
	if len(screens) < 8 {
		t.Fatalf("%d screens", len(screens))
	}
	for name, want := range screens {
		t.Run(name, func(t *testing.T) {
			p := ParsePrompt(codexApprovalScreen(t, name))
			if p == nil || p.Context == nil {
				t.Fatalf("no prompt read: %+v", p)
			}
			if got := strOf(p.Question); got != want.Question {
				t.Errorf("question %q", got)
			}
			if got := strings.Join(p.Context.Detail, "\n"); got != strings.Join(want.Detail, "\n") {
				t.Errorf("detail %q", got)
			}
			if got := strOf(p.Context.Command); got != want.Command {
				t.Errorf("command %q", got)
			}
			if got := strOf(p.Context.Raw); got != strings.Join(want.Files, "\n") {
				t.Errorf("files %q", got)
			}
			if p.Context.Clipped || !p.Context.Untitled || p.Context.Title != "" {
				t.Errorf("context %+v", p.Context)
			}
			var labels []string
			for _, o := range p.Options {
				labels = append(labels, o.Label)
			}
			if got := strings.Join(labels, "\n"); got != strings.Join(want.Options, "\n") {
				t.Errorf("choices %q", got)
			}
			if p.Cursor != 0 || !p.Cancel {
				t.Errorf("cursor %d, cancel %v", p.Cursor, p.Cancel)
			}
		})
	}
}

// A panel taller than the screen: what is left of it is the command, and
// the card says its start is missing.
func TestCodexApprovalTallerThanTheScreen(t *testing.T) {
	rows := strings.Split(codexApprovalScreen(t, "approve-long"), "\n")
	at := -1
	for i, r := range rows {
		if strings.HasPrefix(r, "  $ ") {
			at = i
		}
	}
	if at < 0 {
		t.Fatal("no command on the screen")
	}
	p := ParsePrompt(strings.Join(rows[at+1:], "\n"))
	if p == nil || p.Context == nil || p.Question != nil || !p.Context.Clipped || p.Context.Untitled ||
		strOf(p.Context.Command) != "chmod +x /tmp/script.sh && /tmp/script.sh --prefix /usr/local --with-everything" {
		t.Fatalf("cut in the command: %+v %+v", p, p.Context)
	}
	// Only the question is off the top.
	p = ParsePrompt(strings.Join(rows[at:], "\n"))
	if p == nil || p.Context == nil || p.Context.Clipped ||
		!strings.HasPrefix(strOf(p.Context.Command), "curl -s https://") {
		t.Fatalf("cut over the command: %+v %+v", p, p.Context)
	}
}

const codexHostChoices = "\n\n› 1. Yes, just this once (y)\n  2. Yes, and allow this host for this conversation (a)\n  3. No, and tell Codex what to do differently (esc)\n\n  Press enter to confirm or esc to cancel\n"

// A question over two rows, and one this version of Alma has not heard of.
func TestCodexApprovalOtherQuestions(t *testing.T) {
	p := ParsePrompt("• Working on it\n\n  Do you want to approve network access to\n  \"example.com\"?\n\n  Reason: 下载依赖需要访问\n  外网，沙箱里没有网络。\n\n  Thread: helper" + codexHostChoices)
	if p == nil || strOf(p.Question) != `Do you want to approve network access to "example.com"?` ||
		p.Context == nil || strings.Join(p.Context.Detail, "|") != "下载依赖需要访问外网，沙箱里没有网络。|Thread: helper" {
		t.Fatalf("network access: %+v %+v", p, p.Context)
	}
	// Read by its shape alone, as before: nothing of it is lost.
	p = ParsePrompt("• Working on it\n\n  Foo needs your approval.\n\n  Reason: because" + codexHostChoices)
	if p == nil || strOf(p.Question) != "Reason: because" || p.Context == nil ||
		!strings.Contains(strOf(p.Context.Raw), "Foo needs your approval.") {
		t.Fatalf("an unknown question: %+v %+v", p, p.Context)
	}
}

// Claude Code's approval is not Codex's, whatever its command says.
func TestCodexApprovalLeavesOthersAlone(t *testing.T) {
	s := "  Would you like to run the following command?\n\n  $ ls\n\n Do you want to proceed?\n ❯ 1. Yes\n   2. No, and tell Claude what to do differently (esc)\n"
	p := ParsePrompt(s)
	if p == nil || strOf(p.Question) != "Do you want to proceed?" {
		t.Fatalf("%+v", p)
	}
}

// The transcript's own call completes the command, and adds no heading of
// its own under a question that already names it.
func TestCodexApprovalAligned(t *testing.T) {
	p := ParsePrompt(codexApprovalScreen(t, "approve-run"))
	cmd := "rm -rf build && pnpm build:server 2>&1 | tail -20"
	p = AlignPrompt(p, []ToolCall{{ID: "1", Name: "Bash", Input: map[string]any{"command": cmd}}})
	if p == nil || p.Context == nil || p.Context.Title != "" || strOf(p.Context.Command) != cmd {
		t.Fatalf("%+v %+v", p, p.Context)
	}
}
