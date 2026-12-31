import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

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
                cancel: async () => {},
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

import { acpSessionManager, type ACPSessionConfig } from './acp-session-manager';
import { acpSessionTitleFromUpdate, cleanAcpSessionTitle, decideAcpSessionTitleUpdate, precheckAcpSessionTitleUpdate } from './acp-session-title';
import { isGenericTurnTitle } from './herdr/turn-title';

const ROOT = fs.mkdtempSync(path.join(os.tmpdir(), 'acp-title-'));
afterAll(() => {
    fs.rmSync(ROOT, { recursive: true, force: true });
});
const folder = (name: string) => {
    const dir = path.join(ROOT, name);
    fs.mkdirSync(dir, { recursive: true });
    return dir;
};
const config = (name = 'w', extra: Partial<ACPSessionConfig> = {}): ACPSessionConfig => ({
    command: 'agy-acp',
    args: [],
    cwd: folder(name),
    mcpServers: [],
    ...extra,
});

describe('acpSessionTitleFromUpdate', () => {
    it('extracts and cleans valid session_info_update titles', () => {
        expect(acpSessionTitleFromUpdate({ sessionUpdate: 'session_info_update', title: '  "ACP 会话标题同步"  ' })).toBe('ACP 会话标题同步');
        expect(acpSessionTitleFromUpdate({ sessionUpdate: 'session_info_update', title: '「自动更新对话标题」' })).toBe('自动更新对话标题');
        expect(acpSessionTitleFromUpdate({ sessionUpdate: 'session_info_update', title: 'Fix "foo"\n\tand "bar"' })).toBe('Fix "foo" and "bar"');
    });

    it('rejects non-matching updates, empty/whitespace/null values, and >100 UTF-16 unit titles', () => {
        expect(acpSessionTitleFromUpdate(null)).toBeNull();
        expect(acpSessionTitleFromUpdate({ sessionUpdate: 'agent_message_chunk', title: 'Ignored' })).toBeNull();
        expect(acpSessionTitleFromUpdate({ sessionUpdate: 'session_info_update' })).toBeNull();
        expect(acpSessionTitleFromUpdate({ sessionUpdate: 'session_info_update', title: null })).toBeNull();
        expect(acpSessionTitleFromUpdate({ sessionUpdate: 'session_info_update', title: '   \r\n\t  ' })).toBeNull();
        expect(acpSessionTitleFromUpdate({ sessionUpdate: 'session_info_update', title: '""' })).toBeNull();
        expect(cleanAcpSessionTitle('a'.repeat(100))).toBe('a'.repeat(100));
        expect(cleanAcpSessionTitle('a'.repeat(101))).toBeNull();
    });
});

describe('decideAcpSessionTitleUpdate', () => {
    it('short-circuits ineligible thread rows in precheckAcpSessionTitleUpdate before message turn counting', () => {
        expect(
            precheckAcpSessionTitleUpdate({
                currentTitle: 'User Renamed',
                metadata: { titleByUser: true },
                incomingTitle: 'ACP Title',
                titleFollowsConversation: true,
            })
        ).toBeNull();

        expect(
            precheckAcpSessionTitleUpdate({
                currentTitle: 'Custom Board Thread',
                metadata: {},
                incomingTitle: 'ACP Title',
                titleFollowsConversation: true,
            })
        ).toBeNull();

        expect(
            precheckAcpSessionTitleUpdate({
                currentTitle: 'Initial Auto Title',
                metadata: { autoTitle: 'Initial Auto Title', autoTitleTurns: 1, autoTitleByACP: true },
                incomingTitle: 'Later Topic',
                titleFollowsConversation: false,
            })
        ).toBeNull();

        expect(
            precheckAcpSessionTitleUpdate({
                currentTitle: 'Initial Auto Title',
                metadata: { autoTitle: 'Initial Auto Title', autoTitleTurns: 1, autoTitleByACP: true },
                incomingTitle: '请继续',
                titleFollowsConversation: true,
                isGenericTitle: isGenericTurnTitle,
            })
        ).toBeNull();

        expect(
            precheckAcpSessionTitleUpdate({
                currentTitle: 'New Chat',
                metadata: {},
                incomingTitle: '  "Eligible Title"  ',
                titleFollowsConversation: false,
            })
        ).toBe('Eligible Title');
    });

    it('applies once to New Chat or empty title and blocks subsequent overwrites when titleFollowsConversation is off', () => {
        const first = decideAcpSessionTitleUpdate({
            currentTitle: 'New Chat',
            metadata: {},
            incomingTitle: '  "支持 ACP 标题同步"  ',
            titleFollowsConversation: false,
            userTurns: 1,
            isGenericTitle: isGenericTurnTitle,
        });
        expect(first).toEqual({
            apply: true,
            title: '支持 ACP 标题同步',
            skipUpdatedAt: false,
            metadata: {
                autoTitle: '支持 ACP 标题同步',
                autoTitleTurns: 1,
                autoTitleByACP: true,
            },
        });

        const second = decideAcpSessionTitleUpdate({
            currentTitle: '支持 ACP 标题同步',
            metadata: first.apply ? first.metadata : {},
            incomingTitle: '第二个话题',
            titleFollowsConversation: false,
            userTurns: 2,
            isGenericTitle: isGenericTurnTitle,
        });
        expect(second).toEqual({ apply: false });
    });

    it('upgrades a deterministic first-message fallback once even when titleFollowsConversation is off', () => {
        const upgraded = decideAcpSessionTitleUpdate({
            currentTitle: '这是一段没有直连 Tool Model 的截断首条消息…',
            metadata: {
                autoTitle: '这是一段没有直连 Tool Model 的截断首条消息…',
                autoTitleTurns: 1,
                autoTitleFallback: true,
            },
            incomingTitle: 'ACP 秒级生成的标题',
            titleFollowsConversation: false,
            userTurns: 1,
        });
        expect(upgraded).toEqual({
            apply: true,
            title: 'ACP 秒级生成的标题',
            skipUpdatedAt: false,
            metadata: {
                autoTitle: 'ACP 秒级生成的标题',
                autoTitleTurns: 1,
                autoTitleByACP: true,
                autoTitleFallback: false,
            },
        });

        const repeated = decideAcpSessionTitleUpdate({
            currentTitle: 'ACP 秒级生成的标题',
            metadata: upgraded.apply ? upgraded.metadata : {},
            incomingTitle: '不应再次覆盖',
            titleFollowsConversation: false,
            userTurns: 2,
        });
        expect(repeated).toEqual({ apply: false });
    });

    it('never overwrites user-renamed titles (metadata.titleByUser) or custom non-auto titles', () => {
        expect(
            decideAcpSessionTitleUpdate({
                currentTitle: 'My Renamed Chat',
                metadata: { titleByUser: true, autoTitle: 'Old Auto' },
                incomingTitle: 'ACP Title',
                titleFollowsConversation: true,
                userTurns: 3,
            })
        ).toEqual({ apply: false });

        expect(
            decideAcpSessionTitleUpdate({
                currentTitle: 'New Chat',
                metadata: { titleByUser: true },
                incomingTitle: 'ACP Title',
                titleFollowsConversation: true,
                userTurns: 1,
            })
        ).toEqual({ apply: false });

        expect(
            decideAcpSessionTitleUpdate({
                currentTitle: 'Explicit Board Thread',
                metadata: {},
                incomingTitle: 'ACP Title',
                titleFollowsConversation: true,
                userTurns: 2,
            })
        ).toEqual({ apply: false });
    });

    it('follows topic changes quietly when titleFollowsConversation is on while ignoring duplicates, fillers, and same-turn toolModel titles', () => {
        const baseMeta = { autoTitle: 'Kyoto trip plan', autoTitleTurns: 1, autoTitleByACP: true };

        // Same title -> no-op.
        expect(
            decideAcpSessionTitleUpdate({
                currentTitle: 'Kyoto trip plan',
                metadata: baseMeta,
                incomingTitle: 'Kyoto trip plan',
                titleFollowsConversation: true,
                userTurns: 2,
                isGenericTitle: isGenericTurnTitle,
            })
        ).toEqual({ apply: false });

        // Generic continuation filler -> no-op.
        expect(
            decideAcpSessionTitleUpdate({
                currentTitle: 'Kyoto trip plan',
                metadata: baseMeta,
                incomingTitle: '请继续',
                titleFollowsConversation: true,
                userTurns: 2,
                isGenericTitle: isGenericTurnTitle,
            })
        ).toEqual({ apply: false });

        // Real topic shift -> applies with skipUpdatedAt: true.
        expect(
            decideAcpSessionTitleUpdate({
                currentTitle: 'Kyoto trip plan',
                metadata: baseMeta,
                incomingTitle: 'Tokyo ramen guide',
                titleFollowsConversation: true,
                userTurns: 2,
                isGenericTitle: isGenericTurnTitle,
            })
        ).toEqual({
            apply: true,
            title: 'Tokyo ramen guide',
            skipUpdatedAt: true,
            metadata: {
                autoTitle: 'Tokyo ramen guide',
                autoTitleTurns: 2,
                autoTitleByACP: true,
            },
        });

        // Direct toolModel generated the title on turn 1 -> same-turn ACP push does not clobber it.
        expect(
            decideAcpSessionTitleUpdate({
                currentTitle: 'Direct ToolModel Title',
                metadata: { autoTitle: 'Direct ToolModel Title', autoTitleTurns: 1 },
                incomingTitle: 'ACP Same-Turn Title',
                titleFollowsConversation: true,
                userTurns: 1,
                isGenericTitle: isGenericTurnTitle,
            })
        ).toEqual({ apply: false });
    });
});

describe('ACPSessionManager session_info_update callback', () => {
    beforeEach(() => {
        prompts.length = 0;
    });

    afterEach(async () => {
        acpSessionManager.setSessionTitleCallback(null);
        await acpSessionManager.cleanupAllSessions();
    });

    it('delivers primary session_info_update titles mid-turn and post-turn while filtering child and subagent sessions', async () => {
        const received: Array<[string, string]> = [];
        acpSessionManager.setSessionTitleCallback((threadId, title) => {
            received.push([threadId, title]);
        });

        const provider = await acpSessionManager.getOrCreateSession('thread-main', 'agy', config('main'));
        const client = { sessionUpdate: vi.fn(), setSessionUpdateHandler: vi.fn() };
        const model = Object.assign(provider.languageModel(), { client });
        expect(acpSessionManager.setupSessionUpdateHandler('thread-main', 'agy')).toBe(true);
        await (model as unknown as { doStream: (o: object) => Promise<unknown> }).doStream({});

        // Mid-turn valid update for primary sessionId (`sess-1`).
        await client.sessionUpdate({
            sessionId: 'sess-1',
            update: { sessionUpdate: 'session_info_update', title: '  "Initial ACP Title"  ' },
        });
        // Whitespace-only title is ignored.
        await client.sessionUpdate({
            sessionId: 'sess-1',
            update: { sessionUpdate: 'session_info_update', title: '   ' },
        });
        // Multiplexed child subagent sessionId is ignored.
        await client.sessionUpdate({
            sessionId: 'sess-child',
            update: { sessionUpdate: 'session_info_update', title: 'Child Subagent Title' },
        });

        // Settle prompt: late post-turn session_info_update still arrives.
        prompts[0].resolve({ stopReason: 'end_turn' });
        for (let i = 0; i < 5; i++) await Promise.resolve();
        await client.sessionUpdate({
            sessionId: 'sess-1',
            update: { sessionUpdate: 'session_info_update', title: 'Post-Turn Refined Title' },
        });

        // Subagent ACP session (`requestThreadId` != `threadId`) never renames the parent chat.
        const subProvider = await acpSessionManager.getOrCreateSession('sub-run-1', 'agy', config('sub', { requestThreadId: 'thread-main' }));
        const subClient = { sessionUpdate: vi.fn(), setSessionUpdateHandler: vi.fn() };
        const subModel = Object.assign(subProvider.languageModel(), { client: subClient });
        expect(acpSessionManager.setupSessionUpdateHandler('sub-run-1', 'agy')).toBe(true);
        await (subModel as unknown as { doStream: (o: object) => Promise<unknown> }).doStream({});
        await subClient.sessionUpdate({
            sessionId: (subModel as { sessionId?: string | null }).sessionId ?? 'sess-2',
            update: { sessionUpdate: 'session_info_update', title: 'Subagent Task Title' },
        });

        // Cleaned-up session no longer emits title callbacks.
        await acpSessionManager.cleanupSessionForProvider('thread-main', 'agy');
        await client.sessionUpdate({
            sessionId: 'sess-1',
            update: { sessionUpdate: 'session_info_update', title: 'After Cleanup Title' },
        });

        expect(received).toEqual([
            ['thread-main', 'Initial ACP Title'],
            ['thread-main', 'Post-Turn Refined Title'],
        ]);
    });
});
