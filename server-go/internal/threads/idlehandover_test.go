package threads

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestIdleHandoverLateSnapshotKeepsSend: the idle builder has already saved
// the user row and set is_generating=1 when it hands the send back to Node.
// A Node whose generating_snapshot does not arrive before openTimeout has not
// refused the send: the generate_response is already on the ordered bridge
// and must still reach Node.
func TestIdleHandoverLateSnapshotKeepsSend(t *testing.T) {
	old := openTimeout
	openTimeout = 100 * time.Millisecond
	defer func() { openTimeout = old }()

	r := idleRig(t, nil)
	db := r.svc.ctl.DB()
	if _, err := db.Exec(`UPDATE chat_threads SET is_generating = 0 WHERE id = 'th1'`); err != nil {
		t.Fatal(err)
	}
	built := make(chan struct{})
	r.svc.IdleBuild = func(_ context.Context, in IdleSend) (string, func(), func(), string) {
		if _, err := db.Exec(`UPDATE chat_threads SET is_generating = 1, updated_at = '2026-12-28T12:17:31.733Z' WHERE id = ?`, in.ThreadID); err != nil {
			close(built)
			return "", nil, nil, "test db: " + err.Error()
		}
		close(built)
		return "", nil, nil, "prompt refs: ref kind file"
	}
	r.node.muteOpen.Store(true)

	c := r.dial()
	read(t, c) // Go's snapshot
	r.svc.mu.Lock()
	var st *clientState
	for _, v := range r.svc.byID {
		st = v
	}
	r.svc.mu.Unlock()
	if st == nil {
		t.Fatal("the client state was not recorded")
	}
	if err := c.Write(context.Background(), websocket.MessageText, idleSendFrame("th1")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-built:
	case <-time.After(5 * time.Second):
		t.Fatal("the idle builder was never called")
	}
	var gen int
	if err := db.QueryRow(`SELECT is_generating FROM chat_threads WHERE id = 'th1'`).Scan(&gen); err != nil || gen != 1 {
		t.Fatalf("precondition: is_generating = %d (%v), want 1", gen, err)
	}
	r.ready()
	r.log.waitFor(t, "node:message generate_response")

	// The late snapshot answer still must not close the client or release the
	// send's claim: the response is only Go's cue to stop dropping Node's copy
	// of the snapshot, not an acknowledgement of the message.
	deadline := time.Now().Add(5 * time.Second)
	for {
		st.amu.Lock()
		attached := st.attached
		st.amu.Unlock()
		if attached {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the handover did not finish after openTimeout")
		}
		time.Sleep(5 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, _, err := c.Read(ctx); ctx.Err() == nil {
		t.Fatalf("client closed or received an unexpected frame after openTimeout: %v", err)
	}
	if !r.svc.ctl.Gen.Busy("th1") {
		t.Fatal("the send's claim was released after openTimeout")
	}
}

// TestRollbackIdleGenerating: a failed idle handoff clears the stored flag
// and broadcasts the same reset Node's idle stop path uses.
func TestRollbackIdleGenerating(t *testing.T) {
	r := idleRig(t, nil)
	c := r.dial()
	read(t, c) // Go's snapshot
	db := r.svc.ctl.DB()
	if _, err := db.Exec(`UPDATE chat_threads SET is_generating = 1, updated_at = '2026-12-28T12:17:31.733Z' WHERE id = 'th1'`); err != nil {
		t.Fatal(err)
	}
	r.svc.rollbackIdleGenerating("th1")
	var gen int
	if err := db.QueryRow(`SELECT is_generating FROM chat_threads WHERE id = 'th1'`).Scan(&gen); err != nil || gen != 0 {
		t.Fatalf("is_generating = %d (%v), want 0", gen, err)
	}
	var frame struct {
		Type string `json:"type"`
		Data struct {
			ID           string `json:"id"`
			IsGenerating bool   `json:"isGenerating"`
			Reason       string `json:"reason"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(read(t, c)), &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Type != "thread_generating" || frame.Data.ID != "th1" || frame.Data.IsGenerating || frame.Data.Reason != "reset" {
		t.Fatalf("rollback frame = %+v", frame)
	}
}

// TestRollbackIdleGeneratingThroughNodeBridge covers the other path: the
// bridge was up, so the reset goes through Node's ordered broadcast fan-out.
func TestRollbackIdleGeneratingThroughNodeBridge(t *testing.T) {
	r := idleRig(t, nil)
	r.ready()
	c := r.dial()
	read(t, c) // Node's snapshot
	db := r.svc.ctl.DB()
	if _, err := db.Exec(`UPDATE chat_threads SET is_generating = 1 WHERE id = 'th1'`); err != nil {
		t.Fatal(err)
	}
	r.svc.rollbackIdleGenerating("th1")
	r.log.waitFor(t, "node:broadcast thread_generating")
	var gen int
	if err := db.QueryRow(`SELECT is_generating FROM chat_threads WHERE id = 'th1'`).Scan(&gen); err != nil || gen != 0 {
		t.Fatalf("is_generating = %d (%v), want 0", gen, err)
	}
}
