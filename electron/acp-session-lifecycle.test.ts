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
    ACP_DSH_IDLE_TTL_MS,
    ACP_IDLE_TTL_MS,
    ACP_MAX_IDLE_SESSIONS,
    ACP_MIN_IDLE_FOR_CAP_MS,
    AcpResumeFallbackError,
    acpIdleLimitsFromSettings,
    acpIdleTtlMsForSession,
    acpSessionManager,
    sanitizeAcpErrorDiagnostic,
    type ACPSessionConfig,
} from './acp-session-manager';
import type { ModelMessage } from 'ai';
import { selectAcpTurnMessages } from './acp-thin-handoff';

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
    procs.killTurnCommands.mockClear();
    acpAgentPid.mockReset().mockImplementation((provider?: unknown) => (provider as { pid?: number } | undefined)?.pid ?? 200);
});

afterEach(async () => {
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

describe('Codex temporary mode', () => {
    it('asks Codex on session/new only when on, and opens a new session when it is switched', async () => {
        const metaOf = () => vi.mocked(createACPProvider).mock.lastCall?.[0].session?._meta;
        const saved = await acpSessionManager.getOrCreateSession('eph', 'codex', config());
        expect(metaOf()?.codex).toBeUndefined();
        const temporary = await acpSessionManager.getOrCreateSession('eph', 'codex', { ...config(), ephemeral: true });
        expect(temporary).not.toBe(saved);
        expect(disposeAcpProvider).toHaveBeenCalledWith(saved, expect.anything());
        expect(metaOf()).toEqual({ codex: { ephemeral: true } });
        expect(await acpSessionManager.getOrCreateSession('eph', 'codex', { ...config(), ephemeral: true })).toBe(temporary);
    });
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
        expect(acpIdleLimitsFromSettings({ chat: { acpIdleTimeoutMinutes: 1e20, acpMaxIdleSessions: 1e20 } })).toEqual({ ttlMs: 1440 * 60_000, maxIdle: 32 });
    });

    it('mixed TTLs: expired short sessions do not make the cap evict a warm long-TTL session', async () => {
        // maxIdle is 4: DSH (60m TTL, idle 30m) plus 4 short TTL sessions (10m,
        // idle 15m). The four short ones are past their TTL, leaving only the
        // warm DSH as a survivor, so the cap must not reap it alongside them.
        const dsh = { ...config('mix-dsh'), command: 'dsh', args: ['--profile', 'acp'] };
        await acpSessionManager.getOrCreateSession('mix-dsh', 'dsh', dsh);
        for (let i = 0; i < 4; i++) {
            await acpSessionManager.getOrCreateSession(`mix-short-${i}`, 'codex', { ...config(`mix-s${i}`), command: 'codex-acp' });
        }
        const now = Date.now();
        acpSessionManager.getSession('mix-dsh', 'dsh')!.lastActiveAt = now - 30 * 60_000;
        for (let i = 0; i < 4; i++) acpSessionManager.getSession(`mix-short-${i}`, 'codex')!.lastActiveAt = now - 15 * 60_000;
        await acpSessionManager.reapIdleSessions(now);
        expect(acpSessionManager.hasSession('mix-dsh', 'dsh')).toBe(true);
        for (let i = 0; i < 4; i++) expect(acpSessionManager.hasSession(`mix-short-${i}`, 'codex')).toBe(false);
    });

    it('keeps DSH warm for an hour, then reaps it like any other agent', async () => {
        const dsh = { ...config('dsh-keep'), command: 'dsh', args: ['--profile', 'acp'] };
        await acpSessionManager.getOrCreateSession('keep-dsh', 'dsh', dsh);
        // Past the generic ten minutes: still warm.
        vi.advanceTimersByTime(ACP_IDLE_TTL_MS + 60_000);
        await acpSessionManager.reapIdleSessions();
        expect(acpSessionManager.hasSession('keep-dsh', 'dsh')).toBe(true);
        // One second short of the DSH TTL: still warm.
        vi.advanceTimersByTime(ACP_DSH_IDLE_TTL_MS - ACP_IDLE_TTL_MS - 60_000 - 1000);
        await acpSessionManager.reapIdleSessions();
        expect(acpSessionManager.hasSession('keep-dsh', 'dsh')).toBe(true);
        // At the DSH TTL the periodic sweep or this call reaps it.
        vi.advanceTimersByTime(1000);
        await acpSessionManager.reapIdleSessions();
        expect(acpSessionManager.hasSession('keep-dsh', 'dsh')).toBe(false);
    });

    it('parks a reaped DSH session and asks the next session to resume/load it', async () => {
        const dsh = { ...config('park-dsh'), command: 'dsh', args: ['--profile', 'acp'] };
        await acpSessionManager.getOrCreateSession('park-dsh', 'dsh', dsh);
        await acpSessionManager.startSession('park-dsh', 'dsh');
        const session = acpSessionManager.getSession('park-dsh', 'dsh')!;
        const now = Date.now();
        session.lastActiveAt = now - ACP_DSH_IDLE_TTL_MS - 1000;
        await acpSessionManager.reapIdleSessions(now);
        expect(acpSessionManager.hasSession('park-dsh', 'dsh')).toBe(false);
        await acpSessionManager.getOrCreateSession('park-dsh', 'dsh', dsh);
        const options = vi.mocked(createACPProvider).mock.lastCall?.[0] as unknown as Record<string, unknown>;
        expect(options.existingSessionId).toBe('sess-1');
    });

    it('per-provider TTL beats the global setting, which beats the DSH default', async () => {
        const settings: unknown = {
            chat: {
                acpIdleTimeoutMinutes: 30,
                acpIdleTimeoutMinutesByProvider: { 'slow-provider': 120, 'junk-provider': 'nope' },
            },
        };
        acpSessionManager.useSettings(() => settings);
        try {
            await acpSessionManager.getOrCreateSession('slow-dsh', 'slow-provider', { ...config('a'), command: 'dsh' });
            await acpSessionManager.getOrCreateSession('global-dsh', 'global-provider', { ...config('b'), command: 'dsh' });
            await acpSessionManager.getOrCreateSession('junk-dsh', 'junk-provider', { ...config('c'), command: 'dsh' });
            vi.advanceTimersByTime(30 * 60_000 + 1000);
            await acpSessionManager.reapIdleSessions();
            // The global 30 minutes reaps both DSH sessions without a valid entry;
            // the provider override keeps its one for two hours.
            expect(acpSessionManager.hasSession('global-dsh', 'global-provider')).toBe(false);
            expect(acpSessionManager.hasSession('junk-dsh', 'junk-provider')).toBe(false);
            expect(acpSessionManager.hasSession('slow-dsh', 'slow-provider')).toBe(true);
            vi.advanceTimersByTime(90 * 60_000 + 1000);
            await acpSessionManager.reapIdleSessions();
            expect(acpSessionManager.hasSession('slow-dsh', 'slow-provider')).toBe(false);
        } finally {
            acpSessionManager.useSettings(() => null);
        }
    });

    it('the global idle cap still bounds DSH sessions even with their long TTL', async () => {
        for (let i = 0; i < ACP_MAX_IDLE_SESSIONS + 2; i++) {
            await acpSessionManager.getOrCreateSession(`dsh-cap-${i}`, 'dsh', { ...config('cap'), command: 'dsh' });
            vi.advanceTimersByTime(1000);
        }
        vi.advanceTimersByTime(ACP_MIN_IDLE_FOR_CAP_MS + 10_000);
        await acpSessionManager.reapIdleSessions();
        for (let i = 0; i < ACP_MAX_IDLE_SESSIONS + 2; i++) {
            expect(acpSessionManager.hasSession(`dsh-cap-${i}`, 'dsh')).toBe(i >= 2);
        }
    });

    it('resolves the idle TTL for one session with settings precedence', () => {
        expect(acpIdleTtlMsForSession(null, 'p', 'codex-acp')).toBe(ACP_IDLE_TTL_MS);
        expect(acpIdleTtlMsForSession(null, 'p', '/opt/homebrew/bin/dsh')).toBe(ACP_DSH_IDLE_TTL_MS);
        expect(acpIdleTtlMsForSession({ chat: { acpIdleTimeoutMinutes: 30 } }, 'p', 'dsh')).toBe(30 * 60_000);
        expect(
            acpIdleTtlMsForSession({ chat: { acpIdleTimeoutMinutes: 30, acpIdleTimeoutMinutesByProvider: { p: 90 } } }, 'p', 'dsh')
        ).toBe(90 * 60_000);
        expect(acpIdleTtlMsForSession({ chat: { acpIdleTimeoutMinutesByProvider: { p: 'junk', r: 1e20, s: 0.2 } } }, 'r', 'codex-acp')).toBe(1440 * 60_000);
        expect(acpIdleTtlMsForSession({ chat: { acpIdleTimeoutMinutesByProvider: { s: 0.2 } } }, 's', 'codex-acp')).toBe(60_000);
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
        const provider = await acpSessionManager.getOrCreateSession('up', 'codex', config());
        await expect(acpSessionManager.startSession('up', 'codex')).resolves.toEqual({
            session: {},
            provider,
            state: 'fresh',
        });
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

describe('DSH session/load rejection fallback, provider switch, and thin handoff semantics', () => {
    const dshConfig = (name: string): ACPSessionConfig => ({
        ...config(name),
        command: 'dsh',
        args: ['--profile', 'acp'],
    });

    const threadHistoryWithAttachment = (): ModelMessage[] => [
        { role: 'system', content: 'You are DeepSeek Harness.' },
        { role: 'user', content: 'Investigate /tmp/repo/a.ts' },
        { role: 'assistant', content: 'Found bug in /tmp/repo/a.ts.' },
        {
            role: 'user',
            content: [
                { type: 'text', text: 'Apply the patch and inspect this screenshot.' },
                { type: 'image', image: 'base64-png-data', mediaType: 'image/png' },
            ] as never,
        },
    ];

    it('cold start sends thin handoff with attachment; reused and normal resumed turns do not replay', async () => {
        const cfg = dshConfig('dsh-normal');

        // Turn 1: cold start
        const turn1 = await acpSessionManager.prepareTurnSession('dsh-normal', 'dsh', cfg, 'example-1m/test-model');
        expect(turn1.state).toBe('fresh');
        expect(turn1.model).toBe(turn1.provider.languageModel());
        const sel1 = selectAcpTurnMessages(threadHistoryWithAttachment(), {
            acpCommand: 'dsh',
            sessionState: turn1.state,
            streamCallIndex: 0,
            threadTitle: 'Normal DSH Thread',
        });
        expect(sel1.mode).toBe('thin-handoff');
        expect(JSON.stringify(sel1.messages)).toContain('<handoff>');
        expect(JSON.stringify(sel1.messages)).toContain('Apply the patch and inspect this screenshot.');
        expect(JSON.stringify(sel1.messages)).toContain('"type":"image"');
        expect(JSON.stringify(sel1.messages)).not.toContain('"role":"assistant"');

        // Turn 2: reused live session must not inject thin handoff
        const turn2 = await acpSessionManager.prepareTurnSession('dsh-normal', 'dsh', cfg, 'example-1m/test-model');
        expect(turn2.provider).toBe(turn1.provider);
        expect(turn2.state).toBe('reused');
        const sel2 = selectAcpTurnMessages(threadHistoryWithAttachment(), {
            acpCommand: 'dsh',
            sessionState: turn2.state,
            streamCallIndex: 0,
            threadTitle: 'Normal DSH Thread',
        });
        expect(sel2.mode).toBe('current-turn-only');
        expect(sel2.messages).toHaveLength(1);
        expect(JSON.stringify(sel2.messages)).not.toContain('<handoff>');

        // Idle reap parks sess-1, next turn resumes via session/load -> state 'resumed', no thin handoff
        const session = acpSessionManager.getSession('dsh-normal', 'dsh')!;
        const now = Date.now();
        session.lastActiveAt = now - ACP_DSH_IDLE_TTL_MS - 1000;
        await acpSessionManager.reapIdleSessions(now);
        expect(acpSessionManager.hasSession('dsh-normal', 'dsh')).toBe(false);

        const turn3 = await acpSessionManager.prepareTurnSession('dsh-normal', 'dsh', cfg, 'example-1m/test-model');
        expect(turn3.provider).not.toBe(turn1.provider);
        expect(turn3.model).toBe(turn3.provider.languageModel());
        expect(turn3.state).toBe('resumed');
        expect(turn3.resumeFallback).toBeUndefined();
        const sel3 = selectAcpTurnMessages(threadHistoryWithAttachment(), {
            acpCommand: 'dsh',
            sessionState: turn3.state,
            streamCallIndex: 0,
            threadTitle: 'Normal DSH Thread',
        });
        expect(sel3.mode).toBe('current-turn-only');
        expect(sel3.messages).toHaveLength(1);
        expect(JSON.stringify(sel3.messages)).not.toContain('<handoff>');

        // Turn 4: reuse after resume -> state 'reused', no thin handoff
        const turn4 = await acpSessionManager.prepareTurnSession('dsh-normal', 'dsh', cfg, 'example-1m/test-model');
        expect(turn4.provider).toBe(turn3.provider);
        expect(turn4.state).toBe('reused');
    });

    it('session/load rejection retries fresh at most once, switches caller to the new provider/model, preserves sanitized diagnostic, and sends thin handoff with attachment', async () => {
        const cfg = dshConfig('dsh-fallback');
        const initial = await acpSessionManager.prepareTurnSession('dsh-fallback', 'dsh', cfg, 'example-1m/test-model');
        const s0 = acpSessionManager.getSession('dsh-fallback', 'dsh')!;
        const now = Date.now();
        s0.lastActiveAt = now - ACP_DSH_IDLE_TTL_MS - 1000;
        await acpSessionManager.reapIdleSessions(now);
        expect(acpSessionManager.hasSession('dsh-fallback', 'dsh')).toBe(false);

        const rejectedProvider = fakeProvider();
        const rejectedStreamSpy = vi.spyOn(rejectedProvider.model, 'doStream');
        rejectedProvider.initSession = async () => {
            throw {
                code: -32002,
                message: 'session/load failed: Authorization: Bearer sk-secret-resume-token',
                data: { rawPayload: 'private-user-prompt-body' },
            };
        };
        const freshProvider = fakeProvider();
        const freshStreamSpy = vi.spyOn(freshProvider.model, 'doStream');

        const createdConfigs: Array<Record<string, unknown>> = [];
        vi.mocked(createACPProvider).mockImplementation(((opts: unknown) => {
            const rec = opts as Record<string, unknown>;
            createdConfigs.push(rec);
            if (rec.existingSessionId) return rejectedProvider as never;
            return freshProvider as never;
        }) as never);

        const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {});
        try {
            const turn = await acpSessionManager.prepareTurnSession('dsh-fallback', 'dsh', cfg, 'example-1m/test-model');

            // Strictly 1 resume attempt + 1 fresh retry (never loops).
            expect(createdConfigs).toHaveLength(2);
            expect(createdConfigs[0].existingSessionId).toBe('sess-1');
            expect(createdConfigs[1].existingSessionId).toBeUndefined();

            // Old rejected provider disposed; final caller switched to fresh provider & its languageModel.
            expect(disposeAcpProvider).toHaveBeenCalledWith(rejectedProvider, expect.anything());
            expect(turn.provider).toBe(freshProvider);
            expect(turn.provider).not.toBe(rejectedProvider);
            expect(turn.provider).not.toBe(initial.provider);
            expect(turn.model).toBe(freshProvider.languageModel());
            expect(turn.model).not.toBe(rejectedProvider.languageModel());
            expect(acpSessionManager.getSession('dsh-fallback', 'dsh')?.currentModelId).toBe('example-1m/test-model');

            // Real state is 'fresh', with sanitized diagnostic only (no secrets/payloads).
            expect(turn.state).toBe('fresh');
            expect(turn.resumeFallback).toEqual({ errorClass: 'JsonRpcError', code: -32002 });
            const warnText = warnSpy.mock.calls.map(c => c.join(' ')).join('\n');
            expect(warnText).toContain('JsonRpcError(code=-32002)');
            expect(warnText).not.toContain('sk-secret-resume-token');
            expect(warnText).not.toContain('private-user-prompt-body');
            expect(warnText).not.toContain('Authorization');

            // First turn after fallback sends thin handoff preserving current request + attachment.
            const sel = selectAcpTurnMessages(threadHistoryWithAttachment(), {
                acpCommand: 'dsh',
                sessionState: turn.state,
                streamCallIndex: 0,
                threadTitle: 'Fallback DSH Thread',
            });
            expect(sel.mode).toBe('thin-handoff');
            const userMsg = sel.messages.find(m => m.role === 'user');
            expect(Array.isArray(userMsg?.content)).toBe(true);
            const parts = userMsg!.content as Array<{ type: string; text?: string; mediaType?: string }>;
            expect(parts[0].text).toContain('<handoff>');
            expect(parts.some(p => p.type === 'text' && p.text === 'Apply the patch and inspect this screenshot.')).toBe(true);
            expect(parts.some(p => p.type === 'image' && p.mediaType === 'image/png')).toBe(true);

            // Streaming through the caller's returned model hits freshProvider, never rejectedProvider.
            await (turn.model as unknown as Streamable).doStream({});
            expect(freshStreamSpy).toHaveBeenCalledOnce();
            expect(rejectedStreamSpy).not.toHaveBeenCalled();
            prompts.at(-1)?.resolve({ stopReason: 'end_turn' });
            await flush();

            // Subsequent turn reuses freshProvider and does NOT replay thin handoff.
            const nextTurn = await acpSessionManager.prepareTurnSession('dsh-fallback', 'dsh', cfg, 'example-1m/test-model');
            expect(nextTurn.provider).toBe(freshProvider);
            expect(nextTurn.state).toBe('reused');
            expect(nextTurn.resumeFallback).toBeUndefined();
            const nextSel = selectAcpTurnMessages(threadHistoryWithAttachment(), {
                acpCommand: 'dsh',
                sessionState: nextTurn.state,
                streamCallIndex: 0,
                threadTitle: 'Fallback DSH Thread',
            });
            expect(nextSel.mode).toBe('current-turn-only');
            expect(nextSel.messages).toHaveLength(1);
            expect(JSON.stringify(nextSel.messages)).not.toContain('<handoff>');
        } finally {
            warnSpy.mockRestore();
            vi.mocked(createACPProvider).mockImplementation(() => fakeProvider() as never);
        }
    });

    it('double failure (session/load rejected and fresh retry also fails) retries once, preserves sanitized primary cause, and leaks no secrets', async () => {
        const cfg = dshConfig('dsh-double-fail');
        await acpSessionManager.prepareTurnSession('dsh-double-fail', 'dsh', cfg, 'example-1m/test-model');
        const s0 = acpSessionManager.getSession('dsh-double-fail', 'dsh')!;
        const now = Date.now();
        s0.lastActiveAt = now - ACP_DSH_IDLE_TTL_MS - 1000;
        await acpSessionManager.reapIdleSessions(now);

        const createdConfigs: Array<Record<string, unknown>> = [];
        vi.mocked(createACPProvider).mockImplementation(((opts: unknown) => {
            const rec = opts as Record<string, unknown>;
            createdConfigs.push(rec);
            const p = fakeProvider();
            if (rec.existingSessionId) {
                p.initSession = async () => {
                    throw { code: -32601, message: 'Method not found; cookie=secret-primary-payload' };
                };
            } else {
                p.initSession = async () => {
                    throw Object.assign(new Error('fresh start refused token=secret-retry-payload'), { code: 'ECONNRESET' });
                };
            }
            return p as never;
        }) as never);

        const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {});
        try {
            let caught: unknown;
            try {
                await acpSessionManager.prepareTurnSession('dsh-double-fail', 'dsh', cfg, 'example-1m/test-model');
            } catch (err) {
                caught = err;
            }
            expect(caught).toBeInstanceOf(AcpResumeFallbackError);
            const err = caught as AcpResumeFallbackError;
            expect(err.resumeRejection).toEqual({ errorClass: 'JsonRpcError', code: -32601 });
            expect(err.retryFailure).toEqual({ errorClass: 'Error', code: 'ECONNRESET' });
            expect(err.message).toContain('JsonRpcError(code=-32601)');
            expect(err.message).toContain('Error(code=ECONNRESET)');
            expect(err.message).not.toContain('secret-primary-payload');
            expect(err.message).not.toContain('secret-retry-payload');

            // Strictly 1 resume attempt + 1 fresh retry, and broken session cleaned up.
            expect(createdConfigs).toHaveLength(2);
            expect(createdConfigs[0].existingSessionId).toBe('sess-1');
            expect(createdConfigs[1].existingSessionId).toBeUndefined();
            expect(acpSessionManager.hasSession('dsh-double-fail', 'dsh')).toBe(false);
        } finally {
            warnSpy.mockRestore();
            vi.mocked(createACPProvider).mockImplementation(() => fakeProvider() as never);
        }
    });

    it('a warmOnly commands probe does not suppress thin handoff on the first real chat turn', async () => {
        const cfg = dshConfig('dsh-warm-only');
        await acpSessionManager.getOrCreateSession('dsh-warm-only', 'dsh', cfg, { warmOnly: true });
        await acpSessionManager.startSession('dsh-warm-only', 'dsh');

        const firstTurn = await acpSessionManager.prepareTurnSession('dsh-warm-only', 'dsh', cfg, 'example-1m/test-model');
        expect(firstTurn.state).toBe('fresh');
        const secondTurn = await acpSessionManager.prepareTurnSession('dsh-warm-only', 'dsh', cfg, 'example-1m/test-model');
        expect(secondTurn.state).toBe('reused');
    });

    it('sanitizeAcpErrorDiagnostic strips unsafe code strings and never copies error messages', () => {
        expect(sanitizeAcpErrorDiagnostic({ code: 'Bearer sk-123 with spaces', message: 'secret' })).toEqual({
            errorClass: 'UnknownError',
        });
        expect(sanitizeAcpErrorDiagnostic(Object.assign(new TypeError('Authorization: Bearer xyz'), { code: -32001 }))).toEqual({
            errorClass: 'TypeError',
            code: -32001,
        });
    });
});
