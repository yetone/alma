package bots

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// rotateSpyHost wraps fakeHost to record create/stop/delete ordering, inject
// CreateRoomLane errors, or pause before/after CreateRoomLane for race tests.
type rotateSpyHost struct {
	*fakeHost
	spyMu         sync.Mutex
	events        []string
	recordStops   bool
	createErr     error
	onCreateFn    func(room, botID string)
	afterCreateFn func(room, botID, newLane string)
	laneOrder     []string
}

func (h *rotateSpyHost) record(ev string) {
	h.spyMu.Lock()
	h.events = append(h.events, ev)
	h.spyMu.Unlock()
}

func (h *rotateSpyHost) snapshotEvents() []string {
	h.spyMu.Lock()
	defer h.spyMu.Unlock()
	return append([]string(nil), h.events...)
}

func (h *rotateSpyHost) clearEventsLog() {
	h.spyMu.Lock()
	h.events = nil
	h.spyMu.Unlock()
}

func (h *rotateSpyHost) setRecordStops(v bool) {
	h.spyMu.Lock()
	h.recordStops = v
	h.spyMu.Unlock()
}

func (h *rotateSpyHost) StopGeneration(threadID string) {
	h.spyMu.Lock()
	rec := h.recordStops
	h.spyMu.Unlock()
	if rec {
		h.record("stop:" + threadID)
	}
	h.fakeHost.StopGeneration(threadID)
}

// RoomLanes mirrors SQLite's ORDER BY created_at ASC (newest lane wins per bot).
func (h *rotateSpyHost) RoomLanes(_ context.Context, room string) map[string]string {
	h.spyMu.Lock()
	order := append([]string(nil), h.laneOrder...)
	h.spyMu.Unlock()
	h.fakeHost.mu.Lock()
	defer h.fakeHost.mu.Unlock()
	out := map[string]string{}
	seen := map[string]bool{}
	for _, id := range order {
		if rb, ok := h.fakeHost.lanes[id]; ok && rb[0] == room {
			out[rb[1]] = id
			seen[id] = true
		}
	}
	for id, rb := range h.fakeHost.lanes {
		if rb[0] == room && !seen[id] && out[rb[1]] == "" {
			out[rb[1]] = id
		}
	}
	return out
}

func (h *rotateSpyHost) CreateRoomLane(ctx context.Context, room, botID, title, model string) (string, error) {
	h.spyMu.Lock()
	cb := h.onCreateFn
	h.spyMu.Unlock()
	if cb != nil {
		cb(room, botID)
	}
	h.spyMu.Lock()
	err := h.createErr
	h.spyMu.Unlock()
	if err != nil {
		return "", err
	}
	id, err := h.fakeHost.CreateRoomLane(ctx, room, botID, title, model)
	if err == nil {
		h.spyMu.Lock()
		h.laneOrder = append(h.laneOrder, id)
		afterCb := h.afterCreateFn
		h.spyMu.Unlock()
		h.record("create:" + id)
		if afterCb != nil {
			afterCb(room, botID, id)
		}
	}
	return id, err
}

func (h *rotateSpyHost) DeleteThread(ctx context.Context, id string) error {
	err := h.fakeHost.DeleteThread(ctx, id)
	if err == nil {
		h.record("delete:" + id)
	}
	return err
}

func (h *rotateSpyHost) hasLane(id string) bool {
	h.fakeHost.mu.Lock()
	defer h.fakeHost.mu.Unlock()
	_, ok := h.fakeHost.lanes[id]
	return ok
}

// Long lane (> roomLaneRotateAt messages) must follow Create -> Swap -> Rebind -> Delete:
// onLaneRotated is invoked AFTER CreateRoomLane (and LaneOf swap) and BEFORE DeleteThread.
func TestRoomLaneRotateLongLaneOrderAndCallback(t *testing.T) {
	g := soloFixture(t)
	spy := &rotateSpyHost{fakeHost: g.host}
	g.orch.Attach(spy)
	g.set(func(h *fakeHost) {
		g.designs(h, replies(h, func(_ string, n int) string {
			return "reply-" + string(rune('a'+n))
		}))
	})

	g.owner(t, "@"+g.des.Slug+" initial turn")
	g.settle(t)
	oldLane := g.host.laneOf(g.room.ThreadID, g.des.ID)
	if oldLane == "" {
		t.Fatal("expected initial lane")
	}

	g.set(func(h *fakeHost) {
		h.laneTexts[oldLane] = make([]string, roomLaneRotateAt+1)
	})
	spy.clearEventsLog()
	spy.setRecordStops(true)

	var rotated [][2]string
	var mu sync.Mutex
	g.orch.SetOnLaneRotated(func(_ context.Context, oldID, newID string) {
		if !spy.hasLane(newID) {
			t.Errorf("newLane %s does not exist during onLaneRotated", newID)
		}
		if !spy.hasLane(oldID) {
			t.Errorf("oldLane %s was already deleted before onLaneRotated", oldID)
		}
		if bid, rid := g.orch.LaneOf(newID); bid != g.des.ID || rid != g.room.ThreadID {
			t.Errorf("LaneOf(%s) = (%q, %q) during onLaneRotated, want (%q, %q)", newID, bid, rid, g.des.ID, g.room.ThreadID)
		}
		if bid, _ := g.orch.LaneOf(oldID); bid != "" {
			t.Errorf("LaneOf(%s) = %q during onLaneRotated, want empty", oldID, bid)
		}
		mu.Lock()
		rotated = append(rotated, [2]string{oldID, newID})
		mu.Unlock()
		spy.record("rotate:" + oldID + "->" + newID)
	})

	g.owner(t, "@"+g.des.Slug+" trigger rotation")
	g.settle(t)

	newLane := g.host.laneOf(g.room.ThreadID, g.des.ID)
	if newLane == "" || newLane == oldLane {
		t.Fatalf("expected rotated lane != %q, got %q", oldLane, newLane)
	}
	if spy.hasLane(oldLane) {
		t.Fatalf("oldLane %s still present after rotation", oldLane)
	}
	mu.Lock()
	gotRot := append([][2]string(nil), rotated...)
	mu.Unlock()
	if !slices.Equal(gotRot, [][2]string{{oldLane, newLane}}) {
		t.Fatalf("onLaneRotated calls = %v, want [[%s %s]]", gotRot, oldLane, newLane)
	}
	wantEvs := []string{"create:" + newLane, "rotate:" + oldLane + "->" + newLane, "stop:" + oldLane, "delete:" + oldLane}
	if evs := spy.snapshotEvents(); !slices.Equal(evs, wantEvs) {
		t.Fatalf("event order = %v, want %v", evs, wantEvs)
	}
}

// Rotating a lane that still has an active generation (e.g. a lead turn that
// raced rotation) must call StopGeneration(oldLane) after onLaneRotated and
// before DeleteThread(oldLane).
func TestRoomLaneRotateStopsActiveGenerationBeforeDelete(t *testing.T) {
	g := soloFixture(t)
	spy := &rotateSpyHost{fakeHost: g.host}
	g.orch.Attach(spy)
	g.set(func(h *fakeHost) {
		g.designs(h, replies(h, func(_ string, n int) string {
			return "reply-" + string(rune('a'+n))
		}))
	})

	g.owner(t, "@"+g.des.Slug+" initial turn")
	g.settle(t)
	oldLane := g.host.laneOf(g.room.ThreadID, g.des.ID)
	if oldLane == "" {
		t.Fatal("expected initial lane")
	}

	activeStop := make(chan struct{})
	g.set(func(h *fakeHost) {
		h.laneTexts[oldLane] = make([]string, roomLaneRotateAt+1)
		if h.laneStops == nil {
			h.laneStops = map[string]chan struct{}{}
		}
		h.laneStops[oldLane] = activeStop
	})
	spy.clearEventsLog()
	spy.setRecordStops(true)

	g.orch.SetOnLaneRotated(func(_ context.Context, oldID, newID string) {
		select {
		case <-activeStop:
			t.Errorf("generation on %s was stopped before onLaneRotated finished", oldID)
		default:
		}
		spy.record("rotate:" + oldID + "->" + newID)
	})

	g.owner(t, "@"+g.des.Slug+" rotate with active gen")
	g.settle(t)

	newLane := g.host.laneOf(g.room.ThreadID, g.des.ID)
	if newLane == "" || newLane == oldLane {
		t.Fatalf("expected rotated lane != %q, got %q", oldLane, newLane)
	}
	select {
	case <-activeStop:
	default:
		t.Fatalf("active generation on rotated lane %s was not stopped before deletion", oldLane)
	}
	wantEvs := []string{"create:" + newLane, "rotate:" + oldLane + "->" + newLane, "stop:" + oldLane, "delete:" + oldLane}
	if evs := spy.snapshotEvents(); !slices.Equal(evs, wantEvs) {
		t.Fatalf("event order = %v, want %v", evs, wantEvs)
	}
}

// A CreateRoomLane failure during >80-message rotation must leave the old lane
// intact (neither deleted nor unbound) and must NOT invoke onLaneRotated.
func TestRoomLaneRotateCreateFailureKeepsOldLaneIntact(t *testing.T) {
	g := soloFixture(t)
	spy := &rotateSpyHost{fakeHost: g.host}
	g.orch.Attach(spy)
	g.set(func(h *fakeHost) {
		g.designs(h, replies(h, func(_ string, n int) string {
			return "reply-" + string(rune('a'+n))
		}))
	})

	g.owner(t, "@"+g.des.Slug+" first")
	g.settle(t)
	oldLane := g.host.laneOf(g.room.ThreadID, g.des.ID)
	if oldLane == "" {
		t.Fatal("expected initial lane")
	}

	g.set(func(h *fakeHost) {
		h.laneTexts[oldLane] = make([]string, roomLaneRotateAt+1)
	})
	spy.clearEventsLog()
	spy.spyMu.Lock()
	spy.createErr = errors.New("sqlite locked")
	spy.spyMu.Unlock()

	var rotatedCount int
	var mu sync.Mutex
	g.orch.SetOnLaneRotated(func(_ context.Context, oldID, newID string) {
		mu.Lock()
		rotatedCount++
		mu.Unlock()
		spy.record("rotate:" + oldID + "->" + newID)
	})

	g.owner(t, "@"+g.des.Slug+" second")
	g.settle(t)

	if got := g.host.laneOf(g.room.ThreadID, g.des.ID); got != oldLane {
		t.Fatalf("old lane destroyed on CreateRoomLane failure: laneOf=%q, want %q", got, oldLane)
	}
	if bid, rid := g.orch.LaneOf(oldLane); bid != g.des.ID || rid != g.room.ThreadID {
		t.Fatalf("LaneOf(%s) = (%q, %q), want (%q, %q)", oldLane, bid, rid, g.des.ID, g.room.ThreadID)
	}
	mu.Lock()
	rc := rotatedCount
	mu.Unlock()
	if rc != 0 {
		t.Fatalf("onLaneRotated called %d times on CreateRoomLane failure, want 0", rc)
	}
	if evs := spy.snapshotEvents(); len(evs) != 0 {
		t.Fatalf("unexpected events on CreateRoomLane failure: %v", evs)
	}

	// Once CreateRoomLane recovers, rotation creates -> rebinds -> deletes cleanly.
	spy.spyMu.Lock()
	spy.createErr = nil
	spy.spyMu.Unlock()

	g.owner(t, "@"+g.des.Slug+" third")
	g.settle(t)

	newLane := g.host.laneOf(g.room.ThreadID, g.des.ID)
	if newLane == "" || newLane == oldLane {
		t.Fatalf("expected new lane != %q, got %q", oldLane, newLane)
	}
	want := []string{"create:" + newLane, "rotate:" + oldLane + "->" + newLane, "delete:" + oldLane}
	if evs := spy.snapshotEvents(); !slices.Equal(evs, want) {
		t.Fatalf("event order = %v, want %v", evs, want)
	}
	if got := g.postsOf(g.des.ID); len(got) < 2 || !strings.HasPrefix(got[len(got)-1], "reply-") {
		t.Fatalf("unexpected posts: %v", got)
	}
}

// Stuck busy lane replacement in laneFailed must create the replacement lane,
// swap ownership, invoke onLaneRotated, and ONLY THEN delete the stuck lane.
func TestRoomLaneRotateStuckBusyLaneOrderAndCallback(t *testing.T) {
	g := soloFixture(t)
	spy := &rotateSpyHost{fakeHost: g.host}
	g.orch.Attach(spy)
	roomPreemptWait, roomLaneBusyWait = 10*time.Millisecond, 40*time.Millisecond

	late := make(chan struct{})
	g.set(func(h *fakeHost) {
		h.stopFn = func(string, int) bool { return false }
		g.designs(h, func(opts StartBotTurnOpts, _ <-chan struct{}) (string, string) {
			if strings.Contains(opts.UserText, "second ask") {
				return "blue", ""
			}
			<-late
			return "stale", ""
		})
	})

	g.owner(t, "@"+g.des.Slug+" first ask")
	g.waitDesigns(t, 1)
	oldLane := g.host.laneOf(g.room.ThreadID, g.des.ID)
	spy.clearEventsLog()

	var rotated [][2]string
	var mu sync.Mutex
	g.orch.SetOnLaneRotated(func(_ context.Context, oldID, newID string) {
		if !spy.hasLane(newID) {
			t.Errorf("newLane %s does not exist during onLaneRotated", newID)
		}
		if !spy.hasLane(oldID) {
			t.Errorf("stuck lane %s was deleted before onLaneRotated", oldID)
		}
		if bid, rid := g.orch.LaneOf(newID); bid != g.des.ID || rid != g.room.ThreadID {
			t.Errorf("LaneOf(%s) = (%q, %q) during onLaneRotated, want (%q, %q)", newID, bid, rid, g.des.ID, g.room.ThreadID)
		}
		mu.Lock()
		rotated = append(rotated, [2]string{oldID, newID})
		mu.Unlock()
		spy.record("rotate:" + oldID + "->" + newID)
		spy.setRecordStops(true)
	})

	g.owner(t, "@"+g.des.Slug+" second ask")
	waitForCondition(t, 5*time.Second, func() bool { return len(g.postsOf(g.des.ID)) == 1 })

	newLane := g.host.laneOf(g.room.ThreadID, g.des.ID)
	if newLane == "" || newLane == oldLane {
		t.Fatalf("expected replacement lane != %q, got %q", oldLane, newLane)
	}
	close(late)
	g.settle(t)

	mu.Lock()
	gotRot := append([][2]string(nil), rotated...)
	mu.Unlock()
	if !slices.Equal(gotRot, [][2]string{{oldLane, newLane}}) {
		t.Fatalf("onLaneRotated calls = %v, want [[%s %s]]", gotRot, oldLane, newLane)
	}
	wantEvs := []string{"create:" + newLane, "rotate:" + oldLane + "->" + newLane, "stop:" + oldLane, "delete:" + oldLane}
	if evs := spy.snapshotEvents(); !slices.Equal(evs, wantEvs) {
		t.Fatalf("event order = %v, want %v", evs, wantEvs)
	}
	if got := g.postsOf(g.des.ID); !slices.Equal(got, []string{"blue"}) {
		t.Fatalf("posts = %q, want [blue]", got)
	}
}

// When CreateRoomLane fails transiently inside laneFailed for a stuck busy
// lane, it must keep the stuck lane intact (neither deleted nor unbound, so
// its lead is never orphaned) and retry CreateRoomLane + rebind cleanly on the
// next attempt once CreateRoomLane succeeds.
func TestRoomLaneRotateStuckBusyLaneCreateFailureFallback(t *testing.T) {
	g := soloFixture(t)
	spy := &rotateSpyHost{fakeHost: g.host}
	g.orch.Attach(spy)
	roomPreemptWait, roomLaneBusyWait = 10*time.Millisecond, 40*time.Millisecond

	late := make(chan struct{})
	g.set(func(h *fakeHost) {
		h.stopFn = func(string, int) bool { return false }
		g.designs(h, func(opts StartBotTurnOpts, _ <-chan struct{}) (string, string) {
			if strings.Contains(opts.UserText, "second ask") {
				return "recovered", ""
			}
			<-late
			return "stale", ""
		})
	})

	g.owner(t, "@"+g.des.Slug+" first ask")
	g.waitDesigns(t, 1)
	oldLane := g.host.laneOf(g.room.ThreadID, g.des.ID)
	spy.clearEventsLog()

	var rotated [][2]string
	var rotMu sync.Mutex
	g.orch.SetOnLaneRotated(func(_ context.Context, oldID, newID string) {
		rotMu.Lock()
		rotated = append(rotated, [2]string{oldID, newID})
		rotMu.Unlock()
		spy.record("rotate:" + oldID + "->" + newID)
		spy.setRecordStops(true)
	})

	// Fail CreateRoomLane once (the first replacement attempt inside laneFailed),
	// verify on the retry that oldLane stayed intact (not deleted, still owned,
	// no premature callback), then allow CreateRoomLane to succeed.
	attempts := 0
	var intactChecked bool
	spy.spyMu.Lock()
	spy.onCreateFn = func(_, _ string) {
		spy.spyMu.Lock()
		attempts++
		attempt := attempts
		if attempt == 1 {
			spy.createErr = errors.New("temporary create error")
			spy.spyMu.Unlock()
			return
		}
		spy.createErr = nil
		spy.spyMu.Unlock()

		if attempt == 2 {
			intactChecked = true
			if !spy.hasLane(oldLane) {
				t.Errorf("stuck lane %s was prematurely deleted after transient CreateRoomLane failure", oldLane)
			}
			if bid, rid := g.orch.LaneOf(oldLane); bid != g.des.ID || rid != g.room.ThreadID {
				t.Errorf("LaneOf(%s) = (%q, %q) after transient failure, want (%q, %q)", oldLane, bid, rid, g.des.ID, g.room.ThreadID)
			}
			rotMu.Lock()
			rc := len(rotated)
			rotMu.Unlock()
			if rc != 0 {
				t.Errorf("onLaneRotated called %d times before replacement succeeded, want 0", rc)
			}
			if evs := spy.snapshotEvents(); len(evs) != 0 {
				t.Errorf("unexpected events before retry succeeded: %v", evs)
			}
		}
	}
	spy.spyMu.Unlock()

	g.owner(t, "@"+g.des.Slug+" second ask")
	waitForCondition(t, 5*time.Second, func() bool { return len(g.postsOf(g.des.ID)) == 1 })
	newLane := g.host.laneOf(g.room.ThreadID, g.des.ID)
	close(late)
	g.settle(t)

	if !intactChecked {
		t.Fatal("expected retry attempt to verify stuck lane stayed intact")
	}
	if newLane == "" || newLane == oldLane {
		t.Fatalf("expected new lane != %q, got %q", oldLane, newLane)
	}
	rotMu.Lock()
	gotRot := append([][2]string(nil), rotated...)
	rotMu.Unlock()
	if !slices.Equal(gotRot, [][2]string{{oldLane, newLane}}) {
		t.Fatalf("onLaneRotated calls = %v, want [[%s %s]]", gotRot, oldLane, newLane)
	}
	wantEvs := []string{"create:" + newLane, "rotate:" + oldLane + "->" + newLane, "stop:" + oldLane, "delete:" + oldLane}
	if evs := spy.snapshotEvents(); !slices.Equal(evs, wantEvs) {
		t.Fatalf("event order = %v, want %v", evs, wantEvs)
	}
	if spy.hasLane(oldLane) {
		t.Fatalf("stuck lane %s still present after successful rotation", oldLane)
	}
	if got := g.postsOf(g.des.ID); !slices.Equal(got, []string{"recovered"}) {
		t.Fatalf("posts = %q, want [recovered]", got)
	}
}

// If a member is removed while laneFailed's CreateRoomLane is failing for a
// stuck busy lane, laneFailed must NOT schedule a retry timer on the detached
// runner and must clean up stale lane maps.
func TestRoomLaneRotateStuckBusyLaneCreateFailureDetachedNoRetry(t *testing.T) {
	g := soloFixture(t)
	spy := &rotateSpyHost{fakeHost: g.host}
	g.orch.Attach(spy)
	roomPreemptWait, roomLaneBusyWait = 10*time.Millisecond, 40*time.Millisecond

	late := make(chan struct{})
	g.set(func(h *fakeHost) {
		h.stopFn = func(string, int) bool { return false }
		g.designs(h, func(opts StartBotTurnOpts, _ <-chan struct{}) (string, string) {
			<-late
			return "stale", ""
		})
	})

	g.owner(t, "@"+g.des.Slug+" first ask")
	g.waitDesigns(t, 1)
	oldLane := g.host.laneOf(g.room.ThreadID, g.des.ID)

	g.orch.mu.Lock()
	g.orch.laneInitLocked()
	if g.orch.laneSeen == nil {
		g.orch.laneSeen = map[string]time.Time{}
	}
	detachedRunner := g.orch.rooms[g.room.ThreadID].runners[g.des.ID]
	g.orch.laneLeft[oldLane] = true
	g.orch.laneSeen[oldLane] = time.Now()
	g.orch.mu.Unlock()
	if detachedRunner == nil {
		t.Fatal("expected active runner for designer")
	}

	var rotatedCount int
	var rotMu sync.Mutex
	g.orch.SetOnLaneRotated(func(_ context.Context, _, _ string) {
		rotMu.Lock()
		rotatedCount++
		rotMu.Unlock()
	})

	removed := make(chan struct{})
	var once sync.Once
	spy.spyMu.Lock()
	spy.createErr = errors.New("temporary create error")
	spy.onCreateFn = func(roomID, botID string) {
		if botID == g.des.ID {
			once.Do(func() {
				_, _ = g.orch.RemoveMember(context.Background(), roomID, botID)
				close(removed)
			})
		}
	}
	spy.spyMu.Unlock()

	g.owner(t, "@"+g.des.Slug+" second ask")
	select {
	case <-removed:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RemoveMember during laneFailed CreateRoomLane")
	}
	close(late)
	g.settle(t)

	g.orch.mu.Lock()
	retryScheduled := detachedRunner.retry != nil
	_, hasOwner := g.orch.laneOwners[oldLane]
	hasLeft := g.orch.laneLeft[oldLane]
	_, hasSeen := g.orch.laneSeen[oldLane]
	g.orch.mu.Unlock()

	if retryScheduled {
		t.Fatal("detached runner scheduled retry timer after CreateRoomLane failure")
	}
	if hasOwner || hasLeft || hasSeen {
		t.Fatalf("stale lane maps not cleaned for detached runner: owner=%v left=%v seen=%v", hasOwner, hasLeft, hasSeen)
	}
	rotMu.Lock()
	rc := rotatedCount
	rotMu.Unlock()
	if rc != 0 {
		t.Fatalf("onLaneRotated called %d times for detached runner, want 0", rc)
	}
}

// Permanent deletions (RemoveMember, DeleteRoom) must NOT call onLaneRotated.
func TestRoomLanePermanentDeleteDoesNotCallOnLaneRotated(t *testing.T) {
	g := newGroupFixture(t)
	spy := &rotateSpyHost{fakeHost: g.host}
	g.orch.Attach(spy)
	g.set(func(h *fakeHost) {
		h.smallFn = gateFn(`{"responseMode":"each"}`, `{"actionable": false, "reason": "-"}`)
		h.turnFn = func(opts StartBotTurnOpts, _ <-chan struct{}) (string, string) {
			if opts.BotID == g.des.ID || opts.BotID == g.dev.ID {
				return "hi from " + opts.BotID, ""
			}
			return "(no output)", ""
		}
	})

	g.owner(t, "hello everyone")
	g.settle(t)

	desLane := g.host.laneOf(g.room.ThreadID, g.des.ID)
	devLane := g.host.laneOf(g.room.ThreadID, g.dev.ID)
	if desLane == "" || devLane == "" {
		t.Fatalf("expected lanes for both members, got des=%q dev=%q", desLane, devLane)
	}

	var rotated [][2]string
	var mu sync.Mutex
	g.orch.SetOnLaneRotated(func(_ context.Context, oldID, newID string) {
		mu.Lock()
		rotated = append(rotated, [2]string{oldID, newID})
		mu.Unlock()
	})

	if _, err := g.orch.RemoveMember(g.ctx, g.room.ThreadID, g.des.ID); err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if spy.hasLane(desLane) {
		t.Fatalf("desLane %s still exists after RemoveMember", desLane)
	}

	if err := g.orch.DeleteRoom(g.ctx, g.room.ThreadID, true); err != nil {
		t.Fatalf("DeleteRoom: %v", err)
	}
	if spy.hasLane(devLane) {
		t.Fatalf("devLane %s still exists after DeleteRoom", devLane)
	}

	mu.Lock()
	gotRot := append([][2]string(nil), rotated...)
	mu.Unlock()
	if len(gotRot) != 0 {
		t.Fatalf("permanent deletion invoked onLaneRotated: %v", gotRot)
	}
}

// If a member is removed concurrently while CreateRoomLane is running during
// rotation, ensureLane must drop the orphan newLane and skip onLaneRotated.
func TestRoomLaneRotateDetachedRunnerDropsNewLane(t *testing.T) {
	g := soloFixture(t)
	spy := &rotateSpyHost{fakeHost: g.host}
	g.orch.Attach(spy)
	g.set(func(h *fakeHost) {
		g.designs(h, replies(h, func(_ string, n int) string { return "ok" }))
	})

	g.owner(t, "@"+g.des.Slug+" initial")
	g.settle(t)
	oldLane := g.host.laneOf(g.room.ThreadID, g.des.ID)
	g.set(func(h *fakeHost) {
		h.laneTexts[oldLane] = make([]string, roomLaneRotateAt+1)
	})
	spy.clearEventsLog()

	var rotatedCount int
	var mu sync.Mutex
	g.orch.SetOnLaneRotated(func(_ context.Context, _, _ string) {
		mu.Lock()
		rotatedCount++
		mu.Unlock()
	})

	var once sync.Once
	spy.spyMu.Lock()
	spy.onCreateFn = func(roomID, botID string) {
		if botID == g.des.ID {
			once.Do(func() {
				_, _ = g.orch.RemoveMember(context.Background(), roomID, botID)
			})
		}
	}
	spy.spyMu.Unlock()

	g.owner(t, "@"+g.des.Slug+" rotate while removed")
	g.settle(t)

	if lane := g.host.laneOf(g.room.ThreadID, g.des.ID); lane != "" {
		t.Fatalf("orphan lane left behind after concurrent RemoveMember: %q", lane)
	}
	mu.Lock()
	rc := rotatedCount
	mu.Unlock()
	if rc != 0 {
		t.Fatalf("onLaneRotated called %d times for removed runner, want 0", rc)
	}
}

// If RemoveMember runs AFTER CreateRoomLane inserts newLane (so RoomLanes
// returns only the newest lane newLane and dropRoomLanes only deletes newLane),
// ensureLane's !alive path must clean up lane maps and drop BOTH newLane and
// rotatedFrom so rotatedFrom does not leak in SQLite.
func TestRoomLaneRotateDetachedRunnerAfterCreateDropsBothLanes(t *testing.T) {
	g := soloFixture(t)
	spy := &rotateSpyHost{fakeHost: g.host}
	g.orch.Attach(spy)
	g.set(func(h *fakeHost) {
		g.designs(h, replies(h, func(_ string, n int) string { return "ok" }))
	})

	g.owner(t, "@"+g.des.Slug+" initial")
	g.settle(t)
	oldLane := g.host.laneOf(g.room.ThreadID, g.des.ID)
	if oldLane == "" {
		t.Fatal("expected initial lane")
	}
	g.set(func(h *fakeHost) {
		h.laneTexts[oldLane] = make([]string, roomLaneRotateAt+1)
	})
	g.orch.mu.Lock()
	g.orch.laneInitLocked()
	if g.orch.laneSeen == nil {
		g.orch.laneSeen = map[string]time.Time{}
	}
	g.orch.laneLeft[oldLane] = true
	g.orch.laneSeen[oldLane] = time.Now()
	g.orch.mu.Unlock()
	spy.clearEventsLog()

	var rotatedCount int
	var createdLane string
	var mu sync.Mutex
	g.orch.SetOnLaneRotated(func(_ context.Context, _, _ string) {
		mu.Lock()
		rotatedCount++
		mu.Unlock()
	})

	var once sync.Once
	spy.spyMu.Lock()
	spy.afterCreateFn = func(roomID, botID, newLane string) {
		if botID == g.des.ID {
			once.Do(func() {
				mu.Lock()
				createdLane = newLane
				mu.Unlock()
				// At this instant BOTH oldLane and newLane exist, so RoomLanes
				// returns only newLane and RemoveMember only drops newLane.
				_, _ = g.orch.RemoveMember(context.Background(), roomID, botID)
			})
		}
	}
	spy.spyMu.Unlock()

	g.owner(t, "@"+g.des.Slug+" rotate then remove after create")
	g.settle(t)

	mu.Lock()
	newLane := createdLane
	rc := rotatedCount
	mu.Unlock()
	if newLane == "" || newLane == oldLane {
		t.Fatalf("expected newLane created != %q, got %q", oldLane, newLane)
	}
	if spy.hasLane(newLane) {
		t.Fatalf("newLane %s leaked after concurrent RemoveMember", newLane)
	}
	if spy.hasLane(oldLane) {
		t.Fatalf("rotatedFrom %s leaked after concurrent RemoveMember post-CreateRoomLane", oldLane)
	}
	if lane := g.host.laneOf(g.room.ThreadID, g.des.ID); lane != "" {
		t.Fatalf("orphan lane left behind: %q", lane)
	}
	g.orch.mu.Lock()
	_, hasOwner := g.orch.laneOwners[oldLane]
	hasLeft := g.orch.laneLeft[oldLane]
	_, hasSeen := g.orch.laneSeen[oldLane]
	g.orch.mu.Unlock()
	if hasOwner || hasLeft || hasSeen {
		t.Fatalf("stale lane maps for rotatedFrom %s: owner=%v left=%v seen=%v", oldLane, hasOwner, hasLeft, hasSeen)
	}
	if rc != 0 {
		t.Fatalf("onLaneRotated called %d times for removed runner, want 0", rc)
	}
}
