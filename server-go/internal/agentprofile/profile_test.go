package agentprofile

import (
	"testing"
	"time"
)

func TestDshProfileAndDetection(t *testing.T) {
	for _, cmd := range []string{"dsh", "/opt/homebrew/bin/dsh", `C:\Users\me\dsh.cmd`} {
		if !IsDshCommand(cmd) {
			t.Fatalf("not DSH: %q", cmd)
		}
		if p := ForCommand("", cmd); p.ID != "dsh" {
			t.Fatalf("%q profile %q", cmd, p.ID)
		}
	}
	if IsDshCommand("codex-acp") || ForCommand("codex-acp", "codex-acp").ID != "acp" {
		t.Fatal("codex treated as DSH")
	}
	p := Dsh
	if !p.OwnsContext || !p.ThinPrompt || p.ReportsBilledUsage || !p.ReportsContextUsage || !p.ReportsModelCatalog ||
		!p.Resumable || !p.LongLived || p.AutoCompact || p.AutoSkillAccumulation || p.SkillInjection || p.MemoryInjection ||
		p.Replay != ReplayThinHandoff || !p.TriggerIsolation || !p.SupportsNativeCompact {
		t.Fatalf("DSH profile: %+v", p)
	}
	if p.IdleTTL != 60*time.Minute {
		t.Fatalf("idle TTL %v", p.IdleTTL)
	}
	legacy := Legacy
	if legacy.OwnsContext || legacy.ThinPrompt || !legacy.AutoCompact || legacy.Replay != ReplayBounded || legacy.TriggerIsolation {
		t.Fatalf("legacy profile: %+v", legacy)
	}
}

func TestProfileOverridesKeepBaseID(t *testing.T) {
	o := Dsh
	o.ID = "renamed"
	o.AutoCompact = true
	o.IdleTTL = 120 * time.Minute
	p := WithOverrides(Dsh, &o)
	if p.ID != "dsh" || !p.AutoCompact || p.IdleTTL != 120*time.Minute || !p.ThinPrompt {
		t.Fatalf("override: %+v", p)
	}
	if by, ok := ByID("dsh"); !ok || by != Dsh {
		t.Fatalf("ByID: %+v %v", by, ok)
	}
}

func TestThinSystemPrompt(t *testing.T) {
	p := ThinSystemPrompt(Dsh, "Financial sample", "Project focus: find latest sample.\nBoundary: read-only.")
	for _, want := range []string{
		`DeepSeek Harness running in an Alma thread "Financial sample"`,
		"own session owns its context",
		"own skills, MCP tools and memory discovery",
		"<project_context>",
		"Project focus: find latest sample.",
	} {
		if !contains(p, want) {
			t.Fatalf("missing %q in %q", want, p)
		}
	}
	long := ThinSystemPrompt(Dsh, "", joinLines([]string{"x"}))
	if len([]rune(long)) > 6500 {
		t.Fatalf("unbounded: %d", len([]rune(long)))
	}
	bound := ThinSystemPrompt(Dsh, "", repeatStr("y", 7000))
	if contains(bound, repeatStr("y", 4100)) || len([]rune(bound)) > 4700 {
		t.Fatalf("project context not bounded: %d", len(bound))
	}
}

func TestThinSystemPromptPreservesBoundaryOnTruncation(t *testing.T) {
	boundary := "PROJECT BOUNDARY (enforced): only the following are available in this project — tools: Read, Grep; models: example-1m/test-model. Subagents inherit this boundary."
	longGoal := "What this project is: " + repeatStr("g", 5500) + "\n" + boundary
	out := ThinSystemPrompt(Dsh, "Budget Review", longGoal)
	if !contains(out, `Alma thread "Budget Review".`) {
		t.Fatalf("missing thread title in %q", out)
	}
	if !contains(out, boundary) {
		t.Fatalf("boundary was truncated away: %q", out)
	}
	startTag := "<project_context>\n"
	endTag := "\n</project_context>"
	si := indexStr(out, startTag)
	ei := indexStr(out, endTag)
	if si < 0 || ei <= si {
		t.Fatalf("missing <project_context> wrapper: %q", out)
	}
	inner := out[si+len(startTag) : ei]
	if n := len([]rune(inner)); n > MaxThinProjectContextRunes {
		t.Fatalf("inner <project_context> exceeded cap: %d > %d", n, MaxThinProjectContextRunes)
	}
	if !contains(inner, "…\n"+boundary) {
		t.Fatalf("expected clipped goal followed by intact boundary, got tail %q", inner[max(0, len(inner)-260):])
	}
}

func indexStr(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func repeatStr(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}
