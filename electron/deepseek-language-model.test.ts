import { describe, expect, it } from 'vitest';
import {
    buildDeepSeekProviderOptions,
    createDeepSeekLanguageModel,
    mapDeepSeekReasoningEffort,
    reorderDeepSeekResponsesInput,
    supportsDeepSeekResponsesApi,
    translateDeepSeekResponsesBody,
    translateDeepSeekResponsesChunk,
} from './deepseek-language-model';

const provider = {
    id: 'deepseek',
    name: 'DeepSeek',
    type: 'deepseek',
    apiKey: 'test',
    enabled: true,
} as never;

describe('createDeepSeekLanguageModel', () => {
    it('sends a Read image as function_call_output input_image for DeepSeek Flash', async () => {
        let requestUrl = '';
        let requestBody: Record<string, unknown> = {};
        const model = createDeepSeekLanguageModel({
            provider,
            modelId: 'deepseek-flash',
            fetch: async (input, init) => {
                requestUrl = String(input);
                requestBody = JSON.parse(String(init?.body));
                throw new Error('request captured');
            },
        });

        await expect(
            model.doGenerate({
                prompt: [
                    { role: 'user', content: [{ type: 'text', text: 'Read the image.' }] },
                    {
                        role: 'assistant',
                        content: [{ type: 'tool-call', toolCallId: 'read-1', toolName: 'Read', input: { file_path: 'image.png' } }],
                    },
                    {
                        role: 'tool',
                        content: [
                            {
                                type: 'tool-result',
                                toolCallId: 'read-1',
                                toolName: 'Read',
                                output: {
                                    type: 'content',
                                    value: [
                                        { type: 'text', text: 'Image image.png' },
                                        { type: 'file', data: { type: 'data', data: 'QUJDRA==' }, mediaType: 'image/png' },
                                    ],
                                },
                            },
                        ],
                    },
                ],
            })
        ).rejects.toThrow('request captured');

        expect(requestUrl).toBe('https://api.deepseek.com/responses');
        expect(requestBody.store).toBe(false);
        expect(requestBody.input).toContainEqual({
            type: 'function_call_output',
            call_id: 'read-1',
            output: [
                { type: 'input_text', text: 'Image image.png' },
                { type: 'input_image', image_url: 'data:image/png;base64,QUJDRA==' },
            ],
        });
    });

    it.each(['deepseek-flash', 'deepseek-v4-pro', 'deepseek-v4-flash', 'deepseek-v4-flash-vision-exp'])(
        'routes supported model %s through Responses',
        async modelId => {
            let requestUrl = '';
            const model = createDeepSeekLanguageModel({
                provider,
                modelId,
                fetch: async input => {
                    requestUrl = String(input);
                    throw new Error('request captured');
                },
            });

            await expect(
                model.doGenerate({
                    prompt: [{ role: 'user', content: [{ type: 'text', text: 'Hello.' }] }],
                })
            ).rejects.toThrow('request captured');

            expect(requestUrl).toBe('https://api.deepseek.com/responses');
            expect(supportsDeepSeekResponsesApi(modelId)).toBe(true);
        }
    );

    it('forces stateless Responses replay even when a caller requests store=true', async () => {
        let requestBody: Record<string, unknown> = {};
        const model = createDeepSeekLanguageModel({
            provider,
            modelId: 'deepseek-v4-pro',
            fetch: async (_input, init) => {
                requestBody = JSON.parse(String(init?.body));
                throw new Error('request captured');
            },
        });

        await expect(
            model.doGenerate({
                prompt: [{ role: 'user', content: [{ type: 'text', text: 'Hello.' }] }],
                providerOptions: { openai: { store: true } },
            })
        ).rejects.toThrow('request captured');

        expect(requestBody.store).toBe(false);
    });

    describe('reasoning effort', () => {
        it('folds the composer scale onto DeepSeek levels', () => {
            expect(mapDeepSeekReasoningEffort('off')).toBe('none');
            expect(mapDeepSeekReasoningEffort('low')).toBe('low');
            expect(mapDeepSeekReasoningEffort('medium')).toBe('high');
            expect(mapDeepSeekReasoningEffort('high')).toBe('high');
            expect(mapDeepSeekReasoningEffort('xhigh')).toBe('high');
            expect(mapDeepSeekReasoningEffort('max')).toBe('max');
            expect(mapDeepSeekReasoningEffort('ultra')).toBe('max');
            expect(mapDeepSeekReasoningEffort(undefined)).toBeUndefined();
            expect(buildDeepSeekProviderOptions('off')).toEqual({ thinking: { type: 'disabled' } });
            expect(buildDeepSeekProviderOptions('max')).toEqual({ thinking: { type: 'enabled' }, reasoningEffort: 'max' });
        });

        const captureBody = async (modelId: string, effort: string) => {
            let requestBody: Record<string, unknown> = {};
            const model = createDeepSeekLanguageModel({
                provider,
                modelId,
                fetch: async (_input, init) => {
                    requestBody = JSON.parse(String(init?.body));
                    throw new Error('request captured');
                },
            });
            await expect(
                model.doGenerate({
                    prompt: [
                        { role: 'system', content: 'Be brief.' },
                        { role: 'user', content: [{ type: 'text', text: 'Hello.' }] },
                    ],
                    temperature: 0.7,
                    providerOptions: { deepseek: buildDeepSeekProviderOptions(effort) ?? {} },
                })
            ).rejects.toThrow('request captured');
            return requestBody;
        };

        it('sends reasoning.effort max on the Responses transport without OpenAI reasoning-model side effects', async () => {
            const body = await captureBody('deepseek-v4-pro', 'max');
            expect(body.reasoning).toEqual({ effort: 'max' });
            // Opting into `reasoning` must not flip the system prompt to `developer`.
            expect((body.input as Array<Record<string, unknown>>)[0]).toMatchObject({ role: 'system' });
            expect(body.store).toBe(false);
        });

        it('sends reasoning.effort none when thinking is off on the Responses transport', async () => {
            const body = await captureBody('deepseek-v4-flash', 'off');
            expect(body.reasoning).toEqual({ effort: 'none' });
        });

        it('sends reasoning_effort and thinking on the Chat Completions transport', async () => {
            const body = await captureBody('deepseek-reasoner', 'medium');
            expect(body.reasoning_effort).toBe('high');
            expect(body.thinking).toEqual({ type: 'enabled' });
            const off = await captureBody('deepseek-reasoner', 'off');
            expect(off.thinking).toEqual({ type: 'disabled' });
            expect(off.reasoning_effort).toBeUndefined();
        });

        it('leaves the request untouched when no effort is given', async () => {
            let requestBody: Record<string, unknown> = {};
            const model = createDeepSeekLanguageModel({
                provider,
                modelId: 'deepseek-v4-pro',
                fetch: async (_input, init) => {
                    requestBody = JSON.parse(String(init?.body));
                    throw new Error('request captured');
                },
            });
            await expect(model.doGenerate({ prompt: [{ role: 'user', content: [{ type: 'text', text: 'Hello.' }] }] })).rejects.toThrow('request captured');
            expect(requestBody.reasoning).toBeUndefined();
        });
    });

    it.each(['deepseek-chat', 'deepseek-reasoner', 'third-party-deepseek-model'])(
        'keeps legacy or unknown model %s on the native chat adapter',
        async modelId => {
            let requestUrl = '';
            const model = createDeepSeekLanguageModel({
                provider,
                modelId,
                fetch: async input => {
                    requestUrl = String(input);
                    throw new Error('request captured');
                },
            });

            await expect(
                model.doGenerate({
                    prompt: [{ role: 'user', content: [{ type: 'text', text: 'Hello.' }] }],
                })
            ).rejects.toThrow('request captured');

            expect(requestUrl).toBe('https://api.deepseek.com/chat/completions');
            expect(supportsDeepSeekResponsesApi(modelId)).toBe(false);
        }
    );

    describe('reasoning wire translation', () => {
        // Captured from api.deepseek.com/responses (deepseek-flash, store=false).
        const reasoningId = '84c2a47e-5b9f-4542-ab77-8b87252b9a2b';
        const messageId = 'd8a2ddda-5a4d-489e-8ddf-df87bfb66556';
        const sseEvents = [
            {
                type: 'response.created',
                response: { id: 'resp-1', created_at: 1789479000, model: 'deepseek-flash', object: 'response', output: [], status: 'in_progress' },
            },
            {
                type: 'response.output_item.added',
                item: { type: 'reasoning', id: reasoningId, status: 'in_progress', content: [], summary: [], encrypted_content: 'enc-0' },
                output_index: 0,
                sequence_number: 2,
            },
            {
                type: 'response.content_part.added',
                content_index: 0,
                item_id: reasoningId,
                output_index: 0,
                part: { type: 'reasoning_text', text: '' },
                sequence_number: 3,
            },
            { type: 'response.reasoning_text.delta', content_index: 0, delta: 'We need', item_id: reasoningId, output_index: 0, sequence_number: 4 },
            { type: 'response.reasoning_text.delta', content_index: 0, delta: ' answer briefly.', item_id: reasoningId, output_index: 0, sequence_number: 5 },
            {
                type: 'response.reasoning_text.done',
                content_index: 0,
                item_id: reasoningId,
                output_index: 0,
                sequence_number: 6,
                text: 'We need answer briefly.',
            },
            {
                type: 'response.output_item.done',
                item: {
                    type: 'reasoning',
                    id: reasoningId,
                    status: 'completed',
                    content: [{ type: 'reasoning_text', text: 'We need answer briefly.' }],
                    summary: [],
                    encrypted_content: 'enc-0',
                },
                output_index: 0,
                sequence_number: 7,
            },
            {
                type: 'response.output_item.added',
                item: { type: 'message', id: messageId, status: 'in_progress', content: [], role: 'assistant' },
                output_index: 1,
                sequence_number: 8,
            },
            { type: 'response.output_text.delta', content_index: 0, delta: '2', item_id: messageId, output_index: 1, sequence_number: 9 },
            {
                type: 'response.output_item.done',
                item: {
                    type: 'message',
                    id: messageId,
                    status: 'completed',
                    content: [{ type: 'output_text', annotations: [], text: '2' }],
                    role: 'assistant',
                },
                output_index: 1,
                sequence_number: 10,
            },
            {
                type: 'response.completed',
                response: {
                    id: 'resp-1',
                    created_at: 1789479000,
                    model: 'deepseek-flash',
                    object: 'response',
                    status: 'completed',
                    output: [],
                    usage: { input_tokens: 10, output_tokens: 5, total_tokens: 15 },
                },
                sequence_number: 11,
            },
        ];

        function sseResponse(events: unknown[]): Response {
            const encoder = new TextEncoder();
            const body = new ReadableStream<Uint8Array>({
                start(controller) {
                    for (const event of events) {
                        const type = (event as { type: string }).type;
                        controller.enqueue(encoder.encode(`event: ${type}\ndata: ${JSON.stringify(event)}\n\n`));
                    }
                    controller.close();
                },
            });
            return new Response(body, { status: 200, headers: { 'content-type': 'text/event-stream' } });
        }

        it('streams DeepSeek reasoning_text deltas as reasoning parts', async () => {
            const model = createDeepSeekLanguageModel({
                provider,
                modelId: 'deepseek-flash',
                fetch: async () => sseResponse(sseEvents),
            });

            const { stream } = await model.doStream({
                prompt: [{ role: 'user', content: [{ type: 'text', text: '1+1=?' }] }],
            });
            const parts: Array<Record<string, unknown>> = [];
            const reader = stream.getReader();
            for (;;) {
                const { done, value } = await reader.read();
                if (done) break;
                parts.push(value as Record<string, unknown>);
            }

            const reasoningText = parts
                .filter(part => part.type === 'reasoning-delta')
                .map(part => part.delta)
                .join('');
            expect(reasoningText).toBe('We need answer briefly.');
            expect(parts.some(part => part.type === 'reasoning-start' && part.id === `${reasoningId}:0`)).toBe(true);
            expect(parts.some(part => part.type === 'reasoning-end' && part.id === `${reasoningId}:0`)).toBe(true);
            expect(
                parts
                    .filter(part => part.type === 'text-delta')
                    .map(part => part.delta)
                    .join('')
            ).toBe('2');
            expect(parts.some(part => part.type === 'error')).toBe(false);
        });

        it('returns non-streaming DeepSeek reasoning_text content as reasoning', async () => {
            const model = createDeepSeekLanguageModel({
                provider,
                modelId: 'deepseek-flash',
                fetch: async () =>
                    new Response(
                        JSON.stringify({
                            id: 'resp-1',
                            object: 'response',
                            created_at: 1789479000,
                            model: 'deepseek-flash',
                            status: 'completed',
                            output: [
                                {
                                    type: 'reasoning',
                                    id: reasoningId,
                                    status: 'completed',
                                    content: [{ type: 'reasoning_text', text: 'We need answer briefly.' }],
                                    summary: [],
                                    encrypted_content: 'enc-0',
                                },
                                {
                                    type: 'message',
                                    id: messageId,
                                    status: 'completed',
                                    content: [{ type: 'output_text', annotations: [], text: '2' }],
                                    role: 'assistant',
                                },
                            ],
                            usage: { input_tokens: 10, output_tokens: 5, total_tokens: 15 },
                        }),
                        { status: 200, headers: { 'content-type': 'application/json' } }
                    ),
            });

            const result = await model.doGenerate({
                prompt: [{ role: 'user', content: [{ type: 'text', text: '1+1=?' }] }],
            });

            expect(result.content).toContainEqual(expect.objectContaining({ type: 'reasoning', text: 'We need answer briefly.' }));
            expect(result.content).toContainEqual(expect.objectContaining({ type: 'text', text: '2' }));
        });

        it('leaves OpenAI-shaped chunks and error bodies untouched', () => {
            const openaiChunk = { type: 'response.reasoning_summary_text.delta', item_id: 'r1', summary_index: 0, delta: 'x' };
            expect(translateDeepSeekResponsesChunk(openaiChunk)).toBe(openaiChunk);
            const errorBody = { error: { message: 'nope' } };
            expect(translateDeepSeekResponsesBody(errorBody)).toBe(errorBody);
            expect(
                translateDeepSeekResponsesBody({
                    output: [
                        { type: 'reasoning', id: 'r1', content: [{ type: 'reasoning_text', text: 't' }], summary: [{ type: 'summary_text', text: 'already' }] },
                    ],
                })
            ).toEqual({
                output: [
                    { type: 'reasoning', id: 'r1', content: [{ type: 'reasoning_text', text: 't' }], summary: [{ type: 'summary_text', text: 'already' }] },
                ],
            });
        });
    });
});

describe('reorderDeepSeekResponsesInput', () => {
    const user = { role: 'user', content: 'add' };
    const call = (id: string) => ({ type: 'function_call', call_id: id, name: 'add', arguments: '{}' });
    const output = (id: string) => ({ type: 'function_call_output', call_id: id, output: '5' });
    const text = { role: 'assistant', content: [{ type: 'output_text', text: 'hmm' }] };

    it('moves assistant text and interleaved reasoning items before the pending tool calls', () => {
        const reasoning = { type: 'reasoning', id: 'r1', summary: [{ type: 'summary_text', text: 'think' }] };
        expect(reorderDeepSeekResponsesInput([user, call('a'), reasoning, call('b'), text, output('a'), output('b'), user])).toEqual([
            user,
            reasoning,
            text,
            call('a'),
            call('b'),
            output('a'),
            output('b'),
            user,
        ]);
    });

    it('leaves a well-ordered input untouched', () => {
        const input = [user, text, call('a'), output('a'), text, user];
        expect(reorderDeepSeekResponsesInput(input)).toBe(input);
    });
});
