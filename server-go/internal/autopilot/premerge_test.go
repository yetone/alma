package autopilot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// landed commits files to the repository's branch, as another card would.
func landed(t *testing.T, repo string, files map[string]string) {
	t.Helper()
	put(t, repo, files)
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "another card"}} {
		if _, err := gitRun(context.Background(), repo, args...); err != nil {
			t.Fatal(err)
		}
	}
}

// oneLine is a rule that lands while the agent works: app.txt has one line.
var oneLine = map[string]string{"tests/one_line.sh": "[ \"$(grep -c . app.txt)\" = 1 ] || { echo 'app.txt has to be one line'; exit 1; }\n"}

// twoLines does the task, and breaks that rule.
var twoLines = map[string]string{"app.txt": "hello\nworld\n", "tests/world.sh": "grep -q world app.txt\n"}

// asLeft wants the worktree to hold the attempt and nothing of the merge.
func asLeft(t *testing.T, wt, app string) {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(wt, "app.txt"))
	if got := strings.ReplaceAll(string(b), "\r\n", "\n"); got != app {
		t.Fatalf("app.txt in the worktree is %q, want %q", got, app)
	}
	if _, err := os.Stat(filepath.Join(wt, "tests", "one_line.sh")); err == nil {
		t.Fatal("what landed is still in the worktree")
	}
	if out, err := gitRun(context.Background(), wt, "status", "--porcelain"); err != nil || strings.Contains(strings.ReplaceAll(out, "?? .alma-worktree", ""), " ") {
		t.Fatalf("the worktree is not clean: %q %v", out, err)
	}
	if _, err := gitRun(context.Background(), wt, "rev-parse", "-q", "--verify", "MERGE_HEAD"); err == nil {
		t.Fatal("the worktree is still in the middle of a merge")
	}
}

// Each branch is green alone, and the two don't fit: the agent hears of it
// while it is at work, and its work stays.
func TestAPassThatBreaksWithWhatLandedGoesBack(t *testing.T) {
	runner := &fakeRunner{}
	m, _, wt := passFailRun(t, runner, nil)
	put(t, wt, twoLines)
	landed(t, runner.repo, oneLine)

	run, att := settle(t, m)
	if run.Status != "running" || att.Status != "rework" || att.Merged != mergedFailed {
		t.Fatalf("run %q, attempt %q, merged %q: %s", run.Status, att.Status, att.Merged, att.Reason)
	}
	for _, want := range []string{"passes alone", "tests/one_line.sh", "exit 1 · app.txt has to be one line"} {
		if !strings.Contains(att.Reason, want) {
			t.Fatalf("the reason lacks %q: %s", want, att.Reason)
		}
	}
	asLeft(t, wt, "hello\nworld\n")
	told := strings.Join(runner.sentPrompts, "\n")
	if !strings.Contains(told, "git diff ") || !strings.Contains(told, "app.txt has to be one line") || strings.Contains(told, "new distinct hypothesis") {
		t.Fatalf("the agent was told: %s", told)
	}

	// It makes the two fit. What was verified is what lands: no check after it.
	put(t, wt, map[string]string{"app.txt": "hello world\n"})
	run, att = settle(t, m)
	if run.Status != "completed" || att.Merged != mergedPassed {
		t.Fatalf("run %q (%s), merged %q: %s", run.Status, run.StatusReason, att.Merged, att.Reason)
	}
	asLeft(t, wt, "hello world\n")
	if _, err := m.LandRun(context.Background(), "c_1", "t1", "merge", false); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	det, _ := m.GetRun("c_1", "", 10)
	if det.Run.LandedCommit == "" || det.Run.LandedCheck != "" {
		t.Fatalf("landed %q, check %q", det.Run.LandedCommit, det.Run.LandedCheck)
	}
}

// A branch that is broken by itself must not keep the agent busy all night.
func TestOneStateOfTheBranchSendsWorkBackTwiceAtMost(t *testing.T) {
	runner := &fakeRunner{}
	m, _, wt := passFailRun(t, runner, nil)
	landed(t, runner.repo, map[string]string{"tests/one_line.sh": "echo broken; exit 1\n"})
	for i, app := range []string{"hello\nworld\n", "hello\n\nworld\n", "hello world\n"} {
		put(t, wt, map[string]string{"app.txt": app, "tests/world.sh": twoLines["tests/world.sh"]})
		run, att := settle(t, m)
		if i < maxMergedFails {
			if run.Status != "running" || att.Status != "rework" {
				t.Fatalf("attempt %d: run %q, attempt %q: %s", i, run.Status, att.Status, att.Reason)
			}
			continue
		}
		if run.Status != "needs_you" || att.Status != "kept" || !strings.Contains(run.StatusReason, "exit 1 · broken") {
			t.Fatalf("run %q (%s), attempt %q", run.Status, run.StatusReason, att.Status)
		}
	}
	asLeft(t, wt, "hello world\n")
}

func TestAConflictWithWhatLandedIsTheUsers(t *testing.T) {
	runner := &fakeRunner{}
	m, _, wt := passFailRun(t, runner, nil)
	put(t, wt, twoLines)
	landed(t, runner.repo, map[string]string{"app.txt": "hello there\n"})
	run, att := settle(t, m)
	if run.Status != "needs_you" || att.Merged != mergedConflict || !strings.Contains(run.StatusReason, "conflicts with what landed in the repository since the run began: app.txt") {
		t.Fatalf("run %q (%s), merged %q", run.Status, run.StatusReason, att.Merged)
	}
	asLeft(t, wt, "hello\nworld\n")
}

// Another branch is checked out in the repository: nothing to fit in with.
func TestABranchWithoutTheRunsStartIsLeftAlone(t *testing.T) {
	runner := &fakeRunner{}
	m, _, wt := passFailRun(t, runner, nil)
	put(t, wt, twoLines)
	if _, err := gitRun(context.Background(), runner.repo, "checkout", "-q", "--orphan", "elsewhere"); err != nil {
		t.Fatal(err)
	}
	landed(t, runner.repo, oneLine)
	run, att := settle(t, m)
	if run.Status != "completed" || att.Merged != "" {
		t.Fatalf("run %q (%s), merged %q", run.Status, run.StatusReason, att.Merged)
	}
}
