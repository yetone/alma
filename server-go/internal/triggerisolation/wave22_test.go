package triggerisolation

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/alma/server-go/internal/store"
)

type wave22Vectors struct {
	Sentinels    map[string]string `json:"sentinels"`
	BridgeSecret string            `json:"bridgeSecret"`
	PolicyCases  []struct {
		Name             string       `json:"name"`
		Input            TriggerInput `json:"input"`
		ExpectedAction   Action       `json:"expectedAction"`
		ExpectedRule     int          `json:"expectedRule"`
		ExpectedEnforced bool         `json:"expectedEnforced"`
	} `json:"policyCases"`
	V13 struct {
		ThreadID       string `json:"threadId"`
		EventCount     int    `json:"eventCount"`
		DigestWindowMs int64  `json:"digestWindowMs"`
		MaxDelayMs     int64  `json:"maxDelayMs"`
		StepMs         int64  `json:"stepMs"`
	} `json:"v13_batch_20_reports"`
	V14 struct {
		ThreadID       string `json:"threadId"`
		NormalCount    int    `json:"normalCount"`
		UrgentEventID  string `json:"urgentEventId"`
		DigestWindowMs int64  `json:"digestWindowMs"`
	} `json:"v14_urgent_breaks_window"`
	V15 struct {
		ThreadID string `json:"threadId"`
		EventID  string `json:"eventId"`
		LeaseMs  int64  `json:"leaseMs"`
	} `json:"v15_crash_lease_recovery"`
	V16 struct {
		ThreadID string `json:"threadId"`
		EventID  string `json:"eventId"`
	} `json:"v16_busy_fail_cancel_no_ack"`
	V19 struct {
		ThreadID string `json:"threadId"`
		EventID  string `json:"eventId"`
		Resends  int    `json:"resends"`
	} `json:"v19_bridge_dedupe_and_anti_forge"`
	V20 struct {
		ThreadID string   `json:"threadId"`
		EventIDs []string `json:"eventIds"`
	} `json:"v20_mode_switch_enforce_to_off"`
}

func loadWave22Vectors(t *testing.T) wave22Vectors {
	t.Helper()
	p := filepath.Join("..", "..", "..", "shared", "testdata", "dsh-acp-wave22-vectors.json")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read wave22 vectors: %v", err)
	}
	var v wave22Vectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("parse wave22 vectors: %v", err)
	}
	return v
}

func TestWave22SharedPolicyVectorsParity(t *testing.T) {
	v := loadWave22Vectors(t)
	for _, tc := range v.PolicyCases {
		t.Run(tc.Name, func(t *testing.T) {
			dec := DecideTrigger(tc.Input)
			if dec.Action != tc.ExpectedAction || dec.Rule != tc.ExpectedRule || dec.Enforced != tc.ExpectedEnforced {
				t.Fatalf("%s: got %+v want action=%s rule=%d enforced=%v", tc.Name, dec, tc.ExpectedAction, tc.ExpectedRule, tc.ExpectedEnforced)
			}
		})
	}

	// Config defaults & overrides
	def := ReadConfigFromSettings(nil)
	if def.Mode != ModeShadow || def.DigestWindowMs != 120_000 || def.MaxDelayMs != 600_000 {
		t.Fatalf("default config mismatch: %+v", def)
	}
	custom := ReadConfigFromSettings([]byte(`{"chat":{"dshTriggerIsolation":"enforce","dshTriggerDigestWindowSeconds":90,"dshTriggerMaxDelaySeconds":300}}`))
	if custom.Mode != ModeEnforce || custom.DigestWindowMs != 90_000 || custom.MaxDelayMs != 300_000 {
		t.Fatalf("custom config mismatch: %+v", custom)
	}
}

func TestWave22DeliveryQueueVectors_SQLiteAndFile(t *testing.T) {
	v := loadWave22Vectors(t)
	noopLog := func(string) {}

	backends := []struct {
		name  string
		mk    func(t *testing.T) (EventStore, func() EventStore)
	}{
		{
			name: "sqlite",
			mk: func(t *testing.T) (EventStore, func() EventStore) {
				dbPath := filepath.Join(t.TempDir(), "trigger.db")
				open := func() EventStore {
					db, err := store.Open(dbPath)
					if err != nil {
						t.Fatalf("open sqlite: %v", err)
					}
					t.Cleanup(func() { _ = db.Close() })
					return NewSQLiteEventStore(db)
				}
				return open(), open
			},
		},
		{
			name: "file",
			mk: func(t *testing.T) (EventStore, func() EventStore) {
				fp := filepath.Join(t.TempDir(), "trigger.json")
				open := func() EventStore { return NewFileEventStore(fp) }
				return open(), open
			},
		},
	}

	for _, be := range backends {
		t.Run(be.name, func(t *testing.T) {
			t.Run("V13_P0_28_29_40_20_reports_120s_window", func(t *testing.T) {
				st, _ := be.mk(t)
				var now int64 = 1_000_000
				q := NewDeliveryQueue(st, QueueOptions{Owner: "go", Clock: func() int64 { return now }, Log: noopLog})
				cfg := Config{Mode: ModeEnforce, DigestWindowMs: v.V13.DigestWindowMs, MaxDelayMs: v.V13.MaxDelayMs}

				wantIDs := make([]string, 0, v.V13.EventCount)
				wakeups := 0
				for i := 0; i < v.V13.EventCount; i++ {
					id := "ev-v13-" + string(rune('a'+i))
					wantIDs = append(wantIDs, id)
					res := q.Enqueue(EnqueueInput{
						EventID: id, ThreadID: v.V13.ThreadID, Source: "lead-report",
						Intent: "completion", Action: ActionDigest, PayloadText: "done",
					})
					if !res.Persisted {
						t.Fatalf("enqueue %s failed: %+v", id, res)
					}
					if q.IsThreadDue(v.V13.ThreadID, cfg) {
						wakeups++
					}
					now += v.V13.StepMs
				}
				if wakeups != 0 {
					t.Fatalf("P0-28: expected 0 wakeups in 120s window, got %d", wakeups)
				}
				now = 1_000_000 + v.V13.DigestWindowMs
				if !q.IsThreadDue(v.V13.ThreadID, cfg) {
					t.Fatalf("P0-29: expected due after 120s window")
				}
				batch := q.Claim(v.V13.ThreadID, nil, 60_000)
				if batch == nil || len(batch.SourceEventIDs) != v.V13.EventCount {
					t.Fatalf("P0-29: expected 20 source IDs in batch, got %+v", batch)
				}
				for _, id := range wantIDs {
					if !strings.Contains(batch.DigestText, id) {
						t.Fatalf("digest missing source eventId %s", id)
					}
				}
				q.MarkInFlight(batch.ClaimID, StateStarted)
				acked, released := q.Ack(batch.ClaimID, AckStarted)
				if acked != v.V13.EventCount || released != 0 {
					t.Fatalf("ack mismatch: %d %d", acked, released)
				}
				if q.Metrics().DshTurnsStarted != 1 || q.Metrics().PendingEvents != 0 {
					t.Fatalf("metrics mismatch: %+v", q.Metrics())
				}
			})

			t.Run("V14_P0_27_30_urgent_breaks_window", func(t *testing.T) {
				st, _ := be.mk(t)
				var now int64 = 2_000_000
				q := NewDeliveryQueue(st, QueueOptions{Owner: "go", Clock: func() int64 { return now }, Log: noopLog})
				cfg := Config{Mode: ModeEnforce, DigestWindowMs: v.V14.DigestWindowMs, MaxDelayMs: 600_000}

				for i := 0; i < v.V14.NormalCount; i++ {
					q.Enqueue(EnqueueInput{
						EventID: "norm-" + string(rune('0'+i)), ThreadID: v.V14.ThreadID,
						Source: "lead-report", Intent: "completion", Action: ActionDigest, PayloadText: "ok",
					})
				}
				now += 10_000
				if q.IsThreadDue(v.V14.ThreadID, cfg) {
					t.Fatalf("should still wait inside window before urgent arrives")
				}
				q.Enqueue(EnqueueInput{
					EventID: v.V14.UrgentEventID, ThreadID: v.V14.ThreadID,
					Source: "lead-report", Intent: "needs_you", Action: ActionWakeNow,
					Priority: "urgent", Urgent: true, PayloadText: "needs approval",
				})
				if !q.IsThreadDue(v.V14.ThreadID, cfg) {
					t.Fatalf("P0-30: urgent event must break digest window immediately")
				}
			})

			t.Run("V15_P0_33_39_crash_recovery_after_lease_expiry", func(t *testing.T) {
				st1, reopen := be.mk(t)
				var now int64 = 3_000_000
				q1 := NewDeliveryQueue(st1, QueueOptions{Owner: "go", Clock: func() int64 { return now }, Log: noopLog})
				q1.Enqueue(EnqueueInput{
					EventID: v.V15.EventID, ThreadID: v.V15.ThreadID, Source: "lead-report",
					Intent: "needs_you", Action: ActionWakeNow, Urgent: true, PayloadText: "blocked",
				})
				c1 := q1.Claim(v.V15.ThreadID, nil, v.V15.LeaseMs)
				if c1 == nil {
					t.Fatalf("initial claim failed")
				}
				q1.MarkInFlight(c1.ClaimID, StateStarted)

				// Simulated crash & restart from durable store
				now += v.V15.LeaseMs - 1
				q2 := NewDeliveryQueue(reopen(), QueueOptions{Owner: "go", Clock: func() int64 { return now }, Log: noopLog})
				if n := q2.ReclaimExpiredLeases(now); n != 0 {
					t.Fatalf("reclaimed unexpired lease: %d", n)
				}
				if q2.Claim(v.V15.ThreadID, nil, v.V15.LeaseMs) != nil {
					t.Fatalf("claimed unexpired event")
				}
				now += 2
				if n := q2.ReclaimExpiredLeases(now); n != 1 {
					t.Fatalf("expected 1 reclaimed lease after expiry, got %d", n)
				}
				c2 := q2.Claim(v.V15.ThreadID, nil, v.V15.LeaseMs)
				if c2 == nil || len(c2.SourceEventIDs) != 1 || c2.SourceEventIDs[0] != v.V15.EventID {
					t.Fatalf("failed to reclaim after crash: %+v", c2)
				}
				q2.Ack(c2.ClaimID, AckStarted)
				if rec := q2.InspectEvent(v.V15.EventID); rec == nil || rec.State != StateAcked {
					t.Fatalf("expected ACKED after recovery, got %+v", rec)
				}
			})

			t.Run("V16_P0_32_busy_fail_cancel_never_ack", func(t *testing.T) {
				st, _ := be.mk(t)
				var now int64 = 4_000_000
				q := NewDeliveryQueue(st, QueueOptions{Owner: "go", Clock: func() int64 { return now }, Log: noopLog})
				q.Enqueue(EnqueueInput{
					EventID: v.V16.EventID, ThreadID: v.V16.ThreadID, Source: "lead-report",
					Intent: "completion", Action: ActionDigest, PayloadText: "report",
				})
				for _, res := range []AckResult{AckBusy, AckFailed, AckCancelled} {
					b := q.Claim(v.V16.ThreadID, nil, 30_000)
					if b == nil {
						t.Fatalf("expected claimable before %s", res)
					}
					acked, rel := q.Ack(b.ClaimID, res)
					if acked != 0 || rel != 1 {
						t.Fatalf("P0-32: %s must release not ack: %d %d", res, acked, rel)
					}
					if q.InspectEvent(v.V16.EventID).State != StatePending {
						t.Fatalf("P0-32: expected PENDING after %s", res)
					}
					now += 1000
				}
			})

			t.Run("V19_V20_P0_31_35_45_dedupe_hmac_and_off_drain", func(t *testing.T) {
				st, _ := be.mk(t)
				var now int64 = 5_000_000
				q := NewDeliveryQueue(st, QueueOptions{Owner: "go", Clock: func() int64 { return now }, Log: noopLog})

				// P0-31: 10 resends -> 1 logical persistence
				persisted := 0
				for i := 0; i < v.V19.Resends; i++ {
					r := q.Enqueue(EnqueueInput{
						EventID: v.V19.EventID, ThreadID: v.V19.ThreadID, Source: "lead-report",
						Intent: "completion", Action: ActionDigest, PayloadText: "dup",
					})
					if r.Persisted {
						persisted++
					}
				}
				if persisted != 1 || q.Metrics().EventsDeduplicated != int64(v.V19.Resends-1) {
					t.Fatalf("P0-31 dedupe failed: persisted=%d metrics=%+v", persisted, q.Metrics())
				}

				// P0-45 / V19: valid HMAC vs forged HMAC
				stamp := SignBridgeStamp(v.BridgeSecret, "node", v.V19.EventID, "tc-1", ActionWakeNow)
				if !VerifyBridgeStamp(v.BridgeSecret, stamp) {
					t.Fatalf("valid bridge stamp rejected")
				}
				forged := *stamp
				forged.Decision = ActionPass
				if VerifyBridgeStamp(v.BridgeSecret, &forged) {
					t.Fatalf("tampered bridge stamp accepted!")
				}
				if VerifyBridgeStamp("wrong-secret", stamp) {
					t.Fatalf("wrong secret accepted!")
				}

				// V20 / P0-35: enforce -> off drains existing pending safely without dropping
				for _, id := range v.V20.EventIDs {
					q.Enqueue(EnqueueInput{
						EventID: id, ThreadID: v.V20.ThreadID, Source: "lead-report",
						Intent: "completion", Action: ActionDigest, PayloadText: "pending",
					})
				}
				if !q.IsThreadDue(v.V20.ThreadID, Config{Mode: ModeOff}) {
					t.Fatalf("V20: mode=off must allow draining existing pending events")
				}
				drained := q.Claim(v.V20.ThreadID, nil, 30_000)
				if drained == nil || len(drained.SourceEventIDs) != len(v.V20.EventIDs) {
					t.Fatalf("V20 drain lost events: %+v", drained)
				}
				q.Ack(drained.ClaimID, AckDelivered)

				// Sanitized log leaks 0 secret sentinels
				dec := DecideTrigger(TriggerInput{Profile: "dsh", Mode: ModeShadow, Source: "lead-report", Automated: true, Intent: "completion"})
				line := FormatTriggerLog("bad "+v.Sentinels["secretToken"], "th "+v.Sentinels["bearerHeader"], dec, q.Metrics())
				if !strings.HasPrefix(line, "[ACP.Trigger] ") {
					t.Fatalf("unexpected log prefix: %s", line)
				}
				for k, sec := range v.Sentinels {
					if strings.Contains(line, sec) {
						t.Fatalf("sentinel %s leaked in trigger log: %s", k, line)
					}
				}
			})
		})
	}
}

// TestWave22ProbeC_SQLiteConcurrentAtomicClaim_ZeroDuplicates reproduces Probe C:
// 200 PENDING events raced by 4 concurrent workers MUST yield exactly 200 total
// unique claims and 0 duplicates (P1-2).
func TestWave22ProbeC_SQLiteConcurrentAtomicClaim_ZeroDuplicates(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "probe_c.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := NewSQLiteEventStore(db)
	var now int64 = 10_000_000
	q := NewDeliveryQueue(st, QueueOptions{Owner: "go", Clock: func() int64 { return now }, Log: func(string) {}})

	const totalEvents = 200
	const workers = 4
	for i := 0; i < totalEvents; i++ {
		res := q.Enqueue(EnqueueInput{
			EventID:     fmt.Sprintf("probe-c-ev-%03d", i),
			ThreadID:    fmt.Sprintf("th-c-%d", i%10),
			Source:      "lead-report",
			Intent:      "completion",
			Action:      ActionDigest,
			PayloadText: "concurrent probe",
		})
		if !res.Persisted {
			t.Fatalf("enqueue %d failed", i)
		}
	}

	var mu sync.Mutex
	seen := map[string]int{}
	totalClaimed := 0
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerIdx int) {
			defer wg.Done()
			for round := 0; round < 20; round++ {
				tid := fmt.Sprintf("th-c-%d", (workerIdx+round)%10)
				b := q.Claim(tid, nil, 60_000)
				if b == nil {
					continue
				}
				mu.Lock()
				for _, id := range b.SourceEventIDs {
					seen[id]++
					totalClaimed++
				}
				mu.Unlock()
			}
		}(w)
	}
	wg.Wait()

	dups := 0
	for id, cnt := range seen {
		if cnt > 1 {
			dups += cnt - 1
			t.Errorf("duplicate claim for %s: %d times", id, cnt)
		}
	}
	if totalClaimed != totalEvents || len(seen) != totalEvents || dups != 0 {
		t.Fatalf("Probe C failed: totalClaimed=%d unique=%d dups=%d (want %d/%d/0)", totalClaimed, len(seen), dups, totalEvents, totalEvents)
	}
}
