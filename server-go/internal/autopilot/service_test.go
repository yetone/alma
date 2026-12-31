package autopilot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeRunner struct {
	mu           sync.Mutex
	repo         string
	wtRoot       string
	onStartTrack func(req StartTrackReq)
	startedReqs  []StartTrackReq
	sentPrompts  []string
	interrupted  []string
	notifs       []string
	finished     []string
	changedKinds []string
	reviewAnswer string
	paneStatus   map[string]string
}

func (f *fakeRunner) StartTrack(ctx context.Context, req StartTrackReq) (StartTrackRes, error) {
	f.mu.Lock()
	f.startedReqs = append(f.startedReqs, req)
	wtRoot := f.wtRoot
	hook := f.onStartTrack
	f.mu.Unlock()
	if hook != nil {
		hook(req)
	}
	var wtDir string
	if wtRoot != "" {
		wtDir = TrackWorktreeDir(wtRoot, req.CardID, req.TrackID)
	} else {
		wtDir = filepath.Join(filepath.Dir(f.repo), "wt-"+SanitizeRefPart(req.CardID)+"-"+SanitizeRefPart(req.TrackID))
	}
	branch := "alma/run/" + SanitizeRefPart(req.CardID) + "/" + SanitizeRefPart(req.TrackID)
	if _, err := CreateTrackWorktree(ctx, f.repo, wtDir, branch, "HEAD"); err != nil {
		return StartTrackRes{}, err
	}
	f.mu.Lock()
	if f.paneStatus == nil {
		f.paneStatus = map[string]string{}
	}
	pane := "hc:" + req.CardID + ":" + req.TrackID
	if req.CardID == "c_2" && req.TrackID == "t1" {
		pane = "hc:t1"
	}
	f.paneStatus[pane] = "working"
	f.mu.Unlock()
	return StartTrackRes{PaneID: pane, WorkspaceID: "ws1", Workspace: "test", Agent: req.Agent, WorktreePath: wtDir, Branch: branch}, nil
}

func (f *fakeRunner) SendPrompt(_ context.Context, _, text string) error {
	f.mu.Lock()
	f.sentPrompts = append(f.sentPrompts, text)
	f.mu.Unlock()
	return nil
}

func (f *fakeRunner) Interrupt(_ context.Context, paneID string) error {
	f.mu.Lock()
	f.interrupted = append(f.interrupted, paneID)
	f.mu.Unlock()
	return nil
}

func (f *fakeRunner) PaneStatus(paneID string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.paneStatus[paneID]
	return st, ok
}

func (f *fakeRunner) PaneProgress(string) *ToolProgress { return nil }
func (f *fakeRunner) PickAccount(_ string, _ []string) string {
	return ""
}
func (f *fakeRunner) Review(_ context.Context, _, _, _ string) (string, error) {
	if f.reviewAnswer != "" {
		return f.reviewAnswer, nil
	}
	return `{"pass":true,"summary":"Clean improvement."}`, nil
}
func (f *fakeRunner) Notify(_ context.Context, _, _, title, body string, _ bool) {
	f.mu.Lock()
	f.notifs = append(f.notifs, title+": "+body)
	f.mu.Unlock()
}
func (f *fakeRunner) OnRunChanged(_, _, kind, _ string) {
	f.mu.Lock()
	f.changedKinds = append(f.changedKinds, kind)
	f.mu.Unlock()
}
func (f *fakeRunner) OnRunFinished(_, _, status, summary string) {
	f.mu.Lock()
	f.finished = append(f.finished, status+": "+summary)
	f.mu.Unlock()
}

func TestManagerFullKeepUndoAndLandFlow(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	// Write a tiny deterministic metric file `score.txt` (starts at 100).
	_ = os.WriteFile(filepath.Join(repo, "score.txt"), []byte("100\n"), 0o644)
	_, _ = gitRun(ctx, repo, "add", "score.txt")
	_, _ = gitRun(ctx, repo, "commit", "-m", "baseline score")

	runner := &fakeRunner{repo: repo}
	now := time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC)
	mgr := NewManager(t.TempDir(), runner, func() time.Time { return now })

	target := 50.0
	_, err := mgr.StartRun(ctx, StartInput{
		BoardID:      "b_1",
		CardID:       "c_1",
		CardTitle:    "Optimize frame latency",
		RepoRoot:     repo,
		DefaultAgent: "claude",
		Verify: VerifySpec{
			Command:     "cat score.txt | awk '{print \"score: \"$1}'",
			FrozenPaths: []string{"check_test.go"},
			Metric:      &MetricSpec{Name: "score", Unit: "ms", Parser: "regex", Pattern: `score:\s*([0-9.]+)`, Direction: "lower", Target: &target},
			ReviewGate:  &ReviewSpec{Enabled: true, MaxRework: 2},
		},
		Policy: Policy{Enabled: true, MaxAttempts: 10, AttemptTimeoutMin: 10},
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr.Wait()

	det, _ := mgr.GetRun("c_1", "", 50)
	if det == nil || det.Run.BaselineMetric == nil || *det.Run.BaselineMetric != 100 {
		t.Fatalf("baseline missing: %+v", det)
	}
	wt := det.Run.Tracks[0].WorktreePath

	// Queue an idea mid-run (like from phone).
	_, err = mgr.AddQueueIdea("c_1", "Try batching vertex buffers", "Renderer", "user")
	if err != nil {
		t.Fatal(err)
	}

	// Attempt 1: regression (120 > 100) -> undone + reverted!
	_ = os.WriteFile(filepath.Join(wt, "score.txt"), []byte("120\n"), 0o644)
	att1, err := mgr.CheckNow(ctx, "c_1", "t1", "bad experiment", "Perf")
	if err != nil || att1 == nil || att1.Status != "undone" {
		t.Fatalf("att1 = %+v err=%v", att1, err)
	}
	afterUndo, _ := os.ReadFile(filepath.Join(wt, "score.txt"))
	if strings.TrimSpace(string(afterUndo)) != "100" {
		t.Fatalf("expected auto-revert to 100, got %q", string(afterUndo))
	}
	// Undone attempt diff still inspectable!
	ad1, err := mgr.GetAttemptDetail(ctx, "c_1", att1.ID)
	if err != nil || !strings.Contains(ad1.Diff, "+120") {
		t.Fatalf("expected undone diff inspectable: err=%v diff=%s", err, ad1.Diff)
	}

	// Attempt 2: hits target (40 <= 50) + passes ReviewGate -> Kept + Completed!
	_ = os.WriteFile(filepath.Join(wt, "score.txt"), []byte("40\n"), 0o644)
	att2, err := mgr.CheckNow(ctx, "c_1", "t1", "batch vertex uploads", "Renderer")
	if err != nil || att2 == nil || att2.Status != "kept" {
		t.Fatalf("att2 = %+v err=%v", att2, err)
	}
	det2, _ := mgr.GetRun("c_1", "", 50)
	if det2.Run.Status != "completed" || det2.Run.KeptCount != 1 || det2.Run.UndoneCount != 1 || *det2.Run.BestMetric != 40 {
		t.Fatalf("unexpected final run state: %+v", det2.Run)
	}

	// Land winning branch back into main repo!
	landRes, err := mgr.LandRun(ctx, "c_1", "t1", "merge", true)
	if err != nil || landRes["ok"] != true {
		t.Fatalf("land failed: res=%+v err=%v", landRes, err)
	}
	mainScore, _ := os.ReadFile(filepath.Join(repo, "score.txt"))
	if strings.TrimSpace(string(mainScore)) != "40" {
		t.Fatalf("expected main repo score.txt=40 after land, got %q", string(mainScore))
	}
}

func TestWatchdogBusyTimeoutInterrupts(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	runner := &fakeRunner{repo: repo}
	now := time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC)
	mgr := NewManager(t.TempDir(), runner, func() time.Time { return now })

	_, err := mgr.StartRun(ctx, StartInput{
		BoardID:      "b_2",
		CardID:       "c_2",
		CardTitle:    "Fix tests",
		RepoRoot:     repo,
		DefaultAgent: "codex",
		Verify:       VerifySpec{Command: "true"},
		Policy:       Policy{Enabled: true, AttemptTimeoutMin: 10},
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr.Wait()

	// Advance clock past 10m busy timeout -> Watchdog sends hc interrupt!
	now = now.Add(12 * time.Minute)
	mgr.WatchdogTick(ctx)
	if len(runner.interrupted) != 1 || runner.interrupted[0] != "hc:t1" {
		t.Fatalf("expected busy timeout interrupt on hc:t1, got %v", runner.interrupted)
	}
}

func TestParseBlockerSignal(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		blocked bool
		wantSub string
	}{
		{"namespaced marker", "[AUTOPILOT_BLOCKED] Card is read-only", true, "Card is read-only"},
		{"namespaced mid-reply", "Investigated repo.\n[AUTOPILOT_BLOCKED]: pytest binary missing", true, "pytest binary missing"},
		{"preserves inline backticks in reason", "[AUTOPILOT_BLOCKED] Missing `pytest` in `.venv/bin`", true, "Missing `pytest` in `.venv/bin`"},
		{"unicode case-expanding rune before marker", "ȿ [AUTOPILOT_BLOCKED] read-only card", true, "read-only card"},
		{"unicode case-shrinking rune before marker", "K [AUTOPILOT_BLOCKED] kelvin sign", true, "kelvin sign"},
		{"bold namespaced", "**[AUTOPILOT_BLOCKED]** Already fixed on main", true, "Already fixed on main"},
		{"marker with next-line reason", "[AUTOPILOT_BLOCKED]\nRequires production credentials", true, "Requires production credentials"},
		{"marker alone", "[AUTOPILOT_BLOCKED]", true, "Agent reported a blocker"},
		{"prefix colon variant", "AUTOPILOT_BLOCKED: missing staging DB", true, "missing staging DB"},
		{"line-leading blocked tag", "- [BLOCKED] waiting on API key", true, "waiting on API key"},
		{"plain no-op", "I inspected the code and will edit next.", false, ""},
		{"casual word blocked", "Nothing is blocked here; checking tests.", false, ""},
		{"quoted in inline backticks", "I did not emit `[AUTOPILOT_BLOCKED]` because I can continue.", false, ""},
		{"inside fenced code block", "```text\n[AUTOPILOT_BLOCKED] example only\n```\nContinuing work.", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason, got := ParseBlockerSignal(tc.text)
			if got != tc.blocked {
				t.Fatalf("ParseBlockerSignal(%q) blocked=%v (reason=%q), want %v", tc.text, got, reason, tc.blocked)
			}
			if tc.blocked && !strings.Contains(reason, tc.wantSub) {
				t.Fatalf("ParseBlockerSignal(%q) reason=%q, want substring %q", tc.text, reason, tc.wantSub)
			}
		})
	}
}

func TestHandleNoOpFastEscalateAndRetryPreservation(t *testing.T) {
	ctx := context.Background()

	t.Run("explicit blocker marker fast-escalates on first no-op", func(t *testing.T) {
		repo := initTestRepo(t)
		runner := &fakeRunner{repo: repo}
		now := time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC)
		mgr := NewManager(t.TempDir(), runner, func() time.Time { return now })

		if _, err := mgr.StartRun(ctx, StartInput{
			BoardID:      "b_blk",
			CardID:       "c_blk",
			CardTitle:    "Audit read-only doc",
			RepoRoot:     repo,
			DefaultAgent: "pi",
			Verify:       VerifySpec{Command: "true"},
			Policy:       Policy{Enabled: true},
		}); err != nil {
			t.Fatal(err)
		}
		mgr.Wait()

		// Confirm initial prompt documents the blocker signal.
		runner.mu.Lock()
		initPrompt := runner.startedReqs[0].Prompt
		runner.mu.Unlock()
		if !strings.Contains(initPrompt, BlockerMarker) {
			t.Fatalf("expected initial prompt to document %s, got:\n%s", BlockerMarker, initPrompt)
		}

		det, _ := mgr.GetRun("c_blk", "", 20)
		pane := det.Run.Tracks[0].PaneID
		mgr.OnPaneSettled(pane, "done", "Checked the repository.\n[AUTOPILOT_BLOCKED] Card is read-only; no edits permitted.")
		mgr.Wait()

		detAfter, _ := mgr.GetRun("c_blk", "", 20)
		if detAfter.Run.Status != "needs_you" {
			t.Fatalf("status = %q, want needs_you", detAfter.Run.Status)
		}
		if detAfter.Run.Tracks[0].State != "escalated" || detAfter.Run.Tracks[0].ConsecutiveNoOps != 1 {
			t.Fatalf("track state = %+v, want escalated with ConsecutiveNoOps=1", detAfter.Run.Tracks[0])
		}
		if !strings.Contains(detAfter.Run.StatusReason, "Card is read-only") {
			t.Fatalf("StatusReason = %q, want blocker detail", detAfter.Run.StatusReason)
		}
		runner.mu.Lock()
		nudges := len(runner.sentPrompts)
		notifs := len(runner.notifs)
		kinds := append([]string(nil), runner.changedKinds...)
		runner.mu.Unlock()
		if nudges != 0 {
			t.Fatalf("expected 0 nudges on explicit blocker, got %d", nudges)
		}
		if notifs != 1 {
			t.Fatalf("expected 1 urgent notification on fast-escalation, got %d", notifs)
		}
		if len(kinds) == 0 || kinds[len(kinds)-1] != "needs_you" {
			t.Fatalf("expected final OnRunChanged kind=needs_you, got %v", kinds)
		}
	})

	t.Run("plain no-op preserves 3-strike retry behavior", func(t *testing.T) {
		repo := initTestRepo(t)
		runner := &fakeRunner{repo: repo}
		now := time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC)
		mgr := NewManager(t.TempDir(), runner, func() time.Time { return now })

		if _, err := mgr.StartRun(ctx, StartInput{
			BoardID:      "b_noop",
			CardID:       "c_noop",
			CardTitle:    "Fix logic",
			RepoRoot:     repo,
			DefaultAgent: "pi",
			Verify:       VerifySpec{Command: "true"},
			Policy:       Policy{Enabled: true},
		}); err != nil {
			t.Fatal(err)
		}
		mgr.Wait()

		det, _ := mgr.GetRun("c_noop", "", 20)
		pane := det.Run.Tracks[0].PaneID

		// Stop 1 -> nudge #1 (no escalation).
		mgr.OnPaneSettled(pane, "done", "Investigating the failure first.")
		mgr.Wait()
		d1, _ := mgr.GetRun("c_noop", "", 20)
		if d1.Run.Status != "running" || d1.Run.Tracks[0].ConsecutiveNoOps != 1 {
			t.Fatalf("after stop 1: status=%s noops=%d", d1.Run.Status, d1.Run.Tracks[0].ConsecutiveNoOps)
		}

		// Stop 2 with backticked marker reference -> still nudge #2 (not a real blocker).
		mgr.OnPaneSettled(pane, "done", "I did not output `[AUTOPILOT_BLOCKED]`, still reading files.")
		mgr.Wait()
		d2, _ := mgr.GetRun("c_noop", "", 20)
		if d2.Run.Status != "running" || d2.Run.Tracks[0].ConsecutiveNoOps != 2 {
			t.Fatalf("after stop 2: status=%s noops=%d", d2.Run.Status, d2.Run.Tracks[0].ConsecutiveNoOps)
		}

		// Stop 3 -> escalates to needs_you without sending a 3rd nudge.
		mgr.OnPaneSettled(pane, "done", "Still thinking.")
		mgr.Wait()
		d3, _ := mgr.GetRun("c_noop", "", 20)
		if d3.Run.Status != "needs_you" || d3.Run.Tracks[0].State != "escalated" || d3.Run.Tracks[0].ConsecutiveNoOps != 3 {
			t.Fatalf("after stop 3: status=%s state=%s noops=%d", d3.Run.Status, d3.Run.Tracks[0].State, d3.Run.Tracks[0].ConsecutiveNoOps)
		}
		runner.mu.Lock()
		nudges := append([]string(nil), runner.sentPrompts...)
		notifs := len(runner.notifs)
		runner.mu.Unlock()
		if len(nudges) != 2 {
			t.Fatalf("expected exactly 2 nudges before 3rd-strike escalation, got %d", len(nudges))
		}
		if !strings.Contains(nudges[0], BlockerMarker) {
			t.Fatalf("expected nudge to mention %s option, got %q", BlockerMarker, nudges[0])
		}
		if notifs != 1 {
			t.Fatalf("expected 1 escalation notification, got %d", notifs)
		}
	})
}

func TestStartRunPreflightRejectsMissingBinaryBeforeSpawningTracks(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	runner := &fakeRunner{repo: repo}
	mgr := NewManager(t.TempDir(), runner, nil)

	_, err := mgr.StartRun(ctx, StartInput{
		BoardID:      "b_pre",
		CardID:       "c_pre",
		CardTitle:    "Bad verify",
		RepoRoot:     repo,
		DefaultAgent: "pi",
		Verify:       VerifySpec{Command: "definitely-missing-verify-bin-xyz --fast"},
		Policy:       Policy{Enabled: true},
	})
	if err == nil || !strings.Contains(err.Error(), "definitely-missing-verify-bin-xyz") {
		t.Fatalf("expected preflight error mentioning missing binary, got %v", err)
	}
	mgr.Wait()
	runner.mu.Lock()
	started := len(runner.startedReqs)
	runner.mu.Unlock()
	if started != 0 {
		t.Fatalf("expected 0 tracks started after preflight failure, got %d", started)
	}
}

func TestDeleteCardRunCleansOnlyOwnWorktrees(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wtRoot := filepath.Join(t.TempDir(), "worktrees")
	runner := &fakeRunner{repo: repo, wtRoot: wtRoot}
	mgr := NewManager(t.TempDir(), runner, nil)

	// Card A with 2 tracks + Card B with 1 track on the same board & worktrees root.
	if _, err := mgr.StartRun(ctx, StartInput{
		BoardID:      "b_shared",
		CardID:       "c_a",
		CardTitle:    "Card A",
		RepoRoot:     repo,
		DefaultAgent: "pi",
		Verify:       VerifySpec{Command: "true"},
		Policy:       Policy{Enabled: true, Tracks: []TrackSpec{{ID: "t1"}, {ID: "t2"}}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.StartRun(ctx, StartInput{
		BoardID:      "b_shared",
		CardID:       "c_b",
		CardTitle:    "Card B",
		RepoRoot:     repo,
		DefaultAgent: "pi",
		Verify:       VerifySpec{Command: "true"},
		Policy:       Policy{Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	mgr.Wait()

	detA, _ := mgr.GetRun("c_a", "", 10)
	detB, _ := mgr.GetRun("c_b", "", 10)
	wtA1, wtA2 := detA.Run.Tracks[0].WorktreePath, detA.Run.Tracks[1].WorktreePath
	wtB1 := detB.Run.Tracks[0].WorktreePath

	if err := os.WriteFile(filepath.Join(wtB1, "keep.txt"), []byte("card-b-alive"), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr.DeleteCardRun("c_a")

	for _, gone := range []string{wtA1, wtA2} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected deleted card worktree %q to be removed, err=%v", gone, err)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(wtB1, "keep.txt")); err != nil || string(raw) != "card-b-alive" {
		t.Fatalf("sibling card B worktree damaged after deleting card A: raw=%q err=%v", string(raw), err)
	}
	if info, err := os.Stat(wtRoot); err != nil || !info.IsDir() {
		t.Fatalf("expected shared worktrees parent %q to remain intact: err=%v", wtRoot, err)
	}
}

func TestStartRunTrackIDDeduplicationCollision(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wtRoot := filepath.Join(t.TempDir(), "worktrees")
	runner := &fakeRunner{repo: repo, wtRoot: wtRoot}
	mgr := NewManager(t.TempDir(), runner, nil)

	run, err := mgr.StartRun(ctx, StartInput{
		BoardID:      "b_dedup",
		CardID:       "c_dedup",
		CardTitle:    "Dedup tracks",
		RepoRoot:     repo,
		DefaultAgent: "pi",
		Verify:       VerifySpec{Command: "true"},
		Policy: Policy{
			Enabled: true,
			Tracks:  []TrackSpec{{ID: "a_3"}, {ID: "a"}, {ID: "a"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr.Wait()

	det, _ := mgr.GetRun(run.CardID, "", 10)
	seenIDs := map[string]bool{}
	seenWTs := map[string]bool{}
	for _, tr := range det.Run.Tracks {
		san := SanitizeRefPart(tr.ID)
		if seenIDs[san] {
			t.Fatalf("duplicate sanitized track ID %q in %+v", san, det.Run.Tracks)
		}
		seenIDs[san] = true
		if seenWTs[tr.WorktreePath] {
			t.Fatalf("duplicate worktree path %q", tr.WorktreePath)
		}
		seenWTs[tr.WorktreePath] = true
	}
}

func TestCleanupSkipsLegacySharedParentWorktree(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wtRoot := filepath.Join(t.TempDir(), "worktrees")
	runner := &fakeRunner{repo: repo, wtRoot: wtRoot}
	mgr := NewManager(t.TempDir(), runner, nil)

	// Start modern card B under wtRoot/c_b-t1.
	if _, err := mgr.StartRun(ctx, StartInput{
		BoardID:      "b_leg",
		CardID:       "c_b",
		CardTitle:    "Modern Card B",
		RepoRoot:     repo,
		DefaultAgent: "pi",
		Verify:       VerifySpec{Command: "true"},
		Policy:       Policy{Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	mgr.Wait()
	detB, _ := mgr.GetRun("c_b", "", 10)
	wtB := detB.Run.Tracks[0].WorktreePath
	if err := os.WriteFile(filepath.Join(wtB, "alive.txt"), []byte("still-here"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Inject a legacy persisted card A whose WorktreePath was the shared parent wtRoot.
	mgr.mu.Lock()
	mgr.runs["c_legacy"] = &RunState{
		ID:       "run_legacy",
		BoardID:  "b_leg",
		CardID:   "c_legacy",
		RepoRoot: repo,
		Status:   "running",
		Tracks:   []*TrackState{{ID: "t1", WorktreePath: wtRoot, State: "editing"}},
	}
	mgr.mu.Unlock()

	if _, err := mgr.StopRun(ctx, "c_legacy", true); err != nil {
		t.Fatal(err)
	}
	mgr.DeleteCardRun("c_legacy")

	if raw, err := os.ReadFile(filepath.Join(wtB, "alive.txt")); err != nil || string(raw) != "still-here" {
		t.Fatalf("legacy parent cleanup damaged modern child worktree: raw=%q err=%v", string(raw), err)
	}
}

func TestStaleStartTrackDoesNotCorruptStoppedRun(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	runner := &fakeRunner{
		repo: repo,
		onStartTrack: func(_ StartTrackReq) {
			entered <- struct{}{}
			<-release
		},
	}
	mgr := NewManager(t.TempDir(), runner, nil)

	if _, err := mgr.StartRun(ctx, StartInput{
		BoardID:      "b_race",
		CardID:       "c_race",
		CardTitle:    "Stop during provision",
		RepoRoot:     repo,
		DefaultAgent: "pi",
		Verify:       VerifySpec{Command: "true"},
		Policy:       Policy{Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	<-entered
	if _, err := mgr.StopRun(ctx, "c_race", false); err != nil {
		t.Fatal(err)
	}
	close(release)
	mgr.Wait()

	det, _ := mgr.GetRun("c_race", "", 10)
	if det.Run.Status != "stopped" || det.Run.Tracks[0].State != "stopped" {
		t.Fatalf("stale StartTrack corrupted stopped run: status=%s track=%+v", det.Run.Status, det.Run.Tracks[0])
	}
	if mgr.HasPane("hc:c_race:t1") {
		t.Fatal("stale StartTrack leaked pane into byPane after StopRun")
	}
	runner.mu.Lock()
	interrupted := append([]string(nil), runner.interrupted...)
	runner.mu.Unlock()
	if len(interrupted) != 1 || interrupted[0] != "hc:c_race:t1" {
		t.Fatalf("expected stale pane interrupted, got %v", interrupted)
	}
}
