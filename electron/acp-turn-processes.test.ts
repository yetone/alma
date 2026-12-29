/**
 * Stop kills the command the agent is running (Discord: jplay0647: `sleep 30`
 * stopped at second 3 still slept 30), and nothing else of the agent's tree.
 */
import { afterEach, describe, expect, it, vi } from 'vitest';
import { spawn } from 'node:child_process';
import { createInterface } from 'node:readline';
import {
    ACP_PERSISTENT_DEFER_WARN_PASSES,
    agentTree,
    backgroundProcesses,
    baseNameCrossPlatform,
    type ConfiguredStdioMcpServer,
    formatBackgroundProcessDiagnostics,
    formatBackgroundProcesses,
    isCommandRoot,
    killTurnCommands,
    listProcessCmdLines,
    listProcessesDetailed,
    parseCodexTomlMcpServers,
    parsePsCmdLines,
    parsePsDetailed,
    parseWindowsProcessesDetailed,
    type ProcessInfo,
    readClaudeConfigMcpServers,
    readCodexConfigMcpServers,
    shouldWarnPersistentDeferral,
    turnCommands,
} from './acp-turn-processes';

const ALMA = 100;
const p = (pid: number, ppid: number, comm: string, pgid = ALMA): ProcessInfo => ({ pid, ppid, pgid, comm });

/** Alma → npm exec → sh -c codex-acp → codex-acp → codex app-server → node_repl, an MCP server, an old background shell. */
const before: ProcessInfo[] = [
    p(ALMA, 1, '/Applications/Alma.app/Contents/MacOS/Alma'),
    p(200, ALMA, 'npm exec @zed-industries/codex-acp'),
    p(201, 200, 'sh'),
    p(202, 201, '/Users/me/.npm/_npx/bin/codex-acp'),
    p(203, 202, '/Users/me/.npm/_npx/codex/codex', 203),
    p(204, 203, 'node', 203),
    p(205, 203, '/bin/zsh', 205), // a background terminal from an earlier turn
    p(206, 205, 'npm run dev', 205),
];

/** This turn: codex runs `zsh -lc "sleep 30"` inside sandbox-exec, its own group; plus a node_repl it just spawned. */
const during: ProcessInfo[] = [
    ...before,
    p(300, 203, '/usr/bin/sandbox-exec', 300),
    p(301, 300, '/bin/zsh', 300),
    p(302, 301, 'sleep', 300),
    p(310, 203, 'node', 203),
    p(400, 1, 'unrelated', 400),
];

describe('parsePsDetailed', () => {
    it('reads pid, ppid, pgid and a comm with spaces', () => {
        const out = '  100     1   100 /Applications/Alma.app/Contents/MacOS/Alma\n  302   301   300 sleep\n\n  205   203   205 /Applications/Some App/zsh\n';
        expect(parsePsDetailed(out)).toEqual([
            p(100, 1, '/Applications/Alma.app/Contents/MacOS/Alma', 100),
            p(302, 301, 'sleep', 300),
            p(205, 203, '/Applications/Some App/zsh', 205),
        ]);
    });
});

describe('isCommandRoot', () => {
    it('shells, login shells and the sandbox wrapper', () => {
        for (const c of ['sh', '/bin/zsh', '-zsh', '/bin/bash', '/usr/bin/sandbox-exec', 'codex-linux-sandbox']) expect(isCommandRoot(c)).toBe(true);
        for (const c of ['node', 'sleep', 'codex', 'npm exec x']) expect(isCommandRoot(c)).toBe(false);
    });
});

describe('turnCommands', () => {
    it("takes the turn's command with all it started, and nothing that was there before", () => {
        const plan = turnCommands(200, agentTree(200, before), during, ALMA);
        expect(plan.roots.map(r => r.pid)).toEqual([300]);
        expect(plan.pids.sort()).toEqual([300, 301, 302]);
        expect(plan.groups).toEqual([300]);
    });

    it("the agent's own wrapper shell and an earlier turn's terminal survive", () => {
        const plan = turnCommands(200, agentTree(200, before), during, ALMA);
        for (const pid of [201, 202, 203, 204, 205, 206, 310]) expect(plan.pids).not.toContain(pid);
    });

    it("never signals Alma's own group, which the agent shares", () => {
        const table = [...before, p(500, 203, '/bin/zsh', ALMA), p(501, 500, 'sleep', ALMA)];
        const plan = turnCommands(200, agentTree(200, before), table, ALMA);
        expect(plan.pids.sort()).toEqual([500, 501]);
        expect(plan.groups).toEqual([]);
    });

    it('a shell started by a new shell is one command, not two', () => {
        const table = [...before, p(600, 203, '/bin/zsh', 600), p(601, 600, 'bash', 600), p(602, 601, 'make', 600)];
        const plan = turnCommands(200, agentTree(200, before), table, ALMA);
        expect(plan.roots.map(r => r.pid)).toEqual([600]);
        expect(plan.pids.sort()).toEqual([600, 601, 602]);
    });

    it('`zsh -lc "sleep 30"` exec\'d in place: the pid shows as sleep, in its own group — still the command', () => {
        const table = [...before, p(700, 203, 'sleep', 700)];
        const plan = turnCommands(200, agentTree(200, before), table, ALMA);
        expect(plan.pids).toEqual([700]);
        expect(plan.groups).toEqual([700]);
    });

    it("a new helper in its parent's group (node_repl) is not a command", () => {
        const table = [...before, p(710, 203, 'node', 203), p(711, 203, 'sleep', 203)];
        expect(turnCommands(200, agentTree(200, before), table, ALMA).pids).toEqual([]);
    });

    it('nothing new, nothing to kill', () => {
        expect(turnCommands(200, agentTree(200, before), before, ALMA)).toEqual({ roots: [], pids: [], groups: [] });
    });
});

describe('parseWindowsProcessesDetailed', () => {
    it('parses tab-separated CIM output including command lines with tabs/spaces', () => {
        const out = [
            '100\t1\tAlma.exe\t"C:\\Program Files\\Alma\\Alma.exe"',
            '200\t100\tnode.exe\tnode.exe C:\\app\\codex-acp\\index.js',
            '300\t200\tpowershell.exe\tpowershell.exe -Command "cargo build --release"',
            'bad\trow\tignored',
        ].join('\r\n');
        expect(parseWindowsProcessesDetailed(out)).toEqual([
            { pid: 100, ppid: 1, pgid: 0, comm: 'Alma.exe', cmdLine: '"C:\\Program Files\\Alma\\Alma.exe"' },
            { pid: 200, ppid: 100, pgid: 0, comm: 'node.exe', cmdLine: 'node.exe C:\\app\\codex-acp\\index.js' },
            { pid: 300, ppid: 200, pgid: 0, comm: 'powershell.exe', cmdLine: 'powershell.exe -Command "cargo build --release"' },
        ]);
    });
});

describe('backgroundProcesses', () => {
    it('POSIX: detects surviving turn-spawned commands and detached workers, ignores agent infra helpers', () => {
        const baseline = agentTree(200, before);
        const table: ProcessInfo[] = [
            ...before,
            p(310, 203, 'node', 203), // agent infra helper in same pgid
            p(311, 203, '/Users/me/.local/bin/antigravity', 203),
            p(312, 203, '/Users/me/.local/bin/magpie', 203),
            p(313, 203, 'codex-code-mode-host', 203),
            p(314, 203, '/opt/agy/language_server_macos_arm64', 203),
            p(320, 203, '/bin/zsh', 320), // surviving background shell
            p(321, 320, 'cargo', 320), // descendant of 320 (collapsed)
            p(330, 203, 'python3', 330), // detached background monitor
            p(340, 203, 'node', 555), // reparented worker in different pgid
        ];
        const bg = backgroundProcesses(200, baseline, table, 'darwin');
        expect(bg.map(r => r.pid)).toEqual([320, 330, 340]);
    });

    it('formats cross-platform process names with a 3-entry cap', () => {
        expect(baseNameCrossPlatform('C:\\Windows\\System32\\powershell.exe')).toBe('powershell.exe');
        expect(baseNameCrossPlatform('/bin/-zsh')).toBe('zsh');
        expect(
            formatBackgroundProcesses([
                p(401, 201, 'C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe', 0),
                p(402, 201, '/usr/bin/python3', 0),
                p(403, 201, 'cargo.exe', 0),
                p(404, 201, 'watch.exe', 0),
            ])
        ).toBe('401 powershell.exe, 402 python3, 403 cargo.exe, +1 more');
    });

    it('Windows: detects cmd/powershell/python/user-node jobs, ignores conhost and agent node helpers', () => {
        const winBefore: ProcessInfo[] = [
            { pid: 100, ppid: 1, pgid: 0, comm: 'Alma.exe' },
            { pid: 200, ppid: 100, pgid: 0, comm: 'node.exe', cmdLine: 'node.exe C:\\Users\\me\\codex-acp\\cli.js' },
            { pid: 201, ppid: 200, pgid: 0, comm: 'codex.exe', cmdLine: 'codex.exe app-server' },
        ];
        const baseline = agentTree(200, winBefore);
        const table: ProcessInfo[] = [
            ...winBefore,
            { pid: 210, ppid: 201, pgid: 0, comm: 'conhost.exe' },
            { pid: 211, ppid: 201, pgid: 0, comm: 'OpenConsole.exe' },
            { pid: 212, ppid: 201, pgid: 0, comm: 'node.exe', cmdLine: 'node.exe --eval node_repl' },
            { pid: 213, ppid: 201, pgid: 0, comm: 'node.exe', cmdLine: 'node.exe C:\\mcp-server\\index.js' },
            { pid: 214, ppid: 201, pgid: 0, comm: 'antigravity.exe' },
            { pid: 215, ppid: 201, pgid: 0, comm: 'magpie.exe' },
            { pid: 216, ppid: 201, pgid: 0, comm: 'codex-code-mode-host.exe' },
            { pid: 217, ppid: 201, pgid: 0, comm: 'language_server_windows_x64.exe' },
            { pid: 300, ppid: 201, pgid: 0, comm: 'powershell.exe', cmdLine: 'powershell.exe -File build.ps1' },
            { pid: 301, ppid: 300, pgid: 0, comm: 'cargo.exe', cmdLine: 'cargo.exe build' },
            { pid: 310, ppid: 201, pgid: 0, comm: 'node.exe', cmdLine: 'node.exe scripts\\dev-server.js' },
        ];
        const bg = backgroundProcesses(200, baseline, table, 'win32');
        expect(bg.map(r => r.pid)).toEqual([300, 310]);
    });

    it('GitHub #805: ignores separate-pgid dedicated agent helpers while keeping helper descendants and subagents', () => {
        // Minimal deterministic repro from #805.
        const minimal: ProcessInfo[] = [
            { pid: 100, ppid: 99, pgid: 90, comm: 'codex' },
            { pid: 101, ppid: 100, pgid: 101, comm: 'codex-code-mode-host' },
        ];
        expect(backgroundProcesses(100, new Set([100]), minimal, 'darwin')).toEqual([]);

        // Other dedicated helpers in their own process groups and verified node/git helpers are ignored.
        const baseline = agentTree(200, before);
        const helpersOnly: ProcessInfo[] = [
            ...before,
            p(311, 203, 'codex-code-mode-host', 311),
            p(312, 203, '/opt/agy/language_server_macos_arm64', 312),
            p(313, 203, '/Users/me/.local/bin/antigravity', 313),
            p(314, 203, '/Users/me/.local/bin/magpie', 314),
            p(315, 203, 'cua_node', 315),
            { pid: 316, ppid: 203, pgid: 316, comm: '/usr/bin/git', cmdLine: '/usr/bin/git -C /repo fsmonitor--daemon run --ipc-threads=8' },
            { pid: 317, ppid: 203, pgid: 317, comm: 'node', cmdLine: 'node -e "process.env.ACP_TOOL_PROXY_PORT"' },
        ];
        expect(backgroundProcesses(200, baseline, helpersOnly, 'darwin')).toEqual([]);

        // Descendants of a helper (including same-pgid node worker under a fresh helper) and CLI subagents survive.
        const withHelperChildren: ProcessInfo[] = [
            ...before,
            p(311, 203, 'codex-code-mode-host', 311),
            { pid: 312, ppid: 311, pgid: 311, comm: 'python3', cmdLine: 'python3 /Users/me/work/monitor.py' },
            { pid: 313, ppid: 311, pgid: 311, comm: 'node', cmdLine: 'node /Users/me/work/worker.js' },
            p(314, 203, 'codex-code-mode-host', 203), // same pgid as codex, fresh
            { pid: 315, ppid: 314, pgid: 203, comm: 'node', cmdLine: 'node /Users/me/work/same-pgid-worker.js' },
            { pid: 316, ppid: 203, pgid: 316, comm: '/opt/homebrew/bin/codex', cmdLine: '/opt/homebrew/bin/codex exec --full-auto fix bug' },
            { pid: 317, ppid: 203, pgid: 317, comm: 'claude', cmdLine: 'claude -p "long task"' },
        ];
        expect(
            backgroundProcesses(200, baseline, withHelperChildren, 'darwin')
                .map(r => r.pid)
                .sort((a, b) => a - b)
        ).toEqual([312, 313, 315, 316, 317]);
    });

    it('GitHub #805: distinguishes configured idle stdio MCP transports from live Python/Node/shell work', () => {
        const baseline = agentTree(200, before);
        const mcpServers: ConfiguredStdioMcpServer[] = [
            { name: 'wigolo', command: '/opt/homebrew/bin/npx', args: ['-y', 'wigolo'] },
            { name: 'fs', command: 'npx', args: ['-y', '@modelcontextprotocol/server-filesystem', '/tmp/docs'] },
            { name: 'pytool', command: '/Users/me/.venv/bin/python', args: ['-u', '/Users/me/mcp/server.py', '--stdio'] },
            { name: 'uvtool', command: 'uvx', args: ['my-mcp-tool>=0.2'] },
            { name: 'bare-python', command: 'python3', args: [] }, // must NOT become a blanket exemption
        ];

        const mcpOnly: ProcessInfo[] = [
            ...before,
            { pid: 301, ppid: 203, pgid: 301, comm: 'npm exec wigolo', cmdLine: 'npm exec wigolo' },
            { pid: 302, ppid: 301, pgid: 301, comm: 'sh', cmdLine: 'sh -c wigolo' },
            { pid: 303, ppid: 302, pgid: 301, comm: 'node', cmdLine: '/opt/homebrew/bin/node /Users/me/.npm/_npx/abc/node_modules/.bin/wigolo' },
            {
                pid: 310,
                ppid: 203,
                pgid: 310,
                comm: 'npm exec @modelcontextprotocol/server-filesystem',
                cmdLine: 'npm exec @modelcontextprotocol/server-filesystem',
            },
            { pid: 311, ppid: 310, pgid: 310, comm: 'sh', cmdLine: 'sh -c mcp-server-filesystem /tmp/docs' },
            {
                pid: 312,
                ppid: 311,
                pgid: 310,
                comm: 'node',
                cmdLine: '/opt/homebrew/bin/node /Users/me/.npm/_npx/def/node_modules/.bin/mcp-server-filesystem /tmp/docs',
            },
            { pid: 320, ppid: 203, pgid: 320, comm: 'codex-code-mode-host' },
            { pid: 330, ppid: 203, pgid: 330, comm: 'python', cmdLine: '/Users/me/.venv/bin/python /Users/me/mcp/server.py --stdio' },
            {
                pid: 340,
                ppid: 203,
                pgid: 340,
                comm: 'python',
                cmdLine: '/Users/me/.cache/uv/archive-v0/1/bin/python3 /Users/me/.cache/uv/archive-v0/1/bin/my-mcp-tool',
            },
        ];
        expect(backgroundProcesses(200, baseline, mcpOnly, 'darwin', { mcpServers })).toEqual([]);

        // User Python/Node jobs (even with same filename in another dir) and descendants of MCP servers survive.
        const withUserJobs: ProcessInfo[] = [
            ...mcpOnly,
            { pid: 350, ppid: 203, pgid: 350, comm: 'python', cmdLine: '/Users/me/.venv/bin/python /Users/me/app/server.py' },
            { pid: 351, ppid: 203, pgid: 351, comm: 'python3', cmdLine: 'python3 -c "import time; time.sleep(3600)"' },
            { pid: 352, ppid: 203, pgid: 352, comm: 'node', cmdLine: 'node /Users/me/app/dev-server.js' },
            { pid: 353, ppid: 303, pgid: 353, comm: 'sleep', cmdLine: 'sleep 3600' }, // descendant of wigolo MCP server
            { pid: 354, ppid: 301, pgid: 301, comm: 'sh', cmdLine: 'sh -c "sleep 3600"' }, // unrelated shell under launcher
            { pid: 355, ppid: 301, pgid: 301, comm: 'sh', cmdLine: 'sh -c "wigolo && sleep 3600"' }, // chained shell
        ];
        expect(
            backgroundProcesses(200, baseline, withUserJobs, 'darwin', { mcpServers })
                .map(r => r.pid)
                .sort((a, b) => a - b)
        ).toEqual([350, 351, 352, 353, 354, 355]);

        // Without matching MCP config, npm exec wigolo and python remain blockers (no blanket exemption).
        expect(backgroundProcesses(200, baseline, mcpOnly, 'darwin').map(r => r.pid)).toEqual([301, 310, 330, 340]);
    });

    it('Windows: distinguishes configured Python stdio MCP servers from user Python jobs', () => {
        const winBefore: ProcessInfo[] = [
            { pid: 100, ppid: 1, pgid: 0, comm: 'Alma.exe' },
            { pid: 200, ppid: 100, pgid: 0, comm: 'codex-acp.exe' },
            { pid: 201, ppid: 200, pgid: 0, comm: 'codex.exe' },
        ];
        const baseline = agentTree(200, winBefore);
        const mcpServers: ConfiguredStdioMcpServer[] = [{ name: 'pymcp', command: 'C:\\venv\\python.exe', args: ['C:\\tools\\mcp\\server.py'] }];
        const table: ProcessInfo[] = [
            ...winBefore,
            { pid: 210, ppid: 201, pgid: 0, comm: 'python.exe', cmdLine: '"C:\\venv\\python.exe" C:\\tools\\mcp\\server.py' },
            { pid: 211, ppid: 201, pgid: 0, comm: 'python.exe', cmdLine: '"C:\\venv\\python.exe" C:\\work\\train.py' },
        ];
        expect(backgroundProcesses(200, baseline, table, 'win32', { mcpServers }).map(r => r.pid)).toEqual([211]);
    });
});

describe('MCP config readers and diagnostics helpers', () => {
    it('parses ps -ww -o pid=,args= lines and formats safe process diagnostics', () => {
        const parsed = parsePsCmdLines('  101 /opt/homebrew/bin/python /Users/me/my mcp/server.py --stdio\n  bad line\n 202 npm exec wigolo\n');
        expect(parsed.get(101)).toBe('/opt/homebrew/bin/python /Users/me/my mcp/server.py --stdio');
        expect(parsed.get(202)).toBe('npm exec wigolo');
        expect(parsed.size).toBe(2);

        const table: ProcessInfo[] = [
            { pid: 200, ppid: 100, pgid: 200, comm: 'codex' },
            { pid: 301, ppid: 200, pgid: 301, comm: '/usr/bin/python3', cmdLine: 'python3 --secret=supersecret' },
            { pid: 302, ppid: 200, pgid: 302, comm: 'sleep' },
            { pid: 303, ppid: 200, pgid: 303, comm: 'cargo' },
            { pid: 304, ppid: 200, pgid: 304, comm: 'watch' },
        ];
        const diag = formatBackgroundProcessDiagnostics(table.slice(1), table);
        expect(diag).toBe(
            'pid=301 ppid=200 pgid=301 parentPgid=200 comm=python3, pid=302 ppid=200 pgid=302 parentPgid=200 comm=sleep, pid=303 ppid=200 pgid=303 parentPgid=200 comm=cargo, +1 more'
        );
        expect(diag).not.toContain('supersecret');
        expect(shouldWarnPersistentDeferral(ACP_PERSISTENT_DEFER_WARN_PASSES - 1)).toBe(false);
        expect(shouldWarnPersistentDeferral(ACP_PERSISTENT_DEFER_WARN_PASSES)).toBe(true);
        expect(shouldWarnPersistentDeferral(ACP_PERSISTENT_DEFER_WARN_PASSES + 1)).toBe(false);
        expect(shouldWarnPersistentDeferral(ACP_PERSISTENT_DEFER_WARN_PASSES + 5)).toBe(true);
    });

    it('reads Codex config.toml and Claude MCP configs with overrides and disabled entries', () => {
        const userToml = `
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
`;
        const projToml = `
[mcp_servers.wigolo]
enabled = false

[mcp_servers.local_uv]
command = "uvx"
args = ["local-mcp"]
`;
        expect(parseCodexTomlMcpServers(userToml).get('my-py-mcp')?.args).toEqual(['/Users/me/mcp/server.py', '--stdio']);
        const files: Record<string, string> = {
            '/home/u/.codex/config.toml': userToml,
            '/work/app/.codex/config.toml': projToml,
            '/home/u/.claude.json': JSON.stringify({
                mcpServers: { globalMcp: { command: 'npx', args: ['-y', 'global-mcp'] } },
                projects: { '/work/app': { mcpServers: { projMcp: { command: 'python3', args: ['/work/app/mcp.py'] } } } },
            }),
            '/work/app/.mcp.json': JSON.stringify({
                mcpServers: { globalMcp: { disabled: true }, dotMcp: { command: 'node', args: ['/work/app/dot-mcp.js'] } },
            }),
        };
        const readFile = (p: string) => files[p.replace(/\\/g, '/')] ?? null;
        const codexServers = readCodexConfigMcpServers({ env: {}, home: '/home/u', cwd: '/work/app', readFile });
        expect(codexServers.map(s => [s.name, s.command, s.args])).toEqual([
            ['my-py-mcp', '/Users/me/.venv/bin/python', ['/Users/me/mcp/server.py', '--stdio']],
            ['local_uv', 'uvx', ['local-mcp']],
        ]);
        const claudeServers = readClaudeConfigMcpServers({ home: '/home/u', cwd: '/work/app', readFile });
        expect(claudeServers.map(s => [s.name, s.command, s.args])).toEqual([
            ['projMcp', 'python3', ['/work/app/mcp.py']],
            ['dotMcp', 'node', ['/work/app/dot-mcp.js']],
        ]);
    });
});

describe('killTurnCommands', () => {
    afterEach(() => vi.useRealTimers());

    it('SIGTERMs the group and every pid, then SIGKILLs after the grace', () => {
        vi.useFakeTimers();
        const signal = vi.fn();
        const plan = turnCommands(200, agentTree(200, before), during, ALMA);
        expect(killTurnCommands(plan, { signal, graceMs: 2000 })).toBe(4);
        expect(signal.mock.calls).toEqual([
            [-300, 'SIGTERM'],
            [300, 'SIGTERM'],
            [301, 'SIGTERM'],
            [302, 'SIGTERM'],
        ]);
        signal.mockClear();
        vi.advanceTimersByTime(1999);
        expect(signal).not.toHaveBeenCalled();
        vi.advanceTimersByTime(1);
        expect(signal.mock.calls.map(c => c[1])).toEqual(['SIGKILL', 'SIGKILL', 'SIGKILL', 'SIGKILL']);
    });

    it('a process already gone is not an error', () => {
        const signal = vi.fn((pid: number) => {
            if (pid === 301) throw Object.assign(new Error('ESRCH'), { code: 'ESRCH' });
        });
        const plan = turnCommands(200, agentTree(200, before), during, ALMA);
        expect(killTurnCommands(plan, { signal, graceMs: 0 })).toBe(3);
    });

    it('an empty plan signals nothing', () => {
        const signal = vi.fn();
        expect(killTurnCommands({ roots: [], pids: [], groups: [] }, { signal })).toBe(0);
        expect(signal).not.toHaveBeenCalled();
    });
});

/** Real processes: a stand-in agent that keeps a helper, then runs this turn's commands. */
describe.skipIf(process.platform === 'win32')('with real processes', () => {
    const AGENT = `
        const { spawn } = require('child_process');
        const keep = { stdio: 'ignore' };
        spawn('sh', ['-c', 'sleep 120; :'], keep); // the agent's own, from before the turn
        require('readline').createInterface({ input: process.stdin }).on('line', () => {
            const shell = spawn('sh', ['-c', 'sleep 120; :'], { ...keep, detached: true }); // codex: own group
            const bare = spawn('sleep', ['120'], { ...keep, detached: true }); // zsh -lc "sleep" exec'd in place
            const inline = spawn('sh', ['-c', 'sleep 120; :'], keep); // a shell in the agent's group
            const helper = spawn(process.execPath, ['-e', 'setTimeout(() => {}, 120000)'], keep); // node_repl-like
            setTimeout(() => console.log([shell.pid, bare.pid, inline.pid, helper.pid].join(' ')), 300);
        });
        console.log('ready');
    `;
    const alive = (pid: number) => {
        try {
            process.kill(pid, 0);
            return true;
        } catch {
            return false;
        }
    };
    const until = async (cond: () => boolean, ms = 5000) => {
        for (const end = Date.now() + ms; Date.now() < end && !cond(); ) await new Promise(r => setTimeout(r, 50));
        return cond();
    };

    it('listProcessCmdLines reads real command lines on POSIX', async () => {
        const cmds = await listProcessCmdLines([process.pid]);
        expect(cmds.get(process.pid)).toBeTruthy();
    });

    it("Stop kills the turn's commands and their children; the agent's own processes live on", async () => {
        const agent = spawn(process.execPath, ['-e', AGENT], { stdio: ['pipe', 'pipe', 'inherit'] });
        const lines = createInterface({ input: agent.stdout! })[Symbol.asyncIterator]();
        let tree: number[] = [];
        try {
            expect((await lines.next()).value).toBe('ready');
            await new Promise(r => setTimeout(r, 300));
            const baseline = agentTree(agent.pid!, await listProcessesDetailed());
            agent.stdin!.write('go\n');
            const [shell, bare, inline, helper] = String((await lines.next()).value)
                .split(' ')
                .map(Number);

            const table = await listProcessesDetailed();
            tree = [...agentTree(agent.pid!, table)];
            const ownPgid = table.find(x => x.pid === process.pid)?.pgid;
            const plan = turnCommands(agent.pid!, baseline, table, ownPgid);
            expect(plan.roots.map(r => r.pid).sort()).toEqual([shell, bare, inline].sort());
            expect(plan.groups.sort()).toEqual([shell, bare].sort());
            const shellChild = table.find(x => x.ppid === shell)?.pid;
            expect(shellChild).toBeDefined();
            expect(plan.pids).toContain(shellChild);

            killTurnCommands(plan, { graceMs: 1000 });
            expect(await until(() => ![shell, bare, inline, shellChild!].some(alive))).toBe(true);
            expect(alive(helper)).toBe(true);
            expect(alive(agent.pid!)).toBe(true);
            for (const pid of baseline) expect(alive(pid)).toBe(true);
        } finally {
            for (const pid of tree) {
                try {
                    process.kill(pid, 'SIGKILL');
                } catch {
                    /* gone */
                }
            }
            agent.kill('SIGKILL');
        }
    }, 15_000);
});
