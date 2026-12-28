package server

// G23: threads-rt context-gauge while the lazy Node child is idle. GET
// /api/threads/:id/context-usage asked Node for the numbers Node keeps:
// resolveModelCapabilities through effectiveContextWindow, the thread's
// fixed overhead and wire ratio, the host zone and gaugeOutputReserve. A
// Node that has not started has no live overhead or ratio for the thread,
// so it reads the ones stored on the thread (fixedOverheadFor,
// wireRatioFor), which Go reads here; the window is turnCaps (a database
// provider's capabilities, as the turn's compaction reads them). A plugin,
// built-in or ACP provider, or anything JavaScript reads otherwise, still
// asks Node. Kill switch: ALMA_NODE_GEN_LAZY_THREADSRT=1 (with g23rt.go).

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"math"
	"strings"
	"sync"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/turnprep"
)

// idleGauge is the threads-rt context-gauge answer, or nil for Node's
// and why: a fixed phrase for the wake reason (G358), an error's text cut.
func (s *Server) idleGauge(ctx context.Context, threadID, providerID, modelID string) (*jsonx.Object, string) {
	if !s.idleFor("THREADSRT") {
		return nil, ""
	}
	if s.Caps == nil || modelID == "" {
		return nil, "gauge: no capabilities or model"
	}
	out, why := s.idleGaugeRead(ctx, threadID, providerID, modelID)
	if out == nil {
		if _, seen := gaugeLogged.LoadOrStore(threadID, true); !seen {
			log.Printf("[threads-g23] context gauge of %s asks Node: %s", threadID, why)
		}
		phrase, _, _ := strings.Cut(why, ":")
		return nil, "gauge: " + phrase
	}
	if _, seen := gaugeLogged.LoadOrStore(threadID, true); !seen { // once per thread: the gauge polls
		log.Printf("[threads-g23] context gauge of %s read in Go (Node idle)", threadID)
	}
	return out, ""
}

func (s *Server) idleGaugeRead(ctx context.Context, threadID, providerID, modelID string) (*jsonx.Object, string) {
	db := s.DB()
	if db == nil {
		return nil, "no database"
	}
	zone := s.hostZone()
	if zone == "" {
		return nil, "no host zone"
	}
	overhead, ratio, ok := storedGauge(ctx, db, threadID)
	if !ok {
		return nil, "thread metadata"
	}
	caps, why := s.turnCaps(ctx, db, threadID, providerID, modelID)
	if why != "" {
		return nil, why
	}
	declared, reserve := 0.0, 32_000.0 // gaugeOutputReserve: min(outputLimit ?? OUTPUT_TOKEN_MAX, OUTPUT_TOKEN_MAX)
	if caps != nil {
		switch v := caps.Val("contextWindow").(type) {
		case nil:
		case float64:
			declared = v
		default:
			return nil, "contextWindow"
		}
		switch v := caps.Val("maxOutputTokens").(type) {
		case nil:
		case float64:
			reserve = math.Min(v, reserve)
		default:
			return nil, "maxOutputTokens"
		}
	}
	if n, explicit, why := s.turnExplicitMaxOutput(ctx, db, providerID, modelID); why == "" && explicit && n != nil && *n > 0 {
		reserve = math.Floor(*n)
	}
	window, ok := turnprep.EffectiveContextWindow(turnprep.ObservedLimits(s.cfg.DataDir), turnprep.LimitKey(providerID, modelID), declared, 0)
	if !ok {
		return nil, "observed context limits"
	}
	compact, why := s.gaugeCompactWindow(ctx, db, threadID, providerID, modelID, window) // G357
	if why != "" {
		return nil, why
	}
	out := jsonx.NewObject()
	out.Set("contextWindow", window)
	if compact > 0 {
		out.Set("compactWindow", compact)
	}
	if own, ok := providers.ChatWindowOf(ctx, db, threadID, providerID, modelID); ok {
		out.Set("chatContextWindow", float64(own))
	}
	out.Set("fixedOverhead", overhead)
	out.Set("wireRatio", ratio)
	out.Set("hostZone", zone)
	out.Set("outputReserve", reserve)
	return out, ""
}

var gaugeLogged sync.Map

// storedGauge is fixedOverheadFor and wireRatioFor with no live value:
// the thread's metadata.fixedOverheadTokens (a number > 0, else 0) and
// metadata.wireTokenRatio (a number > 1, else 1).
func storedGauge(ctx context.Context, db *sql.DB, threadID string) (float64, float64, bool) {
	var raw sql.NullString
	err := db.QueryRowContext(ctx, `SELECT metadata FROM chat_threads WHERE id = ?`, threadID).Scan(&raw)
	overhead, ratio := 0.0, 1.0
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return overhead, ratio, true // getThreadById: undefined
	case err != nil:
		return 0, 0, false
	}
	if !raw.Valid || raw.String == "" {
		return overhead, ratio, true
	}
	v, err := jsonx.Parse([]byte(raw.String))
	if err != nil {
		return 0, 0, false // Node's JSON.parse throws
	}
	meta, ok := jsonx.AsObject(v)
	if !ok {
		return overhead, ratio, true // metadata?.x of a non-object: undefined
	}
	if f, ok := meta.Val("fixedOverheadTokens").(float64); ok && f > 0 {
		overhead = f
	}
	if r, ok := meta.Val("wireTokenRatio").(float64); ok && r > 1 {
		ratio = r
	}
	return overhead, ratio, true
}
