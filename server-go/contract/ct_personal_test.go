//go:build contract

package contract

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/mockllm"
)

// The personal agent keeps one state (settings, main conversation, runs)
// for the whole server. Tests restore the settings they change; runs
// accumulate, so tests find their own by id.

var personalSettingsShape = obj{
	"threadId": "string|null", "reportResults": "bool", "proactive": "bool",
	"backgroundModel": "string|null", "backgroundReasoningEffort": "string|null",
	"permissions":    obj{"web": "string", "browser": "string", "files": "string", "send": "string", "spend": "string"},
	"dailyBudgetUsd": "number|null",
	"routing":        obj{"email": "bool", "telegram": "bool", "notifications": "bool", "mutedApps": arr{"string"}, "ignoreFrom": arr{"string"}, "onlyFrom": arr{"string"}, "mutedChats": arr{"string"}, "autoHandle": "bool"},
	"ackReaction":    "string|null",
}

var personalOverviewShape = obj{
	"threadId": "string|null", "settings": personalSettingsShape,
	"today":   obj{"spentUsd": "number", "budgetUsd": "number|null", "over": "bool"},
	"running": "number", "pendingApprovals": "number", "notifications": "any",
}

var personalRunShape = obj{
	"id": "string", "kind": "string", "title": "string", "status": "string", "source": "string",
	"startedAt": "string", "costUsd": "number", "threadId?": "string", "completedAt?": "string", "summary?": "string",
}

// ctPersonalSettings patches the personal agent's settings and restores
// them when the test ends.
func ctPersonalSettings(t *testing.T, c *ctClient, patch map[string]any) map[string]any {
	t.Helper()
	orig := c.get("/api/personal").Want(200).Obj()["settings"]
	t.Cleanup(func() { c.put("/api/personal/settings", orig) })
	return c.put("/api/personal/settings", patch).Want(200).Obj()
}

// ctPersonalMain makes a new thread the personal agent's main conversation.
// Proactive is turned off first (it would add a "Check in" routine), and
// when the test ends the thread is deleted, then the settings restored.
func ctPersonalMain(t *testing.T, c *ctClient) string {
	t.Helper()
	ctPersonalSettings(t, c, map[string]any{"proactive": false})
	th := ctThread(t, c, nil)
	id := str(th["id"])
	ov := c.put("/api/personal/main", map[string]any{"threadId": id}).Want(200).Obj()
	if ov["threadId"] != id {
		t.Fatalf("PUT /api/personal/main: threadId = %v, want %s", ov["threadId"], id)
	}
	return id
}

func TestCtPersonalOverviewAndSettings(t *testing.T) {
	c := newClient(t)
	// route: GET /api/personal
	ov := c.get("/api/personal").Want(200).Obj()
	assertShape(t, "overview", ov, personalOverviewShape)

	// route: PUT /api/personal/settings
	got := ctPersonalSettings(t, c, map[string]any{
		"proactive":      false,
		"reportResults":  false,
		"permissions":    map[string]any{"send": "never", "web": "bogus"},
		"routing":        map[string]any{"mutedApps": []any{" com.x ", "com.x", "", 3}, "email": false},
		"dailyBudgetUsd": 2.5,
		"ackReaction":    "",
		"threadId":       "ignored",
	})
	assertShape(t, "PUT settings", got, personalOverviewShape)
	before := ov["settings"].(map[string]any)
	assertShape(t, "PUT settings", got["settings"], obj{
		"proactive": false, "reportResults": false, "dailyBudgetUsd": 2.5, "ackReaction": nil,
		// A patch merges into permissions and routing; a bad value keeps the old one.
		"permissions": obj{"send": "never", "web": dig(before, "permissions", "web"), "browser": dig(before, "permissions", "browser")},
		"routing":     obj{"mutedApps": arr{"com.x"}, "email": false, "telegram": dig(before, "routing", "telegram")},
		// threadId is set only through PUT /api/personal/main.
		"threadId": dig(before, "threadId"),
	})
	assertShape(t, "today", got["today"], obj{"budgetUsd": 2.5})

	// No budget at all; a negative budget keeps the default.
	assertShape(t, "budget null", c.put("/api/personal/settings", map[string]any{"dailyBudgetUsd": nil}).Want(200).Obj(),
		obj{"settings": obj{"dailyBudgetUsd": nil}, "today": obj{"budgetUsd": nil, "over": false}})
	assertShape(t, "budget negative", c.put("/api/personal/settings", map[string]any{"dailyBudgetUsd": -1}).Want(200).Obj(),
		obj{"settings": obj{"dailyBudgetUsd": 5.0}})
	assertShape(t, "GET after PUT", c.get("/api/personal").Want(200).Obj(), obj{"settings": obj{"permissions": obj{"send": "never"}}})
}

func TestCtPersonalMainThread(t *testing.T) {
	c := newClient(t)
	// route: PUT /api/personal/main
	assertShape(t, "main no id", c.put("/api/personal/main", map[string]any{}).Want(400).Obj(), obj{"error": "threadId is required"})
	assertShape(t, "main bad id", c.put("/api/personal/main", map[string]any{"threadId": 4}).Want(400).Obj(), obj{"error": "threadId is required"})
	assertShape(t, "main unknown", c.put("/api/personal/main", map[string]any{"threadId": uniq("nothread")}).Want(404).Obj(), obj{"error": "Thread not found"})

	ctPersonalSettings(t, c, map[string]any{"proactive": false})
	th := c.post("/api/threads", map[string]any{"title": uniq("ct main")}).Want(200, 201).Obj()
	id := str(th["id"])
	t.Cleanup(func() { c.del("/api/threads/" + esc(id)) })
	ov := c.put("/api/personal/main", map[string]any{"threadId": id}).Want(200).Obj()
	assertShape(t, "main", ov, personalOverviewShape)
	assertShape(t, "main", ov, obj{"threadId": id, "settings": obj{"threadId": id}})
	assertShape(t, "GET main", c.get("/api/personal").Want(200).Obj(), obj{"threadId": id})

	// A deleted main conversation is no main conversation.
	c.del("/api/threads/"+esc(id)).Want(200, 204)
	assertShape(t, "main deleted", c.get("/api/personal").Want(200).Obj(), obj{"threadId": nil})
}

// A new main conversation keeps the one it replaced reachable (Lifesign).
func TestCtPersonalPastMain(t *testing.T) {
	c := newClient(t)
	first := ctPersonalMain(t, c)
	second := ctPersonalMain(t, c)
	// route: GET /api/personal/past
	got := c.get("/api/personal/past").Want(200).Obj()
	assertShape(t, "past", got, obj{"threads": arr{obj{"threadId": "string", "until": "string", "title": "string"}}})
	threads, _ := got["threads"].([]any)
	if len(threads) == 0 || dig(threads[0].(map[string]any), "threadId") != first {
		t.Fatalf("past: newest first should be %s: %v", first, got)
	}
	// The title is the thread's own (the host's threadMetadata read).
	if want := dig(c.get("/api/threads/"+esc(first)).Want(200).Obj(), "title"); dig(threads[0].(map[string]any), "title") != want {
		t.Fatalf("past title: %v, want %v", threads[0], want)
	}
	// Made main again, it leaves the list and the one it replaces joins it.
	c.put("/api/personal/main", map[string]any{"threadId": first}).Want(200)
	threads, _ = c.get("/api/personal/past").Want(200).Obj()["threads"].([]any)
	if len(threads) == 0 || dig(threads[0].(map[string]any), "threadId") != second {
		t.Fatalf("past after switching back: %v", threads)
	}
	for _, p := range threads {
		if dig(p.(map[string]any), "threadId") == first {
			t.Fatalf("the main conversation is listed as past: %v", threads)
		}
	}
}

func TestCtPersonalInbound(t *testing.T) {
	c := newClient(t)
	// No triage model: the fallback rules decide, the same every time.
	ctPatchSettings(t, c, map[string]any{"toolModel": map[string]any{"model": "ct-none:none"}})
	main := ctPersonalMain(t, c)

	// route: POST /api/personal/inbound
	assertShape(t, "inbound empty", c.post("/api/personal/inbound", map[string]any{"text": "   "}).Want(400).Obj(), obj{"error": "text is required"})
	assertShape(t, "inbound none", c.post("/api/personal/inbound", map[string]any{}).Want(400).Obj(), obj{"error": "text is required"})

	from := uniq("bob")
	text := "Lunch tomorrow? " + uniq("note")
	out := c.post("/api/personal/inbound", map[string]any{"text": text, "from": from}).Want(200).Obj()
	assertShape(t, "inbound notify", out, obj{
		"run":      personalRunShape,
		"decision": obj{"action": "notify", "interrupt": false, "summary": "string", "reason": "no triage model"},
	})
	assertShape(t, "inbound run", out["run"], obj{
		"kind": "inbound", "status": "done", "source": "routed", "title": "External from " + from,
		"inbound": obj{"source": "external", "from": from, "action": "notify", "interrupt": false, "reason": "no triage model"},
	})
	runID := str(dig(out, "run", "id"))

	// It is told in the main conversation, as an assistant message.
	eventually(t, 5*time.Second, "inbound notice in the main thread", func() bool {
		for _, m := range c.get("/api/threads/" + esc(main) + "/messages").Want(200).Arr() {
			txt := str(dig(m, "message", "parts", 0, "text"))
			if strings.HasPrefix(txt, "**External from "+from+":**") && dig(m, "message", "role") == "assistant" {
				return true
			}
		}
		return false
	})

	// route: GET /api/personal/runs/:id
	assertShape(t, "run by id", c.get("/api/personal/runs/"+esc(runID)).Want(200).Obj(), obj{"id": runID, "kind": "inbound"})
	// An id prefix finds it too.
	assertShape(t, "run by prefix", c.get("/api/personal/runs/"+esc(runID[:len(runID)-2])).Want(200).Obj(), obj{"kind": "string"})
	assertShape(t, "run unknown", c.get("/api/personal/runs/"+esc(uniq("zz-norun"))).Want(404).Obj(), obj{"error": "No such run"})

	// Automated senders are ignored, and still listed.
	auto := c.post("/api/personal/inbound", map[string]any{"text": "Weekly digest", "from": "no-reply@example.com", "subject": "Digest " + uniq("s")}).Want(200).Obj()
	assertShape(t, "inbound automated", auto, obj{
		"decision": obj{"action": "ignore", "reason": "looks automated"},
		"run":      obj{"status": "done", "summary": "string"},
	})
	if !strings.HasPrefix(str(dig(auto, "run", "summary")), "Ignored: ") {
		t.Fatalf("ignored run summary = %v", dig(auto, "run", "summary"))
	}
	c.get("/api/personal/runs/" + esc(str(dig(auto, "run", "id")))).Want(200)

	// A Mac notification without a model: ignored and not even listed.
	note := c.post("/api/personal/inbound", map[string]any{"source": "notification", "from": "Chrome", "text": "Download finished"}).Want(200).Obj()
	assertShape(t, "inbound notification", note, obj{
		"decision": obj{"action": "ignore", "reason": "already shown on the Mac"},
		"run":      obj{"title": "Chrome", "inbound": obj{"source": "notification"}},
	})
	c.get("/api/personal/runs/" + esc(str(dig(note, "run", "id")))).Want(404)

	// route: GET /api/personal/runs
	runs := c.get("/api/personal/runs").Want(200).Obj()
	assertShape(t, "runs", runs, obj{"runs": arr{personalRunShape}, "approvals": "array", "herdrChats": "array"})
	if dig(runs, "runs", 0, "id") != dig(auto, "run", "id") {
		t.Fatalf("runs are not newest first: first is %v", dig(runs, "runs", 0))
	}
	inb := c.get("/api/personal/runs?kind=inbound&limit=2").Want(200).Obj()
	if n := len(inb["runs"].([]any)); n != 2 {
		t.Fatalf("runs?kind=inbound&limit=2: %d runs", n)
	}
	for _, r := range inb["runs"].([]any) {
		if dig(r, "kind") != "inbound" {
			t.Fatalf("runs?kind=inbound returned %v", r)
		}
	}
	rd := c.get("/api/personal/runs?kind=dispatch").Want(200).Obj()
	assertShape(t, "runs kind dispatch", rd, obj{"runs": "array"})
	ctEmpty(t, "runs?kind herdrChats", rd["herdrChats"])
}

func TestCtPersonalApprovals(t *testing.T) {
	c := newClient(t)
	// route: GET /api/personal/approvals
	assertShape(t, "approvals", c.get("/api/personal/approvals").Want(200).Obj(), obj{"approvals": "array"})
	// route: POST /api/personal/approvals/:id
	for _, d := range []any{nil, "maybe", true} {
		assertShape(t, "approval bad decision", c.post("/api/personal/approvals/"+esc(uniq("ap")), map[string]any{"decision": d}).Want(400).Obj(),
			obj{"error": `decision must be "approve" or "deny"`})
	}
	assertShape(t, "approval unknown", c.post("/api/personal/approvals/"+esc(uniq("ap")), map[string]any{"decision": "deny"}).Want(404).Obj(),
		obj{"error": "No such request"})
}

func TestCtPersonalDispatchAndProgress(t *testing.T) {
	c := newClient(t)
	// route: POST /api/personal/dispatch
	assertShape(t, "dispatch no task", c.post("/api/personal/dispatch", map[string]any{"task": "  "}).Want(400).Obj(), obj{"error": "task is required"})
	ctPersonalSettings(t, c, map[string]any{"dailyBudgetUsd": 0})
	r := c.post("/api/personal/dispatch", map[string]any{"task": "anything"}).Want(402).Obj()
	if !strings.HasPrefix(str(r["error"]), "Daily background budget ($0.00) reached") {
		t.Fatalf("dispatch over budget: %v", r)
	}
	llm := ctLLM(t)
	model := b5Provider(t, c, llm, "custom", map[string]any{"apiFormat": "openai-chat"},
		map[string]any{"capabilityOverrides": map[string]any{"functionCalling": true, "reasoning": true}})
	c.put("/api/personal/settings", map[string]any{"dailyBudgetUsd": nil, "backgroundModel": model, "backgroundReasoningEffort": "high"}).Want(200)

	// route: POST /api/personal/progress
	assertShape(t, "progress no thread", c.post("/api/personal/progress", map[string]any{"text": "x"}).Want(400).Obj(),
		obj{"error": "threadId is required (run this inside a background run)"})
	assertShape(t, "progress not a run", c.post("/api/personal/progress", map[string]any{"threadId": uniq("t"), "text": "x"}).Want(404).Obj(),
		obj{"error": "This thread is not a running background run"})

	task := "Find the options " + uniq("task")
	// Slow enough that the run is still going when progress is reported.
	llm.On(mockllm.MatchUserText(task), mockllm.Reply{Text: "Done: three options found, all fine.", ChunkSize: 2, Delay: 150 * time.Millisecond})
	title := uniq("ct dispatch")
	run := c.post("/api/personal/dispatch", map[string]any{"task": task, "title": title}).Want(200).Obj()
	assertShape(t, "dispatch", run, personalRunShape)
	assertShape(t, "dispatch", run, obj{"kind": "dispatch", "status": "running", "title": title, "source": "dispatch", "threadId": "string"})
	runID, thread := str(run["id"]), str(run["threadId"])
	t.Cleanup(func() { c.del("/api/threads/" + esc(thread)) })

	// The run's thread exists and is marked as the run's.
	th := c.get("/api/threads/" + esc(thread)).Want(200).Obj()
	assertShape(t, "run thread", th, obj{"model": model, "reasoningEffort": "high", "metadata": obj{"personalRun": obj{"runId": runID, "kind": "dispatch"}}})
	req, ok := llm.WaitFor(10*time.Second, mockllm.MatchUserText(task))
	if !ok {
		t.Fatalf("the dispatched turn never reached the model")
	}
	assertShape(t, "dispatch request", req.JSON, obj{"model": "mock-custom", "reasoning_effort": "high"})

	assertShape(t, "progress empty", c.post("/api/personal/progress", map[string]any{"threadId": thread, "text": " \n "}).Want(400).Obj(),
		obj{"error": "text is required"})
	prog := c.post("/api/personal/progress", map[string]any{"threadId": thread, "text": "Found  two\noptions"}).Want(200).Obj()
	assertShape(t, "progress", prog, obj{"id": runID, "status": "running", "milestone": "Found two options", "milestoneAt": "string"})
	assertShape(t, "overview running", c.get("/api/personal").Want(200).Obj(), obj{"running": "number"})

	var done map[string]any
	eventually(t, 30*time.Second, "dispatch run done", func() bool {
		done = c.get("/api/personal/runs/" + esc(runID)).Want(200).Obj()
		return done["status"] != "running" && done["status"] != "waiting"
	})
	assertShape(t, "run done", done, obj{"status": "done", "completedAt": "string", "milestone": "Found two options"})
	// Over: it takes no more progress.
	c.post("/api/personal/progress", map[string]any{"threadId": thread, "text": "late"}).Want(404)
	disp := c.get("/api/personal/runs?kind=dispatch").Want(200).Obj()
	if dig(disp, "runs", 0, "id") != runID {
		t.Fatalf("runs?kind=dispatch: newest is %v, want %s", dig(disp, "runs", 0, "id"), runID)
	}
}

func TestCtPersonalNotifications(t *testing.T) {
	c := newClient(t)
	// route: POST /api/personal/notifications/check
	assertShape(t, "check", c.post("/api/personal/notifications/check", nil).Want(200).Obj(), personalOverviewShape)
	// route: POST /api/personal/notifications/open-access
	if runtime.GOOS == "darwin" {
		// Headless, opening System Settings is a logged no-op.
		assertShape(t, "open-access", c.post("/api/personal/notifications/open-access", nil).Want(200).Obj(), obj{"ok": true})
	} else {
		assertShape(t, "open-access", c.post("/api/personal/notifications/open-access", nil).Want(400).Obj(), obj{"error": "Only on macOS"})
	}
}
