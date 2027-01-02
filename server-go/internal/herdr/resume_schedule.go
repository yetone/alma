package herdr

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	// ResumeLimitMargin is the safety buffer added past a parsed reset time
	// before auto-resuming a rate-limited Herdr pane (matching Alma main chat).
	ResumeLimitMargin = 30 * time.Second

	// ResumeReasonUsageLimit marks a snooze armed for a provider usage/rate limit.
	ResumeReasonUsageLimit = "usage_limit"
	// ResumeReasonManual marks a user-initiated manual snooze (no prompt sent unless set).
	ResumeReasonManual = "manual"

	resumeMaxWaitMs      = int64(35 * 24 * time.Hour / time.Millisecond)
	resumeMaxAutoRuns    = 3
	resumeStaleGraceMs   = int64(12 * time.Hour / time.Millisecond)
	resumeReloadDelayMs  = int64(5 * time.Second / time.Millisecond)
	resumeExpiredGraceMs = int64(60 * time.Second / time.Millisecond)
	resumeBounceGuardMs  = int64(60 * time.Second / time.Millisecond)
	resumeStateTTLMs     = int64(35 * 24 * time.Hour / time.Millisecond)
)

var (
	resumeNoResetBackoffDefault = []time.Duration{5 * time.Minute, 15 * time.Minute, 45 * time.Minute}
	resumeNoResetBackoffDaily   = []time.Duration{30 * time.Minute, 2 * time.Hour, 6 * time.Hour}
	resumeNoResetBackoffWeekly  = []time.Duration{2 * time.Hour, 6 * time.Hour, 12 * time.Hour}
	resumeNoResetBackoffMonthly = []time.Duration{6 * time.Hour, 12 * time.Hour, 24 * time.Hour}
)

// ResumeBackoffSchedule returns the fallback retry backoff durations when a
// usage-limit error carries no reset timestamp, scaled by quota window kind.
func ResumeBackoffSchedule(windowKind string) []time.Duration {
	switch NormalizeWindowKind(windowKind) {
	case UsageLimitWindowMonthly:
		return resumeNoResetBackoffMonthly
	case UsageLimitWindowWeekly:
		return resumeNoResetBackoffWeekly
	case UsageLimitWindowDaily:
		return resumeNoResetBackoffDaily
	default:
		return resumeNoResetBackoffDefault
	}
}

// ScheduledResume is a deferred "Continue" send or snooze armed for a Herdr
// pane (Discord: Taichi94, chumyin).
type ScheduledResume struct {
	PaneID      string `json:"pane_id"`
	SendAt      int64  `json:"send_at"`                // Unix ms
	Text        string `json:"text"`                   // "" for manual snooze without prompt
	Auto        bool   `json:"auto,omitempty"`         // true when auto-armed on usage_limit
	Reason      string `json:"reason,omitempty"`       // "usage_limit" | "manual"
	IncidentKey string `json:"incident_key,omitempty"` // internal deduplication key
	SnoozedAt   int64  `json:"snoozed_at,omitempty"`   // Unix ms when snoozed
	WindowKind  string `json:"window_kind,omitempty"`  // "5h" | "session" | "daily" | "weekly" | "monthly"
}

// ScheduleResumeOptions configures ScheduleWithOptions.
type ScheduleResumeOptions struct {
	Auto        bool
	Reason      string
	IncidentKey string
	WindowKind  string
}

// JSON encodes ScheduledResume for snapshots and API responses.
func (s *ScheduledResume) JSON() *jsonx.Object {
	if s == nil {
		return nil
	}
	o := jsonx.NewRecord(6)
	o.Set("send_at", float64(s.SendAt))
	o.Set("text", s.Text)
	if s.Auto {
		o.Set("auto", true)
	}
	reason := s.Reason
	if reason == "" {
		reason = ResumeReasonUsageLimit
	}
	o.Set("reason", reason)
	if s.SnoozedAt > 0 {
		o.Set("snoozed_at", float64(s.SnoozedAt))
	}
	if s.WindowKind != "" {
		o.Set("window_kind", s.WindowKind)
	}
	return o
}

type persistedIncidentMark struct {
	Key string `json:"key"`
	At  int64  `json:"at"` // Unix ms
}

type persistedAutoRun struct {
	Count int   `json:"count"`
	At    int64 `json:"at"` // Unix ms
}

// ResumeScheduler manages per-pane scheduled auto-resume sends and snoozes on
// the server (Discord: Taichi94, chumyin).
type ResumeScheduler struct {
	Send        func(paneID, text string) error
	IsWorking   func(paneID string) bool
	ClearHealth func(paneID string)
	AutoEnabled func() bool
	Redecorate  func()
	Now         func() time.Time
	File        string // optional JSON persistence file

	mu        sync.Mutex
	saveMu    sync.Mutex
	saveWg    sync.WaitGroup
	items     map[string]*scheduledResumeEntry
	dismissed map[string]persistedIncidentMark // paneID -> incident cancelled/resumed by user
	fired     map[string]persistedIncidentMark // paneID -> incident already fired
	autoRuns  map[string]persistedAutoRun      // paneID -> consecutive auto-resumes without sustained working
}

type scheduledResumeEntry struct {
	info  ScheduledResume
	timer *time.Timer
}

type persistedResumes struct {
	Items     []ScheduledResume                `json:"items"`
	Dismissed map[string]persistedIncidentMark `json:"dismissed,omitempty"`
	Fired     map[string]persistedIncidentMark `json:"fired,omitempty"`
	AutoRuns  map[string]persistedAutoRun      `json:"auto_runs,omitempty"`
}

func (rs *ResumeScheduler) now() time.Time {
	if rs.Now != nil {
		return rs.Now()
	}
	return time.Now()
}

func (rs *ResumeScheduler) redecorate() {
	if rs.Redecorate != nil {
		rs.Redecorate()
	}
}

func (rs *ResumeScheduler) autoEnabled() bool {
	if rs.AutoEnabled == nil {
		return true
	}
	return rs.AutoEnabled()
}

func (rs *ResumeScheduler) initLocked() {
	if rs.items == nil {
		rs.items = map[string]*scheduledResumeEntry{}
	}
	if rs.dismissed == nil {
		rs.dismissed = map[string]persistedIncidentMark{}
	}
	if rs.fired == nil {
		rs.fired = map[string]persistedIncidentMark{}
	}
	if rs.autoRuns == nil {
		rs.autoRuns = map[string]persistedAutoRun{}
	}
}

func (rs *ResumeScheduler) pruneStateLocked(nowMs int64) bool {
	cutoff := nowMs - resumeStateTTLMs
	pruned := false
	for k, v := range rs.dismissed {
		if v.Key == "" || v.At <= 0 || v.At <= cutoff {
			delete(rs.dismissed, k)
			pruned = true
		}
	}
	for k, v := range rs.fired {
		if v.Key == "" || v.At <= 0 || v.At <= cutoff {
			delete(rs.fired, k)
			pruned = true
		}
	}
	for k, v := range rs.autoRuns {
		if v.Count <= 0 || v.At <= 0 || v.At <= cutoff {
			delete(rs.autoRuns, k)
			pruned = true
		}
	}
	return pruned
}

func (rs *ResumeScheduler) snapshotForDiskLocked(nowMs int64) persistedResumes {
	rs.pruneStateLocked(nowMs)
	doc := persistedResumes{
		Items: make([]ScheduledResume, 0, len(rs.items)),
	}
	for _, e := range rs.items {
		doc.Items = append(doc.Items, e.info)
	}
	if len(rs.dismissed) > 0 {
		doc.Dismissed = make(map[string]persistedIncidentMark, len(rs.dismissed))
		for k, v := range rs.dismissed {
			doc.Dismissed[k] = v
		}
	}
	if len(rs.fired) > 0 {
		doc.Fired = make(map[string]persistedIncidentMark, len(rs.fired))
		for k, v := range rs.fired {
			doc.Fired[k] = v
		}
	}
	if len(rs.autoRuns) > 0 {
		doc.AutoRuns = make(map[string]persistedAutoRun, len(rs.autoRuns))
		for k, v := range rs.autoRuns {
			doc.AutoRuns[k] = v
		}
	}
	return doc
}

func (rs *ResumeScheduler) saveAsync() {
	if rs == nil || rs.File == "" {
		return
	}
	file := rs.File
	rs.saveWg.Add(1)
	go func() {
		defer rs.saveWg.Done()
		rs.saveMu.Lock()
		defer rs.saveMu.Unlock()
		nowMs := rs.now().UnixMilli()
		rs.mu.Lock()
		doc := rs.snapshotForDiskLocked(nowMs)
		rs.mu.Unlock()
		data, err := json.Marshal(doc)
		if err != nil {
			return
		}
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return
		}
		tmp := file + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return
		}
		_ = os.Rename(tmp, file)
	}()
}

// Load restores pending scheduled resumes and incident dedup state from rs.File.
func (rs *ResumeScheduler) Load() {
	if rs == nil || rs.File == "" {
		return
	}
	raw, err := os.ReadFile(rs.File)
	if err != nil {
		return
	}
	var doc persistedResumes
	if json.Unmarshal(raw, &doc) != nil {
		return
	}
	nowMs := rs.now().UnixMilli()
	cutoff := nowMs - resumeStateTTLMs
	rs.mu.Lock()
	rs.initLocked()
	changed := false
	for _, it := range doc.Items {
		if it.PaneID == "" || it.SendAt <= 0 {
			continue
		}
		if it.SendAt <= nowMs-resumeStaleGraceMs {
			changed = true
			continue
		}
		sendAt := it.SendAt
		delayMs := sendAt - nowMs
		if delayMs < resumeReloadDelayMs {
			delayMs = resumeReloadDelayMs
		}
		entry := &scheduledResumeEntry{info: it}
		paneID := it.PaneID
		entry.timer = time.AfterFunc(time.Duration(delayMs)*time.Millisecond, func() {
			rs.fire(paneID, entry)
		})
		rs.items[paneID] = entry
	}
	for k, v := range doc.Dismissed {
		if k == "" || v.Key == "" || v.At <= 0 || v.At <= cutoff {
			changed = true
			continue
		}
		rs.dismissed[k] = v
	}
	for k, v := range doc.Fired {
		if k == "" || v.Key == "" || v.At <= 0 || v.At <= cutoff {
			changed = true
			continue
		}
		rs.fired[k] = v
	}
	for k, v := range doc.AutoRuns {
		if k == "" || v.Count <= 0 || v.At <= 0 || v.At <= cutoff {
			changed = true
			continue
		}
		rs.autoRuns[k] = v
	}
	rs.mu.Unlock()
	if changed {
		rs.saveAsync()
	}
}

// Get returns the active scheduled resume for paneID, or nil.
func (rs *ResumeScheduler) Get(paneID string) *ScheduledResume {
	if rs == nil || paneID == "" {
		return nil
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	e, ok := rs.items[paneID]
	if !ok {
		return nil
	}
	cp := e.info
	return &cp
}

// Schedule arms (or replaces) a scheduled resume send for paneID at sendAtMs.
func (rs *ResumeScheduler) Schedule(paneID string, sendAtMs int64, text string) ScheduledResume {
	return rs.ScheduleWithOptions(paneID, sendAtMs, text, ScheduleResumeOptions{
		Reason: ResumeReasonUsageLimit,
	})
}

// ScheduleWithOptions arms (or replaces) a scheduled resume or manual snooze.
func (rs *ResumeScheduler) ScheduleWithOptions(paneID string, sendAtMs int64, text string, opts ScheduleResumeOptions) ScheduledResume {
	reason := opts.Reason
	if reason == "" {
		reason = ResumeReasonUsageLimit
	}
	if reason != ResumeReasonManual && text == "" {
		text = "Continue"
	}
	nowMs := rs.now().UnixMilli()
	if sendAtMs < nowMs+1_000 {
		sendAtMs = nowMs + 1_000
	}
	info := ScheduledResume{
		PaneID:      paneID,
		SendAt:      sendAtMs,
		Text:        text,
		Auto:        opts.Auto,
		Reason:      reason,
		IncidentKey: opts.IncidentKey,
		SnoozedAt:   nowMs,
		WindowKind:  opts.WindowKind,
	}
	delay := time.Duration(sendAtMs-nowMs) * time.Millisecond

	rs.mu.Lock()
	rs.initLocked()
	if prev, ok := rs.items[paneID]; ok && prev.timer != nil {
		prev.timer.Stop()
	}
	if !opts.Auto {
		delete(rs.dismissed, paneID)
		delete(rs.fired, paneID)
		delete(rs.autoRuns, paneID)
	}
	entry := &scheduledResumeEntry{info: info}
	entry.timer = time.AfterFunc(delay, func() {
		rs.fire(paneID, entry)
	})
	rs.items[paneID] = entry
	rs.mu.Unlock()

	rs.saveAsync()
	rs.redecorate()
	return info
}

// ObserveUsageLimit automatically snoozes and arms an auto-resume for paneID
// when a usage-limit incident is detected and auto-resume is enabled.
// It is safe to call from PaneExtras (it never invokes Redecorate synchronously).
func (rs *ResumeScheduler) ObserveUsageLimit(paneID string, info *UsageLimitInfo) *ScheduledResume {
	if rs == nil || paneID == "" || info == nil {
		return nil
	}
	if !rs.autoEnabled() || IsBillingQuotaWithoutReset(info) {
		return rs.Get(paneID)
	}
	incKey := info.IncidentKey()
	nowMs := rs.now().UnixMilli()

	rs.mu.Lock()
	rs.initLocked()
	if cur, ok := rs.items[paneID]; ok {
		cp := cur.info
		rs.mu.Unlock()
		return &cp
	}
	if incKey != "" {
		if m, ok := rs.dismissed[paneID]; ok && m.Key == incKey && nowMs-m.At < resumeStateTTLMs {
			rs.mu.Unlock()
			return nil
		}
		if m, ok := rs.fired[paneID]; ok && m.Key == incKey && nowMs-m.At < resumeStateTTLMs {
			rs.mu.Unlock()
			return nil
		}
	}

	var sendAtMs int64
	marginMs := int64(ResumeLimitMargin / time.Millisecond)
	switch {
	case info.ResetAt > nowMs && info.ResetAt-nowMs <= resumeMaxWaitMs:
		sendAtMs = info.ResetAt + marginMs
	case info.ResetAt > 0 && info.ResetAt <= nowMs-resumeExpiredGraceMs:
		// Reset time already passed beyond clock-skew grace: do not arm or loop on backoff.
		rs.mu.Unlock()
		return nil
	case info.ResetAt > nowMs-resumeExpiredGraceMs && info.ResetAt <= nowMs:
		// Within clock-skew grace: try once after margin (fired dedup prevents loops).
		sendAtMs = nowMs + marginMs
	default:
		ar := rs.autoRuns[paneID]
		n := ar.Count
		if ar.At > 0 && nowMs-ar.At >= resumeStateTTLMs {
			n = 0
		}
		if n >= resumeMaxAutoRuns {
			rs.mu.Unlock()
			return nil
		}
		backoffs := ResumeBackoffSchedule(info.WindowKind)
		idx := n
		if idx >= len(backoffs) {
			idx = len(backoffs) - 1
		}
		sendAtMs = nowMs + int64(backoffs[idx]/time.Millisecond)
	}

	sched := ScheduledResume{
		PaneID:      paneID,
		SendAt:      sendAtMs,
		Text:        "Continue",
		Auto:        true,
		Reason:      ResumeReasonUsageLimit,
		IncidentKey: incKey,
		SnoozedAt:   nowMs,
		WindowKind:  info.WindowKind,
	}
	delay := time.Duration(sendAtMs-nowMs) * time.Millisecond
	if delay < time.Second {
		delay = time.Second
	}
	entry := &scheduledResumeEntry{info: sched}
	entry.timer = time.AfterFunc(delay, func() {
		rs.fire(paneID, entry)
	})
	rs.items[paneID] = entry
	rs.mu.Unlock()

	log.Printf("[herdr] auto-snoozed %s until %s (incident=%s)", paneID, time.UnixMilli(sendAtMs).UTC().Format(time.RFC3339), incKey)
	rs.saveAsync()
	return &sched
}

func (rs *ResumeScheduler) fire(paneID string, entry *scheduledResumeEntry) {
	nowMs := rs.now().UnixMilli()
	rs.mu.Lock()
	rs.initLocked()
	cur, ok := rs.items[paneID]
	if !ok || cur != entry {
		rs.mu.Unlock()
		return
	}
	delete(rs.items, paneID)
	info := entry.info
	if info.IncidentKey != "" {
		rs.fired[paneID] = persistedIncidentMark{Key: info.IncidentKey, At: nowMs}
	}
	if info.Auto {
		prev := rs.autoRuns[paneID]
		count := prev.Count
		if prev.At > 0 && nowMs-prev.At >= resumeStateTTLMs {
			count = 0
		}
		rs.autoRuns[paneID] = persistedAutoRun{Count: count + 1, At: nowMs}
	}
	rs.mu.Unlock()

	rs.saveAsync()
	if rs.ClearHealth != nil {
		rs.ClearHealth(paneID)
	}
	rs.redecorate()

	if info.Reason == ResumeReasonManual && info.Text == "" {
		return
	}
	if rs.IsWorking != nil && rs.IsWorking(paneID) {
		return
	}
	if rs.Send != nil && info.Text != "" {
		if err := rs.Send(paneID, info.Text); err != nil {
			log.Printf("[herdr] scheduled resume %s failed: %v", paneID, err)
		}
	}
}

// Cancel removes any pending scheduled resume for paneID. Returns true if one
// existed. If the cancelled item was armed for a usage-limit incident, that
// incident is remembered so it will not immediately re-arm.
func (rs *ResumeScheduler) Cancel(paneID string) bool {
	if rs == nil || paneID == "" {
		return false
	}
	nowMs := rs.now().UnixMilli()
	rs.mu.Lock()
	rs.initLocked()
	prev, ok := rs.items[paneID]
	if ok {
		if prev.timer != nil {
			prev.timer.Stop()
		}
		if prev.info.IncidentKey != "" {
			rs.dismissed[paneID] = persistedIncidentMark{Key: prev.info.IncidentKey, At: nowMs}
		}
		delete(rs.fired, paneID)
		delete(rs.autoRuns, paneID)
		delete(rs.items, paneID)
	}
	rs.mu.Unlock()
	if ok {
		rs.saveAsync()
		rs.redecorate()
	}
	return ok
}

// leave drops the resume this computer armed by itself for a chat another
// one's Alma looks after, one set by hand stays. It is called by the hub, so
// it asks for no redecorate.
func (rs *ResumeScheduler) leave(paneID string) {
	if rs == nil {
		return
	}
	rs.mu.Lock()
	e := rs.items[paneID]
	if e == nil || !e.info.Auto {
		rs.mu.Unlock()
		return
	}
	if e.timer != nil {
		e.timer.Stop()
	}
	delete(rs.items, paneID)
	rs.mu.Unlock()
	rs.saveAsync()
}

// CancelBecauseWorking cancels any pending resume when the pane starts working
// and resets incident dismissal/run counters once work is sustained (retaining
// fired/autoRuns on a rapid working->blocked bounce within 60s of auto-fire).
func (rs *ResumeScheduler) CancelBecauseWorking(paneID string) bool {
	if rs == nil || paneID == "" {
		return false
	}
	nowMs := rs.now().UnixMilli()
	rs.mu.Lock()
	rs.initLocked()
	prev, ok := rs.items[paneID]
	if ok {
		if prev.timer != nil {
			prev.timer.Stop()
		}
		delete(rs.items, paneID)
	}
	lastFireAt := rs.fired[paneID].At
	if rs.autoRuns[paneID].At > lastFireAt {
		lastFireAt = rs.autoRuns[paneID].At
	}
	rapidBounce := lastFireAt > 0 && nowMs >= lastFireAt && nowMs-lastFireAt < resumeBounceGuardMs
	changed := ok
	if !rapidBounce {
		if _, had := rs.dismissed[paneID]; had {
			delete(rs.dismissed, paneID)
			changed = true
		}
		if _, had := rs.fired[paneID]; had {
			delete(rs.fired, paneID)
			changed = true
		}
		if _, had := rs.autoRuns[paneID]; had {
			delete(rs.autoRuns, paneID)
			changed = true
		}
	}
	rs.mu.Unlock()
	if changed {
		rs.saveAsync()
	}
	if ok {
		rs.redecorate()
	}
	return ok
}

// ResumeNow cancels any pending snooze for paneID and (when sendPrompt is true)
// immediately sends the resume prompt to wake the pane.
func (rs *ResumeScheduler) ResumeNow(paneID, text string, sendPrompt bool) (bool, error) {
	if rs == nil || paneID == "" {
		return false, nil
	}
	nowMs := rs.now().UnixMilli()
	rs.mu.Lock()
	rs.initLocked()
	prev, had := rs.items[paneID]
	var prevInfo ScheduledResume
	changed := had
	if had {
		if prev.timer != nil {
			prev.timer.Stop()
		}
		prevInfo = prev.info
		if prevInfo.IncidentKey != "" {
			rs.dismissed[paneID] = persistedIncidentMark{Key: prevInfo.IncidentKey, At: nowMs}
		}
		delete(rs.items, paneID)
	}
	if _, ok := rs.fired[paneID]; ok {
		delete(rs.fired, paneID)
		changed = true
	}
	if _, ok := rs.autoRuns[paneID]; ok {
		delete(rs.autoRuns, paneID)
		changed = true
	}
	rs.mu.Unlock()

	if changed {
		rs.saveAsync()
	}
	if rs.ClearHealth != nil {
		rs.ClearHealth(paneID)
	}
	rs.redecorate()

	if !sendPrompt {
		return had, nil
	}
	prompt := text
	if prompt == "" {
		prompt = prevInfo.Text
	}
	if prompt == "" {
		prompt = "Continue"
	}
	if rs.Send != nil {
		if err := rs.Send(paneID, prompt); err != nil {
			return had, err
		}
	}
	return had, nil
}

// StopAll stops all pending resume timers and waits for in-flight saves.
func (rs *ResumeScheduler) StopAll() {
	if rs == nil {
		return
	}
	rs.mu.Lock()
	for _, e := range rs.items {
		if e.timer != nil {
			e.timer.Stop()
		}
	}
	rs.mu.Unlock()
	rs.saveWg.Wait()
	rs.mu.Lock()
	for id := range rs.items {
		delete(rs.items, id)
	}
	rs.mu.Unlock()
}
