package lead

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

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
