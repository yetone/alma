import { describe, expect, it } from 'vitest';
import type { UIMessage } from 'ai';
import { acpContextUsed, acpPromptUsage, acpUsageIsEmpty, hasReportedTurnTokenUsage, withContextUsed } from './acp-usage';
import { decideTurnStartCompactionInNode, type TurnCompactDecideInput, type TurnCompactDecideRow } from './turn-compact-decide';

const big = 'lorem ipsum dolor sit amet '.repeat(8_000);

function messagesWith(notices: number, newContextOnly: boolean): UIMessage[] {
    const out: UIMessage[] = [
        { id: 'u-history', role: 'user', parts: [{ type: 'text', text: big }] },
        { id: 'a-old-input', role: 'assistant', parts: [{ type: 'text', text: 'earlier answer' }] },
        { id: 'a-new-context', role: 'assistant', parts: [{ type: 'text', text: 'latest measured answer' }] },
    ];
    for (let i = 0; i < notices; i++) {
        out.push({ id: `a-notice-${i}`, role: 'assistant', parts: [{ type: 'text', text: `**Email from notice-${i}@example.com:** routed notice ${i}` }] });
    }
    out.push({ id: 'u-now', role: 'user', parts: [{ type: 'text', text: 'continue' }] });
    if (!newContextOnly) {
        // Keep the same message shapes; callers that omit the newer context-only row drop it below.
    }
    return out;
}

function rowsOf(messages: UIMessage[], usage: Record<string, unknown> | null): TurnCompactDecideRow[] {
    return messages.map(m => ({
        id: `row-${m.id}`,
        uiId: m.id,
        role: m.role,
        metadata:
            m.id === 'a-old-input'
                ? { usage: { inputTokens: 80_000, outputTokens: 1_000, cachedInputTokens: 70_000 } }
                : m.id === 'a-new-context' && usage
                  ? { usage }
                  : {},
    }));
}

function input(messages: UIMessage[], rows: TurnCompactDecideRow[], over: Partial<TurnCompactDecideInput> = {}): TurnCompactDecideInput {
    return {
        threadId: 'thread-context-only',
        rows,
        messages,
        systemPrompt: 'You are Alma.',
        toolDefinitionTokens: 55_000,
        fixedOverheadTokens: 1_000,
        contextWindow: 100_000,
        threshold: 50,
        configuredKeepRecentMessages: 4,
        wireRatio: 2.17,
        thrash: null,
        ...over,
    };
}

const measured = (d: ReturnType<typeof decideTurnStartCompactionInNode>) =>
    d.logs.find(l => l.text.includes('Pre-request check'))?.text ?? '';

describe('DSH ACP context-only -> metadata -> no fake bill -> compaction anchor', () => {
    it('keeps context occupancy as metadata without fabricating token usage, and the next compaction reads it', () => {
        // DSH PromptResponse has only stopReason; context comes from usage_update.used.
        const promptUsage = acpPromptUsage({ stopReason: 'end_turn' });
        expect(promptUsage).toBeUndefined();
        expect(acpUsageIsEmpty(promptUsage)).toBe(true);

        const used = acpContextUsed({ sessionUpdate: 'usage_update', used: 28_456, size: 100_000 });
        expect(used).toBe(28_456);
        expect(withContextUsed(promptUsage, used)).toBeUndefined();

        // No reported token counts: no usage_records row is owed.
        expect(hasReportedTurnTokenUsage(promptUsage, undefined)).toBe(false);
        expect(hasReportedTurnTokenUsage({ contextTokens: used }, undefined)).toBe(false);

        // The metadata this turn stores keeps contextTokens + timings only.
        const metadataUsage = {
            ...(used && used > 0 ? { contextTokens: used } : {}),
            timeToFirstTokenMs: 120,
            streamingDurationMs: 900,
        };
        const msgs = messagesWith(0, true);
        const decision = decideTurnStartCompactionInNode(input(msgs, rowsOf(msgs, metadataUsage)));
        expect(decision.shouldCompact).toBe(false);
        expect(measured(decision)).toContain('measured 28456');
        expect(measured(decision)).toContain('heuristic 109');
        // Without the anchor the heuristic estimate alone would cross 50% of 100k.
        expect(input(msgs, rowsOf(msgs, null)).contextWindow).toBe(100_000);
    });

    it('a newer context-only measurement wins over the old inputTokens anchor, and notices do not push it back', () => {
        const msgs = messagesWith(5, true);
        const decision = decideTurnStartCompactionInNode(input(msgs, rowsOf(msgs, { contextTokens: 28_456 })));
        expect(decision.shouldCompact).toBe(false);
        const log = measured(decision);
        expect(log).toContain('measured 28456 from a-new-context');
        expect(log).not.toContain('measured 81000');
        expect(log).toContain('+ 6 appended message(s)');
        expect(log).toContain('threshold 50%');
    });

    it('falls back to inputTokens only when contextTokens is absent', () => {
        const msgs = messagesWith(0, true);
        const rows = rowsOf(msgs, null).map(r => (r.uiId === 'a-new-context' ? { ...r, metadata: { usage: { inputTokens: 81_000, outputTokens: 1_000 } } } : r));
        const decision = decideTurnStartCompactionInNode(input(msgs, rows));
        expect(decision.shouldCompact).toBe(true);
        expect(measured(decision)).toContain('measured 82000');
    });
});
