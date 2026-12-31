package turns

// G4c: the fixed overhead a Go turn's step remembers (prepareStepCompaction's
// rememberFixedOverhead: ToolSearch widened the active tools) is Go's. Go
// writes thread.metadata.fixedOverheadTokens (Runner.RememberOverhead) and
// pushes one overhead_remembered frame so Node's in-memory table — read by
// the gauge, the manual compact and the token-limit recovery — follows,
// instead of a quiet POST /turn/compact. ALMA_NODE_GEN_COMPACT=1 (or
// _OWNER, _REGISTRY) leaves it to Node.

import (
	"context"
	"log"
	"os"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// CompactInGoEnabled is the G4c kill switch.
func CompactInGoEnabled() bool {
	return os.Getenv("ALMA_NODE_GEN_COMPACT") != "1" && os.Getenv("ALMA_NODE_GEN_OWNER") != "1" &&
		os.Getenv("ALMA_NODE_GEN_REGISTRY") != "1"
}

// FramePusher sends a one-way frame to Node on the bridge socket and fences
// (*threads.Service).
type FramePusher interface {
	PushFrame(ctx context.Context, frame []byte) error
}

// overheadRememberer is the step's remember, or nil when Node's quiet call
// must make it. false: nothing changed in Go or Node; the step asks Node.
func (t *turn) overheadRememberer() func(ctx context.Context, tokens float64) bool {
	if !CompactInGoEnabled() || t.r.RememberOverhead == nil {
		return nil
	}
	// A Node-less turn has no Node to ask: the thread row is what Node reads
	// when it comes up (fixedOverheadFor: its empty table, then the row), so
	// the frame is only for a Node that is up, and its failure (no Node,
	// ErrUpstreamDown) does not undo the remember. Before, the step then
	// asked Node, which nothing answered, and every later step of the turn
	// did the same: it never compacted.
	nodeLess := t.nodeLess()
	pusher, ok := t.r.Threads.(FramePusher)
	if !ok && !nodeLess {
		return nil
	}
	threadID := t.p.ThreadID
	return func(ctx context.Context, tokens float64) bool {
		if err := t.r.RememberOverhead(context.WithoutCancel(ctx), threadID, tokens); err != nil {
			log.Printf("[AutoCompact:prepareStep] go turn %s: remembering the fixed overhead in Go: %v — Node remembers it", t.p.TurnID, err)
			return false
		}
		env := jsonx.NewObject()
		env.Set("type", "__alma_go")
		env.Set("op", "overhead_remembered")
		env.Set("threadId", threadID)
		env.Set("tokens", tokens)
		if pusher != nil {
			pctx, pcancel := context.WithTimeout(context.WithoutCancel(ctx), bridgeCallTimeout)
			err := pusher.PushFrame(pctx, jsonx.Marshal(env))
			pcancel()
			if err != nil {
				if !nodeLess {
					log.Printf("[AutoCompact:prepareStep] go turn %s: overhead_remembered: %v — Node remembers it", t.p.TurnID, err)
					return false
				}
				log.Printf("[AutoCompact:prepareStep] go turn %s: overhead_remembered: %v — the Node-less turn's thread row holds it", t.p.TurnID, err)
			}
		}
		log.Printf("[AutoCompact:prepareStep] thread %s: fixed overhead %s remembered in Go", threadID, jsonx.FormatNumber(tokens))
		return true
	}
}
