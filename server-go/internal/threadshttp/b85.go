package threadshttp

import (
	"context"
	"database/sql"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// B85: the thread side of the brief pipeline (electron/threadBrief/
// service.ts), called from internal/threadbriefs.

// ThreadRow is databaseService.getThreadById(id): nil when there is none.
func (s *Service) ThreadRow(ctx context.Context, id string) (*jsonx.Object, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	return threadsTable.One(db, `WHERE "id" = ?`, id)
}

// TagTodo is applyFollowUp's write: over an inbox thread (an absent status
// is inbox) never tagged before, gtdStatus 'todo' and autoTodo record, with
// skipUpdatedAt. The check and the write share one transaction. The row to
// broadcast comes back; nil when nothing was written.
func (s *Service) TagTodo(ctx context.Context, id string, record *jsonx.Object) (*jsonx.Object, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	var row *jsonx.Object
	err = writeTx(ctx, db, func(tx *sql.Tx) error {
		existing, err := threadsTable.One(tx, `WHERE "id" = ?`, id)
		if err != nil || existing == nil {
			return err
		}
		var meta *jsonx.Object
		switch m := existing.Val("metadata").(type) {
		case nil:
			meta = jsonx.NewObject()
		case *jsonx.Object:
			meta = m
		default:
			return errDefer // { ...primitive } spreads characters, or nothing
		}
		if st := meta.Val("gtdStatus"); st != nil && st != "inbox" {
			return nil // the user moved it: automation is done here
		}
		if jsonx.Truthy(meta.Val("botDm")) || meta.Val("botLane") != nil || jsonx.Truthy(meta.Val("teamChannel")) {
			return nil // bot DMs, room lanes, and team channels are not GTD tasks
		}
		if jsonx.Truthy(meta.Val("autoTodo")) {
			return nil // tagged once already
		}
		patch := jsonx.NewObject()
		patch.Set("gtdStatus", "todo")
		patch.Set("autoTodo", record)
		upd := jsonx.NewObject()
		upd.Set("metadata", patch)
		row, err = updateRow(tx, id, upd, true)
		return err
	})
	return row, err
}
