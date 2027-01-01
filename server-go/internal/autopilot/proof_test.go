package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// passFailRun starts a run whose check is every script in tests/, in a
// repository where app.txt says hello and that much is tested.
func passFailRun(t *testing.T, runner *fakeRunner, more map[string]string) (m *Manager, dir, wt string) {
	t.Helper()
	ctx := context.Background()
	repo := initTestRepo(t)
	files := map[string]string{
		"app.txt":      "hello\n",
		"readme.txt":   "an app\n",
		"check.sh":     "for t in tests/*.sh; do sh \"$t\" || exit 1; done\n",
		"tests/old.sh": "grep -q hello app.txt\n",
	}
	for k, v := range more {
		files[k] = v
	}
	put(t, repo, files)
	if _, err := gitRun(ctx, repo, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	if _, err := gitRun(ctx, repo, "commit", "-m", "the app"); err != nil {
		t.Fatal(err)
	}
	runner.repo = repo
	dir = t.TempDir()
	m = NewManager(dir, runner, nil)
	if _, err := m.StartRun(ctx, StartInput{
		BoardID: "b_1", CardID: "c_1", CardTitle: "Greet the world", CardBody: "app.txt has to say world as well.",
		RepoRoot: repo, DefaultAgent: "claude",
		Verify: VerifySpec{Command: "sh check.sh"},
		Policy: Policy{Enabled: true, MaxAttempts: 10},
	}); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	det, _ := m.GetRun("c_1", "", 50)
	if det == nil || len(det.Run.Tracks) != 1 || det.Run.Tracks[0].WorktreePath == "" {
		t.Fatalf("no track: %+v", det)
	}
	return m, dir, det.Run.Tracks[0].WorktreePath
}

func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for k, v := range files {
		p := filepath.Join(dir, filepath.FromSlash(k))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func settle(t *testing.T, m *Manager) (*RunState, *AttemptRecord) {
	t.Helper()
	att, err := m.CheckNow(context.Background(), "c_1", "t1", "done", "")
	if err != nil || att == nil {
		t.Fatalf("no attempt: %v", err)
	}
	m.Wait()
	det, _ := m.GetRun("c_1", "", 50)
	return det.Run, att
}

const sayNo = `{"pass":false,"summary":"The task is not done.","issues":["app.txt does not say world"]}`

// The hole: a suite that was green before the agent came is green after any
// edit, and one line in the readme ended the run as completed.
func TestACheckThatAlreadyPassedEndsNothing(t *testing.T) {
	for name, edit := range map[string]map[string]string{
		"an unrelated line":             {"readme.txt": "an app.\n"},
		"a test that tests nothing new": {"app.txt": "hello\n\n", "tests/new.sh": "grep -q hello app.txt\n"},
		"only a test":                   {"tests/new.sh": "true\n"},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{reviewAnswer: sayNo}
			m, _, wt := passFailRun(t, runner, nil)
			put(t, wt, edit)
			r, att := settle(t, m)
			if r.Status != "running" || att.Status != "rework" {
				t.Fatalf("run %s, attempt %s (%s)", r.Status, att.Status, att.Reason)
			}
			if len(runner.reviewAsked) != 1 || !strings.Contains(runner.reviewAsked[0], "app.txt has to say world as well.") {
				t.Fatalf("the reviewer was asked %q", runner.reviewAsked)
			}
			last := runner.sentPrompts[len(runner.sentPrompts)-1]
			if !strings.Contains(last, "passes without the change too") || !strings.Contains(last, "app.txt does not say world") {
				t.Fatalf("the agent was told %q", last)
			}
		})
	}
}

// A red check made green by weakening it is not a pass either.
func TestAWeakenedCheckEndsNothing(t *testing.T) {
	red := map[string]string{"tests/world.sh": "grep -q world app.txt\n"}
	for name, edit := range map[string]func(wt string){
		"the test itself": func(wt string) { put(t, wt, map[string]string{"app.txt": "hello.\n", "tests/world.sh": "true\n"}) },
		"the script":      func(wt string) { put(t, wt, map[string]string{"app.txt": "hello.\n", "check.sh": "exit 0\n"}) },
		"the test is gone": func(wt string) {
			put(t, wt, map[string]string{"app.txt": "hello.\n"})
			_ = os.Remove(filepath.Join(wt, "tests", "world.sh"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{reviewAnswer: sayNo}
			m, _, wt := passFailRun(t, runner, red)
			edit(wt)
			if r, att := settle(t, m); r.Status != "running" || att.Status != "rework" {
				t.Fatalf("run %s, attempt %s (%s)", r.Status, att.Status, att.Reason)
			}
		})
	}
}

// What fails without the change needs nobody's opinion, and the worktree is
// left just as the agent made it.
func TestACheckThatFailsWithoutTheChangeEndsTheRun(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct{ repo, edit map[string]string }{
		"its own new test": {nil, map[string]string{
			"app.txt": "hello\nworld\n", "lib/a [1]*.txt": "x\n", "tests/new.sh": "grep -q world app.txt && test -f 'lib/a [1]*.txt'\n"}},
		"a test that was red": {map[string]string{"tests/world.sh": "grep -q world app.txt\n"}, map[string]string{"app.txt": "hello\nworld\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{reviewAnswer: sayNo}
			m, _, wt := passFailRun(t, runner, c.repo)
			put(t, wt, c.edit)
			if name == "its own new test" {
				_ = os.Remove(filepath.Join(wt, "readme.txt"))
			}
			r, att := settle(t, m)
			if r.Status != "completed" || att.Status != "kept" || len(runner.reviewAsked) != 0 {
				t.Fatalf("run %s (%s), attempt %s (%s), reviews %d", r.Status, r.StatusReason, att.Status, att.Reason, len(runner.reviewAsked))
			}
			for k, v := range c.edit {
				if got, err := os.ReadFile(filepath.Join(wt, k)); err != nil || string(got) != v {
					t.Errorf("%s = %q, %v", k, got, err)
				}
			}
			if _, err := os.Stat(filepath.Join(wt, "readme.txt")); (err == nil) != (c.repo != nil) {
				t.Errorf("readme.txt: %v", err)
			}
			st, err := gitRun(ctx, wt, "status", "--porcelain")
			if st = strings.TrimSpace(strings.ReplaceAll(st, "?? .alma-worktree", "")); err != nil || st != "" {
				t.Errorf("left behind: %q, %v", st, err)
			}
			if head, _ := HeadCommit(ctx, wt); head != r.BestCommit {
				t.Errorf("HEAD is %s, kept %s", head, r.BestCommit)
			}
		})
	}
}

// Work that no test can cover ends by an independent review, which nobody had
// to switch on; without an answer it is the user who decides.
func TestWhatTheCheckCantTellIsReviewed(t *testing.T) {
	edit := map[string]string{"app.txt": "hello\nworld\n"}

	runner := &fakeRunner{}
	m, _, wt := passFailRun(t, runner, nil)
	put(t, wt, edit)
	r, att := settle(t, m)
	if r.Status != "completed" || att.Review == nil || !att.Review.Pass || !strings.Contains(r.StatusReason, "independent review") {
		t.Fatalf("run %s (%s), attempt %+v", r.Status, r.StatusReason, att)
	}

	runner = &fakeRunner{reviewErr: errors.New("no model")}
	m, _, wt = passFailRun(t, runner, nil)
	put(t, wt, edit)
	r, att = settle(t, m)
	if r.Status != "needs_you" || att.Status != "kept" || !strings.Contains(r.StatusReason, "look at the change") {
		t.Fatalf("run %s (%s), attempt %s", r.Status, r.StatusReason, att.Status)
	}
	if len(runner.finished) != 0 || len(runner.notifs) == 0 {
		t.Fatalf("finished %v, told %v", runner.finished, runner.notifs)
	}
	if _, err := m.LandRun(context.Background(), "c_1", "", "merge", false); err != nil {
		t.Fatalf("the user can't land it: %v", err)
	}
}

// The task is the very file that the command reads. Alma used to say that the
// command passes without it as well, and had not run it (X: @ClanceyPang).
func TestTheFileTheCommandReadsIsTakenAwayToo(t *testing.T) {
	dir := initTestRepo(t)
	ctx := context.Background()
	commit := func(files map[string]string) string {
		put(t, dir, files)
		if _, err := gitRun(ctx, dir, "add", "-A"); err != nil {
			t.Fatal(err)
		}
		if _, err := gitRun(ctx, dir, "commit", "-m", "x"); err != nil {
			t.Fatal(err)
		}
		oid, err := HeadCommit(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		return oid
	}
	base := commit(map[string]string{"report.txt": "draft\n", "notes.txt": "a\n"})
	oid := commit(map[string]string{"report.txt": "done\n"})
	for command, want := range map[string]string{
		"git grep -q done -- report.txt":       proofOwn,
		"git grep -q . -- report.txt":          proofAbsent,
		"git grep -q done -- other report.txt": proofOwn,
	} {
		log := filepath.Join(t.TempDir(), "without.log")
		proof, err := proveChange(ctx, dir, base, oid, VerifySpec{Command: command}, nil, log, nil)
		if err != nil || proof != want {
			t.Errorf("%s: %q, %v; want %q", command, proof, err, want)
		}
		if _, err := os.Stat(log); err != nil {
			t.Errorf("%s was not run without the change: %v", command, err)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "report.txt")); strings.TrimSpace(string(b)) != "done" {
			t.Errorf("the change is not back: %q", b)
		}
	}
	if s := unprovenReview(proofOwn); strings.Contains(s, "passes without") || !strings.Contains(s, "check weaker") || strings.Contains(s, "%") {
		t.Errorf("the reviewer is told %q", s)
	}
	if s := unprovenReview(proofAbsent); !strings.Contains(s, "ask for a test") || strings.Contains(s, "%") {
		t.Errorf("the reviewer is told %q", s)
	}
}

// Alma was closed while a change was away: the next start gives it back.
func TestAChangeIsPutBackAfterAClose(t *testing.T) {
	ctx := context.Background()
	m, dir, wt := passFailRun(t, &fakeRunner{}, nil)
	put(t, wt, map[string]string{"app.txt": "hello\nworld\n", "new.txt": "x\n"})
	r, _ := settle(t, m)
	oid, _ := HeadCommit(ctx, wt)
	if err := restorePaths(ctx, wt, r.BaselineCommit, []string{"app.txt", "new.txt"}); err != nil {
		t.Fatal(err)
	}
	r.Tracks[0].ProvingCommit = oid
	m.saveRunLocked(r)

	for range 2 { // and the start after that leaves the worktree alone
		if NewManager(dir, &fakeRunner{}, nil) == nil {
			t.Fatal("no manager")
		}
		if got, _ := os.ReadFile(filepath.Join(wt, "app.txt")); string(got) != "hello\nworld\n" {
			t.Fatalf("app.txt = %q", got)
		}
		if _, err := os.Stat(filepath.Join(wt, "new.txt")); err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(filepath.Join(dir, "b_1", "runs", "c_1", "run.json"))
		var saved RunState
		if err := json.Unmarshal(raw, &saved); err != nil || saved.Tracks[0].ProvingCommit != "" {
			t.Fatalf("still marked: %v %+v", err, saved.Tracks)
		}
	}
}

func TestIsCheckFile(t *testing.T) {
	const cmd = `cd web && npm test -- --run "src/app" && ./scripts/check.sh`
	for _, p := range []string{
		"a_test.go", "x/y/a_test.go", "src/app.test.tsx", "src/app.spec.ts", "test_app.py", "app/app_test.py", "conftest.py",
		"src/test/java/FooTest.java", "AppTests/Foo.swift", "Foo.Tests/Bar.cs", "app/src/androidTest/A.kt", "FooTests.swift",
		"spec/models/user_spec.rb", "src/__tests__/a.ts", "src/__snapshots__/a.snap", "pkg/testdata/in.txt", "cypress.config.ts",
		"web/package.json", "Makefile", "web/scripts/check.sh", "tests/a.sh", "web/src/app",
	} {
		if !isCheckFile(p, cmd) {
			t.Errorf("%s is the check's", p)
		}
	}
	for _, p := range []string{
		"app.go", "src/app/main.ts", "latest.go", "contest.py", "src/testimony.ts", "Inspector.swift", "scripts/build.sh",
		"docs/readme.md", "attestation/a.go", "src/fastest/run.go", "config.ts", "check.go",
	} {
		if isCheckFile(p, cmd) {
			t.Errorf("%s is code", p)
		}
	}
}
