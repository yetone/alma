import { describe, expect, it, vi } from 'vitest';
import type { LanguageModelV3Prompt, LanguageModelV4Prompt } from '@ai-sdk/provider';

import { promoteToolResultImagesV3, promoteToolResultImagesV4, withUniversalMultimodalInput } from './multimodal-input';

describe('universal multimodal input normalization', () => {
    it('moves V4 tool-result images after the complete parallel tool batch', () => {
        const image = { type: 'file', data: { type: 'data', data: 'aGVsbG8=' }, mediaType: 'image/png' } as const;
        const prompt: LanguageModelV4Prompt = [
            { role: 'assistant', content: [{ type: 'tool-call', toolCallId: 'a', toolName: 'Read', input: {} }] },
            { role: 'tool', content: [{ type: 'tool-result', toolCallId: 'a', toolName: 'Read', output: { type: 'content', value: [image] } }] },
            {
                role: 'tool',
                content: [{ type: 'tool-result', toolCallId: 'b', toolName: 'Read', output: { type: 'text', value: 'second result' } }],
            },
        ];

        const result = promoteToolResultImagesV4(prompt);
        expect(result.map(message => message.role)).toEqual(['assistant', 'tool', 'tool', 'user']);
        expect(result[3]).toMatchObject({ role: 'user', content: [{ type: 'text' }, { type: 'text' }, { type: 'file', mediaType: 'image/png' }] });
        expect(JSON.stringify(result[1])).not.toContain('aGVsbG8=');
    });

    it('normalizes legacy V3 file-data output for custom Copilot adapters', () => {
        const prompt: LanguageModelV3Prompt = [
            { role: 'assistant', content: [{ type: 'tool-call', toolCallId: 'a', toolName: 'Screenshot', input: {} }] },
            {
                role: 'tool',
                content: [
                    {
                        type: 'tool-result',
                        toolCallId: 'a',
                        toolName: 'Screenshot',
                        output: { type: 'content', value: [{ type: 'file-data', data: 'aGVsbG8=', mediaType: 'image/png' }] },
                    },
                ],
            },
        ];

        const result = promoteToolResultImagesV3(prompt);
        expect(result.map(message => message.role)).toEqual(['assistant', 'tool', 'user']);
        expect(result[2]).toMatchObject({
            role: 'user',
            content: [{ type: 'text' }, { type: 'text' }, { type: 'file', mediaType: 'image/png', data: 'aGVsbG8=' }],
        });
        expect(JSON.stringify(result[1])).not.toContain('aGVsbG8=');
    });

    it('leaves ordinary text-only tool results unchanged', () => {
        const prompt: LanguageModelV4Prompt = [
            { role: 'tool', content: [{ type: 'tool-result', toolCallId: 'a', toolName: 'Bash', output: { type: 'text', value: 'ok' } }] },
        ];
        expect(promoteToolResultImagesV4(prompt)).toEqual(prompt);
    });

    it('leaves direct user images and non-image tool files untouched', () => {
        const prompt: LanguageModelV4Prompt = [
            {
                role: 'user',
                content: [
                    { type: 'text', text: 'Inspect this.' },
                    { type: 'file', data: { type: 'url', url: new URL('https://example.test/input.png') }, mediaType: 'image/png' },
                ],
            },
            {
                role: 'tool',
                content: [
                    {
                        type: 'tool-result',
                        toolCallId: 'pdf-1',
                        toolName: 'Read',
                        output: {
                            type: 'content',
                            value: [
                                { type: 'text', text: 'PDF attached.' },
                                {
                                    type: 'file',
                                    data: { type: 'data', data: 'cGRm' },
                                    mediaType: 'application/pdf',
                                    filename: 'report.pdf',
                                },
                            ],
                        },
                    },
                ],
            },
        ];

        expect(promoteToolResultImagesV4(prompt)).toEqual(prompt);
    });

    it('supports V4 data, URL, reference, top-level, and wildcard image parts without duplicating bytes', () => {
        const prompt: LanguageModelV4Prompt = [
            {
                role: 'tool',
                content: [
                    {
                        type: 'tool-result',
                        toolCallId: 'images-1',
                        toolName: 'Read',
                        output: {
                            type: 'content',
                            value: [
                                { type: 'text', text: 'four images' },
                                { type: 'file', data: { type: 'data', data: 'REFUQQ==' }, mediaType: 'image/png' },
                                { type: 'file', data: { type: 'url', url: new URL('https://example.test/remote.jpg') }, mediaType: 'image/jpeg' },
                                { type: 'file', data: { type: 'reference', reference: { openai: 'file-123' } }, mediaType: 'image' },
                                { type: 'file', data: { type: 'data', data: 'V0lMRA==' }, mediaType: 'image/*' },
                            ],
                        },
                    },
                ],
            },
        ];

        const result = promoteToolResultImagesV4(prompt);
        expect(result.map(message => message.role)).toEqual(['tool', 'user']);
        expect((result[1] as Extract<(typeof result)[number], { role: 'user' }>).content).toHaveLength(9);
        const serialized = JSON.stringify(result);
        expect(serialized.match(/REFUQQ==/g)).toHaveLength(1);
        expect(serialized.match(/V0lMRA==/g)).toHaveLength(1);
        expect(serialized.match(/remote\.jpg/g)).toHaveLength(1);
        expect(serialized.match(/file-123/g)).toHaveLength(1);
    });

    // Out of its tool result an image says nothing of where it came from: a model
    // that read three pictures at once mixed them up (#1629). Go's
    // TestPromoteToolResultImages has the same.
    it('names the call and the file each image came from, in order', () => {
        const image = (data: string, filename?: string) => ({
            type: 'file' as const,
            data: { type: 'data' as const, data },
            mediaType: 'image/png',
            ...(filename ? { filename } : {}),
        });
        const result = (toolCallId: string, toolName: string, ...value: ReturnType<typeof image>[]) => ({
            type: 'tool-result' as const,
            toolCallId,
            toolName,
            output: { type: 'content' as const, value },
        });
        const prompt: LanguageModelV4Prompt = [
            { role: 'tool', content: [result('a', 'Read', image('QQ==', 'shots/before.png')), result('b', 'Read', image('Qg==', 'shots/after.png'))] },
            {
                role: 'tool',
                content: [result('c', 'srv__plot', image('Qw=='), image('RA==', 'two\nlines.png'), image('RQ==', 'data:image/png;base64,' + 'A'.repeat(600)))],
            },
        ];
        const content = promoteToolResultImagesV4(prompt)[2].content as { type: string; text?: string; data?: { data: string } }[];
        expect(content.map(part => part.text ?? part.data?.data)).toEqual([
            'Images returned by the preceding tool call:',
            'Image 1 of 5, from Read (shots/before.png):',
            'QQ==',
            'Image 2 of 5, from Read (shots/after.png):',
            'Qg==',
            'Image 3 of 5, from srv__plot:',
            'Qw==',
            'Image 4 of 5, from srv__plot (two lines.png):',
            'RA==',
            'Image 5 of 5, from srv__plot:',
            'RQ==',
        ]);
    });

    it('preserves every parallel result and flushes promoted images before the next assistant turn', () => {
        const prompt: LanguageModelV4Prompt = [
            {
                role: 'tool',
                content: [
                    {
                        type: 'tool-result',
                        toolCallId: 'a',
                        toolName: 'Read',
                        output: {
                            type: 'content',
                            value: [{ type: 'file', data: { type: 'data', data: 'QQ==' }, mediaType: 'image/png' }],
                        },
                    },
                    {
                        type: 'tool-result',
                        toolCallId: 'b',
                        toolName: 'Bash',
                        output: { type: 'text', value: 'plain result' },
                    },
                ],
            },
            {
                role: 'assistant',
                content: [{ type: 'text', text: 'continuing' }],
            },
        ];

        const result = promoteToolResultImagesV4(prompt);
        expect(result.map(message => message.role)).toEqual(['tool', 'user', 'assistant']);
        expect(JSON.stringify(result[0])).toContain('plain result');
        expect(JSON.stringify(result[1])).toContain('QQ==');
    });

    it('promotes provider-executed assistant tool-result images immediately', () => {
        const prompt: LanguageModelV4Prompt = [
            {
                role: 'assistant',
                content: [
                    { type: 'text', text: 'Generated image.' },
                    {
                        type: 'tool-result',
                        toolCallId: 'hosted-1',
                        toolName: 'image_generation',
                        output: {
                            type: 'content',
                            value: [{ type: 'file', data: { type: 'data', data: 'SE9TVEVE' }, mediaType: 'image/png' }],
                        },
                    },
                ],
            },
        ];

        const result = promoteToolResultImagesV4(prompt);
        expect(result.map(message => message.role)).toEqual(['assistant', 'user']);
        expect(JSON.stringify(result[0])).not.toContain('SE9TVEVE');
        expect(JSON.stringify(result[1])).toContain('SE9TVEVE');
    });

    it('is idempotent when middleware is accidentally composed twice', () => {
        const prompt: LanguageModelV4Prompt = [
            {
                role: 'tool',
                content: [
                    {
                        type: 'tool-result',
                        toolCallId: 'a',
                        toolName: 'Read',
                        output: {
                            type: 'content',
                            value: [{ type: 'file', data: { type: 'data', data: 'T05DRQ==' }, mediaType: 'image/png' }],
                        },
                    },
                ],
            },
        ];

        const once = promoteToolResultImagesV4(prompt);
        expect(promoteToolResultImagesV4(once)).toEqual(once);
    });

    it('normalizes all V3 image forms that carry enough MIME information and keeps unknown files intact', () => {
        const prompt: LanguageModelV3Prompt = [
            {
                role: 'tool',
                content: [
                    {
                        type: 'tool-result',
                        toolCallId: 'a',
                        toolName: 'Read',
                        output: {
                            type: 'content',
                            value: [
                                { type: 'file-data', data: 'UE5H', mediaType: 'image/png', filename: 'a.png' },
                                { type: 'file-url', url: 'https://example.test/b.JPEG?size=2' },
                                { type: 'file-url', url: 'https://example.test/download?id=3' },
                                { type: 'file-data', data: 'UERG', mediaType: 'application/pdf', filename: 'c.pdf' },
                            ],
                        },
                    },
                ],
            },
        ];

        const result = promoteToolResultImagesV3(prompt);
        expect(result.map(message => message.role)).toEqual(['tool', 'user']);
        const serializedTool = JSON.stringify(result[0]);
        const serializedUser = JSON.stringify(result[1]);
        expect(serializedTool).toContain('download?id=3');
        expect(serializedTool).toContain('UERG');
        expect(serializedTool).not.toContain('UE5H');
        expect(serializedTool).not.toContain('b.JPEG');
        expect(serializedUser).toContain('UE5H');
        expect(serializedUser).toContain('b.JPEG');
    });

    it('applies the normalizer at the shared V4 provider boundary', async () => {
        let receivedPrompt: LanguageModelV4Prompt | undefined;
        const rawModel = {
            specificationVersion: 'v4',
            provider: 'any-provider',
            modelId: 'any-model',
            supportedUrls: {},
            doGenerate: vi.fn(async (options: { prompt: LanguageModelV4Prompt }) => {
                receivedPrompt = options.prompt;
                throw new Error('captured');
            }),
            doStream: vi.fn(),
        };
        const wrapped = withUniversalMultimodalInput(rawModel) as typeof rawModel;
        const prompt: LanguageModelV4Prompt = [
            {
                role: 'tool',
                content: [
                    {
                        type: 'tool-result',
                        toolCallId: 'a',
                        toolName: 'Screenshot',
                        output: {
                            type: 'content',
                            value: [{ type: 'file', data: { type: 'data', data: 'aGVsbG8=' }, mediaType: 'image/png' }],
                        },
                    },
                ],
            },
        ];

        await expect(wrapped.doGenerate({ prompt } as never)).rejects.toThrow('captured');
        expect(receivedPrompt?.map(message => message.role)).toEqual(['tool', 'user']);
    });

    it('applies the same normalization to streaming calls', async () => {
        let receivedPrompt: LanguageModelV4Prompt | undefined;
        const rawModel = {
            specificationVersion: 'v4',
            provider: 'any-provider',
            modelId: 'any-model',
            supportedUrls: {},
            doGenerate: vi.fn(),
            doStream: vi.fn(async (options: { prompt: LanguageModelV4Prompt }) => {
                receivedPrompt = options.prompt;
                throw new Error('stream captured');
            }),
        };
        const wrapped = withUniversalMultimodalInput(rawModel) as typeof rawModel;
        const prompt: LanguageModelV4Prompt = [
            {
                role: 'tool',
                content: [
                    {
                        type: 'tool-result',
                        toolCallId: 'a',
                        toolName: 'Screenshot',
                        output: {
                            type: 'content',
                            value: [{ type: 'file', data: { type: 'data', data: 'aGVsbG8=' }, mediaType: 'image/png' }],
                        },
                    },
                ],
            },
        ];

        await expect(wrapped.doStream({ prompt } as never)).rejects.toThrow('stream captured');
        expect(receivedPrompt?.map(message => message.role)).toEqual(['tool', 'user']);
    });

    it('applies V3 normalization to both generate and stream entry points', async () => {
        const received: LanguageModelV3Prompt[] = [];
        const rawModel = {
            specificationVersion: 'v3',
            provider: 'legacy-provider',
            modelId: 'legacy-model',
            supportedUrls: {},
            doGenerate: vi.fn(async (options: { prompt: LanguageModelV3Prompt }) => {
                received.push(options.prompt);
                throw new Error('generate captured');
            }),
            doStream: vi.fn(async (options: { prompt: LanguageModelV3Prompt }) => {
                received.push(options.prompt);
                throw new Error('stream captured');
            }),
        };
        const wrapped = withUniversalMultimodalInput(rawModel) as typeof rawModel;
        const prompt: LanguageModelV3Prompt = [
            {
                role: 'tool',
                content: [
                    {
                        type: 'tool-result',
                        toolCallId: 'a',
                        toolName: 'Screenshot',
                        output: { type: 'content', value: [{ type: 'file-data', data: 'VjM=', mediaType: 'image/png' }] },
                    },
                ],
            },
        ];

        await expect(wrapped.doGenerate({ prompt } as never)).rejects.toThrow('generate captured');
        await expect(wrapped.doStream({ prompt } as never)).rejects.toThrow('stream captured');
        expect(received).toHaveLength(2);
        for (const transformed of received) {
            expect(transformed.map(message => message.role)).toEqual(['tool', 'user']);
            expect(JSON.stringify(transformed).match(/VjM=/g)).toHaveLength(1);
        }
    });

    it('does not wrap non-language objects or unknown model specification versions', () => {
        const plain = { id: 'plain' };
        const unknown = { specificationVersion: 'v99', doGenerate: vi.fn(), doStream: vi.fn() };
        expect(withUniversalMultimodalInput(plain)).toBe(plain);
        expect(withUniversalMultimodalInput(unknown)).toBe(unknown);
        expect(withUniversalMultimodalInput(null)).toBeNull();
    });
});
