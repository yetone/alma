import path from 'path';
import { checkAgentAgainstBoundary } from '../projectCard';
import { databaseService } from '../database-sqlite';
import { parseModelString } from '../model-utils';
import { getAIModelByProviderId } from '../ai-model';
import { explicitACPModel } from './explicit-acp-model';
import { resolveManagedAgentProfile, subagentsEnabled } from './managedAgents';
import { findBuiltinSubagent, findFileSubagent } from './fileSubagents';
import { requireRoleModel, roleForAgent } from './roleModels';
import {
    INDEPENDENT_ADVISOR_AGENT_ID,
    INDEPENDENT_ADVISOR_NAME,
    resolveTaskModel,
    type ManagedAgentExecutionMode,
    type ManagedAgentProfile,
    type ManagedAgentRole,
} from '../../shared/lib/managedAgents';

/** What a Task call goes on with once its inputs are resolved. */
export interface ResolvedTaskInputs {
    managedAgent: (Pick<ManagedAgentProfile, 'id' | 'name' | 'reasoningEffort'> & { executionMode: ManagedAgentExecutionMode | 'advisor' }) | null;
    subagentType: string | undefined;
    model: string | undefined;
    fromCaller: boolean;
    /** Set when a role with its own model owns the agent: the task runs on `model` or not at all. */
    role?: ManagedAgentRole;
}

export interface TaskResolveInput {
    agent_id?: string;
    subagent_type?: string;
    model?: string;
    /** The thread the project boundary is read for. */
    threadId?: string;
}

let goTaskResolve: { base: string; secret: string } | null = null;

/** go-bridge(taskresolve): the Go server resolves a Task call's inputs (see resolveTaskInputs). */
export function useGoTaskResolve(base: string, secret: string): void {
    goTaskResolve = base && secret ? { base, secret } : null;
}

type GoAnswer = {
    error?: string;
    fallback?: string;
    result?: {
        subagentType: string | null;
        model: string | null;
        fromCaller: boolean;
        managedAgent: { id: string; name: string; executionMode: string; reasoningEffort: string | null } | null;
    };
};

/**
 * A model that names a built-in subagent type (alma-guide, Explore, …) as
 * agent_id meant subagent_type: with no managed profile or custom file agent
 * by that id, the call runs as that type instead of failing with
 * "unavailable or disabled".
 */
export function builtinTypeAsAgentId<T extends { agent_id?: string; subagent_type?: string; threadId?: string }>(input: T): T {
    const id = input.agent_id;
    if (!id) return input;
    const builtin = findBuiltinSubagent(id);
    if (!builtin || resolveManagedAgentProfile(id) || findFileSubagent(id, { workspacePath: localWorkspacePathForThread(input.threadId) })) return input;
    return { ...input, agent_id: undefined, subagent_type: input.subagent_type || builtin.id };
}

/**
 * Resolves a Task call's inputs: sub-agents switched on, the managed agent
 * behind agent_id, the project boundary, the effective subagent type and
 * model, and an explicitly requested model that actually exists. Throws the
 * error the Task call fails with. Through the Go server first: POST
 * /__alma_go/task/resolve answers {"error"}, {"result"} or {"fallback"}; on a
 * fallback (or a failed request) this process resolves them.
 */
export async function resolveTaskInputs(input: TaskResolveInput): Promise<ResolvedTaskInputs> {
    input = builtinTypeAsAgentId(input);
    const role = roleForAgent(input.agent_id);
    if (role) return resolveRoleTask(role, input);
    const server = goTaskResolve;
    if (server) {
        let out: GoAnswer | null = null;
        try {
            const res = await fetch(server.base + '/__alma_go/task/resolve', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json', 'X-Alma-Go-Secret': server.secret },
                body: JSON.stringify({
                    agentId: input.agent_id,
                    subagentType: input.subagent_type,
                    model: input.model,
                    threadId: input.threadId,
                }),
            });
            if (!res.ok) throw new Error(`HTTP ${res.status}`);
            out = (await res.json()) as GoAnswer;
        } catch (err) {
            console.warn('[GoTaskResolve] bridge failed:', err instanceof Error ? err.message : err);
        }
        if (out && typeof out.error === 'string') throw new Error(out.error);
        if (out?.result && typeof out.result === 'object') {
            const r = out.result;
            const a = r.managedAgent;
            const resolved: ResolvedTaskInputs = {
                managedAgent: a
                    ? {
                          id: a.id,
                          name: a.name,
                          executionMode: a.executionMode as ManagedAgentProfile['executionMode'],
                          reasoningEffort: (a.reasoningEffort ?? undefined) as ManagedAgentProfile['reasoningEffort'],
                      }
                    : null,
                subagentType: r.subagentType ?? undefined,
                model: r.model ?? undefined,
                fromCaller: r.fromCaller === true,
            };
            logIgnoredModel(input, resolved);
            return resolved;
        }
        if (out) console.warn('[GoTaskResolve] fallback:', out.fallback);
    }
    return resolveTaskInputsLocally(input);
}

/** A Task to an agent whose role is on: the role's confirmed model, whatever `model` the call asks for. */
async function resolveRoleTask(role: ManagedAgentRole, input: TaskResolveInput): Promise<ResolvedTaskInputs> {
    if (!subagentsEnabled()) {
        throw new Error('Sub-agents are turned off in Settings → Agents. Do the work directly in this conversation.');
    }
    if (role === 'advise' && findFileSubagent(INDEPENDENT_ADVISOR_AGENT_ID, { workspacePath: localWorkspacePathForThread(input.threadId) })) {
        throw new Error(`A custom agent file already uses the id "${INDEPENDENT_ADVISOR_AGENT_ID}". Rename it, or switch the advisor role off.`);
    }
    const profile = role === 'advise' ? null : resolveManagedAgentProfile(input.agent_id);
    const agentId = profile?.id ?? input.agent_id!;
    if (role !== 'advise' && !profile) throw new Error(`Managed agent "${agentId}" is unavailable or disabled.`);
    const model = await requireRoleModel(role, input.threadId);
    const resolved: ResolvedTaskInputs = {
        managedAgent: profile
            ? {
                  id: profile.id,
                  name: profile.name,
                  executionMode: profile.executionMode,
                  // The profile's effort was picked for the profile's own model.
                  reasoningEffort: profile.model === model ? profile.reasoningEffort : undefined,
              }
            : { id: INDEPENDENT_ADVISOR_AGENT_ID, name: INDEPENDENT_ADVISOR_NAME, executionMode: 'advisor' },
        subagentType: profile ? profile.executionMode : 'advisor',
        model,
        fromCaller: false,
        role,
    };
    logIgnoredModel(input, resolved);
    return resolved;
}

function logIgnoredModel(input: TaskResolveInput, resolved: ResolvedTaskInputs): void {
    const { model } = input;
    if (model && !resolved.fromCaller && model.trim() !== resolved.model) {
        console.log(`[Task] Agent "${input.agent_id}" is pinned to "${resolved.model}"; ignoring requested model "${model}"`);
    }
}

function localWorkspacePathForThread(threadId?: string): string | null {
    if (!threadId) return null;
    try {
        const thread = databaseService.getThreadById(threadId);
        const wsId = thread?.artifactWorkspaceId || thread?.workspaceId;
        if (!wsId) return null;
        const ws = databaseService.getWorkspaceById(wsId);
        if (!ws || ws.remoteHostId || !path.isAbsolute(ws.path)) return null;
        return ws.path;
    } catch {
        return null;
    }
}

async function resolveTaskInputsLocally({ agent_id, subagent_type, model, threadId }: TaskResolveInput): Promise<ResolvedTaskInputs> {
    // Sub-agents switched off app-wide: the tool is left out of every
    // chat's tool set, and a call that still arrives (an old transcript,
    // PTC, /api/tools/invoke) is refused here.
    if (!subagentsEnabled()) {
        throw new Error('Sub-agents are turned off in Settings → Agents. Do the work directly in this conversation.');
    }
    let managedAgent: Pick<ManagedAgentProfile, 'id' | 'name' | 'executionMode' | 'reasoningEffort' | 'model'> | null = agent_id
        ? resolveManagedAgentProfile(agent_id)
        : null;
    if (agent_id && !managedAgent) {
        const custom = findFileSubagent(agent_id, { workspacePath: localWorkspacePathForThread(threadId) });
        if (custom) {
            managedAgent = {
                id: custom.name,
                name: custom.name,
                executionMode: 'general-purpose',
                reasoningEffort: undefined,
                model: undefined,
            };
        }
    }
    if (agent_id && !managedAgent) {
        throw new Error(`Managed agent "${agent_id}" is unavailable or disabled.`);
    }

    // Project boundary ("仅限使用"): a restricted project only delegates to
    // its allow-listed agents; subagents launching sub-subagents inherit
    // the same check because they resolve the same thread context.
    if (agent_id) {
        const boundaryError = checkAgentAgainstBoundary(threadId, agent_id);
        if (boundaryError) throw new Error(boundaryError);
    }

    const effectiveSubagentType = managedAgent?.executionMode || subagent_type;
    const { model: effectiveModel, fromCaller } = resolveTaskModel(model, managedAgent?.model);
    const resolved: ResolvedTaskInputs = {
        managedAgent,
        subagentType: effectiveSubagentType,
        model: effectiveModel,
        fromCaller,
    };
    logIgnoredModel({ agent_id, model }, resolved);

    // An explicitly requested model is checked here, so the task record and the executor
    // agree on which model runs: one that does not resolve is dropped for the conversation's.
    // An enabled ACP provider's is no language model but an agent that takes the whole task.
    if (
        fromCaller &&
        effectiveModel &&
        !explicitACPModel(effectiveModel, id => databaseService.getProviderByIdFromDatabaseOnly(id))
    ) {
        const parsed = parseModelString(effectiveModel);
        const resolvedModel = parsed
            ? await getAIModelByProviderId(parsed.providerId, parsed.modelId).catch(error => {
                  console.warn(`[Task] Failed to resolve explicitly requested model "${model}":`, error);
                  return null;
              })
            : null;
        if (!resolvedModel) {
            // The calling model picked a model the person never set up (an invented
            // "gpt-6.1-sol", a bare id): it is only a cost hint, so the agent runs on the
            // conversation's model rather than the whole delegation failing (Discord: Lifesign).
            console.warn(`[Task] Requested model "${model}" is not available; inheriting the conversation model`);
            return { ...resolved, model: undefined, fromCaller: false };
        }
    }
    return resolved;
}
