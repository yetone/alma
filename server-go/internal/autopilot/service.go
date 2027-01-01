package autopilot

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// StartTrackReq is passed to Runner.StartTrack to open one track's agent chat.
type StartTrackReq struct {
	BoardID      string
	CardID       string
	TrackID      string
	Title        string
	Prompt       string
	Workspace    string
	Cwd          string
	Worktree     bool
	WorktreeBase string
	Agent        string
	Model        string
	Effort       string
	AccountID    string
	ComputerID   string
	Env          map[string]string
}

// StartTrackRes is returned by Runner.StartTrack.
type StartTrackRes struct {
	PaneID       string
	WorkspaceID  string
	Workspace    string
	Agent        string
	WorktreePath string
	Branch       string
}

// Runner connects autopilot to Alma's Herdr/ACP/Push/Board services without import cycles.
type Runner interface {
	StartTrack(ctx context.Context, req StartTrackReq) (StartTrackRes, error)
	SendPrompt(ctx context.Context, paneID, text string) error
	Interrupt(ctx context.Context, paneID string) error
	PaneStatus(paneID string) (status string, live bool)
	PaneProgress(paneID string) *ToolProgress
	PickAccount(agent string, exclude []string) string
	Review(ctx context.Context, systemPrompt, userPrompt, preferredModel string) (string, error)
	Notify(ctx context.Context, boardID, cardID, title, body string, urgent bool)
	OnRunChanged(boardID, cardID, kind, etag string)
	OnRunFinished(boardID, cardID, status, summary string)
}

// Manager owns all autopilot runs across boards, persisted under BaseDir.
type Manager struct {
	baseDir string
	runner  Runner
	nowFn   func() time.Time

	mu        sync.Mutex
	runs      map[string]*RunState // keyed by cardID
	byPane    map[string]paneRef   // paneID -> {cardID, trackID}
	verifying map[string]bool      // cardID:trackID currently inside verify cycle
	// measuredAt is when the watchdog last asked what a run's agents spent.
	measuredAt map[string]time.Time
	landing    landChecks
	wg         sync.WaitGroup
}

// costEvery is how often the watchdog asks what a running card has spent.
const costEvery = 45 * time.Second

type paneRef struct {
	cardID  string
	trackID string
}

// Disabled returns true when the ALMA_AUTOPILOT=0 kill switch is set.
func Disabled() bool { return os.Getenv("ALMA_AUTOPILOT") == "0" }

// NewManager creates a Manager storing runs under baseDir (<filesDir>/<boardId>/runs/<cardId>/).
func NewManager(baseDir string, runner Runner, now func() time.Time) *Manager {
	if now == nil {
		now = time.Now
	}
	m := &Manager{
		baseDir:   baseDir,
		runner:    runner,
		nowFn:     now,
		runs:      map[string]*RunState{},
		byPane:    map[string]paneRef{},
		verifying: map[string]bool{},

		measuredAt: map[string]time.Time{},
	}
	if baseDir != "" {
		m.loadAll()
	}
	return m
}

// Wait waits for all in-flight background verify/provision goroutines (tests).
func (m *Manager) Wait() { m.wg.Wait() }

func (m *Manager) now() time.Time { return m.nowFn() }
func (m *Manager) nowISO() string { return m.now().UTC().Format(time.RFC3339) }

func (m *Manager) runDir(boardID, cardID string) string {
	if m.baseDir == "" {
		return ""
	}
	return filepath.Join(m.baseDir, boardID, "runs", cardID)
}

func (m *Manager) goAsync(fn func()) {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		fn()
	}()
}

func newRunID(prefix string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func bumpETag(r *RunState) {
	r.Seq++
	r.ETag = fmt.Sprintf("%s-%d", r.ID, r.Seq)
}

// ActiveCount returns how many runs are actively running (used to keep the computer awake).
func (m *Manager) ActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, r := range m.runs {
		if r.Status == "running" {
			n++
		}
	}
	return n
}

// HasPane returns true if paneID belongs to an autopilot track.
func (m *Manager) HasPane(paneID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.byPane[paneID]
	return ok
}

// PanesOf is the panes of a card's run.
func (m *Manager) PanesOf(cardID string) (panes []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.runs[cardID]; r != nil {
		for _, tr := range r.Tracks {
			if tr.PaneID != "" {
				panes = append(panes, tr.PaneID)
			}
		}
	}
	return panes
}

// SummaryOf returns the compact RunSummary for cardID, or nil if none.
func (m *Manager) SummaryOf(cardID string) *RunSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runs[cardID]
	if r == nil {
		return nil
	}
	s := r.Summary()
	return &s
}

// BoardOverview aggregates all runs on boardID for GET /api/boards/:boardId/runs.
func (m *Manager) BoardOverview(boardID string) BoardRunsOverview {
	m.mu.Lock()
	defer m.mu.Unlock()
	ov := BoardRunsOverview{BoardID: boardID, Runs: []RunSummary{}}
	for _, r := range m.runs {
		if r.BoardID != boardID {
			continue
		}
		switch r.Status {
		case "running", "paused":
			ov.ActiveRuns++
		case "needs_you":
			ov.NeedsYouRuns++
		case "completed":
			ov.CompletedRuns++
		}
		ov.TotalAttempts += r.TotalAttempts
		ov.TotalKept += r.KeptCount
		ov.TotalUndone += r.UndoneCount
		ov.TotalCostUSD += r.CostUSD
		ov.Runs = append(ov.Runs, r.Summary())
	}
	sort.Slice(ov.Runs, func(i, j int) bool { return ov.Runs[i].UpdatedAt > ov.Runs[j].UpdatedAt })
	return ov
}

// AllSummaries returns every run summary across all boards (for cross-project overview #1141).
func (m *Manager) AllSummaries() []RunSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RunSummary, 0, len(m.runs))
	for _, r := range m.runs {
		out = append(out, r.Summary())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

// RunDetail is the JSON payload returned by GET /api/boards/cards/:cardId/run.
type RunDetail struct {
	Run       *RunState       `json:"run"`
	Attempts  []AttemptRecord `json:"attempts"`
	Unchanged bool            `json:"unchanged,omitempty"`
}

// GetRun returns full RunDetail for cardID (supporting etag short-circuit).
func (m *Manager) GetRun(cardID, ifETag string, limit int) (*RunDetail, error) {
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return nil, nil
	}
	if ifETag != "" && r.ETag == ifETag {
		m.mu.Unlock()
		return &RunDetail{Unchanged: true}, nil
	}
	cp := cloneRun(r)
	dir := m.runDir(r.BoardID, r.CardID)
	m.mu.Unlock()

	atts := readAttempts(dir, limit)
	return &RunDetail{Run: cp, Attempts: atts}, nil
}

// StartInput supplies card/board context to start a new Autopilot run.
type StartInput struct {
	BoardID      string
	CardID       string
	CardTitle    string
	CardBody     string
	Workspace    string
	RepoRoot     string
	WorktreeBase string
	DefaultAgent string
	DefaultModel string
	Effort       string
	AccountID    string
	ComputerID   string
	Verify       VerifySpec
	Policy       Policy
}

// StartRun starts or restarts an Autopilot run for a card across 1..N tracks.
func (m *Manager) StartRun(ctx context.Context, in StartInput) (*RunState, error) {
	if Disabled() {
		return nil, errors.New("autopilot is disabled (ALMA_AUTOPILOT=0)")
	}
	if strings.TrimSpace(in.Verify.Command) == "" {
		return nil, errors.New("verify.command is required to start an autopilot run")
	}
	if strings.TrimSpace(in.RepoRoot) == "" {
		return nil, errors.New("a project folder is required to run verification")
	}
	now := m.nowISO()

	// Build track specs (default to 1 track from card/board defaults).
	specs := in.Policy.Tracks
	if len(specs) == 0 {
		specs = []TrackSpec{{
			ID:         "t1",
			Label:      defaultTrackLabel(in.DefaultAgent, in.DefaultModel, 1),
			Agent:      in.DefaultAgent,
			Model:      in.DefaultModel,
			Effort:     in.Effort,
			AccountID:  in.AccountID,
			ComputerID: in.ComputerID,
		}}
	}
	if len(specs) > 8 {
		specs = specs[:8]
	}

	wtCfg, _ := LoadWorktreeConfig(in.RepoRoot)
	var usedAccounts []string
	tracks := make([]*TrackState, len(specs))
	for i, sp := range specs {
		tid := strings.TrimSpace(sp.ID)
		if tid == "" {
			tid = fmt.Sprintf("t%d", i+1)
		}
		ag := sp.Agent
		if ag == "" {
			ag = in.DefaultAgent
		}
		mod := sp.Model
		if mod == "" && (sp.Agent == "" || sp.Agent == in.DefaultAgent) {
			mod = in.DefaultModel
		}
		acc := sp.AccountID
		if acc == "" && in.Policy.RotateAccounts && m.runner != nil {
			acc = m.runner.PickAccount(ag, usedAccounts)
		}
		if acc != "" {
			usedAccounts = append(usedAccounts, acc)
		}
		lbl := sp.Label
		if lbl == "" {
			lbl = defaultTrackLabel(ag, mod, i+1)
		}
		// Merge .alma/worktree.json envTemplate + TrackSpec.Env + standard vars.
		env := map[string]string{
			"ALMA_TRACK_INDEX": strconv.Itoa(i),
			"ALMA_BOARD_CARD":  in.CardID,
		}
		if wtCfg != nil {
			for k, v := range ExpandEnvTemplate(wtCfg.EnvTemplate, i, i) {
				env[k] = v
			}
		}
		for k, v := range ExpandEnvTemplate(sp.Env, i, i) {
			env[k] = v
		}
		tracks[i] = &TrackState{
			ID:             tid,
			Label:          lbl,
			Agent:          ag,
			Model:          mod,
			Effort:         sp.Effort,
			AccountID:      acc,
			ComputerID:     sp.ComputerID,
			Env:            env,
			State:          "provisioning",
			LastActivityAt: now,
		}
	}

	run := &RunState{
		ID:        newRunID("run"),
		BoardID:   in.BoardID,
		CardID:    in.CardID,
		CardTitle: in.CardTitle,
		CardBody:  clipRunText(in.CardBody, 3000),
		RepoRoot:  in.RepoRoot,
		Status:    "running",
		Verify:    in.Verify,
		Policy:    in.Policy,
		Tracks:    tracks,
		NextQueue: []NextIdea{},
		StartedAt: now,
		UpdatedAt: now,

		CostTracked: true,
	}
	bumpETag(run)

	m.mu.Lock()
	// Clear stale pane mappings for any previous run on this card.
	if prev := m.runs[in.CardID]; prev != nil {
		for _, pt := range prev.Tracks {
			if pt.PaneID != "" {
				delete(m.byPane, pt.PaneID)
			}
		}
	}
	m.runs[in.CardID] = run
	m.saveRunLocked(run)
	out := cloneRun(run) // provisionRun writes run from here on
	m.mu.Unlock()

	m.emitChanged(out.BoardID, out.CardID, "track", out.ETag)

	// Provision baseline + tracks asynchronously so HTTP responds promptly.
	m.goAsync(func() {
		m.provisionRun(context.WithoutCancel(ctx), out.CardID, in, wtCfg)
	})
	return out, nil
}

func defaultTrackLabel(agent, model string, n int) string {
	a := agent
	if a == "" {
		a = "agent"
	}
	if model != "" {
		return fmt.Sprintf("Track %d · %s (%s)", n, a, model)
	}
	return fmt.Sprintf("Track %d · %s", n, a)
}

func (m *Manager) provisionRun(ctx context.Context, cardID string, in StartInput, wtCfg *WorktreeConfig) {
	// 1. Resolve repo head + run baseline verification if Metric != nil.
	baseCommit, err := HeadCommit(ctx, in.RepoRoot)
	if err != nil {
		m.failRun(cardID, "Git repository required for autopilot: "+err.Error())
		return
	}

	var baseMetric *float64
	if in.Verify.Metric != nil {
		logPath := filepath.Join(m.runDir(in.BoardID, cardID), "logs", "att_0000_baseline.log")
		out, verr := RunVerify(ctx, in.RepoRoot, in.Verify, nil, logPath)
		if verr != nil {
			m.failRun(cardID, "Baseline verification failed to launch: "+verr.Error())
			return
		}
		if in.Verify.Metric.RequireZeroExit() && out.ExitCode != 0 {
			m.failRun(cardID, fmt.Sprintf("Baseline verification failed (exit %d): %s", out.ExitCode, clipRunText(out.LogTail, 240)))
			return
		}
		val, ok := ParseMetric(out.FullOutput, in.Verify.Metric)
		if !ok {
			m.failRun(cardID, fmt.Sprintf("Baseline could not parse metric %q from `%s`", in.Verify.Metric.Name, in.Verify.Command))
			return
		}
		baseMetric = &val
		att := AttemptRecord{
			ID:         "att_0000",
			Seq:        0,
			TrackID:    "baseline",
			Status:     "baseline",
			Hypothesis: "Measured clean baseline before edits",
			Commit:     baseCommit,
			Metric:     baseMetric,
			ExitCode:   out.ExitCode,
			TimedOut:   out.TimedOut,
			Reason:     fmt.Sprintf("Baseline %s = %s", in.Verify.Metric.Name, FormatMetric(val, in.Verify.Metric.Unit)),
			LogTail:    out.LogTail,
			LogPath:    logPath,
			DurationMs: out.DurationMs,
			StartedAt:  m.nowISO(),
			FinishedAt: m.nowISO(),
		}
		m.mu.Lock()
		r := m.runs[cardID]
		if r == nil || r.Status != "running" {
			m.mu.Unlock()
			return
		}
		r.BaselineCommit = baseCommit
		r.BaselineMetric = baseMetric
		r.BestMetric = baseMetric
		r.BestCommit = baseCommit
		r.BestTrackID = "baseline"
		r.BestAttemptID = att.ID
		r.UpdatedAt = m.nowISO()
		bumpETag(r)
		dir, etag := m.runDir(r.BoardID, r.CardID), r.ETag
		m.saveRunLocked(r)
		m.mu.Unlock()
		appendAttempt(dir, att)
		m.emitChanged(in.BoardID, cardID, "attempt", etag)
	} else {
		m.mu.Lock()
		if r := m.runs[cardID]; r != nil {
			r.BaselineCommit = baseCommit
			r.BestCommit = baseCommit
			m.saveRunLocked(r)
		}
		m.mu.Unlock()
	}

	// 2. Provision each track in parallel.
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil || r.Status != "running" {
		m.mu.Unlock()
		return
	}
	tracks := append([]*TrackState(nil), r.Tracks...)
	ledger := RenderSharedLedger(r, readAttempts(m.runDir(r.BoardID, r.CardID), 50), "", m.now())
	m.mu.Unlock()

	var pwg sync.WaitGroup
	for idx, tr := range tracks {
		pwg.Add(1)
		go func(i int, track *TrackState) {
			defer pwg.Done()
			m.startSingleTrack(ctx, cardID, in, wtCfg, baseCommit, baseMetric, ledger, i, track)
		}(idx, tr)
	}
	pwg.Wait()
}

func (m *Manager) startSingleTrack(
	ctx context.Context,
	cardID string,
	in StartInput,
	wtCfg *WorktreeConfig,
	baseCommit string,
	baseMetric *float64,
	ledger string,
	idx int,
	tr *TrackState,
) {
	if m.runner == nil {
		return
	}
	prompt := buildInitialTrackPrompt(in.CardTitle, in.CardBody, in.Verify, ledger)
	req := StartTrackReq{
		BoardID:      in.BoardID,
		CardID:       cardID,
		TrackID:      tr.ID,
		Title:        fmt.Sprintf("%s [%s]", clipRunText(in.CardTitle, 46), tr.ID),
		Prompt:       prompt,
		Workspace:    in.Workspace,
		Cwd:          in.RepoRoot,
		Worktree:     true,
		WorktreeBase: in.WorktreeBase,
		Agent:        tr.Agent,
		Model:        tr.Model,
		Effort:       tr.Effort,
		AccountID:    tr.AccountID,
		ComputerID:   tr.ComputerID,
		Env:          tr.Env,
	}
	res, err := m.runner.StartTrack(ctx, req)
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return
	}
	if err != nil {
		tr.State = "escalated"
		tr.Error = err.Error()
		r.UpdatedAt = m.nowISO()
		bumpETag(r)
		// If all tracks failed to start, escalate the run.
		allFailed := true
		for _, x := range r.Tracks {
			if x.State != "escalated" {
				allFailed = false
				break
			}
		}
		if allFailed {
			r.Status = "needs_you"
			r.StatusReason = "Failed to start track: " + err.Error()
		}
		m.saveRunLocked(r)
		etag := r.ETag
		m.mu.Unlock()
		m.emitChanged(r.BoardID, cardID, "track", etag)
		return
	}

	wtDir := res.WorktreePath
	if wtDir == "" {
		wtDir = in.RepoRoot
	}
	// Apply project .alma/worktree.json symlinks/copies cleanly.
	if wtCfg != nil && wtDir != in.RepoRoot {
		if berr := ApplyWorktreeBootstrap(in.RepoRoot, wtDir, wtCfg); berr != nil {
			log.Printf("[autopilot] worktree bootstrap %s: %v", wtDir, berr)
		}
	}
	head, _ := HeadCommit(ctx, wtDir)
	if head == "" {
		head = baseCommit
	}
	now := m.nowISO()
	tr.PaneID = res.PaneID
	tr.WorkspaceID = res.WorkspaceID
	tr.WorktreePath = wtDir
	tr.Branch = res.Branch
	if res.Agent != "" {
		tr.Agent = res.Agent
	}
	tr.StartCommit = head
	tr.LastKeptCommit = head
	if baseMetric != nil {
		v := *baseMetric
		tr.BestMetric = &v
	}
	tr.State = "editing"
	tr.TurnStartedAt = now
	tr.LastActivityAt = now
	if tr.PaneID != "" {
		m.byPane[tr.PaneID] = paneRef{cardID: cardID, trackID: tr.ID}
	}
	r.UpdatedAt = now
	bumpETag(r)
	m.saveRunLocked(r)
	etag := r.ETag
	m.mu.Unlock()
	m.emitChanged(r.BoardID, cardID, "track", etag)
}

func buildInitialTrackPrompt(title, body string, verify VerifySpec, ledger string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", strings.TrimSpace(title))
	if t := strings.TrimSpace(body); t != "" {
		fmt.Fprintf(&b, "\n%s\n", t)
	}
	b.WriteString("\n---\n[Alma Autopilot]\n")
	fmt.Fprintf(&b, "Alma will automatically verify your changes after each turn using: `%s`.\n", verify.Command)
	if verify.Metric != nil {
		fmt.Fprintf(&b, "Goal: optimize **%s** (%s is better). Changes that do not improve or break verification are automatically archived and reverted so you can try the next idea cleanly.\n",
			verify.Metric.Name, verify.Metric.Direction)
	} else {
		b.WriteString("Goal: do the task above, and have the verification command pass cleanly (exit 0).\n")
		b.WriteString("A pass alone does not finish the task. Alma then takes your change away, keeps the tests you wrote, and runs the command again: it has to fail. So add or extend a test that the command runs and that fails without your change. Where no test can cover the task, an independent reviewer decides from your diff.\n")
	}
	if len(verify.FrozenPaths) > 0 {
		fmt.Fprintf(&b, "DO NOT modify frozen files: %s\n", strings.Join(verify.FrozenPaths, ", "))
	}
	if len(verify.MutablePaths) > 0 {
		fmt.Fprintf(&b, "ONLY modify files matching: %s\n", strings.Join(verify.MutablePaths, ", "))
	}
	b.WriteString("Do not run infinite loops yourself; make one focused, testable change per turn and end your turn so Alma's host harness verifies and scores it.\n\n")
	b.WriteString(ledger)
	return b.String()
}

func (m *Manager) failRun(cardID, reason string) {
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return
	}
	r.Status = "needs_you"
	r.StatusReason = reason
	r.UpdatedAt = m.nowISO()
	for _, tr := range r.Tracks {
		if tr.State == "provisioning" {
			tr.State = "escalated"
			tr.Error = reason
		}
	}
	bumpETag(r)
	m.saveRunLocked(r)
	bid, title, etag := r.BoardID, r.CardTitle, r.ETag
	m.mu.Unlock()
	m.emitChanged(bid, cardID, "done", etag)
	if m.runner != nil {
		m.runner.Notify(context.Background(), bid, cardID, title+" needs attention", reason, true)
	}
}

// ── Live Event Hooks & Explicit Check ───────────────────────────────

// OnPaneSettled is called by board.Service when an autopilot track's pane finishes a turn.
func (m *Manager) OnPaneSettled(paneID, status, lastReply string) {
	if Disabled() {
		return
	}
	m.mu.Lock()
	ref, ok := m.byPane[paneID]
	if !ok {
		m.mu.Unlock()
		return
	}
	r := m.runs[ref.cardID]
	if r == nil || r.Status != "running" {
		m.mu.Unlock()
		return
	}
	tr := findTrack(r, ref.trackID)
	if tr == nil || tr.State != "editing" {
		m.mu.Unlock()
		return
	}
	if status == "blocked" {
		tr.State = "escalated"
		tr.Error = "Agent is waiting for user approval or answer"
		r.Status = "needs_you"
		r.StatusReason = tr.Label + " is waiting on you"
		r.UpdatedAt = m.nowISO()
		bumpETag(r)
		m.saveRunLocked(r)
		bid, cid, title, reason, etag := r.BoardID, r.CardID, r.CardTitle, r.StatusReason, r.ETag
		m.mu.Unlock()
		m.emitChanged(bid, cid, "track", etag)
		if m.runner != nil {
			m.runner.Notify(context.Background(), bid, cid, title+" needs you", reason, true)
		}
		return
	}
	key := ref.cardID + ":" + ref.trackID
	if m.verifying[key] {
		m.mu.Unlock()
		return
	}
	m.verifying[key] = true
	if tr.PendingHypo == "" && strings.TrimSpace(lastReply) != "" {
		tr.PendingHypo = extractFirstLine(lastReply, 140)
	}
	m.mu.Unlock()

	m.goAsync(func() {
		defer func() {
			m.mu.Lock()
			delete(m.verifying, key)
			m.mu.Unlock()
		}()
		m.runVerifyCycle(context.Background(), ref.cardID, ref.trackID)
	})
}

// CheckNow lets an agent (`alma board check`) or user explicitly trigger verification on a track.
func (m *Manager) CheckNow(ctx context.Context, cardID, trackID, hypothesis, tag string) (*AttemptRecord, error) {
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return nil, errors.New("no autopilot run for card " + cardID)
	}
	var tr *TrackState
	if trackID != "" {
		tr = findTrack(r, trackID)
	} else if len(r.Tracks) > 0 {
		tr = r.Tracks[0]
	}
	if tr == nil {
		m.mu.Unlock()
		return nil, errors.New("no matching track")
	}
	if hypothesis != "" {
		tr.PendingHypo = clipRunText(hypothesis, 200)
	}
	if tag != "" {
		tr.PendingTag = clipRunText(tag, 40)
	}
	key := cardID + ":" + tr.ID
	if m.verifying[key] {
		m.mu.Unlock()
		return nil, errors.New("verification already in progress for track " + tr.ID)
	}
	m.verifying[key] = true
	tid := tr.ID
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		delete(m.verifying, key)
		m.mu.Unlock()
	}()
	att := m.runVerifyCycle(ctx, cardID, tid)
	return att, nil
}

func (m *Manager) runVerifyCycle(ctx context.Context, cardID, trackID string) *AttemptRecord {
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return nil
	}
	tr := findTrack(r, trackID)
	if tr == nil {
		m.mu.Unlock()
		return nil
	}
	tr.State = "verifying"
	tr.LastActivityAt = m.nowISO()
	verify := r.Verify
	policy := r.Policy
	wtDir := tr.WorktreePath
	if wtDir == "" {
		wtDir = r.RepoRoot
	}
	baseCommit := tr.LastKeptCommit
	if baseCommit == "" {
		baseCommit = r.BaselineCommit
	}
	startCommit := tr.StartCommit
	if startCommit == "" {
		startCommit = baseCommit
	}
	hypo := tr.PendingHypo
	tag := tr.PendingTag
	tr.PendingHypo, tr.PendingTag = "", ""
	envCopy := map[string]string{}
	for k, v := range tr.Env {
		envCopy[k] = v
	}
	seq := r.TotalAttempts + 1
	attID := fmt.Sprintf("att_%04d", seq)
	runDir := m.runDir(r.BoardID, r.CardID)
	cardTitle, cardBody := r.CardTitle, r.CardBody
	repoRoot := r.RepoRoot
	var trackBest *float64
	if tr.BestMetric != nil {
		v := *tr.BestMetric
		trackBest = &v
	}
	bid, paneID := r.BoardID, tr.PaneID
	agent, model := tr.Agent, tr.Model
	bumpETag(r)
	m.saveRunLocked(r)
	etag := r.ETag
	m.mu.Unlock()

	m.emitChanged(bid, cardID, "track", etag)
	startedAt := m.nowISO()

	// Step 1: Scope Guard (Anti-Reward-Hacking).
	changed, violations, serr := CheckScope(ctx, wtDir, baseCommit, verify.MutablePaths, verify.FrozenPaths)
	if serr == nil && len(violations) > 0 {
		att := AttemptRecord{
			ID:         attID,
			Seq:        seq,
			TrackID:    trackID,
			Agent:      agent,
			Model:      model,
			Status:     "rejected",
			Tag:        tag,
			Hypothesis: hypo,
			Reason:     "Scope guard rejected edits to protected paths: " + strings.Join(violations, "; "),
			StartedAt:  startedAt,
			FinishedAt: m.nowISO(),
		}
		m.finishAttempt(ctx, cardID, trackID, att, wtDir, repoRoot, false, nil)
		return &att
	}
	_ = changed

	// Step 2: Snapshot commit.
	commitMsg := fmt.Sprintf("autopilot(%s #%d): %s", trackID, seq, clipRunText(hypo, 72))
	oid, diffStat, hasChanges, cerr := SnapshotCommit(ctx, wtDir, baseCommit, commitMsg)
	if cerr != nil {
		att := AttemptRecord{
			ID:         attID,
			Seq:        seq,
			TrackID:    trackID,
			Agent:      agent,
			Model:      model,
			Status:     "crash",
			Tag:        tag,
			Hypothesis: hypo,
			Reason:     "Git snapshot failed: " + cerr.Error(),
			StartedAt:  startedAt,
			FinishedAt: m.nowISO(),
		}
		m.finishAttempt(ctx, cardID, trackID, att, wtDir, repoRoot, false, nil)
		return &att
	}
	if !hasChanges {
		m.handleNoOp(ctx, cardID, trackID, paneID)
		return nil
	}

	// Step 3: Pin archive ref BEFORE running verify so undone/crashed commits remain diffable.
	archiveRef, _ := ArchiveRef(ctx, wtDir, cardID, seq, oid)

	// Step 4: Execute host-side timed verification.
	logPath := ""
	if runDir != "" {
		logPath = filepath.Join(runDir, "logs", attID+".log")
	}
	// Only the command runs in the project. Git still operates on the whole track.
	var vout VerifyOutput
	verifyDir, verr := resolveTrackVerifyDir(ctx, repoRoot, wtDir, verify)
	if verr == nil {
		vout, verr = runVerifyCommand(ctx, verifyDir, verify, envCopy, logPath)
	}
	if verr != nil {
		att := AttemptRecord{
			ID:           attID,
			Seq:          seq,
			TrackID:      trackID,
			Agent:        agent,
			Model:        model,
			Status:       "crash",
			Tag:          tag,
			Hypothesis:   hypo,
			Commit:       shortOID(oid),
			ParentCommit: shortOID(baseCommit),
			ArchiveRef:   archiveRef,
			DiffStat:     diffStat,
			Reason:       "Verify command failed to launch: " + verr.Error(),
			StartedAt:    startedAt,
			FinishedAt:   m.nowISO(),
		}
		m.finishAttempt(ctx, cardID, trackID, att, wtDir, repoRoot, policy.ShouldKeepOrRevert(verify), nil)
		return &att
	}

	// Step 5: Deterministic evaluation.
	status, metric, delta, reason := EvaluateAttempt(verify, policy, trackBest, vout.ExitCode, vout.FullOutput, vout.TimedOut, diffStat)

	// Step 6: In pass/fail mode, see that the command fails without the change.
	passFail := verify.Metric == nil && status == "kept"
	proof := ""
	gate := verify.ReviewGate
	reviewFrom := baseCommit
	if passFail {
		proofLog := ""
		if runDir != "" {
			proofLog = filepath.Join(runDir, "logs", attID+"_without.log")
		}
		var perr error
		proof, perr = m.prove(ctx, cardID, trackID, wtDir, repoRoot, startCommit, oid, verify, envCopy, proofLog)
		if perr != nil {
			att := AttemptRecord{
				ID:           attID,
				Seq:          seq,
				TrackID:      trackID,
				Agent:        agent,
				Model:        model,
				Status:       "crash",
				Tag:          tag,
				Hypothesis:   hypo,
				Commit:       shortOID(oid),
				ParentCommit: shortOID(baseCommit),
				ArchiveRef:   archiveRef,
				DiffStat:     diffStat,
				Proof:        proof,
				Reason:       "The command passed, but the change could not be put back after running it without the change: " + perr.Error(),
				StartedAt:    startedAt,
				FinishedAt:   m.nowISO(),
			}
			m.finishAttempt(ctx, cardID, trackID, att, wtDir, repoRoot, false, nil)
			return &att
		}
		if proof == proofShown {
			reason += ", and it fails without this change"
		} else {
			// The command can't tell, so somebody has to look at the change.
			reason += ", but " + unprovenWhy(proof)
			spec := ReviewSpec{}
			if gate != nil {
				spec = *gate
			}
			spec.Enabled = true
			spec.Criteria = strings.TrimSpace(spec.Criteria + "\n\n" + fmt.Sprintf(unprovenCriteria, unprovenWhy(proof)))
			gate, reviewFrom = &spec, startCommit
		}
	}

	// Step 7: Zero-Context Review Gate (only when deterministic check passed!).
	var rev *ReviewVerdict
	if status == "kept" && gate != nil && gate.Enabled && m.runner != nil {
		m.mu.Lock()
		if r2 := m.runs[cardID]; r2 != nil {
			if tr2 := findTrack(r2, trackID); tr2 != nil {
				tr2.State = "reviewing"
				bumpETag(r2)
				m.saveRunLocked(r2)
				etag = r2.ETag
			}
		}
		m.mu.Unlock()
		m.emitChanged(bid, cardID, "track", etag)

		ask := m.runner.Review
		if passFail {
			ask = m.reviewOnce
		}
		diffText, _ := AttemptDiff(ctx, wtDir, reviewFrom, oid, 24000)
		verdict, rerr := RunReviewGate(ctx, gate, cardTitle, cardBody, diffText, reason+"\n"+vout.LogTail, ask)
		if rerr != nil {
			log.Printf("[autopilot] review gate error on %s: %v", cardID, rerr)
		} else if verdict != nil {
			rev = verdict
			if !verdict.Pass {
				if policy.ShouldKeepOrRevert(verify) {
					status = "undone"
				} else {
					status = "rework"
				}
				reason = "Review gate rejected: " + verdict.Summary
				if passFail && proof != proofShown {
					reason += " (the command passed, but " + unprovenWhy(proof) + ")"
				}
			}
		}
	}
	// Whatever had to be looked at and was not is the user's to look at.
	hold := ""
	if passFail && status == "kept" && rev == nil && (proof != proofShown || gate != nil && gate.Enabled) {
		hold = "Verification passed, but no independent review answered: look at the change before you land it"
		if proof != proofShown {
			hold = "Verification passed, but " + unprovenWhy(proof) + " and no independent review answered: look at the change before you land it"
		}
	}

	att := AttemptRecord{
		ID:           attID,
		Seq:          seq,
		TrackID:      trackID,
		Agent:        agent,
		Model:        model,
		Status:       status,
		Tag:          tag,
		Hypothesis:   hypo,
		Commit:       shortOID(oid),
		ParentCommit: shortOID(baseCommit),
		ArchiveRef:   archiveRef,
		Metric:       metric,
		MetricDelta:  delta,
		ExitCode:     vout.ExitCode,
		TimedOut:     vout.TimedOut,
		DiffStat:     diffStat,
		Proof:        proof,
		Review:       rev,
		hold:         hold,
		Reason:       reason,
		LogTail:      vout.LogTail,
		LogPath:      vout.LogPath,
		DurationMs:   vout.DurationMs,
		StartedAt:    startedAt,
		FinishedAt:   m.nowISO(),
	}

	shouldReset := status != "kept" && (policy.ShouldKeepOrRevert(verify) || status == "undone")
	m.finishAttempt(ctx, cardID, trackID, att, wtDir, repoRoot, shouldReset, &oid)
	return &att
}

func resolveTrackVerifyDir(ctx context.Context, projectDir, trackDir string, spec VerifySpec) (string, error) {
	project, err := resolveTrackProjectDir(ctx, projectDir, trackDir)
	if err != nil {
		return "", err
	}
	// Apply verify.cwd once, relative to the same project as detection and baseline.
	dir, err := spec.commandDir(project)
	if err != nil || projectDir == trackDir || dir == project {
		return dir, err
	}

	// A link in verify.cwd may point back to the original checkout. Allow links
	// within the track's project and launch in the directory we actually checked.
	root, err := filepath.EvalSymlinks(project)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("verify cwd %q is outside the worktree project", spec.Cwd)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("verify cwd %q is not a directory", spec.Cwd)
	}
	return resolved, nil
}

// RunState.RepoRoot is the selected board or card folder, which can be below
// the Git root. A local track starts at the worktree root, but Herdr can
// already have selected the corresponding project folder in its worktree.
func resolveTrackProjectDir(ctx context.Context, projectDir, trackDir string) (string, error) {
	if projectDir == trackDir {
		return trackDir, nil
	}
	prefix, err := gitRun(ctx, projectDir, "rev-parse", "--show-prefix")
	if err != nil {
		return "", err
	}
	prefix = strings.TrimRight(prefix, "\r\n")
	if prefix == "" {
		return trackDir, nil
	}
	current, err := gitRun(ctx, trackDir, "rev-parse", "--show-prefix")
	if err != nil {
		return "", err
	}
	current = strings.TrimRight(current, "\r\n")
	if current == "" {
		trackDir = filepath.Join(trackDir, prefix)
	} else if current != prefix {
		return "", fmt.Errorf("expected worktree project %q, found %q", prefix, current)
	}
	// Git's prefix ends in a slash. Check each project component, even
	// when Herdr supplied the whole path, for links to another checkout.
	dir := trackDir
	for range strings.Count(prefix, "/") {
		info, err := os.Lstat(dir)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("worktree project path %q is not a directory", dir)
		}
		dir = filepath.Dir(dir)
	}
	return trackDir, nil
}

func (m *Manager) finishAttempt(
	ctx context.Context,
	cardID, trackID string,
	att AttemptRecord,
	wtDir, repoRoot string,
	shouldReset bool,
	fullOID *string,
) {
	wtCfg, _ := LoadWorktreeConfig(repoRoot)
	var preserve []string
	if wtCfg != nil {
		preserve = append(preserve, wtCfg.Symlinks...)
	}
	m.measureCost(ctx, cardID)

	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return
	}
	tr := findTrack(r, trackID)
	if tr == nil {
		m.mu.Unlock()
		return
	}

	att.CostUSD = math.Max(0, tr.CostUSD-tr.CostCounted)
	tr.CostCounted = tr.CostUSD
	r.TotalAttempts++
	tr.Attempts++
	tr.ConsecutiveNoOps = 0
	tr.LastActivityAt = m.nowISO()
	resetTarget := tr.LastKeptCommit
	if resetTarget == "" {
		resetTarget = r.BaselineCommit
	}

	majorBreakthrough := false
	switch att.Status {
	case "kept":
		r.KeptCount++
		tr.Kept++
		tr.ConsecutiveFails = 0
		tr.ReviewReworks = 0
		if fullOID != nil && *fullOID != "" {
			tr.LastKeptCommit = *fullOID
		}
		if att.Metric != nil {
			v := *att.Metric
			tr.BestMetric = &v
			if r.BestMetric == nil || IsBetter(v, *r.BestMetric, r.Verify.Metric) {
				if r.BestMetric != nil && mathAbsRel(v, *r.BestMetric) >= 0.05 {
					majorBreakthrough = true
				}
				gv := v
				r.BestMetric = &gv
				r.BestAttemptID = att.ID
				r.BestTrackID = tr.ID
				if fullOID != nil {
					r.BestCommit = *fullOID
				}
			}
		} else {
			r.BestAttemptID = att.ID
			r.BestTrackID = tr.ID
			if fullOID != nil {
				r.BestCommit = *fullOID
			}
		}
	case "undone":
		r.UndoneCount++
		tr.ConsecutiveFails++
	case "crash":
		r.CrashCount++
		tr.ConsecutiveFails++
	case "rework", "rejected":
		r.UndoneCount++
		tr.ConsecutiveFails++
		if att.Review != nil && !att.Review.Pass {
			tr.ReviewReworks++
		}
	}

	runDir := m.runDir(r.BoardID, r.CardID)
	m.mu.Unlock()

	// Perform git reset outside lock when reverting an unsuccessful attempt.
	if shouldReset && resetTarget != "" {
		if rerr := ResetToKept(ctx, wtDir, resetTarget, preserve); rerr != nil {
			log.Printf("[autopilot] reset %s failed: %v", wtDir, rerr)
		}
	}
	appendAttempt(runDir, att)

	// Re-acquire lock to decide continuation, evolve sync, or completion.
	m.mu.Lock()
	r = m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return
	}
	tr = findTrack(r, trackID)
	if tr == nil {
		m.mu.Unlock()
		return
	}

	// Check review maxRework escalation.
	reviewEscalated := false
	maxRev := DefaultMaxReviewRework
	if g := r.Verify.ReviewGate; g != nil && g.Enabled && g.MaxRework > 0 {
		maxRev = g.MaxRework
	}
	if tr.ReviewReworks > maxRev {
		reviewEscalated = true
	}

	// Pass/Fail mode finishes cleanly on first Kept attempt.
	passFailDone := r.Verify.Metric == nil && att.Status == "kept" && att.hold == ""
	stopBudget, escalateBudget, stopReason := CheckStopReason(r, m.now())

	var nextPrompt, paneID string
	var toInterrupt []string
	var notifyTitle, notifyBody string
	notifyUrgent := false
	var finishedStatus, finishedSummary string
	bid := r.BoardID

	switch {
	case r.Status == "paused" || r.Status == "stopped":
		tr.State = r.Status

	case passFailDone:
		r.Status = "completed"
		r.StatusReason = "Verification passed"
		if att.Proof != proofShown {
			r.StatusReason = "Accepted by independent review: the command passed, but " + unprovenWhy(att.Proof)
		}
		r.FinishedAt = m.nowISO()
		for _, x := range r.Tracks {
			x.State = "done"
		}
		finishedStatus = "completed"
		finishedSummary = m.morningDigestLine(r)
		notifyTitle = r.CardTitle + " passed verification"
		notifyBody = finishedSummary

	case att.hold != "":
		toInterrupt = escalateRun(r, tr.ID)
		r.StatusReason = att.hold
		notifyTitle = r.CardTitle + " needs review"
		notifyBody = att.hold
		notifyUrgent = true

	case reviewEscalated:
		tr.State = "escalated"
		r.Status = "needs_you"
		r.StatusReason = fmt.Sprintf("Independent review rejected %d times", tr.ReviewReworks)
		notifyTitle = r.CardTitle + " needs review"
		notifyBody = r.StatusReason
		notifyUrgent = true

	case stopBudget && escalateBudget && r.Status == "needs_you":
		// Another track met the limit first, and the user has been told.
		tr.State = "escalated"

	case stopBudget:
		if escalateBudget {
			toInterrupt = escalateRun(r, tr.ID)
			notifyUrgent = true
			notifyTitle = r.CardTitle + " paused (needs you)"
		} else {
			r.Status = "completed"
			r.FinishedAt = m.nowISO()
			for _, x := range r.Tracks {
				x.State = "done"
			}
			finishedStatus = "completed"
			notifyTitle = r.CardTitle + " finished"
		}
		r.StatusReason = stopReason
		finishedSummary = m.morningDigestLine(r)
		notifyBody = stopReason + " · " + finishedSummary

	default:
		// Evolve sync: if lagging track failed >=3 times and another track has a better global commit.
		if r.Policy.SyncMode == "evolve" && tr.ConsecutiveFails >= 3 && r.BestCommit != "" && r.BestCommit != tr.LastKeptCommit {
			syncCommit := r.BestCommit
			m.mu.Unlock()
			if err := SyncTrackToCommit(ctx, wtDir, syncCommit, preserve); err == nil {
				m.mu.Lock()
				tr.LastKeptCommit = syncCommit
				if r.BestMetric != nil {
					v := *r.BestMetric
					tr.BestMetric = &v
				}
				tr.ConsecutiveFails = 0
			} else {
				m.mu.Lock()
			}
		}
		// Pop next queued idea from NextQueue if present.
		nextIdea := ""
		if len(r.NextQueue) > 0 {
			nextIdea = r.NextQueue[0].Text
			r.NextQueue = r.NextQueue[1:]
		}
		tr.State = "editing"
		tr.TurnStartedAt = m.nowISO()
		paneID = tr.PaneID
		allAtts := readAttempts(runDir, 50)
		ledger := RenderSharedLedger(r, allAtts, tr.ID, m.now())
		nextPrompt = RenderAttemptFeedback(att, r.Verify.Metric, r.BestMetric, nextIdea, ledger)
		if majorBreakthrough && r.Policy.NotifyMode == "breakthrough" {
			notifyTitle = r.CardTitle + " new best!"
			notifyBody = att.Reason
		}
	}

	r.UpdatedAt = m.nowISO()
	bumpETag(r)
	m.saveRunLocked(r)
	etag := r.ETag
	notifyMode := r.Policy.NotifyMode
	m.mu.Unlock()

	m.emitChanged(bid, cardID, "attempt", etag)

	m.interruptPanes(ctx, toInterrupt)
	if nextPrompt != "" && paneID != "" && m.runner != nil {
		if err := m.runner.SendPrompt(ctx, paneID, nextPrompt); err != nil {
			log.Printf("[autopilot] nudge %s failed: %v", paneID, err)
		}
	}
	if finishedStatus != "" && m.runner != nil {
		m.runner.OnRunFinished(bid, cardID, finishedStatus, finishedSummary)
	}
	if notifyTitle != "" && notifyMode != "quiet" && m.runner != nil {
		m.runner.Notify(ctx, bid, cardID, notifyTitle, notifyBody, notifyUrgent)
	}
}

// costRunner is a Runner that can tell what an agent has spent.
type costRunner interface {
	// TrackCost is what the session in a pane has spent since a time, in USD
	// at API prices, and which session that is; ok false when it can't be told.
	TrackCost(ctx context.Context, paneID, computerID string, since time.Time) (usd float64, session string, ok bool)
}

// measureCost brings the run's cost up to date. The agents' session files
// are read outside the lock.
func (m *Manager) measureCost(ctx context.Context, cardID string) {
	cr, ok := m.runner.(costRunner)
	if !ok {
		return
	}
	type ask struct{ trackID, pane, computer string }
	var asks []ask
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return
	}
	runID := r.ID
	since, err := time.Parse(time.RFC3339, r.StartedAt)
	for _, tr := range r.Tracks {
		if tr.PaneID != "" {
			asks = append(asks, ask{tr.ID, tr.PaneID, tr.ComputerID})
		}
	}
	m.mu.Unlock()
	if err != nil {
		return
	}
	type spent struct {
		trackID, session string
		usd              float64
	}
	var got []spent
	for _, q := range asks {
		if usd, session, ok := cr.TrackCost(ctx, q.pane, q.computer, since); ok && usd > 0 {
			got = append(got, spent{q.trackID, session, usd})
		}
	}
	if len(got) == 0 {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if r = m.runs[cardID]; r == nil || r.ID != runID {
		return
	}
	for _, g := range got {
		tr := findTrack(r, g.trackID)
		if tr == nil || tr.Spend[g.session] >= g.usd {
			continue
		}
		if tr.Spend == nil {
			tr.Spend = map[string]float64{}
		}
		tr.Spend[g.session] = g.usd
	}
	total := 0.0
	for _, tr := range r.Tracks {
		tr.CostUSD = 0
		for _, v := range tr.Spend {
			tr.CostUSD += v
		}
		total += tr.CostUSD
	}
	if total == r.CostUSD {
		return
	}
	if !r.CostTracked {
		// Begun before this was measured: what it had spent by then is not
		// held against it.
		r.CostTracked = true
		r.CostBase = total
	}
	r.CostUSD = total
	r.UpdatedAt = m.nowISO()
	bumpETag(r)
	m.saveRunLocked(r)
	m.emitChanged(r.BoardID, r.CardID, "progress", r.ETag)
}

// escalateRun leaves the whole run to the user: every track stops where it
// is. It returns the panes whose agents are still at work; except is the
// track whose agent has just ended its turn.
func escalateRun(r *RunState, except string) (panes []string) {
	r.Status = "needs_you"
	for _, tr := range r.Tracks {
		if tr.State == "editing" && tr.ID != except && tr.PaneID != "" {
			panes = append(panes, tr.PaneID)
		}
		tr.State = "escalated"
	}
	return panes
}

func (m *Manager) interruptPanes(ctx context.Context, panes []string) {
	if m.runner == nil {
		return
	}
	for _, p := range panes {
		if err := m.runner.Interrupt(ctx, p); err != nil {
			log.Printf("[autopilot] interrupt %s failed: %v", p, err)
		}
	}
}

func (m *Manager) handleNoOp(ctx context.Context, cardID, trackID, paneID string) {
	m.measureCost(ctx, cardID)
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return
	}
	tr := findTrack(r, trackID)
	if tr == nil {
		m.mu.Unlock()
		return
	}
	tr.ConsecutiveNoOps++
	var nudge string
	var toInterrupt []string
	escalate := false
	title := r.CardTitle + " needs attention"
	if r.Status == "running" && r.CostLimitReached() {
		_, _, r.StatusReason = CheckStopReason(r, m.now())
		toInterrupt = escalateRun(r, tr.ID)
		title = r.CardTitle + " paused (needs you)"
		escalate = true
	} else if tr.ConsecutiveNoOps >= 3 {
		tr.State = "escalated"
		tr.Error = "Stopped 3 times without code changes"
		r.Status = "needs_you"
		r.StatusReason = tr.Label + " stopped 3 times without making code changes"
		escalate = true
	} else {
		tr.State = "editing"
		tr.TurnStartedAt = m.nowISO()
		nextIdea := ""
		if len(r.NextQueue) > 0 {
			nextIdea = r.NextQueue[0].Text
			r.NextQueue = r.NextQueue[1:]
		}
		ledger := RenderSharedLedger(r, readAttempts(m.runDir(r.BoardID, r.CardID), 40), tr.ID, m.now())
		if nextIdea != "" {
			nudge = fmt.Sprintf("No code changes detected on that turn. Keep going and try this queued idea: %s\n\n%s", nextIdea, ledger)
		} else {
			nudge = "No code changes detected on that turn. Keep going — edit the code directly with a concrete hypothesis and end your turn so Alma verifies it.\n\n" + ledger
		}
	}
	r.UpdatedAt = m.nowISO()
	bumpETag(r)
	m.saveRunLocked(r)
	bid, reason, etag := r.BoardID, r.StatusReason, r.ETag
	m.mu.Unlock()

	m.emitChanged(bid, cardID, "track", etag)
	m.interruptPanes(ctx, toInterrupt)
	if escalate && m.runner != nil {
		m.runner.Notify(ctx, bid, cardID, title, reason, true)
		return
	}
	if nudge != "" && paneID != "" && m.runner != nil {
		_ = m.runner.SendPrompt(ctx, paneID, nudge)
	}
}

// ── Control Actions (Pause / Resume / Stop / Queue / Diff / Land) ───

func (m *Manager) PauseRun(cardID string) (*RunState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runs[cardID]
	if r == nil {
		return nil, errors.New("no run for card " + cardID)
	}
	r.Status = "paused"
	r.StatusReason = "Paused by user"
	for _, tr := range r.Tracks {
		if tr.State == "editing" || tr.State == "queued" {
			tr.State = "paused"
		}
	}
	r.UpdatedAt = m.nowISO()
	bumpETag(r)
	m.saveRunLocked(r)
	m.emitChanged(r.BoardID, cardID, "track", r.ETag)
	return cloneRun(r), nil
}

func (m *Manager) ResumeRun(ctx context.Context, cardID string) (*RunState, error) {
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return nil, errors.New("no run for card " + cardID)
	}
	if r.CostLimitReached() {
		// Going on after the limit grants the same amount again.
		r.CostBase = r.CostUSD
	}
	r.Status = "running"
	r.StatusReason, r.LandedCheck = "", ""
	var toWake []struct{ pane, text string }
	ledger := RenderSharedLedger(r, readAttempts(m.runDir(r.BoardID, r.CardID), 40), "", m.now())
	for _, tr := range r.Tracks {
		if tr.State == "paused" || tr.State == "escalated" {
			tr.State = "editing"
			tr.Error = ""
			tr.ConsecutiveFails = 0
			tr.ConsecutiveNoOps = 0
			tr.TurnStartedAt = m.nowISO()
			if tr.PaneID != "" {
				toWake = append(toWake, struct{ pane, text string }{
					pane: tr.PaneID,
					text: "Resumed by user. Continue iterating from your current branch.\n\n" + ledger,
				})
			}
		}
	}
	r.UpdatedAt = m.nowISO()
	bumpETag(r)
	m.saveRunLocked(r)
	cp := cloneRun(r)
	bid, etag := r.BoardID, r.ETag
	m.mu.Unlock()

	m.emitChanged(bid, cardID, "track", etag)
	if m.runner != nil {
		for _, w := range toWake {
			_ = m.runner.SendPrompt(ctx, w.pane, w.text)
		}
	}
	return cp, nil
}

func (m *Manager) StopRun(ctx context.Context, cardID string, cleanWorktrees bool) (*RunState, error) {
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return nil, errors.New("no run for card " + cardID)
	}
	r.Status = "stopped"
	r.StatusReason = "Stopped by user (branches kept for review)"
	r.FinishedAt = m.nowISO()
	var panesToInterrupt []string
	var wtToClean []string
	repoRoot := r.RepoRoot
	for _, tr := range r.Tracks {
		if tr.PaneID != "" {
			panesToInterrupt = append(panesToInterrupt, tr.PaneID)
			delete(m.byPane, tr.PaneID)
		}
		if cleanWorktrees && tr.WorktreePath != "" && tr.WorktreePath != repoRoot {
			wtToClean = append(wtToClean, tr.WorktreePath)
		}
		tr.State = "stopped"
	}
	r.UpdatedAt = m.nowISO()
	bumpETag(r)
	m.saveRunLocked(r)
	cp := cloneRun(r)
	bid, etag := r.BoardID, r.ETag
	m.mu.Unlock()

	if m.runner != nil {
		for _, p := range panesToInterrupt {
			_ = m.runner.Interrupt(ctx, p)
		}
	}
	for _, wt := range wtToClean {
		_ = RemoveTrackWorktree(ctx, repoRoot, wt)
	}
	m.emitChanged(bid, cardID, "done", etag)
	return cp, nil
}

// AddQueueIdea appends a user or agent hypothesis to NextQueue (can be added mid-run from phone!).
func (m *Manager) AddQueueIdea(cardID, text, tag, source string) (*RunState, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("idea text is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runs[cardID]
	if r == nil {
		return nil, errors.New("no run for card " + cardID)
	}
	if source == "" {
		source = "user"
	}
	r.NextQueue = append(r.NextQueue, NextIdea{
		ID:      newRunID("idea"),
		Text:    clipRunText(text, 600),
		Tag:     clipRunText(tag, 40),
		AddedAt: m.nowISO(),
		Source:  source,
	})
	r.UpdatedAt = m.nowISO()
	bumpETag(r)
	m.saveRunLocked(r)
	m.emitChanged(r.BoardID, cardID, "track", r.ETag)
	return cloneRun(r), nil
}

// RemoveQueueIdea deletes an idea from NextQueue by id.
func (m *Manager) RemoveQueueIdea(cardID, ideaID string) (*RunState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runs[cardID]
	if r == nil {
		return nil, errors.New("no run for card " + cardID)
	}
	var kept []NextIdea
	for _, it := range r.NextQueue {
		if it.ID != ideaID {
			kept = append(kept, it)
		}
	}
	r.NextQueue = kept
	r.UpdatedAt = m.nowISO()
	bumpETag(r)
	m.saveRunLocked(r)
	m.emitChanged(r.BoardID, cardID, "track", r.ETag)
	return cloneRun(r), nil
}

// AttemptDetail returns one attempt record along with its real git diff and full log excerpt.
type AttemptDetail struct {
	Attempt AttemptRecord `json:"attempt"`
	Diff    string        `json:"diff"`
	Log     string        `json:"log"`
}

func (m *Manager) GetAttemptDetail(ctx context.Context, cardID, attemptID string) (*AttemptDetail, error) {
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return nil, errors.New("no run for card " + cardID)
	}
	dir := m.runDir(r.BoardID, r.CardID)
	repoRoot := r.RepoRoot
	trackWT := map[string]string{}
	for _, tr := range r.Tracks {
		trackWT[tr.ID] = tr.WorktreePath
	}
	m.mu.Unlock()

	atts := readAttempts(dir, 0)
	var found *AttemptRecord
	for i := range atts {
		if atts[i].ID == attemptID || strconv.Itoa(atts[i].Seq) == attemptID {
			found = &atts[i]
			break
		}
	}
	if found == nil {
		return nil, errors.New("attempt not found: " + attemptID)
	}
	gitDir := trackWT[found.TrackID]
	if gitDir == "" {
		gitDir = repoRoot
	}
	ref := found.ArchiveRef
	if ref == "" {
		ref = found.Commit
	}
	diff := ""
	if ref != "" && gitDir != "" {
		diff, _ = AttemptDiff(ctx, gitDir, found.ParentCommit, ref, MaxDiffBytes)
	}
	logText := found.LogTail
	if found.LogPath != "" {
		if raw, err := os.ReadFile(found.LogPath); err == nil {
			if len(raw) > 128*1024 {
				logText = string(raw[len(raw)-128*1024:])
			} else {
				logText = string(raw)
			}
		}
	}
	return &AttemptDetail{Attempt: *found, Diff: diff, Log: logText}, nil
}

// LandRun merges, cherry-picks, or opens a PR for the winning track branch and optionally cleans other worktrees.
func (m *Manager) LandRun(ctx context.Context, cardID, trackID, strategy string, cleanOthers bool) (map[string]any, error) {
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return nil, errors.New("no run for card " + cardID)
	}
	if trackID == "" {
		trackID = r.BestTrackID
	}
	tr := findTrack(r, trackID)
	if tr == nil && len(r.Tracks) > 0 {
		tr = r.Tracks[0]
	}
	if tr == nil || tr.Branch == "" {
		m.mu.Unlock()
		return nil, errors.New("selected track has no branch to land")
	}
	repoRoot, branch, baseCommit := r.RepoRoot, tr.Branch, r.BaselineCommit
	var others []string
	if cleanOthers {
		for _, x := range r.Tracks {
			if x.ID != tr.ID && x.WorktreePath != "" && x.WorktreePath != repoRoot {
				others = append(others, x.WorktreePath)
			}
		}
	}
	m.mu.Unlock()

	res, err := LandBranch(ctx, repoRoot, branch, baseCommit, strategy)
	if err != nil {
		return nil, err
	}
	for _, wt := range others {
		_ = RemoveTrackWorktree(ctx, repoRoot, wt)
	}
	isPR := strings.EqualFold(strategy, "pr")
	recheck := !isPR && !landedAsVerified(ctx, repoRoot, branch)

	m.mu.Lock()
	if r2 := m.runs[cardID]; r2 != nil {
		recheck = recheck && strings.TrimSpace(r2.Verify.Command) != ""
		if isPR {
			r2.LandedPR = res
		} else {
			r2.LandedCommit, r2.LandedCheck = res, ""
		}
		if recheck {
			r2.LandedCheck, r2.StatusReason = landedRunning, "Verifying what was landed"
		}
		r2.Status = "completed"
		if r2.FinishedAt == "" {
			r2.FinishedAt = m.nowISO()
		}
		r2.UpdatedAt = m.nowISO()
		bumpETag(r2)
		m.saveRunLocked(r2)
		m.emitChanged(r2.BoardID, cardID, "done", r2.ETag)
	}
	m.mu.Unlock()
	if recheck {
		m.checkLanded(cardID, res)
	}

	return map[string]any{"ok": true, "branch": branch, "strategy": strategy, "result": res}, nil
}

// DeleteCardRun cleans up stored runs & archived git refs when a card is deleted.
func (m *Manager) DeleteCardRun(cardID string) {
	m.mu.Lock()
	r := m.runs[cardID]
	if r == nil {
		m.mu.Unlock()
		return
	}
	for _, tr := range r.Tracks {
		if tr.PaneID != "" {
			delete(m.byPane, tr.PaneID)
		}
	}
	dir := m.runDir(r.BoardID, r.CardID)
	repoRoot := r.RepoRoot
	delete(m.runs, cardID)
	m.mu.Unlock()

	if dir != "" {
		_ = os.RemoveAll(dir)
	}
	if repoRoot != "" {
		_ = PruneAttemptRefs(context.Background(), repoRoot, cardID)
	}
}

// ── Watchdog Tick (Busy Timeout #780 + Wall Budget + Tool Progress #252) ──

// WatchdogTick is invoked on board.Service's 10s sweep ticker.
func (m *Manager) WatchdogTick(ctx context.Context) {
	if Disabled() {
		return
	}
	now := m.now()
	var toInterrupt []struct{ cardID, trackID, paneID string }
	type ended struct {
		bid, cid, title, reason, summary, etag string
		escalate                               bool
		panes                                  []string
	}
	var toFinish []ended
	var toMeasure []string

	m.mu.Lock()
	for _, r := range m.runs {
		if r.Status != "running" {
			continue
		}
		if stop, escalate, reason := CheckStopReason(r, now); stop {
			var panes []string
			if escalate {
				panes = escalateRun(r, "")
			} else {
				r.Status = "completed"
				r.FinishedAt = m.nowISO()
				for _, tr := range r.Tracks {
					tr.State = "done"
				}
			}
			r.StatusReason = reason
			r.UpdatedAt = m.nowISO()
			bumpETag(r)
			m.saveRunLocked(r)
			toFinish = append(toFinish, ended{
				r.BoardID, r.CardID, r.CardTitle, reason, m.morningDigestLine(r), r.ETag, escalate, panes,
			})
			continue
		}
		if now.Sub(m.measuredAt[r.CardID]) >= costEvery {
			m.measuredAt[r.CardID] = now
			toMeasure = append(toMeasure, r.CardID)
		}

		timeout := r.Policy.EffectiveAttemptTimeout()
		progChanged := false
		for _, tr := range r.Tracks {
			if tr.State != "editing" || tr.PaneID == "" {
				continue
			}
			if m.runner != nil {
				// Refresh live tool progress (#252).
				if prog := m.runner.PaneProgress(tr.PaneID); prog != nil {
					if tr.Progress == nil || tr.Progress.Tool != prog.Tool || tr.Progress.Step != prog.Step || tr.Progress.Target != prog.Target {
						prog.UpdatedAt = m.nowISO()
						tr.Progress = prog
						progChanged = true
					}
				}
				// Check per-attempt busy timeout (#780).
				if st, live := m.runner.PaneStatus(tr.PaneID); live && st == "working" && tr.TurnStartedAt != "" {
					if ts, err := time.Parse(time.RFC3339, tr.TurnStartedAt); err == nil && now.Sub(ts) >= timeout {
						tr.TurnStartedAt = m.nowISO() // reset so we don't spam Esc
						toInterrupt = append(toInterrupt, struct{ cardID, trackID, paneID string }{r.CardID, tr.ID, tr.PaneID})
					}
				}
			}
		}
		if progChanged {
			bumpETag(r)
			m.emitChanged(r.BoardID, r.CardID, "progress", r.ETag)
		}
	}
	m.mu.Unlock()

	for _, it := range toInterrupt {
		if m.runner != nil {
			log.Printf("[autopilot] busy timeout on %s/%s (%s): sending interrupt", it.cardID, it.trackID, it.paneID)
			_ = m.runner.Interrupt(ctx, it.paneID)
		}
	}
	// What the agents spend while they work: the next tick stops a run that
	// has reached its limit.
	if _, ok := m.runner.(costRunner); ok {
		for _, id := range toMeasure {
			m.goAsync(func() { m.measureCost(context.WithoutCancel(ctx), id) })
		}
	}
	for _, fin := range toFinish {
		if fin.escalate {
			m.emitChanged(fin.bid, fin.cid, "needs_you", fin.etag)
			m.interruptPanes(ctx, fin.panes)
			if m.runner != nil {
				m.runner.Notify(ctx, fin.bid, fin.cid, fin.title+" paused (needs you)", fin.reason+" · "+fin.summary, true)
			}
			continue
		}
		m.emitChanged(fin.bid, fin.cid, "done", fin.etag)
		if m.runner != nil {
			m.runner.OnRunFinished(fin.bid, fin.cid, "completed", fin.summary)
			m.runner.Notify(ctx, fin.bid, fin.cid, fin.title+" finished", fin.reason+" · "+fin.summary, false)
		}
	}
}

func (m *Manager) morningDigestLine(r *RunState) string {
	s := fmt.Sprintf("%d attempts, %d kept (%d undone)", r.TotalAttempts, r.KeptCount, r.UndoneCount)
	if r.Verify.Metric != nil && r.BaselineMetric != nil && r.BestMetric != nil {
		u := r.Verify.Metric.Unit
		s += fmt.Sprintf(" · %s %s → %s", r.Verify.Metric.Name, FormatMetric(*r.BaselineMetric, u), FormatMetric(*r.BestMetric, u))
	}
	if r.CostUSD > 0 {
		s += fmt.Sprintf(" · $%.2f", r.CostUSD)
	}
	return s
}

func (m *Manager) emitChanged(boardID, cardID, kind, etag string) {
	if m.runner != nil {
		m.runner.OnRunChanged(boardID, cardID, kind, etag)
	}
}

// ── Persistence Helpers ─────────────────────────────────────────────

func (m *Manager) saveRunLocked(r *RunState) {
	dir := m.runDir(r.BoardID, r.CardID)
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return
	}
	file := filepath.Join(dir, "run.json")
	tmp := file + ".tmp"
	if os.WriteFile(tmp, data, 0o644) == nil {
		_ = os.Rename(tmp, file)
	}
}

func (m *Manager) loadAll() {
	entries, err := os.ReadDir(m.baseDir)
	if err != nil {
		return
	}
	for _, bEnt := range entries {
		if !bEnt.IsDir() || strings.HasPrefix(bEnt.Name(), ".") {
			continue
		}
		runsDir := filepath.Join(m.baseDir, bEnt.Name(), "runs")
		cEnts, err := os.ReadDir(runsDir)
		if err != nil {
			continue
		}
		for _, cEnt := range cEnts {
			if !cEnt.IsDir() {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(runsDir, cEnt.Name(), "run.json"))
			if err != nil {
				continue
			}
			var r RunState
			if json.Unmarshal(raw, &r) != nil || r.CardID == "" {
				continue
			}
			if r.LandedCheck == landedRunning { // its check went with the last process
				r.LandedCheck, r.StatusReason = "", ""
			}
			m.runs[r.CardID] = &r
			if putBackProven(&r) {
				m.saveRunLocked(&r)
			}
			if r.Status == "running" {
				for _, tr := range r.Tracks {
					if tr.PaneID != "" {
						m.byPane[tr.PaneID] = paneRef{cardID: r.CardID, trackID: tr.ID}
					}
				}
			}
		}
	}
}

func appendAttempt(runDir string, att AttemptRecord) {
	if runDir == "" {
		return
	}
	_ = os.MkdirAll(runDir, 0o755)
	line, err := json.Marshal(att)
	if err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(runDir, "attempts.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}

func readAttempts(runDir string, limit int) []AttemptRecord {
	if runDir == "" {
		return []AttemptRecord{}
	}
	f, err := os.Open(filepath.Join(runDir, "attempts.jsonl"))
	if err != nil {
		return []AttemptRecord{}
	}
	defer f.Close()
	var out []AttemptRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for sc.Scan() {
		var a AttemptRecord
		if json.Unmarshal(sc.Bytes(), &a) == nil && a.ID != "" {
			out = append(out, a)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	if out == nil {
		out = []AttemptRecord{}
	}
	return out
}

func findTrack(r *RunState, trackID string) *TrackState {
	for _, tr := range r.Tracks {
		if tr.ID == trackID {
			return tr
		}
	}
	return nil
}

func cloneRun(r *RunState) *RunState {
	b, _ := json.Marshal(r)
	var cp RunState
	_ = json.Unmarshal(b, &cp)
	return &cp
}

func shortOID(oid string) string {
	if len(oid) > 7 {
		return oid[:7]
	}
	return oid
}

func extractFirstLine(s string, maxChars int) string {
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(l)
		if t != "" {
			return clipRunText(t, maxChars)
		}
	}
	return ""
}

func mathAbsRel(a, b float64) float64 {
	denom := b
	if denom < 0 {
		denom = -denom
	}
	if denom < 1e-9 {
		denom = 1
	}
	diff := a - b
	if diff < 0 {
		diff = -diff
	}
	return diff / denom
}
