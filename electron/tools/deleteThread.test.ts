import { beforeEach, describe, expect, it, vi } from 'vitest';

const { dbFake, planSpy, runSpy } = vi.hoisted(() => {
    const runSpy = vi.fn(async () => ({ taken: 1, leftOpen: 0 }));
    const planSpy = vi.fn(() => ({ run: runSpy }));
    return {
        dbFake: {
            getThreadById: vi.fn<() => { title?: string; isIncognito?: boolean } | null>(() => ({ title: 'X', isIncognito: false })),
            deleteThread: vi.fn<() => boolean>(() => true),
        },
        planSpy,
        runSpy,
    };
});

vi.mock('../database-sqlite', () => ({ databaseService: dbFake }));
vi.mock('../threadDisposal', () => ({ planHerdrDisposalCascade: planSpy }));

import { deleteThreadTool } from './deleteThread';

const call = () => deleteThreadTool.execute?.({ thread_id: 't-9', confirm: true }, { toolCallId: 'x', messages: [] } as never);

describe('deleteThread tool', () => {
    beforeEach(() => {
        vi.clearAllMocks();
        dbFake.deleteThread.mockReturnValue(true);
    });

    it('plans the cascade before deleting, and runs it only when the delete happened', async () => {
        const order: string[] = [];
        planSpy.mockImplementation(() => {
            order.push('plan');
            return { run: runSpy };
        });
        dbFake.deleteThread.mockImplementation(() => {
            order.push('delete');
            return true;
        });
        await call();
        expect(order).toEqual(['plan', 'delete']); // captured while the row is here
        expect(runSpy).toHaveBeenCalledTimes(1);
    });

    it('a failed deletion runs nothing', async () => {
        dbFake.deleteThread.mockReturnValueOnce(false);
        await call();
        expect(runSpy).not.toHaveBeenCalled();
    });
});
