package acphost

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/yetone/alma/server-go/internal/acpsession"
)

const acpParkedTable = `CREATE TABLE IF NOT EXISTS acp_parked_sessions (policy_key TEXT PRIMARY KEY, data TEXT NOT NULL)`

// loadParked restores the agent sessions the last process parked, so the
// first turn after a restart resumes instead of replaying the whole chat.
func (h *Host) loadParked() []acpsession.ParkedSession {
	db := h.d.DB()
	if db == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, acpParkedTable); err != nil {
		h.d.Log("[ACP] parked sessions table: %v", err)
		return nil
	}
	rows, err := db.QueryContext(ctx, `SELECT data FROM acp_parked_sessions`)
	if err != nil {
		h.d.Log("[ACP] load parked sessions: %v", err)
		return nil
	}
	defer rows.Close()
	var out []acpsession.ParkedSession
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var p acpsession.ParkedSession
		if json.Unmarshal([]byte(raw), &p) == nil && p.Key != "" && p.SessionID != "" {
			out = append(out, p)
		}
	}
	return out
}

// saveParked replaces the stored parked sessions with ps.
func (h *Host) saveParked(ps []acpsession.ParkedSession) {
	db := h.d.DB()
	if db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, acpParkedTable); err != nil {
		h.d.Log("[ACP] parked sessions table: %v", err)
		return
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		h.d.Log("[ACP] save parked sessions: %v", err)
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM acp_parked_sessions`); err != nil {
		h.d.Log("[ACP] save parked sessions: %v", err)
		return
	}
	for _, p := range ps {
		raw, err := json.Marshal(p)
		if err != nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO acp_parked_sessions (policy_key, data) VALUES (?, ?)`, p.Key, string(raw)); err != nil {
			h.d.Log("[ACP] save parked sessions: %v", err)
			return
		}
	}
	if err := tx.Commit(); err != nil && err != sql.ErrTxDone {
		h.d.Log("[ACP] save parked sessions: %v", err)
	}
}
