package turns

// go-bridge(turnattemptcompletion): whether a chat turn runs Gemini's
// AttemptCompletion loop — usesAttemptCompletion (completionRecovery.ts) as
// prepareTurnRequest calls it (electron/turn-attempt-completion.ts). Node
// POSTs TurnAttemptCompletionRequest to AttemptCompletionPath and gets
// {"result": bool} or {"fallback": reason}. Injecting the tool stays in
// Node (builtInTools is Node memory); Go's runner reads the answer back as
// prepared.isGeminiTextModel.

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

const (
	AttemptCompletionPath = "/__alma_go/turn/attempt-completion"
	AttemptCompletionEnv  = "ALMA_GO_TURN_ATTEMPT_COMPLETION_URL"
)

// AttemptCompletionChildEnv points the Node child at AttemptCompletionPath;
// ALMA_NODE_TURN_ATTEMPT_COMPLETION=1 keeps the decision in Node.
func AttemptCompletionChildEnv(env []string, url string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, AttemptCompletionEnv+"=") {
			out = append(out, kv)
		}
	}
	if os.Getenv("ALMA_NODE_TURN_ATTEMPT_COMPLETION") != "1" {
		out = append(out, AttemptCompletionEnv+"="+url)
	}
	return out
}

// TurnAttemptCompletionRequest is the bridge body.
type TurnAttemptCompletionRequest struct {
	ModelID      string  `json:"modelId"`
	ProviderType *string `json:"providerType"`
	ImageOutput  bool    `json:"imageOutput"`
}

// UsesAttemptCompletion is usesAttemptCompletion; ok is false for a model id
// JS would lower-case differently (anything non-ASCII), which Node decides.
func UsesAttemptCompletion(req *TurnAttemptCompletionRequest) (uses, ok bool) {
	for i := 0; i < len(req.ModelID); i++ {
		if req.ModelID[i] >= 0x80 {
			return false, false
		}
	}
	acp := req.ProviderType != nil && (*req.ProviderType == "acp" || *req.ProviderType == "gemini-web")
	return strings.Contains(strings.ToLower(req.ModelID), "gemini") && !req.ImageOutput && !acp, true
}

// ServeAttemptCompletion is the bridge.
func ServeAttemptCompletion(w http.ResponseWriter, r *http.Request) {
	var req TurnAttemptCompletionRequest
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err == nil {
		err = json.Unmarshal(raw, &req)
	}
	if err != nil {
		http.Error(w, `{"error":"bad turn attempt completion request"}`, http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	var body *jsjson.Object
	if uses, ok := UsesAttemptCompletion(&req); ok {
		body = jsjson.Obj("result", uses)
	} else {
		body = jsjson.Obj("fallback", "turnattemptcompletion: non-ASCII model id")
	}
	b, _ := jsjson.Marshal(body)
	_, _ = w.Write(b)
}

// AttemptCompletionInRunnerEnv tells Node that Go's runner decides a
// Go-driven turn's Gemini AttemptCompletion (request build R6) when the
// tool is already in the turn's catalog: prepareTurnRequest's
// usesAttemptCompletion call and its push into initialActiveTools.
const AttemptCompletionInRunnerEnv = "ALMA_GO_TURN_TOOL_CATALOG_IN_RUNNER"

// AttemptCompletionInRunnerEnabled: R6's kill switch is
// ALMA_NODE_GEN_TOOL_CATALOG=1 (and ALMA_NODE_TURN_ATTEMPT_COMPLETION,
// which keeps the decision Node's, ALMA_NODE_GEN_OWNER and
// ALMA_NODE_GEN_REGISTRY, which keep the whole generation Node's).
func AttemptCompletionInRunnerEnabled() bool {
	return os.Getenv("ALMA_NODE_GEN_TOOL_CATALOG") != "1" && os.Getenv("ALMA_NODE_TURN_ATTEMPT_COMPLETION") != "1" &&
		os.Getenv("ALMA_NODE_GEN_OWNER") != "1" && os.Getenv("ALMA_NODE_GEN_REGISTRY") != "1"
}

// AttemptCompletionInRunnerChildEnv sets AttemptCompletionInRunnerEnv=1
// when Go streams turns and R6 is on.
func AttemptCompletionInRunnerChildEnv(env []string, goTurns bool) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, AttemptCompletionInRunnerEnv+"=") {
			out = append(out, kv)
		}
	}
	if goTurns && AttemptCompletionInRunnerEnabled() {
		out = append(out, AttemptCompletionInRunnerEnv+"=1")
	}
	return out
}

// applyAttemptCompletionInGo is prepareTurnRequest's AttemptCompletion
// block for a prepare that left it to Go: Node sent the request only with
// the tool in the catalog and an ASCII model id, so injecting the tool is
// never needed here — the decision, and the tool's push onto the initial
// active tools (when set), are.
func applyAttemptCompletionInGo(p *nodebridge.TurnPrepareResponse) error {
	var req TurnAttemptCompletionRequest
	if err := json.Unmarshal(p.AttemptCompletionInGo, &req); err != nil {
		return err
	}
	p.AttemptCompletionInGo = nil
	uses, ok := UsesAttemptCompletion(&req)
	if !ok {
		return errors.New("turntoolcatalog: non-ASCII model id")
	}
	log.Printf("[turns] turn %s: attempt completion decided in Go (%v)", p.TurnID, uses)
	if !uses {
		return nil
	}
	p.IsGeminiTextModel = true
	if p.InitialActiveTools != nil && !slices.Contains(*p.InitialActiveTools, attemptCompletionTool) {
		*p.InitialActiveTools = append(*p.InitialActiveTools, attemptCompletionTool)
		log.Printf("[AttemptCompletion] Added AttemptCompletion to initialActiveTools")
	}
	return nil
}
