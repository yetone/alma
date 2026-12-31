package triggerisolation

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type EventState string

const (
	StatePending  EventState = "PENDING"
	StateClaimed  EventState = "CLAIMED"
	StateAttached EventState = "ATTACHED"
	StateStarted  EventState = "STARTED"
	StateAcked    EventState = "ACKED"
)

type AckResult string

const (
	AckStarted   AckResult = "started"
	AckAttached  AckResult = "attached"
	AckDelivered AckResult = "delivered"
	AckBusy      AckResult = "busy"
	AckFailed    AckResult = "failed"
	AckCancelled AckResult = "cancelled"
)

type EventRecord struct {
	EventID        string     `json:"eventId"`
	ThreadID       string     `json:"threadId"`
	Source         string     `json:"source"`
	Intent         string     `json:"intent"`
	Action         Action     `json:"action"`
	Priority       string     `json:"priority"`
	PayloadText    string     `json:"payloadText"`
	MetadataJSON   string     `json:"metadataJson"`
	State          EventState `json:"state"`
	ClaimID        string     `json:"claimId,omitempty"`
	ClaimOwner     string     `json:"claimOwner,omitempty"`
	LeaseExpiresAt *int64     `json:"leaseExpiresAt"`
	CreatedAt      int64      `json:"createdAt"`
	UpdatedAt      int64      `json:"updatedAt"`
	DeadlineAt     *int64     `json:"deadlineAt"`
	Urgent         bool       `json:"urgent"`
}

type EnqueueInput struct {
	EventID     string
	ThreadID    string
	Source      string
	Intent      string
	Action      Action
	Priority    string
	PayloadText string
	Metadata    map[string]any
	DeadlineAt  *int64
	Urgent      bool
}

type EnqueueOutcome struct {
	Persisted    bool
	Deduplicated bool
	EventID      string
	State        EventState
	StorageError bool
}

type ClaimBatch struct {
	ClaimID        string
	ThreadID       string
	Events         []EventRecord
	SourceEventIDs []string
	Urgent         bool
	LeaseExpiresAt int64
	DigestText     string
}

type Metrics struct {
	EventsReceived     int64 `json:"eventsReceived"`
	EventsDeduplicated int64 `json:"eventsDeduplicated"`
	EventsDeferred     int64 `json:"eventsDeferred"`
	EventsDigested     int64 `json:"eventsDigested"`
	EventsAttached     int64 `json:"eventsAttached"`
	EventsUrgent       int64 `json:"eventsUrgent"`
	DshTurnsStarted    int64 `json:"dshTurnsStarted"`
	DeliveryFailed     int64 `json:"deliveryFailed"`
	PendingEvents      int64 `json:"pendingEvents"`
	OldestPendingAgeMs int64 `json:"oldestPendingAgeMs"`
}

type EventStore interface {
	IsAvailable() bool
	GetByEventID(eventID string) (*EventRecord, error)
	InsertIfAbsent(rec EventRecord) (inserted bool, existing *EventRecord, err error)
	ListAll() ([]EventRecord, error)
	ListByThread(threadID string) ([]EventRecord, error)
	UpdateRecords(records []EventRecord) error
	// AtomicClaim conditionally transitions PENDING -> CLAIMED under lock/tx,
	// returning ONLY rows where WHERE state='PENDING' matched (RowsAffected==1).
	AtomicClaim(threadID string, eventIDs []string, claimID, owner string, leaseExpiresAt, now int64) ([]EventRecord, error)
}

const sqliteSchema = `
CREATE TABLE IF NOT EXISTS dsh_trigger_events (
	event_id TEXT PRIMARY KEY,
	thread_id TEXT NOT NULL,
	source TEXT NOT NULL,
	intent TEXT NOT NULL,
	action TEXT NOT NULL,
	priority TEXT NOT NULL,
	payload_text TEXT NOT NULL,
	metadata_json TEXT NOT NULL,
	state TEXT NOT NULL,
	claim_id TEXT,
	claim_owner TEXT,
	lease_expires_at INTEGER,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	deadline_at INTEGER,
	urgent INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_dsh_trigger_events_thread_state ON dsh_trigger_events(thread_id, state, created_at);
`

// SQLiteEventStore stores trigger events in the shared SQLite table.
type SQLiteEventStore struct {
	mu        sync.Mutex
	db        *sql.DB
	available bool
}

func NewSQLiteEventStore(db *sql.DB) *SQLiteEventStore {
	s := &SQLiteEventStore{db: db}
	if db == nil {
		return s
	}
	if _, err := db.Exec(sqliteSchema); err == nil {
		s.available = true
	}
	return s
}

func (s *SQLiteEventStore) IsAvailable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.available && s.db != nil
}

func scanEventRow(scan func(dest ...any) error) (*EventRecord, error) {
	var rec EventRecord
	var claimID, claimOwner sql.NullString
	var leaseExp, deadline sql.NullInt64
	var urgent int
	if err := scan(
		&rec.EventID, &rec.ThreadID, &rec.Source, &rec.Intent, &rec.Action,
		&rec.Priority, &rec.PayloadText, &rec.MetadataJSON, &rec.State,
		&claimID, &claimOwner, &leaseExp, &rec.CreatedAt, &rec.UpdatedAt, &deadline, &urgent,
	); err != nil {
		return nil, err
	}
	if claimID.Valid {
		rec.ClaimID = claimID.String
	}
	if claimOwner.Valid {
		rec.ClaimOwner = claimOwner.String
	}
	if leaseExp.Valid {
		v := leaseExp.Int64
		rec.LeaseExpiresAt = &v
	}
	if deadline.Valid {
		v := deadline.Int64
		rec.DeadlineAt = &v
	}
	rec.Urgent = urgent != 0
	return &rec, nil
}

func (s *SQLiteEventStore) GetByEventID(eventID string) (*EventRecord, error) {
	if !s.IsAvailable() {
		return nil, errors.New("sqlite trigger store unavailable")
	}
	row := s.db.QueryRow(`SELECT event_id, thread_id, source, intent, action, priority, payload_text, metadata_json, state, claim_id, claim_owner, lease_expires_at, created_at, updated_at, deadline_at, urgent FROM dsh_trigger_events WHERE event_id = ?`, eventID)
	rec, err := scanEventRow(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return rec, err
}

func (s *SQLiteEventStore) InsertIfAbsent(rec EventRecord) (bool, *EventRecord, error) {
	if !s.IsAvailable() {
		return false, nil, errors.New("sqlite trigger store unavailable")
	}
	var claimID, claimOwner any
	if rec.ClaimID != "" {
		claimID = rec.ClaimID
	}
	if rec.ClaimOwner != "" {
		claimOwner = rec.ClaimOwner
	}
	var leaseExp, deadline any
	if rec.LeaseExpiresAt != nil {
		leaseExp = *rec.LeaseExpiresAt
	}
	if rec.DeadlineAt != nil {
		deadline = *rec.DeadlineAt
	}
	urgent := 0
	if rec.Urgent {
		urgent = 1
	}
	res, err := s.db.Exec(
		`INSERT OR IGNORE INTO dsh_trigger_events
		(event_id, thread_id, source, intent, action, priority, payload_text, metadata_json, state, claim_id, claim_owner, lease_expires_at, created_at, updated_at, deadline_at, urgent)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.EventID, rec.ThreadID, rec.Source, rec.Intent, string(rec.Action), rec.Priority,
		rec.PayloadText, rec.MetadataJSON, string(rec.State), claimID, claimOwner, leaseExp,
		rec.CreatedAt, rec.UpdatedAt, deadline, urgent,
	)
	if err != nil {
		return false, nil, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		return true, nil, nil
	}
	existing, gerr := s.GetByEventID(rec.EventID)
	return false, existing, gerr
}

func (s *SQLiteEventStore) queryList(query string, args ...any) ([]EventRecord, error) {
	if !s.IsAvailable() {
		return nil, errors.New("sqlite trigger store unavailable")
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventRecord
	for rows.Next() {
		rec, serr := scanEventRow(rows.Scan)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *rec)
	}
	return out, rows.Err()
}

func (s *SQLiteEventStore) ListAll() ([]EventRecord, error) {
	return s.queryList(`SELECT event_id, thread_id, source, intent, action, priority, payload_text, metadata_json, state, claim_id, claim_owner, lease_expires_at, created_at, updated_at, deadline_at, urgent FROM dsh_trigger_events ORDER BY created_at ASC, event_id ASC`)
}

func (s *SQLiteEventStore) ListByThread(threadID string) ([]EventRecord, error) {
	return s.queryList(`SELECT event_id, thread_id, source, intent, action, priority, payload_text, metadata_json, state, claim_id, claim_owner, lease_expires_at, created_at, updated_at, deadline_at, urgent FROM dsh_trigger_events WHERE thread_id = ? ORDER BY created_at ASC, event_id ASC`, threadID)
}

func (s *SQLiteEventStore) UpdateRecords(records []EventRecord) error {
	if !s.IsAvailable() {
		return errors.New("sqlite trigger store unavailable")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`UPDATE dsh_trigger_events SET state = ?, claim_id = ?, claim_owner = ?, lease_expires_at = ?, updated_at = ?, deadline_at = ?, urgent = ? WHERE event_id = ?`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, r := range records {
		var claimID, claimOwner any
		if r.ClaimID != "" {
			claimID = r.ClaimID
		}
		if r.ClaimOwner != "" {
			claimOwner = r.ClaimOwner
		}
		var leaseExp, deadline any
		if r.LeaseExpiresAt != nil {
			leaseExp = *r.LeaseExpiresAt
		}
		if r.DeadlineAt != nil {
			deadline = *r.DeadlineAt
		}
		urgent := 0
		if r.Urgent {
			urgent = 1
		}
		if _, err := stmt.Exec(string(r.State), claimID, claimOwner, leaseExp, r.UpdatedAt, deadline, urgent, r.EventID); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// AtomicClaim executes a single-writer transaction with conditional
// WHERE event_id=? AND state='PENDING' updates checking RowsAffected()==1,
// guaranteeing zero duplicate claims under concurrent workers (P1-2 / Probe C).
func (s *SQLiteEventStore) AtomicClaim(threadID string, eventIDs []string, claimID, owner string, leaseExpiresAt, now int64) ([]EventRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available || s.db == nil {
		return nil, errors.New("sqlite trigger store unavailable")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(
		`SELECT event_id, thread_id, source, intent, action, priority, payload_text, metadata_json, state, claim_id, claim_owner, lease_expires_at, created_at, updated_at, deadline_at, urgent
		 FROM dsh_trigger_events
		 WHERE thread_id = ? AND state = 'PENDING'
		 ORDER BY created_at ASC, event_id ASC`,
		threadID,
	)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	var allowed map[string]bool
	if len(eventIDs) > 0 {
		allowed = make(map[string]bool, len(eventIDs))
		for _, id := range eventIDs {
			allowed[id] = true
		}
	}
	var candidates []EventRecord
	for rows.Next() {
		rec, serr := scanEventRow(rows.Scan)
		if serr != nil {
			rows.Close()
			_ = tx.Rollback()
			return nil, serr
		}
		if allowed != nil && !allowed[rec.EventID] {
			continue
		}
		candidates = append(candidates, *rec)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if len(candidates) == 0 {
		_ = tx.Rollback()
		return nil, nil
	}
	stmt, err := tx.Prepare(
		`UPDATE dsh_trigger_events
		 SET state = 'CLAIMED', claim_id = ?, claim_owner = ?, lease_expires_at = ?, updated_at = ?
		 WHERE event_id = ? AND state = 'PENDING'`,
	)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	defer stmt.Close()
	var claimed []EventRecord
	for _, r := range candidates {
		res, uerr := stmt.Exec(claimID, owner, leaseExpiresAt, now, r.EventID)
		if uerr != nil {
			_ = tx.Rollback()
			return nil, uerr
		}
		if n, _ := res.RowsAffected(); n == 1 {
			r.State = StateClaimed
			r.ClaimID = claimID
			r.ClaimOwner = owner
			expCopy := leaseExpiresAt
			r.LeaseExpiresAt = &expCopy
			r.UpdatedAt = now
			claimed = append(claimed, r)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return claimed, nil
}

// FileEventStore is an atomic JSON-file store (crash-safe rename).
type FileEventStore struct {
	mu        sync.Mutex
	filePath  string
	available bool
}

type fileStoreEnvelope struct {
	SchemaVersion int           `json:"schemaVersion"`
	Events        []EventRecord `json:"events"`
}

func NewFileEventStore(filePath string) *FileEventStore {
	s := &FileEventStore{filePath: filePath}
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return s
	}
	if _, err := os.Stat(filePath); errors.Is(err, os.ErrNotExist) {
		if err := s.writeLocked(map[string]EventRecord{}); err != nil {
			return s
		}
	} else if _, err := s.readLocked(); err != nil {
		return s
	}
	s.available = true
	return s
}

func (s *FileEventStore) IsAvailable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.available
}

func (s *FileEventStore) readLocked() (map[string]EventRecord, error) {
	b, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]EventRecord{}, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return map[string]EventRecord{}, nil
	}
	var env fileStoreEnvelope
	if err := json.Unmarshal(b, &env); err != nil {
		return nil, err
	}
	out := make(map[string]EventRecord, len(env.Events))
	for _, e := range env.Events {
		if e.EventID != "" {
			out[e.EventID] = e
		}
	}
	return out, nil
}

func (s *FileEventStore) writeLocked(m map[string]EventRecord) error {
	list := make([]EventRecord, 0, len(m))
	for _, v := range m {
		list = append(list, v)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].CreatedAt != list[j].CreatedAt {
			return list[i].CreatedAt < list[j].CreatedAt
		}
		return list[i].EventID < list[j].EventID
	})
	b, err := json.Marshal(fileStoreEnvelope{SchemaVersion: 1, Events: list})
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d.%d", s.filePath, os.Getpid(), time.Now().UnixNano())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, s.filePath)
}

func (s *FileEventStore) GetByEventID(eventID string) (*EventRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available {
		return nil, errors.New("file trigger store unavailable")
	}
	m, err := s.readLocked()
	if err != nil {
		s.available = false
		return nil, err
	}
	r, ok := m[eventID]
	if !ok {
		return nil, nil
	}
	return &r, nil
}

func (s *FileEventStore) InsertIfAbsent(rec EventRecord) (bool, *EventRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available {
		return false, nil, errors.New("file trigger store unavailable")
	}
	m, err := s.readLocked()
	if err != nil {
		s.available = false
		return false, nil, err
	}
	if ex, ok := m[rec.EventID]; ok {
		return false, &ex, nil
	}
	m[rec.EventID] = rec
	if err := s.writeLocked(m); err != nil {
		s.available = false
		return false, nil, err
	}
	return true, nil, nil
}

func (s *FileEventStore) ListAll() ([]EventRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available {
		return nil, errors.New("file trigger store unavailable")
	}
	m, err := s.readLocked()
	if err != nil {
		s.available = false
		return nil, err
	}
	out := make([]EventRecord, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].EventID < out[j].EventID
	})
	return out, nil
}

func (s *FileEventStore) ListByThread(threadID string) ([]EventRecord, error) {
	all, err := s.ListAll()
	if err != nil {
		return nil, err
	}
	var out []EventRecord
	for _, r := range all {
		if r.ThreadID == threadID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *FileEventStore) UpdateRecords(records []EventRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available {
		return errors.New("file trigger store unavailable")
	}
	m, err := s.readLocked()
	if err != nil {
		s.available = false
		return err
	}
	for _, r := range records {
		m[r.EventID] = r
	}
	if err := s.writeLocked(m); err != nil {
		s.available = false
		return err
	}
	return nil
}

func (s *FileEventStore) AtomicClaim(threadID string, eventIDs []string, claimID, owner string, leaseExpiresAt, now int64) ([]EventRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available {
		return nil, errors.New("file trigger store unavailable")
	}
	m, err := s.readLocked()
	if err != nil {
		s.available = false
		return nil, err
	}
	var allowed map[string]bool
	if len(eventIDs) > 0 {
		allowed = make(map[string]bool, len(eventIDs))
		for _, id := range eventIDs {
			allowed[id] = true
		}
	}
	var candidates []EventRecord
	for _, r := range m {
		if r.ThreadID != threadID || r.State != StatePending {
			continue
		}
		if allowed != nil && !allowed[r.EventID] {
			continue
		}
		candidates = append(candidates, r)
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].CreatedAt != candidates[j].CreatedAt {
			return candidates[i].CreatedAt < candidates[j].CreatedAt
		}
		return candidates[i].EventID < candidates[j].EventID
	})
	claimed := make([]EventRecord, len(candidates))
	for i, r := range candidates {
		r.State = StateClaimed
		r.ClaimID = claimID
		r.ClaimOwner = owner
		expCopy := leaseExpiresAt
		r.LeaseExpiresAt = &expCopy
		r.UpdatedAt = now
		m[r.EventID] = r
		claimed[i] = r
	}
	if err := s.writeLocked(m); err != nil {
		s.available = false
		return nil, err
	}
	return claimed, nil
}

// BuildDeterministicDigest builds a deterministic, zero-LLM summary preserving
// every source eventId (exact parity with buildDeterministicDigest in Node).
func BuildDeterministicDigest(events []EventRecord) string {
	if len(events) == 0 {
		return ""
	}
	ids := make([]string, 0, len(events))
	for _, e := range events {
		ids = append(ids, e.EventID)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<trigger_digest count=\"%d\" source_event_ids=\"%s\">\n", len(events), strings.Join(ids, ","))
	for _, e := range events {
		txt := strings.TrimSpace(e.PayloadText)
		if r := []rune(txt); len(r) > 600 {
			txt = string(r[:600])
		}
		urg := ""
		if e.Urgent {
			urg = "/URGENT"
		}
		fmt.Fprintf(&b, "- [%s] (%s/%s%s): %s\n", e.EventID, e.Source, e.Intent, urg, txt)
	}
	b.WriteString("</trigger_digest>")
	return b.String()
}

var safeLogID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

func sanitizeLogID(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "none"
	}
	if safeLogID.MatchString(t) {
		return t
	}
	return "redacted"
}

// FormatTriggerLog formats a single sanitized [ACP.Trigger] line (zero prompts/secrets).
func FormatTriggerLog(eventID, threadID string, dec TriggerDecision, m Metrics) string {
	payload := struct {
		EventID            string `json:"eventId"`
		ThreadID           string `json:"threadId"`
		Mode               Mode   `json:"mode"`
		Action             Action `json:"action"`
		Rule               int    `json:"rule"`
		Reason             string `json:"reason"`
		Enforced           bool   `json:"enforced"`
		EventsReceived     int64  `json:"eventsReceived"`
		EventsDeduplicated int64  `json:"eventsDeduplicated"`
		EventsDeferred     int64  `json:"eventsDeferred"`
		EventsDigested     int64  `json:"eventsDigested"`
		EventsAttached     int64  `json:"eventsAttached"`
		EventsUrgent       int64  `json:"eventsUrgent"`
		DshTurnsStarted    int64  `json:"dshTurnsStarted"`
		DeliveryFailed     int64  `json:"deliveryFailed"`
		PendingEvents      int64  `json:"pendingEvents"`
		OldestPendingAgeMs int64  `json:"oldestPendingAgeMs"`
	}{
		EventID:            sanitizeLogID(eventID),
		ThreadID:           sanitizeLogID(threadID),
		Mode:               dec.Mode,
		Action:             dec.Action,
		Rule:               dec.Rule,
		Reason:             dec.Reason,
		Enforced:           dec.Enforced,
		EventsReceived:     m.EventsReceived,
		EventsDeduplicated: m.EventsDeduplicated,
		EventsDeferred:     m.EventsDeferred,
		EventsDigested:     m.EventsDigested,
		EventsAttached:     m.EventsAttached,
		EventsUrgent:       m.EventsUrgent,
		DshTurnsStarted:    m.DshTurnsStarted,
		DeliveryFailed:     m.DeliveryFailed,
		PendingEvents:      m.PendingEvents,
		OldestPendingAgeMs: m.OldestPendingAgeMs,
	}
	b, _ := json.Marshal(payload)
	return "[ACP.Trigger] " + string(b)
}

type QueueOptions struct {
	Owner          string
	Clock          func() int64
	DefaultLeaseMs int64
	Log            func(line string)
}

// DeliveryQueue implements the zero-loss trigger isolation state machine in Go.
type DeliveryQueue struct {
	mu             sync.Mutex
	store          EventStore
	owner          string
	clock          func() int64
	defaultLeaseMs int64
	logFn          func(line string)
	claimSeq       int64

	eventsReceived     int64
	eventsDeduplicated int64
	eventsDeferred     int64
	eventsDigested     int64
	eventsAttached     int64
	eventsUrgent       int64
	dshTurnsStarted    int64
	deliveryFailed     int64

	externalOwned map[string]struct{}
}

func NewDeliveryQueue(store EventStore, opts QueueOptions) *DeliveryQueue {
	owner := opts.Owner
	if owner == "" {
		owner = "go"
	}
	clk := opts.Clock
	if clk == nil {
		clk = func() int64 { return time.Now().UnixMilli() }
	}
	lease := opts.DefaultLeaseMs
	if lease <= 0 {
		lease = 60_000
	}
	logFn := opts.Log
	if logFn == nil {
		logFn = func(line string) { log.Print(line) }
	}
	return &DeliveryQueue{
		store:          store,
		owner:          owner,
		clock:          clk,
		defaultLeaseMs: lease,
		logFn:          logFn,
		externalOwned:  map[string]struct{}{},
	}
}

func (q *DeliveryQueue) IsStorageAvailable() bool {
	return q != nil && q.store != nil && q.store.IsAvailable()
}

// MarkExternalOwnerHandled records a verified cross-bridge eventId owned by
// the peer runtime so Go never double-dispatches or double-ACKs it (P0-45 / V19).
func (q *DeliveryQueue) MarkExternalOwnerHandled(eventID string) bool {
	if eventID == "" {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, dup := q.externalOwned[eventID]; dup {
		q.eventsDeduplicated++
		return false
	}
	if len(q.externalOwned) > 4096 {
		for k := range q.externalOwned {
			delete(q.externalOwned, k)
			break
		}
	}
	q.externalOwned[eventID] = struct{}{}
	return true
}

func (q *DeliveryQueue) RecordObservation(eventID, threadID string, dec TriggerDecision) {
	q.mu.Lock()
	q.eventsReceived++
	switch dec.Action {
	case ActionDefer:
		q.eventsDeferred++
	case ActionDigest:
		q.eventsDigested++
	case ActionAttachNext:
		q.eventsAttached++
	case ActionWakeNow:
		if dec.Rule == 3 {
			q.eventsUrgent++
		}
	}
	q.mu.Unlock()
	q.logFn(FormatTriggerLog(eventID, threadID, dec, q.Metrics()))
}

func (q *DeliveryQueue) Enqueue(in EnqueueInput) EnqueueOutcome {
	if !q.IsStorageAvailable() {
		return EnqueueOutcome{EventID: in.EventID, StorageError: true}
	}
	q.mu.Lock()
	if _, dup := q.externalOwned[in.EventID]; dup {
		q.eventsDeduplicated++
		q.mu.Unlock()
		return EnqueueOutcome{Deduplicated: true, EventID: in.EventID, State: StateAcked}
	}
	q.mu.Unlock()

	now := q.clock()
	prio := in.Priority
	if prio == "" {
		prio = "normal"
	}
	metaJSON := "{}"
	if in.Metadata != nil {
		if b, err := json.Marshal(in.Metadata); err == nil {
			metaJSON = string(b)
		}
	}
	rec := EventRecord{
		EventID:      in.EventID,
		ThreadID:     in.ThreadID,
		Source:       in.Source,
		Intent:       in.Intent,
		Action:       in.Action,
		Priority:     prio,
		PayloadText:  in.PayloadText,
		MetadataJSON: metaJSON,
		State:        StatePending,
		CreatedAt:    now,
		UpdatedAt:    now,
		DeadlineAt:   in.DeadlineAt,
		Urgent:       in.Urgent || prio == "urgent",
	}
	inserted, existing, err := q.store.InsertIfAbsent(rec)
	if err != nil {
		return EnqueueOutcome{EventID: in.EventID, StorageError: true}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if !inserted {
		q.eventsDeduplicated++
		st := StatePending
		if existing != nil {
			st = existing.State
		}
		return EnqueueOutcome{Deduplicated: true, EventID: in.EventID, State: st}
	}
	q.eventsReceived++
	if rec.Urgent {
		q.eventsUrgent++
	}
	switch rec.Action {
	case ActionDefer:
		q.eventsDeferred++
	case ActionDigest:
		q.eventsDigested++
	case ActionAttachNext:
		q.eventsAttached++
	}
	return EnqueueOutcome{Persisted: true, EventID: in.EventID, State: StatePending}
}

func (q *DeliveryQueue) ReclaimExpiredLeases(nowMs int64) int {
	if !q.IsStorageAvailable() {
		return 0
	}
	all, err := q.store.ListAll()
	if err != nil {
		return 0
	}
	var expired []EventRecord
	for _, r := range all {
		if (r.State == StateClaimed || r.State == StateAttached || r.State == StateStarted) &&
			r.LeaseExpiresAt != nil && *r.LeaseExpiresAt <= nowMs {
			r.State = StatePending
			r.ClaimID = ""
			r.ClaimOwner = ""
			r.LeaseExpiresAt = nil
			r.UpdatedAt = nowMs
			expired = append(expired, r)
		}
	}
	if len(expired) > 0 {
		if err := q.store.UpdateRecords(expired); err != nil {
			return 0
		}
	}
	return len(expired)
}

func (q *DeliveryQueue) IsThreadDue(threadID string, cfg Config) bool {
	if !q.IsStorageAvailable() {
		return false
	}
	now := q.clock()
	q.ReclaimExpiredLeases(now)
	list, err := q.store.ListByThread(threadID)
	if err != nil {
		return false
	}
	var pending []EventRecord
	for _, r := range list {
		if r.State == StatePending {
			pending = append(pending, r)
		}
	}
	if len(pending) == 0 {
		return false
	}
	if cfg.Mode == ModeOff {
		return true // safe drain on rollback (P0-35 / V20)
	}
	digestWin := cfg.DigestWindowMs
	if digestWin <= 0 {
		digestWin = DefaultDigestWindowSeconds * 1000
	}
	maxDelay := cfg.MaxDelayMs
	if maxDelay <= 0 {
		maxDelay = DefaultMaxDelaySeconds * 1000
	}
	oldest := pending[0].CreatedAt
	hasDigestOrDefer := false
	for _, r := range pending {
		if r.Urgent || r.Action == ActionWakeNow || r.Action == ActionPass {
			return true
		}
		if r.DeadlineAt != nil && *r.DeadlineAt <= now {
			return true
		}
		if r.CreatedAt < oldest {
			oldest = r.CreatedAt
		}
		if r.Action == ActionDigest || r.Action == ActionDefer {
			hasDigestOrDefer = true
		}
	}
	if now-oldest >= maxDelay {
		return true
	}
	if hasDigestOrDefer && now-oldest >= digestWin {
		return true
	}
	return false
}

// DueThreads returns all thread IDs whose pending queue is due right now.
func (q *DeliveryQueue) DueThreads(cfg Config) []string {
	if !q.IsStorageAvailable() {
		return nil
	}
	now := q.clock()
	q.ReclaimExpiredLeases(now)
	all, err := q.store.ListAll()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var threads []string
	for _, r := range all {
		if r.State != StatePending || seen[r.ThreadID] {
			continue
		}
		seen[r.ThreadID] = true
		if q.IsThreadDue(r.ThreadID, cfg) {
			threads = append(threads, r.ThreadID)
		}
	}
	return threads
}

func (q *DeliveryQueue) Claim(threadID string, eventIDs []string, leaseMs int64) *ClaimBatch {
	if !q.IsStorageAvailable() {
		return nil
	}
	now := q.clock()
	q.ReclaimExpiredLeases(now)
	q.mu.Lock()
	q.claimSeq++
	seq := q.claimSeq
	q.mu.Unlock()
	if leaseMs <= 0 {
		leaseMs = q.defaultLeaseMs
	}
	claimID := fmt.Sprintf("tc-%s-%d-%d", q.owner, now, seq)
	exp := now + leaseMs
	claimed, err := q.store.AtomicClaim(threadID, eventIDs, claimID, q.owner, exp, now)
	if err != nil || len(claimed) == 0 {
		return nil
	}
	ids := make([]string, len(claimed))
	urgent := false
	for i, r := range claimed {
		ids[i] = r.EventID
		if r.Urgent || r.Action == ActionWakeNow {
			urgent = true
		}
	}
	return &ClaimBatch{
		ClaimID:        claimID,
		ThreadID:       threadID,
		Events:         claimed,
		SourceEventIDs: ids,
		Urgent:         urgent,
		LeaseExpiresAt: exp,
		DigestText:     BuildDeterministicDigest(claimed),
	}
}

func (q *DeliveryQueue) MarkInFlight(claimID string, state EventState) bool {
	if !q.IsStorageAvailable() || claimID == "" || (state != StateStarted && state != StateAttached) {
		return false
	}
	now := q.clock()
	all, err := q.store.ListAll()
	if err != nil {
		return false
	}
	var matched []EventRecord
	for _, r := range all {
		if r.ClaimID == claimID && r.State == StateClaimed {
			r.State = state
			r.UpdatedAt = now
			matched = append(matched, r)
		}
	}
	if len(matched) == 0 {
		return false
	}
	return q.store.UpdateRecords(matched) == nil
}

func (q *DeliveryQueue) Ack(claimID string, result AckResult) (acked int, released int) {
	if !q.IsStorageAvailable() || claimID == "" {
		return 0, 0
	}
	now := q.clock()
	all, err := q.store.ListAll()
	if err != nil {
		return 0, 0
	}
	var matched []EventRecord
	for _, r := range all {
		if r.ClaimID == claimID && (r.State == StateClaimed || r.State == StateAttached || r.State == StateStarted) {
			matched = append(matched, r)
		}
	}
	if len(matched) == 0 {
		return 0, 0
	}
	if result == AckStarted || result == AckAttached || result == AckDelivered {
		for i := range matched {
			matched[i].State = StateAcked
			matched[i].LeaseExpiresAt = nil
			matched[i].UpdatedAt = now
		}
		if err := q.store.UpdateRecords(matched); err != nil {
			return 0, 0
		}
		if result == AckStarted {
			q.mu.Lock()
			q.dshTurnsStarted++
			q.mu.Unlock()
		}
		return len(matched), 0
	}
	for i := range matched {
		matched[i].State = StatePending
		matched[i].ClaimID = ""
		matched[i].ClaimOwner = ""
		matched[i].LeaseExpiresAt = nil
		matched[i].UpdatedAt = now
	}
	if err := q.store.UpdateRecords(matched); err != nil {
		return 0, 0
	}
	if result == AckFailed {
		q.mu.Lock()
		q.deliveryFailed++
		q.mu.Unlock()
	}
	return 0, len(matched)
}

func (q *DeliveryQueue) InspectEvent(eventID string) *EventRecord {
	if !q.IsStorageAvailable() {
		return nil
	}
	r, err := q.store.GetByEventID(eventID)
	if err != nil {
		return nil
	}
	return r
}

func (q *DeliveryQueue) ListPending(threadID string) []EventRecord {
	if !q.IsStorageAvailable() {
		return nil
	}
	var list []EventRecord
	var err error
	if threadID != "" {
		list, err = q.store.ListByThread(threadID)
	} else {
		list, err = q.store.ListAll()
	}
	if err != nil {
		return nil
	}
	var out []EventRecord
	for _, r := range list {
		if r.State == StatePending {
			out = append(out, r)
		}
	}
	return out
}

func (q *DeliveryQueue) Metrics() Metrics {
	now := q.clock()
	q.mu.Lock()
	m := Metrics{
		EventsReceived:     q.eventsReceived,
		EventsDeduplicated: q.eventsDeduplicated,
		EventsDeferred:     q.eventsDeferred,
		EventsDigested:     q.eventsDigested,
		EventsAttached:     q.eventsAttached,
		EventsUrgent:       q.eventsUrgent,
		DshTurnsStarted:    q.dshTurnsStarted,
		DeliveryFailed:     q.deliveryFailed,
	}
	q.mu.Unlock()
	if q.IsStorageAvailable() {
		if all, err := q.store.ListAll(); err == nil {
			var oldest int64
			for _, r := range all {
				if r.State != StatePending {
					continue
				}
				m.PendingEvents++
				if oldest == 0 || r.CreatedAt < oldest {
					oldest = r.CreatedAt
				}
			}
			if m.PendingEvents > 0 && now > oldest {
				m.OldestPendingAgeMs = now - oldest
			}
		}
	}
	return m
}
