package lead

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// blockingLeadHost wraps *fake to control LeadTurn/Thread/AlmaStatus timing,
// record ChildLinker calls, and capture Changed broadcasts.
type blockingLeadHost struct {
	*fake
	mu           sync.Mutex
	links        [][2]string
	changedRefs  [][]string
	onLink       func(childID, leadID string)
	onThread     func(id string) *Thread
	onAlmaStatus func(id string) *AlmaStatus
	onLeadTurn   func(id, text string) (string, error)
}

func (h *blockingLeadHost) LinkLeadChild(_ context.Context, childThreadID, leadThreadID string) {
	h.mu.Lock()
	h.links = append(h.links, [2]string{childThreadID, leadThreadID})
	cb := h.onLink
	h.mu.Unlock()
	if cb != nil {
		cb(childThreadID, leadThreadID)
	}
}

func (h *blockingLeadHost) Changed(refs []string) {
	h.mu.Lock()
	h.changedRefs = append(h.changedRefs, append([]string(nil), refs...))
	h.mu.Unlock()
}

func (h *blockingLeadHost) Thread(ctx context.Context, id string) *Thread {
	h.mu.Lock()
	cb := h.onThread
	h.mu.Unlock()
	if cb != nil {
		return cb(id)
	}
	return h.fake.Thread(ctx, id)
}

func (h *blockingLeadHost) AlmaStatus(ctx context.Context, id string) *AlmaStatus {
	h.mu.Lock()
	cb := h.onAlmaStatus
	h.mu.Unlock()
	if cb != nil {
		return cb(id)
	}
	return h.fake.AlmaStatus(ctx, id)
}

func (h *blockingLeadHost) LeadTurn(ctx context.Context, id, text string) (string, error) {
	h.mu.Lock()
	cb := h.onLeadTurn
	h.mu.Unlock()
	if cb != nil {
		return cb(id, text)
	}
	return h.fake.LeadTurn(ctx, id, text)
}

type blockingPullHost struct {
	*pullFake
	mu         sync.Mutex
	onThread   func(id string) *Thread
	onLeadTurn func(id, text string) (string, error)
}

func (h *blockingPullHost) Thread(ctx context.Context, id string) *Thread {
	h.mu.Lock()
	cb := h.onThread
	h.mu.Unlock()
	if cb != nil {
		return cb(id)
	}
	return h.pullFake.Thread(ctx, id)
}

func (h *blockingPullHost) LeadTurn(ctx context.Context, id, text string) (string, error) {
	h.mu.Lock()
	cb := h.onLeadTurn
	h.mu.Unlock()
	if cb != nil {
		return cb(id, text)
	}
	return h.pullFake.LeadTurn(ctx, id, text)
}

func TestRebindLeadDeliversPendingReportAfterRotation(t *testing.T) {
	r := leadWithDoneChild(t)

	// Hold L1 busy so the child's stop is queued in s.pending["alma:lead1"] with Owed=true.
	r.f.setLead(true, nil)
	r.svc.Sweep(r.ctx)
	if n := len(r.f.turns()); n != 0 {
		t.Fatalf("expected 0 turns while busy, got %d", n)
	}

	// Simulate lane rotation: create L2, rebind, delete L1, release busy.
	r.f.mu.Lock()
	r.f.threads["lead2"] = &fakeThread{title: "Release 2.0 (new lane)", projectID: "ws1", state: "idle"}
	r.f.mu.Unlock()

	if !r.svc.RebindLead(r.ctx, "alma:lead1", "alma:lead2") {
		t.Fatal("RebindLead returned false, want true")
	}

	r.f.mu.Lock()
	delete(r.f.threads, "lead1")
	r.f.mu.Unlock()
	r.f.setLead(false, nil)

	r.svc.Sweep(r.ctx)
	ts := r.f.turns()
	if len(ts) != 1 || ts[0].threadID != "lead2" || !strings.Contains(ts[0].text, "<lead-report>") || !strings.Contains(ts[0].text, "All in.") {
		t.Fatalf("pending report not delivered to lead2: %+v", ts)
	}

	// Status, IsLeadThread, and ContextFor must point exclusively to lead2.
	if !r.svc.IsLeadThread("lead2") || r.svc.IsLeadThread("lead1") {
		t.Fatalf("IsLeadThread: lead1=%v lead2=%v", r.svc.IsLeadThread("lead1"), r.svc.IsLeadThread("lead2"))
	}
	if ctxText, ok := r.svc.ContextFor("lead2"); !ok || !strings.Contains(ctxText, "alma:lead2") {
		t.Fatalf("ContextFor(lead2) = (%v, %q)", ok, ctxText)
	}
	if _, ok := r.svc.ContextFor("lead1"); ok {
		t.Fatal("ContextFor(lead1) should be false after rebind")
	}
	if st, err := r.svc.Status(r.ctx, obj(t, `{"ref":"alma:lead2"}`)); err != nil || at(st, "lead.ref") != "alma:lead2" {
		t.Fatalf("Status(lead2) = (%v, %v)", st, err)
	}
	if _, err := r.svc.Status(r.ctx, obj(t, `{"ref":"alma:lead1"}`)); status(err) != 404 {
		t.Fatalf("Status(lead1) err = %v, want 404", err)
	}

	// Second sweep must not duplicate delivery.
	r.svc.Sweep(r.ctx)
	if n := len(r.f.turns()); n != 1 {
		t.Fatalf("duplicate delivery after rebind: %d turns", n)
	}
}

func TestRebindLeadChildFinishesAfterRotation(t *testing.T) {
	r := newRig(t)
	must(r.svc.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1","goal":"Ship feature"}`)))
	child := must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"Worker","brief":"Do work"}`)))
	cid := str(at(child, "open.threadId"))
	r.svc.Sweep(r.ctx)

	r.f.mu.Lock()
	r.f.threads["lead2"] = &fakeThread{title: "Room lane 2", projectID: "ws1", state: "idle"}
	r.f.mu.Unlock()

	if !r.svc.RebindLead(r.ctx, "alma:lead1", "alma:lead2") {
		t.Fatal("RebindLead returned false")
	}
	r.f.mu.Lock()
	delete(r.f.threads, "lead1")
	r.f.mu.Unlock()

	// Child finishes after rotation.
	r.f.setThread(cid, "done", strp("Finished after rotate."))
	r.svc.Sweep(r.ctx)

	ts := r.f.turns()
	if len(ts) != 1 || ts[0].threadID != "lead2" || !strings.Contains(ts[0].text, "Finished after rotate.") {
		t.Fatalf("turns = %+v, want 1 turn on lead2", ts)
	}

	links := must(r.svc.Links(r.ctx, obj(t, `{"ref":"alma:`+cid+`"}`)))
	if got := at(links, "ledBy.ref"); got != "alma:lead2" {
		t.Fatalf("child ledBy.ref = %v, want alma:lead2", got)
	}
	all := r.svc.All(r.ctx)
	if got := at(all, "leads.0.ref"); got != "alma:lead2" {
		t.Fatalf("All().leads[0].ref = %v, want alma:lead2", got)
	}
}

func TestRebindLeadInFlightDeliverReportsRaceSafe(t *testing.T) {
	r := newRig(t)
	h := &blockingLeadHost{fake: r.f}
	r.svc.o.Host = h

	must(r.svc.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	child := must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"Race","brief":"go"}`)))
	cid := str(at(child, "open.threadId"))
	r.svc.Sweep(r.ctx)
	r.f.setThread(cid, "done", strp("In-flight report."))

	r.f.mu.Lock()
	r.f.threads["lead2"] = &fakeThread{title: "Lane 2", projectID: "ws1", state: "idle"}
	r.f.mu.Unlock()

	entered := make(chan struct{})
	release := make(chan struct{})
	h.onLeadTurn = func(id, text string) (string, error) {
		if id == "lead1" {
			close(entered)
			<-release
			// Even if the in-flight tellLead returns "started" (so deliverReports calls
			// dropPending("alma:lead1")), dropPending must be a safe no-op because pending
			// already moved to alma:lead2.
			return "started", nil
		}
		return h.fake.LeadTurn(r.ctx, id, text)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		r.svc.Sweep(r.ctx)
	}()

	<-entered
	if !r.svc.RebindLead(r.ctx, "alma:lead1", "alma:lead2") {
		t.Fatal("RebindLead returned false during in-flight deliverReports")
	}
	r.f.mu.Lock()
	delete(r.f.threads, "lead1")
	r.f.mu.Unlock()
	close(release)
	<-done

	// Pending report must still exist on alma:lead2 and Owed must remain true.
	r.svc.lock()
	pend2 := r.svc.pending["alma:lead2"]
	l2 := r.svc.leads["alma:lead2"]
	owed := l2 != nil && len(l2.Children) == 1 && l2.Children[0].Owed
	r.svc.mu.Unlock()
	if pend2 == nil || !owed {
		t.Fatalf("in-flight dropPending clobbered rebound report: pend2=%v owed=%v", pend2, owed)
	}

	// Next sweep delivers the report to lead2.
	r.svc.Sweep(r.ctx)
	ts := r.f.turns()
	if len(ts) != 1 || ts[0].threadID != "lead2" || !strings.Contains(ts[0].text, "In-flight report.") {
		t.Fatalf("rebound report after in-flight race = %+v, want delivery to lead2", ts)
	}
}

func TestRebindLeadPersistsAcrossRestart(t *testing.T) {
	r := leadWithDoneChild(t)
	r.f.setLead(true, nil)
	r.svc.Sweep(r.ctx)

	r.f.mu.Lock()
	r.f.threads["lead2"] = &fakeThread{title: "Lane 2", projectID: "ws1", state: "idle"}
	r.f.mu.Unlock()

	if !r.svc.RebindLead(r.ctx, "alma:lead1", "alma:lead2") {
		t.Fatal("RebindLead returned false")
	}
	r.f.mu.Lock()
	delete(r.f.threads, "lead1")
	r.f.mu.Unlock()
	r.svc.Stop()

	// Reopen a fresh Service from leads.json.
	r.f.setLead(false, nil)
	again := r.open(Options{})
	t.Cleanup(again.Stop)

	if !again.IsLeadThread("lead2") || again.IsLeadThread("lead1") {
		t.Fatalf("after restart IsLeadThread: lead1=%v lead2=%v", again.IsLeadThread("lead1"), again.IsLeadThread("lead2"))
	}
	again.Sweep(r.ctx)
	ts := r.f.turns()
	if len(ts) != 1 || ts[0].threadID != "lead2" || !strings.Contains(ts[0].text, "All in.") {
		t.Fatalf("report lost across restart after rebind: %+v", ts)
	}
}

func TestRebindLeadClearsStaleFailureBackoff(t *testing.T) {
	r := leadWithDoneChild(t)
	r.f.setLead(false, errors.New("old lane transient failure"))
	r.svc.Sweep(r.ctx)

	// Verify lead1 is currently held back.
	if !r.svc.heldBack("alma:lead1") {
		t.Fatal("expected alma:lead1 to be held back after failure")
	}

	r.f.mu.Lock()
	r.f.threads["lead2"] = &fakeThread{title: "Lane 2", projectID: "ws1", state: "idle"}
	r.f.mu.Unlock()

	// Rebind without advancing r.now.
	if !r.svc.RebindLead(r.ctx, "alma:lead1", "alma:lead2") {
		t.Fatal("RebindLead returned false")
	}
	r.svc.lock()
	_, oldStillFailed := r.svc.failed["alma:lead1"]
	r.svc.mu.Unlock()
	if oldStillFailed {
		t.Fatal("stale failed entry for alma:lead1 was not cleared")
	}

	r.f.mu.Lock()
	delete(r.f.threads, "lead1")
	r.f.mu.Unlock()
	r.f.setLead(false, nil)

	// Immediate sweep at same timestamp delivers to lead2 with no backoff delay.
	r.svc.Sweep(r.ctx)
	ts := r.f.turns()
	if len(ts) != 1 || ts[0].threadID != "lead2" {
		t.Fatalf("turns = %+v, want immediate delivery to lead2", ts)
	}
}

func TestRebindLeadCallsChildLinkerOutsideLock(t *testing.T) {
	r := newRig(t)
	h := &blockingLeadHost{fake: r.f}
	r.svc.o.Host = h

	must(r.svc.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	c1Obj := must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"A1","brief":"b1"}`)))
	c2Obj := must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"A2","brief":"b2"}`)))
	must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","agent":"claude","title":"H1","brief":"bh"}`)))
	c1 := str(at(c1Obj, "open.threadId"))
	c2 := str(at(c2Obj, "open.threadId"))

	r.f.mu.Lock()
	r.f.threads["lead2"] = &fakeThread{title: "Lane 2", projectID: "ws1", state: "idle"}
	r.f.mu.Unlock()

	h.mu.Lock()
	h.links = nil
	h.changedRefs = nil
	h.onLink = func(_, leadID string) {
		// Acquiring s.mu inside LinkLeadChild would deadlock if s.mu were still held.
		if !r.svc.IsLeadThread(leadID) {
			t.Errorf("IsLeadThread(%s) false inside LinkLeadChild", leadID)
		}
	}
	h.mu.Unlock()

	if !r.svc.RebindLead(r.ctx, "alma:lead1", "alma:lead2") {
		t.Fatal("RebindLead returned false")
	}

	h.mu.Lock()
	links := append([][2]string(nil), h.links...)
	changed := append([][]string(nil), h.changedRefs...)
	h.mu.Unlock()

	wantLinks := [][2]string{{c1, "lead2"}, {c2, "lead2"}}
	if !slices.Equal(links, wantLinks) {
		t.Fatalf("LinkLeadChild calls = %v, want %v", links, wantLinks)
	}
	if len(changed) != 1 || !slices.Equal(changed[0], []string{"alma:lead1", "alma:lead2"}) {
		t.Fatalf("Changed calls = %v, want [[alma:lead1 alma:lead2]]", changed)
	}
}

func TestRebindLeadNonLeadNoOp(t *testing.T) {
	r := newRig(t)
	leadsFile := filepath.Join(r.dir, "leads.json")
	if _, err := os.Stat(leadsFile); !os.IsNotExist(err) {
		t.Fatalf("expected no leads.json initially, err=%v", err)
	}

	for _, tc := range [][2]string{
		{"", "alma:l2"},
		{"alma:l1", ""},
		{"not-a-ref", "alma:l2"},
		{"alma:l1", "not-a-ref"},
		{"alma:l1", "alma:l1"},
		{"alma:l1", "alma://thread/l1"},
		{"alma:not-a-lead", "alma:l2"},
	} {
		if r.svc.RebindLead(r.ctx, tc[0], tc[1]) {
			t.Fatalf("RebindLead(%q, %q) = true, want false", tc[0], tc[1])
		}
	}

	if _, err := os.Stat(leadsFile); !os.IsNotExist(err) {
		t.Fatalf("non-lead RebindLead wrote leads.json (stat err=%v)", err)
	}
}

func TestRebindLeadCollisionMerge(t *testing.T) {
	r := newRig(t)
	r.f.mu.Lock()
	r.f.threads["lead2"] = &fakeThread{title: "Lane 2", projectID: "ws1", state: "idle"}
	r.f.threads["c1"] = &fakeThread{title: "C1", state: "done"}
	r.f.threads["c2"] = &fakeThread{title: "C2", state: "done"}
	r.f.threads["c3"] = &fakeThread{title: "C3", state: "done"}
	r.f.mu.Unlock()

	r.svc.lock()
	r.svc.leads["alma:lead1"] = &leadRec{
		Ref:     "alma:lead1",
		Title:   "Old Title",
		Goal:    "Old Goal",
		Active:  true,
		Held:    true,
		Created: 1_000,
		Updated: 1_500,
		LastN:   4,
		Children: []*childRec{
			{Ref: "alma:c1", Agent: "alma", Title: "C1", N: 1},
			{Ref: "alma:c2", Agent: "alma", Title: "C2", N: 2, Owed: true, ReportedState: "done"},
		},
	}
	r.svc.leads["alma:lead2"] = &leadRec{
		Ref:     "alma:lead2",
		Title:   "New Title",
		Goal:    "",
		Active:  false,
		Held:    false,
		Created: 2_000,
		Updated: 2_500,
		LastN:   2,
		Children: []*childRec{
			{Ref: "alma:c1", Agent: "alma", Title: "C1", N: 1},
			{Ref: "alma:c3", Agent: "alma", Title: "C3", N: 2},
		},
	}
	r.svc.order = []string{"alma:lead1", "alma:lead2"}
	r.svc.pending["alma:lead1"] = &pendRec{refs: []string{"alma:c2"}, since: 1_200}
	r.svc.pending["alma:lead2"] = &pendRec{refs: []string{"alma:c3"}, since: 2_200}
	r.svc.pendOrder = []string{"alma:lead1", "alma:lead2"}
	r.svc.pendingNotes.set("alma:lead1", "lead mode on")
	r.svc.seenAt["alma:lead1"] = 9_000
	r.svc.seenAt["alma:lead2"] = 5_000
	r.svc.handoffs = []*handoffRec{
		{From: "alma:lead1", To: "alma:other", At: 100},
		{From: "alma:other", To: "alma:lead1", At: 200},
	}
	r.svc.mu.Unlock()

	if !r.svc.RebindLead(r.ctx, "alma:lead1", "alma:lead2") {
		t.Fatal("RebindLead collision returned false")
	}

	r.svc.lock()
	defer r.svc.mu.Unlock()
	if r.svc.leads["alma:lead1"] != nil {
		t.Fatal("alma:lead1 still present in s.leads")
	}
	if !slices.Equal(r.svc.order, []string{"alma:lead2"}) {
		t.Fatalf("s.order = %v, want [alma:lead2]", r.svc.order)
	}
	dst := r.svc.leads["alma:lead2"]
	if dst == nil {
		t.Fatal("alma:lead2 missing")
	}
	if !dst.Active || !dst.Held || dst.Goal != "Old Goal" || dst.Created != 1_000 || dst.LastN != 4 {
		t.Fatalf("merged lead fields mismatch: %+v", dst)
	}
	if len(dst.Children) != 3 {
		t.Fatalf("merged children len = %d, want 3", len(dst.Children))
	}
	// C1 (#1), C3 (#2), and C2 gets fresh nextN(dst) = 5 (since LastN=4 and #2 collided).
	nByRef := map[string]int{}
	for _, c := range dst.Children {
		nByRef[c.Ref] = c.N
	}
	if nByRef["alma:c1"] != 1 || nByRef["alma:c3"] != 2 || nByRef["alma:c2"] != 5 {
		t.Fatalf("merged child numbers = %v, want c1:1 c3:2 c2:5", nByRef)
	}
	pend := r.svc.pending["alma:lead2"]
	if pend == nil || pend.since != 1_200 || !slices.Equal(pend.refs, []string{"alma:c3", "alma:c2"}) {
		t.Fatalf("merged pending = %+v", pend)
	}
	if !slices.Equal(r.svc.pendOrder, []string{"alma:lead2"}) {
		t.Fatalf("pendOrder = %v, want [alma:lead2]", r.svc.pendOrder)
	}
	if note, ok := r.svc.pendingNotes.get("alma:lead2"); !ok || note != "lead mode on" {
		t.Fatalf("pendingNotes not migrated: ok=%v note=%q", ok, note)
	}
	if r.svc.seenAt["alma:lead2"] != 9_000 || r.svc.seenAt["alma:lead1"] != 0 {
		t.Fatalf("seenAt = %v", r.svc.seenAt)
	}
	if r.svc.handoffs[0].From != "alma:lead2" || r.svc.handoffs[1].To != "alma:lead2" {
		t.Fatalf("handoffs not rewritten: %+v %+v", r.svc.handoffs[0], r.svc.handoffs[1])
	}
}

func TestRebindLeadHerdrSyncsMarkers(t *testing.T) {
	r := newRig(t)
	hookDir := filepath.Join(r.dir, "hooks")
	r.svc.o.APIURL = func() string { return "http://127.0.0.1:23001" }
	r.svc.o.HookDir = hookDir

	must(r.svc.StartLead(r.ctx, obj(t, `{"ref":"herdr:w1:p1","self":true}`)))
	if _, err := os.Stat(filepath.Join(hookDir, "panes", PaneMarkerName("w1:p1"))); err != nil {
		t.Fatalf("expected marker for w1:p1: %v", err)
	}

	if !r.svc.RebindLead(r.ctx, "herdr:w1:p1", "herdr:w1:p2") {
		t.Fatal("RebindLead(herdr) returned false")
	}
	if _, err := os.Stat(filepath.Join(hookDir, "panes", PaneMarkerName("w1:p1"))); !os.IsNotExist(err) {
		t.Fatalf("old herdr marker still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(hookDir, "panes", PaneMarkerName("w1:p2"))); err != nil {
		t.Fatalf("new herdr marker missing: %v", err)
	}
}

// Counterfactual test: genuinely deleted lead thread must log
// `[lead] tell <ref>: thread gone, message dropped` and clear pending so
// subsequent sweeps do not loop.
func TestTellLeadGenuinelyDeletedThreadLogsAndDrops(t *testing.T) {
	r := leadWithDoneChild(t)
	r.f.mu.Lock()
	delete(r.f.threads, "lead1")
	r.f.mu.Unlock()

	var buf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	r.svc.Sweep(r.ctx)

	if n := len(r.f.turns()); n != 0 {
		t.Fatalf("expected 0 turns delivered to deleted lead, got %d", n)
	}
	wantLog := "[lead] tell alma:lead1: thread gone, message dropped"
	if !strings.Contains(buf.String(), wantLog) {
		t.Fatalf("expected log %q, got %q", wantLog, buf.String())
	}

	// Second sweep must not re-log or re-attempt delivery.
	buf.Reset()
	r.svc.Sweep(r.ctx)
	if strings.Contains(buf.String(), wantLog) {
		t.Fatalf("unexpected repeated drop log on second sweep: %q", buf.String())
	}
}

// If RebindLead moves a lead after deliverReports unlocks s.mu and before
// h.LeadTurn is invoked (whether oldLane still exists or was already deleted),
// tellTrackedLead must NOT launch a ghost turn on oldLane and must NOT emit a
// false thread-gone drop; the next sweep delivers the report to newLane.
func TestRebindLeadDeliverReportsSkipsGhostTurnBeforeLeadTurn(t *testing.T) {
	for _, deleteOld := range []bool{false, true} {
		name := "old_still_exists"
		if deleteOld {
			name = "old_already_deleted"
		}
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			h := &blockingLeadHost{fake: r.f}
			r.svc.o.Host = h

			must(r.svc.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
			child := must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"Worker","brief":"go"}`)))
			cid := str(at(child, "open.threadId"))
			r.svc.Sweep(r.ctx)
			r.f.setThread(cid, "done", strp("No ghost turn."))

			r.f.mu.Lock()
			r.f.threads["lead2"] = &fakeThread{title: "Lane 2", projectID: "ws1", state: "idle"}
			r.f.mu.Unlock()

			var buf bytes.Buffer
			origOut := log.Writer()
			log.SetOutput(&buf)
			t.Cleanup(func() { log.SetOutput(origOut) })

			var lead1Turns int
			var once sync.Once
			h.onThread = func(id string) *Thread {
				if id == "lead1" {
					once.Do(func() {
						if !r.svc.RebindLead(r.ctx, "alma:lead1", "alma:lead2") {
							t.Errorf("RebindLead returned false inside Thread")
						}
						if deleteOld {
							r.f.mu.Lock()
							delete(r.f.threads, "lead1")
							r.f.mu.Unlock()
						}
					})
				}
				return h.fake.Thread(r.ctx, id)
			}
			h.onLeadTurn = func(id, text string) (string, error) {
				if id == "lead1" {
					lead1Turns++
				}
				return h.fake.LeadTurn(r.ctx, id, text)
			}

			r.svc.Sweep(r.ctx)

			if lead1Turns != 0 {
				t.Fatalf("launched %d ghost turn(s) on rebound lead1, want 0", lead1Turns)
			}
			if strings.Contains(buf.String(), "thread gone, message dropped") {
				t.Fatalf("unexpected false thread-gone drop log: %q", buf.String())
			}

			// Next sweep delivers the report cleanly to lead2.
			r.svc.Sweep(r.ctx)
			ts := r.f.turns()
			if len(ts) != 1 || ts[0].threadID != "lead2" || !strings.Contains(ts[0].text, "No ghost turn.") {
				t.Fatalf("turns = %+v, want 1 turn delivered to lead2", ts)
			}
		})
	}
}

// If a concurrent collision-merge RebindLead merges oldLead into an existing
// dstLead while Sweep is refreshing oldLead's child, Sweep must NOT record a
// stop on the deleted oldLead key or mark the child already reported; the next
// sweep delivers the stop report to dstLead.
func TestRebindLeadSweepCollisionMergeDoesNotLoseStopReport(t *testing.T) {
	r := newRig(t)
	h := &blockingLeadHost{fake: r.f}
	r.svc.o.Host = h

	r.f.mu.Lock()
	r.f.threads["lead2"] = &fakeThread{title: "Lane 2", projectID: "ws1", state: "idle"}
	r.f.mu.Unlock()

	must(r.svc.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	must(r.svc.StartLead(r.ctx, obj(t, `{"ref":"alma:lead2"}`)))
	c1Obj := must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"C1","brief":"work"}`)))
	c1 := str(at(c1Obj, "open.threadId"))
	r.svc.Sweep(r.ctx)

	r.f.setThread(c1, "done", strp("Collision child done."))

	var once sync.Once
	h.onAlmaStatus = func(id string) *AlmaStatus {
		st := h.fake.AlmaStatus(r.ctx, id)
		if id == c1 {
			once.Do(func() {
				if !r.svc.RebindLead(r.ctx, "alma:lead1", "alma:lead2") {
					t.Errorf("collision RebindLead returned false during Sweep")
				}
				r.f.mu.Lock()
				delete(r.f.threads, "lead1")
				r.f.mu.Unlock()
			})
		}
		return st
	}

	r.svc.Sweep(r.ctx)

	r.svc.lock()
	oldPend := r.svc.pending["alma:lead1"]
	dst := r.svc.leads["alma:lead2"]
	var mergedChild *childRec
	if dst != nil {
		for _, c := range dst.Children {
			if c.Ref == AlmaRef(c1) {
				mergedChild = c
			}
		}
	}
	reportedAfterFirst := ""
	if mergedChild != nil {
		reportedAfterFirst = mergedChild.ReportedState
	}
	r.svc.mu.Unlock()

	if oldPend != nil {
		t.Fatalf("Sweep recorded pending on deleted oldLead key: %+v", oldPend)
	}
	if mergedChild == nil {
		t.Fatal("c1 missing from merged dst lead")
	}
	if reportedAfterFirst != "" {
		t.Fatalf("c1.ReportedState = %q after aborted oldLead sweep, want empty so next sweep reports to lead2", reportedAfterFirst)
	}

	// Next sweep observes c1 under lead2 and delivers the stop report.
	r.svc.Sweep(r.ctx)
	ts := r.f.turns()
	if len(ts) != 1 || ts[0].threadID != "lead2" || !strings.Contains(ts[0].text, "Collision child done.") {
		t.Fatalf("turns after collision-merge sweep = %+v, want 1 turn to lead2", ts)
	}
}

// If RebindLead moves a lead during fixPulls (either before LeadTurn or while
// LeadTurn is in flight), fixPulls must NOT mark j.r.Told = true on the
// rebound pull record; the next fixPulls delivers the CI failure report to
// newLane and then marks Told = true.
func TestRebindLeadFixPullsRebindRaceSafe(t *testing.T) {
	for _, tc := range []string{"before_lead_turn", "in_flight_lead_turn"} {
		t.Run(tc, func(t *testing.T) {
			r := newPullRig(t)
			bh := &blockingPullHost{pullFake: r.f}
			r.svc.o.Host = bh

			pane := r.spawn("Login")
			r.f.setPull(r.open12("pending"))
			r.stops(pane, "Opened "+pr12)
			r.f.setPull(r.open12("failure"))
			r.now.Add(30_000)
			r.svc.followPulls()
			r.svc.pullsWG.Wait()

			// Mark the pull record as gave up and ready to tell lead1.
			r.svc.lock()
			l1 := r.svc.leads["alma:lead1"]
			prRec := l1.Children[0].Pulls[0]
			prRec.Tries = 2
			prRec.Head = "aaa"
			prRec.GaveUp = true
			prRec.Told = false
			r.svc.mu.Unlock()

			turnsBefore := len(r.f.fake.turns())

			r.f.fake.mu.Lock()
			r.f.fake.threads["lead2"] = &fakeThread{title: "Lane 2", projectID: "ws1", state: "idle"}
			r.f.fake.mu.Unlock()

			var lead1Turns int
			var once sync.Once
			if tc == "before_lead_turn" {
				bh.onThread = func(id string) *Thread {
					if id == "lead1" {
						once.Do(func() {
							if !r.svc.RebindLead(r.ctx, "alma:lead1", "alma:lead2") {
								t.Errorf("RebindLead returned false")
							}
							r.f.fake.mu.Lock()
							delete(r.f.fake.threads, "lead1")
							r.f.fake.mu.Unlock()
						})
					}
					return bh.pullFake.Thread(r.ctx, id)
				}
				bh.onLeadTurn = func(id, text string) (string, error) {
					if id == "lead1" {
						lead1Turns++
					}
					return bh.pullFake.LeadTurn(r.ctx, id, text)
				}
				r.svc.fixPulls(r.ctx)
				if lead1Turns != 0 {
					t.Fatalf("fixPulls launched %d ghost turn(s) on rebound lead1, want 0", lead1Turns)
				}
			} else {
				entered := make(chan struct{})
				release := make(chan struct{})
				bh.onLeadTurn = func(id, text string) (string, error) {
					if id == "lead1" {
						close(entered)
						<-release
						return "started", nil
					}
					return bh.pullFake.LeadTurn(r.ctx, id, text)
				}
				done := make(chan struct{})
				go func() {
					defer close(done)
					r.svc.fixPulls(r.ctx)
				}()
				<-entered
				if !r.svc.RebindLead(r.ctx, "alma:lead1", "alma:lead2") {
					t.Fatal("RebindLead returned false during in-flight fixPulls")
				}
				r.f.fake.mu.Lock()
				delete(r.f.fake.threads, "lead1")
				r.f.fake.mu.Unlock()
				close(release)
				<-done
			}

			r.svc.lock()
			toldAfterRace := prRec.Told
			r.svc.mu.Unlock()
			if toldAfterRace {
				t.Fatal("fixPulls marked prRec.Told = true despite concurrent RebindLead")
			}

			// Next fixPulls delivers the CI failure report to lead2 and marks Told = true.
			r.svc.fixPulls(r.ctx)

			r.svc.lock()
			toldAfterRetry := prRec.Told
			r.svc.mu.Unlock()
			if !toldAfterRetry {
				t.Fatal("prRec.Told still false after delivery to lead2")
			}
			ts := r.f.fake.turns()[turnsBefore:]
			if len(ts) != 1 || ts[0].threadID != "lead2" || !strings.Contains(ts[0].text, pr12) {
				t.Fatalf("turns = %+v, want 1 CI failure report delivered to lead2", ts)
			}
		})
	}
}

// No-collision RebindLead must filter out any child whose canonical ref equals
// newRef so a lead can never become its own child.
func TestRebindLeadNoCollisionFiltersSelfChild(t *testing.T) {
	r := newRig(t)
	h := &blockingLeadHost{fake: r.f}
	r.svc.o.Host = h

	r.f.mu.Lock()
	r.f.threads["lead2"] = &fakeThread{title: "Lane 2", projectID: "ws1", state: "idle"}
	r.f.threads["child1"] = &fakeThread{title: "Child 1", projectID: "ws1", state: "done"}
	r.f.mu.Unlock()

	r.svc.lock()
	r.svc.leads["alma:lead1"] = &leadRec{
		Ref:     "alma:lead1",
		Active:  true,
		Created: 1_000,
		Updated: 1_500,
		LastN:   3,
		Children: []*childRec{
			{Ref: "alma:child1", Agent: "alma", Title: "Child 1", N: 1, Owed: true},
			{Ref: "alma:lead2", Agent: "alma", Title: "Self Canonical", N: 2, Owed: true},
			{Ref: "alma://thread/lead2", Agent: "alma", Title: "Self URI", N: 3, Owed: true},
		},
	}
	r.svc.order = []string{"alma:lead1"}
	r.svc.pending["alma:lead1"] = &pendRec{refs: []string{"alma:child1", "alma:lead2"}, since: 1_200}
	r.svc.pendOrder = []string{"alma:lead1"}
	r.svc.mu.Unlock()

	if !r.svc.RebindLead(r.ctx, "alma:lead1", "alma:lead2") {
		t.Fatal("RebindLead returned false")
	}

	r.svc.lock()
	l2 := r.svc.leads["alma:lead2"]
	var refs []string
	if l2 != nil {
		for _, c := range l2.Children {
			refs = append(refs, c.Ref)
		}
	}
	pend2 := r.svc.pending["alma:lead2"]
	var pendRefs []string
	if pend2 != nil {
		pendRefs = append([]string(nil), pend2.refs...)
	}
	r.svc.mu.Unlock()

	if !slices.Equal(refs, []string{"alma:child1"}) {
		t.Fatalf("lead2 children = %v, want [alma:child1]", refs)
	}
	if !slices.Equal(pendRefs, []string{"alma:child1"}) {
		t.Fatalf("lead2 pending refs = %v, want [alma:child1]", pendRefs)
	}

	h.mu.Lock()
	links := append([][2]string(nil), h.links...)
	h.mu.Unlock()
	if !slices.Equal(links, [][2]string{{"child1", "lead2"}}) {
		t.Fatalf("LinkLeadChild calls = %v, want [[child1 lead2]]", links)
	}
}
