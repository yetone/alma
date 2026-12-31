package herdr

import "testing"

func TestCoreAgentOfDim(t *testing.T) {
	for _, term := range []struct {
		name string
		data string
	}{
		{"status", `{"status":{"app":"dim"}}`},
		{"npm binary", `{"foreground":{"argv":["dima"]}}`},
		{"launcher", `{"foreground":{"argv":["dimcode"]}}`},
		{"package runner", `{"foreground":{"argv":["npx","dimcode-alpha@latest"]}}`},
	} {
		t.Run(term.name, func(t *testing.T) {
			if got := CoreAgentOf(mustParseObj(t, term.data)); got != "dim" {
				t.Fatalf("agent = %q, want dim", got)
			}
		})
	}
}
