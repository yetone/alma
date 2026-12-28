import { describe, expect, it } from 'vitest';
import type { UIMessage } from 'ai';
import {
    compactInputBudget,
    estimateMessageTokens,
    estimateTokensFromText,
    estimateTotalContextTokens,
    gaugeOutputReserve,
    isOverflow,
    NATIVE_IMAGE_TOKEN_ESTIMATE,
    OUTPUT_TOKEN_MAX,
    outputTokenReserve,
} from './token-counter';

describe('estimateMessageTokens binary payloads', () => {
    it('prices a base64 image at image-cost, not chars/4', () => {
        // Regression: a Read of a screenshot serialized to ~5M chars; the old
        // estimate priced it at ~1.25M tokens (providers charge ~1-2k for an
        // image), pushing a 1M-window thread to a 393% estimate and
        // re-triggering auto-compaction on EVERY send.
        const msg: UIMessage = {
            id: 'm1',
            role: 'assistant',
            parts: [
                {
                    type: 'tool-Read',
                    state: 'done',
                    toolCallId: 't1',
                    input: { file_path: '/tmp/shot.png' },
                    output: { is_image: true, mime_type: 'image/png', image_base64: 'iVBORw0KGgoAAAANSUhEUg'.repeat(200_000) },
                    // eslint-disable-next-line @typescript-eslint/no-explicit-any
                } as any,
            ],
        };
        const est = estimateMessageTokens(msg);
        expect(est).toBeGreaterThan(1_000); // the image still costs something
        expect(est).toBeLessThan(4_000); // but nowhere near chars/4 (~1.1M)
    });

    it('leaves ordinary text results untouched', () => {
        const text = 'const x = 1;\n'.repeat(500);
        const msg: UIMessage = {
            id: 'm2',
            role: 'assistant',
            // eslint-disable-next-line @typescript-eslint/no-explicit-any
            parts: [{ type: 'tool-Read', state: 'done', toolCallId: 't2', input: {}, output: { content: text } } as any],
        };
        const est = estimateMessageTokens(msg);
        const direct = estimateTokensFromText(text);
        expect(est).toBeGreaterThan(direct * 0.8);
        expect(est).toBeLessThan(direct * 1.5);
    });

    it('does not misprice a long non-base64 "data" field', () => {
        // "data" is a generic key: only base64-looking values get the placeholder.
        const prose = 'The quick brown fox jumps over the lazy dog. '.repeat(200);
        const msg: UIMessage = {
            id: 'm3',
            role: 'assistant',
            // eslint-disable-next-line @typescript-eslint/no-explicit-any
            parts: [{ type: 'tool-X', state: 'done', toolCallId: 't3', input: {}, output: { data: prose } } as any],
        };
        const est = estimateMessageTokens(msg);
        expect(est).toBeGreaterThan(estimateTokensFromText(prose) * 0.8);
    });
});

describe('estimateMessageTokens failed tool calls', () => {
    it('counts rawInput and errorText of an output-error part', () => {
        // Regression: a 130-step turn whose every Bash call failed input
        // validation persisted as output-error parts with only rawInput +
        // errorText. Those still go on the wire (420k tokens measured), but
        // the estimate saw ~1k tokens, so pre-send auto-compaction never ran.
        const command = 'echo ' + 'T'.repeat(6_000);
        const errorText = 'AI_InvalidToolInputError: Invalid input for tool Bash: ' + 'T'.repeat(6_000);
        const msg: UIMessage = {
            id: 'm4',
            role: 'assistant',
            // eslint-disable-next-line @typescript-eslint/no-explicit-any
            parts: [{ type: 'tool-Bash', state: 'output-error', toolCallId: 't4', rawInput: { command }, errorText } as any],
        };
        const est = estimateMessageTokens(msg);
        const direct = estimateTokensFromText(command) + estimateTokensFromText(errorText);
        expect(est).toBeGreaterThan(direct * 0.8);
        expect(est).toBeLessThan(direct * 1.5);
    });
});

describe('image context token estimation (Discord: tangcuyu)', () => {
    // ~250KB PNG -> ~333k base64 chars each; 4 of them used to be billed as
    // ~250k-330k bogus tokens when embedded as data: URLs or file.data blobs.
    const bigPngBase64 = 'iVBORw0KGgoAAAANSUhEUg'.repeat(15_000); // 330,000 chars (~248KB raw)
    const bigPngDataUrl = `data:image/png;base64,${bigPngBase64}`;

    it('prices 4 large base64 PNG screenshots in user messages at ~6.4k tokens, not 250k+', () => {
        const msg: UIMessage = {
            id: 'u-4shots',
            role: 'user',
            parts: [
                { type: 'text', text: 'Inspect these 4 screenshots.' },
                { type: 'file', mediaType: 'image/png', url: bigPngDataUrl },
                { type: 'file', mediaType: 'image/png', data: bigPngDataUrl },
                { type: 'file', mediaType: 'image/png', url: '/api/gallery/cache/inline-shot3.png' },
                { type: 'image', image: bigPngDataUrl },
                // eslint-disable-next-line @typescript-eslint/no-explicit-any
            ] as any,
        };
        const est = estimateMessageTokens(msg);
        expect(est).toBeGreaterThanOrEqual(4 * NATIVE_IMAGE_TOKEN_ESTIMATE);
        expect(est).toBeLessThan(4 * NATIVE_IMAGE_TOKEN_ESTIMATE + 200);
    });

    it('prices 4 large base64 PNG screenshots in tool outputs (data URL, stringified JSON, cached, MCP) at ~6.4k tokens', () => {
        const msg: UIMessage = {
            id: 'a-4shots',
            role: 'assistant',
            parts: [
                {
                    type: 'tool-BrowserScreenshot',
                    state: 'output-available',
                    toolCallId: 'c1',
                    input: {},
                    output: { success: true, url: bigPngDataUrl },
                },
                {
                    type: 'tool-Screenshot',
                    state: 'output-available',
                    toolCallId: 'c2',
                    input: {},
                    output: JSON.stringify({ success: true, image_base64: bigPngBase64 }),
                },
                {
                    type: 'tool-Read',
                    state: 'output-available',
                    toolCallId: 'c3',
                    input: { file_path: '/tmp/shot3.png' },
                    output: { is_image: true, mime_type: 'image/png', content: 'Image', image_cache_file: 'inline-shot3.png' },
                },
                {
                    type: 'dynamic-tool',
                    toolName: 'mcp__browser__screenshot',
                    state: 'output-available',
                    toolCallId: 'c4',
                    input: {},
                    output: { content: [{ type: 'image', data: bigPngBase64, mimeType: 'image/png' }] },
                },
                // eslint-disable-next-line @typescript-eslint/no-explicit-any
            ] as any,
        };
        const est = estimateMessageTokens(msg);
        expect(est).toBeGreaterThanOrEqual(4 * NATIVE_IMAGE_TOKEN_ESTIMATE);
        expect(est).toBeLessThan(4 * NATIVE_IMAGE_TOKEN_ESTIMATE + 400);
    });

    it('sanitizes inline data:image URLs passed directly to estimateTokensFromText', () => {
        const text = `Here is a screenshot:\n![shot](${bigPngDataUrl})\nDone.`;
        const est = estimateTokensFromText(text);
        expect(est).toBeGreaterThanOrEqual(NATIVE_IMAGE_TOKEN_ESTIMATE);
        expect(est).toBeLessThan(NATIVE_IMAGE_TOKEN_ESTIMATE + 100);
    });

    it('prices cached image_cache_file consistently with inline image_base64', () => {
        const inlineMsg: UIMessage = {
            id: 'a-inline',
            role: 'assistant',
            parts: [
                {
                    type: 'tool-Read',
                    state: 'output-available',
                    toolCallId: 'r1',
                    input: { file_path: '/tmp/shot.png' },
                    output: { is_image: true, mime_type: 'image/png', image_base64: bigPngBase64 },
                    // eslint-disable-next-line @typescript-eslint/no-explicit-any
                } as any,
            ],
        };
        const cachedMsg: UIMessage = {
            id: 'a-cached',
            role: 'assistant',
            parts: [
                {
                    type: 'tool-Read',
                    state: 'output-available',
                    toolCallId: 'r1',
                    input: { file_path: '/tmp/shot.png' },
                    output: { is_image: true, mime_type: 'image/png', image_cache_file: 'inline-shot.png' },
                    // eslint-disable-next-line @typescript-eslint/no-explicit-any
                } as any,
            ],
        };
        expect(Math.abs(estimateMessageTokens(inlineMsg) - estimateMessageTokens(cachedMsg))).toBeLessThan(20);
        expect(estimateTotalContextTokens('You are Alma.', [inlineMsg])).toBeLessThan(3_000);
    });
});

describe('explicit max_tokens output reserve (#255)', () => {
    it('reserves the whole explicit max_tokens, else the 32k default capped by the limit', () => {
        expect(outputTokenReserve(393_216, true)).toBe(393_216);
        expect(outputTokenReserve(393_216.9, true)).toBe(393_216);
        expect(outputTokenReserve(393_216, false)).toBe(OUTPUT_TOKEN_MAX);
        expect(outputTokenReserve(8_000, false)).toBe(8_000);
        expect(outputTokenReserve(undefined, true)).toBe(OUTPUT_TOKEN_MAX);
        expect(gaugeOutputReserve(393_216, true)).toBe(393_216);
        expect(gaugeOutputReserve(393_216, false)).toBe(OUTPUT_TOKEN_MAX);
    });

    it('deducts only an explicit max_tokens from the input budget', () => {
        expect(compactInputBudget(1_000_000, 393_216, true)).toBe(606_784);
        expect(compactInputBudget(1_000_000, 393_216, false)).toBe(1_000_000);
        expect(compactInputBudget(200_000, 393_216, true)).toBe(8_000);
    });

    it('isOverflow counts the explicit reserve against the window', () => {
        expect(isOverflow({ inputTokens: 600_000, outputTokens: 0 }, 1_000_000, 393_216, true, false)).toBe(false);
        expect(isOverflow({ inputTokens: 600_000, outputTokens: 0 }, 1_000_000, 393_216, true, true)).toBe(false);
        expect(isOverflow({ inputTokens: 610_000, outputTokens: 0 }, 1_000_000, 393_216, true, false)).toBe(false);
        expect(isOverflow({ inputTokens: 610_000, outputTokens: 0 }, 1_000_000, 393_216, true, true)).toBe(true);
        // An explicit zero reserve means the window is already an input budget.
        expect(isOverflow({ inputTokens: 580_000, outputTokens: 0 }, 606_784, 0, true, true)).toBe(false);
        expect(isOverflow({ inputTokens: 580_000, outputTokens: 0 }, 606_784, 0, true, false)).toBe(true);
    });
});
