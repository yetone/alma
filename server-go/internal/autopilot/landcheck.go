package autopilot

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
)

// A track is verified in its own worktree, from the commit its run began at.
// Once other cards have landed in between, what the repository holds after a
// landing is something nobody has verified: each branch passed alone. So a
// landing that ends in a tree other than the track's own is verified again,
// in the repository itself, and a failure is told to the user.

// The states of RunState.LandedCheck.
const (
	landedRunning = "running"
	landedPassed  = "passed"
	landedFailed  = "failed"
)

// landChecks lets one check at a time run in a repository.
type landChecks struct {
	mu   sync.Mutex
	repo map[string]*sync.Mutex
}

func (l *landChecks) of(root string) *sync.Mutex {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.repo == nil {
		l.repo = map[string]*sync.Mutex{}
	}
	if l.repo[root] == nil {
		l.repo[root] = &sync.Mutex{}
	}
	return l.repo[root]
}

// treeOf is the id of the tree a commit holds, "" when git can't say.
func treeOf(ctx context.Context, repoRoot, commit string) string {
	out, err := gitRun(ctx, repoRoot, "rev-parse", "--verify", commit+"^{tree}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// landedAsVerified tells whether the repository now holds exactly what the
// track's own verification has seen: its branch, or mergedTree, its branch
// together with what had landed by then (premerge.go).
func landedAsVerified(ctx context.Context, repoRoot, branch, mergedTree string) bool {
	head := treeOf(ctx, repoRoot, "HEAD")
	return head != "" && (head == mergedTree || head == treeOf(ctx, repoRoot, branch))
}

// checkLanded verifies the repository after cardID landed, in the background.
func (m *Manager) checkLanded(cardID, landed string) {
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return
	}
	root, verify, baseline := r.RepoRoot, r.Verify, r.BaselineMetric
	bid, title := r.BoardID, r.CardTitle
	logPath := ""
	if dir := m.runDir(bid, cardID); dir != "" {
		logPath = filepath.Join(dir, "logs", "landed.log")
	}
	m.mu.Unlock()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		one := m.landing.of(root)
		one.Lock()
		defer one.Unlock()

		ctx := context.Background()
		var fault error
		// A commit made while the check ran means it saw parts of both.
		for i := 0; i < 3; i++ {
			before, _ := HeadCommit(ctx, root)
			out, err := RunVerify(ctx, root, verify, nil, logPath)
			fault = landedFault(verify, baseline, out, err)
			if after, _ := HeadCommit(ctx, root); after == before {
				break
			}
		}

		m.mu.Lock()
		r := m.runs[cardID]
		if r == nil || r.LandedCommit != landed || r.LandedCheck != landedRunning {
			m.mu.Unlock() // begun again, or landed again, meanwhile
			return
		}
		r.LandedCheck, r.StatusReason = landedPassed, "Verification passed after landing"
		if fault != nil {
			r.LandedCheck, r.StatusReason = landedFailed, "Verification fails after landing: "+fault.Error()
		}
		reason := r.StatusReason
		r.UpdatedAt = m.nowISO()
		bumpETag(r)
		m.saveRunLocked(r)
		etag := r.ETag
		m.mu.Unlock()

		m.emitChanged(bid, cardID, "landed", etag)
		if fault != nil && m.runner != nil {
			m.runner.Notify(ctx, bid, cardID, title, reason, true)
		}
	}()
}

// landedFault is what is wrong with the repository after a landing, nil when
// it passes. A metric only has to be no worse than it was before the run: the
// cards that landed in between moved it too.
func landedFault(verify VerifySpec, baseline *float64, out VerifyOutput, err error) error {
	if err != nil {
		return err
	}
	if out.TimedOut {
		return errors.New("timed out")
	}
	if out.ExitCode != 0 && (verify.Metric == nil || verify.Metric.RequireZeroExit()) {
		if last := lastLine(out.LogTail); last != "" {
			return fmt.Errorf("exit %d · %s", out.ExitCode, clipRunText(last, 160))
		}
		return fmt.Errorf("exit %d", out.ExitCode)
	}
	if verify.Metric == nil {
		return nil
	}
	v, ok := ParseMetric(out.FullOutput, verify.Metric)
	if !ok {
		return fmt.Errorf("no %s in the output", verify.Metric.Name)
	}
	if baseline != nil && IsBetter(*baseline, v, verify.Metric) {
		u := verify.Metric.Unit
		return fmt.Errorf("%s is %s, it was %s before this run", verify.Metric.Name, FormatMetric(v, u), FormatMetric(*baseline, u))
	}
	return nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	return strings.TrimSpace(s[strings.LastIndexByte(s, '\n')+1:])
}
