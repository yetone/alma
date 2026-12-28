import { describe, expect, it } from 'vitest';
import { createAnthropic } from '@ai-sdk/anthropic';
import { createOpenAI } from '@ai-sdk/openai';
import type { LanguageModelV4CustomPart, LanguageModelV4Message, LanguageModelV4TextPart } from '@ai-sdk/provider';
import { convertToModelMessages, type UIMessage } from 'ai';
import { resolveNativeContextManagement } from './native-context-management';

const base = {
    isPluginProvider: false,
    enabled: true,
    contextWindow: 1_000_000,
    thresholdPercent: 80,
    maxOutputTokens: 128_000,
};

describe('resolveNativeContextManagement', () => {
    it('enables AI SDK native compaction for a supported official OpenAI Responses model', () => {
        expect(resolveNativeContextManagement({ ...base, providerType: 'openai', modelId: 'gpt-6-astra', baseURL: 'https://api.openai.com/v1' })).toEqual({
            providerKey: 'openai',
            thresholdTokens: 800_000,
            options: { contextManagement: [{ type: 'compaction', compactThreshold: 800_000 }] },
        });
    });

    it('reserves an explicit max_tokens out of the native compaction threshold (#255)', () => {
        const explicit = resolveNativeContextManagement({
            ...base,
            providerType: 'openai',
            modelId: 'gpt-6-astra',
            baseURL: 'https://api.openai.com/v1',
            maxOutputTokens: 393_216,
            maxOutputTokensExplicit: true,
        });
        expect(explicit?.thresholdTokens).toBe(606_784);
        expect(explicit?.options).toEqual({ contextManagement: [{ type: 'compaction', compactThreshold: 606_784 }] });
        const capabilityOnly = resolveNativeContextManagement({
            ...base,
            providerType: 'openai',
            modelId: 'gpt-6-astra',
            baseURL: 'https://api.openai.com/v1',
            maxOutputTokens: 393_216,
            maxOutputTokensExplicit: false,
        });
        expect(capabilityOnly?.thresholdTokens).toBe(800_000);
    });

    it('does not mistake a DeepSeek OpenAI-compatible endpoint for native compaction support', () => {
        expect(
            resolveNativeContextManagement({
                ...base,
                providerType: 'custom',
                modelId: 'deepseek-v4-flash',
                baseURL: 'https://api.deepseek.com',
            })
        ).toBeNull();
        expect(
            resolveNativeContextManagement({
                ...base,
                providerType: 'openai',
                modelId: 'gpt-6-astra',
                baseURL: 'https://api.deepseek.com',
            })
        ).toBeNull();
    });

    it('enables Anthropic compact_20260112 only for documented model families', () => {
        const resolved = resolveNativeContextManagement({ ...base, providerType: 'anthropic', modelId: 'claude-opus-5' });
        expect(resolved?.providerKey).toBe('anthropic');
        expect(resolved?.options).toMatchObject({
            contextManagement: { edits: [{ type: 'compact_20260112', pauseAfterCompaction: false }] },
        });
        expect(resolveNativeContextManagement({ ...base, providerType: 'anthropic', modelId: 'claude-3-5-sonnet-20241022' })).toBeNull();
        expect(
            resolveNativeContextManagement({
                ...base,
                providerType: 'anthropic',
                modelId: 'claude-opus-5',
                baseURL: 'https://api.kimi.example/v1',
            })
        ).toBeNull();
    });

    it('is serialized by AI SDK as OpenAI Responses context_management', async () => {
        let requestBody: Record<string, unknown> = {};
        const openai = createOpenAI({
            apiKey: 'test',
            fetch: async (_input, init) => {
                requestBody = JSON.parse(String(init?.body));
                throw new Error('request captured');
            },
        });
        const resolved = resolveNativeContextManagement({
            ...base,
            providerType: 'openai',
            modelId: 'gpt-6-astra',
            baseURL: 'https://api.openai.com/v1',
        })!;

        await expect(
            openai.responses('gpt-6-astra').doGenerate({
                prompt: [{ role: 'user', content: [{ type: 'text', text: 'continue' }] }],
                providerOptions: { openai: { store: false, ...resolved.options } },
            })
        ).rejects.toThrow('request captured');

        expect(requestBody.context_management).toEqual([{ type: 'compaction', compact_threshold: 800_000 }]);
    });

    it('round-trips the opaque OpenAI compaction item with store=false', async () => {
        let requestCount = 0;
        let continuationBody: Record<string, unknown> = {};
        const openai = createOpenAI({
            apiKey: 'test',
            fetch: async (_input, init) => {
                requestCount++;
                if (requestCount === 1) {
                    return new Response(
                        JSON.stringify({
                            id: 'resp_compacted',
                            created_at: 1,
                            model: 'gpt-6-astra',
                            error: null,
                            output: [
                                { type: 'compaction', id: 'cmp_1', encrypted_content: 'opaque-state' },
                                {
                                    type: 'message',
                                    role: 'assistant',
                                    id: 'msg_1',
                                    phase: 'final_answer',
                                    content: [{ type: 'output_text', text: 'continuing', logprobs: null, annotations: [] }],
                                },
                            ],
                            usage: {
                                input_tokens: 800_001,
                                input_tokens_details: { cached_tokens: 0 },
                                output_tokens: 10,
                                output_tokens_details: { reasoning_tokens: 0 },
                            },
                        }),
                        { status: 200, headers: { 'content-type': 'application/json' } }
                    );
                }
                continuationBody = JSON.parse(String(init?.body));
                throw new Error('continuation captured');
            },
        });
        const model = openai.responses('gpt-6-astra');
        const providerOptions = {
            openai: { store: false, contextManagement: [{ type: 'compaction' as const, compactThreshold: 800_000 }] },
        };
        const first = await model.doGenerate({
            prompt: [{ role: 'user', content: [{ type: 'text', text: 'start' }] }],
            providerOptions,
        });

        // Alma persists the provider result through the AI SDK UI-message
        // stream. That path stores providerMetadata on the UI part, then
        // convertToModelMessages restores it as providerOptions on replay.
        // Exercise the same boundary instead of passing low-level content
        // directly (which deliberately has providerMetadata, not
        // providerOptions).
        const persistedParts: Omit<UIMessage, 'id'>['parts'] = [];
        for (const part of first.content) {
            if (part.type === 'custom') {
                persistedParts.push({ type: 'custom', kind: part.kind, providerMetadata: part.providerMetadata });
            }
            if (part.type === 'text') {
                persistedParts.push({ type: 'text', text: part.text, providerMetadata: part.providerMetadata });
            }
        }
        const persistedAssistant: Omit<UIMessage, 'id'> = { role: 'assistant', parts: persistedParts };
        const [assistantModelMessage] = await convertToModelMessages([persistedAssistant]);
        if (assistantModelMessage.role !== 'assistant') throw new Error('Expected an assistant model message');
        const assistantContent: Array<LanguageModelV4CustomPart | LanguageModelV4TextPart> = [];
        const convertedContent =
            typeof assistantModelMessage.content === 'string'
                ? [{ type: 'text' as const, text: assistantModelMessage.content }]
                : assistantModelMessage.content;
        for (const part of convertedContent) {
            if (part.type === 'text' || part.type === 'custom') {
                assistantContent.push(part);
            } else {
                throw new Error(`Unexpected converted assistant part: ${part.type}`);
            }
        }
        const assistantPrompt: LanguageModelV4Message = {
            role: 'assistant',
            content: assistantContent,
            providerOptions: assistantModelMessage.providerOptions,
        };

        await expect(
            model.doGenerate({
                prompt: [{ role: 'user', content: [{ type: 'text', text: 'start' }] }, assistantPrompt],
                providerOptions,
            })
        ).rejects.toThrow('continuation captured');

        expect(continuationBody.input).toContainEqual({ type: 'compaction', id: 'cmp_1', encrypted_content: 'opaque-state' });
        expect(JSON.stringify(continuationBody.input)).not.toContain('"type":"item_reference","id":"cmp_1"');
    });

    it('is serialized by AI SDK as Anthropic compact_20260112', async () => {
        let requestBody: Record<string, unknown> = {};
        let requestHeaders: Headers | undefined;
        const anthropic = createAnthropic({
            apiKey: 'test',
            fetch: async (_input, init) => {
                requestBody = JSON.parse(String(init?.body));
                requestHeaders = new Headers(init?.headers);
                throw new Error('request captured');
            },
        });
        const resolved = resolveNativeContextManagement({ ...base, providerType: 'anthropic', modelId: 'claude-opus-5' })!;

        await expect(
            anthropic('claude-opus-5').doGenerate({
                prompt: [{ role: 'user', content: [{ type: 'text', text: 'continue' }] }],
                providerOptions: { anthropic: resolved.options },
            })
        ).rejects.toThrow('request captured');

        expect(requestBody.context_management).toMatchObject({ edits: [{ type: 'compact_20260112', pause_after_compaction: false }] });
        expect(requestHeaders?.get('anthropic-beta')).toContain('compact-2026-01-12');
    });
});
