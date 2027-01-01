/**
 * go-bridge(task): the Node side of the Go turn's native Task
 * (server-go/internal/turns/native_task.go). Go builds the task record,
 * writes its agent-crew rows and answers as task.ts does; these ops run in
 * the turn's tool context (go-turn-bridge.ts /__alma_go/turn/task):
 *
 * - `begin`: task.ts's opening — the sub-agents switch, the subagent
 *   context (thread, parent message), the tool hooks context's boundary
 *   thread and parent task, the workspace — and, with `resolve`, the call's
 *   input resolution as task.ts does it (Go has no resolver of its own yet).
 *   A thrown error answers `error`, the text task.ts throws.
 * - `run`: the record Go built goes into taskManager's map (adoptTaskFields),
 *   then executeAgentWithCurrentModel (or the background one) runs it with
 *   the subagent context's progress callback and abort signal.
 * - `run-setup`: the subagent run Go drives itself (go-task-run.ts).
 */
import { checkAgentAgainstBoundary } from './projectCard';
import { toolHooksContext } from './tools/toolHooks';
import { adoptTaskFields, getTask, type SubagentType } from './tools/taskManager';
import { parseModelString } from './model-utils';
import { databaseService } from './database-sqlite';
import { getAIModelByProviderId } from './ai-model';
import { explicitACPModel } from './tools/explicit-acp-model';
import { executeAgentWithCurrentModel, executeAgentInBackgroundWithCurrentModel, promoteForegroundRun } from './tools/agentExecutor';
import { getSubagentExecutionInfo } from './tools/subagentContext';
import { resolveManagedAgentProfile, subagentsEnabled } from './tools/managedAgents';
import { resolveTaskModel } from '../shared/lib/managedAgents';
import { getParentAgentTaskIdFromContext } from './tools/agentCrewService';
import { getWorkspaceRoot } from './tools/utils';
import { goTaskRunSetup } from './go-task-run';
import { runPromotable } from './tools/foregroundTaskPromotion';
import { builtinTypeAsAgentId } from './tools/taskResolve';
import { roleForAgent } from './tools/roleModels';

type Body = Record<string, unknown>;

const str = (v: unknown): string | undefined => (typeof v === 'string' && v !== '' ? v : undefined);

/** task.ts's input resolution (managed agent, project boundary, model). Throws task.ts's errors. */
async function resolveInputs(input: Body, boundaryThreadId: string | undefined) {
    const { agent_id, subagent_type } = builtinTypeAsAgentId({ agent_id: str(input.agent_id), subagent_type: str(input.subagent_type) });
    const model = str(input.model);
    const managedAgent = agent_id ? resolveManagedAgentProfile(agent_id) : null;
    if (agent_id && !managedAgent) {
        throw new Error(`Managed agent "${agent_id}" is unavailable or disabled.`);
    }
    if (agent_id) {
        const boundaryError = checkAgentAgainstBoundary(boundaryThreadId, agent_id);
        if (boundaryError) throw new Error(boundaryError);
    }
    const subagentType = (managedAgent?.executionMode || subagent_type) as SubagentType;
    let { model: effectiveModel, fromCaller } = resolveTaskModel(model, managedAgent?.model);
    if (model && !fromCaller && model.trim() !== effectiveModel) {
        console.log(`[Task] Agent "${agent_id}" is pinned to "${effectiveModel}"; ignoring requested model "${model}"`);
    }
    if (
        fromCaller &&
        effectiveModel &&
        !explicitACPModel(effectiveModel, id => databaseService.getProviderByIdFromDatabaseOnly(id))
    ) {
        const parsed = parseModelString(effectiveModel);
        const resolved = parsed
            ? await getAIModelByProviderId(parsed.providerId, parsed.modelId).catch(error => {
                  console.warn(`[Task] Failed to resolve explicitly requested model "${model}":`, error);
                  return null;
              })
            : null;
        if (!resolved) {
            // The calling model picked a model the person never set up (an invented
            // "gpt-6.1-sol", a bare id): it is only a cost hint, so the agent runs on the
            // conversation's model rather than the whole delegation failing (Discord: Lifesign).
            console.warn(`[Task] Requested model "${model}" is not available; inheriting the conversation model`);
            effectiveModel = undefined;
            fromCaller = false;
        }
    }
    return {
        subagentType,
        ...(effectiveModel !== undefined ? { model: effectiveModel } : {}),
        fromCaller,
        ...(managedAgent
            ? {
                  agent: {
                      id: managedAgent.id,
                      name: managedAgent.name,
                      executionMode: managedAgent.executionMode,
                      ...(managedAgent.reasoningEffort ? { reasoningEffort: managedAgent.reasoningEffort } : {}),
                  },
              }
            : {}),
    };
}

/** Runs one op; called inside the turn's tool context. */
export async function goTaskOp(op: string, body: Body): Promise<Body> {
    if (op === 'begin') {
        try {
            if (!subagentsEnabled()) {
                throw new Error('Sub-agents are turned off in Settings → Agents. Do the work directly in this conversation.');
            }
            const info = getSubagentExecutionInfo();
            const boundaryThreadId = toolHooksContext.getContext()?.threadId || info?.threadId;
            const input = (body.input && typeof body.input === 'object' ? body.input : {}) as Body;
            // A role's own model: task.ts resolves and runs the whole call.
            if (roleForAgent(str(input.agent_id))) return { fallback: true };
            const resolved = body.resolve === true ? await resolveInputs(input, boundaryThreadId) : undefined;
            return {
                ...(info?.threadId !== undefined ? { threadId: info.threadId } : {}),
                ...(info?.parentMessageId !== undefined ? { parentMessageId: info.parentMessageId } : {}),
                ...(boundaryThreadId ? { boundaryThreadId } : {}),
                ...(getParentAgentTaskIdFromContext() ? { parentTaskId: getParentAgentTaskIdFromContext() } : {}),
                workspacePath: getWorkspaceRoot(),
                ...(resolved ? { resolved } : {}),
            };
        } catch (error) {
            return { error: error instanceof Error ? error.message : String(error) };
        }
    }
    if (op === 'run-setup') {
        try {
            return await goTaskRunSetup(body);
        } catch (error) {
            console.warn('[GoTaskRun] setup failed; executeAgent runs the subagent:', error);
            return { fallback: true };
        }
    }
    if (op === 'run') {
        const taskId = str(body.taskId);
        const fields = Array.isArray(body.fields) ? (body.fields as Array<{ k: string; v?: unknown }>) : null;
        if (!taskId || !fields) return { error: 'taskId and fields are required' };
        try {
            const task = adoptTaskFields(
                taskId,
                fields.map(f => [f.k, 'v' in f ? f.v : undefined])
            );
            const info = getSubagentExecutionInfo();
            const options = {
                threadId: info?.threadId,
                parentMessageId: info?.parentMessageId,
                parentToolCallId: str(body.toolCallId),
                abortSignal: info?.abortSignal,
                onActivity: info?.onActivity,
                onStreamProgress: info?.onStreamProgress,
            };
            if (body.background === true) {
                const started = await executeAgentInBackgroundWithCurrentModel(task, options);
                return { started, createdAt: task.createdAt, updatedAt: task.updatedAt };
            }
            // As task.ts: a steer or timeout moves the run to the background
            // (foregroundTaskPromotion.ts); native_task.go answers it.
            const run = executeAgentWithCurrentModel(task, options);
            const nested = toolHooksContext.getContext()?.sessionId?.startsWith('subagent:') === true;
            const outcome = await runPromotable(nested ? undefined : info?.threadId, taskId, run, () => promoteForegroundRun(taskId, run));
            if (outcome.promoted) {
                const promoted = getTask(taskId) || task;
                return {
                    promoted: true,
                    ...(outcome.timedOut ? { timedOut: true } : {}),
                    status: 'running',
                    createdAt: promoted.createdAt,
                    updatedAt: promoted.updatedAt,
                };
            }
            const result = outcome.value;
            const updated = getTask(taskId) || task;
            return {
                success: result.success,
                ...(result.result !== undefined ? { result: result.result } : {}),
                ...(result.error !== undefined ? { errorText: result.error } : {}),
                ...(updated.status !== undefined ? { status: updated.status } : {}),
                createdAt: updated.createdAt,
                updatedAt: updated.updatedAt,
            };
        } catch (error) {
            return { error: error instanceof Error ? error.message : String(error) };
        }
    }
    return { error: `unknown task op ${op}` };
}
