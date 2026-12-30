package swarm

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func wantSwarmError(t *testing.T, err error, status int, code string) {
	t.Helper()
	var se *Error
	if !errors.As(err, &se) || se.Status != status || se.Code != code {
		t.Fatalf("want %d %s, got %v", status, code, err)
	}
}

func TestLimitPersistsAndChecksWholeGroup(t *testing.T) {
	r := newRig(t)
	id := r.add("pane", "w1:p1", "name", "a", "brief", "b").Swarm
	_, err := r.svc.Limit(obj("pane", "w1:p2", "maxMembers", 64.0))
	wantSwarmError(t, err, 403, "coordinator_only")
	for _, n := range []any{nil, true, "3", 1.0, 2.5, 129.0} {
		_, err := r.svc.Limit(obj("pane", "w1:p1", "maxMembers", n))
		wantSwarmError(t, err, 400, "bad_limit")
	}
	if got, err := r.svc.Limit(obj("pane", "w1:p1", "maxMembers", 3.0)); err != nil || got.MaxMembers != 3 {
		t.Fatal(got, err)
	}
	r.svc.Stop()
	r.svc = r.make()
	_, err = r.svc.Add(obj("pane", "w1:p2", "name", "shard", "brief", "b", "tasks", []any{"x", "y"}))
	wantSwarmError(t, err, 400, "too_many")
	r.add("pane", "w1:p1", "name", "b", "brief", "b")
	_, err = r.svc.Limit(obj("pane", "w1:p1", "maxMembers", 2.0))
	wantSwarmError(t, err, 409, "below_live")
	if got, err := r.svc.Status(obj("pane", "w1:p1")); err != nil || !strings.Contains(got.Text, "3/3 live") {
		t.Fatal(got, err)
	}
	if _, err := r.svc.Limit(obj("as", "you", "id", id, "maxMembers", 128.0)); err != nil {
		t.Fatal(err)
	}
	r.add("pane", "w1:p2", "name", "shard", "brief", "b", "tasks", []any{"x", "y"})
}

func TestPruneKeepsBoardAndHelpers(t *testing.T) {
	r := newRig(t)
	id := r.add("pane", "w1:p1", "name", "parser", "brief", "b").Swarm
	r.add("pane", "w1:p2", "name", "helper", "brief", "b")
	r.post("pane", "w1:p2", "text", "@coordinator @you old question")
	_, err := r.svc.Prune(obj("pane", "w1:p3"))
	wantSwarmError(t, err, 403, "coordinator_only")
	if _, err := r.svc.Kill(obj("pane", "w1:p1", "name", "parser")); err != nil {
		t.Fatal(err)
	}
	r.herdr.set("w1:p3", "idle")
	q := r.post("pane", "w1:p3", "text", "@you still open?")
	got, err := r.svc.Prune(obj("as", "you", "id", id))
	if err != nil || !reflect.DeepEqual(got.Pruned, []string{"parser"}) {
		t.Fatal(got, err)
	}
	if got, err = r.svc.Prune(obj("pane", "w1:p1")); err != nil || jsonx.MarshalString(got) != `{"pruned":[]}` {
		t.Fatal(got, err)
	}
	r.svc.Stop()
	r.svc = r.make()
	snap := r.snap("id", id)
	if len(snap["members"].([]any)) != 2 || member(snap, "helper")["parent"] != Coordinator {
		t.Fatal(snap["members"])
	}
	if posts := snap["posts"].([]any); len(posts) != q.Seq+1 || posts[q.Seq].(map[string]any)["kind"] != "system" {
		t.Fatal(posts)
	}
	r.wantAsks("prune does not answer another question", q.Seq)
	if !strings.Contains(jsonx.MarshalString(snap["edges"]), `"from":"parser"`) {
		t.Fatal(snap["edges"])
	}
	if read, err := r.svc.Read(obj("pane", "w1:p1", "since", "0")); err != nil || !strings.Contains(read.Text, "old question") {
		t.Fatal(read, err)
	}
	if st, err := r.svc.Status(obj("pane", "w1:p1")); err != nil || strings.Contains(st.Text, "@parser") {
		t.Fatal(st, err)
	}
	_, err = r.svc.Add(obj("pane", "w1:p1", "name", "parser", "brief", "b"))
	wantSwarmError(t, err, 409, "name_taken")
}

func TestResetWithWorkersAndWaiter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		s := r.svc
		id := r.add("pane", "w1:p1", "name", "a", "brief", "b", "tasks", []any{"x", "y"}).Swarm
		r.herdr.panes[1].tab = "w1:t1" // shares the coordinator's tab
		_, err := s.Reset(obj("pane", "w1:p2", "force", true))
		wantSwarmError(t, err, 403, "coordinator_only")
		if _, err := s.End(obj("id", id)); err != nil {
			t.Fatal(err)
		}
		_, err = s.Reset(obj("pane", "w1:p1", "force", "true"))
		wantSwarmError(t, err, 409, "live_workers")
		if !strings.Contains(err.Error(), "--force") || len(r.herdr.calls) != 0 {
			t.Fatal(err, r.herdr.calls)
		}
		done := make(chan error, 1)
		go func() {
			_, err := s.Wait(t.Context(), obj("pane", "w1:p1"))
			done <- err
		}()
		synctest.Wait()
		if len(s.waiters) != 1 {
			t.Fatal("wait not registered")
		}
		work := filepath.Join(r.dir, id, "work")
		if err := os.Mkdir(work, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, "draft"), []byte("uncommitted"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Reset(obj("as", "you", "id", id, "force", true)); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		wantSwarmError(t, <-done, 404, "not_in_swarm")
		if len(s.waiters)+len(s.swarms)+len(s.order)+len(s.posts)+len(s.plans)+len(s.live) != 0 {
			t.Fatal("reset left swarm state")
		}
		if !reflect.DeepEqual(r.herdr.paneIDs(), []string{"w1:p1"}) || len(r.herdr.calls) != 2 {
			t.Fatal(r.herdr.paneIDs(), r.herdr.calls)
		}
		if got, err := os.ReadFile(filepath.Join(work, "draft")); err != nil || string(got) != "uncommitted" {
			t.Fatal("lost worker's copy", err)
		}
		if r.snap("pane", "w1:p1")["swarm"] != nil || len(s.List().Swarms) != 0 {
			t.Fatal("still attached")
		}
		fresh := r.add("pane", "w1:p1", "name", "a", "brief", "new")
		if fresh.Swarm == id || r.snap("id", fresh.Swarm)["total"] != 1.0 {
			t.Fatal(fresh)
		}
		s.Stop()
		r.svc = r.make()
		if got := r.svc.List().Swarms; len(got) != 1 || got[0].ID != fresh.Swarm {
			t.Fatal(got)
		}
	})
}

type delayedStart struct {
	*fakeHerdr
	resume chan struct{}
}

func (h delayedStart) Start(body *jsonx.Object) (Started, error) {
	<-h.resume
	return h.fakeHerdr.Start(body)
}

func TestResetDuringAdd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		h := delayedStart{r.herdr, make(chan struct{})}
		r.svc.o.Host = func() Host { return h }
		done := make(chan error, 1)
		go func() {
			_, err := r.svc.Add(obj("pane", "w1:p1", "name", "a", "brief", "b", "tasks", []any{"x"}))
			done <- err
		}()
		synctest.Wait()
		if _, err := r.svc.Reset(obj("pane", "w1:p1", "force", true)); err != nil {
			t.Fatal(err)
		}
		close(h.resume)
		wantSwarmError(t, <-done, 409, "swarm_reset")
		if len(r.herdr.paneIDs()) != 1 || len(r.svc.plans) != 0 || len(r.make().List().Swarms) != 0 {
			t.Fatal("a late start left a pane or brought the swarm back")
		}
	})
}

func TestResetDuringRevive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.add("pane", "w1:p1", "name", "a", "brief", "b")
		r.herdr.panes = r.herdr.panes[:1]
		r.advance(120_000)
		h := delayedStart{r.herdr, make(chan struct{})}
		r.svc.o.Host = func() Host { return h }
		r.post("pane", "w1:p1", "text", "@a one more thing")
		r.svc.Sweep()
		synctest.Wait()
		if _, err := r.svc.Reset(obj("pane", "w1:p1", "force", true)); err != nil {
			t.Fatal(err)
		}
		close(h.resume)
		synctest.Wait()
		if len(r.herdr.startsCopy()) != 2 || len(r.herdr.paneIDs()) != 1 || len(r.make().List().Swarms) != 0 {
			t.Fatal("a late revival left a pane or brought the swarm back")
		}
	})
}

type failFirstClose struct {
	*fakeHerdr
	tries int
}

func (h *failFirstClose) Call(method string, params *jsonx.Object) error {
	h.tries++
	if h.tries == 1 {
		return errors.New("close failed")
	}
	return h.fakeHerdr.Call(method, params)
}

func TestResetReportsFailedCloses(t *testing.T) {
	r := newRig(t)
	h := &failFirstClose{fakeHerdr: r.herdr}
	r.svc.o.Host = func() Host { return h }
	r.add("pane", "w1:p1", "name", "a", "brief", "b")
	r.add("pane", "w1:p1", "name", "b", "brief", "b")
	_, err := r.svc.Reset(obj("pane", "w1:p1", "force", true))
	wantSwarmError(t, err, 502, "close_failed")
	if !strings.Contains(err.Error(), "w1:p2") || !reflect.DeepEqual(r.herdr.paneIDs(), []string{"w1:p1", "w1:p2"}) || len(r.make().List().Swarms) != 0 {
		t.Fatal(err, r.herdr.paneIDs())
	}
}

func TestLiveMemberLimit(t *testing.T) {
	r := newRig(t)
	for _, name := range []string{"a", "b", "c", "d"} {
		n := 12
		if name == "d" {
			n = 3
		}
		group := r.add("pane", "w1:p1", "name", name, "brief", "b", "n", float64(n))
		for _, x := range group.Added {
			r.post("pane", x.Pane, "text", "@coordinator [done] ready")
		}
	}
	next := obj("pane", "w1:p1", "name", "extra", "brief", "b")
	_, err := r.svc.Add(next)
	wantSwarmError(t, err, 400, "too_many") // [done] is not killed
	for _, name := range []string{"a", "b", "c", "d"} {
		if _, err := r.svc.Kill(obj("pane", "w1:p1", "name", name)); err != nil {
			t.Fatal(err)
		}
	}
	r.svc.Stop()
	r.svc = r.make()
	if _, err := r.svc.Add(next); err != nil {
		t.Fatal(err)
	}
	snap := r.snap("pane", "w1:p1")
	if len(snap["members"].([]any)) != 41 || len(snap["posts"].([]any)) < 41 || len(snap["edges"].([]any)) < 39 {
		t.Fatal("lost historical members or posts")
	}
	if got := r.svc.List().Swarms[0].Counts; got.Members != 2 || got.Workers != 1 {
		t.Fatal(got)
	}
}
