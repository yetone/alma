package threadshttp

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/yetone/alma/server-go/internal/dbrow"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// LastUserMessage is the row id of the newest thing the person said in the
// chat, as its path has it; "" for none. What Alma asked of itself (a nudge,
// a notice) is not theirs, and what was said while another message was being
// answered belongs to that one.
func (s *Service) LastUserMessage(ctx context.Context, threadID string) (string, error) {
	db, err := s.db()
	if err != nil {
		return "", err
	}
	// Asked while the answer is being written, so the read is the one that
	// works on a running turn (and repairs an old path first).
	t, err := ReadThreadRepaired(ctx, db, threadID)
	if err != nil || t == nil {
		return "", err
	}
	msgs, _ := t.Val("messages").([]any)
	for i := len(msgs) - 1; i >= 0; i-- {
		row, _ := msgs[i].(*jsonx.Object)
		if row == nil {
			continue
		}
		if m, _ := jsonx.AsObject(row.Val("metadata")); m != nil && (m.Has("personalBusy") || m.Has("steering")) {
			continue // said while the answer was being written: beside it
		}
		said, err := userParticipation(row)
		if err != nil {
			return "", err
		}
		if said {
			id, _ := row.Val("id").(string)
			return id, nil
		}
	}
	return "", nil
}

// CopyTail puts a copy of oldID's messages from fromID on into newID, which
// has none yet: rows, path and turn contexts in one transaction. oldID is
// left as it is. open is false, and nothing is written, when one of them is
// still being answered (a message sent while the chat was busy).
func (s *Service) CopyTail(ctx context.Context, oldID, newID, fromID string) (open bool, err error) {
	db, err := s.db()
	if err != nil {
		return false, err
	}
	if _, err := ReadThreadRepaired(ctx, db, oldID); err != nil {
		return false, err // its path, where it is an old one's
	}
	var ids []any
	err = writeTx(ctx, db, func(tx *sql.Tx) error {
		t, err := readThread(tx, oldID, true)
		if err != nil {
			return err
		}
		if t == nil {
			return fmt.Errorf("thread %s not found", oldID)
		}
		msgs, _ := t.Val("messages").([]any)
		at := -1
		for i, v := range msgs {
			if row, _ := v.(*jsonx.Object); row != nil && row.Val("id") == fromID {
				at = i
			}
		}
		if at < 0 {
			return fmt.Errorf("message %s is not in thread %s", fromID, oldID)
		}
		var used int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM "chat_messages" WHERE "thread_id" = ?`, newID).Scan(&used); err != nil {
			return err
		}
		if used > 0 {
			return fmt.Errorf("thread %s is in use", newID)
		}

		base := time.Now().UTC().Truncate(time.Millisecond)
		stamp := func(k int) string { return base.Add(time.Duration(k) * time.Millisecond).Format(isoLayout) }
		var rows, path []any
		var parent any
		for _, v := range msgs[at:] {
			row, _ := v.(*jsonx.Object)
			if row == nil {
				continue
			}
			msg, ok := jsonx.AsObject(row.Val("message"))
			if !ok {
				continue
			}
			meta, _ := jsonx.AsObject(row.Val("metadata"))
			if meta != nil && meta.Val("personalBusy") == true {
				return nil
			}
			from, _ := msg.Val("id").(string)
			msg = msg.Clone()
			msg.Set("id", dbrow.NewID())
			id := newID + "--" + msg.Val("id").(string)
			metaText := "{}"
			if meta != nil {
				metaText = string(jsonx.Marshal(meta))
			}
			k := len(path)
			if _, err := tx.Exec(`INSERT INTO "chat_messages" ("id", "thread_id", "parent_id", "slot_id", "depth", "parent_tool_call_id", "message", "timestamp", "metadata", "created_at", "updated_at")
				VALUES (?, ?, ?, ?, ?, NULL, ?, ?, ?, ?, ?)`,
				id, newID, parent, id, k, string(jsonx.Marshal(msg)), stamp(k), metaText, stamp(k), stamp(k)); err != nil {
				return err
			}
			if from != "" {
				tx.Exec(`INSERT OR IGNORE INTO turn_contexts (message_id, thread_id, memory, dynamic, created_at)
					SELECT ?, ?, memory, dynamic, ? FROM turn_contexts WHERE thread_id = ? AND message_id = ?`,
					msg.Val("id"), newID, dbrow.Now(), oldID, from) //nolint:errcheck
			}
			parent = id
			path = append(path, id)
			r := jsonx.NewObject()
			r.Set("message", msg)
			r.Set("metadata", row.Val("metadata"))
			r.Set("createdAt", stamp(k))
			rows = append(rows, r)
		}
		if len(path) == 0 {
			return fmt.Errorf("thread %s has nothing from %s on", oldID, fromID)
		}
		chron, err := chronology(rows)
		if err != nil {
			return err
		}
		meta := jsonx.NewObject()
		meta.Set("activePath", path)
		meta.Set("chronology", chron)
		meta.Set("_activePathRebuilt", true)
		set := jsonx.NewObject()
		set.Set("metadata", meta)
		if _, err := updateRow(tx, newID, set, false); err != nil {
			return err
		}
		open, ids = true, path
		return nil
	})
	if open && err == nil {
		s.indexCopies(ctx, db, ids) // what stays is found in the chat they came from
	}
	return open && err == nil, err
}
