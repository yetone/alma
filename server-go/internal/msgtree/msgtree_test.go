package msgtree

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

const schema = `
CREATE TABLE chat_threads (id TEXT PRIMARY KEY NOT NULL, title TEXT NOT NULL, metadata TEXT DEFAULT '{}', created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE chat_messages (id TEXT PRIMARY KEY NOT NULL, thread_id TEXT NOT NULL REFERENCES chat_threads(id) ON DELETE CASCADE, parent_id TEXT, slot_id TEXT,
 depth INTEGER NOT NULL DEFAULT 0, parent_tool_call_id TEXT, message TEXT NOT NULL, timestamp TEXT NOT NULL, metadata TEXT DEFAULT '{}',
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
`

const (
	t0   = "2026-01-01T00:00:00.000Z"
	tNow = "2026-02-02T02:02:02.002Z"
)

func setup(t *testing.T, threadMeta *string, rows ...string) *sql.DB {
	t.Helper()
	old := now
	now = func() string { return tNow }
	t.Cleanup(func() { now = old })
	db := routetest.DB(t, schema)
	var meta any
	if threadMeta != nil {
		meta = *threadMeta
	}
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('t', 'T', ?, ?, ?)`, meta, t0, t0); err != nil {
		t.Fatal(err)
	}
	for _, id := range rows {
		if _, err := db.Exec(`INSERT INTO chat_messages (id, thread_id, slot_id, message, timestamp, created_at, updated_at) VALUES (?, 't', ?, '{}', ?, ?, ?)`, id, id, t0, t0, t0); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func sp(s string) *string { return &s }

func threadState(t *testing.T, db *sql.DB) (meta, updated string) {
	t.Helper()
	var m sql.NullString
	if err := db.QueryRow(`SELECT metadata, updated_at FROM chat_threads WHERE id = 't'`).Scan(&m, &updated); err != nil {
		t.Fatal(err)
	}
	return m.String, updated
}

func rowState(t *testing.T, db *sql.DB, id string) string {
	t.Helper()
	var parent, ptc sql.NullString
	var slot, msg, ts, meta, ca, ua string
	var depth int
	if err := db.QueryRow(`SELECT parent_id, slot_id, depth, parent_tool_call_id, message, timestamp, metadata, created_at, updated_at FROM chat_messages WHERE id = ?`, id).
		Scan(&parent, &slot, &depth, &ptc, &msg, &ts, &meta, &ca, &ua); err != nil {
		t.Fatal(err)
	}
	return strings.Join([]string{parent.String, slot, jsonx.FormatNumber(float64(depth)), ptc.String, msg, ts, meta, ca, ua}, "|")
}

func req(id string, parent *string, depth float64) Request {
	return Request{ThreadID: "t", Row: Row{ID: id, Message: `{"id":"x","role":"user","parts":[{"type":"text","text":"hi"}]}`, Metadata: `{"source":"app"}`,
		ParentID: parent, SlotID: id, Depth: depth}, AppendToActivePath: true, Role: "user"}
}

func TestInsertAppend(t *testing.T) {
	db := setup(t, sp(`{"title":"x","activePath":["a"]}`), "a")
	if err := Insert(context.Background(), db, req("b", sp("a"), 1)); err != nil {
		t.Fatal(err)
	}
	meta, upd := threadState(t, db)
	if want := `{"title":"x","activePath":["a","b"]}`; meta != want {
		t.Errorf("metadata = %s, want %s", meta, want)
	}
	if upd != tNow {
		t.Errorf("updated_at = %s", upd)
	}
	if got, want := rowState(t, db, "b"), `a|b|1||{"id":"x","role":"user","parts":[{"type":"text","text":"hi"}]}|`+tNow+`|{"source":"app"}|`+tNow+`|`+tNow; got != want {
		t.Errorf("row = %s\nwant %s", got, want)
	}
}

func TestInsertChronology(t *testing.T) {
	// First participation: chronology appended before the path (Node's
	// order: the chronology merge precedes the append), activePath created.
	db := setup(t, sp(`{}`))
	r := req("u1", nil, 0)
	r.UserParticipation = true
	if err := Insert(context.Background(), db, r); err != nil {
		t.Fatal(err)
	}
	meta, _ := threadState(t, db)
	want := `{"chronology":{"firstUserMessageAt":"` + tNow + `","lastUserMessageAt":"` + tNow + `","coverage":"observed-since-update"},"activePath":["u1"]}`
	if meta != want {
		t.Errorf("metadata = %s\nwant %s", meta, want)
	}

	// Again: first and coverage kept, last moved; the key keeps its place.
	db = setup(t, sp(`{"activePath":["a"],"chronology":{"coverage":"active-path","firstUserMessageAt":"`+t0+`","lastUserMessageAt":"`+t0+`"},"z":1}`), "a")
	r = req("u2", sp("a"), 1)
	r.UserParticipation = true
	if err := Insert(context.Background(), db, r); err != nil {
		t.Fatal(err)
	}
	meta, _ = threadState(t, db)
	want = `{"activePath":["a","u2"],"chronology":{"firstUserMessageAt":"` + t0 + `","lastUserMessageAt":"` + tNow + `","coverage":"active-path"},"z":1}`
	if meta != want {
		t.Errorf("metadata = %s\nwant %s", meta, want)
	}

	// A null metadata column is {}.
	db = setup(t, nil)
	r = req("u3", nil, 0)
	r.UserParticipation = true
	if err := Insert(context.Background(), db, r); err != nil {
		t.Fatal(err)
	}
	if meta, _ = threadState(t, db); !strings.HasPrefix(meta, `{"chronology":`) || !strings.HasSuffix(meta, `"activePath":["u3"]}`) {
		t.Errorf("metadata = %s", meta)
	}
}

func TestInsertReplaceMidPath(t *testing.T) {
	// Edit of u1 in [u1 a1 u2 a2]: the tail is saved, the path is the
	// replacement alone; an existing savedTails keeps its other entries.
	db := setup(t, sp(`{"activePath":["u1","a1","u2","a2"],"savedTails":{"old":["q"]}}`), "u1", "a1", "u2", "a2")
	r := req("u1b", nil, 0)
	r.ReplaceAt = "u1"
	r.Row.SlotID = "u1"
	if err := Insert(context.Background(), db, r); err != nil {
		t.Fatal(err)
	}
	meta, _ := threadState(t, db)
	if want := `{"activePath":["u1b"],"savedTails":{"old":["q"],"u1":["a1","u2","a2"]}}`; meta != want {
		t.Errorf("metadata = %s\nwant %s", meta, want)
	}

	// Retry of the last reply: savedTails created after the path.
	db = setup(t, sp(`{"activePath":["u1","a1"],"x":true}`), "u1", "a1")
	r = req("a1b", sp("u1"), 1)
	r.ReplaceAt = "a1"
	r.Row.SlotID = "a1"
	r.Role = "assistant"
	if err := Insert(context.Background(), db, r); err != nil {
		t.Fatal(err)
	}
	meta, _ = threadState(t, db)
	if want := `{"activePath":["u1","a1b"],"x":true,"savedTails":{"a1":[]}}`; meta != want {
		t.Errorf("metadata = %s\nwant %s", meta, want)
	}
}

func TestInsertReplaceTargetOffPath(t *testing.T) {
	db := setup(t, sp(`{"activePath":["u1"]}`), "u1", "gone")
	r := req("n", sp("u1"), 1)
	r.ReplaceAt = "gone"
	if err := Insert(context.Background(), db, r); err != nil {
		t.Fatal(err)
	}
	if meta, _ := threadState(t, db); meta != `{"activePath":["u1","n"]}` {
		t.Errorf("metadata = %s", meta)
	}
}

func TestInsertFiltersPathWithoutRows(t *testing.T) {
	// updateThread drops activePath ids with no row (here a stale "ghost").
	db := setup(t, sp(`{"activePath":["u1","ghost"]}`), "u1")
	if err := Insert(context.Background(), db, req("n", sp("ghost"), 2)); err != nil {
		t.Fatal(err)
	}
	if meta, _ := threadState(t, db); meta != `{"activePath":["u1","n"]}` {
		t.Errorf("metadata = %s", meta)
	}
}

func TestInsertNoAppend(t *testing.T) {
	db := setup(t, sp(`{"activePath":["u1"]}`), "u1")
	r := req("side", sp("u1"), 1)
	r.AppendToActivePath = false
	if err := Insert(context.Background(), db, r); err != nil {
		t.Fatal(err)
	}
	if meta, upd := threadState(t, db); meta != `{"activePath":["u1"]}` || upd != tNow {
		t.Errorf("metadata = %s, updated_at %s", meta, upd)
	}
}

func TestInsertDefers(t *testing.T) {
	cases := []struct {
		name string
		meta *string
		rows []string
		edit func(*Request)
	}{
		{"missing thread", sp(`{}`), nil, func(r *Request) { r.ThreadID = "nope" }},
		{"row exists", sp(`{"activePath":["u1"]}`), []string{"u1"}, func(r *Request) { r.Row.ID = "u1" }},
		{"metadata not json", sp(`{bad`), nil, nil},
		{"metadata array", sp(`[1]`), nil, nil},
		{"metadata string", sp(`"s"`), nil, nil},
		{"lone surrogate", sp(`{"t":"\ud800"}`), nil, nil},
		{"savedTails array", sp(`{"activePath":["u1"],"savedTails":[1]}`), []string{"u1"}, func(r *Request) { r.ReplaceAt = "u1" }},
		{"empty slot", sp(`{}`), nil, func(r *Request) { r.Row.SlotID = "" }},
		{"fractional depth", sp(`{}`), nil, func(r *Request) { r.Row.Depth = 1.5 }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := setup(t, c.meta, c.rows...)
			before, beforeUpd := threadState(t, db)
			r := req("new", nil, 0)
			r.UserParticipation = true
			if c.edit != nil {
				c.edit(&r)
			}
			if err := Insert(context.Background(), db, r); !errors.Is(err, ErrDefer) {
				t.Fatalf("err = %v, want ErrDefer", err)
			}
			after, afterUpd := threadState(t, db)
			if after != before || afterUpd != beforeUpd {
				t.Errorf("thread changed: %s %s → %s %s", before, beforeUpd, after, afterUpd)
			}
			var n int
			db.QueryRow(`SELECT COUNT(*) FROM chat_messages WHERE id = 'new'`).Scan(&n)
			if n != 0 {
				t.Error("row written")
			}
		})
	}
}

// A failure after the truncation rolls everything back (rule 9: no
// stranded midpoint).
func TestInsertRollsBackWhole(t *testing.T) {
	db := setup(t, sp(`{"activePath":["u1","a1"]}`), "u1", "a1")
	if _, err := db.Exec(`CREATE TRIGGER boom BEFORE INSERT ON chat_messages WHEN NEW.id = 'a1b' BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	r := req("a1b", sp("u1"), 1)
	r.ReplaceAt = "a1"
	if err := Insert(context.Background(), db, r); !errors.Is(err, ErrDefer) {
		t.Fatalf("err = %v", err)
	}
	if meta, upd := threadState(t, db); meta != `{"activePath":["u1","a1"]}` || upd != t0 {
		t.Errorf("metadata = %s, updated_at %s", meta, upd)
	}
}

// A reader on another connection, polling while replacements commit, sees
// the old path or the new one, never the truncated prefix (rule 9).
func TestInsertReplaceAtomicForReaders(t *testing.T) {
	db := setup(t, sp(`{"activePath":["u1","a0"]}`), "u1", "a0")
	var stop atomic.Bool
	var bad atomic.Value
	var wg sync.WaitGroup
	reader := func() {
		defer wg.Done()
		for !stop.Load() {
			var m string
			if err := db.QueryRow(`SELECT metadata FROM chat_threads WHERE id = 't'`).Scan(&m); err != nil {
				continue
			}
			v, err := jsonx.Parse([]byte(m))
			if err != nil {
				bad.Store("unparsable " + m)
				return
			}
			path, _ := v.(*jsonx.Object).Val("activePath").([]any)
			if len(path) != 2 || path[0] != "u1" {
				bad.Store("midpoint " + m)
				return
			}
			// The row on the path exists in the same snapshot.
			var n int
			if err := db.QueryRow(`SELECT COUNT(*) FROM chat_messages WHERE id = ?`, path[1]).Scan(&n); err == nil && n != 1 {
				// A later read may see a later commit; only a missing row
				// whose path is still current is a midpoint.
				var m2 string
				if db.QueryRow(`SELECT metadata FROM chat_threads WHERE id = 't'`).Scan(&m2) == nil && m2 == m {
					bad.Store("path ahead of its row " + m)
					return
				}
			}
		}
	}
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go reader()
	}
	TxHook = func() {}
	defer func() { TxHook = nil }()
	prev := "a0"
	for i := 0; i < 60; i++ {
		id := "a" + jsonx.FormatNumber(float64(i+1))
		r := req(id, sp("u1"), 1)
		r.ReplaceAt = prev
		r.Row.SlotID = "a0"
		r.Role = "assistant"
		if err := Insert(context.Background(), db, r); err != nil {
			t.Fatal(err)
		}
		prev = id
	}
	stop.Store(true)
	wg.Wait()
	if b := bad.Load(); b != nil {
		t.Fatal(b)
	}
	meta, _ := threadState(t, db)
	if !strings.HasPrefix(meta, `{"activePath":["u1","a60"],"savedTails":{"a0":[]`) {
		t.Errorf("metadata = %s", meta)
	}
}

// B27: parentFromPath reads the parent and depth inside the transaction.
func TestInsertParentFromPath(t *testing.T) {
	db := setup(t, sp(`{"title":"x","activePath":["a","b"]}`), "a", "b")
	r := req("c", sp("stale"), 7)
	r.ParentFromPath = true
	if err := Insert(context.Background(), db, r); err != nil {
		t.Fatal(err)
	}
	if got, want := rowState(t, db, "c"), `b|c|2||{"id":"x","role":"user","parts":[{"type":"text","text":"hi"}]}|`+tNow+`|{"source":"app"}|`+tNow+`|`+tNow; got != want {
		t.Errorf("row = %s\nwant %s", got, want)
	}
	if meta, _ := threadState(t, db); meta != `{"title":"x","activePath":["a","b","c"]}` {
		t.Errorf("metadata = %s", meta)
	}
}

func TestInsertParentFromEmptyPath(t *testing.T) {
	db := setup(t, sp(`{"title":"x"}`))
	r := req("c", sp("stale"), 3)
	r.ParentFromPath = true
	if err := Insert(context.Background(), db, r); err != nil {
		t.Fatal(err)
	}
	if got := rowState(t, db, "c"); !strings.HasPrefix(got, `|c|0||`) {
		t.Errorf("row = %s", got)
	}
}

func TestInsertParentFromPathDefers(t *testing.T) {
	for name, tc := range map[string]struct {
		meta string
		mod  func(*Request)
	}{
		"non-string end": {`{"activePath":["a",3]}`, nil},
		"no append":      {`{"activePath":["a"]}`, func(r *Request) { r.AppendToActivePath = false }},
		"replaceAt":      {`{"activePath":["a"]}`, func(r *Request) { r.ReplaceAt = "a" }},
	} {
		t.Run(name, func(t *testing.T) {
			db := setup(t, sp(tc.meta), "a")
			r := req("c", nil, 0)
			r.ParentFromPath = true
			if tc.mod != nil {
				tc.mod(&r)
			}
			if err := Insert(context.Background(), db, r); !errors.Is(err, ErrDefer) {
				t.Fatalf("err = %v, want ErrDefer", err)
			}
			var n int
			db.QueryRow(`SELECT COUNT(*) FROM chat_messages WHERE id = 'c'`).Scan(&n)
			if n != 0 {
				t.Fatal("row written")
			}
		})
	}
}

// Concurrent parentFromPath inserts (steers, a fork, a Go turn's row) form
// one chain: each row's parent is the id before it on the path.
func TestInsertParentFromPathConcurrent(t *testing.T) {
	db := setup(t, sp(`{"activePath":["a"]}`), "a")
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := req("s"+jsonx.FormatNumber(float64(i)), sp("a"), 1)
			r.ParentFromPath = true
			for {
				err := Insert(context.Background(), db, r)
				if err != nil && strings.Contains(err.Error(), "locked") {
					continue
				}
				errs <- err
				return
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	meta, _ := threadState(t, db)
	v, _ := jsonx.Parse([]byte(meta))
	path, _ := v.(*jsonx.Object).Val("activePath").([]any)
	if len(path) != 21 {
		t.Fatalf("path = %v", path)
	}
	for i := 1; i < len(path); i++ {
		var parent sql.NullString
		var depth int
		if err := db.QueryRow(`SELECT parent_id, depth FROM chat_messages WHERE id = ?`, path[i]).Scan(&parent, &depth); err != nil {
			t.Fatal(err)
		}
		if parent.String != path[i-1] || depth != i {
			t.Errorf("%v: parent %s depth %d, want %v %d", path[i], parent.String, depth, path[i-1], i)
		}
	}
}

func TestInsertOffBranchParentSkipsActivePath(t *testing.T) {
	// User sent u1, started generating a1 (parentId=u1), then edited u1 into u1b.
	db := setup(t, sp(`{"activePath":["u1"]}`), "u1")
	edit := req("u1b", nil, 0)
	edit.ReplaceAt = "u1"
	edit.Row.SlotID = "u1"
	if err := Insert(context.Background(), db, edit); err != nil {
		t.Fatal(err)
	}

	// Old in-flight assistant reply finishes and persists with parentId=u1,
	// appendToActivePath=true. It must stay on the u1 branch, not enter [u1b].
	stale := req("a1-old", sp("u1"), 1)
	stale.Role = "assistant"
	if err := Insert(context.Background(), db, stale); err != nil {
		t.Fatal(err)
	}
	meta, _ := threadState(t, db)
	if want := `{"activePath":["u1b"],"savedTails":{"u1":[]}}`; meta != want {
		t.Fatalf("metadata = %s\nwant %s", meta, want)
	}
	if got := rowState(t, db, "a1-old"); !strings.HasPrefix(got, "u1|a1-old|1|") {
		t.Fatalf("stale row not preserved on old branch: %s", got)
	}

	// New assistant reply for u1b appends normally because u1b is on activePath.
	fresh := req("a1-new", sp("u1b"), 1)
	fresh.Role = "assistant"
	if err := Insert(context.Background(), db, fresh); err != nil {
		t.Fatal(err)
	}
	meta, _ = threadState(t, db)
	if want := `{"activePath":["u1b","a1-new"],"savedTails":{"u1":[]}}`; meta != want {
		t.Fatalf("metadata = %s\nwant %s", meta, want)
	}

	// Mid-thread edit: u2 edited to u2b while a2-old (parentId=u2) was in flight.
	db2 := setup(t, sp(`{"activePath":["u1","a1","u2"]}`), "u1", "a1", "u2")
	edit2 := req("u2b", sp("a1"), 2)
	edit2.ReplaceAt = "u2"
	edit2.Row.SlotID = "u2"
	if err := Insert(context.Background(), db2, edit2); err != nil {
		t.Fatal(err)
	}
	stale2 := req("a2-old", sp("u2"), 3)
	stale2.Role = "assistant"
	if err := Insert(context.Background(), db2, stale2); err != nil {
		t.Fatal(err)
	}
	meta2, _ := threadState(t, db2)
	if want := `{"activePath":["u1","a1","u2b"],"savedTails":{"u2":[]}}`; meta2 != want {
		t.Fatalf("mid-thread metadata = %s\nwant %s", meta2, want)
	}

	// A message whose parent is still on activePath (even with a notice after it)
	// or with nil parent still appends.
	db3 := setup(t, sp(`{"activePath":["u1","notice"]}`), "u1", "notice")
	okReply := req("a1", sp("u1"), 1)
	okReply.Role = "assistant"
	if err := Insert(context.Background(), db3, okReply); err != nil {
		t.Fatal(err)
	}
	if err := Insert(context.Background(), db3, req("sys", nil, 0)); err != nil {
		t.Fatal(err)
	}
	meta3, _ := threadState(t, db3)
	if want := `{"activePath":["u1","notice","a1","sys"]}`; meta3 != want {
		t.Fatalf("in-branch metadata = %s\nwant %s", meta3, want)
	}
}
