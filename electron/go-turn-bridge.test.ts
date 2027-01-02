import { jsonSchema, tool } from 'ai';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { z } from 'zod';
import type { AdoptedTurn, PreparedTurnRequest, StreamTurnOutcome, TurnAttempt, TurnContext, TurnErrorEndByGo } from './chat-turn-context';
import { isTokenLimitError, toPublicGenerationError } from './generation-error';
import { generationId } from './generation-registry';
import { estimateTokensFromText } from './token-counter';
import { bashCallEnv } from './tools/bashCallEnv';
import { fullOutputOf } from './tools/outputBudget';
import {
    GoTurnBridge,
    type GoRetryHost,
    type GoTurnHost,
    capturedPlainValue,
    compactOverheadForWire,
    deserializeError,
    deserializeOutcome,
    goClaimAgrees,
    goTurnCustomHeadersBlocks,
    goTurnHermesBlocker,
    goTurnNoBaseURLBlocks,
    goTurnProxyPortBlocks,
    goTurnToolBlocker,
    publicProviderConfig,
    registerGoTurnBridgeRoutes,
    toWire,
} from './go-turn-bridge';

/* eslint-disable @typescript-eslint/no-explicit-any -- stubbed host objects */

const flush = () => new Promise(resolve => setImmediate(resolve));

function makeTurn(threadId = 't1'): TurnContext {
    return {
        threadId,
        model: 'p1:gpt-x',
        opts: { source: 'test' },
        perf: { genStart: Date.now(), phaseMark: 0 },
        perfPhase: () => {},
        refreshMessagesForRetry: () => ({ added: 0, rebased: false, progressed: false }),
        thinkingBindingRejectionError: () => null,
        savedUserMessageId: 'u1',
        messages: [],
        abortController: new AbortController(),
        workspacePath: null,
        workspaceHostId: null,
        snapshotPromise: null,
        capturedStreamError: 'stale',
        hasAttemptedTokenLimitCompaction: false,
        systemPromptForRecovery: '',
        thinkingDisabledForGeneration: false,
        lastSentModelMessages: undefined,
    };
}

function makePrepared(tools: Record<string, any> | undefined): PreparedTurnRequest {
    return {
        providerId: 'p1',
        modelId: 'gpt-x',
        provider: {
            id: 'p1',
            name: 'P1',
            type: 'openai',
            apiKey: 'sk-SECRET',
            baseURL: 'https://api.example.com/v1',
            customHeaders: '{"Authorization":"Bearer SECRET2"}',
            enabled: true,
        } as any,
        effectiveProviderType: 'openai',
        effectiveToolKeys: ['Echo'],
        selectedTools: tools,
        initialActiveTools: ['Echo'],
        usedMemories: [],
        systemPrompt: 'be brief',
        effectiveSkillIds: [],
        turnStartedAtMs: 1,
        autoCompactSettings: { enabled: false } as any,
        contextWindow: 128000,
        summaryAiModel: undefined,
        uiMessagesForCompaction: [],
        turnVisionInput: undefined,
        modelMessages: [{ role: 'user', content: [{ type: 'image', image: new Uint8Array([1, 2, 3]) }] }] as any,
        insertOptions: { parentId: 'u1' },
        modelSupportsReasoning: false,
        modelServiceTiers: undefined,
        providerOptions: { openai: { store: false } },
        usesNativeContextManagement: false,
        useWireSafeBinaryCompactionEstimate: false,
        sanitizeStatelessResponseMessages: m => m,
        systemWithCache: [],
        isGeminiTextModel: false,
        completionRecovery: {} as any,
        hasCalledOtherToolsInSession: false,
        aiModel: {} as any,
        generationRequestedAt: performance.now(),
        isAcpProvider: false,
        maxOutputTokens: undefined,
    };
}

interface Harness {
    host: GoTurnHost;
    bridge: GoTurnBridge;
    turn: TurnContext;
    calls: Record<string, any[]>;
    /** The Node "activeGenerations" for the one thread. */
    active: { controller: AbortController | null };
}

function makeHarness(
    over: Partial<GoTurnHost> & { tools?: Record<string, any>; prepared?: PreparedTurnRequest | null } = {},
    options?: ConstructorParameters<typeof GoTurnBridge>[1]
): Harness {
    const turn = makeTurn();
    const active = { controller: null as AbortController | null };
    const calls: Record<string, any[]> = {
        prepareTurn: [],
        finalizeTurn: [],
        finalizeTurnError: [],
        settleTurnEnd: [],
        releaseStoppedTurn: [],
        adoptTurn: [],
        stopGeneration: [],
        sideEffects: [],
    };
    const prepared = over.prepared === undefined ? makePrepared(over.tools) : over.prepared;
    const host: GoTurnHost = {
        classifyTurn: () => null,
        prepareTurn: async (...args) => {
            calls.prepareTurn.push(args);
            active.controller = turn.abortController;
            return turn;
        },
        prepareTurnRequest: async (_t, attempt) => {
            attempt.activeProviderId = 'p1';
            return prepared;
        },
        classifyPrepared: () => null,
        adoptTurn: async (a: AdoptedTurn) => {
            calls.adoptTurn.push(a);
        },
        beginStream: (t, attempt) => {
            attempt.messageStorageId = `${t.threadId}--m1`;
            return { uiMessageId: 'm1', messageStorageId: attempt.messageStorageId };
        },
        runInTurnContext: (_t, _a, _p, fn) => fn(),
        finalizeTurn: (...args) => {
            calls.finalizeTurn.push(args);
        },
        finalizeTurnError: (...args) => {
            calls.finalizeTurnError.push(args);
        },
        settleTurnEnd: t => {
            calls.settleTurnEnd.push(t);
        },
        releaseStoppedTurn: (...args) => {
            calls.releaseStoppedTurn.push(args);
        },
        ownsThread: t => active.controller === t.abortController,
        stopGeneration: threadId => {
            calls.stopGeneration.push(threadId);
            const c = active.controller;
            active.controller = null;
            c?.abort();
        },
        threadSyncSideEffects: (type, data) => {
            calls.sideEffects.push([type, data]);
            return type !== 'thread_updated';
        },
        ...over,
    };
    return { host, bridge: new GoTurnBridge(host, options), turn, calls, active };
}

const echoTools = (execute?: (input: any, opts: any) => any) => ({
    Echo: tool({
        description: 'Echo the text',
        inputSchema: z.object({ text: z.string(), times: z.number().default(2) }),
        execute: execute ?? (async ({ text, times }: { text: string; times: number }) => ({ echoed: text.repeat(times) })),
        toModelOutput: ({ output }: { output: any }) => ({ type: 'text' as const, value: `echo:${output.echoed}` }),
    }),
});

const userMessage = { role: 'user', parts: [{ type: 'text', text: 'hi' }] };

afterEach(() => {
    vi.useRealTimers();
});

describe('GoTurnBridge', () => {
    it('runs a prepare -> tool -> finish round trip', async () => {
        const h = makeHarness({ tools: echoTools() });
        const prep = await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage, opts: { source: 'test', sourceClient: { bogus: true } } });
        expect(prep.status).toBe(200);
        const body = prep.body as any;
        expect(body.kind).toBe('go');
        expect(body.turnId).toEqual(expect.any(String));
        expect(body.messageStorageId).toBe('t1--m1');
        expect(body.savedUserMessageId).toBe('u1');
        expect(body.systemPrompt).toBe('be brief');
        expect(body.modelMessages[0].content[0].image).toBe(Buffer.from([1, 2, 3]).toString('base64'));
        expect(body.generationRequestedAtMs).toBeGreaterThan(Date.now() - 60_000);
        expect(body.tools).toHaveLength(1);
        expect(body.tools[0]).toMatchObject({ name: 'Echo', type: 'function', description: 'Echo the text' });
        expect(body.tools[0].inputSchema).toMatchObject({ type: 'object', properties: { text: { type: 'string' } } });
        // The socket never reaches prepareTurn; the per-attempt resets happened.
        expect(h.calls.prepareTurn[0][3]).toEqual({ source: 'test' });
        expect(h.turn.capturedStreamError).toBeNull();
        expect(h.bridge.size).toBe(1);

        const res = await h.bridge.tool({ turnId: body.turnId, toolCallId: 'c1', toolName: 'Echo', input: { text: 'ab' }, messages: [] });
        expect(res).toEqual({ status: 200, body: { output: { echoed: 'abab' }, modelOutput: { type: 'text', value: 'echo:abab' } } });

        const bad = await h.bridge.tool({ turnId: body.turnId, toolCallId: 'c2', toolName: 'Echo', input: { text: 5 } });
        expect((bad.body as any).errorKind).toBe('invalid-input');
        const missing = await h.bridge.tool({ turnId: body.turnId, toolCallId: 'c3', toolName: 'Nope', input: {} });
        expect((missing.body as any).errorKind).toBe('no-such-tool');

        const now = Date.now();
        const fin = await h.bridge.finish({
            turnId: body.turnId,
            outcome: {
                messageStorageId: 't1--m1',
                uiMessageId: 'm1',
                liveCompaction: null,
                toolTimingTracker: { startTimestamps: { c1: now - 50 }, durations: { c1: 40 } },
                firstTokenAtMs: now - 100,
                lastStreamAtMs: now,
                totalUsage: { inputTokens: 10, outputTokens: 5, totalTokens: 15 },
                allSteps: [],
            },
        });
        expect(fin).toEqual({ status: 200, body: { ok: true } });
        expect(h.calls.finalizeTurn).toHaveLength(1);
        const outcome = h.calls.finalizeTurn[0][3] as StreamTurnOutcome;
        expect(outcome.toolTimingTracker.durations.get('c1')).toBe(40);
        expect(outcome.toolTimingTracker.startTimestamps.get('c1')).toBe(now - 50);
        // Epoch -> performance.now() base: close to "now" on the performance clock.
        expect(Math.abs((outcome.lastStreamTimestamp ?? 0) - performance.now())).toBeLessThan(5_000);
        expect(h.calls.settleTurnEnd).toHaveLength(1);
        expect(h.bridge.size).toBe(0);
        expect((await h.bridge.finish({ turnId: body.turnId, outcome: {} })).status).toBe(404);
        expect((await h.bridge.tool({ turnId: body.turnId, toolCallId: 'x', toolName: 'Echo', input: {} })).status).toBe(404);
    });

    it('gives a Bash call what Go says about its bot, for that call only', async () => {
        const h = makeHarness({
            tools: { Bash: tool({ description: 'b', inputSchema: z.object({}), execute: async () => (await Promise.resolve(), { env: bashCallEnv() }) }) } as any,
        });
        const { turnId } = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const call = async (bashEnv?: unknown) =>
            ((await h.bridge.tool({ turnId, toolCallId: 'c1', toolName: 'Bash', input: {}, bashEnv })).body as any).output.env;
        const nova = { ALMA_BOT_ID: 'nova', ALMA_TURN_TOKEN: 'tok-n' };
        const mira = { ALMA_BOT_ID: 'mira', ALMA_TURN_TOKEN: 'tok-m', ALMA_ROOM_ID: 'r1' };
        // Two calls at once under one id (some models number their calls).
        expect(await Promise.all([call(nova), call(mira)])).toEqual([nova, mira]);
        expect(await call()).toEqual({});
        expect(await call(['x'])).toEqual({});
    });

    it('never sends credentials', async () => {
        const h = makeHarness({ tools: echoTools() });
        const prep = await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage });
        const json = JSON.stringify(prep.body);
        expect(json).not.toContain('SECRET');
        expect((prep.body as any).provider).toEqual({
            id: 'p1',
            name: 'P1',
            type: 'openai',
            baseURL: 'https://api.example.com/v1',
            enabled: true,
            hasCustomHeaders: true,
        });
        expect(publicProviderConfig(null)).toBeNull();
    });

    it('answers kind:node before any side effect when the turn must stay in Node', async () => {
        const h = makeHarness({ classifyTurn: () => 'acp-provider' });
        const prep = await h.bridge.prepare({ threadId: 't1', model: 'acp:claude', userMessage });
        expect(prep.body).toEqual({ kind: 'node', reason: 'acp-provider' });
        expect(h.calls.prepareTurn).toHaveLength(0);
        expect(h.bridge.size).toBe(0);
    });

    it('hands a started turn back to Node (adopted) when the prepared request must stay there', async () => {
        const h = makeHarness({ tools: echoTools(), classifyPrepared: () => 'tool:mcp__x' });
        const prep = await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage });
        expect(prep.body).toEqual({ kind: 'node', reason: 'tool:mcp__x', adopted: true });
        expect(h.calls.adoptTurn).toHaveLength(1);
        expect(h.calls.adoptTurn[0].first).toHaveProperty('prepared');
        expect(h.calls.adoptTurn[0].turn).toBe(h.turn);
        expect(h.bridge.size).toBe(0);
    });

    it('adopts a turn whose prepareTurnRequest threw', async () => {
        const boom = new Error('Provider not found or disabled');
        const h = makeHarness({
            prepareTurnRequest: async () => {
                throw boom;
            },
        });
        const prep = await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage });
        expect(prep.body).toEqual({ kind: 'node', reason: 'prepare-error', adopted: true });
        expect(h.calls.adoptTurn[0].first).toEqual({ error: boom });
    });

    it('answers kind:done for the image shortcut and still settles the turn', async () => {
        const h = makeHarness({ prepared: null });
        const prep = await h.bridge.prepare({ threadId: 't1', model: 'p1:img', userMessage });
        expect(prep.body).toEqual({ kind: 'done', threadId: 't1', savedUserMessageId: 'u1' });
        expect(h.calls.adoptTurn[0].first).toEqual({ prepared: null });
        expect(h.bridge.size).toBe(0);
    });

    it('rejects malformed requests', async () => {
        const h = makeHarness();
        expect((await h.bridge.prepare({ model: 'x' })).status).toBe(400);
        expect((await h.bridge.prepare({ threadId: 't', model: 'x', userMessage: { role: 'user' } })).status).toBe(400);
        expect((await h.bridge.tool({ turnId: 'x' })).status).toBe(400);
        expect((await h.bridge.finish({ turnId: 'x' })).status).toBe(400);
        expect(h.bridge.sideEffects({ payload: {} }).status).toBe(400);
    });

    it('stop aborts an in-flight tool and drops the turn', async () => {
        let seenSignal: AbortSignal | undefined;
        const h = makeHarness(
            {
                tools: echoTools(
                    (_input, { abortSignal }) =>
                        new Promise((_resolve, reject) => {
                            seenSignal = abortSignal;
                            abortSignal.addEventListener('abort', () => reject(new Error('aborted')));
                        })
                ),
            },
            { abortedGraceMs: 20 }
        );
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const pending = h.bridge.tool({ turnId: prep.turnId, toolCallId: 'c1', toolName: 'Echo', input: { text: 'a' } });
        await flush();
        expect(seenSignal?.aborted).toBe(false);

        h.host.stopGeneration('t1'); // what the Stop button / a steer-supersede does
        expect(seenSignal?.aborted).toBe(true);
        expect((await pending).body).toEqual({ aborted: true, error: 'Generation stopped' });
        await flush();
        expect(h.calls.releaseStoppedTurn).toHaveLength(1);
        expect(h.calls.settleTurnEnd).toHaveLength(1);

        // Go's late finish is answered `aborted` and finalize does not run.
        expect((await h.bridge.finish({ turnId: prep.turnId, outcome: {} })).body).toEqual({ ok: true, aborted: true });
        expect(h.calls.finalizeTurn).toHaveLength(0);
        expect(h.bridge.size).toBe(0);
    });

    it('finalize hands Go its ingredients and holds the thread\'s stops until the finish', async () => {
        const seen: any[] = [];
        const log: string[] = [];
        let h!: ReturnType<typeof makeHarness>;
        h = makeHarness({
            tools: echoTools(),
            finalizeIngredients: (_t, _p, ids) => {
                seen.push(ids);
                return { generationRequestedAt: 5, selections: { autoSelectedSkills: ['s1'] }, sideChannel: { c9: { output: 'x', isError: true } } };
            },
            closeToolContext: (threadId: string) => {
                log.push(`close:${threadId}`);
                return false;
            },
            settleStoppedRows: () => {},
        });
        expect(h.bridge.finalize({}).status).toBe(400);
        expect(h.bridge.finalize({ turnId: 'nope' }).status).toBe(404);
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const fin = h.bridge.finalize({ turnId: prep.turnId, toolCallIds: ['c9', 3] });
        expect(fin.status).toBe(200);
        expect(fin.body).toMatchObject({ generationRequestedAt: 5, selections: { autoSelectedSkills: ['s1'] }, sideChannel: { c9: { output: 'x', isError: true } } });
        expect((fin.body as any).perfOffsetMs).toEqual(expect.any(Number));
        expect(seen).toEqual([['c9']]);
        // A second finalize of the same turn is declined.
        expect(h.bridge.finalize({ turnId: prep.turnId }).body).toEqual({ aborted: true });

        const window = h.bridge.finalizingFor('t1');
        expect(window).toBeInstanceOf(Promise);
        let closed: any;
        const close = h.bridge.toolContextCloseRoute({ turnId: prep.turnId, reason: 'stop' }).then(r => (closed = r));
        await flush();
        await flush();
        expect(closed).toBeUndefined();
        expect(log).toEqual([]);

        await h.bridge.finish({ turnId: prep.turnId, outcome: { messageStorageId: 't1--m1', uiMessageId: 'm1', allSteps: [], finalizeByGo: { written: true } } });
        expect(h.calls.finalizeTurn).toHaveLength(1);
        expect((h.calls.finalizeTurn[0][3] as StreamTurnOutcome).finalizeByGo).toEqual({ written: true });
        // The stop lands after the finish, and finds the turn gone.
        await close;
        expect(closed.body).toEqual({ stopped: false });
        expect(h.bridge.finalizingFor('t1')).toBeUndefined();
    });

    it('finalize answers aborted for a stopped turn', async () => {
        const h = makeHarness({ tools: echoTools(), finalizeIngredients: () => ({ generationRequestedAt: 0, selections: {}, sideChannel: {} }) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        h.host.stopGeneration('t1');
        expect(h.bridge.finalize({ turnId: prep.turnId }).body).toEqual({ aborted: true });
        expect(h.bridge.finalizingFor('t1')).toBeUndefined();
    });

    it('finalize is refused when the host has no ingredients', async () => {
        const h = makeHarness({ tools: echoTools() });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect(h.bridge.finalize({ turnId: prep.turnId }).status).toBe(404);
    });

    it('an unfinished finalize window releases its stops after 15s', async () => {
        vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
        const h = makeHarness({ tools: echoTools(), finalizeIngredients: () => ({ generationRequestedAt: 0, selections: {}, sideChannel: {} }) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        h.bridge.finalize({ turnId: prep.turnId });
        const window = h.bridge.finalizingFor('t1')!;
        let done = false;
        void window.then(() => (done = true));
        vi.advanceTimersByTime(15_000);
        await flush();
        await flush();
        expect(done).toBe(true);
        expect(h.bridge.finalizingFor('t1')).toBeUndefined();
    });

    describe('lifecycle slice C: the finalize window is Go\'s', () => {
        const ingredients = () => ({ generationRequestedAt: 5, selections: { autoSelectedSkills: ['s1'] }, sideChannel: { c9: { output: 'x' } } });
        const gated = () => {
            const asked: string[][] = [];
            let answer!: (r: Record<string, string>) => void;
            let fail!: (e: Error) => void;
            const stopGate = (ids: string[]) => {
                asked.push(ids);
                return new Promise<Record<string, string>>((res, rej) => {
                    answer = res;
                    fail = rej;
                });
            };
            return { asked, stopGate, answer: (r: Record<string, string>) => answer(r), fail: (e: Error) => fail(e) };
        };

        it('the begin carries the ingredients; finalize answers them without a window', async () => {
            const g = gated();
            const h = makeHarness({ tools: echoTools(), finalizeIngredients: ingredients, stopGate: g.stopGate });
            const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
            expect(prep.finalizeWindow).toEqual({ perfOffsetMs: expect.any(Number), generationRequestedAt: 5, selections: { autoSelectedSkills: ['s1'] } });
            const fin = h.bridge.finalize({ turnId: prep.turnId, toolCallIds: ['c9'], ingredientsOnly: true });
            expect(fin.body).toEqual({ perfOffsetMs: prep.finalizeWindow.perfOffsetMs, ...ingredients() });
            expect(h.bridge.finalizingFor('t1')).toBeUndefined();
            expect(g.asked).toEqual([]);
        });

        it('a stop asks Go once; stops in the meantime wait on the same answer, then run in their own tick', async () => {
            const g = gated();
            const h = makeHarness({ tools: echoTools(), finalizeIngredients: ingredients, stopGate: g.stopGate });
            const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
            expect(h.bridge.stopGate('t2')).toBeUndefined();
            const first = h.bridge.stopGate('t1');
            const second = h.bridge.stopGate('t1');
            expect(first).toBeInstanceOf(Promise);
            expect(second).toBeInstanceOf(Promise);
            expect(g.asked).toEqual([[prep.turnId]]);
            const order: string[] = [];
            void first!.then(() => order.push('first'));
            void second!.then(() => order.push('second'));
            g.answer({ [prep.turnId]: 'claimed' });
            await flush();
            await flush();
            expect(order).toEqual(['first', 'second']);
            expect(h.bridge.stopGate('t1')).toBeUndefined();
            expect(g.asked).toHaveLength(1);
        });

        it('a failed stop gate lets the stop go ahead', async () => {
            const g = gated();
            const h = makeHarness({ tools: echoTools(), finalizeIngredients: ingredients, stopGate: g.stopGate });
            await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage });
            const p = h.bridge.stopGate('t1')!;
            const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
            g.fail(new Error('connection refused'));
            await p;
            warn.mockRestore();
            expect(h.bridge.stopGate('t1')).toBeUndefined();
        });

        it("a stopped turn is not asked about; Go's own stop marks the turn claimed", async () => {
            const g = gated();
            const h = makeHarness({ tools: echoTools(), finalizeIngredients: ingredients, stopGate: g.stopGate, closeToolContext: () => false, settleStoppedRows: () => {} });
            const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
            await h.bridge.toolContextCloseRoute({ turnId: prep.turnId, reason: 'stop' });
            expect(h.bridge.stopGate('t1')).toBeUndefined();
            expect(g.asked).toEqual([]);
        });

        it("a finish whose finalize Go wrote keeps the thread's stops off until it is out", async () => {
            const g = gated();
            const h = makeHarness({ tools: echoTools(), finalizeIngredients: ingredients, stopGate: g.stopGate });
            const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
            const finish = h.bridge.finish({ turnId: prep.turnId, outcome: { messageStorageId: 't1--m1', uiMessageId: 'm1', allSteps: [], finalizeByGo: { written: true } } });
            const tail = h.bridge.stopGate('t1');
            expect(tail).toBeInstanceOf(Promise);
            expect(g.asked).toEqual([]);
            let done = false;
            void tail!.then(() => (done = true));
            await finish;
            expect(h.calls.finalizeTurn).toHaveLength(1);
            await new Promise(r => setImmediate(r));
            await flush();
            expect(done).toBe(true);
            expect(h.bridge.stopGate('t1')).toBeUndefined();
        });

        it('without the host stop gate (ALMA_NODE_TURN_FINALIZE_WINDOW=1) the window is Node\'s', async () => {
            const h = makeHarness({ tools: echoTools(), finalizeIngredients: ingredients });
            const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
            expect(prep.finalizeWindow).toBeUndefined();
            expect(h.bridge.stopGate('t1')).toBeUndefined();
            h.bridge.finalize({ turnId: prep.turnId });
            expect(h.bridge.stopGate('t1')).toBe(h.bridge.finalizingFor('t1'));
            expect(h.bridge.stopGate('t1')).toBeInstanceOf(Promise);
        });
    });

    it('runs prepareStepCompaction for a Go turn with its wire state', async () => {
        const seen: any[] = [];
        const h = makeHarness({
            tools: echoTools(),
            prepareStepCompaction: async (ctx, state, input) => {
                seen.push({ threadId: ctx.threadId, count: ctx.turnHistoryModelCount, state: { ...state }, input });
                ctx.heartbeat();
                state.lastCompactionStep = input.stepNumber;
                state.allowOneExtraStep = true;
                return { kind: 'compacted', messages: [{ role: 'user', content: 'summary' }], staleSignatures: ['sig'] };
            },
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const wireState = { lastCompactionStep: null, allowOneExtraStep: false, rewroteModelList: false, turnStepsBeforeThisCall: 0, streamCallIndex: 0 };
        const input = { stepNumber: 2, stepCount: 2, usage: { inputTokens: 9 }, lastStepToolMessages: [], activeToolNames: ['Echo'] };
        const r = await h.bridge.compact({ turnId: prep.turnId, state: wireState, input });
        expect(r.status).toBe(200);
        // null on the wire is -Infinity (never compacted) for the shared method.
        expect(seen[0].state.lastCompactionStep).toBe(-Infinity);
        expect(seen[0].threadId).toBe('t1');
        expect(seen[0].input.activeToolNames).toEqual(['Echo']);
        expect(r.body).toMatchObject({
            kind: 'compacted',
            messages: [{ role: 'user', content: 'summary' }],
            staleSignatures: ['sig'],
            state: { lastCompactionStep: 2, allowOneExtraStep: true, liveCompaction: null },
        });
        // Bad bodies and unknown turns are refused; an aborted turn never compacts.
        expect((await h.bridge.compact({ turnId: prep.turnId })).status).toBe(400);
        expect((await h.bridge.compact({ turnId: 'nope', state: wireState, input })).status).toBe(404);
        h.host.stopGeneration('t1');
        expect((await h.bridge.compact({ turnId: prep.turnId, state: wireState, input })).body).toEqual({ kind: 'none', state: wireState });
        expect(seen).toHaveLength(1);
    });

    it('preserves mid-turn thrash state across compact() and syncs compactionThrash on finish()', async () => {
        const seenState: any[] = [];
        const thrashCalls: Array<{ threadId: string; phase: string; suspendedAtTokens?: number }> = [];
        const h = makeHarness({
            tools: echoTools(),
            prepareStepCompaction: async (_ctx, state, input) => {
                seenState.push({ ...state });
                state.verifyAfterCompaction = false;
                state.suspended = true;
                state.suspendedAtTokens = 180_000;
                state.lastCompactionStep = input.stepNumber;
                return { kind: 'none' };
            },
            recordCompactionThrash: (threadId, phase, suspendedAtTokens) => {
                thrashCalls.push({ threadId, phase, suspendedAtTokens });
            },
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const wireState = {
            lastCompactionStep: 1,
            allowOneExtraStep: false,
            rewroteModelList: true,
            turnStepsBeforeThisCall: 0,
            streamCallIndex: 0,
            verifyAfterCompaction: true,
            suspended: true,
            suspendedAtTokens: 175_000,
        };
        const input = { stepNumber: 2, stepCount: 2, usage: { inputTokens: 180_000 }, lastStepToolMessages: [], activeToolNames: ['Echo'] };
        const r = await h.bridge.compact({ turnId: prep.turnId, state: wireState, input });
        expect(r.status).toBe(200);
        expect(seenState[0]).toMatchObject({
            verifyAfterCompaction: true,
            suspended: true,
            suspendedAtTokens: 175_000,
        });
        expect((r.body as any).state).toMatchObject({
            verifyAfterCompaction: false,
            suspended: true,
            suspendedAtTokens: 180_000,
        });

        const fin = await h.bridge.finish({
            turnId: prep.turnId,
            compactionThrash: { phase: 'suspended', suspendedAtTokens: 180_000 },
            outcome: {
                finalText: 'ok',
                parts: [{ type: 'text', text: 'ok' }],
                uiMessageId: 'u-fin',
                totalUsage: { inputTokens: 180_000, outputTokens: 50, totalTokens: 180_050 },
                finishReason: 'stop',
            },
        });
        expect(fin.status).toBe(200);
        expect(thrashCalls).toEqual([{ threadId: 't1', phase: 'suspended', suspendedAtTokens: 180_000 }]);
    });

    it('C4: hands Go the archive settings and applies the step compaction Go made', async () => {
        const applied: any[] = [];
        const h = makeHarness({
            tools: echoTools(),
            applyStepCompaction: (ctx, apply) => {
                applied.push({ threadId: ctx.threadId, apply });
            },
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect(prep.compactionArchive).toEqual({ root: expect.any(String), enabled: expect.any(Boolean) });
        const persist = { summary: 's', compactedMessageIds: ['a', 7, 'b'], originalTokenCount: 10, compactedTokenCount: 4 };
        const r = await h.bridge.compact({ turnId: prep.turnId, apply: { staleSignatures: ['sig', 3], persist } });
        expect(r).toEqual({ status: 200, body: { kind: 'applied' } });
        // A live-only compaction carries no persist payload.
        await h.bridge.compact({ turnId: prep.turnId, apply: { staleSignatures: [] } });
        expect(applied).toEqual([
            { threadId: 't1', apply: { staleSignatures: ['sig'], persist: { ...persist, compactedMessageIds: ['a', 'b'] } } },
            { threadId: 't1', apply: { staleSignatures: [] } },
        ]);
        expect((await h.bridge.compact({ turnId: 'nope', apply: { staleSignatures: [] } })).status).toBe(404);

        // A host that cannot apply never offers it: no archive settings, 501.
        const n = makeHarness({ tools: echoTools() });
        const prep2 = (await n.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect(prep2.compactionArchive).toBeUndefined();
        expect((await n.bridge.compact({ turnId: prep2.turnId, apply: { staleSignatures: [] } })).status).toBe(501);
    });

    it('C3: parks the compaction on the summary call Go makes, in two calls', async () => {
        const got: Array<string | null | Error> = [];
        let mayAsk = true;
        let summarySignal: AbortSignal | undefined;
        const prepared = { ...makePrepared(echoTools()), summaryAiModel: {} as any, summaryIsTurnModel: true };
        const h = makeHarness({
            prepared,
            prepareStepCompaction: async (ctx, state, input) => {
                summarySignal = ctx.signal;
                expect(typeof ctx.summarize === 'function').toBe(mayAsk);
                let summary: string | null = null;
                try {
                    summary = ctx.summarize ? await ctx.summarize('U: hi', input.stepNumber === 3 ? 'old' : null, undefined, { prefixCount: 2, persistedWork: 'active', wireRatio: 1.2 }) : null;
                    got.push(summary);
                } catch (error) {
                    got.push(error as Error);
                }
                state.lastCompactionStep = input.stepNumber;
                return { kind: 'compacted', messages: [{ role: 'user', content: summary ?? 'node summary' }], staleSignatures: [] };
            },
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect(prep.compactSummaryInGo).toBe(true);
        const wireState = { lastCompactionStep: null, allowOneExtraStep: false, rewroteModelList: false, turnStepsBeforeThisCall: 0, streamCallIndex: 0 };
        const input = (stepNumber: number) => ({ stepNumber, stepCount: 2, lastStepToolMessages: [] });

        // First call: Node reaches the summary and asks Go for it.
        const ask = await h.bridge.compact({ turnId: prep.turnId, state: wireState, input: input(2), goSummary: true });
        expect(ask.body).toMatchObject({ kind: 'summarize', formattedMessages: 'U: hi', state: wireState });
        expect(ask.body).toMatchObject({ prefixCount: 2, persistedWork: 'active', wireRatio: 1.2 });
        expect((ask.body as any).previousSummary).toBeUndefined();
        const id = (ask.body as any).summaryId;
        // A stale id is refused; the right one gets the compaction's response.
        expect((await h.bridge.compact({ turnId: prep.turnId, summary: { id: 'x', text: 'no' } })).status).toBe(409);
        const done = await h.bridge.compact({ turnId: prep.turnId, summary: { id, text: 'go summary' } });
        expect(done.body).toMatchObject({ kind: 'compacted', messages: [{ role: 'user', content: 'go summary' }], state: { lastCompactionStep: 2 } });

        // node: true has Node make the call; an error fails it.
        const ask2 = await h.bridge.compact({ turnId: prep.turnId, state: wireState, input: input(3), goSummary: true });
        expect(ask2.body).toMatchObject({ kind: 'summarize', previousSummary: 'old' });
        const done2 = await h.bridge.compact({ turnId: prep.turnId, summary: { id: (ask2.body as any).summaryId, node: true } });
        expect(done2.body).toMatchObject({ messages: [{ content: 'node summary' }] });
        const ask3 = await h.bridge.compact({ turnId: prep.turnId, state: wireState, input: input(4), goSummary: true });
        await h.bridge.compact({ turnId: prep.turnId, summary: { id: (ask3.body as any).summaryId, error: 'HTTP 500' } });
        expect(got).toEqual(['go summary', null, new Error('HTTP 500')]);

        expect(summarySignal?.aborted).toBe(false);
        const stopped = await h.bridge.compact({ turnId: prep.turnId, state: wireState, input: input(4), goSummary: true });
        await h.bridge.compact({ turnId: prep.turnId, summary: { id: (stopped.body as any).summaryId, cancelled: true } });
        expect(summarySignal?.aborted).toBe(true);
        expect(got.pop()).toEqual(new Error('summary cancelled'));

        // Without goSummary the hook is not offered.
        mayAsk = false;
        const plain = await h.bridge.compact({ turnId: prep.turnId, state: wireState, input: input(5) });
        expect(plain.body).toMatchObject({ kind: 'compacted', messages: [{ content: 'node summary' }] });

        // A turn that ends while parked rejects the summary, so nothing hangs.
        mayAsk = true;
        const ask4 = await h.bridge.compact({ turnId: prep.turnId, state: wireState, input: input(6), goSummary: true });
        expect((ask4.body as any).kind).toBe('summarize');
        h.host.stopGeneration('t1');
        await h.bridge.finish({ turnId: prep.turnId, outcome: {} });
        await new Promise(r => setTimeout(r, 30));
        expect(got).toHaveLength(5);
        expect(got[3]).toBeNull();
        expect(got[4]).toBeInstanceOf(Error);
    });

    it('drops an aborted turn Go never finishes after the grace period', async () => {
        const h = makeHarness({ tools: echoTools() }, { abortedGraceMs: 10 });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        h.host.stopGeneration('t1');
        expect(h.bridge.has(prep.turnId)).toBe(true);
        await new Promise(resolve => setTimeout(resolve, 30));
        expect(h.bridge.size).toBe(0);
    });

    it('stops and drops a turn that goes idle', async () => {
        vi.useFakeTimers();
        const h = makeHarness({ tools: echoTools() }, { idleTimeoutMs: 1_000 });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        vi.advanceTimersByTime(600);
        await h.bridge.tool({ turnId: prep.turnId, toolCallId: 'c1', toolName: 'Echo', input: { text: 'a' } }); // resets the timer
        vi.advanceTimersByTime(600);
        expect(h.calls.stopGeneration).toHaveLength(0);
        vi.advanceTimersByTime(500);
        expect(h.calls.stopGeneration).toEqual(['t1']);
        expect(h.turn.abortController.signal.aborted).toBe(true);
        expect(h.bridge.size).toBe(0);
    });

    it('an idle turn waiting on its approval card is kept, and stopped once nobody is asked', async () => {
        vi.useFakeTimers();
        let waiting = true;
        const asked: string[] = [];
        const h = makeHarness({ tools: echoTools(), waitsOnUser: async threadId => (asked.push(threadId), waiting) }, { idleTimeoutMs: 1_000 });
        await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage });
        await vi.advanceTimersByTimeAsync(5_500);
        expect(asked.length).toBeGreaterThanOrEqual(5);
        expect(asked.every(t => t === 't1')).toBe(true);
        expect(h.calls.stopGeneration).toHaveLength(0);
        expect(h.bridge.size).toBe(1);
        waiting = false;
        await vi.advanceTimersByTimeAsync(1_000);
        expect(h.calls.stopGeneration).toEqual(['t1']);
        expect(h.bridge.size).toBe(0);
    });

    it('task-event: a pushed subagent progress event goes to the run as the event op and keeps the turn alive', async () => {
        vi.useFakeTimers();
        const ops: Record<string, unknown>[] = [];
        const h = makeHarness({ tools: echoTools(), taskRunOp: async body => (ops.push(body), {}) }, { idleTimeoutMs: 1_000 });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        vi.advanceTimersByTime(600);
        h.bridge.taskEventPushed({ type: '__alma_go', op: 'task_event', taskId: 'task1', turnId: prep.turnId, event: { type: 'delta', deltas: [] } });
        // Handed over at once, before anything later on the socket.
        expect(ops).toEqual([{ taskId: 'task1', turnId: prep.turnId, op: 'event', event: { type: 'delta', deltas: [] } }]);
        vi.advanceTimersByTime(600);
        expect(h.calls.stopGeneration).toHaveLength(0);
        // No taskId: dropped; a background run after its turn: still handed over.
        h.bridge.taskEventPushed({ turnId: prep.turnId, event: {} });
        h.bridge.taskEventPushed({ taskId: 'task1', turnId: 'gone', event: { type: 'tool', text: 'x' } });
        expect(ops).toHaveLength(2);
        vi.advanceTimersByTime(500);
        expect(h.calls.stopGeneration).toEqual(['t1']);
    });

    it('an idle turn that lost its thread to a newer one is aborted without stopping the newer turn', async () => {
        vi.useFakeTimers();
        const h = makeHarness({ tools: echoTools() }, { idleTimeoutMs: 1_000 });
        await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage });
        h.active.controller = new AbortController(); // a newer turn took over without aborting ours
        vi.advanceTimersByTime(1_100);
        expect(h.calls.stopGeneration).toHaveLength(0);
        expect(h.turn.abortController.signal.aborted).toBe(true);
        expect(h.active.controller.signal.aborted).toBe(false);
        expect(h.bridge.size).toBe(0);
    });

    it('routes a stream error through finalizeTurnError, and hands a rethrow to the retry shell', async () => {
        const h = makeHarness({ tools: echoTools() });
        const a = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect((await h.bridge.finish({ turnId: a.turnId, error: { message: 'bad request', statusCode: 400 } })).body).toEqual({ ok: true });
        const err = h.calls.finalizeTurnError[0][2];
        expect(err).toBeInstanceOf(Error);
        expect(err.message).toBe('bad request');
        expect(err.statusCode).toBe(400);
        expect(h.calls.settleTurnEnd).toHaveLength(1);

        const retryable = new Error('LLM_EMPTY_STREAM');
        const h2 = makeHarness({
            tools: echoTools(),
            finalizeTurnError: () => {
                throw retryable;
            },
        });
        const b = (await h2.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect((await h2.bridge.finish({ turnId: b.turnId, error: { message: 'LLM_EMPTY_STREAM' } })).body).toEqual({ ok: true, adopted: true });
        expect(h2.calls.adoptTurn[0].first).toEqual({ thrown: retryable });
        expect(h2.calls.settleTurnEnd).toHaveLength(0); // the retry shell settles it
        expect(h2.bridge.size).toBe(0);
    });

    it('a finalize that throws goes to the error path', async () => {
        const h = makeHarness({
            tools: echoTools(),
            finalizeTurn: () => {
                throw new Error('finalize broke');
            },
        });
        const a = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        await h.bridge.finish({ turnId: a.turnId, outcome: { messageStorageId: 't1--m1', uiMessageId: 'm1' } });
        expect(h.calls.finalizeTurnError[0][2].message).toBe('finalize broke');
        expect((h.calls.finalizeTurnError[0][1] as TurnAttempt).messageStorageId).toBe('t1--m1');
    });

    it('runs broadcast side effects and says whether to send', () => {
        const h = makeHarness();
        expect(h.bridge.sideEffects({ threadId: 't1', payload: { type: 'thread_generating', data: { id: 't1', isGenerating: false } } }).body).toEqual({
            ok: true,
            send: true,
        });
        expect(h.bridge.sideEffects({ threadId: 't1', payload: { type: 'thread_updated', data: { id: 'c1' } } }).body).toEqual({ ok: true, send: false });
        expect(h.calls.sideEffects).toEqual([
            ['thread_generating', { id: 't1', isGenerating: false }],
            ['thread_updated', { id: 'c1' }],
        ]);
    });

    it("ptc: open runs in the turn with run_script's state; close and discard need no turn", async () => {
        const PTC = Symbol.for('alma.ptcExecutor');
        const state = { siblingTools: {}, apiBaseUrl: 'http://x', almaBin: '/a' };
        const runScript: any = { description: 'run' };
        runScript[PTC] = state;
        const ops: any[] = [];
        let inContext = false;
        const h = makeHarness({
            tools: { ...echoTools(), run_script: runScript },
            runInTurnContext: async (_t, _a, _p, fn) => {
                inContext = true;
                try {
                    return await fn();
                } finally {
                    inContext = false;
                }
            },
            ptcOp: (op, st, body) => {
                ops.push([op, st, body.session, inContext]);
                return op === 'open'
                    ? { session: 's1', token: 'tk', preamble: 'P', workingDirectory: undefined }
                    : op === 'close'
                      ? { toolCalls: [{ name: 'Read', error: undefined }], savedTokens: 3, note: 'n' }
                      : {};
            },
        });
        const prep = await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage, opts: { source: 'test' } });
        const turnId = (prep.body as any).turnId;
        expect(await h.bridge.ptc({ op: 'open', turnId, toolCallId: 'c1' })).toEqual({ status: 200, body: { session: 's1', token: 'tk', preamble: 'P' } });
        // An undefined field is left out (JSON), not sent as null.
        const closed = await h.bridge.ptc({ op: 'close', session: 's1', stdoutTokens: 2 });
        expect(JSON.stringify(closed.body)).toBe('{"toolCalls":[{"name":"Read"}],"savedTokens":3,"note":"n"}');
        expect(await h.bridge.ptc({ op: 'discard', session: 's2' })).toEqual({ status: 200, body: {} });
        expect(ops).toEqual([
            ['open', state, undefined, true],
            ['close', undefined, 's1', false],
            ['discard', undefined, 's2', false],
        ]);
        expect((await h.bridge.ptc({ op: 'open', turnId: 'nope', toolCallId: 'c1' })).status).toBe(404);
        expect((await h.bridge.ptc({ op: 'open', turnId })).status).toBe(400);
        expect((await h.bridge.ptc({})).status).toBe(400);

        // A turn without run_script, and one that was stopped.
        const h2 = makeHarness({ tools: echoTools(), ptcOp: () => ({}) });
        const p2 = await h2.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage, opts: { source: 'test' } });
        const t2 = (p2.body as any).turnId;
        expect((await h2.bridge.ptc({ op: 'open', turnId: t2, toolCallId: 'c1' })).body).toEqual({ error: 'run_script is not available in this turn' });
        h2.bridge.abort({ turnId: t2 });
        expect((await h2.bridge.ptc({ op: 'open', turnId: t2, toolCallId: 'c1' })).body).toEqual({ aborted: true, error: 'Generation stopped' });

        const h3 = makeHarness();
        expect((await h3.bridge.ptc({ op: 'close', session: 's' })).status).toBe(404);
    });

    it('registers secret-guarded routes', async () => {
        const routes = new Map<string, (req: any, res: any) => Promise<unknown>>();
        const h = makeHarness();
        registerGoTurnBridgeRoutes({ post: (p, fn) => routes.set(p, fn as any) }, h.bridge, req => req.headers['x-alma-go-secret'] === 's3cret');
        expect([...routes.keys()]).toEqual([
            '/__alma_go/turn/prepare',
            '/__alma_go/turn/tool',
            '/__alma_go/turn/shell/close',
            '/__alma_go/turn/shell/steer',
            '/__alma_go/turn/bash',
            '/__alma_go/turn/task',
            '/__alma_go/turn/task-run',
            '/__alma_go/turn/ptc',
            '/__alma_go/turn/finish',
            '/__alma_go/turn/retry',
            '/__alma_go/turn/end-state',
            '/__alma_go/turn/finalize',
            '/__alma_go/turn/broadcast-side-effects',
            '/__alma_go/turn/row',
            '/__alma_go/turn/steering',
            '/__alma_go/turn/validate',
            '/__alma_go/turn/trace',
            '/__alma_go/turn/abort',
            '/__alma_go/turn/persist-image',
            '/__alma_go/turn/compact',
            '/__alma_go/turn/history-node',
            '/__alma_go/turn/tool-result',
            '/__alma_go/turn/resolve-proxy',
            '/__alma_go/turn/tool-context/open',
            '/__alma_go/turn/tool-context/close',
            '/__alma_go/turn/acp-continue',
            '/__alma_go/acp-hooks',
        ]);
        const res = () => {
            const r: any = { code: 0, payload: undefined, ended: false };
            r.status = (c: number) => ((r.code = c), r);
            r.json = (b: unknown) => ((r.payload = b), r);
            r.end = () => ((r.ended = true), r);
            return r;
        };
        const denied = res();
        await routes.get('/__alma_go/turn/broadcast-side-effects')!({ headers: {}, body: {} }, denied);
        expect(denied.code).toBe(403);
        const ok = res();
        await routes.get('/__alma_go/turn/broadcast-side-effects')!(
            { headers: { 'x-alma-go-secret': 's3cret' }, body: { threadId: 't1', payload: { type: 'x', data: {} } } },
            ok
        );
        expect(ok.code).toBe(200);
        expect(ok.payload).toEqual({ ok: true, send: true });
    });
});

describe('goTurnHermesBlocker (b3: no native function calling)', () => {
    it('lets plain schemas stream in Go and keeps patternProperties in Node', async () => {
        const plain = tool({ description: 'p', inputSchema: z.object({ a: z.string(), b: z.array(z.number()).optional() }), execute: async () => 'ok' });
        const record = tool({ description: 'r', inputSchema: z.object({ m: z.record(z.string().regex(/^x/), z.number()) }), execute: async () => 'ok' });
        const nested = tool({
            description: 'n',
            inputSchema: jsonSchema<any>({ type: 'object', properties: { deep: { anyOf: [{ type: 'object', patternProperties: { '^a': {} } }] } } }),
            execute: async () => 'ok',
        });
        await expect(goTurnHermesBlocker({ plain })).resolves.toBeNull();
        const recordSchema = JSON.stringify(await (await import('@ai-sdk/provider-utils')).asSchema(record.inputSchema).jsonSchema);
        await expect(goTurnHermesBlocker({ plain, record })).resolves.toBe(recordSchema.includes('patternProperties') ? 'b3:no-function-calling:pattern-properties' : null);
        await expect(goTurnHermesBlocker({ plain, nested })).resolves.toBe('b3:no-function-calling:pattern-properties');
    });
});

describe('GoTurnBridge B3 (Go-driven turns)', () => {
    it('begin() runs in-process, awaits an async classifyPrepared and adds the stream settings', async () => {
        const settings = { streamTimeoutMs: 1000, toolTimeoutMs: 2000, chattyTimeoutMs: null, requestHeaders: { 'X-A': '1' } };
        const h = makeHarness({ tools: echoTools(), classifyPrepared: async () => null, streamSettings: () => settings });
        const res = await h.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined);
        expect(res.body).toMatchObject({ kind: 'go', ...settings });
        const late = makeHarness({ tools: echoTools(), classifyPrepared: async () => 'compaction-near' });
        expect((await late.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body).toEqual({ kind: 'node', reason: 'compaction-near', adopted: true });
        const broken = makeHarness({
            tools: echoTools(),
            classifyPrepared: async () => {
                throw new Error('estimate failed');
            },
        });
        expect((await broken.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body).toEqual({ kind: 'node', reason: 'classify-error', adopted: true });
        expect(broken.calls.adoptTurn).toHaveLength(1);
    });

    it('row() writes through the host with the turn insert options and returns injected parts', async () => {
        const rows: any[] = [];
        const h = makeHarness({
            tools: echoTools(),
            writeRow: (_t, _a, req) => {
                rows.push(req);
                return req.op === 'read' ? { message: { id: 'm1' }, inPath: true } : { ok: true };
            },
            injectedParts: () => [{ type: 'file', url: 'data:x' }],
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const msg = { id: 'm1', role: 'assistant', parts: [{ type: 'text', text: 'hi' }] };
        expect((await h.bridge.row({ turnId: prep.turnId, op: 'first', message: msg })).body).toEqual({
            ok: true,
            injectedParts: [{ type: 'file', url: 'data:x' }],
            aborted: false,
        });
        expect(rows[0]).toMatchObject({ op: 'first', insertOptions: { parentId: 'u1' }, reasoningEnded: false });
        expect((await h.bridge.row({ turnId: prep.turnId, op: 'read' })).body).toMatchObject({ message: { id: 'm1' }, inPath: true });
        expect((await h.bridge.row({ turnId: prep.turnId, op: 'stream' })).status).toBe(400);
        expect((await h.bridge.row({ turnId: prep.turnId, op: 'bogus' })).status).toBe(400);
        expect((await h.bridge.row({ turnId: 'nope', op: 'read' })).status).toBe(404);
        // G7 (d) step 2: a touch asking for `insert` answers the first op's insert options.
        expect((await h.bridge.row({ turnId: prep.turnId, op: 'touch', insert: true })).body).toEqual({
            injectedParts: [{ type: 'file', url: 'data:x' }],
            insertOptions: { parentId: 'u1' },
            aborted: false,
        });
        expect((await h.bridge.row({ turnId: prep.turnId, op: 'touch' })).body).not.toHaveProperty('insertOptions');
        expect(rows).toHaveLength(2);

        // A stopped turn may only settle and read its row.
        h.host.stopGeneration('t1');
        expect((await h.bridge.row({ turnId: prep.turnId, op: 'touch', insert: true })).body).toEqual({ aborted: true });
        expect((await h.bridge.row({ turnId: prep.turnId, op: 'stream', message: msg })).body).toEqual({ aborted: true });
        expect((await h.bridge.row({ turnId: prep.turnId, op: 'stopped', message: msg })).body).toMatchObject({ ok: true, aborted: true });
    });

    it('B28: steering() compares Go\'s queue on take; finish() passes Go\'s steer queue to settleTurnEnd', async () => {
        const compares: any[] = [];
        const settles: any[] = [];
        let pending = 1;
        const h = makeHarness({
            tools: echoTools(),
            pendingSteering: () => pending,
            takeSteering: async () => {
                pending = 0;
                return { steers: [{ role: 'user', content: 'more' }], uiMessageId: 'm2', messageStorageId: 't1--m2', insertOptions: {} };
            },
            steerMirrorCompare: (site, threadId, ids) => {
                compares.push([site, threadId, ids]);
            },
            settleTurnEnd: (t, go) => {
                settles.push([t, go]);
            },
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect(h.bridge.isBridgedController(h.turn.abortController)).toBe(true);
        expect(h.bridge.isBridgedController(new AbortController())).toBe(false);
        // A take without Go's queue (older Go) compares nothing.
        await h.bridge.steering({ turnId: prep.turnId });
        expect(compares).toEqual([]);
        await h.bridge.steering({ turnId: prep.turnId, take: true, queue: ['s1'] });
        expect(compares).toEqual([['take', 't1', ['s1']]]);
        await h.bridge.finish({ turnId: prep.turnId, outcome: { messageStorageId: 't1--m1', uiMessageId: 'm1', allSteps: [] }, steerQueue: [] });
        expect(settles).toHaveLength(1);
        expect(settles[0][1]).toEqual({ steerQueue: [] });
    });
    it('B30: steering() hands the take the bodies Go holds for its queue', async () => {
        const gos: unknown[] = [];
        let pending = 1;
        const h = makeHarness({
            tools: echoTools(),
            pendingSteering: () => pending,
            takeSteering: async (_t, _a, _p, go) => {
                gos.push(go);
                pending = 0;
                return { steers: [{ role: 'user', content: 'more' }], uiMessageId: 'm2', messageStorageId: 't1--m2', insertOptions: {} };
            },
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const body = { id: 's1', role: 'user', parts: [{ type: 'text', text: 'more' }] };
        await h.bridge.steering({ turnId: prep.turnId, take: true, queue: ['s1', 7], bodies: [body] });
        pending = 1;
        // Without bodies (a queue above the cap): the queue, no bodies.
        await h.bridge.steering({ turnId: prep.turnId, take: true, queue: ['s1'] });
        pending = 1;
        // Without a queue (Node mode): nothing of Go's.
        await h.bridge.steering({ turnId: prep.turnId, take: true });
        expect(gos).toEqual([{ queue: ['s1'], bodies: [body] }, { queue: ['s1'], bodies: [] }, undefined]);
    });
    it('steering() peeks, takes and moves the row to the fresh bubble', async () => {
        let pending = 2;
        const rows: any[] = [];
        const h = makeHarness({
            tools: echoTools(),
            pendingSteering: () => pending,
            takeSteering: async () => {
                pending = 0;
                return {
                    steers: [{ role: 'user', content: 'also this' }],
                    uiMessageId: 'm2',
                    messageStorageId: 't1--m2',
                    insertOptions: { parentId: 's1' },
                };
            },
            writeRow: (_t, _a, req) => (rows.push(req), {}),
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect((await h.bridge.steering({ turnId: prep.turnId })).body).toEqual({ pending: 2 });
        expect((await h.bridge.steering({ turnId: prep.turnId, take: true })).body).toEqual({
            steers: [{ role: 'user', content: 'also this' }],
            uiMessageId: 'm2',
            messageStorageId: 't1--m2',
            pending: 0,
        });
        expect((await h.bridge.steering({ turnId: prep.turnId, take: true })).body).toEqual({ pending: 0 });
        await h.bridge.row({ turnId: prep.turnId, op: 'first', message: { id: 'm2', role: 'assistant', parts: [] } });
        expect(rows[0].insertOptions).toEqual({ parentId: 's1' });
        expect((await h.bridge.steering({})).status).toBe(400);
    });

    it('a Recall result becomes a used memory, and finish carries the captured stream error', async () => {
        const recall = {
            Recall: tool({
                description: 'recall',
                inputSchema: z.object({ q: z.string() }),
                execute: async () => ({ memories: [{ id: 'mem1', content: 'likes tea' }] }),
            }),
        };
        const h = makeHarness({ tools: recall });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        // Lifecycle slice C: the first Recall changed the selections, the second did not.
        expect(((await h.bridge.tool({ turnId: prep.turnId, toolCallId: 'c1', toolName: 'Recall', input: { q: 'tea' } })).body as any).selectionsChanged).toBe(true);
        expect(((await h.bridge.tool({ turnId: prep.turnId, toolCallId: 'c2', toolName: 'Recall', input: { q: 'tea' } })).body as any).selectionsChanged).toBeUndefined();
        await h.bridge.finish({
            turnId: prep.turnId,
            capturedError: { message: 'upstream reset', name: 'AI_APICallError' },
            outcome: { messageStorageId: 't1--m1', uiMessageId: 'm1' },
        });
        const prepared = h.calls.finalizeTurn[0][2] as PreparedTurnRequest;
        expect(prepared.usedMemories).toEqual([{ id: 'mem1', content: 'likes tea' }]);
        expect((h.turn.capturedStreamError as any).message).toBe('upstream reset');
    });

    it("a Go turn's steps are recorded to the trace before finalize", async () => {
        const order: string[] = [];
        const recorded: [string, unknown[]][] = [];
        const h = makeHarness({
            tools: echoTools(),
            recordTraceSteps: (id, steps) => {
                order.push('trace');
                recorded.push([id, steps]);
            },
            finalizeTurn: () => {
                order.push('finalize');
            },
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const steps = [{ stepNumber: 0, finishReason: 'stop', usage: { inputTokens: 3 }, toolCalls: [], text: 'hi' }];
        await h.bridge.finish({ turnId: prep.turnId, traceSteps: steps, outcome: { messageStorageId: 't1--m1', uiMessageId: 'm1' } });
        expect(recorded).toEqual([['t1--m1', steps]]);
        expect(order).toEqual(['trace', 'finalize']);
    });

    it('bash / subagent activity reaches Go at most once a second', async () => {
        vi.useFakeTimers({ toFake: ['Date'] });
        let onActivity: (() => void) | undefined;
        const notified: string[] = [];
        const h = makeHarness({
            tools: echoTools(),
            beginStream: (t, attempt, _p, hooks) => {
                onActivity = hooks.onActivity;
                attempt.messageStorageId = `${t.threadId}--m1`;
                return { uiMessageId: 'm1', messageStorageId: attempt.messageStorageId };
            },
        });
        const res = (await h.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined, { notifyActivity: id => notified.push(id) })).body as any;
        onActivity?.();
        onActivity?.();
        expect(notified).toEqual([res.turnId]);
        vi.advanceTimersByTime(1_100);
        onActivity?.();
        expect(notified).toEqual([res.turnId, res.turnId]);
    });

    it('a stop tells Go through the begin hook', async () => {
        const notified: string[] = [];
        const h = makeHarness({ tools: echoTools() }, { abortedGraceMs: 10 });
        const res = (await h.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined, { notifyAborted: id => notified.push(id) })).body as any;
        h.host.stopGeneration('t1');
        h.host.stopGeneration('t1');
        expect(notified).toEqual([res.turnId]);
    });

    it('go-bridge(turn-touch): injected parts reach Go through the begin hook; touchPush needs both pushes', async () => {
        const injected: string[] = [];
        const h = makeHarness({ tools: echoTools() }, { abortedGraceMs: 10 });
        const res = (
            await h.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined, {
                notifyAborted: () => {},
                notifyInjected: id => injected.push(id),
            })
        ).body as any;
        expect(res.touchPush).toBe(true);
        h.bridge.injected('t1--other');
        expect(injected).toEqual([]);
        h.bridge.injected(res.messageStorageId);
        expect(injected).toEqual([res.turnId]);
        // A stopped turn is not told.
        h.host.stopGeneration('t1');
        h.bridge.injected(res.messageStorageId);
        expect(injected).toEqual([res.turnId]);

        const h2 = makeHarness({ tools: echoTools() });
        const res2 = (await h2.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined, { notifyAborted: () => {} })).body as any;
        expect(res2.kind).toBe('go');
        expect(res2.touchPush).toBeUndefined();
    });
});

describe('GoTurnBridge B4 (fidelity)', () => {
    it("validate() answers the SDK validator's verdict and the parsed value", async () => {
        const h = makeHarness({ tools: echoTools() });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect((await h.bridge.validate({ turnId: prep.turnId, toolName: 'Echo', input: { text: 'a' } })).body).toEqual({ success: true, value: { text: 'a', times: 2 } });
        const bad = (await h.bridge.validate({ turnId: prep.turnId, toolName: 'Echo', input: { text: 5 } })).body as any;
        expect(bad.success).toBe(false);
        expect(bad.cause).toMatch(/expected string/i);
        expect((await h.bridge.validate({ turnId: prep.turnId, toolName: 'Nope', input: { a: 1 } })).body).toEqual({ success: true, value: { a: 1 } });
        expect((await h.bridge.validate({ turnId: 'gone', toolName: 'Echo', input: {} })).status).toBe(404);
        // A validated call is not validated again (defaults already applied).
        const seen: any[] = [];
        const h2 = makeHarness({ tools: echoTools(async (input: any) => (seen.push(input), { echoed: 'x' })) });
        const prep2 = (await h2.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        await h2.bridge.tool({ turnId: prep2.turnId, toolCallId: 'c1', toolName: 'Echo', input: { text: 'a', times: 1 }, validated: true });
        expect(seen).toEqual([{ text: 'a', times: 1 }]);
    });

    it('trace() records a step, its thinking signatures and a stream error as they happen', async () => {
        const steps: [string, unknown[]][] = [];
        const signatures: string[][] = [];
        const errors: [string, any, boolean | undefined][] = [];
        const h = makeHarness({
            tools: echoTools(),
            recordTraceSteps: (id, s) => steps.push([id, s]),
            recordStepSignatures: (_p, s) => signatures.push(s),
            recordStreamError: (id, _p, e, traced) => errors.push([id, e, traced]),
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const step = { stepNumber: 0, text: 'hi' };
        expect(h.bridge.trace({ turnId: prep.turnId, step, signatures: ['sig1', ''] }).body).toEqual({ ok: true });
        h.bridge.trace({ turnId: prep.turnId, messageStorageId: 't1--m2', error: { message: 'prompt is too long: 210000 tokens > 200000 maximum', name: 'AI_APICallError' } });
        expect(steps).toEqual([['t1--m1', [step]]]);
        expect(signatures).toEqual([['sig1']]);
        expect(errors[0][0]).toBe('t1--m2');
        expect(errors[0][1].message).toMatch(/prompt is too long/);
        expect(errors[0][2]).toBe(false);
        // Go wrote the op's error row: Node keeps only the rejection ledger.
        h.bridge.trace({ turnId: prep.turnId, messageStorageId: 't1--m2', error: { message: 'boom', name: 'AI_APICallError' }, errorTraced: true });
        expect(errors[1][2]).toBe(true);
        // A provider's error object reaches recordError as the plain object streamTurn saw.
        const rawError = { message: 'upstream blew up', type: 'server_error' };
        h.bridge.trace({ turnId: prep.turnId, messageStorageId: 't1--m2', error: { message: JSON.stringify(rawError), name: 'Error' }, rawError });
        expect(errors[2][1]).toEqual(rawError);
        expect(errors[2][1] instanceof Error).toBe(false);
        // Still accepted after a stop, while the turn is known.
        h.host.stopGeneration('t1');
        h.bridge.trace({ turnId: prep.turnId, step });
        expect(steps).toHaveLength(2);
        expect(h.bridge.trace({ turnId: 'gone', step }).status).toBe(404);
    });

    it("abort() is the 4 h watchdog: the turn's controller stops and the stop names the reason", async () => {
        const h = makeHarness({ tools: echoTools() }, { abortedGraceMs: 10 });
        const res = (await h.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any;
        expect(h.bridge.abort({ turnId: res.turnId, reason: 'max_generation_time' }).body).toEqual({ ok: true, aborted: true });
        expect(h.turn.abortController.signal.aborted).toBe(true);
        await new Promise(r => setImmediate(r));
        expect(h.calls.releaseStoppedTurn[0][2]).toBe('max_generation_time');
        expect(h.calls.stopGeneration).toEqual([]);
    });

    it('finish with an abortReason ends the trace as aborted, stops the tools and still takes the error path', async () => {
        const aborted: [string, string][] = [];
        const h = makeHarness({ tools: echoTools(), finalizeTraceAborted: (id, reason) => aborted.push([id, reason]) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        await h.bridge.finish({
            turnId: prep.turnId,
            abortReason: 'tool_execution_timeout',
            error: { message: 'STREAM_INACTIVITY_TIMEOUT', name: 'StreamInactivityTimeoutError', duringTool: true },
        });
        expect(aborted).toEqual([['t1--m1', 'tool_execution_timeout']]);
        expect(h.turn.abortController.signal.aborted).toBe(true);
        expect(h.calls.finalizeTurnError).toHaveLength(1);
        expect(h.calls.releaseStoppedTurn).toEqual([]);
    });
});

describe('GoTurnBridge B7 (direct MCP calls)', () => {
    const MCP_TOOL_META = Symbol.for('alma.mcpTool');
    const mcpTools = () => {
        const call: any = tool({
            description: 'An MCP tool',
            inputSchema: z.object({ q: z.string() }),
            execute: async () => ({ content: [] }),
            toModelOutput: ({ output }: { output: any }) => ({ type: 'text' as const, value: `mcp:${JSON.stringify(output)}` }),
        });
        call[MCP_TOOL_META] = { server: 'srv', tool: 'search' };
        const read: any = tool({ description: 'Read a resource', inputSchema: z.object({ uri: z.string() }), execute: async () => '' });
        read[MCP_TOOL_META] = { resource: 'read' };
        return { ...echoTools(), srv__search: call, mcp_read_resource: read };
    };

    it('prepare tags MCP tools and sends mcpDirect only when the host allows direct calls', async () => {
        const visits: unknown[] = [];
        const h = makeHarness({
            tools: mcpTools(),
            mcpDirect: () => ({ timeoutMs: 300000, longTimeoutMs: 14400000, maxTimeoutMs: 1800000, overflow: true }),
            toolSafetyMode: name => (name === 'mcp_read_resource' ? 'exact' : 'compact'),
            visitRearview: v => visits.push(v),
        });
        const body = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect(body.mcpDirect).toEqual({ timeoutMs: 300000, longTimeoutMs: 14400000, maxTimeoutMs: 1800000, overflow: true });
        const byName = Object.fromEntries(body.tools.map((t: any) => [t.name, t]));
        expect(byName.Echo.mcp).toBeUndefined();
        expect(byName.srv__search.mcp).toEqual({ server: 'srv', tool: 'search', safetyMode: 'compact' });
        expect(byName.mcp_read_resource.mcp).toEqual({ resource: 'read', safetyMode: 'exact' });

        const off = makeHarness({ tools: mcpTools(), mcpDirect: () => null });
        const offBody = (await off.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect(offBody.mcpDirect).toBeUndefined();
        expect(offBody.tools.some((t: any) => t.mcp)).toBe(false);
    });

    it('tool runs toModelOutput in the turn context (an image gate reads the turn vision there)', async () => {
        let inContext = false;
        const h = makeHarness({
            tools: {
                Shot: tool({
                    description: 'Shot',
                    inputSchema: z.object({}),
                    execute: async () => ({ ok: true }),
                    toModelOutput: () => ({ type: 'text' as const, value: inContext ? 'in turn' : 'outside' }),
                }),
            },
            runInTurnContext: async (_t, _a, _p, fn) => {
                inContext = true;
                try {
                    return await fn();
                } finally {
                    inContext = false;
                }
            },
        });
        const turnId = ((await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any).turnId;
        const res = await h.bridge.tool({ turnId, toolCallId: 'c1', toolName: 'Shot', input: {} });
        expect(res).toEqual({ status: 200, body: { output: { ok: true }, modelOutput: { type: 'text', value: 'in turn' } } });
    });

    it('tool-result cleans in the turn context, runs toModelOutput and visits the rearview first', async () => {
        const order: string[] = [];
        const seen: unknown[] = [];
        let inContext = false;
        const h = makeHarness({
            tools: mcpTools(),
            mcpDirect: () => ({ timeoutMs: 1, longTimeoutMs: 1, maxTimeoutMs: 1, overflow: false }),
            toolSafetyMode: () => 'compact',
            runInTurnContext: async (_t, _a, _p, fn) => {
                inContext = true;
                try {
                    return await fn();
                } finally {
                    inContext = false;
                }
            },
            visitRearview: v => {
                expect(inContext).toBe(true);
                order.push(`visit:${JSON.stringify(v)}`);
            },
            cleanToolResult: (name, result, input) => {
                expect(inContext).toBe(true);
                order.push(`clean:${name}:${JSON.stringify(input)}`);
                if (result && typeof result === 'object') seen.push({ result, full: fullOutputOf(result, 'stdout') });
                return { cleaned: result };
            },
        });
        const turnId = ((await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any).turnId;
        const res = await h.bridge.toolResult({
            turnId,
            toolCallId: 'c1',
            toolName: 'srv__search',
            input: { q: 'x' },
            result: { content: [{ type: 'text', text: 'secret' }] },
            rearview: [{ tool: 'srv__search', mark: '✓' }],
        });
        expect(res).toEqual({
            status: 200,
            body: {
                output: { cleaned: { content: [{ type: 'text', text: 'secret' }] } },
                modelOutput: { type: 'text', value: 'mcp:{"cleaned":{"content":[{"type":"text","text":"secret"}]}}' },
            },
        });
        expect(order).toEqual(['visit:[{"tool":"srv__search","mark":"✓"}]', 'clean:srv__search:{"q":"x"}']);

        // What Go clipped the streams from rides beside the result, not in it.
        order.length = 0;
        seen.length = 0;
        await h.bridge.toolResult({
            turnId,
            toolCallId: 'c5',
            toolName: 'srv__search',
            input: {},
            result: { stdout: 'a … z' },
            full: { stdout: { text: 'a to z', elided: 2 } },
        });
        expect(seen).toEqual([{ result: { stdout: 'a … z' }, full: { shown: 'a … z', text: 'a to z', elided: 2 } }]);

        // A resource tool has no toModelOutput: the output alone.
        const read = await h.bridge.toolResult({ turnId, toolCallId: 'c2', toolName: 'mcp_read_resource', input: { uri: 'u' }, result: 'body' });
        expect(read).toEqual({ status: 200, body: { output: { cleaned: 'body' } } });
        expect((await h.bridge.toolResult({ turnId, toolCallId: 'c3', toolName: 'Nope', result: 1 })).body).toMatchObject({ errorKind: 'no-such-tool' });
        expect((await h.bridge.toolResult({ turnId: 'gone', toolCallId: 'c4', toolName: 'srv__search' })).status).toBe(404);
        expect((await h.bridge.toolResult({ turnId })).status).toBe(400);
    });

    it('tool and finish visit the queued rearview before anything else', async () => {
        const order: string[] = [];
        const h = makeHarness({
            tools: echoTools(async ({ text }: { text: string }) => {
                order.push('execute');
                return { echoed: text };
            }),
            visitRearview: v => order.push(`visit:${(v as any[]).map(x => x.mark).join('')}`),
            finalizeTurn: () => {
                order.push('finalize');
            },
        });
        const turnId = ((await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any).turnId;
        await h.bridge.tool({ turnId, toolCallId: 'c1', toolName: 'Echo', input: { text: 'a' }, rearview: [{ tool: 'srv__x', mark: '!' }] });
        await h.bridge.tool({ turnId, toolCallId: 'c2', toolName: 'Echo', input: { text: 'b' } });
        await h.bridge.finish({
            turnId,
            rearview: [{ tool: 'srv__x', mark: '✓' }],
            outcome: { messageStorageId: 't1--m1', uiMessageId: 'm1', toolTimingTracker: {}, allSteps: [] },
        });
        expect(order).toEqual(['visit:!', 'execute', 'execute', 'visit:✓', 'finalize']);
    });
});

describe('GoTurnBridge B10 (plugin tools)', () => {
    const PLUGIN_TOOL_META = Symbol.for('alma.pluginTool');
    const MCP_TOOL_META = Symbol.for('alma.mcpTool');

    it('goTurnToolBlocker accepts built-ins, run_script, MCP and plugin tools and names anything else', () => {
        const plugin: any = { execute: async () => '' };
        plugin[PLUGIN_TOOL_META] = { pluginId: 'p', toolId: 'p.t' };
        const mcp: any = { execute: async () => '' };
        mcp[MCP_TOOL_META] = { server: 's', tool: 't' };
        const builtIns = { Read: {}, Bash: {} };
        expect(goTurnToolBlocker(undefined, builtIns)).toBeNull();
        expect(goTurnToolBlocker({ Read: {}, run_script: {}, s__t: mcp, 'plugin--p--t': plugin }, builtIns)).toBeNull();
        expect(goTurnToolBlocker({ Read: {}, mystery: { execute: async () => '' } }, builtIns)).toBe('tool:mystery');
        expect(goTurnToolBlocker({ Read: {} }, new Set(['Read']))).toBeNull();
        expect(goTurnToolBlocker({ Bash: {} }, new Set(['Read']))).toBe('tool:Bash');
    });

    it("a plugin tool runs through /turn/tool with the turn's abort signal, never as an MCP direct call", async () => {
        const seen: any[] = [];
        const plugin: any = tool({
            description: 'A plugin tool',
            inputSchema: z.object({ text: z.string() }),
            execute: async (input: { text: string }, opts: any) => {
                seen.push({ input, toolCallId: opts.toolCallId, signal: opts.abortSignal });
                return `plugin:${input.text}`;
            },
        });
        plugin[PLUGIN_TOOL_META] = { pluginId: 'p', toolId: 'p.t' };
        const h = makeHarness({ tools: { 'plugin--p--t': plugin }, mcpDirect: () => ({ timeoutMs: 1, longTimeoutMs: 1, maxTimeoutMs: 1, overflow: true }) });
        const body = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect(body.kind).toBe('go');
        expect(body.tools[0]).toMatchObject({ name: 'plugin--p--t', description: 'A plugin tool' });
        expect(body.tools[0].mcp).toBeUndefined();
        const res = await h.bridge.tool({ turnId: body.turnId, toolCallId: 'c1', toolName: 'plugin--p--t', input: { text: 'x' }, validated: true });
        expect(res).toEqual({ status: 200, body: { output: 'plugin:x' } });
        expect(seen).toHaveLength(1);
        expect(seen[0].toolCallId).toBe('c1');
        expect(seen[0].signal).toBe(h.turn.abortController.signal);
    });
});

describe('wire helpers', () => {
    it('toWire flattens process-local values', () => {
        // A tool output goes as JSON: an undefined field is left out.
        expect(JSON.stringify(toWire({ a: undefined, b: [undefined, { c: undefined }], m: new Map([['k', undefined]]) }, undefined, true))).toBe('{"b":[null,{}],"m":{}}');
        expect(JSON.stringify(toWire({ a: undefined }))).toBe('{"a":null}');
        const cyc: any = { a: 1 };
        cyc.self = cyc;
        expect(toWire({ b: new Uint8Array([255]), u: new URL('https://x.test/a'), m: new Map([['k', 1]]), s: new Set([1]), f: () => 1, n: NaN, cyc })).toEqual({
            b: '/w==',
            u: 'https://x.test/a',
            m: { k: 1 },
            s: [1],
            n: null,
            cyc: { a: 1 },
        });
    });

    it('deserializeError keeps the fields the error paths classify by', () => {
        const err = deserializeError({ message: 'x', name: 'AI_APICallError', statusCode: 429, originalError: { message: 'inner' } }) as any;
        expect(err.name).toBe('AI_APICallError');
        expect(err.statusCode).toBe(429);
        expect(err.originalError.message).toBe('inner');
        expect(deserializeError('plain').message).toBe('plain');
    });

    it("a captured stream error chunk stays the plain object Node's onError keeps", () => {
        const chunk = { message: 'bad tail', type: 'invalid_request_error', code: 'x' };
        expect(capturedPlainValue({ message: JSON.stringify(chunk), name: 'Error', value: chunk })).toEqual(chunk);
        expect(capturedPlainValue({ message: 'boom', name: 'Error' })).toBeUndefined();
        expect(capturedPlainValue('boom')).toBeUndefined();
    });

    it("a Go RetryError's lastError is an Error, so its request body stays out of the token-limit check", () => {
        const body = { model: 'm', messages: [{ role: 'system', content: 'mind the context window' }] };
        const raw = {
            message: 'Failed after 3 attempts. Last error: Bad Request',
            name: 'AI_RetryError',
            lastError: { message: 'Bad Request', name: 'AI_APICallError', statusCode: 400, requestBodyValues: body },
        };
        const err = deserializeError(raw) as any;
        expect(err.lastError).toBeInstanceOf(Error);
        expect(err.lastError.name).toBe('AI_APICallError');
        expect(err.lastError.statusCode).toBe(400);
        expect(err.lastError.requestBodyValues).toEqual(body);
        expect(isTokenLimitError(err)).toBe(false);
        const prev = process.env.ALMA_NODE_TURN_ERROR_DETAIL;
        process.env.ALMA_NODE_TURN_ERROR_DETAIL = '1';
        try {
            const plain = deserializeError(raw) as any;
            expect(plain.lastError).not.toBeInstanceOf(Error);
            expect(plain.lastError.name).toBe('AI_APICallError');
            // As a plain object it is JSON.stringified, request body and all.
            expect(isTokenLimitError(plain)).toBe(true);
        } finally {
            if (prev === undefined) delete process.env.ALMA_NODE_TURN_ERROR_DETAIL;
            else process.env.ALMA_NODE_TURN_ERROR_DETAIL = prev;
        }
    });

    it("a Go turn's rate-limit headers give the error its resetAt", () => {
        const now = Date.now();
        const err = deserializeError({
            message: 'retries',
            name: 'AI_RetryError',
            lastError: { message: 'rate', name: 'AI_APICallError', statusCode: 429, responseHeaders: { 'retry-after': '60' } },
        });
        const at = Date.parse(toPublicGenerationError(err).resetAt ?? '');
        expect(at - now).toBeGreaterThanOrEqual(59_000);
        expect(at - now).toBeLessThan(70_000);
    });
});

describe('GoTurnBridge B10 (system proxy)', () => {
    it('answers resolve-proxy from the host, null when it has no answer', async () => {
        const asked: string[] = [];
        const h = makeHarness({
            resolveSystemProxy: async target => {
                asked.push(target);
                return target.startsWith('https://api.example.com') ? 'http://127.0.0.1:7890' : null;
            },
        });
        expect(await h.bridge.resolveProxy({ url: 'https://api.example.com/v1/responses' })).toEqual({ status: 200, body: { uri: 'http://127.0.0.1:7890' } });
        expect(await h.bridge.resolveProxy({ url: 'https://other.example.com/' })).toEqual({ status: 200, body: { uri: null } });
        expect(asked).toEqual(['https://api.example.com/v1/responses', 'https://other.example.com/']);
        expect((await h.bridge.resolveProxy({})).status).toBe(400);
        expect(await makeHarness().bridge.resolveProxy({ url: 'https://a.example/' })).toEqual({ status: 200, body: { uri: null } });
    });
});

describe('GoTurnBridge B24 (Go-served stop/steer)', () => {
    // closeToolContext / settleStoppedRows: stopGeneration's two phases.
    const stopHost = (log: string[], active: () => { controller: AbortController | null }) => ({
        closeToolContext: (threadId: string) => {
            log.push(`close:${threadId}`);
            const a = active();
            const c = a.controller;
            if (!c) return false;
            a.controller = null;
            c.abort();
            return true;
        },
        settleStoppedRows: (threadId: string) => {
            log.push(`settle:${threadId}`);
        },
    });

    it('tool-context/close holds the release until settle, then releases once', async () => {
        const log: string[] = [];
        let h!: ReturnType<typeof makeHarness>;
        h = makeHarness({ tools: echoTools(), ...stopHost(log, () => h.active) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect(h.bridge.toolContextOpen({ turnId: prep.turnId }).body).toEqual({ open: true });
        expect(h.bridge.toolContextClose({ turnId: prep.turnId }).status).toBe(400);

        const res = h.bridge.toolContextClose({ turnId: prep.turnId, reason: 'stop' });
        expect(res.body).toEqual({ stopped: true, threadId: 't1' });
        expect(log).toEqual(['close:t1']);
        await flush();
        await flush();
        // Aborted, but held: nothing released while Go broadcasts.
        expect(h.calls.releaseStoppedTurn).toHaveLength(0);
        expect(h.calls.settleTurnEnd).toHaveLength(0);
        expect(h.bridge.toolContextOpen({ turnId: prep.turnId }).body).toEqual({ open: false, aborted: true });
        // A second stop finds nothing live: Go hands it to Node.
        expect(h.bridge.toolContextClose({ turnId: prep.turnId, reason: 'stop' }).body).toEqual({ stopped: false });

        expect(h.bridge.toolContextClose({ turnId: prep.turnId, reason: 'stop', settle: true }).body).toEqual({ settled: true });
        expect(log).toEqual(['close:t1', 'settle:t1']);
        await flush();
        expect(h.calls.releaseStoppedTurn).toHaveLength(1);
        expect(h.calls.settleTurnEnd).toHaveLength(1);
        expect(h.bridge.toolContextClose({ turnId: prep.turnId, reason: 'stop', settle: true }).body).toEqual({ settled: false });
        await flush();
        expect(h.calls.releaseStoppedTurn).toHaveLength(1);
    });

    it('a stop for a turn that no longer owns its thread is handed back', async () => {
        const log: string[] = [];
        let h!: ReturnType<typeof makeHarness>;
        h = makeHarness({ tools: echoTools(), ...stopHost(log, () => h.active) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        h.active.controller = new AbortController(); // a newer turn took the thread
        expect(h.bridge.toolContextClose({ turnId: prep.turnId, reason: 'stop' }).body).toEqual({ stopped: false });
        expect(log).toEqual([]);
        expect(h.bridge.toolContextClose({ turnId: 'nope', reason: 'stop' }).body).toEqual({ stopped: false });
        expect(h.bridge.toolContextOpen({ turnId: 'nope' }).status).toBe(404);
    });

    it('lifecycle endgame F2: Go aborts by frame — only the generation it names, settle as a push', async () => {
        const log: string[] = [];
        let h!: ReturnType<typeof makeHarness>;
        h = makeHarness({ tools: echoTools(), ...stopHost(log, () => h.active) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const gid = generationId(h.active.controller);
        // Another generation's frame aborts nothing.
        expect(await h.bridge.genFrame({ action: 'abort', turnId: prep.turnId, gid: gid + 1, reason: 'stop' })).toEqual({ stopped: false });
        expect(log).toEqual([]);
        expect(await h.bridge.genFrame({ action: 'abort', turnId: prep.turnId, gid, reason: 'stop' })).toEqual({ stopped: true, threadId: 't1' });
        expect(log).toEqual(['close:t1']);
        await flush();
        expect(h.calls.releaseStoppedTurn).toHaveLength(0);
        expect(await h.bridge.genFrame({ action: 'settle', turnId: prep.turnId })).toBeNull();
        expect(log).toEqual(['close:t1', 'settle:t1']);
        await flush();
        expect(h.calls.releaseStoppedTurn).toHaveLength(1);
        expect(await h.bridge.genFrame({ action: 'abort', turnId: 'nope', gid, reason: 'stop' })).toEqual({ stopped: false });
        expect(await h.bridge.genFrame({ action: 'other', turnId: prep.turnId })).toBeNull();

        let h2!: ReturnType<typeof makeHarness>;
        h2 = makeHarness({ tools: echoTools(), ...stopHost([], () => h2.active), genFrames: true });
        expect(((await h2.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any).genFrames).toBe(true);
        let h3!: ReturnType<typeof makeHarness>;
        h3 = makeHarness({ tools: echoTools(), ...stopHost([], () => h3.active) });
        expect(((await h3.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any).genFrames).toBeUndefined();
    });

    it('an unsettled hold settles itself, and dispose settles held turns', async () => {
        vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
        const log: string[] = [];
        let h!: ReturnType<typeof makeHarness>;
        h = makeHarness({ tools: echoTools(), ...stopHost(log, () => h.active) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        h.bridge.toolContextClose({ turnId: prep.turnId, reason: 'stop' });
        vi.advanceTimersByTime(15_000);
        expect(log).toEqual(['close:t1', 'settle:t1']);
        vi.useRealTimers();
        await flush();
        expect(h.calls.releaseStoppedTurn).toHaveLength(1);

        const log2: string[] = [];
        let h2!: ReturnType<typeof makeHarness>;
        h2 = makeHarness({ tools: echoTools(), ...stopHost(log2, () => h2.active) });
        const p2 = (await h2.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        h2.bridge.toolContextClose({ turnId: p2.turnId, reason: 'stop' });
        h2.bridge.dispose('bridge disconnected');
        expect(log2).toEqual(['close:t1', 'settle:t1']);
        await flush();
        expect(h2.calls.releaseStoppedTurn).toHaveLength(1);
        expect(h2.bridge.size).toBe(0);
    });

    it('dispose stops live turns (the Go bridge went away)', async () => {
        const h = makeHarness({ tools: echoTools() });
        await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage });
        h.bridge.dispose('bridge disconnected');
        expect(h.calls.stopGeneration).toEqual(['t1']);
        expect(h.bridge.size).toBe(0);
    });

    it('steering add queues through the host only for a live turn', async () => {
        const adds: any[] = [];
        let queued = true;
        const h = makeHarness({
            tools: echoTools(),
            steerAdd: (t, type, um, meta) => {
                adds.push([t.threadId, type, um, meta]);
                return queued ? { queued: true } : { queued: false, reason: 'bg-resume' };
            },
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const add = { type: 'steer_generation', userMessage: { role: 'user', parts: [{ type: 'text', text: 'also' }] }, userMessageMetadata: { a: 1 } };
        expect((await h.bridge.steering({ turnId: prep.turnId, add })).body).toEqual({ queued: true });
        expect(adds[0]).toEqual(['t1', 'steer_generation', { role: 'user', parts: [{ type: 'text', text: 'also' }] }, { a: 1 }]);
        queued = false;
        expect((await h.bridge.steering({ turnId: prep.turnId, add: { ...add, type: 'generate_response' } })).body).toEqual({ queued: false, reason: 'bg-resume' });
        expect((await h.bridge.steering({ turnId: prep.turnId, add: { type: 'x' } })).status).toBe(400);
        expect((await h.bridge.steering({ turnId: 'nope', add })).body).toEqual({ queued: false, reason: 'not-live' });
        h.host.stopGeneration('t1');
        expect((await h.bridge.steering({ turnId: prep.turnId, add })).body).toEqual({ queued: false, reason: 'not-live' });
        expect(adds).toHaveLength(2);
    });
});

describe('GoTurnBridge B27 (supersede executed by Go)', () => {
    const supersedeHost = (log: string[], active: () => { controller: AbortController | null }) => ({
        closeToolContext: (threadId: string) => {
            log.push(`close:${threadId}`);
            const a = active();
            const c = a.controller;
            if (!c) return false;
            a.controller = null;
            c.abort();
            return true;
        },
        settleStoppedRows: (threadId: string) => {
            log.push(`settle:${threadId}`);
        },
        inflightMessageStorageId: (threadId: string) => `${threadId}--a1`,
    });

    it('closes and settles at once, and holds the release until the new turn registers', async () => {
        const log: string[] = [];
        let h!: ReturnType<typeof makeHarness>;
        h = makeHarness({ tools: echoTools(), ...supersedeHost(log, () => h.active) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect(h.bridge.liveTurnId('t1')).toBe(prep.turnId);
        expect(h.bridge.liveTurnId('t9')).toBeNull();
        expect(h.bridge.toolContextClose({ turnId: prep.turnId, reason: 'other' }).status).toBe(400);
        const res = h.bridge.toolContextClose({ turnId: prep.turnId, reason: 'supersede' });
        expect(res.body).toEqual({ stopped: true, threadId: 't1', inflight: 't1--a1' });
        // Both phases at once (stopGeneration's superseded path), no settle call needed.
        expect(log).toEqual(['close:t1', 'settle:t1']);
        expect(h.bridge.liveTurnId('t1')).toBeNull();
        await flush();
        await flush();
        // Held: settleTurnEnd's safety net must not run before the new turn holds the thread.
        expect(h.calls.releaseStoppedTurn).toHaveLength(0);
        expect(h.calls.settleTurnEnd).toHaveLength(0);
        // A stop settle for it only releases (its rows are settled).
        h.bridge.releaseSuperseded('t2', 'other thread');
        await flush();
        expect(h.calls.settleTurnEnd).toHaveLength(0);
        h.bridge.releaseSuperseded('t1', 'new turn registered');
        await flush();
        expect(h.calls.releaseStoppedTurn).toHaveLength(1);
        expect(h.calls.settleTurnEnd).toHaveLength(1);
        h.bridge.releaseSuperseded('t1', 'claim ended');
        await flush();
        expect(h.calls.settleTurnEnd).toHaveLength(1);
        expect(log).toEqual(['close:t1', 'settle:t1']);
    });

    it('a turn not live any more is handed back; an unreleased hold releases itself', async () => {
        const log: string[] = [];
        let h!: ReturnType<typeof makeHarness>;
        h = makeHarness({ tools: echoTools(), ...supersedeHost(log, () => h.active) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const other = h.active.controller;
        h.active.controller = new AbortController(); // a newer turn took the thread
        expect(h.bridge.toolContextClose({ turnId: prep.turnId, reason: 'supersede' }).body).toEqual({ stopped: false });
        expect(log).toEqual([]);
        h.active.controller = other;

        vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
        h.bridge.toolContextClose({ turnId: prep.turnId, reason: 'supersede' });
        vi.advanceTimersByTime(15_000);
        vi.useRealTimers();
        await flush();
        expect(h.calls.releaseStoppedTurn).toHaveLength(1);
        expect(h.calls.settleTurnEnd).toHaveLength(1);
        expect(log).toEqual(['close:t1', 'settle:t1']);
    });

    it('dispose releases a held superseded turn without settling it twice', async () => {
        const log: string[] = [];
        let h!: ReturnType<typeof makeHarness>;
        h = makeHarness({ tools: echoTools(), ...supersedeHost(log, () => h.active) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        h.bridge.toolContextClose({ turnId: prep.turnId, reason: 'supersede' });
        h.bridge.dispose('bridge disconnected');
        await flush();
        expect(log).toEqual(['close:t1', 'settle:t1']);
        expect(h.calls.releaseStoppedTurn).toHaveLength(1);
        expect(h.calls.stopGeneration).toEqual([]);
    });

    it('an async steerAdd is awaited', async () => {
        const h = makeHarness({
            tools: echoTools(),
            steerAdd: async () => {
                await flush();
                return { queued: true };
            },
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const add = { type: 'steer_generation', userMessage: { role: 'user', parts: [{ type: 'text', text: 'also' }] } };
        expect((await h.bridge.steering({ turnId: prep.turnId, add })).body).toEqual({ queued: true });
    });
});

describe('GoTurnBridge B26 (tool contexts opened by Go)', () => {
    const opener = (opened: string[]) => ({
        openToolContext: (t: TurnContext) => {
            opened.push(t.threadId);
        },
    });

    it('prepare leaves the contexts closed; tool-context/open opens them once', async () => {
        const opened: string[] = [];
        const h = makeHarness({ tools: echoTools(), ...opener(opened) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect(opened).toEqual([]);
        expect(h.bridge.toolContextOpen({ turnId: prep.turnId }).body).toEqual({ open: true });
        expect(h.bridge.toolContextOpen({ turnId: prep.turnId }).body).toEqual({ open: true });
        await h.bridge.tool({ turnId: prep.turnId, toolCallId: 'c1', toolName: 'Echo', input: { text: 'a' } });
        expect(opened).toEqual(['t1']);
    });

    it('the first tool opens them when tool-context/open never came', async () => {
        const opened: string[] = [];
        const h = makeHarness({ tools: echoTools(), ...opener(opened) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        await h.bridge.tool({ turnId: prep.turnId, toolCallId: 'c1', toolName: 'Echo', input: { text: 'a' } });
        await h.bridge.tool({ turnId: prep.turnId, toolCallId: 'c2', toolName: 'Echo', input: { text: 'b' } });
        expect(opened).toEqual(['t1']);
        expect(h.bridge.toolContextOpen({ turnId: prep.turnId }).body).toEqual({ open: true });
        expect(opened).toEqual(['t1']);
    });

    it('go-bridge(tool-context-lazy): begin tells Go the first tool opens them only when Node has the hook', async () => {
        const h = makeHarness({ tools: echoTools(), ...opener([]) });
        expect(((await h.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any).lazyContexts).toBe(true);
        const h2 = makeHarness({ tools: echoTools() });
        expect(((await h2.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any).lazyContexts).toBeUndefined();
    });

    it('never opens them for a stopped turn or one a newer turn replaced', async () => {
        const opened: string[] = [];
        const h = makeHarness({ tools: echoTools(), ...opener(opened) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        h.active.controller = new AbortController(); // a newer turn took the thread
        expect(h.bridge.toolContextOpen({ turnId: prep.turnId }).body).toEqual({ open: false, aborted: false });
        h.turn.abortController.abort();
        await flush();
        expect(h.bridge.toolContextOpen({ turnId: prep.turnId }).body).toEqual({ open: false, aborted: true });
        expect(opened).toEqual([]);
    });

    it("goClaimAgrees: Go's decision against what Node's handler did", () => {
        expect(goClaimAgrees('turn', 'turn')).toBe(true);
        expect(goClaimAgrees('turn', 'fold')).toBe(false);
        expect(goClaimAgrees('supersede', 'supersede')).toBe(true);
        expect(goClaimAgrees('supersede', 'turn')).toBe(false);
        for (const o of ['fold', 'fork', 'turn']) expect(goClaimAgrees('fold', o)).toBe(true);
        expect(goClaimAgrees('fold', 'supersede')).toBe(false);
        for (const d of ['turn', 'fold', 'supersede', 'bogus']) {
            expect(goClaimAgrees(d, 'error')).toBe(true);
            expect(goClaimAgrees(d, 'none')).toBe(true);
            expect(goClaimAgrees(d, 'duplicate')).toBe(true); // a repeated send (send-dedupe.ts)
        }
        expect(goClaimAgrees('bogus', 'turn')).toBe(false);
    });
});

describe('GoTurnBridge B102 (ACP turns in Go)', () => {
    const acpPrepared = (): PreparedTurnRequest => ({
        ...makePrepared(undefined),
        isAcpProvider: true,
        aiModel: undefined as any,
        acp: { config: { command: 'fake-agent', cwd: '/w' }, acpCommand: 'claude-code-acp', source: 'chat' },
    });

    it('a Go-driven attempt carries the agent config on the wire', async () => {
        const seen: TurnAttempt[] = [];
        const h = makeHarness({
            prepared: acpPrepared(),
            prepareTurnRequest: async (_t, attempt) => {
                seen.push(attempt);
                return acpPrepared();
            },
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'acp-1:default', userMessage })).body as any;
        expect(prep.kind).toBe('go');
        expect(seen[0].goDriven).toBe(true);
        expect(prep.acp).toEqual({ config: { command: 'fake-agent', cwd: '/w' }, acpCommand: 'claude-code-acp', source: 'chat' });
    });

    it('acp-continue moves the row to the next bubble', async () => {
        const writes: any[] = [];
        const h = makeHarness({
            prepared: acpPrepared(),
            acpContinue: (t, attempt) => {
                attempt.messageStorageId = `${t.threadId}--m2`;
                return { uiMessageId: 'm2', messageStorageId: attempt.messageStorageId, insertOptions: { parentId: 'u2', depth: 3 } };
            },
            writeRow: async (_t, attempt, req) => {
                writes.push({ id: attempt.messageStorageId, insertOptions: req.insertOptions });
                return {};
            },
        });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'acp-1:default', userMessage })).body as any;
        expect(h.bridge.acpContinue({ turnId: prep.turnId })).toEqual({ status: 200, body: { messageStorageId: 't1--m2', uiMessageId: 'm2' } });
        await h.bridge.row({ turnId: prep.turnId, op: 'first', message: { id: 'm2', role: 'assistant', parts: [] } });
        expect(writes).toEqual([{ id: 't1--m2', insertOptions: { parentId: 'u2', depth: 3 } }]);
        h.turn.abortController.abort();
        await flush();
        expect(h.bridge.acpContinue({ turnId: prep.turnId }).body).toEqual({ aborted: true });
        expect(h.bridge.acpContinue({ turnId: 'nope' }).status).toBe(404);
    });

    it('acp-hooks answers {result} from the host', async () => {
        const asked: any[] = [];
        const h = makeHarness({
            acpHook: async (op, body) => {
                asked.push([op, body]);
                return op === 'approval' ? { approved: true, action: 'allow_once' } : undefined;
            },
        });
        expect(await h.bridge.acpHooks({ op: 'approval', body: { threadId: 't1' } })).toEqual({
            status: 200,
            body: { result: { approved: true, action: 'allow_once' } },
        });
        expect(await h.bridge.acpHooks({ op: 'cancel-questions', body: { threadId: 't1' } })).toEqual({ status: 200, body: { result: null } });
        expect(asked).toEqual([
            ['approval', { threadId: 't1' }],
            ['cancel-questions', { threadId: 't1' }],
        ]);
        expect((await h.bridge.acpHooks({})).status).toBe(400);
        expect((await makeHarness().bridge.acpHooks({ op: 'approval' })).status).toBe(501);
    });
});

// go-bridge(turns) compact: Go rebuilds prepareStepCompaction's fixed overhead
// (estimateTokensFromText(systemPrompt) + estimateTokensFromText(JSON.stringify(
// the active subset))) from these per-tool lengths; this is that arithmetic.
describe('compactOverheadForWire', () => {
    const goTokens = (wire: any, active: string[] | undefined) => {
        let units = 2;
        let cjk = 0;
        let n = 0;
        for (const [name, len, c] of wire.tools) {
            if (len < 0 || (active && !active.includes(name))) continue;
            if (n > 0) units++;
            units += len;
            cjk += c;
            n++;
        }
        return wire.systemPromptTokens + Math.ceil(cjk / 2) + Math.ceil((units - cjk) / 4);
    };

    it('prices any active subset as Node does', () => {
        const selectedTools: Record<string, any> = {
            Read: tool({ description: '读取文件 read a file', inputSchema: z.object({ path: z.string() }) }),
            Bash: tool({ description: 'run "a" shell\ncommand', inputSchema: z.object({ command: z.string(), timeout: z.number().optional() }) }),
            Fn: undefined,
            'Odd\u2028名': { description: 'x' },
        };
        const prepared = { ...makePrepared(selectedTools), systemPrompt: 'You are 助手. '.repeat(40), fixedOverheadAtPrepare: 123 };
        const wire = compactOverheadForWire(prepared) as any;
        expect(wire.remembered).toBe(123);
        expect(wire.systemPromptTokens).toBe(estimateTokensFromText(prepared.systemPrompt));
        for (const active of [undefined, ['Read'], ['Bash', 'Fn'], ['Fn'], ['Odd\u2028名', 'Read', 'Missing']]) {
            const subset = active ? Object.fromEntries(Object.entries(selectedTools).filter(([name]) => active.includes(name))) : selectedTools;
            expect(goTokens(wire, active)).toBe(estimateTokensFromText(prepared.systemPrompt) + estimateTokensFromText(JSON.stringify(subset)));
        }
    });

    it('sends no tools without selectedTools, and nothing for an unstringifiable tool', () => {
        expect((compactOverheadForWire({ ...makePrepared(undefined), systemPrompt: 'abcd' }) as any).tools).toBeNull();
        const loop: any = { a: 1 };
        loop.self = loop;
        expect(compactOverheadForWire({ ...makePrepared({ Loop: loop }), systemPrompt: '' })).toBeNull();
    });
});

describe('goTurnProxyPortBlocks (#7)', () => {
    afterEach(() => {
        delete process.env.ALMA_NODE_PROXY_PORT;
    });

    it('keeps only a socks5 proxy with a non-integer port in Node', () => {
        const p = { enabled: true, host: '127.0.0.1', port: 8080.5 };
        expect(goTurnProxyPortBlocks({ ...p, type: 'http' })).toBe(false);
        expect(goTurnProxyPortBlocks({ ...p, type: 'https' })).toBe(false);
        expect(goTurnProxyPortBlocks({ ...p, type: 'system' })).toBe(false);
        expect(goTurnProxyPortBlocks({ ...p, type: 'socks5' })).toBe(true);
        expect(goTurnProxyPortBlocks({ ...p, type: 'socks5', port: 1080 })).toBe(false);
        expect(goTurnProxyPortBlocks({ ...p, type: 'socks5', enabled: false })).toBe(false);
        expect(goTurnProxyPortBlocks({ ...p, type: 'socks5', host: '' })).toBe(false);
    });

    it('ALMA_NODE_PROXY_PORT=1 keeps every non-integer port in Node', () => {
        process.env.ALMA_NODE_PROXY_PORT = '1';
        expect(goTurnProxyPortBlocks({ enabled: true, host: 'h', port: 8080.5, type: 'http' })).toBe(true);
        expect(goTurnProxyPortBlocks({ enabled: true, host: 'h', port: 8080, type: 'http' })).toBe(false);
    });

    it("Go's Invalid URL error reads like the one undici throws for http://host:8080.5", () => {
        let thrown: unknown;
        try {
            new URL('http://127.0.0.1:8080.5');
        } catch (e) {
            thrown = e;
        }
        expect(thrown).toBeInstanceOf(TypeError);
        const fromGo = deserializeError({ message: 'Invalid URL', name: 'TypeError', code: 'ERR_INVALID_URL' });
        expect(String(fromGo)).toBe(String(thrown));
        expect(toPublicGenerationError(fromGo)).toEqual(toPublicGenerationError(thrown));
    });
});

describe('deserializeOutcome', () => {
    it('carries usageRecordByGo only when Go writes the usage row', () => {
        const base = { messageStorageId: 't1--a', uiMessageId: 'a', totalUsage: { inputTokens: 1 } };
        expect(deserializeOutcome({ ...base, usageRecordByGo: true }, 0).usageRecordByGo).toBe(true);
        expect('usageRecordByGo' in deserializeOutcome(base, 0)).toBe(false);
        expect('usageRecordByGo' in deserializeOutcome({ ...base, usageRecordByGo: 'yes' }, 0)).toBe(false);
    });
    it('carries archiveByGo only when Go reports the turn to its archiver', () => {
        const base = { messageStorageId: 't1--a', uiMessageId: 'a' };
        expect(deserializeOutcome({ ...base, archiveByGo: true }, 0).archiveByGo).toBe(true);
        expect('archiveByGo' in deserializeOutcome(base, 0)).toBe(false);
        expect('archiveByGo' in deserializeOutcome({ ...base, archiveByGo: 1 }, 0)).toBe(false);
    });
    it('carries traceByGo and the turn-end reason Go read only when Go owns the trace op', () => {
        const base = { messageStorageId: 't1--a', uiMessageId: 'a' };
        const traced = deserializeOutcome({ ...base, traceByGo: true, turnEndReason: 'end_turn', turnEndReasonTraced: true }, 0);
        expect(traced.traceByGo).toBe(true);
        expect(traced.turnEndReason).toBe('end_turn');
        expect(traced.turnEndReasonTraced).toBe(true);
        const none = deserializeOutcome({ ...base, traceByGo: true }, 0);
        expect('turnEndReason' in none || 'turnEndReasonTraced' in none).toBe(false);
        const nodeMode = deserializeOutcome({ ...base, turnEndReason: 'stop', turnEndReasonTraced: true }, 0);
        expect('traceByGo' in nodeMode || 'turnEndReason' in nodeMode || 'turnEndReasonTraced' in nodeMode).toBe(false);
    });
});

describe('goTurnNoBaseURLBlocks (#7)', () => {
    afterEach(() => {
        delete process.env.ALMA_NODE_CUSTOM_NO_BASE_URL;
    });

    it('a custom provider without a baseURL stays in Node only with ALMA_NODE_CUSTOM_NO_BASE_URL=1', () => {
        expect(goTurnNoBaseURLBlocks({ type: 'custom', baseURL: null })).toBe(false);
        expect(goTurnNoBaseURLBlocks({ type: 'custom', baseURL: '' })).toBe(false);
        process.env.ALMA_NODE_CUSTOM_NO_BASE_URL = '1';
        expect(goTurnNoBaseURLBlocks({ type: 'custom', baseURL: null })).toBe(true);
        expect(goTurnNoBaseURLBlocks({ type: 'custom', baseURL: '' })).toBe(true);
        expect(goTurnNoBaseURLBlocks({ type: 'custom', baseURL: 'http://h/v1' })).toBe(false);
        expect(goTurnNoBaseURLBlocks({ type: 'openai', baseURL: null })).toBe(false);
    });

    it("openai-chat: createOpenAICompatible's new URL() throws the TypeError Go's turn returns, before any fetch", async () => {
        const { createOpenAICompatible } = await import('@ai-sdk/openai-compatible');
        for (const baseURL of [null, '']) {
            const fetch = vi.fn();
            const model = createOpenAICompatible({ name: 'ct', apiKey: 'k', baseURL: baseURL as any, fetch: fetch as any })('m');
            let thrown: unknown;
            try {
                await model.doStream({ prompt: [{ role: 'user', content: [{ type: 'text', text: 'hi' }] }] } as any);
            } catch (e) {
                thrown = e;
            }
            expect(fetch).not.toHaveBeenCalled();
            expect(thrown).toBeInstanceOf(TypeError);
            const fromGo = deserializeError({ message: 'Invalid URL', name: 'TypeError', code: 'ERR_INVALID_URL' });
            expect(String(fromGo)).toBe(String(thrown));
            expect(toPublicGenerationError(fromGo)).toEqual(toPublicGenerationError(thrown));
        }
    });

    it('anthropic and openai-responses fall back to the SDK default hosts, as Go does', async () => {
        const { createAnthropic } = await import('@ai-sdk/anthropic');
        const { createOpenAI } = await import('@ai-sdk/openai');
        const saved = { a: process.env.ANTHROPIC_BASE_URL, o: process.env.OPENAI_BASE_URL };
        delete process.env.ANTHROPIC_BASE_URL;
        delete process.env.OPENAI_BASE_URL;
        try {
            const urls: string[] = [];
            const fetch = (async (input: any) => {
                urls.push(String(input));
                throw new Error('stop');
            }) as any;
            const prompt = { prompt: [{ role: 'user', content: [{ type: 'text', text: 'hi' }] }] } as any;
            // server.ts getAIModel: createAnthropic({ baseURL: provider.baseURL || undefined }),
            // createOpenAI({ baseURL: provider.baseURL! }) with the row's null.
            await createAnthropic({ apiKey: 'k', baseURL: undefined, fetch })('m')
                .doStream(prompt)
                .catch(() => {});
            await createOpenAI({ apiKey: 'k', baseURL: null as any, fetch })
                .responses('m')
                .doStream(prompt)
                .catch(() => {});
            expect(urls).toEqual(['https://api.anthropic.com/v1/messages', 'https://api.openai.com/v1/responses']);
        } finally {
            if (saved.a !== undefined) process.env.ANTHROPIC_BASE_URL = saved.a;
            if (saved.o !== undefined) process.env.OPENAI_BASE_URL = saved.o;
        }
    });
});

describe('goTurnCustomHeadersBlocks (#7)', () => {
    afterEach(() => {
        delete process.env.ALMA_NODE_CUSTOM_HEADERS;
    });

    const ported = [
        '{"A":1.5,"b":true,"c":null,"d":{"x":1},"e":[1,null,"x",[2,3]]}',
        '[["x","y"],"z",null]',
        '"ab"',
        '"\\ud83d\\ude00"',
        '{"b c":"x","a":"\\u4e2d"}',
        '{"X Y":"1"}',
        '{"":"1"}',
        '{"a":"  x\\u0000y \\n"}',
        '{"a":"x\\ny"}',
        '{"a":" \\t x\\u00e9\\r\\n"}',
        '1',
        'null',
    ];
    const kept = [
        '{"\\u00e9":"1"}',
        '{"__proto__":"x"}',
        '{"a":{"toString":"x"}}',
        '{"a":[{"valueOf":1}]}',
        '{"a":"\\ud83d"}',
        '{"a":"x\\u0001y"}',
        '{"a":"x\\u007fy"}',
    ];

    it('ports every shape Go builds as the SDK does, and keeps the rest in Node', () => {
        for (const raw of ported) expect([raw, goTurnCustomHeadersBlocks(raw)]).toEqual([raw, false]);
        for (const raw of kept) expect([raw, goTurnCustomHeadersBlocks(raw)]).toEqual([raw, true]);
        expect(goTurnCustomHeadersBlocks(null)).toBe(false);
        expect(goTurnCustomHeadersBlocks('{')).toBe(false);
        expect(goTurnCustomHeadersBlocks('{"a":"1"}')).toBe(false);
    });

    it('ALMA_NODE_CUSTOM_HEADERS=1 keeps every non-plain shape in Node', () => {
        process.env.ALMA_NODE_CUSTOM_HEADERS = '1';
        for (const raw of ported.filter(r => r !== '1' && r !== 'null')) expect([raw, goTurnCustomHeadersBlocks(raw)]).toEqual([raw, true]);
        expect(goTurnCustomHeadersBlocks('{"a":"1"}')).toBe(false);
        expect(goTurnCustomHeadersBlocks('null')).toBe(false);
    });

    // The table server-go/internal/turns/headers7_test.go checks Go against:
    // what the SDK's getHeaders (withUserAgentSuffix) makes of each shape.
    it("the SDK's getHeaders gives the headers or the TypeError Go's table expects", async () => {
        const { createOpenAICompatible } = await import('@ai-sdk/openai-compatible');
        const cases: [string, Record<string, string> | string][] = [
            ['{"A":1.5,"b":true,"c":null,"d":{"x":1},"e":[1,null,"x",[2,3]],"f":1e21,"g":-0}', { a: '1.5', b: 'true', d: '[object Object]', e: '1,,x,2,3', f: '1e+21', g: '0' }],
            ['[["x","y"],"z",null]', { '0': 'x,y', '1': 'z' }],
            ['"ab"', { '0': 'a', '1': 'b' }],
            ['{"__proto__":"x","a":"1"}', { a: '1' }],
            ['{"a":" \\t x y\\r\\n","b":"\\u00e9\\u00ff","c":"\\u00a0"}', { a: 'x y', b: 'éÿ', c: ' ' }],
            ['{"b c":"x","a":"\\u4e2d"}', 'Cannot convert argument to a ByteString because the character at index 0 has a value of 20013 which is greater than 255.'],
            ['{"a":"xx\\ud83d\\ude00"}', 'Cannot convert argument to a ByteString because the character at index 2 has a value of 55357 which is greater than 255.'],
            ['"\\ud83d\\ude00"', 'Cannot convert argument to a ByteString because the character at index 0 has a value of 55357 which is greater than 255.'],
            ['{"ok":"1","X Y":"1"}', 'Headers.append: "x y" is an invalid header name.'],
            ['{"":"1"}', 'Headers.append: "" is an invalid header name.'],
            ['{"a":"  x\\u0000y \\n"}', 'Headers.append: "x\u0000y" is an invalid header value.'],
            ['{"a":"x\\ny"}', 'Headers.append: "x\ny" is an invalid header value.'],
        ];
        for (const [raw, want] of cases) {
            let sent: Record<string, string> | undefined;
            const fetch = (async (_url: any, init: any) => {
                sent = Object.fromEntries(new Headers(init.headers).entries());
                throw new Error('stop');
            }) as any;
            const model = createOpenAICompatible({ name: 'ct', apiKey: 'k', baseURL: 'http://h/v1', fetch, headers: JSON.parse(raw) })('m');
            let thrown: any;
            try {
                await model.doStream({ prompt: [{ role: 'user', content: [{ type: 'text', text: 'hi' }] }] } as any);
            } catch (e) {
                thrown = e;
            }
            if (typeof want === 'string') {
                expect(sent).toBeUndefined();
                expect([raw, thrown?.name, thrown?.message, thrown?.code]).toEqual([raw, 'TypeError', want, undefined]);
                const fromGo = deserializeError({ message: want, name: 'TypeError' });
                expect(toPublicGenerationError(fromGo)).toEqual(toPublicGenerationError(thrown));
            } else {
                const { authorization: _a, 'content-type': _c, 'user-agent': _u, ...custom } = sent ?? {};
                expect([raw, custom]).toEqual([raw, want]);
            }
        }
    });
});

describe('GoTurnBridge: lifecycle slice D2 (Go writes the end state)', () => {
    const outcome = { messageStorageId: 't1--m1', uiMessageId: 'm1', allSteps: [], endStateByGo: true };
    function endHarness(over: Partial<GoTurnHost> = {}) {
        const written: string[] = [];
        const h = makeHarness({
            tools: echoTools(),
            // finalizeTurn found the turn still owning its thread.
            finalizeTurn: (...args) => {
                h.calls.finalizeTurn.push(args);
                const o = args[3] as StreamTurnOutcome;
                if (o.endStateByGo) o.endStateByGo.deferred = true;
            },
            writeEndState: threadId => written.push(threadId),
            ...over,
        });
        return { h, written };
    }

    it("holds the thread's stops and new turns until Go's end state, then settles", async () => {
        const { h, written } = endHarness();
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const fin = (await h.bridge.finish({ turnId: prep.turnId, outcome })).body as any;
        expect(fin).toEqual({ ok: true, endState: expect.any(String) });
        expect((h.calls.finalizeTurn[0][3] as StreamTurnOutcome).endStateByGo).toEqual({ deferred: true });
        expect(h.calls.settleTurnEnd).toHaveLength(0);
        const tail = h.bridge.stopGate('t1');
        expect(tail).toBeInstanceOf(Promise);
        let done = false;
        void tail!.then(() => (done = true));
        await flush();
        await new Promise(r => setImmediate(r));
        expect(done).toBe(false);
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        expect((await h.bridge.endState({ id: fin.endState, written: true })).body).toEqual({ ok: true });
        log.mockRestore();
        expect(written).toEqual([]);
        expect(h.calls.settleTurnEnd).toHaveLength(1);
        await new Promise(r => setImmediate(r));
        await flush();
        expect(done).toBe(true);
        expect(h.bridge.stopGate('t1')).toBeUndefined();
        expect((await h.bridge.endState({ id: fin.endState, written: true })).status).toBe(404);
    });

    it('lifecycle endgame F3: finalize leaves the generation to Go; Node deletes it at the end state only when Go\'s frame did not come', async () => {
        const ended: string[] = [];
        let left = true;
        const host = (over: Partial<GoTurnHost> = {}) =>
            endHarness({
                finalizeTurn: (...args) => {
                    const o = args[3] as StreamTurnOutcome;
                    if (o.endStateByGo) {
                        o.endStateByGo.deferred = true;
                        if (o.endStateByGo.genDelete) o.endStateByGo.genLeft = true;
                    }
                },
                genDelete: true,
                endGeneration: turn => {
                    ended.push(turn.threadId);
                    return left;
                },
                ...over,
            });
        const { h } = host();
        expect(((await h.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any).genDelete).toBe(true);
        let prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        let fin = (await h.bridge.finish({ turnId: prep.turnId, outcome, genDeleteByGo: true })).body as any;
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        // Go's frame came first: nothing left to delete.
        left = false;
        await h.bridge.endState({ id: fin.endState, written: true });
        expect(ended).toEqual(['t1']);
        expect(warn).not.toHaveBeenCalled();
        // It did not: Node deletes it.
        left = true;
        prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        fin = (await h.bridge.finish({ turnId: prep.turnId, outcome, genDeleteByGo: true })).body as any;
        await h.bridge.endState({ id: fin.endState, written: true });
        expect(ended).toEqual(['t1', 't1']);
        expect(warn.mock.calls.some(c => String(c[0]).includes("Go's delete frame did not come"))).toBe(true);
        // Without Go's say-so, finalize deletes (nothing is left).
        prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        fin = (await h.bridge.finish({ turnId: prep.turnId, outcome })).body as any;
        await h.bridge.endState({ id: fin.endState, written: true });
        expect(ended).toEqual(['t1', 't1']);
        warn.mockRestore();
        log.mockRestore();
        // A host without the hook does not offer it.
        const { h: h2 } = host({ endGeneration: undefined });
        expect(((await h2.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any).genDelete).toBeUndefined();
    });

    it('lifecycle endgame F4: the finish and end state pushed on the socket answer as their routes do', async () => {
        const { h } = endHarness({ finishPush: true });
        expect(((await h.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any).finishPush).toBe(true);
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const fin = await h.bridge.pushedCall('finish', { turnId: prep.turnId, outcome });
        expect(fin).toEqual({ status: 200, body: { ok: true, endState: expect.any(String) } });
        expect((await h.bridge.pushedCall('end-state', { id: (fin.body as any).endState, written: true })).body).toEqual({ ok: true });
        expect(h.calls.settleTurnEnd).toHaveLength(1);
        expect(log.mock.calls.filter(c => /finish pushed by Go|end state pushed by Go/.test(String(c[0])))).toHaveLength(2);
        log.mockRestore();
        expect((await h.bridge.pushedCall('end-state', { id: (fin.body as any).endState, written: true })).status).toBe(404);
        expect((await h.bridge.pushedCall('other', {})).status).toBe(400);
        const { h: h2 } = endHarness();
        expect(((await h2.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any).finishPush).toBeUndefined();
    });

    it('lifecycle endgame F5: a row op pushed on the socket answers as /turn/row does', async () => {
        const writes: any[] = [];
        const writeRow = async (_t: any, _a: any, req: any) => (writes.push(req.op), { parts: [] });
        const h = makeHarness({ rowPush: true, writeRow });
        expect(((await h.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any).rowPush).toBe(true);
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const message = { id: prep.uiMessageId, role: 'assistant', parts: [] };
        const pushed = await h.bridge.pushedCall('row', { turnId: prep.turnId, op: 'first', message });
        const viaHttp = await h.bridge.row({ turnId: prep.turnId, op: 'stream', message });
        expect(pushed.status).toBe(200);
        expect(pushed.status).toBe(viaHttp.status);
        expect(writes).toEqual(['first', 'stream']);
        expect(log.mock.calls.filter(c => /row first pushed by Go/.test(String(c[0])))).toHaveLength(1);
        expect((await h.bridge.pushedCall('row', { turnId: 'nope', op: 'first', message })).status).toBe(404);
        log.mockRestore();
        // No rowPush on the host, or no writeRow: begin says nothing.
        expect(((await makeHarness({ writeRow }).bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any).rowPush).toBeUndefined();
        expect(((await makeHarness({ rowPush: true }).bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any).rowPush).toBeUndefined();
    });

    it('lifecycle D5: settleTurnEnd as Go decided it — Node agrees and answers the follow-up, or settles it itself', async () => {
        const seen: unknown[] = [];
        let verdict: { followUpModel?: string } | null = { followUpModel: 'p1:gpt-x' };
        const { h } = endHarness({
            settleTurnEndByGo: async (_turn, go) => {
                seen.push(go);
                return verdict;
            },
        });
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        const settle = { aborted: false, takenOver: false, steers: ['s1'], followUp: true };
        const p1 = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const f1 = (await h.bridge.finish({ turnId: p1.turnId, outcome })).body as any;
        expect((await h.bridge.endState({ id: f1.endState, written: true, settle })).body).toEqual({ ok: true, settled: 'go', followUpModel: 'p1:gpt-x' });
        expect(seen).toEqual([{ ...settle, safetyNet: false }]);
        expect(h.calls.settleTurnEnd).toHaveLength(0);
        // Node's reads differ: Node settles the turn, with Go's queue for the compare.
        verdict = null;
        const p2 = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const f2 = (await h.bridge.finish({ turnId: p2.turnId, outcome })).body as any;
        expect((await h.bridge.endState({ id: f2.endState, written: true, settle })).body).toEqual({ ok: true, settled: 'node', reason: 'reads differ' });
        expect(h.calls.settleTurnEnd).toHaveLength(1);
        // No settle (D5 off), or an end state Go did not write: Node's settleTurnEnd.
        const p3 = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const f3 = (await h.bridge.finish({ turnId: p3.turnId, outcome })).body as any;
        expect((await h.bridge.endState({ id: f3.endState, written: true })).body).toEqual({ ok: true });
        const p4 = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const f4 = (await h.bridge.finish({ turnId: p4.turnId, outcome })).body as any;
        expect((await h.bridge.endState({ id: f4.endState, written: false, settle })).body).toEqual({ ok: true });
        expect(h.calls.settleTurnEnd).toHaveLength(3);
        expect(seen).toHaveLength(2);
        log.mockRestore();
    });

    it('Node writes what Go could not; a call that never comes is written after the hold', async () => {
        const a = endHarness();
        const p1 = (await a.h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const f1 = (await a.h.bridge.finish({ turnId: p1.turnId, outcome })).body as any;
        await a.h.bridge.endState({ id: f1.endState, written: false });
        expect(a.written).toEqual(['t1']);
        expect(a.h.calls.settleTurnEnd).toHaveLength(1);

        vi.useFakeTimers();
        try {
            const b = endHarness();
            const p2 = (await b.h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
            await b.h.bridge.finish({ turnId: p2.turnId, outcome });
            const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
            vi.advanceTimersByTime(10_001);
            warn.mockRestore();
            expect(b.written).toEqual(['t1']);
            expect(b.h.calls.settleTurnEnd).toHaveLength(1);
        } finally {
            vi.useRealTimers();
        }
    });

    it('a turn another generation took over, or a host without writeEndState, settles at once', async () => {
        const a0: any[] = [];
        const a = endHarness({ finalizeTurn: (...args) => void a0.push(args) });
        const p1 = (await a.h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect((await a.h.bridge.finish({ turnId: p1.turnId, outcome })).body).toEqual({ ok: true });
        expect(a.h.calls.settleTurnEnd).toHaveLength(1);

        const b = endHarness({ writeEndState: undefined });
        const p2 = (await b.h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect((await b.h.bridge.finish({ turnId: p2.turnId, outcome })).body).toEqual({ ok: true });
        expect((b.h.calls.finalizeTurn[0][3] as StreamTurnOutcome).endStateByGo).toBeUndefined();
        expect(b.h.calls.settleTurnEnd).toHaveLength(1);
    });

    it('dispose writes a pending end state in Node', async () => {
        const { h, written } = endHarness();
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        await h.bridge.finish({ turnId: prep.turnId, outcome });
        h.bridge.dispose();
        expect(written).toEqual(['t1']);
        expect(h.calls.settleTurnEnd).toHaveLength(1);
    });
});

describe('GoTurnBridge: lifecycle slice D3 (Go broadcasts the completion)', () => {
    const outcome = { messageStorageId: 't1--m1', uiMessageId: 'm1', allSteps: [], endStateByGo: true, completedByGo: true };
    const completed = { threadId: 't1', assistantMessageId: 't1--m1', turnEndReason: 'stop' };
    const usage = { update: { threadId: 't1', usagePercent: 7.8, totalTokens: 10000, contextWindow: 128000 } };
    function d3Harness(opts: { deferred?: boolean; contextUsage?: Promise<any>; throws?: boolean } = {}) {
        const sent: string[] = [];
        const h = makeHarness({
            tools: echoTools(),
            // finalizeTurn as server.ts runs it for a Go turn with completedByGo.
            finalizeTurn: (...args) => {
                h.calls.finalizeTurn.push(args);
                const o = args[3] as StreamTurnOutcome;
                const c = o.completedByGo;
                if (!c) return;
                if (c.usageOnly) sent.push('completed');
                else {
                    c.emitCompleted = () => c.completed && sent.push('completed');
                    c.completed = completed;
                }
                if (opts.throws) throw new Error('Generation completed without a persisted assistant message');
                c.emitContextUsage = cu => sent.push(cu.overflow ? 'usage+overflow' : 'usage');
                c.contextUsage = opts.contextUsage ?? Promise.resolve(usage);
                if (opts.deferred !== false && o.endStateByGo) o.endStateByGo.deferred = true;
            },
            writeEndState: () => sent.push('end'),
        });
        return { h, sent };
    }
    const quiet = () => {
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        const err = vi.spyOn(console, 'error').mockImplementation(() => {});
        return () => (log.mockRestore(), err.mockRestore());
    };

    it('answers the completion and the context usage; Go sent them, Node sends nothing', async () => {
        const { h, sent } = d3Harness();
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const fin = (await h.bridge.finish({ turnId: prep.turnId, outcome })).body as any;
        expect(fin).toEqual({ ok: true, endState: expect.any(String), completed, contextUsage: usage });
        expect(sent).toEqual([]);
        const restore = quiet();
        await h.bridge.endState({ id: fin.endState, written: true, completed: true, contextUsage: true });
        restore();
        expect(sent).toEqual([]);
        expect(h.calls.settleTurnEnd).toHaveLength(1);
    });

    it('Node sends what Go did not, in order: completion, end state, usage', async () => {
        const { h, sent } = d3Harness();
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const fin = (await h.bridge.finish({ turnId: prep.turnId, outcome })).body as any;
        await h.bridge.endState({ id: fin.endState, written: false });
        expect(sent).toEqual(['completed', 'end', 'usage']);
    });

    it('a usage that is late is Node\'s, after the end state', async () => {
        let resolve!: (v: any) => void;
        const { h, sent } = d3Harness({ contextUsage: new Promise(r => (resolve = r)) });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        vi.useFakeTimers();
        let fin: any;
        try {
            const p = h.bridge.finish({ turnId: prep.turnId, outcome });
            await vi.advanceTimersByTimeAsync(1_001);
            fin = (await p).body;
        } finally {
            vi.useRealTimers();
        }
        expect(fin).toEqual({ ok: true, endState: expect.any(String), completed });
        const restore = quiet();
        await h.bridge.endState({ id: fin.endState, written: true, completed: true });
        restore();
        expect(sent).toEqual([]);
        resolve({ ...usage, overflow: { threadId: 't1' } });
        await flush();
        expect(sent).toEqual(['usage+overflow']);
    });

    it('a turn taken over, or a finalize that threw, broadcasts in Node at once', async () => {
        const a = d3Harness({ deferred: false });
        const p1 = (await a.h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect((await a.h.bridge.finish({ turnId: p1.turnId, outcome })).body).toEqual({ ok: true });
        await flush();
        expect(a.sent).toEqual(['completed', 'usage']);

        const b = d3Harness({ throws: true });
        const p2 = (await b.h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const restore = quiet();
        await b.h.bridge.finish({ turnId: p2.turnId, outcome });
        restore();
        expect(b.sent[0]).toBe('completed');
    });

    it('without the end state the completion stays in finalizeTurn', async () => {
        const { h } = d3Harness();
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect((await h.bridge.finish({ turnId: prep.turnId, outcome: { ...outcome, endStateByGo: false } })).body).toEqual({ ok: true });
        expect((h.calls.finalizeTurn[0][3] as StreamTurnOutcome).completedByGo).toBeUndefined();
    });

    it('with the end state alone (D3 off) the completion is Node\'s, and the usage waits for the end state', async () => {
        const { h, sent } = d3Harness();
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const fin = (await h.bridge.finish({ turnId: prep.turnId, outcome: { ...outcome, completedByGo: false } })).body as any;
        expect(fin).toEqual({ ok: true, endState: expect.any(String) });
        await flush();
        expect(sent).toEqual(['completed']);
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        await h.bridge.endState({ id: fin.endState, written: true });
        log.mockRestore();
        await flush();
        expect(sent).toEqual(['completed', 'usage']);
    });

    it('dispose sends a pending completion and usage in Node', async () => {
        const { h, sent } = d3Harness();
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        await h.bridge.finish({ turnId: prep.turnId, outcome });
        h.bridge.dispose();
        expect(sent).toEqual(['completed', 'end', 'usage']);
    });
});

describe('GoTurnBridge: lifecycle slice D4 (Go ends a failed turn)', () => {
    const error = { message: 'bad request', statusCode: 400 };
    const payload = { threadId: 't1', error: 'bad request' };
    function d4Harness(opts: { abort?: boolean; keep?: boolean } = {}) {
        const sent: string[] = [];
        const h = makeHarness({
            tools: echoTools(),
            // finalizeTurnError as server.ts runs it for a Go turn's terminal error.
            finalizeTurnError: (...args) => {
                h.calls.finalizeTurnError.push(args);
                const e = args[3] as TurnErrorEndByGo | undefined;
                if (!e || opts.keep) {
                    sent.push('end', 'error');
                    return;
                }
                e.deferred = true;
                if (opts.abort) return;
                e.generationError = payload;
                e.emitGenerationError = () => sent.push('error');
            },
            writeEndState: () => sent.push('end'),
        });
        return { h, sent };
    }

    it('answers the end state and generation_error; Go sent them', async () => {
        const { h, sent } = d4Harness();
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const fin = (await h.bridge.finish({ turnId: prep.turnId, error, errorEndByGo: true })).body as any;
        expect(fin).toEqual({ ok: true, endState: expect.any(String), generationError: payload });
        expect(h.calls.settleTurnEnd).toHaveLength(0);
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        await h.bridge.endState({ id: fin.endState, written: true, errorSent: true });
        log.mockRestore();
        expect(sent).toEqual([]);
        expect(h.calls.settleTurnEnd).toHaveLength(1);
    });

    it('Node sends what Go did not, end state first; an abort has no error', async () => {
        const a = d4Harness();
        const p1 = (await a.h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const f1 = (await a.h.bridge.finish({ turnId: p1.turnId, error, errorEndByGo: true })).body as any;
        await a.h.bridge.endState({ id: f1.endState, written: false });
        expect(a.sent).toEqual(['end', 'error']);

        const b = d4Harness({ abort: true });
        const p2 = (await b.h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        const f2 = (await b.h.bridge.finish({ turnId: p2.turnId, error, errorEndByGo: true })).body as any;
        expect(f2).toEqual({ ok: true, endState: expect.any(String) });
        b.h.bridge.dispose();
        expect(b.sent).toEqual(['end']);
    });

    it('without errorEndByGo, or a turn Node keeps, settles at once', async () => {
        const a = d4Harness();
        const p1 = (await a.h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect((await a.h.bridge.finish({ turnId: p1.turnId, error })).body).toEqual({ ok: true });
        expect(a.h.calls.finalizeTurnError[0][3]).toBeUndefined();
        expect(a.h.calls.settleTurnEnd).toHaveLength(1);

        const b = d4Harness({ keep: true });
        const p2 = (await b.h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        expect((await b.h.bridge.finish({ turnId: p2.turnId, error, errorEndByGo: true })).body).toEqual({ ok: true });
        expect(b.h.calls.settleTurnEnd).toHaveLength(1);
    });
});

describe('GoTurnBridge: lifecycle slice D1 (Go runs the retry shell)', () => {
    function retryHarness(opts: {
        thrown: Error;
        holds?: () => boolean;
        afterBackoff?: () => boolean;
        added?: number;
        progressed?: boolean;
        hadFinishedToolStep?: boolean;
    }) {
        const steps: any[] = [];
        const retry: GoRetryHost = {
            classify: e => {
                const msg = (e as Error).message;
                if (msg === 'LLM_EMPTY_STREAM') return { kind: 'empty' };
                if (msg.startsWith('503')) return { kind: 'retryable', retryAfterMs: 0, errorType: `retryable error (${msg})`, isTimeout: false };
                return null;
            },
            holds: t => {
                steps.push(['holds', t.threadId]);
                return opts.holds ? opts.holds() : true;
            },
            finalizeOpenOps: (_t, e) => steps.push(['finalizeOpenOps', (e as Error).message]),
            giveUp: (_t, e, kind, streak) => steps.push(['giveUp', (e as Error).message, kind, streak]),
            resetController: async (_t, gid) => {
                steps.push(gid === undefined ? ['reset'] : ['reset', gid]);
                return true;
            },
            discardPartialOnRetry: (_t, attempt, e) => {
                steps.push(['discardPartial', attempt.messageStorageId ?? null, (e as Error).message]);
                return true;
            },
            holdsAfterBackoff: () => (opts.afterBackoff ? opts.afterBackoff() : true),
        };
        const h = makeHarness({
            tools: echoTools(),
            finalizeTurnError: (_turn, attempt) => {
                if (opts.hadFinishedToolStep !== undefined) attempt.hadFinishedToolStep = opts.hadFinishedToolStep;
                throw opts.thrown;
            },
            retry,
        });
        (h.turn as { refreshMessagesForRetry: TurnContext['refreshMessagesForRetry'] }).refreshMessagesForRetry = () => ({
            added: opts.added ?? 0,
            rebased: false,
            progressed: opts.progressed ?? false,
        });
        const runs: any[] = [];
        const begin = async () =>
            (await h.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined, { runTurn: (body, acked) => runs.push([body, acked]) })).body as any;
        return { h, steps, runs, begin };
    }

    it('hands an empty stream to Go, then starts the next attempt as a new Go turn with the counts', async () => {
        const { h, steps, runs, begin } = retryHarness({ thrown: new Error('LLM_EMPTY_STREAM') });
        const a = await begin();
        expect(a.kind).toBe('go');
        const fin = (await h.bridge.finish({ turnId: a.turnId, error: { message: 'LLM_EMPTY_STREAM' }, retryByGo: true, retryState: { empty: 0, attempt: 0, failures: 0 } }))
            .body as any;
        expect(fin).toMatchObject({ ok: true, retry: 'empty', retryId: expect.any(String) });
        expect(h.calls.adoptTurn).toHaveLength(0);
        expect(h.calls.settleTurnEnd).toHaveLength(0);
        expect(steps).toEqual([
            ['holds', 't1'],
            ['finalizeOpenOps', 'LLM_EMPTY_STREAM'],
        ]);
        const next = (await h.bridge.retry({ retryId: fin.retryId, op: 'attempt', retryState: { empty: 1, attempt: 0, failures: 0 } })).body as any;
        expect(next.ok).toBe(true);
        expect(next.turnId).toEqual(expect.any(String));
        expect(next.turnId).not.toBe(a.turnId);
        expect(runs).toHaveLength(1);
        expect(runs[0][1]).toBe(true);
        expect(runs[0][0]).toMatchObject({ kind: 'go', turnId: next.turnId, retry: { empty: 1, attempt: 0, failures: 0 } });
        expect(runs[0][0].retry.progressed).toBeUndefined();
        // The retry is spent: a second call finds nothing.
        expect((await h.bridge.retry({ retryId: fin.retryId, op: 'attempt' })).status).toBe(404);
    });

    it('a retryable error: reset, then the attempt resumes (progressed) — or gives up', async () => {
        const { h, steps, runs, begin } = retryHarness({ thrown: new Error('503 overloaded'), added: 2, progressed: true });
        const a = await begin();
        const fin = (await h.bridge.finish({ turnId: a.turnId, error: { message: '503 overloaded' }, retryByGo: true })).body as any;
        expect(fin).toMatchObject({ ok: true, retry: 'retryable', retryAfterMs: 0, errorType: 'retryable error (503 overloaded)' });
        expect((await h.bridge.retry({ retryId: fin.retryId, op: 'attempt' })).status).toBe(400); // attempt before reset
        expect((await h.bridge.retry({ retryId: fin.retryId, op: 'reset' })).body).toEqual({ ok: true });
        expect((await h.bridge.retry({ retryId: fin.retryId, op: 'reset' })).status).toBe(400);
        const st = { empty: 0, attempt: 1, failures: 1 };
        await h.bridge.retry({ retryId: fin.retryId, op: 'attempt', retryState: st });
        expect(runs[0][0].retry).toEqual({ ...st, progressed: true });
        expect(steps.filter(s => s[0] === 'reset')).toHaveLength(1);

        // The next attempt fails too; Go's budget is spent: the give-up.
        const fin2 = (await h.bridge.finish({ turnId: runs[0][0].turnId, error: { message: '503 overloaded' }, retryByGo: true })).body as any;
        expect(fin2.retry).toBe('retryable');
        expect((await h.bridge.retry({ retryId: fin2.retryId, op: 'giveup', retryState: { empty: 0, attempt: 6, failures: 6 } })).body).toEqual({ ok: true });
        expect(steps.at(-1)).toEqual(['giveUp', '503 overloaded', 'retryable', 6]);
        expect(h.calls.settleTurnEnd).toHaveLength(1);
    });

    it('a retryable error whose attempt only saved a half-written reply is no progress (Discord: Jerry)', async () => {
        const { h, steps, runs, begin } = retryHarness({ thrown: new Error('503 overloaded'), added: 1, progressed: false });
        const a = await begin();
        const fin = (await h.bridge.finish({ turnId: a.turnId, error: { message: '503 overloaded' }, retryByGo: true })).body as any;
        await h.bridge.retry({ retryId: fin.retryId, op: 'reset' });
        expect(steps.filter(s => s[0] === 'discardPartial')).toHaveLength(1);
        const st = { empty: 0, attempt: 3, failures: 3 };
        await h.bridge.retry({ retryId: fin.retryId, op: 'attempt', retryState: st });
        expect(runs[0][0].retry).toEqual(st);
    });

    it('discards partial row only on retry reset (never on giveup or stop) and does not count stuck-fixed single row as progress', async () => {
        // On giveup: discardPartialOnRetry must NOT be called.
        const giveUp = retryHarness({ thrown: new Error('503 overloaded') });
        const g1 = await giveUp.begin();
        const gFin = (await giveUp.h.bridge.finish({ turnId: g1.turnId, error: { message: '503 overloaded' }, retryByGo: true })).body as any;
        await giveUp.h.bridge.retry({ retryId: gFin.retryId, op: 'giveup', retryState: { empty: 0, attempt: 6, failures: 6 } });
        expect(giveUp.steps.filter(s => s[0] === 'discardPartial')).toHaveLength(0);

        // When finalizeTurnError records hadFinishedToolStep=false (e.g. a stuck tool rewritten
        // to output-error by cleanup), refreshMessagesForRetry's progressed=true on that single
        // row must NOT reset the consecutive retry streak.
        const stuck = retryHarness({ thrown: new Error('503 overloaded'), added: 1, progressed: true, hadFinishedToolStep: false });
        const s1 = await stuck.begin();
        const sFin = (await stuck.h.bridge.finish({ turnId: s1.turnId, error: { message: '503 overloaded' }, retryByGo: true })).body as any;
        await stuck.h.bridge.retry({ retryId: sFin.retryId, op: 'reset' });
        const st = { empty: 0, attempt: 2, failures: 2 };
        await stuck.h.bridge.retry({ retryId: sFin.retryId, op: 'attempt', retryState: st });
        expect(stuck.runs[0][0].retry).toEqual(st);
    });

    it('lifecycle endgame F1: a reset hands the new controller the generation Go reserved (a non-Go id is dropped)', async () => {
        const goGid = 2 ** 40 + 7;
        for (const [gid, want] of [
            [goGid, ['reset', goGid]],
            [5, ['reset']],
            ['x', ['reset']],
        ] as const) {
            const { h, steps, begin } = retryHarness({ thrown: new Error('503 overloaded') });
            const a = await begin();
            const fin = (await h.bridge.finish({ turnId: a.turnId, error: { message: '503 overloaded' }, retryByGo: true })).body as any;
            expect((await h.bridge.retry({ retryId: fin.retryId, op: 'reset', gid })).body).toEqual({ ok: true });
            expect(steps.filter(s => s[0] === 'reset')).toEqual([want]);
        }
    });

    it('lifecycle endgame F8: a retry step pushed on the socket answers as /turn/retry does', async () => {
        const { h, steps, runs, begin } = retryHarness({ thrown: new Error('503 overloaded') });
        const a = await begin();
        expect(a.retryPush).toBeUndefined(); // the harness host has no retryPush
        const fin = (await h.bridge.finish({ turnId: a.turnId, error: { message: '503 overloaded' }, retryByGo: true })).body as any;
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        expect((await h.bridge.pushedCall('retry', { retryId: fin.retryId, op: 'reset' })).body).toEqual({ ok: true });
        const next = (await h.bridge.pushedCall('retry', { retryId: fin.retryId, op: 'attempt', retryState: { empty: 0, attempt: 1, failures: 1 } })).body as any;
        expect(next).toEqual({ ok: true, turnId: runs[0][0].turnId });
        expect(steps.filter(s => s[0] === 'reset')).toHaveLength(1);
        expect(log.mock.calls.filter(c => /thread t1: retry (reset|attempt) pushed by Go/.test(String(c[0])))).toHaveLength(2);
        expect((await h.bridge.pushedCall('retry', { retryId: fin.retryId, op: 'attempt' })).status).toBe(404);
        log.mockRestore();
        // The host's retryPush with a retry host: begin says retryPush.
        const r = makeHarness({ retryPush: true, retry: {} as GoRetryHost });
        expect(((await r.bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any).retryPush).toBe(true);
        expect(((await makeHarness({ retryPush: true }).bridge.begin('t1', 'p1:gpt-x', userMessage as any, undefined)).body as any).retryPush).toBeUndefined();
    });

    it('a stop during the backoff ends the retry in Node; a stopped turn never reaches Go', async () => {
        let after = true;
        const r1 = retryHarness({ thrown: new Error('503 x'), afterBackoff: () => after });
        const a = await r1.begin();
        const fin = (await r1.h.bridge.finish({ turnId: a.turnId, error: { message: '503 x' }, retryByGo: true })).body as any;
        await r1.h.bridge.retry({ retryId: fin.retryId, op: 'reset' });
        after = false;
        expect((await r1.h.bridge.retry({ retryId: fin.retryId, op: 'attempt' })).body).toEqual({ ok: true, stopped: true });
        expect(r1.runs).toHaveLength(0);
        expect(r1.h.calls.settleTurnEnd).toHaveLength(1);

        const r2 = retryHarness({ thrown: new Error('LLM_EMPTY_STREAM'), holds: () => false });
        const b = await r2.begin();
        expect((await r2.h.bridge.finish({ turnId: b.turnId, error: { message: 'LLM_EMPTY_STREAM' }, retryByGo: true })).body).toEqual({ ok: true, stopped: true });
        expect(r2.h.calls.settleTurnEnd).toHaveLength(1);
        expect(r2.steps.some(s => s[0] === 'finalizeOpenOps')).toBe(false);
    });

    it('adopts what Go does not retry, with its counts; without retryByGo the shell adopts as before', async () => {
        const r1 = retryHarness({ thrown: new Error('token limit') });
        const a = await r1.begin();
        expect(
            (await r1.h.bridge.finish({ turnId: a.turnId, error: { message: 'token limit' }, retryByGo: true, retryState: { empty: 1, attempt: 2, failures: 3 } })).body
        ).toEqual({ ok: true, adopted: true });
        expect(r1.h.calls.adoptTurn[0].retry).toEqual({ emptyStreamRetryCount: 1, consecutive: 2, total: 3 });

        const r2 = retryHarness({ thrown: new Error('LLM_EMPTY_STREAM') });
        const b = await r2.begin();
        expect((await r2.h.bridge.finish({ turnId: b.turnId, error: { message: 'LLM_EMPTY_STREAM' } })).body).toEqual({ ok: true, adopted: true });
        expect(r2.h.calls.adoptTurn[0].retry).toBeUndefined();
    });

    it('a retry Go never comes back for is stopped after the hold', async () => {
        vi.useFakeTimers();
        const r = retryHarness({ thrown: new Error('LLM_EMPTY_STREAM') });
        r.h.active.controller = null;
        const a = await r.begin();
        await r.h.bridge.finish({ turnId: a.turnId, error: { message: 'LLM_EMPTY_STREAM' }, retryByGo: true });
        vi.advanceTimersByTime(120_001);
        expect(r.h.calls.stopGeneration).toEqual(['t1']);
        expect(r.h.calls.settleTurnEnd).toHaveLength(1);
    });
});

describe('GoTurnBridge tool shell (G7 step 4)', () => {
    const shellReq = { threadId: 't1', model: 'p1:m1', messageStorageId: 't1--g1', effectiveSkillIds: [], skillRequiredTools: [], effectiveToolKeys: ['Echo'], workspacePath: null, workspaceHostId: null };

    it('runs a Go-entered turn tool in a shell built once, with no prepare and no registration', async () => {
        const built: any[] = [];
        const ran: any[] = [];
        const h = makeHarness({
            tools: echoTools(),
            toolShell: async req => {
                built.push(req);
                const turn = makeTurn(req.threadId);
                const prepared = makePrepared(echoTools());
                return { turn, attempt: { sentImages: false, messageStorageId: req.messageStorageId, retryReplacementStorageId: null, activeProviderId: 'p1', goDriven: true }, prepared };
            },
            runInTurnContext: async (turn, attempt, _prepared, fn) => {
                ran.push([turn.threadId, attempt.messageStorageId]);
                return fn();
            },
        });
        const a = await h.bridge.tool({ turnId: 'g1', toolCallId: 'c1', toolName: 'Echo', input: { text: 'ab' }, shell: { ...shellReq, tools: ['Echo'] } });
        expect(a).toEqual({ status: 200, body: { output: { echoed: 'abab' }, modelOutput: { type: 'text', value: 'echo:abab' } } });
        const b = await h.bridge.tool({ turnId: 'g1', toolCallId: 'c2', toolName: 'Echo', input: { text: 'c' }, shell: shellReq });
        expect((b.body as any).output).toEqual({ echoed: 'cc' });
        expect(built).toHaveLength(1);
        expect(built[0]).toMatchObject({ threadId: 't1', model: 'p1:m1', tools: ['Echo'] });
        expect(ran[0]).toEqual(['t1', 't1--g1']);
        expect(h.calls.prepareTurn).toHaveLength(0);
        expect(h.bridge.size).toBe(0);
        expect((await h.bridge.tool({ turnId: 'g1', toolCallId: 'c3', toolName: 'Nope', input: {}, shell: shellReq })).body).toMatchObject({ errorKind: 'no-such-tool' });
        expect(await h.bridge.shellClose({ turnId: 'g1' })).toEqual({ status: 200, body: { closed: true } });
        expect(await h.bridge.shellClose({ turnId: 'g1' })).toEqual({ status: 200, body: { closed: false } });
    });

    it('stops a running shell tool on an aborting close; no shell without its keys or a thread', async () => {
        let release!: () => void;
        const h = makeHarness({
            toolShell: async req => (req.threadId === 'gone' ? null : { turn: makeTurn(), attempt: { sentImages: false, messageStorageId: req.messageStorageId, retryReplacementStorageId: null, activeProviderId: 'p1' }, prepared: makePrepared(echoTools((_i, { abortSignal }) => new Promise((_r, rej) => { release = () => rej(new Error('x')); abortSignal.addEventListener('abort', () => rej(new Error('aborted'))); }))) }),
        });
        expect((await h.bridge.tool({ turnId: 'g2', toolCallId: 'c1', toolName: 'Echo', input: { text: 'a' } })).status).toBe(404);
        expect((await h.bridge.tool({ turnId: 'g2', toolCallId: 'c1', toolName: 'Echo', input: { text: 'a' }, shell: { threadId: 't1' } })).status).toBe(400);
        expect((await h.bridge.tool({ turnId: 'g3', toolCallId: 'c1', toolName: 'Echo', input: { text: 'a' }, shell: { ...shellReq, threadId: 'gone' } })).status).toBe(404);
        const pending = h.bridge.tool({ turnId: 'g2', toolCallId: 'c1', toolName: 'Echo', input: { text: 'a' }, shell: shellReq });
        await new Promise(r => setTimeout(r, 0));
        await new Promise(r => setTimeout(r, 0));
        expect(release).toBeTypeOf('function');
        await h.bridge.shellClose({ turnId: 'g2', aborted: true });
        expect((await pending).body).toEqual({ aborted: true, error: 'Generation stopped' });
    });

    it('validates a call and cleans a direct MCP result on the shell, the rearview first (G7 (d) step 5)', async () => {
        const built: any[] = [];
        const order: string[] = [];
        const h = makeHarness({
            toolShell: async req => {
                built.push(req);
                return { turn: makeTurn(req.threadId), attempt: { sentImages: false, messageStorageId: req.messageStorageId, retryReplacementStorageId: null, activeProviderId: 'p1', goDriven: true }, prepared: makePrepared(echoTools()) };
            },
            visitRearview: v => order.push(`visit:${JSON.stringify(v)}`),
            cleanToolResult: (name, result) => {
                order.push(`clean:${name}`);
                return { echoed: `[${result}]` };
            },
        });
        expect((await h.bridge.validate({ turnId: 'g4', toolName: 'Echo', input: { text: 'a' } })).status).toBe(404);
        expect((await h.bridge.validate({ turnId: 'g4', toolName: 'Echo', input: { text: 1 }, shell: shellReq })).body).toMatchObject({ success: false });
        expect((await h.bridge.validate({ turnId: 'g4', toolName: 'Echo', input: { text: 'a' }, shell: shellReq })).body).toEqual({ success: true, value: { text: 'a', times: 2 } });
        expect((await h.bridge.toolResult({ turnId: 'g5', toolCallId: 'c1', toolName: 'Echo', input: {}, result: 'raw' })).status).toBe(404);
        const res = await h.bridge.toolResult({ turnId: 'g4', toolCallId: 'c1', toolName: 'Echo', input: { text: 'a' }, result: 'raw', shell: shellReq, rearview: [{ mark: '✓' }] });
        expect(res).toEqual({ status: 200, body: { output: { echoed: '[raw]' }, modelOutput: { type: 'text', value: 'echo:[raw]' } } });
        expect(order).toEqual(['visit:[{"mark":"✓"}]', 'clean:Echo']);
        expect(built).toHaveLength(1);
        expect(h.bridge.size).toBe(0);
        expect(await h.bridge.shellClose({ turnId: 'g4', aborted: true })).toEqual({ status: 200, body: { closed: true } });
    });

    it('ToolShell activity notifies Go watchdog and non-aborting shellClose promotes foreground tasks (Discord: SongRenShuo)', async () => {
        const { runPromotable } = await import('./tools/foregroundTaskPromotion');
        const activities: string[] = [];
        let shellOnActivity: (() => void) | undefined;
        let finishTool!: () => void;
        const h = makeHarness({
            notifyActivity: turnId => activities.push(turnId),
            openShellContext: (_turn, _attempt, _prepared, hooks) => {
                shellOnActivity = hooks.onActivity;
                return () => {};
            },
            toolShell: async req => ({
                turn: makeTurn(req.threadId),
                attempt: { sentImages: false, messageStorageId: req.messageStorageId, retryReplacementStorageId: null, activeProviderId: 'p1', goDriven: true },
                prepared: makePrepared(
                    echoTools(
                        () =>
                            new Promise(resolve => {
                                finishTool = () => resolve('ok');
                            })
                    )
                ),
            }),
        });
        const pendingTool = h.bridge.tool({ turnId: 'g-act', toolCallId: 'c1', toolName: 'Echo', input: { text: 'a' }, shell: { ...shellReq, threadId: 'th-shell-act' } });
        await new Promise(r => setTimeout(r, 0));
        await new Promise(r => setTimeout(r, 0));
        expect(shellOnActivity).toBeTypeOf('function');
        shellOnActivity!();
        expect(activities).toEqual(['g-act']);

        // Register a foreground task on this thread and verify non-aborting shellClose promotes it.
        let promoted = false;
        const fgRun = new Promise<string>(() => {});
        const outcome = runPromotable('th-shell-act', 'task-shell-1', fgRun, () => {
            promoted = true;
            return true;
        });
        await new Promise(r => setTimeout(r, 0));
        await h.bridge.shellClose({ turnId: 'g-act', aborted: false });
        expect(promoted).toBe(true);
        await expect(outcome).resolves.toEqual({ promoted: true, timedOut: true });
        finishTool();
        await pendingTool;
    });

    it('shellSteer promotes active foreground task and exposes hasSteeredShell only while call runs (Discord: SongRenShuo)', async () => {
        const { runPromotable, setPendingSteerProbe } = await import('./tools/foregroundTaskPromotion');
        const steerCallbacks: string[] = [];
        let markStarted!: () => void;
        const toolStarted = new Promise<void>(resolve => {
            markStarted = resolve;
        });
        let finishTool!: () => void;
        const h = makeHarness({
            onShellSteer: threadId => steerCallbacks.push(threadId),
            toolShell: async req => ({
                turn: makeTurn(req.threadId),
                attempt: { sentImages: false, messageStorageId: req.messageStorageId, retryReplacementStorageId: null, activeProviderId: 'p1', goDriven: true },
                prepared: makePrepared(
                    echoTools(
                        () =>
                            new Promise(resolve => {
                                markStarted();
                                finishTool = () => resolve('ok');
                            })
                    )
                ),
            }),
        });
        setPendingSteerProbe(threadId => h.bridge.hasSteeredShell(threadId));
        try {
            const pendingTool = h.bridge.tool({ turnId: 'g-steer', toolCallId: 'c-steer', toolName: 'Echo', input: { text: 'a' }, shell: { ...shellReq, threadId: 'th-shell-steer' } });
            await toolStarted;

            // Unknown toolCallId returns active: false without setting hasSteeredShell.
            expect(await h.bridge.shellSteer({ turnId: 'g-steer', toolCallId: 'other' })).toEqual({ status: 200, body: { active: false, promoted: 0 } });
            expect(h.bridge.hasSteeredShell('th-shell-steer')).toBe(false);

            let promoted1 = false;
            const out1 = runPromotable('th-shell-steer', 'task-s1', new Promise<string>(() => {}), () => {
                promoted1 = true;
                return true;
            });
            await Promise.resolve();

            expect(await h.bridge.shellSteer({ turnId: 'g-steer', toolCallId: 'c-steer' })).toEqual({ status: 200, body: { active: true, promoted: 1 } });
            expect(promoted1).toBe(true);
            expect(steerCallbacks).toEqual(['th-shell-steer']);
            expect(h.bridge.hasSteeredShell('th-shell-steer')).toBe(true);
            await expect(out1).resolves.toEqual({ promoted: true });

            // A foreground task registered right after shellSteer while the call is still active is also promoted via the probe.
            let promoted2 = false;
            const out2 = runPromotable('th-shell-steer', 'task-s2', new Promise<string>(() => {}), () => {
                promoted2 = true;
                return true;
            });
            await expect(out2).resolves.toEqual({ promoted: true });
            expect(promoted2).toBe(true);

            // Once the steered tool call completes, hasSteeredShell resets so a later step's Task is not falsely promoted.
            finishTool();
            await pendingTool;
            expect(h.bridge.hasSteeredShell('th-shell-steer')).toBe(false);
        } finally {
            setPendingSteerProbe(null);
            await h.bridge.shellClose({ turnId: 'g-steer', aborted: false });
        }
    });

    it('finish with tool_execution_timeout promotes foreground tasks and aborts controller with timeout reason', async () => {
        const { runPromotable } = await import('./tools/foregroundTaskPromotion');
        const h = makeHarness({ tools: echoTools() });
        const prep = (await h.bridge.prepare({ threadId: 't1', model: 'p1:gpt-x', userMessage })).body as any;
        let promoted = false;
        const fgRun = new Promise<string>(() => {});
        const outcome = runPromotable(h.turn.threadId, 'task-bt-1', fgRun, () => {
            promoted = true;
            return true;
        });
        await new Promise(r => setTimeout(r, 0));
        await h.bridge.finish({
            turnId: prep.turnId,
            abortReason: 'tool_execution_timeout',
            error: { message: 'STREAM_INACTIVITY_TIMEOUT', name: 'StreamInactivityTimeoutError', duringTool: true },
        });
        expect(promoted).toBe(true);
        await expect(outcome).resolves.toEqual({ promoted: true, timedOut: true });
        expect(h.turn.abortController.signal.aborted).toBe(true);
        expect(h.turn.abortController.signal.reason).toBe('tool_execution_timeout');
    });
});
