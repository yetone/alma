// Package secrets is the Go port of GET /api/secrets: the names and
// metadata of the secrets table (never the values).
//
// POST and DELETE stay in Node: a write encrypts with Electron's
// safeStorage (the OS keychain) and drops secretsService's decrypted-value
// cache, which agent shells read for env injection.
package secrets

import (
	"database/sql"
	"net/http"
	"strings"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/pixauth"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/store"
)

// Group is the route group's kill-switch name.
const Group = "secrets"

// Register adds the group's route.
func Register(r *router.Registry, db func() *sql.DB) {
	r.Handle(http.MethodGet, "/api/secrets", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		d := db()
		if d == nil {
			return httpx.ErrDefer
		}
		var list []any
		var err error
		if acc := pixauth.AccountFromContext(r.Context()); acc != nil {
			list, err = ListForAccount(d, acc.ID)
		} else {
			list, err = List(d)
		}
		if err != nil {
			return httpx.ErrDefer // Node's 500 carries the driver's own message
		}
		out := jsonx.NewObject()
		out.Set("secrets", list)
		httpx.JSON(w, r, 200, out)
		return nil
	})
}

// List is secretsService.list(): SELECT * FROM secrets (no ORDER BY, so
// the same table scan Node's Drizzle query makes).
func List(db *sql.DB) ([]any, error) {
	return ListForAccount(db, "")
}

// ListForAccount returns metadata for secrets owned by accountID (all rows
// without referencing account_id when accountID is empty).
func ListForAccount(db *sql.DB, accountID string) ([]any, error) {
	if ok, err := store.TableExists(db, "secrets"); err != nil || !ok {
		return nil, httpx.ErrDefer
	}
	var rows *sql.Rows
	var err error
	if accountID != "" {
		rows, err = db.Query(`SELECT "name", "encrypted_value", "note", "env", "created_at", "updated_at" FROM "secrets" WHERE "account_id" = ?`, accountID)
	} else {
		rows, err = db.Query(`SELECT "name", "encrypted_value", "note", "env", "created_at", "updated_at" FROM "secrets"`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []any{}
	for rows.Next() {
		var name, enc, note, env, created, updated any
		if err := rows.Scan(&name, &enc, &note, &env, &created, &updated); err != nil {
			return nil, err
		}
		encStr, ok := enc.(string)
		if !ok || !textOrNull(name) || !textOrNull(note) || !textOrNull(created) || !textOrNull(updated) {
			return nil, httpx.ErrDefer
		}
		envOn, ok := truthyInt(env)
		if !ok {
			return nil, httpx.ErrDefer
		}
		o := jsonx.NewObject()
		o.Set("name", name)
		o.Set("note", note)
		o.Set("env", envOn)
		o.Set("createdAt", created)
		o.Set("updatedAt", updated)
		o.Set("encrypted", strings.HasPrefix(encStr, "enc:"))
		list = append(list, o)
	}
	return list, rows.Err()
}

func textOrNull(v any) bool {
	switch v.(type) {
	case nil, string:
		return true
	}
	return false
}

// truthyInt is !!value for what an integer column returns.
func truthyInt(v any) (bool, bool) {
	switch x := v.(type) {
	case nil:
		return false, true
	case int64:
		return x != 0, true
	case float64:
		return x != 0 && x == x, true
	case string:
		return x != "", true
	}
	return false, false
}
