// Package channels is the Go port of GET /api/channels/:platform
// (electron/server.ts, databaseService.getDistinctChannels): the chats each
// bot platform has mapped to threads, for the workspace binding UI.
// Read-only over channel_mappings, which only Node's bot bridges write.
//
// Go runs Node's SQL text unchanged. Its GROUP BY picks title and
// updated_at from a bare-column row of each group, which SQLite chooses
// the same way for the same statement and plan. A value of a type the
// mapping columns never hold (Node writes TEXT) defers.
//
// POST /api/channels/telegram/clear-inactive is served by threadshttp
// (b35.go) under this group's name: it deletes threads through B31's
// delete, so it needs ALMA_GO_TURNS' registry and write gate.
package channels

import (
	"database/sql"
	"net/http"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
)

// Group is the route group's kill-switch name.
const Group = "channels"

// Register adds the route.
func Register(r *router.Registry, db func() *sql.DB) {
	r.Handle(http.MethodGet, "/api/channels/:platform", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		return list(w, r, db)
	})
}

const distinctSQL = `SELECT cm.external_chat_id, ct.title, cm.updated_at
                 FROM channel_mappings cm
                 LEFT JOIN chat_threads ct ON cm.thread_id = ct.id
                 WHERE cm.platform = ?
                 GROUP BY cm.external_chat_id
                 ORDER BY cm.updated_at DESC`

func list(w http.ResponseWriter, r *http.Request, dbf func() *sql.DB) error {
	platform := router.Param(r, "platform")
	switch platform {
	case "telegram", "discord", "feishu", "lark", "weixin", "dingtalk", "qq":
	default:
		httpx.Error(w, r, http.StatusBadRequest, "Invalid platform")
		return nil
	}
	db := dbf()
	if db == nil {
		return httpx.ErrDefer
	}
	rows, err := db.QueryContext(r.Context(), distinctSQL, platform)
	if err != nil {
		return httpx.ErrDefer // Node answers its own 500
	}
	defer rows.Close()
	channels := []any{}
	for rows.Next() {
		var chatID, title, updated any
		if err := rows.Scan(&chatID, &title, &updated); err != nil {
			return httpx.ErrDefer
		}
		id, ok := chatID.(string)
		if !ok {
			return httpx.ErrDefer
		}
		at, ok := updated.(string)
		if !ok {
			return httpx.ErrDefer
		}
		label := id
		switch t := title.(type) {
		case string:
			if t != "" {
				label = t
			}
		case nil:
		default:
			return httpx.ErrDefer
		}
		o := jsonx.NewObject()
		o.Set("externalChatId", id)
		o.Set("label", label)
		o.Set("lastActive", at)
		channels = append(channels, o)
	}
	if err := rows.Err(); err != nil {
		return httpx.ErrDefer
	}
	out := jsonx.NewObject()
	out.Set("channels", channels)
	httpx.JSON(w, r, http.StatusOK, out)
	return nil
}
