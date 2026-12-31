import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
const mocks = vi.hoisted(() => ({ windows: vi.fn(), handle: vi.fn() }));
vi.mock('./headless/electron-shim', () => ({ BrowserWindow: { getAllWindows: mocks.windows }, ipcMain: { handle: mocks.handle } }));
vi.mock('./database-sqlite', () => ({ databaseService: { getThreadById: () => null } }));
vi.mock('./channels/channel-mapping', () => ({ channelMappingService: { getAnyMappingByThreadId: () => null } }));
import {
    cancelPendingQuestionsForThread,
    getPendingUserQuestions,
    requestUserQuestion,
    respondToPendingUserQuestion,
    subscribeUserQuestions,
    useGoServer,
} from './user-question';
import { handleHandoffQuestionRequest } from './handoffQuestionEndpoint';
import { HANDOFF_QUESTION_PATH } from '../shared/lib/handoffQuestions';
const questions = [{ header: 'Fixture', question: '选择验收标记', multiSelect: false, allowCustomAnswer: true, options: [{ label: 'A' }, { label: 'B' }] }];
let cleanup: (() => void)[] = [];
beforeEach(() => {
    vi.useFakeTimers();
    mocks.windows.mockReturnValue([]);
});
afterEach(() => {
    for (const request of getPendingUserQuestions()) respondToPendingUserQuestion(request.requestId, { action: 'cancel' });
    cleanup.forEach(fn => fn());
    cleanup = [];
    vi.useRealTimers();
});
const ask = (signal?: AbortSignal) => requestUserQuestion({ source: 'claude', questions, threadId: 'fixture-thread', signal });
describe('questions retain one host-owned state through handoff', () => {
    it('registers before delivery and accepts an immediate answer', async () => {
        cleanup.push(
            subscribeUserQuestions(event => {
                if (event.type === 'show')
                    respondToPendingUserQuestion(event.request.requestId, { action: 'accept', answers: [{ selected: [], custom: '逐字\n"答案"' }] });
            })
        );
        expect(await ask()).toMatchObject({ action: 'accept', answers: [{ selected: [], custom: '逐字\n"答案"' }], reason: 'answered' });
        expect(getPendingUserQuestions()).toEqual([]);
    });
    it('retains unanswered requests on disconnect and rejects duplicate responses', async () => {
        const unsubscribe = subscribeUserQuestions(() => {});
        const result = ask();
        const [request] = getPendingUserQuestions();
        unsubscribe();
        expect(getPendingUserQuestions()).toHaveLength(1);
        expect(respondToPendingUserQuestion(request.requestId, { action: 'decline' })).toBe(true);
        expect(await result).toMatchObject({ reason: 'declined' });
        expect(respondToPendingUserQuestion(request.requestId, { action: 'accept' })).toBe(false);
    });
    it('cleans the abort listener after an answer and preserves request isolation', async () => {
        cleanup.push(subscribeUserQuestions(() => {}));
        const controller = new AbortController();
        const remove = vi.spyOn(controller.signal, 'removeEventListener');
        const first = ask(controller.signal);
        const second = ask();
        const [request] = getPendingUserQuestions();
        respondToPendingUserQuestion(request.requestId, { action: 'accept', answers: [{ selected: ['A'] }] });
        expect(await first).toMatchObject({ action: 'accept' });
        expect(remove).toHaveBeenCalled();
        controller.abort();
        expect(getPendingUserQuestions()).toHaveLength(1);
        respondToPendingUserQuestion(getPendingUserQuestions()[0].requestId, { action: 'cancel' });
        await second;
    });
    it('does not deliver already-aborted requests and still times out', async () => {
        const listener = vi.fn();
        cleanup.push(subscribeUserQuestions(listener));
        const controller = new AbortController();
        controller.abort();
        expect(await ask(controller.signal)).toMatchObject({ reason: 'cancelled' });
        expect(listener).not.toHaveBeenCalled();
        const result = ask();
        await vi.advanceTimersByTimeAsync(23 * 60 * 60_000);
        expect(getPendingUserQuestions()).toHaveLength(1);
        await vi.advanceTimersByTimeAsync(60 * 60_000);
        expect(await result).toMatchObject({ action: 'decline', reason: 'timeout' });
    });
    it('pulls defensive snapshots for new/reloaded windows', async () => {
        cleanup.push(subscribeUserQuestions(() => {}));
        const result = ask();
        getPendingUserQuestions()[0].questions[0].question = 'changed';
        expect(await handleHandoffQuestionRequest(HANDOFF_QUESTION_PATH, 'GET')?.json()).toMatchObject([{ questions: [{ question: '选择验收标记' }] }]);
        respondToPendingUserQuestion(getPendingUserQuestions()[0].requestId, { action: 'cancel' });
        await result;
    });
    it('rejects malformed network answers without consuming the pending question', async () => {
        cleanup.push(subscribeUserQuestions(() => {}));
        const result = ask();
        const requestId = getPendingUserQuestions()[0].requestId;
        for (const response of [
            { action: 'unknown' },
            { action: 'accept' },
            { action: 'accept', answers: [{ selected: [1] }] },
            { action: 'accept', answers: [{ selected: [], custom: {} }] },
        ]) {
            expect(handleHandoffQuestionRequest(HANDOFF_QUESTION_PATH, 'POST', Buffer.from(JSON.stringify({ requestId, response })))?.status).toBe(400);
        }
        expect(getPendingUserQuestions()).toHaveLength(1);
        const body = Buffer.from(JSON.stringify({ requestId, response: { action: 'accept', answers: [{ selected: ['B'], custom: '测试' }] } }));
        expect(handleHandoffQuestionRequest(HANDOFF_QUESTION_PATH, 'POST', body)?.status).toBe(200);
        expect(await result).toMatchObject({ answers: [{ selected: ['B'], custom: '测试' }] });
        expect(handleHandoffQuestionRequest(HANDOFF_QUESTION_PATH, 'POST', body)?.status).toBe(409);
        expect(handleHandoffQuestionRequest('/api/other', 'GET')).toBeNull();
    });
});

describe('go mode (go-bridge user-questions)', () => {
    afterEach(() => {
        useGoServer('', '');
        vi.unstubAllGlobals();
    });
    it('asks the Go dispatcher and reads its answer after the keepalive spaces', async () => {
        const fetchMock = vi.fn(
            async (_url: string, _init: RequestInit) =>
                new Response('   {"value":{"requestId":"user-question-1-abcdefgh","action":"accept","answers":[{"selected":["A"]}],"reason":"answered"}}')
        );
        vi.stubGlobal('fetch', fetchMock);
        useGoServer('http://127.0.0.1:1', 'secret');
        const controller = new AbortController();
        expect(await ask(controller.signal)).toEqual({
            requestId: 'user-question-1-abcdefgh',
            action: 'accept',
            answers: [{ selected: ['A'] }],
            reason: 'answered',
        });
        const [url, init] = fetchMock.mock.calls[0];
        expect(url).toBe('http://127.0.0.1:1/__alma_go/user-questions-node');
        expect((init.headers as Record<string, string>)['X-Alma-Go-Secret']).toBe('secret');
        expect(JSON.parse(String(init.body))).toEqual({ op: 'request', input: { source: 'claude', questions, threadId: 'fixture-thread' } });
        expect(init.signal).toBe(controller.signal);
        expect(getPendingUserQuestions()).toEqual([]);
    });
    it('cancels on abort and declines when Go is unreachable', async () => {
        vi.stubGlobal(
            'fetch',
            vi.fn(async (_url: string, init: RequestInit) => {
                if (init.signal?.aborted) throw new DOMException('aborted', 'AbortError');
                throw new TypeError('fetch failed');
            })
        );
        useGoServer('http://127.0.0.1:1', 'secret');
        vi.spyOn(console, 'warn').mockImplementation(() => {});
        expect(await ask()).toMatchObject({ action: 'decline', answers: [], reason: 'no-window' });
        const controller = new AbortController();
        controller.abort();
        expect(await ask(controller.signal)).toMatchObject({ action: 'cancel', reason: 'cancelled' });
    });
    it('forwards cancel-thread', async () => {
        const fetchMock = vi.fn(async () => new Response('{"value":true}'));
        vi.stubGlobal('fetch', fetchMock);
        useGoServer('http://127.0.0.1:1', 'secret');
        cancelPendingQuestionsForThread('t1');
        expect(JSON.parse(String((fetchMock.mock.calls[0] as unknown as [string, RequestInit])[1].body))).toEqual({ op: 'cancel-thread', threadId: 't1' });
    });
});
