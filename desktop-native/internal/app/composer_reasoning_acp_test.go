package app

import (
	"slices"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// An ACP model offers the Reasoning picker only once its agent advertised a
// thinking-depth option, and then with the agent's levels.
func TestCmpSupportsReasoningACP(t *testing.T) {
	a := &App{}
	acp := &api.CmpModel{ProviderType: "acp", ID: "opus", Capabilities: api.CmpCaps{Reasoning: true, ReasoningLevels: []string{"low", "medium", "high"}}}
	if a.cmpSupportsReasoning(acp) {
		t.Fatal("acp model without agent levels shows the picker")
	}
	acp.Capabilities.AcpEffortLevels = []string{"default", "low", "medium", "high", "xhigh", "max"}
	acp.Capabilities.ReasoningLevels = []string{"low", "medium", "high", "xhigh", "max"}
	if !a.cmpSupportsReasoning(acp) {
		t.Fatal("acp model with agent levels hides the picker")
	}
	if got := cmpAllowedEfforts(acp); !slices.Equal(got, []string{"low", "medium", "high", "xhigh", "max"}) {
		t.Fatalf("levels %v", got)
	}
	if !a.cmpSupportsReasoning(&api.CmpModel{ProviderType: "openai", Capabilities: api.CmpCaps{Reasoning: true}}) {
		t.Fatal("other providers unchanged")
	}
}

// A model that lists none and high offers Off and High; Off is the no-thinking
// choice (the server sends reasoning_effort: "none" for it). A model that lists
// only none offers Off alone.
func TestCmpNoneEffort(t *testing.T) {
	hy4 := &api.CmpModel{ProviderType: "custom", ID: "oc-go/hy4-flash", Capabilities: api.CmpCaps{Reasoning: true, ReasoningLevels: []string{"none", "high"}}}
	if got := cmpAllowedEfforts(hy4); !slices.Equal(got, []string{"high"}) {
		t.Fatalf("hy4 allowed = %v, want [high]", got)
	}
	if got := cmpClampEffort("none", cmpAllowedEfforts(hy4)); got != "off" {
		t.Fatalf("clamp none = %q, want off", got)
	}
	noneOnly := &api.CmpModel{ProviderType: "custom", ID: "none-only", Capabilities: api.CmpCaps{Reasoning: true, ReasoningLevels: []string{"none"}}}
	if got := cmpAllowedEfforts(noneOnly); len(got) != 0 {
		t.Fatalf("none-only allowed = %v, want none", got)
	}
	if got := cmpClampEffort("medium", cmpAllowedEfforts(noneOnly)); got != "off" {
		t.Fatalf("clamp medium on none-only = %q, want off", got)
	}
}

// A capability-only change (same list) still refetches the composer's models.
func TestCmpModelsSigFollowsTheLoadGeneration(t *testing.T) {
	a := &App{models: []api.Model{{ProviderID: "p", ID: "m"}}}
	before := a.cmpModelsSig()
	a.modelsGen++
	if a.cmpModelsSig() == before {
		t.Fatal("same sig after a models reload")
	}
}

// Fast shows for an ACP model once its agent advertised a Fast switch
// (codex-acp's "fast-mode"), as it does for a plugin's priority tier.
func TestCmpSupportsFastACP(t *testing.T) {
	a := &App{}
	codex := &api.CmpModel{ProviderType: "acp", ID: "gpt-5.5"}
	if a.cmpSupportsFast(codex) {
		t.Fatal("acp model without a Fast switch shows Fast")
	}
	codex.Capabilities.AcpFastMode = true
	if !a.cmpSupportsFast(codex) {
		t.Fatal("acp model with a Fast switch hides Fast")
	}
	if a.cmpSupportsFast(&api.CmpModel{ProviderType: "openai", Capabilities: api.CmpCaps{AcpFastMode: true}}) {
		t.Fatal("acpFastMode counts outside ACP")
	}
	if !a.cmpSupportsFast(&api.CmpModel{ProviderType: "plugin", Capabilities: api.CmpCaps{ServiceTiers: []string{"priority"}}}) {
		t.Fatal("priority tier unchanged")
	}
}

// GPT-6.3 Astra's persistent effort appears only when advertised and clamps cleanly on other models.
func TestCmpPersistentEffort(t *testing.T) {
	astraLevels := []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}
	astra := &api.CmpModel{
		ProviderType: "acp",
		ID:           "gpt-6.3-astra",
		Capabilities: api.CmpCaps{
			Reasoning:       true,
			ReasoningLevels: astraLevels,
			AcpEffortLevels: astraLevels,
		},
	}
	if got := cmpAllowedEfforts(astra); !slices.Equal(got, astraLevels) {
		t.Fatalf("astra allowed = %v, want %v", got, astraLevels)
	}
	if cmpEffortLabel["persistent"] != "Persistent" || cmpEffortShort["persistent"] == "" {
		t.Fatalf("missing persistent labels: %q / %q", cmpEffortLabel["persistent"], cmpEffortShort["persistent"])
	}
	// Standard model without reasoningLevels never shows persistent.
	plain := &api.CmpModel{ProviderType: "openai", ID: "gpt-5.4", Capabilities: api.CmpCaps{Reasoning: true}}
	if slices.Contains(cmpAllowedEfforts(plain), "persistent") {
		t.Fatalf("plain model offered persistent: %v", cmpAllowedEfforts(plain))
	}
	// Switching from Astra (persistent) to a model without persistent clamps to its highest level.
	if got := cmpClampEffort("persistent", cmpAllowedEfforts(plain)); got != "xhigh" {
		t.Fatalf("clamp persistent on plain = %q, want xhigh", got)
	}
	if got := cmpClampEffort("persistent", []string{"low", "medium", "high", "xhigh", "max"}); got != "max" {
		t.Fatalf("clamp persistent on max model = %q, want max", got)
	}
}
