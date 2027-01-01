/**
 * The context window of a model that Alma runs through an ACP agent.
 *
 * Reported from Discord: a Claude Code user had a model configured with a 265K
 * window, and Alma measured the gauge and auto-compaction against 128K. ACP
 * model entries carry only an id, a name and a description, so Alma looked the
 * id up in the public catalog; a gateway/custom model is not in it, and
 * `effectiveContextWindow` fell back to 128K. (The same lookup also gave
 * `opus[1m]` the base model's 200K.)
 *
 * The agent does know the real window. Claude Code computes it from its own
 * configuration (CLAUDE_CODE_MAX_CONTEXT_TOKENS, `[1m]`, its model table) and
 * returns it per model in every `result` (`modelUsage[].contextWindow`); the
 * Claude ACP agent forwards that as `usage_update.size`. So the order is:
 *
 *   1. the user's Context Window override in Model Options;
 *   2. what the agent reported for this provider + model on a finished turn;
 *   3. a long-context marker (`opus[1m]`, "with 1M context") → 1M;
 *   4. the catalog;
 *   5. for Claude Code, the window the user configured for Claude Code
 *      (CLAUDE_CODE_MAX_CONTEXT_TOKENS in the environment or the `env` block of
 *      its user settings.json) — Claude Code itself only applies that to models
 *      it does not recognise, which is exactly when the catalog has nothing;
 *   6. nothing — the caller's default applies.
 *
 * Step 5 covers the first turn of a new model, before the agent has reported.
 */

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { getReportedContextWindow, IMPLAUSIBLE_WINDOW } from './contextLimits';

export const LONG_CONTEXT_WINDOW = 1_000_000;

/** Claude Code variables that set a window, in the order Claude Code prefers them. */
const CLAUDE_CODE_WINDOW_ENV = ['CLAUDE_CODE_MAX_CONTEXT_TOKENS', 'CLAUDE_CODE_AUTO_COMPACT_WINDOW'] as const;

export function acpContextWindowKey(providerId: string, modelId: string): string {
    return `${providerId}:${modelId}`;
}

/** Is this ACP provider the Claude Code agent? */
export function isClaudeCodeAcp(acpCommand: string | null | undefined, acpArgs?: readonly string[] | null): boolean {
    if (acpCommand === 'claude-code-acp') return true;
    const spawn = [acpCommand ?? '', ...(acpArgs ?? [])].join(' ');
    return /claude-(?:code|agent)-acp|acp-extension-claude/i.test(spawn);
}

/** `opus[1m]`, `claude-opus-4-6-1m`, "Opus 4.8 with 1M context" — the agent's own 1M signals. */
export function hasLongContextMarker(modelId: string, description?: string): boolean {
    return [modelId, description].some(text => typeof text === 'string' && /\b1m\b/i.test(text));
}

/**
 * The window in an ACP `usage_update`. From the Claude Code agent only the
 * end-of-turn update counts: that one carries `cost` and its `size` comes from
 * Claude Code's `modelUsage`, while the mid-stream updates can still be its 200K
 * placeholder. Other agents have no placeholder, and some leave `cost` out
 * when it is 0 (pi-acp on a free model sends `size: 1048576` with no cost), so
 * their `size` is taken as it comes (Discord: ajia).
 */
export function reportedWindowFromSessionUpdate(update: unknown, claudeCode = true): number | null {
    if (!update || typeof update !== 'object') return null;
    const u = update as { sessionUpdate?: unknown; size?: unknown; cost?: unknown };
    if (u.sessionUpdate !== 'usage_update') return null;
    if (claudeCode && (u.cost === undefined || u.cost === null)) return null;
    const size = u.size;
    if (typeof size !== 'number' || !Number.isFinite(size) || size < 1000 || size > IMPLAUSIBLE_WINDOW) return null;
    return Math.floor(size);
}

function parseWindow(value: unknown): number | undefined {
    const n = typeof value === 'number' ? value : typeof value === 'string' ? Number(value.trim().replace(/_/g, '')) : NaN;
    return Number.isFinite(n) && n >= 1000 && n <= IMPLAUSIBLE_WINDOW ? Math.floor(n) : undefined;
}

let settingsCache: { file: string; mtimeMs: number; settings: Record<string, unknown> } | null = null;

function readClaudeSettings(file: string): Record<string, unknown> {
    try {
        const { mtimeMs } = fs.statSync(file);
        if (settingsCache && settingsCache.file === file && settingsCache.mtimeMs === mtimeMs) return settingsCache.settings;
        const parsed = JSON.parse(fs.readFileSync(file, 'utf8')) as unknown;
        const settings = parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? (parsed as Record<string, unknown>) : {};
        settingsCache = { file, mtimeMs, settings };
        return settings;
    } catch {
        return {};
    }
}

function objectAt(value: unknown): Record<string, unknown> {
    return value && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
}

function claudeSettingsFile(env: NodeJS.ProcessEnv, homeDir: string): string {
    return path.join(env.CLAUDE_CONFIG_DIR?.trim() || path.join(homeDir, '.claude'), 'settings.json');
}

function readClaudeSettingsEnv(file: string): Record<string, unknown> {
    return objectAt(readClaudeSettings(file).env);
}

/**
 * The window the user configured for Claude Code: the process environment
 * first (Claude Code gives it precedence), then the `env` block of the user
 * settings.json (`$CLAUDE_CONFIG_DIR` or `~/.claude`). Only window variables
 * are read; nothing else in the file is touched.
 */
export function claudeCodeConfiguredContextWindow(env: NodeJS.ProcessEnv = process.env, homeDir: string = os.homedir()): number | undefined {
    const settingsEnv = readClaudeSettingsEnv(claudeSettingsFile(env, homeDir));
    for (const name of CLAUDE_CODE_WINDOW_ENV) {
        const window = parseWindow(env[name]) ?? parseWindow(settingsEnv[name]);
        if (window !== undefined) return window;
    }
    return undefined;
}

/**
 * Where Claude Code compacts this model on its own, as the user configured it
 * (by hand, with /autocompact, or with a tool such as Magpie that tunes it):
 * CLAUDE_CODE_AUTO_COMPACT_WINDOW (environment, then settings `env`), then
 * `modelSettings.<model>.autoCompactWindow` (the id lowercased, without
 * `[1m]`), then the top-level `autoCompactWindow`. Undefined when none is set
 * or the value is not a token count ("auto"). The gauge marks it, so a 1M
 * window held to 500K says so instead of "80%" (Discord: xiaoyumuxi).
 */
export function claudeCodeAutoCompactWindow(modelId: string, env: NodeJS.ProcessEnv = process.env, homeDir: string = os.homedir()): number | undefined {
    const settings = readClaudeSettings(claudeSettingsFile(env, homeDir));
    const fromEnv = parseWindow(env.CLAUDE_CODE_AUTO_COMPACT_WINDOW) ?? parseWindow(objectAt(settings.env).CLAUDE_CODE_AUTO_COMPACT_WINDOW);
    if (fromEnv !== undefined) return fromEnv;
    const key = modelId.trim().toLowerCase().replace(/\[1m\]$/, '');
    const perModel = parseWindow(objectAt(objectAt(settings.modelSettings)[key]).autoCompactWindow);
    if (perModel !== undefined) return perModel;
    return parseWindow(settings.autoCompactWindow);
}

export interface AcpContextWindowInput {
    providerId: string;
    modelId: string;
    description?: string;
    isClaudeCode: boolean;
    /** What the capability lookup produced (stored discovery caps / catalog). */
    declared?: number;
    /** The user's Context Window override, if set. */
    userOverride?: number;
}

export function resolveAcpContextWindow(input: AcpContextWindowInput): number | undefined {
    if (input.userOverride && input.userOverride > 0) return input.userOverride;
    const reported = getReportedContextWindow(acpContextWindowKey(input.providerId, input.modelId));
    if (reported) return reported;
    if (input.isClaudeCode && hasLongContextMarker(input.modelId, input.description)) return LONG_CONTEXT_WINDOW;
    if (input.declared && input.declared > 0) return input.declared;
    if (input.isClaudeCode) return claudeCodeConfiguredContextWindow();
    return undefined;
}

/** Test seam. */
export function __resetAcpContextWindowCache(): void {
    settingsCache = null;
}

/**
 * The Context Window a user set on a Claude Code model, handed to the agent as
 * CLAUDE_CODE_AUTO_COMPACT_WINDOW so Claude Code compacts there whatever window
 * its CLI picks — an update moved a model to 1M and one long session spent half
 * an hour of quota (Discord: xiaoyumuxi). A variable of that name the user set
 * on the provider wins; no override leaves env as it is.
 */
export function withClaudeCodeCompactWindow<T extends Record<string, string | undefined>>(
    env: T | undefined,
    isClaudeCode: boolean,
    override: unknown,
): T | undefined {
    if (!isClaudeCode || typeof override !== 'number' || !Number.isInteger(override) || override < 1000 || override > IMPLAUSIBLE_WINDOW) return env;
    if (typeof env?.CLAUDE_CODE_AUTO_COMPACT_WINDOW === 'string') return env;
    return { ...(env ?? {}), CLAUDE_CODE_AUTO_COMPACT_WINDOW: String(override) } as unknown as T;
}

export function supportsClaudeUltracode(command?: string | null, levels?: readonly string[]): boolean {
    return (command === 'claude-code-acp' || command === 'acp-extension-claude' || command === 'claude-agent-acp') && !!levels?.includes('xhigh');
}

/**
 * The same window as session/new's `_meta.claudeCode.options.settings`, which
 * the adapter hands to Claude Code as `--settings`. The variable alone loses:
 * Claude Code writes the `env` block of the user's settings.json over the
 * environment it was started with, so a CLAUDE_CODE_AUTO_COMPACT_WINDOW of
 * 500K there (Magpie tunes it, or by hand) had a chat set to 200K run on to
 * 251,943 tokens in one turn, and Alma's own /compact waits for the next
 * prompt (Discord: xiaoyumuxi). `--settings` comes after the user's, the
 * project's and the local file. Auto-compact switched off in those is on for
 * this session: a window was set to be held.
 *
 * `modelConfig` is CLAUDE_MODEL_CONFIG: the adapter reads it only when no
 * settings are given, so what it carries goes in with them.
 */
export function claudeCodeSessionMeta(isClaudeCode: boolean, window: number | undefined, modelConfig?: string, ultracode = false, effort?: string): Record<string, unknown> | undefined {
    if (!isClaudeCode || (window === undefined && !ultracode)) return undefined;
    let model: Record<string, unknown> = {};
    try {
        const { modelOverrides, availableModels } = objectAt(JSON.parse(modelConfig || '{}'));
        model = { ...(modelOverrides ? { modelOverrides } : {}), ...(availableModels ? { availableModels } : {}) };
    } catch {
        // Not JSON: the adapter would refuse it, and says so when no window is set.
    }
    const settings = {
        ...model,
        ...(ultracode ? { ultracode: true } : {}),
        ...(window !== undefined ? { autoCompactEnabled: true, env: { CLAUDE_CODE_AUTO_COMPACT_WINDOW: String(window) } } : {}),
    };
    // SDK effort supports session-only Max, which settings.effortLevel drops.
    const initial = ultracode && effort && ['low', 'medium', 'high', 'xhigh', 'max'].includes(effort);
    return { claudeCode: { options: { settings, ...(initial ? { effort } : {}) } } };
}
