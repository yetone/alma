/**
 * DSH ACP Trigger Isolation — deterministic policy engine (Wave 2.2).
 *
 * Go twin: server-go/internal/triggerisolation/policy.go.
 * Keep rule order, enum allowlists, config defaults, Fail-Closed semantics,
 * and cross-bridge HMAC stamp verification in strict parity with Go.
 *
 * Invariants:
 * - Zero LLM / model calls (P0-40).
 * - Decisions are based strictly on trusted structured metadata — NEVER by
 *   guessing importance from free-text body keywords.
 * - Unknown source / unknown intent ALWAYS falls back to PASS (P0-36).
 * - Unavailable persistent storage ALWAYS fails closed to PASS.
 * - Default mode is 'shadow' (compute + observe only, 100% legacy send behavior).
 */
import crypto from 'node:crypto';
import { agentCapabilityProfileFor } from './agent-capability-profile';

export type TriggerIsolationMode = 'off' | 'shadow' | 'enforce';

export type TriggerDecisionAction = 'PASS' | 'WAKE_NOW' | 'DEFER' | 'DIGEST' | 'ATTACH_NEXT';

export type TriggerIntent =
    | 'user_input'
    | 'needs_you'
    | 'permission_request'
    | 'blocked'
    | 'error'
    | 'task_command'
    | 'recovery'
    | 'background_resume'
    | 'cron_task'
    | 'progress'
    | 'duplicate_status'
    | 'heartbeat'
    | 'completion'
    | 'notification'
    | 'email_digest'
    | 'unknown';

export type TriggerPriority = 'urgent' | 'high' | 'normal' | 'low';

export type TriggerContentKind =
    | 'chat'
    | 'lead_report'
    | 'thread_send'
    | 'cron'
    | 'recovery'
    | 'background_resume'
    | 'email'
    | 'notification'
    | 'status'
    | 'unknown';

export interface TriggerIsolationConfig {
    mode: TriggerIsolationMode;
    digestWindowMs: number;
    maxDelayMs: number;
}

export const DEFAULT_DIGEST_WINDOW_SECONDS = 120;
export const DEFAULT_MAX_DELAY_SECONDS = 600;

export interface TriggerInput {
    /** Agent profile id ('dsh' | 'acp' | 'direct') or explicit acpCommand. */
    profile?: string | null;
    acpCommand?: string | null;
    /** Explicit override when caller already resolved profile.triggerIsolation. */
    profileTriggerIsolation?: boolean;
    /** Configured mode ('off' | 'shadow' | 'enforce'). Defaults to 'shadow'. */
    mode?: TriggerIsolationMode | string | null;
    /** Fail-closed gate: if false, isolation is disabled and decision is PASS. */
    storageAvailable?: boolean;
    source?: string | null;
    eventId?: string | null;
    threadId?: string | null;
    automated?: boolean;
    intent?: TriggerIntent | string | null;
    priority?: TriggerPriority | string | null;
    requiresReply?: boolean;
    blocked?: boolean;
    explicitImmediate?: boolean;
    /** Epoch ms deadline; if <= nowMs, rule 4 upgrades to WAKE_NOW. */
    deliveryDeadlineMs?: number | null;
    /** Injectable monotonic/wall epoch ms for deterministic evaluation. */
    nowMs?: number;
    contentKind?: TriggerContentKind | string | null;
}

export interface TriggerDecision {
    action: TriggerDecisionAction;
    rule: 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 | 10;
    reason:
        | 'non_dsh_or_off'
        | 'storage_unavailable'
        | 'human_or_immediate'
        | 'urgent_actionable'
        | 'reply_or_deadline'
        | 'cross_thread_task'
        | 'recovery_or_task_cron'
        | 'progress_or_heartbeat'
        | 'normal_completion'
        | 'informational_notice'
        | 'unknown_fallback';
    mode: TriggerIsolationMode;
    /** True ONLY when mode === 'enforce' AND action isolates (DEFER | DIGEST | ATTACH_NEXT). */
    enforced: boolean;
}

export interface TriggerBridgeStamp {
    owner: 'node' | 'go';
    eventId: string;
    claimId?: string;
    decision: TriggerDecisionAction;
    hmac: string;
}

export function normalizeTriggerIsolationMode(raw: unknown): TriggerIsolationMode {
    if (raw === 'off' || raw === 'shadow' || raw === 'enforce') return raw;
    return 'shadow';
}

export function readTriggerIsolationConfig(settings: unknown): TriggerIsolationConfig {
    const chat =
        settings && typeof settings === 'object' && (settings as { chat?: unknown }).chat && typeof (settings as { chat?: unknown }).chat === 'object'
            ? ((settings as { chat: Record<string, unknown> }).chat)
            : null;
    const mode = normalizeTriggerIsolationMode(chat?.dshTriggerIsolation);
    const rawDigest = Number(chat?.dshTriggerDigestWindowSeconds);
    const digestSec = Number.isFinite(rawDigest) && rawDigest > 0 ? Math.min(rawDigest, 3600) : DEFAULT_DIGEST_WINDOW_SECONDS;
    const rawMax = Number(chat?.dshTriggerMaxDelaySeconds);
    const maxSec = Number.isFinite(rawMax) && rawMax > 0 ? Math.min(Math.max(rawMax, digestSec), 86400) : Math.max(DEFAULT_MAX_DELAY_SECONDS, digestSec);
    return {
        mode,
        digestWindowMs: Math.round(digestSec * 1000),
        maxDelayMs: Math.round(maxSec * 1000),
    };
}

function isDshIsolationTarget(input: TriggerInput): boolean {
    if (typeof input.profileTriggerIsolation === 'boolean') return input.profileTriggerIsolation;
    const p = (input.profile ?? '').trim().toLowerCase();
    if (p === 'dsh') return true;
    if (p === 'acp' || p === 'legacy' || p === 'direct') return false;
    if (input.acpCommand) {
        return agentCapabilityProfileFor({ acpCommand: input.acpCommand }).triggerIsolation;
    }
    return false;
}

function normStr(s: string | null | undefined): string {
    return (s ?? '').trim().toLowerCase();
}

const URGENT_INTENTS = new Set(['needs_you', 'permission_request', 'blocked', 'error']);
const DEFER_INTENTS = new Set(['progress', 'duplicate_status', 'heartbeat']);
const ATTACH_INTENTS = new Set(['notification', 'email_digest']);
const NON_HUMAN_INTENTS = new Set([
    'needs_you',
    'permission_request',
    'blocked',
    'error',
    'task_command',
    'recovery',
    'background_resume',
    'cron_task',
    'progress',
    'duplicate_status',
    'heartbeat',
    'completion',
    'notification',
    'email_digest',
]);

/**
 * Deterministic 10-step trigger isolation decision function.
 *
 * Strictly uses trusted structured fields only — never inspects message text.
 */
export function decideTrigger(input: TriggerInput): TriggerDecision {
    const mode = normalizeTriggerIsolationMode(input.mode);
    const make = (
        action: TriggerDecisionAction,
        rule: TriggerDecision['rule'],
        reason: TriggerDecision['reason']
    ): TriggerDecision => ({
        action,
        rule,
        reason,
        mode,
        enforced: mode === 'enforce' && (action === 'DEFER' || action === 'DIGEST' || action === 'ATTACH_NEXT'),
    });

    // Rule 1: Non-DSH, mode=off, or persistent storage unavailable -> PASS (fail-closed)
    if (!isDshIsolationTarget(input) || mode === 'off') {
        return make('PASS', 1, 'non_dsh_or_off');
    }
    if (input.storageAvailable === false) {
        return make('PASS', 1, 'storage_unavailable');
    }

    const source = normStr(input.source);
    const intent = normStr(input.intent);
    const priority = normStr(input.priority);
    const contentKind = normStr(input.contentKind);
    const automated = input.automated === true;
    const nowMs = typeof input.nowMs === 'number' && Number.isFinite(input.nowMs) ? input.nowMs : Date.now();

    // Rule 2: Human input or explicit immediate request -> WAKE_NOW
    if (
        input.explicitImmediate === true ||
        intent === 'user_input' ||
        (!automated && source !== '' && (source === 'user' || source === 'chat' || source === 'app') && !NON_HUMAN_INTENTS.has(intent))
    ) {
        return make('WAKE_NOW', 2, 'human_or_immediate');
    }

    // Rule 3: needs_you / permission_request / blocked / error / urgent priority -> WAKE_NOW
    if (URGENT_INTENTS.has(intent) || input.blocked === true || priority === 'urgent') {
        return make('WAKE_NOW', 3, 'urgent_actionable');
    }

    // Rule 4: Explicit requiresReply or reached deliveryDeadline -> WAKE_NOW
    if (
        input.requiresReply === true ||
        (typeof input.deliveryDeadlineMs === 'number' && Number.isFinite(input.deliveryDeadlineMs) && input.deliveryDeadlineMs <= nowMs)
    ) {
        return make('WAKE_NOW', 4, 'reply_or_deadline');
    }

    // Rule 5: Explicit cross-thread task execution command -> WAKE_NOW
    if (intent === 'task_command') {
        return make('WAKE_NOW', 5, 'cross_thread_task');
    }

    // Rule 6: Recovery / necessary background-resume / task-type cron -> WAKE_NOW
    if (
        intent === 'recovery' ||
        intent === 'background_resume' ||
        intent === 'cron_task' ||
        source === 'recovery' ||
        source === 'background-resume' ||
        (source === 'cron' && intent === '')
    ) {
        return make('WAKE_NOW', 6, 'recovery_or_task_cron');
    }

    // Rule 7: Ordinary progress, duplicate status, heartbeat -> DEFER
    if (DEFER_INTENTS.has(intent)) {
        return make('DEFER', 7, 'progress_or_heartbeat');
    }

    // Rule 8: Normal completion with no decision needed -> DIGEST
    if (intent === 'completion') {
        return make('DIGEST', 8, 'normal_completion');
    }

    // Rule 9: Non-urgent notification or informational email digest -> ATTACH_NEXT
    if (ATTACH_INTENTS.has(intent) || (source === 'email' && intent === '') || contentKind === 'email') {
        return make('ATTACH_NEXT', 9, 'informational_notice');
    }

    // Rule 10: Unknown source or unknown intent -> PASS (safe default)
    return make('PASS', 10, 'unknown_fallback');
}

function bridgeStampPayload(stamp: Omit<TriggerBridgeStamp, 'hmac'>): string {
    return `${stamp.owner}|${stamp.eventId}|${stamp.claimId ?? ''}|${stamp.decision}`;
}

/** Sign an internal cross-bridge trigger ownership stamp using the shared bridge secret. */
export function signTriggerBridgeStamp(
    secret: string,
    stamp: Omit<TriggerBridgeStamp, 'hmac'>
): TriggerBridgeStamp | null {
    if (!secret || !stamp.eventId) return null;
    const hmac = crypto.createHmac('sha256', secret).update(bridgeStampPayload(stamp)).digest('hex');
    return { ...stamp, hmac };
}

/**
 * Verify an internal cross-bridge trigger ownership stamp.
 * External HTTP clients cannot forge this without the internal bridge secret.
 */
export function verifyTriggerBridgeStamp(secret: string, stamp: unknown): TriggerBridgeStamp | null {
    if (!secret || !stamp || typeof stamp !== 'object') return null;
    const s = stamp as Record<string, unknown>;
    const owner = s.owner === 'node' || s.owner === 'go' ? s.owner : null;
    const eventId = typeof s.eventId === 'string' && s.eventId.trim() ? s.eventId.trim() : null;
    const claimId = typeof s.claimId === 'string' && s.claimId.trim() ? s.claimId.trim() : undefined;
    const decision =
        s.decision === 'PASS' ||
        s.decision === 'WAKE_NOW' ||
        s.decision === 'DEFER' ||
        s.decision === 'DIGEST' ||
        s.decision === 'ATTACH_NEXT'
            ? s.decision
            : null;
    const provided = typeof s.hmac === 'string' ? s.hmac : null;
    if (!owner || !eventId || !decision || !provided || provided.length !== 64) return null;
    const expected = crypto
        .createHmac('sha256', secret)
        .update(bridgeStampPayload({ owner, eventId, claimId, decision }))
        .digest('hex');
    const a = Buffer.from(provided, 'hex');
    const b = Buffer.from(expected, 'hex');
    if (a.length !== b.length || a.length === 0) return null;
    if (!crypto.timingSafeEqual(a, b)) return null;
    return { owner, eventId, ...(claimId ? { claimId } : {}), decision, hmac: provided };
}
