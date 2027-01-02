package herdr

import "testing"

// The "/" lists had commands the agents no longer take, and lacked most of
// those they do (GitHub: #1756).
func TestBuiltinSlashCommandsAreCurrent(t *testing.T) {
	for agent, tc := range map[string]struct{ has, not []string }{
		"claude": {[]string{"compact", "clear", "model", "effort", "usage", "code-review", "loop", "debug", "rewind"}, []string{"pr-comments", "cost", "review"}},
		"codex":  {[]string{"model", "fast", "permissions", "status", "mcp", "skills", "goal", "recap", "exit", "rewind"}, []string{"quit", "logout", "delete", "theme"}},
	} {
		seen := map[string]bool{}
		for _, c := range BuiltinSlashCommands(agent) {
			if seen[c.Name] {
				t.Errorf("%s: /%s is there twice", agent, c.Name)
			}
			seen[c.Name] = true
			if c.Description == "" {
				t.Errorf("%s: /%s says nothing", agent, c.Name)
			}
			if alma := c.Name == RewindCommand.Name; (c.Source == SourceAlma) != alma {
				t.Errorf("%s: /%s from %q", agent, c.Name, c.Source)
			}
		}
		for _, name := range tc.has {
			if !seen[name] {
				t.Errorf("%s lacks /%s", agent, name)
			}
		}
		for _, name := range tc.not {
			if seen[name] {
				t.Errorf("%s still has /%s", agent, name)
			}
		}
	}
}
