/**
 * DSH / ACP single-turn stage latency telemetry (Wave 2.1, Module A).
 *
 * Go twin: server-go/internal/acptelemetry/stage.go — keep field names,
 * enum allowlists, interval-union arithmetic, null semantics and sanitized
 * `[ACP.Stage]` log formatting in strict parity.
 *
 * Safety invariants:
 * - Uses monotonic clock (`performance.now()` or injected fake clock) and
 *   never subtracts Node and Go monotonic raw clocks across the bridge.
 * - Unobserved events stay `null` (never `0`).
 * - Tool events set `firstEventMs`, never `firstTextMs`.
 * - Parallel tool executions and permission waits use interval union.
 * - Tool counts are deduplicated by `toolCallId`.
 * - Events from subagents, stale sessions or other threads are ignored.
 * - `finish()` is idempotent: exactly one final record per turn.
 * - Sanitized allowlist only: zero prompt text, tool args/output, error
 *   messages, env vars, headers or credentials ever reach telemetry or logs.
 * - Never writes to or mutates `usage_records`.
 */

export type AcpTelemetryRuntime = 'node' | 'go';
export type AcpTelemetryProfile = 'dsh' | 'legacy';
export type AcpTelemetrySessionOutcome = 'fresh' | 'resumed' | 'reused';
export type AcpTelemetryUsageSource = 'reported' | 'context_only' | 'missing';

export type AcpTelemetrySource =
    | 'user'
    | 'app'
    | 'lead-report'
    | 'thread-send'
    | 'cron'
    | 'background-resume'
    | 'recovery'
    | 'steering-followup'
    | 'email'
    | 'subagent'
    | 'unknown';

export type AcpTelemetryStopReason =
    | 'end_turn'
    | 'stop'
    | 'tool_calls'
    | 'max_tokens'
    | 'cancelled'
    | 'timeout'
    | 'protocol_error'
    | 'error'
    | 'unknown';

export type AcpTelemetryStage =
    | 'accepted'
    | 'exec_start'
    | 'session_prep_start'
    | 'session_prep_end'
    | 'prompt_sent'
    | 'first_event'
    | 'first_text'
    | 'first_visible';

export interface AcpTurnTelemetryV1 {
    schemaVersion: 1;
    turnId: string;
    attempt: number;
    runtime: AcpTelemetryRuntime;
    profile: AcpTelemetryProfile;
    source: AcpTelemetrySource;
    queuedMs: number | null;
    prepareMs: number | null;
    sessionPrepMs: number | null;
    sessionOutcome: AcpTelemetrySessionOutcome | null;
    resumeFallback: boolean;
    firstEventMs: number | null;
    firstTextMs: number | null;
    firstVisibleMs: number | null;
    toolExecMs: number | null;
    toolCount: number;
    permissionWaitMs: number | null;
    totalMs: number;
    stopReason: AcpTelemetryStopReason;
    isIntermediate: boolean;
    usageSource: AcpTelemetryUsageSource;
    contextTokens: number | null;
    contextWindow: number | null;
    observationComplete: boolean;
}

export interface AcpTurnTelemetryMeta {
    turnId?: string | null;
    attempt?: number;
    runtime?: AcpTelemetryRuntime;
    profile?: AcpTelemetryProfile;
    source?: string | null;
    threadId?: string | null;
    sessionId?: string | null;
    log?: (line: string) => void;
}

export interface AcpTelemetryEventScope {
    sessionId?: string | null;
    threadId?: string | null;
    isSubagent?: boolean;
}

export interface TimeInterval {
    start: number;
    end: number;
}

const SAFE_CORRELATION_ID = /^[A-Za-z0-9_.:-]{1,128}$/;

const SOURCE_ALLOWLIST: Record<string, AcpTelemetrySource> = {
    user: 'user',
    chat: 'user',
    app: 'app',
    'lead-report': 'lead-report',
    'thread-send': 'thread-send',
    cron: 'cron',
    'background-resume': 'background-resume',
    recovery: 'recovery',
    'steering-followup': 'steering-followup',
    email: 'email',
    subagent: 'subagent',
    unknown: 'unknown',
};

const STOP_REASON_ALLOWLIST: Record<string, AcpTelemetryStopReason> = {
    end_turn: 'end_turn',
    stop: 'stop',
    'tool-calls': 'tool_calls',
    tool_calls: 'tool_calls',
    max_tokens: 'max_tokens',
    length: 'max_tokens',
    cancelled: 'cancelled',
    aborted: 'cancelled',
    abort: 'cancelled',
    timeout: 'timeout',
    protocol_error: 'protocol_error',
    error: 'error',
    unknown: 'unknown',
};

/** Feature flag: `chat.dshStageTelemetry` (defaults to true; false disables). */
export function dshStageTelemetryEnabled(settings: unknown): boolean {
    if (!settings || typeof settings !== 'object') return true;
    const chat = (settings as { chat?: unknown }).chat;
    if (!chat || typeof chat !== 'object') return true;
    return (chat as { dshStageTelemetry?: unknown }).dshStageTelemetry !== false;
}

export function sanitizeTelemetryTurnId(raw: string | null | undefined): string {
    if (typeof raw !== 'string') return 'unknown';
    const t = raw.trim();
    return SAFE_CORRELATION_ID.test(t) ? t : 'redacted';
}

export function normalizeTelemetrySource(raw: string | null | undefined): AcpTelemetrySource {
    if (typeof raw !== 'string' || !raw.trim()) return 'user';
    const key = raw.trim().toLowerCase();
    return SOURCE_ALLOWLIST[key] ?? 'unknown';
}

export function normalizeTelemetryStopReason(raw: string | null | undefined): AcpTelemetryStopReason {
    if (typeof raw !== 'string' || !raw.trim()) return 'unknown';
    const key = raw.trim().toLowerCase();
    return STOP_REASON_ALLOWLIST[key] ?? 'unknown';
}

/** Merge overlapping [start, end] intervals and return total union duration in integer ms. */
export function unionIntervalDurationMs(intervals: readonly TimeInterval[]): number | null {
    const valid: TimeInterval[] = [];
    for (const iv of intervals) {
        if (!Number.isFinite(iv.start) || !Number.isFinite(iv.end)) continue;
        const start = iv.start;
        const end = iv.end >= start ? iv.end : start;
        valid.push({ start, end });
    }
    if (valid.length === 0) return null;
    valid.sort((a, b) => a.start - b.start || a.end - b.end);
    let total = 0;
    let curStart = valid[0].start;
    let curEnd = valid[0].end;
    for (let i = 1; i < valid.length; i++) {
        const next = valid[i];
        if (next.start <= curEnd) {
            if (next.end > curEnd) curEnd = next.end;
        } else {
            total += curEnd - curStart;
            curStart = next.start;
            curEnd = next.end;
        }
    }
    total += curEnd - curStart;
    return Math.max(0, Math.round(total));
}

function diffMs(start: number | undefined, end: number | undefined): number | null {
    if (start === undefined || end === undefined) return null;
    if (!Number.isFinite(start) || !Number.isFinite(end)) return null;
    return Math.max(0, Math.round(end - start));
}

/** Format a single structured sanitized log line containing ONLY allowlisted fields. */
export function formatAcpStageLog(record: AcpTurnTelemetryV1): string {
    const safe: AcpTurnTelemetryV1 = {
        schemaVersion: 1,
        turnId: sanitizeTelemetryTurnId(record.turnId),
        attempt: Number.isFinite(record.attempt) && record.attempt >= 1 ? Math.trunc(record.attempt) : 1,
        runtime: record.runtime === 'go' ? 'go' : 'node',
        profile: record.profile === 'dsh' ? 'dsh' : 'legacy',
        source: normalizeTelemetrySource(record.source),
        queuedMs: record.queuedMs === null ? null : Math.max(0, Math.round(record.queuedMs)),
        prepareMs: record.prepareMs === null ? null : Math.max(0, Math.round(record.prepareMs)),
        sessionPrepMs: record.sessionPrepMs === null ? null : Math.max(0, Math.round(record.sessionPrepMs)),
        sessionOutcome:
            record.sessionOutcome === 'fresh' || record.sessionOutcome === 'resumed' || record.sessionOutcome === 'reused'
                ? record.sessionOutcome
                : null,
        resumeFallback: Boolean(record.resumeFallback),
        firstEventMs: record.firstEventMs === null ? null : Math.max(0, Math.round(record.firstEventMs)),
        firstTextMs: record.firstTextMs === null ? null : Math.max(0, Math.round(record.firstTextMs)),
        firstVisibleMs: record.firstVisibleMs === null ? null : Math.max(0, Math.round(record.firstVisibleMs)),
        toolExecMs: record.toolExecMs === null ? null : Math.max(0, Math.round(record.toolExecMs)),
        toolCount: Number.isFinite(record.toolCount) && record.toolCount >= 0 ? Math.trunc(record.toolCount) : 0,
        permissionWaitMs: record.permissionWaitMs === null ? null : Math.max(0, Math.round(record.permissionWaitMs)),
        totalMs: Number.isFinite(record.totalMs) ? Math.max(0, Math.round(record.totalMs)) : 0,
        stopReason: normalizeTelemetryStopReason(record.stopReason),
        isIntermediate: Boolean(record.isIntermediate),
        usageSource:
            record.usageSource === 'reported' || record.usageSource === 'context_only' ? record.usageSource : 'missing',
        contextTokens:
            typeof record.contextTokens === 'number' && Number.isFinite(record.contextTokens) && record.contextTokens > 0
                ? Math.round(record.contextTokens)
                : null,
        contextWindow:
            typeof record.contextWindow === 'number' && Number.isFinite(record.contextWindow) && record.contextWindow > 0
                ? Math.round(record.contextWindow)
                : null,
        observationComplete: Boolean(record.observationComplete),
    };
    return `[ACP.Stage] ${JSON.stringify(safe)}`;
}

export interface AcpTurnTelemetryTracker {
    bindSession(sessionId: string | null | undefined): void;
    acceptsEvent(scope?: AcpTelemetryEventScope): boolean;
    mark(stage: AcpTelemetryStage, at?: number): void;
    setQueuedMs(ms: number | null): void;
    setPrepareMs(ms: number | null): void;
    setSessionPrep(info: {
        durationMs?: number | null;
        outcome?: AcpTelemetrySessionOutcome | null;
        resumeFallback?: boolean;
    }): void;
    noteEvent(scope?: AcpTelemetryEventScope, at?: number): boolean;
    noteText(text: string, scope?: AcpTelemetryEventScope, at?: number): boolean;
    noteVisible(scope?: AcpTelemetryEventScope, at?: number): boolean;
    noteToolStart(toolCallId: string, scope?: AcpTelemetryEventScope, at?: number): boolean;
    noteToolEnd(toolCallId: string, scope?: AcpTelemetryEventScope, at?: number): boolean;
    notePermissionStart(waitId?: string, scope?: AcpTelemetryEventScope, at?: number): boolean;
    notePermissionEnd(waitId?: string, scope?: AcpTelemetryEventScope, at?: number): boolean;
    noteUsage(info: {
        hasReportedUsage?: boolean;
        contextTokens?: number | null;
        contextWindow?: number | null;
    }, scope?: AcpTelemetryEventScope): boolean;
    snapshotIntermediate(stopReason?: string | null, at?: number): AcpTurnTelemetryV1;
    finish(stopReason?: string | null, at?: number): AcpTurnTelemetryV1;
    finalized(): AcpTurnTelemetryV1 | null;
}

export function createTurnTelemetry(
    meta: AcpTurnTelemetryMeta,
    clock: () => number = () => performance.now()
): AcpTurnTelemetryTracker {
    const turnId = sanitizeTelemetryTurnId(meta.turnId);
    const attempt = typeof meta.attempt === 'number' && Number.isFinite(meta.attempt) && meta.attempt >= 1 ? Math.trunc(meta.attempt) : 1;
    const runtime: AcpTelemetryRuntime = meta.runtime === 'go' ? 'go' : 'node';
    const profile: AcpTelemetryProfile = meta.profile === 'dsh' ? 'dsh' : 'legacy';
    const source = normalizeTelemetrySource(meta.source);
    const expectedThreadId = meta.threadId?.trim() || null;
    let expectedSessionId = meta.sessionId?.trim() || null;
    const logFn = meta.log ?? (line => console.log(line));

    const createdAt = clock();
    let acceptedAt: number | undefined;
    let execStartAt: number | undefined;
    let sessionPrepStartAt: number | undefined;
    let sessionPrepEndAt: number | undefined;
    let promptSentAt: number | undefined;
    let firstEventAt: number | undefined;
    let firstTextAt: number | undefined;
    let firstVisibleAt: number | undefined;

    // Pre-computed duration overrides (safe across bridge boundaries — never subtract cross-runtime clocks)
    let queuedMsOverride: number | null | undefined;
    let prepareMsOverride: number | null | undefined;
    let sessionPrepMsOverride: number | null | undefined;

    let sessionOutcome: AcpTelemetrySessionOutcome | null = null;
    let resumeFallback = false;

    const toolIds = new Set<string>();
    const activeTools = new Map<string, number>();
    const toolIntervals: TimeInterval[] = [];

    const activePermissions = new Map<string, number>();
    const permissionIntervals: TimeInterval[] = [];
    let permSeq = 0;

    let hasReportedUsage = false;
    let contextTokens: number | null = null;
    let contextWindow: number | null = null;

    let finalRecord: AcpTurnTelemetryV1 | null = null;

    const acceptsEvent = (scope?: AcpTelemetryEventScope): boolean => {
        if (finalRecord) return false;
        if (!scope) return true;
        if (scope.isSubagent) return false;
        if (expectedThreadId && scope.threadId && scope.threadId !== expectedThreadId) return false;
        if (expectedSessionId && scope.sessionId && scope.sessionId !== expectedSessionId) return false;
        return true;
    };

    const buildRecord = (stopReason: string | null | undefined, at: number, isIntermediate: boolean): AcpTurnTelemetryV1 => {
        const queuedMs = queuedMsOverride !== undefined ? queuedMsOverride : diffMs(acceptedAt, execStartAt);
        const prepareMs = prepareMsOverride !== undefined ? prepareMsOverride : diffMs(execStartAt, sessionPrepStartAt);
        const sessionPrepMs =
            sessionPrepMsOverride !== undefined ? sessionPrepMsOverride : diffMs(sessionPrepStartAt, sessionPrepEndAt);

        const allToolIntervals: TimeInterval[] = [...toolIntervals];
        for (const start of activeTools.values()) {
            allToolIntervals.push({ start, end: at });
        }
        const allPermIntervals: TimeInterval[] = [...permissionIntervals];
        for (const start of activePermissions.values()) {
            allPermIntervals.push({ start, end: at });
        }

        const originAt = acceptedAt ?? execStartAt ?? sessionPrepStartAt ?? promptSentAt ?? createdAt;
        const totalMs = Math.max(0, Math.round(at - originAt));

        const usageSource: AcpTelemetryUsageSource = hasReportedUsage
            ? 'reported'
            : contextTokens !== null && contextTokens > 0
              ? 'context_only'
              : 'missing';

        const observationComplete = promptSentAt !== undefined && (acceptedAt !== undefined || execStartAt !== undefined);

        return {
            schemaVersion: 1,
            turnId,
            attempt,
            runtime,
            profile,
            source,
            queuedMs,
            prepareMs,
            sessionPrepMs,
            sessionOutcome,
            resumeFallback,
            firstEventMs: diffMs(promptSentAt, firstEventAt),
            firstTextMs: diffMs(promptSentAt, firstTextAt),
            firstVisibleMs: diffMs(promptSentAt, firstVisibleAt),
            toolExecMs: unionIntervalDurationMs(allToolIntervals),
            toolCount: toolIds.size,
            permissionWaitMs: unionIntervalDurationMs(allPermIntervals),
            totalMs,
            stopReason: normalizeTelemetryStopReason(stopReason),
            isIntermediate,
            usageSource,
            contextTokens,
            contextWindow,
            observationComplete,
        };
    };

    return {
        bindSession(sessionId) {
            if (sessionId && sessionId.trim()) expectedSessionId = sessionId.trim();
        },
        acceptsEvent,
        mark(stage, at = clock()) {
            if (finalRecord) return;
            switch (stage) {
                case 'accepted':
                    if (acceptedAt === undefined) acceptedAt = at;
                    break;
                case 'exec_start':
                    if (execStartAt === undefined) execStartAt = at;
                    break;
                case 'session_prep_start':
                    if (sessionPrepStartAt === undefined) sessionPrepStartAt = at;
                    break;
                case 'session_prep_end':
                    sessionPrepEndAt = at;
                    break;
                case 'prompt_sent':
                    if (promptSentAt === undefined) promptSentAt = at;
                    break;
                case 'first_event':
                    if (firstEventAt === undefined) firstEventAt = at;
                    break;
                case 'first_text':
                    if (firstEventAt === undefined) firstEventAt = at;
                    if (firstTextAt === undefined) firstTextAt = at;
                    break;
                case 'first_visible':
                    if (firstVisibleAt === undefined) firstVisibleAt = at;
                    break;
            }
        },
        setQueuedMs(ms) {
            if (finalRecord) return;
            queuedMsOverride = ms === null || !Number.isFinite(ms) ? null : Math.max(0, Math.round(ms));
        },
        setPrepareMs(ms) {
            if (finalRecord) return;
            prepareMsOverride = ms === null || !Number.isFinite(ms) ? null : Math.max(0, Math.round(ms));
        },
        setSessionPrep(info) {
            if (finalRecord) return;
            if (info.durationMs !== undefined) {
                sessionPrepMsOverride =
                    info.durationMs === null || !Number.isFinite(info.durationMs)
                        ? null
                        : Math.max(0, Math.round(info.durationMs));
            }
            if (info.outcome !== undefined) sessionOutcome = info.outcome;
            if (info.resumeFallback !== undefined) resumeFallback = Boolean(info.resumeFallback);
        },
        noteEvent(scope, at = clock()) {
            if (!acceptsEvent(scope)) return false;
            if (firstEventAt === undefined) firstEventAt = at;
            return true;
        },
        noteText(text, scope, at = clock()) {
            if (!acceptsEvent(scope)) return false;
            if (firstEventAt === undefined) firstEventAt = at;
            if (typeof text === 'string' && text.length > 0 && firstTextAt === undefined) {
                firstTextAt = at;
            }
            return true;
        },
        noteVisible(scope, at = clock()) {
            if (!acceptsEvent(scope)) return false;
            if (firstVisibleAt === undefined) firstVisibleAt = at;
            return true;
        },
        noteToolStart(toolCallId, scope, at = clock()) {
            if (!acceptsEvent(scope)) return false;
            const id = toolCallId.trim();
            if (!id) return false;
            if (firstEventAt === undefined) firstEventAt = at;
            toolIds.add(id);
            if (!activeTools.has(id)) activeTools.set(id, at);
            return true;
        },
        noteToolEnd(toolCallId, scope, at = clock()) {
            if (!acceptsEvent(scope)) return false;
            const id = toolCallId.trim();
            if (!id) return false;
            if (firstEventAt === undefined) firstEventAt = at;
            toolIds.add(id);
            const start = activeTools.get(id);
            if (start !== undefined) {
                activeTools.delete(id);
                toolIntervals.push({ start, end: at });
            }
            return true;
        },
        notePermissionStart(waitId, scope, at = clock()) {
            if (!acceptsEvent(scope)) return false;
            const key = waitId?.trim() || `perm-${++permSeq}`;
            if (!activePermissions.has(key)) activePermissions.set(key, at);
            return true;
        },
        notePermissionEnd(waitId, scope, at = clock()) {
            if (!acceptsEvent(scope)) return false;
            const key = waitId?.trim();
            if (key) {
                const start = activePermissions.get(key);
                if (start !== undefined) {
                    activePermissions.delete(key);
                    permissionIntervals.push({ start, end: at });
                }
                return true;
            }
            const firstKey = activePermissions.keys().next().value;
            if (firstKey !== undefined) {
                const start = activePermissions.get(firstKey)!;
                activePermissions.delete(firstKey);
                permissionIntervals.push({ start, end: at });
            }
            return true;
        },
        noteUsage(info, scope) {
            if (!acceptsEvent(scope)) return false;
            if (info.hasReportedUsage) hasReportedUsage = true;
            if (typeof info.contextTokens === 'number' && Number.isFinite(info.contextTokens) && info.contextTokens > 0) {
                contextTokens = Math.round(info.contextTokens);
            }
            if (typeof info.contextWindow === 'number' && Number.isFinite(info.contextWindow) && info.contextWindow > 0) {
                contextWindow = Math.round(info.contextWindow);
            }
            return true;
        },
        snapshotIntermediate(stopReason = 'tool_calls', at = clock()) {
            return buildRecord(stopReason, at, true);
        },
        finish(stopReason = 'end_turn', at = clock()) {
            if (finalRecord) return finalRecord;
            finalRecord = buildRecord(stopReason, at, false);
            logFn(formatAcpStageLog(finalRecord));
            return finalRecord;
        },
        finalized() {
            return finalRecord;
        },
    };
}
