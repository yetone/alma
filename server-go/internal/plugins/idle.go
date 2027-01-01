package plugins

import (
	"context"
	"database/sql"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// G23: the plugin host of a lazy Node child that is idle while plugins are
// on disk but none of them is enabled (server/g23_pluginhost.go). An eager
// Node's pluginManager ran loadPlugins at boot and activated nothing, so
// what it holds is a function of the disk it scanned then and the
// database: Go builds the same "state" answer (electron/go-b94-bridge.ts)
// without it.

type readKey struct{}

// ForRead marks ctx as a read route's: its "state" op changes nothing, so a
// host that stands in for an idle Node may answer it. The routes that write
// ask the real host, which they would wake anyway, before any write.
func ForRead(ctx context.Context) context.Context { return context.WithValue(ctx, readKey{}, true) }

// IsRead reports ForRead.
func IsRead(ctx context.Context) bool { v, _ := ctx.Value(readKey{}).(bool); return v }

type checkKey struct{}

// ForCheck marks ctx as the update checker's round (G328): its "state" read
// and its "set-updates" only hand an awake Node what Go found.
func ForCheck(ctx context.Context) context.Context {
	return context.WithValue(ctx, checkKey{}, true)
}

// IsCheck reports ForCheck.
func IsCheck(ctx context.Context) bool { v, _ := ctx.Value(checkKey{}).(bool); return v }

// Snapshot is what loadPlugins scanned: each plugin's directory and
// manifest, in scan order. ok=false: Go cannot read the directory as Node
// would.
type Snapshot struct {
	key string
	ok  bool
}

func snapshotKey(list []*disk) string {
	var b strings.Builder
	for _, d := range list {
		b.WriteString(d.dir)
		b.WriteByte(0)
		b.WriteString(jsonx.MarshalString(d.m))
		b.WriteByte(0)
	}
	return b.String()
}

// IdleBoot is loadPlugins at an eager Node's boot, for a launch that starts
// no Node: the scan, and the database writes it makes (a row for a new
// plugin, a granted record for a manifest permission not stored yet —
// presync). Run it only when no plugin on disk is enabled, or every
// enabled one is dormant (G46).
func IdleBoot(ctx context.Context, db *sql.DB, dir string) Snapshot {
	_, list, err := scan(dir)
	if err != nil {
		return Snapshot{}
	}
	if len(list) > 0 {
		if db == nil || presync(ctx, db, list) != nil {
			return Snapshot{}
		}
	}
	return Snapshot{key: snapshotKey(list), ok: true}
}

// IdleEntries is the host's plugins list (go-b94-bridge pluginEntry of each
// PluginInfo loadPlugins built) for the plugins of snap, when the disk is
// still what it was and every plugin there is disabled (status
// "disabled") or dormant (G46: "enabled", as activated). Each plugin has
// no error and uses the database's installUrl when present, permission
// records, updatedAt and settings. ok=false otherwise.
func IdleEntries(ctx context.Context, db *sql.DB, dir string, snap Snapshot) ([]any, bool) {
	list, why := IdleEntriesWhy(ctx, db, dir, snap)
	return list, why == ""
}

// IdleEntriesWhy is IdleEntries with why it declined (G470): a fixed
// phrase, "" when it answered.
func IdleEntriesWhy(ctx context.Context, db *sql.DB, dir string, snap Snapshot) ([]any, string) {
	if !snap.ok {
		return nil, "plugins not scanned at launch"
	}
	_, list, err := scan(dir)
	if err != nil || snapshotKey(list) != snap.key {
		return nil, "plugins on disk changed"
	}
	out := make([]any, 0, len(list))
	if len(list) == 0 {
		return out, ""
	}
	if db == nil {
		return nil, "no database"
	}
	rs, err := rows(ctx, db)
	if err != nil {
		return nil, "plugin rows unread"
	}
	for _, d := range list {
		r := rs[d.id()]
		if r == nil {
			return nil, "plugin without a row"
		}
		status := "disabled"
		if r.Enabled {
			// G46: a dormant plugin, as the Node that wakes for it holds
			// it once activated (activatePlugin's status).
			if dormantEntry(d) == nil {
				return nil, "plugin enabled"
			}
			status = "enabled"
		}
		perms, ok := permissionRecords(ctx, db, d)
		if !ok {
			return nil, "plugin permissions unread"
		}
		rt := &runtime{ID: d.id(), Status: status, UpdatedAt: r.UpdatedAt, Permissions: perms}
		e := jsonx.NewRecord(6)
		e.Set("id", rt.ID)
		e.Set("status", rt.Status)
		if r.InstallURL != nil {
			rt.InstallURL = *r.InstallURL
			e.Set("installUrl", rt.InstallURL)
		}
		p, _ := render(rt, d, r)
		e.Set("updatedAt", rt.UpdatedAt)
		e.Set("permissions", perms)
		e.Set("digest", digest(p))
		out = append(out, e)
	}
	return out, ""
}

// permissionRecords is loadPlugins' permissions for d: getPluginPermissions
// mapped as the db callback maps it (grantedAt null → undefined). A
// manifest permission with no record (loadPlugins would grant and store
// it) is ok=false.
func permissionRecords(ctx context.Context, db *sql.DB, d *disk) ([]any, bool) {
	// Drizzle's select() of getPluginPermissions, column for column: the
	// same statement gets the same plan, so the rows come in Node's order.
	q, err := db.QueryContext(ctx, `select "id", "plugin_id", "permission", "status", "granted_at", "created_at", "updated_at" from "plugin_permissions" where "plugin_permissions"."plugin_id" = ?`, d.id())
	if err != nil {
		return nil, false
	}
	defer q.Close()
	out := []any{}
	have := map[string]bool{}
	for q.Next() {
		var id, pid, perm, status, created, updated string
		var at sql.NullString
		if err := q.Scan(&id, &pid, &perm, &status, &at, &created, &updated); err != nil {
			return nil, false
		}
		o := jsonx.NewRecord(4)
		o.Set("pluginId", pid)
		o.Set("permission", perm)
		o.Set("status", status)
		if at.Valid {
			o.Set("grantedAt", at.String)
		}
		out = append(out, o)
		have[perm] = true
	}
	if q.Err() != nil {
		return nil, false
	}
	perms, _ := d.m.Val("permissions").([]any)
	for _, p := range perms {
		if s, _ := p.(string); !have[s] {
			return nil, false
		}
	}
	return out, true
}
