package settings

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// TestSubagentManagedPrompts checks the managed-agent blocks against
// Node's own getManagedAgentSystemPrompt / getManagedAgentCatalogPrompt
// (testdata/agentprompt_fixtures.json, scripts/gen-agentprompt-fixtures.sh).
func TestSubagentManagedPrompts(t *testing.T) {
	raw, err := os.ReadFile("testdata/agentprompt_fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Case    string          `json:"case"`
		Agents  json.RawMessage `json:"agents"`
		AgentID string          `json:"agentId"`
		Profile string          `json:"profile"`
		Catalog string          `json:"catalog"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 10 {
		t.Fatalf("only %d fixtures", len(cases))
	}
	for _, c := range cases {
		agents, err := jsonx.Parse(c.Agents)
		if err != nil {
			t.Fatal(err)
		}
		if !jsonx.Truthy(agents) {
			agents = jsonx.NewObject()
		}
		n, err := normalizeManagedAgents(agents)
		if err != nil {
			t.Fatalf("%s: %v", c.Case, err)
		}
		profile, catalog, err := SubagentManagedPrompts(n, c.AgentID)
		if err != nil {
			t.Fatalf("%s %q: %v", c.Case, c.AgentID, err)
		}
		if profile != c.Profile {
			t.Errorf("%s %q profile:\n got %q\nwant %q", c.Case, c.AgentID, profile, c.Profile)
		}
		if catalog != c.Catalog {
			t.Errorf("%s %q catalog:\n got %q\nwant %q", c.Case, c.AgentID, catalog, c.Catalog)
		}
	}
}

// Values the TS code would print in its own way are left to Node.
func TestSubagentManagedPromptsNode(t *testing.T) {
	for name, agents := range map[string]string{
		"numeric executionMode": `{"profiles":[{"id":"x","name":"X","executionMode":7}]}`,
		"non-ASCII target":      `{"profiles":[{"id":"x","name":"X","delegatesTo":["ünknown"]}]}`,
	} {
		v, err := jsonx.Parse([]byte(agents))
		if err != nil {
			t.Fatal(err)
		}
		n, err := normalizeManagedAgents(v)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := SubagentManagedPrompts(n, "x"); err != ErrAgentPromptNode {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestListEnabledManagedAgentsAndBotProfile(t *testing.T) {
	defNorm, err := normalizeManagedAgents(jsonx.NewObject())
	if err != nil {
		t.Fatal(err)
	}
	defaults := ListEnabledManagedAgents(defNorm)
	if len(defaults) != 7 {
		t.Fatalf("expected 7 default agents, got %d", len(defaults))
	}

	customRaw := `{
		"enabled": true,
		"profiles": [
			{"id":"researcher","name":"Researcher","enabled":false},
			{"id":"coder-x","name":"Coder X","category":"engineering","executionMode":"coder","summary":"Ships clean code","focus":["Go","testing"],"prompt":"Write clean Go.","model":"magpie:local/model-a","reasoningEffort":"medium","enabled":true}
		]
	}`
	parsed, err := jsonx.Parse([]byte(customRaw))
	if err != nil {
		t.Fatal(err)
	}
	norm, err := normalizeManagedAgents(parsed)
	if err != nil {
		t.Fatal(err)
	}
	enabled := ListEnabledManagedAgents(norm)
	foundCoder := false
	for _, item := range enabled {
		if item.ID == "researcher" {
			t.Fatalf("disabled agent researcher should be filtered out")
		}
		if item.ID == "coder-x" {
			foundCoder = true
		}
	}
	if !foundCoder {
		t.Fatalf("expected custom agent coder-x in enabled list: %+v", enabled)
	}
	prompt, info, ok := ManagedAgentBotProfile(norm, "CODER X")
	if !ok || info == nil || info.ID != "coder-x" {
		t.Fatalf("expected ManagedAgentBotProfile to match canonical id, got ok=%v info=%+v", ok, info)
	}
	if info.Model != "magpie:local/model-a" || info.ReasoningEffort != "medium" {
		t.Fatalf("unexpected model/effort: %+v", info)
	}
	if !strings.Contains(prompt, "Write clean Go.") {
		t.Fatalf("expected prompt brief in output, got %q", prompt)
	}
	if _, _, ok := ManagedAgentBotProfile(norm, "researcher"); ok {
		t.Fatalf("disabled agent should not resolve")
	}

	disabledTop, err := jsonx.Parse([]byte(`{"enabled":false}`))
	if err != nil {
		t.Fatal(err)
	}
	offNorm, err := normalizeManagedAgents(disabledTop)
	if err != nil {
		t.Fatal(err)
	}
	if got := ListEnabledManagedAgents(offNorm); len(got) != 0 {
		t.Fatalf("expected empty list when top-level agents.enabled=false, got %d", len(got))
	}
	if _, _, ok := ManagedAgentBotProfile(offNorm, "developer"); ok {
		t.Fatalf("expected no match when top-level agents.enabled=false")
	}
}
