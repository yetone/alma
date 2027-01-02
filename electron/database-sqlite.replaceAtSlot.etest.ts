import { describe, it, expect, beforeEach } from 'vitest';
import fs from 'fs';
import os from 'os';
import path from 'path';
import type { UIMessage } from 'ai';
import { DatabaseService } from './database-sqlite';

/**
 * Rule 9 (CLAUDE.md / PM-155 §2026-07-20 #2): path replacement must be atomic.
 *
 * Retry/edit used to persist `beginReplaceAtSlot()` (activePath truncation) at
 * generation START and insert the replacement row only on the first stream
 * chunk — for image models, minutes later. Any reader entering the thread in
 * that window saw the DB itself return only the truncated prefix: everything
 * after the retry target was gone. The fix made truncation + replacement-row
 * insert + activePath append ONE SQLite transaction.
 *
 * These tests run against the REAL DatabaseService on the REAL better-sqlite3
 * native binding (Electron ABI — see vitest.electron.config.ts) and prove the
 * atomicity by injecting a crash at the exact historical midpoint: after the
 * truncation write, before the path append. Rollback must be total.
 */

const uiMsg = (id: string, role: 'user' | 'assistant'): UIMessage => ({ id, role, parts: [{ type: 'text', text: `text-${id}` }] }) as UIMessage;

let db: DatabaseService;
let threadId: string;
/** DB row ids of the seeded active path [u1, a1, u2, a2]. */
let ids: string[];

const meta = () => (db.getThreadById(threadId)?.metadata ?? {}) as { activePath?: string[]; savedTails?: Record<string, string[]> };
const activePath = () => meta().activePath ?? [];
const savedTails = () => meta().savedTails ?? {};

beforeEach(async () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-etest-'));
    db = new DatabaseService();
    // TS-private, runtime-writable: point the real class at an isolated file.
    (db as unknown as { dbPath: string }).dbPath = path.join(dir, 'test.db');
    await db.initialize();

    threadId = db.createThread('atomicity').id;
    ids = [];
    for (const [id, role] of [
        ['u1', 'user'],
        ['a1', 'assistant'],
        ['u2', 'user'],
        ['a2', 'assistant'],
    ] as const) {
        const [row] = db.addMessage(threadId, uiMsg(id, role), { appendToActivePath: true, depth: ids.length });
        ids.push(row.id);
    }
    expect(activePath()).toEqual(ids); // sanity: seeded path intact
});

describe('replaceAtMessageId end state (successful retry)', () => {
    it('truncates at the slot, appends the replacement, and saves the tail — in one observable step', () => {
        const [v2] = db.addMessage(threadId, uiMsg('a1v2', 'assistant'), {
            appendToActivePath: true,
            replaceAtMessageId: ids[1],
            depth: 1,
        });

        expect(activePath()).toEqual([ids[0], v2.id]);
        // The forward tail is preserved for version switching, not destroyed.
        expect(savedTails()[ids[1]]).toEqual([ids[2], ids[3]]);
        // Old versions remain as rows (history), only the path moved.
        expect(db.getMessageById(ids[1])).toBeDefined();
        expect(db.getMessageById(ids[3])).toBeDefined();
    });

    it('selectVersion restores the saved tail (round trip back to the old branch)', () => {
        const [v2] = db.addMessage(threadId, uiMsg('a1v2', 'assistant'), {
            appendToActivePath: true,
            replaceAtMessageId: ids[1],
            depth: 1,
        });

        const restored = db.selectVersion(threadId, v2.id, ids[1]);

        expect(restored).toEqual(ids); // [u1, a1, u2, a2] — the whole branch is back
        expect(activePath()).toEqual(ids);
        // ...and the v2 branch's (empty) tail is now saved under v2 for switching forward again.
        expect(savedTails()).toHaveProperty(v2.id);
    });

    it('a replaceAtMessageId not on the active path is a no-op truncation, message still appends', () => {
        const [row] = db.addMessage(threadId, uiMsg('a-extra', 'assistant'), {
            appendToActivePath: true,
            replaceAtMessageId: `${threadId}--never-existed`,
            depth: 4,
        });
        expect(activePath()).toEqual([...ids, row.id]);
        expect(savedTails()).toEqual({});
    });
});

describe('failed retry rollback', () => {
    it('atomically restores the old response and its complete forward tail', () => {
        const [replacement] = db.addMessage(threadId, {
            id: 'a1-reasoning-only',
            role: 'assistant',
            parts: [{ type: 'reasoning', text: 'thinking', state: 'done' } as never],
        } as UIMessage, {
            appendToActivePath: true,
            replaceAtMessageId: ids[1],
            slotId: db.getMessageById(ids[1])?.slotId,
            depth: 1,
        });

        expect(activePath()).toEqual([ids[0], replacement.id]);
        expect(db.rollbackFailedReplacement(threadId, ids[1], replacement.id)).toBe(true);

        expect(activePath()).toEqual(ids);
        expect(savedTails()).toEqual({});
        expect(db.getMessageById(replacement.id)).toBeUndefined();
        expect(db.getThreadWithMessages(threadId)?.messages.map(message => message.id)).toEqual(ids);
    });

    it('refuses to roll back a replacement that is no longer the active branch', () => {
        const [replacement] = db.addMessage(threadId, uiMsg('a1v2', 'assistant'), {
            appendToActivePath: true,
            replaceAtMessageId: ids[1],
            slotId: db.getMessageById(ids[1])?.slotId,
            depth: 1,
        });
        db.selectVersion(threadId, replacement.id, ids[1]);

        expect(db.rollbackFailedReplacement(threadId, ids[1], replacement.id)).toBe(false);
        expect(activePath()).toEqual(ids);
        expect(db.getMessageById(replacement.id)).toBeDefined();
    });
});

describe('failed first-attempt cleanup', () => {
    it('deletes a reasoning-only assistant at the active tail without touching prior history', () => {
        const [failed] = db.addMessage(threadId, {
            id: 'assistant-reasoning-only',
            role: 'assistant',
            parts: [{ type: 'reasoning', text: 'thinking', state: 'done' } as never],
        } as UIMessage, {
            appendToActivePath: true,
            depth: 4,
        });

        expect(activePath()).toEqual([...ids, failed.id]);
        expect(db.discardFailedAssistantMessage(threadId, failed.id)).toBe(true);
        expect(activePath()).toEqual(ids);
        expect(db.getMessageById(failed.id)).toBeUndefined();
    });

    it('refuses to delete a failed message after the branch has advanced', () => {
        const [failed] = db.addMessage(threadId, uiMsg('assistant-failed', 'assistant'), {
            appendToActivePath: true,
            depth: 4,
        });
        const [newer] = db.addMessage(threadId, uiMsg('user-newer', 'user'), {
            appendToActivePath: true,
            depth: 5,
        });

        expect(db.discardFailedAssistantMessage(threadId, failed.id)).toBe(false);
        expect(activePath()).toEqual([...ids, failed.id, newer.id]);
        expect(db.getMessageById(failed.id)).toBeDefined();
    });
});

describe('rule 9 atomicity: a crash mid-replacement must roll back EVERYTHING', () => {
    /**
     * Inject a throw on the Nth updateThread call inside the persist
     * transaction. Call 1 = beginReplaceAtSlot's truncation write; call 2 =
     * the activePath append. Failing on call 2 reproduces the historical
     * destructive midpoint: truncation already written, replacement path
     * entry never lands.
     */
    const injectCrashAtUpdateThreadCall = (n: number) => {
        const original = db.updateThread.bind(db);
        let calls = 0;
        (db as unknown as { updateThread: typeof db.updateThread }).updateThread = (...args: Parameters<typeof db.updateThread>) => {
            calls += 1;
            if (calls === n) throw new Error('injected-crash-mid-replace');
            return original(...args);
        };
    };

    it('crash AFTER truncation, BEFORE path append (the historical midpoint) leaves no trace', () => {
        injectCrashAtUpdateThreadCall(2);

        expect(() =>
            db.addMessage(threadId, uiMsg('a1v2', 'assistant'), {
                appendToActivePath: true,
                replaceAtMessageId: ids[1],
                depth: 1,
            })
        ).toThrow('injected-crash-mid-replace');

        // Without the single-transaction fix, this is where a reader saw the
        // truncated prefix persisted in the DB: activePath = [u1]. Total
        // rollback is the invariant:
        expect(activePath()).toEqual(ids); // truncation rolled back
        expect(savedTails()).toEqual({}); // tail save rolled back
        expect(db.getMessageById(`${threadId}--a1v2`)).toBeUndefined(); // insert rolled back
    });

    it('crash DURING the truncation write itself also leaves no trace', () => {
        injectCrashAtUpdateThreadCall(1);

        expect(() =>
            db.addMessage(threadId, uiMsg('a1v2', 'assistant'), {
                appendToActivePath: true,
                replaceAtMessageId: ids[1],
                depth: 1,
            })
        ).toThrow('injected-crash-mid-replace');

        expect(activePath()).toEqual(ids);
        expect(savedTails()).toEqual({});
        expect(db.getMessageById(`${threadId}--a1v2`)).toBeUndefined();
    });

    it('after a rolled-back crash, the same replacement succeeds cleanly (no stranded state)', () => {
        injectCrashAtUpdateThreadCall(2);
        expect(() => db.addMessage(threadId, uiMsg('a1v2', 'assistant'), { appendToActivePath: true, replaceAtMessageId: ids[1], depth: 1 })).toThrow();

        // The injected wrapper crashed once (call counter passed n) — retry now goes through.
        const [v2] = db.addMessage(threadId, uiMsg('a1v2', 'assistant'), {
            appendToActivePath: true,
            replaceAtMessageId: ids[1],
            depth: 1,
        });
        expect(activePath()).toEqual([ids[0], v2.id]);
        expect(savedTails()[ids[1]]).toEqual([ids[2], ids[3]]);
    });
});

describe('concurrent edit while old assistant reply is in flight', () => {
    it('does not append a stale assistant reply whose parentId was replaced out of activePath', () => {
        // Edit u2 -> u2v2 (truncates u2 and a2 into savedTails[u2]).
        const [u2v2] = db.addMessage(threadId, uiMsg('u2v2', 'user'), {
            parentId: ids[1],
            appendToActivePath: true,
            replaceAtMessageId: ids[2],
            slotId: db.getMessageById(ids[2])?.slotId,
            depth: 2,
        });
        expect(activePath()).toEqual([ids[0], ids[1], u2v2.id]);

        // An in-flight reply from the replaced u2 branch persists with appendToActivePath: true.
        const [staleAssistant] = db.addMessage(threadId, uiMsg('a2-stale', 'assistant'), {
            parentId: ids[2],
            appendToActivePath: true,
            depth: 3,
        });

        // The row is preserved on the old branch, but must not enter the new activePath.
        expect(db.getMessageById(staleAssistant.id)?.parentId).toBe(ids[2]);
        expect(activePath()).toEqual([ids[0], ids[1], u2v2.id]);

        // The new branch's reply (parentId = u2v2) appends normally.
        const [freshAssistant] = db.addMessage(threadId, uiMsg('a2-fresh', 'assistant'), {
            parentId: u2v2.id,
            appendToActivePath: true,
            depth: 3,
        });
        expect(activePath()).toEqual([ids[0], ids[1], u2v2.id, freshAssistant.id]);
    });
});
