import { createOpenAICompatible } from '@ai-sdk/openai-compatible';
import { generateText } from 'ai';
import { generateSummaryText } from './context-compactor';
import type { ReasoningProviderContext } from './reasoning-provider-options';
import { MockLanguageModelV3 } from 'ai/test';
import { describe, expect, it } from 'vitest';
import { SUMMARY_OUTPUT_CAP, summaryOutputLimit, withSummaryLimits, withSummaryOutputCap } from './summary-output-cap';

const reply = {
    content: [{ type: 'text' as const, text: 'ok' }],
    finishReason: { unified: 'stop' as const, raw: 'stop' },
    usage: { inputTokens: { total: 1, noCache: 1, cacheRead: 0, cacheWrite: 0 }, outputTokens: { total: 1, text: 1, reasoning: 0 } },
    warnings: [],
};

describe('summary output cap (Discord: Wakkana)', () => {
    it('caps at the model limit when that is lower, and skips an unknown one', () => {
        expect(summaryOutputLimit(4096)).toBe(4096);
        expect(summaryOutputLimit(128_000)).toBe(SUMMARY_OUTPUT_CAP);
        expect(summaryOutputLimit(undefined)).toBeUndefined();
        expect(summaryOutputLimit(0)).toBeUndefined();
        expect(summaryOutputLimit(Number.NaN)).toBeUndefined();
    });

    it('sends maxOutputTokens on a summary call that sets none', async () => {
        const seen: (number | undefined)[] = [];
        const model = new MockLanguageModelV3({
            doGenerate: async opts => {
                seen.push(opts.maxOutputTokens);
                return reply as never;
            },
        });
        await generateText({ model: withSummaryOutputCap(model, 64_000), prompt: 'x' });
        await generateText({ model: withSummaryOutputCap(model, 64_000), prompt: 'x', maxOutputTokens: 100 });
        await generateText({ model: withSummaryOutputCap(model, undefined), prompt: 'x' });
        expect(seen).toEqual([SUMMARY_OUTPUT_CAP, 100, undefined]);
    });
});

describe('compaction reasoning', () => {
    const gateway: ReasoningProviderContext = {
        providerId: 'p',
        providerType: 'custom',
        modelId: 'auto/gemini-4-neon',
        customOptionsKey: 'gateway',
        customApiFormat: 'openai-chat',
        pluginSdkType: null,
        openCodeGoFormat: null,
        modelSupportsReasoning: true,
        reasoningLevels: ['low', 'medium', 'high', 'xhigh'],
        maxOutputTokens: 65_536,
    };

    it('sets only the summary requests to low on the compatible wire, including the gap pass', async () => {
        const requests: Record<string, unknown>[] = [];
        const model = createOpenAICompatible({
            name: 'gateway.chat',
            baseURL: 'https://example.invalid/v1',
            fetch: async (_url, init) => {
                requests.push(JSON.parse(String(init?.body)));
                const content = requests.length === 1
                    ? '## Active work\n- **Original request:** Ship it.\n\n## Constraints\nNone\n\n## Decisions\nNone\n\n## Context\nNone'
                    : '1: keep — port `23017`';
                const chunk = { choices: [{ index: 0, delta: { content }, finish_reason: 'stop' }] };
                return new Response(`data: ${JSON.stringify(chunk)}\n\ndata: [DONE]\n\n`, { headers: { 'content-type': 'text/event-stream' } });
            },
        }).chatModel(gateway.modelId);
        await generateSummaryText(withSummaryLimits(model, gateway), {
            instructions: 'Summarize',
            prompt: 'Ship it',
            transcript: 'USER:\nUse port `23017` for the test.',
        });
        expect(requests).toHaveLength(2);
        for (const body of requests) expect(body).toMatchObject({ reasoning_effort: 'low', max_tokens: SUMMARY_OUTPUT_CAP });
        await generateSummaryText(model, { instructions: 'Summarize', prompt: 'Ship it' });
        expect(requests[2]).not.toHaveProperty('reasoning_effort');
        expect(requests[2]).not.toHaveProperty('max_tokens');
    });

    it('leaves the effort alone when a gateway does not advertise low or reasoning is disabled', async () => {
        const model = new MockLanguageModelV3({ doGenerate: async () => reply as never });
        for (const ctx of [{ ...gateway, reasoningLevels: ['high'] }, { ...gateway, modelSupportsReasoning: false }]) {
            await generateText({ model: withSummaryLimits(model, ctx), prompt: 'x' });
        }
        for (const call of model.doGenerateCalls) expect(call.providerOptions?.gateway).toBeUndefined();
    });
});
