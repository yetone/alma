package agentprofile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type envelopeVectors struct {
	V12 struct {
		TitlePrefix                  string   `json:"titlePrefix"`
		TitleRepeatUnit              string   `json:"titleRepeatUnit"`
		TitleRepeatCount             int      `json:"titleRepeatCount"`
		GoalPrefix                   string   `json:"goalPrefix"`
		GoalRepeatUnit               string   `json:"goalRepeatUnit"`
		GoalRepeatCount              int      `json:"goalRepeatCount"`
		ProjectBoundary              string   `json:"projectBoundary"`
		ExtraBoundaries              []string `json:"extraBoundaries"`
		OversizedBoundaryRepeatCount int      `json:"oversizedBoundaryRepeatCount"`
		OversizedBoundaryUnit        string   `json:"oversizedBoundaryUnit"`
		Budgets                      struct {
			MaxSystemTemplateCodePoints  int `json:"maxSystemTemplateCodePoints"`
			MaxThreadTitleCodePoints     int `json:"maxThreadTitleCodePoints"`
			MaxProjectGoalCodePoints     int `json:"maxProjectGoalCodePoints"`
			MaxHandoffCodePoints         int `json:"maxHandoffCodePoints"`
			SoftBoundaryBudgetCodePoints int `json:"softBoundaryBudgetCodePoints"`
		} `json:"budgets"`
	} `json:"v12_unicode_and_boundaries"`
	V18 struct {
		LegacyCommands []string `json:"legacyCommands"`
	} `json:"v18_non_dsh_acp"`
}

func TestWave21ThinEnvelopeUnicodeAndBoundaries(t *testing.T) {
	p := filepath.Join("..", "..", "..", "shared", "testdata", "dsh-acp-wave21-vectors.json")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read shared vectors: %v", err)
	}
	var v envelopeVectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("parse shared vectors: %v", err)
	}

	if MaxThinSystemTemplateRunes != v.V12.Budgets.MaxSystemTemplateCodePoints ||
		MaxThinTitleRunes != v.V12.Budgets.MaxThreadTitleCodePoints ||
		MaxThinProjectGoalRunes != v.V12.Budgets.MaxProjectGoalCodePoints ||
		MaxThinHandoffRunes != v.V12.Budgets.MaxHandoffCodePoints ||
		MaxThinBoundaryBudgetRunes != v.V12.Budgets.SoftBoundaryBudgetCodePoints {
		t.Fatalf("Go thin envelope budget constants disagree with shared vector spec")
	}

	longTitle := v.V12.TitlePrefix + strings.Repeat(v.V12.TitleRepeatUnit, v.V12.TitleRepeatCount)
	longGoal := v.V12.GoalPrefix + strings.Repeat(v.V12.GoalRepeatUnit, v.V12.GoalRepeatCount)

	env := BuildThinEnvelope(ThinEnvelopeInput{
		Profile:                Dsh,
		ThreadTitle:            longTitle,
		ProjectGoal:            longGoal,
		ProjectBoundary:        v.V12.ProjectBoundary,
		ExtraSafetyConstraints: v.V12.ExtraBoundaries,
	})
	if env.TemplateCodePoints > MaxThinSystemTemplateRunes {
		t.Fatalf("template exceeded 1024 runes: %d", env.TemplateCodePoints)
	}
	if env.TitleCodePoints > MaxThinTitleRunes {
		t.Fatalf("title exceeded 160 runes: %d", env.TitleCodePoints)
	}
	if env.ProjectGoalCodePoints > MaxThinProjectGoalRunes {
		t.Fatalf("goal exceeded 600 runes: %d", env.ProjectGoalCodePoints)
	}
	if env.BoundaryOverBudget {
		t.Fatalf("normal boundary unexpectedly marked over budget")
	}
	if !strings.Contains(env.SystemPrompt, v.V12.ProjectBoundary) {
		t.Fatalf("project boundary missing")
	}
	for _, extra := range v.V12.ExtraBoundaries {
		if !strings.Contains(env.SystemPrompt, extra) {
			t.Fatalf("extra boundary missing: %q", extra)
		}
	}

	// Oversized boundary > 2000 runes must NEVER be truncated; BoundaryOverBudget=true
	hugeBoundary := v.V12.ProjectBoundary + "\n" + strings.Repeat(v.V12.OversizedBoundaryUnit, v.V12.OversizedBoundaryRepeatCount)
	if RuneLength(hugeBoundary) <= MaxThinBoundaryBudgetRunes {
		t.Fatalf("expected huge boundary > %d runes, got %d", MaxThinBoundaryBudgetRunes, RuneLength(hugeBoundary))
	}
	overEnv := BuildThinEnvelope(ThinEnvelopeInput{
		Profile:                Dsh,
		ThreadTitle:            "T",
		ProjectGoal:            longGoal,
		ProjectBoundary:        hugeBoundary,
		ExtraSafetyConstraints: v.V12.ExtraBoundaries,
	})
	if !overEnv.BoundaryOverBudget {
		t.Fatalf("expected BoundaryOverBudget=true")
	}
	if !strings.Contains(overEnv.SystemPrompt, hugeBoundary) {
		t.Fatalf("oversized boundary was truncated!")
	}
	for _, extra := range v.V12.ExtraBoundaries {
		if !strings.Contains(overEnv.SystemPrompt, extra) {
			t.Fatalf("extra boundary missing in over-budget envelope: %q", extra)
		}
	}

	// Config switch & non-DSH compatibility (V18)
	if !DshThinPromptEnabled(nil) || !DshThinPromptEnabled([]byte(`{}`)) || !DshThinPromptEnabled([]byte(`{"chat":{"dshThinPrompt":true}}`)) {
		t.Fatalf("DshThinPromptEnabled default should be true")
	}
	if DshThinPromptEnabled([]byte(`{"chat":{"dshThinPrompt":false}}`)) {
		t.Fatalf("DshThinPromptEnabled should honor false rollback switch")
	}
	for _, cmd := range v.V18.LegacyCommands {
		pr := ForCommand(cmd, cmd)
		if pr.ID != "acp" || pr.ThinPrompt || !pr.AutoCompact {
			t.Fatalf("legacy command %q mutated: %+v", cmd, pr)
		}
	}
}

func TestCompactLeadRosterForThinPrompt(t *testing.T) {
	if got := CompactLeadRosterForThinPrompt(""); got != "" {
		t.Fatalf("non-lead empty input must return empty string, got %q", got)
	}
	if got := CompactLeadRosterForThinPrompt("   \n  "); got != "" {
		t.Fatalf("whitespace input must return empty string, got %q", got)
	}
	fullLead := `<lead-mode>
You are the lead of this conversation (alma:lead-1). You direct the work; threads do it.

Goal: Ship DSH ACP optimization cleanly with zero regressions

Threads:
  #1 Research spec — Alma, done
  #2 Implement telemetry — Codex, working
  #3 Review PR #60 — Claude, needs you
  #4 Package native build — Alma, idle

How:
- ` + "`alma lead spawn --agent claude ...`" + ` very long verbose manual instructions that must NEVER leak into thin DSH turns.
- ` + "`alma lead wait ...`" + `
</lead-mode>`

	got := CompactLeadRosterForThinPrompt(fullLead)
	if !strings.HasPrefix(got, "<lead_roster>\n") || !strings.HasSuffix(got, "\n</lead_roster>") {
		t.Fatalf("missing <lead_roster> wrapper: %q", got)
	}
	if RuneLength(got) > MaxThinLeadRosterRunes {
		t.Fatalf("lead roster exceeded %d runes: got %d (%q)", MaxThinLeadRosterRunes, RuneLength(got), got)
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(got, "<lead_roster>\n"), "\n</lead_roster>")
	lines := strings.Split(inner, "\n")
	if len(lines) > MaxThinLeadRosterLines {
		t.Fatalf("lead roster exceeded %d lines: got %d (%q)", MaxThinLeadRosterLines, len(lines), got)
	}
	if !strings.Contains(got, "Goal: Ship DSH ACP optimization") {
		t.Fatalf("missing goal: %q", got)
	}
	if !strings.Contains(got, "#2 Implement telemetry [working]") || !strings.Contains(got, "#3 Review PR #60 [needs you]") {
		t.Fatalf("active/needs-you threads not prioritized: %q", got)
	}
	if !strings.Contains(got, "(+2 more)") {
		t.Fatalf("missing overflow count: %q", got)
	}
	for _, forbidden := range []string{"How:", "alma lead spawn", "You are the lead of this conversation"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("forbidden verbose boilerplate %q leaked into compact roster: %q", forbidden, got)
		}
	}

	// Ultra-long Chinese + emoji goal/titles still stay <= 300 runes and <= 3 lines
	hugeLead := "<lead-mode>\nGoal: " + strings.Repeat("中文目标🚀", 80) + "\nThreads:\n  #10 " + strings.Repeat("长标题🔥", 60) + " — Codex, working\n  #11 " + strings.Repeat("阻塞任务⚠️", 60) + " — Claude, blocked\nHow:\n- secret manual\n</lead-mode>"
	gotHuge := CompactLeadRosterForThinPrompt(hugeLead)
	if RuneLength(gotHuge) > MaxThinLeadRosterRunes {
		t.Fatalf("huge lead roster exceeded %d runes: got %d", MaxThinLeadRosterRunes, RuneLength(gotHuge))
	}
	innerHuge := strings.TrimSuffix(strings.TrimPrefix(gotHuge, "<lead_roster>\n"), "\n</lead_roster>")
	if len(strings.Split(innerHuge, "\n")) > MaxThinLeadRosterLines {
		t.Fatalf("huge lead roster exceeded %d lines: %q", MaxThinLeadRosterLines, gotHuge)
	}
	if strings.Contains(gotHuge, "secret manual") {
		t.Fatalf("How: section leaked: %q", gotHuge)
	}
}
