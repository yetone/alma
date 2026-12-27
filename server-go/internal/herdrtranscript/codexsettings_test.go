package herdrtranscript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexSettingsSurviveLongResults(t *testing.T) {
	tr := &Transcript{Path: filepath.Join(t.TempDir(), "rollout.jsonl"), Format: Codex}
	write := func(lines ...string) *Settings {
		t.Helper()
		if err := os.WriteFile(tr.Path, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		s, err := tr.AgentSettings()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	applied := `{"type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":{"model":"b","reasoning_effort":"high","service_tier":"priority"}}}`
	turn := `{"type":"turn_context","payload":{"model":"b","effort":"low"}}`
	large := `{"type":"response_item","payload":{"output":"` + strings.Repeat("x", settingsTail+1) + `"}}`
	count := `{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":73}}}}`
	got := write(applied, turn, large, count)
	if got.JS(nil).Val("model") != "b" || got.JS(nil).Val("effort") != "low" || got.JS(nil).Val("serviceTier") != "priority" || got.ContextTokens == nil || *got.ContextTokens != 73 {
		t.Fatalf("lost settings behind tool output: %v", got.JS(nil))
	}
	got = write(turn, large, applied, strings.Replace(applied, "priority", "default", 1))
	if got.JS(nil).Val("effort") != "high" || got.JS(nil).Val("serviceTier") != "default" {
		t.Fatalf("the latest switch should win: %v", got.JS(nil))
	}
	got = write(turn, large)
	if got.JS(nil).Val("effort") != "low" || got.JS(nil).Has("serviceTier") {
		t.Fatalf("legacy turn: %v", got.JS(nil))
	}
}
