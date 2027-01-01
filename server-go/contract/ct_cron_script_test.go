//go:build contract

package contract

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/mockllm"
)

// A job's script decides each run: 2 skips it and 3 fails it with no model
// call and no thread, 0 runs it with the script's output in the prompt. The
// same in both servers.
func TestCtCronScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a sh script")
	}
	c := newClient(t)
	cronReady(t, c)
	llm := ctLLM(t)
	_, model := ctProvider(t, c, llm, "custom")
	marker := uniq("cron-script")
	llm.On(mockllm.MatchUserText(marker), mockllm.Reply{Text: "read it " + marker})
	calls := func() (n int) {
		for _, r := range llm.Requests() {
			if strings.Contains(fmt.Sprint(r), marker) {
				n++
			}
		}
		return n
	}
	dir := t.TempDir()
	// route: POST /api/cron/jobs
	j := ctCronJob(t, c, map[string]any{
		"name": uniq("ct cron script"), "scheduleType": "every", "schedule": "12h",
		"payload": map[string]any{
			"agentTurn": "please " + marker, "model": model,
			"script": `echo "found $(pwd)"; echo "says no" >&2; exit "$(cat code)"`, "scriptCwd": dir, "scriptTimeoutSeconds": 20,
		},
	})
	id := str(j["id"])
	n := 0
	run := func(code string) map[string]any {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "code"), []byte(code), 0o600); err != nil {
			t.Fatal(err)
		}
		// route: POST /api/cron/jobs/:id/run
		c.post("/api/cron/jobs/"+esc(id)+"/run", nil).Want(200)
		n++
		var got map[string]any
		eventually(t, 60*time.Second, "the run with exit code "+code, func() bool {
			// route: GET /api/cron/jobs/:id/runs
			runs := c.get("/api/cron/jobs/" + esc(id) + "/runs").Want(200).Arr()
			if len(runs) != n || dig(runs, 0, "completedAt") == nil {
				return false
			}
			got = runs[0].(map[string]any)
			return true
		})
		assertShape(t, "run with exit code "+code, got, cronRunShape)
		return got
	}

	if r := run("2"); r["error"] != "[Delivery Skipped] The script found nothing new (it wrote: says no)" || r["result"] != nil || r["threadId"] != nil {
		t.Fatalf("skipped run: %v", r)
	}
	if r := run("3"); r["error"] != "Script failed: it exited with code 3: says no" || r["result"] != nil || r["threadId"] != nil {
		t.Fatalf("failed run: %v", r)
	}
	// route: GET /api/cron/jobs/:id
	if job := c.get("/api/cron/jobs/" + esc(id)).Want(200).Obj(); dig(job, "scriptFailure", "since") == nil {
		t.Fatalf("a failing script's job: %v", job)
	}
	if k := calls(); k != 0 {
		t.Fatalf("%d model calls before the script found anything", k)
	}

	r := run("0")
	if r["error"] != nil || !strings.Contains(str(r["result"]), "read it "+marker) {
		t.Fatalf("run after the script: %v", r)
	}
	if calls() == 0 {
		t.Fatal("no model call after exit code 0")
	}
	tid := str(r["threadId"])
	t.Cleanup(func() { c.del("/api/threads/" + esc(tid)) })
	// route: GET /api/threads/:id/messages
	msgs := c.get("/api/threads/" + esc(tid) + "/messages").Want(200).Arr()
	p := str(dig(msgs, 0, "message", "parts", 0, "text"))
	if !strings.Contains(p, "please "+marker+"\n\n[System: This task's script ran first") || !strings.Contains(p, ">\nfound /") || strings.Contains(p, "says no") {
		t.Fatalf("prompt after the script: %q", p)
	}

	// An edit that does not name the script keeps it; null takes it away.
	// route: PUT /api/cron/jobs/:id
	up := c.put("/api/cron/jobs/"+esc(id), map[string]any{"payload": map[string]any{"agentTurn": "other"}}).Want(200).Obj()
	if dig(up, "payload", "script") == nil || dig(up, "payload", "scriptTimeoutSeconds") != 20.0 || up["scriptFailure"] != nil {
		t.Fatalf("edited job: %v", up)
	}
	up = c.put("/api/cron/jobs/"+esc(id), map[string]any{"payload": map[string]any{"script": nil}}).Want(200).Obj()
	for _, k := range []string{"script", "scriptTimeoutSeconds", "scriptCwd"} {
		if _, ok := up["payload"].(map[string]any)[k]; ok {
			t.Fatalf("%s after the script was removed: %v", k, up["payload"])
		}
	}
	c.post("/api/cron/jobs", map[string]any{
		"name": "ct bad script", "scheduleType": "every", "schedule": "1h",
		"payload": map[string]any{"agentTurn": "x", "script": "true", "scriptCwd": "not/full"},
	}).Want(400)
}
