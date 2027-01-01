import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
    getProviderByIdFromDatabaseOnly: vi.fn(),
}));

vi.mock('./database-sqlite', () => ({
    databaseService: {
        getProviderByIdFromDatabaseOnly: mocks.getProviderByIdFromDatabaseOnly,
    },
}));

vi.mock('./plugins/providerRegistry', () => ({
    providerRegistry: {
        isPluginProvider: vi.fn(() => false),
        isAuthenticated: vi.fn(),
        getSDKType: vi.fn(),
        getSDKConfig: vi.fn(),
    },
}));

vi.mock('./copilot-service', () => ({
    copilotService: { isModelUsingResponses: vi.fn() },
    COPILOT_REQUEST_HEADERS: {},
    createCopilotFetch: vi.fn(),
}));

vi.mock('./claude-subscription-service', () => ({
    claudeSubscriptionService: {},
}));

import { getStatelessResponsesProviderOptions } from './ai-model';
import { createOpenAI } from '@ai-sdk/openai';
import type { JSONObject } from '@ai-sdk/provider';
import { generateText, stepCountIs, tool } from 'ai';
import { z } from 'zod';
import { buildReasoningProviderOptions, mergeProviderOptions } from './reasoning-provider-options';
import { getStatelessResponseProviderKeys, stripUnpersistedResponseItemIds } from './stateless-responses';

describe('getStatelessResponsesProviderOptions', () => {
    beforeEach(() => {
        mocks.getProviderByIdFromDatabaseOnly.mockReset();
    });

    it('uses stateless Responses replay for future OpenAI model names such as gpt-6-astra', async () => {
        mocks.getProviderByIdFromDatabaseOnly.mockReturnValue({
            id: 'openai-provider',
            type: 'openai',
            enabled: true,
        });

        await expect(getStatelessResponsesProviderOptions('openai-provider:gpt-6-astra')).resolves.toEqual({
            openai: {
                store: false,
                include: ['reasoning.encrypted_content'],
                reasoningSummary: 'auto',
            },
        });
    });

    it('uses stateless Responses replay for OpenCode Go Responses-only families, even with a stale openai-chat catalog', async () => {
        mocks.getProviderByIdFromDatabaseOnly.mockReturnValue({
            id: 'opencode-go',
            type: 'opencode-go',
            enabled: true,
            availableModels: [
                { id: 'muse-spark-1.3-contributor', apiFormat: 'openai-chat' },
                { id: 'kimi-k3', apiFormat: 'openai-chat' },
            ],
        });

        await expect(getStatelessResponsesProviderOptions('opencode-go:muse-spark-1.3-contributor')).resolves.toEqual({
            openai: {
                store: false,
                include: ['reasoning.encrypted_content'],
                reasoningSummary: 'auto',
            },
        });
        await expect(getStatelessResponsesProviderOptions('opencode-go:kimi-k3')).resolves.toBeUndefined();
    });

    it.each(['deepseek-flash', 'deepseek-v4-pro', 'deepseek-v4-flash', 'deepseek-v4-flash-vision-exp'])(
        'uses stateless Responses replay for supported DeepSeek model %s',
        async modelId => {
            mocks.getProviderByIdFromDatabaseOnly.mockReturnValue({
                id: 'deepseek',
                type: 'deepseek',
                enabled: true,
            });

            await expect(getStatelessResponsesProviderOptions(`deepseek:${modelId}`)).resolves.toEqual({
                openai: { store: false },
            });
        }
    );

    it.each(['deepseek-chat', 'deepseek-reasoner', 'third-party-deepseek-model'])(
        'keeps legacy or unknown DeepSeek model %s off the Responses stateless policy',
        async modelId => {
            mocks.getProviderByIdFromDatabaseOnly.mockReturnValue({
                id: 'deepseek',
                type: 'deepseek',
                enabled: true,
            });

            await expect(getStatelessResponsesProviderOptions(`deepseek:${modelId}`)).resolves.toBeUndefined();
        }
    );

    it('uses stateless Responses replay for custom openai-responses providers and legacy isResponseAPI rows', async () => {
        mocks.getProviderByIdFromDatabaseOnly.mockReturnValue({
            id: 'custom-resp',
            type: 'custom',
            apiFormat: 'openai-responses',
            enabled: true,
        });

        await expect(getStatelessResponsesProviderOptions('custom-resp:gpt-5.4')).resolves.toEqual({
            openai: {
                store: false,
                include: ['reasoning.encrypted_content'],
                reasoningSummary: 'auto',
            },
        });

        mocks.getProviderByIdFromDatabaseOnly.mockReturnValue({
            id: 'custom-legacy',
            type: 'custom',
            isResponseAPI: true,
            enabled: true,
        });

        await expect(getStatelessResponsesProviderOptions('custom-legacy:o3')).resolves.toEqual({
            openai: {
                store: false,
                include: ['reasoning.encrypted_content'],
                reasoningSummary: 'auto',
            },
        });
    });

    it('uses stateless Responses replay for gateway models raised to openai-responses while keeping chat and anthropic custom providers untouched', async () => {
        mocks.getProviderByIdFromDatabaseOnly.mockReturnValue({
            id: 'magpie',
            type: 'custom',
            apiFormat: 'openai-chat',
            enabled: true,
            availableModels: [
                { id: 'openai/gpt-5.4', apiFormat: 'openai-responses' },
                { id: 'deepseek/deepseek-v3', apiFormat: 'openai-chat' },
            ],
        });

        await expect(getStatelessResponsesProviderOptions('magpie:openai/gpt-5.4')).resolves.toEqual({
            openai: {
                store: false,
                include: ['reasoning.encrypted_content'],
                reasoningSummary: 'auto',
            },
        });
        await expect(getStatelessResponsesProviderOptions('magpie:deepseek/deepseek-v3')).resolves.toBeUndefined();

        mocks.getProviderByIdFromDatabaseOnly.mockReturnValue({
            id: 'custom-anthropic',
            type: 'custom',
            apiFormat: 'anthropic',
            enabled: true,
        });
        await expect(getStatelessResponsesProviderOptions('custom-anthropic:claude-sonnet-4-6')).resolves.toBeUndefined();
    });

    it('merges custom Responses stateless options with reasoning effort and replays round two without item_reference', async () => {
        mocks.getProviderByIdFromDatabaseOnly.mockReturnValue({
            id: 'custom-resp',
            name: 'Magpie',
            type: 'custom',
            apiFormat: 'openai-responses',
            enabled: true,
        });

        const stateless = await getStatelessResponsesProviderOptions('custom-resp:gpt-5.4');
        const reasoning = buildReasoningProviderOptions(
            {
                providerId: 'custom-resp',
                modelId: 'gpt-5.4',
                providerType: 'custom',
                pluginSdkType: null,
                customApiFormat: 'openai-responses',
                customOptionsKey: 'Magpie',
                openCodeGoFormat: null,
                modelSupportsReasoning: true,
            },
            'high'
        );
        const merged = mergeProviderOptions(stateless as Record<string, JSONObject> | undefined, reasoning);
        expect(merged).toEqual({
            openai: {
                store: false,
                include: ['reasoning.encrypted_content'],
                reasoningSummary: 'auto',
                reasoningEffort: 'high',
            },
            Magpie: {
                reasoningEffort: 'high',
            },
        });
        const statelessKeys = getStatelessResponseProviderKeys((merged ?? {}) as Record<string, unknown>);
        expect(statelessKeys).toEqual(['openai']);

        const capturedBodies: Array<Record<string, unknown>> = [];
        const openai = createOpenAI({
            apiKey: 'test',
            baseURL: 'https://custom-gateway.test/v1',
            fetch: async (_input, init) => {
                capturedBodies.push(JSON.parse(String(init?.body)) as Record<string, unknown>);
                if (capturedBodies.length === 1) {
                    return new Response(
                        JSON.stringify({
                            id: 'resp_1',
                            created_at: 1,
                            model: 'gpt-5.4',
                            error: null,
                            output: [
                                {
                                    type: 'reasoning',
                                    id: 'rs_unpersisted',
                                    encrypted_content: 'enc_payload_1',
                                    summary: [{ type: 'summary_text', text: 'checking files' }],
                                },
                                {
                                    type: 'function_call',
                                    id: 'fc_unpersisted',
                                    call_id: 'call_1',
                                    name: 'Read',
                                    arguments: '{"file_path":"a.ts"}',
                                },
                            ],
                            usage: {
                                input_tokens: 10,
                                input_tokens_details: { cached_tokens: 0 },
                                output_tokens: 5,
                                output_tokens_details: { reasoning_tokens: 3 },
                            },
                        }),
                        { status: 200, headers: { 'content-type': 'application/json' } }
                    );
                }
                return new Response(
                    JSON.stringify({
                        id: 'resp_2',
                        created_at: 2,
                        model: 'gpt-5.4',
                        error: null,
                        output: [
                            {
                                type: 'message',
                                role: 'assistant',
                                id: 'msg_2',
                                content: [{ type: 'output_text', text: 'done', logprobs: null, annotations: [] }],
                            },
                        ],
                        usage: {
                            input_tokens: 20,
                            input_tokens_details: { cached_tokens: 0 },
                            output_tokens: 3,
                            output_tokens_details: { reasoning_tokens: 0 },
                        },
                    }),
                    { status: 200, headers: { 'content-type': 'application/json' } }
                );
            },
        });

        const result = await generateText({
            model: openai.responses('gpt-5.4'),
            prompt: 'inspect project',
            providerOptions: merged,
            stopWhen: stepCountIs(3),
            prepareStep: ({ messages }) => ({
                messages: stripUnpersistedResponseItemIds(messages, statelessKeys),
            }),
            tools: {
                Read: tool({
                    description: 'Read a file',
                    inputSchema: z.object({ file_path: z.string() }),
                    execute: async () => 'file content',
                }),
            },
        });

        expect(result.text).toBe('done');
        expect(capturedBodies).toHaveLength(2);
        expect(capturedBodies[0]).toMatchObject({
            store: false,
            include: ['reasoning.encrypted_content'],
        });

        const round2Input = capturedBodies[1].input as Array<Record<string, unknown>>;
        expect(capturedBodies[1].store).toBe(false);
        expect(round2Input.some(item => item.type === 'item_reference')).toBe(false);
        expect(round2Input).toContainEqual(
            expect.objectContaining({
                type: 'reasoning',
                id: 'rs_unpersisted',
                encrypted_content: 'enc_payload_1',
            })
        );
        expect(JSON.stringify(round2Input)).not.toContain('fc_unpersisted');
    });
});
