package herdrtranscript

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type zcodeTestDB struct {
	*testing.T
	path string
	db   *sql.DB
}

func newZCodeTestDB(t *testing.T) zcodeTestDB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	t.Cleanup(func() {
		// The stamp's watcher connections hold the database open.
		ocMu.Lock()
		defer ocMu.Unlock()
		if c, ok := ocWatchers.get(path); ok {
			c.close()
			ocWatchers.del(path)
		}
	})
	d := zcodeTestDB{t, path, db}
	for _, q := range []string{
		`CREATE TABLE session (id TEXT PRIMARY KEY, parent_id TEXT, directory TEXT NOT NULL, title TEXT NOT NULL, time_created INTEGER, time_updated INTEGER, time_archived INTEGER)`,
		`CREATE TABLE message (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, time_created INTEGER, time_updated INTEGER, data TEXT NOT NULL, sequence INTEGER)`,
		`CREATE TABLE part (id TEXT PRIMARY KEY, message_id TEXT NOT NULL, session_id TEXT NOT NULL, time_created INTEGER, time_updated INTEGER, data TEXT NOT NULL, sequence INTEGER)`,
	} {
		d.exec(q)
	}
	return d
}

func (d zcodeTestDB) exec(q string, a ...any) {
	d.Helper()
	if _, err := d.db.Exec(q, a...); err != nil {
		d.Fatal(q, err)
	}
}

func (d zcodeTestDB) session(id, parent, dir, title string, updated int64, archived any) {
	var p any = parent
	if parent == "" {
		p = nil
	}
	d.exec(`INSERT INTO session (id,parent_id,directory,title,time_created,time_updated,time_archived) VALUES (?,?,?,?,?,?,?)`, id, p, dir, title, updated, updated, archived)
}

func (d zcodeTestDB) message(id, session string, at int64, obj map[string]any) {
	b, _ := json.Marshal(obj)
	d.exec(`INSERT INTO message (id,session_id,time_created,time_updated,data) VALUES (?,?,?,?,?)`, id, session, at, at, string(b))
}

func (d zcodeTestDB) part(id, msg, session string, seq int64, obj map[string]any) {
	b, _ := json.Marshal(obj)
	d.exec(`INSERT INTO part (id,message_id,session_id,time_created,time_updated,data,sequence) VALUES (?,?,?,?,?,?,?)`, id, msg, session, 1000+seq, 1000+seq, string(b), seq)
}

func TestZCodeHistoryCopy(t *testing.T) {
	d := newZCodeTestDB(t)
	const id = "sess_11111111-2222-3333-4444-555555555555"
	d.session(id, "", "/work/app", "Fix the bug", 5000, nil)
	d.message("msg_1", id, 1000, map[string]any{"role": "user", "time": map[string]any{"created": 1000}})
	d.part("part_1", "msg_1", id, 1, map[string]any{"type": "text", "text": "hello"})
	d.message("msg_2", id, 2000, map[string]any{"role": "assistant", "time": map[string]any{"created": 2000, "completed": 3000}, "modelId": "glm-5", "providerId": "zai", "reasoningLevel": "high"})
	d.part("part_r", "msg_2", id, 1, map[string]any{"type": "reasoning", "text": "think", "blockIndex": 0})
	d.part("part_t", "msg_2", id, 2, map[string]any{"type": "text", "text": "hello back", "blockIndex": 1})
	d.part("part_call", "msg_2", id, 3, map[string]any{"type": "tool", "callID": "call_1", "tool": "bash", "blockIndex": 2, "state": map[string]any{"status": "completed", "input": map[string]any{"command": "echo hi"}, "output": "hi\n", "time": map[string]any{"start": 2200, "end": 2500}}})
	dir := t.TempDir()
	file, ok := ZCodeHistoryCopy(id, d.path, dir)
	if !ok {
		t.Fatal("no copy")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 5 {
		t.Fatalf("got %d lines:\n%s", len(lines), data)
	}
	joined := string(data)
	for _, want := range []string{`"content":"hello"`, `"type":"thinking"`, `"thinking":"think"`, `"text":"hello back"`, `"name":"Bash"`, `"command":"echo hi"`, `"tool_result"`, `"content":"hi\n"`} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %s in\n%s", want, joined)
		}
	}
	// Model and effort travel with the assistant lines for the settings reader.
	if !strings.Contains(joined, `"model":"glm-5"`) || !strings.Contains(joined, `"effort":"high"`) {
		t.Errorf("model missing: %s", joined)
	}

	// A synthetic reminder is not part of the conversation.
	d.message("msg_rem", id, 4000, map[string]any{"role": "user", "time": map[string]any{"created": 4000}, "synthetic": true, "source": "todo_reminder"})
	d.part("part_rem", "msg_rem", id, 1, map[string]any{"type": "text", "text": "hidden reminder"})
	file, ok = ZCodeHistoryCopy(id, d.path, dir)
	if !ok {
		t.Fatal("no copy")
	}
	data, _ = os.ReadFile(file)
	if strings.Contains(string(data), "hidden reminder") {
		t.Errorf("synthetic reminder shown: %s", data)
	}
	if got := len(strings.Split(strings.TrimSpace(string(data)), "\n")); got != 5 {
		t.Errorf("visible lines = %d, want 5", got)
	}

	// A streaming answer is written once its block is final.
	d.message("msg_3", id, 5000, map[string]any{"role": "assistant", "time": map[string]any{"created": 5000}, "modelId": "glm-5"})
	d.part("part_3", "msg_3", id, 1, map[string]any{"type": "text", "text": "part"})
	file, ok = ZCodeHistoryCopy(id, d.path, dir)
	if !ok {
		t.Fatal("no copy")
	}
	data, _ = os.ReadFile(file)
	if strings.Contains(string(data), `"text":"part"`) {
		t.Errorf("unfinished answer written: %s", data)
	}
	d.exec(`UPDATE part SET data = ? WHERE id = 'part_3'`, `{"type":"text","text":"part two"}`)
	d.exec(`UPDATE message SET data = ? WHERE id = 'msg_3'`, `{"role":"assistant","time":{"created":5000,"completed":6000},"modelId":"glm-5"}`)
	file, ok = ZCodeHistoryCopy(id, d.path, dir)
	if !ok {
		t.Fatal("no copy")
	}
	data, _ = os.ReadFile(file)
	if !strings.Contains(string(data), `"text":"part two"`) {
		t.Errorf("finished answer missing: %s", data)
	}

	if _, ok := ZCodeHistoryCopy("bad", d.path, dir); ok {
		t.Error("bad id accepted")
	}
}

func TestZCodeSessionsFor(t *testing.T) {
	d := newZCodeTestDB(t)
	cwd := t.TempDir()
	d.session("sess_old", "", cwd, "Old", 100, nil)
	d.session("sess_new", "", cwd, "New", 200, nil)
	d.session("sess_child", "sess_new", cwd, "Child", 300, nil)
	d.session("sess_archived", "", cwd, "Archived", 400, 400)
	d.session("sess_other", "", filepath.Join(cwd, "other"), "Other", 500, nil)
	got := ZCodeSessionsFor(cwd, 0, d.path)
	if len(got) != 2 || got[0].ID != "sess_new" || got[1].ID != "sess_old" {
		t.Fatalf("sessions = %+v", got)
	}
	if got := ZCodeSessionsFor(cwd, 150, d.path); len(got) != 1 || got[0].ID != "sess_new" {
		t.Fatalf("since 150 = %+v", got)
	}
}
