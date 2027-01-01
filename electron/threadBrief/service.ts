/**
 * Thread brief pipeline — the missing rung between "I have chatted about a lot
 * of things here" and "these discussions are a project I am pushing forward".
 *
 * A user meets Alma's three sidebar modes (简洁 / 项目 / GTD) as three views
 * they can switch between, with nothing telling them when it is worth moving
 * up. This pipeline is what notices, in the background, that a thing has
 * formed — and then hands the user a draft to judge, never a fait accompli.
 *
 *   turn end → 实质新增? → 轻摘要 (one small-model call, incremental)
 *                            ├─ followUp → GTD 待办 (inbox → todo, once)
 *                            └─ 跨 thread 聚类 → 项目草稿卡片 (user confirms)
 *
 * Rules that are structural here, not prompt-level:
 * - The clerk describes, the code decides. summarizer.ts never writes state.
 * - No new content → no model call. `content_hash` makes that mechanical.
 * - The pipeline is event-driven off the turn-end broadcast. Nothing sweeps
 *   history: threads that predate the user switching this on are only ever
 *   summarized through an explicit backfill.
 * - Automation writes exactly one GTD transition, inbox → todo. The moment
 *   the user touches a thread's status, the automatic path never writes to it
 *   again (see applyFollowUp).
 * - Every knob is the user's, and the server re-normalizes what it is given
 *   (postmortem 202: a per-turn small-model spender without user-facing dials
 *   is an incident waiting to happen).
 */
import { createHash } from 'crypto';

import { databaseService } from '../database-sqlite';
import { uiMessageText } from '../references/messageText';
import { buildBriefPrompt, parseBrief, EMPTY_BRIEF, type ThreadBrief } from './summarizer';

export type Broadcast = (type: string, data: unknown) => void;
export type GenerateSmallText = (system: string, prompt: string) => Promise<string | null>;

let generateSmallText: GenerateSmallText | null = null;

export function initThreadBriefClerk(fn: GenerateSmallText): void {
    generateSmallText = fn;
    // Anchor the fence to the moment the feature is live, not to the first turn
    // that happens to end afterwards. Stamping it lazily fenced out every thread
    // created between startup and that first turn — including the very thread
    // that triggered the stamp.
    if (getThreadBriefConfig().enabled) ensureEnabledAt();
}

/**
 * The 项目 line hangs off here rather than being imported directly, so
 * projects.ts can depend on this module's config without a cycle.
 */
export type AffinityHook = (threadId: string, broadcast: Broadcast) => Promise<unknown>;

let affinityHook: AffinityHook | null = null;

export function initProjectAffinityHook(fn: AffinityHook): void {
    affinityHook = fn;
}

// ---------------------------------------------------------------------------
// Config — the user's dials. Defaults are deliberately quiet.
// ---------------------------------------------------------------------------

export interface ThreadBriefConfig {
    /** Master switch for the whole background summary pipeline. */
    enabled: boolean;
    /** Tag a thread 待办 when the user voiced a later commitment. */
    autoTodo: boolean;
    /** Suggest linking to / creating a project when threads converge. */
    projectSuggestions: boolean;
    /** Threads shorter than this never cost a model call. */
    minUserTurns: number;
    /** Characters of new material required before re-summarizing. */
    minNewChars: number;
    /** Dispersion gate for "these threads are one thing" — see evaluateProjectAffinity. */
    cluster: { threads: number; spread: number };
}

export const DEFAULT_CONFIG: ThreadBriefConfig = {
    enabled: true,
    autoTodo: true,
    projectSuggestions: true,
    minUserTurns: 2,
    minNewChars: 400,
    cluster: { threads: 3, spread: 2 },
};

const clampInt = (v: unknown, lo: number, hi: number, fallback: number): number => {
    const n = Math.round(Number(v));
    return Number.isFinite(n) ? Math.min(hi, Math.max(lo, n)) : fallback;
};

export function normalizeConfig(input: Record<string, unknown>): ThreadBriefConfig {
    const cluster = (input.cluster ?? {}) as Record<string, unknown>;
    return {
        enabled: input.enabled !== false,
        autoTodo: input.autoTodo !== false,
        projectSuggestions: input.projectSuggestions !== false,
        minUserTurns: clampInt(input.minUserTurns, 1, 100, DEFAULT_CONFIG.minUserTurns),
        minNewChars: clampInt(input.minNewChars, 0, 100_000, DEFAULT_CONFIG.minNewChars),
        cluster: {
            // Two threads is not convergence, it is a coincidence.
            threads: clampInt(cluster.threads, 2, 50, DEFAULT_CONFIG.cluster.threads),
            spread: clampInt(cluster.spread, 1, 50, DEFAULT_CONFIG.cluster.spread),
        },
    };
}

export function getThreadBriefConfig(): ThreadBriefConfig {
    try {
        const raw = databaseService.getSettings();
        const parsed = raw ? (JSON.parse(raw.settingsData)?.threadBrief ?? {}) : {};
        return normalizeConfig(parsed);
    } catch {
        return { ...DEFAULT_CONFIG };
    }
}

// ---------------------------------------------------------------------------
// "Only threads from after you switched this on"
// ---------------------------------------------------------------------------

const ENABLED_AT_KEY = 'enabledAt';

/**
 * The instant this pipeline first ran with the feature enabled. Threads created
 * before it are invisible to the automatic path — the user asked for their
 * existing pile not to be swept up and silently re-read by a model.
 */
export function getEnabledAt(): string | null {
    try {
        return databaseService.getThreadBriefMeta(ENABLED_AT_KEY) ?? null;
    } catch {
        return null;
    }
}

export function ensureEnabledAt(): string {
    const existing = getEnabledAt();
    if (existing) return existing;
    const now = new Date().toISOString();
    try {
        databaseService.setThreadBriefMeta(ENABLED_AT_KEY, now);
    } catch {
        /* best effort */
    }
    return now;
}

// ---------------------------------------------------------------------------
// Material
// ---------------------------------------------------------------------------

const MAX_MATERIAL = 12_000;
const MAX_MESSAGE = 1_200;

/** Strip everything that is bulk rather than conversation. */
function condense(text: string): string {
    return text
        .replace(/```[\s\S]*?```/g, ' [code] ')
        .replace(/<system-reminder>[\s\S]*?<\/system-reminder>/g, ' ')
        .replace(/<appshot[\s\S]*?<\/appshot>/g, ' ')
        .replace(/<picked-element>[\s\S]*?<\/picked-element>/g, ' ')
        .replace(/[ \t]+/g, ' ')
        .trim();
}

export interface ThreadMaterial {
    text: string;
    userTurns: number;
    hash: string;
}

/**
 * The conversation as the clerk sees it: user prose in full, assistant replies
 * trimmed hard (they are context for what the user wanted, not the subject).
 * Keeps the TAIL when over budget — a long thread's recent turns are what a
 * brief update is about.
 */
export function collectMaterial(threadId: string): ThreadMaterial | null {
    const thread = databaseService.getThreadWithMessages(threadId);
    if (!thread) return null;
    const chunks: string[] = [];
    let userTurns = 0;
    for (const row of thread.messages) {
        const role = row.message?.role;
        if (role !== 'user' && role !== 'assistant') continue;
        const text = condense(uiMessageText(row.message));
        if (!text) continue;
        if (role === 'user') {
            userTurns++;
            chunks.push(`USER: ${text.slice(0, MAX_MESSAGE)}`);
        } else {
            chunks.push(`ASSISTANT: ${text.slice(0, MAX_MESSAGE / 3)}`);
        }
    }
    if (!chunks.length) return null;
    let text = chunks.join('\n');
    if (text.length > MAX_MATERIAL) text = `[earlier turns omitted]\n${text.slice(-MAX_MATERIAL)}`;
    return { text, userTurns, hash: createHash('sha256').update(text).digest('hex').slice(0, 32) };
}

// ---------------------------------------------------------------------------
// GTD line — one transition, inbox → todo, and never again after the user acts
// ---------------------------------------------------------------------------

interface AutoTodoRecord {
    at: string;
    what: string;
    quote: string;
}

/**
 * Tag the thread 待办 when the user voiced a later commitment.
 *
 * The whole discipline of this function is in what it refuses to do:
 * - it writes `todo` only over `inbox` (an absent status IS inbox), so
 *   进行中 / 已完成 / 已归档 stay the user's to manage;
 * - once it has tagged a thread it records that, and a later brief carrying
 *   the same commitment never re-tags — so a thread the user moved to 已完成
 *   does not get dragged back to 待办 by old words being re-read;
 * - it writes with skipUpdatedAt so tagging never reorders the user's list.
 */
export function applyFollowUp(threadId: string, brief: ThreadBrief, config: ThreadBriefConfig): boolean {
    if (!config.autoTodo || !brief.followUp) return false;
    const thread = databaseService.getThreadById(threadId);
    if (!thread) return false;
    const metadata = { ...((thread.metadata as Record<string, unknown> | null) ?? {}) };
    const status = (metadata.gtdStatus as string | undefined) ?? 'inbox';
    // The user has moved this thread themselves — automation is done here.
    if (status !== 'inbox') return false;
    // Bot DMs, room lanes, and team channels are not regular GTD tasks.
    if (metadata.botDm || metadata.botLane != null || metadata.teamChannel) return false;
    // Already tagged once and the user put it back; do not nag.
    if (metadata.autoTodo) return false;

    const record: AutoTodoRecord = { at: new Date().toISOString(), what: brief.followUp.what, quote: brief.followUp.quote };
    metadata.gtdStatus = 'todo';
    metadata.autoTodo = record;
    databaseService.updateThread(threadId, { metadata } as never, { skipUpdatedAt: true });
    return true;
}

// ---------------------------------------------------------------------------
// Eligibility
// ---------------------------------------------------------------------------

function isCronThread(t: { title: string; metadata: unknown }): boolean {
    return !!(t.metadata as { isCron?: boolean } | null)?.isCron || t.title.startsWith('⏰ Cron:');
}

/** Why a thread is not eligible, or null when it is. Exported for the API's honesty. */
export function ineligibleReason(threadId: string, opts?: { manual?: boolean }): string | null {
    const thread = databaseService.getThreadById(threadId);
    if (!thread) return 'thread not found';
    // Incognito disables every memory feature; a background summary is one.
    if (thread.isIncognito) return 'incognito thread';
    if (isCronThread(thread)) return 'cron thread';
    if (opts?.manual) return null;
    const enabledAt = getEnabledAt();
    if (enabledAt && thread.createdAt < enabledAt) return 'thread predates the feature being enabled (backfill it explicitly)';
    return null;
}

// ---------------------------------------------------------------------------
// Queue — one model call at a time, deduped, bounded
// ---------------------------------------------------------------------------

const queue: Array<{ threadId: string; manual: boolean; broadcast: Broadcast }> = [];
const queued = new Set<string>();
const inFlight = new Set<string>();
let draining = false;

const MAX_QUEUE = 64;

function enqueue(threadId: string, manual: boolean, broadcast: Broadcast): void {
    if (queued.has(threadId) || inFlight.has(threadId)) return;
    queued.add(threadId);
    queue.push({ threadId, manual, broadcast });
    // Background enrichment: under pressure the oldest pending job is the one
    // to drop. An unbounded queue of model calls is not an option.
    while (queue.length > MAX_QUEUE) {
        const dropped = queue.shift();
        if (dropped) queued.delete(dropped.threadId);
    }
    void drain();
}

async function drain(): Promise<void> {
    if (draining) return;
    draining = true;
    try {
        for (;;) {
            const job = queue.shift();
            if (!job) break;
            queued.delete(job.threadId);
            inFlight.add(job.threadId);
            try {
                await runBriefJob(job.threadId, job.manual, job.broadcast);
            } catch (err) {
                console.warn('[ThreadBrief] job failed:', err instanceof Error ? err.message : err);
            } finally {
                inFlight.delete(job.threadId);
            }
        }
    } finally {
        draining = false;
    }
}

const pending = new Set<string>();

/**
 * Turn-end entry, called from the thread_generating(false) choke point.
 * Debounced per thread, wholly async, failure-tolerant: a brief is an
 * enrichment, never a hazard to the turn that produced it.
 */
export function scheduleThreadBrief(threadId: string, broadcast: Broadcast): void {
    const config = getThreadBriefConfig();
    if (!config.enabled) return;
    ensureEnabledAt();
    if (ineligibleReason(threadId)) return;
    if (pending.has(threadId)) return;
    pending.add(threadId);
    setTimeout(() => {
        pending.delete(threadId);
        enqueue(threadId, false, broadcast);
    }, 600);
}

/** Explicit user-driven summary of one thread (history backfill). Bypasses the enabledAt fence. */
export function requestThreadBrief(threadId: string, broadcast: Broadcast): string | null {
    const reason = ineligibleReason(threadId, { manual: true });
    if (reason) return reason;
    enqueue(threadId, true, broadcast);
    return null;
}

export interface BriefResult {
    brief: ThreadBrief;
    reused: boolean;
    taggedTodo: boolean;
}

async function runBriefJob(threadId: string, manual: boolean, broadcast: Broadcast): Promise<BriefResult | null> {
    const config = getThreadBriefConfig();
    if (!config.enabled && !manual) return null;
    if (ineligibleReason(threadId, { manual })) return null;

    const material = collectMaterial(threadId);
    if (!material) return null;
    if (material.userTurns < config.minUserTurns && !manual) return null;

    const existingRow = databaseService.getThreadBrief(threadId);
    const previous = existingRow ? parseBrief(existingRow.brief) : null;

    // No new content → reuse. Substantive growth is the gate, not any change:
    // a one-word follow-up does not earn a fresh model call.
    if (existingRow && previous) {
        if (existingRow.content_hash === material.hash) return { brief: previous, reused: true, taggedTodo: false };
        const grew = material.text.length - existingRow.material_len;
        if (grew < config.minNewChars && !manual) return { brief: previous, reused: true, taggedTodo: false };
    }

    if (!generateSmallText) return null;
    const { system, prompt } = buildBriefPrompt(material.text, previous);
    const raw = await generateSmallText(system, prompt);
    const brief = parseBrief(raw);
    if (!brief) return null;

    databaseService.upsertThreadBrief({
        threadId,
        brief: JSON.stringify(brief),
        contentHash: material.hash,
        materialLen: material.text.length,
        userTurns: material.userTurns,
        model: null,
    });

    const taggedTodo = applyFollowUp(threadId, brief, config);
    if (taggedTodo) {
        const thread = databaseService.getThreadById(threadId);
        if (thread) broadcast('thread_updated', thread);
    }
    broadcast('thread_brief_updated', { threadId, brief });

    // Clustering runs off the freshly written brief, never inline with the
    // turn: a suggestion that never appears is a missed nicety, a turn that
    // stalls behind one is a bug.
    if (affinityHook) {
        void affinityHook(threadId, broadcast).catch(err => {
            console.warn('[ThreadBrief] affinity failed:', err instanceof Error ? err.message : err);
        });
    }

    return { brief, reused: false, taggedTodo };
}

/** Read a stored brief. */
export function getBrief(threadId: string): ThreadBrief | null {
    const row = databaseService.getThreadBrief(threadId);
    return row ? parseBrief(row.brief) : null;
}

export { EMPTY_BRIEF };
export type { ThreadBrief };
