package agentprofile

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Wave 2.1, Module B budgets (exact parity with electron/acp-thin-envelope.ts).
const (
	MaxThinSystemTemplateRunes = 1024
	MaxThinTitleRunes          = 160
	MaxThinProjectGoalRunes    = 600
	MaxThinHandoffRunes        = 2400
	MaxThinBoundaryBudgetRunes = 2000
	MaxThinLeadRosterRunes     = 300
	MaxThinLeadRosterLines     = 3
)

const (
	ReadOnlySafetyBoundary = "READ-ONLY BOUNDARY (enforced): this turn is read-only; do not modify files, run mutating commands, or invoke write tools."
	IsolatedSafetyBoundary = "ISOLATED REVIEW BOUNDARY (enforced): this thread is isolated; do not assume cross-thread memory, user profile, or project card context."
)

// ThinEnvelopeInput is ThinEnvelopeInput in electron/acp-thin-envelope.ts.
type ThinEnvelopeInput struct {
	Profile                Profile
	ThreadTitle            string
	ProjectGoal            string
	ProjectBoundary        string
	ReadOnlyConstraint     bool
	IsolatedConstraint     bool
	ExplicitSkillNotes     []string
	ExtraSafetyConstraints []string
}

// ThinEnvelopeResult is ThinEnvelopeResult in electron/acp-thin-envelope.ts.
type ThinEnvelopeResult struct {
	SystemPrompt          string
	TemplateCodePoints    int
	TitleCodePoints       int
	ProjectGoalCodePoints int
	BoundaryCodePoints    int
	BoundaryOverBudget    bool
}

// RuneLength counts Unicode scalar values (code points), matching Node's codePointLength.
func RuneLength(s string) int {
	return utf8.RuneCountInString(s)
}

// ClipRunes clips s to at most maxRunes Unicode scalar values, matching Node's clipCodePoints.
func ClipRunes(s string, maxRunes int) string {
	trimmed := strings.TrimSpace(s)
	r := []rune(trimmed)
	if len(r) <= maxRunes {
		return trimmed
	}
	if maxRunes <= 1 {
		return "…"
	}
	return strings.TrimRightFunc(string(r[:maxRunes-1]), unicode.IsSpace) + "…"
}

// DshThinPromptEnabled reads chat.dshThinPrompt (defaults to true; false reverts to legacy prompt).
func DshThinPromptEnabled(raw []byte) bool {
	if len(raw) == 0 {
		return true
	}
	var v struct {
		Chat struct {
			Enabled *bool `json:"dshThinPrompt"`
		} `json:"chat"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Chat.Enabled == nil {
		return true
	}
	return *v.Chat.Enabled
}

// CompactLeadRosterForThinPrompt distills a full `<lead-mode>` context into a
// compact `<lead_roster>` summary (<= 3 content lines, <= 300 Unicode code
// points) for DSH lead threads: preserves Goal + active/blocked/recent child
// thread status while stripping 100% of the verbose `How:` command manual.
// Node twin: compactLeadRosterForThinPrompt in electron/acp-thin-envelope.ts.
func CompactLeadRosterForThinPrompt(leadCtx string) string {
	if strings.TrimSpace(leadCtx) == "" {
		return ""
	}
	rawLines := strings.Split(strings.ReplaceAll(leadCtx, "\r\n", "\n"), "\n")
	goal := ""
	inThreads := false
	var activeItems, otherItems []string

	for _, raw := range rawLines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if line == "How:" || strings.HasPrefix(line, "How:") || line == "</lead-mode>" {
			break
		}
		if strings.HasPrefix(line, "Goal:") {
			goal = strings.TrimSpace(strings.TrimPrefix(line, "Goal:"))
			inThreads = false
			continue
		}
		if line == "Threads:" {
			inThreads = true
			continue
		}
		if inThreads && strings.HasPrefix(line, "#") {
			formatted := formatCompactLeadChildLine(line)
			lower := strings.ToLower(formatted)
			if strings.Contains(lower, "[working]") ||
				strings.Contains(lower, "[running]") ||
				strings.Contains(lower, "[needs you]") ||
				strings.Contains(lower, "[needs_you]") ||
				strings.Contains(lower, "[blocked]") ||
				strings.Contains(lower, "[error]") ||
				strings.Contains(lower, "[failed]") {
				activeItems = append(activeItems, formatted)
			} else {
				otherItems = append(otherItems, formatted)
			}
		}
	}

	ordered := append(activeItems, otherItems...)
	var bodyLines []string
	if goal != "" {
		bodyLines = append(bodyLines, "Goal: "+ClipRunes(goal, 120))
	}
	slots := MaxThinLeadRosterLines - len(bodyLines)
	if slots > 0 && len(ordered) > 0 {
		if slots > len(ordered) {
			slots = len(ordered)
		}
		picked := ordered[:slots]
		remaining := len(ordered) - len(picked)
		for i, item := range picked {
			entry := ClipRunes(item, 85)
			if i == len(picked)-1 && remaining > 0 {
				suffix := " (+" + itoaSmall(remaining) + " more)"
				limit := 85 - RuneLength(suffix)
				if limit < 12 {
					limit = 12
				}
				entry = ClipRunes(item, limit) + suffix
			}
			bodyLines = append(bodyLines, entry)
		}
	}
	if len(bodyLines) == 0 {
		bodyLines = append(bodyLines, "Lead: active (no threads yet)")
	}
	if len(bodyLines) > MaxThinLeadRosterLines {
		bodyLines = bodyLines[:MaxThinLeadRosterLines]
	}

	const openTag = "<lead_roster>\n"
	const closeTag = "\n</lead_roster>"
	maxBody := MaxThinLeadRosterRunes - RuneLength(openTag) - RuneLength(closeTag)
	body := strings.Join(bodyLines, "\n")
	if RuneLength(body) > maxBody {
		perLine := (maxBody - (len(bodyLines) - 1)) / len(bodyLines)
		if perLine < 16 {
			perLine = 16
		}
		clipped := make([]string, len(bodyLines))
		for i, l := range bodyLines {
			clipped[i] = ClipRunes(l, perLine)
		}
		body = strings.Join(clipped, "\n")
		if RuneLength(body) > maxBody {
			body = ClipRunes(body, maxBody)
		}
	}
	return openTag + body + closeTag
}

func formatCompactLeadChildLine(line string) string {
	const sep = " — "
	idx := strings.Index(line, sep)
	if idx < 0 {
		return line
	}
	head := strings.TrimSpace(line[:idx])
	tail := strings.TrimSpace(line[idx+len(sep):])
	rawParts := strings.Split(tail, ",")
	var parts []string
	for _, p := range rawParts {
		if t := strings.TrimSpace(p); t != "" {
			parts = append(parts, t)
		}
	}
	state := ""
	if len(parts) >= 2 {
		state = parts[1]
	} else if len(parts) == 1 {
		state = parts[0]
	}
	if state == "isolated" && len(parts) >= 3 {
		state = parts[2]
	}
	if state != "" {
		return head + " [" + state + "]"
	}
	return head
}

func itoaSmall(n int) string {
	if n <= 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// BuildThinEnvelope builds the minimal outbound system prompt directly (exact
// parity with electron/acp-thin-envelope.ts buildThinEnvelope). Safety
// boundaries are never silently truncated: if they exceed
// MaxThinBoundaryBudgetRunes, BoundaryOverBudget is set true and all boundary
// text is kept intact.
func BuildThinEnvelope(in ThinEnvelopeInput) ThinEnvelopeResult {
	name := "an autonomous ACP agent"
	if in.Profile.ID == "dsh" {
		name = "DeepSeek Harness"
	}
	fixedTemplate := strings.Join([]string{
		"You are " + name + " running in an Alma thread.",
		"",
		"Work from the current user message and its explicit attachments or references. Your own session owns its context, skills, MCP tools and memory discovery; Alma does not auto-inject its skill catalogue, memory, activity digest or summaries here.",
		"",
		"If a decision belongs to the user, ask and stop. When done, report what you ran, what it showed, and anything still open.",
	}, "\n")

	templateCP := RuneLength(fixedTemplate)
	sections := []string{fixedTemplate}

	clippedTitle := ""
	if in.ThreadTitle != "" {
		clippedTitle = ClipRunes(in.ThreadTitle, MaxThinTitleRunes)
	}
	titleCP := RuneLength(clippedTitle)
	if clippedTitle != "" {
		sections = append(sections, "Thread title: "+clippedTitle)
	}

	clippedGoal := ""
	if !in.IsolatedConstraint && in.ProjectGoal != "" {
		clippedGoal = ClipRunes(in.ProjectGoal, MaxThinProjectGoalRunes)
	}
	goalCP := RuneLength(clippedGoal)
	if clippedGoal != "" {
		sections = append(sections, "<project_goal>\n"+clippedGoal+"\n</project_goal>")
	}

	var boundaries []string
	if !in.IsolatedConstraint {
		if b := strings.TrimSpace(in.ProjectBoundary); b != "" {
			boundaries = append(boundaries, b)
		}
	}
	if in.ReadOnlyConstraint {
		boundaries = append(boundaries, ReadOnlySafetyBoundary)
	}
	if in.IsolatedConstraint {
		boundaries = append(boundaries, IsolatedSafetyBoundary)
	}
	for _, extra := range in.ExtraSafetyConstraints {
		if t := strings.TrimSpace(extra); t != "" {
			boundaries = append(boundaries, t)
		}
	}

	joinedBoundaries := strings.Join(boundaries, "\n")
	boundaryCP := RuneLength(joinedBoundaries)
	boundaryOver := boundaryCP > MaxThinBoundaryBudgetRunes
	if joinedBoundaries != "" {
		sections = append(sections, "<safety_boundaries>\n"+joinedBoundaries+"\n</safety_boundaries>")
	}

	var explicitSkills []string
	for _, note := range in.ExplicitSkillNotes {
		if t := strings.TrimSpace(note); t != "" {
			explicitSkills = append(explicitSkills, t)
		}
	}
	if len(explicitSkills) > 0 {
		sections = append(sections, "<explicit_skills>\n"+strings.Join(explicitSkills, "\n")+"\n</explicit_skills>")
	}

	return ThinEnvelopeResult{
		SystemPrompt:          strings.Join(sections, "\n\n"),
		TemplateCodePoints:    templateCP,
		TitleCodePoints:       titleCP,
		ProjectGoalCodePoints: goalCP,
		BoundaryCodePoints:    boundaryCP,
		BoundaryOverBudget:    boundaryOver,
	}
}
