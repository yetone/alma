package herdr

import "testing"

// Screens of ZCode CLI 0.18 as hc gives them to Alma.
func TestZCodeScreen(t *testing.T) {
	idle := "╭─ Build ──────────────────────────╮\n│ Type a prompt                    │\n╰──────────────────────────────────╯\nD:\\temp"
	working := "⠋ esc to interrupt\n╭─ Build ──────────────────────────╮\n│                                  │\n╰──────────────────────────────────╯"
	approval := "╭─ Approval required: Bash ────────╮\n│ > Yes, allow                     │\n╰──────────────────────────────────╯"
	question := "╭─ Question 1/1: Model ────────────╮\n│ Which model?                     │\n╰──────────────────────────────────╯"
	for name, c := range map[string]struct{ screen, want string }{
		"idle":     {idle, "idle"},
		"working":  {working, "working"},
		"approval": {approval, "blocked"},
		"question": {question, "ask"},
		"starting": {"Starting ZCode... Ctrl+C to exit", ""},
		"shell":    {"PS D:\\temp> ", ""},
	} {
		if got := ZCodeScreen(c.screen); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}