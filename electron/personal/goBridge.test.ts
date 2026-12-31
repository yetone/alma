import { describe, expect, it, vi } from 'vitest';
import { GoPersonalAgent, personalHostOp } from './goBridge';
import { PersonalError, type PersonalHost } from './personalAgent';

function host(over: Partial<PersonalHost> = {}): PersonalHost {
    return {
        threadExists: id => id === 'main' || id === 'bg',
        threadMetadata: id => (id === 'bg' ? { personalRun: { id: 'r1' } } : {}),
        threadModel: () => 'p:m',
        defaultModel: () => 'p:d',
        isGenerating: () => false,
        postNotice: () => 'n1',
        updateNoticeMeta: () => {},
        createThread: () => 't1',
        startTurn: async () => {},
        messageText: () => 'hi',
        pushPhone: () => {},
        costOf: (_m, u) => (u.inputTokens ?? 0) / 1000,
        smallText: async () => 'small',
        recentThreads: () => [],
        broadcast: () => {},
        repeatOf: () => 'prev',
        ...over,
    };
}

const SNAP = {
    settings: { threadId: 'main', reportResults: true, dailyBudgetUsd: 2 },
    overBudget: false,
    budgetText: 'Daily background budget ($2.00) reached',
    context: { main: 'role', mainNoHerdr: 'role, no herdr', background: 'rules' },
};

function fakeGo(answers: Record<string, unknown> = {}) {
    const ops: Record<string, any>[] = [];
    const post = vi.fn(async (body: Record<string, any>) => {
        ops.push(body);
        if (body.op === 'start') return { result: SNAP };
        if (body.op in answers) {
            const a = answers[body.op];
            return a && typeof a === 'object' && 'error' in (a as object) ? a : { result: a };
        }
        return { result: null };
    });
    return { ops, post };
}

describe('GoPersonalAgent', () => {
    it('starts Go first and answers sync reads from its snapshot', async () => {
        const go = fakeGo();
        const a = new GoPersonalAgent(go.post, host(), '/state');
        // Before Go's first snapshot there is no turn text yet.
        expect(a.contextFor('main', undefined)).toBe(null);
        await a.idle();
        // Sync at turn start, from the snapshot: no round trip.
        expect(a.contextFor('main', undefined)).toBe('role');
        expect(a.contextFor('bg', 'cron')).toBe('rules');
        expect(a.contextFor('other', undefined)).toBe(null);
        expect(go.ops.some(o => o.op === 'contextFor')).toBe(false);
        // An older snapshot arriving late is ignored.
        a.setSnapshot({ ...SNAP, seq: 5, context: { main: 'new', mainNoHerdr: 'new', background: 'new' } });
        a.setSnapshot({ ...SNAP, seq: 4 });
        expect(a.contextFor('main', undefined)).toBe('new');
        expect(go.ops[0]).toEqual({ op: 'start', dir: '/state' });
        expect(a.mainThreadId()).toBe('main');
        expect(a.ownsNotification('bg')).toBe(true);
        expect(a.ownsNotification('main')).toBe(false);
        expect(a.isBackgroundTurn('bg', 'background-resume')).toBe(true);
        expect(a.isBackgroundTurn('main', undefined)).toBe(false);
        expect(a.isBackgroundTurn(undefined, 'cron')).toBe(true);
        expect(a.repeatOf('main', 'm2')).toBe('prev');
        expect(a.repeatOf('bg', 'm2')).toBeNull();
    });

    it('sends fire-and-forget ops in call order and throws Go errors with their status', async () => {
        const go = fakeGo({ inbound: { error: 'Too many inbound messages', status: 429 } });
        const a = new GoPersonalAgent(go.post, host(), '/s');
        a.noteToolCall({ threadId: 'main' });
        a.onThreadEvent('generation_completed', { threadId: 'bg' });
        a.notifyChanged();
        await a.idle();
        expect(go.ops.map(o => o.op)).toEqual(['start', 'noteToolCall', 'threadEvent', 'notifyChanged']);
        const err = await a.inbound({ source: 'sms', text: 'x' }).catch(e => e);
        expect(err).toBeInstanceOf(PersonalError);
        expect((err as PersonalError).status).toBe(429);
    });

    it('answers beforeRun from the snapshot and lets Go record the notice', async () => {
        const go = fakeGo();
        const a = new GoPersonalAgent(go.post, host(), '/s');
        await a.idle();
        const o = a.cronObserver();
        expect(o.beforeRun({ id: 'j', name: 'J' })).toBeNull();
        a.setSnapshot({ ...SNAP, overBudget: true });
        expect(o.beforeRun({ id: 'j', name: 'J' })).toBe(SNAP.budgetText);
        o.onRunStart({ id: 'j', name: 'J' }, 'run1', 't9');
        await a.idle();
        expect(go.ops.slice(1)).toEqual([{ op: 'cronBefore' }, { op: 'cronStart', job: { id: 'j', name: 'J' }, runId: 'run1', threadId: 't9' }]);
    });
});

describe('personalHostOp', () => {
    it('preserves the quick reply request when Go defers a provider to Node', async () => {
        const smallText = vi.fn(async () => 'CHAT hello');
        const a = new GoPersonalAgent(fakeGo().post, host({ smallText }), '/s');
        await a.idle();
        await personalHostOp(a, {}, { op: 'smallText', system: 's', prompt: 'p', quickReply: true });
        expect(smallText).toHaveBeenCalledWith('s', 'p', undefined, true);
    });

    it('maps each op to the host lambda', async () => {
        const broadcast = vi.fn();
        const go = fakeGo();
        const a = new GoPersonalAgent(go.post, host({ broadcast }), '/s');
        await a.idle();
        expect(await personalHostOp(a, {}, { op: 'threadExists', threadId: 'main' })).toBe(true);
        expect(await personalHostOp(a, {}, { op: 'costOf', model: 'p:m', usage: { inputTokens: 500 } })).toBe(0.5);
        expect(await personalHostOp(a, {}, { op: 'smallText', system: 's', prompt: 'p' })).toBe('small');
        expect(await personalHostOp(a, {}, { op: 'herdrAvailable' })).toBe(true);
        expect(await personalHostOp(a, { herdrChats: () => [{ paneId: 'p', status: 'working' }] }, { op: 'herdrChats' })).toEqual([
            { paneId: 'p', status: 'working' },
        ]);
        await personalHostOp(a, {}, { op: 'stateChanged', snapshot: { settings: { threadId: 'other' }, overBudget: true, budgetText: 'b' } });
        expect(a.settings().threadId).toBe('other');
        expect(broadcast).toHaveBeenCalledWith('personal_state_changed', {});
        await expect(personalHostOp(a, {}, { op: 'openAccess' })).rejects.toThrow('Only on macOS');
        await expect(personalHostOp(a, {}, { op: 'nope' })).rejects.toThrow('unknown op nope');
    });

    it('runs a check-in step on the attached cron service', async () => {
        const go = fakeGo();
        const a = new GoPersonalAgent(go.post, host(), '/s');
        const removed: string[] = [];
        a.attachCron({
            listJobs: () => [{ id: 'j1', enabled: true, payload: { personalCheckIn: true } }],
            addJob: () => ({ id: 'j2' }),
            updateJob: () => null,
            removeJob: id => (removed.push(id), true),
        });
        await a.idle();
        expect(go.ops.at(-1)).toEqual({ op: 'attachCron' });
        expect(await personalHostOp(a, {}, { op: 'cron', step: { op: 'listJobs' } })).toHaveLength(1);
        expect(await personalHostOp(a, {}, { op: 'cron', step: { op: 'removeJob', id: 'j1' } })).toBe(true);
        expect(removed).toEqual(['j1']);
    });
});
