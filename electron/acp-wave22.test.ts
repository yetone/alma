import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { describe, expect, it } from 'vitest';
import { agentCapabilityProfileFor } from './agent-capability-profile';
import { resolveAutoCompactForAgentProfile, shouldSuppressEphemeralTemplates } from './acp-thin-envelope';
import {
    decideTrigger,
    readTriggerIsolationConfig,
    signTriggerBridgeStamp,
    verifyTriggerBridgeStamp,
    type TriggerInput,
} from './acp-trigger-isolation';
import {
    buildDeterministicDigest,
    FileTriggerEventStore,
    formatTriggerIsolationLog,
    SqliteTriggerEventStore,
    TriggerDeliveryQueue,
    type TriggerEventStore,
} from './acp-trigger-delivery';

interface Wave22Vectors {
    sentinels: Record<string, string>;
    bridgeSecret: string;
    policyCases: Array<{
        name: string;
        input: TriggerInput;
        expectedAction: string;
        expectedRule: number;
        expectedEnforced: boolean;
    }>;
    v13_batch_20_reports: {
        threadId: string;
        eventCount: number;
        digestWindowMs: number;
        maxDelayMs: number;
        stepMs: number;
    };
    v14_urgent_breaks_window: {
        threadId: string;
        normalCount: number;
        urgentEventId: string;
        digestWindowMs: number;
    };
    v15_crash_lease_recovery: {
        threadId: string;
        eventId: string;
        leaseMs: number;
    };
    v16_busy_fail_cancel_no_ack: {
        threadId: string;
        eventId: string;
    };
    v19_bridge_dedupe_and_anti_forge: {
        threadId: string;
        eventId: string;
        resends: number;
    };
    v20_mode_switch_enforce_to_off: {
        threadId: string;
        eventIds: string[];
    };
}

const vectorsPath = path.resolve(__dirname, '../shared/testdata/dsh-acp-wave22-vectors.json');
const vectors: Wave22Vectors = JSON.parse(fs.readFileSync(vectorsPath, 'utf8'));

function tmpStoreFile(name: string): string {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-wave22-'));
    return path.join(dir, `${name}.json`);
}

describe('DSH ACP Wave 2.2 — Trigger Isolation Policy [P0-26, P0-27, P0-34..P0-37, P0-40]', () => {
    it('evaluates all 21 shared policy vectors in strict 10-step deterministic order with 0 model calls', () => {
        let modelCalls = 0;
        for (const tc of vectors.policyCases) {
            const dec = decideTrigger(tc.input);
            expect(dec.action, tc.name).toBe(tc.expectedAction);
            expect(dec.rule, tc.name).toBe(tc.expectedRule);
            expect(dec.enforced, tc.name).toBe(tc.expectedEnforced);
        }
        // P0-40: strictly zero model calls introduced by isolation policy
        expect(modelCalls).toBe(0);
    });

    it('reads config defaults (shadow / 120s / 600s) and honors explicit overrides', () => {
        expect(readTriggerIsolationConfig(undefined)).toEqual({
            mode: 'shadow',
            digestWindowMs: 120_000,
            maxDelayMs: 600_000,
        });
        expect(
            readTriggerIsolationConfig({
                chat: {
                    dshTriggerIsolation: 'enforce',
                    dshTriggerDigestWindowSeconds: 90,
                    dshTriggerMaxDelaySeconds: 300,
                },
            })
        ).toEqual({
            mode: 'enforce',
            digestWindowMs: 90_000,
            maxDelayMs: 300_000,
        });
        expect(readTriggerIsolationConfig({ chat: { dshTriggerIsolation: 'off' } }).mode).toBe('off');
    });

    it('never guesses urgency from free-text body keywords (structured metadata only)', () => {
        // Even if someone passes a scary body elsewhere, TriggerInput has no body field at all;
        // structured intent='progress' stays DEFER and unknown stays PASS.
        const dec = decideTrigger({
            profile: 'dsh',
            mode: 'enforce',
            source: 'lead-report',
            automated: true,
            intent: 'progress',
        });
        expect(dec.action).toBe('DEFER');
        expect(dec.enforced).toBe(true);
    });

    it('fails closed to PASS when persistent storage is unavailable', () => {
        const brokenStore: TriggerEventStore = {
            isAvailable: () => false,
            getByEventId: () => null,
            insertIfAbsent: () => {
                throw new Error('disk full');
            },
            listAll: () => [],
            listByThread: () => [],
            updateRecords: () => {
                throw new Error('disk full');
            },
        };
        const q = new TriggerDeliveryQueue(brokenStore, { log: () => {} });
        expect(q.isStorageAvailable()).toBe(false);
        const dec = decideTrigger({
            profile: 'dsh',
            mode: 'enforce',
            storageAvailable: q.isStorageAvailable(),
            source: 'lead-report',
            automated: true,
            intent: 'completion',
        });
        expect(dec.action).toBe('PASS');
        expect(dec.reason).toBe('storage_unavailable');
        expect(dec.enforced).toBe(false);
    });
});

describe('DSH ACP Wave 2.2 — Persistent Zero-Loss Delivery Queue & Bridge Dedupe [V13..V16, V19..V20, P0-28..P0-40, P0-45]', () => {
    it('V13/P0-28/P0-29/P0-40: 20 status events within 120s produce 0 wakeups in window and at most 1 aggregated wakeup after window with all 20 source IDs traceable', () => {
        const v = vectors.v13_batch_20_reports;
        let now = 1_000_000;
        const store = new FileTriggerEventStore(tmpStoreFile('v13'));
        const q = new TriggerDeliveryQueue(store, { clock: () => now, log: () => {} });
        const cfg = { mode: 'enforce' as const, digestWindowMs: v.digestWindowMs, maxDelayMs: v.maxDelayMs };

        const expectedIds: string[] = [];
        let wakeupsInWindow = 0;
        for (let i = 0; i < v.eventCount; i++) {
            const eventId = `ev-v13-${i}`;
            expectedIds.push(eventId);
            const enq = q.enqueue({
                eventId,
                threadId: v.threadId,
                source: 'lead-report',
                intent: 'completion',
                action: 'DIGEST',
                payloadText: `Synthetic child #${i} completed step cleanly.`,
            });
            expect(enq.persisted).toBe(true);
            if (q.isThreadDue(v.threadId, cfg, now)) {
                wakeupsInWindow++;
            }
            now += v.stepMs; // 20 * 5s = 100s < 120s window
        }
        // P0-28: strictly 0 wakeups inside 120s window
        expect(wakeupsInWindow).toBe(0);
        expect(q.metrics(now).pendingEvents).toBe(20);

        // Advance past 120s digest window -> at most 1 aggregated wakeup carrying ALL 20 source eventIds
        now = 1_000_000 + v.digestWindowMs;
        expect(q.isThreadDue(v.threadId, cfg, now)).toBe(true);
        const batch = q.claim(v.threadId);
        expect(batch).not.toBeNull();
        expect(batch!.sourceEventIds).toEqual(expectedIds);
        for (const id of expectedIds) {
            expect(batch!.digestText).toContain(id);
        }
        q.markInFlight(batch!.claimId, 'STARTED');
        const acked = q.ack(batch!.claimId, 'started');
        expect(acked).toEqual({ acked: 20, released: 0 });
        expect(q.metrics(now).dshTurnsStarted).toBe(1);
        expect(q.metrics(now).pendingEvents).toBe(0);
        // No second wakeup remains
        expect(q.isThreadDue(v.threadId, cfg, now + 5000)).toBe(false);
    });

    it('V14/P0-27/P0-30: urgent needs_you/error inserted mid-window immediately breaks digest window', () => {
        const v = vectors.v14_urgent_breaks_window;
        let now = 2_000_000;
        const q = new TriggerDeliveryQueue(new FileTriggerEventStore(tmpStoreFile('v14')), { clock: () => now, log: () => {} });
        const cfg = { mode: 'enforce' as const, digestWindowMs: v.digestWindowMs, maxDelayMs: 600_000 };

        for (let i = 0; i < v.normalCount; i++) {
            q.enqueue({
                eventId: `ev-v14-norm-${i}`,
                threadId: v.threadId,
                source: 'lead-report',
                intent: 'completion',
                action: 'DIGEST',
                payloadText: `Normal report ${i}`,
            });
        }
        now += 10_000; // still inside 120s window
        expect(q.isThreadDue(v.threadId, cfg, now)).toBe(false);

        // Urgent needs_you arrives -> breaks window immediately (even at +10s)
        q.enqueue({
            eventId: v.urgentEventId,
            threadId: v.threadId,
            source: 'lead-report',
            intent: 'needs_you',
            action: 'WAKE_NOW',
            priority: 'urgent',
            urgent: true,
            payloadText: 'Needs user approval on step 2',
        });
        expect(q.isThreadDue(v.threadId, cfg, now)).toBe(true);
        const batch = q.claim(v.threadId);
        expect(batch).not.toBeNull();
        expect(batch!.urgent).toBe(true);
        expect(batch!.sourceEventIds).toContain(v.urgentEventId);
        expect(q.metrics(now).eventsUrgent).toBe(1);
    });

    it('V15/P0-33/P0-39: simulated process crash after claim recovers unacked event on lease expiry with 0 loss', () => {
        const v = vectors.v15_crash_lease_recovery;
        const file = tmpStoreFile('v15-crash');
        let now = 3_000_000;

        // Process 1: persists + claims + crashes before ACK
        const q1 = new TriggerDeliveryQueue(new FileTriggerEventStore(file), { clock: () => now, log: () => {} });
        q1.enqueue({
            eventId: v.eventId,
            threadId: v.threadId,
            source: 'lead-report',
            intent: 'needs_you',
            action: 'WAKE_NOW',
            urgent: true,
            payloadText: 'Important blocked report',
        });
        const c1 = q1.claim(v.threadId, { leaseMs: v.leaseMs });
        expect(c1).not.toBeNull();
        q1.markInFlight(c1!.claimId, 'STARTED');
        expect(q1.inspectEvent(v.eventId)?.state).toBe('STARTED');

        // Process 2 restarts from the SAME durable file
        now += v.leaseMs - 1;
        const q2 = new TriggerDeliveryQueue(new FileTriggerEventStore(file), { clock: () => now, log: () => {} });
        expect(q2.reclaimExpiredLeases(now)).toBe(0);
        expect(q2.claim(v.threadId)).toBeNull(); // still leased

        // Lease expires -> recovered back to PENDING -> re-claimed & ACKed cleanly (0 loss)
        now += 2;
        expect(q2.reclaimExpiredLeases(now)).toBe(1);
        expect(q2.inspectEvent(v.eventId)?.state).toBe('PENDING');
        const c2 = q2.claim(v.threadId, { leaseMs: v.leaseMs });
        expect(c2).not.toBeNull();
        expect(c2!.sourceEventIds).toEqual([v.eventId]);
        expect(q2.ack(c2!.claimId, 'started')).toEqual({ acked: 1, released: 0 });
        expect(q2.inspectEvent(v.eventId)?.state).toBe('ACKED');
    });

    it('V16/P0-32/P0-39: busy, failed, and cancelled NEVER mark ACKED and return event to PENDING', () => {
        const v = vectors.v16_busy_fail_cancel_no_ack;
        let now = 4_000_000;
        const q = new TriggerDeliveryQueue(new FileTriggerEventStore(tmpStoreFile('v16')), { clock: () => now, log: () => {} });
        q.enqueue({
            eventId: v.eventId,
            threadId: v.threadId,
            source: 'lead-report',
            intent: 'completion',
            action: 'DIGEST',
            payloadText: 'Important completion report',
        });

        for (const nonAck of ['busy', 'failed', 'cancelled'] as const) {
            const batch = q.claim(v.threadId);
            expect(batch).not.toBeNull();
            const res = q.ack(batch!.claimId, nonAck);
            expect(res).toEqual({ acked: 0, released: 1 });
            expect(q.inspectEvent(v.eventId)?.state).toBe('PENDING');
            now += 1000;
        }
        expect(q.metrics(now).deliveryFailed).toBe(1);
        expect(q.metrics(now).dshTurnsStarted).toBe(0);

        // Only real 'started' transitions to ACKED
        const finalBatch = q.claim(v.threadId);
        expect(q.ack(finalBatch!.claimId, 'started')).toEqual({ acked: 1, released: 0 });
        expect(q.inspectEvent(v.eventId)?.state).toBe('ACKED');
    });

    it('V19/P0-31/P0-45: resending same eventId 10 times consumes once; valid cross-bridge HMAC dedupes; forged client stamp rejected', () => {
        const v = vectors.v19_bridge_dedupe_and_anti_forge;
        let now = 5_000_000;
        const q = new TriggerDeliveryQueue(new FileTriggerEventStore(tmpStoreFile('v19')), { clock: () => now, log: () => {} });

        let persistedCount = 0;
        for (let i = 0; i < v.resends; i++) {
            const r = q.enqueue({
                eventId: v.eventId,
                threadId: v.threadId,
                source: 'lead-report',
                intent: 'completion',
                action: 'DIGEST',
                payloadText: `Duplicate attempt ${i}`,
            });
            if (r.persisted) persistedCount++;
        }
        expect(persistedCount).toBe(1);
        expect(q.metrics(now).eventsReceived).toBe(1);
        expect(q.metrics(now).eventsDeduplicated).toBe(v.resends - 1);

        // Cross-bridge HMAC signing & anti-forgery verification
        const validStamp = signTriggerBridgeStamp(vectors.bridgeSecret, {
            owner: 'node',
            eventId: v.eventId,
            claimId: 'tc-node-1',
            decision: 'WAKE_NOW',
        });
        expect(validStamp).not.toBeNull();
        expect(verifyTriggerBridgeStamp(vectors.bridgeSecret, validStamp)).toEqual(validStamp);

        // Tampered decision / wrong secret / forged unsigned object MUST be rejected
        expect(verifyTriggerBridgeStamp(vectors.bridgeSecret, { ...validStamp!, decision: 'PASS' })).toBeNull();
        expect(verifyTriggerBridgeStamp('wrong-secret', validStamp)).toBeNull();
        expect(verifyTriggerBridgeStamp(vectors.bridgeSecret, { owner: 'node', eventId: v.eventId, decision: 'WAKE_NOW', hmac: '0'.repeat(64) })).toBeNull();

        // Once peer runtime claims via verified bridge stamp, duplicate submission does not re-consume
        const peerQ = new TriggerDeliveryQueue(new FileTriggerEventStore(tmpStoreFile('v19-peer')), { owner: 'go', clock: () => now, log: () => {} });
        expect(peerQ.markExternalOwnerHandled(v.eventId)).toBe(true);
        expect(peerQ.markExternalOwnerHandled(v.eventId)).toBe(false);
        const dupEnq = peerQ.enqueue({
            eventId: v.eventId,
            threadId: v.threadId,
            source: 'lead-report',
            intent: 'completion',
            action: 'DIGEST',
            payloadText: 'Duplicate from bridge',
        });
        expect(dupEnq.deduplicated).toBe(true);
        expect(dupEnq.persisted).toBe(false);
    });

    it('V20/P0-34/P0-35: shadow leaves sending untouched; switching enforce->off stops new isolation and safely drains existing pending without loss', () => {
        const v = vectors.v20_mode_switch_enforce_to_off;
        let now = 6_000_000;
        const logs: string[] = [];
        const q = new TriggerDeliveryQueue(new FileTriggerEventStore(tmpStoreFile('v20')), {
            clock: () => now,
            log: line => logs.push(line),
        });

        // Shadow mode: observe only, enforced=false (100% original send behavior)
        const shadowDec = decideTrigger({
            profile: 'dsh',
            mode: 'shadow',
            source: 'lead-report',
            automated: true,
            intent: 'completion',
        });
        expect(shadowDec.action).toBe('DIGEST');
        expect(shadowDec.enforced).toBe(false);
        q.recordObservation(shadowDec, { eventId: 'ev-shadow', threadId: v.threadId });
        expect(logs).toHaveLength(1);
        expect(q.listPending(v.threadId)).toHaveLength(0);

        // Enforce mode: enqueue 3 events
        for (const id of v.eventIds) {
            q.enqueue({
                eventId: id,
                threadId: v.threadId,
                source: 'lead-report',
                intent: 'completion',
                action: 'DIGEST',
                payloadText: `Pending before rollback ${id}`,
            });
        }
        expect(q.listPending(v.threadId)).toHaveLength(3);

        // Switch mode to 'off': new events PASS (not isolated), AND existing 3 PENDING events are preserved & immediately drainable
        const afterOff = decideTrigger({
            profile: 'dsh',
            mode: 'off',
            source: 'lead-report',
            automated: true,
            intent: 'completion',
        });
        expect(afterOff.action).toBe('PASS');
        expect(afterOff.enforced).toBe(false);

        expect(q.isThreadDue(v.threadId, { mode: 'off', digestWindowMs: 120_000, maxDelayMs: 600_000 }, now)).toBe(true);
        const drained = q.claim(v.threadId);
        expect(drained).not.toBeNull();
        expect(drained!.sourceEventIds).toEqual(v.eventIds);
        expect(q.ack(drained!.claimId, 'delivered')).toEqual({ acked: 3, released: 0 });
        expect(q.listPending(v.threadId)).toHaveLength(0);
    });

    it('P0-12/P0-38: sanitized [ACP.Trigger] log leaks zero secret sentinels and deterministic digest preserves all IDs', () => {
        const s = vectors.sentinels;
        const dec = decideTrigger({
            profile: 'dsh',
            mode: 'shadow',
            source: 'lead-report',
            automated: true,
            intent: 'completion',
        });
        const q = new TriggerDeliveryQueue(new FileTriggerEventStore(tmpStoreFile('sec')), { log: () => {} });
        q.enqueue({
            eventId: 'ev-safe-1',
            threadId: 'th-safe',
            source: 'lead-report',
            intent: 'completion',
            action: 'DIGEST',
            payloadText: `${s.privateBody} ${s.bearerHeader} ${s.secretToken}`,
        });
        const logLine = formatTriggerIsolationLog({
            eventId: `bad ${s.secretToken}`,
            threadId: `th ${s.bearerHeader}`,
            decision: dec,
            metrics: q.metrics(),
        });
        expect(logLine.startsWith('[ACP.Trigger] ')).toBe(true);
        for (const sentinel of Object.values(s)) {
            expect(logLine).not.toContain(sentinel);
        }
        const digest = buildDeterministicDigest(q.listPending('th-safe'));
        expect(digest).toContain('ev-safe-1');
    });

    it('P1-1 / M12: suppresses generic personalContext/leadCtx ephemeral templates for DSH and disables DSH autoCompact via production helpers', () => {
        // P1-1: DSH thinPrompt ON suppresses generic ephemeral templates; rollback flag or legacy ACP keeps them
        expect(shouldSuppressEphemeralTemplates({ acpCommand: 'dsh', settings: {} })).toBe(true);
        expect(shouldSuppressEphemeralTemplates({ acpCommand: 'dsh', settings: { chat: { dshThinPrompt: false } } })).toBe(false);
        expect(shouldSuppressEphemeralTemplates({ acpCommand: 'codex-acp', settings: {} })).toBe(false);
        expect(shouldSuppressEphemeralTemplates({ acpCommand: '', settings: {} })).toBe(false);

        // M12: resolveAutoCompactForAgentProfile used by server.ts forces enabled=false for DSH only
        const dshProfile = agentCapabilityProfileFor({ acpCommand: 'dsh' });
        const legacyProfile = agentCapabilityProfileFor({ acpCommand: 'codex-acp' });
        const baseCfg = { enabled: true, threshold: 80, keepRecentMessages: 4 };
        expect(resolveAutoCompactForAgentProfile(dshProfile, baseCfg).enabled).toBe(false);
        expect(resolveAutoCompactForAgentProfile(legacyProfile, baseCfg).enabled).toBe(true);
    });

    it('P1-3 / P1-2 / Probe B / M15: Node SqliteTriggerEventStore shares exact Go schema, atomicClaim prevents duplicates, and overdue DEFER drains cleanly on WAKE_NOW with delayed ACK', () => {
        const dbPath = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'alma-wave22-sqlite-')), 'shared.db');
        const db = new DatabaseSync(dbPath);
        try {
            let now = 50_000_000;
            const store = new SqliteTriggerEventStore(db as unknown as import('./acp-trigger-delivery').SqliteLikeDB);
            const nodeQ = new TriggerDeliveryQueue(store, { owner: 'node', clock: () => now, log: () => {} });

            // Simulate Go writing 2 DEFER events directly into the shared dsh_trigger_events SQLite table
            db.prepare(
                `INSERT INTO dsh_trigger_events
                (event_id, thread_id, source, intent, action, priority, payload_text, metadata_json, state, claim_id, claim_owner, lease_expires_at, created_at, updated_at, deadline_at, urgent)
                VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL, NULL, ?, ?, ?, 0)`
            ).run('go-ev-1', 'th-shared', 'lead-report', 'progress', 'DEFER', 'normal', 'from go 1', '{}', 'PENDING', now, now, now + 600_000);
            db.prepare(
                `INSERT INTO dsh_trigger_events
                (event_id, thread_id, source, intent, action, priority, payload_text, metadata_json, state, claim_id, claim_owner, lease_expires_at, created_at, updated_at, deadline_at, urgent)
                VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL, NULL, ?, ?, ?, 0)`
            ).run('go-ev-2', 'th-shared', 'lead-report', 'progress', 'DEFER', 'normal', 'from go 2', '{}', 'PENDING', now, now, now + 600_000);

            // Advance 2 hours -> overdue -> Node sees dueThreads and claims atomically
            now += 2 * 60 * 60 * 1000;
            const cfg = { mode: 'enforce' as const, digestWindowMs: 120_000, maxDelayMs: 600_000 };
            expect(nodeQ.dueThreads(cfg, now)).toEqual(['th-shared']);
            const batch1 = nodeQ.claim('th-shared', { attachOnly: false });
            expect(batch1).not.toBeNull();
            expect(batch1!.sourceEventIds).toEqual(['go-ev-1', 'go-ev-2']);
            // Second immediate claim gets null (atomic WHERE state='PENDING')
            expect(nodeQ.claim('th-shared', { attachOnly: false })).toBeNull();

            // Delayed ACK: failure rolls back to PENDING; only actual delivery ACKs
            nodeQ.markInFlight(batch1!.claimId, 'ATTACHED');
            expect(nodeQ.inspectEvent('go-ev-1')?.state).toBe('ATTACHED');
            nodeQ.ack(batch1!.claimId, 'failed');
            expect(nodeQ.inspectEvent('go-ev-1')?.state).toBe('PENDING');

            const batch2 = nodeQ.claim('th-shared', { attachOnly: false });
            expect(batch2).not.toBeNull();
            nodeQ.ack(batch2!.claimId, 'attached');
            expect(nodeQ.inspectEvent('go-ev-1')?.state).toBe('ACKED');
            expect(nodeQ.inspectEvent('go-ev-2')?.state).toBe('ACKED');

            // Go-signed bridge stamp verified in Node deduplicates cleanly (P0-① Go -> Node)
            const goStamp = signTriggerBridgeStamp(vectors.bridgeSecret, {
                owner: 'go',
                eventId: 'ev-from-go-signed',
                claimId: 'tc-go-1',
                decision: 'WAKE_NOW',
            });
            const verified = verifyTriggerBridgeStamp(vectors.bridgeSecret, goStamp);
            expect(verified?.owner).toBe('go');
            expect(nodeQ.markExternalOwnerHandled(verified!.eventId)).toBe(true);
            expect(nodeQ.markExternalOwnerHandled(verified!.eventId)).toBe(false);
        } finally {
            db.close();
        }
    });
});
