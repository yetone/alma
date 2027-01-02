package herdr

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// codexScreens is the screens Codex 0.180 drew for its commands, by name:
// at 100 columns, "narrow-" at 46, "working-" with a turn running.
func codexScreens(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("testdata", "codex-screens", "*.txt"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no screens: %v", err)
	}
	out := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out[strings.TrimSuffix(filepath.Base(f), ".txt")] = string(b)
	}
	return out
}

// No panel: an approval, what is printed in the talk, a side chat (its own
// input box under it) and the list of earlier chats.
var codexNoPanel = []string{"approval", "compact", "mcp", "nosuch", "ps", "resume", "side", "vim"}

func TestCodexPanelOpen(t *testing.T) {
	for name, screen := range codexScreens(t) {
		if got, want := CodexPanelOpen(screen), !slices.Contains(codexNoPanel, name); got != want {
			t.Errorf("%s: open = %v, want %v", name, got, want)
		}
		if got, want := CodexResumeOpen(screen), name == "resume"; got != want {
			t.Errorf("%s: the list of earlier chats = %v, want %v", name, got, want)
		}
	}
	const box = "\n────────────────────────────────────────────────────────────\n"
	for name, screen := range map[string]string{
		"nothing open":              goalPromptClosed,
		"at work":                   goalPromptWorking,
		"its keys in an answer":     "• Press the keys at the foot:\n\n  enter select · esc back\n\n• Working (12s • esc to interrupt)\n" + box + "› Ask Codex to do anything" + box + "  GPT-6 Sol · /w · hi\n  ? for shortcuts",
		"its keys being typed":      "• Done.\n" + box + "› the row says\n  enter select · esc back" + box + "  GPT-6 Sol · /w",
		"a permission of Claude's":  permissionScreen,
		"hooks to review, starting": "  Hooks need review\n  2 hooks are new or changed.\n\n› 1. Review hooks\n  2. Trust all and continue\n\n  enter select · esc back",
		"empty":                     "",
	} {
		if CodexPanelOpen(screen) {
			t.Errorf("%s: taken for a panel", name)
		}
	}
}

// Each Esc is pressed on a panel that is really there, and only until the
// screen stops answering it.
func TestShutCodexPanel(t *testing.T) {
	at := codexScreens(t)
	for _, c := range []struct {
		name    string
		screens []string // what the terminal shows after each Esc
		start   string
		esc     int
		want    string
	}{
		{"one Esc", []string{goalPromptClosed}, at["status"], 1, goalPromptClosed},
		{"one over another", []string{at["config"], goalPromptClosed}, at["theme"], 2, goalPromptClosed},
		{"no panel", nil, goalPromptClosed, 0, goalPromptClosed},
		{"an approval", nil, at["approval"], 0, at["approval"]},
		{"it does not close", []string{at["hooks"], at["hooks"], at["hooks"]}, at["hooks"], 1, at["hooks"]},
	} {
		pressed := 0
		got := shutCodexPanel(c.start,
			func() error { pressed++; return nil },
			func() (string, bool) { return c.screens[pressed-1], true },
			func(int) {})
		if pressed != c.esc || got != c.want {
			t.Errorf("%s: %d Esc, want %d; the right screen after: %v", c.name, pressed, c.esc, got == c.want)
		}
	}
}

// TestAgentPromptClosesCodexPanel: after /status the chat's next message went
// to the panel and was lost, and every one after it (GitHub: #1756). Codex
// shuts it on one Esc; then the message, or the command, goes.
func TestAgentPromptClosesCodexPanel(t *testing.T) {
	const esc, sent = `["type","t1","\u001b"`, `["send",7000,"t1","what is 2+2?"]`
	at := codexScreens(t)
	prompt := func(text, screen string, asked bool) map[string]any {
		step := map[string]any{"call": []any{"agent.prompt", map[string]any{"target": "hc:t1", "text": text}},
			"send": map[string]any{"started": true}, "screens": map[string]any{"t1": []any{screen}},
			"onType": map[string]any{"t1": map[string]any{"screens": []any{goalPromptClosed}}}}
		if asked {
			step["asked"] = []any{"t1"}
		}
		return step
	}
	var steps []any
	var names []string
	for _, name := range []string{"status", "hooks", "model", "diff", "copy", "presets", "narrow-status", "working-diff"} {
		steps, names = append(steps, prompt("what is 2+2?", at[name], false)), append(names, name)
	}
	// No turn yet, and its rows numbered like a question: said to be asking.
	for _, name := range []string{"permissions", "export", "skills"} {
		steps, names = append(steps, prompt("what is 2+2?", at[name], true)), append(names, name+", asking")
	}
	out := goalRun(t, t.TempDir(), map[string]any{"terminals": []any{codexTerm()}, "steps": steps})
	for i, s := range out {
		e, m := strings.Index(s, esc), strings.Index(s, sent)
		if strings.Contains(s, `"error"`) || e < 0 || m < e || strings.Count(s, esc) != 1 {
			t.Errorf("%s: want one Esc, then the message: %s", names[i], s)
		}
	}
	out = goalRun(t, t.TempDir(), map[string]any{"terminals": []any{codexTerm()}, "steps": []any{
		prompt("/model", at["status"], false),
		prompt("what is 2+2?", at["approval"], true),
		prompt("what is 2+2?", at["resume"], false),
		prompt("what is 2+2?", at["mcp"], false),
	}})
	if s := out[0]; strings.Count(s, esc) != 1 || strings.Index(s, `["type","t1","/model"`) < strings.Index(s, esc) {
		t.Errorf("a command: %s", s)
	}
	for i, name := range []string{1: "an approval", 2: "the earlier chats"} {
		if s := out[i]; name != "" && (strings.Contains(s, esc) || strings.Contains(s, sent) || !strings.Contains(s, "agent_blocked")) {
			t.Errorf("%s: want it refused, and nothing typed: %s", name, s)
		}
	}
	if s := out[3]; strings.Contains(s, esc) || !strings.Contains(s, sent) {
		t.Errorf("nothing open, no Esc: %s", s)
	}
}
