package acpsession

import (
	"context"
	"maps"
	"strings"
)

// UserClaudeVersion asks the user's own Claude Code for its version, in the
// env a launch's agent gets. Version is "" where there is none, the user set
// which one to run, or it does not say.
func (h Host) UserClaudeVersion(ctx context.Context, command string, args []string,
	env map[string]*string) ClaudeCliProbe {
	set := env["CLAUDE_CODE_EXECUTABLE"]
	if h.getenv("CLAUDE_CODE_EXECUTABLE") != "" || (set != nil && *set != "") {
		return ClaudeCliProbe{}
	}
	for k := range env {
		if h.win() && k != "CLAUDE_CODE_EXECUTABLE" && strings.EqualFold(k, "CLAUDE_CODE_EXECUTABLE") {
			return ClaudeCliProbe{} // Windows takes it as the same: it could win over the one chosen here
		}
	}
	_, path := h.AugmentedAcpPath()
	exe := h.FindUserClaudeCli(path)
	if exe == "" {
		return ClaudeCliProbe{}
	}
	return ClaudeCliProbe{exe, h.runVersion(ctx, exe, path, h.BuildAcpEnv(command, env, args))}
}

// WithUserClaude is a launch's env with the user's Claude Code, of a version
// read already, chosen in it: the launch asks for none again. ok is false
// where it would run the adapter's.
func (h Host) WithUserClaude(command string, args []string, env map[string]*string,
	cli ClaudeCliProbe) (out map[string]*string, ok bool) {
	o := ClaudeExecutableOptions{ProbeVersion: func(file, _ string) string {
		if file != cli.Path {
			return ""
		}
		return cli.Version
	}}
	exe := h.ClaudeCodeExecutableOverrides(command, args, o)["CLAUDE_CODE_EXECUTABLE"]
	if exe == "" {
		return nil, false
	}
	out = maps.Clone(env)
	if out == nil {
		out = map[string]*string{}
	}
	out["CLAUDE_CODE_EXECUTABLE"] = &exe // over an empty one, which sets none
	return out, true
}
