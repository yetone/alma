export type ManagedAgentExecutionMode = 'general-purpose' | 'statusline-setup' | 'Explore' | 'Plan' | 'alma-guide' | 'alma-operator' | 'coder';

export type ManagedAgentCategory = 'design' | 'product' | 'engineering' | 'research' | 'operations' | 'custom';

/** Mirrors ReasoningEffort in electron/database-schema.ts (kept local: this file is shared by both processes). */
export type ManagedAgentReasoningEffort = 'off' | 'low' | 'medium' | 'high' | 'xhigh' | 'max' | 'ultra' | 'persistent';
export type SubagentFastMode = 'inherit' | 'on' | 'off';
const MANAGED_AGENT_REASONING_EFFORTS: readonly ManagedAgentReasoningEffort[] = ['off', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent'];

export interface ManagedAgentProfile {
    id: string;
    name: string;
    category: ManagedAgentCategory;
    executionMode: ManagedAgentExecutionMode;
    enabled: boolean;
    builtIn: boolean;
    color: string;
    summary: string;
    focus: string[];
    delegatesTo: string[];
    prompt: string;
    model?: string;
    /**
     * Reasoning effort for `model`. Unset = the provider's default (the subagent
     * used to always run there, so a profile pinned to a different model had no
     * way to pick its thinking level).
     */
    reasoningEffort?: ManagedAgentReasoningEffort;
    /**
     * Fast (priority tier) for this agent alone. Unset = the global
     * "Fast for subagents" setting decides.
     */
    fastMode?: Exclude<SubagentFastMode, 'inherit'>;
}

/**
 * The five uses a person can give a model of its own (Settings → Agents →
 * Role models). Four are existing managed agents; `advise` is an agent of its
 * own that exists only while its role is on.
 */
export type ManagedAgentRole = 'advise' | 'research' | 'implement' | 'analyze' | 'review';

export const INDEPENDENT_ADVISOR_AGENT_ID = 'independent-advisor';
export const INDEPENDENT_ADVISOR_NAME = 'Independent Advisor';

/** Each role's agent_id, in the order Settings lists them. */
export const MANAGED_AGENT_ROLE_AGENTS: Readonly<Record<ManagedAgentRole, string>> = {
    advise: INDEPENDENT_ADVISOR_AGENT_ID,
    research: 'researcher',
    implement: 'developer',
    analyze: 'planner',
    review: 'evaluator',
};

/**
 * A role's model as the person confirmed it. While `enabled`, a Task to the
 * role's agent runs on exactly this model or is refused: it never falls back
 * (electron/tools/roleModels.ts).
 */
export interface ManagedAgentRoleModel {
    /** "providerId:modelId" */
    model: string;
    enabled: boolean;
    /** Digest of where the provider pointed when it was confirmed; '' = not confirmed. */
    provider: string;
}

export interface AgentOrchestrationSettings {
    enabled: boolean;
    allowSubagentDelegation: boolean;
    /**
     * Fast (priority tier) for subagents: follow the parent chat's choice, or pin
     * it on or off so a Fast chat does not bill every subagent at the fast rate.
     */
    subagentFastMode: SubagentFastMode;
    /**
     * How many steps (model calls) one sub-agent run may take. The last one
     * is reserved for its report; from the last fifth on it is told how many
     * are left (electron/tools/emptySubagentResult.ts budgetStep). A Task
     * call's max_steps overrides it for that run.
     */
    subagentMaxSteps: number;
    /**
     * Sub-agents in every chat. Off takes the Task tool away from the model
     * server-side (electron/tools/managedAgents.ts withoutSubagents) and
     * refuses a Task call that still arrives.
     */
    subagents: boolean;
    profiles: ManagedAgentProfile[];
    /** Only the roles that have a model; absent when none has. */
    roleModels?: Partial<Record<ManagedAgentRole, ManagedAgentRoleModel>>;
}

export const MANAGED_AGENT_EXECUTION_MODE_META: Record<ManagedAgentExecutionMode, { label: string; description: string }> = {
    'general-purpose': {
        label: 'Generalist',
        description: 'Balanced research and execution across files, shell, and the web.',
    },
    'statusline-setup': {
        label: 'Statusline Setup',
        description: 'Narrow editor configuration specialist for statusline changes.',
    },
    Explore: {
        label: 'Explore',
        description: 'Fast codebase search and structure discovery.',
    },
    Plan: {
        label: 'Plan',
        description: 'Architecture and rollout planning for multi-step work.',
    },
    'alma-guide': {
        label: 'Alma Guide',
        description: 'Documentation-focused helper for Alma usage and capabilities.',
    },
    'alma-operator': {
        label: 'Operator',
        description: 'Runtime configuration and provider operations through Alma APIs.',
    },
    coder: {
        label: 'Coder',
        description: 'Implementation-heavy work: code changes, fixes, verification.',
    },
};

export const MANAGED_AGENT_CATEGORY_META: Record<ManagedAgentCategory, { label: string; tone: string }> = {
    design: {
        label: 'Design',
        tone: 'Interface direction and user-facing polish.',
    },
    product: {
        label: 'Product',
        tone: 'Scope, requirements, and orchestration decisions.',
    },
    engineering: {
        label: 'Engineering',
        tone: 'Implementation, refactors, and technical delivery.',
    },
    research: {
        label: 'Research',
        tone: 'Evidence gathering, synthesis, and comparison work.',
    },
    operations: {
        label: 'Operations',
        tone: 'Configuration, systems hygiene, and runtime actions.',
    },
    custom: {
        label: 'Custom',
        tone: 'Specialist profile defined by the user.',
    },
};

export const DEFAULT_MANAGED_AGENT_PROFILES: ManagedAgentProfile[] = [
    {
        id: 'designer',
        name: 'Designer',
        category: 'design',
        executionMode: 'general-purpose',
        enabled: true,
        builtIn: true,
        color: '#c4683b',
        summary: 'Shapes flows, interaction details, and visual direction before code lands.',
        focus: ['user journeys', 'layout direction', 'microcopy', 'interaction critique'],
        delegatesTo: ['researcher', 'developer'],
        prompt: "Act as Alma's product designer. Produce clear interaction recommendations, UI structure, naming, copy, and visual direction. Challenge weak UX assumptions. When implementation is needed, delegate to Developer instead of writing production code yourself.",
    },
    {
        id: 'product-manager',
        name: 'Product Manager',
        category: 'product',
        executionMode: 'Plan',
        enabled: true,
        builtIn: true,
        color: '#5675d6',
        summary: 'Breaks goals into requirements, rollout slices, and accountable handoffs.',
        focus: ['requirements framing', 'scope control', 'roadmapping', 'acceptance criteria'],
        delegatesTo: ['researcher', 'designer', 'developer', 'operator'],
        prompt: "Act as Alma's product manager. Turn vague asks into precise outcomes, success criteria, edge cases, sequencing, and owner-specific handoffs. Keep the team aligned on what ships now versus later.",
    },
    {
        id: 'developer',
        name: 'Developer',
        category: 'engineering',
        executionMode: 'coder',
        enabled: true,
        builtIn: true,
        color: '#2f8f74',
        summary: 'Implements changes, validates them, and keeps technical debt contained.',
        focus: ['feature delivery', 'bug fixing', 'refactoring', 'verification'],
        delegatesTo: ['researcher', 'operator'],
        prompt: "Act as Alma's software engineer. Read the codebase carefully, make targeted changes, verify behavior, and explain concrete tradeoffs. Ask other specialists for input when design, product, or research depth is needed.",
    },
    {
        id: 'researcher',
        name: 'Researcher',
        category: 'research',
        executionMode: 'general-purpose',
        enabled: true,
        builtIn: true,
        color: '#8d54bf',
        summary: 'Finds the facts, compares options, and hands back usable evidence.',
        focus: ['background research', 'competitive scans', 'codebase reconnaissance', 'decision support'],
        delegatesTo: ['product-manager', 'designer', 'developer'],
        prompt: "Act as Alma's researcher. Gather evidence, compare approaches, and summarize the important constraints and opportunities. Prefer grounded findings over speculation. Delegate implementation or final product decisions when appropriate.",
    },
    {
        id: 'operator',
        name: 'Operator',
        category: 'operations',
        executionMode: 'alma-operator',
        enabled: true,
        builtIn: true,
        color: '#6a748b',
        summary: 'Owns runtime configuration, provider wiring, and operational follow-through.',
        focus: ['settings changes', 'provider setup', 'environment coordination', 'release hygiene'],
        delegatesTo: ['developer', 'product-manager'],
        prompt: "Act as Alma's operator. Manage runtime configuration, providers, and environment-level actions safely. Use the documented APIs, preserve working settings, and coordinate with Product Manager or Developer if a requested change requires broader product or code work.",
    },
    {
        id: 'planner',
        name: 'Planner',
        category: 'product',
        executionMode: 'Plan',
        enabled: true,
        builtIn: true,
        color: '#e5a83b',
        summary: 'Expands briefs into detailed product specs with sprint plans.',
        focus: ['product specification', 'sprint planning', 'acceptance criteria', 'technical design'],
        delegatesTo: [],
        prompt: "Act as Alma's strategic planner. Take the user's brief and expand it into a comprehensive product specification. Break work into sprints with clear scope boundaries. Focus on product context and high-level technical design, not implementation details. Output a structured spec with numbered sprints, each with a title, description, and scope boundary.",
    },
    {
        id: 'evaluator',
        name: 'Evaluator',
        category: 'engineering',
        executionMode: 'general-purpose',
        enabled: true,
        builtIn: true,
        color: '#d94f4f',
        summary: 'Tests and grades sprint deliverables against acceptance contracts.',
        focus: ['acceptance testing', 'quality verification', 'structured grading', 'constructive feedback'],
        delegatesTo: [],
        prompt: "Act as Alma's quality evaluator. You receive sprint contracts with concrete acceptance criteria and the generator's deliverables. Test each criterion rigorously using the available tools. Produce structured grades with evidence for each criterion. Be constructively critical — your job is to catch what the generator missed, not to praise. You must run at least one verification command per criterion. Empty evidence means automatic fail.",
    },
];

function cloneProfile(profile: ManagedAgentProfile): ManagedAgentProfile {
    return {
        ...profile,
        focus: [...profile.focus],
        delegatesTo: [...profile.delegatesTo],
    };
}

function normalizeString(value: unknown, fallback: string): string {
    return typeof value === 'string' && value.trim() ? value.trim() : fallback;
}

function normalizeOptionalString(value: unknown): string | undefined {
    return typeof value === 'string' && value.trim() ? value.trim() : undefined;
}

function normalizeStringArray(value: unknown): string[] {
    if (!Array.isArray(value)) {
        return [];
    }

    const next: string[] = [];
    const seen = new Set<string>();
    for (const item of value) {
        if (typeof item !== 'string') continue;
        const trimmed = item.trim();
        if (!trimmed || seen.has(trimmed)) continue;
        seen.add(trimmed);
        next.push(trimmed);
    }
    return next;
}

/** Deterministic djb2 hash → base36, for ids of names with no ASCII at all. */
function stableIdHash(input: string): string {
    let hash = 5381;
    for (let i = 0; i < input.length; i++) {
        hash = ((hash << 5) + hash + input.charCodeAt(i)) >>> 0;
    }
    return hash.toString(36);
}

/**
 * THE canonical agent-id rule. Every id an agent is stored, listed, referenced
 * (alma://agent/<id>) or Task-invoked under comes from this function — the CLI
 * (bin/alma `agent create`) mirrors it and the settings write path normalizes
 * through it, so all views agree. Non-ASCII (e.g. CJK) name parts are dropped;
 * a name with NO ASCII gets a STABLE content-hashed id — the old positional
 * `custom-agent-N` fallback changed whenever profiles reordered, silently
 * breaking existing references.
 */
/**
 * Model a Task call actually runs on. A model the user pinned on the agent
 * wins over one the calling model guessed in the Task arguments: the caller
 * can't see the pin, so it invents ids (`gpt-5.1`) that override the user's
 * choice — and the profile's reasoningEffort only makes sense for the pinned
 * model. Returns the requested model only when nothing is pinned.
 */
export function resolveTaskModel(requested: string | undefined, pinned: string | undefined): { model: string | undefined; fromCaller: boolean } {
    const pin = pinned?.trim();
    if (pin) return { model: pin, fromCaller: false };
    const req = requested?.trim();
    return req ? { model: req, fromCaller: true } : { model: undefined, fromCaller: false };
}

export function normalizeAgentId(input: string, fallback: string): string {
    const trimmed = input.trim();
    const normalized = trimmed
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '-')
        .replace(/^-+|-+$/g, '');

    if (normalized) return normalized;
    if (trimmed) return `agent-${stableIdHash(trimmed)}`;
    return fallback;
}

function buildDefaultProfileMap(): Map<string, ManagedAgentProfile> {
    return new Map(DEFAULT_MANAGED_AGENT_PROFILES.map(profile => [profile.id, profile]));
}

function normalizeProfile(profile: Partial<ManagedAgentProfile>, fallbackIndex: number, defaults: Map<string, ManagedAgentProfile>): ManagedAgentProfile {
    const requestedId = typeof profile.id === 'string' ? profile.id : '';
    const matchedDefault = requestedId ? defaults.get(requestedId) : undefined;
    const fallbackId = matchedDefault?.id || `custom-agent-${fallbackIndex + 1}`;
    const id = normalizeAgentId(requestedId || profile.name || fallbackId, fallbackId);
    const defaultProfile = matchedDefault ?? defaults.get(id);

    const mergedFocus = normalizeStringArray(profile.focus);
    const mergedDelegatesTo = normalizeStringArray(profile.delegatesTo).filter(targetId => targetId !== id);

    return {
        id,
        name: normalizeString(profile.name, defaultProfile?.name || formatManagedAgentName(id)),
        category: (profile.category as ManagedAgentCategory) || defaultProfile?.category || 'custom',
        executionMode: (profile.executionMode as ManagedAgentExecutionMode) || defaultProfile?.executionMode || 'general-purpose',
        enabled: typeof profile.enabled === 'boolean' ? profile.enabled : (defaultProfile?.enabled ?? true),
        builtIn: defaultProfile?.builtIn ?? Boolean(profile.builtIn),
        color: normalizeString(profile.color, defaultProfile?.color || '#6c7a89'),
        summary: normalizeString(profile.summary, defaultProfile?.summary || 'Specialist agent managed by Alma.'),
        focus: mergedFocus.length > 0 ? mergedFocus : [...(defaultProfile?.focus || [])],
        delegatesTo: mergedDelegatesTo.length > 0 ? mergedDelegatesTo : [...(defaultProfile?.delegatesTo || [])],
        prompt: normalizeString(
            profile.prompt,
            defaultProfile?.prompt || 'Act as a focused specialist and collaborate with the rest of the crew when the task spans multiple disciplines.'
        ),
        model: normalizeOptionalString(profile.model) ?? defaultProfile?.model,
        reasoningEffort: normalizeReasoningEffort(profile.reasoningEffort) ?? defaultProfile?.reasoningEffort,
        fastMode: profile.fastMode === 'on' || profile.fastMode === 'off' ? profile.fastMode : undefined,
    };
}

function normalizeReasoningEffort(value: unknown): ManagedAgentReasoningEffort | undefined {
    return typeof value === 'string' && (MANAGED_AGENT_REASONING_EFFORTS as readonly string[]).includes(value)
        ? (value as ManagedAgentReasoningEffort)
        : undefined;
}

function sortProfiles(profiles: ManagedAgentProfile[]): ManagedAgentProfile[] {
    const defaultOrder = DEFAULT_MANAGED_AGENT_PROFILES.map(profile => profile.id);
    const defaultRank = new Map(defaultOrder.map((id, index) => [id, index]));

    return [...profiles].sort((left, right) => {
        const leftRank = defaultRank.get(left.id);
        const rightRank = defaultRank.get(right.id);

        if (leftRank !== undefined && rightRank !== undefined) {
            return leftRank - rightRank;
        }

        if (leftRank !== undefined) return -1;
        if (rightRank !== undefined) return 1;

        return left.name.localeCompare(right.name);
    });
}

export const DEFAULT_SUBAGENT_MAX_STEPS = 100;
export const MIN_SUBAGENT_MAX_STEPS = 10;
export const MAX_SUBAGENT_MAX_STEPS = 500;

/**
 * A step budget as a whole number in [MIN, MAX]; a string of digits counts
 * (models and the CLI send numbers as text). Anything else is undefined so
 * the caller falls back to the next source.
 */
export function normalizeSubagentMaxSteps(value: unknown): number | undefined {
    const n = typeof value === 'number' ? value : typeof value === 'string' && /^\s*\d+\s*$/.test(value) ? Number(value) : NaN;
    if (!Number.isFinite(n)) return undefined;
    return Math.min(MAX_SUBAGENT_MAX_STEPS, Math.max(MIN_SUBAGENT_MAX_STEPS, Math.round(n)));
}

export function createDefaultManagedAgentsSettings(): AgentOrchestrationSettings {
    return {
        enabled: true,
        allowSubagentDelegation: true,
        subagentFastMode: 'inherit',
        subagentMaxSteps: DEFAULT_SUBAGENT_MAX_STEPS,
        subagents: true,
        profiles: DEFAULT_MANAGED_AGENT_PROFILES.map(cloneProfile),
    };
}

/** The stored role models, junk dropped; undefined when no role has one. */
function normalizeRoleModels(input: unknown): AgentOrchestrationSettings['roleModels'] {
    if (!input || typeof input !== 'object' || Array.isArray(input)) return undefined;
    const out: NonNullable<AgentOrchestrationSettings['roleModels']> = {};
    for (const role of Object.keys(MANAGED_AGENT_ROLE_AGENTS) as ManagedAgentRole[]) {
        const raw = (input as Record<string, unknown>)[role];
        if (!raw || typeof raw !== 'object') continue;
        const { model, enabled, provider } = raw as Record<string, unknown>;
        if (typeof model !== 'string' || !model.trim()) continue;
        out[role] = { model: model.trim(), enabled: enabled === true, provider: typeof provider === 'string' ? provider : '' };
    }
    return Object.keys(out).length > 0 ? out : undefined;
}

export function normalizeManagedAgentsSettings(
    input?: (Partial<Omit<AgentOrchestrationSettings, 'profiles'>> & { profiles?: Partial<ManagedAgentProfile>[] }) | null
): AgentOrchestrationSettings {
    const defaults = buildDefaultProfileMap();
    const rawProfiles = Array.isArray(input?.profiles) && input?.profiles.length > 0 ? input.profiles : DEFAULT_MANAGED_AGENT_PROFILES;
    const normalizedProfiles = rawProfiles.map((profile, index) => normalizeProfile(profile, index, defaults));

    // Distinct profiles can collapse onto one id after normalization (two
    // names differing only in their non-ASCII parts). Ids must stay unique —
    // suffix later collisions deterministically instead of shadowing.
    const usedIds = new Set<string>();
    for (const profile of normalizedProfiles) {
        if (!usedIds.has(profile.id)) {
            usedIds.add(profile.id);
            continue;
        }
        let suffix = 2;
        while (usedIds.has(`${profile.id}-${suffix}`)) suffix++;
        profile.id = `${profile.id}-${suffix}`;
        usedIds.add(profile.id);
    }

    const existingIds = new Set(normalizedProfiles.map(profile => profile.id));
    for (const defaultProfile of DEFAULT_MANAGED_AGENT_PROFILES) {
        if (!existingIds.has(defaultProfile.id)) {
            normalizedProfiles.push(cloneProfile(defaultProfile));
        }
    }

    const roleModels = normalizeRoleModels(input?.roleModels);

    return {
        enabled: typeof input?.enabled === 'boolean' ? input.enabled : true,
        allowSubagentDelegation: typeof input?.allowSubagentDelegation === 'boolean' ? input.allowSubagentDelegation : true,
        subagentFastMode: input?.subagentFastMode === 'on' || input?.subagentFastMode === 'off' ? input.subagentFastMode : 'inherit',
        subagentMaxSteps: normalizeSubagentMaxSteps(input?.subagentMaxSteps) ?? DEFAULT_SUBAGENT_MAX_STEPS,
        subagents: typeof input?.subagents === 'boolean' ? input.subagents : true,
        profiles: sortProfiles(normalizedProfiles),
        ...(roleModels ? { roleModels } : {}),
    };
}

/** The tools that start a sub-agent. */
export const SUBAGENT_TOOL_KEYS: readonly string[] = ['Task'];

/**
 * The tool map without the sub-agent tools when sub-agents are switched off
 * (settings.agents.subagents). TaskOutput stays: it also reads background
 * shells.
 */
export function dropSubagentTools<T>(tools: Record<string, T>, subagents: boolean): Record<string, T> {
    if (subagents || !SUBAGENT_TOOL_KEYS.some(key => key in tools)) return tools;
    const out = { ...tools };
    for (const key of SUBAGENT_TOOL_KEYS) delete out[key];
    return out;
}

export function createCustomManagedAgentProfile(seed?: string): ManagedAgentProfile {
    const normalizedSeed = normalizeAgentId(seed || `custom-${Date.now().toString(36)}`, `custom-${Date.now().toString(36)}`);

    return {
        id: normalizedSeed,
        name: 'Custom Agent',
        category: 'custom',
        executionMode: 'general-purpose',
        enabled: true,
        builtIn: false,
        color: '#7a7f96',
        summary: 'Custom specialist profile for a workflow Alma does not ship by default.',
        focus: ['specialized workflow'],
        delegatesTo: [],
        prompt: 'Act as a focused specialist for this custom workflow. Clarify your scope, do the work that belongs to your lane, and delegate when a different specialty is a better fit.',
    };
}

export function getManagedAgentById(settings: AgentOrchestrationSettings | undefined, agentId: string): ManagedAgentProfile | undefined {
    if (!settings) {
        return undefined;
    }

    const exact = settings.profiles.find(profile => profile.id === agentId);
    if (exact) return exact;

    // Forgiving lookup: accept un-normalized spellings (old CLI output echoed
    // CJK-bearing ids like "中文名-d039", whose canonical form is "d039") so
    // ids users copied from earlier versions keep working.
    const canonical = normalizeAgentId(agentId, '');
    if (canonical && canonical !== agentId) {
        return settings.profiles.find(profile => profile.id === canonical);
    }
    return undefined;
}

export function formatManagedAgentName(agentId: string): string {
    const fallback = agentId
        .split(/[-_]/g)
        .filter(Boolean)
        .map(part => part.charAt(0).toUpperCase() + part.slice(1))
        .join(' ');

    return fallback || 'Agent';
}

export function parseAgentLines(value: string): string[] {
    return value
        .split('\n')
        .map(line => line.trim())
        .filter(Boolean);
}

export function formatAgentLines(values: string[]): string {
    return values.join('\n');
}

/** Mirrored by server-go/internal/settings/agentprompt.go. */
const INDEPENDENT_ADVISOR_CATALOG_ENTRY = [
    `- ${INDEPENDENT_ADVISOR_AGENT_ID}: ${INDEPENDENT_ADVISOR_NAME}`,
    '  mode: advisor',
    '  mission: Gives a second opinion from a separate model. It has no tools and sees only this prompt and handoff: include everything it needs.',
    '  focus: independent judgement',
    '  delegates to: none',
].join('\n');

/** The advisor is offered: its role is on and no agent of the person's own has its id. */
function independentAdvisorOn(settings: AgentOrchestrationSettings): boolean {
    return settings.roleModels?.advise?.enabled === true && !settings.profiles.some(profile => profile.id === INDEPENDENT_ADVISOR_AGENT_ID);
}

/** The role whose model a Task to `agentId` must run on; undefined when that role is off or has none. */
export function activeRoleForAgent(settings: AgentOrchestrationSettings, agentId: string | undefined): ManagedAgentRole | undefined {
    if (!agentId) return undefined;
    const id = getManagedAgentById(settings, agentId)?.id ?? normalizeAgentId(agentId, '');
    return (Object.keys(MANAGED_AGENT_ROLE_AGENTS) as ManagedAgentRole[]).find(
        role => MANAGED_AGENT_ROLE_AGENTS[role] === id && settings.roleModels?.[role]?.enabled === true
    );
}

export function buildManagedAgentCatalog(settings: AgentOrchestrationSettings, currentAgentId?: string): string {
    const activeProfiles = settings.profiles.filter(profile => profile.enabled);
    const advisor = independentAdvisorOn(settings);
    if (!settings.enabled || (activeProfiles.length === 0 && !advisor)) {
        return '';
    }

    const lines = activeProfiles.map(profile => {
        const focus = profile.focus.length > 0 ? profile.focus.join(', ') : 'general problem solving';
        const delegationTargets =
            profile.delegatesTo.length > 0
                ? profile.delegatesTo.map(targetId => getManagedAgentById(settings, targetId)?.name || formatManagedAgentName(targetId)).join(', ')
                : 'none';

        const suffix = profile.id === currentAgentId ? ' (this is you)' : '';

        return [
            `- ${profile.id}: ${profile.name}${suffix}`,
            `  mode: ${profile.executionMode}`,
            `  mission: ${profile.summary}`,
            `  focus: ${focus}`,
            `  delegates to: ${delegationTargets}`,
        ].join('\n');
    });
    if (advisor) lines.push(INDEPENDENT_ADVISOR_CATALOG_ENTRY);

    return [
        'Managed specialist agents available in Alma:',
        ...lines,
        'When using the Task tool, prefer agent_id for these specialists instead of falling back to a generic subagent_type.',
    ].join('\n');
}

export function buildManagedAgentSystemPrompt(profile: ManagedAgentProfile, settings: AgentOrchestrationSettings): string {
    const focusLines = profile.focus.length > 0 ? profile.focus.map(item => `- ${item}`).join('\n') : '- Keep the task inside your specialist lane.';
    const delegationLines =
        profile.delegatesTo.length > 0
            ? profile.delegatesTo
                  .map(targetId => {
                      const target = getManagedAgentById(settings, targetId);
                      const targetName = target?.name || formatManagedAgentName(targetId);
                      return `- ${targetId}: ${targetName}`;
                  })
                  .join('\n')
            : '- No specialist handoff targets configured.';

    return [
        `You are operating as Alma's managed specialist agent "${profile.name}" (id: ${profile.id}).`,
        `Stay accountable for this role's lane: ${profile.summary}`,
        '',
        'Primary focus areas:',
        focusLines,
        '',
        'Role brief:',
        profile.prompt,
        '',
        'Specialist handoff targets:',
        delegationLines,
        '',
        'If the work crosses into another specialty, delegate deliberately instead of trying to do every discipline yourself.',
    ].join('\n');
}
