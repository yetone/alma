package turns

// go-bridge(turnmaxout): the maxOutputTokens a chat turn sends
// (electron/turn-max-output-tokens.ts computeTurnMaxOutputTokens, the
// "Set maxOutputTokens from model capabilities" block of
// prepareTurnRequest). Node POSTs TurnMaxOutputTokensRequest to
// MaxOutputTokensPath and gets {"result": {maxOutputTokens, explicit}} or
// {"fallback": reason}. Node sends only a capability that is absent or a
// finite number; anything else is answered as a fallback here too.

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

const (
	MaxOutputTokensPath = "/__alma_go/turn/max-output-tokens"
	MaxOutputTokensEnv  = "ALMA_GO_TURN_MAX_OUTPUT_TOKENS_URL"
)

// MaxOutputTokensChildEnv points the Node child at MaxOutputTokensPath;
// ALMA_NODE_TURN_MAX_OUTPUT_TOKENS=1 keeps it in Node.
func MaxOutputTokensChildEnv(env []string, url string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, MaxOutputTokensEnv+"=") {
			out = append(out, kv)
		}
	}
	if os.Getenv("ALMA_NODE_TURN_MAX_OUTPUT_TOKENS") != "1" {
		out = append(out, MaxOutputTokensEnv+"="+url)
	}
	return out
}

// TurnMaxOutputTokensRequest is the bridge body.
type TurnMaxOutputTokensRequest struct {
	ModelID               string          `json:"modelId"`
	HasProvider           bool            `json:"hasProvider"`
	ProviderType          *string         `json:"providerType"`
	EffectiveProviderType string          `json:"effectiveProviderType"`
	OverrideSet           bool            `json:"overrideSet"`
	CapsMaxOutputTokens   json.RawMessage `json:"capsMaxOutputTokens"`
}

// providersNeedingExplicitMaxTokens is PROVIDERS_NEEDING_EXPLICIT_MAX_TOKENS.
var providersNeedingExplicitMaxTokens = []string{"anthropic", "claude-subscription"}

type errMaxOutNode string

func (e errMaxOutNode) Error() string { return string(e) }

// ComputeMaxOutputTokens is computeTurnMaxOutputTokens: the value (nil =
// undefined) and whether it was set explicitly.
func ComputeMaxOutputTokens(req *TurnMaxOutputTokensRequest) (*float64, bool, error) {
	var caps *float64
	if raw := strings.TrimSpace(string(req.CapsMaxOutputTokens)); raw != "" {
		var f float64
		if raw == "null" {
			return nil, false, errMaxOutNode("turnmaxout: capability is null")
		}
		if err := json.Unmarshal(req.CapsMaxOutputTokens, &f); err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return nil, false, errMaxOutNode("turnmaxout: capability is not a finite number")
		}
		caps = &f
	}
	explicit := req.OverrideSet
	if req.HasProvider {
		for _, p := range providersNeedingExplicitMaxTokens {
			if req.EffectiveProviderType == p {
				explicit = true
			}
		}
	}
	var out *float64
	if explicit {
		out = caps
	}
	// opencode copilot.ts chat.params: no maxOutputTokens for Copilot GPT models.
	if req.ProviderType != nil && *req.ProviderType == "copilot" && strings.Contains(req.ModelID, "gpt") {
		out = nil
	}
	return out, explicit, nil
}

// ServeMaxOutputTokens is the bridge.
func ServeMaxOutputTokens(w http.ResponseWriter, r *http.Request) {
	var req TurnMaxOutputTokensRequest
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err == nil {
		err = json.Unmarshal(raw, &req)
	}
	if err != nil {
		http.Error(w, `{"error":"bad turn max output tokens request"}`, http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	n, explicit, err := ComputeMaxOutputTokens(&req)
	var body *jsjson.Object
	if err != nil {
		body = jsjson.Obj("fallback", err.Error())
	} else {
		var v any
		if n != nil {
			v = *n
		}
		body = jsjson.Obj("result", jsjson.Obj("maxOutputTokens", v, "explicit", explicit))
	}
	b, err := jsjson.Marshal(body)
	if err != nil {
		b, _ = jsjson.Marshal(jsjson.Obj("fallback", "turnmaxout: encode"))
	}
	_, _ = w.Write(b)
}

// MaxOutputTokensInRunnerEnv tells Node that Go's runner works out a
// Go-driven turn's maxOutputTokens (request build R2).
const MaxOutputTokensInRunnerEnv = "ALMA_GO_TURN_MAX_OUTPUT_IN_RUNNER"

// MaxOutputTokensInRunnerEnabled: R2's kill switch is
// ALMA_NODE_GEN_MAX_OUTPUT_TOKENS=1 (and ALMA_NODE_GEN_OWNER /
// ALMA_NODE_GEN_REGISTRY, which keep the whole generation Node's).
func MaxOutputTokensInRunnerEnabled() bool {
	return os.Getenv("ALMA_NODE_GEN_MAX_OUTPUT_TOKENS") != "1" && os.Getenv("ALMA_NODE_GEN_OWNER") != "1" &&
		os.Getenv("ALMA_NODE_GEN_REGISTRY") != "1"
}

// MaxOutputTokensInRunnerChildEnv sets MaxOutputTokensInRunnerEnv=1 when Go
// streams turns and R2 is on.
func MaxOutputTokensInRunnerChildEnv(env []string, goTurns bool) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, MaxOutputTokensInRunnerEnv+"=") {
			out = append(out, kv)
		}
	}
	if goTurns && MaxOutputTokensInRunnerEnabled() {
		out = append(out, MaxOutputTokensInRunnerEnv+"=1")
	}
	return out
}

// applyMaxOutputTokensInGo is prepareTurnRequest's maxOutputTokens block for
// a prepare that left it to Go: computeTurnMaxOutputTokens on its inputs,
// logged as Node logs it. Node defers only inputs JSON carries as they are
// (turnMaxOutputTokensWireExact), so an error here is a bad turn_run.
func applyMaxOutputTokensInGo(p *nodebridge.TurnPrepareResponse) error {
	var req TurnMaxOutputTokensRequest
	if err := json.Unmarshal(p.MaxOutputTokensInGo, &req); err != nil {
		return fmt.Errorf("maxOutputTokensInGo: %w", err)
	}
	n, explicit, err := ComputeMaxOutputTokens(&req)
	if err != nil {
		return err
	}
	p.MaxOutputTokens = n
	p.MaxOutputTokensExplicit = explicit && n != nil && *n > 0
	p.MaxOutputTokensInGo = nil
	if req.HasProvider {
		v := "undefined"
		if n != nil {
			v = strconv.FormatFloat(*n, 'f', -1, 64)
		}
		log.Printf("[Chat] maxOutputTokens=%s for model %s (explicit=%t)", v, req.ModelID, explicit)
	}
	log.Printf("[turns] go turn %s: maxOutputTokens worked out in Go", p.TurnID)
	return nil
}
