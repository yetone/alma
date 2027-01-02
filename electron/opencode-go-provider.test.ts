import { generateText } from 'ai';
import { describe, expect, it } from 'vitest';

import {
    createOpenCodeGoFetch,
    createOpenCodeGoLanguageModel,
    getOpenCodeGoModelApiFormat,
    OPENCODE_GO_USER_AGENT,
    parseOpenCodeGoModels,
    resolveOpenCodeGoApiFormat,
    resolveOpenCodeGoBaseURL,
    resolveOpenCodeGoSessionId,
} from './opencode-go-provider';

describe('OpenCode Go request identity', () => {
    it('keeps an explicit conversation ID stable', () => {
        expect(resolveOpenCodeGoSessionId(' thread-123 ')).toBe('thread-123');
    });

    it('creates an isolated fallback session when no conversation is available', () => {
        expect(resolveOpenCodeGoSessionId()).toMatch(/^alma-[0-9a-f-]{36}$/);
    });

    it('overrides generic SDK headers on every request', async () => {
        const requests: Headers[] = [];
        const fetch = createOpenCodeGoFetch(async (_input, init) => {
            requests.push(new Headers(init?.headers));
            return new Response(null, { status: 204 });
        }, 'thread-123');

        await fetch('https://opencode.ai/zen/go/v1/chat/completions', {
            headers: {
                'x-opencode-session': 'wrong-session',
                'user-agent': 'ai-sdk/openai-compatible',
            },
        });
        await fetch('https://opencode.ai/zen/go/v1/messages');

        expect(requests).toHaveLength(2);
        for (const headers of requests) {
            expect(headers.get('x-opencode-session')).toBe('thread-123');
            expect(headers.get('user-agent')).toBe(OPENCODE_GO_USER_AGENT);
        }
    });

    it.each([
        {
            modelId: 'kimi-k3',
            apiFormat: 'openai-chat' as const,
            path: '/chat/completions',
            response: {
                id: 'chatcmpl-test',
                object: 'chat.completion',
                created: 1,
                model: 'kimi-k3',
                choices: [{ index: 0, message: { role: 'assistant', content: 'ok' }, finish_reason: 'stop' }],
                usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 },
            },
        },
        {
            modelId: 'muse-spark-1.3-contributor',
            apiFormat: 'openai-responses' as const,
            path: '/responses',
            response: {
                id: 'resp_test',
                object: 'response',
                created_at: 1,
                model: 'muse-spark-1.3-contributor',
                status: 'completed',
                output: [
                    { type: 'message', id: 'msg_1', role: 'assistant', status: 'completed', content: [{ type: 'output_text', text: 'ok', annotations: [] }] },
                ],
                usage: { input_tokens: 1, output_tokens: 1, total_tokens: 2 },
            },
        },
        {
            modelId: 'qwen3.8-flash',
            apiFormat: 'anthropic' as const,
            path: '/messages',
            response: {
                id: 'msg_test',
                type: 'message',
                role: 'assistant',
                model: 'qwen3.8-flash',
                content: [{ type: 'text', text: 'ok' }],
                stop_reason: 'end_turn',
                stop_sequence: null,
                usage: { input_tokens: 1, output_tokens: 1 },
            },
        },
        {
            modelId: 'gemini-4-argon-contributor',
            apiFormat: 'google' as const,
            path: '/models/gemini-4-argon-contributor:generateContent',
            response: {
                candidates: [{ content: { role: 'model', parts: [{ text: 'ok' }] }, finishReason: 'STOP' }],
                usageMetadata: { promptTokenCount: 1, candidatesTokenCount: 1, totalTokenCount: 2 },
            },
        },
    ])('sends the required identity through the $apiFormat SDK adapter', async ({ modelId, apiFormat, path, response }) => {
        let requestHeaders: Headers | undefined;
        let requestURL = '';
        const model = createOpenCodeGoLanguageModel({
            apiKey: 'test-key',
            modelId,
            availableModels: [{ id: modelId, apiFormat }],
            sessionId: 'thread-sdk-test',
            fetch: async (input, init) => {
                requestURL = String(input);
                requestHeaders = new Headers(init?.headers);
                return new Response(JSON.stringify(response), { headers: { 'content-type': 'application/json' } });
            },
        });

        const result = await generateText({ model, prompt: 'Hi', maxOutputTokens: 16 });

        expect(result.text).toBe('ok');
        expect(requestURL).toBe(`https://opencode.ai/inference/go/v1${path}`);
        expect(requestHeaders?.get('x-opencode-session')).toBe('thread-sdk-test');
        expect(requestHeaders?.get('user-agent')).toBe(OPENCODE_GO_USER_AGENT);
    });
});

describe('resolveOpenCodeGoBaseURL', () => {
    it('keeps Go requests off the balance-billed Zen endpoint', () => {
        expect(resolveOpenCodeGoBaseURL()).toBe('https://opencode.ai/inference/go/v1');
        expect(resolveOpenCodeGoBaseURL('https://opencode.ai/zen/v1/')).toBe('https://opencode.ai/inference/go/v1');
        expect(resolveOpenCodeGoBaseURL('https://opencode.ai/inference/v1')).toBe('https://opencode.ai/inference/go/v1');
    });

    it('moves the legacy zen/go endpoint, which 404s on Gemini generateContent', () => {
        expect(resolveOpenCodeGoBaseURL('https://opencode.ai/zen/go/v1/')).toBe('https://opencode.ai/inference/go/v1');
    });

    it('preserves intentional custom gateways', () => {
        expect(resolveOpenCodeGoBaseURL('https://gateway.example.com/opencode-go/')).toBe('https://gateway.example.com/opencode-go');
    });
});

describe('resolveOpenCodeGoApiFormat', () => {
    it('prefers live catalog SDK and endpoint metadata', () => {
        expect(resolveOpenCodeGoApiFormat('future-model', { provider: { npm: '@ai-sdk/anthropic' } })).toBe('anthropic');
        expect(resolveOpenCodeGoApiFormat('qwen-future', { provider: { npm: '@ai-sdk/openai-compatible' } })).toBe('openai-chat');
        expect(resolveOpenCodeGoApiFormat('future-model', { endpoint: 'https://opencode.ai/zen/go/v1/messages' })).toBe('anthropic');
    });

    it('routes @ai-sdk/openai catalog entries to the Responses API', () => {
        expect(resolveOpenCodeGoApiFormat('future-model', { provider: { npm: '@ai-sdk/openai' } })).toBe('openai-responses');
        expect(resolveOpenCodeGoApiFormat('future-model', { endpoint: 'https://opencode.ai/zen/go/v1/responses' })).toBe('openai-responses');
    });

    it('falls back to the documented model families for old catalogs', () => {
        expect(resolveOpenCodeGoApiFormat('minimax-m3')).toBe('anthropic');
        expect(resolveOpenCodeGoApiFormat('qwen3.7-plus')).toBe('anthropic');
        expect(resolveOpenCodeGoApiFormat('claude-haiku-5-5')).toBe('anthropic');
        expect(resolveOpenCodeGoApiFormat('claude-haiku-5.5')).toBe('anthropic');
        expect(resolveOpenCodeGoApiFormat('kimi-k3')).toBe('openai-chat');
        expect(resolveOpenCodeGoApiFormat('deepseek-v4-pro')).toBe('openai-chat');
        // Responses-only families (models.dev: provider.npm "@ai-sdk/openai").
        expect(resolveOpenCodeGoApiFormat('muse-spark-1.3-contributor')).toBe('openai-responses');
        expect(resolveOpenCodeGoApiFormat('grok-4.6')).toBe('openai-responses');
        expect(resolveOpenCodeGoApiFormat('gpt-5.6-luna')).toBe('openai-responses');
        // Google-only family (models.dev: provider.npm "@ai-sdk/google").
        expect(resolveOpenCodeGoApiFormat('gemini-4-argon-contributor')).toBe('google');
    });

    it('uses persisted per-model transport before family fallback', () => {
        expect(getOpenCodeGoModelApiFormat('custom-qwen', [{ id: 'custom-qwen', apiFormat: 'openai-chat' }])).toBe('openai-chat');
        expect(getOpenCodeGoModelApiFormat('custom-model', [{ id: 'custom-model', apiFormat: 'anthropic' }])).toBe('anthropic');
        expect(getOpenCodeGoModelApiFormat('custom-model', [{ id: 'custom-model', apiFormat: 'openai-responses' }])).toBe('openai-responses');
    });

    it('routes @ai-sdk/google catalog entries and stale Gemini guesses to generateContent', () => {
        // Discord: gemini-4-argon-contributor over Chat Completions failed with
        // "Model does not support this protocol."
        expect(resolveOpenCodeGoApiFormat('future-model', { provider: { npm: '@ai-sdk/google' } })).toBe('google');
        expect(getOpenCodeGoModelApiFormat('gemini-4-argon-contributor', [{ id: 'gemini-4-argon-contributor', apiFormat: 'openai-chat' }])).toBe('google');
    });

    it('upgrades a stale persisted openai-chat guess for Claude to the Messages endpoint', () => {
        // Discord su1feng: claude-haiku-5.5 stored as openai-chat failed the
        // connection test with "Model does not support this protocol."
        expect(getOpenCodeGoModelApiFormat('claude-haiku-5-5', [{ id: 'claude-haiku-5-5', apiFormat: 'openai-chat' }])).toBe('anthropic');
    });

    it('upgrades a stale persisted openai-chat guess for Responses-only families', () => {
        // Catalogs fetched by older Alma stored muse-spark as openai-chat; the
        // live catalog has no transport hints, so that value carried no
        // information and must not pin the model to a broken endpoint.
        expect(getOpenCodeGoModelApiFormat('muse-spark-1.3-contributor', [{ id: 'muse-spark-1.3-contributor', apiFormat: 'openai-chat' }])).toBe(
            'openai-responses'
        );
        expect(getOpenCodeGoModelApiFormat('grok-4.6', [{ id: 'grok-4.6', apiFormat: 'anthropic' }])).toBe('anthropic');
    });
});

describe('parseOpenCodeGoModels', () => {
    it('parses OpenAI-style catalogs and preserves protocol and capability metadata', () => {
        expect(
            parseOpenCodeGoModels({
                data: [
                    {
                        id: 'minimax-m3',
                        name: 'MiniMax M3',
                        description: 'Fast coding model',
                        provider: { npm: '@ai-sdk/anthropic', api: 'https://opencode.ai/zen/go/v1' },
                        limit: { context: 200_000, output: 32_000 },
                        attachment: true,
                        reasoning: true,
                        tool_call: true,
                    },
                ],
            })
        ).toEqual([
            {
                id: 'minimax-m3',
                name: 'MiniMax M3',
                description: 'Fast coding model',
                apiFormat: 'anthropic',
                contextWindow: 200_000,
                maxOutputTokens: 32_000,
                vision: true,
                reasoning: true,
                functionCalling: true,
            },
        ]);
    });

    it('accepts a direct array, skips invalid entries, and de-duplicates IDs', () => {
        expect(
            parseOpenCodeGoModels([
                { id: 'kimi-k3', display_name: 'Kimi K3', endpoint: '/chat/completions' },
                { id: 'kimi-k3', name: 'Duplicate' },
                { name: 'Missing ID' },
                null,
            ])
        ).toEqual([
            {
                id: 'kimi-k3',
                name: 'Kimi K3',
                apiFormat: 'openai-chat',
                contextWindow: undefined,
                maxOutputTokens: undefined,
                vision: undefined,
                reasoning: undefined,
                functionCalling: undefined,
            },
        ]);
    });

    it('reads nested capabilities.{reasoning,tools,vision}.supported objects (alma-releases#1180)', () => {
        expect(
            parseOpenCodeGoModels({
                data: [
                    {
                        id: 'deepseek-v4.1-flash',
                        name: 'DeepSeek V4.1 Flash 1214',
                        capabilities: {
                            tools: { supported: true },
                            reasoning: { supported: true, effort: ['low', 'high', 'max'] },
                            vision: { supported: true },
                        },
                    },
                    {
                        id: 'non-reasoning-model',
                        name: 'Non-reasoning',
                        capabilities: {
                            reasoning: { supported: false },
                            tools: { supported: false },
                        },
                    },
                ],
            })
        ).toEqual([
            {
                id: 'deepseek-v4.1-flash',
                name: 'DeepSeek V4.1 Flash 1214',
                description: undefined,
                apiFormat: 'openai-chat',
                contextWindow: undefined,
                maxOutputTokens: undefined,
                vision: true,
                reasoning: true,
                functionCalling: true,
            },
            {
                id: 'non-reasoning-model',
                name: 'Non-reasoning',
                description: undefined,
                apiFormat: 'openai-chat',
                contextWindow: undefined,
                maxOutputTokens: undefined,
                vision: undefined,
                reasoning: false,
                functionCalling: false,
            },
        ]);
    });
});
