package autopilot

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// spendRunner is a fakeRunner whose agents' spending is known.
type spendRunner struct {
	*fakeRunner
	usd     map[string]float64 // pane -> USD
	session map[string]string  // pane -> session file, when not the pane's name
}

func (s *spendRunner) TrackCost(_ context.Context, pane, computer string, _ time.Time) (float64, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	usd, ok := s.usd[pane]
	if computer != "" || !ok {
		return 0, "", false
	}
	file := s.session[pane]
	if file == "" {
		file = pane + ".jsonl"
	}
	return usd, file, true
}

func (s *spendRunner) spend(pane string, usd float64) {
	s.mu.Lock()
	s.usd[pane] = usd
	s.mu.Unlock()
}

func (s *spendRunner) said() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.notifs, "\n")
}

var twoTracks = []TrackSpec{{ID: "t1", Agent: "claude"}, {ID: "t2", Agent: "claude"}}

type costRig struct {
	t      *testing.T
	mgr    *Manager
	runner *spendRunner
	dir    string
	now    time.Time
}

func newCostRig(t *testing.T, p Policy) *costRig {
	t.Helper()
	repo := initTestRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "score.txt"), []byte("10\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "score.txt"}, {"commit", "-q", "-m", "score"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	g := &costRig{t: t, dir: t.TempDir(), now: time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC)}
	g.runner = &spendRunner{fakeRunner: &fakeRunner{repo: repo}, usd: map[string]float64{}, session: map[string]string{}}
	g.mgr = NewManager(g.dir, g.runner, func() time.Time { return g.now })
	p.Enabled = true
	if _, err := g.mgr.StartRun(context.Background(), StartInput{
		BoardID: "b", CardID: "c", CardTitle: "Card", RepoRoot: repo, DefaultAgent: "claude",
		Verify: VerifySpec{
			Command: "cat score.txt | awk '{print \"score: \"$1}'",
			Metric:  &MetricSpec{Name: "score", Parser: "regex", Pattern: `score:\s*([0-9.]+)`, Direction: "lower"},
		},
		Policy: p,
	}); err != nil {
		t.Fatal(err)
	}
	g.mgr.Wait()
	return g
}

func (g *costRig) run() *RunState {
	g.t.Helper()
	d, err := g.mgr.GetRun("c", "", 50)
	if err != nil || d == nil {
		g.t.Fatalf("run: %v %v", d, err)
	}
	return d.Run
}

// change writes a track's score, has the attempt checked, and reads it back
// from the run's record.
func (g *costRig) change(track, score string) AttemptRecord {
	g.t.Helper()
	tr := findTrack(g.run(), track)
	if err := os.WriteFile(filepath.Join(tr.WorktreePath, "score.txt"), []byte(score+"\n"), 0o644); err != nil {
		g.t.Fatal(err)
	}
	a, err := g.mgr.CheckNow(context.Background(), "c", track, "score "+score, "Work")
	if err != nil || a == nil {
		g.t.Fatal(a, err)
	}
	g.mgr.Wait()
	d, err := g.mgr.GetRun("c", "", 50)
	if err != nil {
		g.t.Fatal(err)
	}
	for _, x := range d.Attempts {
		if x.ID == a.ID {
			return x
		}
	}
	g.t.Fatalf("attempt %s is not in the record", a.ID)
	return AttemptRecord{}
}

// watch is one look of the watchdog, and what it started.
func (g *costRig) watch(d time.Duration) {
	g.now = g.now.Add(d)
	g.mgr.WatchdogTick(context.Background())
	g.mgr.Wait()
}

// What an agent spends is written on its attempts, its track and the run.
func TestCostIsCounted(t *testing.T) {
	g := newCostRig(t, Policy{MaxCostUSD: 10})
	g.runner.spend("hc:t1", 1.5)
	if a := g.change("t1", "9"); a.CostUSD != 1.5 {
		t.Fatalf("first attempt: %+v", a)
	}
	g.runner.spend("hc:t1", 2.25)
	if a := g.change("t1", "8"); a.CostUSD != 0.75 {
		t.Fatalf("second attempt: %+v", a)
	}
	r := g.run()
	if r.CostUSD != 2.25 || r.Tracks[0].CostUSD != 2.25 || r.Status != "running" {
		t.Errorf("run %v track %v status %s", r.CostUSD, r.Tracks[0].CostUSD, r.Status)
	}
	// A new session in the same pane starts from nothing: the old one's
	// spending stays.
	g.runner.mu.Lock()
	g.runner.session["hc:t1"] = "next.jsonl"
	g.runner.usd["hc:t1"] = 0.5
	g.runner.mu.Unlock()
	g.watch(time.Minute)
	if r = g.run(); r.CostUSD != 2.75 {
		t.Errorf("after a new session: %v", r.CostUSD)
	}
}

// The limit stops the whole run while its agents are at work, and says so
// once (X: @Guyuan100z).
func TestCostLimitStopsARunAtWork(t *testing.T) {
	g := newCostRig(t, Policy{MaxCostUSD: 5, Tracks: twoTracks})
	if n := len(g.run().Tracks); n != 2 {
		t.Fatalf("%d tracks", n)
	}
	g.runner.spend("hc:t1", 3)
	g.runner.spend("hc:t2", 1)
	g.watch(time.Minute) // measured: 4
	g.watch(time.Minute)
	if r := g.run(); r.Status != "running" || r.CostUSD != 4 {
		t.Fatalf("under the limit: %s %v", r.Status, r.CostUSD)
	}
	g.runner.spend("hc:t2", 2.5)
	g.watch(time.Minute) // measured: 5.5
	g.watch(time.Minute) // stopped
	r := g.run()
	if r.Status != "needs_you" || !strings.Contains(strings.ToLower(r.StatusReason), "cost") {
		t.Fatalf("over the limit: %s %q", r.Status, r.StatusReason)
	}
	for _, tr := range r.Tracks {
		if tr.State != "escalated" {
			t.Errorf("track %s is %s", tr.ID, tr.State)
		}
	}
	if len(g.runner.interrupted) != 2 {
		t.Errorf("interrupted %v", g.runner.interrupted)
	}
	if n := strings.Count(g.runner.said(), "paused (needs you)"); n != 1 {
		t.Errorf("said %d times:\n%s", n, g.runner.said())
	}
	if len(g.runner.finished) != 0 {
		t.Errorf("a paused run is not finished: %v", g.runner.finished)
	}
	g.watch(time.Minute)
	if n := strings.Count(g.runner.said(), "paused (needs you)"); n != 1 {
		t.Errorf("said again:\n%s", g.runner.said())
	}
}

// An attempt that ends over the limit stops the other tracks as well.
func TestCostLimitAtTheEndOfAnAttempt(t *testing.T) {
	g := newCostRig(t, Policy{MaxCostUSD: 5, Tracks: twoTracks})
	g.runner.spend("hc:t1", 5)
	if a := g.change("t1", "9"); a.Status != "kept" {
		t.Fatalf("attempt: %+v", a)
	}
	if r := g.run(); r.Status != "needs_you" {
		t.Fatalf("status %s", r.Status)
	}
	if len(g.runner.interrupted) != 1 || g.runner.interrupted[0] != "hc:t2" {
		t.Errorf("interrupted %v", g.runner.interrupted)
	}
	if n := strings.Count(g.runner.said(), "paused (needs you)"); n != 1 {
		t.Errorf("said:\n%s", g.runner.said())
	}
}

// Going on after the limit grants the same amount once more.
func TestCostLimitResumed(t *testing.T) {
	g := newCostRig(t, Policy{MaxCostUSD: 5})
	g.runner.spend("hc:t1", 6)
	g.watch(time.Minute)
	g.watch(time.Minute)
	if r := g.run(); r.Status != "needs_you" {
		t.Fatalf("status %s", r.Status)
	}
	if _, err := g.mgr.ResumeRun(context.Background(), "c"); err != nil {
		t.Fatal(err)
	}
	g.mgr.Wait()
	g.runner.spend("hc:t1", 10.5)
	g.watch(time.Minute)
	g.watch(time.Minute)
	if r := g.run(); r.Status != "running" || r.CostUSD != 10.5 {
		t.Fatalf("4.5 of the second 5: %s %v", r.Status, r.CostUSD)
	}
	g.runner.spend("hc:t1", 11)
	g.watch(time.Minute)
	g.watch(time.Minute)
	if r := g.run(); r.Status != "needs_you" {
		t.Fatalf("the second 5 spent: %s", r.Status)
	}
}

func TestCostLimitKeepsPanesAcrossRestart(t *testing.T) {
	g := newCostRig(t, Policy{MaxCostUSD: 5, Tracks: twoTracks})
	g.runner.spend("hc:t1", 3)
	g.runner.spend("hc:t2", 2)
	g.watch(time.Minute) // measure
	g.watch(time.Minute) // pause

	g.mgr = NewManager(g.dir, g.runner, func() time.Time { return g.now })
	if r := g.run(); r.Status != "needs_you" || !r.CostLimitReached() {
		t.Fatalf("after restart: %s, spent %v", r.Status, r.CostUSD)
	}
	for _, pane := range []string{"hc:t1", "hc:t2"} {
		if !g.mgr.HasPane(pane) {
			t.Errorf("the board could claim %s while waiting for a new budget", pane)
		}
	}
	if _, err := g.mgr.ResumeRun(t.Context(), "c"); err != nil {
		t.Fatal(err)
	}
	g.watch(time.Minute)
	if r := g.run(); r.Status != "running" || r.CostBase != 5 {
		t.Errorf("after resume: %s, cost base %v", r.Status, r.CostBase)
	}
}

// -1 is no limit, and an agent whose spending can't be told stops nothing.
func TestCostWithoutALimit(t *testing.T) {
	g := newCostRig(t, Policy{MaxCostUSD: -1})
	g.runner.spend("hc:t1", 500)
	g.watch(time.Minute)
	g.watch(time.Minute)
	if r := g.run(); r.Status != "running" || r.CostUSD != 500 {
		t.Errorf("no limit: %s %v", r.Status, r.CostUSD)
	}
	g = newCostRig(t, Policy{MaxCostUSD: 1})
	g.watch(time.Minute)
	g.watch(time.Minute)
	if r := g.run(); r.Status != "running" || r.CostUSD != 0 {
		t.Errorf("unknown: %s %v", r.Status, r.CostUSD)
	}
}

// A run begun before the cost was counted is not stopped for what it had
// spent by then.
func TestCostOfARunBegunEarlier(t *testing.T) {
	g := newCostRig(t, Policy{MaxCostUSD: 5})
	g.mgr.mu.Lock()
	g.mgr.runs["c"].CostTracked = false
	g.mgr.mu.Unlock()
	g.runner.spend("hc:t1", 40)
	g.watch(time.Minute)
	g.watch(time.Minute)
	if r := g.run(); r.Status != "running" || r.CostUSD != 40 {
		t.Fatalf("%s %v", r.Status, r.CostUSD)
	}
	g.runner.spend("hc:t1", 45)
	g.watch(time.Minute)
	g.watch(time.Minute)
	if r := g.run(); r.Status != "needs_you" {
		t.Fatalf("5 more: %s", r.Status)
	}
}

// Work that passes is done, whatever it cost.
func TestCostLimitDoesNotHoldFinishedWork(t *testing.T) {
	g := newCostRig(t, Policy{MaxCostUSD: 5})
	target := 5.0
	g.mgr.mu.Lock()
	g.mgr.runs["c"].Verify.Metric.Target = &target
	g.mgr.mu.Unlock()
	g.runner.spend("hc:t1", 9)
	g.change("t1", "4")
	if r := g.run(); r.Status != "completed" || r.CostUSD != 9 {
		t.Errorf("%s %v (%s)", r.Status, r.CostUSD, r.StatusReason)
	}
}
