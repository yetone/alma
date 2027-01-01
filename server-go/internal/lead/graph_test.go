package lead

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lead/startref"
)

func TestGraphAlmaReservationPrecedesFirstTurn(t *testing.T) {
	r := newRig(t)
	b := obj(t, `{"lead":"alma:lead1","agent":"alma","title":"API","brief":"Implement the API"}`)
	ctx := startref.WithReservation(t.Context(), func(ref string) error {
		if ref != "alma:t2" || len(r.f.sent) != 0 {
			t.Fatal("reservation ran too late or for the wrong thread", ref, r.f.sent)
		}
		return errors.New("already claimed")
	})
	if _, err := r.svc.Spawn(ctx, b); err == nil || len(r.f.sent) != 0 || r.svc.IsChild("alma:t2") {
		t.Fatal("a refused reservation received the task", err, r.f.sent)
	}
	// Ordinary starts have no reservation and reuse the released number.
	expectAt(t, must(r.svc.Spawn(t.Context(), b)), map[string]any{"n": 1, "ref": "alma:t3"})
}

func TestGraphSpawnReservationSurvivesRestart(t *testing.T) {
	r := newRig(t)
	const lead, prefix = "alma:lead1", "Legion op_1 · node qa · attempt 1\n"
	type reservation struct{}
	s := r.open(Options{AllowSpawn: func(ctx context.Context, ref string) bool {
		return ref == lead && ctx.Value(reservation{}) == true
	}})
	t.Cleanup(s.Stop)
	must(s.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	b := obj(t, `{"lead":"alma:lead1","title":"QA","brief":"Legion op_1 · node qa · attempt 1\nInspect the build."}`)
	if _, err := s.Spawn(r.ctx, b); err == nil || len(r.f.sent) != 0 {
		t.Fatal("launched without a reservation", err, r.f.sent)
	}
	c := must(s.Spawn(context.WithValue(r.ctx, reservation{}, true), b))
	s.Stop()
	reloaded := r.open(Options{})
	defer reloaded.Stop()
	if ref, n := reloaded.FindSpawn(lead, prefix); ref != c.Val("ref") || n != 1 {
		t.Fatal("failed to reattach the original child", ref, n, c)
	}
	for _, other := range []string{"", "QA", "Legion op_1 · node qa · attempt 2\n"} {
		if ref, n := reloaded.FindSpawn(lead, other); ref != "" || n != 0 {
			t.Fatal("wrong attempt", other, ref, n)
		}
	}
}

type blockedThreadHost struct {
	*fake
	entered, release chan struct{}
}

func (h *blockedThreadHost) CreateThread(ctx context.Context, title, project, model, effort string) (string, error) {
	if title == "first" {
		close(h.entered)
		<-h.release
	}
	return h.fake.CreateThread(ctx, title, project, model, effort)
}

func TestGraphParallelSpawnsReserveCapacityAndNumbers(t *testing.T) {
	r := newRig(t)
	h := &blockedThreadHost{r.f, make(chan struct{}), make(chan struct{})}
	s := r.open(Options{Host: h})
	defer s.Stop()
	var once sync.Once
	unblock := func() { once.Do(func() { close(h.release) }) }
	defer unblock()
	must(s.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	s.lock()
	l := s.leads["alma:lead1"]
	for n := 1; n <= childrenMax-2; n++ {
		l.Children = append(l.Children, &childRec{Ref: "alma:existing-" + strconv.Itoa(n), N: n, Origin: "spawn", Agent: "alma"})
	}
	s.mu.Unlock()
	first := obj(t, `{"lead":"alma:lead1","title":"first","brief":"first node"}`)
	done := make(chan error, 1)
	go func() {
		_, err := s.Spawn(r.ctx, first)
		done <- err
	}()
	select {
	case <-h.entered:
	case <-time.After(time.Second):
		t.Fatal("spawn did not enter the host")
	}
	second := obj(t, `{"lead":"alma:lead1","title":"second","brief":"second node"}`)
	c := must(s.Spawn(r.ctx, second))
	expectAt(t, c, map[string]any{"n": childrenMax})
	if _, err := s.Spawn(r.ctx, second); err == nil || !strings.Contains(err.Error(), "alma lead archive") || len(h.sent) != 1 {
		t.Fatal("excess spawn should fail before touching the host", err, len(h.sent))
	}
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.sent[0].text, "thread #"+strconv.Itoa(childrenMax)) || !strings.Contains(h.sent[1].text, "thread #"+strconv.Itoa(childrenMax-1)) {
		t.Fatal("duplicate or incorrect thread number in a brief", h.sent)
	}
	if _, n := s.FindSpawn("alma:lead1", "first node"); n != childrenMax-1 {
		t.Fatal(n)
	}
	must(s.Archive(r.ctx, obj(t, `{"lead":"alma:lead1","child":"#60"}`)))
	second.Set("effort", "unknown")
	if _, err := s.Spawn(r.ctx, second); err == nil {
		t.Fatal("accepted invalid effort")
	}
	second.Set("effort", "")
	expectAt(t, must(s.Spawn(r.ctx, second)), map[string]any{"n": childrenMax + 1})
}

func TestGraphLeadCannotReviveOrHandOffObsoleteWork(t *testing.T) {
	r := newRig(t)
	s := r.svc
	must(s.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	child := must(s.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"QA","brief":"Inspect."}`)))
	ref := str(child.Val("ref"))
	s.o.AllowSend = func(lead, child string) bool { return lead != "alma:lead1" || child != ref }
	s.o.AllowSpawn = func(ctx context.Context, from string) bool { return from != ref }
	if _, err := s.Send(r.ctx, obj(t, `{"lead":"alma:lead1","child":"#1","text":"more"}`)); err == nil {
		t.Fatal("sent an obsolete attempt new work")
	}
	handoff := obj(t, `{"to":{"agent":"alma"},"note":"continue"}`)
	handoff.Set("from", ref)
	if _, err := s.Handoff(r.ctx, handoff); err == nil || len(r.f.sent) != 1 {
		t.Fatal("created an untracked handoff", err)
	}
}

// The first launch takes its snapshot, then a second one opens a pane.
// Herdr can publish that pane before the successful caller has its ID.
type overlapHost struct {
	*fake
	entered, opened, release chan struct{}
}

type overlapHerdr struct {
	fakeHerdr
	host *overlapHost
}

func (h *overlapHost) Herdr() Herdr { return overlapHerdr{fakeHerdr{h.fake}, h} }

func (h overlapHerdr) Start(ctx context.Context, b *jsonx.Object) (string, error) {
	switch b.Val("title") {
	case "Backend":
		close(h.host.entered)
		select {
		case <-h.host.opened:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return "", errors.New("could not open backend")
	case "Frontend":
		id, err := h.fakeHerdr.Start(ctx, b)
		h.host.setPane(0, "blocked")
		close(h.host.opened)
		<-h.host.release
		return id, err
	case "External", "Unavailable":
		// Another ordinary chat opened outside Lead while this start
		// was refused. It has no lead or child record yet.
		_, _ = h.fakeHerdr.Start(ctx, b)
		if b.Val("title") == "Unavailable" {
			h.host.setPane(0, "blocked")
			return "", &RPCError{Code: "open_failed", Message: "could not open backend"}
		}
		return "", errors.New("could not open backend")
	}
	return h.fakeHerdr.Start(ctx, b)
}

func TestGraphParallelHerdrFailureDoesNotBorrowAnotherPane(t *testing.T) {
	r := newRig(t)
	h := &overlapHost{r.f, make(chan struct{}), make(chan struct{}), make(chan struct{})}
	s := r.svc
	s.o.Host = h
	ctx, cancel := context.WithTimeout(r.ctx, 3*time.Second)
	defer cancel()
	must(s.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	back := obj(t, `{"lead":"alma:lead1","agent":"pi","title":"Backend","brief":"Implement the API"}`)
	front := obj(t, `{"lead":"alma:lead1","agent":"pi","title":"Frontend","brief":"Implement the form"}`)
	failed := make(chan error, 1)
	go func() {
		_, err := s.Spawn(ctx, back)
		failed <- err
	}()
	select {
	case <-h.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("backend did not reach Herdr")
	}
	started := make(chan error, 1)
	go func() {
		_, err := s.Spawn(r.ctx, front)
		started <- err
	}()
	select {
	case err := <-failed:
		if err == nil || !strings.Contains(err.Error(), "could not open backend") {
			t.Errorf("backend claimed the frontend pane or lost the launch error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("parallel launches did not reach Herdr independently")
	}
	close(h.release)
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if ref, n := s.FindSpawn("alma:lead1", "Implement the form"); ref != "herdr:w1:p2" || n != 2 {
		t.Fatalf("lost the frontend reservation: %s #%d", ref, n)
	}
	if ref, _ := s.FindSpawn("alma:lead1", "Implement the API"); ref != "" {
		t.Fatalf("failed launch created a child: %s", ref)
	}
	// Once both calls return, the usual recovery of an isolated
	// trust screen without an explicit pane ID must work again.
	c := must(s.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","agent":"pi","title":"Blocked","brief":"another task"}`)))
	expectAt(t, c, map[string]any{"ref": "herdr:w1:p99", "n": 3})
}

func TestHerdrFailureDoesNotAdoptAnUnrelatedNativeChat(t *testing.T) {
	for _, title := range []string{"External", "Unavailable"} {
		r := newRig(t)
		r.svc.o.Host = &overlapHost{fake: r.f}
		b := obj(t, `{"lead":"alma:lead1","agent":"pi","brief":"Implement the API"}`)
		b.Set("title", title)
		_, err := r.svc.Spawn(r.ctx, b)
		if err == nil || !strings.Contains(err.Error(), "could not open backend") || r.svc.IsChild("herdr:w1:p2") {
			t.Fatalf("%s: mistook an unrelated chat for the failed launch: %v", title, err)
		}
	}
}

func TestHerdrRecoveryLeavesKnownPaneOnItsLead(t *testing.T) {
	r := newRig(t)
	s := r.svc
	// A pane missing from the first snapshot can already be recorded
	// under a different lead. A subsequent snapshot brings it back.
	must(s.Attach(r.ctx, obj(t, `{"lead":"alma:lead1","child":"herdr:w1:p99"}`)))
	_, err := s.Spawn(r.ctx, obj(t, `{"lead":"alma:other","agent":"pi","title":"Blocked","brief":"new task"}`))
	if err == nil || !strings.Contains(err.Error(), "waiting on the user") {
		t.Fatalf("mistook a known pane for the failed launch: %v", err)
	}
	state := must(s.Status(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	expectAt(t, state, map[string]any{"children.0.ref": "herdr:w1:p99"})
}

func TestGraphReportsForgetOnlyDecidedChildren(t *testing.T) {
	r := newRig(t)
	s := r.svc
	const lead = "alma:lead1"
	must(s.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	a := must(s.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"API","brief":"Login API"}`)))
	b := must(s.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"Other","brief":"Another task"}`)))
	s.Sweep(r.ctx)
	r.f.setThread(str(at(a, "open.threadId")), "done", strp("Already submitted."))
	r.f.setThread(str(at(b, "open.threadId")), "done", strp("Please review my other work."))
	r.f.setLead(true, nil)
	s.Sweep(r.ctx)
	if len(r.f.turns()) != 0 {
		t.Fatal("woke a busy lead")
	}
	// Approval landed while the commander was busy. A restart should
	// drop the graph report, but still deliver the other child's reply.
	s.Stop()
	ref := str(a.Val("ref"))
	through := int64(0)
	opts := Options{KnownStops: func(key string) map[string]int64 {
		if key != lead {
			t.Fatal("unexpected lead", key)
		}
		return map[string]int64{ref: through}
	}}
	again := r.open(opts)
	t.Cleanup(again.Stop)
	r.f.setLead(false, nil)
	again.Sweep(r.ctx)
	if got := r.f.turns(); len(got) != 1 || strings.Contains(got[0].text, "Already submitted") || !strings.Contains(got[0].text, "Please review my other work") {
		t.Fatal("mixed pending reports", got)
	}
	again.Stop()
	through = r.now.Load()
	reopened := r.open(opts)
	defer reopened.Stop()
	reopened.Sweep(r.ctx)
	if got := r.f.turns(); len(got) != 1 {
		t.Fatal("replayed a settled report", got)
	}
	// The operation ended. New work the user gives this same thread
	// later must not be swallowed by its former graph.
	r.now.Add(10_000)
	must(reopened.Send(r.ctx, obj(t, `{"lead":"alma:lead1","child":"#1","text":"One more check"}`)))
	r.f.setThread(str(at(a, "open.threadId")), "done", strp("Follow-up also passed."))
	reopened.Sweep(r.ctx)
	if got := r.f.turns(); len(got) != 2 || !strings.Contains(got[1].text, "Follow-up also passed.") {
		t.Fatal("lost a new follow-up", got)
	}
}

func TestGraphSettledReportIsAcknowledgedOnDisk(t *testing.T) {
	r := leadWithDoneChild(t)
	ref := r.svc.leads["alma:lead1"].Children[0].Ref
	r.svc.o.KnownStops = func(lead string) map[string]int64 { return map[string]int64{ref: r.now.Load()} }
	r.svc.Sweep(r.ctx)
	if got := r.f.turns(); len(got) != 0 {
		t.Fatal("accepted child woke its commander", got)
	}
	r.svc.Stop()
	// Once acknowledged, even a normal Lead without Legion loaded
	// must not replay the saved report.
	fresh := r.open(Options{})
	defer fresh.Stop()
	fresh.Sweep(r.ctx)
	if got := r.f.turns(); len(got) != 0 {
		t.Fatal("replayed after restarting", got)
	}
}
