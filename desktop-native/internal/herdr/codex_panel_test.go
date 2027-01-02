package herdr

import (
	"strings"
	"testing"
)

// The screens are Codex 0.180.0's own, one for each command (its box reads
// "› Ask Codex to do anything" at rest).

// codexBefore is screen as it was with row the last of the talk.
func codexBefore(t *testing.T, screen, row string) string {
	t.Helper()
	i := strings.LastIndex(screen, row)
	if i < 0 {
		t.Fatalf("no %q on the screen", row)
	}
	rule := strings.Repeat("─", 100)
	return screen[:i] + row + "\n\n\n" + rule + "\n› Ask Codex to do anything\n" + rule + "\n  GPT-6 Sol default fast · /w · hello\n"
}

func TestCodexShown(t *testing.T) {
	const ran = "• Service tier set to default"
	for _, c := range []struct{ screen, command, last, want string }{
		{"status", "/status", "  Worked for <1s • 10:51 AM", `>_ Session status  v0.180.0

 Overview   Configuration   Session

Model:               GPT-6 Sol (reasoning medium, summaries auto)
Token usage:         12 total  (10 input + 2 output)
Context window:      [████████████████████] 100% left (12 used / 258K)
Limits:              not available for this account`},
		// Panels of a narrow pane wrap, and end in the keys alone.
		{"narrow-status", "/status", "  Worked for <1s • 11:04 AM", `>_ Session status  v0.180.0

 Overview   Configuration   Session

Model:           GPT-6 Sol (reasoning
                 medium, summaries auto)
Token usage:     12 total  (10 input + 2
                 output)
Context window:  100% left (12 used /
                 258K)
Limits:          not available for this
                 account`},
		// At work the talk goes on over the panel.
		{"status-working", "/status", "› run the command please", `>_ Session status  v0.180.0

 Overview   Configuration   Session

Model:               GPT-6 Sol (reasoning medium, summaries auto)
Token usage:         0 total  (0 input + 0 output)
Limits:              not available for this account`},
		{"warnings", "/warnings", "dev/tmp-ux/cxq/work", "Warnings\nNo warnings"},
		// Printed over the input box, under the command's name or a mark.
		{"mcp", "/mcp", "  Worked for <1s • 10:51 AM", "🔌  MCP Tools\n\n  • codex_tui: connected (13 tools)\n\n  Use /mcp verbose for tools and resources."},
		{"ps", "/ps", "  Use /mcp verbose for tools and resources.", "Background terminals\n\n  • No background terminals running."},
		{"nosuch", "/nosuch", "  Worked for <1s • 10:55 AM", `Unrecognized command '/nosuch'. Type "/" for a list of supported commands.`},
		{"vim", "/vim", "  Worked for <1s • 10:55 AM", "Vim mode enabled."},
		// A list to pick from is asked about, and what stands over the talk or
		// beside it is the terminal's.
		{"permissions", "/permissions", ran, ""},
		{"skills", "/skills", ran, ""},
		{"copy", "/copy", "  Worked for <1s • 10:55 AM", ""},
		{"presets", "/presets", "", ""},
		{"working-diff", "/diff", "", ""},
		{"side", "/side", "", ""},
		{"resume", "/resume", "", ""},
	} {
		after := codexScreen(t, c.screen+".txt")
		before := codexBefore(t, after, c.last)
		got := CodexShown(before, after, c.command)
		if strings.TrimSpace(strings.ReplaceAll(got, "\n\n", "\n")) != strings.TrimSpace(strings.ReplaceAll(c.want, "\n\n", "\n")) {
			t.Errorf("%s:\n%s\n-- want\n%s", c.screen, got, c.want)
		}
		if got := CodexShown(before, before, c.command); got != "" && c.last != "" {
			t.Errorf("%s: with nothing new: %q", c.screen, got)
		}
	}
	// The panel a command opened stays until the next message: the screen at
	// rest is older than what was printed since, which isn't the panel's.
	after := codexScreen(t, "status.txt")
	if got := CodexShown("", after, "/status"); got != "" {
		t.Errorf("no screen from before: %q", got)
	}
}

func TestCodexPanelAsks(t *testing.T) {
	for name, want := range map[string]bool{
		"approval": true, "approve-run": true, "approve-narrow": true, "model": true, "permissions": true, "skills": true, "export": true,
		"status": false, "hooks": false, "experimental": false, "persistent": false, "rename": false, "subagents": false, "theme": false, "statusline": false,
	} {
		s := codexScreen(t, name+".txt")
		if got := CodexPanelAsks(s, ParsePrompt(PromptStripAnsi(s))); got != want {
			t.Errorf("%s: asks %v, want %v", name, got, want)
		}
	}
}

func TestCodexAtRest(t *testing.T) {
	for name, want := range map[string]bool{
		"mcp": true, "ps": true, "compact": true,
		"status": false, "copy": false, "approval": false, "resume": false, "working-diff": false,
	} {
		if got := CodexAtRest(codexScreen(t, name+".txt")); got != want {
			t.Errorf("%s: at rest %v, want %v", name, got, want)
		}
	}
}

func TestCodexLocalCommand(t *testing.T) {
	codex := ChatPane{Agent: "codex"}
	for message, want := range map[string]string{
		"/status": "status", " /mcp verbose": "mcp", "/nosuch": "nosuch", "/Status": "status",
		"/review": "", "/compact": "", "/new": "", "/side what is this": "", "status": "", "see /status": "", "/usr/bin/env": "",
	} {
		if got := codex.CodexLocalCommand(message); got != want {
			t.Errorf("%q: %q, want %q", message, got, want)
		}
		if got := codex.LocalCommand(message); got != want {
			t.Errorf("LocalCommand(%q): %q, want %q", message, got, want)
		}
	}
	if got := (ChatPane{Agent: "pi"}).CodexLocalCommand("/status"); got != "" {
		t.Errorf("pi: %q", got)
	}
}
