package autopilot

import (
	"context"
	"fmt"
	"log"
	"strings"
)

// A track works on the commit its run began at. While it does, other cards
// land and people commit, and a route table, a global setting or a schema that
// both sides touched breaks only once the two are put together. So when the
// repository's branch has moved on, a change that passes alone is merged with
// it in the track's own worktree, the command runs once more, and the merge is
// taken away again. A failure goes back to the agent while it is still at work
// (landcheck.go looks once more after the landing: more may have come by then).
const (
	mergedPassed   = "passes"    // it passes together with what has landed
	mergedFailed   = "fails"     // it passes alone only
	mergedConflict = "conflicts" // git can't merge the two by itself
)

// maxMergedFails is how often one state of the branch may send a change back.
// That state can be broken by itself, or need something the worktree doesn't
// have: then it is for the user to see, not for the agent to try all night.
const maxMergedFails = 2

// mergedCheck is how a change does together with the repository's branch. The
// zero value: there was nothing to merge, or it could not be tried.
type mergedCheck struct {
	State string
	Head  string   // the commit of the branch that it was merged with
	Tree  string   // what the two make together
	Files []string // what the branch changed since the run began; for a conflict, the files in conflict
	Out   VerifyOutput
}

// checkMerged merges oid, which dir has checked out, with head and runs verify.
// dir has oid again when this returns; an error means that it has not.
func checkMerged(ctx context.Context, dir, base, oid, head string, verify VerifySpec, env map[string]string, logPath string, keep []string) (c mergedCheck, err error) {
	files, err := changedBetween(ctx, dir, base, head)
	if err != nil || len(files) == 0 {
		return mergedCheck{}, nil
	}
	defer func() {
		if rerr := ResetToKept(context.WithoutCancel(ctx), dir, oid, keep); rerr != nil {
			c, err = mergedCheck{}, rerr
		}
	}()
	if _, merr := gitRun(ctx, dir, "-c", "rerere.enabled=false", "-c", "user.name=Alma Autopilot", "-c", "user.email=autopilot@alma.local",
		"merge", "--no-commit", "--no-ff", "--no-verify", head); merr != nil {
		out, _ := gitRun(ctx, dir, "diff", "--name-only", "--diff-filter=U", "-z")
		both := strings.FieldsFunc(out, func(r rune) bool { return r == 0 })
		if len(both) == 0 {
			log.Printf("[autopilot] merge %s into %s: %v", shortOID(head), dir, merr)
			return mergedCheck{}, nil
		}
		return mergedCheck{State: mergedConflict, Head: head, Files: both}, nil
	}
	tree, terr := gitRun(ctx, dir, "write-tree")
	out, verr := RunVerify(ctx, dir, verify, env, logPath)
	if terr != nil || verr != nil {
		log.Printf("[autopilot] verify with %s in %s: %v %v", shortOID(head), dir, terr, verr)
		return mergedCheck{}, nil
	}
	c = mergedCheck{State: mergedPassed, Head: head, Tree: strings.TrimSpace(tree), Files: files, Out: out}
	if landedFault(verify, nil, out, nil) != nil {
		c.State = mergedFailed
	}
	return c, nil
}

// withLanded runs checkMerged for a track when the repository's branch has
// moved on from where the run began. A branch that no longer holds that commit
// (another one is checked out, its history was rewritten) is left alone.
func (m *Manager) withLanded(ctx context.Context, cardID, trackID, wtDir, repoRoot, base, oid string, verify VerifySpec, env map[string]string, logPath string) (mergedCheck, error) {
	if wtDir == repoRoot || base == "" {
		return mergedCheck{}, nil
	}
	head, err := HeadCommit(ctx, repoRoot)
	if err != nil || head == "" || head == base {
		return mergedCheck{}, nil
	}
	if _, err := gitRun(ctx, repoRoot, "merge-base", "--is-ancestor", base, head); err != nil {
		return mergedCheck{}, nil
	}
	if _, err := gitRun(ctx, repoRoot, "merge-base", "--is-ancestor", head, oid); err == nil {
		return mergedCheck{}, nil // the agent has merged it already
	}
	defer m.awayFrom(cardID, trackID, oid)()
	return checkMerged(ctx, wtDir, base, oid, head, verify, env, logPath, bootstrapPaths(repoRoot))
}

// noteMerged keeps what a check found with its track, and tells how often this
// state of the branch has sent the track's work back, this time included.
func (m *Manager) noteMerged(cardID, trackID string, c mergedCheck) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runs[cardID]
	if r == nil {
		return 0
	}
	tr := findTrack(r, trackID)
	if tr == nil {
		return 0
	}
	if tr.MergedHead != c.Head {
		tr.MergedHead, tr.MergedFails = c.Head, 0
	}
	tr.MergedTree = ""
	switch c.State {
	case mergedPassed:
		tr.MergedTree = c.Tree
	case mergedFailed:
		tr.MergedFails++
	}
	m.saveRunLocked(r)
	return tr.MergedFails
}

// fault says what is wrong in one line, "" when nothing is.
func (c mergedCheck) fault(verify VerifySpec) string {
	switch c.State {
	case mergedFailed:
		return fmt.Sprintf("it fails together with what landed in the repository since the run began (%s): %v", someOf(c.Files, 6), landedFault(verify, nil, c.Out, nil))
	case mergedConflict:
		return "it conflicts with what landed in the repository since the run began: " + someOf(c.Files, 6)
	}
	return ""
}

// advice tells the agent how to get at the other side of the merge.
func (c mergedCheck) advice(base string) string {
	return fmt.Sprintf("Your change passes alone. Alma merged it with the repository's present commit %s and ran the command again: that fails. "+
		"See what landed there with `git diff %s %s`, and change your work so that it passes with it too. Don't merge or rebase: Alma does that for every check.",
		shortOID(c.Head), shortOID(base), shortOID(c.Head))
}

func someOf(files []string, n int) string {
	if len(files) <= n {
		return strings.Join(files, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(files[:n], ", "), len(files)-n)
}
