// Package acptelemetry implements DSH / ACP single-turn stage latency
// telemetry (Wave 2.1, Module A), in strict parity with
// electron/acp-stage-telemetry.ts.
package acptelemetry

import (
	"encoding/json"
	"log"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Stage identifies a monotonic milestone inside one turn.
type Stage string

const (
	StageAccepted         Stage = "accepted"
	StageExecStart        Stage = "exec_start"
	StageSessionPrepStart Stage = "session_prep_start"
	StageSessionPrepEnd   Stage = "session_prep_end"
	StagePromptSent       Stage = "prompt_sent"
	StageFirstEvent       Stage = "first_event"
	StageFirstText        Stage = "first_text"
	StageFirstVisible     Stage = "first_visible"
)

// TurnTelemetryV1 is AcpTurnTelemetryV1 (identical JSON wire shape to Node).
type TurnTelemetryV1 struct {
	SchemaVersion       int     `json:"schemaVersion"`
	TurnID              string  `json:"turnId"`
	Attempt             int     `json:"attempt"`
	Runtime             string  `json:"runtime"`
	Profile             string  `json:"profile"`
	Source              string  `json:"source"`
	QueuedMs            *int64  `json:"queuedMs"`
	PrepareMs           *int64  `json:"prepareMs"`
	SessionPrepMs       *int64  `json:"sessionPrepMs"`
	SessionOutcome      *string `json:"sessionOutcome"`
	ResumeFallback      bool    `json:"resumeFallback"`
	FirstEventMs        *int64  `json:"firstEventMs"`
	FirstTextMs         *int64  `json:"firstTextMs"`
	FirstVisibleMs      *int64  `json:"firstVisibleMs"`
	ToolExecMs          *int64  `json:"toolExecMs"`
	ToolCount           int     `json:"toolCount"`
	PermissionWaitMs    *int64  `json:"permissionWaitMs"`
	TotalMs             int64   `json:"totalMs"`
	StopReason          string  `json:"stopReason"`
	IsIntermediate      bool    `json:"isIntermediate"`
	UsageSource         string  `json:"usageSource"`
	ContextTokens       *int    `json:"contextTokens"`
	ContextWindow       *int    `json:"contextWindow"`
	ObservationComplete bool    `json:"observationComplete"`
}

// Meta configures a turn telemetry tracker.
type Meta struct {
	TurnID    string
	Attempt   int
	Runtime   string // "go" | "node"
	Profile   string // "dsh" | "legacy"
	Source    string
	ThreadID  string
	SessionID string
	Log       func(line string)
}

// Scope tags an incoming ACP event so subagent, stale-session, or other-thread
// updates are excluded from the active turn's metrics.
type Scope struct {
	SessionID  string
	ThreadID   string
	IsSubagent bool
}

// Interval is a monotonic millisecond [Start, End] span.
type Interval struct {
	Start float64
	End   float64
}

var safeCorrelationID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

var sourceAllowlist = map[string]string{
	"user":              "user",
	"chat":              "user",
	"app":               "app",
	"lead-report":       "lead-report",
	"thread-send":       "thread-send",
	"cron":              "cron",
	"background-resume": "background-resume",
	"recovery":          "recovery",
	"steering-followup": "steering-followup",
	"email":             "email",
	"subagent":          "subagent",
	"unknown":           "unknown",
}

var stopReasonAllowlist = map[string]string{
	"end_turn":       "end_turn",
	"stop":           "stop",
	"tool-calls":     "tool_calls",
	"tool_calls":     "tool_calls",
	"max_tokens":     "max_tokens",
	"length":         "max_tokens",
	"cancelled":      "cancelled",
	"aborted":        "cancelled",
	"abort":          "cancelled",
	"timeout":        "timeout",
	"protocol_error": "protocol_error",
	"error":          "error",
	"unknown":        "unknown",
}

// EnabledFromSettings reads chat.dshStageTelemetry (defaults to true; false disables).
func EnabledFromSettings(raw []byte) bool {
	if len(raw) == 0 {
		return true
	}
	var v struct {
		Chat struct {
			Enabled *bool `json:"dshStageTelemetry"`
		} `json:"chat"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Chat.Enabled == nil {
		return true
	}
	return *v.Chat.Enabled
}

// SanitizeTurnID keeps only allowlisted correlation characters.
func SanitizeTurnID(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "unknown"
	}
	if !safeCorrelationID.MatchString(t) {
		return "redacted"
	}
	return t
}

// NormalizeSource maps raw trigger source strings to the allowlisted enum.
func NormalizeSource(raw string) string {
	t := strings.ToLower(strings.TrimSpace(raw))
	if t == "" {
		return "user"
	}
	if v, ok := sourceAllowlist[t]; ok {
		return v
	}
	return "unknown"
}

// NormalizeStopReason maps raw stop reasons to the allowlisted enum.
func NormalizeStopReason(raw string) string {
	t := strings.ToLower(strings.TrimSpace(raw))
	if t == "" {
		return "unknown"
	}
	if v, ok := stopReasonAllowlist[t]; ok {
		return v
	}
	return "unknown"
}

// UnionIntervalDurationMs computes the merged union duration of overlapping
// intervals in integer milliseconds (nil when empty).
func UnionIntervalDurationMs(intervals []Interval) *int64 {
	valid := make([]Interval, 0, len(intervals))
	for _, iv := range intervals {
		if math.IsNaN(iv.Start) || math.IsInf(iv.Start, 0) || math.IsNaN(iv.End) || math.IsInf(iv.End, 0) {
			continue
		}
		end := iv.End
		if end < iv.Start {
			end = iv.Start
		}
		valid = append(valid, Interval{Start: iv.Start, End: end})
	}
	if len(valid) == 0 {
		return nil
	}
	sort.Slice(valid, func(i, j int) bool {
		if valid[i].Start != valid[j].Start {
			return valid[i].Start < valid[j].Start
		}
		return valid[i].End < valid[j].End
	})
	var total float64
	curStart, curEnd := valid[0].Start, valid[0].End
	for i := 1; i < len(valid); i++ {
		next := valid[i]
		if next.Start <= curEnd {
			if next.End > curEnd {
				curEnd = next.End
			}
		} else {
			total += curEnd - curStart
			curStart, curEnd = next.Start, next.End
		}
	}
	total += curEnd - curStart
	out := roundNonNeg(total)
	return &out
}

func roundNonNeg(v float64) int64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	return int64(math.Round(v))
}

func diffMs(start, end *float64) *int64 {
	if start == nil || end == nil {
		return nil
	}
	v := roundNonNeg(*end - *start)
	return &v
}

// FormatStageLog formats a single sanitized `[ACP.Stage]` log line.
func FormatStageLog(rec TurnTelemetryV1) string {
	safe := TurnTelemetryV1{
		SchemaVersion:       1,
		TurnID:              SanitizeTurnID(rec.TurnID),
		Attempt:             max(1, rec.Attempt),
		Runtime:             "go",
		Profile:             "legacy",
		Source:              NormalizeSource(rec.Source),
		QueuedMs:            clampPtr64(rec.QueuedMs),
		PrepareMs:           clampPtr64(rec.PrepareMs),
		SessionPrepMs:       clampPtr64(rec.SessionPrepMs),
		SessionOutcome:      sanitizeOutcome(rec.SessionOutcome),
		ResumeFallback:      rec.ResumeFallback,
		FirstEventMs:        clampPtr64(rec.FirstEventMs),
		FirstTextMs:         clampPtr64(rec.FirstTextMs),
		FirstVisibleMs:      clampPtr64(rec.FirstVisibleMs),
		ToolExecMs:          clampPtr64(rec.ToolExecMs),
		ToolCount:           max(0, rec.ToolCount),
		PermissionWaitMs:    clampPtr64(rec.PermissionWaitMs),
		TotalMs:             max(int64(0), rec.TotalMs),
		StopReason:          NormalizeStopReason(rec.StopReason),
		IsIntermediate:      rec.IsIntermediate,
		UsageSource:         sanitizeUsageSource(rec.UsageSource),
		ContextTokens:       posIntPtr(rec.ContextTokens),
		ContextWindow:       posIntPtr(rec.ContextWindow),
		ObservationComplete: rec.ObservationComplete,
	}
	if rec.Runtime == "node" {
		safe.Runtime = "node"
	}
	if rec.Profile == "dsh" {
		safe.Profile = "dsh"
	}
	b, _ := json.Marshal(safe)
	return "[ACP.Stage] " + string(b)
}

func clampPtr64(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := max(int64(0), *p)
	return &v
}

func posIntPtr(p *int) *int {
	if p == nil || *p <= 0 {
		return nil
	}
	v := *p
	return &v
}

func sanitizeOutcome(p *string) *string {
	if p == nil {
		return nil
	}
	switch *p {
	case "fresh", "resumed", "reused":
		v := *p
		return &v
	}
	return nil
}

func sanitizeUsageSource(s string) string {
	switch s {
	case "reported", "context_only":
		return s
	}
	return "missing"
}

// TurnTelemetry tracks stage timings for a single ACP turn. Safe for concurrent
// updates from ACP notification goroutines and the runner goroutine.
type TurnTelemetry struct {
	mu sync.Mutex

	turnID            string
	attempt           int
	runtime           string
	profile           string
	source            string
	expectedThreadID  string
	expectedSessionID string
	clock             func() float64
	logFn             func(string)

	createdAt          float64
	acceptedAt         *float64
	execStartAt        *float64
	sessionPrepStartAt *float64
	sessionPrepEndAt   *float64
	promptSentAt       *float64
	firstEventAt       *float64
	firstTextAt        *float64
	firstVisibleAt     *float64

	queuedMsSet      bool
	queuedMsOverride *int64
	prepareMsSet     bool
	prepareMsOver    *int64
	sessPrepMsSet    bool
	sessPrepMsOver   *int64

	sessionOutcome *string
	resumeFallback bool

	toolIDs       map[string]struct{}
	activeTools   map[string]float64
	toolIntervals []Interval

	activePerms   map[string]float64
	permOrder     []string
	permIntervals []Interval
	permSeq       int

	hasReportedUsage bool
	contextTokens    *int
	contextWindow    *int

	final *TurnTelemetryV1
}

// NewTurnTelemetry constructs a tracker. When clock is nil, it uses a monotonic
// clock anchored at creation via time.Since.
func NewTurnTelemetry(meta Meta, clock func() float64) *TurnTelemetry {
	if clock == nil {
		origin := time.Now()
		clock = func() float64 { return float64(time.Since(origin)) / float64(time.Millisecond) }
	}
	rt := "go"
	if meta.Runtime == "node" {
		rt = "node"
	}
	prof := "legacy"
	if meta.Profile == "dsh" {
		prof = "dsh"
	}
	att := meta.Attempt
	if att < 1 {
		att = 1
	}
	logFn := meta.Log
	if logFn == nil {
		logFn = func(line string) { log.Print(line) }
	}
	return &TurnTelemetry{
		turnID:            SanitizeTurnID(meta.TurnID),
		attempt:           att,
		runtime:           rt,
		profile:           prof,
		source:            NormalizeSource(meta.Source),
		expectedThreadID:  strings.TrimSpace(meta.ThreadID),
		expectedSessionID: strings.TrimSpace(meta.SessionID),
		clock:             clock,
		logFn:             logFn,
		createdAt:         clock(),
		toolIDs:           map[string]struct{}{},
		activeTools:       map[string]float64{},
		activePerms:       map[string]float64{},
	}
}

// BindSession pins the tracker to the active ACP sessionId.
func (t *TurnTelemetry) BindSession(sessionID string) {
	if t == nil {
		return
	}
	if s := strings.TrimSpace(sessionID); s != "" {
		t.mu.Lock()
		t.expectedSessionID = s
		t.mu.Unlock()
	}
}

func (t *TurnTelemetry) acceptsLocked(sc Scope) bool {
	if t.final != nil {
		return false
	}
	if sc.IsSubagent {
		return false
	}
	if t.expectedThreadID != "" && sc.ThreadID != "" && sc.ThreadID != t.expectedThreadID {
		return false
	}
	if t.expectedSessionID != "" && sc.SessionID != "" && sc.SessionID != t.expectedSessionID {
		return false
	}
	return true
}

// Mark records a milestone at the current monotonic clock reading.
func (t *TurnTelemetry) Mark(stage Stage) {
	if t == nil {
		return
	}
	t.MarkAt(stage, t.clock())
}

// MarkAt records a milestone at an explicit monotonic millisecond reading.
func (t *TurnTelemetry) MarkAt(stage Stage, at float64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.final != nil {
		return
	}
	v := at
	switch stage {
	case StageAccepted:
		if t.acceptedAt == nil {
			t.acceptedAt = &v
		}
	case StageExecStart:
		if t.execStartAt == nil {
			t.execStartAt = &v
		}
	case StageSessionPrepStart:
		if t.sessionPrepStartAt == nil {
			t.sessionPrepStartAt = &v
		}
	case StageSessionPrepEnd:
		t.sessionPrepEndAt = &v
	case StagePromptSent:
		if t.promptSentAt == nil {
			t.promptSentAt = &v
		}
	case StageFirstEvent:
		if t.firstEventAt == nil {
			t.firstEventAt = &v
		}
	case StageFirstText:
		if t.firstEventAt == nil {
			e := v
			t.firstEventAt = &e
		}
		if t.firstTextAt == nil {
			t.firstTextAt = &v
		}
	case StageFirstVisible:
		if t.firstVisibleAt == nil {
			t.firstVisibleAt = &v
		}
	}
}

// SetQueuedMs sets a pre-computed queued duration (safe across bridge boundaries).
func (t *TurnTelemetry) SetQueuedMs(ms *int64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.final != nil {
		return
	}
	t.queuedMsSet = true
	t.queuedMsOverride = clampPtr64(ms)
}

// SetPrepareMs sets a pre-computed prepare duration.
func (t *TurnTelemetry) SetPrepareMs(ms *int64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.final != nil {
		return
	}
	t.prepareMsSet = true
	t.prepareMsOver = clampPtr64(ms)
}

// SetSessionPrep records session preparation outcome and optional duration.
func (t *TurnTelemetry) SetSessionPrep(durationMs *int64, outcome string, resumeFallback bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.final != nil {
		return
	}
	if durationMs != nil {
		t.sessPrepMsSet = true
		t.sessPrepMsOver = clampPtr64(durationMs)
	}
	if outcome != "" {
		o := outcome
		t.sessionOutcome = sanitizeOutcome(&o)
	}
	t.resumeFallback = resumeFallback
}

// NoteEvent records a matching ACP event (not text).
func (t *TurnTelemetry) NoteEvent(sc Scope, at ...float64) bool {
	if t == nil {
		return false
	}
	ts := t.pickAt(at)
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.acceptsLocked(sc) {
		return false
	}
	if t.firstEventAt == nil {
		t.firstEventAt = &ts
	}
	return true
}

// NoteText records an assistant text chunk; empty text sets firstEvent only.
func (t *TurnTelemetry) NoteText(text string, sc Scope, at ...float64) bool {
	if t == nil {
		return false
	}
	ts := t.pickAt(at)
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.acceptsLocked(sc) {
		return false
	}
	if t.firstEventAt == nil {
		e := ts
		t.firstEventAt = &e
	}
	if text != "" && t.firstTextAt == nil {
		t.firstTextAt = &ts
	}
	return true
}

// NoteVisible records first user-visible output.
func (t *TurnTelemetry) NoteVisible(sc Scope, at ...float64) bool {
	if t == nil {
		return false
	}
	ts := t.pickAt(at)
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.acceptsLocked(sc) {
		return false
	}
	if t.firstVisibleAt == nil {
		t.firstVisibleAt = &ts
	}
	return true
}

// NoteToolStart marks a tool call start (deduplicated by toolCallID).
func (t *TurnTelemetry) NoteToolStart(toolCallID string, sc Scope, at ...float64) bool {
	if t == nil {
		return false
	}
	id := strings.TrimSpace(toolCallID)
	if id == "" {
		return false
	}
	ts := t.pickAt(at)
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.acceptsLocked(sc) {
		return false
	}
	if t.firstEventAt == nil {
		e := ts
		t.firstEventAt = &e
	}
	t.toolIDs[id] = struct{}{}
	if _, active := t.activeTools[id]; !active {
		t.activeTools[id] = ts
	}
	return true
}

// NoteToolEnd closes an active tool call interval.
func (t *TurnTelemetry) NoteToolEnd(toolCallID string, sc Scope, at ...float64) bool {
	if t == nil {
		return false
	}
	id := strings.TrimSpace(toolCallID)
	if id == "" {
		return false
	}
	ts := t.pickAt(at)
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.acceptsLocked(sc) {
		return false
	}
	if t.firstEventAt == nil {
		e := ts
		t.firstEventAt = &e
	}
	t.toolIDs[id] = struct{}{}
	if start, ok := t.activeTools[id]; ok {
		delete(t.activeTools, id)
		t.toolIntervals = append(t.toolIntervals, Interval{Start: start, End: ts})
	}
	return true
}

// NotePermissionStart marks the start of a permission/question wait.
func (t *TurnTelemetry) NotePermissionStart(waitID string, sc Scope, at ...float64) bool {
	if t == nil {
		return false
	}
	ts := t.pickAt(at)
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.acceptsLocked(sc) {
		return false
	}
	key := strings.TrimSpace(waitID)
	if key == "" {
		t.permSeq++
		key = "perm-" + itoa(t.permSeq)
	}
	if _, ok := t.activePerms[key]; !ok {
		t.activePerms[key] = ts
		t.permOrder = append(t.permOrder, key)
	}
	return true
}

// NotePermissionEnd closes a permission/question wait interval.
func (t *TurnTelemetry) NotePermissionEnd(waitID string, sc Scope, at ...float64) bool {
	if t == nil {
		return false
	}
	ts := t.pickAt(at)
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.acceptsLocked(sc) {
		return false
	}
	key := strings.TrimSpace(waitID)
	if key == "" {
		for _, k := range t.permOrder {
			if _, ok := t.activePerms[k]; ok {
				key = k
				break
			}
		}
	}
	if key != "" {
		if start, ok := t.activePerms[key]; ok {
			delete(t.activePerms, key)
			t.permIntervals = append(t.permIntervals, Interval{Start: start, End: ts})
		}
	}
	return true
}

// NoteUsage records usage source and context occupancy without affecting billing.
func (t *TurnTelemetry) NoteUsage(hasReported bool, contextTokens, contextWindow int, sc Scope) bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.acceptsLocked(sc) {
		return false
	}
	if hasReported {
		t.hasReportedUsage = true
	}
	if contextTokens > 0 {
		v := contextTokens
		t.contextTokens = &v
	}
	if contextWindow > 0 {
		v := contextWindow
		t.contextWindow = &v
	}
	return true
}

// SnapshotIntermediate returns an intermediate record (isIntermediate=true)
// without finalizing or emitting a final log line.
func (t *TurnTelemetry) SnapshotIntermediate(stopReason string, at ...float64) TurnTelemetryV1 {
	ts := t.pickAt(at)
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buildLocked(stopReason, ts, true)
}

// Finish finalizes the tracker idempotently and logs one `[ACP.Stage]` line.
func (t *TurnTelemetry) Finish(stopReason string, at ...float64) TurnTelemetryV1 {
	ts := t.pickAt(at)
	t.mu.Lock()
	if t.final != nil {
		rec := *t.final
		t.mu.Unlock()
		return rec
	}
	rec := t.buildLocked(stopReason, ts, false)
	copyRec := rec
	t.final = &copyRec
	logFn := t.logFn
	t.mu.Unlock()
	if logFn != nil {
		logFn(FormatStageLog(rec))
	}
	return rec
}

// Finalized returns a copy of the finalized record if Finish has run.
func (t *TurnTelemetry) Finalized() *TurnTelemetryV1 {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.final == nil {
		return nil
	}
	rec := *t.final
	return &rec
}

func (t *TurnTelemetry) pickAt(at []float64) float64 {
	if len(at) > 0 {
		return at[0]
	}
	return t.clock()
}

func (t *TurnTelemetry) buildLocked(stopReason string, at float64, intermediate bool) TurnTelemetryV1 {
	queued := diffMs(t.acceptedAt, t.execStartAt)
	if t.queuedMsSet {
		queued = clampPtr64(t.queuedMsOverride)
	}
	prep := diffMs(t.execStartAt, t.sessionPrepStartAt)
	if t.prepareMsSet {
		prep = clampPtr64(t.prepareMsOver)
	}
	sessPrep := diffMs(t.sessionPrepStartAt, t.sessionPrepEndAt)
	if t.sessPrepMsSet {
		sessPrep = clampPtr64(t.sessPrepMsOver)
	}

	allTools := make([]Interval, 0, len(t.toolIntervals)+len(t.activeTools))
	allTools = append(allTools, t.toolIntervals...)
	for _, start := range t.activeTools {
		allTools = append(allTools, Interval{Start: start, End: at})
	}
	allPerms := make([]Interval, 0, len(t.permIntervals)+len(t.activePerms))
	allPerms = append(allPerms, t.permIntervals...)
	for _, start := range t.activePerms {
		allPerms = append(allPerms, Interval{Start: start, End: at})
	}

	origin := t.createdAt
	switch {
	case t.acceptedAt != nil:
		origin = *t.acceptedAt
	case t.execStartAt != nil:
		origin = *t.execStartAt
	case t.sessionPrepStartAt != nil:
		origin = *t.sessionPrepStartAt
	case t.promptSentAt != nil:
		origin = *t.promptSentAt
	}

	usageSrc := "missing"
	if t.hasReportedUsage {
		usageSrc = "reported"
	} else if t.contextTokens != nil && *t.contextTokens > 0 {
		usageSrc = "context_only"
	}

	obsComplete := t.promptSentAt != nil && (t.acceptedAt != nil || t.execStartAt != nil)

	return TurnTelemetryV1{
		SchemaVersion:       1,
		TurnID:              t.turnID,
		Attempt:             t.attempt,
		Runtime:             t.runtime,
		Profile:             t.profile,
		Source:              t.source,
		QueuedMs:            queued,
		PrepareMs:           prep,
		SessionPrepMs:       sessPrep,
		SessionOutcome:      sanitizeOutcome(t.sessionOutcome),
		ResumeFallback:      t.resumeFallback,
		FirstEventMs:        diffMs(t.promptSentAt, t.firstEventAt),
		FirstTextMs:         diffMs(t.promptSentAt, t.firstTextAt),
		FirstVisibleMs:      diffMs(t.promptSentAt, t.firstVisibleAt),
		ToolExecMs:          UnionIntervalDurationMs(allTools),
		ToolCount:           len(t.toolIDs),
		PermissionWaitMs:    UnionIntervalDurationMs(allPerms),
		TotalMs:             roundNonNeg(at - origin),
		StopReason:          NormalizeStopReason(stopReason),
		IsIntermediate:      intermediate,
		UsageSource:         usageSrc,
		ContextTokens:       posIntPtr(t.contextTokens),
		ContextWindow:       posIntPtr(t.contextWindow),
		ObservationComplete: obsComplete,
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
