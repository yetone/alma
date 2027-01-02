/**
 * Tool / effort settings an automated turn borrows from the thread's last
 * interactive turn.
 *
 * The renderer sends the thread's tool selection, enabled MCP servers, reasoning
 * effort and fast mode with every message it submits. Turns the server starts on
 * its own — a background task finishing while the thread is idle, a steering
 * follow-up, a /loop iteration, a /goal opening turn — carry none of that. Left
 * empty, such a turn ran with only the always-on tools, so its request sent a
 * different tool list than the turn before it. Tools sit at the very front of the
 * prompt-cache prefix, so the whole conversation was re-written to cache instead
 * of read from it (Discord #bug-report: Margma — "触发这个百分百掉缓存", a
 * background-task resume reading 0 and writing 204K on Magpie/Opus). It also
 * left the resumed turn without BashOutput/TaskOutput, the tools its own notice
 * tells it to call.
 */

export type InheritableTurnSettings = {
    toolKeys?: string[];
    enabledMCPServerIds?: string[];
    reasoningEffort?: 'off' | 'low' | 'medium' | 'high' | 'xhigh' | 'max' | 'ultra' | 'persistent';
    fastMode?: boolean;
};

/**
 * Server-initiated turns that have no tool selection of their own. 'recovery' is
 * the turn that resumes an interrupted task after a restart, 'personal-followup'
 * the personal agent's nudge turn (personalAgent.ts FOLLOWUP_SOURCE): without the
 * thread's tools they sent 37 tools after 57 and the cache missed (alma-releases#444).
 */
export const SETTINGS_INHERITING_SOURCES: ReadonlySet<string> = new Set([
    'background-resume',
    'steering-followup',
    'loop',
    'goal',
    'recovery',
    'personal-followup',
]);

type TurnSettingsInput = InheritableTurnSettings & { source?: string; noTools?: boolean; readOnly?: boolean; botId?: string; roomThreadId?: string };

function interactiveSettingsInput(opts: TurnSettingsInput): boolean {
    return (opts.source == null || opts.source === '' || opts.source === 'app') && !opts.botId && !opts.roomThreadId;
}

/** The settings worth remembering from an interactive turn, or null when it carried no tool selection. */
export function captureInteractiveTurnSettings(opts: TurnSettingsInput | undefined): InheritableTurnSettings | null {
    if (!opts || !interactiveSettingsInput(opts) || opts.noTools || opts.readOnly || !Array.isArray(opts.toolKeys)) return null;
    return {
        toolKeys: [...opts.toolKeys],
        enabledMCPServerIds: opts.enabledMCPServerIds ? [...opts.enabledMCPServerIds] : undefined,
        reasoningEffort: opts.reasoningEffort,
        fastMode: opts.fastMode,
    };
}

/** A real read-only or no-tools send supersedes an older, wider selection. */
export function interactiveTurnSettingsUpdate(opts: TurnSettingsInput): InheritableTurnSettings | null {
    if (interactiveSettingsInput(opts) && (opts.noTools || opts.readOnly)) return { toolKeys: [], enabledMCPServerIds: [] };
    return captureInteractiveTurnSettings(opts);
}

export type TurnSettingsPolicy = {
    workspaceId: string;
    workspaceHostId: string;
    savedTools: unknown;
    defaultSelection: string;
};

export type InteractiveTurnSettings = {
    policy: TurnSettingsPolicy;
    settings: InheritableTurnSettings;
    capturedAt: number;
};

export type GoInheritedTurnSettings = InteractiveTurnSettings & { threadId: string };

export function sameTurnSettingsPolicy(a: TurnSettingsPolicy, b: TurnSettingsPolicy): boolean {
    return (
        a.workspaceId === b.workspaceId &&
        a.workspaceHostId === b.workspaceHostId &&
        JSON.stringify(a.savedTools) === JSON.stringify(b.savedTools) &&
        (b.savedTools != null || a.defaultSelection === b.defaultSelection)
    );
}

/** A changed manual picker caps a selection resolved before prepare finished. */
export function constrainTurnSettings(settings: InheritableTurnSettings, policy: TurnSettingsPolicy): InheritableTurnSettings {
    const saved = Array.isArray(policy.savedTools)
        ? policy.savedTools.filter((key): key is string => typeof key === 'string')
        : policy.savedTools == null && policy.defaultSelection === 'none'
          ? []
          : null;
    if (!saved) return settings;
    const previous = settings.toolKeys ?? [];
    const auto = previous.length === 1 && previous[0] === '__auto__';
    const globalMcpTools = ['ToolSearch', 'run_script', 'mcp_list_resources', 'mcp_read_resource'];
    // Manual MCP keys bypass the Auto server list. The plugin-- prefix
    // distinguishes plugin keys even when their names contain double underscores.
    const toolKeys = auto
        ? saved.filter(key => !globalMcpTools.includes(key) && (key.startsWith('plugin--') || !key.includes('__')))
        : previous.filter(key => saved.includes(key));
    if (!auto && toolKeys.length > 0 && toolKeys.length === previous.length) return settings;
    return { ...settings, toolKeys, enabledMCPServerIds: [] };
}

/** Invalidate on observation, even if the picker later returns to its old value. */
export function rememberedInScope(
    cache: Map<string, InteractiveTurnSettings>,
    threadId: string,
    policy: TurnSettingsPolicy | null
): InteractiveTurnSettings | undefined {
    const remembered = cache.get(threadId);
    if (remembered && (!policy || !sameTurnSettingsPolicy(remembered.policy, policy))) {
        cache.delete(threadId);
        return undefined;
    }
    return remembered;
}

/** Verify the execution binding. The tool policy is rechecked separately. */
export function backgroundWorkspaceMatches(
    before: TurnSettingsPolicy | null,
    after: TurnSettingsPolicy | null,
    executionId: string | undefined | null,
    executionHost: string | null,
    executionPath: string | null,
    currentPath: string | undefined | null
): boolean {
    return (
        !!before &&
        !!after &&
        !!executionId &&
        !!executionPath &&
        before.workspaceId === executionId &&
        after.workspaceId === executionId &&
        before.workspaceHostId === (executionHost ?? '') &&
        after.workspaceHostId === (executionHost ?? '') &&
        executionPath === currentPath
    );
}

/** A Node-owned completion has no Go claim. Never use a stale local
 * selection if the shared snapshot could not be verified after the await. */
export function backgroundTurnSettings(
    threadId: string,
    policy: TurnSettingsPolicy | null,
    incoming: GoInheritedTurnSettings | null,
    local?: InteractiveTurnSettings,
    remember?: (snapshot: InteractiveTurnSettings) => void
): InheritableTurnSettings {
    const closed = { toolKeys: [], enabledMCPServerIds: [] };
    if (!policy || incoming?.threadId !== threadId || !incoming.policy || !sameTurnSettingsPolicy(incoming.policy, policy)) return closed;
    if (local && sameTurnSettingsPolicy(local.policy, policy)) {
        // A newer local decision may not have reached Go yet. Do not revive its predecessor.
        if (local.capturedAt > incoming.capturedAt) return closed;
        if (
            local.capturedAt === incoming.capturedAt &&
            (JSON.stringify(local.settings.toolKeys) !== JSON.stringify(incoming.settings?.toolKeys) ||
                JSON.stringify(local.settings.enabledMCPServerIds) !== JSON.stringify(incoming.settings?.enabledMCPServerIds))
        )
            return closed;
    }
    if (
        Number.isSafeInteger(incoming.capturedAt) &&
        incoming.capturedAt >= 0 &&
        Array.isArray(incoming.settings?.toolKeys) &&
        incoming.settings.toolKeys.every(key => typeof key === 'string') &&
        (incoming.settings.enabledMCPServerIds === undefined ||
            (Array.isArray(incoming.settings.enabledMCPServerIds) && incoming.settings.enabledMCPServerIds.every(id => typeof id === 'string')))
    ) {
        const settings = constrainTurnSettings(incoming.settings, policy);
        // A verified interactive decision (including []) supersedes an older
        // Node picker for subsequent goal turns. A DB fallback is not a decision.
        if (incoming.capturedAt > 0 && (!local || incoming.capturedAt > local.capturedAt)) {
            remember?.({ policy, capturedAt: incoming.capturedAt, settings });
        }
        return settings;
    }
    return { toolKeys: [], enabledMCPServerIds: [] };
}

/** Recheck the scope and picker before using a cached or handed-off setting. */
export function applicableTurnSettings(
    threadId: string,
    policy: TurnSettingsPolicy | null,
    remembered?: InteractiveTurnSettings | null,
    incoming?: GoInheritedTurnSettings
): InheritableTurnSettings | null {
    if (!policy) return null;
    const local = remembered && sameTurnSettingsPolicy(remembered.policy, policy) ? remembered : null;
    const handedOff = incoming?.threadId === threadId && sameTurnSettingsPolicy(incoming.policy, policy) ? incoming : null;
    if (handedOff && (!local || handedOff.capturedAt > local.capturedAt)) return constrainTurnSettings(handedOff.settings, policy);
    if (local) return constrainTurnSettings(local.settings, policy);
    if (policy.savedTools === '__auto__') return { toolKeys: ['__auto__'] };
    if (Array.isArray(policy.savedTools)) return { toolKeys: policy.savedTools.filter((k): k is string => typeof k === 'string') };
    if (policy.defaultSelection === 'none') return { toolKeys: [] };
    return null;
}

/**
 * Fill the gaps of an automated turn's opts from `fallback`. Only fields the
 * caller left undefined are filled, so an automated caller that does pick its own
 * tools or effort keeps them.
 */
export function inheritTurnSettings<T extends InheritableTurnSettings & { source?: string; noTools?: boolean; readOnly?: boolean }>(
    opts: T | undefined,
    fallback: InheritableTurnSettings | null | undefined
): (T & InheritableTurnSettings) | undefined {
    if (!opts?.source || !SETTINGS_INHERITING_SOURCES.has(opts.source) || opts.noTools || opts.readOnly || !fallback) return opts;
    return {
        ...opts,
        toolKeys: opts.toolKeys ?? fallback.toolKeys,
        enabledMCPServerIds: opts.enabledMCPServerIds ?? fallback.enabledMCPServerIds,
        reasoningEffort: opts.reasoningEffort ?? fallback.reasoningEffort,
        fastMode: opts.fastMode ?? fallback.fastMode,
    };
}
