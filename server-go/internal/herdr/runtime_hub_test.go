package herdr

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestRuntimeHub(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	snap := jobj(t, `{"workspaces":[{"workspace_id":"w1","label":"app"}],
		"tabs":[{"tab_id":"w1:t1","workspace_id":"w1"}],
		"panes":[{"pane_id":"w1:p1","tab_id":"w1:t1","workspace_id":"w1","agent":"claude","cwd":"/code/app"},
		{"pane_id":"w1:p2","tab_id":"w1:t1","workspace_id":"w1","agent":null,"cwd":""}]}`)
	clock := newFakeClock()
	timers := &runtimeTimers{}
	b := &archiveBackend{fakeBackend: snapsClient(snap), answer: func(m string) (any, error) {
		switch m {
		case "tab.close":
			return nil, &RPCError{Code: "not_found", Message: "no tab"}
		case "pane.oops":
			return nil, errors.New("herdr went away")
		case "pane.quiet":
			return nil, nil
		}
		return obj("ok", true), nil
	}}
	r := NewRuntime(RuntimeOptions{
		DataDir:         dir,
		Old:             b,
		NoCore:          true,
		Hub:             HerdrHubOptions{Present: func(s string) bool { return s == hereSock }, Home: home, Clock: clock},
		Now:             func() float64 { return 1_800_000_000_000 },
		After:           timers.after,
		Every:           timers.everyMs,
		Getenv:          func(string) string { return "" },
		Home:            home,
		Lsof:            noLsof,
		ClaudeProcesses: noClaudes,
		ClaudeDirs:      func() []string { return nil },
		CodexHomes:      func() []string { return nil },
		Finders:         func(o SessionNamersOptions) SessionNamersOptions { return o },
	})
	r.Calls.Pause = func(int) {}
	r.Start()
	defer r.Stop()
	clock.Advance(2 * time.Second)
	r.Listener.Wait()
	b.calls()

	var follows bool
	hub := r.RuntimeHub(RuntimeHubOptions{
		Host:    func() any { return "Studio" },
		Follows: true,
		FollowerOf: func(thread string) (Follower, bool) {
			follows = true
			return Follower{ThreadID: "agent-" + thread}, thread == "t1"
		},
	})
	op := func(name, args string) string {
		t.Helper()
		var a *jsonx.Object
		if args != "" {
			a = jobj(t, args)
		}
		out, found, err := hub(context.Background(), name, a)
		if err != nil {
			return "error: " + err.Error()
		}
		if !found {
			return "not found"
		}
		return jsonx.MarshalString(out)
	}
	snapText := jsonx.MarshalString(jsonx.MarshalString(r.snapshot()))
	for _, c := range []struct{ op, args, want string }{
		{"state", "", `{"found":true,"online":true,"why":null}`},
		{"state", `{"snapshot":true,"followed":true,"host":true}`, `{"found":true,"online":true,"why":null,"snapshot":` + snapText + `,"followed":[],"host":"Studio"}`},
		{"snapshot", "", `{"found":true,"snapshot":` + snapText + `}`},
		{"call", `{"method":"pane.read","params":{"pane_id":"w1:p1"},"timeoutMs":3000}`, `{"found":true,"result":"{\"ok\":true}"}`},
		{"call", `{"method":"tab.close"}`, `{"found":true,"error":{"rpc":true,"code":"not_found","message":"no tab","text":"Error: no tab"}}`},
		{"call", `{"method":"pane.oops"}`, `{"found":true,"error":{"rpc":false,"code":null,"message":"herdr went away","text":"Error: herdr went away"}}`},
		{"call", `{"method":"pane.quiet"}`, `{"found":true}`},
		{"call", `{"method":""}`, "error: herdr: bad bridge request"},
		{"restarting", `{"pane":"w1:p1","on":"yes"}`, "error: herdr: bad bridge request"},
		{"watch", `{"watch":{"paneId":"w1:p1","threadId":"t1","task":"fix"}}`, "error: herdr: bad bridge request"},
		{"unwatch", `{}`, "error: herdr: bad bridge request"},
		{"follower", `{"thread":""}`, `{"found":true,"stops":true,"follower":null}`},
		{"follower", `{"thread":"t1"}`, `{"found":true,"stops":true,"follower":"agent-t1"}`},
		{"follower", `{"thread":"t2"}`, `{"found":true,"stops":true,"follower":null}`},
		{"attachments", `{"thread":"t1"}`, `{"found":true,"has":false}`},
		{"attachments", `{"thread":"t1","message":3}`, "error: herdr: bad bridge request"},
		{"activity", `{"token":"x","environment":"staging"}`, "error: herdr: bad bridge request"},
		{"activity-off", `{"token":3}`, "error: herdr: bad bridge request"},
		{"activity-off", "", `{"found":true}`},
		{"setup", `{"action":"state"}`, `{"found":true,"has":false}`},
		{"setup", `{"action":"wipe"}`, "error: herdr: bad bridge request"},
		{"windows", "", `{"found":true,"rows":null}`},
		{"local-panes", "", `{"found":true,"panes":[{"pane":"w1:p1","cwd":"/code/app"}]}`},
		{"local-cwd", `{"pane":"w1:p1"}`, `{"found":true,"cwd":"/code/app"}`},
		{"local-cwd", `{"pane":"w1:p2"}`, `{"found":true,"cwd":null}`},
		{"local-cwd", `{"pane":"gone"}`, `{"found":true,"cwd":null}`},
		{"chrome-open", `{"url":"https://example.invalid/"}`, `{"found":true,"connected":false}`},
		{"open-the-pod-bay-doors", "", "error: herdr: bad bridge request"},
	} {
		if got := op(c.op, c.args); got != c.want {
			t.Errorf("%s %s:\n got %s\nwant %s", c.op, c.args, got, c.want)
		}
	}
	if !follows {
		t.Error("followerOf never asked")
	}
	if got := b.calls(); got != "pane.read {\"pane_id\":\"w1:p1\"}\ntab.close {}\npane.oops {}\npane.quiet {}" {
		t.Errorf("calls:\n%s", got)
	}

	// restarting, watch and unwatch change the runtime.
	op("restarting", `{"pane":"w1:p1","on":true}`)
	if !r.Restarting("w1:p1") {
		t.Error("not restarting")
	}
	op("restarting", `{"pane":"w1:p1","on":false}`)
	if r.Restarting("w1:p1") {
		t.Error("still restarting")
	}
	if got := op("watch", `{"watch":{"paneId":"w1:p1","threadId":"t1","task":"fix","workspace":"app","workspaceId":"w1","agent":"claude"}}`); got != `{"found":true}` {
		t.Fatal(got)
	}
	if got := op("state", `{"followed":true}`); !strings.Contains(got, `"followed":["w1:p1"]`) {
		t.Errorf("after watch: %s", got)
	}
	op("unwatch", `{"pane":"w1:p1"}`)
	if got := op("state", `{"followed":true}`); !strings.Contains(got, `"followed":[]`) {
		t.Errorf("after unwatch: %s", got)
	}

	// Herdr Core's setup: herdr answers, so start needs no start.
	setup := &fakeMigSetup{binary: "/opt/hc", state: SetupState{Phase: "stopped"}}
	r.Setup = setup
	if got := op("setup", `{"action":"state"}`); got != `{"found":true,"has":true,"online":true,"state":"{\"phase\":\"stopped\"}"}` {
		t.Errorf("setup state: %s", got)
	}
	if got := op("setup", `{"action":"start"}`); got != `{"found":true,"has":true,"ok":true,"online":true,"state":"{\"phase\":\"stopped\"}"}` || setup.started != 0 {
		t.Errorf("setup start: %s (%d starts)", got, setup.started)
	}
	if got := op("setup", `{"action":"install"}`); got != `{"found":true,"has":true,"ok":false,"online":true,"state":"{\"phase\":\"stopped\"}"}` || setup.installs != 1 {
		t.Errorf("setup install: %s (%d installs)", got, setup.installs)
	}
	r.AgentSetup = NewAgentSetup(AgentSetupOptions{GOOS: "linux", Arch: "x64", Home: home, Env: []string{}})
	if got := op("setup", `{"action":"state"}`); !strings.Contains(got, `\"installable\":[\"claude\"`) {
		t.Errorf("setup with agents: %s", got)
	}

	// The helpers outside the herdr service.
	hub = r.RuntimeHub(RuntimeHubOptions{
		TurnAttachments: func(thread string, message *string) (any, error) {
			if message == nil {
				return nil, errors.New("no turn")
			}
			return []any{thread + "/" + *message}, nil
		},
		Windows: func() (any, error) { return []any{obj("app", "Finder")}, nil },
		ChromeOpen: func(url string) (any, bool, error) {
			if strings.HasSuffix(url, "bad") {
				return nil, false, errors.New("relay closed")
			}
			return 7, true, nil
		},
	})
	for _, c := range []struct{ op, args, want string }{
		{"attachments", `{"thread":"t1","message":"m1"}`, `{"found":true,"has":true,"attachments":["t1/m1"]}`},
		{"attachments", `{"thread":"t1"}`, `{"found":true,"has":true,"error":"no turn"}`},
		{"windows", "", `{"found":true,"rows":[{"app":"Finder"}]}`},
		{"chrome-open", `{"url":"https://example.invalid/"}`, `{"found":true,"connected":true,"tabId":7}`},
		{"chrome-open", `{"url":"https://example.invalid/bad"}`, `{"found":true,"error":"relay closed"}`},
		{"follower", `{"thread":"t1"}`, `{"found":true,"stops":false,"follower":null}`},
	} {
		if got := op(c.op, c.args); got != c.want {
			t.Errorf("%s %s:\n got %s\nwant %s", c.op, c.args, got, c.want)
		}
	}
}

func TestRuntimeHubMirrorsNode(t *testing.T) {
	bridge := readNodeSource(t, "../go-b88-bridge.ts")
	for _, line := range []string{
		"const out: Record<string, unknown> = { found: true, online: svc.online(), why: svc.whyOffline() };",
		"if (b.snapshot === true) out.snapshot = JSON.stringify(svc.snapshot() ?? null);",
		"return res.json({ found: true, ...(result === undefined ? {} : { result: JSON.stringify(result) }) });",
		"error: { rpc, code: rpc ? err.code : null, message: message(err), text: String(err) },",
		"const keys = ['paneId', 'threadId', 'task', 'workspace', 'workspaceId', 'agent'] as const;",
		"return res.json({ found: true, stops: svc.follows(), follower: b.thread ? svc.followerOf(b.thread) : null });",
		"if (!svc.turnAttachments) return res.json({ found: true, has: false });",
		"if (b.action === 'install') out.ok = await setup.install();\n                if (b.action === 'start') out.ok = await setup.start();\n                out.online = svc.online();\n                out.state = JSON.stringify(setup.state());",
		"return res.json({ found: true, rows: rows ?? null });",
		"return res.json(opened ? { found: true, connected: true, tabId: opened.tabId } : { found: true, connected: false });",
	} {
		if !strings.Contains(bridge, line) {
			t.Errorf("go-b88-bridge.ts no longer has %q", line)
		}
	}
	src := readNodeSource(t, "index.ts")
	for _, line := range []string{
		"followed: () => svc.watches.all().map(w => w.paneId),",
		"followerOf: (thread: string) => (options.onTaskStopped ? (options.followerOf?.(thread) ?? null) : null),",
		"svc.activity.register({ token, environment }, svc.hub.currentSnapshot());\n            svc.nameActivityTurns(svc.hub.currentSnapshot());",
		"install: async () => (await svc.setup!.install()) && (await svc.waitOnline()),",
		"start: () => svc.ensureOnline(),",
		"if (this.hub.isOnline() || (await this.hub.check())) return true;\n        if (!this.setup?.binary()) return false;\n        if (!(await this.setup.start())) return false;\n        return this.waitOnline();",
		"return { ...st, ...(agents.length ? { agents } : {}), installable: this.agentSetup.installable() };",
		".filter(p => p.cwd && !this.remoteAddress(p.pane_id))\n            .map(p => {",
		"const active = this.lastActiveMinute(p.pane_id);",
		"return this.remoteAddress(paneId) ? null : this.cwdOf(paneId);",
		"for (let i = 0; i < 30; i++) {\n            if (await this.hub.check()) return true;\n            await new Promise(r => setTimeout(r, 500));",
	} {
		if !strings.Contains(src, line) {
			t.Errorf("index.ts no longer has %q", line)
		}
	}
}
