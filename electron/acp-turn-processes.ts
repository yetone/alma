/**
 * Stop takes the command the agent is running, not only the agent's turn.
 *
 * session/cancel ends codex's turn (turn_aborted), but the command codex had
 * started kept running to its end: `sleep 30` stopped on its third second
 * still slept 30 (Discord: jplay0647). The agent spawns its commands itself
 * (Alma advertises no ACP `terminal` capability, so there is no
 * terminal/kill to send), as descendants of the agent process Alma spawned:
 *
 *   npm exec → sh -c codex-acp → codex-acp → codex app-server → [sandbox-exec] → zsh -lc "sleep 30" → sleep
 *
 * The tree also holds the agent's own long-lived processes — that `sh -c`
 * wrapper, app-server, node_repl, MCP servers, a background terminal from an
 * earlier turn — which must survive a Stop. So the tree is read when a prompt
 * starts (the baseline); on Stop, a process that is new since then and whose
 * parent is not is a command of this turn when it is a shell (or the sandbox
 * wrapper codex runs one in), or when it leads a process group of its own.
 * The second matters: `zsh -lc "sleep 30"` execs `sleep` in place (and so
 * does sandbox-exec), so the command's pid shows as `sleep`; codex starts each
 * command in its own process group (it kills that group on a timeout). A new
 * helper that stays in its parent's group (node_repl) is left alone. A
 * command is killed with its process group (when it leads one) and every
 * descendant: SIGTERM, then SIGKILL after a grace.
 *
 * POSIX only; on Windows the turn's commands are left to session/cancel.
 */
import { execFile } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { descendantsOf } from './acp-dispose';

export interface ProcessInfo {
    pid: number;
    ppid: number;
    pgid: number;
    /** Executable name or path (`ps -o comm`, or Process Name on Windows). */
    comm: string;
    /** Optional full command line (populated on Windows for agent-infra filtering). */
    cmdLine?: string;
}

/** Parse `ps -A -o pid=,ppid=,pgid=,comm=`; comm may contain spaces. */
export function parsePsDetailed(output: string): ProcessInfo[] {
    const rows: ProcessInfo[] = [];
    for (const line of output.split('\n')) {
        const m = line.trim().match(/^(\d+)\s+(\d+)\s+(\d+)\s+(.+)$/);
        if (m) rows.push({ pid: Number(m[1]), ppid: Number(m[2]), pgid: Number(m[3]), comm: m[4].trim() });
    }
    return rows;
}

const WINDOWS_PS_DETAILED =
    "[Console]::OutputEncoding=[Text.Encoding]::UTF8; Get-CimInstance Win32_Process | ForEach-Object { \"{0}`t{1}`t{2}`t{3}\" -f $_.ProcessId, $_.ParentProcessId, $_.Name, ($_.CommandLine -replace '[\\r\\n]+',' ') }";

/** Parse tab-separated `ProcessId\tParentProcessId\tName\tCommandLine` from Windows CIM. */
export function parseWindowsProcessesDetailed(output: string): ProcessInfo[] {
    const rows: ProcessInfo[] = [];
    for (const raw of output.split(/\r?\n/)) {
        if (!raw.trim()) continue;
        const [pidStr, ppidStr, name, ...rest] = raw.split('\t');
        if (!/^\d+$/.test(pidStr?.trim() ?? '') || !/^\d+$/.test(ppidStr?.trim() ?? '')) continue;
        const comm = (name ?? '').trim();
        const cmdLine = rest.join('\t').trim();
        rows.push({
            pid: Number(pidStr.trim()),
            ppid: Number(ppidStr.trim()),
            pgid: 0,
            comm,
            ...(cmdLine ? { cmdLine } : {}),
        });
    }
    return rows;
}

export function listProcessesDetailed(): Promise<ProcessInfo[]> {
    if (process.platform === 'win32') {
        return new Promise(resolve => {
            execFile(
                'powershell.exe',
                ['-NoProfile', '-NonInteractive', '-Command', WINDOWS_PS_DETAILED],
                { encoding: 'utf8', timeout: 5000, maxBuffer: 32 * 1024 * 1024, windowsHide: true },
                (err, stdout) => {
                    resolve(err && !stdout ? [] : parseWindowsProcessesDetailed(stdout));
                }
            );
        });
    }
    return new Promise(resolve => {
        execFile('ps', ['-A', '-o', 'pid=,ppid=,pgid=,comm='], { encoding: 'utf8', timeout: 3000 }, (err, stdout) => {
            resolve(err ? [] : parsePsDetailed(stdout));
        });
    });
}

/** Parse `ps -ww -o pid=,args= -p ...` output into a pid → full command-line map. */
export function parsePsCmdLines(output: string): Map<number, string> {
    const out = new Map<number, string>();
    for (const line of output.split('\n')) {
        const m = line.trim().match(/^(\d+)\s+(.+)$/);
        if (m) out.set(Number(m[1]), m[2].trim());
    }
    return out;
}

/**
 * Lazily fetch full command lines for specific POSIX PIDs (chunked for safety).
 * On Windows, `listProcessesDetailed()` already populates `cmdLine` via CIM.
 */
export async function listProcessCmdLines(pids: readonly number[]): Promise<Map<number, string>> {
    const out = new Map<number, string>();
    if (process.platform === 'win32' || pids.length === 0) return out;
    const unique = [...new Set(pids.filter(pid => Number.isInteger(pid) && pid > 0))];
    if (unique.length === 0) return out;
    const chunkSize = 100;
    for (let i = 0; i < unique.length; i += chunkSize) {
        const chunk = unique.slice(i, i + chunkSize);
        const parsed = await new Promise<Map<number, string>>(resolve => {
            execFile(
                'ps',
                ['-ww', '-o', 'pid=,args=', '-p', chunk.join(',')],
                { encoding: 'utf8', timeout: 3000, maxBuffer: 8 * 1024 * 1024 },
                (err, stdout) => {
                    resolve(err && !stdout ? new Map() : parsePsCmdLines(stdout));
                }
            );
        });
        for (const [pid, cmd] of parsed) out.set(pid, cmd);
    }
    return out;
}

/** What runs a model's command: a shell, or the sandbox wrapper codex starts one in. */
const COMMAND_ROOTS = new Set(['sh', 'bash', 'zsh', 'dash', 'ksh', 'fish', 'tcsh', 'csh', 'nu', 'pwsh', 'sandbox-exec', 'codex-linux-sandbox']);

const SHELL_WRAPPERS = new Set(['sh', 'bash', 'dash', 'zsh', 'ksh', 'cmd.exe']);

const WINDOWS_COMMAND_ROOTS = new Set([
    'cmd.exe',
    'powershell.exe',
    'pwsh.exe',
    'bash.exe',
    'sh.exe',
    'zsh.exe',
    'fish.exe',
    'nu.exe',
    'wsl.exe',
    'git-bash.exe',
    'mintty.exe',
]);

const WINDOWS_CONSOLE_PLUMBING = new Set(['conhost.exe', 'openconsole.exe', 'csrss.exe', 'werfault.exe', 'dllhost.exe', 'fontdrvhost.exe']);

const CONSOLE_PLUMBING_COMMS = new Set(['conhost', 'conhost.exe', 'openconsole', 'openconsole.exe']);

/**
 * Dedicated agent-owned helper binaries that are unconditionally internal
 * infrastructure even when spawned in their own process group (e.g.
 * `codex-code-mode-host` starts with `pgid === pid`). Their descendants are
 * still inspected so actual background jobs spawned beneath a helper survive.
 */
const DEDICATED_AGENT_HELPER_COMMS = new Set([
    'codex-acp',
    'codex-acp.exe',
    'codex-code-mode-host',
    'codex-code-mode-host.exe',
    'claude-agent-acp',
    'claude-agent-acp.exe',
    'claude-code-acp',
    'claude-code-acp.exe',
    'agy-acp',
    'agy-acp.exe',
    'antigravity',
    'antigravity.exe',
    'magpie',
    'magpie.exe',
    'cua_node',
    'cua_node.exe',
]);

/**
 * Agent main binaries: dedicated helpers unless their command line shows a
 * user-invoked subagent/batch run (`codex exec ...`, `claude -p ...`).
 */
const AGENT_BINARY_COMMS = new Set(['codex', 'codex.exe', 'claude', 'claude.exe', 'claude-code', 'claude-code.exe', 'agy', 'agy.exe']);

/**
 * Generic JS runtimes/launchers: on POSIX, treated as agent helpers only when
 * staying in the baseline agent's process group as a direct baseline child
 * (e.g. `node_repl`), OR when verified by command-line infra markers /
 * configured stdio MCP servers. Never blanket-exempted across process groups.
 */
const GENERIC_SAME_GROUP_INFRA_COMMS = new Set(['node', 'node.exe', 'npm', 'npx']);

const NODE_INFRA_MARKERS = [
    'node_repl',
    'code-mode-host',
    'codex-acp',
    'claude-code-acp',
    'claude-agent-acp',
    '@anthropic-ai/claude-code',
    'acp_tool_proxy_port',
    'mcp protocol version',
    'tool-proxy',
    'mcp-server',
    '@mcpc-tech/acp-ai-provider',
    'cua_node',
];

const PACKAGE_LAUNCHERS = new Set(['npx', 'npm', 'pnpx', 'pnpm', 'bunx', 'yarn', 'uvx', 'uv', 'pipx']);

const LAUNCHER_SUBCOMMANDS = new Set(['exec', 'dlx', 'run', 'tool']);

const LAUNCHER_VALUE_FLAGS = new Set([
    '-p',
    '--package',
    '--from',
    '--with',
    '--with-editable',
    '--with-requirements',
    '--python',
    '--directory',
    '-c',
    '--project',
    '--prefix',
    '--index-url',
    '--extra-index-url',
    '--find-links',
    '--cache-dir',
    '--cwd',
]);

const RUNTIME_VALUE_FLAGS = new Set([
    '-r',
    '--require',
    '--import',
    '--loader',
    '--experimental-loader',
    '--conditions',
    '-c',
    '--env-file',
    '--env-file-if-exists',
    '--max-old-space-size',
    '-w',
    '-x',
    '--check-hash-based-pycs',
    '-cp',
    '-classpath',
    '--class-path',
    '-i',
]);

const GENERIC_MCP_TARGET_STOPWORDS = new Set([
    'run',
    'exec',
    'start',
    'serve',
    'stdio',
    'mcp',
    'server',
    'index',
    'main',
    'app',
    'cli',
    'bin',
    'dist',
    'src',
    'node',
    'npm',
    'npx',
    'python',
    'python3',
    'uv',
    'uvx',
    'bun',
    'bunx',
    'deno',
    'pnpm',
    'pnpx',
    'yarn',
    'pipx',
    'sh',
    'bash',
    'zsh',
    'cmd',
    'powershell',
    'pwsh',
]);

const SHELL_CHAIN_RE = /(?:\r|\n|&&|\|\||[;|&`]|[$][(])/;

export interface ConfiguredStdioMcpServer {
    name?: string;
    command: string;
    args?: string[];
    cwd?: string;
}

export interface BackgroundProcessOptions {
    /** Configured local stdio MCP servers owned by this session (Alma + agent config). */
    mcpServers?: readonly ConfiguredStdioMcpServer[];
    /** Home directory for `~` expansion in configured MCP paths. */
    homeDir?: string;
}

export const ACP_PERSISTENT_DEFER_WARN_PASSES = 3;

export function shouldWarnPersistentDeferral(deferCount: number): boolean {
    return (
        deferCount >= ACP_PERSISTENT_DEFER_WARN_PASSES &&
        (deferCount === ACP_PERSISTENT_DEFER_WARN_PASSES || (deferCount - ACP_PERSISTENT_DEFER_WARN_PASSES) % 5 === 0)
    );
}

export function baseNameCrossPlatform(comm: string): string {
    const trimmed = comm.trim();
    const sep = Math.max(trimmed.lastIndexOf('/'), trimmed.lastIndexOf('\\'));
    const base = sep >= 0 ? trimmed.slice(sep + 1) : trimmed;
    return base.replace(/^-/, '');
}

export function formatBackgroundProcesses(procs: ProcessInfo[]): string {
    const limit = 3;
    const shown = procs.slice(0, limit).map(p => `${p.pid} ${baseNameCrossPlatform(p.comm)}`);
    if (procs.length > limit) {
        shown.push(`+${procs.length - limit} more`);
    }
    return shown.join(', ');
}

/** Diagnostic summary for persistently deferred sessions (no raw cmdLine args/secrets). */
export function formatBackgroundProcessDiagnostics(procs: ProcessInfo[], table: ProcessInfo[]): string {
    const byPid = new Map(table.map(p => [p.pid, p]));
    const limit = 3;
    const shown = procs.slice(0, limit).map(p => {
        const parent = byPid.get(p.ppid);
        const parentPgid = parent?.pgid ?? 0;
        const base = baseNameCrossPlatform(p.comm);
        if (p.pgid > 0 || parentPgid > 0) {
            return `pid=${p.pid} ppid=${p.ppid} pgid=${p.pgid} parentPgid=${parentPgid} comm=${base}`;
        }
        return `pid=${p.pid} ppid=${p.ppid} comm=${base}`;
    });
    if (procs.length > limit) {
        shown.push(`+${procs.length - limit} more`);
    }
    return shown.join(', ');
}

function stripExeExt(baseLower: string): string {
    return baseLower.replace(/\.(?:exe|cmd|bat|com)$/, '');
}

function runtimeFamilyOf(baseLower: string): string {
    const b = stripExeExt(baseLower);
    if (b === 'node') return 'node';
    if (b === 'python' || b === 'pythonw' || b === 'py' || /^python3(?:\.\d+)*$/.test(b)) return 'python';
    if (b === 'deno') return 'deno';
    if (b === 'bun') return 'bun';
    if (b === 'ruby') return 'ruby';
    if (b === 'perl') return 'perl';
    if (b === 'java' || b === 'javaw') return 'java';
    if (b === 'php') return 'php';
    if (b === 'dotnet') return 'dotnet';
    if (b === 'go') return 'go';
    if (b === 'cargo') return 'cargo';
    if (COMMAND_ROOTS.has(b) || b === 'cmd' || b === 'powershell' || b === 'wsl' || b === 'git-bash' || b === 'mintty') return 'shell';
    return '';
}

export function tokenizeCommandLine(cmdLine: string): string[] {
    const out: string[] = [];
    let cur = '';
    let quote: '"' | "'" | '' = '';
    let inToken = false;
    for (let i = 0; i < cmdLine.length; i++) {
        const ch = cmdLine[i];
        if (quote) {
            if (ch === quote) {
                quote = '';
            } else if (quote === '"' && ch === '\\' && i + 1 < cmdLine.length && (cmdLine[i + 1] === '"' || cmdLine[i + 1] === '\\')) {
                cur += cmdLine[++i];
            } else {
                cur += ch;
            }
            inToken = true;
            continue;
        }
        if (ch === '"' || ch === "'") {
            quote = ch;
            inToken = true;
            continue;
        }
        if (/\s/.test(ch)) {
            if (inToken) {
                out.push(cur);
                cur = '';
                inToken = false;
            }
            continue;
        }
        cur += ch;
        inToken = true;
    }
    if (inToken) out.push(cur);
    return out;
}

function isUserSubagentInvocation(baseLower: string, cmdLine: string | undefined): boolean {
    if (!cmdLine) return false;
    const tokens = tokenizeCommandLine(cmdLine);
    if (tokens.length < 2) return false;
    const b = stripExeExt(baseLower);
    if (b === 'codex') {
        for (let i = 1; i < tokens.length; i++) {
            const t = tokens[i];
            if (t === '--') break;
            if (t.startsWith('-')) {
                if (
                    (t === '-c' || t === '--config' || t === '-p' || t === '--profile' || t === '-m' || t === '--model' || t === '-C' || t === '--cd') &&
                    i + 1 < tokens.length
                ) {
                    i++;
                }
                continue;
            }
            return t === 'exec' || t === 'e';
        }
        return false;
    }
    if (b === 'claude' || b === 'claude-code') {
        for (let i = 1; i < tokens.length; i++) {
            const t = tokens[i];
            if (t === '--') break;
            if (t === '-p' || t === '--print') return true;
        }
    }
    return false;
}

function isVerifiedNodeInfra(cmdLine: string | undefined): boolean {
    const cmd = cmdLine?.toLowerCase() ?? '';
    if (!cmd) return false;
    return NODE_INFRA_MARKERS.some(marker => cmd.includes(marker));
}

function isVerifiedAgentHelper(baseLower: string, cmdLine: string | undefined): boolean {
    if (!baseLower || CONSOLE_PLUMBING_COMMS.has(baseLower)) return true;
    if (DEDICATED_AGENT_HELPER_COMMS.has(baseLower) || baseLower.startsWith('language_server_')) return true;
    if (AGENT_BINARY_COMMS.has(baseLower)) {
        return !isUserSubagentInvocation(baseLower, cmdLine);
    }
    if ((baseLower === 'git' || baseLower === 'git.exe') && cmdLine?.toLowerCase().includes('fsmonitor--daemon run')) {
        return true;
    }
    if ((baseLower === 'node' || baseLower === 'node.exe') && isVerifiedNodeInfra(cmdLine)) {
        return true;
    }
    return false;
}

function normalizePathSlashes(p: string): string {
    return p.replace(/\\/g, '/').replace(/\/+/g, '/').replace(/\/$/, '').toLowerCase();
}

function expandHome(raw: string, homeDir?: string): string {
    if (!homeDir) return raw;
    if (raw === '~') return homeDir;
    if (raw.startsWith('~/') || raw.startsWith('~\\')) return path.join(homeDir, raw.slice(2));
    return raw;
}

function extractPackageNameTokens(spec: string): string[] {
    const trimmed = spec.trim();
    if (!trimmed || trimmed.startsWith('-')) return [];
    const out: string[] = [];
    const add = (tok: string) => {
        const lower = tok.trim().toLowerCase();
        if (lower.length >= 2 && !GENERIC_MCP_TARGET_STOPWORDS.has(lower) && !out.includes(lower)) {
            out.push(lower);
        }
    };
    // Strip npm version suffix (`@scope/pkg@1.2.3` -> `@scope/pkg`, `pkg@latest` -> `pkg`).
    let clean = trimmed;
    if (clean.startsWith('@')) {
        const slash = clean.indexOf('/');
        if (slash > 0) {
            const at = clean.indexOf('@', slash + 1);
            if (at > 0) clean = clean.slice(0, at);
            add(clean);
            add(clean.slice(slash + 1));
        }
    } else {
        const at = clean.indexOf('@');
        if (at > 0) clean = clean.slice(0, at);
        // Strip Python PEP 508 extras/version (`mcp-server[all]>=0.1` -> `mcp-server`).
        clean = clean.replace(/\[[^\]]*\]/, '').replace(/(?:==|>=|<=|~=|!=|>|<).*/, '');
        add(clean);
        if (clean.includes('-')) add(clean.replace(/-/g, '_'));
        if (clean.includes('_')) add(clean.replace(/_/g, '-'));
    }
    return out;
}

interface CompiledMcpMatcher {
    kind: 'launcher' | 'runtime' | 'binary';
    cmdBase: string;
    cmdStem: string;
    runtimeFamily: string;
    pathTargets: string[];
    nameTargets: string[];
    allowShellChain: boolean;
}

function addTargetFromArg(arg: string, cwd: string | undefined, homeDir: string | undefined, pathTargets: string[], nameTargets: string[]): void {
    const trimmed = arg.trim();
    if (!trimmed) return;
    const expanded = expandHome(trimmed, homeDir);
    if (expanded.includes('/') || expanded.includes('\\')) {
        const norm = normalizePathSlashes(expanded);
        if (norm && !pathTargets.includes(norm)) pathTargets.push(norm);
        if (cwd && !path.isAbsolute(expanded)) {
            const resolved = normalizePathSlashes(path.resolve(cwd, expanded));
            if (resolved && !pathTargets.includes(resolved)) pathTargets.push(resolved);
        }
        return;
    }
    for (const tok of extractPackageNameTokens(trimmed)) {
        if (!nameTargets.includes(tok)) nameTargets.push(tok);
    }
    // Python dotted module (`foo.bar` -> also match `foo/bar`).
    if (trimmed.includes('.') && !trimmed.startsWith('.') && !/\.(?:py|js|mjs|cjs|ts|exe|cmd|bat|jar)$/i.test(trimmed)) {
        const slashed = trimmed.replace(/\./g, '/').toLowerCase();
        if (slashed && !pathTargets.includes(slashed)) pathTargets.push(slashed);
    }
}

function compileMcpMatcher(server: ConfiguredStdioMcpServer, homeDir?: string): CompiledMcpMatcher | null {
    const command = server.command?.trim();
    if (!command) return null;
    const cmdBase = baseNameCrossPlatform(command).toLowerCase();
    const cmdStem = stripExeExt(cmdBase);
    if (!cmdStem) return null;
    const args = (server.args ?? []).filter((a): a is string => typeof a === 'string' && a.trim().length > 0);
    const pathTargets: string[] = [];
    const nameTargets: string[] = [];
    const cwd = server.cwd;

    if (PACKAGE_LAUNCHERS.has(cmdStem)) {
        const pkgFlagTargets: string[] = [];
        let seenPositional = false;
        let inSubRuntime = false;
        for (let i = 0; i < args.length; i++) {
            const a = args[i].trim();
            const lower = a.toLowerCase();
            if (!seenPositional) {
                if (a === '--') {
                    seenPositional = true;
                    continue;
                }
                if (LAUNCHER_SUBCOMMANDS.has(lower)) continue;
                if (LAUNCHER_VALUE_FLAGS.has(lower)) {
                    const next = args[i + 1];
                    if (next !== undefined) {
                        if (lower === '-p' || lower === '--package' || lower === '--from') {
                            addTargetFromArg(next, cwd, homeDir, pathTargets, pkgFlagTargets);
                        }
                        i++;
                    }
                    continue;
                }
                if (a.startsWith('-')) {
                    const eq = a.indexOf('=');
                    if (eq > 0) {
                        const flag = lower.slice(0, eq);
                        if (flag === '--package' || flag === '--from') {
                            addTargetFromArg(a.slice(eq + 1), cwd, homeDir, pathTargets, pkgFlagTargets);
                        }
                    }
                    continue;
                }
                seenPositional = true;
                const rt = runtimeFamilyOf(baseNameCrossPlatform(a).toLowerCase());
                if (rt && rt !== 'shell') {
                    inSubRuntime = true;
                    continue;
                }
                addTargetFromArg(a, cwd, homeDir, pathTargets, nameTargets);
                break;
            }
            if (inSubRuntime) {
                if (lower === '-m' || lower === '-jar') {
                    const next = args[i + 1];
                    if (next) addTargetFromArg(next, cwd, homeDir, pathTargets, nameTargets);
                    break;
                }
                if (a.startsWith('-')) {
                    if (RUNTIME_VALUE_FLAGS.has(lower) && i + 1 < args.length) i++;
                    continue;
                }
                addTargetFromArg(a, cwd, homeDir, pathTargets, nameTargets);
                break;
            }
            // Positional right after `--`
            const rt = runtimeFamilyOf(baseNameCrossPlatform(a).toLowerCase());
            if (rt && rt !== 'shell') {
                inSubRuntime = true;
                continue;
            }
            addTargetFromArg(a, cwd, homeDir, pathTargets, nameTargets);
            break;
        }
        for (const tok of pkgFlagTargets) {
            if (!nameTargets.includes(tok)) nameTargets.push(tok);
        }
        if (pathTargets.length === 0 && nameTargets.length === 0) return null;
        return { kind: 'launcher', cmdBase, cmdStem, runtimeFamily: '', pathTargets, nameTargets, allowShellChain: false };
    }

    const runtimeFamily = runtimeFamilyOf(cmdBase);
    if (runtimeFamily) {
        let allowShellChain = false;
        if (runtimeFamily === 'shell') {
            for (let i = 0; i < args.length; i++) {
                const lower = args[i].toLowerCase();
                if ((lower === '-c' || lower === '-lc' || lower === '/c' || lower === '-command') && i + 1 < args.length) {
                    const shellPayload = args[i + 1];
                    allowShellChain = SHELL_CHAIN_RE.test(shellPayload);
                    const subTokens = tokenizeCommandLine(shellPayload);
                    for (const tok of subTokens) {
                        if (tok.startsWith('-')) continue;
                        const tokRt = runtimeFamilyOf(baseNameCrossPlatform(tok).toLowerCase());
                        if (tokRt) continue;
                        addTargetFromArg(tok, cwd, homeDir, pathTargets, nameTargets);
                        if (pathTargets.length > 0 || nameTargets.length > 0) break;
                    }
                    break;
                }
            }
        } else {
            for (let i = 0; i < args.length; i++) {
                const a = args[i].trim();
                const lower = a.toLowerCase();
                if (lower === '-m' || lower === '-jar') {
                    const next = args[i + 1];
                    if (next) addTargetFromArg(next, cwd, homeDir, pathTargets, nameTargets);
                    break;
                }
                if (lower === 'run' && (runtimeFamily === 'deno' || runtimeFamily === 'bun' || runtimeFamily === 'go' || runtimeFamily === 'cargo')) {
                    continue;
                }
                if (a.startsWith('-')) {
                    if (RUNTIME_VALUE_FLAGS.has(lower) && i + 1 < args.length) i++;
                    continue;
                }
                addTargetFromArg(a, cwd, homeDir, pathTargets, nameTargets);
                break;
            }
        }
        // Never emit a wildcard matcher for a generic runtime (python/node/sh) with no target.
        if (pathTargets.length === 0 && nameTargets.length === 0) return null;
        return { kind: 'runtime', cmdBase, cmdStem, runtimeFamily, pathTargets, nameTargets, allowShellChain };
    }

    // Dedicated custom MCP executable (e.g. `/opt/homebrew/bin/github-mcp-server`).
    for (const a of args) {
        if (a.includes('/') || a.includes('\\')) {
            addTargetFromArg(a, cwd, homeDir, pathTargets, nameTargets);
        }
    }
    return { kind: 'binary', cmdBase, cmdStem, runtimeFamily: '', pathTargets, nameTargets, allowShellChain: false };
}

function tokenMatchesPathTarget(token: string, target: string): boolean {
    const norm = normalizePathSlashes(token);
    if (!norm) return false;
    if (norm === target) return true;
    // Relative configured path (`mcp/server.py`) matches absolute token ending with `/mcp/server.py`.
    if (!target.startsWith('/') && !/^[a-z]:\//.test(target) && norm.endsWith(`/${target}`)) return true;
    return false;
}

function tokenMatchesNameTarget(token: string, target: string): boolean {
    const norm = normalizePathSlashes(token);
    if (!norm) return false;
    if (norm === target) return true;
    // Handle `pkg@version` or `--flag=pkg`.
    const afterEq = norm.includes('=') ? norm.slice(norm.indexOf('=') + 1) : norm;
    if (afterEq === target) return true;
    if (afterEq.startsWith(`${target}@`)) return true;
    // Scoped package path segment (`.../node_modules/@scope/pkg/...`).
    if (target.includes('/') && (afterEq.endsWith(`/${target}`) || afterEq.includes(`/${target}/`))) return true;
    const segments = afterEq.split('/').filter(Boolean);
    for (let i = 0; i < segments.length; i++) {
        const seg = segments[i];
        if (seg === target) return true;
        // Basename without common script/binary extension on the final segment.
        if (i === segments.length - 1) {
            const stripped = seg.replace(/\.(?:py|js|mjs|cjs|ts|exe|cmd|bat)$/, '');
            if (stripped === target) return true;
        }
    }
    return false;
}

function tokensMatchTargets(tokens: readonly string[], matcher: CompiledMcpMatcher): boolean {
    if (matcher.pathTargets.length > 0) {
        for (const target of matcher.pathTargets) {
            if (tokens.some(tok => tokenMatchesPathTarget(tok, target))) return true;
        }
    }
    if (matcher.nameTargets.length > 0) {
        for (const target of matcher.nameTargets) {
            if (tokens.some(tok => tokenMatchesNameTarget(tok, target))) return true;
        }
    }
    return false;
}

function isLauncherCacheTransport(p: ProcessInfo, matcher: CompiledMcpMatcher): boolean {
    if (matcher.kind !== 'launcher' || !p.cmdLine) return false;
    const norm = normalizePathSlashes(p.cmdLine);
    const commBase = baseNameCrossPlatform(p.comm).toLowerCase();
    const tokens = tokenizeCommandLine(p.cmdLine);
    const argv0Base = tokens[0] ? baseNameCrossPlatform(tokens[0]).toLowerCase() : '';
    const family = runtimeFamilyOf(commBase) || runtimeFamilyOf(argv0Base);
    if (
        matcher.cmdStem === 'npx' ||
        matcher.cmdStem === 'npm' ||
        matcher.cmdStem === 'pnpx' ||
        matcher.cmdStem === 'pnpm' ||
        matcher.cmdStem === 'yarn' ||
        matcher.cmdStem === 'bunx'
    ) {
        return (family === 'node' || family === 'bun') && (norm.includes('/.npm/_npx/') || norm.includes('/node_modules/.bin/') || norm.includes('/dlx/'));
    }
    if (matcher.cmdStem === 'uvx' || matcher.cmdStem === 'uv' || matcher.cmdStem === 'pipx') {
        return family === 'python' && (norm.includes('/.cache/uv/') || norm.includes('/uv/archive') || norm.includes('/pipx/'));
    }
    return false;
}

function isLauncherProcess(p: ProcessInfo): boolean {
    const commBase = baseNameCrossPlatform(p.comm).toLowerCase();
    const commStem = stripExeExt(commBase);
    if (PACKAGE_LAUNCHERS.has(commStem)) return true;
    const haystack = p.cmdLine?.trim() || p.comm.trim();
    if (/^npm\s+exec\s+/i.test(haystack) || /^npm\s+exec\s+/i.test(p.comm.trim())) return true;
    const tokens = tokenizeCommandLine(haystack);
    const argv0Stem = tokens[0] ? stripExeExt(baseNameCrossPlatform(tokens[0]).toLowerCase()) : '';
    return PACKAGE_LAUNCHERS.has(argv0Stem);
}

function isCompatibleLauncherRuntime(cmdStem: string, pFamily: string): boolean {
    if (!pFamily || pFamily === 'shell') return false;
    if (cmdStem === 'uvx' || cmdStem === 'uv' || cmdStem === 'pipx') return pFamily === 'python';
    if (cmdStem === 'npx' || cmdStem === 'npm' || cmdStem === 'pnpx' || cmdStem === 'pnpm' || cmdStem === 'bunx' || cmdStem === 'yarn') {
        return pFamily === 'node' || pFamily === 'bun' || pFamily === 'deno';
    }
    return true;
}

function matchesMcpDirectly(p: ProcessInfo, matcher: CompiledMcpMatcher): boolean {
    const commBase = baseNameCrossPlatform(p.comm).toLowerCase();
    const commStem = stripExeExt(commBase);
    const haystack = p.cmdLine?.trim() || p.comm.trim();
    if (!haystack) return false;
    const tokens = tokenizeCommandLine(haystack);
    const argv0Base = tokens[0] ? baseNameCrossPlatform(tokens[0]).toLowerCase() : '';
    const argv0Stem = stripExeExt(argv0Base);
    const argTokens = tokens.length > 1 ? tokens.slice(1) : tokens;

    if (matcher.kind === 'binary') {
        if (commStem !== matcher.cmdStem && argv0Stem !== matcher.cmdStem) return false;
        if (p.cmdLine && matcher.pathTargets.length > 0) {
            return tokensMatchTargets(argTokens, matcher);
        }
        return true;
    }

    if (matcher.kind === 'runtime') {
        if (!p.cmdLine) return false;
        const pFamily = runtimeFamilyOf(commBase) || runtimeFamilyOf(argv0Base);
        if (pFamily !== matcher.runtimeFamily) return false;
        if (matcher.runtimeFamily === 'shell' && !matcher.allowShellChain && SHELL_CHAIN_RE.test(p.cmdLine)) {
            return false;
        }
        return tokensMatchTargets(argTokens, matcher);
    }

    // Launcher (`npx`, `npm exec`, `uvx`, `uv run`, `pnpm dlx`, `bunx`, ...).
    // 1) `npm exec <pkg>` rewrites process.title so `comm` itself is `npm exec <pkg>`.
    if (/^npm\s+exec\s+/i.test(haystack) || /^npm\s+exec\s+/i.test(p.comm.trim())) {
        return tokensMatchTargets(tokens, matcher);
    }
    // 2) Launcher process itself (`npx -y wigolo`, `uvx foo-mcp`, `node .../npx -y wigolo`).
    if (PACKAGE_LAUNCHERS.has(commStem) || PACKAGE_LAUNCHERS.has(argv0Stem)) {
        return tokensMatchTargets(argTokens, matcher);
    }
    // 3) Launched transport binary directly (`wigolo`, or `node .../.bin/wigolo`, or `python .../bin/foo-mcp`).
    if (matcher.nameTargets.includes(commStem) || matcher.nameTargets.includes(argv0Stem)) {
        return true;
    }
    const pFamily = runtimeFamilyOf(commBase) || runtimeFamilyOf(argv0Base);
    if (p.cmdLine && isCompatibleLauncherRuntime(matcher.cmdStem, pFamily)) {
        return tokensMatchTargets(argTokens, matcher);
    }
    return false;
}

/**
 * Parse `[mcp_servers.<name>]` local stdio definitions from Codex's `config.toml`.
 * Supports quoted table names, `enabled = false`, single/double-quoted strings,
 * and single- or multi-line `args = [ ... ]` arrays; ignores sub-tables (`.env`).
 */
export function parseCodexTomlMcpServers(text: string): Map<string, ConfiguredStdioMcpServer & { enabled?: boolean }> {
    const out = new Map<string, ConfiguredStdioMcpServer & { enabled?: boolean }>();
    let currentName: string | null = null;
    let collectingArgs = false;
    let argsBuf = '';

    const parseTomlStringList = (raw: string): string[] => {
        const res: string[] = [];
        let i = 0;
        while (i < raw.length) {
            const ch = raw[i];
            if (ch === '#') {
                while (i < raw.length && raw[i] !== '\n') i++;
                continue;
            }
            if (ch === '"') {
                i++;
                let val = '';
                while (i < raw.length && raw[i] !== '"') {
                    if (raw[i] === '\\' && i + 1 < raw.length) {
                        val += raw[++i];
                    } else {
                        val += raw[i];
                    }
                    i++;
                }
                i++;
                res.push(val);
                continue;
            }
            if (ch === "'") {
                i++;
                let val = '';
                while (i < raw.length && raw[i] !== "'") {
                    val += raw[i++];
                }
                i++;
                res.push(val);
                continue;
            }
            i++;
        }
        return res;
    };

    const stripTomlComment = (line: string): string => {
        let quote: '"' | "'" | '' = '';
        for (let i = 0; i < line.length; i++) {
            const ch = line[i];
            if (quote) {
                if (quote === '"' && ch === '\\') {
                    i++;
                    continue;
                }
                if (ch === quote) quote = '';
                continue;
            }
            if (ch === '"' || ch === "'") {
                quote = ch;
                continue;
            }
            if (ch === '#') return line.slice(0, i);
        }
        return line;
    };

    const parseTableHeader = (header: string): string[] => {
        const parts: string[] = [];
        let cur = '';
        let quote: '"' | "'" | '' = '';
        for (let i = 0; i < header.length; i++) {
            const ch = header[i];
            if (quote) {
                if (quote === '"' && ch === '\\' && i + 1 < header.length) {
                    cur += header[++i];
                } else if (ch === quote) {
                    quote = '';
                } else {
                    cur += ch;
                }
                continue;
            }
            if (ch === '"' || ch === "'") {
                quote = ch;
                continue;
            }
            if (ch === '.') {
                parts.push(cur.trim());
                cur = '';
                continue;
            }
            cur += ch;
        }
        if (cur.trim()) parts.push(cur.trim());
        return parts;
    };

    const ensureEntry = (name: string) => {
        let entry = out.get(name);
        if (!entry) {
            entry = { name, command: '', args: [] };
            out.set(name, entry);
        }
        return entry;
    };

    for (const rawLine of text.split(/\r?\n/)) {
        if (collectingArgs) {
            const stripped = stripTomlComment(rawLine);
            const closeIdx = stripped.indexOf(']');
            if (closeIdx >= 0) {
                argsBuf += '\n' + stripped.slice(0, closeIdx);
                if (currentName) {
                    ensureEntry(currentName).args = parseTomlStringList(argsBuf);
                }
                collectingArgs = false;
                argsBuf = '';
            } else {
                argsBuf += '\n' + stripped;
            }
            continue;
        }
        const line = stripTomlComment(rawLine).trim();
        if (!line) continue;
        if (line.startsWith('[[')) {
            currentName = null;
            continue;
        }
        const th = /^\[\s*(.+?)\s*\]$/.exec(line);
        if (th && !th[1].startsWith('[')) {
            const parts = parseTableHeader(th[1]);
            currentName = parts.length === 2 && parts[0] === 'mcp_servers' && parts[1] ? parts[1] : null;
            if (currentName) ensureEntry(currentName);
            continue;
        }
        if (!currentName) continue;
        const entry = ensureEntry(currentName);
        const cmdMatch = /^command\s*=\s*(?:"((?:[^"\\]|\\.)*)"|'([^']*)')$/.exec(line);
        if (cmdMatch) {
            entry.command = cmdMatch[1] !== undefined ? cmdMatch[1].replace(/\\(.)/g, '$1') : (cmdMatch[2] ?? '');
            continue;
        }
        const enabledMatch = /^enabled\s*=\s*(true|false)$/.exec(line);
        if (enabledMatch) {
            entry.enabled = enabledMatch[1] === 'true';
            continue;
        }
        const argsMatch = /^args\s*=\s*\[(.*)$/.exec(line);
        if (argsMatch) {
            const rest = argsMatch[1];
            const closeIdx = rest.indexOf(']');
            if (closeIdx >= 0) {
                entry.args = parseTomlStringList(rest.slice(0, closeIdx));
            } else {
                collectingArgs = true;
                argsBuf = rest;
            }
        }
    }
    return out;
}

function defaultReadTextFile(filePath: string): string | null {
    try {
        const stat = fs.statSync(filePath);
        if (stat.size > 8 * 1024 * 1024) return null;
        return fs.readFileSync(filePath, 'utf8');
    } catch {
        return null;
    }
}

/** Read local stdio MCP servers configured in Codex's user & project `config.toml`. */
export function readCodexConfigMcpServers(
    opts: {
        env?: NodeJS.ProcessEnv | { CODEX_HOME?: string };
        home?: string;
        cwd?: string | null;
        readFile?: (filePath: string) => string | null;
    } = {}
): ConfiguredStdioMcpServer[] {
    const home = opts.home ?? os.homedir();
    const readFile = opts.readFile ?? defaultReadTextFile;
    const rawCodexHome = (opts.env ?? process.env).CODEX_HOME?.trim();
    const codexHome = rawCodexHome ? expandHome(rawCodexHome, home) : path.join(home, '.codex');
    const files = [path.join(codexHome, 'config.toml')];
    if (opts.cwd) files.push(path.join(opts.cwd, '.codex', 'config.toml'));
    const merged = new Map<string, ConfiguredStdioMcpServer & { enabled: boolean }>();
    for (const file of files) {
        const text = readFile(file);
        if (!text) continue;
        for (const [name, entry] of parseCodexTomlMcpServers(text)) {
            const prev = merged.get(name);
            merged.set(name, {
                name,
                command: entry.command || prev?.command || '',
                args: entry.args?.length ? entry.args : (prev?.args ?? []),
                cwd: opts.cwd || undefined,
                enabled: entry.enabled ?? prev?.enabled ?? true,
            });
        }
    }
    const out: ConfiguredStdioMcpServer[] = [];
    for (const entry of merged.values()) {
        if (entry.enabled && entry.command) {
            out.push({ name: entry.name, command: entry.command, args: entry.args, cwd: entry.cwd });
        }
    }
    return out;
}

function collectJsonMcpServers(raw: unknown, cwd: string | undefined, into: Map<string, ConfiguredStdioMcpServer>): void {
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return;
    for (const [name, cfg] of Object.entries(raw as Record<string, unknown>)) {
        if (!cfg || typeof cfg !== 'object' || Array.isArray(cfg)) continue;
        const obj = cfg as Record<string, unknown>;
        if (obj.disabled === true || obj.enabled === false) {
            into.delete(name);
            continue;
        }
        if (typeof obj.command !== 'string' || !obj.command.trim()) continue;
        const args = Array.isArray(obj.args) ? obj.args.filter((a): a is string => typeof a === 'string') : [];
        into.set(name, { name, command: obj.command.trim(), args, cwd });
    }
}

/** Read local stdio MCP servers configured in Claude Code's `~/.claude.json` and `<cwd>/.mcp.json`. */
export function readClaudeConfigMcpServers(
    opts: {
        home?: string;
        cwd?: string | null;
        readFile?: (filePath: string) => string | null;
    } = {}
): ConfiguredStdioMcpServer[] {
    const home = opts.home ?? os.homedir();
    const readFile = opts.readFile ?? defaultReadTextFile;
    const cwd = opts.cwd || undefined;
    const merged = new Map<string, ConfiguredStdioMcpServer>();

    const claudeJson = readFile(path.join(home, '.claude.json'));
    if (claudeJson) {
        try {
            const parsed = JSON.parse(claudeJson) as Record<string, unknown>;
            collectJsonMcpServers(parsed.mcpServers, cwd, merged);
            if (cwd && parsed.projects && typeof parsed.projects === 'object') {
                const proj = (parsed.projects as Record<string, unknown>)[cwd];
                if (proj && typeof proj === 'object') {
                    collectJsonMcpServers((proj as Record<string, unknown>).mcpServers, cwd, merged);
                }
            }
        } catch {
            // ignore malformed ~/.claude.json
        }
    }

    if (cwd) {
        const projectMcp = readFile(path.join(cwd, '.mcp.json'));
        if (projectMcp) {
            try {
                const parsed = JSON.parse(projectMcp) as Record<string, unknown>;
                collectJsonMcpServers(parsed.mcpServers, cwd, merged);
            } catch {
                // ignore malformed .mcp.json
            }
        }
    }

    return [...merged.values()];
}

function isWindowsAgentInfra(baseLower: string, p: ProcessInfo): boolean {
    if (baseLower !== 'node.exe') {
        return isVerifiedAgentHelper(baseLower, p.cmdLine) || GENERIC_SAME_GROUP_INFRA_COMMS.has(baseLower);
    }
    return isVerifiedNodeInfra(p.cmdLine);
}

export function isCommandRoot(comm: string): boolean {
    // A login shell shows as "-zsh".
    return COMMAND_ROOTS.has(path.basename(comm).replace(/^-/, ''));
}

/**
 * Active turn-spawned background worker roots still alive under `agentPid`
 * that were not part of `baseline` (ignoring OS console plumbing, verified
 * agent-owned helpers even in separate process groups, and verified idle local
 * stdio MCP transports). Descendants of helpers and MCP servers are still
 * inspected so actual background jobs spawned beneath them survive.
 */
export function backgroundProcesses(
    agentPid: number,
    baseline: ReadonlySet<number> | null | undefined,
    table: ProcessInfo[],
    platform: NodeJS.Platform = process.platform,
    options?: BackgroundProcessOptions
): ProcessInfo[] {
    if (!agentPid || agentPid <= 0 || !baseline || table.length === 0) return [];
    const byPid = new Map(table.map(p => [p.pid, p]));
    const fresh = descendantsOf(agentPid, table).filter(pid => !baseline.has(pid));
    if (fresh.length === 0) return [];

    const childrenByPid = new Map<number, ProcessInfo[]>();
    for (const row of table) {
        if (row.pid === row.ppid) continue;
        const list = childrenByPid.get(row.ppid);
        if (list) list.push(row);
        else childrenByPid.set(row.ppid, [row]);
    }

    const homeDir = options?.homeDir ?? os.homedir();
    const mcpMatchers: CompiledMcpMatcher[] = [];
    for (const srv of options?.mcpServers ?? []) {
        const compiled = compileMcpMatcher(srv, homeDir);
        if (compiled) mcpMatchers.push(compiled);
    }

    const leadsOwnGroup = (p: ProcessInfo): boolean => {
        if (p.pgid <= 0 || p.pgid !== p.pid) return false;
        const parent = byPid.get(p.ppid);
        return !parent || p.pgid !== parent.pgid;
    };
    const inDifferentGroup = (p: ProcessInfo): boolean => {
        if (p.pgid <= 0) return false;
        const parent = byPid.get(p.ppid);
        return !!parent && parent.pgid > 0 && p.pgid !== parent.pgid;
    };
    const inDetachedGroup = (p: ProcessInfo): boolean => {
        if (p.pgid <= 0) return false;
        let cur: ProcessInfo | undefined = p;
        const seen = new Set<number>();
        while (cur && !seen.has(cur.pid)) {
            seen.add(cur.pid);
            const parent = byPid.get(cur.ppid);
            if (!parent) return false;
            if (baseline.has(parent.pid)) {
                return parent.pgid > 0 && p.pgid !== parent.pgid;
            }
            cur = parent;
        }
        return false;
    };

    const matchedMcpLauncher = new Map<number, CompiledMcpMatcher>();
    const matchConfiguredMcp = (p: ProcessInfo, baseLower: string): { matcher: CompiledMcpMatcher; handoff: boolean } | null => {
        if (mcpMatchers.length === 0) return null;
        for (const m of mcpMatchers) {
            if (matchesMcpDirectly(p, m)) {
                return { matcher: m, handoff: m.kind === 'launcher' && isLauncherProcess(p) };
            }
        }
        // Immediate handoff from a matched package launcher (e.g. `npm exec @scope/pkg` ->
        // `sh -c bin` -> `node .../.npm/_npx/.../node_modules/.bin/bin`). Only the launcher
        // and its intermediate shell wrapper propagate `handoff`, so descendants spawned by
        // the MCP server itself are never granted launcher handoff privileges.
        const parentMatcher = matchedMcpLauncher.get(p.ppid);
        if (parentMatcher) {
            if (isLauncherCacheTransport(p, parentMatcher)) {
                return { matcher: parentMatcher, handoff: false };
            }
            if (SHELL_WRAPPERS.has(baseLower)) {
                const cmd = p.cmdLine?.trim() ?? '';
                if (cmd && !SHELL_CHAIN_RE.test(cmd)) {
                    const tokens = tokenizeCommandLine(cmd);
                    if (tokensMatchTargets(tokens, parentMatcher)) {
                        return { matcher: parentMatcher, handoff: true };
                    }
                    const kids = childrenByPid.get(p.pid) ?? [];
                    if (
                        kids.length > 0 &&
                        kids.every(
                            k =>
                                matchesMcpDirectly(k, parentMatcher) ||
                                isLauncherCacheTransport(k, parentMatcher) ||
                                isVerifiedAgentHelper(baseNameCrossPlatform(k.comm).toLowerCase(), k.cmdLine)
                        )
                    ) {
                        return { matcher: parentMatcher, handoff: true };
                    }
                }
            }
        }
        return null;
    };

    const covered = new Set<number>();
    const roots: ProcessInfo[] = [];
    for (const pid of fresh) {
        if (covered.has(pid)) continue;
        const p = byPid.get(pid);
        if (!p) continue;
        let isBg = false;
        const base = baseNameCrossPlatform(p.comm);
        const baseLower = base.toLowerCase();
        const mcpMatch = matchConfiguredMcp(p, baseLower);
        if (mcpMatch) {
            if (mcpMatch.handoff) matchedMcpLauncher.set(p.pid, mcpMatch.matcher);
            isBg = false;
        } else if (platform === 'win32') {
            if (!baseLower || WINDOWS_CONSOLE_PLUMBING.has(baseLower)) {
                isBg = false;
            } else if (WINDOWS_COMMAND_ROOTS.has(baseLower)) {
                isBg = true;
            } else if (isWindowsAgentInfra(baseLower, p)) {
                isBg = false;
            } else {
                isBg = true;
            }
        } else {
            if (!base || isVerifiedAgentHelper(baseLower, p.cmdLine)) {
                isBg = false;
            } else if (isCommandRoot(p.comm) || leadsOwnGroup(p) || inDifferentGroup(p) || inDetachedGroup(p)) {
                isBg = true;
            } else if (GENERIC_SAME_GROUP_INFRA_COMMS.has(baseLower) && baseline.has(p.ppid)) {
                isBg = false;
            } else {
                isBg = true;
            }
        }
        if (!isBg) continue;
        roots.push(p);
        covered.add(pid);
        for (const desc of descendantsOf(pid, table)) {
            covered.add(desc);
        }
    }
    return roots;
}

/** The agent's tree (its pid and every descendant) — the baseline a turn is measured from. */
export function agentTree(agentPid: number, table: ProcessInfo[]): Set<number> {
    return new Set([agentPid, ...descendantsOf(agentPid, table)]);
}

export interface TurnCommandPlan {
    /** The commands' top processes (shells new this turn). */
    roots: ProcessInfo[];
    /** Every pid to signal: the roots and all their descendants. */
    pids: number[];
    /** Process groups the roots lead, signalled as a whole. */
    groups: number[];
}

/**
 * The commands the agent started since the baseline. `ownPgid` (Alma's group,
 * which the agent shares — it is not spawned detached) is never signalled as a group.
 */
export function turnCommands(agentPid: number, baseline: ReadonlySet<number>, table: ProcessInfo[], ownPgid?: number): TurnCommandPlan {
    const byPid = new Map(table.map(p => [p.pid, p]));
    const fresh = descendantsOf(agentPid, table).filter(pid => !baseline.has(pid));
    const freshSet = new Set(fresh);
    const leadsOwnGroup = (p: ProcessInfo) => p.pgid === p.pid && p.pgid !== byPid.get(p.ppid)?.pgid;
    const roots = fresh.map(pid => byPid.get(pid)!).filter(p => p && !freshSet.has(p.ppid) && (isCommandRoot(p.comm) || leadsOwnGroup(p)));
    const pids: number[] = [];
    const seen = new Set<number>();
    for (const root of roots) {
        for (const pid of [root.pid, ...descendantsOf(root.pid, table)]) {
            if (seen.has(pid)) continue;
            seen.add(pid);
            pids.push(pid);
        }
    }
    const groups = roots.filter(r => r.pgid === r.pid && r.pgid > 1 && r.pgid !== ownPgid).map(r => r.pgid);
    return { roots, pids, groups };
}

export interface KillTurnDeps {
    signal?: (pid: number, sig: NodeJS.Signals) => void;
    graceMs?: number;
    log?: (message: string) => void;
}

/** SIGTERM the plan now, SIGKILL whatever is left after the grace. Returns how many were signalled. */
export function killTurnCommands(plan: TurnCommandPlan, deps: KillTurnDeps = {}): number {
    const { signal = (pid, sig) => process.kill(pid, sig), graceMs = 2000, log = () => {} } = deps;
    if (plan.pids.length === 0 && plan.groups.length === 0) return 0;
    const send = (target: number, sig: NodeJS.Signals): boolean => {
        try {
            signal(target, sig);
            return true;
        } catch {
            return false; // ESRCH: already gone
        }
    };
    const fire = (sig: NodeJS.Signals): number => {
        let n = 0;
        // The group first: it also reaches a command's children that left the tree (`cmd &`).
        for (const g of plan.groups) if (send(-g, sig)) n++;
        for (const pid of plan.pids) if (send(pid, sig)) n++;
        return n;
    };
    log(`[ACP] Stop → killing the turn's command(s): ${plan.roots.map(r => `${r.pid} ${path.basename(r.comm)}`).join(', ')} (${plan.pids.length} process(es))`);
    const n = fire('SIGTERM');
    if (graceMs > 0) {
        const timer = setTimeout(() => fire('SIGKILL'), graceMs);
        timer.unref?.();
    }
    return n;
}
