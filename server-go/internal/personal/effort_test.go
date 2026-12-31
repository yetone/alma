package personal

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/chanops"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

const effortPersonalSchema = `
CREATE TABLE workspaces (id TEXT PRIMARY KEY, name TEXT, path TEXT, is_temporary INTEGER NOT NULL DEFAULT 0, project_config TEXT);
CREATE TABLE chat_threads (id TEXT PRIMARY KEY NOT NULL, title TEXT NOT NULL, model TEXT, tools TEXT, tools_compact_view INTEGER,
 prompt_app_id TEXT, workspace_id TEXT, artifact_workspace_id TEXT,
 is_generating INTEGER DEFAULT 0, is_favorited INTEGER DEFAULT 0, is_favorite_pinned INTEGER DEFAULT 0, favorite_pinned_order INTEGER,
 sidebar_pin_slot INTEGER, is_incognito INTEGER DEFAULT 0, enable_artifacts INTEGER DEFAULT 0, parent_thread_id TEXT,
 reasoning_effort TEXT DEFAULT 'medium', fast_mode INTEGER, skill_ids TEXT, metadata TEXT DEFAULT '{}', created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL);
`

func TestNodeHostCreateThreadAppliesEffortPrecedence(t *testing.T) {
	db := routetest.DB(t, effortPersonalSchema)
	for _, q := range []string{
		`INSERT INTO workspaces (id, name, path, is_temporary, project_config) VALUES ('ws-proj', 'Proj', '/p', 0, '{"defaultReasoningEffort":"xhigh"}')`,
		`INSERT INTO workspaces (id, name, path, is_temporary, project_config) VALUES ('ws-plain', 'Plain', '/q', 0, NULL)`,
		`INSERT INTO chat_threads (id, title, workspace_id, reasoning_effort, created_at, updated_at) VALUES ('main', 'Main', 'ws-plain', 'high', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z')`,
		`INSERT INTO app_settings VALUES ('default', '{"chat":{"newChatReasoningEffort":"low"}}')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}

	h := &NodeHost{
		DB: func() *sql.DB { return db },
		// Mirrors server.createThreadGo (inserting default 'medium' + metadata without projectId).
		GoCreateThread: func(ctx context.Context, title, model string, meta *jsonx.Object) (string, bool, error) {
			ws := "ws-plain"
			if pid, ok := meta.Val("projectId").(string); ok && pid != "" {
				ws = pid
			}
			md := jsonx.NewObject()
			for _, k := range meta.Keys() {
				if k != "projectId" {
					md.Set(k, meta.Val(k))
				}
			}
			up := jsonx.NewObject()
			up.Set("metadata", md)
			var id string
			err := threadshttp.WriteTx(ctx, db, func(tx *sql.Tx) error {
				var err error
				if id, err = chanops.CreateThreadTx(ctx, tx, title, model, ws, nil); err != nil {
					return err
				}
				_, err = threadshttp.UpdateThread(tx, id, up, false)
				return err
			})
			return id, err == nil, err
		},
	}

	readRow := func(id string) (effort, meta string) {
		t.Helper()
		if err := db.QueryRow(`SELECT reasoning_effort, metadata FROM chat_threads WHERE id = ?`, id).Scan(&effort, &meta); err != nil {
			t.Fatal(id, err)
		}
		return
	}
	ctx := context.Background()

	// 1. Omitted effort in plain workspace inherits chat.newChatReasoningEffort ("low").
	id1, err := h.CreateThread(ctx, "Work 1", "p:m", obj("personalRun", obj("runId", "r1", "kind", "dispatch", "parentThreadId", "main")))
	if err != nil {
		t.Fatal(err)
	}
	if eff, _ := readRow(id1); eff != "low" {
		t.Fatalf("work 1 effort = %q, want low", eff)
	}

	// 2. Project defaultReasoningEffort ("xhigh") wins over chat.newChatReasoningEffort ("low").
	id2, err := h.CreateThread(ctx, "Work 2", "p:m", obj("personalRun", obj("runId", "r2", "kind", "dispatch", "parentThreadId", "main"), "projectId", "ws-proj"))
	if err != nil {
		t.Fatal(err)
	}
	if eff, _ := readRow(id2); eff != "xhigh" {
		t.Fatalf("work 2 effort = %q, want xhigh", eff)
	}

	// 3. Explicit dispatch reasoningEffort ("max") wins over project default and is NOT stored in metadata.
	id3, err := h.CreateThread(ctx, "Work 3", "p:m", obj("personalRun", obj("runId", "r3", "kind", "dispatch", "parentThreadId", "main"), "projectId", "ws-proj", "reasoningEffort", "max"))
	if err != nil {
		t.Fatal(err)
	}
	eff3, md3 := readRow(id3)
	if eff3 != "max" {
		t.Fatalf("work 3 effort = %q, want max", eff3)
	}
	if md3 != `{"personalRun":{"runId":"r3","kind":"dispatch","parentThreadId":"main"}}` {
		t.Fatalf("work 3 metadata leaked reasoningEffort: %s", md3)
	}

	// 4. With chat.newChatReasoningEffort unset, inherits parent/main thread's effort ("high").
	if _, err := db.Exec(`UPDATE app_settings SET settings_data = '{"chat":{}}' WHERE id = 'default'`); err != nil {
		t.Fatal(err)
	}
	id4, err := h.CreateThread(ctx, "Work 4", "p:m", obj("personalRun", obj("runId", "r4", "kind", "inbound", "parentThreadId", "main")))
	if err != nil {
		t.Fatal(err)
	}
	if eff, _ := readRow(id4); eff != "high" {
		t.Fatalf("work 4 effort = %q, want high", eff)
	}
}

func TestPersonalDispatchDefaults(t *testing.T) {
	a, h, dir := newTurnAgent(t, `{"settings":{"threadId":"main"}}`)
	reg := router.New("")
	(&Service{Agent: a}).Register(reg)
	routetest.Obj(t, reg, "PUT", "/api/personal/settings", `{"backgroundModel":" p:deep:v2 "}`, 200)
	routetest.Obj(t, reg, "PUT", "/api/personal/settings", `{"backgroundReasoningEffort":" xhigh "}`, 200)
	settings := New(dir, h).Snapshot().Val("settings").(*jsonx.Object)
	if settings.Val("backgroundModel") != "p:deep:v2" || settings.Val("backgroundReasoningEffort") != "xhigh" {
		t.Fatalf("settings after reload: %s", jsonx.MarshalString(settings))
	}

	ctx := context.Background()
	for i, tc := range []struct {
		in            DispatchInput
		model, effort string
	}{
		{DispatchInput{}, "p:deep:v2", "xhigh"},
		{DispatchInput{Model: "other:m"}, "other:m", "xhigh"},
		{DispatchInput{ReasoningEffort: "off"}, "p:deep:v2", "off"},
		{DispatchInput{BotID: "bot"}, "p:m", ""},
		{DispatchInput{Origin: "webhook"}, "p:m", ""},
	} {
		tc.in.Task = "Research"
		if _, err := a.Dispatch(ctx, tc.in); err != nil {
			t.Fatal(err)
		}
		waitFor(t, h, func() bool { return len(h.turns) == i+1 })
		if !strings.Contains(h.turns[i], "|"+tc.model+"|") || h.turnEfforts[i] != tc.effort {
			t.Errorf("dispatch %+v: turn %s, effort %q", tc.in, h.turns[i], h.turnEfforts[i])
		}
		if strings.Contains(h.created[i], `"reasoningEffort"`) != (tc.effort != "") || !strings.Contains(h.created[i], tc.effort) {
			t.Errorf("dispatch %+v: created %s", tc.in, h.created[i])
		}
	}
}

func TestDispatchRoutePassesReasoningEffort(t *testing.T) {
	fh := &fakeHost{threads: map[string]bool{}}
	a := New(t.TempDir(), fh)
	svc := &Service{Agent: a}
	reg := router.New("")
	svc.Register(reg)

	routetest.Obj(t, reg, "POST", "/api/personal/dispatch", `{"title":"Deep","task":"Investigate","reasoningEffort":"xhigh"}`, 200)
	if len(fh.created) != 1 || fh.created[0] == "" {
		t.Fatalf("created = %v", fh.created)
	}
	if want := `"reasoningEffort":"xhigh"`; !containsStr(fh.created[0], want) {
		t.Fatalf("created meta = %s, want %s", fh.created[0], want)
	}

	routetest.Obj(t, reg, "POST", "/api/personal/dispatch", `{"title":"Alias","task":"Check","effort":"low"}`, 200)
	if len(fh.created) != 2 || !containsStr(fh.created[1], `"reasoningEffort":"low"`) {
		t.Fatalf("created alias meta = %v", fh.created)
	}

	// Invalid reasoningEffort on dispatch returns 400.
	routetest.Obj(t, reg, "POST", "/api/personal/dispatch", `{"title":"Bad","task":"Oops","effort":"bogus"}`, 400)
}

func TestSendRouteForwardsReasoningEffortAndWarnsOnSteer(t *testing.T) {
	fh := &fakeHost{threads: map[string]bool{}}
	a := New(t.TempDir(), fh)
	svc := &Service{Agent: a}
	reg := router.New("")
	svc.Register(reg)

	waitTurns := func(want int) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			fh.mu.Lock()
			n := len(fh.turnEfforts)
			fh.mu.Unlock()
			if n >= want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %d turns", want)
	}

	disp := routetest.Obj(t, reg, "POST", "/api/personal/dispatch", `{"title":"Deep","task":"Investigate","effort":"high"}`, 200)
	runID, _ := disp.Val("id").(string)
	waitTurns(1)
	fh.mu.Lock()
	if fh.turnEfforts[0] != "high" {
		fh.mu.Unlock()
		t.Fatalf("dispatch turn effort = %q, want high", fh.turnEfforts[0])
	}
	fh.mu.Unlock()

	// Idle send forwards reasoningEffort to StartTurn.
	resIdle := routetest.Obj(t, reg, "POST", "/api/personal/send", `{"runId":"`+runID+`","text":"Dig deeper","effort":"xhigh"}`, 200)
	if resIdle.Val("steered") != false {
		t.Fatalf("steered = %v, want false", resIdle.Val("steered"))
	}
	waitTurns(2)
	fh.mu.Lock()
	if fh.turnEfforts[1] != "xhigh" {
		fh.mu.Unlock()
		t.Fatalf("send turn effort = %q, want xhigh", fh.turnEfforts[1])
	}
	fh.mu.Unlock()

	// Steered send with explicit effort warns and clears turn effort.
	fh.mu.Lock()
	fh.generating = 1
	fh.mu.Unlock()
	resSteer := routetest.Obj(t, reg, "POST", "/api/personal/send", `{"runId":"`+runID+`","text":"Tweak mid-turn","reasoningEffort":"max"}`, 200)
	if resSteer.Val("steered") != true {
		t.Fatalf("steered = %v, want true", resSteer.Val("steered"))
	}
	if w, _ := resSteer.Val("warning").(string); !containsStr(w, "steered") {
		t.Fatalf("expected steer warning, got %q", w)
	}
	waitTurns(3)
	fh.mu.Lock()
	if fh.turnEfforts[2] != "" {
		fh.mu.Unlock()
		t.Fatalf("steered turn effort = %q, want empty", fh.turnEfforts[2])
	}
	fh.mu.Unlock()

	// Invalid effort on send returns 400.
	routetest.Obj(t, reg, "POST", "/api/personal/send", `{"runId":"`+runID+`","text":"Bad","effort":"bogus"}`, 400)
}

func containsStr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
