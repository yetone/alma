package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/agentprofile"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/triggerisolation"
)

// TriggerQueue returns the server's SQLite-backed zero-loss DSH trigger
// isolation queue (Fail-Closed: if DB is unavailable, queue reports unavailable
// and DecideTrigger falls back to PASS).
func (s *Server) TriggerQueue() *triggerisolation.DeliveryQueue {
	s.triggerMu.Lock()
	defer s.triggerMu.Unlock()
	if s.triggerQ != nil {
		return s.triggerQ
	}
	var st triggerisolation.EventStore
	if db := s.DB(); db != nil {
		st = triggerisolation.NewSQLiteEventStore(db)
	}
	s.triggerQ = triggerisolation.NewDeliveryQueue(st, triggerisolation.QueueOptions{Owner: "go"})
	return s.triggerQ
}

func (s *Server) triggerIsolationConfig(ctx context.Context) triggerisolation.Config {
	db := s.DB()
	if db == nil {
		return triggerisolation.ReadConfigFromSettings(nil)
	}
	var raw string
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := db.QueryRowContext(qctx, `SELECT settings_data FROM app_settings WHERE id = 'default'`).Scan(&raw); err != nil {
		return triggerisolation.ReadConfigFromSettings(nil)
	}
	return triggerisolation.ReadConfigFromSettings([]byte(raw))
}

func (s *Server) triggerProfileForThread(ctx context.Context, threadID, explicitModel string) agentprofile.Profile {
	db := s.DB()
	if db == nil {
		return agentprofile.Legacy
	}
	modelStr := strings.TrimSpace(explicitModel)
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if modelStr == "" && threadID != "" {
		_ = db.QueryRowContext(qctx, `SELECT COALESCE(model, '') FROM chat_threads WHERE id = ?`, threadID).Scan(&modelStr)
	}
	if modelStr == "" {
		return agentprofile.Legacy
	}
	providerID := modelStr
	if idx := strings.IndexByte(modelStr, ':'); idx > 0 {
		providerID = modelStr[:idx]
	}
	var typ, acpCmd string
	if err := db.QueryRowContext(qctx, `SELECT COALESCE(type, ''), COALESCE(acp_command, '') FROM providers WHERE id = ?`, providerID).Scan(&typ, &acpCmd); err != nil {
		return agentprofile.Legacy
	}
	if typ != "acp" {
		return agentprofile.Legacy
	}
	return agentprofile.ForCommand(acpCmd, acpCmd)
}

type triggerFrameEnvelope struct {
	Type string `json:"type"`
	Data struct {
		ThreadID            string                        `json:"threadId"`
		Model               string                        `json:"model"`
		Source              string                        `json:"source"`
		UserMessage         *json.RawMessage              `json:"userMessage"`
		UserMessageMetadata map[string]any                `json:"userMessageMetadata"`
		TriggerStamp        *triggerisolation.BridgeStamp `json:"triggerStamp"`
	} `json:"data"`
}

func extractTextFromUserMsgRaw(raw *json.RawMessage) string {
	if raw == nil || len(*raw) == 0 {
		return ""
	}
	var msg struct {
		Parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"parts"`
	}
	if json.Unmarshal(*raw, &msg) != nil {
		return ""
	}
	var parts []string
	for _, p := range msg.Parts {
		if p.Type == "text" && p.Text != "" {
			parts = append(parts, p.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// RecordBridgeTriggerStamp verifies and deduplicates a Node-signed BridgeStamp
// arriving over turn_run (Node -> Go direction of P0-45 / V19).
//
// Wave 3.2 P0 invariant:
//   - Trigger-policy / observation / ACK dedup is keyed by eventId (via
//     MarkExternalOwnerHandled), so the same event is never double-counted.
//   - Turn-execution dedup is keyed strictly by (eventId, turnID), so
//     legitimate retries carrying the same eventId with a NEW turnID ALWAYS
//     execute and finish normally (Probe D).
//   - In shadow/off mode (or missing turnID / invalid stamp), this NEVER
//     returns duplicate=true to block execution (Probe E / P0-34 / P0-25).
func (s *Server) RecordBridgeTriggerStamp(stamp *triggerisolation.BridgeStamp, turnID string) bool {
	if stamp == nil {
		return false
	}
	if !triggerisolation.VerifyBridgeStamp(s.Secret, stamp) {
		return false
	}
	if stamp.Owner != "node" {
		return false
	}
	// Deduplicate trigger-policy ownership by eventId (never blocks retries).
	s.TriggerQueue().MarkExternalOwnerHandled(stamp.EventID)

	cfg := s.triggerIsolationConfig(context.Background())
	if cfg.Mode != triggerisolation.ModeEnforce {
		return false
	}
	if turnID == "" {
		return false
	}
	key := stamp.EventID + "\x00" + turnID
	s.triggerMu.Lock()
	defer s.triggerMu.Unlock()
	if s.seenBridgeTurns == nil {
		s.seenBridgeTurns = map[string]struct{}{}
	}
	if _, seen := s.seenBridgeTurns[key]; seen {
		return true
	}
	if len(s.seenBridgeTurns) >= 4096 {
		clear(s.seenBridgeTurns)
	}
	s.seenBridgeTurns[key] = struct{}{}
	return false
}

// AckTriggerClaim settles a ClaimID returned by EvaluateTriggerGate AFTER the
// turn has actually started/steered or releases it back to PENDING on busy/fail.
func (s *Server) AckTriggerClaim(claimID string, result string) {
	if claimID == "" {
		return
	}
	q := s.TriggerQueue()
	switch result {
	case "started":
		q.Ack(claimID, triggerisolation.AckStarted)
	case "attached":
		q.Ack(claimID, triggerisolation.AckAttached)
	case "delivered":
		q.Ack(claimID, triggerisolation.AckDelivered)
	case "failed":
		q.Ack(claimID, triggerisolation.AckFailed)
	case "cancelled":
		q.Ack(claimID, triggerisolation.AckCancelled)
	default:
		q.Ack(claimID, triggerisolation.AckBusy)
	}
}

// EvaluateTriggerGate is the unified Wave 2.2 DSH trigger-isolation entry
// gate for both idle StartTurn and live SteerSend in Go (P0-38).
//
// CRITICAL INVARIANT (P0-32 / P0-39): This function NEVER calls Ack() on any
// claimed batch. It returns ClaimID in TriggerGateResult so StartTurn /
// SteerSend calls AckTriggerClaim ONLY after ClaimIdle+SendClaimed or
// localSteer succeeds, and releases back to PENDING on busy/failure.
func (s *Server) EvaluateTriggerGate(threadID string, frame []byte, _ bool) threads.TriggerGateResult {
	if len(frame) == 0 || threadID == "" {
		return threads.TriggerGateResult{}
	}
	var env triggerFrameEnvelope
	if json.Unmarshal(frame, &env) != nil {
		return threads.TriggerGateResult{}
	}
	ctx := context.Background()
	profile := s.triggerProfileForThread(ctx, threadID, env.Data.Model)
	queue := s.TriggerQueue()

	// Verify internal cross-bridge stamp (P0-45 / V19); forged stamps are rejected!
	if env.Data.TriggerStamp != nil {
		if triggerisolation.VerifyBridgeStamp(s.Secret, env.Data.TriggerStamp) && env.Data.TriggerStamp.Owner == "node" {
			queue.MarkExternalOwnerHandled(env.Data.TriggerStamp.EventID)
			return threads.TriggerGateResult{}
		}
		// Strip unverified/forged external triggerStamp before forwarding.
		if stripped := stripTriggerStampFromFrame(frame); stripped != nil {
			frame = stripped
		}
	}

	cfg := s.triggerIsolationConfig(ctx)
	meta := env.Data.UserMessageMetadata
	strMeta := func(k string) string {
		if meta == nil {
			return ""
		}
		v, _ := meta[k].(string)
		return strings.TrimSpace(v)
	}
	boolMeta := func(k string) bool {
		if meta == nil {
			return false
		}
		v, _ := meta[k].(bool)
		return v
	}

	source := strings.TrimSpace(env.Data.Source)
	if source == "" {
		source = strMeta("source")
	}
	if source == "" {
		source = "user"
	}
	automated := boolMeta("automated") || source == "lead-report" || source == "cron" || source == "background-resume" || source == "recovery"
	intent := strMeta("triggerIntent")
	if intent == "" {
		switch source {
		case "recovery":
			intent = "recovery"
		case "background-resume":
			intent = "background_resume"
		case "cron":
			intent = "cron_task"
		default:
			if !automated {
				intent = "user_input"
			} else {
				intent = "unknown"
			}
		}
	}
	eventID := strMeta("triggerEventId")
	if eventID == "" {
		eventID = fmt.Sprintf("ev:%s:%s:%d", threadID, source, time.Now().UnixMilli())
	}

	avail := queue.IsStorageAvailable()
	ti := profile.TriggerIsolation
	var deadline *int64
	if meta != nil {
		if dl, ok := meta["triggerDeadlineMs"].(float64); ok && dl > 0 {
			v := int64(dl)
			deadline = &v
		}
	}
	dec := triggerisolation.DecideTrigger(triggerisolation.TriggerInput{
		Profile:                 profile.ID,
		ProfileTriggerIsolation: &ti,
		Mode:                    cfg.Mode,
		StorageAvailable:        &avail,
		Source:                  source,
		EventID:                 eventID,
		ThreadID:                threadID,
		Automated:               automated,
		Intent:                  intent,
		Priority:                strMeta("triggerPriority"),
		RequiresReply:           boolMeta("triggerRequiresReply"),
		Blocked:                 boolMeta("triggerBlocked"),
		ExplicitImmediate:       boolMeta("triggerExplicitImmediate"),
		DeliveryDeadlineMs:      deadline,
		ContentKind:             strMeta("triggerContentKind"),
	})

	if dec.Mode == triggerisolation.ModeShadow {
		if profile.TriggerIsolation {
			queue.RecordObservation(eventID, threadID, dec)
			return threads.TriggerGateResult{OutFrame: s.stampTriggerFrame(frame, eventID, "", dec.Action)}
		}
		return threads.TriggerGateResult{}
	}

	if dec.Enforced {
		dlVal := time.Now().UnixMilli() + cfg.MaxDelayMs
		if deadline != nil {
			dlVal = *deadline
		}
		res := queue.Enqueue(triggerisolation.EnqueueInput{
			EventID:     eventID,
			ThreadID:    threadID,
			Source:      source,
			Intent:      intent,
			Action:      dec.Action,
			Priority:    strMeta("triggerPriority"),
			PayloadText: extractTextFromUserMsgRaw(env.Data.UserMessage),
			DeadlineAt:  &dlVal,
		})
		if res.StorageError {
			// Fail-closed: never drop on storage failure.
			return threads.TriggerGateResult{}
		}
		return threads.TriggerGateResult{Isolated: true}
	}

	// Passing / WAKE_NOW / mode=off safe drain: attach pending ATTACH_NEXT,
	// urgent items, mode=off leftovers, OR any due DEFER/DIGEST events (P0-29 / P0-35 / Probe B).
	// Claim ONLY — caller settles via AckTriggerClaim after real dispatch!
	claimID := ""
	updated := frame
	if profile.TriggerIsolation && queue.IsStorageAvailable() {
		pending := queue.ListPending(threadID)
		shouldAttach := len(pending) > 0 && (cfg.Mode == triggerisolation.ModeOff || queue.IsThreadDue(threadID, cfg))
		if !shouldAttach {
			for _, p := range pending {
				if p.Action == triggerisolation.ActionAttachNext || p.Urgent {
					shouldAttach = true
					break
				}
			}
		}
		if shouldAttach {
			if batch := queue.Claim(threadID, nil, 60_000); batch != nil {
				queue.MarkInFlight(batch.ClaimID, triggerisolation.StateAttached)
				if attached := prependDigestToFrame(updated, batch.DigestText); attached != nil {
					updated = attached
					claimID = batch.ClaimID
				} else {
					queue.Ack(batch.ClaimID, triggerisolation.AckCancelled)
				}
			}
		}
	}
	var outFrame []byte
	if profile.TriggerIsolation && cfg.Mode == triggerisolation.ModeEnforce {
		outFrame = s.stampTriggerFrame(updated, eventID, claimID, dec.Action)
	} else if claimID != "" {
		// mode=off safe drain attached pending events: forward updated frame without enforce stamp.
		outFrame = updated
	}
	return threads.TriggerGateResult{
		OutFrame: outFrame,
		ClaimID:  claimID,
	}
}

// FlushDueTriggersOnce polls all due threads in the durable trigger queue and
// starts at most one aggregated WAKE_NOW turn per due thread (P0-29 / Probe B).
// Strictly claims first, dispatches, ACKs only on "started", and releases back
// to PENDING on "busy"/"failed". Returns the number of turns started.
func (s *Server) FlushDueTriggersOnce(ctx context.Context) int {
	// Wave 3.2 P2: Skip gracefully when Go does not own TURNS (no custom
	// dispatcher and Threads controls unavailable), avoiding periodic
	// deliveryFailed noise every 30s.
	s.triggerMu.Lock()
	hasCustom := s.triggerDispatchFn != nil
	s.triggerMu.Unlock()
	if !hasCustom && (s.Threads == nil || !s.Threads.Controls()) {
		return 0
	}
	q := s.TriggerQueue()
	if !q.IsStorageAvailable() {
		return 0
	}
	cfg := s.triggerIsolationConfig(ctx)
	dueThreads := q.DueThreads(cfg)
	started := 0
	for _, threadID := range dueThreads {
		batch := q.Claim(threadID, nil, 60_000)
		if batch == nil {
			continue
		}
		q.MarkInFlight(batch.ClaimID, triggerisolation.StateStarted)
		frame := s.buildDigestTurnFrame(ctx, threadID, batch)
		if frame == nil {
			q.Ack(batch.ClaimID, triggerisolation.AckFailed)
			continue
		}
		status := s.dispatchDigestTurn(ctx, threadID, frame)
		switch status {
		case "started":
			q.Ack(batch.ClaimID, triggerisolation.AckStarted)
			started++
		case "busy":
			q.Ack(batch.ClaimID, triggerisolation.AckBusy)
		default:
			q.Ack(batch.ClaimID, triggerisolation.AckFailed)
		}
	}
	return started
}

func (s *Server) buildDigestTurnFrame(ctx context.Context, threadID string, batch *triggerisolation.ClaimBatch) []byte {
	model := ""
	if db := s.DB(); db != nil {
		qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = db.QueryRowContext(qctx, `SELECT COALESCE(model, '') FROM chat_threads WHERE id = ?`, threadID).Scan(&model)
		cancel()
	}
	part := jsonx.NewObject()
	part.Set("type", "text")
	part.Set("text", batch.DigestText)
	um := jsonx.NewObject()
	um.Set("role", "user")
	um.Set("parts", []any{part})
	meta := jsonx.NewObject()
	meta.Set("automated", true)
	meta.Set("triggerEventId", batch.ClaimID)
	meta.Set("triggerExplicitImmediate", true)
	meta.Set("triggerContentKind", "lead_report")
	data := jsonx.NewObject()
	data.Set("threadId", threadID)
	if model != "" {
		data.Set("model", model)
	}
	data.Set("source", "lead-report")
	data.Set("userMessage", um)
	data.Set("userMessageMetadata", meta)
	frame := jsonx.NewObject()
	frame.Set("type", "generate_response")
	frame.Set("data", data)
	raw := jsonx.Marshal(frame)
	if stamped := s.stampTriggerFrame(raw, batch.ClaimID, batch.ClaimID, triggerisolation.ActionWakeNow); stamped != nil {
		return stamped
	}
	return raw
}

func (s *Server) dispatchDigestTurn(ctx context.Context, threadID string, frame []byte) string {
	s.triggerMu.Lock()
	custom := s.triggerDispatchFn
	s.triggerMu.Unlock()
	if custom != nil {
		return custom(ctx, threadID, frame)
	}
	if s.Threads == nil || !s.Threads.Controls() {
		return "failed"
	}
	// Bypass re-entering TriggerGate: StartTurn receives a Go-signed frame with
	// triggerExplicitImmediate=true -> WAKE_NOW without re-isolating.
	_, sent, busy := s.Threads.StartTurn(threadID, frame)
	if sent {
		return "started"
	}
	if busy {
		return "busy"
	}
	return "failed"
}

// StartTriggerFlusher launches the low-frequency background drainer for due
// DEFER/DIGEST events and stops cleanly in stopServices (zero goroutine leak).
func (s *Server) StartTriggerFlusher(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	s.triggerMu.Lock()
	if s.triggerFlushStop != nil {
		s.triggerMu.Unlock()
		return
	}
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	s.triggerFlushStop = stopCh
	s.triggerFlushDone = doneCh
	s.triggerMu.Unlock()

	go func() {
		defer close(doneCh)
		tk := time.NewTicker(interval)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stopCh:
				return
			case <-tk.C:
				s.FlushDueTriggersOnce(ctx)
			}
		}
	}()
}

func (s *Server) stopTriggerFlusher() {
	s.triggerMu.Lock()
	stopCh := s.triggerFlushStop
	doneCh := s.triggerFlushDone
	s.triggerFlushStop = nil
	s.triggerFlushDone = nil
	s.triggerMu.Unlock()
	if stopCh != nil {
		close(stopCh)
	}
	if doneCh != nil {
		<-doneCh
	}
}

func stripTriggerStampFromFrame(frame []byte) []byte {
	v, err := jsonx.Parse(frame)
	if err != nil {
		return nil
	}
	root, ok := jsonx.AsObject(v)
	if !ok {
		return nil
	}
	data, ok := jsonx.AsObject(root.Val("data"))
	if !ok {
		return nil
	}
	data.Delete("triggerStamp")
	if meta, ok := jsonx.AsObject(data.Val("userMessageMetadata")); ok {
		meta.Delete("triggerStamp")
	}
	return jsonx.Marshal(root)
}

func (s *Server) stampTriggerFrame(frame []byte, eventID, claimID string, action triggerisolation.Action) []byte {
	stamp := triggerisolation.SignBridgeStamp(s.Secret, "go", eventID, claimID, action)
	if stamp == nil {
		return nil
	}
	v, err := jsonx.Parse(frame)
	if err != nil {
		return nil
	}
	root, ok := jsonx.AsObject(v)
	if !ok {
		return nil
	}
	data, ok := jsonx.AsObject(root.Val("data"))
	if !ok {
		return nil
	}
	stObj := jsonx.NewObject()
	stObj.Set("owner", stamp.Owner)
	stObj.Set("eventId", stamp.EventID)
	if stamp.ClaimID != "" {
		stObj.Set("claimId", stamp.ClaimID)
	}
	stObj.Set("decision", string(stamp.Decision))
	stObj.Set("hmac", stamp.HMAC)
	data.Set("triggerStamp", stObj)
	return jsonx.Marshal(root)
}

func prependDigestToFrame(frame []byte, digest string) []byte {
	if digest == "" {
		return nil
	}
	v, err := jsonx.Parse(frame)
	if err != nil {
		return nil
	}
	root, ok := jsonx.AsObject(v)
	if !ok {
		return nil
	}
	data, ok := jsonx.AsObject(root.Val("data"))
	if !ok {
		return nil
	}
	um, ok := jsonx.AsObject(data.Val("userMessage"))
	if !ok {
		return nil
	}
	parts, _ := um.Val("parts").([]any)
	dp := jsonx.NewObject()
	dp.Set("type", "text")
	dp.Set("text", digest)
	next := make([]any, 0, len(parts)+1)
	next = append(next, dp)
	next = append(next, parts...)
	um.Set("parts", next)
	return jsonx.Marshal(root)
}
