/**
 * A message sent while the turn waits in TaskOutput (block: true) is a steer,
 * and a steer waits for the turn's next step — which the wait holds until the
 * task ends or times out (up to 10 minutes). Reported by qsx08148863 on X:
 * the main agent waiting on a delegated codex task left every new message on
 * "thinking". A steer now ends the wait and the turn answers the user.
 */

import { afterEach, describe, expect, it } from 'vitest';
import { promoteForegroundTasks, setPendingSteerProbe } from './foregroundTaskPromotion';
import { createTask, resumeTask, setTaskPersistence, updateTaskResult, updateTaskStatus } from './taskManager';
import { trackGoAgentRun } from './agentExecutor';
import { taskOutputTool, TASK_OUTPUT_STEERED_MESSAGE } from './taskOutput';
import { toolHooksContext } from './toolHooks';

type Out = { status: string; output: string | null };

const tick = () => new Promise(r => setTimeout(r, 0));

function exec(input: { task_id: string; block?: boolean; timeout?: number }, threadId = 'th1', sessionId?: string): Promise<Out> {
    return toolHooksContext.runWithContext({ threadId, messageId: 'm1', sessionId }, async () => {
        const out = await taskOutputTool.execute!({ block: true, timeout: 600000, ...input }, { toolCallId: 'c1', messages: [], context: {} });
        if (Symbol.asyncIterator in out) throw new Error('TaskOutput unexpectedly streamed its result');
        return out;
    });
}

function backgroundTask() {
    setTaskPersistence({ persist() {}, log() {} });
    const task = createTask('d', 'p', 'general-purpose', undefined, undefined, true, { parentThreadId: 'th1' });
    updateTaskStatus(task.id, 'running');
    const settle = trackGoAgentRun(task.id);
    return { id: task.id, settle };
}

afterEach(() => {
    setPendingSteerProbe(null);
    setTaskPersistence(null);
});

describe('TaskOutput waiting on a task', () => {
    it('a steer ends the wait; the task goes on', async () => {
        const { id, settle } = backgroundTask();
        const out = exec({ task_id: id });
        await tick();
        expect(promoteForegroundTasks('th1').length).toBe(1);
        await expect(out).resolves.toMatchObject({ status: 'running', output: TASK_OUTPUT_STEERED_MESSAGE });
        settle({ success: true, result: 'r' });
    });

    it('a steer already queued: no wait at all', async () => {
        const { id, settle } = backgroundTask();
        setPendingSteerProbe(t => t === 'th1');
        await expect(exec({ task_id: id })).resolves.toMatchObject({ status: 'running', output: TASK_OUTPUT_STEERED_MESSAGE });
        settle({ success: true, result: 'r' });
    });

    it('the result, when it lands first', async () => {
        const { id, settle } = backgroundTask();
        const out = exec({ task_id: id });
        await tick();
        updateTaskResult(id, { success: true, result: 'the answer', completedAt: new Date().toISOString() });
        settle({ success: true, result: 'the answer' });
        await expect(out).resolves.toMatchObject({ status: 'completed', output: 'the answer' });
        expect(promoteForegroundTasks('th1')).toEqual([]);
    });

    it("another thread's steer, or a subagent's own wait, is left alone", async () => {
        const { id, settle } = backgroundTask();
        const out = exec({ task_id: id, timeout: 50 });
        const nested = exec({ task_id: id, timeout: 50 }, 'th1', 'subagent:x');
        await tick();
        expect(promoteForegroundTasks('th2')).toEqual([]);
        expect(promoteForegroundTasks('th1').length).toBe(1); // the turn's wait only
        await expect(out).resolves.toMatchObject({ output: TASK_OUTPUT_STEERED_MESSAGE });
        await expect(nested).resolves.toMatchObject({ output: 'Task is still running...' });
        settle({ success: true, result: 'r' });
    });
});

// Discord: SongRenShuo — a resumed task read as running with the last run's error.
describe('TaskOutput on a resumed task', () => {
    it('tells no error of the run before', async () => {
        setTaskPersistence({ persist() {}, log() {} });
        const task = createTask('d', 'p', 'general-purpose', undefined, undefined, true, { parentThreadId: 'th1' });
        updateTaskResult(task.id, { success: false, result: '', error: 'Generation stopped', completedAt: 'x' });
        resumeTask(task.id, 'go on', true);
        updateTaskStatus(task.id, 'running');
        await expect(exec({ task_id: task.id, block: false })).resolves.toMatchObject({ status: 'running', output: 'Task is still running...', error: null });
    });
});
