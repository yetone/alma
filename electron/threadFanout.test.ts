import { describe, expect, it } from 'vitest';
import {
    busyReasons,
    lastReplyOnPath,
    lastSaidOnPath,
    parseThreadSend,
    stoppedReplyMetadata,
    threadRunStatus,
    threadSendContext,
    ThreadSendError,
    TurnOutcomeLog,
    type ReplyRow,
    type ThreadActivity,
} from './threadFanout';

const quiet: ThreadActivity = {
    generating: false,
    sending: 0,
    queuedSteers: 0,
    pendingResumes: 0,
    backgroundShells: 0,
    backgroundTasks: 0,
    goalRunning: false,
};

describe('parseThreadSend', () => {
    it('trims the text and keeps model / fromThreadId', () => {
        expect(parseThreadSend({ text: '  go  ', model: ' p:m ', fromThreadId: 'c' }, 't')).toEqual({ text: 'go', model: 'p:m', fromThreadId: 'c' });
        expect(parseThreadSend({ text: 'go' }, 't')).toEqual({ text: 'go' });
    });
    it('rejects empty text and a send to the calling thread', () => {
        expect(() => parseThreadSend({ text: '  ' }, 't')).toThrow(ThreadSendError);
        expect(() => parseThreadSend(null, 't')).toThrow('text required');
        expect(() => parseThreadSend({ text: 'x', fromThreadId: 't' }, 't')).toThrow('itself');
    });
});

describe('threadSendContext', () => {
    it('names the coordinating thread, and is absent without one', () => {
        expect(threadSendContext({ id: 'c1', title: 'Plan' })).toContain('c1 ("Plan")');
        expect(threadSendContext(null)).toBeUndefined();
    });
});

describe('TurnOutcomeLog', () => {
    it('records each ending from the turn-end broadcasts', () => {
        const log = new TurnOutcomeLog();
        log.onThreadEvent('generation_completed', { threadId: 'a', assistantMessageId: 'm1' }, 1);
        log.onThreadEvent('generation_error', { threadId: 'b', error: 'boom' }, 2);
        log.onThreadEvent('generation_stopped', { threadId: 'c' }, 3);
        log.onThreadEvent('thread_generating', { id: 'a', isGenerating: false }, 4);
        expect(log.get('a')).toEqual({ status: 'done', at: 1, assistantMessageId: 'm1' });
        expect(log.get('b')).toEqual({ status: 'error', at: 2, error: 'boom' });
        expect(log.get('c')).toEqual({ status: 'stopped', at: 3 });
        log.onThreadEvent('thread_deleted', { id: 'a' });
        expect(log.get('a')).toBeUndefined();
        log.forget('b');
        expect(log.get('b')).toBeUndefined();
    });
});

describe('lastReplyOnPath', () => {
    const rows: Record<string, ReplyRow> = {
        u1: { id: 'u1', message: { role: 'user', parts: [{ type: 'text', text: 'do it' }] } },
        a1: {
            id: 'a1',
            createdAt: '2026-11-23T00:00:00Z',
            metadata: { turnEndReason: 'stop' },
            message: {
                role: 'assistant',
                parts: [
                    { type: 'text', text: 'looking' },
                    { type: 'tool-Bash', toolCallId: 'x', state: 'output-available' },
                    { type: 'text', text: 'Done: 3 files changed.' },
                ],
            },
        },
        sub: { id: 'sub', parentToolCallId: 'x', message: { role: 'assistant', parts: [{ type: 'text', text: 'subagent' }] } },
        n1: { id: 'n1', message: { role: 'assistant', parts: [{ type: 'text', text: 'notice' }], metadata: { threadNotice: true } } },
        u2: { id: 'u2', message: { role: 'user', parts: [{ type: 'text', text: 'next' }] } },
    };
    const at = (id: string) => rows[id];
    it('a stopped assistant still reports stopped after losing the in-memory outcome', () => {
        const row: ReplyRow = { id: 'partial', message: { role: 'assistant', parts: [] }, metadata: stoppedReplyMetadata() };
        const stored = lastReplyOnPath(['u1', 'partial', 'sub'], id => (id === row.id ? row : at(id)));
        expect(row.metadata).toEqual({ stopped: true, turnEndReason: 'abort' });
        expect(threadRunStatus({ id: 't', activity: quiet, ...stored, includeReply: false }).state).toBe('stopped');
    });
    it('preserves an existing finish reason, including the normal model finish "stop"', () => {
        for (const [reason, state] of [
            ['stop', 'done'],
            ['error', 'error'],
            ['abort', 'stopped'],
        ]) {
            const meta = { turnEndReason: reason };
            const row = { ...rows.a1, metadata: { ...meta, ...stoppedReplyMetadata(meta) } };
            const stored = lastReplyOnPath(['a1'], () => row);
            expect(threadRunStatus({ id: 't', activity: quiet, ...stored, includeReply: false }).state).toBe(state);
        }
    });
    it('returns the final text of the last assistant reply, skipping notices and subagent rows', () => {
        const { reply, unanswered } = lastReplyOnPath(['u1', 'a1', 'sub', 'n1'], at);
        expect(unanswered).toBe(false);
        expect(reply).toMatchObject({ messageId: 'a1', text: 'Done: 3 files changed.', turnEndReason: 'stop' });
    });
    it('flags a path that ends in an unanswered user message', () => {
        expect(lastReplyOnPath(['u1', 'a1', 'u2'], at)).toEqual({ reply: null, unanswered: true });
        expect(lastReplyOnPath([], at)).toEqual({ reply: null, unanswered: false });
    });
});

// Same cases as server-go's TestInboxDetailHiddenRows and TestG159LeadHostReads (PM-842).
describe('rows that nobody said', () => {
    const text = (id: string, role: string, t: string, metadata?: Record<string, unknown>): ReplyRow => ({
        id,
        metadata,
        message: { role, parts: [{ type: 'text', text: t }] },
    });
    const rows: Record<string, ReplyRow> = {
        u: text('u', 'user', 'Ship it'),
        a: {
            id: 'a',
            metadata: { turnEndReason: 'tool-calls', isCompacted: true },
            message: {
                role: 'assistant',
                parts: [{ type: 'tool-Bash' }, { type: 'tool-AttemptCompletion', input: { result: 'Draft' }, output: { result: 'Both are under way.' } }],
            },
        },
        compacted: text('compacted', 'assistant', 'Context Compacted', { isCompactionIndicator: true }),
        summary: text('summary', 'user', '<context_summary>…</context_summary>', { isCompactionSummary: true }),
        silent: text('silent', 'assistant', '(no output)'),
        silentFinish: { id: 'silentFinish', message: { role: 'assistant', parts: [{ type: 'tool-AttemptCompletion', input: { result: '(no output)' } }] } },
        repeat: text('repeat', 'assistant', 'Both are under way, as I said.', { personalDuplicateOf: 'a' }),
        nudge: text('nudge', 'user', '[System: Your last message promised more]', { personalNudge: true }),
        restart: text('restart', 'user', '[System: The app was restarted mid-task]'),
        sub: { ...text('sub', 'assistant', 'subagent'), parentToolCallId: 'x' },
    };
    const at = (id: string) => rows[id];
    const said = [
        { role: 'user', text: 'Ship it' },
        { role: 'assistant', text: 'Both are under way.' },
    ];
    it.each(['compacted', 'summary', 'silent', 'silentFinish', 'repeat', 'nudge', 'restart', 'sub', 'gone'])('%s is left out', id => {
        expect(lastSaidOnPath(['u', 'a', id], at, 12)).toEqual(said);
        expect(lastSaidOnPath(['u', id, 'a'], at, 12)).toEqual(said);
        expect(lastSaidOnPath(['u', 'a', id], at, 1)).toEqual(said.slice(1));
    });
    it('keeps all text parts, then the AttemptCompletion result', () => {
        const row: ReplyRow = {
            id: 'x',
            message: {
                role: 'assistant',
                parts: [
                    { type: 'text', text: '  Looking.  ' },
                    null,
                    { type: 'tool-bash' },
                    { type: 'text', text: 'Done ' },
                    { type: 'tool-AttemptCompletion', input: { result: ' All green. ' } },
                ],
            },
        };
        expect(lastSaidOnPath(['x'], () => row, 5)).toEqual([{ role: 'assistant', text: 'Looking.  \nDone\n\nAll green.' }]);
    });
    it('a compaction is no last reply', () => {
        expect(lastReplyOnPath(['u', 'a', 'compacted'], at).reply).toMatchObject({ messageId: 'a', text: 'Both are under way.' });
        expect(lastReplyOnPath(['u', 'compacted'], at)).toEqual({ reply: null, unanswered: true });
    });
});

describe('threadRunStatus', () => {
    const reply = { messageId: 'a1', text: 'ok' };
    it('is running while anything keeps the thread busy', () => {
        expect(busyReasons({ ...quiet, sending: 1, backgroundShells: 2, goalRunning: true })).toEqual(['sending', 'background-shell', 'goal']);
        expect(busyReasons({ ...quiet, backgroundShells: 2 }, { ignoreShells: true })).toEqual([]);
        const s = threadRunStatus({ id: 't', activity: { ...quiet, queuedSteers: 1 }, outcome: { status: 'done', at: 1 }, reply, includeReply: true });
        expect(s).toMatchObject({ busy: true, state: 'running', reasons: ['queued'] });
    });
    it('reads the logged ending when idle, the stored reply after a restart', () => {
        expect(threadRunStatus({ id: 't', activity: quiet, outcome: { status: 'error', at: 1, error: 'boom' }, reply, includeReply: false })).toMatchObject({
            state: 'error',
            error: 'boom',
        });
        expect(threadRunStatus({ id: 't', activity: quiet, reply: { ...reply, turnEndReason: 'abort' }, includeReply: false }).state).toBe('stopped');
        expect(threadRunStatus({ id: 't', activity: quiet, reply, includeReply: true })).toMatchObject({ state: 'done', reply });
        expect(threadRunStatus({ id: 't', activity: quiet, reply: null, includeReply: false }).state).toBe('idle');
    });
    it('calls an unanswered last message an error, unless the turn was stopped', () => {
        expect(threadRunStatus({ id: 't', activity: quiet, reply: null, unanswered: true, includeReply: false })).toMatchObject({
            state: 'error',
            error: 'the last message got no reply',
        });
        expect(
            threadRunStatus({ id: 't', activity: quiet, outcome: { status: 'stopped', at: 1 }, reply: null, unanswered: true, includeReply: false }).state
        ).toBe('stopped');
    });
});
