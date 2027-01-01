package autopilot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path"
	"path/filepath"
	"strings"
	"unicode"
)

// A command that passes after a change shows that the task is done only when
// it fails without the change. A suite that was green before the agent came
// passes after any edit at all, and so does a test that was weakened until it
// passes. So in pass/fail mode Alma takes a passing change away again, leaves
// what belongs to the check (the tests the agent wrote or edited, and the
// check's own files), and runs the command once more.
const (
	proofShown   = "fails_without"  // the command fails without the change: it tells
	proofAbsent  = "passes_without" // it passes either way: it says nothing about the task
	proofOwn     = "own_files"      // it fails without the change, but the change is the check's own files
	proofUnknown = "unknown"        // it could not be run without the change
)

// unprovenCriteria is what the reviewer is told when the command can't tell.
const unprovenCriteria = `The verification command does NOT show that this task is done: %s. Ignore that it passed.
Decide from the task and the diff alone whether what the task asks for is really there and complete. Do not pass a change that only touches unrelated lines, that weakens, skips or deletes tests, or that edits the check itself.
%s`

const (
	askForTest = `If a test could cover what the task asks for and the diff has none, do not pass it: ask for a test that fails without the change.`
	askOwn     = `Look at whether the diff makes the check weaker, and at whether it is the work that the task asks for (a document or data file that the command reads can be all of it).`
)

// unprovenReview is what the reviewer is told for a proof other than proofShown.
func unprovenReview(proof string) string {
	ask := askForTest
	if proof == proofOwn {
		ask = askOwn
	}
	return fmt.Sprintf(unprovenCriteria, unprovenWhy(proof), ask)
}

func unprovenWhy(proof string) string {
	switch proof {
	case proofAbsent:
		return "it passes without the change too"
	case proofOwn:
		return "the change is only in files of the check itself (tests, or files that the command names), so its result without the change doesn't tell"
	}
	return "Alma could not run it without the change"
}

// proveChange says whether verify fails on dir once the change base..oid is
// taken away from everything but the check. dir has oid checked out, and has
// it again when this returns; an error means that it has not. keep are paths
// that Alma put there itself (.alma/worktree.json) and the command may need.
func proveChange(ctx context.Context, dir, base, oid string, verify VerifySpec, env map[string]string, logPath string, keep []string) (string, error) {
	changed, err := changedBetween(ctx, dir, base, oid)
	if err != nil {
		log.Printf("[autopilot] proof: %v", err)
		return proofUnknown, nil
	}
	var code, own []string
	for _, p := range changed {
		switch {
		case underAny(p, keep):
		case isCheckFile(p, verify.Command):
			own = append(own, p)
		default:
			code = append(code, p)
		}
	}
	fails := proofShown
	if len(code) == 0 {
		// Nothing but the check's files: those go, for the command to be run
		// without them and not only supposed to pass. That it fails then
		// proves nothing: it would for a check that was made weaker too.
		code, fails = own, proofOwn
	}
	if len(code) == 0 {
		return proofUnknown, nil
	}

	proof := proofUnknown
	if err := restorePaths(ctx, dir, base, code); err != nil {
		log.Printf("[autopilot] proof: %v", err)
	} else if out, err := RunVerify(ctx, dir, verify, env, logPath); err != nil {
		log.Printf("[autopilot] proof: %v", err)
	} else if !out.TimedOut {
		proof = fails
		if out.ExitCode == 0 {
			proof = proofAbsent
		}
	}
	if err := ResetToKept(context.WithoutCancel(ctx), dir, oid, keep); err != nil {
		return proofUnknown, err
	}
	return proof, nil
}

// prove runs proveChange for a track. While the change is away the run's file
// says so, for loadAll to put it back if Alma goes in the meantime.
func (m *Manager) prove(ctx context.Context, cardID, trackID, wtDir, repoRoot, base, oid string, verify VerifySpec, env map[string]string, logPath string) (string, error) {
	if wtDir == repoRoot || base == "" {
		return proofUnknown, nil // the user's own checkout: not to be taken apart
	}
	defer m.awayFrom(cardID, trackID, oid)()
	return proveChange(ctx, wtDir, base, oid, verify, env, logPath, bootstrapPaths(repoRoot))
}

// awayFrom notes that a track's worktree is about to hold something other than
// its attempt oid, until the returned function is called.
func (m *Manager) awayFrom(cardID, trackID, oid string) (back func()) {
	mark := func(commit string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if r := m.runs[cardID]; r != nil {
			if tr := findTrack(r, trackID); tr != nil {
				tr.ProvingCommit = commit
				m.saveRunLocked(r)
			}
		}
	}
	mark(oid)
	return func() { mark("") }
}

// putBackProven gives a track its change again when Alma was closed while
// prove had it away. It reports whether the run has to be saved.
func putBackProven(r *RunState) (touched bool) {
	for _, tr := range r.Tracks {
		if tr.ProvingCommit == "" {
			continue
		}
		if tr.WorktreePath != "" && tr.WorktreePath != r.RepoRoot {
			if err := ResetToKept(context.Background(), tr.WorktreePath, tr.ProvingCommit, bootstrapPaths(r.RepoRoot)); err != nil {
				log.Printf("[autopilot] put the change back in %s: %v", tr.WorktreePath, err)
			}
		}
		tr.ProvingCommit = ""
		touched = true
	}
	return touched
}

// reviewOnce asks the independent reviewer, and takes silence for an error:
// with no model set up the runner answers "".
func (m *Manager) reviewOnce(ctx context.Context, systemPrompt, userPrompt, preferredModel string) (string, error) {
	raw, err := m.runner.Review(ctx, systemPrompt, userPrompt, preferredModel)
	if err == nil && strings.TrimSpace(raw) == "" {
		err = errors.New("no model answered")
	}
	return raw, err
}

func bootstrapPaths(repoRoot string) []string {
	cfg, _ := LoadWorktreeConfig(repoRoot)
	if cfg == nil {
		return nil
	}
	return append(append([]string(nil), cfg.Symlinks...), cfg.Copies...)
}

// changedBetween lists the paths that differ between two commits; a renamed
// file is there under both of its names.
func changedBetween(ctx context.Context, dir, base, oid string) ([]string, error) {
	out, err := gitRun(ctx, dir, "diff", "--name-only", "--no-renames", "-z", base, oid)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" && p != ".alma-worktree" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// restorePaths puts paths back to what they are in commit; those that commit
// doesn't have are removed.
func restorePaths(ctx context.Context, dir, commit string, paths []string) error {
	const batch = 100 // a command line has its limits, on Windows above all
	for len(paths) > 0 {
		n := min(batch, len(paths))
		args := append([]string{"--literal-pathspecs", "restore", "--source=" + commit, "--staged", "--worktree", "--"}, paths[:n]...)
		if _, err := gitRun(ctx, dir, args...); err != nil {
			return fmt.Errorf("take the change away: %w", err)
		}
		paths = paths[n:]
	}
	return nil
}

func underAny(p string, roots []string) bool {
	for _, r := range roots {
		r = path.Clean(filepath.ToSlash(strings.TrimSpace(r)))
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

// checkRunners are the files that say what a command like `npm test` runs.
var checkRunners = map[string]bool{
	"package.json": true, "makefile": true, "gnumakefile": true, "justfile": true,
	"taskfile.yml": true, "taskfile.yaml": true, "conftest.py": true, "pytest.ini": true,
	"tox.ini": true, "setup.cfg": true, "pyproject.toml": true, "noxfile.py": true,
}

var checkConfigs = []string{"jest", "vitest", "vite", "playwright", "karma", "cypress", "ava", "wdio"}

// isCheckFile reports whether a path (from the top of the repository) belongs
// to the check rather than to what is checked: a test, something in a test
// folder, or a file that decides what the command runs. Taking code for a
// check only costs a review; taking a check for code would let an agent that
// weakened it pass, so when in doubt it is the check's.
func isCheckFile(p, command string) bool {
	segs := strings.Split(filepath.ToSlash(p), "/")
	base := segs[len(segs)-1]
	for _, s := range segs[:len(segs)-1] {
		switch l := strings.ToLower(s); {
		case l == "test", l == "spec", l == "specs", l == "testdata", l == "e2e", l == "testing",
			l == "fixtures", strings.HasSuffix(l, "tests"), strings.HasPrefix(l, "__test"), strings.HasPrefix(l, "__snapshot"):
			return true
		}
		if isTestName(s) {
			return true // AppTests/, MyApp.Test/, androidTest/
		}
	}
	lower := strings.ToLower(base)
	if checkRunners[lower] {
		return true
	}
	for _, c := range checkConfigs {
		if strings.HasPrefix(lower, c+".config.") {
			return true
		}
	}
	for _, part := range strings.Split(base, ".") {
		if isTestName(part) {
			return true
		}
	}
	return namedBy(command, filepath.ToSlash(p))
}

// isTestName is for one part of a name between dots: foo_test, test_foo,
// spec, FooTest, FooTests, TestFoo; not latest, contest or testimony.
func isTestName(s string) bool {
	words := strings.FieldsFunc(s, func(r rune) bool { return r == '_' || r == '-' || r == ' ' })
	for i, w := range words {
		if i > 0 && i < len(words)-1 {
			continue
		}
		switch strings.ToLower(w) {
		case "test", "tests", "spec", "specs":
			return true
		}
	}
	for _, w := range []string{"Test", "Tests", "Spec", "Specs"} {
		if n := len(s) - len(w); n > 0 && s[n:] == w {
			return true
		}
		if rest, ok := strings.CutPrefix(s, w); ok && rest != "" && unicode.IsUpper(rune(rest[0])) {
			return true
		}
	}
	return false
}

// namedBy reports whether the command itself names the file, from whatever
// folder it runs in.
func namedBy(command, p string) bool {
	for _, tok := range commandPaths(command) {
		if p == tok || strings.HasSuffix(p, "/"+tok) {
			return true
		}
	}
	return false
}

// commandPaths is the command's words as paths, whatever they really are.
func commandPaths(command string) []string {
	var out []string
	for _, tok := range strings.FieldsFunc(command, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(`"'`+"`"+`;&|()<>=`, r)
	}) {
		tok = path.Clean(filepath.ToSlash(tok))
		if tok == "." || tok == "/" {
			continue
		}
		for strings.HasPrefix(tok, "../") {
			tok = tok[3:]
		}
		out = append(out, tok)
	}
	return out
}
