import { describe, it, expect, beforeEach } from 'vitest';
import fs from 'fs';
import os from 'os';
import path from 'path';
import type { UIMessage } from 'ai';
import { DatabaseService } from './database-sqlite';

/**
 * activePath slot-dedupe (the "duplicate user message in an old thread" bug).
 *
 * A legal activePath holds at most ONE member per slot; retry/edit versions
 * share a slot and selectVersion swaps which member is on the path. The
 * pre-integrity-check era could persist SEVERAL versions of one slot into the
 * path simultaneously — rendered as adjacent identical bubbles whose action
 * icons differ (per-version metadata), and the extension-only audit could
 * never remove them, so old threads never self-healed. Field evidence: a
 * production DB scan found threads with up to 8 versions of one slot in the
 * path at once.
 *
 * getThreadWithMessages must (a) return the deduped list, keeping the LAST
 * occurrence per slot (= most recently selected version), and (b) persist the
 * sanitized path so the store heals once, not on every read.
 */

const uiMsg = (id: string, role: 'user' | 'assistant'): UIMessage => ({ id, role, parts: [{ type: 'text', text: `text-${id}` }] }) as UIMessage;

let db: DatabaseService;
let threadId: string;

const storedPath = () => ((db.getThreadById(threadId)?.metadata ?? {}) as { activePath?: string[] }).activePath ?? [];

beforeEach(async () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-etest-'));
    db = new DatabaseService();
    (db as unknown as { dbPath: string }).dbPath = path.join(dir, 'test.db');
    await db.initialize();
    threadId = db.createThread('slot-dedupe').id;
});

describe('activePath after deleting the tail', () => {
    // A historical steer and the reply that continued the conversation
    // share a parent but not a slot. Both were on the path before DELETE.
    const seed = (count: number, selection: 'both' | 'short' | 'long') => {
        const add = (id: string, parentId?: string) => db.addMessage(threadId, uiMsg(id, 'assistant'), { parentId, skipFtsIndex: true })[0].id;
        const root = db.addMessage(threadId, uiMsg('root', 'user'))[0].id;
        const steer = db.addMessage(threadId, uiMsg('steer', 'user'), { parentId: root })[0].id;
        const short = [steer, add('short', steer)];
        const long: string[] = [];
        for (let i = 0; i < count; i++) long.push(add(`reply${i}`, long.at(-1) ?? root));
        const kept = [root, ...(selection === 'long' ? [] : short), ...(selection === 'short' ? [] : long)];
        return { kept, add, root, short, long };
    };

    it.each([
        ['both', 1],
        ['both', 10],
        ['short', 1],
        ['long', 1],
    ] as const)('keeps the visible messages across reads (%s, %i deleted)', (selection, deleted) => {
        const { kept, add } = seed(3, selection);
        const activePath = [...kept];
        for (let i = 0; i < deleted; i++) activePath.push(add(`tail${i}`, activePath.at(-1)));
        db.updateThread(threadId, { metadata: { activePath, _activePathRebuilt: true } });
        for (const id of activePath.slice(kept.length)) expect(db.deleteMessage(id)).toBe(true);

        for (let i = 0; i < 3; i++) {
            expect(db.getThreadWithMessages(threadId)?.messages.map(m => m.id)).toEqual(kept);
            expect(storedPath()).toEqual(kept);
        }
    });

    it('still repairs a path missing a parent and extends a truncated prefix', () => {
        const { root, short, long } = seed(3, 'both');
        for (const activePath of [[root, short[1], long[0]], [root, long[0]]]) {
            db.updateThread(threadId, { metadata: { activePath, _activePathRebuilt: false } });
            expect(db.getThreadWithMessages(threadId)?.messages.map(m => m.id)).toEqual([root, ...long]);
            expect(storedPath()).toEqual([root, ...long]);
        }
    });

    it('respects a retry switch made between cleanup and migration', () => {
        const { kept, add, root, short, long } = seed(3, 'both');
        const [retry] = db.addMessage(threadId, uiMsg('retry', 'assistant'), { parentId: root, slotId: long[0] });
        const tail = add('tail', kept.at(-1));
        db.updateThread(threadId, { metadata: { activePath: [...kept, tail], _activePathRebuilt: true } });
        expect(db.deleteMessage(tail)).toBe(true);
        expect(db.getThreadWithMessages(threadId)?.messages.map(m => m.id)).toEqual(kept);
        db.selectVersion(threadId, long[0], retry.id);
        expect(db.getThreadWithMessages(threadId)?.messages.map(m => m.id)).toEqual([root, ...short, retry.id]);
        db.selectVersion(threadId, retry.id, long[0]);
        expect(db.getThreadWithMessages(threadId)?.messages.map(m => m.id)).toEqual(kept);
    });

    const deleteLastOfTwo = (count: number) => {
        const { kept, add } = seed(count, 'both');
        const tail0 = add('tail0', kept.at(-1));
        const tail1 = add('tail1', tail0);
        db.updateThread(threadId, { metadata: { activePath: [...kept, tail0, tail1], _activePathRebuilt: true } });
        expect(db.deleteMessage(tail1)).toBe(true);
        return { kept, tail0 };
    };

    it('keeps the remaining history when another deletion follows the first read', () => {
        const { kept, tail0 } = deleteLastOfTwo(147);
        expect(db.getThreadWithMessages(threadId)?.messages.map(m => m.id)).toEqual([...kept, tail0]);
        expect(db.deleteMessage(tail0)).toBe(true);
        for (let i = 0; i < 3; i++) {
            expect(db.getThreadWithMessages(threadId)?.messages.map(m => m.id)).toEqual(kept);
            expect(storedPath()).toEqual(kept);
        }
    });

    it('accepts a surviving page anchor after another deletion during cleanup', () => {
        const { kept, tail0 } = deleteLastOfTwo(414);
        const last = db.getThreadWithMessages(threadId, { tail: 300 })!;
        expect([last.messagesOffset, last.messagesTotal]).toEqual([118, 418]);
        expect(db.deleteMessage(tail0)).toBe(true);
        const first = db.getThreadWithMessages(threadId, { before: last.messages[0].id, limit: 300 });
        expect(first?.messagesTotal).toBe(417);
        expect(first?.messages.map(m => m.id)).toEqual(kept.slice(0, 118));
        expect(storedPath()).toEqual(kept);
    });

    it('keeps the anchor returned by the first tail page', () => {
        const { kept, add } = seed(414, 'both');
        const tail = add('tail', kept.at(-1));
        db.updateThread(threadId, { metadata: { activePath: [...kept, tail], _activePathRebuilt: true } });
        expect(db.deleteMessage(tail)).toBe(true);
        const last = db.getThreadWithMessages(threadId, { tail: 300 })!;
        expect([last.messagesOffset, last.messagesTotal]).toEqual([117, 417]);
        const first = db.getThreadWithMessages(threadId, { before: last.messages[0].id, limit: 300 });
        expect(first?.messagesOffset).toBe(0);
        expect(first?.messagesTotal).toBe(417);
        expect([...first!.messages, ...last.messages].map(m => m.id)).toEqual(kept);
        expect(storedPath()).toEqual(kept);
        expect(db.getThreadWithMessages(threadId, { before: tail })).toBeNull();
    });
});

describe('activePath slot dedupe on read', () => {
    it('collapses multiple same-slot versions to the LAST occurrence and persists the healed path', () => {
        // u1 -> a1, then an edit-resend creates u2 as a SECOND VERSION of u1's slot.
        const [u1] = db.addMessage(threadId, uiMsg('u1', 'user'), { appendToActivePath: true, depth: 0 });
        const [a1] = db.addMessage(threadId, uiMsg('a1', 'assistant'), { appendToActivePath: true, depth: 1, parentId: u1.id });
        const [u2] = db.addMessage(threadId, uiMsg('u2', 'user'), {
            appendToActivePath: true,
            depth: 0,
            slotId: u1.slotId ?? u1.id,
            replaceAtMessageId: u1.id,
        });

        // Simulate the historical corruption: force BOTH versions of the slot
        // into the path simultaneously (the shape the removed integrity check
        // allowed and the extension-only audit can never undo).
        const meta = (db.getThreadById(threadId)!.metadata ?? {}) as Record<string, unknown>;
        db.updateThread(threadId, { metadata: { ...meta, activePath: [u1.id, u2.id, a1.id], _activePathRebuilt: true } });
        expect(storedPath()).toEqual([u1.id, u2.id, a1.id]); // corrupted: two members of one slot

        const thread = db.getThreadWithMessages(threadId)!;

        // (a) Returned messages: exactly one member of the slot — the LAST occurrence (u2).
        expect(thread.messages.map(m => m.id)).toEqual([u2.id, a1.id]);
        // Version chips still see both versions of the slot.
        expect(thread.messages[0].metadata?.versionCount).toBe(2);

        // (b) The healed path is persisted — the store fixed itself once.
        expect(storedPath()).toEqual([u2.id, a1.id]);

        // (c) Second read is stable (no repeated healing, same result).
        const again = db.getThreadWithMessages(threadId)!;
        expect(again.messages.map(m => m.id)).toEqual([u2.id, a1.id]);
    });

    it('keeps a legal path (one member per slot) untouched', () => {
        const [u1] = db.addMessage(threadId, uiMsg('u1', 'user'), { appendToActivePath: true, depth: 0 });
        const [a1] = db.addMessage(threadId, uiMsg('a1', 'assistant'), { appendToActivePath: true, depth: 1, parentId: u1.id });

        const before = storedPath();
        const thread = db.getThreadWithMessages(threadId)!;

        expect(thread.messages.map(m => m.id)).toEqual([u1.id, a1.id]);
        expect(storedPath()).toEqual(before);
    });

    it('heals the extreme field shape: many versions of one slot all in the path', () => {
        const [u1] = db.addMessage(threadId, uiMsg('u1', 'user'), { appendToActivePath: true, depth: 0 });
        const slot = u1.slotId ?? u1.id;
        const versions = [u1.id];
        for (let i = 2; i <= 8; i++) {
            const [v] = db.addMessage(threadId, uiMsg(`u1v${i}`, 'user'), { depth: 0, slotId: slot });
            versions.push(v.id);
        }
        const meta = (db.getThreadById(threadId)!.metadata ?? {}) as Record<string, unknown>;
        db.updateThread(threadId, { metadata: { ...meta, activePath: versions, _activePathRebuilt: true } });

        const thread = db.getThreadWithMessages(threadId)!;

        expect(thread.messages.map(m => m.id)).toEqual([versions[versions.length - 1]]);
        expect(thread.messages[0].metadata?.versionCount).toBe(8);
        expect(storedPath()).toEqual([versions[versions.length - 1]]);
    });
});
