/**
 * DSH ACP Trigger Isolation — persistent zero-loss delivery queue, state
 * machine, lease recovery, deterministic digesting, and sanitized metrics
 * (Wave 2.2).
 *
 * Go twin: server-go/internal/triggerisolation/delivery.go.
 *
 * State machine:
 *   PENDING -> CLAIMED (with leaseExpiresAt) -> ATTACHED | STARTED -> ACKED
 *   On busy / failed / cancelled or expired lease:
 *   CLAIMED | ATTACHED | STARTED -> PENDING
 *
 * Safety invariants:
 * - Persist BEFORE acknowledging receipt (durable enqueue).
 * - Deduplicate by eventId across all states (re-sending 10x -> 1 logical consumption).
 * - Never ACK on busy, cancel, or send failure.
 * - Urgent event (needs_you / blocked / error / permission_request) breaks
 *   any active digest window immediately.
 * - Switching mode to 'off' stops new isolation and safely drains existing
 *   PENDING events — NEVER wipes or drops them.
 * - Zero LLM calls during aggregation (deterministic digest preserves ALL source eventIds).
 * - Zero prompt/body/credential leakage in metrics or [ACP.Trigger] logs.
 */
import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import {
    DEFAULT_DIGEST_WINDOW_SECONDS,
    DEFAULT_MAX_DELAY_SECONDS,
    type TriggerDecision,
    type TriggerDecisionAction,
    type TriggerIsolationConfig,
} from './acp-trigger-isolation';

export type TriggerEventState = 'PENDING' | 'CLAIMED' | 'ATTACHED' | 'STARTED' | 'ACKED';

export type TriggerAckResult = 'started' | 'attached' | 'delivered' | 'busy' | 'failed' | 'cancelled';

export interface TriggerEventRecord {
    eventId: string;
    threadId: string;
    source: string;
    intent: string;
    action: TriggerDecisionAction;
    priority: string;
    payloadText: string;
    metadataJson: string;
    state: TriggerEventState;
    claimId: string | null;
    claimOwner: string | null;
    leaseExpiresAt: number | null;
    createdAt: number;
    updatedAt: number;
    deadlineAt: number | null;
    urgent: boolean;
}

export interface TriggerEnqueueInput {
    eventId: string;
    threadId: string;
    source: string;
    intent: string;
    action: TriggerDecisionAction;
    priority?: string;
    payloadText: string;
    metadata?: Record<string, unknown>;
    deadlineAt?: number | null;
    urgent?: boolean;
}

export interface TriggerEnqueueOutcome {
    persisted: boolean;
    deduplicated: boolean;
    eventId: string;
    state: TriggerEventState | null;
    storageError?: boolean;
}

export interface TriggerClaimBatch {
    claimId: string;
    threadId: string;
    events: TriggerEventRecord[];
    sourceEventIds: string[];
    urgent: boolean;
    leaseExpiresAt: number;
    digestText: string;
}

export interface TriggerIsolationMetrics {
    eventsReceived: number;
    eventsDeduplicated: number;
    eventsDeferred: number;
    eventsDigested: number;
    eventsAttached: number;
    eventsUrgent: number;
    dshTurnsStarted: number;
    deliveryFailed: number;
    pendingEvents: number;
    oldestPendingAgeMs: number;
}

export interface TriggerEventStore {
    isAvailable(): boolean;
    getByEventId(eventId: string): TriggerEventRecord | null;
    insertIfAbsent(record: TriggerEventRecord): { inserted: boolean; existing: TriggerEventRecord | null };
    listAll(): TriggerEventRecord[];
    listByThread(threadId: string): TriggerEventRecord[];
    updateRecords(records: TriggerEventRecord[]): void;
    /** Atomic conditional PENDING -> CLAIMED transition (zero duplicate claims under concurrency). */
    atomicClaim?(params: {
        threadId: string;
        eventIds?: readonly string[];
        attachOnly?: boolean;
        claimId: string;
        owner: string;
        leaseExpiresAt: number;
        nowMs: number;
    }): TriggerEventRecord[];
}

/**
 * Atomic JSON-file persistent store (writes to tmp + fsync + rename).
 * Survives process crash cleanly and requires zero native bindings in tests.
 */
export class FileTriggerEventStore implements TriggerEventStore {
    private available = true;
    private readonly filePath: string;

    constructor(filePath: string) {
        this.filePath = filePath;
        try {
            fs.mkdirSync(path.dirname(filePath), { recursive: true });
            if (!fs.existsSync(filePath)) {
                this.writeMap(new Map());
            } else {
                this.readMap();
            }
        } catch {
            this.available = false;
        }
    }

    isAvailable(): boolean {
        return this.available;
    }

    private readMap(): Map<string, TriggerEventRecord> {
        if (!fs.existsSync(this.filePath)) return new Map();
        const raw = fs.readFileSync(this.filePath, 'utf8').trim();
        if (!raw) return new Map();
        const parsed = JSON.parse(raw) as { events?: TriggerEventRecord[] };
        const m = new Map<string, TriggerEventRecord>();
        for (const rec of parsed.events ?? []) {
            if (rec && typeof rec.eventId === 'string') {
                m.set(rec.eventId, rec);
            }
        }
        return m;
    }

    private writeMap(m: Map<string, TriggerEventRecord>): void {
        const tmp = `${this.filePath}.tmp.${process.pid}.${crypto.randomBytes(4).toString('hex')}`;
        const body = JSON.stringify({ schemaVersion: 1, events: Array.from(m.values()) });
        const fd = fs.openSync(tmp, 'w', 0o600);
        try {
            fs.writeFileSync(fd, body, 'utf8');
            fs.fsyncSync(fd);
        } finally {
            fs.closeSync(fd);
        }
        fs.renameSync(tmp, this.filePath);
    }

    getByEventId(eventId: string): TriggerEventRecord | null {
        if (!this.available) return null;
        try {
            return this.readMap().get(eventId) ?? null;
        } catch {
            this.available = false;
            return null;
        }
    }

    insertIfAbsent(record: TriggerEventRecord): { inserted: boolean; existing: TriggerEventRecord | null } {
        if (!this.available) throw new Error('trigger event store unavailable');
        const m = this.readMap();
        const existing = m.get(record.eventId);
        if (existing) {
            return { inserted: false, existing };
        }
        m.set(record.eventId, { ...record });
        this.writeMap(m);
        return { inserted: true, existing: null };
    }

    listAll(): TriggerEventRecord[] {
        if (!this.available) return [];
        try {
            return Array.from(this.readMap().values()).sort((a, b) => a.createdAt - b.createdAt || a.eventId.localeCompare(b.eventId));
        } catch {
            this.available = false;
            return [];
        }
    }

    listByThread(threadId: string): TriggerEventRecord[] {
        return this.listAll().filter(r => r.threadId === threadId);
    }

    updateRecords(records: TriggerEventRecord[]): void {
        if (!this.available) throw new Error('trigger event store unavailable');
        const m = this.readMap();
        for (const r of records) {
            m.set(r.eventId, { ...r });
        }
        this.writeMap(m);
    }
}

/**
 * SQLite-backed store compatible with better-sqlite3 / Alma's SQLite DB.
 * Uses the exact same table schema as Go's SQLiteTriggerEventStore.
 */
export interface SqliteLikeDB {
    exec(sql: string): unknown;
    prepare(sql: string): {
        get(...params: unknown[]): unknown;
        all(...params: unknown[]): unknown[];
        run(...params: unknown[]): { changes: number | bigint };
    };
}

export const TRIGGER_EVENTS_SQLITE_SCHEMA = `
CREATE TABLE IF NOT EXISTS dsh_trigger_events (
    event_id TEXT PRIMARY KEY,
    thread_id TEXT NOT NULL,
    source TEXT NOT NULL,
    intent TEXT NOT NULL,
    action TEXT NOT NULL,
    priority TEXT NOT NULL,
    payload_text TEXT NOT NULL,
    metadata_json TEXT NOT NULL,
    state TEXT NOT NULL,
    claim_id TEXT,
    claim_owner TEXT,
    lease_expires_at INTEGER,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    deadline_at INTEGER,
    urgent INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_dsh_trigger_events_thread_state ON dsh_trigger_events(thread_id, state, created_at);
`;

function rowToRecord(row: Record<string, unknown>): TriggerEventRecord {
    return {
        eventId: String(row.event_id),
        threadId: String(row.thread_id),
        source: String(row.source),
        intent: String(row.intent),
        action: String(row.action) as TriggerDecisionAction,
        priority: String(row.priority),
        payloadText: String(row.payload_text),
        metadataJson: String(row.metadata_json),
        state: String(row.state) as TriggerEventState,
        claimId: row.claim_id != null ? String(row.claim_id) : null,
        claimOwner: row.claim_owner != null ? String(row.claim_owner) : null,
        leaseExpiresAt: typeof row.lease_expires_at === 'number' ? row.lease_expires_at : null,
        createdAt: Number(row.created_at),
        updatedAt: Number(row.updated_at),
        deadlineAt: typeof row.deadline_at === 'number' ? row.deadline_at : null,
        urgent: Number(row.urgent) !== 0,
    };
}

export class SqliteTriggerEventStore implements TriggerEventStore {
    private available = true;
    private readonly db: SqliteLikeDB;

    constructor(db: SqliteLikeDB) {
        this.db = db;
        try {
            this.db.exec(TRIGGER_EVENTS_SQLITE_SCHEMA);
        } catch {
            this.available = false;
        }
    }

    isAvailable(): boolean {
        return this.available;
    }

    getByEventId(eventId: string): TriggerEventRecord | null {
        if (!this.available) return null;
        try {
            const row = this.db.prepare('SELECT * FROM dsh_trigger_events WHERE event_id = ?').get(eventId) as
                | Record<string, unknown>
                | undefined;
            return row ? rowToRecord(row) : null;
        } catch {
            this.available = false;
            return null;
        }
    }

    insertIfAbsent(record: TriggerEventRecord): { inserted: boolean; existing: TriggerEventRecord | null } {
        if (!this.available) throw new Error('sqlite trigger event store unavailable');
        const info = this.db
            .prepare(
                `INSERT OR IGNORE INTO dsh_trigger_events
                (event_id, thread_id, source, intent, action, priority, payload_text, metadata_json, state, claim_id, claim_owner, lease_expires_at, created_at, updated_at, deadline_at, urgent)
                VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
            )
            .run(
                record.eventId,
                record.threadId,
                record.source,
                record.intent,
                record.action,
                record.priority,
                record.payloadText,
                record.metadataJson,
                record.state,
                record.claimId,
                record.claimOwner,
                record.leaseExpiresAt,
                record.createdAt,
                record.updatedAt,
                record.deadlineAt,
                record.urgent ? 1 : 0
            );
        if (Number(info.changes) > 0) {
            return { inserted: true, existing: null };
        }
        return { inserted: false, existing: this.getByEventId(record.eventId) };
    }

    listAll(): TriggerEventRecord[] {
        if (!this.available) return [];
        try {
            const rows = this.db
                .prepare('SELECT * FROM dsh_trigger_events ORDER BY created_at ASC, event_id ASC')
                .all() as Array<Record<string, unknown>>;
            return rows.map(rowToRecord);
        } catch {
            this.available = false;
            return [];
        }
    }

    listByThread(threadId: string): TriggerEventRecord[] {
        if (!this.available) return [];
        try {
            const rows = this.db
                .prepare('SELECT * FROM dsh_trigger_events WHERE thread_id = ? ORDER BY created_at ASC, event_id ASC')
                .all(threadId) as Array<Record<string, unknown>>;
            return rows.map(rowToRecord);
        } catch {
            this.available = false;
            return [];
        }
    }

    updateRecords(records: TriggerEventRecord[]): void {
        if (!this.available) throw new Error('sqlite trigger event store unavailable');
        const stmt = this.db.prepare(
            `UPDATE dsh_trigger_events
             SET state = ?, claim_id = ?, claim_owner = ?, lease_expires_at = ?, updated_at = ?, deadline_at = ?, urgent = ?
             WHERE event_id = ?`
        );
        for (const r of records) {
            stmt.run(
                r.state,
                r.claimId,
                r.claimOwner,
                r.leaseExpiresAt,
                r.updatedAt,
                r.deadlineAt,
                r.urgent ? 1 : 0,
                r.eventId
            );
        }
    }

    atomicClaim(params: {
        threadId: string;
        eventIds?: readonly string[];
        attachOnly?: boolean;
        claimId: string;
        owner: string;
        leaseExpiresAt: number;
        nowMs: number;
    }): TriggerEventRecord[] {
        if (!this.available) throw new Error('sqlite trigger event store unavailable');
        const allowedIds = params.eventIds ? new Set(params.eventIds) : null;
        this.db.exec('BEGIN IMMEDIATE');
        try {
            const rows = this.db
                .prepare(`SELECT * FROM dsh_trigger_events WHERE thread_id = ? AND state = 'PENDING' ORDER BY created_at ASC, event_id ASC`)
                .all(params.threadId) as Array<Record<string, unknown>>;
            const claimStmt = this.db.prepare(
                `UPDATE dsh_trigger_events
                 SET state = 'CLAIMED', claim_id = ?, claim_owner = ?, lease_expires_at = ?, updated_at = ?
                 WHERE event_id = ? AND state = 'PENDING'`
            );
            const claimed: TriggerEventRecord[] = [];
            for (const row of rows) {
                const rec = rowToRecord(row);
                if (allowedIds && !allowedIds.has(rec.eventId)) continue;
                if (params.attachOnly && rec.action !== 'ATTACH_NEXT' && rec.action !== 'DIGEST' && rec.action !== 'DEFER') continue;
                const res = claimStmt.run(params.claimId, params.owner, params.leaseExpiresAt, params.nowMs, rec.eventId);
                if (Number(res.changes) === 1) {
                    claimed.push({
                        ...rec,
                        state: 'CLAIMED',
                        claimId: params.claimId,
                        claimOwner: params.owner,
                        leaseExpiresAt: params.leaseExpiresAt,
                        updatedAt: params.nowMs,
                    });
                }
            }
            this.db.exec('COMMIT');
            return claimed;
        } catch (err) {
            try {
                this.db.exec('ROLLBACK');
            } catch {
                /* ignore rollback failure */
            }
            throw err;
        }
    }
}

/** Deterministic, zero-LLM aggregation preserving EVERY source eventId. */
export function buildDeterministicDigest(events: readonly TriggerEventRecord[]): string {
    if (events.length === 0) return '';
    const ids = events.map(e => e.eventId);
    const lines: string[] = [
        `<trigger_digest count="${events.length}" source_event_ids="${ids.join(',')}">`,
    ];
    for (const e of events) {
        const snippet = e.payloadText.trim().slice(0, 600);
        lines.push(`- [${e.eventId}] (${e.source}/${e.intent}${e.urgent ? '/URGENT' : ''}): ${snippet}`);
    }
    lines.push('</trigger_digest>');
    return lines.join('\n');
}

const SAFE_ID_RE = /^[A-Za-z0-9_.:-]{1,128}$/;

function sanitizeLogId(raw: string | null | undefined): string {
    if (!raw) return 'none';
    const t = raw.trim();
    return SAFE_ID_RE.test(t) ? t : 'redacted';
}

/** Single-line sanitized structured log — zero prompt text, zero credentials. */
export function formatTriggerIsolationLog(info: {
    eventId?: string;
    threadId?: string;
    decision: TriggerDecision;
    metrics: TriggerIsolationMetrics;
}): string {
    const safe = {
        eventId: sanitizeLogId(info.eventId),
        threadId: sanitizeLogId(info.threadId),
        mode: info.decision.mode,
        action: info.decision.action,
        rule: info.decision.rule,
        reason: info.decision.reason,
        enforced: info.decision.enforced,
        ...info.metrics,
    };
    return `[ACP.Trigger] ${JSON.stringify(safe)}`;
}

export interface TriggerDeliveryQueueOptions {
    owner?: 'node' | 'go';
    clock?: () => number;
    defaultLeaseMs?: number;
    log?: (line: string) => void;
}

export class TriggerDeliveryQueue {
    private readonly store: TriggerEventStore | null;
    private readonly owner: 'node' | 'go';
    private readonly clock: () => number;
    private readonly defaultLeaseMs: number;
    private readonly logFn: (line: string) => void;
    private claimSeq = 0;

    private eventsReceived = 0;
    private eventsDeduplicated = 0;
    private eventsDeferred = 0;
    private eventsDigested = 0;
    private eventsAttached = 0;
    private eventsUrgent = 0;
    private dshTurnsStarted = 0;
    private deliveryFailed = 0;

    /** In-memory bridge dedup set for already-owned cross-runtime events. */
    private readonly externalOwnedEventIds = new Set<string>();

    constructor(store: TriggerEventStore | null, opts: TriggerDeliveryQueueOptions = {}) {
        this.store = store;
        this.owner = opts.owner ?? 'node';
        this.clock = opts.clock ?? (() => Date.now());
        this.defaultLeaseMs = opts.defaultLeaseMs ?? 60_000;
        this.logFn = opts.log ?? (line => console.log(line));
    }

    isStorageAvailable(): boolean {
        return this.store !== null && this.store.isAvailable();
    }

    /** Record an event already owned/claimed by the peer runtime over trusted bridge. */
    markExternalOwnerHandled(eventId: string): boolean {
        if (!eventId) return false;
        if (this.externalOwnedEventIds.has(eventId)) {
            this.eventsDeduplicated++;
            return false;
        }
        if (this.externalOwnedEventIds.size > 4096) {
            const first = this.externalOwnedEventIds.values().next().value;
            if (first !== undefined) this.externalOwnedEventIds.delete(first);
        }
        this.externalOwnedEventIds.add(eventId);
        return true;
    }

    hasHandledEvent(eventId: string): boolean {
        if (!eventId) return false;
        if (this.externalOwnedEventIds.has(eventId)) return true;
        if (!this.isStorageAvailable()) return false;
        return this.store!.getByEventId(eventId) !== null;
    }

    /** Observe shadow-mode decision without mutating send behavior or enqueuing. */
    recordObservation(decision: TriggerDecision, meta?: { eventId?: string; threadId?: string }): void {
        this.eventsReceived++;
        if (decision.action === 'DEFER') this.eventsDeferred++;
        else if (decision.action === 'DIGEST') this.eventsDigested++;
        else if (decision.action === 'ATTACH_NEXT') this.eventsAttached++;
        else if (decision.action === 'WAKE_NOW' && decision.rule === 3) this.eventsUrgent++;
        this.logFn(
            formatTriggerIsolationLog({
                eventId: meta?.eventId,
                threadId: meta?.threadId,
                decision,
                metrics: this.metrics(),
            })
        );
    }

    /**
     * Persist event durably BEFORE returning accepted.
     * Deduplicates by eventId across all states (P0-31).
     */
    enqueue(input: TriggerEnqueueInput): TriggerEnqueueOutcome {
        if (!this.isStorageAvailable()) {
            return { persisted: false, deduplicated: false, eventId: input.eventId, state: null, storageError: true };
        }
        const now = this.clock();
        if (this.externalOwnedEventIds.has(input.eventId)) {
            this.eventsDeduplicated++;
            return { persisted: false, deduplicated: true, eventId: input.eventId, state: 'ACKED' };
        }
        const rec: TriggerEventRecord = {
            eventId: input.eventId,
            threadId: input.threadId,
            source: input.source,
            intent: input.intent,
            action: input.action,
            priority: input.priority ?? 'normal',
            payloadText: input.payloadText,
            metadataJson: JSON.stringify(input.metadata ?? {}),
            state: 'PENDING',
            claimId: null,
            claimOwner: null,
            leaseExpiresAt: null,
            createdAt: now,
            updatedAt: now,
            deadlineAt: input.deadlineAt ?? null,
            urgent: input.urgent === true || input.priority === 'urgent',
        };
        try {
            const res = this.store!.insertIfAbsent(rec);
            if (!res.inserted) {
                this.eventsDeduplicated++;
                return {
                    persisted: false,
                    deduplicated: true,
                    eventId: input.eventId,
                    state: res.existing?.state ?? 'PENDING',
                };
            }
            this.eventsReceived++;
            if (rec.urgent) this.eventsUrgent++;
            if (rec.action === 'DEFER') this.eventsDeferred++;
            else if (rec.action === 'DIGEST') this.eventsDigested++;
            else if (rec.action === 'ATTACH_NEXT') this.eventsAttached++;
            return { persisted: true, deduplicated: false, eventId: input.eventId, state: 'PENDING' };
        } catch {
            return { persisted: false, deduplicated: false, eventId: input.eventId, state: null, storageError: true };
        }
    }

    /** Reclaim expired CLAIMED / ATTACHED / STARTED leases back to PENDING (crash recovery, P0-33). */
    reclaimExpiredLeases(nowMs: number = this.clock()): number {
        if (!this.isStorageAvailable()) return 0;
        const all = this.store!.listAll();
        const expired: TriggerEventRecord[] = [];
        for (const r of all) {
            if (
                (r.state === 'CLAIMED' || r.state === 'ATTACHED' || r.state === 'STARTED') &&
                r.leaseExpiresAt !== null &&
                r.leaseExpiresAt <= nowMs
            ) {
                expired.push({
                    ...r,
                    state: 'PENDING',
                    claimId: null,
                    claimOwner: null,
                    leaseExpiresAt: null,
                    updatedAt: nowMs,
                });
            }
        }
        if (expired.length > 0) {
            this.store!.updateRecords(expired);
        }
        return expired.length;
    }

    /**
     * Check whether a thread's pending queue is due for delivery right now:
     * - Urgent event present -> immediate (breaks digest window, P0-27 / P0-30)
     * - Mode switched to 'off' -> drain existing PENDING safely (never drop, P0-35 / V20)
     * - Any event past deadline or oldest pending >= maxDelayMs -> escalate (anti-starvation)
     * - Digest/Defer pending oldest >= digestWindowMs -> flush 1 aggregated wakeup (P0-28 / P0-29)
     */
    isThreadDue(threadId: string, config?: Partial<TriggerIsolationConfig>, nowMs: number = this.clock()): boolean {
        if (!this.isStorageAvailable()) return false;
        this.reclaimExpiredLeases(nowMs);
        const pending = this.store!.listByThread(threadId).filter(r => r.state === 'PENDING');
        if (pending.length === 0) return false;
        const digestWindowMs = config?.digestWindowMs ?? DEFAULT_DIGEST_WINDOW_SECONDS * 1000;
        const maxDelayMs = config?.maxDelayMs ?? DEFAULT_MAX_DELAY_SECONDS * 1000;
        if (config?.mode === 'off') return true; // safe drain on rollback (V20 / P0-35)
        if (pending.some(r => r.urgent || r.action === 'WAKE_NOW' || r.action === 'PASS')) return true;
        if (pending.some(r => r.deadlineAt !== null && r.deadlineAt <= nowMs)) return true;
        const oldest = Math.min(...pending.map(r => r.createdAt));
        if (nowMs - oldest >= maxDelayMs) return true;
        const hasDigestOrDefer = pending.some(r => r.action === 'DIGEST' || r.action === 'DEFER');
        if (hasDigestOrDefer && nowMs - oldest >= digestWindowMs) return true;
        return false;
    }

    /** List distinct thread IDs whose pending queue is currently due for delivery. */
    dueThreads(config?: Partial<TriggerIsolationConfig>, nowMs: number = this.clock()): string[] {
        if (!this.isStorageAvailable()) return [];
        this.reclaimExpiredLeases(nowMs);
        const threadIds = new Set<string>();
        for (const r of this.store!.listAll()) {
            if (r.state === 'PENDING') threadIds.add(r.threadId);
        }
        const due: string[] = [];
        for (const tid of threadIds) {
            if (this.isThreadDue(tid, config, nowMs)) due.push(tid);
        }
        return due;
    }

    /** Claim pending events for a thread (all pending or explicit subset) with a lease. */
    claim(
        threadId: string,
        opts: { eventIds?: readonly string[]; leaseMs?: number; attachOnly?: boolean } = {}
    ): TriggerClaimBatch | null {
        if (!this.isStorageAvailable()) return null;
        const now = this.clock();
        this.reclaimExpiredLeases(now);
        this.claimSeq += 1;
        const claimId = `tc-${this.owner}-${now}-${this.claimSeq}`;
        const leaseExpiresAt = now + (opts.leaseMs ?? this.defaultLeaseMs);

        let claimed: TriggerEventRecord[];
        if (typeof this.store!.atomicClaim === 'function') {
            claimed = this.store!.atomicClaim({
                threadId,
                eventIds: opts.eventIds,
                attachOnly: opts.attachOnly,
                claimId,
                owner: this.owner,
                leaseExpiresAt,
                nowMs: now,
            });
        } else {
            const allowedIds = opts.eventIds ? new Set(opts.eventIds) : null;
            const candidates = this.store!
                .listByThread(threadId)
                .filter(r => r.state === 'PENDING')
                .filter(r => (allowedIds ? allowedIds.has(r.eventId) : true))
                .filter(r => (opts.attachOnly ? r.action === 'ATTACH_NEXT' || r.action === 'DIGEST' || r.action === 'DEFER' : true));
            if (candidates.length === 0) return null;
            claimed = candidates.map(r => ({
                ...r,
                state: 'CLAIMED',
                claimId,
                claimOwner: this.owner,
                leaseExpiresAt,
                updatedAt: now,
            }));
            this.store!.updateRecords(claimed);
        }
        if (claimed.length === 0) return null;

        return {
            claimId,
            threadId,
            events: claimed,
            sourceEventIds: claimed.map(e => e.eventId),
            urgent: claimed.some(e => e.urgent || e.action === 'WAKE_NOW'),
            leaseExpiresAt,
            digestText: buildDeterministicDigest(claimed),
        };
    }

    /** Transition CLAIMED -> STARTED or ATTACHED while keeping lease active until ACK. */
    markInFlight(claimId: string, target: 'STARTED' | 'ATTACHED'): boolean {
        if (!this.isStorageAvailable() || !claimId) return false;
        const now = this.clock();
        const matched = this.store!.listAll().filter(r => r.claimId === claimId && r.state === 'CLAIMED');
        if (matched.length === 0) return false;
        this.store!.updateRecords(matched.map(r => ({ ...r, state: target, updatedAt: now })));
        return true;
    }

    /**
     * Acknowledge or release a claimed batch.
     * - started / attached / delivered -> ACKED
     * - busy / failed / cancelled -> MUST return to PENDING (never ACK, P0-32)
     */
    ack(claimId: string, result: TriggerAckResult): { acked: number; released: number } {
        if (!this.isStorageAvailable() || !claimId) return { acked: 0, released: 0 };
        const now = this.clock();
        const matched = this.store!
            .listAll()
            .filter(r => r.claimId === claimId && (r.state === 'CLAIMED' || r.state === 'ATTACHED' || r.state === 'STARTED'));
        if (matched.length === 0) return { acked: 0, released: 0 };

        if (result === 'started' || result === 'attached' || result === 'delivered') {
            this.store!.updateRecords(
                matched.map(r => ({
                    ...r,
                    state: 'ACKED',
                    leaseExpiresAt: null,
                    updatedAt: now,
                }))
            );
            if (result === 'started') this.dshTurnsStarted++;
            return { acked: matched.length, released: 0 };
        }

        // busy / failed / cancelled -> release back to PENDING, never lose!
        if (result === 'failed') this.deliveryFailed++;
        this.store!.updateRecords(
            matched.map(r => ({
                ...r,
                state: 'PENDING',
                claimId: null,
                claimOwner: null,
                leaseExpiresAt: null,
                updatedAt: now,
            }))
        );
        return { acked: 0, released: matched.length };
    }

    /** Locate any tracked event (verifies zero-loss invariant P0-39). */
    inspectEvent(eventId: string): TriggerEventRecord | null {
        if (!this.isStorageAvailable()) return null;
        return this.store!.getByEventId(eventId);
    }

    /** List all pending events for a thread (or all threads if omitted). */
    listPending(threadId?: string): TriggerEventRecord[] {
        if (!this.isStorageAvailable()) return [];
        const list = threadId ? this.store!.listByThread(threadId) : this.store!.listAll();
        return list.filter(r => r.state === 'PENDING');
    }

    metrics(nowMs: number = this.clock()): TriggerIsolationMetrics {
        let pendingEvents = 0;
        let oldestPendingAgeMs = 0;
        if (this.isStorageAvailable()) {
            const pending = this.store!.listAll().filter(r => r.state === 'PENDING');
            pendingEvents = pending.length;
            if (pending.length > 0) {
                const oldest = Math.min(...pending.map(r => r.createdAt));
                oldestPendingAgeMs = Math.max(0, Math.round(nowMs - oldest));
            }
        }
        return {
            eventsReceived: this.eventsReceived,
            eventsDeduplicated: this.eventsDeduplicated,
            eventsDeferred: this.eventsDeferred,
            eventsDigested: this.eventsDigested,
            eventsAttached: this.eventsAttached,
            eventsUrgent: this.eventsUrgent,
            dshTurnsStarted: this.dshTurnsStarted,
            deliveryFailed: this.deliveryFailed,
            pendingEvents,
            oldestPendingAgeMs,
        };
    }
}
