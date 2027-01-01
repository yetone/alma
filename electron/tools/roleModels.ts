import { createHash } from 'node:crypto';
import { databaseService } from '../database-sqlite';
import { getAIModelByProviderId } from '../ai-model';
import { parseModelString } from '../model-utils';
import { providerRegistry } from '../plugins/providerRegistry';
import { checkAgentAgainstBoundary, checkModelAgainstBoundary } from '../projectCard';
import {
    activeRoleForAgent,
    INDEPENDENT_ADVISOR_AGENT_ID,
    MANAGED_AGENT_ROLE_AGENTS,
    type ManagedAgentRole,
    type ManagedAgentRoleModel,
} from '../../shared/lib/managedAgents';
import { getManagedAgentsSettings } from './managedAgents';
import type { TaskRecord } from './taskManager';

/**
 * Role models (Settings → Agents): while a role is on, a Task to its agent
 * runs on the model the person confirmed for it, or is refused. Nothing here
 * falls back to the conversation's model or to another provider.
 */

/**
 * Where a provider sends requests, as a digest: its type, base URL and API
 * format. Settings stores the one it showed when the person picked the model
 * (agProviderDigest in desktop-native/internal/app/settings_agents_roles.go
 * computes the same), so a provider pointed elsewhere since is noticed
 * without the URL being written into settings.
 */
export function roleProviderDigest(provider: { type: string; baseURL?: string | null; apiFormat?: string | null }): string {
    const baseURL = (provider.baseURL ?? '').trim().replace(/\/+$/, '');
    return createHash('sha256')
        .update([provider.type, baseURL, provider.apiFormat ?? ''].join('\n'))
        .digest('hex');
}

function refuse(role: ManagedAgentRole, why: string): never {
    throw new Error(
        `The "${role}" role model cannot be used: ${why} Nothing was sent to any model. ` +
            'Do not retry on another agent or model; ask the user to check Settings → Agents → Role models.'
    );
}

function modelIds(list: unknown): string[] {
    if (!Array.isArray(list)) return [];
    return list.map(m => (typeof m === 'string' ? m : (m as { id?: unknown } | null)?.id)).filter((id): id is string => typeof id === 'string' && id !== '');
}

/** Extra Body fields that only tune sampling or thinking. */
const TUNING_FIELDS = new Set([
    'temperature',
    'top_p',
    'top_k',
    'min_p',
    'typical_p',
    'presence_penalty',
    'frequency_penalty',
    'repetition_penalty',
    'seed',
    'reasoning',
    'reasoning_effort',
    'thinking',
    'enable_thinking',
    'thinking_budget',
    'verbosity',
    'service_tier',
    'chat_template_kwargs',
]);
/** The same, inside `reasoning`, `thinking` and `chat_template_kwargs`. */
const NESTED_TUNING_FIELDS = new Set([
    'type',
    'effort',
    'summary',
    'enabled',
    'exclude',
    'max_tokens',
    'budget_tokens',
    'thinking',
    'enable_thinking',
    'clear_thinking',
    'preserve_thinking',
    'thinking_budget',
    'reasoning_effort',
]);
/** Output limits: harmless for the agents, but they would lift the advisor's cap. */
const OUTPUT_LIMIT_FIELDS = new Set(['max_tokens', 'max_completion_tokens', 'max_output_tokens']);

/**
 * The first Extra Body field that could change more than tuning, or null.
 * These fields are merged over every request (model-overrides.ts) and win, so
 * `model`, `tools`, `messages` or a gateway's own routing fields would undo
 * what the role promises. Known tuning is let through; the rest is refused.
 */
export function unsafeExtraBodyField(extraBody: string | null | undefined, role: ManagedAgentRole): string | null {
    if (!extraBody) return null;
    let extra: unknown;
    try {
        extra = JSON.parse(extraBody);
    } catch {
        return null; // never merged either
    }
    if (!extra) return null;
    if (typeof extra !== 'object' || Array.isArray(extra)) return '(not an object)';
    for (const [key, value] of Object.entries(extra)) {
        if (OUTPUT_LIMIT_FIELDS.has(key) && role !== 'advise') continue;
        if (!TUNING_FIELDS.has(key)) return key;
        if (!value || typeof value !== 'object') continue;
        const nested = Object.entries(value).find(([k, v]) => !NESTED_TUNING_FIELDS.has(k) || (v !== null && typeof v === 'object'));
        if (nested) return `${key}.${nested[0]}`;
    }
    return null;
}

/** The role that owns a Task to `agentId`, if it is on. */
export function roleForAgent(agentId: string | undefined): ManagedAgentRole | undefined {
    return agentId ? activeRoleForAgent(getManagedAgentsSettings(), agentId) : undefined;
}

/**
 * The role's confirmed model, once everything it depends on still holds.
 * Throws the refusal otherwise.
 */
export async function requireRoleModel(role: ManagedAgentRole, threadId?: string | null): Promise<string> {
    const settings = getManagedAgentsSettings();
    const binding: ManagedAgentRoleModel | undefined = settings.roleModels?.[role];
    if (!binding?.enabled) refuse(role, 'the role is switched off.');
    if (!settings.enabled || !settings.subagents) refuse(role, 'agents are switched off.');
    const agentId = MANAGED_AGENT_ROLE_AGENTS[role];
    const profile = settings.profiles.find(p => p.id === agentId);
    if (role === 'advise') {
        if (profile) refuse(role, `a custom agent already uses the id "${INDEPENDENT_ADVISOR_AGENT_ID}".`);
    } else if (!profile?.enabled) {
        refuse(role, `its agent "${agentId}" is disabled.`);
    }

    const agentError = checkAgentAgainstBoundary(threadId, agentId);
    if (agentError) refuse(role, agentError);

    const { model } = binding;
    const parsed = parseModelString(model);
    if (!parsed) refuse(role, `"${model}" is not a providerId:modelId.`);
    const boundaryError = checkModelAgainstBoundary(threadId, model);
    if (boundaryError) refuse(role, boundaryError);

    let digest: string;
    // Only what is switched on for the provider: its catalogue also lists
    // models the person never enabled, or switched off since.
    let enabled: string[];
    if (providerRegistry.isPluginProvider(parsed.providerId)) {
        digest = roleProviderDigest({ type: 'plugin' });
        enabled = storedPluginModels(parsed.providerId);
    } else {
        const provider = databaseService.getProviderByIdFromDatabaseOnly(parsed.providerId);
        if (!provider) refuse(role, `provider "${parsed.providerId}" no longer exists.`);
        if (!provider.enabled) refuse(role, `provider "${provider.name}" is disabled.`);
        // An ACP agent runs its own loop with its own tools and may settle on
        // another model than the one asked for, so neither can be promised.
        if (provider.type === 'acp') refuse(role, `"${provider.name}" is an ACP agent, which picks its own tools and model.`);
        digest = roleProviderDigest(provider);
        enabled = modelIds(provider.models);
        const unsafe = unsafeExtraBodyField(provider.availableModels?.find(m => m.id === parsed.modelId)?.extraBody, role);
        if (unsafe) refuse(role, `the Extra Body of "${parsed.modelId}" sets "${unsafe}", which could change its model, tools or context.`);
    }
    if (binding.provider !== digest) refuse(role, 'its provider changed since the model was confirmed, so it has to be confirmed again.');
    if (!enabled.includes(parsed.modelId)) refuse(role, `model "${parsed.modelId}" is not enabled for its provider.`);

    const instance = await getAIModelByProviderId(parsed.providerId, parsed.modelId, { usage: false }).catch(() => null);
    if (!instance) refuse(role, `"${model}" is not available (signed out or not configured).`);
    return model;
}

function storedPluginModels(providerId: string): string[] {
    try {
        const data = databaseService.getSettings()?.settingsData;
        return data ? modelIds((JSON.parse(data) as Record<string, unknown>)[`plugin-provider-models:${providerId}`]) : [];
    } catch {
        return [];
    }
}

/** Refuses a role task whose role no longer stands as it did when the task was made. */
export async function checkRoleTask(
    task: Pick<TaskRecord, 'agentRole' | 'agentProfileId' | 'model' | 'subagentType' | 'parentThreadId'>,
    threadId?: string | null
): Promise<void> {
    const role = task.agentRole;
    if (!role) {
        if (task.subagentType === 'advisor') throw new Error('The independent advisor only runs through its role in Settings → Agents.');
        return;
    }
    const model = await requireRoleModel(role, threadId ?? task.parentThreadId);
    if (task.model !== model) refuse(role, 'its model changed since this task started. Start a new task instead of resuming this one.');
    const mismatch = task.agentProfileId !== MANAGED_AGENT_ROLE_AGENTS[role] || (role === 'advise') !== (task.subagentType === 'advisor');
    if (mismatch) refuse(role, 'the task record does not match its role.');
}

/**
 * Before an earlier task is resumed, and before its record changes: a role
 * task stays with its role, agent and model, and one made before its agent's
 * role was switched on does not slip past the role on the old model.
 */
export async function checkRoleResume(
    task: Pick<TaskRecord, 'agentRole' | 'agentProfileId' | 'model' | 'subagentType' | 'parentThreadId'>,
    call: { agentId?: string; role?: ManagedAgentRole; threadId?: string | null } = {}
): Promise<void> {
    const owner = call.role ?? roleForAgent(task.agentProfileId);
    if (task.agentRole ? call.agentId !== undefined && call.role !== task.agentRole : owner) {
        refuse(task.agentRole ?? owner!, 'the task being resumed was not started under this role. Start a new task instead.');
    }
    await checkRoleTask(task, call.threadId);
}
