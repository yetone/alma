import { describe, expect, it } from 'vitest';
import { inferReasoningLevels, vendorReasoningLevels } from './reasoning-levels';

describe('inferReasoningLevels', () => {
    it('offers max (not ultra) for the gpt-5.6 / gpt-6 family, with or without a vendor prefix', () => {
        for (const id of ['gpt-5.6', 'gpt-5.6-terra', 'GPT-5.6-Sol', 'openai/gpt-5.6-luna', 'gpt-6-astra', 'gpt-6', 'gpt-5.10']) {
            expect(inferReasoningLevels(id)).toEqual(['low', 'medium', 'high', 'xhigh', 'max']);
        }
    });

    it('leaves older and unrelated models on the default scale', () => {
        for (const id of ['gpt-5.5', 'gpt-5', 'gpt-5.1-codex', 'gpt-4o', 'o3', 'claude-opus-4-5', 'my-gpt-6-clone', '', null]) {
            expect(inferReasoningLevels(id as string | null)).toBeUndefined();
        }
    });

    // The same table as TestVendorReasoningLevels in server-go/internal/providers.
    it.each([
        ['kimi-k3', 'low high max'],
        ['moonshotai/Kimi-K3-Turbo', 'low high max'],
        ['kimi-k3.1', 'low high max'],
        ['kimi-k3.2-flash', 'low medium high xhigh max'],
        ['kimi-k2.7-code', ''],
        ['kimi-k2-0905-preview', ''],
        ['glm-5.2', 'high max'],
        ['glm-5-2-260617', 'high max'],
        ['z-ai/glm-5.3-flash', 'low high max'],
        ['glm-6', 'low high max'],
        ['glm-5', ''],
        ['glm-4-9b-chat', ''],
    ])('knows the levels %s documents (GitHub: #1477)', (id, want) => {
        expect(vendorReasoningLevels(id)?.join(' ') ?? '').toBe(want);
        expect(inferReasoningLevels(id)?.join(' ') ?? '').toBe(want);
    });
});
