package herdr

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// A Claude Code chat's time is its last message's (GitHub: alma-releases#975).
// Claude Code sets its session file's mtime to now every hour while it sits
// open, and writes records of its own on a resume: neither moves the chat in
// the lists the snapshot's last_active sorts. A message does, and the other
// agents' chats go by their file's last write as before.
func TestLastActiveIsTheLastMessage(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	clock := base
	iso := func(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000Z") }
	file := func(id string) string { return filepath.Join(dir, id+".jsonl") }
	add := func(id string, lines ...string) {
		t.Helper()
		f, err := os.OpenFile(file(id), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
			t.Fatal(err)
		}
	}
	touch := func(id string) {
		t.Helper()
		if err := os.Chtimes(file(id), clock, clock); err != nil {
			t.Fatal(err)
		}
	}
	said := func(role string, at time.Time) string {
		return `{"type":"` + role + `","timestamp":"` + iso(at) + `","message":{"role":"` + role + `","content":[{"type":"text","text":"words"}]}}`
	}

	var panes []any
	for _, p := range []struct{ id, agent string }{{"a", "claude"}, {"b", "claude"}, {"c", "claude"}, {"x", "codex"}, {"e", "claude"}} {
		panes = append(panes, obj("pane_id", p.id, "tab_id", "t"+p.id, "workspace_id", "w", "agent", p.agent, "agent_status", "idle",
			"agent_session", obj("agent", p.agent, "kind", "id", "value", "s-"+p.id)))
	}
	raw := obj("panes", panes, "tabs", []any{}, "workspaces", []any{})
	start := func() func() *jsonx.Object {
		state := &HubState{}
		src := NewPaneSources(PaneSourcesOptions{
			Home: dir, Getenv: func(string) string { return "" }, GOOS: "linux",
			Sleep:          NewHerdrSleep(filepath.Join(dir, "sleeping.json"), nil),
			Snapshot:       state.Snapshot,
			TranscriptPath: func(id string) (string, bool) { return file(id), true },
			LastUsed:       func(string) float64 { return 0 },
			Now:            func() float64 { return float64(clock.UnixMilli()) },
			Spawn:          func(func()) {},
			After:          func(float64, func()) func() { return func() {} },
		})
		state.PaneExtras = src.Extras
		state.Apply(raw, float64(clock.UnixMilli())) // the first knows no sessions yet
		return func() *jsonx.Object {
			snap, _, _ := state.Apply(raw, float64(clock.UnixMilli()))
			return snap
		}
	}
	apply := start()
	check := func(what, order string, want map[string]time.Time) {
		t.Helper()
		type row struct {
			id string
			at int64
		}
		var rows []row
		for _, v := range asAnyList(apply().Val("panes")) {
			p := objOf(v)
			at, _ := p.Val("last_active").(float64)
			rows = append(rows, row{p.Val("pane_id").(string), int64(at)})
		}
		for _, r := range rows {
			if w, ok := want[r.id]; ok && r.at != w.Truncate(time.Minute).UnixMilli() {
				t.Errorf("%s: %s at %v, want %v", what, r.id, time.UnixMilli(r.at).UTC(), w)
			}
		}
		// As the desktop and the phones sort: newest first, ties as they came.
		slices.SortStableFunc(rows, func(a, b row) int { return int(b.at - a.at) })
		var got []string
		for _, r := range rows {
			got = append(got, r.id)
		}
		if s := strings.Join(got, ""); s != order {
			t.Errorf("%s: order %s, want %s", what, s, order)
		}
	}

	ta, tb, tc, tx, te := base.Add(-72*time.Hour), base.Add(-48*time.Hour), base.Add(-24*time.Hour), base.Add(-36*time.Hour), base.Add(-96*time.Hour)
	add("a", said("user", ta.Add(-time.Minute)), said("assistant", ta))
	add("b", said("user", tb.Add(-time.Minute)), said("assistant", tb))
	add("c", said("user", tc)) // a question not answered yet
	add("x", `{"type":"event_msg"}`)
	add("e", `{"type":"queue-operation","timestamp":"`+iso(te)+`"}`)
	for id, at := range map[string]time.Time{"a": ta, "b": tb, "c": tc, "x": tx, "e": te} {
		if err := os.Chtimes(file(id), at, at); err != nil {
			t.Fatal(err)
		}
	}
	times := map[string]time.Time{"a": ta, "b": tb, "c": tc, "x": tx, "e": te}
	check("at first", "cxbae", times)

	clock = clock.Add(time.Hour)
	touch("a")
	touch("e")
	check("the hourly touch", "cxbae", times)

	clock = clock.Add(time.Hour)
	for _, id := range []string{"a", "b"} {
		add(id, `{"type":"system","subtype":"away_summary","content":"Where things stand","timestamp":"`+iso(clock)+`"}`,
			`{"type":"cost-state"}`, `{"type":"api-request-route"}`,
			`{"type":"assistant","timestamp":"`+iso(clock)+`","message":{"role":"assistant","model":"<synthetic>","content":[{"type":"text","text":"No response requested."}]}}`)
		touch(id)
	}
	check("records added by a resume", "cxbae", times)

	apply = start()
	check("Alma started again", "cxbae", times)

	clock = clock.Add(time.Hour)
	add("a", said("user", clock))
	touch("a")
	times["a"] = clock
	check("a message", "acxbe", times)
	clock = clock.Add(2 * time.Minute)
	add("b", said("assistant", clock))
	touch("b")
	times["b"] = clock
	check("a reply", "bacxe", times)

	clock = clock.Add(time.Hour)
	touch("x")
	times["x"] = clock
	check("codex goes by its file", "xbace", times)

	// Unreadable for a moment, or cut short by a rewind.
	clock = clock.Add(time.Hour)
	if err := os.WriteFile(file("b"), []byte(said("user", tb)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	times["b"] = tb
	check("rewound", "xacbe", times)
	clock = clock.Add(time.Hour)
	if err := os.WriteFile(file("a"), []byte("not json\n{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	touch("a")
	times["a"] = clock
	check("nothing readable: the file's last write", "axcbe", times)
}

// POST /api/herdr/chat/last: the desktop takes the later of this and the
// snapshot's last_active, so a recap written while the chat sat idle must
// not date it either.
func TestChatLastTimeIsTheLastMessage(t *testing.T) {
	reg, file, _, _ := b83Setup(t)
	last := func() (id, at string) {
		t.Helper()
		w := want(t, reg, "POST", "/api/herdr/chat/last", "application/json", `{"panes":["p1"]}`, 200)
		var out struct {
			Last map[string]struct{ ID, Time string }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Last["p1"].ID, out.Last["p1"].Time
	}
	recap := `{"type":"system","subtype":"away_summary","uuid":"r1","content":"Where things stand","timestamp":"2026-11-12T01:03:04.000Z"}` + "\n"
	write(t, file, b83Claude+recap)
	if id, at := last(); id != "r1" || at != "2026-11-12T01:00:03.000Z" {
		t.Fatalf("after a recap: %s at %s, want r1 at the reply's time", id, at)
	}
	write(t, file, b83Claude+recap+`{"type":"user","uuid":"u3","timestamp":"2026-11-12T02:00:00.000Z","message":{"role":"user","content":"more"}}`+"\n")
	if id, at := last(); id != "u3" || at != "2026-11-12T02:00:00.000Z" {
		t.Fatalf("after a message: %s at %s", id, at)
	}
	// Nothing said at all: the session's first record.
	write(t, file, recap)
	if _, at := last(); at != "2026-11-12T01:03:04.000Z" {
		t.Fatalf("no message: %s, want the session's start", at)
	}
}
