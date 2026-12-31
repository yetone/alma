package turns

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/agentprofile"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/turnprep"
)

type wave21CompactBridge struct {
	Bridge
}

func (f *wave21CompactBridge) TurnCompact(_ context.Context, _ nodebridge.TurnCompactRequest) (*nodebridge.TurnCompactResponse, error) {
	return nil, nil
}

func TestWave21DshSystemTailAndCompactionZero(t *testing.T) {
	// 1) P0-15 / P0-25: applySystemTailInGo MUST NOT append activity/QuickChat tail after DSH thin prompt,
	//    while legacy non-DSH prompts keep their original tail behavior.
	thin := agentprofile.BuildThinEnvelope(agentprofile.ThinEnvelopeInput{
		Profile:         agentprofile.Dsh,
		ThreadTitle:     "DSH Tail Check",
		ProjectGoal:     "What this project is: Keep prompt thin",
		ProjectBoundary: "PROJECT BOUNDARY (enforced): tools: Read.",
	})
	dshResp := &nodebridge.TurnPrepareResponse{
		SystemPrompt: thin.SystemPrompt,
		ACP: &nodebridge.TurnACP{
			AcpCommand: "dsh",
			Config:     nodebridge.TurnACPConfig{Command: "dsh", Args: []string{"--profile", "acp"}},
		},
		SystemTailInGo: &nodebridge.TurnSystemTail{Activity: true, QuickChat: true},
	}
	before := dshResp.SystemPrompt
	applySystemTailInGo(dshResp)
	if dshResp.SystemPrompt != before {
		t.Fatalf("P0-15: applySystemTailInGo bloated DSH thin prompt:\nbefore=%q\nafter=%q", before, dshResp.SystemPrompt)
	}

	legacyResp := &nodebridge.TurnPrepareResponse{
		SystemPrompt: "Legacy system prompt",
		ACP: &nodebridge.TurnACP{
			AcpCommand: "codex-acp",
			Config:     nodebridge.TurnACPConfig{Command: "codex-acp"},
		},
		SystemTailInGo: &nodebridge.TurnSystemTail{QuickChat: true},
	}
	applySystemTailInGo(legacyResp)
	if !strings.Contains(legacyResp.SystemPrompt, HummingbirdGuidance) {
		t.Fatalf("P0-25: legacy non-DSH prompt lost QuickChat tail")
	}

	// 2) P0-23: Go mid-turn compaction MUST stay disabled (0 calls) for DSH even if AutoCompactSettings.enabled=true.
	win := 200000.0
	dshCompactResp := &nodebridge.TurnPrepareResponse{
		TurnID:              "turn-dsh-c",
		ThreadID:            "th-dsh-c",
		AutoCompactSettings: json.RawMessage(`{"enabled":true,"threshold":80,"keepRecentMessages":4}`),
		ContextWindow:       &win,
		HasSummaryModel:     true,
		ACP: &nodebridge.TurnACP{
			AcpCommand: "dsh",
			Config:     nodebridge.TurnACPConfig{Command: "dsh", Args: []string{"--profile", "acp"}},
		},
	}
	c := newMidTurnCompaction(&wave21CompactBridge{}, dshCompactResp)
	if c.enabled {
		t.Fatalf("P0-23: DSH mid-turn compaction must be disabled even when global autoCompact=true")
	}

	// 3) P0-23 / P0-13 / P0-14 / P0-15 / P0-24: Go-only turnprep.Compose disables AutoCompactSettings,
	//    Presend, StickyTools, SystemTailInGo, and UsedMemories for DSH.
	compactSettings := jsonx.NewObject()
	compactSettings.Set("enabled", true)
	compactSettings.Set("threshold", 80.0)
	q := &turnprep.Request{
		ThreadID: "th-dsh-compose",
		ACP: &nodebridge.TurnACP{
			AcpCommand: "dsh",
			Config:     nodebridge.TurnACPConfig{Command: "dsh", Args: []string{"--profile", "acp"}},
		},
		Head: &turnprep.Head{
			SystemPrompt: "FULL PROMPT",
		},
		Tail: &nodebridge.TurnSystemTail{Activity: true, QuickChat: true},
		Compact: &turnprep.Compact{
			Settings: compactSettings,
			Window:   &win,
		},
		ThreadTitle:         "Compose DSH",
		ThinProjectGoal:     "What this project is: Synthetic Goal",
		ThinProjectBoundary: "PROJECT BOUNDARY (enforced): tools: Read.",
	}
	comp := turnprep.Compose(q)
	var parsedCompact struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(comp.P.AutoCompactSettings, &parsedCompact); err != nil {
		t.Fatalf("unmarshal AutoCompactSettings: %v", err)
	}
	if parsedCompact.Enabled {
		t.Fatalf("P0-23: Compose left AutoCompactSettings.enabled=true for DSH")
	}
	if comp.P.StickyTools {
		t.Fatalf("P0-13: Compose left StickyTools=true for DSH")
	}
	if comp.P.SystemTailInGo != nil {
		t.Fatalf("P0-15: Compose left SystemTailInGo non-nil for DSH")
	}
	var usedMems []any
	if len(comp.P.UsedMemories) > 0 && json.Unmarshal(comp.P.UsedMemories, &usedMems) == nil && len(usedMems) != 0 {
		t.Fatalf("P0-14: Compose left UsedMemories non-empty for DSH: %s", string(comp.P.UsedMemories))
	}
}
