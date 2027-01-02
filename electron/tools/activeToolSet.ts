/**
 * Single source of truth for the "active" tool set — the small list handed to the
 * AI SDK as `activeTools`, which limits what actually goes on the WIRE each turn.
 *
 * Architecture: the full tool catalog is always loaded into `selectedTools` (so
 * ToolSearch can dynamically activate ANY tool mid-turn — the AI SDK has no way to
 * add tools to the catalog after streamText starts). `activeTools` is the filter that
 * keeps the wire small. Two hard invariants, both of which have been violated before:
 *
 *   - It must NEVER be the full catalog (PM-844: a missing filter shipped all ~145
 *     tools, wasting tokens on every provider and tripping Anthropic's tool-count
 *     check on claude-subscription).
 *   - The always-on tools must NEVER silently drop (PM-126: a second rebuild site
 *     dropped the generative-UI tools).
 *
 * Centralising the build here is the structural fix: the rebuild sites can no longer
 * drift apart, and the logic is unit-tested.
 */

import { bunUnsupportedReason } from '../bunPath';

/** Tools always exposed regardless of per-turn selection. ToolSearch is mandatory —
 * it's how the model reaches everything NOT in the initial active set. */
export const ALWAYS_ACTIVE_TOOL_KEYS = ['ToolSearch', 'AskUserQuestion', 'widgetReadme', 'widgetRenderer', 'pieChart', 'barChart'] as const;

/** A headless run (`alma run`) has no chat to draw widgets in and nobody to
 * answer a question, so only ToolSearch is always on there. */
export const HEADLESS_ALWAYS_ACTIVE_TOOL_KEYS = ['ToolSearch'] as const;

/** PTC orchestration + direct delegation tools, added only when present in the catalog. */
export const PTC_ACTIVE_TOOL_KEYS = ['run_script', 'Task', 'TaskOutput'] as const;

/** A parent tool must never be exposed without the tools needed to finish or
 * cancel the work it starts. This applies to initial selection and tools
 * activated later through ToolSearch. */
const TOOL_COMPANIONS: Readonly<Record<string, readonly string[]>> = {
    Bash: ['BashOutput', 'KillShell'],
    Task: ['TaskOutput'],
};

export function expandActiveToolCompanions(activeToolKeys: Iterable<string>, availableToolKeys: ReadonlySet<string>): string[] {
    const expanded = new Set(activeToolKeys);
    for (const [parent, companions] of Object.entries(TOOL_COMPANIONS)) {
        if (!expanded.has(parent)) continue;
        for (const companion of companions) {
            if (availableToolKeys.has(companion)) expanded.add(companion);
        }
    }
    return Array.from(expanded);
}

/**
 * Build the initial `activeTools` list. Always returns a small, non-empty set
 * (the always-on tools at minimum) — never undefined, never the full catalog.
 *
 * @param effectiveToolKeys tools selected for this turn (may be empty — that's fine)
 * @param availableToolKeys keys present in the full catalog (`selectedTools`); used to
 *   avoid activating tools that don't exist
 * @param ptcEnabled whether programmatic tool calling is on (gates run_script + delegation)
 */
export function buildInitialActiveTools(
    effectiveToolKeys: readonly string[],
    availableToolKeys: ReadonlySet<string>,
    ptcEnabled: boolean,
    opts?: { headless?: boolean }
): string[] {
    const set = new Set<string>(effectiveToolKeys);
    for (const t of opts?.headless ? HEADLESS_ALWAYS_ACTIVE_TOOL_KEYS : ALWAYS_ACTIVE_TOOL_KEYS) set.add(t);
    // PTC: keep run_script directly callable, plus delegation (Task/TaskOutput) — run_script
    // intentionally rejects Task, so the model must be able to call it directly.
    const bunUnsupported = bunUnsupportedReason() !== null;
    if (bunUnsupported) set.delete('run_script');
    if (ptcEnabled && (availableToolKeys.has('run_script') || bunUnsupported)) {
        for (const t of PTC_ACTIVE_TOOL_KEYS) {
            if (bunUnsupported && t === 'run_script') continue;
            if (availableToolKeys.has(t)) set.add(t);
        }
    }
    return expandActiveToolCompanions(set, availableToolKeys);
}

/**
 * Whether the model can see a pointer to an overflow archive in its context. Alma's own
 * compaction marker tells it to open that archive with Read, so Read must then be
 * callable even when this turn's selection left it out — otherwise the call fails with
 * NoSuchToolError (Discord report: "Model tried to call unavailable tool 'Read'").
 */
export function mentionsOverflowArchive(messages: readonly { role: string; content: unknown }[], overflowDir: string): boolean {
    // Tool outputs are often JSON, where a Windows path appears with escaped backslashes.
    const escapedDir = JSON.stringify(overflowDir).slice(1, -1);
    for (const message of messages) {
        if (message.role !== 'tool' || !Array.isArray(message.content)) continue;
        for (const part of message.content as { output?: unknown }[]) {
            const output = part?.output;
            if (output === undefined) continue;
            const text = typeof output === 'string' ? output : JSON.stringify(output);
            if (text.includes(overflowDir) || text.includes(escapedDir)) return true;
        }
    }
    return false;
}

/**
 * A model that calls a tool of the catalog that this turn left out (it knows Read
 * from its training, or from a skill) gets the SDK's NoSuchToolError, and often
 * gives up instead of finding it with ToolSearch. Such a call is as good as a
 * ToolSearch for that tool: the names here are loaded for the next step.
 */
export function deferredToolsCalled(
    toolCalls: readonly { toolName: string; toolCallId?: string; invalid?: boolean; error?: unknown }[] | undefined,
    catalog: ReadonlySet<string>,
    active: ReadonlySet<string>
): Map<string, string> {
    const out = new Map<string, string>();
    for (const call of toolCalls ?? []) {
        if (!call.invalid || !call.toolCallId) continue;
        const name = (call.error as { toolName?: unknown } | undefined)?.toolName ?? call.toolName;
        if (typeof name === 'string' && catalog.has(name) && !active.has(name)) out.set(call.toolCallId, name);
    }
    return out;
}

/**
 * The tool-error results of those calls, reworded: the tool is there now, so the
 * model calls it again rather than reading "unavailable" as final.
 */
export function noteDeferredToolsLoaded<M extends { role: string; content: unknown }>(messages: M[], loaded: ReadonlyMap<string, string>): M[] {
    if (loaded.size === 0) return messages;
    let changed = false;
    const out = messages.map(message => {
        if (message.role !== 'tool' || !Array.isArray(message.content)) return message;
        let touched = false;
        const content = (message.content as Record<string, unknown>[]).map(part => {
            const name = typeof part?.toolCallId === 'string' ? loaded.get(part.toolCallId) : undefined;
            if (part?.type !== 'tool-result' || !name) return part;
            touched = true;
            return {
                ...part,
                output: { type: 'error-text', value: `Tool '${name}' was not loaded yet; it is loaded now. Call it again with the same input.` },
            };
        });
        if (!touched) return message;
        changed = true;
        return { ...message, content };
    });
    return changed ? out : messages;
}

/**
 * Prompt cache: the tools sit at the very front of the cached prefix (tools →
 * system → messages), so a tool list that shrinks on a later turn and grows
 * back re-bills the whole conversation each time. Within a thread (auto tool
 * selection) the wire set only grows: what a turn ends with active — its
 * initial set, the tools it loaded mid-turn (ToolSearch, a direct call, the
 * overflow archive's Read) and their companions — is kept in the assistant
 * row's metadata.loadedTools and stays active on later turns while it is in
 * the catalog. AttemptCompletion is the model's (Gemini only), not the turn's.
 * undefined: no activeTools filter (nothing to keep).
 */
export function turnLoadedTools(
    initialActiveTools: readonly string[] | undefined,
    activated: Iterable<string>,
    catalog: ReadonlySet<string>
): string[] | undefined {
    if (!initialActiveTools) return undefined;
    return expandActiveToolCompanions([...initialActiveTools, ...activated], catalog).filter(name => name !== 'AttemptCompletion' && catalog.has(name));
}

/** The thread's earlier turns' metadata.loadedTools, in order, that are still in the catalog. */
export function earlierLoadedTools(metadatas: Iterable<unknown>, catalog: ReadonlySet<string>): string[] {
    const out = new Set<string>();
    for (const metadata of metadatas) {
        const loaded = (metadata as { loadedTools?: unknown } | null | undefined)?.loadedTools;
        if (!Array.isArray(loaded)) continue;
        for (const name of loaded) {
            if (typeof name === 'string' && catalog.has(name)) out.add(name);
        }
    }
    return Array.from(out);
}

const UNAVAILABLE_TOOL_ERROR = /^Model tried to call unavailable tool '([^']+)'/;

/**
 * That direct call's card: the SDK settles it as an error ("Model tried to call
 * unavailable tool 'Edit'. Available tools: …") before the step above loads the
 * tool and the model calls it again, so the chat showed a red error for a call
 * that went through on the retry (Discord: tangcuyu). A catalog tool's
 * unavailable-tool card is dropped; one the catalog lacks (a made-up name)
 * stays, since nothing loads it.
 */
export function withoutLoadedToolErrors<M extends { parts?: unknown[] }>(message: M, catalog: ReadonlySet<string>): M {
    if (!Array.isArray(message.parts)) return message;
    const parts = message.parts.filter(part => {
        const p = part as { type?: unknown; toolName?: unknown; state?: unknown; errorText?: unknown };
        if (p.state !== 'output-error' || typeof p.errorText !== 'string') return true;
        const name = UNAVAILABLE_TOOL_ERROR.exec(p.errorText)?.[1];
        if (!name || !catalog.has(name)) return true;
        const partTool = p.type === 'dynamic-tool' ? p.toolName : typeof p.type === 'string' && p.type.startsWith('tool-') ? p.type.slice(5) : undefined;
        return partTool !== name;
    });
    return parts.length === message.parts.length ? message : { ...message, parts };
}

export async function* hideLoadedToolErrors<M extends { parts?: unknown[] }>(
    messages: AsyncIterable<M>,
    catalog: () => ReadonlySet<string>
): AsyncGenerator<M> {
    for await (const message of messages) yield withoutLoadedToolErrors(message, catalog());
}
