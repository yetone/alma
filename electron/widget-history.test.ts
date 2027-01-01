import { describe, expect, it } from 'vitest';
import { convertToModelMessages, type UIMessage } from 'ai';

import { buildEffectiveMessages } from './compaction-view';
import { estimateMessagesTokens } from './token-counter';
import { withSanitizedModelMessages } from './modelMessageSanitizer';

/** The longest string OpenAI takes in one field (string_above_max_length). */
const OPENAI_STRING_MAX = 1_048_576;

type Part = { type: string; toolCallId?: string; input?: unknown };

function widget(id: string, version: number, html: unknown, extra: Record<string, unknown> = {}) {
    return {
        type: 'tool-widgetRenderer',
        toolCallId: id,
        state: 'output-available',
        input: { title: 'Sales', description: 'By region', html, cardId: 'card_1', version },
        output: { rendered: true, cardId: 'card_1', version },
        ...extra,
    };
}

function thread(...parts: unknown[]) {
    const messages = [
        { id: 'u1', role: 'user', parts: [{ type: 'text', text: 'draw it' }] },
        { id: 'a1', role: 'assistant', parts: [...parts, { type: 'text', text: 'done' }] },
        { id: 'u2', role: 'user', parts: [{ type: 'text', text: 'something else' }] },
    ] as unknown as UIMessage[];
    return messages.map(message => ({ id: `t--${message.id}`, message, metadata: null }));
}

/** What a later turn sends: the stored rows through the real view and conversion. */
async function sent(rows: ReturnType<typeof thread>) {
    const messages = withSanitizedModelMessages(await convertToModelMessages(buildEffectiveMessages(rows)));
    const parts = messages.flatMap(m => (Array.isArray(m.content) ? (m.content as Part[]) : []));
    const args = (id: string) => JSON.stringify(parts.find(p => p.type === 'tool-call' && p.toolCallId === id)?.input);
    const results = parts.filter(p => p.type === 'tool-result').map(p => p.toolCallId);
    return { args, results };
}

// Under the limit as text, over it once its quotes and newlines are escaped.
const big = '<i a="">\n</i>'.repeat(78_000);

describe('a large widget in the history', () => {
    it('does not go back to the model with every later message', async () => {
        expect(big.length).toBeLessThan(OPENAI_STRING_MAX);
        expect(JSON.stringify(big).length).toBeGreaterThan(OPENAI_STRING_MAX);

        const rows = thread(widget('card_1_v1', 1, '<p>v1</p>'), widget('card_1_v2', 2, big));
        const before = JSON.stringify(rows);
        const { args, results } = await sent(rows);

        expect(args('card_1_v2').length).toBeLessThan(2_000);
        expect(JSON.parse(args('card_1_v2'))).toMatchObject({ title: 'Sales', description: 'By region', cardId: 'card_1', version: 2 });
        expect(args('card_1_v2')).toContain('alma thread messages');
        expect(results).toEqual(['card_1_v1', 'card_1_v2']);
        expect(JSON.parse(args('card_1_v1'))).toEqual(widget('', 1, '<p>v1</p>').input);
        // The rows the clients draw and the database keeps are not touched.
        expect(JSON.stringify(rows) === before).toBe(true);
    });

    it('does not count toward the context either', () => {
        expect(estimateMessagesTokens(buildEffectiveMessages(thread(widget('w', 2, big))))).toBeLessThan(2_000);
    });

    it('is measured as sent, escapes included', async () => {
        const quotes = '"'.repeat(40_000); // 80,000 characters escaped
        expect((await sent(thread(widget('w', 1, quotes)))).args('w').length).toBeLessThan(2_000);
        const plain = 'x'.repeat(40_000);
        expect(JSON.parse((await sent(thread(widget('w', 1, plain)))).args('w')).html).toBe(plain);
    });

    it('is left out of a call stored as a dynamic tool, and of a failed one', async () => {
        const dynamic = widget('d', 1, big, { type: 'dynamic-tool', toolName: 'widgetRenderer' });
        const failed = widget('f', 1, big, { state: 'output-error', output: undefined, errorText: 'bad input' });
        const raw = { ...failed, toolCallId: 'r', input: undefined, rawInput: failed.input };
        const { args, results } = await sent(thread(dynamic, failed, raw));
        for (const id of ['d', 'f', 'r']) expect(args(id).length).toBeLessThan(2_000);
        expect(results).toEqual(['d', 'f', 'r']);
    });

    it('says where the stored HTML is, in the words Go uses', async () => {
        // The same text as server-go/internal/compaction/widgethistory_test.go.
        const { args } = await sent(thread(widget('w1', 1, 'x'.repeat(70_000))));
        expect(JSON.parse(args('w1')).html).toBe(
            '[Widget HTML left out of the history to save context: 70000 chars. The user still sees the widget in full. To read or change it, take the HTML of tool call w1 from `alma thread messages "$ALMA_THREAD_ID" --json` (add a limit and --offset for older messages), saved to a file. Never send this note as a widget\'s html.]'
        );
    });

    it('leaves other tools and ordinary widgets as they are', () => {
        const rows = thread(widget('w', 1, '<p>v1</p>'), { ...widget('b', 1, big), type: 'tool-Write' }, widget('n', 1, 7));
        expect(buildEffectiveMessages(rows)[1]).toBe(rows[1].message);
    });
});
