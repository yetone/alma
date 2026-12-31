/**
 * ACP agent capability profiles (go-bridge: server-go/internal/agentprofile).
 *
 * Alma used to treat every ACP agent as a thin provider whose context,
 * prompt and skills it should manage itself. An agent runtime such as DeepSeek
 * Harness (DSH) owns its own session context, skill discovery, MCP tools and
 * memory; forcing Alma's auto-compaction, full skills catalogue and whole-thread
 * flatten replay onto it duplicates work and loses its own session. The profile
 * layer declares what an agent runtime can do, at startup/profile definition,
 * so prepare/skills/compaction/replay/keepalive read one table instead of
 * scattering `command === 'dsh'` checks.
 */
import { isDshCommand } from './acp-launch';

export type AgentReplayMode = 'bounded' | 'thin-handoff';

export interface AgentCapabilityProfile {
    /** Stable id, also the key a future config/profile override can target. */
    id: string;
    /** The agent keeps its own conversation context (not Alma's flattened history). */
    ownsContext: boolean;
    /** Alma hands a thin task envelope instead of its full persona/prompt/skills. */
    thinPrompt: boolean;
    /** The agent reports per-step billed usage (input/output/cache/thought) in PromptResponse. */
    reportsBilledUsage: boolean;
    /** The agent reports context occupancy (`usage_update.used/size`). */
    reportsContextUsage: boolean;
    /** The agent advertises its model catalog / context window. */
    reportsModelCatalog: boolean;
    /** A reaped agent session can be resumed/loaded instead of replayed from scratch. */
    resumable: boolean;
    /** Worth keeping warm past the generic idle TTL (long-lived work session). */
    longLived: boolean;
    /** Default idle TTL when no global/per-provider setting overrides it. */
    idleTtlMs: number;
    /** Alma may run its auto-compaction (summary) on this agent's threads. */
    autoCompact: boolean;
    /** Accumulate auto-selected skills from thread history (bounded window). */
    autoSkillAccumulation: boolean;
    /** Inject Alma's <available_skills>/<other_skills> catalog and Skill tool. */
    skillInjection: boolean;
    /** Inject Alma's automatic memory retrieval into the turn. */
    memoryInjection: boolean;
    /** How a fresh agent session receives the thread history. */
    replay: AgentReplayMode;
    /** Automated triggers should be digested/routed before waking a long session. */
    triggerIsolation: boolean;
    /** The agent exposes its own compact command / compaction events. */
    supportsNativeCompact: boolean;
}

/** Existing behaviour for ACP agents that keep Alma's current treatment. */
export const ACP_LEGACY_PROFILE: AgentCapabilityProfile = {
    id: 'acp',
    ownsContext: false,
    thinPrompt: false,
    reportsBilledUsage: true,
    reportsContextUsage: true,
    reportsModelCatalog: false,
    resumable: true,
    longLived: false,
    idleTtlMs: 10 * 60_000,
    autoCompact: true,
    autoSkillAccumulation: true,
    skillInjection: true,
    memoryInjection: true,
    replay: 'bounded',
    triggerIsolation: false,
    supportsNativeCompact: false,
};

/**
 * DeepSeek Harness: an independent agent runtime. Its ACP session owns context
 * and discovery; it reports occupancy (`usage_update.used/size`) and, through
 * its own interface, should report billed usage/model catalog. Alma therefore
 * skips auto-compaction, skill/memory injection, and replaces a fresh
 * session's flatten replay with a thin handoff; keep it warm for an hour.
 */
export const DSH_CAPABILITY_PROFILE: AgentCapabilityProfile = {
    id: 'dsh',
    ownsContext: true,
    thinPrompt: true,
    reportsBilledUsage: false,
    reportsContextUsage: true,
    reportsModelCatalog: true,
    resumable: true,
    longLived: true,
    idleTtlMs: 60 * 60_000,
    autoCompact: false,
    autoSkillAccumulation: false,
    skillInjection: false,
    memoryInjection: false,
    replay: 'thin-handoff',
    triggerIsolation: true,
    supportsNativeCompact: true,
};

export interface AgentProfileLookup {
    command?: string | null;
    acpCommand?: string | null;
    args?: readonly string[] | null;
}

const PROFILE_BY_ID: Record<string, AgentCapabilityProfile> = {
    acp: ACP_LEGACY_PROFILE,
    dsh: DSH_CAPABILITY_PROFILE,
};

/** Whether these command/args identify a DSH ACP agent. */
export function isDshAgent(input: AgentProfileLookup | null | undefined): boolean {
    if (!input) return false;
    return isDshCommand(input.command ?? '') || isDshCommand(input.acpCommand ?? '');
}

/**
 * The profile of an agent, by its configured command (provider.acpCommand or
 * session config command). Startup/config code can pass overrides (profile
 * fields) for a custom deployment without scattering checks in the turn code.
 */
export function agentCapabilityProfileFor(
    input: AgentProfileLookup | null | undefined,
    overrides?: Partial<AgentCapabilityProfile> | null
): AgentCapabilityProfile {
    const base = isDshAgent(input) ? DSH_CAPABILITY_PROFILE : ACP_LEGACY_PROFILE;
    if (!overrides) return base;
    // Never let an override silently rename the base id.
    return { ...base, ...overrides, id: base.id };
}

/** Look up a profile by id (for profile/config layers and tests). */
export function agentCapabilityProfileById(id: string): AgentCapabilityProfile | undefined {
    return PROFILE_BY_ID[id];
}

/** The bare ACP command of a database provider (acpCommand), or ''. */
export function providerAcpCommand(provider: { acpCommand?: string | null } | null | undefined): string {
    return provider?.acpCommand ?? '';
}

/**
 * The thin task envelope handed to a thin-prompt agent (DSH) instead of Alma's
 * full persona, skill catalogue, guide and channel instructions. The current
 * user message, referenced objects and attachments still reach the agent via
 * the turn's messages; the project card keeps goals and boundaries visible.
 * go-bridge: server-go/internal/agentprofile.ThinSystemPrompt.
 */
export function thinAgentSystemPrompt(
    profile: AgentCapabilityProfile,
    input: { title?: string | null; projectContext?: string | null }
): string {
    const name = profile.id === 'dsh' ? 'DeepSeek Harness' : 'an autonomous ACP agent';
    const title = input.title?.trim();
    const lines = [
        `You are ${name} running in an Alma thread${title ? ` "${title}"` : ''}.`,
        '',
        'Work from the current user message and the references or attachments it carries. Your own session owns its context: use your own skills, MCP tools and memory discovery; Alma does not inject its skill catalogue, summaries or memory here.',
        '',
        'If a decision only the user can make, ask it and stop. When finished, report what you ran, what that showed, and anything still open.',
    ];
    const project = input.projectContext?.trim();
    if (project) {
        const bounded = project.length > 4_000 ? `${project.slice(0, 3_999)}…` : project;
        lines.push('', `<project_context>\n${bounded}\n</project_context>`);
    }
    return lines.join('\n');
}
