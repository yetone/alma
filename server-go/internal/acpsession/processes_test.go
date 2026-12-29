package acpsession

import (
	"os"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"time"
)

const alma = 100

func pi(pid, ppid int, comm string, pgid ...int) ProcessInfo {
	g := alma
	if len(pgid) > 0 {
		g = pgid[0]
	}
	return ProcessInfo{Pid: pid, Ppid: ppid, Pgid: g, Comm: comm}
}

var before = []ProcessInfo{
	pi(alma, 1, "/Applications/Alma.app/Contents/MacOS/Alma"),
	pi(200, alma, "npm exec @zed-industries/codex-acp"),
	pi(201, 200, "sh"),
	pi(202, 201, "/Users/me/.npm/_npx/bin/codex-acp"),
	pi(203, 202, "/Users/me/.npm/_npx/codex/codex", 203),
	pi(204, 203, "node", 203),
	pi(205, 203, "/bin/zsh", 205),
	pi(206, 205, "npm run dev", 205),
}

var during = append(append([]ProcessInfo{}, before...),
	pi(300, 203, "/usr/bin/sandbox-exec", 300),
	pi(301, 300, "/bin/zsh", 300),
	pi(302, 301, "sleep", 300),
	pi(310, 203, "node", 203),
	pi(400, 1, "unrelated", 400),
)

func sorted(xs []int) []int { c := slices.Clone(xs); slices.Sort(c); return c }

func TestParsePs(t *testing.T) {
	out := "  100     1   100 /Applications/Alma.app/Contents/MacOS/Alma\n  302   301   300 sleep\n\n  205   203   205 /Applications/Some App/zsh\n"
	want := []ProcessInfo{pi(100, 1, "/Applications/Alma.app/Contents/MacOS/Alma", 100), pi(302, 301, "sleep", 300), pi(205, 203, "/Applications/Some App/zsh", 205)}
	if got := ParsePsDetailed(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	if got := ParsePsTable(" 1 0\ngarbage\n 7  1\n"); !reflect.DeepEqual(got, []ProcessInfo{{Pid: 1}, {Pid: 7, Ppid: 1}}) {
		t.Fatalf("%v", got)
	}
}

func TestIsCommandRoot(t *testing.T) {
	for _, c := range []string{"sh", "/bin/zsh", "-zsh", "/bin/bash", "/usr/bin/sandbox-exec", "codex-linux-sandbox"} {
		if !IsCommandRoot(c) {
			t.Fatal(c)
		}
	}
	for _, c := range []string{"node", "sleep", "codex", "npm exec x"} {
		if IsCommandRoot(c) {
			t.Fatal(c)
		}
	}
}

func TestTurnCommands(t *testing.T) {
	base := AgentTree(200, before)
	plan := TurnCommands(200, base, during, alma)
	if len(plan.Roots) != 1 || plan.Roots[0].Pid != 300 || !reflect.DeepEqual(sorted(plan.Pids), []int{300, 301, 302}) || !reflect.DeepEqual(plan.Groups, []int{300}) {
		t.Fatalf("%+v", plan)
	}
	for _, pid := range []int{201, 202, 203, 204, 205, 206, 310} {
		if slices.Contains(plan.Pids, pid) {
			t.Fatal(pid)
		}
	}
	own := append(slices.Clone(before), pi(500, 203, "/bin/zsh", alma), pi(501, 500, "sleep", alma))
	if p := TurnCommands(200, base, own, alma); !reflect.DeepEqual(sorted(p.Pids), []int{500, 501}) || len(p.Groups) != 0 {
		t.Fatalf("%+v", p)
	}
	nested := append(slices.Clone(before), pi(600, 203, "/bin/zsh", 600), pi(601, 600, "bash", 600), pi(602, 601, "make", 600))
	if p := TurnCommands(200, base, nested, alma); len(p.Roots) != 1 || !reflect.DeepEqual(sorted(p.Pids), []int{600, 601, 602}) {
		t.Fatalf("%+v", p)
	}
	execd := append(slices.Clone(before), pi(700, 203, "sleep", 700))
	if p := TurnCommands(200, base, execd, alma); !reflect.DeepEqual(p.Pids, []int{700}) || !reflect.DeepEqual(p.Groups, []int{700}) {
		t.Fatalf("%+v", p)
	}
	helper := append(slices.Clone(before), pi(710, 203, "node", 203), pi(711, 203, "sleep", 203))
	if p := TurnCommands(200, base, helper, alma); len(p.Pids) != 0 {
		t.Fatalf("%+v", p)
	}
	if p := TurnCommands(200, base, before, alma); !reflect.DeepEqual(p, TurnCommandPlan{Roots: []ProcessInfo{}, Pids: []int{}, Groups: []int{}}) {
		t.Fatalf("%+v", p)
	}
}

type sigCall struct {
	pid int
	sig Signal
}

func TestKillTurnCommands(t *testing.T) {
	var calls []sigCall
	var later func()
	deps := KillDeps{
		Signal: func(pid int, s Signal) error { calls = append(calls, sigCall{pid, s}); return nil },
		Grace:  2 * time.Second,
		After:  func(d time.Duration, f func()) { later = f },
	}
	plan := TurnCommands(200, AgentTree(200, before), during, alma)
	plan.Pids = sorted(plan.Pids)
	if n := KillTurnCommands(plan, deps); n != 4 {
		t.Fatal(n)
	}
	if !reflect.DeepEqual(calls, []sigCall{{-300, SIGTERM}, {300, SIGTERM}, {301, SIGTERM}, {302, SIGTERM}}) {
		t.Fatal(calls)
	}
	calls = nil
	later()
	if len(calls) != 4 || calls[0].sig != SIGKILL {
		t.Fatal(calls)
	}
	gone := KillDeps{Signal: func(pid int, s Signal) error {
		if pid == 301 {
			return errESRCH
		}
		return nil
	}, Grace: -1}
	if n := KillTurnCommands(plan, gone); n != 3 {
		t.Fatal(n)
	}
	called := false
	if KillTurnCommands(TurnCommandPlan{}, KillDeps{Signal: func(int, Signal) error { called = true; return nil }}) != 0 || called {
		t.Fatal("empty plan")
	}
}

type testErr string

func (e testErr) Error() string { return string(e) }

const errESRCH = testErr("ESRCH")

func TestDisposeAgent(t *testing.T) {
	table := []ProcessInfo{{Pid: 10, Ppid: 1}, {Pid: 11, Ppid: 10}, {Pid: 12, Ppid: 11}, {Pid: 13, Ppid: 12}, {Pid: 99, Ppid: 1}}
	var calls []sigCall
	var order []string
	var later func()
	deps := DisposeDeps{
		KillDeps: KillDeps{
			Signal: func(pid int, s Signal) error {
				calls = append(calls, sigCall{pid, s})
				order = append(order, "signal")
				return nil
			},
			After: func(_ time.Duration, f func()) { later = f },
		},
		GOOS:          "darwin",
		ListProcesses: func() []ProcessInfo { order = append(order, "ps"); return table },
	}
	DisposeAgent(10, func() { order = append(order, "cleanup") }, deps)
	if !reflect.DeepEqual(order[:2], []string{"ps", "cleanup"}) {
		t.Fatal(order)
	}
	if !reflect.DeepEqual(calls, []sigCall{{11, SIGTERM}, {12, SIGTERM}, {13, SIGTERM}}) {
		t.Fatal(calls)
	}
	calls = nil
	later()
	if !reflect.DeepEqual(calls, []sigCall{{10, SIGKILL}, {11, SIGKILL}, {12, SIGKILL}, {13, SIGKILL}}) {
		t.Fatal(calls)
	}

	calls, later = nil, nil
	deps.Immediate = true
	DisposeAgent(10, nil, deps)
	if len(calls) != 4 || calls[0] != (sigCall{10, SIGKILL}) || later != nil {
		t.Fatal(calls)
	}

	var ran []string
	DisposeAgent(10, func() { panic("boom") }, DisposeDeps{GOOS: "windows", Run: func(a []string) { ran = a }, KillDeps: KillDeps{Signal: func(int, Signal) error { t.Fatal("signal on windows"); return nil }}})
	if !reflect.DeepEqual(ran, []string{"taskkill", "/pid", "10", "/T", "/F"}) {
		t.Fatal(ran)
	}
	// taskkill /T finds nothing below a pid forceCleanup has already ended.
	order = nil
	DisposeAgent(10, func() { order = append(order, "cleanup") }, DisposeDeps{GOOS: "windows", Run: func([]string) { order = append(order, "taskkill") }})
	if !reflect.DeepEqual(order, []string{"taskkill", "cleanup"}) {
		t.Fatal(order)
	}
	if KillPlan("linux", 10) != nil || KillPlan("windows", 0) != nil {
		t.Fatal("plan")
	}
	cleaned := false
	DisposeAgent(0, func() { cleaned = true }, DisposeDeps{GOOS: "darwin", ListProcesses: func() []ProcessInfo { t.Fatal("ps without pid"); return nil }})
	if !cleaned {
		t.Fatal("no pid still cleans up")
	}
}

func TestBackgroundProcessesPOSIX(t *testing.T) {
	base := AgentTree(200, before)
	// Same tree: no background processes.
	if got := BackgroundProcesses("darwin", 200, base, before); len(got) != 0 {
		t.Fatalf("baseline only: %+v", got)
	}
	// Agent internal node helper in agent's own pgid is ignored; user sandbox/zsh job is reported once as root.
	got := BackgroundProcesses("darwin", 200, base, during)
	if len(got) != 1 || got[0].Pid != 300 {
		t.Fatalf("during: %+v", got)
	}
	// User background worker in its own process group (even if named node) is detected.
	userNode := append(slices.Clone(before), pi(320, 203, "node", 320), pi(321, 203, "node", 203))
	got = BackgroundProcesses("linux", 200, base, userNode)
	if len(got) != 1 || got[0].Pid != 320 {
		t.Fatalf("user node vs agent node: %+v", got)
	}
	// Reparented child whose group leader exited still differs from parent pgid.
	reparented := append(slices.Clone(before), pi(330, 203, "node", 555))
	got = BackgroundProcesses("linux", 200, base, reparented)
	if len(got) != 1 || got[0].Pid != 330 {
		t.Fatalf("reparented different pgid: %+v", got)
	}
}

func TestBackgroundProcessesWindows(t *testing.T) {
	winBefore := []ProcessInfo{
		{Pid: 100, Ppid: 1, Comm: "Alma.exe"},
		{Pid: 200, Ppid: 100, Comm: "codex-acp.exe"},
		{Pid: 201, Ppid: 200, Comm: "codex.exe"},
		{Pid: 202, Ppid: 200, Comm: "conhost.exe"},
	}
	base := AgentTree(200, winBefore)
	// Console plumbing and agent infra node helpers do not defer idle reap.
	infraOnly := append(slices.Clone(winBefore),
		ProcessInfo{Pid: 300, Ppid: 201, Comm: "conhost.exe"},
		ProcessInfo{Pid: 301, Ppid: 201, Comm: "OpenConsole.exe"},
		ProcessInfo{Pid: 302, Ppid: 201, Comm: "node.exe", CmdLine: `C:\Program Files\nodejs\node.exe C:\Users\me\node_repl.js`},
		ProcessInfo{Pid: 303, Ppid: 201, Comm: "codex.exe"},
	)
	if got := backgroundProcessesWithCmdLine("windows", 200, base, infraOnly, nil); len(got) != 0 {
		t.Fatalf("infra only should be empty: %+v", got)
	}
	// PowerShell monitor + child python + conhost collapses to one root (powershell.exe),
	// and a user node script (via lazy cmdline lookup) is also detected.
	withJobs := append(slices.Clone(infraOnly),
		ProcessInfo{Pid: 400, Ppid: 201, Comm: "powershell.exe"},
		ProcessInfo{Pid: 401, Ppid: 400, Comm: "python.exe"},
		ProcessInfo{Pid: 402, Ppid: 400, Comm: "conhost.exe"},
		ProcessInfo{Pid: 410, Ppid: 201, Comm: "node.exe"},
		ProcessInfo{Pid: 411, Ppid: 201, Comm: "node.exe"},
	)
	cmdLines := map[int]string{
		410: `"C:\Program Files\nodejs\node.exe" C:\repo\scripts\monitor.js`,
		411: `"C:\Program Files\nodejs\node.exe" -e "const MCP_VER='2024-11-05'; process.env.ACP_TOOL_PROXY_PORT"`,
	}
	got := backgroundProcessesWithCmdLine("windows", 200, base, withJobs, func(pid int) string { return cmdLines[pid] })
	var pids []int
	for _, p := range got {
		pids = append(pids, p.Pid)
	}
	if !reflect.DeepEqual(sorted(pids), []int{400, 410}) {
		t.Fatalf("windows bg pids: got %+v", got)
	}
}

func TestBackgroundProcessesIgnoresAgyAndCodexInfra(t *testing.T) {
	base := AgentTree(200, before)
	infra := append(slices.Clone(before),
		pi(350, 203, "/Users/me/.local/bin/antigravity", 203),
		pi(351, 203, "/Users/me/.local/bin/magpie", 203),
		pi(352, 203, "codex-code-mode-host", 203),
		pi(353, 203, "/opt/agy/language_server_macos_arm64", 203),
	)
	if got := BackgroundProcesses("darwin", 200, base, infra); len(got) != 0 {
		t.Fatalf("POSIX agent infra should not defer reap: %+v", got)
	}

	winBefore := []ProcessInfo{
		{Pid: 100, Ppid: 1, Comm: "Alma.exe"},
		{Pid: 200, Ppid: 100, Comm: "agy.exe"},
	}
	winBase := AgentTree(200, winBefore)
	winInfra := append(slices.Clone(winBefore),
		ProcessInfo{Pid: 300, Ppid: 200, Comm: "antigravity.exe"},
		ProcessInfo{Pid: 301, Ppid: 200, Comm: "magpie.exe"},
		ProcessInfo{Pid: 302, Ppid: 200, Comm: "codex-code-mode-host.exe"},
		ProcessInfo{Pid: 303, Ppid: 200, Comm: "language_server_windows_x64.exe"},
	)
	if got := backgroundProcessesWithCmdLine("windows", 200, winBase, winInfra, nil); len(got) != 0 {
		t.Fatalf("Windows agent infra should not defer reap: %+v", got)
	}
}

func TestBackgroundProcessesSeparatePgidHelpersAndDescendants(t *testing.T) {
	// Minimal deterministic repro from GitHub #805.
	minimal := []ProcessInfo{
		{Pid: 100, Ppid: 99, Pgid: 90, Comm: "codex"},
		{Pid: 101, Ppid: 100, Pgid: 101, Comm: "codex-code-mode-host"},
	}
	if got := BackgroundProcesses("darwin", 100, map[int]bool{100: true}, minimal); len(got) != 0 {
		t.Fatalf("minimal #805 repro should return empty, got %+v", got)
	}

	base := AgentTree(200, before)
	helpersOnly := append(slices.Clone(before),
		pi(311, 203, "codex-code-mode-host", 311),
		pi(312, 203, "/opt/agy/language_server_macos_arm64", 312),
		pi(313, 203, "/Users/me/.local/bin/antigravity", 313),
		pi(314, 203, "/Users/me/.local/bin/magpie", 314),
		pi(315, 203, "cua_node", 315),
		ProcessInfo{Pid: 316, Ppid: 203, Pgid: 316, Comm: "/usr/bin/git", CmdLine: "/usr/bin/git -C /repo fsmonitor--daemon run --ipc-threads=8"},
		ProcessInfo{Pid: 317, Ppid: 203, Pgid: 317, Comm: "node", CmdLine: `node -e "process.env.ACP_TOOL_PROXY_PORT"`},
	)
	if got := BackgroundProcesses("darwin", 200, base, helpersOnly); len(got) != 0 {
		t.Fatalf("separate-pgid helpers should be empty, got %+v", got)
	}

	// Descendants of helpers (even same-pgid node worker under a fresh helper) and subagent CLIs survive.
	withChildren := append(slices.Clone(before),
		pi(311, 203, "codex-code-mode-host", 311),
		ProcessInfo{Pid: 312, Ppid: 311, Pgid: 311, Comm: "python3", CmdLine: "python3 /Users/me/work/monitor.py"},
		ProcessInfo{Pid: 313, Ppid: 311, Pgid: 311, Comm: "node", CmdLine: "node /Users/me/work/worker.js"},
		pi(314, 203, "codex-code-mode-host", 203),
		ProcessInfo{Pid: 315, Ppid: 314, Pgid: 203, Comm: "node", CmdLine: "node /Users/me/work/same-pgid-worker.js"},
		ProcessInfo{Pid: 316, Ppid: 203, Pgid: 316, Comm: "/opt/homebrew/bin/codex", CmdLine: "/opt/homebrew/bin/codex exec --full-auto fix bug"},
		ProcessInfo{Pid: 317, Ppid: 203, Pgid: 317, Comm: "claude", CmdLine: `claude -p "long task"`},
	)
	got := BackgroundProcesses("darwin", 200, base, withChildren)
	var pids []int
	for _, p := range got {
		pids = append(pids, p.Pid)
	}
	if !reflect.DeepEqual(sorted(pids), []int{312, 313, 315, 316, 317}) {
		t.Fatalf("helper descendants and subagents: got %+v", got)
	}
}

func TestBackgroundProcessesConfiguredMCPTransportsVsUserWork(t *testing.T) {
	base := AgentTree(200, before)
	mcps := []ConfiguredStdioMCP{
		{Name: "wigolo", Command: "/opt/homebrew/bin/npx", Args: []string{"-y", "wigolo"}},
		{Name: "fs", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-filesystem", "/tmp/docs"}},
		{Name: "pytool", Command: "/Users/me/.venv/bin/python", Args: []string{"-u", "/Users/me/mcp/server.py", "--stdio"}},
		{Name: "uvtool", Command: "uvx", Args: []string{"my-mcp-tool>=0.2"}},
		{Name: "bare-python", Command: "python3"}, // must NOT blanket-exempt python
	}
	mcpOnly := append(slices.Clone(before),
		ProcessInfo{Pid: 301, Ppid: 203, Pgid: 301, Comm: "npm exec wigolo", CmdLine: "npm exec wigolo"},
		ProcessInfo{Pid: 302, Ppid: 301, Pgid: 301, Comm: "sh", CmdLine: "sh -c wigolo"},
		ProcessInfo{Pid: 303, Ppid: 302, Pgid: 301, Comm: "node", CmdLine: "/opt/homebrew/bin/node /Users/me/.npm/_npx/abc/node_modules/.bin/wigolo"},
		ProcessInfo{Pid: 310, Ppid: 203, Pgid: 310, Comm: "npm exec @modelcontextprotocol/server-filesystem", CmdLine: "npm exec @modelcontextprotocol/server-filesystem"},
		ProcessInfo{Pid: 311, Ppid: 310, Pgid: 310, Comm: "sh", CmdLine: "sh -c mcp-server-filesystem /tmp/docs"},
		ProcessInfo{Pid: 312, Ppid: 311, Pgid: 310, Comm: "node", CmdLine: "/opt/homebrew/bin/node /Users/me/.npm/_npx/def/node_modules/.bin/mcp-server-filesystem /tmp/docs"},
		ProcessInfo{Pid: 320, Ppid: 203, Pgid: 320, Comm: "codex-code-mode-host"},
		ProcessInfo{Pid: 330, Ppid: 203, Pgid: 330, Comm: "python", CmdLine: "/Users/me/.venv/bin/python /Users/me/mcp/server.py --stdio"},
		ProcessInfo{Pid: 340, Ppid: 203, Pgid: 340, Comm: "python", CmdLine: "/Users/me/.cache/uv/archive-v0/1/bin/python3 /Users/me/.cache/uv/archive-v0/1/bin/my-mcp-tool"},
	)
	if got := BackgroundProcessesWithOptions("darwin", 200, base, mcpOnly, BackgroundOptions{MCPServers: mcps}); len(got) != 0 {
		t.Fatalf("MCP + helper only should be empty, got %+v", got)
	}

	withUserJobs := append(slices.Clone(mcpOnly),
		ProcessInfo{Pid: 350, Ppid: 203, Pgid: 350, Comm: "python", CmdLine: "/Users/me/.venv/bin/python /Users/me/app/server.py"},
		ProcessInfo{Pid: 351, Ppid: 203, Pgid: 351, Comm: "python3", CmdLine: `python3 -c "import time; time.sleep(3600)"`},
		ProcessInfo{Pid: 352, Ppid: 203, Pgid: 352, Comm: "node", CmdLine: "node /Users/me/app/dev-server.js"},
		ProcessInfo{Pid: 353, Ppid: 303, Pgid: 353, Comm: "sleep", CmdLine: "sleep 3600"},
		ProcessInfo{Pid: 354, Ppid: 301, Pgid: 301, Comm: "sh", CmdLine: `sh -c "sleep 3600"`},
		ProcessInfo{Pid: 355, Ppid: 301, Pgid: 301, Comm: "sh", CmdLine: `sh -c "wigolo && sleep 3600"`},
	)
	got := BackgroundProcessesWithOptions("darwin", 200, base, withUserJobs, BackgroundOptions{MCPServers: mcps})
	var pids []int
	for _, p := range got {
		pids = append(pids, p.Pid)
	}
	if !reflect.DeepEqual(sorted(pids), []int{350, 351, 352, 353, 354, 355}) {
		t.Fatalf("expected user jobs to survive alongside MCPs, got %+v", got)
	}

	// Without MCP config, npm exec wigolo and python remain blockers (no blanket exemption).
	noMcpGot := BackgroundProcesses("darwin", 200, base, mcpOnly)
	pids = nil
	for _, p := range noMcpGot {
		pids = append(pids, p.Pid)
	}
	if !reflect.DeepEqual(sorted(pids), []int{301, 310, 330, 340}) {
		t.Fatalf("without MCP config expected [301 310 330 340], got %+v", noMcpGot)
	}

	// Windows configured Python MCP server vs user Python script (lazy queryCmdLine).
	winBefore := []ProcessInfo{
		{Pid: 100, Ppid: 1, Comm: "Alma.exe"},
		{Pid: 200, Ppid: 100, Comm: "codex-acp.exe"},
		{Pid: 201, Ppid: 200, Comm: "codex.exe"},
	}
	winTable := append(slices.Clone(winBefore),
		ProcessInfo{Pid: 210, Ppid: 201, Comm: "python.exe"},
		ProcessInfo{Pid: 211, Ppid: 201, Comm: "python.exe"},
	)
	winCmds := map[int]string{
		210: `"C:\venv\python.exe" C:\tools\mcp\server.py`,
		211: `"C:\venv\python.exe" C:\work\train.py`,
	}
	winGot := BackgroundProcessesWithOptions("windows", 200, AgentTree(200, winBefore), winTable, BackgroundOptions{
		MCPServers:   []ConfiguredStdioMCP{{Name: "pymcp", Command: `C:\venv\python.exe`, Args: []string{`C:\tools\mcp\server.py`}}},
		QueryCmdLine: func(pid int) string { return winCmds[pid] },
	})
	if len(winGot) != 1 || winGot[0].Pid != 211 {
		t.Fatalf("windows MCP vs user python: got %+v", winGot)
	}
}

func TestMCPConfigReadersAndDiagnostics(t *testing.T) {
	parsed := ParsePsCmdLines("  101 /opt/homebrew/bin/python /Users/me/my mcp/server.py --stdio\n  bad\n 202 npm exec wigolo\n")
	if parsed[101] != "/opt/homebrew/bin/python /Users/me/my mcp/server.py --stdio" || parsed[202] != "npm exec wigolo" || len(parsed) != 2 {
		t.Fatalf("ParsePsCmdLines: %+v", parsed)
	}

	table := []ProcessInfo{
		{Pid: 200, Ppid: 100, Pgid: 200, Comm: "codex"},
		{Pid: 301, Ppid: 200, Pgid: 301, Comm: "/usr/bin/python3", CmdLine: "python3 --token=supersecret"},
		{Pid: 302, Ppid: 200, Pgid: 302, Comm: "sleep"},
		{Pid: 303, Ppid: 200, Pgid: 303, Comm: "cargo"},
		{Pid: 304, Ppid: 200, Pgid: 304, Comm: "watch"},
	}
	diag := FormatBackgroundProcessDiagnostics(table[1:], table)
	wantDiag := "pid=301 ppid=200 pgid=301 parentPgid=200 comm=python3, pid=302 ppid=200 pgid=302 parentPgid=200 comm=sleep, pid=303 ppid=200 pgid=303 parentPgid=200 comm=cargo, +1 more"
	if diag != wantDiag {
		t.Fatalf("diag = %q, want %q", diag, wantDiag)
	}
	if ShouldWarnPersistentDeferral(2) || !ShouldWarnPersistentDeferral(3) || ShouldWarnPersistentDeferral(4) || !ShouldWarnPersistentDeferral(8) {
		t.Fatal("ShouldWarnPersistentDeferral schedule mismatch")
	}

	userToml := `
[mcp_servers.wigolo]
command = "npx"
args = ["-y", "wigolo"]

[mcp_servers.wigolo.env]
TOKEN = "secret"

[mcp_servers."my-py-mcp"]
command = '/Users/me/.venv/bin/python'
args = [
  "/Users/me/mcp/server.py", # comment
  "--stdio",
]

[mcp_servers.remote]
url = "https://example.com/mcp"
`
	projToml := `
[mcp_servers.wigolo]
enabled = false

[mcp_servers.local_uv]
command = "uvx"
args = ["local-mcp"]
`
	files := map[string]string{
		"/home/u/.codex/config.toml":   userToml,
		"/work/app/.codex/config.toml": projToml,
		"/home/u/.claude.json":         `{"mcpServers":{"globalMcp":{"command":"npx","args":["-y","global-mcp"]}},"projects":{"/work/app":{"mcpServers":{"projMcp":{"command":"python3","args":["/work/app/mcp.py"]}}}}}`,
		"/work/app/.mcp.json":          `{"mcpServers":{"globalMcp":{"disabled":true},"dotMcp":{"command":"node","args":["/work/app/dot-mcp.js"]}}}`,
	}
	readFile := func(p string) string { return files[normalizePathSlashes(p)] }
	codex := ReadCodexConfigMCPServers("", "/home/u", "/work/app", readFile)
	if len(codex) != 2 || codex[0].Name != "my-py-mcp" || !reflect.DeepEqual(codex[0].Args, []string{"/Users/me/mcp/server.py", "--stdio"}) || codex[1].Name != "local_uv" {
		t.Fatalf("codex config MCPs: %+v", codex)
	}
	claude := ReadClaudeConfigMCPServers("/home/u", "/work/app", readFile)
	names := map[string]string{}
	for _, s := range claude {
		names[s.Name] = s.Command
	}
	if !reflect.DeepEqual(names, map[string]string{"projMcp": "python3", "dotMcp": "node"}) {
		t.Fatalf("claude config MCPs: %+v", claude)
	}
	if runtime.GOOS != "windows" {
		if cmds := ListProcessCmdLines([]int{os.Getpid()}); cmds[os.Getpid()] == "" {
			t.Fatalf("ListProcessCmdLines(%d) returned empty on %s", os.Getpid(), runtime.GOOS)
		}
	}
}

func TestDisposeAgentSignalsOwnProcessGroup(t *testing.T) {
	// Agent pid=50 leads its own process group (pgid=50), distinct from Alma's ownPgid=100;
	// pid=52 was reparented to init (ppid=1) while staying in pgid=50.
	table := []ProcessInfo{
		pi(50, 100, "agy", 50),
		pi(51, 50, "language_server_macos_arm64", 50),
		pi(52, 1, "language_server_macos_arm64", 50),
	}
	var calls []sigCall
	var later func()
	deps := DisposeDeps{
		KillDeps: KillDeps{
			Signal: func(pid int, s Signal) error {
				calls = append(calls, sigCall{pid, s})
				return nil
			},
			After: func(_ time.Duration, f func()) { later = f },
		},
		GOOS:          "darwin",
		OwnPgid:       100,
		ListProcesses: func() []ProcessInfo { return table },
	}
	DisposeAgent(50, nil, deps)
	if !reflect.DeepEqual(calls, []sigCall{{-50, SIGTERM}, {51, SIGTERM}, {52, SIGTERM}}) {
		t.Fatalf("graceful SIGTERM calls = %+v", calls)
	}
	calls = nil
	later()
	if !reflect.DeepEqual(calls, []sigCall{{-50, SIGKILL}, {50, SIGKILL}, {51, SIGKILL}, {52, SIGKILL}}) {
		t.Fatalf("graceful SIGKILL calls = %+v", calls)
	}

	// Immediate mode kills -pid and tree immediately.
	calls, later = nil, nil
	deps.Immediate = true
	DisposeAgent(50, nil, deps)
	if !reflect.DeepEqual(calls, []sigCall{{-50, SIGKILL}, {50, SIGKILL}, {51, SIGKILL}, {52, SIGKILL}}) || later != nil {
		t.Fatalf("immediate calls = %+v later=%v", calls, later != nil)
	}

	// Must never signal -pid when pid == OwnPgid.
	calls = nil
	deps.OwnPgid = 50
	DisposeAgent(50, nil, deps)
	for _, c := range calls {
		if c.pid < 0 {
			t.Fatalf("signalled Alma's own process group: %+v", calls)
		}
	}
}
