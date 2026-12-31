package server

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/turnprep"
	"github.com/yetone/alma/server-go/internal/turns"
)

// finishFacts (G7 (c), turns/finishanswer.go) reads what finalizeTurn's
// answer reads of Node's state: the thread's channel mapping, its
// metadata.cronFor, and resolveModelCapabilities' window (clamped by the
// observed limits) and maxOutputTokens.
func (s *Server) finishFacts(ctx context.Context, p *nodebridge.TurnPrepareResponse) *turns.FinishFacts {
	f := &turns.FinishFacts{}
	db := s.DB()
	if db == nil {
		f.ChannelWhy, f.CronForWhy, f.WindowWhy = "no database", "no database", "no database"
		return f
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var one int
	switch err := db.QueryRowContext(ctx, `SELECT 1 FROM channel_mappings WHERE thread_id = ? AND COALESCE(attached, 0) = 0 LIMIT 1`, p.ThreadID).Scan(&one); {
	case err == nil:
		f.ChannelMapped = true
	case errors.Is(err, sql.ErrNoRows):
	default:
		f.ChannelWhy = "channel mappings: " + err.Error()
	}
	// The phone's push leaves such a reply to the main conversation's report
	// (replyNotifyGo); the desktop raises its own from this event.
	if skip, _, err := s.personalReplyNotify(ctx, p.ThreadID); err == nil && skip && p.GoEntered != nil {
		src, _ := p.GoEntered.Source.(string)
		f.ReportedInMain = s.Personal.Current().ReportsTurn(ctx, p.ThreadID, src)
	}
	var meta sql.NullString
	switch err := db.QueryRowContext(ctx, `SELECT metadata FROM chat_threads WHERE id = ?`, p.ThreadID).Scan(&meta); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		f.CronForWhy = "thread row: " + err.Error()
	case meta.Valid:
		v, err := jsonx.Parse([]byte(meta.String))
		if err != nil {
			f.CronForWhy = "thread metadata: bad JSON"
		} else if o, ok := jsonx.AsObject(v); ok && o != nil {
			f.CronFor = jsonx.Truthy(o.Val("cronFor"))
		}
	}
	switch {
	case p.ModelID == "" || p.ProviderID == "":
		f.WindowWhy = "no providerId/modelId"
	case s.Caps == nil:
		f.WindowWhy = "no capability table"
	default:
		caps, why := s.turnCaps(ctx, db, p.ThreadID, p.ProviderID, p.ModelID)
		if why != "" {
			f.WindowWhy = why
			break
		}
		declared := 0.0
		if caps != nil {
			switch v := caps.Val("contextWindow").(type) {
			case nil:
			case float64:
				declared = v
			default:
				f.WindowWhy = "a context window that is not a number"
				return f
			}
			switch v := caps.Val("maxOutputTokens").(type) {
			case nil:
			case float64:
				f.MaxOut = &v
			default:
				f.WindowWhy = "a maxOutputTokens that is not a number"
				return f
			}
		}
		w, ok := turnprep.EffectiveContextWindow(turnprep.ObservedLimits(s.cfg.DataDir), turnprep.LimitKey(p.ProviderID, p.ModelID), declared)
		if !ok {
			f.WindowWhy = "an observed limit JavaScript reads otherwise"
			break
		}
		f.Window = w
	}
	return f
}
