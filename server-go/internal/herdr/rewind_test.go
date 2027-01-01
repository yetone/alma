package herdr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/cron"
	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func rewindLines(t *testing.T, file string) []*jsonx.Object {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var out []*jsonx.Object
	for _, l := range strings.Split(string(b), "\n") {
		if l == "" {
			continue
		}
		v, err := jsonx.Parse([]byte(l))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, objOf(v))
	}
	return out
}

func writeRows(t *testing.T, file string, rows ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Join(rows, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func isoMs(t *testing.T, s string) float64 {
	ms, ok := cron.DateParseISO(s)
	if !ok {
		t.Fatal(s)
	}
	return ms
}

const rewindOld = "11111111-2222-4333-8444-555555555555"

var rewindClaudeRows = []string{
	`{"type":"permission-mode","permissionMode":"default","sessionId":"` + rewindOld + `"}`,
	`{"parentUuid":null,"type":"user","message":{"role":"user","content":"make a.txt"},"uuid":"u1","timestamp":"2026-11-30T10:00:00.000Z","sessionId":"` + rewindOld + `"}`,
	`{"parentUuid":"u1","type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"done"}]},"uuid":"a1","timestamp":"2026-11-30T10:00:05.000Z","sessionId":"` + rewindOld + `"}`,
	`{"parentUuid":"a1","type":"system","subtype":"turn_duration","uuid":"s1","timestamp":"2026-11-30T10:00:06.000Z","sessionId":"` + rewindOld + `"}`,
	`{"type":"file-history-snapshot","messageId":"u2","snapshot":{}}`,
	`{"parentUuid":"s1","type":"user","message":{"role":"user","content":"now b.txt"},"uuid":"u2","timestamp":"2026-11-30T10:01:00.000Z","sessionId":"` + rewindOld + `"}`,
	`{"parentUuid":"u2","type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]},"uuid":"a2","timestamp":"2026-11-30T10:01:04.000Z","sessionId":"` + rewindOld + `"}`,
}

func TestRewindClaude(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "proj", rewindOld+".jsonl")
	write := func() { writeRows(t, file, rewindClaudeRows...) }
	write()
	tr := &herdrtranscript.Transcript{Path: file}

	// lists the prompts with when the agent worked around each
	pts, err := RewindPoints(tr)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 2 || pts[0].ID != "u1" || pts[0].Text != "make a.txt" || pts[1].ID != "u2" || pts[1].Text != "now b.txt" {
		t.Fatalf("%+v", pts)
	}
	a1, a2 := isoMs(t, "2026-11-30T10:00:05.000Z"), isoMs(t, "2026-11-30T10:01:04.000Z")
	if pts[0].ActivityBefore != nil || *pts[0].ActivityAfter != a1 || *pts[1].ActivityBefore != a1 || *pts[1].ActivityAfter != a2 {
		t.Fatalf("%+v", pts)
	}

	// lists every message sent for the chat's rail, the same ids as its
	// page, reading only what was added
	var x TurnIndexes
	ids := func() []string {
		got, err := x.ChatTurns(tr)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range got {
			out = append(out, c.ID)
		}
		return out
	}
	got, _ := x.ChatTurns(tr)
	if jsonx.MarshalString([]any{got[0].JS(), got[1].JS()}) != `[{"id":"u1","text":"make a.txt"},{"id":"u2","text":"now b.txt"}]` || len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	page, err := tr.ReadBefore(-1, 100)
	if err != nil {
		t.Fatal(err)
	}
	var pageIDs []string
	for _, it := range page.Items {
		if it.Kind == "user" {
			pageIDs = append(pageIDs, it.ID)
		}
	}
	if !slices.Equal(ids(), pageIDs) {
		t.Fatal(pageIDs)
	}
	// A line still being written isn't a message yet; once whole, it is.
	u3 := `{"parentUuid":"a2","type":"user","message":{"role":"user","content":"and c.txt"},"uuid":"u3","timestamp":"2026-11-30T10:02:00.000Z","sessionId":"` + rewindOld + `"}`
	appendTo := func(s string) {
		f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString(s)
		f.Close()
	}
	appendTo(u3[:20])
	if got := ids(); !slices.Equal(got, []string{"u1", "u2"}) {
		t.Fatal(got)
	}
	appendTo(u3[20:] + "\n")
	if got := ids(); !slices.Equal(got, []string{"u1", "u2", "u3"}) {
		t.Fatal(got)
	}
	// Rewritten shorter, it is read anew.
	write()
	if got := ids(); !slices.Equal(got, []string{"u1", "u2"}) {
		t.Fatal(got)
	}
	// A long message is clipped to what a card shows.
	appendTo(strings.Replace(u3, `"and c.txt"`, `"`+strings.Repeat("x", 5000)+`"`, 1) + "\n")
	if got, _ := x.ChatTurns(tr); len(got) != 3 || len(got[2].Text) != 400 {
		t.Fatal(len(got))
	}
	// A cut that would split a pair leaves the half out, as Go can't hold it.
	appendTo(strings.Replace(u3, `"and c.txt"`, `"`+strings.Repeat("x", 399)+`😀"`, 1) + "\n")
	if got, _ := x.ChatTurns(tr); len(got) != 4 || got[3].Text != strings.Repeat("x", 399) {
		t.Fatal(len(got))
	}
	write()

	// forks the session before the prompt, without what was written for it
	fork, err := ForkClaude(file, pts[1].At, "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee")
	if err != nil {
		t.Fatal(err)
	}
	if fork.File != filepath.Join(filepath.Dir(file), "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee.jsonl") || fork.Session != "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee" || fork.SessionID != fork.Session {
		t.Fatalf("%+v", fork)
	}
	var kinds []string
	for _, l := range rewindLines(t, fork.File) {
		k, _ := l.Val("uuid").(string)
		if k == "" {
			k, _ = l.Val("type").(string)
		}
		kinds = append(kinds, k)
		if l.Val("sessionId") != "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee" {
			t.Fatal(jsonx.MarshalString(l))
		}
	}
	if !slices.Equal(kinds, []string{"permission-mode", "u1", "a1", "s1"}) {
		t.Fatal(kinds)
	}
	// The old session is untouched.
	if n := len(rewindLines(t, file)); n != 7 {
		t.Fatal(n)
	}
	// The kept lines are the old ones, byte for byte, but for the id.
	if b, _ := os.ReadFile(fork.File); string(b) != strings.ReplaceAll(strings.Join(rewindClaudeRows[:4], "\n")+"\n", rewindOld, fork.Session) {
		t.Fatal(string(b))
	}

	// forks to an empty session before the first prompt
	fork, err = ForkClaude(file, pts[0].At, "aaaaaaaa-bbbb-4ccc-8ddd-000000000000")
	if err != nil {
		t.Fatal(err)
	}
	if l := rewindLines(t, fork.File); len(l) != 1 || l[0].Val("type") != "permission-mode" {
		t.Fatal(l)
	}
	// One made up gets a fresh id.
	fork, err = ForkClaude(file, pts[0].At, "")
	if err != nil || len(fork.Session) != 36 || fork.Session[14] != '4' {
		t.Fatal(fork, err)
	}
}

func TestRewindCodex(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "codex", "sessions", "2026", "11", "29", "rollout-2026-11-29T09-00-00-old.jsonl")
	ts := func(s string) string { return `"timestamp":"2026-11-29T09:00:` + s + `.000Z"` }
	writeRows(t, file,
		`{`+ts("00")+`,"type":"session_meta","payload":{"id":"old","cwd":"/w"}}`,
		`{`+ts("01")+`,"type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}`,
		`{`+ts("01")+`,"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"first"}]}}`,
		`{`+ts("03")+`,"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"one"}]}}`,
		`{`+ts("04")+`,"type":"event_msg","payload":{"type":"task_complete"}}`,
		`{`+ts("10")+`,"type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}`,
		`{`+ts("10")+`,"type":"turn_context","payload":{"cwd":"/w"}}`,
		`{`+ts("10")+`,"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"second"}]}}`,
		`{`+ts("12")+`,"type":"response_item","payload":{"type":"function_call","name":"shell","arguments":"{}","call_id":"c1"}}`,
		`{`+ts("13")+`,"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"steer"}]}}`,
	)
	pts, err := RewindPoints(&herdrtranscript.Transcript{Path: file, Format: herdrtranscript.Codex})
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, p := range pts {
		texts = append(texts, p.Text)
	}
	if !slices.Equal(texts, []string{"first", "second", "steer"}) {
		t.Fatal(texts)
	}

	// forks at the start of the turn the message began
	now := time.Date(2026, 11, 30, 8, 7, 6, 0, time.Local)
	fork, err := ForkCodex(file, pts[1].At, "new-id", now)
	if err != nil {
		t.Fatal(err)
	}
	if fork.File != filepath.Join(dir, "codex", "sessions", "2026", "11", "30", "rollout-2026-11-30T08-07-06-new-id.jsonl") || fork.Session != "new-id" {
		t.Fatalf("%+v", fork)
	}
	got := rewindLines(t, fork.File)
	if jsonx.MarshalString(got[0]) != `{"timestamp":"2026-11-29T09:00:00.000Z","type":"session_meta","payload":{"id":"new-id","cwd":"/w"}}` {
		t.Fatal(jsonx.MarshalString(got[0]))
	}
	var kinds []string
	for _, l := range got {
		k, _ := objOf(l.Val("payload")).Val("type").(string)
		if k == "" {
			k, _ = l.Val("type").(string)
		}
		kinds = append(kinds, k)
	}
	if !slices.Equal(kinds, []string{"session_meta", "task_started", "message", "message", "task_complete"}) {
		t.Fatal(kinds)
	}

	// cuts right at a message sent into a turn under way
	fork, err = ForkCodex(file, pts[2].At, "n2", now)
	if err != nil {
		t.Fatal(err)
	}
	got = rewindLines(t, fork.File)
	if objOf(got[len(got)-1].Val("payload")).Val("type") != "function_call" {
		t.Fatal(jsonx.MarshalString(got[len(got)-1]))
	}

	// A session_id beside the id changes with it.
	other := filepath.Join(dir, "elsewhere", "r.jsonl")
	writeRows(t, other, `{"type":"session_meta","payload":{"id":"old","session_id":"old"}}`, `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"x"}]}}`)
	fork, err = ForkCodex(other, 1<<20, "n3", now)
	if err != nil {
		t.Fatal(err)
	}
	// Outside a sessions folder, the day folders go beside the file.
	if fork.File != filepath.Join(dir, "elsewhere", "2026", "11", "30", "rollout-2026-11-30T08-07-06-n3.jsonl") {
		t.Fatal(fork.File)
	}
	if got := rewindLines(t, fork.File); jsonx.MarshalString(got[0]) != `{"type":"session_meta","payload":{"id":"n3","session_id":"n3"}}` || len(got) != 2 {
		t.Fatal(got)
	}
	writeRows(t, other, `{"type":"x"}`)
	if _, err := ForkCodex(other, 1<<20, "n4", now); err == nil || err.Error() != "the session has no session_meta" {
		t.Fatal(err)
	}
}

func TestRewindPi(t *testing.T) {
	dir := t.TempDir()
	// branches off before the message, as pi /fork does
	file := filepath.Join(dir, "pi", "2026-11-30T10-00-00-000Z_old.jsonl")
	writeRows(t, file,
		`{"type":"title","title":"omp keeps one here"}`,
		`{"type":"session","version":3,"id":"old","timestamp":"2026-11-30T10:00:00.000Z","cwd":"/w"}`,
		`{"type":"model_change","id":"m0","parentId":null,"timestamp":"2026-11-30T10:00:00.000Z"}`,
		`{"type":"message","id":"u1","parentId":"m0","timestamp":"2026-11-30T10:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"one"}]}}`,
		`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-11-30T10:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]}}`,
		// A branch left behind by an earlier rewind.
		`{"type":"message","id":"x1","parentId":"a1","timestamp":"2026-11-30T10:00:03.000Z","message":{"role":"user","content":[{"type":"text","text":"abandoned"}]}}`,
		`{"type":"message","id":"u2","parentId":"a1","timestamp":"2026-11-30T10:00:04.000Z","message":{"role":"user","content":[{"type":"text","text":"two"}]}}`,
		`{"type":"message","id":"a2","parentId":"u2","timestamp":"2026-11-30T10:00:05.000Z","message":{"role":"assistant","content":[{"type":"text","text":"ok2"}]}}`,
	)
	now := time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)
	fork, err := ForkPi(file, "u2", "new", now)
	if err != nil {
		t.Fatal(err)
	}
	if fork.Session != filepath.Join(filepath.Dir(file), "2026-11-30T11-00-00-000Z_new.jsonl") || fork.File != fork.Session || fork.SessionID != "new" {
		t.Fatalf("%+v", fork)
	}
	got := rewindLines(t, fork.File)
	var ids []string
	for _, l := range got {
		k, _ := l.Val("id").(string)
		if k == "" {
			k, _ = l.Val("type").(string)
		}
		ids = append(ids, k)
	}
	if !slices.Equal(ids, []string{"title", "new", "m0", "u1", "a1"}) {
		t.Fatal(ids)
	}
	if s := jsonx.MarshalString(got[1]); s != `{"type":"session","version":3,"id":"new","timestamp":"2026-11-30T11:00:00.000Z","cwd":"/w","parentSession":`+jsonx.MarshalString(file)+`}` {
		t.Fatal(s)
	}
	if _, err := ForkPi(file, "nope", "", now); err == nil || !strings.Contains(err.Error(), "not in the session") {
		t.Fatal(err)
	}
}

func TestRewindAgy(t *testing.T) {
	screen := strings.Join([]string{
		"> Append the word two to b.txt. Reply only: ok",
		"────────────",
		"Rewind Conversation",
		"  Create a file b.txt containing the word one. Reply only: done",
		"    (just now) · 1 file changed +1 -0",
		"> Append the word two to b.txt. Reply only: ok",
		"    (just now) · 1 file changed +3 -1",
		"  (current)",
		"Keyboard: ↑/↓ Navigate  enter Select  esc Cancel",
	}, "\n")
	// reads the row the rewind list has selected
	if row, ok := AgySelectedRow(screen); !ok || row != "Append the word two to b.txt. Reply only: ok" {
		t.Fatal(row)
	}
	moved := strings.Replace(strings.Replace(screen, "> Append the word two to b.txt. Reply only: ok\n    (just", "  Append the word two to b.txt. Reply only: ok\n    (just", 1), "  (current)", "> (current)", 1)
	if row, ok := AgySelectedRow(moved); !ok || row != "(current)" {
		t.Fatal(row)
	}
	if row, ok := AgySelectedRow("> hello\n"); ok {
		t.Fatal(row)
	}
	if row, _ := AgySelectedRow("Rewind Conversation\n　❯ pick me  \r"); row != "pick me" {
		t.Fatalf("%q", row)
	}

	// matches a row cut to the screen against the message
	for _, c := range []struct {
		row, text string
		want      bool
	}{
		{"Append the word two to b.txt. Reply only: ok", "Append the word two to b.txt. Reply only: ok", true},
		{"Append the word two to b.txt. Repl…", "Append the word two to b.txt.\nReply only: ok", true},
		{"Create a file", "Append", false},
		{"(current)", "x", false},
		{"...", "x", false},
		{"ab", "", false},
	} {
		if AgyRowMatches(c.row, c.text) != c.want {
			t.Errorf("%q %q", c.row, c.text)
		}
	}

	// moves up once per message from the end
	if got := AgyRewindKeys(1); !slices.Equal(got, []string{"up"}) {
		t.Fatal(got)
	}
	if got := AgyRewindKeys(3); !slices.Equal(got, []string{"up", "up", "up"}) {
		t.Fatal(got)
	}
	if got := AgyRewindKeys(0); !slices.Equal(got, []string{"up"}) {
		t.Fatal(got)
	}
}

func TestCheckpointWindow(t *testing.T) {
	five, seven := 5.0, 7.0
	after, before := CheckpointWindow(RewindPoint{ID: "x", Time: "2026-11-30T10:00:00.000Z", ActivityAfter: &five})
	if *after != isoMs(t, "2026-11-30T10:00:00.000Z")-5*60_000 || *before != 5 {
		t.Fatal(*after, *before)
	}
	after, before = CheckpointWindow(RewindPoint{ID: "x", ActivityBefore: &seven})
	if *after != 7 || before != nil {
		t.Fatal(after, before)
	}
	after, _ = CheckpointWindow(RewindPoint{ID: "x", Time: "not a date"})
	if after != nil {
		t.Fatal(*after)
	}
}

func TestRewindRoutes(t *testing.T) {
	sandboxGit(t)
	dir, home := t.TempDir(), t.TempDir()
	repo := filepath.Join(t.TempDir(), "repo")
	os.MkdirAll(repo, 0o755)
	testGit(t, repo, "init", "-q")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644)
	testGit(t, repo, "add", "-A")
	testGit(t, repo, "commit", "-qm", "init")
	conf := filepath.Join(home, ".claude")
	writeRows(t, filepath.Join(conf, "projects", "-x", rtSession+".jsonl"), rewindClaudeRows...)

	// A snapshot taken between the agent's first turn and the second
	// message: the code as it was when that was sent.
	now := isoMs(t, "2026-11-30T10:00:30.000Z")
	cps := NewCheckpoints(filepath.Join(dir, "cp"), nil, func() float64 { return now })
	if cp, err := cps.Snapshot(context.Background(), repo); err != nil || cp == nil {
		t.Fatal(cp, err)
	}
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\ntwo\n"), 0o644)

	snap := jobj(t, `{"panes":[{"pane_id":"w1:p1","tab_id":"w1:t1","workspace_id":"w1","agent":"claude","agent_status":"idle","cwd":`+jsonx.MarshalString(repo)+`,"agent_session":{"agent":"claude","kind":"id","value":"`+rtSession+`"}},
		{"pane_id":"w1:p2","tab_id":"w1:t1","workspace_id":"w1","agent":null,"cwd":"/w"}]}`)
	clock := newFakeClock()
	timers := &runtimeTimers{}
	r := NewRuntime(RuntimeOptions{
		DataDir:         dir,
		Old:             snapsClient(snap),
		NoCore:          true,
		Hub:             HerdrHubOptions{Present: func(s string) bool { return s == hereSock }, Home: home, Clock: clock},
		Now:             func() float64 { return now },
		After:           timers.after,
		Every:           timers.everyMs,
		Getenv:          func(string) string { return "" },
		Home:            home,
		Lsof:            noLsof,
		ClaudeProcesses: noClaudes,
		ClaudeDirs:      func() []string { return []string{conf} },
		CodexHomes:      func() []string { return nil },
		Finders:         func(o SessionNamersOptions) SessionNamersOptions { return o },
		Checkpoints:     cps,
	})
	r.Calls.Pause = func(int) {}
	r.Calls.Ps = func() string { return "" }
	r.Calls.Kill = func(float64, string) {}
	r.Start()
	t.Cleanup(r.Stop)
	clock.Advance(2e9)
	r.Listener.Wait()
	reg := router.New("")
	s := &Service{DataDir: dir, Hub: newHub().hub, Runtime: r}
	s.Register(reg)

	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/rewind/points", "", 400), `{"error":{"code":"bad_request","message":"expected ?pane="}}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/rewind/points?pane=w1:p1", "", 200),
		`{"supported":true,"conversation":true,"code":true,"agent":"claude","points":[`+
			`{"id":"u1","text":"make a.txt","time":"2026-11-30T10:00:00.000Z","code":false,"modes":["conversation"]},`+
			`{"id":"u2","text":"now b.txt","time":"2026-11-30T10:01:00.000Z","code":true,"modes":["both","conversation","code"]}]}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/rewind/points?pane=w1:p2", "", 200), `{"supported":false,"reason":"no_agent_session","conversation":false,"code":false,"points":[]}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/rewind/points?pane=w9:p9", "", 200), `{"supported":false,"reason":"pane_not_found","conversation":false,"code":false,"points":[]}`)

	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/rewind/preview?pane=w1:p1", "", 400), `{"error":{"code":"bad_request","message":"expected ?pane=&message="}}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/rewind/preview?pane=w1:p1&message=u1", "", 200), `{"changes":null}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/rewind/preview?pane=w1:p1&message=u2", "", 200), `{"changes":{"files":1,"insertions":0,"deletions":1,"paths":["a.txt"]}}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/rewind/preview?pane=w1:p1&message=zz", "", 200), `{"changes":null,"error":{"code":"message_not_found","message":"that message is not in the chat any more"}}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/rewind/preview?pane=w9:p9&message=u1", "", 200), `{"changes":null,"error":{"code":"pane_not_found","message":"no such pane"}}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/rewind/preview?pane=w1:p2&message=u1", "", 200), `{"changes":null,"error":{"code":"no_agent_session","message":"the chat has no session to rewind"}}`)

	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/chat/turns?pane=w1:p1", "", 200), `{"session_id":"`+rtSession+`","turns":[{"id":"u1","text":"make a.txt"},{"id":"u2","text":"now b.txt"}]}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/chat/turns?pane=w1:p2", "", 200), `{"error":{"code":"no_agent_session","message":"no chat transcript for this pane"}}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/chat/turns", "", 200), `{"error":{"code":"pane_not_found","message":"no chat transcript for this pane"}}`)

	rw := readNodeSource(t, "rewind.ts")
	for _, line := range []string{
		"const CHUNK = 4 * 1024 * 1024;",
		"const ACTIVE = new Set<HerdrChatItem['kind']>(['assistant', 'thinking', 'tool']);",
		"if (it.kind === 'user' && !it.queued) {",
		"const TURN_TEXT = 400;",
		"const clip = (id: string, text: string, queued?: boolean): ChatTurn => ({ id, text: text.length > TURN_TEXT ? text.slice(0, TURN_TEXT) : text, ...(queued ? { queued: true as const } : {}) });",
		"for (const it of items) if (it.kind === 'user') turns.push(clip(it.id, it.text ?? '', it.queued));",
		"if (turnIndexes.size > 32) turnIndexes.delete(turnIndexes.keys().next().value!);",
		"const after = p.activityBefore ?? (sent !== null ? sent - 5 * 60_000 : null);",
		"if (!(type === 'file-history-snapshot' || type === 'queue-operation' || (type && type.startsWith('api-request')))) break;",
		"const out = kept.replace(/\"sessionId\":\"[0-9a-fA-F-]{8,}\"/g, `\"sessionId\":\"${newId}\"`);",
		"return /\"type\":\"(function_call|custom_tool_call|local_shell_call|reasoning|web_search_call)\"/.test(line) || /\"role\":\"assistant\"/.test(line);",
		"if (line.includes('\"task_started\"') && /\"type\":\"event_msg\"/.test(line)) {",
		"if ('session_id' in first.payload) first.payload.session_id = newId;",
		"if (e && e.parentId === undefined && e.type !== 'session') out.push(lines[i]);",
		"const h = { ...(parsed[header] as Record<string, unknown>), id: newId, timestamp: now.toISOString(), parentSession: file };",
		"const dest = path.join(path.dirname(file), `${now.toISOString().replace(/[:.]/g, '-')}_${newId}.jsonl`);",
		"return Array.from({ length: Math.max(1, back) }, () => 'up');",
		"const m = /^\\s*[>❯›]\\s+(.*\\S)\\s*$/.exec(lines[i]);",
		"const r = norm(row).replace(/(…|\\.\\.\\.)$/, '');",
		"const n = Math.min(r.length, t.length, 40);",
	} {
		if !strings.Contains(rw, line) {
			t.Errorf("rewind.ts no longer has %q", line)
		}
	}
	src := readNodeSource(t, "index.ts")
	for _, line := range []string{
		"return p.agent === 'omp' ? 'omp' : (p.agent_session?.agent ?? p.agent ?? null);",
		"const conversation = isResumable(agent) || agent === 'agy';",
		": [...(conversation && code ? (['both'] as const) : []), ...(conversation ? (['conversation'] as const) : []), ...(code ? (['code'] as const) : [])];",
		"return { id: pt.id, text: pt.text, time: pt.time, images: pt.images, code, modes };",
		"return { supported: conversation || out.some(x => x.code), conversation, code: list.length > 0, agent: agent ?? undefined, points: out };",
		"if (this.remoteAddress(paneId)) throw new HerdrRpcError('unsupported', \"chats on another computer can't be rewound yet\");",
		"if ('error' in t) throw new HerdrRpcError(t.error, 'the chat has no session to rewind');",
		"if (index < 0) throw new HerdrRpcError('message_not_found', 'that message is not in the chat any more');",
		"if (!pane || !message) return res.status(400).json({ error: { code: 'bad_request', message: 'expected ?pane=&message=' } });",
		"res.json({ changes: null, error: { code: e.code, message: e.message } });",
		"res.json({ session_id: branch ? `${found.sessionId}~${branch}` : found.sessionId, turns: chatTurns(found.transcript) });",
		"file: found.transcript.path,",
	} {
		if !strings.Contains(src, line) {
			t.Errorf("index.ts no longer has %q", line)
		}
	}
}

func TestRewindPost(t *testing.T) {
	sandboxGit(t)
	dir, home := t.TempDir(), t.TempDir()
	repo := filepath.Join(t.TempDir(), "repo")
	os.MkdirAll(repo, 0o755)
	testGit(t, repo, "init", "-q")
	aTxt := filepath.Join(repo, "a.txt")
	os.WriteFile(aTxt, []byte("one\n"), 0o644)
	testGit(t, repo, "add", "-A")
	testGit(t, repo, "commit", "-qm", "init")
	conf := filepath.Join(home, ".claude")
	projects := filepath.Join(conf, "projects", "-x")
	writeRows(t, filepath.Join(projects, rtSession+".jsonl"), rewindClaudeRows...)

	now := isoMs(t, "2026-11-30T10:00:30.000Z")
	cps := NewCheckpoints(filepath.Join(dir, "cp"), nil, func() float64 { return now })
	if cp, err := cps.Snapshot(context.Background(), repo); err != nil || cp == nil {
		t.Fatal(cp, err)
	}
	// Later snapshots (a restore's own) fall outside the message's window.
	now = isoMs(t, "2026-11-30T10:30:00.000Z")
	edit := func() { os.WriteFile(aTxt, []byte("one\ntwo\n"), 0o644) }
	edit()

	q := jsonx.MarshalString(repo)
	session := `"agent_session":{"agent":"claude","kind":"id","value":"` + rtSession + `"}`
	snap := jobj(t, `{"panes":[{"pane_id":"w1:p1","tab_id":"w1:t1","workspace_id":"w1","agent":"claude","agent_status":"idle","cwd":`+q+`,`+session+`},
		{"pane_id":"w1:p3","tab_id":"w1:t1","workspace_id":"w1","agent":"claude","agent_status":"working","cwd":`+q+`,`+session+`}]}`)
	clock := newFakeClock()
	timers := &runtimeTimers{}
	b := &archiveBackend{fakeBackend: snapsClient(snap), answer: func(m string) (any, error) {
		switch m {
		case "pane.get":
			return jobj(t, `{"pane":{"pane_id":"w1:p1","agent":"claude","foreground_cwd":`+q+`,`+session+`}}`), nil
		case "pane.process_info":
			return jobj(t, `{"process_info":{"shell_pid":10,"foreground_process_group_id":10,"foreground_processes":[{"pid":10,"argv":["zsh"],"cwd":`+q+`}]}}`), nil
		case "pane.report_agent_session":
			return nil, errors.New("herdr is old")
		}
		return obj(), nil
	}}
	r := NewRuntime(RuntimeOptions{
		DataDir:         dir,
		Old:             b,
		NoCore:          true,
		Hub:             HerdrHubOptions{Present: func(s string) bool { return s == hereSock }, Home: home, Clock: clock},
		Now:             func() float64 { return now },
		After:           timers.after,
		Every:           timers.everyMs,
		Getenv:          func(string) string { return "" },
		Home:            home,
		Lsof:            noLsof,
		ClaudeProcesses: noClaudes,
		ClaudeDirs:      func() []string { return []string{conf} },
		CodexHomes:      func() []string { return nil },
		Finders:         func(o SessionNamersOptions) SessionNamersOptions { return o },
		Checkpoints:     cps,
	})
	r.Calls.Pause = func(int) {}
	r.Calls.Ps = func() string { return "" }
	r.Calls.Kill = func(float64, string) {}
	r.Calls.RandHex = func() string { return "1a2b3c4d" }
	r.Start()
	t.Cleanup(r.Stop)
	clock.Advance(2e9)
	r.Listener.Wait()
	b.calls()
	reg := router.New("")
	s := &Service{DataDir: dir, Hub: newHub().hub, Runtime: r}
	s.Register(reg)
	post := func(body string, status int) *jsonx.Object {
		t.Helper()
		return routetest.Obj(t, reg, "POST", "/api/herdr/rewind", body, status)
	}
	read := func() string { b, _ := os.ReadFile(aTxt); return string(b) }

	wantJSON(t, post(`{"pane_id":"w1:p1"}`, 400), `{"error":{"code":"bad_request","message":"expected {pane_id, message_id, mode?}"}}`)
	wantJSON(t, post(`{"pane_id":"w1:p1","message_id":7}`, 400), `{"error":{"code":"bad_request","message":"expected {pane_id, message_id, mode?}"}}`)
	wantJSON(t, post(`{"pane_id":"w9:p9","message_id":"u2"}`, 200), `{"error":{"code":"pane_not_found","message":"no such pane"}}`)
	wantJSON(t, post(`{"pane_id":"w1:p1","message_id":"zz"}`, 200), `{"error":{"code":"message_not_found","message":"that message is not in the chat any more"}}`)
	wantJSON(t, post(`{"pane_id":"w1:p3","message_id":"u2"}`, 200), `{"error":{"code":"agent_busy","message":"claude is working; stop it first"}}`)
	// Nothing was snapshotted before the first message.
	wantJSON(t, post(`{"pane_id":"w1:p1","message_id":"u1","mode":"code"}`, 200), `{"error":{"code":"no_checkpoint","message":"no snapshot of the code from then"}}`)
	if c := b.calls(); c != "" {
		t.Fatal(c)
	}

	// The code alone: no new session, the agent left as it is.
	wantJSON(t, post(`{"pane_id":"w1:p1","message_id":"u2","mode":"code"}`, 200), `{"ok":true,"text":"now b.txt","conversation":false,"code":true,"files":1}`)
	if read() != "one\n" {
		t.Fatal(read())
	}
	if c := b.calls(); c != "" {
		t.Fatal(c)
	}
	edit()

	// The conversation alone: a new session cut before the message, the
	// agent reopened in it, the code left alone.
	got := post(`{"pane_id":"w1:p1","message_id":"u2","mode":"conversation"}`, 200)
	sid, _ := got.Val("session_id").(string)
	wantJSON(t, got, `{"ok":true,"text":"now b.txt","conversation":true,"code":false,"session_id":"`+sid+`"}`)
	if len(sid) != 36 || sid == rtSession || read() != "one\ntwo\n" {
		t.Fatal(sid, read())
	}
	var ids []string
	for _, l := range rewindLines(t, filepath.Join(projects, sid+".jsonl")) {
		k, _ := l.Val("uuid").(string)
		ids = append(ids, k)
	}
	if !slices.Equal(ids, []string{"", "u1", "a1", "s1"}) {
		t.Fatal(ids)
	}
	calls := b.calls()
	for _, want := range []string{
		`agent.start {"name":"claude-1a2b3c4d","kind":"claude","pane_id":"w1:p1","args":["--resume","` + sid + `"]`,
		`pane.report_agent_session {"pane_id":"w1:p1","source":"herdr:claude","agent":"claude","seq":` + jsonx.MarshalString(now*1_000_000) + `,"agent_session_id":"` + sid + `","session_start_source":"resume"}`,
	} {
		if !strings.Contains(calls, want) {
			t.Errorf("no %s in\n%s", want, calls)
		}
	}
	if r.Restarting("w1:p1") {
		t.Fatal("still held")
	}

	// Both.
	got = post(`{"pane_id":"w1:p1","message_id":"u2"}`, 200)
	sid, _ = got.Val("session_id").(string)
	wantJSON(t, got, `{"ok":true,"text":"now b.txt","conversation":true,"code":true,"session_id":"`+sid+`","files":1}`)
	if read() != "one\n" {
		t.Fatal(read())
	}

	// A herdr that won't answer is a 502, and the fork is taken back.
	before, _ := os.ReadDir(projects)
	b.callMu.Lock()
	b.answer = func(string) (any, error) {
		return nil, &RPCError{Code: "herdr_unavailable", Message: "herdr is not running"}
	}
	b.callMu.Unlock()
	wantJSON(t, post(`{"pane_id":"w1:p1","message_id":"u2","mode":"conversation"}`, 502), `{"error":{"code":"herdr_unavailable","message":"herdr is not running"}}`)
	if after, _ := os.ReadDir(projects); len(after) != len(before) {
		t.Fatal(len(after), len(before))
	}

	src := readNodeSource(t, "index.ts")
	for _, line := range []string{
		"let run = this.rewinding.get(paneId);",
		"this.restarting.delete(paneId);",
		"const wantCode = mode !== 'conversation';",
		"if (this.paneStatus(paneId) === 'working') throw new HerdrRpcError('agent_busy', `${agent ?? 'the agent'} is working; stop it first`);",
		"if (!tree && !(agent === 'agy' && wantChat)) throw new HerdrRpcError('no_checkpoint', 'no snapshot of the code from then');",
		"if (wantChat && !(isResumable(agent) || agent === 'agy')) throw new HerdrRpcError('unsupported_agent', `${agent ?? 'this agent'} can't be rewound`);",
		"const result: HerdrRewindResult = { ok: true, text: point.text, images: point.images, conversation: wantChat, code: wantCode };",
		"return { ...result, files: r.changes.files };",
		"if (this.sleep.has(paneId)) await this.wakePane(paneId);",
		"const fork = found.transcript.format === 'codex' ? forkCodex(file, point.at) : found.transcript.format === 'pi' ? forkPi(file, point.id) : forkClaude(file, point.at);",
		"fs.rmSync(fork.file, { force: true });",
		"if (tree && cwd) files = (await this.checkpoints.restore(cwd, tree)).changes.files;",
		"await startSession(deps, paneId, { ...launch, session: fork.session });",
		"? { pane_id: paneId, source: 'herdr:codex', agent: 'codex', seq: Date.now() * 1_000_000, agent_session_id: fork.sessionId }",
		": piSessionReport(paneId, fork.sessionId, launchedAt * 1000, agent === 'omp' ? 'omp' : 'pi');",
		"await this.call('pane.report_agent_session', report, 2_000).catch(err => log(`naming the new session failed: ${err}`));",
		"return { ...result, session_id: fork.sessionId, files };",
		"const mode = req.body?.mode === 'conversation' || req.body?.mode === 'code' ? req.body.mode : 'both';",
		"if (!pane || !message) return res.status(400).json({ error: { code: 'bad_request', message: 'expected {pane_id, message_id, mode?}' } });",
		"const e = err instanceof HerdrRpcError ? err : new HerdrRpcError('rewind_failed', err instanceof Error ? err.message : String(err));",
		"res.status(e.code === 'herdr_unavailable' ? 502 : 200).json({ error: { code: e.code, message: e.message } });",
	} {
		if !strings.Contains(src, line) {
			t.Errorf("index.ts no longer has %q", line)
		}
	}
}

func TestRewindPreservesPaneAccount(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	conf := filepath.Join(home, ".claude-work")
	projects := filepath.Join(conf, "projects", "-x")
	writeRows(t, filepath.Join(projects, rtSession+".jsonl"), rewindClaudeRows...)

	now := isoMs(t, "2026-11-30T10:30:00.000Z")
	session := `"agent_session":{"agent":"claude","kind":"id","value":"` + rtSession + `"}`
	snap := jobj(t, `{"panes":[{"pane_id":"w1:p1","tab_id":"w1:t1","workspace_id":"w1","agent":"claude","agent_status":"idle","cwd":"/work",`+session+`}]}`)
	clock := newFakeClock()
	timers := &runtimeTimers{}
	b := &archiveBackend{fakeBackend: snapsClient(snap), answer: func(m string) (any, error) {
		switch m {
		case "pane.get":
			return jobj(t, `{"pane":{"pane_id":"w1:p1","agent":"claude","foreground_cwd":"/work",`+session+`}}`), nil
		case "pane.process_info":
			return jobj(t, `{"process_info":{"shell_pid":10,"foreground_process_group_id":10,"foreground_processes":[{"pid":10,"argv":["zsh"],"cwd":"/work"}]}}`), nil
		}
		return obj(), nil
	}}
	r := NewRuntime(RuntimeOptions{
		DataDir:         dir,
		Old:             b,
		NoCore:          true,
		Hub:             HerdrHubOptions{Present: func(s string) bool { return s == hereSock }, Home: home, Clock: clock},
		Now:             func() float64 { return now },
		After:           timers.after,
		Every:           timers.everyMs,
		Getenv:          func(string) string { return "" },
		Home:            home,
		Lsof:            noLsof,
		ClaudeProcesses: noClaudes,
		ClaudeDirs:      func() []string { return []string{conf} },
		CodexHomes:      func() []string { return nil },
		Finders:         func(o SessionNamersOptions) SessionNamersOptions { return o },
	})
	r.Calls.Pause = func(int) {}
	r.Calls.Ps = func() string { return "" }
	r.Calls.Kill = func(float64, string) {}
	r.Calls.RandHex = func() string { return "1a2b3c4d" }
	r.Calls.PaneAccount = func(paneID string) AgentAccount {
		if paneID == "w1:p1" {
			return AgentAccount{ID: "acct-a", Agent: "claude", Dir: conf}
		}
		return AgentAccount{}
	}
	r.Start()
	t.Cleanup(r.Stop)
	clock.Advance(2e9)
	r.Listener.Wait()

	reg := router.New("")
	(&Service{DataDir: dir, Hub: newHub().hub, Runtime: r}).Register(reg)
	got := routetest.Obj(t, reg, "POST", "/api/herdr/rewind", `{"pane_id":"w1:p1","message_id":"u2","mode":"conversation"}`, 200)
	sid, _ := got.Val("session_id").(string)
	if sid == "" {
		t.Fatalf("missing session_id in %s", js(got))
	}
	calls := b.calls()
	if !strings.Contains(calls, `"account":"acct-a"`) {
		t.Errorf("agent.start missing account acct-a in\n%s", calls)
	}
}
