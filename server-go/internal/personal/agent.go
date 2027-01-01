package personal

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	maxRuns      = 500
	grantTTL     = 30 * time.Minute
	approvalTTL  = 24 * time.Hour
	idlePoll     = 1500 * time.Millisecond
	idleMax      = 5 * time.Minute
	maxApprovals = 300
	// maxPastMain is MAX_PAST_MAIN: how many past main conversations are
	// remembered.
	maxPastMain = 50
)

// Error is PersonalError: an HTTP status and a message.
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func perr(status int, msg string) error { return &Error{status, msg} }

// state is the State of personalAgent.ts, as state.json holds it. Runs,
// approvals, grants and queued notices stay JSON objects so a field this
// port does not read survives a save.
type state struct {
	settings     any // the stored Partial<PersonalSettings>, or nil
	runs         []*jsonx.Object
	approvals    []*jsonx.Object
	spend        *jsonx.Object
	routes       *jsonx.Object
	grants       []*jsonx.Object
	queue        []*jsonx.Object
	checkInJobID string
	// pastMain is State.pastMain: the conversations that were the main
	// one before, oldest first ({threadId, until}).
	pastMain []*jsonx.Object
}

// Agent is PersonalAgent: the one owner of state.json.
type Agent struct {
	mu    sync.Mutex
	file  string
	st    state
	host  Host
	now   func() time.Time
	sleep func(time.Duration)

	notificationInfo *jsonx.Object
	turns            turnState
	// snapSeq numbers the snapshots: pushes go out on their own goroutines,
	// so Node keeps only the newest.
	snapSeq int64
	// OnRunFinished is invoked asynchronously (outside a.mu) whenever a
	// background run transitions to a terminal status (used by bots.Orchestrator
	// to cascade Goal Blackboard task DAGs).
	OnRunFinished func(ctx context.Context, run *jsonx.Object)
}

// New loads <dir>/state.json.
func New(dir string, host Host) *Agent {
	a := &Agent{file: filepath.Join(dir, "state.json"), host: host, now: time.Now, sleep: time.Sleep}
	a.notificationInfo = jsonx.NewObject()
	a.notificationInfo.Set("status", "off")
	a.notificationInfo.Set("apps", []any{})
	a.st = emptyState()
	a.turns = newTurnState()
	a.load()
	return a
}

func emptyState() state {
	return state{spend: jsonx.NewObject(), routes: jsonx.NewObject()}
}

func objects(v any) []*jsonx.Object {
	arr, _ := v.([]any)
	out := make([]*jsonx.Object, 0, len(arr))
	for _, x := range arr {
		if o, ok := jsonx.AsObject(x); ok {
			out = append(out, o)
		}
	}
	return out
}

func (a *Agent) load() {
	b, err := os.ReadFile(a.file)
	if err != nil {
		return
	}
	v, err := jsonx.Parse(b)
	raw, ok := jsonx.AsObject(v)
	if err != nil || !ok {
		return
	}
	st := emptyState()
	if s := raw.Val("settings"); jsonx.IsJSObject(s) {
		st.settings = s
	}
	st.runs = objects(raw.Val("runs"))
	st.approvals = objects(raw.Val("approvals"))
	if o, ok := jsonx.AsObject(raw.Val("spend")); ok {
		st.spend = o
	}
	if o, ok := jsonx.AsObject(raw.Val("routes")); ok {
		st.routes = o
	}
	st.grants = objects(raw.Val("grants"))
	for _, n := range objects(raw.Val("queue")) {
		if m, ok := jsonx.AsObject(n.Val("meta")); ok && m.Val("type") == "progress" {
			continue // progress cards are gone
		}
		st.queue = append(st.queue, n)
	}
	st.checkInJobID, _ = raw.Val("checkInJobId").(string)
	for _, p := range objects(raw.Val("pastMain")) {
		id, _ := p.Val("threadId").(string)
		if _, ok := p.Val("until").(string); ok && id != "" {
			st.pastMain = append(st.pastMain, p)
		}
	}
	a.st = st
}

func list(xs []*jsonx.Object) []any {
	out := make([]any, len(xs))
	for i, x := range xs {
		out[i] = x
	}
	return out
}

func (a *Agent) save() {
	o := jsonx.NewObject()
	if a.st.settings != nil {
		o.Set("settings", a.st.settings)
	}
	o.Set("runs", list(a.st.runs))
	o.Set("approvals", list(a.st.approvals))
	o.Set("spend", a.st.spend)
	o.Set("routes", a.st.routes)
	o.Set("grants", list(a.st.grants))
	o.Set("queue", list(a.st.queue))
	if a.st.checkInJobID != "" {
		o.Set("checkInJobId", a.st.checkInJobID)
	}
	if a.st.pastMain != nil {
		o.Set("pastMain", list(a.st.pastMain))
	}
	if err := os.MkdirAll(filepath.Dir(a.file), 0o755); err == nil {
		tmp := a.file + ".tmp"
		if err = os.WriteFile(tmp, jsonx.Marshal(o), 0o644); err == nil {
			err = os.Rename(tmp, a.file)
		}
		if err == nil {
			// Node's synchronous reads (the turn-start texts among them)
			// follow every saved change.
			a.changedLocked()
			return
		}
		log.Printf("[Personal] Failed to save state: %v", err)
	} else {
		log.Printf("[Personal] Failed to save state: %v", err)
	}
}

func (a *Agent) iso() string { return a.now().UTC().Format("2006-01-02T15:04:05.000Z") }

// changed is changed(): clients refetch, and Node's copy of the settings
// (its synchronous reads) is replaced.
func (a *Agent) changed() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.changedLocked()
}

func (a *Agent) changedLocked() {
	if a.host != nil {
		a.host.StateChanged(a.snapshotLocked())
	}
}

// snapshotLocked is what Node reads synchronously between round trips.
func (a *Agent) snapshotLocked() *jsonx.Object {
	s := a.settingsLocked()
	o := jsonx.NewObject()
	o.Set("settings", s.JS())
	o.Set("overBudget", OverBudget(a.spentTodayLocked(), s.DailyBudgetUsd))
	o.Set("budgetText", budgetText(s.DailyBudgetUsd))
	// The turn texts contextFor answers with: Node reads them synchronously
	// at turn start, where a round trip would let a superseded turn end
	// before its replacement is registered (a bare thread_generating false).
	var pending []PendingLine
	for _, ap := range a.pendingLocked() {
		pending = append(pending, PendingLine{ID: sv(ap, "id"), Action: sv(ap, "action"), RunTitle: a.runTitleLocked(sv(ap, "runId"))})
	}
	c := jsonx.NewObject()
	c.Set("main", mainContextText(s, pending, true))
	c.Set("mainNoHerdr", mainContextText(s, pending, false))
	c.Set("background", BackgroundRulesText(s))
	o.Set("context", c)
	a.snapSeq++
	o.Set("seq", a.snapSeq)
	return o
}

// Snapshot is snapshotLocked for Node's start op.
func (a *Agent) Snapshot() *jsonx.Object {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.snapshotLocked()
}

func (a *Agent) need() (Host, error) {
	if a.host == nil {
		return nil, perr(503, "Personal agent is not ready")
	}
	return a.host, nil
}

func (a *Agent) settingsLocked() Settings { return NormalizeSettings(a.st.settings) }

// Settings is settings().
func (a *Agent) Settings() Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.settingsLocked()
}

func (a *Agent) mainThreadIDLocked(ctx context.Context) string {
	id := a.settingsLocked().ThreadID
	if id != "" && a.host != nil && a.host.ThreadExists(ctx, id) {
		return id
	}
	return ""
}

// MainThreadID is mainThreadId(): "" for null.
func (a *Agent) MainThreadID(ctx context.Context) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mainThreadIDLocked(ctx)
}

// CheckInJobID is the check-in routine's cron job ("" none).
func (a *Agent) CheckInJobID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.st.checkInJobID
}

// CronAttached: attachCron ran (the check-in routine follows the settings).
func (a *Agent) CronAttached() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.turns.cronAttached
}

// OwnsNotification is ownsNotification(): a background run's reply reaches
// the phone as its report in the main conversation, not as its own push.
func (a *Agent) OwnsNotification(ctx context.Context, threadID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.host == nil {
		return false
	}
	s := a.settingsLocked()
	return s.ThreadID != "" && s.ReportResults && threadID != s.ThreadID && a.isBackgroundThreadLocked(ctx, threadID) && a.mainThreadIDLocked(ctx) != ""
}

// ReportsTurn: the turn's result reaches the user as a report in the main
// conversation, so its own end is not told a second time. What the user
// writes in a run's thread, and a resume after the run is over, are answered
// there and get no report.
func (a *Agent) ReportsTurn(ctx context.Context, threadID, source string) bool {
	if !a.OwnsNotification(ctx, threadID) {
		return false
	}
	if IsBackgroundSource(source) {
		return true
	}
	if source != "background-resume" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.runOpenLocked(threadID)
}

func (a *Agent) runOpenLocked(threadID string) bool {
	run := a.runForThreadLocked(threadID)
	return run != nil && (run.Val("status") == "running" || run.Val("status") == "waiting")
}

// settingsChanged is syncCheckIn after a settings write (no lock held).
func (a *Agent) settingsChanged() {
	a.SyncCheckIn(context.Background())
}

// SetMainThread is setMainThread.
func (a *Agent) SetMainThread(ctx context.Context, threadID string) error {
	a.mu.Lock()
	host, err := a.need()
	if err != nil {
		a.mu.Unlock()
		return err
	}
	if !host.ThreadExists(ctx, threadID) {
		a.mu.Unlock()
		return perr(404, "Thread not found")
	}
	s := a.settingsLocked()
	if prev := s.ThreadID; prev != threadID {
		// The one it replaces stays reachable (Settings → Personal agent
		// → Past conversations).
		past := make([]*jsonx.Object, 0, len(a.st.pastMain)+1)
		for _, p := range a.st.pastMain {
			if id := sv(p, "threadId"); id != threadID && id != prev {
				past = append(past, p)
			}
		}
		if prev != "" {
			p := jsonx.NewObject()
			p.Set("threadId", prev)
			p.Set("until", a.iso())
			past = append(past, p)
		}
		if len(past) > maxPastMain {
			past = past[len(past)-maxPastMain:]
		}
		a.st.pastMain = past
	}
	s.ThreadID = threadID
	a.st.settings = s.JS()
	a.save()
	a.mu.Unlock()
	a.settingsChanged()
	a.changed()
	return nil
}

// PastMainThreads is pastMainThreads(): the conversations that were the
// main one before, newest first, each {threadId, until, title}; deleted
// ones are left out.
func (a *Agent) PastMainThreads(ctx context.Context) ([]any, error) {
	a.mu.Lock()
	main := a.settingsLocked().ThreadID
	past := append([]*jsonx.Object(nil), a.st.pastMain...)
	host, err := a.need()
	a.mu.Unlock()
	out := []any{}
	if len(past) == 0 {
		return out, nil // G23: the idle agent (no host) has none to look up
	}
	if err != nil {
		return nil, err
	}
	for i := len(past) - 1; i >= 0; i-- {
		id := sv(past[i], "threadId")
		if id == main {
			continue
		}
		meta := host.ThreadMetadata(ctx, id)
		if meta == nil {
			continue
		}
		title, _ := meta.Val("title").(string)
		o := jsonx.NewObject()
		o.Set("threadId", id)
		o.Set("until", sv(past[i], "until"))
		o.Set("title", title)
		out = append(out, o)
	}
	return out, nil
}

// UpdateSettings is updateSettings: a patch over the current settings,
// the main thread kept, permissions and routing merged one level deep.
func (a *Agent) UpdateSettings(patch *jsonx.Object) Settings {
	a.mu.Lock()
	cur := a.settingsLocked().JS()
	merged := cur.Clone()
	for _, k := range patch.Keys() {
		merged.Set(k, patch.Val(k))
	}
	merged.Set("threadId", cur.Val("threadId"))
	for _, k := range []string{"permissions", "routing"} {
		m := cur.Val(k).(*jsonx.Object).Clone()
		if p, ok := jsonx.AsObject(patch.Val(k)); ok {
			for _, kk := range p.Keys() {
				m.Set(kk, p.Val(kk))
			}
		}
		merged.Set(k, m)
	}
	next := NormalizeSettings(merged)
	a.st.settings = next.JS()
	a.save()
	a.mu.Unlock()
	a.settingsChanged()
	a.changed()
	return next
}

func (a *Agent) spentTodayLocked() float64 {
	f, _ := a.st.spend.Val(LocalDay(a.now())).(float64)
	return f
}

// Overview is overview().
func (a *Agent) Overview(ctx context.Context) *jsonx.Object {
	a.mu.Lock()
	a.expireLocked()
	s := a.settingsLocked()
	rawMain := s.ThreadID
	spent := a.spentTodayLocked()
	notif := a.notificationInfo
	host := a.host
	approvalRunIDs := map[string]bool{}
	var aps []*jsonx.Object
	for _, ap := range a.st.approvals {
		if ap.Val("status") == "pending" {
			cp := ap.Clone()
			aps = append(aps, cp)
			if rid := str(cp, "runId"); rid != "" {
				approvalRunIDs[rid] = true
			}
		}
	}
	var activeRuns []*jsonx.Object
	for _, r := range a.st.runs {
		if r.Val("status") == "running" || approvalRunIDs[str(r, "id")] {
			activeRuns = append(activeRuns, r.Clone())
		}
	}
	a.mu.Unlock()

	exists := memoThreadExists(ctx, host)
	apsOut := filterPendingApprovals(activeRuns, aps, rawMain, exists)
	runningRuns := selectLiveRuns(activeRuns, rawMain, exists, 0, func(r *jsonx.Object) bool {
		return str(r, "status") == "running"
	})

	o := jsonx.NewObject()
	if rawMain != "" && exists != nil && exists(rawMain) {
		o.Set("threadId", rawMain)
	} else {
		o.Set("threadId", nil)
	}
	o.Set("settings", s.JS())
	today := jsonx.NewObject()
	today.Set("spentUsd", Round(spent))
	if s.DailyBudgetUsd == nil {
		today.Set("budgetUsd", nil)
	} else {
		today.Set("budgetUsd", *s.DailyBudgetUsd)
	}
	today.Set("over", OverBudget(spent, s.DailyBudgetUsd))
	o.Set("today", today)
	o.Set("running", len(runningRuns))
	o.Set("pendingApprovals", len(apsOut))
	o.Set("notifications", notif)
	return o
}

// SetNotificationInfo is setNotificationInfo.
func (a *Agent) SetNotificationInfo(info *jsonx.Object) {
	a.mu.Lock()
	a.notificationInfo = info
	a.mu.Unlock()
	a.changed()
}

// ListRuns is listRuns: the newest limit runs (of kind), newest first.
func (a *Agent) ListRuns(limit float64, kind string) []any {
	a.mu.Lock()
	defer a.mu.Unlock()
	var rs []*jsonx.Object
	for _, r := range a.st.runs {
		if kind == "" || r.Val("kind") == kind {
			rs = append(rs, r)
		}
	}
	n := limit
	if n > maxRuns {
		n = maxRuns
	}
	if n < 1 || n != n {
		n = 1
	}
	k := int(n)
	if k < len(rs) {
		rs = rs[len(rs)-k:]
	}
	out := make([]any, len(rs))
	for i, r := range rs {
		out[len(rs)-1-i] = r.Clone()
	}
	return out
}

// RunsView returns the newest limit runs (of kind) and pending approvals for
// HTTP reads, dropping entries whose non-main thread no longer exists without
// mutating state.json. Pending approvals are resolved across all run kinds
// before applying kind filtering, and scanning stops once limit live runs are
// collected.
func (a *Agent) RunsView(ctx context.Context, limit float64, kind string) ([]any, []any) {
	a.mu.Lock()
	a.expireLocked()
	approvalRunIDs := map[string]bool{}
	var aps []*jsonx.Object
	for _, ap := range a.st.approvals {
		if ap.Val("status") == "pending" {
			cp := ap.Clone()
			aps = append(aps, cp)
			if rid := str(cp, "runId"); rid != "" {
				approvalRunIDs[rid] = true
			}
		}
	}
	runs := make([]*jsonx.Object, 0, len(a.st.runs))
	for _, r := range a.st.runs {
		if kind == "" || str(r, "kind") == kind || approvalRunIDs[str(r, "id")] {
			runs = append(runs, r.Clone())
		}
	}
	mainID := a.settingsLocked().ThreadID
	host := a.host
	a.mu.Unlock()

	n := limit
	if n > maxRuns {
		n = maxRuns
	}
	if n < 1 || n != n {
		n = 1
	}
	k := int(n)
	exists := memoThreadExists(ctx, host)
	apsOut := filterPendingApprovals(runs, aps, mainID, exists)
	runsOut := selectLiveRuns(runs, mainID, exists, k, func(r *jsonx.Object) bool {
		return kind == "" || str(r, "kind") == kind
	})
	return rowsJSON(runsOut), rowsJSON(apsOut)
}

func (a *Agent) getRunLocked(id string) *jsonx.Object {
	for _, r := range a.st.runs {
		rid, _ := r.Val("id").(string)
		if rid == id || strings.HasPrefix(rid, id) {
			return r
		}
	}
	return nil
}

// GetRun is getRun: by id or id prefix; nil when there is none.
func (a *Agent) GetRun(id string) *jsonx.Object {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r := a.getRunLocked(id); r != nil {
		return r.Clone()
	}
	return nil
}

func (a *Agent) expireLocked() {
	now := a.now()
	changed := false
	for _, ap := range a.st.approvals {
		if ap.Val("status") != "pending" {
			continue
		}
		created, _ := ap.Val("createdAt").(string)
		t, err := parseISO(created)
		// Date.parse of garbage is NaN, and NaN > TTL is false: it stays pending.
		if err == nil && now.Sub(t) > approvalTTL {
			ap.Set("status", "expired")
			changed = true
		}
	}
	if len(a.st.approvals) > maxApprovals {
		a.st.approvals = a.st.approvals[len(a.st.approvals)-maxApprovals:]
		changed = true
	}
	if changed {
		a.save()
	}
}

func parseISO(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.000Z07:00", "2006-01-02T15:04:05Z07:00", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("bad date")
}

func (a *Agent) pendingLocked() []*jsonx.Object {
	a.expireLocked()
	var out []*jsonx.Object
	for _, ap := range a.st.approvals {
		if ap.Val("status") == "pending" {
			out = append(out, ap)
		}
	}
	return out
}

// PendingApprovals is pendingApprovals().
func (a *Agent) PendingApprovals() []any {
	a.mu.Lock()
	defer a.mu.Unlock()
	ps := a.pendingLocked()
	out := make([]any, len(ps))
	for i, p := range ps {
		out[i] = p.Clone()
	}
	return out
}

// PendingApprovalsView returns pending approvals for HTTP reads, excluding
// those tied to deleted non-main threads without mutating state.json.
func (a *Agent) PendingApprovalsView(ctx context.Context) []any {
	a.mu.Lock()
	a.expireLocked()
	approvalRunIDs := map[string]bool{}
	var aps []*jsonx.Object
	for _, ap := range a.st.approvals {
		if ap.Val("status") == "pending" {
			cp := ap.Clone()
			aps = append(aps, cp)
			if rid := str(cp, "runId"); rid != "" {
				approvalRunIDs[rid] = true
			}
		}
	}
	var refRuns []*jsonx.Object
	if len(approvalRunIDs) > 0 {
		for _, r := range a.st.runs {
			if approvalRunIDs[str(r, "id")] {
				refRuns = append(refRuns, r.Clone())
			}
		}
	}
	mainID := a.settingsLocked().ThreadID
	host := a.host
	a.mu.Unlock()
	return rowsJSON(filterPendingApprovals(refRuns, aps, mainID, memoThreadExists(ctx, host)))
}

func (a *Agent) runForThreadLocked(threadID string) *jsonx.Object {
	for i := len(a.st.runs) - 1; i >= 0; i-- {
		if a.st.runs[i].Val("threadId") == threadID {
			return a.st.runs[i]
		}
	}
	return nil
}

func setOpt(o *jsonx.Object, k string, v any) {
	if v == nil {
		return
	}
	o.Set(k, v)
}

// setOrDelete is `run.k = v` where v may be undefined (JSON.stringify drops it).
func setOrDelete(o *jsonx.Object, k string, v *string) {
	if v == nil {
		o.Delete(k)
		return
	}
	o.Set(k, *v)
}

// DecideApproval is decideApproval. An approval starts the held step as a
// new turn once the thread is idle; the reply waits for that, as Node's did.
func (a *Agent) DecideApproval(ctx context.Context, id string, approve bool) (*jsonx.Object, error) {
	a.mu.Lock()
	host, err := a.need()
	if err != nil {
		a.mu.Unlock()
		return nil, err
	}
	a.expireLocked()
	var ap *jsonx.Object
	for _, x := range a.st.approvals {
		xid, _ := x.Val("id").(string)
		if xid == id || strings.HasPrefix(xid, id) {
			ap = x
			break
		}
	}
	if ap == nil {
		a.mu.Unlock()
		return nil, perr(404, "No such request")
	}
	if st := jsonx.ToString(ap.Val("status")); st != "pending" {
		a.mu.Unlock()
		return nil, perr(409, "Already "+st)
	}
	if approve {
		ap.Set("status", "approved")
	} else {
		ap.Set("status", "denied")
	}
	ap.Set("decidedAt", a.iso())
	threadID := jsonx.ToString(ap.Val("threadId"))
	var run *jsonx.Object
	if rid, ok := ap.Val("runId").(string); ok && rid != "" {
		run = a.getRunLocked(rid)
	} else if !jsonx.Truthy(ap.Val("runId")) {
		run = a.runForThreadLocked(threadID)
	}
	if msg, ok := ap.Val("messageId").(string); ok && msg != "" {
		m := jsonx.NewObject()
		m.Set("type", "approval")
		m.Set("approvalId", ap.Val("id"))
		if run != nil {
			setOpt(m, "runId", run.Val("id"))
		}
		m.Set("threadId", ap.Val("threadId"))
		m.Set("category", ap.Val("category"))
		m.Set("status", ap.Val("status"))
		if run != nil {
			setOpt(m, "title", run.Val("title"))
		}
		m.Set("action", ap.Val("action"))
		host.UpdateNoticeMeta(ctx, msg, m)
	}
	category := jsonx.ToString(ap.Val("category"))
	action := jsonx.ToString(ap.Val("action"))
	if !approve {
		if run != nil && run.Val("status") == "waiting" {
			still := false
			for _, p := range a.pendingLocked() {
				if p.Val("runId") == run.Val("id") {
					still = true
				}
			}
			if !still {
				s := "Declined: " + Clip(action, 160)
				a.finishRunLocked(ctx, run, "done", &s, nil, false)
			}
		}
		a.save()
		out := ap.Clone()
		a.mu.Unlock()
		a.changed()
		return out, nil
	}
	g := jsonx.NewObject()
	g.Set("threadId", ap.Val("threadId"))
	g.Set("category", ap.Val("category"))
	g.Set("expiresAt", float64(a.now().Add(grantTTL).UnixMilli()))
	a.st.grants = append(a.st.grants, g)
	source := "dispatch"
	if run != nil {
		run.Set("status", "running")
		run.Set("resumed", true)
		a.updateProgressLocked(run, true)
		if s, ok := run.Val("source").(string); ok {
			source = s
		} else if v := run.Val("source"); v != nil {
			source = jsonx.ToString(v)
		}
	}
	a.save()
	out := ap.Clone()
	apID := jsonx.ToString(ap.Val("id"))
	a.mu.Unlock()

	model := host.ThreadModel(ctx, threadID)
	if model == "" {
		model = host.DefaultModel(ctx)
	}
	if model != "" {
		text := "[The user approved request " + apID + "] You may now " + labelOf(category) + ": " + action + "\nDo exactly that, then finish with your conclusion."
		a.whenIdle(ctx, threadID, idleMax)
		meta := jsonx.NewObject()
		meta.Set("personalApprovalId", apID)
		if err := host.StartTurn(ctx, threadID, model, text, source, meta, ""); err != nil {
			return nil, err
		}
	}
	a.changed()
	return out, nil
}

func labelOf(category string) string {
	if l, ok := CategoryLabels[category]; ok {
		return l
	}
	return "undefined"
}

// whenIdle waits, without the lock, until the thread stops generating.
func (a *Agent) whenIdle(ctx context.Context, threadID string, max time.Duration) {
	until := a.now().Add(max)
	for a.host.IsGenerating(ctx, threadID) && a.now().Before(until) {
		if ctx.Err() != nil {
			return
		}
		a.sleep(idlePoll)
	}
}
