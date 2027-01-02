package herdrtranscript

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The sessions were recorded from Dim 0.1.0-alpha.46 with a made-up model:
// edits, failures, a question, approvals, thoughts and a stopped turn.
type dimFixture struct {
	ID      string  `json:"id"`
	Updated int64   `json:"updated"`
	Preview string  `json:"preview"`
	Cwd     string  `json:"cwd"`
	Title   string  `json:"title"`
	Head    int64   `json:"head"`
	Events  [][]any `json:"events"`
}

func dimFixtures(t *testing.T) []dimFixture {
	t.Helper()
	f, err := os.Open("testdata/dim-sessions.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []dimFixture
	for dec := json.NewDecoder(f); dec.More(); {
		var s dimFixture
		if err := dec.Decode(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

type dimTestDB struct {
	*testing.T
	path string
	db   *sql.DB
}

func newDimDB(t *testing.T) dimTestDB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rust", "dimcode.sqlite")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", "file:"+path+"?_journal_mode=WAL")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	d := dimTestDB{t, path, db}
	for _, q := range []string{
		"CREATE TABLE agent_sessions (session_id TEXT NOT NULL PRIMARY KEY, config TEXT NOT NULL, created_at_ms INTEGER NOT NULL, leader_session_id TEXT, origin TEXT NOT NULL DEFAULT 'unknown', archived_at_ms INTEGER)",
		"CREATE TABLE session_catalog (session_id TEXT NOT NULL PRIMARY KEY, updated_at_ms INTEGER NOT NULL, preview TEXT, cwd TEXT NOT NULL)",
		"CREATE TABLE session_metadata (session_id TEXT NOT NULL PRIMARY KEY, revision INTEGER NOT NULL, title TEXT, title_source TEXT)",
		"CREATE TABLE timeline_branches (session_id TEXT NOT NULL, branch_id TEXT NOT NULL, info TEXT NOT NULL, sequence INTEGER NOT NULL, PRIMARY KEY (session_id, branch_id))",
		"CREATE TABLE timeline_events (session_id TEXT NOT NULL, branch_id TEXT NOT NULL, sequence INTEGER NOT NULL, last_sequence INTEGER NOT NULL, batch_end INTEGER NOT NULL, kind TEXT NOT NULL, body TEXT NOT NULL, PRIMARY KEY (session_id, branch_id, sequence))",
	} {
		d.exec(q)
	}
	return d
}

func (d dimTestDB) exec(q string, a ...any) {
	d.Helper()
	if _, err := d.db.Exec(q, a...); err != nil {
		d.Fatal(q, err)
	}
}

func (d dimTestDB) session(s dimFixture) {
	d.Helper()
	d.exec("INSERT INTO agent_sessions (session_id, config, created_at_ms, origin) VALUES (?, '{}', ?, 'client')", s.ID, s.Updated)
	d.exec("INSERT INTO session_catalog VALUES (?, ?, ?, ?)", s.ID, s.Updated, s.Preview, s.Cwd)
	d.exec("INSERT INTO session_metadata VALUES (?, 1, NULLIF(?, ''), 'auto')", s.ID, s.Title)
	d.exec("INSERT INTO timeline_branches VALUES (?, 'main', '{}', ?)", s.ID, s.Head)
}

func (d dimTestDB) event(id string, e []any) {
	d.Helper()
	body := "{}"
	if e[3] != nil {
		b, err := json.Marshal(e[3])
		if err != nil {
			d.Fatal(err)
		}
		body = string(b)
	}
	last := int64(e[1].(float64))
	d.exec("INSERT OR REPLACE INTO timeline_events VALUES (?, 'main', ?, ?, ?, ?, ?)", id, int64(e[0].(float64)), last, last, e[2], body)
}

func dimRead1(t *testing.T, file string) []byte {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDimHistoryCopy(t *testing.T) {
	d := newDimDB(t)
	var got bytes.Buffer
	for _, s := range dimFixtures(t) {
		d.session(s)
		for _, e := range s.Events {
			d.event(s.ID, e)
		}
		file, ok := DimHistoryCopy(s.ID, d.path, filepath.Join(t.TempDir(), "whole"))
		if !ok {
			t.Fatal("no copy of", s.Title)
		}
		whole := dimRead1(t, file)
		items, _, err := (&Transcript{Path: file}).ReadFrom(0, map[string]*Item{})
		if err != nil {
			t.Fatal(err)
		}
		got.WriteString("# " + s.Title + "\n" + cbKinds(items))

		// Read while it goes on, the copy has the same lines.
		d.exec("DELETE FROM timeline_events WHERE session_id = ?", s.ID)
		dir := filepath.Join(t.TempDir(), "live")
		for _, e := range s.Events {
			d.event(s.ID, e)
			if file, ok = DimHistoryCopy(s.ID, d.path, dir); !ok {
				t.Fatal("no copy of", s.Title)
			}
		}
		if live := dimRead1(t, file); !bytes.Equal(live, whole) {
			t.Errorf("%s: read as it went on:\n%s\nread at once:\n%s", s.Title, live, whole)
		}
	}
	golden := "testdata/dim-sessions.golden.txt"
	if os.Getenv("DIM_UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(golden, got.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if want := bytes.ReplaceAll(dimRead1(t, golden), []byte("\r\n"), []byte("\n")); !bytes.Equal(got.Bytes(), want) {
		t.Errorf("got:\n%s\nwant:\n%s", got.Bytes(), want)
	}
}

func dimEvent(seq, last int, kind, id, data string) []any {
	var v any
	rec := `{"event":{"id":"` + id + `","sequence":1,"create_at":1798766037044,"data":` + data + `}}`
	body := `{"encoding":"event","record":` + rec + `}`
	if kind == "step/text" || kind == "step/thinking" {
		body = `{"encoding":"output","records":[` + rec + `]}`
	}
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		panic(err)
	}
	return []any{float64(seq), float64(last), kind, v}
}

// An answer's row grows while it streams: it is in the copy once, whole,
// when something follows it.
func TestDimHistoryStreamedWords(t *testing.T) {
	const id = "11111111-2222-3333-4444-555555555555"
	d := newDimDB(t)
	d.session(dimFixture{ID: id, Updated: 1, Preview: "hi", Cwd: "/w", Head: 1})
	dir := t.TempDir()
	lines := func() []string {
		t.Helper()
		file, ok := DimHistoryCopy(id, d.path, dir)
		if !ok {
			t.Fatal("no copy")
		}
		return strings.Split(strings.TrimSpace(string(dimRead1(t, file))), "\n")
	}
	d.event(id, dimEvent(1, 1, "input/message", "in", `{"user":{"content":[{"type":"text","text":"hi"}]}}`))
	d.event(id, dimEvent(2, 2, "input/applied", "ap", `{"input_id":"in"}`))
	d.event(id, dimEvent(3, 3, "step/text", "w1", `{"delta":"Hel"}`))
	if l := lines(); len(l) != 1 || !strings.Contains(l[0], `"hi"`) {
		t.Fatal(l)
	}
	d.event(id, dimEvent(3, 5, "step/text", "w1", `{"delta":"Hello the"}`))
	// A note between two rows of the same words doesn't cut them.
	d.event(id, []any{6.0, 6.0, "context/prepare", nil})
	d.event(id, dimEvent(7, 8, "step/text", "w2", `{"delta":"re"}`))
	if l := lines(); len(l) != 1 {
		t.Fatal(l)
	}
	d.event(id, dimEvent(9, 9, "turn/end", "end", `{"status":"failed","error":"no key"}`))
	l := lines()
	if len(l) != 3 || !strings.Contains(l[1], `"Hello there"`) || !strings.Contains(l[2], "no key") {
		t.Fatal(strings.Join(l, "\n"))
	}
	if l := lines(); len(l) != 3 {
		t.Fatal(l)
	}
}

func TestDimTitleMatches(t *testing.T) {
	for _, c := range []struct {
		pane, title string
		want        bool
	}{
		{"DIM | please work on it", "please work on it", true},
		{"◐ DIM | please work on it", "please  work\non it", true},
		{"● DIM | please work on it", "please work", false},
		{"DIM | please look at the…", "please look at the files in this folder", true},
		{"DIM | please look at the…", "please look at the…", false},
		{"DIM | 请把这个文件夹里的每一个文件都看一…", "请把这个文件夹里的每一个文件都看一遍，再告诉我", true},
		{"DIM", "", false},
		{"DIM", "please work on it", false},
		{"OC | please work on it", "please work on it", false},
	} {
		if got := DimTitleMatches(c.pane, c.title); got != c.want {
			t.Errorf("%q, %q: %v", c.pane, c.title, got)
		}
	}
}

// The sessions a terminal may hold: not a team member's, not an archived
// one, not one Dim runs by itself.
func TestDimSessionsFor(t *testing.T) {
	d := newDimDB(t)
	ids := map[string]string{}
	add := func(name string, at int64, cwd string) string {
		id := "00000000-0000-0000-0000-" + strings.Repeat("0", 11) + string(rune('a'+len(ids)))
		ids[id] = name
		d.session(dimFixture{ID: id, Updated: at, Preview: name, Cwd: cwd})
		return id
	}
	names := func(l []OpencodeSessionCandidate) string {
		var s []string
		for _, c := range l {
			s = append(s, ids[c.ID])
		}
		return strings.Join(s, " ")
	}
	lead := add("old", 10, "/w")
	add("new", 30, "/w")
	add("there", 20, "/x")
	member := add("member", 40, "/w")
	d.exec("UPDATE agent_sessions SET leader_session_id = ? WHERE session_id = ?", lead, member)
	d.exec("UPDATE agent_sessions SET archived_at_ms = 1 WHERE session_id = ?", add("archived", 50, "/w"))
	d.exec("UPDATE agent_sessions SET origin = 'automation' WHERE session_id = ?", add("job", 60, "/w"))
	if got := names(DimSessionsFor("/w", 0, d.path)); got != "new old" {
		t.Error(got)
	}
	if got := names(DimSessionsFor("/w", 15, d.path)); got != "new" {
		t.Error(got)
	}
	if got := names(DimSessionsNamed("DIM | there", d.path)); got != "there" {
		t.Error(got)
	}
	d.exec("UPDATE session_metadata SET title = 'A better name' WHERE session_id = ?", lead)
	if got := names(DimSessionsNamed("DIM | A better name", d.path)); got != "old" {
		t.Error(got)
	}
}

// A long paste comes as the name of the file Dim keeps it in: the chat shows
// what was pasted, and reads no file but Dim's own.
func TestDimPastedText(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "rust", "dimcode.sqlite")
	own := filepath.Join(db+".session-files", "1", "paste.txt")
	other := filepath.Join(dir, "paste.txt")
	for name, text := range map[string]string{own: "one\ntwo\nthree\nfour", other: "secret"} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	note := func(name string) string { return "[Pasted text: " + name + " (4 lines)]" }
	for in, want := range map[string]string{
		"hi":                               "hi",
		"Read this: " + note(own) + " now": "Read this: one\ntwo\nthree\nfour now",
		note(other):                        note(other),
		note(filepath.Join(filepath.Dir(own), "..", "..", "..", "paste.txt")): note(filepath.Join(filepath.Dir(own), "..", "..", "..", "paste.txt")),
		note(filepath.Join(db+".session-files", "2", "paste.txt")):            note(filepath.Join(db+".session-files", "2", "paste.txt")),
	} {
		if got := dimPasted(in, db); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
	link := filepath.Join(db+".session-files", "3")
	if err := os.Mkdir(link, 0o755); err != nil {
		t.Fatal(err)
	}
	if os.Symlink(other, filepath.Join(link, "paste.txt")) == nil {
		if in := note(filepath.Join(link, "paste.txt")); dimPasted(in, db) != in {
			t.Error("read through a link")
		}
	}
}
