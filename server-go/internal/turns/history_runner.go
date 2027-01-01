package turns

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"strings"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// HistoryInRunnerEnv tells Node that Go's runner converts a Go-driven turn's
// history (request build R4).
const HistoryInRunnerEnv = "ALMA_GO_TURN_HISTORY_IN_RUNNER"

// HistoryImagesEnv tells Node that Go's runner also runs the old-image
// offload (request build R4b), so Node defers a history whose Read results
// carry images for a model that sees images. Kill switch
// ALMA_NODE_TURN_HISTORY_IMAGES=1.
const HistoryImagesEnv = "ALMA_GO_TURN_HISTORY_IMAGES"

// HistoryInRunnerEnabled: R4's kill switch is ALMA_NODE_GEN_TURN_HISTORY=1
// (and ALMA_NODE_GEN_OWNER / ALMA_NODE_GEN_REGISTRY, which keep the whole
// generation Node's).
func HistoryInRunnerEnabled() bool {
	return os.Getenv("ALMA_NODE_GEN_TURN_HISTORY") != "1" && os.Getenv("ALMA_NODE_GEN_OWNER") != "1" &&
		os.Getenv("ALMA_NODE_GEN_REGISTRY") != "1"
}

// HistoryInRunnerChildEnv sets HistoryInRunnerEnv=1 when Go streams turns
// and R4 is on, and HistoryImagesEnv=1 with it unless R4b is off (and
// HistoryFilesEnv=1 with that unless G247 is off).
func HistoryInRunnerChildEnv(env []string, goTurns bool) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, HistoryInRunnerEnv+"=") && !strings.HasPrefix(kv, HistoryImagesEnv+"=") &&
			!strings.HasPrefix(kv, HistoryFilesEnv+"=") {
			out = append(out, kv)
		}
	}
	if goTurns && HistoryInRunnerEnabled() {
		out = append(out, HistoryInRunnerEnv+"=1")
		if os.Getenv("ALMA_NODE_TURN_HISTORY_IMAGES") != "1" {
			out = append(out, HistoryImagesEnv+"=1")
			if os.Getenv("ALMA_NODE_TURN_HISTORY_FILES") != "1" {
				out = append(out, HistoryFilesEnv+"=1") // G247
			}
		}
	}
	return out
}

// historyNodeBridge runs prepare's own conversion of a deferred history
// (POST /__alma_go/turn/history-node).
type historyNodeBridge interface {
	TurnHistoryNode(ctx context.Context, req nodebridge.TurnHistoryNodeRequest) (*nodebridge.TurnHistoryNodeResponse, error)
}

// applyHistoryInGo is prepareTurnRequest's history conversion for a prepare
// that left it to Go (HistoryInGo, turn-history.ts's bridge body): Node
// defers only a history with no file part and no Read image, with the
// activity recorder off, so the conversion is the whole step. With R4b a
// history whose Read results carry images for a model that sees them comes
// with the old-image offload's inputs (ImageOffloadAt, AttachmentsDir): with
// no file part there is no user image for the vision relay, the strip keeps
// a seeing model's images, and the offload runs here. A history Go does not
// convert exactly (ConvertHistory's fallbacks), or one that carries an image
// anyway (the relay and the strip are Node's), is converted by Node's
// prepare code through the bridge. p.ModelMessages is the result.
func applyHistoryInGo(ctx context.Context, b Bridge, p *nodebridge.TurnPrepareResponse) error {
	var req TurnHistoryRequest
	if err := json.Unmarshal(p.HistoryInGo, &req); err != nil {
		return errors.New("historyInGo: " + err.Error())
	}
	p.HistoryInGo = nil
	msgs, err := ConvertHistory(&req)
	why := ""
	switch {
	case err != nil:
		why = err.Error()
	case req.Files:
		// G247: the steps after the conversion of a history with files.
		var out []ai.ModelMessage
		if out, why = historyFilesInGo(ctx, b, &req, p.ThreadID, msgs, p.NodeLess); why == "" {
			msgs = out
		}
	case req.ImageOffloadAt != nil && req.AttachmentsDir != "":
		// R4b: no user image (no file part), so the vision relay has
		// nothing to describe: the offload is the step after the
		// conversion, then the strip (a no-op for a model that sees). G269:
		// a history with a replayed screenshot has these inputs for any
		// model.
		if msgs, why = offloadOldImages(msgs, req.AttachmentsDir, *req.ImageOffloadAt); why == "" {
			msgs = stripImagesForNonVisionModel(msgs, req.VisionInput)
		}
	case messagesContainImages(msgs):
		why = "images"
	}
	if why == "" {
		raw, err := jsjson.Marshal(msgs)
		if err != nil {
			return errors.New("historyInGo: " + err.Error())
		}
		p.ModelMessages = raw
		n := len(msgs)
		p.HistoryModelCount = &n
		log.Printf("Model messages after conversion: %d messages", n)
		log.Printf("[turns] go turn %s: history converted in Go", p.TurnID)
		return nil
	}
	hb, ok := b.(historyNodeBridge)
	if !ok {
		return errors.New("historyInGo: no Node conversion")
	}
	resp, err := hb.TurnHistoryNode(ctx, nodebridge.TurnHistoryNodeRequest{TurnID: p.TurnID})
	if err != nil {
		return errors.New("historyInGo: " + err.Error())
	}
	var nodeMsgs []ai.ModelMessage
	if err := json.Unmarshal(resp.ModelMessages, &nodeMsgs); err != nil {
		return errors.New("historyInGo: " + err.Error())
	}
	p.ModelMessages = resp.ModelMessages
	n := len(nodeMsgs)
	p.HistoryModelCount = &n
	log.Printf("[turns] go turn %s: history converted by Node (%s)", p.TurnID, why)
	return nil
}

// HistoryNodeWhy is applyHistoryInGo's question asked before a Node-less
// turn starts: why its history would go to Node's conversion ("" when Go
// converts it). A Node-less turn has no Node turn to convert it on, so
// /turn/history-node answered 404 "unknown turn" and every message of the
// thread failed (Discord: 光明); such a turn is Node's from the start. The
// file steps after the conversion run here too; only the record of the
// turn's files is left to the turn (historyFilesInGo: not fatal Node-less).
func HistoryNodeWhy(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var req TurnHistoryRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return err.Error()
	}
	msgs, err := ConvertHistory(&req)
	switch {
	case err != nil:
		return err.Error()
	case req.Files:
		if req.VisionInput == nil || !*req.VisionInput || req.ImageOffloadAt == nil || req.AttachmentsDir == "" || req.GalleryCacheDir == "" {
			return "files without a seeing model or the offload's inputs"
		}
		// The file steps themselves (their writes are content-addressed, so
		// the turn's own run finds them done): a file Go cannot process sent
		// the Node-less turn to history-node too (Discord: 光明, 0.4.2654).
		out, why := processFilePartsInGo(msgs, req.GalleryCacheDir, req.AttachmentsDir)
		if why == "" {
			_, why = offloadOldImages(out, req.AttachmentsDir, *req.ImageOffloadAt)
		}
		return why
	case req.ImageOffloadAt != nil && req.AttachmentsDir != "":
		_, why := offloadOldImages(msgs, req.AttachmentsDir, *req.ImageOffloadAt)
		return why
	case messagesContainImages(msgs):
		return "images"
	}
	return ""
}
