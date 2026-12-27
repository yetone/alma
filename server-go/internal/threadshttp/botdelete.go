package threadshttp

// A deleted bot's chats go with it: its DM thread (bots.dm_thread_id) and
// every thread whose metadata names it (botDm, botChat, botRoutine; hidden
// room lanes botLane). Empty threads and hidden lanes are deleted for good;
// a thread with messages goes to Recently Deleted (thread_trash), so its
// history is not lost. The rows go in the same transaction as the bot's own
// (bots.Registry.DeleteBot's hook); the broadcast and workspace cleanup run
// after that transaction commits (ThreadDeleted).

import (
	"context"
	"database/sql"
	"errors"
)

// DeletedThread is a thread removed with a bot, for the cleanup that runs
// after the transaction commits.
type DeletedThread struct {
	ID          string
	WorkspaceID string
}

// botThreadIDs lists the threads that belong to a bot: its DM thread and
// every thread whose metadata names it (botDm, botChat, botRoutine, botLane).
func botThreadIDs(ctx context.Context, q dbtx, botID, dmThreadID string) ([]string, error) {
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	add(dmThreadID)
	rows, err := q.QueryContext(ctx, `SELECT id FROM chat_threads WHERE
		CASE WHEN json_valid(metadata) THEN json_extract(metadata, '$.botDm.botId') END = ? OR
		CASE WHEN json_valid(metadata) THEN json_extract(metadata, '$.botChat.botId') END = ? OR
		CASE WHEN json_valid(metadata) THEN json_extract(metadata, '$.botRoutine.botId') END = ? OR
		CASE WHEN json_valid(metadata) THEN json_extract(metadata, '$.botLane.botId') END = ?`,
		botID, botID, botID, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		add(id)
	}
	return ids, rows.Err()
}

// BotThreadIDs lists the threads that belong to a bot, for the work that
// runs before the bot is deleted (stopping their turns).
func (s *Service) BotThreadIDs(ctx context.Context, botID, dmThreadID string) []string {
	db, err := s.db()
	if err != nil {
		return nil
	}
	ids, err := botThreadIDs(ctx, db, botID, dmThreadID)
	if err != nil {
		return nil
	}
	return ids
}

// DeleteBotThreadsTx deletes the threads that belong to a bot inside tx
// (the caller's transaction, with foreign_keys on): its DM thread and every
// thread whose metadata names it (botDm, botChat, botRoutine, botLane).
// Empty threads and hidden room lanes are deleted permanently; threads with
// messages go to Recently Deleted. It returns the deleted threads for the
// caller's post-commit cleanup (ThreadDeleted).
func DeleteBotThreadsTx(ctx context.Context, tx *sql.Tx, botID, dmThreadID string) ([]DeletedThread, error) {
	ids, err := botThreadIDs(ctx, tx, botID, dmThreadID)
	if err != nil {
		return nil, err
	}
	var deleted []DeletedThread
	for _, id := range ids {
		var msgs int
		var lane sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM chat_messages WHERE thread_id = chat_threads.id),
			CASE WHEN json_valid(metadata) THEN json_extract(metadata, '$.botLane') END
			FROM chat_threads WHERE id = ?`, id).Scan(&msgs, &lane)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return deleted, err
		}
		permanent := msgs == 0 || lane.Valid && lane.String != ""
		outcome, ws, trashed, derr := deleteThreadRowsTx(ctx, tx, id, permanent, true)
		if derr != nil {
			if errors.Is(derr, errDefer) {
				continue // missing
			}
			return deleted, derr
		}
		if outcome == "deleted" {
			if trashed {
				ws = "" // a chat in Recently Deleted keeps its folder until purged
			}
			deleted = append(deleted, DeletedThread{ID: id, WorkspaceID: ws})
		}
	}
	return deleted, nil
}

// ThreadDeleted runs the cleanup for a thread deleted outside the thread
// routes (a bot's chats going with the bot): the chat's workspace, its
// terminals and the thread_deleted broadcast.
func (s *Service) ThreadDeleted(ctx context.Context, id, workspaceID string) {
	db, err := s.db()
	if err != nil {
		return
	}
	s.deletedEffects(ctx, db, id, workspaceID, "bots-delete")
}
