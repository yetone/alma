import { describe, expect, it } from 'vitest';
import type { UIMessage } from 'ai';
import {
    decideTurnStartCompactionInNode,
    isCrossModelFamily,
    modelTokenizerFamily,
    thrashReArmGrowthTokens,
    thrashReArmThresholdTokens,
} from './turn-compact-decide';

describe('turn-compact-decide cross-model and anti-thrash', () => {
    it('classifies tokenizer families and detects cross-family switches', () => {
        expect(modelTokenizerFamily('google:gemini-2.5-pro')).toBe('gemini');
        expect(modelTokenizerFamily('anthropic:claude-opus-4-6')).toBe('claude');
        expect(modelTokenizerFamily('openai:gpt-5.2')).toBe('openai');
        expect(isCrossModelFamily('google:gemini-2.5-pro', 'anthropic:claude-opus-4-6')).toBe(true);
        expect(isCrossModelFamily('anthropic:claude-sonnet-4-5', 'anthropic:claude-opus-4-6')).toBe(false);
        expect(isCrossModelFamily('custom:foo', 'anthropic:claude-opus-4-6')).toBe(false);
    });

    it('uses heuristic estimate and resets wireRatio on cross-family switch (Discord: iamguantik)', () => {
        const bigCJK = '日志记录检查上下文压缩'.repeat(136_000);
        const decision = decideTurnStartCompactionInNode({
            threadId: 'th-cross',
            rows: [
                { id: 'th--u1', uiId: 'u1', role: 'user', metadata: {} },
                { id: 'th--a1', uiId: 'a1', role: 'assistant', metadata: { usage: { inputTokens: 500_000, outputTokens: 10_000 } } },
                { id: 'th--u2', uiId: 'u2', role: 'user', metadata: {} },
            ],
            messages: [
                { id: 'u1', role: 'user', parts: [{ type: 'text', text: bigCJK }] },
                { id: 'a1', role: 'assistant', parts: [{ type: 'text', text: 'ok' }] },
                { id: 'u2', role: 'user', parts: [{ type: 'text', text: '继续' }] },
            ],
            systemPrompt: 'You are helpful.',
            toolDefinitionTokens: 5_000,
            fixedOverheadTokens: 5_010,
            contextWindow: 1_000_000,
            threshold: 70,
            configuredKeepRecentMessages: 1,
            wireRatio: 0.68,
            thrash: null,
            crossModelFamily: true,
        });
        expect(decision.shouldCompact).toBe(true);
        expect(decision.wireRatio).toBe(1);
        expect(decision.rememberWireRatio).toBe(false);
    });

    it('suspends auto-compact when verify sees post-compaction usage still >= threshold', () => {
        const decision = decideTurnStartCompactionInNode({
            threadId: 'th-thrash',
            rows: [
                { id: 'th--u1', uiId: 'u1', role: 'user', metadata: {} },
                { id: 'th--a1', uiId: 'a1', role: 'assistant', metadata: { usage: { inputTokens: 760_000, outputTokens: 5_000 } } },
                { id: 'th--u2', uiId: 'u2', role: 'user', metadata: {} },
            ],
            messages: [
                { id: 'u1', role: 'user', parts: [{ type: 'text', text: 'a'.repeat(100) }] },
                { id: 'a1', role: 'assistant', parts: [{ type: 'text', text: 'b'.repeat(100) }] },
                { id: 'u2', role: 'user', parts: [{ type: 'text', text: 'c' }] },
            ],
            systemPrompt: 'sys',
            toolDefinitionTokens: 1_000,
            fixedOverheadTokens: 1_000,
            contextWindow: 1_000_000,
            threshold: 70,
            configuredKeepRecentMessages: 1,
            wireRatio: 1,
            thrash: 'verify',
        });
        expect(decision.shouldCompact).toBe(false);
        expect(decision.thrash).toBe('suspended');
        expect(decision.thrashSuspendedAtTokens).toBe(765_000);
    });

    it('re-arms suspended auto-compaction when context grows meaningfully instead of letting it reach 97% (Discord: Fragile Heart)', () => {
        // Growth margin: 10% of context window capped at 50k
        expect(thrashReArmGrowthTokens(272_000)).toBe(27_200);
        expect(thrashReArmGrowthTokens(1_000_000)).toBe(50_000);
        expect(thrashReArmThresholdTokens(272_000, 180_000)).toBe(207_200);
        // High baseline (245k/272k = 90%) caps at 95% ceiling (258,400)
        expect(thrashReArmThresholdTokens(272_000, 245_000)).toBe(258_400);
        // Very high baseline (255k/272k = 93.8%) still requires >= 25% of growth margin (6,800)
        expect(thrashReArmThresholdTokens(272_000, 255_000)).toBe(261_800);

        const baseMessages = Array.from({ length: 5 }, (_, i) => [
            { id: `u${i}`, role: 'user' as const, parts: [{ type: 'text' as const, text: `question ${i} ${'lorem ipsum '.repeat(40)}` }] },
            { id: `a${i}`, role: 'assistant' as const, parts: [{ type: 'text' as const, text: `answer ${i} ${'dolor sit '.repeat(40)}` }] },
        ])
            .flat()
            .concat([{ id: 'u5', role: 'user' as const, parts: [{ type: 'text' as const, text: 'next question' }] }]);
        const makeRows = (inputTokens: number) =>
            baseMessages.map(m => ({
                id: `row-${m.id}`,
                uiId: m.id,
                role: m.role,
                metadata: m.id === 'a4' ? { usage: { inputTokens, outputTokens: 0 } } : {},
            }));
        const baseInput = {
            threadId: 'th-fragileheart',
            messages: baseMessages,
            systemPrompt: 'You are helpful.',
            toolDefinitionTokens: 1_500,
            fixedOverheadTokens: 1_510,
            contextWindow: 272_000,
            threshold: 65,
            configuredKeepRecentMessages: 2,
            wireRatio: 1,
        };

        // 1. Verify still >= 65% suspends and captures 180k baseline
        const verify = decideTurnStartCompactionInNode({
            ...baseInput,
            rows: makeRows(180_000),
            thrash: 'verify',
        });
        expect(verify.shouldCompact).toBe(false);
        expect(verify.thrash).toBe('suspended');
        expect(verify.thrashSuspendedAtTokens).toBe(180_000);

        // 2. While flat below re-arm threshold (195k < 207.2k), stay suspended
        const flat = decideTurnStartCompactionInNode({
            ...baseInput,
            rows: makeRows(195_000),
            thrash: 'suspended',
            thrashSuspendedAtTokens: 180_000,
        });
        expect(flat.shouldCompact).toBe(false);
        expect(flat.thrash).toBe('keep');

        // 3. Once grown past re-arm threshold (210k >= 207.2k), re-arm and compact
        const grew = decideTurnStartCompactionInNode({
            ...baseInput,
            rows: makeRows(210_000),
            thrash: 'suspended',
            thrashSuspendedAtTokens: 180_000,
        });
        expect(grew.shouldCompact).toBe(true);
        expect(grew.thrash).toBe('delete');

        // 4. Baseline-less legacy suspension still re-arms at the 90% safety ceiling (264,933 / 272k = 97.4%)
        const safetyCeiling = decideTurnStartCompactionInNode({
            ...baseInput,
            rows: makeRows(264_933),
            thrash: 'suspended',
        });
        expect(safetyCeiling.shouldCompact).toBe(true);
        expect(safetyCeiling.thrash).toBe('delete');

        // 5. Cross-model switch re-arms immediately
        const crossModel = decideTurnStartCompactionInNode({
            ...baseInput,
            rows: makeRows(185_000),
            thrash: 'suspended',
            thrashSuspendedAtTokens: 180_000,
            crossModelFamily: true,
        });
        expect(crossModel.shouldCompact).toBe(true);
        expect(crossModel.thrash).toBe('delete');

        // 6. Verify with a huge appended prompt past re-arm threshold compacts immediately instead of suspending
        const hugeAppend = decideTurnStartCompactionInNode({
            ...baseInput,
            rows: makeRows(180_000),
            messages: [...baseMessages.slice(0, -1), { id: 'u5', role: 'user', parts: [{ type: 'text', text: 'x'.repeat(140_000) }] }],
            thrash: 'verify',
        });
        expect(hugeAppend.shouldCompact).toBe(true);
        expect(hugeAppend.thrash).toBe('delete');
    });

    it('does not falsely trigger auto-compaction for 4 large base64 PNG screenshots on a 272k window (Discord: tangcuyu)', () => {
        const bigPngBase64 = 'iVBORw0KGgoAAAANSUhEUg'.repeat(15_000); // ~330k base64 chars (~248KB)
        const bigPngDataUrl = `data:image/png;base64,${bigPngBase64}`;
        const messages = [
            {
                id: 'u1',
                role: 'user' as const,
                parts: [
                    { type: 'text' as const, text: 'Inspect these screenshots' },
                    { type: 'file' as const, mediaType: 'image/png', url: bigPngDataUrl } as never,
                    { type: 'file' as const, mediaType: 'image/png', data: bigPngDataUrl } as never,
                ],
            },
            {
                id: 'a1',
                role: 'assistant' as const,
                parts: [
                    {
                        type: 'tool-Screenshot' as const,
                        toolCallId: 's1',
                        state: 'output-available' as const,
                        input: {},
                        output: { success: true, url: bigPngDataUrl },
                    } as never,
                    {
                        type: 'tool-Read' as const,
                        toolCallId: 's2',
                        state: 'output-available' as const,
                        input: { file_path: '/tmp/shot4.png' },
                        output: { is_image: true, mime_type: 'image/png', image_base64: bigPngBase64 },
                    } as never,
                    { type: 'text' as const, text: 'Looks good.' },
                ],
            },
            {
                id: 'u2',
                role: 'user' as const,
                parts: [{ type: 'text' as const, text: 'Continue.' }],
            },
        ];

        // Heuristic path (no stored usage) must NOT falsely exceed 80% of 272k.
        const heuristic = decideTurnStartCompactionInNode({
            threadId: 'th-tangcuyu-1',
            rows: [
                { id: 'r-u1', uiId: 'u1', role: 'user', metadata: {} },
                { id: 'r-a1', uiId: 'a1', role: 'assistant', metadata: {} },
                { id: 'r-u2', uiId: 'u2', role: 'user', metadata: {} },
            ],
            messages,
            systemPrompt: 'You are helpful.',
            toolDefinitionTokens: 1_500,
            fixedOverheadTokens: 1_510,
            contextWindow: 272_000,
            threshold: 80,
            configuredKeepRecentMessages: 1,
            wireRatio: 1,
            thrash: null,
        });
        expect(heuristic.shouldCompact).toBe(false);

        // Unanchored usage path (Math.max(count, estimatedCurrentCount)) must NOT let
        // bogus base64 char counts override the real 184,318 provider count.
        const unanchored = decideTurnStartCompactionInNode({
            threadId: 'th-tangcuyu-2',
            rows: [
                { id: 'r-u1', uiId: 'u1', role: 'user', metadata: {} },
                { id: 'r-a1', uiId: 'a1', role: 'assistant', metadata: { usage: { inputTokens: 184_000, outputTokens: 318 } } },
                { id: 'r-u2', uiId: 'u2', role: 'user', metadata: {} },
            ],
            messages: [messages[0], messages[2]],
            systemPrompt: 'You are helpful.',
            toolDefinitionTokens: 1_500,
            fixedOverheadTokens: 1_510,
            contextWindow: 272_000,
            threshold: 80,
            configuredKeepRecentMessages: 1,
            wireRatio: 1,
            thrash: null,
        });
        expect(unanchored.shouldCompact).toBe(false);

        // Removing 3 images via "Images in context" (-4,800 tokens) lowers effective
        // count below the 80% threshold (217,600) so auto-compaction does not fire.
        const withExclusions = decideTurnStartCompactionInNode({
            threadId: 'th-tangcuyu-3',
            rows: [
                { id: 'r-u1', uiId: 'u1', role: 'user', metadata: {} },
                { id: 'r-a1', uiId: 'a1', role: 'assistant', metadata: { usage: { inputTokens: 219_000, outputTokens: 500 } } },
                { id: 'r-u2', uiId: 'u2', role: 'user', metadata: {} },
            ],
            messages,
            systemPrompt: 'You are helpful.',
            toolDefinitionTokens: 1_500,
            fixedOverheadTokens: 1_510,
            contextWindow: 272_000,
            threshold: 80,
            configuredKeepRecentMessages: 1,
            wireRatio: 1,
            thrash: null,
            excludedImageTokenDelta: -4_800,
        });
        expect(withExclusions.shouldCompact).toBe(false);
    });

    it('keeps the last measured context anchor past assistant notices that carry no usage (DSH 1M)', () => {
        // The transcript estimate exceeds half the window. The latest ACP
        // usage_update reports a lower occupancy and no billed input tokens.
        // Notices without usage must leave that measurement intact.
        const bigHistory = 'lorem ipsum dolor sit amet '.repeat(80_000);
        const messages = [
            { id: 'dsh-u-history', role: 'user', parts: [{ type: 'text', text: bigHistory }] },
            { id: 'dsh-a-usage', role: 'assistant', parts: [{ type: 'text', text: 'Check finished' }] },
            { id: 'dsh-a-email-1', role: 'assistant', parts: [{ type: 'text', text: '**Email from notice@example.com:** Automated sync finished; synced file is 0 bytes' }] },
            { id: 'dsh-a-email-2', role: 'assistant', parts: [{ type: 'text', text: '**Email from team@example.com:** Daily statistics ready' }] },
            { id: 'dsh-u-now', role: 'user', parts: [{ type: 'text', text: 'Start a session and check the latest sample' }] },
        ] as UIMessage[];
        const input = {
            threadId: 'thread-dsh-notice',
            rows: [
                { id: 'row-u-history', uiId: 'dsh-u-history', role: 'user', metadata: {} },
                {
                    id: 'row-a-usage',
                    uiId: 'dsh-a-usage',
                    role: 'assistant',
                    metadata: { usage: { contextTokens: 284_560 } },
                },
                { id: 'row-a-email-1', uiId: 'dsh-a-email-1', role: 'assistant', metadata: {} },
                { id: 'row-a-email-2', uiId: 'dsh-a-email-2', role: 'assistant', metadata: {} },
                { id: 'row-u-now', uiId: 'dsh-u-now', role: 'user', metadata: {} },
            ],
            messages,
            systemPrompt: 'You are Alma.',
            toolDefinitionTokens: 1_200,
            fixedOverheadTokens: 1_500,
            contextWindow: 1_000_000,
            threshold: 50,
            configuredKeepRecentMessages: 4,
            wireRatio: 2.17,
            thrash: null as null,
        };
        const decision = decideTurnStartCompactionInNode(input);
        expect(decision.shouldCompact).toBe(false);
        expect(decision.logs.some(l => l.text.includes('measured 284560 from dsh-a-usage + 3 appended message(s)'))).toBe(true);
        expect(decision.logs.some(l => l.text.includes('threshold 50%'))).toBe(true);

        // The anchor does not blind the check: huge content appended after it still trips.
        const hugeTail = messages.slice(0, 4).concat([
            { id: 'dsh-u-now', role: 'user', parts: [{ type: 'text', text: 'lorem ipsum dolor sit amet '.repeat(45_000) }] },
        ] as UIMessage[]);
        const grown = decideTurnStartCompactionInNode({ ...input, rows: input.rows.slice(0, 4).concat([input.rows[4]]), messages: hugeTail });
        expect(grown.shouldCompact).toBe(true);
    });
});
