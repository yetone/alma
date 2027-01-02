import { describe, expect, it } from 'vitest';
import { generateText, streamText } from 'ai';
import { createAihubmixChatLanguageModel, createAihubmixResponsesLanguageModel } from './aihubmix-language-model';
import { withUniversalMultimodalInput } from './multimodal-input';

describe('AIHubMix V4 transport', () => {
    it.each(['deepseek-v4.1-flash', 'gpt-4o', 'claude-sonnet-4-6', 'gemini-3-flash-preview', 'future-vision-model'])(
        'sends valid base64 and remote images for %s without model-specific dispatch',
        async modelId => {
            let requestURL = '';
            let requestBody: Record<string, unknown> = {};
            const model = createAihubmixChatLanguageModel({
                apiKey: 'test',
                modelId,
                fetch: async (input, init) => {
                    requestURL = String(input);
                    requestBody = JSON.parse(String(init?.body));
                    throw new Error('request captured');
                },
            });

            expect(model.specificationVersion).toBe('v4');
            await expect(
                generateText({
                    model,
                    messages: [
                        {
                            role: 'user',
                            content: [
                                { type: 'text', text: 'Compare these images.' },
                                { type: 'file', mediaType: 'image/png', data: 'data:image/png;base64,QUJDRA==' },
                                { type: 'file', mediaType: 'image/jpeg', data: 'https://images.example.com/photo.jpg' },
                            ],
                        },
                    ],
                })
            ).rejects.toThrow('request captured');

            expect(requestURL).toBe('https://api.inferera.com/v1/chat/completions');
            expect(requestBody).toMatchObject({
                model: modelId,
                messages: [
                    {
                        role: 'user',
                        content: [
                            { type: 'text', text: 'Compare these images.' },
                            { type: 'image_url', image_url: { url: 'data:image/png;base64,QUJDRA==' } },
                            { type: 'image_url', image_url: { url: 'https://images.example.com/photo.jpg' } },
                        ],
                    },
                ],
            });
            expect(JSON.stringify(requestBody)).not.toContain('base64,data:image');
            expect(JSON.stringify(requestBody)).not.toContain('[object Object]');
        }
    );

    it('preserves images on the streaming path used by chat', async () => {
        let requestBody: Record<string, unknown> = {};
        const model = createAihubmixChatLanguageModel({
            apiKey: 'test',
            modelId: 'deepseek-v4.1-flash',
            fetch: async (_input, init) => {
                requestBody = JSON.parse(String(init?.body));
                const chunk = (delta: Record<string, unknown>, finishReason: string | null) =>
                    `data: ${JSON.stringify({
                        id: 'chatcmpl-test',
                        object: 'chat.completion.chunk',
                        created: 1,
                        model: 'deepseek-v4.1-flash',
                        choices: [{ index: 0, delta, finish_reason: finishReason }],
                    })}\n\n`;
                return new Response(`${chunk({ role: 'assistant', content: 'ok' }, null)}${chunk({}, 'stop')}data: [DONE]\n\n`, {
                    headers: { 'content-type': 'text/event-stream' },
                });
            },
        });

        const result = streamText({
            model,
            messages: [
                {
                    role: 'user',
                    content: [{ type: 'file', mediaType: 'image/webp', data: 'data:image/webp;base64,QUJDRA==' }],
                },
            ],
        });
        await expect(result.text).resolves.toBe('ok');
        expect(requestBody).toMatchObject({
            stream: true,
            messages: [
                {
                    role: 'user',
                    content: [{ type: 'image_url', image_url: { url: 'data:image/webp;base64,QUJDRA==' } }],
                },
            ],
        });
    });

    it('promotes images returned by tools into a vision-compatible user message', async () => {
        let requestBody: Record<string, unknown> = {};
        const model = withUniversalMultimodalInput(
            createAihubmixChatLanguageModel({
                apiKey: 'test',
                modelId: 'deepseek-v4.1-flash',
                fetch: async (_input, init) => {
                    requestBody = JSON.parse(String(init?.body));
                    throw new Error('request captured');
                },
            })
        );

        await expect(
            model.doGenerate({
                prompt: [
                    { role: 'user', content: [{ type: 'text', text: 'Inspect the screenshot.' }] },
                    {
                        role: 'assistant',
                        content: [{ type: 'tool-call', toolCallId: 'read-1', toolName: 'Read', input: { file_path: 'screen.png' } }],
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
                                        { type: 'text', text: 'Screenshot loaded.' },
                                        { type: 'file', mediaType: 'image/png', data: { type: 'data', data: 'QUJDRA==' } },
                                    ],
                                },
                            },
                        ],
                    },
                ],
            })
        ).rejects.toThrow('request captured');

        const messages = requestBody.messages as Array<Record<string, unknown>>;
        expect(messages[messages.length - 2]).toMatchObject({
            role: 'tool',
            content: JSON.stringify([{ type: 'text', text: 'Screenshot loaded.' }]),
        });
        expect(messages[messages.length - 1]).toMatchObject({
            role: 'user',
            content: [
                { type: 'text', text: 'Images returned by the preceding tool call:' },
                { type: 'text', text: 'Image 1 of 1, from Read:' },
                { type: 'image_url', image_url: { url: 'data:image/png;base64,QUJDRA==' } },
            ],
        });
    });

    it('keeps parallel tool-result messages contiguous before promoting their images', async () => {
        let requestBody: Record<string, unknown> = {};
        const model = withUniversalMultimodalInput(
            createAihubmixChatLanguageModel({
                apiKey: 'test',
                modelId: 'future-vision-model',
                fetch: async (_input, init) => {
                    requestBody = JSON.parse(String(init?.body));
                    throw new Error('request captured');
                },
            })
        );

        const imageResult = (toolCallId: string, data: string) => ({
            role: 'tool' as const,
            content: [
                {
                    type: 'tool-result' as const,
                    toolCallId,
                    toolName: 'Read',
                    output: {
                        type: 'content' as const,
                        value: [{ type: 'file' as const, mediaType: 'image/png', data: { type: 'data' as const, data } }],
                    },
                },
            ],
        });

        await expect(
            model.doGenerate({
                prompt: [
                    {
                        role: 'assistant',
                        content: [
                            { type: 'tool-call', toolCallId: 'read-1', toolName: 'Read', input: {} },
                            { type: 'tool-call', toolCallId: 'read-2', toolName: 'Read', input: {} },
                        ],
                    },
                    imageResult('read-1', 'QUJDRA=='),
                    imageResult('read-2', 'RUZHSA=='),
                ],
            })
        ).rejects.toThrow('request captured');

        const messages = requestBody.messages as Array<Record<string, unknown>>;
        expect(messages.map(message => message.role)).toEqual(['assistant', 'tool', 'tool', 'user']);
        expect(messages[messages.length - 1]).toMatchObject({
            role: 'user',
            content: [
                { type: 'text', text: 'Images returned by the preceding tool call:' },
                { type: 'text', text: 'Image 1 of 2, from Read:' },
                { type: 'image_url', image_url: { url: 'data:image/png;base64,QUJDRA==' } },
                { type: 'text', text: 'Image 2 of 2, from Read:' },
                { type: 'image_url', image_url: { url: 'data:image/png;base64,RUZHSA==' } },
            ],
        });
    });

    it('uses the V4 Responses adapter for Responses models', async () => {
        let requestURL = '';
        let requestBody: Record<string, unknown> = {};
        const model = createAihubmixResponsesLanguageModel({
            apiKey: 'test',
            modelId: 'gpt-5.4',
            fetch: async (input, init) => {
                requestURL = String(input);
                requestBody = JSON.parse(String(init?.body));
                throw new Error('request captured');
            },
        });

        expect(model.specificationVersion).toBe('v4');
        await expect(
            model.doGenerate({
                prompt: [
                    {
                        role: 'user',
                        content: [{ type: 'file', mediaType: 'image/png', data: { type: 'data', data: 'QUJDRA==' } }],
                    },
                ],
            })
        ).rejects.toThrow('request captured');

        expect(requestURL).toBe('https://api.inferera.com/v1/responses');
        expect(requestBody.input).toContainEqual({
            role: 'user',
            content: [{ type: 'input_image', image_url: 'data:image/png;base64,QUJDRA==' }],
        });
    });
});
