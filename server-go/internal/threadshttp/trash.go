package threadshttp

// Recently Deleted (thread_trash): a thread Go deletes is first copied,
// rows as stored, into thread_trash in the same transaction — Node's
// databaseService.deleteThread → snapshotThreadToTrash. Listing, restoring
// and purging the entries are trash_routes.go.
// A trashed chat keeps its folder: deleteThreadRows hands back no
// workspace, so neither Go nor Node's `deleted` half trashes it until the
// entry is purged.

import (
	"context"
	"database/sql"
	"time"

	"github.com/yetone/alma/server-go/internal/dbrow"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/pixauth"
)

// threadTrashTables is THREAD_TRASH_TABLES (electron/database-sqlite.ts):
// the tables whose thread_id rows go to the trash with the thread.
var threadTrashTables = []string{"chat_messages", "turn_contexts", "reference_links", "reference_snippets", "usage_records"}

// rawRows reads a query's rows as better-sqlite3 hands them to Node: one
// object per row, its columns in the statement's order, INTEGER as an
// integer (a BOOLEAN column's 0/1 too; the driver reads it as an integer,
// and a bool, should one come, goes back to 1/0), REAL as a number, TEXT as a string and a BLOB as the JSON of a
// Buffer, so JSON.stringify's payload and Go's are the same bytes.
func rawRows(ctx context.Context, tx dbtx, query string, args ...any) ([]*jsonx.Object, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []*jsonx.Object{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := jsonx.NewObject()
		for i, c := range cols {
			m.Set(c, nodeValue(vals[i]))
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// nodeValue is a scanned column value as better-sqlite3 returns it.
func nodeValue(v any) any {
	switch x := v.(type) {
	case bool:
		if x {
			return int64(1)
		}
		return int64(0)
	case []byte: // Buffer.toJSON
		data := make([]any, len(x))
		for i, c := range x {
			data[i] = int64(c)
		}
		b := jsonx.NewObject()
		b.Set("type", "Buffer")
		b.Set("data", data)
		return b
	case time.Time: // text the driver read as a time (no such column here): its nearest JS form
		return x.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return v
}

// trashThread is snapshotThreadToTrash for the chat_threads row `row`;
// false = not trashed (an incognito chat is deleted for good).
func trashThread(ctx context.Context, tx dbtx, row *jsonx.Object) (bool, error) {
	if n, ok := row.Val("is_incognito").(int64); ok && n != 0 {
		return false, nil
	}
	id, _ := row.Val("id").(string)
	tables := jsonx.NewObject()
	tables.Set("chat_threads", []any{row})
	count := 0
	for _, t := range threadTrashTables {
		rows, err := rawRows(ctx, tx, `SELECT * FROM `+t+` WHERE thread_id = ?`, id)
		if err != nil {
			rows = nil // Node's catch: a table this profile lacks
		}
		list := make([]any, len(rows))
		for i, r := range rows {
			list[i] = r
		}
		tables.Set(t, list)
		if t == "chat_messages" {
			for _, m := range rows {
				if p, _ := m.Val("parent_tool_call_id").(string); p == "" {
					count++
				}
			}
		}
	}
	payload := jsonx.NewObject()
	payload.Set("version", int64(1))
	payload.Set("tables", tables)
	str := func(k string) any {
		if s, ok := row.Val(k).(string); ok {
			return s
		}
		return nil
	}
	title, _ := row.Val("title").(string)
	_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO thread_trash (thread_id, title, workspace_id, artifact_workspace_id, message_count, deleted_at, payload) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, title, str("workspace_id"), str("artifact_workspace_id"), count, dbrow.Now(), jsonx.MarshalString(payload))
	if err != nil {
		return false, err
	}
	if acc := pixauth.AccountFromContext(ctx); acc != nil {
		_, _ = tx.ExecContext(ctx, `UPDATE thread_trash SET account_id = ? WHERE thread_id = ?`, acc.ID, id)
	} else if owner, ok := row.Val("account_id").(string); ok && owner != "" {
		_, _ = tx.ExecContext(ctx, `UPDATE thread_trash SET account_id = ? WHERE thread_id = ?`, owner, id)
	}
	return true, nil
}

// trashedThreadUses reports whether a Recently Deleted chat still owns the
// workspace (orphanedChatWorkspace's thread_trash check).
func trashedThreadUses(ctx context.Context, db *sql.DB, workspaceID string) bool {
	var one int
	err := db.QueryRowContext(ctx, `SELECT 1 FROM thread_trash WHERE workspace_id = ? OR artifact_workspace_id = ? LIMIT 1`, workspaceID, workspaceID).Scan(&one)
	return err == nil
}
