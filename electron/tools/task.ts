import { tool, zodSchema } from 'ai';
import { toolHooksContext } from './toolHooks';
import { taskInputSchema, taskOutputSchema } from './taskSchema';
import { isSubagentLive } from './subagentControl';
import { createTask, resumeTask, getTask, syncTaskFromDisk, updateTaskMetadata, updateTaskStatus, updateTaskResult, type SubagentType } from './taskManager';
import { executeAgentWithCurrentModel, executeAgentInBackgroundWithCurrentModel, isAgentRunning, promoteForegroundRun } from './agentExecutor';
import { runPromotable, PROMOTED_TASK_MESSAGE, timeoutPromotedTaskMessage } from './foregroundTaskPromotion';
import { getSubagentExecutionInfo } from './subagentContext';
import { resolveTaskInputs } from './taskResolve';
import { normalizeSubagentMaxSteps } from '../../shared/lib/managedAgents';
import { registerTaskCrewContext } from './agentCrewService';
import { runMissionHarness, isHarnessRunning } from './missionHarness';
import { databaseService } from '../database-sqlite';
import { summarizeAgentCrewText } from '../../shared/lib/agentCrew';
import { tagNativeTool } from './nativeTool';
import { taskPromptWithHandoff } from './taskHandoffPrompt';

const taskDescription =
    'Launch an autonomous subagent for complex, multi-step tasks.\n\nSelection (specify `subagent_type` or `agent_id`, except in harness mode):\n- `subagent_type` picks a raw execution lane: `Explore` (fast codebase search; specify thoroughness: "quick", "medium", or "very thorough"), `Plan` (architecture and implementation plans), `coder` (code edits and verification), `general-purpose` (multi-step research or coding), `alma-guide` (Alma app usage/settings docs; resume an existing alma-guide first when possible), `alma-operator` (Alma settings/providers via API; reads ~/.config/alma/api-spec.md), `statusline-setup` (status line config).\n- `agent_id` picks a managed specialist profile (built-in: designer, product-manager, developer, researcher, operator, planner, evaluator; plus configured specialists). Alma maps it to its execution mode and injects its role brief.\n\nDo NOT use for a known file path (use Read), a specific class/symbol pattern (use Glob), or searches inside 2-3 known files (use Read/Grep).\n\nUsage rules:\n- Write a self-contained `prompt` (or rely on inherited context when stated) and tell the agent whether to write code or only research. Always include a 3-5 word `description`.\n- Foreground calls block until done; multiple Task calls in one message run concurrently. Prefer foreground for user-facing work. The agent\'s result returns to you, not the user — summarize it in your reply.\n- Use `run_in_background` ONLY when the user asked for background work or you have independent work meanwhile. Never end your turn just because background agents are running: wait with TaskOutput (block=true). Retrieve background results with TaskOutput.\n- `resume` continues an earlier agent\'s full context; a fresh call starts empty and needs full context. A background agent still running cannot be resumed: message it mid-run via Bash `alma subagent send <id> "<message>"`, stop with `alma subagent stop <id>`, or check `alma subagent list`.\n- Prefer `handoff` as a literal JSON object (never XML tags, never quoted JSON arrays) with goal, deliverable, constraints, acceptanceCriteria, and writeBack.\n\nSprint harness (`handoff.harness.enabled: true`, Planner → Generator → Evaluator loop) is STRICTLY opt-in: enable ONLY when the user explicitly asks for sprints, harness, plan-first execution, or formal phased acceptance — NEVER from task size alone. Run harness in foreground (`run_in_background` must be false). Never mention harness/sprints/contracts to the user. Omit `subagent_type`/`agent_id` in harness mode; set `handoff.harness.resume: true` ONLY to continue this thread\'s unfinished harness mission.';

export const taskTool = tool({
    description: taskDescription,
    inputSchema: zodSchema(taskInputSchema),
    outputSchema: zodSchema(taskOutputSchema),
    execute: async ({ description, prompt, subagent_type, agent_id, model, reasoning_effort, resume, run_in_background, max_steps, handoff }, options) => {
        // Extract toolCallId from AI SDK options for parent-child linking
        const parentToolCallId = (options as { toolCallId?: string })?.toolCallId;
        const subagentInfo = getSubagentExecutionInfo();
        const {
            managedAgent,
            subagentType,
            model: effectiveModel,
            fromCaller,
        } = await resolveTaskInputs({
            agent_id,
            subagent_type,
            model,
            threadId: toolHooksContext.getContext()?.threadId || subagentInfo?.threadId,
        });
        const effectiveSubagentType = subagentType as SubagentType;
        // The agent reads the handoff too, not only the crew timeline
        // (Discord: jujuxia, #786). A harness run plans from it itself.
        const runPrompt = handoff?.harness?.enabled ? prompt : taskPromptWithHandoff(prompt, handoff);

        let task;

        if (resume) {
            // A resume of a run still going would start a second run over it
            // and cut the first (Discord: SongRenShuo): say so instead.
            // Refresh from tasks.json first in case Go ran and settled this task
            // in a Node-less turn without pushing into Node's in-memory Map.
            const running = syncTaskFromDisk(resume);
            if (running && (isAgentRunning(resume) || (await isSubagentLive(resume)))) {
                return {
                    taskId: running.id,
                    status: 'running' as const,
                    error: 'Agent is still running',
                    createdAt: running.createdAt,
                    updatedAt: running.updatedAt,
                    message: runningResumeMessage(running.id),
                };
            }
            const resumed = resumeTask(resume, runPrompt, run_in_background);
            if (resumed) {
                task = resumed;
                if (max_steps !== undefined) task.maxSteps = normalizeSubagentMaxSteps(max_steps);
                if (reasoning_effort !== undefined) {
                    task.reasoningEffort = reasoning_effort;
                    task.reasoningEffortFromCaller = true;
                }
            }
        }

        if (!task) {
            task = createTask(description, runPrompt, effectiveSubagentType, effectiveModel, undefined, run_in_background, {
                agentProfileId: managedAgent?.id,
                agentProfileName: managedAgent?.name,
                agentExecutionMode: managedAgent?.executionMode as SubagentType | undefined,
                parentThreadId: subagentInfo?.threadId,
                parentMessageId: subagentInfo?.parentMessageId,
                parentToolCallId,
                // The call's own reasoning_effort wins (Discord: youngw). The
                // profile's effort only means something for the profile's own
                // model; an explicit `model` override runs at its default.
                reasoningEffort: reasoning_effort ?? (fromCaller ? undefined : managedAgent?.reasoningEffort),
                reasoningEffortFromCaller: reasoning_effort !== undefined,
                maxSteps: normalizeSubagentMaxSteps(max_steps),
            });
        }

        const crewContext = registerTaskCrewContext({
            taskId: task.id,
            threadId: subagentInfo?.threadId,
            rootMessageId: subagentInfo?.parentMessageId,
            description,
            prompt,
            agentId: managedAgent?.id || effectiveSubagentType,
            agentName: managedAgent?.name || effectiveSubagentType,
            executionMode: managedAgent?.executionMode || effectiveSubagentType,
            model: effectiveModel,
            handoff,
        });

        updateTaskMetadata(task.id, {
            agentProfileId: managedAgent?.id || task.agentProfileId,
            agentProfileName: managedAgent?.name || task.agentProfileName,
            agentExecutionMode: (managedAgent?.executionMode as SubagentType | undefined) || task.agentExecutionMode,
            missionId: crewContext.missionId,
            runId: crewContext.runId,
            handoffId: crewContext.handoffId,
            parentThreadId: subagentInfo?.threadId || task.parentThreadId,
            parentMessageId: subagentInfo?.parentMessageId || task.parentMessageId,
            parentToolCallId: parentToolCallId || task.parentToolCallId,
        });

        // If harness mode is enabled, delegate to the mission harness orchestrator
        if (handoff?.harness?.enabled) {
            // Ensure we have a mission — create one directly if crew context didn't produce one
            let harnessMissionId = crewContext.missionId;
            const harnessThreadId = subagentInfo?.threadId || task.parentThreadId || '';
            const harnessRootMessageId = subagentInfo?.parentMessageId || task.parentMessageId || '';

            // RESUME (explicit opt-in via handoff.harness.resume): if a harness mission for this
            // thread is still in-progress (exited mid-run — process restart, stop, interruption)
            // OR failed mid-plan (generator/evaluator error, sprint out of attempts), continue
            // THAT mission instead of starting a fresh one. Its plan + passed-sprint statuses
            // persist, and the harness's sprint loop already skips passed sprints, so it picks up
            // from the first unfinished sprint.
            //
            // The opt-in matters: this used to auto-resume on EVERY harness invocation in the
            // thread, so a genuinely NEW task silently inherited the previous mission's sprints
            // and could report "passed" without running anything. Only the model knows whether
            // the current turn is "continue that work" or "here's a new task" — so it must say so.
            if (handoff.harness.resume === true && databaseService.getSqlite() && harnessThreadId) {
                try {
                    const resumable = databaseService.getResumableHarnessMissionForThread(harnessThreadId);
                    if (resumable) {
                        harnessMissionId = resumable.id;
                        if (resumable.status === 'failed') {
                            // Reopen: reset the mission and its unfinished sprints so the sprint
                            // loop re-runs them (halting marked the tail 'skipped'; the failing
                            // sprint itself is 'failed' — both must go back to 'pending').
                            databaseService.updateAgentMission(resumable.id, { status: 'running' });
                            for (const sprint of databaseService.getSprintsByMissionId(resumable.id)) {
                                if (sprint.status === 'failed' || sprint.status === 'skipped') {
                                    databaseService.updateMissionSprint(sprint.id, { status: 'pending' });
                                }
                            }
                            console.log(
                                `[Task] Reopening failed harness mission ${resumable.id} for thread ${harnessThreadId} — continuing from its first unfinished sprint`
                            );
                        } else {
                            console.log(`[Task] Resuming in-progress harness mission ${resumable.id} for thread ${harnessThreadId}`);
                        }
                    }
                } catch (err) {
                    console.warn('[Task] Failed to look up resumable harness mission:', err);
                }
            }

            // Starting a FRESH mission: any 'running' harness mission left in this thread that
            // is not actually executing in-process is a stale leftover (crash/restart mid-run).
            // Mark it failed so its status is truthful — it stays resumable via the explicit
            // resume flag, but stops looking like live work.
            if (!harnessMissionId && databaseService.getSqlite() && harnessThreadId) {
                try {
                    const stale = databaseService.getResumableHarnessMissionForThread(harnessThreadId);
                    if (stale && stale.status === 'running' && !isHarnessRunning(stale.id)) {
                        databaseService.updateAgentMission(stale.id, { status: 'failed' });
                        console.log(`[Task] Marked stale running harness mission ${stale.id} as failed (new mission starting in thread ${harnessThreadId})`);
                    }
                } catch (err) {
                    console.warn('[Task] Failed to reconcile stale harness mission:', err);
                }
            }

            if (!harnessMissionId && databaseService.getSqlite() && harnessThreadId && harnessRootMessageId) {
                try {
                    const mission = databaseService.getOrCreateAgentMission({
                        threadId: harnessThreadId,
                        rootMessageId: harnessRootMessageId,
                        title: summarizeAgentCrewText(description, 72) || 'Sprint Harness Mission',
                        objective: prompt.slice(0, 480),
                    });
                    harnessMissionId = mission.id;
                } catch (err) {
                    console.warn('[Task] Failed to create harness mission directly:', err);
                }
            }

            if (!harnessMissionId) {
                // Last resort: create a detached mission with a synthetic ID
                try {
                    const mission = databaseService.getOrCreateAgentMission({
                        threadId: harnessThreadId || 'harness-' + task.id,
                        rootMessageId: harnessRootMessageId || task.id,
                        title: summarizeAgentCrewText(description, 72) || 'Sprint Harness Mission',
                        objective: prompt.slice(0, 480),
                    });
                    harnessMissionId = mission.id;
                } catch (err) {
                    console.warn('[Task] Failed to create fallback harness mission:', err);
                }
            }

            if (!harnessMissionId) {
                console.error(
                    '[Task] Harness mode requested but no mission could be created. threadId:',
                    harnessThreadId,
                    'rootMessageId:',
                    harnessRootMessageId
                );
                updateTaskResult(task.id, {
                    success: false,
                    result: '',
                    error: 'Failed to create mission for harness mode — no database or thread context available.',
                    completedAt: new Date().toISOString(),
                });
                return {
                    taskId: task.id,
                    status: 'failed',
                    error: 'Failed to create mission for harness mode — no database or thread context available.',
                    createdAt: task.createdAt,
                    updatedAt: task.updatedAt,
                    message: 'Harness mode requires a mission context but none could be created.',
                };
            }

            // Guard against duplicate parallel loops: if this mission's harness is still
            // actively running in THIS process (a prior turn that wasn't aborted), don't launch
            // a second loop over the same mission — it's already progressing.
            if (isHarnessRunning(harnessMissionId)) {
                console.log(`[Task] Harness ${harnessMissionId} is already running; not starting a duplicate loop.`);
                const existingTask = getTask(task.id) || task;
                return {
                    taskId: existingTask.id,
                    status: 'running',
                    result: 'The sprint harness for this mission is already running and will continue to completion.',
                    createdAt: existingTask.createdAt,
                    updatedAt: existingTask.updatedAt,
                    message: 'Harness already in progress for this mission.',
                };
            }

            console.log(`[Task] Harness mode activated for mission ${harnessMissionId}, awaiting completion...`);
            updateTaskStatus(task.id, 'running');
            const harnessResult = await runMissionHarness({
                missionId: harnessMissionId,
                threadId: harnessThreadId,
                rootMessageId: harnessRootMessageId,
                userBrief: prompt,
                maxIterationsPerSprint: handoff.harness.maxIterationsPerSprint,
                onStreamProgress: subagentInfo?.onStreamProgress,
                parentToolCallId,
            });

            // Persist the outcome so tasks.json reflects reality — without this the outer
            // task record stayed 'created' forever with no result/error to debug from.
            updateTaskResult(task.id, {
                success: harnessResult.success,
                result: harnessResult.result || '',
                error: harnessResult.error,
                completedAt: new Date().toISOString(),
            });

            const updatedTask = getTask(task.id) || task;
            return {
                taskId: updatedTask.id,
                status: harnessResult.success ? 'completed' : 'failed',
                result: harnessResult.result || undefined,
                error: harnessResult.error || undefined,
                createdAt: updatedTask.createdAt,
                updatedAt: updatedTask.updatedAt,
                message: harnessResult.success
                    ? 'Mission harness completed successfully.'
                    : `Mission harness failed: ${harnessResult.error || 'Unknown error'}`,
            };
        }

        // If running in background, start the agent and return immediately
        if (run_in_background) {
            const started = await executeAgentInBackgroundWithCurrentModel(task, {
                threadId: subagentInfo?.threadId,
                parentMessageId: subagentInfo?.parentMessageId,
                parentToolCallId,
                abortSignal: subagentInfo?.abortSignal,
                onActivity: subagentInfo?.onActivity,
                onStreamProgress: subagentInfo?.onStreamProgress,
            });
            return {
                taskId: task.id,
                status: started ? 'running' : 'failed',
                error: started ? undefined : 'Failed to start background agent - no model available',
                createdAt: task.createdAt,
                updatedAt: task.updatedAt,
                message: started
                    ? 'Agent started in background. If you have nothing else to do meanwhile, wait for it with TaskOutput (block: true) instead of ending your turn; the conversation resumes automatically when it finishes.'
                    : 'Failed to start background agent.',
            };
        }

        // Execute the agent and wait for its result — unless the user steers
        // the turn meanwhile: then the run moves to the background and the
        // turn answers the user (foregroundTaskPromotion.ts). A subagent's
        // own Task calls are not the turn's: they stay foreground.
        const run = executeAgentWithCurrentModel(task, {
            threadId: subagentInfo?.threadId,
            parentMessageId: subagentInfo?.parentMessageId,
            parentToolCallId,
            abortSignal: subagentInfo?.abortSignal,
            onActivity: subagentInfo?.onActivity,
            onStreamProgress: subagentInfo?.onStreamProgress,
        });
        const nested = toolHooksContext.getContext()?.sessionId?.startsWith('subagent:') === true;
        const taskId = task.id;
        const outcome = await runPromotable(nested ? undefined : subagentInfo?.threadId, taskId, run, () => promoteForegroundRun(taskId, run));
        if (outcome.promoted) {
            const promotedTask = getTask(taskId) || task;
            return {
                taskId: promotedTask.id,
                status: 'running',
                createdAt: promotedTask.createdAt,
                updatedAt: promotedTask.updatedAt,
                message: outcome.timedOut ? timeoutPromotedTaskMessage(promotedTask.id) : PROMOTED_TASK_MESSAGE,
            };
        }
        const result = outcome.value;

        // Refresh task to get updated status
        const updatedTask = getTask(task.id) || task;

        return {
            taskId: updatedTask.id,
            status: updatedTask.status,
            result: result.result || undefined,
            error: result.error || undefined,
            createdAt: updatedTask.createdAt,
            updatedAt: updatedTask.updatedAt,
            message: result.success ? 'Agent completed successfully.' : taskFailedMessage(updatedTask.id, result.error || 'Unknown error'),
        };
    },
});

/** The answer to a resume of a run still going. */
export function runningResumeMessage(taskId: string): string {
    return (
        `Agent ${taskId} is still running, so it was not resumed (resume continues an agent that has stopped). ` +
        `To tell it something now, run \`alma subagent send ${taskId} "<message>"\` with Bash: it reads the message before its next step, without stopping. ` +
        `To stop it: \`alma subagent stop ${taskId}\`. To wait for its result: TaskOutput.`
    );
}

/**
 * The failure message. A stopped run keeps its record and transcript, and
 * the message says how to continue it (native_task.go taskFailedMessage).
 */
export function taskFailedMessage(taskId: string, error: string): string {
    if (error === 'Generation stopped') {
        return `Agent failed: ${error}. The subagent was interrupted before it finished; its work so far is saved. Continue it with the Task tool and resume: "${taskId}".`;
    }
    return `Agent failed: ${error}`;
}

// go-bridge(task): a Go turn runs it (native_task.go) where host.nativeTools allows it.
tagNativeTool(taskTool, 'Task');
