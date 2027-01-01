import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { dbFake, opsFake } = vi.hoisted(() => ({
    dbFake: {
        getThreadById: vi.fn<() => { title?: string; metadata?: unknown } | null>(),
        getAllThreads: vi.fn<() => { id: string; metadata?: unknown }[]>(),
        deleteThread: vi.fn<() => boolean>(() => true),
        updateThread: vi.fn(),
    },
    opsFake: {
        watches: vi.fn<() => { paneId: string; threadId: string }[]>(),
        unwatch: vi.fn(),
        chatOpen: vi.fn<(pane: string) => boolean>(() => false),
        archiveChat: vi.fn(),
        deleteChat: vi.fn(async () => ({ removed: [] })),
    },
}));

vi.mock('./database-sqlite', () => ({ databaseService: dbFake }));
vi.mock('./herdr', () => ({ herdrThreadOps: () => opsFake }));

import { planHerdrDisposalCascade } from './threadDisposal';
import { setPersonalAgent } from './personal/personalAgent';
import type { PersonalAgentApi } from './personal/goBridge';

const agentFake = {
    settings: () => ({ followFromAnyThread: true, reportResults: true }),
    notifyHerdrCascade: vi.fn(),
    getRun: vi.fn(),
} as unknown as PersonalAgentApi & { notifyHerdrCascade: ReturnType<typeof vi.fn> };

describe('planHerdrDisposalCascade', () => {
    beforeEach(() => {
        vi.clearAllMocks();
        dbFake.getAllThreads.mockReturnValue([]);
        dbFake.deleteThread.mockReturnValue(true);
        opsFake.chatOpen.mockReturnValue(false);
        setPersonalAgent(agentFake);
    });
    afterEach(() => {
        setPersonalAgent(null);
    });

    it('the setting off: no path plans a cascade', () => {
        setPersonalAgent(null);
        expect(planHerdrDisposalCascade('t-1', 'delete')).toBeNull();
        setPersonalAgent({ ...agentFake, settings: () => ({ followFromAnyThread: false }) } as unknown as PersonalAgentApi);
        expect(planHerdrDisposalCascade('t-1', 'delete')).toBeNull();
        expect(opsFake.deleteChat).not.toHaveBeenCalled();
        expect(dbFake.deleteThread).not.toHaveBeenCalled();
    });

    it('capture before, run after: the notice names the title even once the row is gone', async () => {
        dbFake.getThreadById.mockReturnValueOnce({ title: 'Project A', metadata: {} }).mockReturnValue(null); // the row goes before run()
        opsFake.watches.mockReturnValue([{ paneId: 'w1:p1', threadId: 't-1' }]);
        opsFake.chatOpen.mockImplementation(pane => pane === 'w1:p1');
        const cascade = planHerdrDisposalCascade('t-1', 'delete');
        expect(cascade).not.toBeNull();
        // Planning itself touches nothing.
        expect(opsFake.deleteChat).not.toHaveBeenCalled();
        await cascade!.run();
        // sessionRecord=false is pinned in cascade.test.ts; herdrThreadOps.deleteChat hardcodes it.
        expect(opsFake.deleteChat).toHaveBeenCalledWith('w1:p1');
        expect(agentFake.notifyHerdrCascade).toHaveBeenCalledWith('t-1', 'deleted', 1, 'Project A', 0);
    });

    it('the follow-up threads go with the source, by the plain trash delete', async () => {
        dbFake.getThreadById.mockReturnValue({ title: 'Project A', metadata: {} });
        dbFake.getAllThreads.mockReturnValue([{ id: 'fu1', metadata: { personalRun: { herdrFollowUp: true, parentThreadId: 't-1', herdrPaneId: 'w1:p9' } } }]);
        const cascade = planHerdrDisposalCascade('t-1', 'delete');
        await cascade!.run();
        expect(dbFake.deleteThread).toHaveBeenCalledWith('fu1');
        // The pane it looked at is long closed: records only, nothing to close.
        expect(opsFake.deleteChat).not.toHaveBeenCalled();
    });
});
