package turns

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"strings"

	"github.com/yetone/alma/server-go/internal/activity/activityhint"
	"github.com/yetone/alma/server-go/internal/agentprofile"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// SystemPromptInRunnerEnv tells Node that Go's runner completes a Go-driven
// turn's system prompt (request build R5: the tail prepareTurnRequest
// appends after the turn contexts — the activity capability hint and the
// QuickChat Hummingbird guidance).
const SystemPromptInRunnerEnv = "ALMA_GO_TURN_SYSTEM_PROMPT_IN_RUNNER"

// SystemPromptInRunnerEnabled: R5's kill switch is
// ALMA_NODE_GEN_SYSTEM_PROMPT=1 (and ALMA_NODE_GEN_OWNER /
// ALMA_NODE_GEN_REGISTRY, which keep the whole generation Node's).
func SystemPromptInRunnerEnabled() bool {
	return os.Getenv("ALMA_NODE_GEN_SYSTEM_PROMPT") != "1" && os.Getenv("ALMA_NODE_GEN_OWNER") != "1" &&
		os.Getenv("ALMA_NODE_GEN_REGISTRY") != "1"
}

// SystemPromptInRunnerChildEnv sets SystemPromptInRunnerEnv=1 when Go
// streams turns and R5 is on.
func SystemPromptInRunnerChildEnv(env []string, goTurns bool) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, SystemPromptInRunnerEnv+"=") {
			out = append(out, kv)
		}
	}
	if goTurns && SystemPromptInRunnerEnabled() {
		out = append(out, SystemPromptInRunnerEnv+"=1")
	}
	return out
}

// hashSystemPrompt is thinkingBinding.ts's hashSystemPrompt. Node defers the
// tail only for a well-formed UTF-16 prompt, so the UTF-8 bytes hashed here
// are the ones Node's createHash would hash.
func hashSystemPrompt(system string) string {
	sum := sha256.Sum256([]byte(system))
	return hex.EncodeToString(sum[:])[:16]
}

// applySystemTailInGo is prepareTurnRequest's end of the system prompt for
// a prepare that left it to Go: the activity recorder's capability hint
// (`\n\n` + renderCapabilityHint()), then the QuickChat section
// (HummingbirdGuidance, which starts with its own `\n\n`). Everything Node
// read from the prompt after that point is worked out here from the final
// prompt: the fixed-overhead estimate mid-turn compaction prices, and the
// thinking-binding ledger's verdict (hashSystemPrompt) on the history's
// signatures, whose new blocks Node binds to SystemHashInGo.
func applySystemTailInGo(p *nodebridge.TurnPrepareResponse) {
	tail := p.SystemTailInGo
	p.SystemTailInGo = nil
	skipTail := false
	if p.ACP != nil && agentprofile.ForCommand(p.ACP.Config.Command, p.ACP.AcpCommand).ThinPrompt {
		// Never append generic activity/QuickChat templates after a thin prompt.
		if strings.Contains(p.SystemPrompt, "owns its context") {
			skipTail = true
		}
	}
	if !skipTail {
		if tail.Activity {
			p.SystemPrompt += "\n\n" + activityhint.Capability()
		}
		if tail.QuickChat {
			p.SystemPrompt += HummingbirdGuidance
		}
	}
	hash := hashSystemPrompt(p.SystemPrompt)
	p.SystemHashInGo = hash
	if p.CompactOverhead != nil {
		p.CompactOverhead.SystemPromptTokens = float64(estimateTextTokens(p.SystemPrompt))
	}
	if l := p.ThinkingLedger; l != nil {
		p.ThinkingLedger = nil
		stale := map[string]bool{}
		for _, sig := range p.StaleThinkingSignatures {
			stale[sig] = true
		}
		for _, sig := range l.Invalid {
			stale[sig] = true
		}
		for sig, recorded := range l.Recorded {
			if recorded != hash {
				stale[sig] = true
			}
		}
		p.StaleThinkingSignatures = p.StaleThinkingSignatures[:0]
		for sig := range stale {
			p.StaleThinkingSignatures = append(p.StaleThinkingSignatures, sig)
		}
	}
	log.Printf("[turns] go turn %s: system prompt tail appended in Go (activity=%t quickChat=%t)", p.TurnID, tail.Activity, tail.QuickChat)
}
