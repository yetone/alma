import { convertToModelMessages, type UIMessage } from 'ai';
import { describe, expect, it } from 'vitest';
import { buildEffectiveMessages, busyDispatchNote, type CompactionViewRow } from './compaction-view';
import { DEFAULT_PERSONAL_SETTINGS, mainThreadContextText } from './personal/policy';
import { retryPromptAfterFailedAttempt } from './retryResume';
import { GenerationRetryBudget } from './services/generationRetryBudget';

const text = (id: string, value: string, role: UIMessage['role'] = 'user'): UIMessage => ({ id, role, parts: [{ type: 'text', text: value, state: 'done' }] });
const row = (message: UIMessage, metadata: CompactionViewRow['metadata'] = {}): CompactionViewRow => ({
    id: `thread--${message.id}`,
    message,
    createdAt: '2026-12-29T11:23:41.202Z',
    metadata,
});
const ask = row(text('u', 'start'));
const busy = row(text('user-steer-1', 'wait'), { steering: true, personalBusy: false, sentAtTimeZone: 'Asia/Shanghai' });
const queued = { ...busy.message, id: busy.id };
const toolStep = row({
    id: 'a',
    role: 'assistant',
    parts: [{ type: 'tool-Look', toolCallId: 'c1', state: 'output-available', input: {}, output: 'seen' }],
});
const retry = (current: UIMessage[], rows: CompactionViewRow[]) => retryPromptAfterFailedAttempt(current, rows, buildEffectiveMessages(rows));

describe('a busy main conversation requeues a steer by storage id', () => {
    it('replays the completed step followed by one user message, even on a second retry', async () => {
        const step = row(text('a', 'finished', 'assistant'));
        const rows = [ask, step, busy];
        const current = [...buildEffectiveMessages([ask]), queued];
        const first = retry(current, rows);
        const expected = await convertToModelMessages(buildEffectiveMessages(rows));
        expect(await convertToModelMessages(first.messages)).toEqual(expected);
        expect(first.messages.map(m => m.id)).toEqual(['u', 'a', 'user-steer-1']);
        expect(first).toMatchObject({ added: 2, progressed: false, rebased: false });
        expect(retry(first.messages, rows)).toEqual({ ...first, added: 0 });
        expect(current[1].id).toBe(busy.id);
    });

    it('keeps the tool pair in order, a separate identical request and its inline attachment', async () => {
        const second = text('user-steer-2', 'wait');
        const inline: UIMessage = { ...second, parts: [...second.parts, { type: 'file', mediaType: 'image/png', url: 'data:image/png;base64,AA==' }] };
        const stored = row(
            { ...second, parts: [...second.parts, { type: 'file', mediaType: 'image/png', url: 'https://example.invalid/cached' }] },
            { steering: true }
        );
        const rows = [ask, toolStep, busy, stored];
        const result = retry([ask.message, queued, inline], rows);
        const model = await convertToModelMessages(result.messages);
        expect(model.map(m => m.role)).toEqual(['user', 'assistant', 'tool', 'user', 'user']);
        expect(result.messages.map(m => m.id)).toEqual(['u', 'a', 'user-steer-1', 'user-steer-2']);
        expect(result.messages.at(-1)).toBe(inline);
        expect(result).toMatchObject({ added: 2, progressed: true, rebased: false });
    });

    it.each([false, true])('removes a late queue copy after a retry already read the row (new assistant step: %s)', async withStep => {
        const rows = [ask, busy];
        const first = retry(buildEffectiveMessages([ask]), rows);
        const current = [...first.messages, queued];
        if (withStep) rows.push(toolStep);
        const next = retry(current, rows);
        expect(await convertToModelMessages(next.messages)).toEqual(await convertToModelMessages(buildEffectiveMessages(rows)));
        expect(next).toMatchObject({ added: withStep ? 1 : 0, progressed: withStep, rebased: false });
        expect(current).toHaveLength(3);
    });

    it('keeps the retry budget after a completed tool step and a failure in a new bubble', () => {
        const resumed = retry([ask.message, queued], [ask, toolStep, busy]);
        const budget = GenerationRetryBudget.from(4, 4);
        expect(budget.fail()).toBe(true);
        // Both retry drivers require more than one newly read row when the last bubble had no finished step.
        if (resumed.progressed && resumed.added > 1) budget.progressed();
        expect(budget.fail()).toBe(true);
        expect(resumed.added).toBe(2);
    });

    it('does not treat an independent UI id as a storage alias', () => {
        const custom = row(text(busy.id, 'independent'));
        const current = buildEffectiveMessages([custom]);
        for (const steer of [busy, row(busy.message, { steering: true, steeringState: 'queued' })]) {
            const result = retry(current, [custom, steer]);
            expect(result.messages).toEqual(buildEffectiveMessages([custom, steer]));
        }
    });

    it('replays several busy rows in path order when their side replies finish out of order', () => {
        const other = row(text('user-steer-2', 'wait'), { steering: true, personalBusy: false });
        const earlier = retry(buildEffectiveMessages([ask]), [ask, busy]);
        const current = [...earlier.messages, { ...other.message, id: other.id }, queued];
        expect(retry(current, [ask, busy, other]).messages).toEqual(buildEffectiveMessages([ask, busy, other]));
    });

    it('uses the released row when the earlier retry still saw a pending side reply', () => {
        const pending = row(busy.message, { ...busy.metadata, personalBusy: true });
        const first = retry(buildEffectiveMessages([ask]), [ask, pending]);
        const next = retry([...first.messages, queued], [ask, busy]);
        expect(next.messages).toEqual(buildEffectiveMessages([ask, busy]));
    });

    it.each(['zero', 'tool', 'compact'])('keeps the follow-up context when the second steer is released (%s)', async mode => {
        // A starts the follow-up while B is pending. The turn prepends its context to B's sent-at part.
        const replyTo = { messageId: 'u', threadId: 'thread', role: 'user', excerpt: 'start' };
        const second = row(text('user-steer-2', 'second'), { ...busy.metadata, replyTo });
        const pending = row(second.message, { ...second.metadata, personalBusy: true });
        const current = buildEffectiveMessages([ask, busy, pending]);
        const [stamp, note, ...body] = current[2].parts;
        if (stamp.type !== 'text') throw new Error('missing sent-at part');
        expect(note).toEqual({ type: 'text', text: busyDispatchNote({ personalBusy: true }) });
        expect(body).toHaveLength(2);
        expect(stamp.text).toContain('[Message sent-at:');
        const prefix = mainThreadContextText(DEFAULT_PERSONAL_SETTINGS, []);
        const head = { ...stamp, text: `${prefix}\n\n${stamp.text}` };
        current[2] = { ...current[2], parts: [head, note, ...body] };
        current.push({ ...second.message, id: second.id });
        const rows = [ask, busy, second];
        if (mode !== 'zero') rows.push(toolStep);
        if (mode === 'compact') {
            rows[0] = row(ask.message, { isCompacted: true });
            rows.push(row(text('summary', 'divider', 'assistant'), { isCompactionIndicator: true, compactionSummary: 'earlier', liveTurnMessageId: 'a' }));
        }
        const before = structuredClone({ current, rows });
        const result = retry(current, rows);
        const expected = buildEffectiveMessages(rows);
        expected[2] = { ...expected[2], parts: [head, ...body] };
        expect(result.rebased).toBe(mode === 'compact');
        expect(result.added).toBe(mode === 'zero' ? 0 : mode === 'tool' ? 1 : 2);
        expect(await convertToModelMessages(result.messages)).toEqual(await convertToModelMessages(expected));
        expect(retry(result.messages, rows).messages).toEqual(result.messages);
        expect({ current, rows }).toEqual(before);
    });

    it('keeps a user-authored copy of the exact pending note and independent in-memory edits', () => {
        const written = text('user-steer-3', busyDispatchNote({ personalBusy: true })!);
        const saved = row(written, busy.metadata);
        const [prior] = buildEffectiveMessages([saved]);
        for (const edit of [text('extra', 'local edit'), written]) {
            const edited = { ...prior, parts: [...prior.parts, ...edit.parts] };
            expect(retry([edited, { ...written, id: saved.id }], [saved]).messages).toEqual([edited]);
        }
    });

    it('removes only the generated note when the user quotes it and the turn holds an inline file', () => {
        const written = text('user-steer-3', busyDispatchNote({ personalBusy: true })!);
        const saved = row(written, busy.metadata);
        const [prior] = buildEffectiveMessages([row(written, { ...busy.metadata, personalBusy: true })]);
        const file = { type: 'file' as const, mediaType: 'image/png', url: 'data:image/png;base64,AA==' };
        const copy = { ...prior, parts: [...prior.parts, file] };
        const result = retry([copy, { ...written, id: saved.id }], [saved]);
        expect(result.messages[0].parts).toEqual([...buildEffectiveMessages([saved])[0].parts, file]);
        expect(result.messages[0].parts.at(-1)).toBe(file);
    });

    it('uses the surviving parts when compaction moves the boundary inside the released steer', () => {
        const whole = { ...busy.message, parts: [...busy.message.parts, ...text('tail', 'survives').parts] };
        const [prior] = buildEffectiveMessages([row(whole, { ...busy.metadata, personalBusy: true })]);
        const rows = [row(whole, { ...busy.metadata, compactedPartsBefore: 1 })];
        const result = retry([prior, { ...whole, id: busy.id }], rows);
        expect(result.rebased).toBe(true);
        expect(result.messages).toEqual(buildEffectiveMessages(rows));
    });

    it('preserves an unlinked message after a known busy row and keeps inline parts on the UI copy', () => {
        const inline: UIMessage = {
            ...busy.message,
            parts: [...busy.message.parts, { type: 'file', mediaType: 'image/png', url: 'data:image/png;base64,AA==' }],
        };
        const other = text('unlinked', 'wait');
        expect(retry([inline, other, queued], [busy]).messages).toEqual([inline, other]);
        expect(retry([queued, other], [busy]).messages).toEqual([...buildEffectiveMessages([busy]), other]);
    });

    it('keeps unlinked messages and never guesses by suffix, text, or timestamp', () => {
        const unrelated = { ...queued, id: `elsewhere--${busy.message.id}` };
        expect(retry([unrelated], [busy]).messages.map(m => m.id)).toEqual([unrelated.id, busy.message.id]);
        expect(retry([queued], []).messages).toEqual([queued]);
        expect(retry([queued], [row(busy.message)]).messages.map(m => m.id)).toEqual([queued.id, busy.message.id]);
    });

    it('keeps the effective row once after compaction and never restores a compacted steer', () => {
        const summary = row(text('summary', 'divider', 'assistant'), { isCompactionIndicator: true, compactionSummary: 'earlier', liveTurnMessageId: 'a' });
        const current = [ask.message, queued];
        const rows = [row(ask.message, { isCompacted: true }), busy, summary];
        const result = retry(current, rows);
        expect(result.rebased).toBe(true);
        expect(result.messages).toEqual(buildEffectiveMessages(rows));
        expect(retry(current, [ask, row(busy.message, { steering: true, isCompacted: true }), summary]).messages.map(m => m.id)).toEqual(['u', 'summary']);
    });
});
