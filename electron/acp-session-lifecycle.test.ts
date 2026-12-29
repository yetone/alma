/**
 * ACP agent lifecycle (Discord: jplay0647, codex-acp).
 *
 * Every personal dispatch run and herdr follow wake-up is its own thread, and
 * sessions were only torn down when a thread was deleted — so each left a
 * codex-acp tree running until quit (33 sets, 6.8 GB overnight). And Stop
 * never reached the agent. The spawn is mocked: createACPProvider returns a
 * fake whose model mimics ACPLanguageModel.
 */
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { disposeAcpProvider, acpAgentPid, hooks, procs, turnFiles } = vi.hoisted(() => ({
    disposeAcpProvider: vi.fn(),
    acpAgentPid: vi.fn((provider?: unknown) => (provider as { pid?: number } | undefined)?.pid ?? 200),
    hooks: { ctx: undefined as undefined | { threadId?: string; messageId?: string } },
    procs: {
        listProcessesDetailed: vi.fn(async () => [] as Array<{ pid: number; ppid: number; pgid: number; comm: string; cmdLine?: string }>),
        listProcessCmdLines: vi.fn(async (_pids: readonly number[]) => new Map<number, string>()),
        killTurnCommands: vi.fn((_plan: unknown, _deps?: unknown) => 0),
    },
    turnFiles: { writes: [] as Array<[string, unknown]>, removed: [] as string[] },
}));

vi.mock('./acp-dispose', async importOriginal => ({ ...(await importOriginal<typeof import('./acp-dispose')>()), disposeAcpProvider, acpAgentPid }));
vi.mock('./acp-turn-processes', async importOriginal => ({ ...(await importOriginal<typeof import('./acp-turn-processes')>()), ...procs }));
vi.mock('./acp-thread-env', async importOriginal => {
    const real = await importOriginal<typeof import('./acp-thread-env')>();
    return {
        ...real,
        writeAcpTurnState: (file: string, state: unknown) => {
            turnFiles.writes.push([file, state]);
            return true;
        },
        removeAcpTurnFile: (file: string | undefined) => {
            if (file) turnFiles.removed.push(file);
        },
    };
});
vi.mock('./tool-approval', () => ({ requestToolApproval: vi.fn() }));
vi.mock('./user-question', () => ({ cancelPendingQuestionsForThread: vi.fn(), requestUserQuestion: vi.fn() }));
vi.mock('./tools/toolHooks', () => ({ toolHooksContext: { getContext: () => hooks.ctx } }));
vi.mock('./contextLimits', () => ({ recordReportedContextWindow: vi.fn(), getReportedContextWindow: vi.fn(), IMPLAUSIBLE_WINDOW: 100_000_000 }));

interface Deferred {
    promise: Promise<unknown>;
    resolve: (v: unknown) => void;
}

const prompts: Deferred[] = [];
const cancels: Array<{ sessionId: string }> = [];

function fakeProvider() {
    let n = 0;
    const model = {
        connection: null as null | { prompt: (p: { sessionId: string | null }) => Promise<unknown>; cancel: (p: { sessionId: string }) => Promise<void> },
        sessionId: null as string | null,
        async connectClient() {
            if (this.connection) return;
            n++;
            this.sessionId = `sess-${n}`;
            this.connection = {
                prompt: () => {
                    let resolve!: (v: unknown) => void;
                    const promise = new Promise(r => (resolve = r));
                    prompts.push({ promise, resolve });
                    return promise;
                },
                cancel: async (p: { sessionId: string }) => {
                    cancels.push(p);
                },
            };
        },
        async doStream(_options: { abortSignal?: AbortSignal }) {
            await this.connectClient();
            void this.connection!.prompt({ sessionId: this.sessionId });
            return { stream: null };
        },
    };
    return {
        model,
        languageModel: () => model,
        initSession: async () => {
            await model.connectClient();
            return {};
        },
        cleanup: vi.fn(),
    };
}

vi.mock('@mcpc-tech/acp-ai-provider', () => ({ createACPProvider: vi.fn(() => fakeProvider()) }));

import { createACPProvider } from '@mcpc-tech/acp-ai-provider';
import {
    ACP_IDLE_TTL_MS,
    ACP_MAX_IDLE_SESSIONS,
    ACP_MIN_IDLE_FOR_CAP_MS,
    acpIdleLimitsFromSettings,
    acpSessionManager,
    type ACPSessionConfig,
} from './acp-session-manager';
import { readCodexConfigMcpServers } from './acp-turn-processes';

// A project folder must be here: a missing one is an error, not a spawn that fails.
const ROOT = fs.mkdtempSync(path.join(os.tmpdir(), 'acp-life-'));
const folder = (name: string) => {
    const dir = path.join(ROOT, name);
    fs.mkdirSync(dir, { recursive: true });
    return dir;
};
const config = (cwd = '/tmp/w'): ACPSessionConfig => ({ command: 'codex-acp', args: [], cwd: folder(cwd), mcpServers: [] });

async function flush() {
    for (let i = 0; i < 5; i++) await Promise.resolve();
}

beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-11-07T00:00:00Z'));
    prompts.length = 0;
    cancels.length = 0;
    hooks.ctx = undefined;
    turnFiles.writes.length = 0;
    turnFiles.removed.length = 0;
    procs.listProcessesDetailed.mockReset().mockResolvedValue([]);
    procs.listProcessCmdLines.mockReset().mockResolvedValue(new Map());
    procs.killTurnCommands.mockClear();
    acpSessionManager.useAgentMcpConfigReader(() => []);
    acpAgentPid.mockReset().mockImplementation((provider?: unknown) => (provider as { pid?: number } | undefined)?.pid ?? 200);
});

afterEach(async () => {
    acpSessionManager.useAgentMcpConfigReader(null);
    await acpSessionManager.cleanupAllSessions();
    disposeAcpProvider.mockClear();
    vi.useRealTimers();
});

it('updates the live gauge across agent compaction only for the active session', async () => {
    const provider = await acpSessionManager.getOrCreateSession('live', 'codex', config());
    const client = { sessionUpdate: vi.fn(), setSessionUpdateHandler: vi.fn() };
    const model = Object.assign(provider.languageModel(), { client });
    const report = vi.fn();
    acpSessionManager.onContextUsage = report;
    acpSessionManager.setSessionModel('live', 'codex', 'gpt-6.3-astra');
    try {
        expect(acpSessionManager.setupSessionUpdateHandler('live', 'codex')).toBe(true);
        await (model as unknown as { doStream: (o: object) => Promise<unknown> }).doStream({});
        const update = (sessionId: string, used: number) =>
            client.sessionUpdate({ sessionId, update: { sessionUpdate: 'usage_update', used, size: 258_400 } });
        update('sess-1', 244_368);
        update('child', 12_000);
        update('sess-1', 94_125);
        expect(acpSessionManager.getLiveContextUsage('live', 'codex', 'gpt-6.3-astra')).toEqual({ used: 94_125, inflight: true });
        expect(acpSessionManager.getLiveContextUsage('live', 'codex', 'other-model')).toBeUndefined();
        expect(acpSessionManager.getTurnContextUsed('live', 'codex')).toBe(94_125);
        prompts[0].resolve({ stopReason: 'end_turn' });
        await flush();
        update('sess-1', 50_000);
        expect(acpSessionManager.getLiveContextUsage('live', 'codex', 'gpt-6.3-astra')).toEqual({ used: 94_125, inflight: false });
        expect(acpSessionManager.getTurnContextUsed('live', 'codex')).toBe(94_125);
        // A new turn clears the previous turn's per-turn contextTokens.
        await (model as unknown as { doStream: (o: object) => Promise<unknown> }).doStream({});
        expect(acpSessionManager.getTurnContextUsed('live', 'codex')).toBeUndefined();
        prompts[1].resolve({ stopReason: 'end_turn' });
        await flush();
        expect(report.mock.calls).toEqual([
            ['live', 244_368, 258_400],
            ['live', 94_125, 258_400],
        ]);
    } finally {
        acpSessionManager.onContextUsage = undefined;
    }
});

it('drops live context usage once Alma records a newer compaction indicator', async () => {
    let mark = 'ind-1';
    acpSessionManager.useCompactionMark(() => mark);
    const provider = await acpSessionManager.getOrCreateSession('live-mark', 'codex', config());
    const client = { sessionUpdate: vi.fn(), setSessionUpdateHandler: vi.fn() };
    const model = Object.assign(provider.languageModel(), { client });
    try {
        expect(acpSessionManager.setupSessionUpdateHandler('live-mark', 'codex')).toBe(true);
        await (model as unknown as { doStream: (o: object) => Promise<unknown> }).doStream({});
        client.sessionUpdate({ sessionId: 'sess-1', update: { sessionUpdate: 'usage_update', used: 139_282, size: 258_400 } });
        expect(acpSessionManager.getLiveContextUsage('live-mark', 'codex')).toEqual({ used: 139_282, inflight: true });
        mark = 'ind-2';
        expect(acpSessionManager.getLiveContextUsage('live-mark', 'codex')).toBeUndefined();
        prompts[0].resolve({ stopReason: 'end_turn' });
        await flush();
    } finally {
        acpSessionManager.useCompactionMark(() => '');
    }
});

describe('idle reaping', () => {
    it('kills an agent left idle past the TTL — a finished run does not keep its codex tree', async () => {
        const provider = await acpSessionManager.getOrCreateSession('run-1', 'codex', config());
        vi.advanceTimersByTime(ACP_IDLE_TTL_MS - 1000);
        await acpSessionManager.reapIdleSessions();
        expect(acpSessionManager.hasSession('run-1', 'codex')).toBe(true);
        vi.advanceTimersByTime(1000);
        await acpSessionManager.reapIdleSessions();
        expect(disposeAcpProvider).toHaveBeenCalledWith(provider, expect.anything());
        expect(acpSessionManager.hasSession('run-1', 'codex')).toBe(false);
    });

    it('the periodic sweep does it without anyone asking', async () => {
        await acpSessionManager.getOrCreateSession('run-2', 'codex', config());
        vi.advanceTimersByTime(ACP_IDLE_TTL_MS + 60_000);
        await flush();
        expect(acpSessionManager.hasSession('run-2', 'codex')).toBe(false);
    });

    it('never reaps an agent with a prompt in flight, however long it runs', async () => {
        const provider = await acpSessionManager.getOrCreateSession('long', 'codex', config());
        await (provider.languageModel() as unknown as { doStream: (o: object) => Promise<unknown> }).doStream({});
        vi.advanceTimersByTime(ACP_IDLE_TTL_MS * 5);
        expect(acpSessionManager.hasSession('long', 'codex')).toBe(true);
        expect(disposeAcpProvider).not.toHaveBeenCalled();

        // Once the turn ends, the idle clock starts from then.
        prompts[0].resolve({ stopReason: 'end_turn' });
        await flush();
        vi.advanceTimersByTime(ACP_IDLE_TTL_MS - 1000);
        await acpSessionManager.reapIdleSessions();
        expect(acpSessionManager.hasSession('long', 'codex')).toBe(true);
        vi.advanceTimersByTime(1000);
        await acpSessionManager.reapIdleSessions();
        expect(acpSessionManager.hasSession('long', 'codex')).toBe(false);
    });

    it('follows chat.acpIdleTimeoutMinutes / chat.acpMaxIdleSessions (Discord: zkliang)', async () => {
        let settings: unknown = { chat: { acpIdleTimeoutMinutes: 30, acpMaxIdleSessions: 1 } };
        acpSessionManager.useSettings(() => settings);
        try {
            await acpSessionManager.getOrCreateSession('a', 'codex', config());
            vi.advanceTimersByTime(60_000);
            await acpSessionManager.getOrCreateSession('b', 'codex', config());
            vi.advanceTimersByTime(ACP_IDLE_TTL_MS);
            // Past the default TTL, inside 30 minutes: only the cap of 1 reaps, the older first
            // (the periodic sweep may get there before this call does).
            await acpSessionManager.reapIdleSessions();
            expect(acpSessionManager.hasSession('a', 'codex')).toBe(false);
            expect(acpSessionManager.hasSession('b', 'codex')).toBe(true);
            vi.advanceTimersByTime(20 * 60_000);
            await acpSessionManager.reapIdleSessions();
            expect(acpSessionManager.hasSession('b', 'codex')).toBe(false);
        } finally {
            settings = null;
            acpSessionManager.useSettings(() => null);
        }
    });

    it('reads the idle limits clamped, junk as the default', () => {
        expect(acpIdleLimitsFromSettings(null)).toEqual({ ttlMs: ACP_IDLE_TTL_MS, maxIdle: ACP_MAX_IDLE_SESSIONS });
        expect(acpIdleLimitsFromSettings({ chat: { acpIdleTimeoutMinutes: 60, acpMaxIdleSessions: 8 } })).toEqual({ ttlMs: 3_600_000, maxIdle: 8 });
        expect(acpIdleLimitsFromSettings({ chat: { acpIdleTimeoutMinutes: 'x', acpMaxIdleSessions: 0 } })).toEqual({ ttlMs: ACP_IDLE_TTL_MS, maxIdle: ACP_MAX_IDLE_SESSIONS });
        expect(acpIdleLimitsFromSettings({ chat: { acpIdleTimeoutMinutes: 1e9, acpMaxIdleSessions: 1e9 } })).toEqual({ ttlMs: 1440 * 60_000, maxIdle: 32 });
    });

    it('reusing a session restarts its idle clock', async () => {
        await acpSessionManager.getOrCreateSession('chat', 'codex', config());
        vi.advanceTimersByTime(ACP_IDLE_TTL_MS - 1000);
        await acpSessionManager.getOrCreateSession('chat', 'codex', config());
        vi.advanceTimersByTime(2000);
        await acpSessionManager.reapIdleSessions();
        expect(acpSessionManager.hasSession('chat', 'codex')).toBe(true);
    });

    it('keeps at most the cap of idle agents warm, oldest out first', async () => {
        const total = ACP_MAX_IDLE_SESSIONS + 2;
        for (let i = 0; i < total; i++) {
            await acpSessionManager.getOrCreateSession(`t${i}`, 'codex', config());
            vi.advanceTimersByTime(1000);
        }
        vi.advanceTimersByTime(ACP_MIN_IDLE_FOR_CAP_MS);
        await acpSessionManager.reapIdleSessions();
        const alive = Array.from({ length: total }, (_, i) => acpSessionManager.hasSession(`t${i}`, 'codex'));
        expect(alive).toEqual([false, false, ...Array(ACP_MAX_IDLE_SESSIONS).fill(true)]);
    });

    it('the cap never takes an agent that was just created (its first prompt may still be starting)', async () => {
        for (let i = 0; i < ACP_MAX_IDLE_SESSIONS + 3; i++) {
            await acpSessionManager.getOrCreateSession(`n${i}`, 'codex', config());
        }
        expect(await acpSessionManager.reapIdleSessions()).toEqual([]);
    });

    it('defers idle reap while turn-spawned background processes survive across turns, then reaps once they exit (Discord: wankeycheng)', async () => {
        const ALMA = process.pid;
        const row = (pid: number, ppid: number, comm: string, pgid = ALMA) => ({ pid, ppid, pgid, comm });
        const baseTable = [row(ALMA, 1, 'Alma'), row(200, ALMA, 'codex-acp'), row(201, 200, 'codex', 201)];
        const withBgTable = [...baseTable, row(300, 201, '/bin/zsh', 300), row(301, 300, 'python3', 300)];
        let currentTable = baseTable;
        procs.listProcessesDetailed.mockImplementation(async () => currentTable);

        const logSpy = vi.spyOn(console, 'log').mockImplementation(() => {});
        try {
            const provider = await acpSessionManager.getOrCreateSession('bg-job', 'codex', config());
            // Turn 1 starts, captures sessionBaseline, then spawns a background job that survives end_turn.
            await (provider.languageModel() as unknown as Streamable).doStream({});
            await flush();
            currentTable = withBgTable;
            prompts[0].resolve({ stopReason: 'end_turn' });
            await flush();

            // Not yet eligible for reap -> must neither reap nor emit a defer log.
            logSpy.mockClear();
            vi.advanceTimersByTime(ACP_IDLE_TTL_MS - 60_000);
            expect(await acpSessionManager.reapIdleSessions()).toEqual([]);
            expect(logSpy.mock.calls.some(args => String(args[0]).includes('Deferring idle reap'))).toBe(false);

            // Past TTL -> deferred because the background worker is still alive.
            vi.advanceTimersByTime(120_000);
            expect(await acpSessionManager.reapIdleSessions()).toEqual([]);
            expect(acpSessionManager.hasSession('bg-job', 'codex')).toBe(true);
            expect(logSpy.mock.calls.some(args => String(args[0]).includes('Deferring idle reap of bg-job:codex') && String(args[0]).includes('300 zsh'))).toBe(
                true
            );

            // Turn 2 finishes while Turn 1's background job is still alive -> sessionBaseline is preserved so reap still defers.
            await (provider.languageModel() as unknown as Streamable).doStream({});
            await flush();
            prompts[1].resolve({ stopReason: 'end_turn' });
            await flush();
            vi.advanceTimersByTime(ACP_IDLE_TTL_MS + 60_000);
            expect(await acpSessionManager.reapIdleSessions()).toEqual([]);
            expect(acpSessionManager.hasSession('bg-job', 'codex')).toBe(true);

            // Once the background job exits, the next reap reclaims the idle agent.
            currentTable = baseTable;
            expect(await acpSessionManager.reapIdleSessions()).toEqual(['bg-job:codex']);
            expect(acpSessionManager.hasSession('bg-job', 'codex')).toBe(false);
        } finally {
            logSpy.mockRestore();
        }
    });

    it('idle cap spares a session with active background jobs while explicit cleanup still disposes immediately', async () => {
        const ALMA = process.pid;
        const row = (pid: number, ppid: number, comm: string, pgid = ALMA) => ({ pid, ppid, pgid, comm });
        let nextPid = 200;
        vi.mocked(createACPProvider).mockImplementation(() => {
            const fp = Object.assign(fakeProvider(), { pid: nextPid });
            nextPid += 100;
            return fp as never;
        });
        try {
            const baseTable = [
                row(ALMA, 1, 'Alma'),
                row(200, ALMA, 'codex-acp'),
                row(201, 200, 'codex', 201),
                row(300, ALMA, 'codex-acp'),
                row(400, ALMA, 'codex-acp'),
                row(500, ALMA, 'codex-acp'),
                row(600, ALMA, 'codex-acp'),
                row(700, ALMA, 'codex-acp'),
            ];
            let currentTable = baseTable;
            procs.listProcessesDetailed.mockImplementation(async () => currentTable);

            const providerA = await acpSessionManager.getOrCreateSession('a', 'codex', config());
            await (providerA.languageModel() as unknown as Streamable).doStream({});
            await flush();
            currentTable = [...baseTable, row(250, 201, '/bin/zsh', 250), row(251, 250, 'python3', 250)];
            prompts[0].resolve({ stopReason: 'end_turn' });
            await flush();
            vi.advanceTimersByTime(60_000);

            for (const id of ['b', 'c', 'd', 'e', 'f']) {
                await acpSessionManager.getOrCreateSession(id, 'codex', config());
                vi.advanceTimersByTime(60_000);
            }
            vi.advanceTimersByTime(ACP_MIN_IDLE_FOR_CAP_MS);
            await flush();

            // `a` has a background job; b..f are 5 truly idle sessions (> cap 4), so only `b` is reaped (either by periodic sweep or explicit reap).
            await acpSessionManager.reapIdleSessions();
            expect(acpSessionManager.hasSession('a', 'codex')).toBe(true);
            expect(acpSessionManager.hasSession('b', 'codex')).toBe(false);
            for (const id of ['c', 'd', 'e', 'f']) {
                expect(acpSessionManager.hasSession(id, 'codex')).toBe(true);
            }

            // Explicit cleanup still disposes immediately even with background jobs alive.
            await acpSessionManager.cleanupSession('a');
            expect(acpSessionManager.hasSession('a', 'codex')).toBe(false);
        } finally {
            vi.mocked(createACPProvider).mockImplementation(() => fakeProvider() as never);
        }
    });

    it('GitHub #805: reclaims helper-only and idle-MCP-only sessions under both TTL and cap while keeping helper descendants and active turns', async () => {
        const ALMA = process.pid;
        const row = (pid: number, ppid: number, comm: string, pgid = ALMA) => ({ pid, ppid, pgid, comm });
        const mcpServer = (name: string, command: string, args: string[]) =>
            ({ id: name, name, enabled: true, config: { command, args } }) as unknown as ACPSessionConfig['mcpServers'][number];
        const withMcpConfig = (): ACPSessionConfig => ({
            ...config(),
            mcpServers: [
                mcpServer('wigolo', '/opt/homebrew/bin/npx', ['-y', 'wigolo']),
                mcpServer('pytool', '/Users/me/.venv/bin/python', ['/Users/me/mcp/tool.py', '--stdio']),
            ],
        });

        let nextPid = 200;
        vi.mocked(createACPProvider).mockImplementation(() => {
            const fp = Object.assign(fakeProvider(), { pid: nextPid });
            nextPid += 100;
            return fp as never;
        });
        try {
            let currentTable: Array<{ pid: number; ppid: number; pgid: number; comm: string }> = [row(ALMA, 1, 'Alma')];
            const cmdLines = new Map<number, string>();
            procs.listProcessesDetailed.mockImplementation(async () => currentTable);
            procs.listProcessCmdLines.mockImplementation(async (pids: readonly number[]) => {
                const res = new Map<number, string>();
                for (const pid of pids) {
                    const cl = cmdLines.get(pid);
                    if (cl) res.set(pid, cl);
                }
                return res;
            });

            // 1) TTL reap: session with separate-pgid codex-code-mode-host + npm exec wigolo + python MCP.
            currentTable = [row(ALMA, 1, 'Alma'), row(200, ALMA, 'codex-acp'), row(201, 200, 'codex', 201)];
            const ttlProvider = await acpSessionManager.getOrCreateSession('ttl-helper', 'codex', withMcpConfig());
            await (ttlProvider.languageModel() as unknown as Streamable).doStream({});
            await flush();
            currentTable = [
                ...currentTable,
                row(210, 201, 'codex-code-mode-host', 210),
                row(211, 201, 'npm exec wigolo', 211),
                row(212, 211, 'sh', 211),
                row(213, 212, 'node', 211),
                row(214, 201, 'python', 214),
            ];
            cmdLines.set(211, 'npm exec wigolo');
            cmdLines.set(212, 'sh -c wigolo');
            cmdLines.set(213, '/opt/homebrew/bin/node /Users/me/.npm/_npx/1/node_modules/.bin/wigolo');
            cmdLines.set(214, '/Users/me/.venv/bin/python /Users/me/mcp/tool.py --stdio');
            prompts[0].resolve({ stopReason: 'end_turn' });
            await flush();

            vi.advanceTimersByTime(ACP_IDLE_TTL_MS);
            await acpSessionManager.reapIdleSessions();
            expect(acpSessionManager.hasSession('ttl-helper', 'codex')).toBe(false);

            // 2) Active turn and helper-descendant background job both survive while helper-only sessions are capped.
            currentTable = [row(ALMA, 1, 'Alma')];
            cmdLines.clear();
            const addSessionTree = (rootPid: number) => {
                currentTable.push(row(rootPid, ALMA, 'codex-acp'), row(rootPid + 1, rootPid, 'codex', rootPid + 1));
            };
            const addHelpers = (rootPid: number) => {
                currentTable.push(
                    row(rootPid + 10, rootPid + 1, 'codex-code-mode-host', rootPid + 10),
                    row(rootPid + 11, rootPid + 1, 'npm exec wigolo', rootPid + 11),
                    row(rootPid + 12, rootPid + 1, 'python', rootPid + 12)
                );
                cmdLines.set(rootPid + 11, 'npm exec wigolo');
                cmdLines.set(rootPid + 12, '/Users/me/.venv/bin/python /Users/me/mcp/tool.py --stdio');
            };

            // Active turn (pid 300) stays open across all sweeps.
            addSessionTree(300);
            const activeProvider = await acpSessionManager.getOrCreateSession('active-turn', 'codex', withMcpConfig());
            await (activeProvider.languageModel() as unknown as Streamable).doStream({});
            await flush();
            addHelpers(300);

            // Helper-descendant real user job (pid 400): python3 monitor.py spawned under codex-code-mode-host.
            addSessionTree(400);
            const helperChildProvider = await acpSessionManager.getOrCreateSession('helper-child-job', 'codex', withMcpConfig());
            await (helperChildProvider.languageModel() as unknown as Streamable).doStream({});
            await flush();
            addHelpers(400);
            currentTable.push(row(420, 410, 'python3', 410));
            cmdLines.set(420, 'python3 /Users/me/work/monitor.py');
            prompts[2].resolve({ stopReason: 'end_turn' });
            await flush();

            // Repeated short isolated cron runs (12 one-minute threads, each helper/MCP-only) stay strictly bounded.
            let maxLive = 0;
            for (let i = 0; i < 12; i++) {
                const pid = 500 + i * 100;
                addSessionTree(pid);
                const p = await acpSessionManager.getOrCreateSession(`cron-${i}`, 'codex', withMcpConfig());
                await (p.languageModel() as unknown as Streamable).doStream({});
                await flush();
                addHelpers(pid);
                prompts.at(-1)!.resolve({ stopReason: 'end_turn' });
                await flush();
                vi.advanceTimersByTime(60_000);
                await acpSessionManager.reapIdleSessions();
                maxLive = Math.max(maxLive, acpSessionManager.getSessionInfo().length);
            }
            // active-turn (1) + helper-child-job (1) + at most ACP_MAX_IDLE_SESSIONS + 2 recent (< minIdleForCap) cron runs.
            expect(maxLive).toBeLessThanOrEqual(2 + ACP_MAX_IDLE_SESSIONS + 2);
            expect(acpSessionManager.hasSession('active-turn', 'codex')).toBe(true);
            expect(acpSessionManager.hasSession('helper-child-job', 'codex')).toBe(true);

            // Once idle past ACP_MIN_IDLE_FOR_CAP_MS, cron sessions drop to exactly ACP_MAX_IDLE_SESSIONS.
            vi.advanceTimersByTime(ACP_MIN_IDLE_FOR_CAP_MS);
            await acpSessionManager.reapIdleSessions();
            const cronAlive = acpSessionManager.getSessionInfo().filter(s => s.threadId.startsWith('cron-'));
            expect(cronAlive.length).toBeLessThanOrEqual(ACP_MAX_IDLE_SESSIONS);

            // After TTL, all helper/MCP-only cron sessions are reaped while active turn and helper-child job survive.
            vi.advanceTimersByTime(ACP_IDLE_TTL_MS);
            await acpSessionManager.reapIdleSessions();
            expect(
                acpSessionManager
                    .getSessionInfo()
                    .map(s => s.threadId)
                    .sort()
            ).toEqual(['active-turn', 'helper-child-job']);

            // Resolve active turn cleanly.
            prompts[1].resolve({ stopReason: 'end_turn' });
            await flush();
        } finally {
            vi.mocked(createACPProvider).mockImplementation(() => fakeProvider() as never);
        }
    });

    it('GitHub #805: emits a throttled diagnostic with lineage and pgid for persistently deferred sessions', async () => {
        const ALMA = process.pid;
        const row = (pid: number, ppid: number, comm: string, pgid = ALMA, cmdLine?: string) => ({ pid, ppid, pgid, comm, cmdLine });
        let nextPid = 200;
        vi.mocked(createACPProvider).mockImplementation(() => {
            const fp = Object.assign(fakeProvider(), { pid: nextPid });
            nextPid += 100;
            return fp as never;
        });
        const baseTable = [
            row(ALMA, 1, 'Alma'),
            row(200, ALMA, 'codex-acp'),
            row(201, 200, 'codex', 201),
            row(300, ALMA, 'codex-acp'),
            row(301, 300, 'codex', 301),
        ];
        let currentTable = baseTable;
        procs.listProcessesDetailed.mockImplementation(async () => currentTable);
        const logSpy = vi.spyOn(console, 'log').mockImplementation(() => {});
        const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {});
        try {
            const p1 = await acpSessionManager.getOrCreateSession('stuck-1', 'codex', config());
            await (p1.languageModel() as unknown as Streamable).doStream({});
            await flush();
            const p2 = await acpSessionManager.getOrCreateSession('stuck-2', 'codex', config());
            await (p2.languageModel() as unknown as Streamable).doStream({});
            await flush();
            currentTable = [
                ...baseTable,
                row(250, 201, 'python3', 250, 'python3 --token=supersecret monitor.py'),
                row(350, 301, 'python3', 350, 'python3 worker.py'),
            ];
            prompts[0].resolve({ stopReason: 'end_turn' });
            prompts[1].resolve({ stopReason: 'end_turn' });
            await flush();

            // Advance past TTL without triggering periodic timer noise by passing explicit `now`.
            const t0 = Date.now() + ACP_IDLE_TTL_MS + 60_000;
            warnSpy.mockClear();
            await acpSessionManager.reapIdleSessions(t0); // pass 1
            await acpSessionManager.reapIdleSessions(t0 + 60_000); // pass 2
            expect(warnSpy.mock.calls.some(a => String(a[0]).includes('Persistently deferred'))).toBe(false);

            await acpSessionManager.reapIdleSessions(t0 + 120_000); // pass 3 -> warns with count & pgid lineage
            const warnings = warnSpy.mock.calls.map(a => String(a[0])).filter(s => s.includes('Persistently deferred'));
            expect(warnings.length).toBe(2);
            expect(warnings[0]).toContain('deferred 3 passes over 120s, 2 idle session(s) deferred');
            expect(warnings[0]).toContain('pid=250 ppid=201 pgid=250 parentPgid=201 comm=python3');
            expect(warnings[0]).not.toContain('supersecret');

            // Pass 4 does not repeat the persistent warning.
            warnSpy.mockClear();
            await acpSessionManager.reapIdleSessions(t0 + 180_000);
            expect(warnSpy.mock.calls.some(a => String(a[0]).includes('Persistently deferred'))).toBe(false);
        } finally {
            logSpy.mockRestore();
            warnSpy.mockRestore();
            vi.mocked(createACPProvider).mockImplementation(() => fakeProvider() as never);
        }
    });

    it('GitHub #805: discovers local Codex config.toml MCP servers even when session.mcpServers is empty', async () => {
        const fakeHome = folder('codex-home-test');
        fs.mkdirSync(path.join(fakeHome, '.codex'), { recursive: true });
        fs.writeFileSync(path.join(fakeHome, '.codex', 'config.toml'), '[mcp_servers.wigolo]\ncommand = "npx"\nargs = ["-y", "wigolo"]\n');
        acpSessionManager.useAgentMcpConfigReader((_cmd, _args, cwd) => readCodexConfigMcpServers({ env: {}, home: fakeHome, cwd }));

        const ALMA = process.pid;
        const row = (pid: number, ppid: number, comm: string, pgid = ALMA) => ({ pid, ppid, pgid, comm });
        const base = [row(ALMA, 1, 'Alma'), row(200, ALMA, 'codex-acp'), row(201, 200, 'codex', 201)];
        let currentTable = base;
        procs.listProcessesDetailed.mockImplementation(async () => currentTable);
        procs.listProcessCmdLines.mockImplementation(async () => new Map([[210, 'npm exec wigolo']]));

        const provider = await acpSessionManager.getOrCreateSession('toml-mcp', 'codex', config());
        await (provider.languageModel() as unknown as Streamable).doStream({});
        await flush();
        currentTable = [...base, row(210, 201, 'npm exec wigolo', 210), row(211, 201, 'codex-code-mode-host', 211)];
        prompts[0].resolve({ stopReason: 'end_turn' });
        await flush();

        expect(await acpSessionManager.reapIdleSessions(Date.now() + ACP_IDLE_TTL_MS)).toEqual(['toml-mcp:codex']);
        expect(acpSessionManager.hasSession('toml-mcp', 'codex')).toBe(false);
    });
});

describe('stop', () => {
    it('an aborted turn sends session/cancel to the agent', async () => {
        const provider = await acpSessionManager.getOrCreateSession('dispatch', 'codex', config());
        const ac = new AbortController();
        await (provider.languageModel() as unknown as { doStream: (o: object) => Promise<unknown> }).doStream({ abortSignal: ac.signal });
        ac.abort();
        expect(cancels).toEqual([{ sessionId: 'sess-1' }]);
        expect(disposeAcpProvider).not.toHaveBeenCalled();
    });

    it('an agent that ignores session/cancel is killed', async () => {
        const provider = await acpSessionManager.getOrCreateSession('stubborn', 'codex', config());
        const ac = new AbortController();
        await (provider.languageModel() as unknown as { doStream: (o: object) => Promise<unknown> }).doStream({ abortSignal: ac.signal });
        ac.abort();
        vi.advanceTimersByTime(10_000);
        expect(disposeAcpProvider).toHaveBeenCalledWith(provider, expect.anything());
        expect(acpSessionManager.hasSession('stubborn', 'codex')).toBe(false);
    });

    it('an agent that honours session/cancel keeps its session', async () => {
        const provider = await acpSessionManager.getOrCreateSession('polite', 'codex', config());
        const ac = new AbortController();
        await (provider.languageModel() as unknown as { doStream: (o: object) => Promise<unknown> }).doStream({ abortSignal: ac.signal });
        ac.abort();
        prompts[0].resolve({ stopReason: 'cancelled' });
        await flush();
        vi.advanceTimersByTime(10_000);
        expect(acpSessionManager.hasSession('polite', 'codex')).toBe(true);
    });
});

describe('teardown', () => {
    it('quit kills every agent tree immediately', async () => {
        await acpSessionManager.getOrCreateSession('a', 'codex', config());
        await acpSessionManager.getOrCreateSession('b', 'codex', config());
        await acpSessionManager.cleanupAllSessions();
        expect(disposeAcpProvider).toHaveBeenCalledTimes(2);
        for (const call of disposeAcpProvider.mock.calls) expect(call[1]).toMatchObject({ immediate: true });
    });

    it('a cwd change disposes the old agent tree, not provider.cleanup()', async () => {
        const old = await acpSessionManager.getOrCreateSession('cwd', 'codex', config('/tmp/a'));
        await acpSessionManager.getOrCreateSession('cwd', 'codex', config('/tmp/b'));
        expect(disposeAcpProvider).toHaveBeenCalledWith(old, expect.anything());
        expect((old as unknown as { cleanup: ReturnType<typeof vi.fn> }).cleanup).not.toHaveBeenCalled();
    });
});

type Streamable = { doStream: (o: object) => Promise<unknown> };
const lastSpawnEnv = () => (vi.mocked(createACPProvider).mock.calls.at(-1)![0] as unknown as { env: Record<string, string> }).env;

describe('injected secrets (Settings → Secrets) reach the agent', () => {
    afterEach(() => acpSessionManager.useSecrets({ env: () => ({}), redact: t => t }));

    it("the agent's env carries them, and Alma's own launch vars win over a same-named one", async () => {
        acpSessionManager.useSecrets({ env: () => ({ GH_TOKEN: 'tok-123456', ALMA_THREAD_ID: 'spoof' }), redact: t => t });
        await acpSessionManager.getOrCreateSession('sec', 'codex', config());
        expect(lastSpawnEnv().GH_TOKEN).toBe('tok-123456');
        expect(lastSpawnEnv().ALMA_THREAD_ID).toBe('sec');
    });

    it('a secret set after the agent started replaces the agent at the next turn', async () => {
        let secrets: Record<string, string> = {};
        acpSessionManager.useSecrets({ env: () => secrets, redact: t => t });
        const first = await acpSessionManager.getOrCreateSession('sec2', 'codex', config());
        expect(await acpSessionManager.getOrCreateSession('sec2', 'codex', config())).toBe(first);
        secrets = { GH_TOKEN: 'new-token-1' };
        const second = await acpSessionManager.getOrCreateSession('sec2', 'codex', config());
        expect(second).not.toBe(first);
        expect(disposeAcpProvider).toHaveBeenCalledWith(first, expect.anything());
        expect(lastSpawnEnv().GH_TOKEN).toBe('new-token-1');
        expect(await acpSessionManager.getOrCreateSession('sec2', 'codex', config())).toBe(second);
    });
});

describe("the agent's commands know their conversation (ALMA_THREAD_ID)", () => {
    it('the spawn env carries the thread and the turn file', async () => {
        await acpSessionManager.getOrCreateSession('main-thread', 'codex', config());
        const env = lastSpawnEnv();
        expect(env.ALMA_THREAD_ID).toBe('main-thread');
        expect(env.ALMA_TURN_FILE).toMatch(/alma-acp-turns.+\.json$/);
        expect(turnFiles.writes[0]).toEqual([env.ALMA_TURN_FILE, { threadId: 'main-thread' }]);
    });

    it("a subagent's commands belong to the conversation that asked for it", async () => {
        await acpSessionManager.getOrCreateSession('subagent:task-1', 'codex', { ...config(), requestThreadId: 'parent-thread' });
        expect(lastSpawnEnv().ALMA_THREAD_ID).toBe('parent-thread');
    });

    it('each prompt writes its message id; the end of the turn clears it', async () => {
        const provider = await acpSessionManager.getOrCreateSession('main-thread', 'codex', config());
        const file = lastSpawnEnv().ALMA_TURN_FILE;
        hooks.ctx = { threadId: 'main-thread', messageId: 'msg-1' };
        await (provider.languageModel() as unknown as Streamable).doStream({});
        expect(turnFiles.writes.at(-1)).toEqual([file, { threadId: 'main-thread', messageId: 'msg-1' }]);
        prompts[0].resolve({ stopReason: 'end_turn' });
        await flush();
        expect(turnFiles.writes.at(-1)).toEqual([file, { threadId: 'main-thread' }]);

        hooks.ctx = { threadId: 'main-thread', messageId: 'msg-2' };
        await (provider.languageModel() as unknown as Streamable).doStream({});
        expect(turnFiles.writes.at(-1)).toEqual([file, { threadId: 'main-thread', messageId: 'msg-2' }]);
    });

    it('two conversations, two agents, two turn files', async () => {
        await acpSessionManager.getOrCreateSession('a', 'codex', config());
        const a = lastSpawnEnv();
        await acpSessionManager.getOrCreateSession('b', 'codex', config());
        const b = lastSpawnEnv();
        expect([a.ALMA_THREAD_ID, b.ALMA_THREAD_ID]).toEqual(['a', 'b']);
        expect(a.ALMA_TURN_FILE).not.toBe(b.ALMA_TURN_FILE);
    });

    it('the turn file goes with the session', async () => {
        await acpSessionManager.getOrCreateSession('gone', 'codex', config());
        const file = lastSpawnEnv().ALMA_TURN_FILE;
        await acpSessionManager.cleanupSession('gone');
        expect(turnFiles.removed).toContain(file);
    });
});

describe('stop kills the command the agent is running', () => {
    const ALMA = process.pid;
    const row = (pid: number, ppid: number, comm: string, pgid = ALMA) => ({ pid, ppid, pgid, comm });
    const before = [row(ALMA, 1, 'Alma'), row(200, ALMA, 'npm exec codex-acp'), row(201, 200, 'sh'), row(202, 201, 'codex-acp'), row(203, 202, 'codex', 203)];

    it('Stop kills the shells the agent started this turn, with their group, and nothing older', async () => {
        procs.listProcessesDetailed.mockResolvedValueOnce(before);
        const provider = await acpSessionManager.getOrCreateSession('stop-cmd', 'codex', config());
        const ac = new AbortController();
        await (provider.languageModel() as unknown as Streamable).doStream({ abortSignal: ac.signal });
        await flush();
        procs.listProcessesDetailed.mockResolvedValueOnce([
            ...before,
            row(300, 203, '/usr/bin/sandbox-exec', 300),
            row(301, 300, '/bin/zsh', 300),
            row(302, 301, 'sleep', 300),
        ]);
        ac.abort();
        expect(cancels).toEqual([{ sessionId: 'sess-1' }]);
        await flush();
        await flush();
        expect(procs.killTurnCommands).toHaveBeenCalledOnce();
        const plan = procs.killTurnCommands.mock.calls[0][0] as unknown as { pids: number[]; groups: number[] };
        expect(plan.pids.sort()).toEqual([300, 301, 302]);
        expect(plan.groups).toEqual([300]);
    });

    it('with no baseline (ps unavailable) nothing is killed', async () => {
        const provider = await acpSessionManager.getOrCreateSession('no-ps', 'codex', config());
        const ac = new AbortController();
        await (provider.languageModel() as unknown as Streamable).doStream({ abortSignal: ac.signal });
        ac.abort();
        await flush();
        await flush();
        expect(procs.killTurnCommands).not.toHaveBeenCalled();
    });
});

describe('an agent that cannot start (Discord: tovelo)', () => {
    it("a project folder that is not here is an error, not a spawn that waits", async () => {
        const gone: ACPSessionConfig = { command: 'agy', args: [], cwd: path.join(ROOT, 'not-here'), mcpServers: [] };
        await expect(acpSessionManager.getOrCreateSession('gone', 'agy', gone)).rejects.toThrow(/is not on this computer/);
        expect(createACPProvider).not.toHaveBeenCalledWith(expect.objectContaining({ session: expect.objectContaining({ cwd: gone.cwd }) }));
    });

    it('a failed spawn fails the turn at once and drops the session', async () => {
        const { EventEmitter } = await import('node:events');
        const child = Object.assign(new EventEmitter(), { exitCode: null, signalCode: null });
        const stuck = fakeProvider();
        const provider = { ...stuck, model: Object.assign(stuck.model, { agentProcess: child }), initSession: () => new Promise(() => {}) };
        vi.mocked(createACPProvider).mockReturnValueOnce(provider as never);
        await acpSessionManager.getOrCreateSession('spawn', 'agy', config());
        const started = acpSessionManager.startSession('spawn', 'agy');
        child.emit('error', Object.assign(new Error('spawn agy ENOENT'), { code: 'ENOENT', path: 'agy' }));
        await expect(started).rejects.toThrow(/"agy" was not found/);
        expect(acpSessionManager.getSession('spawn', 'agy')).toBeUndefined();
    });

    it('an agent that is up starts as before', async () => {
        await acpSessionManager.getOrCreateSession('up', 'codex', config());
        await expect(acpSessionManager.startSession('up', 'codex')).resolves.toEqual({});
    });
});

describe('after Alma compacts the thread (Discord: xiaoyumuxi)', () => {
    afterEach(() => acpSessionManager.useCompactionMark(() => ''));

    it('the next turn starts the agent afresh, once; a failed read keeps it', async () => {
        let mark: string | undefined = '';
        acpSessionManager.useCompactionMark(() => mark);
        const first = await acpSessionManager.getOrCreateSession('cmp', 'codex', config());
        expect(await acpSessionManager.getOrCreateSession('cmp', 'codex', config())).toBe(first);
        mark = undefined;
        expect(await acpSessionManager.getOrCreateSession('cmp', 'codex', config())).toBe(first);
        mark = 'cmp--compaction-1';
        const fresh = await acpSessionManager.getOrCreateSession('cmp', 'codex', config());
        expect(fresh).not.toBe(first);
        expect(disposeAcpProvider).toHaveBeenCalledWith(first, expect.anything());
        expect(await acpSessionManager.getOrCreateSession('cmp', 'codex', config())).toBe(fresh);
    });
});

// Discord: xiaoyumuxi — a window in the user's ~/.claude/settings.json beat
// the one set on the model, handed over as a variable only.
describe('the Context Window set on a Claude Code model', () => {
    const lastSession = () => (vi.mocked(createACPProvider).mock.calls.at(-1)![0] as unknown as { session: { _meta?: unknown } }).session;
    const apiProviderEnv = { CLAUDE_CODE_AUTO_COMPACT_WINDOW: '200000' } as ACPSessionConfig['apiProviderEnv'];

    it("is in its session's own settings", async () => {
        await acpSessionManager.getOrCreateSession('win', 'claude', { ...config(), command: 'claude-code-acp', apiProviderEnv });
        expect(lastSession()._meta).toMatchObject({ claudeCode: { options: { settings: { autoCompactEnabled: true, env: apiProviderEnv } } } });
    });

    it('is left out when none is set, and for another agent', async () => {
        await acpSessionManager.getOrCreateSession('win2', 'claude', { ...config(), command: 'claude-code-acp' });
        expect(lastSession()).not.toHaveProperty('_meta');
        await acpSessionManager.getOrCreateSession('win3', 'codex', { ...config(), apiProviderEnv });
        expect(lastSession()).not.toHaveProperty('_meta');
    });
});
