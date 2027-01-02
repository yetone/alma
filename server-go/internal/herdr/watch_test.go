package herdr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func watchesJS(ws []*jsonx.Object) []any {
	out := make([]any, len(ws))
	for i, w := range ws {
		out[i] = w
	}
	return out
}

// watchOrNull is a watch or nil as JSON (a nil *Object would print as {}).
func watchOrNull(w *jsonx.Object) any {
	if w == nil {
		return nil
	}
	return w
}

func runWatchOps(t *testing.T, c *jsonx.Object) any {
	file := ""
	if c.Val("noFile") != true {
		file = filepath.Join(t.TempDir(), "watches.json")
		if init, ok := c.Val("initial").(string); ok {
			if err := os.WriteFile(file, []byte(init), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	now := c.Val("start").(float64)
	changes := 0.0
	make := func() *TaskWatches { return NewTaskWatches(file, func() float64 { return now }, func() { changes++ }) }
	ws := make()
	out := []any{}
	for _, opV := range asList(c.Val("ops")) {
		op := objOf(opV)
		pane := strVal(op, "pane")
		var r any
		switch strVal(op, "op") {
		case "watch":
			ws.Watch(objOf(op.Val("w")).Clone())
		case "all":
			r = watchesJS(ws.All())
		case "active":
			ws.Active(pane)
		case "idle":
			ms := float64(StallMS)
			if v, ok := op.Val("ms").(float64); ok {
				ms = v
			}
			r = watchesJS(ws.Idle(ms))
		case "postpone":
			ws.Postpone(pane)
		case "checkedOn":
			r = watchOrNull(ws.CheckedOn(pane))
		case "get":
			r = watchOrNull(ws.Get(pane))
		case "stopped":
			r = watchOrNull(ws.Stopped(pane))
		case "unwatch":
			ws.Unwatch(pane)
		case "keepOnly":
			keep := map[string]bool{}
			for _, p := range asList(op.Val("panes")) {
				keep[p.(string)] = true
			}
			ws.KeepOnly(keep)
		case "tick":
			now += op.Val("ms").(float64)
		case "reload":
			ws = make()
		}
		var fileText any
		if file != "" {
			if b, err := os.ReadFile(file); err == nil {
				fileText = string(b)
			}
		}
		// Round-trip r, as the TypeScript snapshots it at once.
		if r != nil {
			v, err := jsonx.Parse([]byte(jsonx.MarshalString(r)))
			if err != nil {
				t.Fatal(err)
			}
			r = v
		}
		out = append(out, obj("op", op.Val("op"), "r", r, "changes", changes, "file", fileText))
	}
	return out
}

func runWatchCase(t *testing.T, c *jsonx.Object) any {
	switch strVal(c, "kind") {
	case "transport":
		reply, _ := c.Val("reply").(string)
		return orNull(RetryableTransportError(reply))
	case "retries":
		var r TransportRetries
		out := []any{}
		for _, s := range asList(c.Val("steps")) {
			pair := asList(s)
			pane := pair[0].(string)
			reply, _ := pair[1].(string)
			var step any
			if st := r.OnStop(pane, reply); st != nil {
				step = st.JS()
			}
			out = append(out, obj("step", step, "attempts", float64(r.Attempts(pane))))
		}
		return out
	case "isStop":
		return IsStop(strVal(c, "from"), strVal(c, "to"))
	case "watches":
		return runWatchOps(t, c)
	case "followed":
		var ws []*jsonx.Object
		for _, w := range asList(c.Val("watches")) {
			ws = append(ws, objOf(w))
		}
		out, err := FollowedChats(ws, c.Val("snapshot"), c.Val("online") == true)
		if err != nil {
			t.Fatal(err)
		}
		return watchesJS(out)
	case "items":
		items := asList(c.Val("items"))
		q, qok := PendingQuestion(items)
		return obj("waitsOnItself", WaitsOnItself(items, c.Val("now").(float64)), "lastReply", orNull(LastReply(items)),
			"waitsOnAnswer", WaitsOnAnswer(items), "pendingQuestion", orNull(q, qok))
	case "prompt":
		if p := parsePrompt(strVal(c, "screen")); p != nil {
			return promptText(p)
		}
		return nil
	case "brief":
		s := objOf(c.Val("stop"))
		stop := TaskStop{Watch: objOf(s.Val("watch")), Status: strVal(s, "status")}
		stop.LastReply, _ = s.Val("lastReply").(string)
		stop.Question, _ = s.Val("question").(string)
		if sc, _ := s.Val("screen").(string); sc != "" {
			stop.Prompt = parsePrompt(sc)
		}
		if m, ok := s.Val("idleMinutes").(float64); ok {
			stop.IdleMinutes = &m
		}
		if e := objOf(s.Val("transportError")); e != nil {
			stop.TransportError = &TransportFailure{Error: strVal(e, "error"), Retries: int(e.Val("retries").(float64))}
		}
		return StopBrief(stop)
	}
	t.Fatalf("unknown kind %v", c.Val("kind"))
	return nil
}

func TestRetargetWatches(t *testing.T) {
	file := filepath.Join(t.TempDir(), "task-watches.json")
	now := func() float64 { return 1000 }
	changes := 0
	ws := NewTaskWatches(file, now, func() { changes++ })
	for _, id := range []string{"a", "b", "c"} {
		w := jsonx.NewObject()
		w.Set("paneId", id)
		w.Set("threadId", "old")
		if id == "c" {
			w.Set("threadId", "other")
		}
		w.Set("task", "fix")
		ws.Watch(w)
	}
	ws.Stopped("a")
	changes = 0
	ws.Retarget("old", "")
	ws.Retarget("old", "old")
	ws.Retarget("old", "new")
	ws.Retarget("old", "new")
	saved := NewTaskWatches(file, now, nil)
	if changes != 1 || saved.Get("a").Val("stops") != 1.0 || saved.Get("a").Val("threadId") != "new" || saved.Get("b").Val("threadId") != "new" || saved.Get("c").Val("threadId") != "other" {
		t.Fatalf("changes=%d watches=%v", changes, saved.All())
	}
}

// TestWatchGolden: watch.go answers as watch.ts does
// (electron/herdr/watch.golden.test.ts).
func TestWatchGolden(t *testing.T) {
	cases, golden := goldenCases(t, "watch")
	for i, c := range cases {
		got := jsonx.MarshalString(obj("name", c.Val("name"), "out", runWatchCase(t, c)))
		if got != golden[i] {
			t.Errorf("case %d %v:\n go: %s\n ts: %s", i, c.Val("name"), got, golden[i])
		}
	}
}

// TestTaskWatchesConcurrent: the store takes calls from many goroutines,
// and onChange runs outside its lock (it may read the store).
func TestTaskWatchesConcurrent(t *testing.T) {
	var ws *TaskWatches
	ws = NewTaskWatches(filepath.Join(t.TempDir(), "w.json"), func() float64 { return 1000 }, func() { ws.All() })
	done := make(chan bool)
	for g := 0; g < 8; g++ {
		go func(g int) {
			defer func() { done <- true }()
			for i := 0; i < 50; i++ {
				pane := []string{"p1", "p2", "p3"}[(g+i)%3]
				ws.Watch(obj("paneId", pane, "threadId", "t", "task", "x", "workspace", "w", "agent", "claude"))
				ws.Stopped(pane)
				ws.Idle(0)
				ws.KeepOnly(map[string]bool{"p1": true, "p2": true})
			}
		}(g)
	}
	for g := 0; g < 8; g++ {
		<-done
	}
	for _, w := range ws.All() {
		if p := strVal(w, "paneId"); p == "p3" {
			t.Errorf("p3 kept after KeepOnly")
		}
	}
}

// TestWatchMirrorsNode: the parts of watch.ts this port follows.
func TestWatchMirrorsNode(t *testing.T) {
	src := readNodeSource(t, "watch.ts")
	for _, want := range []string{
		"export const TRANSPORT_RETRY_DELAYS_MS = [2_000, 5_000, 15_000, 30_000, 60_000] as const;",
		"export const MAX_STOPS = 20;",
		"const MAX_AGE_MS = 3 * 24 * 60 * 60 * 1000;",
		"export const STALL_MS = 30 * 60 * 1000;",
		"const TASK_HEAD = 3_000;",
		"export const SETTLE_MS = 4_000;",
		"export const OWN_WAIT_MS = 6 * 60 * 60 * 1000;",
		"const WAKEUP_SLACK_MS = 10 * 60 * 1000;",
		"prev.task = keepTask(`${prev.task}\\n\\n[Later sent to it:]\\n${w.task}`);",
		"this.watches.set(w.paneId, { ...w, task: keepTask(w.task), stops: 0, startedAt: now, activeAt: now });",
		"if (w.stops >= MAX_STOPS) this.watches.delete(paneId);",
		"return now < at + Math.min(delay * 1000, OWN_WAIT_MS) + WAKEUP_SLACK_MS;",
		"return out.sort((a, b) => b.activeAt.localeCompare(a.activeAt));",
		"if (w.stops >= MAX_STOPS - 1) lines.push('', 'This chat has stopped many times; unless the next step is obvious, ask the user (4) instead.');",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("watch.ts no longer has %q", want)
		}
	}
	if !strings.Contains(src, "export const DONE_MEANS =\n    '"+DoneMeans+"';") {
		t.Errorf("watch.ts DONE_MEANS changed")
	}
}
