import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { getTask } from './taskManager';
import { waitForAgent, isAgentRunning } from './agentExecutor';
import { notifyBackgroundTaskConsumed } from '../services/backgroundTaskResume';
import { coercedBoolean } from './utils';
import { tagNativeTool } from './nativeTool';
import { runPromotable } from './foregroundTaskPromotion';
import { getSubagentExecutionInfo } from './subagentContext';
import { toolHooksContext } from './toolHooks';

/**
 * A waiting TaskOutput's output when the user's new message ended the wait
 * (native_taskoutput.go taskOutputSteered). A blocking wait holds the turn's
 * step, and a steer waits for the next step: the user's message sat behind
 * the whole wait, the chat only "thinking" (X: @qsx08148863). So a steer ends
 * the wait, as it promotes a foreground Task (foregroundTaskPromotion.ts).
 */
export const TASK_OUTPUT_STEERED_MESSAGE =
    "The user sent a new message while you were waiting for this task, so the wait ended early. The task is still running, and the conversation resumes automatically with its result when it finishes. Read the user's new message and respond to it now; call TaskOutput again later if you still need the result.";

const taskOutputInputSchema = z.object({
    task_id: z.string().describe('The task ID to get output from'),
    block: coercedBoolean().default(true).describe('Whether to wait for completion'),
    timeout: z.number().min(0).max(600000).default(30000).describe('Max wait time in ms'),
});

const taskOutputResultSchema = z.object({
    task_id: z.string(),
    status: z.enum(['created', 'resumed', 'running', 'completed', 'failed', 'not_found']),
    output: z.string().nullable(),
    error: z.string().nullable(),
    createdAt: z.string().nullable(),
    updatedAt: z.string().nullable(),
});

const taskOutputDescription =
    "Get output and status from a Task agent, async agent, or remote session by `task_id` (for background Bash shells use BashOutput). block=true (default) waits for completion up to `timeout` ms (default 30000); block=false returns current status immediately. A user's new message can end the wait early while the task keeps running.";

export const taskOutputTool = tool({
    description: taskOutputDescription,
    inputSchema: zodSchema(taskOutputInputSchema),
    outputSchema: zodSchema(taskOutputResultSchema),
    execute: async ({ task_id, block, timeout }, options) => {
        let task = getTask(task_id);
        if (!task) {
            return {
                task_id,
                status: 'not_found' as const,
                output: null,
                error: null,
                createdAt: null,
                updatedAt: null,
            };
        }

        // If blocking and task is still running, wait for it
        let steered = false;
        if (block && (task.status === 'running' || isAgentRunning(task_id))) {
            // A subagent's own TaskOutput is not the turn's: a steer leaves it be.
            const hooks = toolHooksContext.getContext();
            const nested = hooks?.sessionId?.startsWith('subagent:') === true;
            const threadId = nested ? undefined : hooks?.threadId || getSubagentExecutionInfo()?.threadId;
            const callId = (options as { toolCallId?: string } | undefined)?.toolCallId ?? '';
            const outcome = await runPromotable(threadId, `TaskOutput:${task_id}:${callId}`, waitForAgent(task_id, timeout), () => true);
            steered = outcome.promoted;
            // Refresh task after waiting
            task = getTask(task_id) || task;
        }

        // The model has now seen this task's final state in-turn; if it was a
        // background task, tell the resume bridge so it doesn't wake the thread
        // again for something already surfaced (avoids a redundant, empty resume).
        if (task.status === 'completed' || task.status === 'failed') {
            notifyBackgroundTaskConsumed(task_id);
        }

        // Return the task result — an ended run's only: a resumed task that
        // is running again has none yet (Discord: SongRenShuo).
        if (task.result && (task.status === 'completed' || task.status === 'failed')) {
            return {
                task_id,
                status: task.status,
                output: task.result.result || null,
                error: task.result.error || null,
                createdAt: task.createdAt,
                updatedAt: task.updatedAt,
            };
        }

        // Task exists but no result yet
        return {
            task_id,
            status: task.status,
            output: task.status === 'running' ? (steered ? TASK_OUTPUT_STEERED_MESSAGE : 'Task is still running...') : null,
            error: null,
            createdAt: task.createdAt,
            updatedAt: task.updatedAt,
        };
    },
});

tagNativeTool(taskOutputTool, 'TaskOutput'); // go-bridge(turns): native_taskoutput.go (Go's copy of the records)
