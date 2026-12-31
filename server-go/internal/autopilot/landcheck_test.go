package autopilot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// landRig is a card whose one attempt has passed, in a repository that other
// cards land in too.
type landRig struct {
	t      *testing.T
	mgr    *Manager
	runner *fakeRunner
	repo   string
	base   string
	log    string   // a line for each time the check ran
	told   []string // what the user was told since the landing
}

func newLandRig(t *testing.T, verify VerifySpec) *landRig {
	t.Helper()
	g := &landRig{t: t, repo: initTestRepo(t), base: t.TempDir(), log: filepath.Join(t.TempDir(), "ran")}
	g.runner = &fakeRunner{repo: g.repo}
	g.mgr = NewManager(g.base, g.runner, time.Now)
	verify.Command = "echo ran >> " + shQuote(g.log) + "; " + verify.Command
	g.write(g.repo, "score.txt", "100")
	g.commit("score")
	if _, err := g.mgr.StartRun(context.Background(), StartInput{
		BoardID: "b_l", CardID: "c_l", CardTitle: "Use the new helper", RepoRoot: g.repo, DefaultAgent: "claude",
		Verify: verify, Policy: Policy{Enabled: true, MaxAttempts: 5},
	}); err != nil {
		t.Fatal(err)
	}
	g.mgr.Wait()
	return g
}

// shQuote quotes a path for sh.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (g *landRig) write(dir, name, text string) {
	g.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text+"\n"), 0o644); err != nil {
		g.t.Fatal(err)
	}
}

// commit is another card's work, landed in the repository.
func (g *landRig) commit(msg string) {
	g.t.Helper()
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", msg}} {
		if _, err := gitRun(context.Background(), g.repo, args...); err != nil {
			g.t.Fatal(err)
		}
	}
}

func (g *landRig) run() *RunState {
	g.t.Helper()
	d, err := g.mgr.GetRun("c_l", "", 10)
	if err != nil || d == nil {
		g.t.Fatalf("no run: %v", err)
	}
	return d.Run
}

// attempt has the card's agent write a file, and wants it kept.
func (g *landRig) attempt(name, text string) {
	g.t.Helper()
	g.write(g.run().Tracks[0].WorktreePath, name, text)
	att, err := g.mgr.CheckNow(context.Background(), "c_l", "t1", "an idea", "")
	if err != nil || att == nil || att.Status != "kept" {
		g.t.Fatalf("attempt = %+v, err %v", att, err)
	}
}

func (g *landRig) ran() int {
	b, _ := os.ReadFile(g.log)
	return strings.Count(string(b), "ran")
}

func (g *landRig) land(strategy string) *RunState {
	g.t.Helper()
	before := len(g.runner.notifs)
	if _, err := g.mgr.LandRun(context.Background(), "c_l", "t1", strategy, true); err != nil {
		g.t.Fatal(err)
	}
	g.mgr.Wait()
	g.told = g.runner.notifs[before:]
	return g.run()
}

// notTogether passes with either file, and fails with both.
const notTogether = `if [ -e a.txt ] && [ -e b.txt ]; then echo "a and b do not fit"; exit 3; fi`

func TestLandedIsVerifiedAgain(t *testing.T) {
	for _, strategy := range []string{"merge", "cherry-pick"} {
		t.Run(strategy, func(t *testing.T) {
			g := newLandRig(t, VerifySpec{Command: notTogether})
			g.attempt("a.txt", "a")
			g.write(g.repo, "b.txt", "b")
			g.commit("another card")
			before := g.ran()
			r := g.land(strategy)
			if g.ran() != before+1 {
				t.Fatalf("the check ran %d times after the landing, want 1", g.ran()-before)
			}
			if r.Status != "completed" || r.LandedCheck != landedFailed {
				t.Fatalf("status %q, landed check %q", r.Status, r.LandedCheck)
			}
			want := "Verification fails after landing: exit 3 · a and b do not fit"
			if r.StatusReason != want {
				t.Fatalf("reason %q, want %q", r.StatusReason, want)
			}
			if n := g.told; len(n) != 1 || n[0] != "Use the new helper: "+want {
				t.Fatalf("told the user %q", n)
			}
			if s := r.Summary(); s.LandedCheck != landedFailed {
				t.Fatalf("the summary says %q", s.LandedCheck)
			}
		})
	}
}

func TestLandedThatStillPasses(t *testing.T) {
	g := newLandRig(t, VerifySpec{Command: notTogether})
	g.attempt("a.txt", "a")
	g.write(g.repo, "c.txt", "c")
	g.commit("another card")
	before := g.ran()
	r := g.land("merge")
	if g.ran() != before+1 || r.LandedCheck != landedPassed || len(g.told) != 0 {
		t.Fatalf("ran %d, check %q, told %q", g.ran()-before, r.LandedCheck, g.told)
	}
}

// With nothing landed in between, the track's own check has seen this tree.
func TestLandedAsVerifiedIsNotCheckedTwice(t *testing.T) {
	g := newLandRig(t, VerifySpec{Command: notTogether})
	g.attempt("a.txt", "a")
	before := g.ran()
	r := g.land("merge")
	if g.ran() != before || r.LandedCheck != "" || r.LandedCommit == "" {
		t.Fatalf("ran %d more, check %q, commit %q", g.ran()-before, r.LandedCheck, r.LandedCommit)
	}
}

func TestLandedMetric(t *testing.T) {
	spec := VerifySpec{
		Command: `n=$(cat score.txt); [ -e slow.txt ] && n=$((n + $(cat slow.txt))); echo "score: $n"`,
		Metric:  &MetricSpec{Name: "score", Unit: "ms", Parser: "regex", Pattern: `score:\s*([0-9.]+)`, Direction: "lower"},
	}
	for _, c := range []struct{ slow, check, reason string }{
		{"20", landedPassed, "Verification passed after landing"}, // worse than the card's own 40, still better than 100
		{"90", landedFailed, "Verification fails after landing: score is 130ms, it was 100ms before this run"},
	} {
		g := newLandRig(t, spec)
		g.attempt("score.txt", "40")
		g.write(g.repo, "slow.txt", c.slow)
		g.commit("another card")
		if r := g.land("merge"); r.LandedCheck != c.check || r.StatusReason != c.reason {
			t.Fatalf("slow %s: check %q, reason %q", c.slow, r.LandedCheck, r.StatusReason)
		}
	}
}

// A check that a restart cut off is not shown as running for ever.
func TestLandedCheckCutOffByARestart(t *testing.T) {
	g := newLandRig(t, VerifySpec{Command: notTogether})
	g.attempt("a.txt", "a")
	g.mgr.mu.Lock()
	r := g.mgr.runs["c_l"]
	r.LandedCheck, r.StatusReason = landedRunning, "Verifying what was landed"
	g.mgr.saveRunLocked(r)
	g.mgr.mu.Unlock()
	d, err := NewManager(g.base, g.runner, time.Now).GetRun("c_l", "", 1)
	if err != nil || d.Run.LandedCheck != "" || d.Run.StatusReason != "" {
		t.Fatalf("after a restart: %+v, %v", d, err)
	}
}
