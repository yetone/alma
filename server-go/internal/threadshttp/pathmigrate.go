package threadshttp

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// PathMigrateEnabled: the one-time activePath migration of a thread that
// has messages (getThreadWithMessages' tree walk, then {...metadata,
// activePath, _activePathRebuilt: true}) is written in Go. Kill switch
// ALMA_NODE_GEN_PATH_MIGRATE=1 (OWNER / REGISTRY imply it): such a read
// defers to Node, as before. The empty-thread migration (migrateEmptyPath)
// is not behind it.
func PathMigrateEnabled() bool {
	return os.Getenv("ALMA_NODE_GEN_PATH_MIGRATE") != "1" && os.Getenv("ALMA_NODE_GEN_OWNER") != "1" &&
		os.Getenv("ALMA_NODE_GEN_REGISTRY") != "1"
}

// treePathMigration is the one-time migration getThreadWithMessages writes
// for a thread with message rows whose metadata has an activePath array
// but no truthy _activePathRebuilt. A first migration trusts the tree walk;
// after a dangling ID was dropped, an intact path may only be extended.
// ok=false leaves the thread to readThread (it defers to Node):
// no such migration, a thread being generated (unless live: a Go turn
// owns it), or anything this port does not reproduce (metadata without
// an activePath array takes Node's
// timestamp fallback first; a createdAt that is not toISOString() output).
func treePathMigration(tx dbtx, id string, live bool) (meta *jsonx.Object, path []any, ok bool, err error) {
	if !PathMigrateEnabled() {
		return nil, nil, false, nil
	}
	t, err := threadsTable.One(tx, `WHERE "id" = ?`, id)
	if err != nil || t == nil {
		return nil, nil, false, err
	}
	if jsonx.Truthy(t.Val("isGenerating")) && !live {
		return nil, nil, false, nil
	}
	if ok, err := rawMetadataOK(tx, id); err != nil || !ok {
		return nil, nil, false, err
	}
	meta, isObj := jsonx.AsObject(t.Val("metadata"))
	if !isObj || jsonx.Truthy(meta.Val("_activePathRebuilt")) {
		return nil, nil, false, nil
	}
	raw, isArr := meta.Val("activePath").([]any)
	if !isArr {
		return nil, nil, false, nil
	}
	stored := make([]string, len(raw))
	for i, v := range raw {
		s, isStr := v.(string)
		if !isStr {
			return nil, nil, false, nil
		}
		stored[i] = s
	}
	all, err := lightRows(tx, id)
	if err != nil || len(all) == 0 {
		// errDefer (an unusual createdAt) leaves it to Node; no rows is
		// migrateEmptyPath's.
		return nil, nil, false, nil
	}
	final := stored
	rebuilt, reliable, err := walkPath(all, stored)
	if err != nil {
		return nil, nil, false, nil
	}
	if reliable && !sameIDs(rebuilt, stored) {
		final = rebuilt
		if meta.Val("_activePathRebuilt") == false {
			kept := selectSurvivingPath(all, stored)
			if len(kept) > len(rebuilt) || !sameIDs(kept, rebuilt[:len(kept)]) {
				final = kept
			}
		}
	}
	path = make([]any, len(final))
	for i, s := range final {
		path[i] = s
	}
	return meta, path, true, nil
}

// An explicit false marks a second pass after dropping missing rows. A
// steer and the reply that continued the chat can share a parent but have
// different slots. A single root-to-leaf walk would discard one of them.
// Another delete can land before this read. Validate only through the
// last surviving ID, requiring each ancestor to appear before its child.
func selectSurvivingPath(all []lightRow, path []string) []string {
	positions := make(map[string]int, len(path))
	for i, id := range path {
		positions[id] = i
	}
	slots := make(map[string]bool, len(path))
	end := 0
	for _, m := range all {
		i, active := positions[m.id]
		if !active {
			continue
		}
		if m.parentTool != "" {
			return nil
		}
		if p, ok := positions[m.parent]; m.hasParent && (!ok || p >= i) {
			return nil
		}
		slots[m.slotKey()] = true
		end = max(end, i+1)
	}
	if len(slots) != end { // a gap before the last row or a repeated slot
		return nil
	}
	return path[:end]
}

func sameIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// migrateTreePath writes treePathMigration's result as Node's
// updateThread(id, {metadata: {...metadata, activePath,
// _activePathRebuilt: true}}, {skipUpdatedAt: true}) does. Node's read
// goes on to the chronology refresh, which readThread then reports as
// stale. migrated is false when there was nothing to write.
func migrateTreePath(tx *sql.Tx, id string, live bool) (migrated bool, err error) {
	meta, path, ok, err := treePathMigration(tx, id, live)
	if err != nil || !ok {
		return false, err
	}
	next := meta.Clone()
	next.Set("activePath", path)
	next.Set("_activePathRebuilt", true)
	upd := jsonx.NewObject()
	upd.Set("metadata", next)
	if _, err := updateRow(tx, id, upd, true); err != nil {
		return false, err
	}
	return true, nil
}

// migrateTreeRead is getThreadWithMessages' writes for a thread the
// one-time tree migration applies to, in one transaction as Node's read
// makes them: the migration, then the chronology refresh when the
// conversation's chronology differs from the stored one. synced is the row
// getThread broadcasts as thread_updated (only when the chronology changed,
// as Node's GET). Any other write the read needs, or a refresh behind its
// kill switch, returns errDefer and rolls the migration back with it, so
// Node's read makes both. migrated is false when the migration was no
// longer due by the time the write began (G411: a read beside it, the
// desktop's GET and a refs provider's, made it first); the caller's read
// goes on as for any migrated thread.
func migrateTreeRead(tx *sql.Tx, id string, live bool) (synced *jsonx.Object, migrated bool, err error) {
	ok, err := migrateTreePath(tx, id, live)
	if err != nil || !ok {
		return nil, false, err
	}
	_, err = readThread(tx, id, live)
	var sc *staleChronology
	switch {
	case err == nil:
		return nil, true, nil
	case errors.As(err, &sc) && ChronologyRefreshEnabled():
		_, synced, err = refreshChronology(tx, id, live)
		return synced, true, err
	default:
		return nil, false, err
	}
}

// pathMigrated logs a migrateTreeRead whose transaction committed (a read
// that rolled back is Node's, and is not logged).
func pathMigrated(id string) {
	log.Printf("[threads-http] thread %s: activePath migration in Go", id)
}

// MigratePathForTurn is the activePath migration a turn's start makes
// (Node's turn reads getThreadWithMessages after the user row): a Go-owned
// turn on a thread without _activePathRebuilt calls it so the thread is
// left as Node's turn would leave it, and later reads (GET, the refs
// providers) answer in Go. The chronology refresh follows as in
// RepairForRead.
func MigratePathForTurn(ctx context.Context, db *sql.DB, id string) error {
	return repairForRead(ctx, db, id, true)
}
