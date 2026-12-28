package server

// G454: POST /api/threads/:id/compact (compactThread) while the Node child
// is idle. compactThread's checks and inputs, read as Node reads them: the
// effective messages (buildEffectiveMessages of the active path), the
// summary model (autoCompactSettings.summaryModel, else the thread's
// model) on an enabled database provider whose model Go builds, the
// conversation model's effective window (the body's model, else the
// thread's, else the summary model), and the thread's stored fixed
// overhead and wire ratio, which an idle Node reads too. The compaction,
// its writes, broadcasts and answer are turns.ManualCompact's. A plugin
// summary provider, or anything else Go does not build, stays Node's.
// Kill switches: ALMA_NODE_GEN_LAZY_COMPACT=1, and C6's
// ALMA_NODE_COMPACT_MANUAL=1 / ALMA_NODE_COMPACT=1.

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"

	"github.com/yetone/alma/server-go/internal/embeddings"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/threadshttp"
	"github.com/yetone/alma/server-go/internal/turnprep"
	"github.com/yetone/alma/server-go/internal/turns"
)

// compactManualGo is threadshttp.Service.CompactManual: the status and
// answer, or why the compaction stays Node's (a fixed phrase).
func (s *Server) compactManualGo(ctx context.Context, threadID, model string) (int, *jsonx.Object, string) {
	if !s.idleFor("COMPACT") {
		return 0, nil, "compact: Node up"
	}
	release, waiter, acquired := turns.TryAcquireThreadCompaction(threadID)
	if !acquired {
		log.Printf("[ManualCompact] thread %s: compaction already in flight; waiting", threadID)
		select {
		case <-waiter:
		case <-ctx.Done():
		}
		o := jsonx.NewObject()
		o.Set("success", false)
		o.Set("compactedCount", 0)
		o.Set("savedTokens", 0)
		o.Set("code", "already_compacting")
		o.Set("error", "Compaction already in progress for this thread")
		return http.StatusOK, o, ""
	}
	defer release()
	plan, status, answer, why := s.planCompactManual(ctx, threadID, model)
	if plan == nil {
		return status, answer, why
	}
	log.Printf("[ManualCompact] thread %s: Go compacts (Node idle)", threadID)
	run, cancel := context.WithTimeout(context.WithoutCancel(ctx), turns.ManualCompactTimeout)
	defer cancel()
	status, answer = plan.Run(run)
	if status == http.StatusOK && answer != nil && jsonx.Truthy(answer.Val("success")) {
		turnprep.RecordPresendState(threadID, 0, false, "delete")
	}
	return status, answer, ""
}

// planCompactManual is compactThread up to its compaction_started
// broadcast: a plan, or the answer it gives first (status > 0), or why
// it is Node's.
func (s *Server) planCompactManual(ctx context.Context, threadID, model string) (*turns.ManualCompact, int, *jsonx.Object, string) {
	refuse := func(msg string) (*turns.ManualCompact, int, *jsonx.Object, string) {
		o := jsonx.NewObject()
		o.Set("success", false)
		o.Set("error", msg)
		return nil, http.StatusBadRequest, o, ""
	}
	node := func(why string) (*turns.ManualCompact, int, *jsonx.Object, string) {
		return nil, 0, nil, why
	}
	db := s.DB()
	switch {
	case s.turns == nil:
		return node("compact: no Go turns")
	case db == nil:
		return node("compact: no database")
	case s.Caps == nil:
		return node("compact: no capability table")
	}
	zone := s.hostZone()
	if zone == "" {
		return node("compact: no host zone")
	}
	home := s.nodeHome()
	if home == "" {
		return node("compact: no HOME")
	}
	res, err := threadshttp.TurnMessages(ctx, db, threadID, threadshttp.TurnHistoryInput{HostZone: zone})
	if err != nil {
		return node("compact: messages not built")
	}
	rows, err := threadshttp.PresendRowsOf(res.Thread)
	if err != nil {
		return node("compact: rows not read")
	}
	msgs := make([]any, len(res.Prompt))
	for i, m := range res.Prompt {
		msgs[i] = m
	}
	if len(msgs) < 2 {
		return nil, http.StatusOK, turns.NothingToCompact(), ""
	}
	compact := s.turnCompactInputs(ctx, db, threadID, "", "")
	if compact.SettingsWhy != "" || compact.Settings == nil {
		return node("compact: settings not read")
	}
	settings := compact.Settings
	threadModel, _ := res.Thread.Val("model").(string)
	sm := threadModel
	switch v := settings.Val("summaryModel").(type) {
	case string:
		if v != "" {
			sm = v
		}
	case nil:
	default:
		if jsonx.Truthy(v) {
			return node("compact: summary model not a string")
		}
	}
	if sm == "" {
		return refuse("No model configured for summarization")
	}
	pid, mid, ok := embeddings.ParseModelString(sm)
	if !ok {
		return refuse("Invalid summary model configuration")
	}
	if strings.HasPrefix(pid, "plugin:") {
		return node("compact: plugin summary provider")
	}
	row, err := providers.ByID(ctx, db, pid)
	if err != nil {
		return node("compact: summary provider unread")
	}
	if row == nil || !jsonx.Truthy(row.Val("enabled")) {
		return refuse("Summary model provider not found or disabled")
	}
	switch pt, _ := row.Val("type").(string); {
	case pt != "acp" && !summaryModelTypes[pt]:
		return node("compact: summary provider type")
	case pt == "azure" && !jsonx.Truthy(row.Val("baseURL")):
		return node("compact: azure without a base URL")
	}
	// The conversation model's window: the body's, the thread's, the summary model.
	cpid, cmid := pid, mid
	for _, m := range []string{model, threadModel} {
		if m == "" {
			continue
		}
		if p, md, ok := embeddings.ParseModelString(m); ok {
			cpid, cmid = p, md
			break
		}
	}
	caps, why := s.turnCaps(ctx, db, threadID, cpid, cmid)
	if why != "" {
		return node("compact: conversation model caps")
	}
	declared := 0.0
	if caps != nil {
		switch v := caps.Val("contextWindow").(type) {
		case nil:
		case float64:
			declared = v
		default:
			return node("compact: context window not a number")
		}
	}
	reserve := 0.0
	if n, explicit, why := s.turnExplicitMaxOutput(ctx, db, cpid, cmid); why == "" && explicit && n != nil && *n > 0 {
		reserve = *n
	}
	window, ok := turnprep.EffectiveContextWindow(turnprep.ObservedLimits(s.cfg.DataDir), turnprep.LimitKey(cpid, cmid), declared, reserve)
	if !ok {
		return node("compact: observed limits")
	}
	fixed, stored, ok := storedGauge(ctx, db, threadID)
	if !ok {
		return node("compact: thread metadata")
	}
	ahm := func(id string) bool { return s.Caps.AihubmixResponses(ctx, id) } // G370
	block, why := turnprep.PresendSummary(pid, mid, row, ahm)
	if why == "" {
		block, why = s.acpSummaryBlock(ctx, db, threadID, block) // G279c-2c
	}
	if why != "" || block == nil {
		return node("compact: summary model not built")
	}
	var sum turns.TurnStartSummaryModel
	if err := json.Unmarshal(jsonx.Marshal(block), &sum); err != nil {
		return node("compact: summary model not built")
	}
	if sum.MaxOutputTokens == nil {
		sumCaps := caps
		if pid != cpid || mid != cmid {
			if sc, scWhy := s.turnCaps(ctx, db, "", pid, mid); scWhy == "" {
				sumCaps = sc
			} else {
				sumCaps = nil
			}
		}
		if sumCaps != nil {
			if v, ok := sumCaps.Val("maxOutputTokens").(float64); ok && v > 0 {
				sum.MaxOutputTokens = &v
			}
		}
	}
	keep := 4.0 // keepRecentMessages || 4
	switch k := settings.Val("keepRecentMessages").(type) {
	case float64:
		if k != 0 {
			keep = k
		}
	default:
		if jsonx.Truthy(k) {
			return node("compact: keep count not a number")
		}
	}
	threshold, _ := settings.Val("threshold").(float64)
	in := turns.ManualCompactInput{
		Messages: msgs, Rows: rows, Window: window, Fixed: fixed,
		Ratio: turnprep.WireRatioFor(threadID, stored), Threshold: threshold, KeepConfigured: keep, Summary: sum,
		Archive: nodebridge.CompactionArchive{Root: turnprep.ArchiveRoot(home), Enabled: s.nodeGetenv("ALMA_COMPACTION_ARCHIVE") != "0"},
	}
	plan, why := s.turns.PlanManualCompact(threadID, in)
	if plan == nil {
		return node(why)
	}
	return plan, 0, nil, ""
}
