package acpsession

import (
	"encoding/json"
	"testing"
)

// The Context Window a user set on a Claude Code model reaches the agent as
// CLAUDE_CODE_AUTO_COMPACT_WINDOW (Discord: xiaoyumuxi).
func TestClaudeCodeCompactEnv(t *testing.T) {
	get := func(env map[string]*string) string {
		if v := env["CLAUDE_CODE_AUTO_COMPACT_WINDOW"]; v != nil {
			return *v
		}
		return ""
	}
	if got := get(ClaudeCodeCompactEnv(nil, true, 200000)); got != "200000" {
		t.Fatalf("override 200000: %q", got)
	}
	if env := ClaudeCodeCompactEnv(nil, true, 0); env != nil {
		t.Fatalf("no override: %v, want nil kept", env)
	}
	if env := ClaudeCodeCompactEnv(nil, false, 200000); env != nil {
		t.Fatalf("another agent: %v, want nil kept", env)
	}
	own := "300000"
	if got := get(ClaudeCodeCompactEnv(map[string]*string{"CLAUDE_CODE_AUTO_COMPACT_WINDOW": &own}, true, 200000)); got != "300000" {
		t.Fatalf("the user's own variable: %q, want it kept", got)
	}
	key := "k"
	in := map[string]*string{"ANTHROPIC_API_KEY": &key}
	out := ClaudeCodeCompactEnv(in, true, 150000)
	if get(out) != "150000" || out["ANTHROPIC_API_KEY"] != &key || len(in) != 1 {
		t.Fatalf("merged %v, input %v", out, in)
	}
}

// The window goes in the session's own settings too, which come after the
// user's settings.json (Discord: xiaoyumuxi). The JSON is Node's
// (acp-context-window.test.ts).
func TestClaudeCodeSessionMeta(t *testing.T) {
	for _, c := range []struct {
		claude bool
		window int
		config string
		want   string
	}{
		{true, 200000, "", `{"claudeCode":{"options":{"settings":{"autoCompactEnabled":true,"env":{"CLAUDE_CODE_AUTO_COMPACT_WINDOW":"200000"}}}}}`},
		{true, 200000, `{"availableModels":["opus"],"modelOverrides":{"opus":"x"},"other":1}`,
			`{"claudeCode":{"options":{"settings":{"modelOverrides":{"opus":"x"},"availableModels":["opus"],"autoCompactEnabled":true,"env":{"CLAUDE_CODE_AUTO_COMPACT_WINDOW":"200000"}}}}}`},
		{true, 200000, "{", `{"claudeCode":{"options":{"settings":{"autoCompactEnabled":true,"env":{"CLAUDE_CODE_AUTO_COMPACT_WINDOW":"200000"}}}}}`},
		{true, 0, "", ""},
		{false, 200000, "", ""},
	} {
		got := ""
		if meta := ClaudeCodeSessionMeta(c.claude, c.window, c.config, false, ""); meta != nil {
			b, err := json.Marshal(meta)
			if err != nil {
				t.Fatal(err)
			}
			got = string(b)
		}
		if got != c.want {
			t.Errorf("%v %d %q:\n got %s\nwant %s", c.claude, c.window, c.config, got, c.want)
		}
	}
}

func TestProviderSettingsClaudeCodeWindow(t *testing.T) {
	window := "200k"
	meta := func(command string, env map[string]*string) string {
		req := SpawnRequest{Command: command, Env: map[string]string{"CLAUDE_MODEL_CONFIG": `{"availableModels":["opus"]}`},
			Config: SessionConfig{Command: command, APIProviderEnv: env}}
		v, ok := ProviderSettings(req, ModelSpawnOptions{}).Session.Get("_meta")
		if !ok {
			return ""
		}
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	env := map[string]*string{"CLAUDE_CODE_AUTO_COMPACT_WINDOW": &window}
	if got, want := meta("claude-code-acp", env), `{"claudeCode":{"options":{"settings":{"availableModels":["opus"],"autoCompactEnabled":true,"env":{"CLAUDE_CODE_AUTO_COMPACT_WINDOW":"200000"}}}}}`; got != want {
		t.Errorf("claude: %s\nwant %s", got, want)
	}
	if got := meta("claude-code-acp", nil); got != "" {
		t.Errorf("no window set: %s", got)
	}
	if got := meta("codex-acp", env); got != "" {
		t.Errorf("another agent: %s", got)
	}
}

func TestUltracodeSession(t *testing.T) {
	plain, on := SessionConfig{}, SessionConfig{Ultracode: true}
	if plain.sameAgent(on) || on.sameAgent(plain) || !on.sameAgent(on) {
		t.Fatal("must restart only on a mode change")
	}
	if ClaudeCodeSessionMeta(false, 0, "", true, "") != nil {
		t.Fatal("non-Claude agent received Claude settings")
	}
	meta := ClaudeCodeSessionMeta(true, 0, `{"availableModels":["opus"]}`, true, "max")
	b, err := json.Marshal(meta)
	if err != nil || string(b) != `{"claudeCode":{"options":{"settings":{"availableModels":["opus"],"ultracode":true},"effort":"max"}}}` {
		t.Fatalf("unexpected session metadata %s (%v)", b, err)
	}
}
