import { describe, expect, it } from 'vitest';
import type { ModelMessage } from 'ai';
import { selectAcpTurnMessages, thinHandoffModelMessages, thinHandoffText } from './acp-thin-handoff';

const history = (): ModelMessage[] => [
    { role: 'system', content: 'You are a thin agent.' },
    { role: 'user', content: 'Fix /Users/me/project/a.ts and keep tests green.' },
    { role: 'assistant', content: 'I found the root cause and updated /Users/me/project/a.ts; tests pass.' },
    { role: 'user', content: 'Now also check /Users/me/project/b.ts' },
    { role: 'assistant', content: 'Checked b.ts: one remaining issue; waiting for your go-ahead.' },
    { role: 'user', content: [{ type: 'text', text: 'Go ahead with the fix' }, { type: 'image', image: 'abc', mediaType: 'image/png' }] as never },
];

describe('ACP thin cold-start handoff', () => {
    it('keeps goal, conclusion, recent turns and key paths without flattening history', () => {
        const text = thinHandoffText(history(), { threadTitle: 'Fix project A' });
        expect(text).toContain('<handoff>');
        expect(text).toContain('Goal: Fix project A');
        expect(text).toContain('Last conclusion: Checked b.ts');
        expect(text).toContain('Recent turns (bounded):');
        expect(text).toContain('/Users/me/project/a.ts');
        expect(text).toContain('/Users/me/project/b.ts');
        expect(text).toContain('Constraints:');
        expect(text).toContain('</handoff>');
    });

    it('sends only leading system messages + the latest user message with its attachments', () => {
        const out = thinHandoffModelMessages(history(), { threadTitle: 'Fix project A' });
        expect(out).toHaveLength(2);
        expect(out[0]).toEqual({ role: 'system', content: 'You are a thin agent.' });
        expect(out[1].role).toBe('user');
        const content = out[1].content;
        expect(Array.isArray(content)).toBe(true);
        const parts = content as Array<{ type: string; text?: string; mediaType?: string }>;
        expect(parts[0].type).toBe('text');
        expect(parts[0].text).toContain('<handoff>');
        expect(parts.some(p => p.type === 'image' && p.mediaType === 'image/png')).toBe(true);
        expect(parts.some(p => p.text === 'Go ahead with the fix')).toBe(true);
        // Earlier messages are condensed into the handoff, not replayed as rows.
        expect(out).toHaveLength(2);
        expect(JSON.stringify(out)).not.toContain('"role":"assistant"');
        expect(out.filter(m => m.role === 'user')).toHaveLength(1);
    });

    it('clips long excerpts', () => {
        const long: ModelMessage[] = [
            { role: 'user', content: 'x'.repeat(1000) },
            { role: 'assistant', content: 'y'.repeat(1000) },
            { role: 'user', content: 'now' },
        ];
        const text = thinHandoffText(long, { clip: 50 });
        expect(text.includes('y'.repeat(100))).toBe(false);
        expect(text).toContain('y'.repeat(49) + '…');
    });

    it('leaves a no-user history unchanged-ish (last message fallback)', () => {
        const msgs: ModelMessage[] = [{ role: 'assistant', content: 'only assistant' }];
        const out = thinHandoffModelMessages(msgs);
        expect(out).toEqual([{ role: 'assistant', content: 'only assistant' }]);
    });

    it('selectAcpTurnMessages sends thin handoff only on DSH fresh first call, not resumed/reused/continuation/legacy', () => {
        const fresh = selectAcpTurnMessages(history(), {
            acpCommand: 'dsh',
            sessionState: 'fresh',
            streamCallIndex: 0,
            threadTitle: 'Fix project A',
        });
        expect(fresh.mode).toBe('thin-handoff');
        expect(fresh.messages).toHaveLength(2);
        expect(JSON.stringify(fresh.messages)).toContain('<handoff>');
        expect(JSON.stringify(fresh.messages)).toContain('"type":"image"');

        const continuation = selectAcpTurnMessages(history(), {
            acpCommand: 'dsh',
            sessionState: 'fresh',
            streamCallIndex: 1,
            threadTitle: 'Fix project A',
        });
        expect(continuation.mode).toBe('current-turn-only');
        expect(continuation.messages).toHaveLength(1);
        expect(JSON.stringify(continuation.messages)).not.toContain('<handoff>');

        const resumed = selectAcpTurnMessages(history(), {
            acpCommand: 'dsh',
            sessionState: 'resumed',
            streamCallIndex: 0,
            threadTitle: 'Fix project A',
        });
        expect(resumed.mode).toBe('current-turn-only');
        expect(resumed.messages).toHaveLength(1);
        expect(JSON.stringify(resumed.messages)).not.toContain('<handoff>');
        expect(JSON.stringify(resumed.messages)).not.toContain('old assistant');

        const reused = selectAcpTurnMessages(history(), {
            acpCommand: 'dsh',
            sessionState: 'reused',
            streamCallIndex: 0,
            threadTitle: 'Fix project A',
        });
        expect(reused.mode).toBe('current-turn-only');
        expect(reused.messages).toHaveLength(1);
        expect(JSON.stringify(reused.messages)).not.toContain('<handoff>');
        expect(JSON.stringify(reused.messages)).not.toContain('old assistant');

        const legacy = selectAcpTurnMessages(history(), {
            acpCommand: 'codex-acp',
            sessionState: 'fresh',
            streamCallIndex: 0,
            threadTitle: 'Fix project A',
        });
        expect(legacy.mode).not.toBe('thin-handoff');
        expect(JSON.stringify(legacy.messages)).not.toContain('<handoff>');
    });
});
