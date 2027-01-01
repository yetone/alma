package turns

// G7 (d) step 6, the stop of a Node-less turn (PLAN.md "(d) handoff"): Node
// holds no controller, no registry entry and no steering queue for the turn,
// so a user stop is Go's alone (threads.Service.serveStop → StopLocal).
// stopGeneration's closeGenerationContext is the abort here; its
// isGenerating write and its two broadcasts are the stop's (threads); its
// settleStoppedRows of the turn's bubble is the turn's own abort exit (the
// `stopped` op, stoppedRowGo); releaseStoppedTurn's trace finalize
// (aborted, no reason: a user stop sets no bt.abortReason) is finishTrace's;
// the end state was the stop's, so the finish answers { ok, aborted }
// (localTurnFinish). The turn's Node tool shell, if one opened, is closed
// as aborted at the turn's end (localbridge.go), which kills its
// foreground processes as closeGenerationContext did.

import "log"

// NodeLess reports whether turnID is a running Node-less turn.
func (r *Runner) NodeLess(turnID string) bool {
	r.mu.Lock()
	t := r.turns[turnID]
	r.mu.Unlock()
	return t != nil && t.nodeLess()
}

// StopLocal aborts a running Node-less turn for a user stop. false: no such
// turn, or it was aborted already (Node's closeTurn answered not stopped).
func (r *Runner) StopLocal(turnID string) bool {
	r.mu.Lock()
	t := r.turns[turnID]
	r.mu.Unlock()
	if t == nil || !t.nodeLess() {
		return false
	}
	t.mu.Lock()
	if next := t.retakenBy; next != "" {
		// G25: retried; the stop is the next attempt's.
		t.mu.Unlock()
		return r.StopLocal(next)
	}
	if t.aborted {
		t.mu.Unlock()
		return false
	}
	t.localStopped = true
	t.mu.Unlock()
	t.abort()
	log.Printf("[local-stop] thread %s: Node-less turn %s stopped in Go", t.p.ThreadID, turnID)
	return true
}

// InflightStorageID returns the current assistant row storage ID of a running
// Node-less turn (following any local retry chain), or nil when no live
// Node-less turn holds turnID. Used when a supersede replaces the turn so
// Node's regenerateRetryTarget receives the superseded turn's in-flight row.
func (r *Runner) InflightStorageID(turnID string) *string {
	r.mu.Lock()
	t := r.turns[turnID]
	r.mu.Unlock()
	if t == nil || !t.nodeLess() {
		return nil
	}
	t.mu.Lock()
	if next := t.retakenBy; next != "" {
		t.mu.Unlock()
		return r.InflightStorageID(next)
	}
	if t.aborted || t.storageID == "" {
		t.mu.Unlock()
		return nil
	}
	id := t.storageID
	t.mu.Unlock()
	return &id
}

// stoppedLocally: a user stop aborted this Node-less turn (StopLocal).
func (t *turn) stoppedLocally() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.localStopped
}
