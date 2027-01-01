package threads

// go-bridge(compaction) C5: Node's prepareTurnRequest asks Go to run a
// turn-start compaction (turns.Runner.CompactTurnStart; the frames are
// described there). Go acks before any side effect, so a refusal or no ack
// leaves the call to Node's compactContext.

import (
	"context"
	"encoding/json"
	"log"
	"time"
)

// TurnStartCompactor is the optional TurnRunner side of compact_turnstart.
type TurnStartCompactor interface {
	CompactTurnStart(threadID string, input json.RawMessage) (run func(ctx context.Context) any, ok bool)
}

type compactTurnStartFrame struct {
	ReqID    string          `json:"reqId"`
	ThreadID string          `json:"threadId"`
	Input    json.RawMessage `json:"input"`
}

type compactTurnStartAck struct {
	Type     string `json:"type"`
	Op       string `json:"op"`
	ReqID    string `json:"reqId"`
	Accepted bool   `json:"accepted"`
}

type compactTurnStartDone struct {
	Type   string `json:"type"`
	Op     string `json:"op"`
	ReqID  string `json:"reqId"`
	Result any    `json:"result"`
}

// compactTurnStartTimeout bounds the summary call (Node's waits as long).
const compactTurnStartTimeout = 15 * time.Minute

func (s *Service) onCompactTurnStart(msg []byte) {
	var f compactTurnStartFrame
	if err := json.Unmarshal(msg, &f); err != nil || f.ReqID == "" {
		log.Printf("[AutoCompact] bad compact_turnstart frame: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), compactTurnStartTimeout)
	if _, loaded := s.compactTurnStarts.LoadOrStore(f.ReqID, cancel); loaded {
		cancel()
		return
	}
	go func() {
		defer s.compactTurnStarts.Delete(f.ReqID)
		defer cancel()
		var run func(ctx context.Context) any
		ok := false
		if c, isC := s.Turns.(TurnStartCompactor); isC && f.ThreadID != "" {
			run, ok = c.CompactTurnStart(f.ThreadID, f.Input)
		}
		s.sendCompactFrame(compactTurnStartAck{Type: "__alma_go", Op: "compact_turnstart_ack", ReqID: f.ReqID, Accepted: ok})
		if !ok {
			log.Printf("[AutoCompact] thread %s: Node compacts", f.ThreadID)
			return
		}
		log.Printf("[AutoCompact] thread %s: Go compacts (C5)", f.ThreadID)
		if ctx.Err() != nil {
			return
		}
		res := run(ctx)
		s.sendCompactFrame(compactTurnStartDone{Type: "__alma_go", Op: "compact_turnstart_done", ReqID: f.ReqID, Result: res})
	}()
}

func (s *Service) onCompactTurnStartCancel(msg []byte) {
	var f compactTurnStartFrame
	if json.Unmarshal(msg, &f) != nil {
		return
	}
	if cancel, ok := s.compactTurnStarts.Load(f.ReqID); ok {
		cancel.(context.CancelFunc)()
	}
}

func (s *Service) sendCompactFrame(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		log.Printf("[AutoCompact] compact frame: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), rowInsertTimeout)
	defer cancel()
	if err := s.Channel.SendUpstream(ctx, b); err != nil {
		log.Printf("[AutoCompact] compact frame: %v", err)
	}
}
