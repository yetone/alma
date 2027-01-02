package server

// G173: the personal agent's createThread (a dispatched job's or an
// inbound run's own conversation) is written in Go: the workspace the
// follow named, else the dispatching conversation's, else the default; the
// row and its metadata in one transaction, then thread_created. Node is
// asked where Go is unsure (an empty title, a default workspace Go may not
// create, an update Node would write its own way), or with
// ALMA_NODE_PERSONAL_NOTICES=1.

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"

	"github.com/yetone/alma/server-go/internal/chanops"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

func (s *Server) personalCreateThreadGo(h *personal.NodeHost) {
	if os.Getenv(personalNoticesNodeKey) == "1" {
		return
	}
	h.GoCreateThread = s.createThreadGo
}

// errCreateNode: Go is unsure before anything was written.
var errCreateNode = errors.New("createThread: Node's")

// createThreadGo is the createThread lambda; ok false leaves it to Node
// (nothing written then).
func (s *Server) createThreadGo(ctx context.Context, title, model string, meta *jsonx.Object) (string, bool, error) {
	return s.createThreadGoWithPrivacy(ctx, title, model, meta, false)
}

// createThreadGoWithPrivacy commits the privacy policy with the thread and
// metadata, so no observer can see or reuse an unprotected room lane.
func (s *Server) createThreadGoWithPrivacy(ctx context.Context, title, model string, meta *jsonx.Object, isIncognito bool) (string, bool, error) {
	db := s.DB()
	if db == nil || title == "" {
		return "", false, nil
	}
	if meta == nil {
		meta = jsonx.NewObject()
	}
	wsByID := func(id string) (string, error) {
		var one int
		err := db.QueryRowContext(ctx, `SELECT 1 FROM "workspaces" WHERE "id" = ?`, id).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		return id, nil
	}
	ws := ""
	if pid, ok := meta.Val("projectId").(string); ok && pid != "" {
		var err error
		if ws, err = wsByID(pid); err != nil {
			return "", false, nil
		}
	}
	if ws == "" {
		if run, ok := jsonx.AsObject(meta.Val("personalRun")); ok && run.Val("kind") == "dispatch" && jsonx.Truthy(run.Val("parentThreadId")) {
			parent, ok := run.Val("parentThreadId").(string)
			if !ok {
				return "", false, nil
			}
			var pws sql.NullString
			err := db.QueryRowContext(ctx, `SELECT "workspace_id" FROM "chat_threads" WHERE "id" = ?`, parent).Scan(&pws)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return "", false, nil
			}
			if pws.String != "" {
				if ws, err = wsByID(pws.String); err != nil {
					return "", false, nil
				}
			}
		}
	}
	if ws == "" {
		dir := s.cfg.DataDir
		if dir == "" {
			dir = store.DataDir()
		}
		var err error
		if ws, err = chanops.DefaultWorkspace(ctx, db, dir); err != nil {
			return "", false, nil
		}
	}
	// { ...thread.metadata ({}), ...metadata } with projectId taken out.
	md := jsonx.NewObject()
	for _, k := range meta.Keys() {
		if k != "projectId" {
			md.Set(k, meta.Val(k))
		}
	}
	up := jsonx.NewObject()
	up.Set("metadata", md)
	if isIncognito {
		up.Set("isIncognito", true)
	}
	var m any
	if model != "" {
		m = model
	}
	var id string
	var row *jsonx.Object
	err := threadshttp.WriteTx(ctx, db, func(tx *sql.Tx) error {
		var err error
		if id, err = chanops.CreateThreadTx(ctx, tx, title, m, ws, nil); err != nil {
			return err
		}
		if row, err = threadshttp.UpdateThread(tx, id, up, false); err != nil {
			return err
		}
		if row == nil {
			return errCreateNode
		}
		return nil
	})
	if err != nil {
		return "", false, nil // rolled back: Node writes it
	}
	if meta.Val("botLane") != nil {
		s.lanes.Add(id) // before its thread_created: no client hears of it
	}
	if s.Threads != nil {
		if err := s.Threads.Broadcast(ctx, "thread_created", row, nil); err != nil {
			log.Printf("[Personal] thread_created: %v", err)
		}
	}
	return id, true, nil
}
