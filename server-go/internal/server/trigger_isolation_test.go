package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/ai/providerutils"
	"github.com/yetone/alma/server-go/internal/agentprofile"
	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/lead"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/triggerisolation"
	"github.com/yetone/alma/server-go/internal/turnprep"
	"github.com/yetone/alma/server-go/internal/turns"
)

func setupTriggerGateDB(t *testing.T, mode string, acpCommand string) (*sql.DB, *Server) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "gate.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`
		CREATE TABLE providers (id TEXT PRIMARY KEY, name TEXT, type TEXT, acp_command TEXT, enabled INTEGER, created_at TEXT, updated_at TEXT);
		CREATE TABLE chat_threads (id TEXT PRIMARY KEY, title TEXT, model TEXT, created_at TEXT, updated_at TEXT);
		CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT, updated_at TEXT);
	`)
	if err != nil {
		t.Fatalf("create tables: %v", err)
	}
	_, err = db.Exec(`INSERT INTO providers (id, name, type, acp_command, enabled, created_at, updated_at) VALUES ('prov1', 'Agent', 'acp', ?, 1, '2026-01-01', '2026-01-01')`, acpCommand)
	if err != nil {
		t.Fatalf("insert provider: %v", err)
	}
	_, err = db.Exec(`INSERT INTO chat_threads (id, title, model, created_at, updated_at) VALUES ('th-gate', 'Gate Thread', 'prov1:m1', '2026-01-01', '2026-01-01')`)
	if err != nil {
		t.Fatalf("insert thread: %v", err)
	}
	settingsJSON := `{"chat":{"dshTriggerIsolation":"` + mode + `","dshTriggerDigestWindowSeconds":120,"dshTriggerMaxDelaySeconds":600,"autoCompact":{"enabled":true,"threshold":80}}}`
	_, err = db.Exec(`INSERT OR REPLACE INTO app_settings (id, settings_data, updated_at) VALUES ('default', ?, '2026-01-01')`, settingsJSON)
	if err != nil {
		t.Fatalf("insert settings: %v", err)
	}
	s := &Server{
		db:     db,
		Secret: "internal-go-bridge-secret-test",
	}
	return db, s
}

func makeTriggerFrame(frameType, threadID, source, intent, eventID, text string, stamp *triggerisolation.BridgeStamp) []byte {
	meta := map[string]any{
		"automated":     source != "user" && source != "app",
		"triggerIntent": intent,
	}
	if eventID != "" {
		meta["triggerEventId"] = eventID
	}
	data := map[string]any{
		"threadId":            threadID,
		"model":               "prov1:m1",
		"source":              source,
		"userMessage":         map[string]any{"role": "user", "parts": []any{map[string]any{"type": "text", "text": text}}},
		"userMessageMetadata": meta,
	}
	if stamp != nil {
		data["triggerStamp"] = stamp
	}
	b, _ := json.Marshal(map[string]any{"type": frameType, "data": data})
	return b
}

func TestWave22ServerEvaluateTriggerGate_StartAndSteerAndAntiForge(t *testing.T) {
	t.Run("shadow_never_isolates_and_records_metrics", func(t *testing.T) {
		_, s := setupTriggerGateDB(t, "shadow", "dsh")
		frame := makeTriggerFrame("generate_response", "th-gate", "lead-report", "completion", "ev-sh-1", "done", nil)
		res := s.EvaluateTriggerGate("th-gate", frame, false)
		if res.Isolated {
			t.Fatalf("P0-34: shadow mode must not isolate")
		}
		if len(res.OutFrame) == 0 || !strings.Contains(string(res.OutFrame), `"owner":"go"`) {
			t.Fatalf("expected signed go bridge stamp on shadow pass-through")
		}
		if s.TriggerQueue().Metrics().EventsDigested != 1 {
			t.Fatalf("expected shadow observation metric recorded, got %+v", s.TriggerQueue().Metrics())
		}
	})

	t.Run("enforce_isolates_both_start_and_steer_delayed_ack_and_drains_on_off", func(t *testing.T) {
		db, s := setupTriggerGateDB(t, "enforce", "dsh")

		// Idle start (isSteer=false) with progress -> isolated & durably persisted
		f1 := makeTriggerFrame("generate_response", "th-gate", "lead-report", "progress", "ev-en-1", "step 1", nil)
		if r1 := s.EvaluateTriggerGate("th-gate", f1, false); !r1.Isolated {
			t.Fatalf("P0-38: idle start progress must be isolated in enforce mode")
		}

		// Live steer (isSteer=true) with completion -> ALSO isolated & durably persisted
		f2 := makeTriggerFrame("steer_generation", "th-gate", "lead-report", "completion", "ev-en-2", "step 2 done", nil)
		if r2 := s.EvaluateTriggerGate("th-gate", f2, true); !r2.Isolated {
			t.Fatalf("P0-38: live steer completion must be isolated in enforce mode")
		}
		if len(s.TriggerQueue().ListPending("th-gate")) != 2 {
			t.Fatalf("expected 2 pending durable events in SQLite")
		}

		// Forged client bridge stamp MUST be rejected (still isolated, NOT trusted as Node-owned!)
		forged := &triggerisolation.BridgeStamp{
			Owner:    "node",
			EventID:  "ev-forged-1",
			Decision: triggerisolation.ActionWakeNow,
			HMAC:     strings.Repeat("a", 64),
		}
		fForged := makeTriggerFrame("generate_response", "th-gate", "lead-report", "progress", "ev-forged-1", "forged", forged)
		if rForged := s.EvaluateTriggerGate("th-gate", fForged, false); !rForged.Isolated {
			t.Fatalf("P0-45: forged external triggerStamp MUST NOT bypass isolation!")
		}

		// Legitimate internal Node HMAC stamp IS trusted and NOT double-enqueued/double-dispatched
		valid := triggerisolation.SignBridgeStamp(s.Secret, "node", "ev-node-owned-1", "tc-n-1", triggerisolation.ActionWakeNow)
		fValid := makeTriggerFrame("generate_response", "th-gate", "lead-report", "progress", "ev-node-owned-1", "owned by node", valid)
		if rValid := s.EvaluateTriggerGate("th-gate", fValid, false); rValid.Isolated {
			t.Fatalf("P0-45: valid Node-owned bridge stamp must pass without re-isolating")
		}

		// Switch mode to 'off': pending events are NOT lost, are claimed (NOT pre-ACKed!)
		// and only become ACKED after caller settles via AckTriggerClaim.
		_, _ = db.Exec(`UPDATE app_settings SET settings_data = '{"chat":{"dshTriggerIsolation":"off"}}' WHERE id = 'default'`)
		fHuman := makeTriggerFrame("generate_response", "th-gate", "user", "user_input", "ev-human-1", "check status", nil)
		rHuman := s.EvaluateTriggerGate("th-gate", fHuman, false)
		if rHuman.Isolated {
			t.Fatalf("P0-26: human input must never be isolated")
		}
		if rHuman.ClaimID == "" {
			t.Fatalf("P0-32/P0-35: expected ClaimID returned for delayed ACK")
		}
		if !strings.Contains(string(rHuman.OutFrame), "ev-en-1") || !strings.Contains(string(rHuman.OutFrame), "ev-en-2") {
			t.Fatalf("V20/P0-35: switching to off did not attach pending events: %s", string(rHuman.OutFrame))
		}
		// CRITICAL P0-②: BEFORE caller confirms dispatch, events MUST be ATTACHED (NOT ACKED)!
		if st := s.TriggerQueue().InspectEvent("ev-en-1").State; st != triggerisolation.StateAttached {
			t.Fatalf("P0-② premature ACK detected! got state=%s want ATTACHED", st)
		}
		// Simulate busy -> MUST roll back to PENDING (0 loss!)
		s.AckTriggerClaim(rHuman.ClaimID, "busy")
		if st := s.TriggerQueue().InspectEvent("ev-en-1").State; st != triggerisolation.StatePending {
			t.Fatalf("P0-32: busy did not roll back to PENDING, got %s", st)
		}
		// Re-run human turn and confirm dispatch -> now ACKED
		rHuman2 := s.EvaluateTriggerGate("th-gate", fHuman, false)
		s.AckTriggerClaim(rHuman2.ClaimID, "attached")
		if st := s.TriggerQueue().InspectEvent("ev-en-1").State; st != triggerisolation.StateAcked {
			t.Fatalf("expected ACKED after AckTriggerClaim(attached), got %s", st)
		}
		if len(s.TriggerQueue().ListPending("th-gate")) != 0 {
			t.Fatalf("expected 0 pending after settled drain")
		}
	})

	t.Run("non_dsh_codex_always_passes", func(t *testing.T) {
		_, s := setupTriggerGateDB(t, "enforce", "codex-acp")
		f := makeTriggerFrame("generate_response", "th-gate", "lead-report", "progress", "ev-codex-1", "progress", nil)
		if res := s.EvaluateTriggerGate("th-gate", f, false); res.Isolated {
			t.Fatalf("P0-25: non-DSH ACP agent must always PASS")
		}
	})
}

// TestWave22ProbeA_StartTurnAndSteerSendNeverAckBeforeDispatch verifies Probe A
// & kills M14 through real threads.Service.StartTurn and SteerSend.
func TestWave22ProbeA_StartTurnAndSteerSendNeverAckBeforeDispatch(t *testing.T) {
	_, s := setupTriggerGateDB(t, "enforce", "dsh")
	gen := &genreg.Registry{}
	svc := threads.New(func() string { return "" }, s.Secret, nil, nil, nil)
	svc.EnableControls(&threads.Controls{Gen: gen})
	svc.TriggerGate = s.EvaluateTriggerGate
	svc.TriggerAck = s.AckTriggerClaim

	// 1) M14: StartTurn isolates progress in enforce mode (never calls ClaimIdle)
	fProg := makeTriggerFrame("generate_response", "th-gate", "lead-report", "progress", "ev-m14-prog", "working", nil)
	claim, sent, busy := svc.StartTurn("th-gate", fProg)
	if !sent || busy || claim != "" {
		t.Fatalf("M14: expected StartTurn isolated (claim='', sent=true, busy=false), got claim=%q sent=%v busy=%v", claim, sent, busy)
	}
	if len(s.TriggerQueue().ListPending("th-gate")) != 1 {
		t.Fatalf("expected ev-m14-prog persisted in PENDING")
	}

	// Enqueue an ATTACH_NEXT notice that will be attached to the next human turn
	s.TriggerQueue().Enqueue(triggerisolation.EnqueueInput{
		EventID: "ev-probe-a-attach", ThreadID: "th-gate", Source: "email",
		Intent: "email_digest", Action: triggerisolation.ActionAttachNext, PayloadText: "important notice",
	})

	// 2) Probe A1: Thread is BUSY (ClaimIdle fails) -> attached event MUST roll back to PENDING!
	gen.NodeSet("th-gate")
	fHuman := makeTriggerFrame("generate_response", "th-gate", "user", "user_input", "ev-pa-h1", "hello", nil)
	_, sent, busy = svc.StartTurn("th-gate", fHuman)
	if sent || !busy {
		t.Fatalf("expected StartTurn busy, got sent=%v busy=%v", sent, busy)
	}
	if st := s.TriggerQueue().InspectEvent("ev-probe-a-attach").State; st != triggerisolation.StatePending {
		t.Fatalf("Probe A1 FAILED: busy StartTurn lost attached event (state=%s, want PENDING)", st)
	}
	gen.NodeDelete("th-gate")

	// 3) Probe A2: Thread is idle (ClaimIdle succeeds) but SendClaimed fails (no upstream socket)
	//    -> attached event MUST roll back to PENDING!
	_, sent, busy = svc.StartTurn("th-gate", fHuman)
	if sent || busy {
		t.Fatalf("expected SendClaimed failure (sent=false, busy=false), got sent=%v busy=%v", sent, busy)
	}
	if st := s.TriggerQueue().InspectEvent("ev-probe-a-attach").State; st != triggerisolation.StatePending {
		t.Fatalf("Probe A2 FAILED: failed SendClaimed lost attached event (state=%s, want PENDING)", st)
	}

	// 4) Probe A3: SteerSend when localsteer returns served=false -> attached event MUST roll back to PENDING!
	fSteer := makeTriggerFrame("steer_generation", "th-gate", "user", "user_input", "ev-pa-steer", "steer now", nil)
	served, _ := svc.SteerSend(fSteer)
	if served {
		t.Fatalf("expected SteerSend served=false without live node-less turn")
	}
	if st := s.TriggerQueue().InspectEvent("ev-probe-a-attach").State; st != triggerisolation.StatePending {
		t.Fatalf("Probe A3 FAILED: SteerSend served=false lost attached event (state=%s, want PENDING)", st)
	}
}

// TestWave22ProbeB_OverdueDeferDigestFlushedByTimerAndWakeNow reproduces Probe B:
// 2 DEFER events overdue by 2 hours MUST be flushed by BOTH:
// (a) the background periodic flusher (FlushDueTriggersOnce / StartTriggerFlusher), AND
// (b) a human WAKE_NOW turn arriving via EvaluateTriggerGate.
func TestWave22ProbeB_OverdueDeferDigestFlushedByTimerAndWakeNow(t *testing.T) {
	t.Run("overdue_defer_merged_into_human_wake_now", func(t *testing.T) {
		db, s := setupTriggerGateDB(t, "enforce", "dsh")
		var now int64 = 10_000_000
		s.triggerQ = triggerisolation.NewDeliveryQueue(
			triggerisolation.NewSQLiteEventStore(db),
			triggerisolation.QueueOptions{Owner: "go", Clock: func() int64 { return now }, Log: func(string) {}},
		)
		s.TriggerQueue().Enqueue(triggerisolation.EnqueueInput{
			EventID: "ev-b-1", ThreadID: "th-gate", Source: "lead-report",
			Intent: "progress", Action: triggerisolation.ActionDefer, PayloadText: "defer 1",
		})
		s.TriggerQueue().Enqueue(triggerisolation.EnqueueInput{
			EventID: "ev-b-2", ThreadID: "th-gate", Source: "lead-report",
			Intent: "progress", Action: triggerisolation.ActionDefer, PayloadText: "defer 2",
		})
		// Advance clock by 2 hours (> 120s digest window & > 600s max delay)
		now += 2 * 60 * 60 * 1000

		fHuman := makeTriggerFrame("generate_response", "th-gate", "user", "user_input", "ev-b-human", "what happened?", nil)
		res := s.EvaluateTriggerGate("th-gate", fHuman, false)
		if res.Isolated || res.ClaimID == "" {
			t.Fatalf("Probe B FAILED: overdue DEFER events were not attached to human WAKE_NOW turn: %+v", res)
		}
		if !strings.Contains(string(res.OutFrame), "ev-b-1") || !strings.Contains(string(res.OutFrame), "ev-b-2") {
			t.Fatalf("Probe B FAILED: attached digest missing overdue event IDs: %s", string(res.OutFrame))
		}
		s.AckTriggerClaim(res.ClaimID, "attached")
		if len(s.TriggerQueue().ListPending("th-gate")) != 0 {
			t.Fatalf("Probe B FAILED: overdue DEFER events still pending after human turn")
		}
	})

	t.Run("background_flusher_wakes_overdue_defer_once_and_stops_cleanly", func(t *testing.T) {
		db, s := setupTriggerGateDB(t, "enforce", "dsh")
		var mu sync.Mutex
		var now int64 = 20_000_000
		s.triggerQ = triggerisolation.NewDeliveryQueue(
			triggerisolation.NewSQLiteEventStore(db),
			triggerisolation.QueueOptions{Owner: "go", Clock: func() int64 { mu.Lock(); defer mu.Unlock(); return now }, Log: func(string) {}},
		)
		s.TriggerQueue().Enqueue(triggerisolation.EnqueueInput{
			EventID: "ev-flush-1", ThreadID: "th-gate", Source: "lead-report",
			Intent: "progress", Action: triggerisolation.ActionDefer, PayloadText: "step A",
		})
		s.TriggerQueue().Enqueue(triggerisolation.EnqueueInput{
			EventID: "ev-flush-2", ThreadID: "th-gate", Source: "lead-report",
			Intent: "completion", Action: triggerisolation.ActionDigest, PayloadText: "step B",
		})
		// Inside 120s window: 0 wakeups
		if n := s.FlushDueTriggersOnce(context.Background()); n != 0 {
			t.Fatalf("P0-28: flusher woke inside 120s window: %d", n)
		}

		// Advance 2 hours; first attempt returns busy -> MUST keep PENDING
		mu.Lock()
		now += 2 * 60 * 60 * 1000
		mu.Unlock()
		var dispatched []string
		nextStatus := "busy"
		s.triggerDispatchFn = func(_ context.Context, tid string, frame []byte) string {
			mu.Lock()
			defer mu.Unlock()
			dispatched = append(dispatched, tid+":"+string(frame))
			return nextStatus
		}
		if n := s.FlushDueTriggersOnce(context.Background()); n != 0 {
			t.Fatalf("busy dispatch must report 0 started")
		}
		if len(s.TriggerQueue().ListPending("th-gate")) != 2 {
			t.Fatalf("P0-32: busy flusher must return both events to PENDING")
		}

		// Next attempt succeeds -> 1 aggregated wakeup carrying both IDs -> both ACKED
		mu.Lock()
		nextStatus = "started"
		mu.Unlock()
		if n := s.FlushDueTriggersOnce(context.Background()); n != 1 {
			t.Fatalf("P0-29: expected exactly 1 aggregated wakeup, got %d", n)
		}
		if len(s.TriggerQueue().ListPending("th-gate")) != 0 {
			t.Fatalf("expected 0 pending after successful flush")
		}
		last := dispatched[len(dispatched)-1]
		if !strings.Contains(last, "ev-flush-1") || !strings.Contains(last, "ev-flush-2") {
			t.Fatalf("flushed digest missing source IDs: %s", last)
		}

		// Lifecycle test: StartTriggerFlusher + stopTriggerFlusher exits cleanly without leak
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s.StartTriggerFlusher(ctx, 10*time.Millisecond)
		time.Sleep(25 * time.Millisecond)
		s.stopTriggerFlusher()
	})
}

// TestWave22CrossBridgeDedupe_NodeToGoAndAntiForge verifies P0-① / Wave 3.2 P0:
// Go turns.Runner consumes Node's signed TriggerStamp, deduplicates policy by
// eventId, deduplicates turn execution strictly by (eventId, turnID), and
// ignores forged stamps.
func TestWave22CrossBridgeDedupe_NodeToGoAndAntiForge(t *testing.T) {
	_, s := setupTriggerGateDB(t, "enforce", "dsh")
	runner := &turns.Runner{
		OnTriggerStamp: s.RecordBridgeTriggerStamp,
	}

	// Forged stamp is NOT accepted into externalOwned and NEVER blocks execution.
	forged := &triggerisolation.BridgeStamp{
		Owner: "node", EventID: "ev-bridge-forged", Decision: triggerisolation.ActionWakeNow, HMAC: strings.Repeat("f", 64),
	}
	if s.RecordBridgeTriggerStamp(forged, "turn-forged-1") {
		t.Fatalf("forged stamp should not be treated as valid duplicate")
	}

	// Valid Node-signed stamp:
	// - First turn (ev-bridge-1, turn-1): allowed (duplicate=false)
	// - Legitimate retry (ev-bridge-1, turn-2): ALLOWED (duplicate=false)!
	// - Exact duplicate frame (ev-bridge-1, turn-1): suppressed (duplicate=true)
	valid := triggerisolation.SignBridgeStamp(s.Secret, "node", "ev-bridge-1", "tc-n-99", triggerisolation.ActionWakeNow)
	if dup := runner.OnTriggerStamp(valid, "turn-1"); dup {
		t.Fatalf("first arrival of valid Node stamp must not be marked duplicate")
	}
	if dup := runner.OnTriggerStamp(valid, "turn-2"); dup {
		t.Fatalf("Wave 3.2 P0: legitimate retry with same eventId + NEW turnId MUST NOT be dropped as duplicate")
	}
	if dup := runner.OnTriggerStamp(valid, "turn-1"); !dup {
		t.Fatalf("P0-45: exact duplicate (eventId, same turnId) frame MUST be suppressed")
	}
	// Policy-level dedup (eventId) was recorded once and deduplicated on subsequent arrivals.
	if s.TriggerQueue().Metrics().EventsDeduplicated < 2 {
		t.Fatalf("expected eventId policy dedup counter incremented without blocking retries, got %+v", s.TriggerQueue().Metrics())
	}
}

// TestWave22ProbeD_RetryWithSameEventIdAndNewTurnIdNeverDropped reproduces
// Probe D through real turns.Runner.Run + nodebridge.Client with deterministic
// synchronization (zero sleep / zero race window, stable across -count=20):
//  1. Two turn_run attempts with the SAME Node-signed eventId and DIFFERENT
//     turnIDs both execute and finish normally, while policy ownership is
//     deduplicated by eventId.
//  2. Exact duplicate (same eventId + same turnID) arriving WHILE the original
//     turn is actively running is silently deduped without disrupting it, and
//     the original turn finishes normally.
//  3. Exact duplicate (same eventId + same turnID) arriving AFTER the original
//     turn has completely unregistered (confirmed via runner.OnEnd) stably
//     finishes with DuplicateTriggerFrameError instead of hanging silently.
func TestWave22ProbeD_RetryWithSameEventIdAndNewTurnIdNeverDropped(t *testing.T) {
	newProbeDRig := func(t *testing.T, modelHook func(turnID string) error) (*Server, *turns.Runner, chan nodebridge.TurnFinishRequest, chan string, *[]string, *sync.Mutex) {
		t.Helper()
		_, s := setupTriggerGateDB(t, "enforce", "dsh")
		var mu sync.Mutex
		var modelCalls []string
		finishCh := make(chan nodebridge.TurnFinishRequest, 8)
		endedCh := make(chan string, 8)
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/__alma_go/turn/finish" {
				var req nodebridge.TurnFinishRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
					finishCh <- req
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(ts.Close)

		runner := &turns.Runner{
			Bridge:         nodebridge.New(func() string { return ts.Listener.Addr().String() }, s.Secret),
			OnTriggerStamp: s.RecordBridgeTriggerStamp,
			OnEnd: func(_ string, turnID string) {
				endedCh <- turnID
			},
			Model: func(p *nodebridge.TurnPrepareResponse, _ providerutils.FetchFunc) (provider.LanguageModel, error) {
				mu.Lock()
				modelCalls = append(modelCalls, p.TurnID)
				mu.Unlock()
				if modelHook != nil {
					return nil, modelHook(p.TurnID)
				}
				return nil, errors.New("synthetic-retryable-stream-error")
			},
		}
		return s, runner, finishCh, endedCh, &modelCalls, &mu
	}

	marshalRun := func(t *testing.T, turnID string, stamp *triggerisolation.BridgeStamp) []byte {
		t.Helper()
		raw, err := json.Marshal(nodebridge.TurnPrepareResponse{
			TurnID:       turnID,
			ThreadID:     "th-gate",
			ProviderID:   "prov1",
			ModelID:      "m1",
			SystemPrompt: "sys",
			TriggerStamp: stamp,
		})
		if err != nil {
			t.Fatalf("marshal turn_run: %v", err)
		}
		return raw
	}

	t.Run("legitimate_retry_same_eventId_new_turnId_executes_both", func(t *testing.T) {
		s, runner, finishCh, endedCh, modelCalls, mu := newProbeDRig(t, nil)
		stamp := triggerisolation.SignBridgeStamp(s.Secret, "node", "ev-probe-d-retry", "tc-d-1", triggerisolation.ActionWakeNow)

		for _, turnID := range []string{"turn-d-attempt-1", "turn-d-attempt-2"} {
			runner.Run(marshalRun(t, turnID, stamp))
			select {
			case fin := <-finishCh:
				if fin.TurnID != turnID || fin.Error == nil || fin.Error.Name == "DuplicateTriggerFrameError" {
					t.Fatalf("Probe D FAILED for %s: unexpected finish %+v", turnID, fin)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("Probe D FAILED: turn %s hung without TurnFinish", turnID)
			}
			select {
			case ended := <-endedCh:
				if ended != turnID {
					t.Fatalf("expected OnEnd(%s), got %s", turnID, ended)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("Probe D FAILED: turn %s did not invoke OnEnd", turnID)
			}
		}

		mu.Lock()
		gotCalls := append([]string(nil), (*modelCalls)...)
		mu.Unlock()
		if len(gotCalls) != 2 || gotCalls[0] != "turn-d-attempt-1" || gotCalls[1] != "turn-d-attempt-2" {
			t.Fatalf("Probe D FAILED: expected both retry attempts executed, got %v", gotCalls)
		}
		// Policy ownership recorded once (never double-counted on retry).
		if s.TriggerQueue().MarkExternalOwnerHandled("ev-probe-d-retry") {
			t.Fatalf("expected ev-probe-d-retry already marked as externally handled")
		}
	})

	t.Run("exact_duplicate_while_running_silently_deduped_without_disrupting_active_turn", func(t *testing.T) {
		entered := make(chan string, 2)
		release := make(chan struct{})
		s, runner, finishCh, endedCh, modelCalls, mu := newProbeDRig(t, func(turnID string) error {
			entered <- turnID
			<-release
			return errors.New("synthetic-active-turn-done")
		})
		stamp := triggerisolation.SignBridgeStamp(s.Secret, "node", "ev-probe-d-inflight", "tc-d-2", triggerisolation.ActionWakeNow)

		// Start original turn and wait deterministically until it is actively inside Model.
		runner.Run(marshalRun(t, "turn-d-live", stamp))
		select {
		case tid := <-entered:
			if tid != "turn-d-live" {
				t.Fatalf("unexpected active turnID %s", tid)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("original turn never entered Model")
		}

		// Deliver exact duplicate (same eventId + same turnID) WHILE active turn is running:
		// must be silently deduped without launching a second run or emitting DuplicateTriggerFrameError.
		runner.Run(marshalRun(t, "turn-d-live", stamp))

		// Release the active turn and verify it finishes cleanly once.
		close(release)
		select {
		case fin := <-finishCh:
			if fin.TurnID != "turn-d-live" || fin.Error == nil || fin.Error.Message != "synthetic-active-turn-done" {
				t.Fatalf("active turn disrupted by in-flight duplicate: %+v", fin)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("active turn did not finish after release")
		}
		select {
		case ended := <-endedCh:
			if ended != "turn-d-live" {
				t.Fatalf("expected OnEnd(turn-d-live), got %s", ended)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("active turn did not invoke OnEnd")
		}

		mu.Lock()
		calls := len(*modelCalls)
		mu.Unlock()
		if calls != 1 {
			t.Fatalf("in-flight duplicate must not execute Model twice, got %d calls", calls)
		}
		select {
		case extra := <-finishCh:
			t.Fatalf("in-flight duplicate must not emit extra TurnFinish, got %+v", extra)
		default:
		}
	})

	t.Run("exact_duplicate_after_turn_unregistered_returns_DuplicateTriggerFrameError", func(t *testing.T) {
		s, runner, finishCh, endedCh, modelCalls, mu := newProbeDRig(t, nil)
		stamp := triggerisolation.SignBridgeStamp(s.Secret, "node", "ev-probe-d-after-end", "tc-d-3", triggerisolation.ActionWakeNow)

		// Run original turn and wait deterministically for BOTH TurnFinish AND OnEnd
		// (OnEnd executes strictly AFTER delete(r.turns, turnID) in runner.go:839-844).
		runner.Run(marshalRun(t, "turn-d-finished", stamp))
		select {
		case fin := <-finishCh:
			if fin.TurnID != "turn-d-finished" || fin.Error == nil || fin.Error.Name == "DuplicateTriggerFrameError" {
				t.Fatalf("unexpected finish for original turn: %+v", fin)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("original turn did not finish")
		}
		select {
		case ended := <-endedCh:
			if ended != "turn-d-finished" {
				t.Fatalf("expected OnEnd(turn-d-finished), got %s", ended)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("original turn did not unregister via OnEnd")
		}

		// Now that turn-d-finished is guaranteed unregistered, an exact duplicate
		// (same eventId + same turnID) MUST deterministically return DuplicateTriggerFrameError.
		runner.Run(marshalRun(t, "turn-d-finished", stamp))
		select {
		case finDup := <-finishCh:
			if finDup.TurnID != "turn-d-finished" || finDup.Error == nil || finDup.Error.Name != "DuplicateTriggerFrameError" {
				t.Fatalf("expected DuplicateTriggerFrameError after turn unregistered, got %+v", finDup)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("duplicate after unregister hung without DuplicateTriggerFrameError")
		}
		mu.Lock()
		calls := len(*modelCalls)
		mu.Unlock()
		if calls != 1 {
			t.Fatalf("duplicate after unregister must not re-run Model, got %d calls", calls)
		}
	})
}

// TestWave22ProbeE_NonDshAndShadowOffNeverEmitOrBlockOnStamp verifies Probe E:
// Non-DSH providers (codex-acp) and DSH shadow/off modes NEVER emit blocking
// stamps and NEVER drop retries or duplicate deliveries.
func TestWave22ProbeE_NonDshAndShadowOffNeverEmitOrBlockOnStamp(t *testing.T) {
	t.Run("non_dsh_emits_no_stamp_in_go_gate", func(t *testing.T) {
		_, s := setupTriggerGateDB(t, "enforce", "codex-acp")
		f := makeTriggerFrame("generate_response", "th-gate", "user", "user_input", "ev-pe-codex", "hello", nil)
		res := s.EvaluateTriggerGate("th-gate", f, false)
		if res.Isolated || len(res.OutFrame) != 0 {
			t.Fatalf("Probe E / P0-25 FAILED: non-DSH should neither isolate nor stamp frame, got isolated=%v out=%s", res.Isolated, string(res.OutFrame))
		}
	})

	for _, mode := range []string{"shadow", "off"} {
		t.Run("mode_"+mode+"_never_blocks_in_RecordBridgeTriggerStamp", func(t *testing.T) {
			_, s := setupTriggerGateDB(t, mode, "dsh")
			stamp := triggerisolation.SignBridgeStamp(s.Secret, "node", "ev-pe-"+mode, "", triggerisolation.ActionWakeNow)
			if s.RecordBridgeTriggerStamp(stamp, "turn-same") {
				t.Fatalf("Probe E FAILED: mode=%s returned duplicate=true on first call", mode)
			}
			if s.RecordBridgeTriggerStamp(stamp, "turn-same") {
				t.Fatalf("Probe E / P0-34 FAILED: mode=%s MUST NEVER return duplicate=true to block execution", mode)
			}
		})
	}
}

// TestWave22P2_FlushDueTriggersOnceSkipsGracefullyWhenGoDoesNotOwnTurns
// verifies P2: when Go does not own TURNS (s.Threads == nil or !Controls()
// and no custom dispatcher), FlushDueTriggersOnce returns 0 without claiming
// or incrementing deliveryFailed noise.
func TestWave22P2_FlushDueTriggersOnceSkipsGracefullyWhenGoDoesNotOwnTurns(t *testing.T) {
	db, s := setupTriggerGateDB(t, "enforce", "dsh")
	var now int64 = 30_000_000
	s.triggerQ = triggerisolation.NewDeliveryQueue(
		triggerisolation.NewSQLiteEventStore(db),
		triggerisolation.QueueOptions{Owner: "go", Clock: func() int64 { return now }, Log: func(string) {}},
	)
	s.TriggerQueue().Enqueue(triggerisolation.EnqueueInput{
		EventID: "ev-p2-overdue", ThreadID: "th-gate", Source: "lead-report",
		Intent: "progress", Action: triggerisolation.ActionDefer, PayloadText: "wait for owner",
	})
	now += 2 * 60 * 60 * 1000 // overdue by 2h

	// Go does NOT own TURNS (s.Threads == nil, s.triggerDispatchFn == nil).
	if n := s.FlushDueTriggersOnce(context.Background()); n != 0 {
		t.Fatalf("P2 FAILED: expected 0 started when Go does not own TURNS, got %d", n)
	}
	if m := s.TriggerQueue().Metrics(); m.DeliveryFailed != 0 {
		t.Fatalf("P2 FAILED: FlushDueTriggersOnce incremented deliveryFailed (%d) when Go does not own TURNS", m.DeliveryFailed)
	}
	if st := s.TriggerQueue().InspectEvent("ev-p2-overdue").State; st != triggerisolation.StatePending {
		t.Fatalf("P2 FAILED: event state mutated to %s instead of staying PENDING", st)
	}
}

// TestWave22P1_GoEphemeralSuppressesGenericTemplatesForDsh directly tests
// Server.goEphemeral and Server.driveBorrowed (borrowed.go:63-101 / turnbody.go:420)
// to verify P0-24 / Wave 3.2 P1-1: DSH thinPrompt turns inject ZERO generic
// personal/lead boilerplate templates while preserving explicit base context,
// honoring chat.dshThinPrompt=false rollback, and leaving non-DSH untouched.
func TestWave22P1_GoEphemeralSuppressesGenericTemplatesForDsh(t *testing.T) {
	db, s := setupTriggerGateDB(t, "enforce", "dsh")
	_, err := db.Exec(`ALTER TABLE chat_threads ADD COLUMN metadata TEXT DEFAULT '{}'`)
	if err != nil {
		t.Fatalf("alter chat_threads: %v", err)
	}
	_, err = db.Exec(`INSERT INTO providers (id, name, type, acp_command, enabled, created_at, updated_at) VALUES ('prov-codex', 'Codex', 'acp', 'codex-acp', 1, '2026-01-01', '2026-01-01')`)
	if err != nil {
		t.Fatalf("insert codex provider: %v", err)
	}
	_, err = db.Exec(`INSERT INTO chat_threads (id, title, model, metadata, created_at, updated_at) VALUES ('th-codex', 'Codex Thread', 'prov-codex:m1', '{}', '2026-01-01', '2026-01-01')`)
	if err != nil {
		t.Fatalf("insert codex thread: %v", err)
	}
	_, err = db.Exec(`INSERT INTO chat_threads (id, title, model, metadata, created_at, updated_at) VALUES ('th-dsh-nonlead', 'Plain DSH', 'prov1:m1', '{}', '2026-01-01', '2026-01-01')`)
	if err != nil {
		t.Fatalf("insert plain dsh thread: %v", err)
	}

	// Wire real personal.Agent (makes th-gate produce personal boilerplate)
	// AND real lead.Service (makes th-gate & th-codex active leads with children).
	dir := t.TempDir()
	t.Setenv("ALMA_USER_DATA_DIR", dir)
	personalDir := filepath.Join(dir, "personal")
	if err := os.MkdirAll(personalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(personalDir, "state.json"), []byte(`{"settings":{"threadId":"th-gate"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &personal.NodeHost{DB: func() *sql.DB { return db }, Call: func(context.Context, any, bool) (any, error) { return nil, nil }}
	s.Personal = &personal.Service{Node: h}
	s.Personal.Agent = personal.New(personalDir, h)

	leadsFile := filepath.Join(dir, "leads", "leads.json")
	if err := os.MkdirAll(filepath.Dir(leadsFile), 0o755); err != nil {
		t.Fatal(err)
	}
	leadsJSON := `{"version":2,"leads":{` +
		`"alma:th-gate":{"ref":"alma:th-gate","goal":"ship dsh thin","active":true,"children":[{"n":1,"ref":"alma:c1","title":"Build telemetry","agent":"codex","lastState":"working"},{"n":2,"ref":"alma:c2","title":"Audit PR","agent":"claude","lastState":"needs_you"}]},` +
		`"alma:th-codex":{"ref":"alma:th-codex","goal":"ship codex","active":true,"children":[]}` +
		`},"handoffs":[]}`
	if err := os.WriteFile(leadsFile, []byte(leadsJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	s.leads = lead.New(lead.Options{File: leadsFile})

	// Sanity check: both personal and lead providers actually produce non-empty boilerplate.
	ctx := context.Background()
	pText, _ := s.Personal.Current().ContextFor(ctx, "th-gate", "user")
	lText, lOk := s.leads.ContextFor("th-gate")
	if pText == "" || !lOk || lText == "" || !strings.Contains(lText, "How:") {
		t.Fatalf("test setup sanity failed: personal=%q lead=(%v, %q)", pText, lOk, lText)
	}

	// 1a) DSH LEAD thread with chat.dshThinPrompt=true:
	//     - ZERO personal template & ZERO verbose How:/alma lead spawn manual
	//     - RETAINS compact <=3-line / <=300-rune <lead_roster> with goal + active threads
	gotDsh, why := s.goEphemeral(ctx, db, "th-gate", true, "user", "explicit-note")
	if why != "" {
		t.Fatalf("goEphemeral DSH lead failed: why=%q", why)
	}
	for _, out := range []string{gotDsh} {
		if !strings.Contains(out, "<lead_roster>") || !strings.Contains(out, "Goal: ship dsh thin") || !strings.Contains(out, "#1 Build telemetry [working]") || !strings.Contains(out, "#2 Audit PR [needs you]") {
			t.Fatalf("Tweak A FAILED: DSH lead missing compact <lead_roster>: %q", out)
		}
		if !strings.HasSuffix(out, "\n\nexplicit-note") {
			t.Fatalf("DSH lead lost explicit-note: %q", out)
		}
		rosterOnly := strings.TrimSuffix(out, "\n\nexplicit-note")
		if agentprofile.RuneLength(rosterOnly) > agentprofile.MaxThinLeadRosterRunes {
			t.Fatalf("Tweak A FAILED: compact roster exceeded %d runes: %d (%q)", agentprofile.MaxThinLeadRosterRunes, agentprofile.RuneLength(rosterOnly), rosterOnly)
		}
		for _, forbidden := range []string{"How:", "alma lead spawn", "You are the lead of this conversation", pText} {
			if strings.Contains(out, forbidden) {
				t.Fatalf("P1-1 / Tweak A FAILED: forbidden boilerplate %q leaked into DSH lead: %q", forbidden, out)
			}
		}
	}
	var biDsh turnprep.BodyInputs
	if w := s.driveBorrowed(ctx, db, "th-gate", turnprep.EnteredSend{Model: "prov1:m1", HasText: true, Ephemeral: "explicit-note"}, &biDsh); w != "" {
		t.Fatalf("driveBorrowed DSH lead failed: %s", w)
	}
	if biDsh.Ephemeral != gotDsh {
		t.Fatalf("driveBorrowed DSH lead mismatch:\n got=%q\nwant=%q", biDsh.Ephemeral, gotDsh)
	}

	// 1b) DSH NON-LEAD thread: ZERO <lead_roster> and ZERO personal templates injected!
	gotPlain, _ := s.goEphemeral(ctx, db, "th-dsh-nonlead", true, "user", "explicit-note")
	if gotPlain != "explicit-note" {
		t.Fatalf("Tweak A FAILED: non-lead DSH injected unexpected context: %q", gotPlain)
	}

	// 2) Non-DSH (codex-acp) with chat.dshThinPrompt=true: full lead template (including How:) preserved!
	gotCodex, _ := s.goEphemeral(ctx, db, "th-codex", true, "user", "explicit-note")
	if !strings.Contains(gotCodex, "ship codex") || !strings.Contains(gotCodex, "How:") || !strings.Contains(gotCodex, "explicit-note") {
		t.Fatalf("P0-25 FAILED (goEphemeral non-DSH): expected full lead template preserved, got %q", gotCodex)
	}
	var biCodex turnprep.BodyInputs
	if w := s.driveBorrowed(ctx, db, "th-codex", turnprep.EnteredSend{Model: "prov-codex:m1", HasText: true, Ephemeral: "explicit-note"}, &biCodex); w != "" {
		t.Fatalf("driveBorrowed non-DSH failed: %s", w)
	}
	if !strings.Contains(biCodex.Ephemeral, "ship codex") || !strings.Contains(biCodex.Ephemeral, "How:") {
		t.Fatalf("P0-25 FAILED (driveBorrowed non-DSH): expected full lead template preserved, got %q", biCodex.Ephemeral)
	}

	// 3) Rollback switch chat.dshThinPrompt=false on DSH: restores personal + full lead templates!
	_, _ = db.Exec(`UPDATE app_settings SET settings_data = '{"chat":{"dshThinPrompt":false,"dshTriggerIsolation":"enforce"}}' WHERE id = 'default'`)
	gotRollback, _ := s.goEphemeral(ctx, db, "th-gate", true, "user", "explicit-note")
	if !strings.Contains(gotRollback, "ship dsh thin") || !strings.Contains(gotRollback, "How:") || !strings.Contains(gotRollback, pText) {
		t.Fatalf("P1-1 FAILED (rollback chat.dshThinPrompt=false): expected full personal+lead restored, got %q", gotRollback)
	}
	var biRollback turnprep.BodyInputs
	if w := s.driveBorrowed(ctx, db, "th-gate", turnprep.EnteredSend{Model: "prov1:m1", HasText: true, Ephemeral: "explicit-note"}, &biRollback); w != "" {
		t.Fatalf("driveBorrowed rollback failed: %s", w)
	}
	if !strings.Contains(biRollback.Ephemeral, "ship dsh thin") || !strings.Contains(biRollback.Ephemeral, "How:") || !strings.Contains(biRollback.Ephemeral, pText) {
		t.Fatalf("P1-1 FAILED (driveBorrowed rollback): expected full personal+lead restored, got %q", biRollback.Ephemeral)
	}
}

// TestWave22M13_TurnCompactInputsDisablesDshAutoCompact kills mutation M13 by
// invoking Server.turnCompactInputs directly (turnprep_compact.go:50).
func TestWave22M13_TurnCompactInputsDisablesDshAutoCompact(t *testing.T) {
	db, s := setupTriggerGateDB(t, "enforce", "dsh")
	dshCompact := s.turnCompactInputs(context.Background(), db, "th-gate", "prov1", "m1")
	if dshCompact.Settings == nil || dshCompact.Settings.Val("enabled") != false {
		t.Fatalf("M13 FAILED: DSH turnCompactInputs did not disable autoCompact: %+v", dshCompact.Settings)
	}

	_, err := db.Exec(`INSERT INTO providers (id, name, type, acp_command, enabled, created_at, updated_at) VALUES ('prov-codex', 'Codex', 'acp', 'codex-acp', 1, '2026-01-01', '2026-01-01')`)
	if err != nil {
		t.Fatalf("insert codex provider: %v", err)
	}
	codexCompact := s.turnCompactInputs(context.Background(), db, "th-gate", "prov-codex", "m1")
	if codexCompact.Settings == nil || codexCompact.Settings.Val("enabled") != true {
		t.Fatalf("P0-25 FAILED: legacy codex-acp lost autoCompact=true: %+v", codexCompact.Settings)
	}
}
