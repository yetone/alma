import { describe, expect, it } from 'vitest';
import { followerFor, type FollowerHost, type FollowerThread } from './follower';
import { followRefusal } from './index';
import { DEFAULT_PERSONAL_SETTINGS, normalizePersonalSettings } from '../personal/policy';

const thread = (title: string, metadata?: unknown): FollowerThread => ({ title, metadata });

const host = (over: Partial<FollowerHost>): FollowerHost => ({
    followFromAnyThread: false,
    mainThreadId: 'main',
    getThread: () => null,
    ...over,
});

describe('settings: followFromAnyThread', () => {
    it('defaults to off', () => {
        expect(DEFAULT_PERSONAL_SETTINGS.followFromAnyThread).toBe(false);
        expect(normalizePersonalSettings({}).followFromAnyThread).toBe(false);
    });

    it('keeps an explicit value', () => {
        expect(normalizePersonalSettings({ followFromAnyThread: true }).followFromAnyThread).toBe(true);
        expect(normalizePersonalSettings({ followFromAnyThread: false }).followFromAnyThread).toBe(false);
    });
});

describe('followerFor, the setting off (today, exactly)', () => {
    it('the main conversation follows', () => {
        expect(followerFor('main', host({ getThread: () => thread('Alma') }))).toBe('main');
    });

    it('work the main conversation dispatched reports to main (a named parent)', () => {
        const t = thread('Big job', { personalRun: { runId: 'r1', kind: 'dispatch', parentThreadId: 'main' } });
        expect(followerFor('bg1', host({ getThread: () => t }))).toBe('main');
    });

    it('work dispatched with no parent recorded counts as the main conversation’s', () => {
        const t = thread('Big job', { personalRun: { runId: 'r1', kind: 'dispatch', parentThreadId: null } });
        expect(followerFor('bg2', host({ getThread: () => t }))).toBe('main');
    });

    it('an ordinary conversation does not follow (not_followed)', () => {
        expect(followerFor('t-1', host({ getThread: () => thread('Project A') }))).toBeNull();
        expect(followRefusal('t-1', followerFor('t-1', host({ getThread: () => thread('Project A') })))).toEqual({
            code: 'not_followed',
            message: expect.stringContaining('t-1'),
        });
    });

    it('a thread that is not there does not follow', () => {
        expect(followerFor('gone', host({}))).toBeNull();
    });

    it('a follow-up thread of the main conversation still maps to main (old behaviour)', () => {
        const t = thread('herdr · alma', { personalRun: { runId: 'r1', kind: 'dispatch', parentThreadId: 'main', herdrFollowUp: true } });
        expect(followerFor('fu1', host({ getThread: () => t }))).toBe('main');
    });

    it('no main conversation at all, nobody follows', () => {
        expect(followerFor('main', host({ mainThreadId: null }))).toBeNull();
    });
});

describe('followerFor, the setting on', () => {
    const on = (over: Partial<FollowerHost>) => host({ followFromAnyThread: true, ...over });

    it('the main conversation and its dispatched work still report to main', () => {
        expect(followerFor('main', on({ getThread: () => thread('Alma') }))).toBe('main');
        const t = thread('Big job', { personalRun: { runId: 'r1', kind: 'dispatch', parentThreadId: 'main' } });
        expect(followerFor('bg1', on({ getThread: () => t }))).toBe('main');
    });

    it('an ordinary conversation follows itself', () => {
        expect(followerFor('t-1', on({ getThread: () => thread('Project A') }))).toBe('t-1');
        expect(followRefusal('t-1', followerFor('t-1', on({ getThread: () => thread('Project A') })))).toBeNull();
    });

    it('work an ordinary conversation dispatched follows that conversation', () => {
        const t = thread('Side job', { personalRun: { runId: 'r9', kind: 'dispatch', parentThreadId: 't-1' } });
        const threads = new Map([
            ['bg9', t],
            ['t-1', thread('Project A')],
        ]);
        expect(followerFor('bg9', on({ getThread: id => threads.get(id) }))).toBe('t-1');
    });

    it('a work thread of a work thread follows the real conversation the chain ends at', () => {
        const threads = new Map([
            ['bg9', thread('Side job', { personalRun: { runId: 'r9', kind: 'dispatch', parentThreadId: 'bg8' } })],
            ['bg8', thread('First job', { personalRun: { runId: 'r8', kind: 'dispatch', parentThreadId: 't-1' } })],
            ['t-1', thread('Project A')],
        ]);
        expect(followerFor('bg9', on({ getThread: id => threads.get(id) }))).toBe('t-1');
    });

    it('a work thread whose conversation is gone follows main, where reports fall back', () => {
        const t = thread('Side job', { personalRun: { runId: 'r9', kind: 'dispatch', parentThreadId: 'gone' } });
        expect(followerFor('bg9', on({ getThread: id => (id === 'bg9' ? t : null) }))).toBe('main');
    });

    it('a herdr follow-up thread never follows (recursion)', () => {
        const flagged = thread('herdr · alma', { personalRun: { runId: 'r1', kind: 'dispatch', parentThreadId: 'main', herdrFollowUp: true } });
        expect(followerFor('fu1', on({ getThread: () => flagged }))).toBeNull();
        // One of the source conversation's own: the flag, not the parent, decides.
        const own = thread('herdr · alma', { personalRun: { runId: 'r2', kind: 'dispatch', parentThreadId: 't-1', herdrFollowUp: true } });
        expect(followerFor('fu2', on({ getThread: () => own }))).toBeNull();
    });

    it('a legacy follow-up thread (told by its title) never follows', () => {
        const legacy = thread('herdr · alma', { personalRun: { runId: 'r1', kind: 'dispatch', parentThreadId: 'main' } });
        expect(followerFor('fu3', on({ getThread: () => legacy }))).toBeNull();
    });

    it('a thread merely titled like a follow-up never follows, run metadata or not', () => {
        expect(followerFor('u1', on({ getThread: () => thread('herdr · proj') }))).toBeNull();
        expect(followerFor('u2', on({ getThread: () => thread('herdr') }))).toBeNull();
        expect(followerFor('u3', on({ getThread: () => thread('herdr · proj', { personalRun: { parentThreadId: 't-1' } }) }))).toBeNull();
    });

    it('a cron thread never follows', () => {
        expect(followerFor('cron1', on({ getThread: () => thread('Morning run', { isCron: true }) }))).toBeNull();
        expect(followerFor('cron2', on({ getThread: () => thread('⏰ Cron: Morning run') }))).toBeNull();
    });

    it('a thread that is not there does not follow', () => {
        expect(followerFor('gone', on({}))).toBeNull();
    });

    it('no main conversation at all: nobody follows (the gate stays shut)', () => {
        expect(followerFor('t-1', host({ followFromAnyThread: true, mainThreadId: null, getThread: () => thread('Project A') }))).toBeNull();
    });
});
