// Package agentprofile is electron/agent-capability-profile.ts: the ACP agent
// capability profile table (DSH vs legacy ACP) read by keepalive, compaction,
// skills and replay code instead of scattered command checks.
package agentprofile

import (
	"strings"
	"time"
	"unicode/utf8"
)

// MaxThinProjectContextRunes is the character (rune) limit for the
// <project_context> payload inside ThinSystemPrompt.
const MaxThinProjectContextRunes = 4000

// Replay modes for a fresh agent session.
const (
	ReplayBounded     = "bounded"
	ReplayThinHandoff = "thin-handoff"
)

// Profile is AgentCapabilityProfile.
type Profile struct {
	ID                    string
	OwnsContext           bool
	ThinPrompt            bool
	ReportsBilledUsage    bool
	ReportsContextUsage   bool
	ReportsModelCatalog   bool
	Resumable             bool
	LongLived             bool
	IdleTTL               time.Duration
	AutoCompact           bool
	AutoSkillAccumulation bool
	SkillInjection        bool
	MemoryInjection       bool
	Replay                string
	TriggerIsolation      bool
	SupportsNativeCompact bool
}

// ThinSystemPrompt is electron/agent-capability-profile.ts
// thinAgentSystemPrompt: the small task envelope handed to a thin-prompt agent
// (DSH) instead of Alma's full persona/skill-catalogue/guide prompt.
func ThinSystemPrompt(p Profile, title, projectContext string) string {
	name := "an autonomous ACP agent"
	if p.ID == "dsh" {
		name = "DeepSeek Harness"
	}
	t := trimSpace(title)
	head := "You are " + name + " running in an Alma thread"
	if t != "" {
		head += " \"" + t + "\""
	}
	head += "."
	lines := []string{
		head,
		"",
		"Work from the current user message and the references or attachments it carries. Your own session owns its context: use your own skills, MCP tools and memory discovery; Alma does not inject its skill catalogue, summaries or memory here.",
		"",
		"If a decision only the user can make, ask it and stop. When finished, report what you ran, what that showed, and anything still open.",
	}
	if project := ClipThinProjectContext(projectContext, MaxThinProjectContextRunes); project != "" {
		lines = append(lines, "", "<project_context>\n"+project+"\n</project_context>")
	}
	return joinLines(lines)
}

// FormatThinProjectContext combines allowed project goal lines and boundary
// text within maxRunes so truncation clips only the goal and never drops the
// boundary.
func FormatThinProjectContext(goal, boundary string, maxRunes int) string {
	g := trimSpace(goal)
	b := trimSpace(boundary)
	if maxRunes <= 0 {
		maxRunes = MaxThinProjectContextRunes
	}
	switch {
	case g == "" && b == "":
		return ""
	case b == "":
		return clipRunes(g, maxRunes)
	case g == "":
		return clipRunes(b, maxRunes)
	}
	combined := g + "\n" + b
	if utf8.RuneCountInString(combined) <= maxRunes {
		return combined
	}
	bRunes := []rune(b)
	if len(bRunes) >= maxRunes {
		return clipRunes(b, maxRunes)
	}
	avail := maxRunes - len(bRunes) - 1 // reserve '\n' + full boundary
	if avail < 2 {
		return b
	}
	return clipRunes(g, avail) + "\n" + b
}

// ClipThinProjectContext enforces maxRunes on a thin project context string
// while preserving any boundary lines ("PROJECT BOUNDARY..." or "Boundary:...")
// intact whenever truncation occurs.
func ClipThinProjectContext(projectContext string, maxRunes int) string {
	p := trimSpace(projectContext)
	if p == "" {
		return ""
	}
	if maxRunes <= 0 {
		maxRunes = MaxThinProjectContextRunes
	}
	if utf8.RuneCountInString(p) <= maxRunes {
		return p
	}
	rawLines := strings.Split(p, "\n")
	var body, boundary []string
	for _, line := range rawLines {
		t := trimSpace(line)
		if strings.HasPrefix(t, "PROJECT BOUNDARY") || strings.HasPrefix(t, "Boundary:") {
			boundary = append(boundary, line)
		} else {
			body = append(body, line)
		}
	}
	if len(boundary) == 0 {
		return clipRunes(p, maxRunes)
	}
	return FormatThinProjectContext(joinLines(body), joinLines(boundary), maxRunes)
}

func clipRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return "…"
	}
	return string(r[:maxRunes-1]) + "…"
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

func joinLines(lines []string) string {
	out := ""
	for i, l := range lines {
		if i > 0 {
			out += "\n"
		}
		out += l
	}
	return out
}

// Legacy is ACP_LEGACY_PROFILE: existing treatment for other ACP agents.
var Legacy = Profile{
	ID:                    "acp",
	OwnsContext:           false,
	ThinPrompt:            false,
	ReportsBilledUsage:    true,
	ReportsContextUsage:   true,
	ReportsModelCatalog:   false,
	Resumable:             true,
	LongLived:             false,
	IdleTTL:               10 * time.Minute,
	AutoCompact:           true,
	AutoSkillAccumulation: true,
	SkillInjection:        true,
	MemoryInjection:       true,
	Replay:                ReplayBounded,
	TriggerIsolation:      false,
	SupportsNativeCompact: false,
}

// Dsh is DSH_CAPABILITY_PROFILE: an independent long-lived agent runtime.
var Dsh = Profile{
	ID:                    "dsh",
	OwnsContext:           true,
	ThinPrompt:            true,
	ReportsBilledUsage:    false,
	ReportsContextUsage:   true,
	ReportsModelCatalog:   true,
	Resumable:             true,
	LongLived:             true,
	IdleTTL:               60 * time.Minute,
	AutoCompact:           false,
	AutoSkillAccumulation: false,
	SkillInjection:        false,
	MemoryInjection:       false,
	Replay:                ReplayThinHandoff,
	TriggerIsolation:      true,
	SupportsNativeCompact: true,
}

// byID is PROFILE_BY_ID.
var byID = map[string]Profile{"acp": Legacy, "dsh": Dsh}

// ByID looks up a profile by id.
func ByID(id string) (Profile, bool) {
	p, ok := byID[id]
	return p, ok
}

// IsDshCommand mirrors acpsession.IsDshCommand (dsh / path/dsh / dsh.cmd).
func IsDshCommand(command string) bool {
	rest := command
	if i := lastIndexAny(rest, `/\`); i >= 0 {
		rest = rest[i+1:]
	}
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1"} {
		if len(rest) > len(ext) && lowerASCII(rest[len(rest)-len(ext):]) == ext {
			rest = rest[:len(rest)-len(ext)]
			break
		}
	}
	return rest == "dsh"
}

func lastIndexAny(s, chars string) int {
	last := -1
	for i := 0; i < len(s); i++ {
		for j := 0; j < len(chars); j++ {
			if s[i] == chars[j] {
				last = i
			}
		}
	}
	return last
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

// ForCommand is agentCapabilityProfileFor by command/acpCommand.
func ForCommand(command, acpCommand string) Profile {
	if IsDshCommand(command) || IsDshCommand(acpCommand) {
		return Dsh
	}
	return Legacy
}

// WithOverrides is agentCapabilityProfileFor's overrides parameter: profile
// layers may replace fields but never the base id.
func WithOverrides(base Profile, overrides *Profile) Profile {
	if overrides == nil {
		return base
	}
	p := *overrides
	p.ID = base.ID
	return p
}
