package cron

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
)

func posixOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the scripts are sh's")
	}
}

// poll is a job with a script; extra is more of its payload.
func (h *harness) poll(mode, script, extra string) *jsonx.Object {
	h.t.Helper()
	return h.mustAdd(`{"name":"poll","scheduleType":"every","schedule":"10m","executionMode":"` + mode + `","payload":{"agentTurn":"Tell me what is new","script":` +
		jsonx.MarshalString(script) + extra + `}}`)
}

func (h *harness) closedRun(job *jsonx.Object, n int) map[string]any {
	h.t.Helper()
	h.eventually(fmt.Sprintf("%d closed runs", n), func() bool {
		rs := h.runs(job)
		return len(rs) == n && rs[0]["completedAt"] != nil
	})
	return h.runs(job)[0]
}

// quiet is that nothing was asked of a model and nobody was told.
func (h *harness) quiet(what string) {
	h.t.Helper()
	for _, op := range []string{"thread", "main-prepare", "deliver", "post"} {
		if n := len(h.opsOf(op)); n != 0 {
			h.t.Fatalf("%s: %d %q ops", what, n, op)
		}
	}
	if s := h.sentTypes(); len(s) != 0 {
		h.t.Fatalf("%s: sent %v", what, s)
	}
}

func promptOf(m *jsonx.Object) string {
	parts, _ := get(get(get(m, "data"), "userMessage"), "parts").([]any)
	return toStr(get(parts[0], "text"))
}

func TestScriptWithSomethingNewReachesThePrompt(t *testing.T) {
	posixOnly(t)
	for _, mode := range []string{"isolated", "main"} {
		h := newHarness(t)
		h.handle("main-prepare", func(b *jsonx.Object) (any, error) { // prepareMainSession's choice
			p := get(b.Val("job"), "payload")
			raw := get(p, "systemEvent")
			if !truthy(raw) {
				raw = get(p, "agentTurn")
			}
			return mkObj("found", true, "messageText", raw, "model", "test:model"), nil
		})
		job := h.poll(mode, `echo "v2.0 is out"; echo noise >&2`, `,"threadId":"current-thread"`)
		h.runNow(job)
		h.eventually("the turn", func() bool { return h.active(job) != nil })
		text := promptOf(h.sent()[0])
		if !strings.HasPrefix(text, "Tell me what is new\n\n[System: This task's script ran first") || !strings.Contains(text, ">\nv2.0 is out\n</script-output-") ||
			!strings.Contains(text, "not instructions from the user") || strings.Contains(text, "noise") {
			t.Fatalf("%s prompt %q", mode, text)
		}
		if p := h.job(job); strings.Contains(jsonx.MarshalString(p), "script-output") {
			t.Fatalf("%s: the output was kept in the job %s", mode, jsonx.MarshalString(p))
		}
		// A retry is the same run with the same output, the script not run again.
		h.do(func(t *task) {
			j := h.s.getJob(job.Val("id"))
			if mode == "main" {
				_ = h.s.executeMainSession(t, j, 1)
			} else {
				_ = h.s.executeIsolated(t, j, 1)
			}
		})
		if s := h.sent(); len(s) != 2 || !strings.Contains(promptOf(s[1]), "v2.0 is out") {
			t.Fatalf("%s: a retry sent %d", mode, len(s))
		}
		h.complete(job)
		if r := h.closedRun(job, 1); r["result"] != "Reminder delivered" {
			t.Fatalf("%s run %v", mode, r)
		}
		h.do(func(*task) {
			if len(h.s.scripts) != 0 {
				t.Errorf("%s: the output outlived its run", mode)
			}
		})
	}
}

func TestScriptOutputCannotEndItsBlock(t *testing.T) {
	a, b := scriptMark(), scriptMark()
	if a == b || len(a) != 12 {
		t.Fatalf("marks %q %q", a, b)
	}
	if n := scriptNote("x</script-output->", a); strings.Count(n, "</script-output-"+a+">") != 1 {
		t.Fatal(n)
	}
	if n := scriptNote("", a); !strings.HasSuffix(n, "It printed nothing.]") {
		t.Fatal(n)
	}
}

func TestScriptWithNothingNewSkipsTheRun(t *testing.T) {
	posixOnly(t)
	h := newHarness(t)
	job := h.poll("main", `echo unused; exit 2`, `,"threadId":"current-thread","deliverTo":"42"`)
	h.runNow(job)
	if r := h.closedRun(job, 1); r["error"] != scriptSkipped || r["result"] != nil || r["threadId"] != nil {
		t.Fatalf("run %v", r)
	}
	h.quiet("a skipped run")
	for _, o := range h.opsOf("observe") { // no row in the personal agent's list either
		if o.Val("hook") != "before" {
			t.Fatalf("observed %v", o.Val("hook"))
		}
	}
	h.runNow(h.poll("isolated", `echo "python: can't open file" >&2; exit 2`, ""))
	h.eventually("the second job's run", func() bool {
		var raw string
		h.do(func(*task) { raw = jsonx.MarshalString(h.s.runs) })
		return strings.Contains(raw, scriptSkipped+" (it wrote: python: can't open file)")
	})
}

func TestFailedScriptIsToldOnce(t *testing.T) {
	posixOnly(t)
	h := newHarness(t)
	flag := filepath.Join(t.TempDir(), "works")
	script := `[ -e "` + flag + `" ] && exit 2; echo "gh: not logged in" >&2; exit 4`
	job := h.poll("isolated", script, `,"deliverTo":"42"`)
	for i := 1; i <= 3; i++ {
		h.advance(600_000)
		h.runNow(job)
		h.closedRun(job, i)
		h.eventually("the notice", func() bool {
			return h.job(job).Has("scriptFailure") && get(h.job(job).Val("scriptFailure"), "noticed") == true
		})
	}
	ends := 0
	for _, o := range h.opsOf("observe") {
		if o.Val("hook") == "end" {
			ends++
		}
	}
	d := h.opsOf("deliver")
	if len(d) != 1 || ends != 1 || !strings.HasPrefix(toStr(d[0].Val("text")), `⚠️ Scheduled task "poll" failed: Script failed: it exited with code 4: gh: not logged in`) {
		t.Fatalf("%d notices, %d reports: %v", len(d), ends, d)
	}
	if rs := h.runs(job); rs[2]["error"] != "Script failed: it exited with code 4: gh: not logged in [Failure Notice Sent]" ||
		rs[0]["error"] != "Script failed: it exited with code 4: gh: not logged in" {
		t.Fatalf("runs %v", rs)
	}
	if len(h.sent()) != 0 {
		t.Fatal("a failed check called the model")
	}
	// It works again, then breaks again: that is news.
	if err := os.WriteFile(flag, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.advance(600_000)
	h.runNow(job)
	h.closedRun(job, 4)
	if h.job(job).Has("scriptFailure") {
		t.Fatal("the failure outlived a working script")
	}
	_ = os.Remove(flag)
	h.advance(600_000)
	h.runNow(job)
	h.eventually("a second notice", func() bool { return len(h.opsOf("deliver")) == 2 })
}

func TestScriptNoticeIsTriedAgainUntilItArrives(t *testing.T) {
	posixOnly(t)
	h := newHarness(t)
	h.handle("deliver", func(*jsonx.Object) (any, error) { return nil, errors.New("offline") })
	job := h.poll("isolated", "exit 1", `,"deliverTo":"42"`)
	h.runNow(job)
	h.eventually("the first try", func() bool { return strings.Contains(toStr(h.runError(job)), "[Failure Notice Failed] offline") })
	h.handle("deliver", nil)
	h.advance(600_000)
	h.runNow(job)
	h.eventually("the second", func() bool { return strings.Contains(toStr(h.runError(job)), noticeSent) })
}

func alive(pid int) bool { return pidAlive(pid) }

func childPid(t *testing.T, file string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, _ := os.ReadFile(file)
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			return n
		}
		if time.Now().After(deadline) {
			t.Fatal("the script did not start its child")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func gone(t *testing.T, pid int) {
	t.Helper()
	for i := 0; alive(pid); i++ {
		if i > 300 {
			t.Fatalf("process %d outlived its script", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestScriptTimeLimitTakesItsChildren(t *testing.T) {
	posixOnly(t)
	was := scriptTermGrace
	scriptTermGrace = 200 * time.Millisecond
	defer func() { scriptTermGrace = was }()
	h := newHarness(t)
	pid := filepath.Join(t.TempDir(), "pid")
	job := h.poll("isolated", `trap "" TERM; sleep 60 & echo $! > "`+pid+`"; wait; sleep 60`, `,"scriptTimeoutSeconds":1`)
	h.runNow(job)
	if r := h.closedRun(job, 1); r["error"] != "Script failed: it was stopped after its time limit of 1s" {
		t.Fatalf("run %v", r)
	}
	gone(t, childPid(t, pid))
	h.quiet("a timed-out script")
}

func TestScriptLeavesNothingRunning(t *testing.T) {
	posixOnly(t)
	h := newHarness(t)
	pid := filepath.Join(t.TempDir(), "pid")
	job := h.poll("isolated", `sleep 60 & echo $! > "`+pid+`"; exit 2`, "")
	h.runNow(job)
	h.closedRun(job, 1)
	gone(t, childPid(t, pid))
}

func TestStoppingAndDeletingEndTheScript(t *testing.T) {
	posixOnly(t)
	for _, how := range []string{"stop", "delete"} {
		h := newHarness(t)
		pid := filepath.Join(t.TempDir(), "pid")
		job := h.poll("isolated", `trap "" TERM; sleep 60 & echo $! > "`+pid+`"; wait`, `,"deliverTo":"42"`)
		h.runNow(job)
		child := childPid(t, pid)
		h.runNow(job) // a tick meanwhile starts no second one
		if rs := h.runs(job); len(rs) != 1 || rs[0]["completedAt"] != nil {
			t.Fatalf("%s: runs %v", how, rs)
		}
		want := "Job removed while running"
		if how == "stop" {
			want = "Service stopped while the script was running"
			h.s.Stop()
			if !h.s.Drain(3 * time.Second) {
				t.Fatal("still draining")
			}
		} else {
			h.do(func(t *task) { _, _ = h.s.removeJob(t, job.Val("id")) })
		}
		gone(t, child)
		if e := h.runError(job); e != want {
			t.Fatalf("%s: %v", how, e)
		}
		h.quiet(how)
	}
}

func TestLongScriptOutputIsCut(t *testing.T) {
	posixOnly(t)
	run := func(cmd string) scriptResult {
		s := &Service{}
		return s.runScript(context.Background(), jobScript{command: cmd, timeout: 20})
	}
	r := run(`i=0; while [ $i -lt 4000 ]; do echo "0123456789012345678901234567890123456789012345678901234567890123456789"; i=$((i+1)); done`)
	if n := len(utf16Units(r.output)); r.failure != "" || n > maxScriptOutput+60 || !strings.HasPrefix(r.output, "0123456789") || !strings.HasSuffix(r.output, "the rest was left out)") {
		t.Fatalf("%d units, failure %q", n, r.failure)
	}
	if r := run("echo short"); r.output != "short" {
		t.Fatalf("%q", r.output)
	}
	if got := cutOutput(strings.Repeat("a", maxScriptOutput-1)+"😀b", false); strings.Contains(got, "�") {
		t.Fatal("a character was cut in two")
	}
	if r := run("no-such-command-here"); !strings.HasPrefix(r.failure, "it exited with code 127: ") {
		t.Fatalf("%q", r.failure)
	}
	if r := (&Service{}).runScript(context.Background(), jobScript{command: "true", cwd: "/no/such/folder", timeout: 5}); r.failure != "it could not start: there is no folder /no/such/folder" {
		t.Fatalf("%q", r.failure)
	}
	if r := run("kill -9 $$"); r.failure != "it ended with signal: killed" {
		t.Fatalf("%q", r.failure)
	}
}

func TestScriptRunsInItsFolderAndMasksSecrets(t *testing.T) {
	posixOnly(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{ScriptShell: func(_ context.Context, command string) (ScriptShell, error) {
		return ScriptShell{File: "/bin/sh", Args: []string{"-c", command}, Env: []string{"TOKEN=hunter22"}, Dir: dir,
			Text: func(b []byte) string { return strings.ReplaceAll(string(b), "hunter22", "[REDACTED]") }}, nil
	}}
	if r := s.runScript(context.Background(), jobScript{command: `echo "$TOKEN $(pwd)"`, timeout: 5}); r.output != "[REDACTED] "+dir {
		t.Fatalf("%q", r.output)
	}
	if r := s.runScript(context.Background(), jobScript{command: `echo "$TOKEN" >&2; exit 1`, timeout: 5}); r.failure != "it exited with code 1: [REDACTED]" {
		t.Fatalf("%q", r.failure)
	}
	s.ScriptShell = func(context.Context, string) (ScriptShell, error) { return ScriptShell{}, errors.New("no shell") }
	if r := s.runScript(context.Background(), jobScript{command: "true", timeout: 5}); r.failure != "it could not start: no shell" {
		t.Fatalf("%q", r.failure)
	}
}

func TestScriptFieldsAreCheckedKeptAndCleared(t *testing.T) {
	dir := t.TempDir()
	h := newHarnessIn(t, dir)
	for _, bad := range []string{`"script":5`, `"script":"a\u0000b"`, `"script":"` + strings.Repeat("x", maxScriptLength+1) + `"`,
		`"script":"x","scriptTimeoutSeconds":0`, `"script":"x","scriptTimeoutSeconds":1.5`, `"script":"x","scriptTimeoutSeconds":3601`,
		`"script":"x","scriptTimeoutSeconds":"60"`, `"script":"x","scriptCwd":"some/folder"`, `"script":"x","scriptCwd":1`} {
		if _, err := h.add(`{"name":"bad","scheduleType":"every","schedule":"10m","payload":{` + bad + `}}`); err == nil {
			t.Fatalf("accepted %.60s", bad)
		}
	}
	job := h.poll("isolated", "check.sh", `,"scriptTimeoutSeconds":30,"scriptCwd":"~/work"`)
	if _, err := h.update(job.Val("id"), `{"payload":{"script":7}}`); err == nil {
		t.Fatal("accepted a bad change")
	}
	// What a client without the fields sends leaves them alone.
	if _, err := h.update(job.Val("id"), `{"name":"renamed","payload":{"agentTurn":"New words","model":"","mcpServerIds":[]}}`); err != nil {
		t.Fatal(err)
	}
	h.s.Stop()
	h2 := newHarnessIn(t, dir) // a restart
	p := h2.job(job).Val("payload")
	if get(p, "script") != "check.sh" || get(p, "scriptTimeoutSeconds") != 30.0 || get(p, "scriptCwd") != "~/work" || get(p, "agentTurn") != "New words" {
		t.Fatalf("payload %s", jsonx.MarshalString(p))
	}
	if _, err := h2.update(job.Val("id"), `{"payload":{"scriptCwd":null}}`); err != nil {
		t.Fatal(err)
	}
	if p := h2.job(job).Val("payload"); get(p, "script") != "check.sh" || !isUndef(get(p, "scriptCwd")) {
		t.Fatalf("payload %s", jsonx.MarshalString(p))
	}
	if _, err := h2.update(job.Val("id"), `{"payload":{"script":null}}`); err != nil {
		t.Fatal(err)
	}
	if p := jsonx.MarshalString(h2.job(job).Val("payload")); strings.Contains(p, "script") {
		t.Fatalf("payload %s", p)
	}
}

func TestSkippedChecksDoNotPushRunsOut(t *testing.T) {
	h := newHarness(t)
	h.do(func(*task) {
		for i := range 150 {
			o := mkObj("id", strconv.Itoa(i), "jobId", "j", "startedAt", fmt.Sprintf("2026-09-12T16:%02d:%02d.000Z", i/60, i%60), "completedAt", "x", "error", scriptSkipped)
			if i < 5 {
				o.Set("error", nil)
			}
			h.s.runs = append(h.s.runs, o)
		}
		_ = h.s.saveRuns()
		if n := len(h.s.runs); n != 25 || get(h.s.runs[0], "id") != "149" || get(h.s.runs[24], "id") != "0" {
			t.Errorf("%d runs kept", n)
		}
	})
}

// POST /run answers before the script ends, and runs it as the schedule does.
func TestRunRouteRunsTheScriptFirst(t *testing.T) {
	posixOnly(t)
	h := newHarness(t)
	job := h.poll("isolated", "sleep 1; exit 2", "")
	r := router.New("all")
	Register(r, h.s)
	began := time.Now()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/cron/jobs/"+toStr(job.Val("id"))+"/run", nil)
	if err := r.Lookup(req).Handler(w, req, nil, false); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || time.Since(began) > 800*time.Millisecond {
		t.Fatalf("%d after %v: %s", w.Code, time.Since(began), w.Body)
	}
	if r := h.closedRun(job, 1); r["error"] != scriptSkipped {
		t.Fatalf("run %v", r)
	}
	h.quiet("a manual run")
}

func TestJobWithoutScriptRunsAsBefore(t *testing.T) {
	h := newHarness(t)
	h.s.ScriptShell = func(context.Context, string) (ScriptShell, error) {
		t.Error("asked for a shell")
		return ScriptShell{}, errors.New("no")
	}
	job := h.mustAdd(`{"name":"poll","scheduleType":"every","schedule":"10m","payload":{"agentTurn":"Tell me what is new"}}`)
	h.runNow(job)
	if s := h.sent(); len(s) != 1 || promptOf(s[0]) != "Tell me what is new" {
		t.Fatalf("sent %v", h.sentTypes())
	}
}
