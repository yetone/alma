import { describe, expect, it } from 'vitest';
import type { UIMessage } from 'ai';

import { compactionIndicatorText, isTruncationResult } from './compaction-truncation';
import { fallbackCompaction } from './context-compactor';

const turn = (i: number): UIMessage[] => [
    { id: `u${i}`, role: 'user', parts: [{ type: 'text', text: `question ${i} `.repeat(50) }] },
    { id: `a${i}`, role: 'assistant', parts: [{ type: 'text', text: `answer ${i} `.repeat(50) }] },
];

describe('compaction truncation (X: @Xezn_w)', () => {
    it('tells a fallback truncation from a summary', () => {
        const messages = [1, 2, 3, 4, 5, 6].flatMap(turn);
        const truncated = fallbackCompaction(messages, 'system', 2);
        expect(truncated.compactedMessageCount).toBe(8);
        expect(isTruncationResult(truncated)).toBe(true);
        expect(isTruncationResult({ summary: '## Active work\n- the task', compactedMessages: [{ id: 'summary-1' }] })).toBe(false);
        expect(isTruncationResult({ summary: 'Automatic AI summarization failed while the context was over its safe limit.' })).toBe(true);
    });

    it('keeps the configured turns when asked (the roomy fallback)', () => {
        const messages = [1, 2, 3, 4, 5, 6].flatMap(turn);
        const roomy = fallbackCompaction(messages, 'system', 4);
        const tight = fallbackCompaction(messages, 'system', 1);
        expect(roomy.compactedMessageCount).toBe(4);
        expect(tight.compactedMessageCount).toBe(10);
        expect(roomy.compactedTokenCount).toBeGreaterThan(tight.compactedTokenCount);
    });

    it('reports the truncation outcome without attributing a cause', () => {
        expect(compactionIndicatorText(8, 10_000, 2_000, true)).toContain('8 earlier messages were removed without an AI summary to save context space.');
        expect(compactionIndicatorText(8, 10_000, 2_000, false)).toContain('8 earlier messages were summarized to save context space.');
    });
});
