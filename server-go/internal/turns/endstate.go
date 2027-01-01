package turns

// Lifecycle slice D2 (PLAN.md "Lifecycle slice D: the finish"): the end
// state of a Go turn that finished with an outcome. finalizeTurn still makes
// its takeover check and Node's in-memory cleanup (the registry entry, the
// per-thread contexts) in its one tick; when the turn still owned its
// thread, the finish answers `endState` and Go writes isGenerating false and
// the bare `thread_generating:false` (no `reason`: only a reset carries
// `reason:'reset'`, postmortem 012). Node holds the thread's stops, steers
// and new turns behind the finish's tail until /turn/end-state, so nothing
// lands between the cleanup and these writes, as in Node's tick. The error
// path's end state comes before its generation_error and stays Node's (D4).
// ALMA_NODE_TURN_END_STATE=1, or the slice's ALMA_NODE_TURN_FINISH=1, leaves
// it to Node.
//
// Lifecycle slice D3: with the end state, Go also broadcasts what goes out
// around it — finalizeTurn's generation_completed before it, and the turn-end
// context_usage_update (and context_overflow_detected) after it, as Node's
// async capabilities lookup did. Node builds the payloads (they read
// Node-only state) and answers them with the finish; what Go did not send,
// Node sends at /turn/end-state, in the same order. A completion Go could not
// broadcast leaves the end state and the usage to Node too, so the order
// holds. ALMA_NODE_TURN_COMPLETED=1, or ALMA_NODE_TURN_FINISH=1, leaves them
// to Node.
//
// Lifecycle slice D4: a turn that ended with an error finalizeTurnError does
// not retry ends the same way — Node's in-memory cleanup and the error's
// payload in Node, then the end state and generation_error in Go, in that
// order (a stop's AbortError sends no error). An automated turn's failure
// notice, which goes between the two, keeps it Node's.
// ALMA_NODE_TURN_ERROR_END=1, ALMA_NODE_TURN_END_STATE=1 or
// ALMA_NODE_TURN_FINISH=1 leaves it to Node.

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func endStateInGo() bool {
	return os.Getenv("ALMA_NODE_TURN_END_STATE") != "1" && os.Getenv("ALMA_NODE_TURN_FINISH") != "1"
}

func completedInGo() bool {
	return os.Getenv("ALMA_NODE_TURN_COMPLETED") != "1" && os.Getenv("ALMA_NODE_TURN_FINISH") != "1"
}

func errorEndInGo() bool {
	return os.Getenv("ALMA_NODE_TURN_ERROR_END") != "1" && os.Getenv("ALMA_NODE_TURN_FINISH") != "1"
}

// endStater is the bridge's /turn/end-state (nodebridge.Client).
type endStater interface {
	TurnEndState(ctx context.Context, req nodebridge.TurnEndStateRequest) (*nodebridge.TurnEndStateResponse, error)
}

// endStateByGo reports whether this turn's finish asks to write the end state.
func (t *turn) endStateByGo() bool {
	if t.nodeLess() {
		// G7 (d) step 4: the end state of a Node-less turn is Go's alone.
		return endStateInGo() && t.localFinish()
	}
	if !endStateInGo() || t.r.Threads == nil || t.r.DB == nil || t.r.DB() == nil {
		return false
	}
	_, ok := t.r.Bridge.(endStater)
	return ok
}

// writeEndState is finalizeTurn's end-state writes for the finish's
// EndState id: generation_completed (D3), isGenerating false, then
// thread_generating false, then the context usage (D3); after a fence (the
// broadcasts are out before settleTurnEnd's) Node is told what went out, and
// sends the rest and settles the turn's end. A write that failed is Node's,
// and so is everything after it.
func (t *turn) writeEndState(resp *nodebridge.TurnFinishResponse) {
	threadID := t.p.ThreadID
	ctx, cancel := context.WithTimeout(context.Background(), bridgeCallTimeout)
	defer cancel()
	req := nodebridge.TurnEndStateRequest{ID: resp.EndState}
	ok := true
	if len(resp.Completed) > 0 {
		if err := t.r.Threads.Broadcast(ctx, "generation_completed", resp.Completed, nil); err != nil {
			log.Printf("[turns] go turn %s: generation_completed: %v (Node sends it)", t.p.TurnID, err)
			ok = false
		} else {
			req.Completed = true
		}
	}
	if ok {
		if _, err := t.r.DB().ExecContext(ctx, `UPDATE chat_threads SET is_generating = 0, updated_at = ? WHERE id = ?`, jsISO(time.Now()), threadID); err != nil {
			log.Printf("[turns] go turn %s: end state is_generating: %v (Node writes it)", t.p.TurnID, err)
			ok = false
		} else if err := t.r.Threads.Broadcast(ctx, "thread_generating", map[string]any{"id": threadID, "isGenerating": false}, nil); err != nil {
			log.Printf("[turns] go turn %s: end state thread_generating: %v (Node writes it)", t.p.TurnID, err)
			ok = false
		} else {
			req.Written = true
		}
	}
	if t.localNotice != nil && !t.localNoticeLate {
		// G7 (d) step 4 part 2: a Node-less automated turn's failure notice.
		if ok {
			t.writeFailureNotice(ctx, t.localNotice)
		} else {
			localGap(t, "the end state was not written: the automated turn's failure notice is not written")
		}
	}
	if ok && len(resp.GenerationError) > 0 {
		if err := t.r.Threads.Broadcast(ctx, "generation_error", resp.GenerationError, nil); err != nil {
			log.Printf("[turns] go turn %s: generation_error: %v (Node sends it)", t.p.TurnID, err)
		} else {
			req.ErrorSent = true
		}
	}
	if t.localNotice != nil && t.localNoticeLate {
		// G25: the retry shell's give-up writes its notice after the error.
		if ok {
			t.writeFailureNotice(ctx, t.localNotice)
		} else {
			localGap(t, "the end state was not written: the automated turn's failure notice is not written")
		}
	} else if ok && len(resp.GenerationError) > 0 && t.localNotice == nil && t.isBotDMThread(ctx) {
		// Bot DM threads render as IM bubble streams that hide tool-only and
		// reasoning-only rows; persist a visible failure notice so terminal
		// errors (timeouts, ACP failures) never look like silent drops.
		t.writeFailureNotice(ctx, botDMFailureNoticeText(generationErrorText(resp.GenerationError)))
	}
	if cu := resp.ContextUsage; ok && cu != nil && len(cu.Update) > 0 {
		if err := t.r.Threads.Broadcast(ctx, "context_usage_update", cu.Update, nil); err != nil {
			log.Printf("[turns] go turn %s: context_usage_update: %v (Node sends it)", t.p.TurnID, err)
		} else if len(cu.Overflow) > 0 {
			// One unit with its update: an overflow Go could not send after
			// it is lost, as a failed send of Node's own would be.
			if err := t.r.Threads.Broadcast(ctx, "context_overflow_detected", cu.Overflow, nil); err != nil {
				log.Printf("[turns] go turn %s: context_overflow_detected: %v", t.p.TurnID, err)
			}
			req.ContextUsage = true
		} else {
			req.ContextUsage = true
		}
	}
	// Lifecycle slice D5 (settle.go): settleTurnEnd, once the end state is out.
	if req.Written {
		req.Settle = t.settle(ctx)
	}
	if req.Completed || req.Written {
		t.r.fence()
	}
	out, err := t.turnEndState(ctx, req)
	if err != nil {
		// Node writes it itself when no call comes (END_STATE_HOLD_MS).
		log.Printf("[turns] go turn %s: end-state: %v", t.p.TurnID, err)
		return
	}
	t.settled(req.Settle, out)
	if req.Completed {
		log.Printf("[turns] go turn %s: completion broadcast in Go", t.p.TurnID)
	}
	if req.ErrorSent {
		log.Printf("[turns] go turn %s: generation_error broadcast in Go", t.p.TurnID)
	}
	if req.Written {
		log.Printf("[turns] go turn %s: end state written in Go", t.p.TurnID)
	}
}
