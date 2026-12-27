package herdr

import (
	"os"
	"reflect"
	"testing"
)

func codexScreen(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/codex-screens/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCodexModelCommand(t *testing.T) {
	if got := CodexModelCommand("gpt-6.1-sol", ""); got != "/model gpt-6.1-sol" {
		t.Fatalf("got %q", got)
	}
	if got := CodexModelCommand("gpt-6.2-sol", "xhigh"); got != "/model gpt-6.2-sol --reasoning=xhigh" {
		t.Fatalf("got %q", got)
	}
}

// codex 0.172's screens: its picker, then "/model gpt-6.2-sol
// --reasoning=high" taken, then "/model gpt-6.2-sol high" refused.
func TestCodexModelSwitched(t *testing.T) {
	picker := codexScreen(t, "model-0.172.txt")
	changed := codexScreen(t, "model-changed-0.172.txt")
	refused := codexScreen(t, "model-refused-0.172.txt")
	if level, ok := CodexModelSwitchResult(picker, changed); !ok || level != "high" {
		t.Fatalf("got (%q, %v), want the last confirmed effort (high, true)", level, ok)
	}
	if _, ok := CodexModelSwitchResult(changed, changed); ok {
		t.Fatal("the same screen again is no switch")
	}
	if _, ok := CodexModelSwitchResult(changed, refused); ok {
		t.Fatal("an argument codex refused is no switch")
	}
}

func TestParseAgentModels(t *testing.T) {
	got := ParseAgentModels([]any{
		map[string]any{"id": "gpt-6.2-sol", "label": "GPT-6.2-Sol"},
		map[string]any{"id": "gpt-6-luna"},
		map[string]any{"id": "has space"},
		map[string]any{"label": "no id"},
	})
	want := []AgentModelOption{{ID: "gpt-6.2-sol", Label: "GPT-6.2-Sol"}, {ID: "gpt-6-luna"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if got[1].Name() != "gpt-6-luna" || got[0].Name() != "GPT-6.2-Sol" {
		t.Fatal("names")
	}
}
