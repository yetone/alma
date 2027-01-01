package cron

import (
	"database/sql"
	"testing"
	"time"
)

func TestSelfStartReleasesSocketForAdoptedRun(t *testing.T) {
	db := threadsDB(t)
	h := newHarness(t)
	job := h.reminder("main", "2026-09-12T16:07:27Z")
	h.due(job)
	first := h.dispatched(db, job, 1, `{"isCron":true,"cronFor":"current-thread"}`)

	s := &Service{DB: func() *sql.DB { return db }, Now: h.s.Now, Node: h.node, Settings: h.s.Settings}
	defer func() {
		s.Stop()
		if !s.Drain(5 * time.Second) {
			t.Error("scheduler did not stop")
		}
	}()
	s.SelfStart(h.dir, "UTC")
	if s.wsHold() != nil {
		t.Fatal("recovery events are blocked until Node starts or another job runs")
	}

	// The dial may wake Node. Its start must keep the adopted run in place.
	var adopted *activeGen
	key := mapKey(job.Val("id"))
	s.run(func(*task) { adopted = s.active[key] })
	if adopted == nil || !adopted.recovering || adopted.runID != first.runID {
		t.Fatalf("expected to resume run %s, got %+v", first.runID, adopted)
	}
	s.nodeStart(h.dir, "UTC")
	var current *activeGen
	s.run(func(*task) { current = s.active[key] })
	if current != adopted {
		t.Fatal("Node reset the scheduler during recovery")
	}
}
