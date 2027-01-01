import { describe, expect, it } from 'vitest';
import { cascadeHerdrChats, followUpHandoutsOf, planHerdrCascade, type CascadeSource } from './cascade';

function fakeSource(over: Partial<CascadeSource> = {}) {
    const ops: string[] = [];
    const open = new Set(['w1:p1', 'w1:p2', 'w1:p3']);
    const src: CascadeSource = {
        watchedPanes: threadId => (threadId === 't-1' ? ['w1:p1'] : threadId === 'main' ? ['w1:p2'] : []),
        followUpPanes: threadId => (threadId === 't-1' ? ['w1:p3', 'w1:p1'] : []),
        followUpThreads: threadId => (threadId === 't-1' ? ['fu1', 'fu2'] : []),
        watchOwner: pane => (pane === 'w1:p1' || pane === 'w1:p3' ? 't-1' : pane === 'w1:p2' ? 'main' : null),
        chatOpen: pane => open.has(pane),
        archiveChat: async pane => {
            ops.push(`archive ${pane}`);
        },
        deleteChat: async (pane, opts) => {
            ops.push(`delete ${pane} sessionRecord=${opts.sessionRecord}`);
        },
        unwatch: pane => {
            ops.push(`unwatch ${pane}`);
        },
        archiveThread: async t => {
            ops.push(`archive-thread ${t}`);
        },
        deleteThread: async t => {
            ops.push(`delete-thread ${t}`);
        },
        ...over,
    };
    return { src, ops, open };
}

describe('cascadeHerdrChats', () => {
    it('archiving a conversation takes its watched and followed-up chats to Past chats, once each', async () => {
        const { src, ops } = fakeSource();
        const { taken } = await cascadeHerdrChats('t-1', 'archive', src);
        expect(taken).toBe(2); // w1:p1 and w1:p3 (w1:p1 named twice, done once)
        expect(ops).toEqual([
            'unwatch w1:p1',
            'archive w1:p1',
            'unwatch w1:p3',
            'archive w1:p3',
            'archive-thread fu1',
            'archive-thread fu2',
        ]);
    });

    it('deleting closes the chats without the agents’ session records', async () => {
        const { src, ops } = fakeSource();
        const { taken } = await cascadeHerdrChats('t-1', 'delete', src);
        expect(taken).toBe(2);
        expect(ops).toContain('delete w1:p1 sessionRecord=false');
        expect(ops).toContain('delete-thread fu1');
    });

    it('a chat that closed long ago is skipped, not an error, and still forgotten', async () => {
        const { src, ops, open } = fakeSource();
        open.delete('w1:p3');
        const { taken } = await cascadeHerdrChats('t-1', 'archive', src);
        expect(taken).toBe(1);
        expect(ops).toContain('unwatch w1:p3');
        expect(ops).not.toContain('archive w1:p3');
    });

    it('a chat that cannot be closed does not stop the rest', async () => {
        const { src, ops } = fakeSource({
            archiveChat: async pane => {
                if (pane === 'w1:p1') throw new Error('unsupported_agent');
                ops.push(`archive ${pane}`);
            },
        });
        const { taken } = await cascadeHerdrChats('t-1', 'archive', src);
        expect(taken).toBe(1);
        expect(ops).toContain('archive w1:p3');
        expect(ops).toContain('archive-thread fu1');
    });

    it('another conversation’s chats are not touched', async () => {
        const { src, ops } = fakeSource();
        await cascadeHerdrChats('t-1', 'archive', src);
        expect(ops.some(o => o.includes('w1:p2'))).toBe(false);
        ops.length = 0;
        expect(await cascadeHerdrChats('main', 'archive', src)).toEqual({ taken: 1, leftOpen: 0 });
        expect(ops).toEqual(['unwatch w1:p2', 'archive w1:p2']);
    });

    it('a pane another conversation now follows stays, and its watch is not touched', async () => {
        // t-1's follow-up thread looked at w1:p3 once; since then the main conversation
        // handed its own task to the same chat, so the watch is main's now.
        const { src, ops } = fakeSource({ watchOwner: pane => (pane === 'w1:p3' ? 'main' : pane === 'w1:p1' ? 't-1' : null) });
        const { taken, leftOpen } = await cascadeHerdrChats('t-1', 'delete', src);
        expect(taken).toBe(1); // only w1:p1, whose watch is still t-1's
        expect(leftOpen).toBe(1); // w1:p3 is open under main's follow now: counted, untouched
        expect(ops.some(o => o.includes('w1:p3'))).toBe(false);
        expect(ops).toContain('delete w1:p1 sessionRecord=false');
    });

    it('an open chat nobody watches any more may be the user’s own now: left alone and counted', async () => {
        const { src, ops } = fakeSource({ watchOwner: pane => (pane === 'w1:p1' ? 't-1' : null) });
        const { taken, leftOpen } = await cascadeHerdrChats('t-1', 'delete', src);
        expect(taken).toBe(1);
        expect(leftOpen).toBe(1);
        expect(ops.some(o => o.includes('w1:p3'))).toBe(false);
    });

    it('auto-archive never closes a chat in use; closed ones only get their records cleaned', async () => {
        const { src, ops, open } = fakeSource({ watchOwner: pane => (pane === 'w1:p1' ? 't-1' : pane === 'w1:p3' ? 't-1' : null) });
        // w1:p1 is open and followed for t-1 (even the sweep's owner keeps it);
        // w1:p3 closed long ago: nothing to archive, its watch still goes.
        open.delete('w1:p3');
        const { taken, leftOpen } = await cascadeHerdrChats('t-1', 'archive', src, { onlyClosed: true });
        expect(taken).toBe(0); // nothing can be archived: the closed one is gone, the open one stays
        expect(leftOpen).toBe(1); // the open one stays, watch and all
        expect(ops.some(o => o.includes('w1:p1'))).toBe(false);
        expect(ops).not.toContain('archive w1:p3');
        expect(ops).toContain('unwatch w1:p3');
    });

    it('the plan is capture-only: nothing moves until run, and the setting off plans nothing', async () => {
        const { src, ops } = fakeSource();
        const plan = planHerdrCascade('t-1', 'delete', src, true);
        expect(ops).toEqual([]); // captured, not acted on — the source's own deletion decides whether run() happens
        expect(planHerdrCascade('t-1', 'delete', src, false)).toBeNull(); // the setting off: no plan on any path
        await plan!.run();
        expect(ops.length).toBeGreaterThan(0);
    });

    it('a conversation with no handouts does nothing', async () => {
        const { src, ops } = fakeSource();
        expect(await cascadeHerdrChats('nobody', 'archive', src)).toEqual({ taken: 0, leftOpen: 0 });
        expect(ops).toEqual([]);
    });
});

describe('followUpHandoutsOf', () => {
    const row = (id: string, personalRun: unknown) => ({ id, metadata: personalRun ? { personalRun } : {} });

    it('collects the follow-up threads of one conversation and their panes', () => {
        const rows = [
            row('fu1', { runId: 'r1', kind: 'dispatch', parentThreadId: 't-1', herdrFollowUp: true, herdrPaneId: 'w1:p1' }),
            row('fu2', { runId: 'r2', kind: 'dispatch', parentThreadId: 't-1', herdrFollowUp: true }), // pane only via its run
            row('other', { runId: 'r3', kind: 'dispatch', parentThreadId: 'main', herdrFollowUp: true, herdrPaneId: 'w1:p2' }),
            row('plain', { runId: 'r4', kind: 'dispatch', parentThreadId: 't-1' }), // a dispatch, not a follow-up
        ];
        const out = followUpHandoutsOf(rows, 't-1', runId => (runId === 'r2' ? 'w1:p3' : null));
        expect(out).toEqual({ threads: ['fu1', 'fu2'], panes: ['w1:p1', 'w1:p3'] });
    });

    it('an old follow-up thread with no pane anywhere contributes itself only', () => {
        const out = followUpHandoutsOf([row('fu9', { runId: 'r9', parentThreadId: 't-1', herdrFollowUp: true })], 't-1', () => null);
        expect(out).toEqual({ threads: ['fu9'], panes: [] });
    });
});
