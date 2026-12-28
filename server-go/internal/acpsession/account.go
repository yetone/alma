package acpsession

import "strings"

// AccountAgentFor maps an ACP provider's command and args to the shared
// AgentAccount kind ("claude", "codex", or "agy"), or "" when the agent has
// no multi-account isolation here.
func AccountAgentFor(acpCommand string, args []string) string {
	switch {
	case IsClaudeCodeAcp(acpCommand, args):
		return "claude"
	case IsCodexAcp(acpCommand, args):
		return "codex"
	case IsAgyCommand(acpCommand):
		return "agy"
	default:
		return ""
	}
}

// IsCodexAcp reports whether an ACP launch invokes Codex (codex-acp).
func IsCodexAcp(command string, args []string) bool {
	if command == "codex-acp" {
		return true
	}
	base := strings.ToLower(shimExtRE.ReplaceAllString(lastPathSegment(command), ""))
	if base == "codex-acp" {
		return true
	}
	return codexAcpRE.MatchString(strings.Join(append([]string{command}, args...), " "))
}

// WithAccountEnv overlays an AgentAccount's isolation environment variables on
// top of env without mutating the input map.
func WithAccountEnv(env map[string]*string, accountEnv map[string]string) map[string]*string {
	if len(accountEnv) == 0 {
		return env
	}
	out := make(map[string]*string, len(env)+len(accountEnv))
	for k, v := range env {
		out[k] = v
	}
	for k, v := range accountEnv {
		v := v
		out[k] = &v
	}
	return out
}
