package bots

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// laneQueryHost makes RoomLanes run a real query on the room's database, so
// GetRoom's single-connection contract is exercised by the test.
type laneQueryHost struct {
	*fakeHost
	db *sql.DB
}

func (h *laneQueryHost) RoomLanes(ctx context.Context, room string) map[string]string {
	var one int
	if err := h.db.QueryRowContext(ctx, `SELECT 1`).Scan(&one); err != nil {
		return map[string]string{}
	}
	return h.fakeHost.RoomLanes(ctx, room)
}

// GetRoom gives each member its hidden lane thread id when it has one, and
// leaves it empty for a member that has not thought in a lane yet. The read
// stays on one connection: RoomLanes runs only after the roster rows close.
func TestGetRoomExposesMemberLaneThreads(t *testing.T) {
	g := newGroupFixture(t)
	g.host.db.SetMaxOpenConns(1)
	lane, err := g.host.CreateRoomLane(g.ctx, g.room.ThreadID, g.des.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}

	// A missing host still returns the room, without lane ids.
	g.orch.Attach(nil)
	r, err := g.orch.GetRoom(g.ctx, g.room.ThreadID)
	if err != nil || r == nil || len(r.Members) != 3 {
		t.Fatalf("GetRoom without a host = %+v, %v", r, err)
	}
	for _, m := range r.Members {
		if m.LaneThreadID != "" {
			t.Errorf("member %s lane without a host = %q, want empty", m.BotID, m.LaneThreadID)
		}
	}

	// With RoomLanes querying the database, a held roster cursor would wait
	// forever for the pool's only connection.
	g.orch.Attach(&laneQueryHost{fakeHost: g.host, db: g.host.db})
	done := make(chan *BotRoomSummary, 1)
	go func() {
		r, _ := g.orch.GetRoom(g.ctx, g.room.ThreadID)
		done <- r
	}()
	select {
	case r = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("GetRoom needs a second connection while holding the roster cursor")
	}
	if r == nil || len(r.Members) != 3 {
		t.Fatalf("GetRoom = %+v, want the room with its three members", r)
	}
	seen := 0
	for _, m := range r.Members {
		switch m.BotID {
		case g.des.ID:
			seen++
			if m.LaneThreadID != lane {
				t.Errorf("member %s lane = %q, want %q", m.BotID, m.LaneThreadID, lane)
			}
		default:
			if m.LaneThreadID != "" {
				t.Errorf("member %s lane = %q, want empty", m.BotID, m.LaneThreadID)
			}
		}
	}
	if seen != 1 {
		t.Fatalf("Designer is not in the room's members: %+v", r.Members)
	}
}
