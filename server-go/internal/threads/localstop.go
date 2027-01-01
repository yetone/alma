package threads

// G7 (d) step 6 (turns/localstop.go): the stop of a Node-less turn. Node
// holds nothing of the turn, so stopGeneration runs in Go alone: the abort
// (turns.Runner.StopLocal), the steering queue's delete, the registry's
// delete, isGenerating false, thread_generating and generation_stopped.
// The turn's own abort exit settles its bubble (the `stopped` op in Go)
// once the stop gate opens. A stop on a Node-less turn never wakes Node.

import (
	"context"
	"log"
	"time"
)

// nodeLessRunner is the part of the turn runner a Node-less turn's stop,
// supersede, and end need (*turns.Runner).
type nodeLessRunner interface {
	NodeLess(turnID string) bool
	StopLocal(turnID string) bool
	InflightStorageID(turnID string) *string
}

// goTurnOf is the thread's Go turn ("" for none).
func (s *Service) goTurnOf(threadID string) string {
	if s.ctl == nil {
		return ""
	}
	turnID, _ := s.ctl.Gen.GoTurn(threadID)
	return turnID
}

// nodeLessTurn reports whether turnID is a running Node-less turn.
func (s *Service) nodeLessTurn(turnID string) bool {
	if s.ctl == nil {
		return false
	}
	nl, ok := s.ctl.Runner.(nodeLessRunner)
	return ok && nl.NodeLess(turnID)
}

// HasNodeLessTurn reports whether threadID currently runs a Node-less Go turn.
func (s *Service) HasNodeLessTurn(threadID string) bool {
	turnID := s.goTurnOf(threadID)
	return turnID != "" && s.nodeLessTurn(turnID)
}

// serveStopLocal is serveStop for a Node-less turn; release opens the
// turn's stop gate. false: the turn was aborted already (the watchdog, an
// earlier stop): nothing was done but the release.
func (s *Service) serveStopLocal(st *clientState, threadID, turnID string, release func()) bool {
	nl, ok := s.ctl.Runner.(nodeLessRunner)
	if !ok || !nl.StopLocal(turnID) {
		release()
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), controlTimeout)
	defer cancel()
	// closeGenerationContext: pendingSteeringMessages.delete and
	// activeGenerations.delete (the registry's entry; an attached Node's
	// mirror hears of it through publishGen).
	pendingSteers := s.ctl.Gen.Steers(threadID)
	s.ctl.Gen.SteerDelete(threadID)
	if _, ok := s.ctl.Gen.EndGoTurn(threadID, turnID); !ok {
		log.Printf("[genctl] thread %s: registry no longer names Node-less turn %s at its stop", threadID, turnID)
	}
	if db := s.ctl.DB; db != nil && db() != nil {
		now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		if _, err := db().ExecContext(ctx, `UPDATE chat_threads SET is_generating = 0, updated_at = ? WHERE id = ?`, now, threadID); err != nil {
			log.Printf("[genctl] thread %s: is_generating: %v", threadID, err)
		}
	}
	if err := s.Broadcast(ctx, "thread_generating", map[string]any{"id": threadID, "isGenerating": false}, nil); err != nil {
		log.Printf("[genctl] thread %s: thread_generating: %v", threadID, err)
	}
	stoppedData := map[string]any{"threadId": threadID}
	if len(pendingSteers) > 0 {
		stoppedData["unprocessedSteerCount"] = len(pendingSteers)
	}
	if err := s.Broadcast(ctx, "generation_stopped", stoppedData, nil); err != nil {
		log.Printf("[genctl] thread %s: generation_stopped: %v", threadID, err)
	}
	if len(pendingSteers) > 0 && s.MarkSteeringState != nil {
		s.MarkSteeringState(ctx, threadID, pendingSteers, "dropped")
	}
	if st != nil && !s.local() {
		// An attached Node handles the frames the client sent after the
		// stop first (drain's fence), as for a Node turn.
		st.qmu.Lock()
		st.holds = append(st.holds, release)
		st.qmu.Unlock()
	} else {
		// Go's hub alone: the broadcasts above are out already.
		release()
	}
	log.Printf("[genctl] thread %s: stop of Node-less turn %s served in Go", threadID, turnID)
	return true
}

// serveSupersedeLocal is serveSupersede for a Node-less turn; release opens
// the turn's stop gate once the forwarded supersede frame has been fenced
// with Node. Node holds nothing of a Node-less turn, so closeTurn(supersede)
// returns stopped=false and would leave the old turn running alongside the
// new one. Go aborts the turn locally, drops its steering queue and registry
// entry (publishing the updated mirror to Node before forwarding), and
// forwards the send with Superseded (carrying the turn's in-flight assistant
// row ID for regenerateRetryTarget). No is_generating=0 write and no
// thread_generating/generation_stopped broadcast go out: the new turn takes
// over immediately.
func (s *Service) serveSupersedeLocal(st *clientState, id string, q queued, threadID, turnID string, release func()) bool {
	nl, ok := s.ctl.Runner.(nodeLessRunner)
	if !ok {
		release()
		return false
	}
	inflight := nl.InflightStorageID(turnID)
	if !nl.StopLocal(turnID) {
		release()
		return false
	}
	s.ctl.Gen.SteerDelete(threadID)
	if _, ok := s.ctl.Gen.EndGoTurn(threadID, turnID); !ok {
		log.Printf("[genctl] thread %s: registry no longer names Node-less turn %s at its supersede", threadID, turnID)
	}
	st.qmu.Lock()
	st.holds = append(st.holds, release)
	st.qmu.Unlock()
	log.Printf("[genctl] thread %s: supersede of Node-less turn %s executed by Go (claim %s)", threadID, turnID, q.claim.ID)
	env := envelope{
		Op: "message", ClientID: id, Payload: string(q.msg),
		ClaimID: q.claim.ID, Decision: q.claim.Decision,
		Superseded: &supersededRef{TurnID: turnID, Inflight: inflight},
	}
	if err := s.toNode(st.c, env); err != nil && q.claim.ID != "" {
		s.sends.claimEnded(q.claim.ID, "not sent")
		s.ctl.Gen.Release(q.claim.ID, "not sent")
	}
	return true
}

// localStopTurn serves a stop that reached Go's hub while Node is idle, for
// a thread whose generation is a Node-less turn. false: no such turn (the
// caller goes on as before). A turn that had finished or was aborted
// already gets the idle reset: Node holds nothing to stop.
func (s *Service) localStopTurn(threadID string) bool {
	if s.ctl == nil {
		return false
	}
	turnID, ok := s.ctl.Gen.GoTurn(threadID)
	if !ok || !s.nodeLessTurn(turnID) {
		return false
	}
	if s.serveStop(nil, threadID, turnID) {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), controlTimeout)
	defer cancel()
	s.resetStop(ctx, threadID)
	return true
}
