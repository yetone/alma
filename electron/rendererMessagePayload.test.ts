import { describe, expect, it, vi } from 'vitest';
import { externalizeToolImageBase64, rehydrateCachedToolImages, slimMessageImagesForRenderer } from './rendererMessagePayload';

describe('slimMessageImagesForRenderer', () => {
    it('replaces cached tool image bytes without mutating the durable message', () => {
        const row = {
            id: 'message-1',
            message: {
                id: 'assistant-1',
                role: 'assistant' as const,
                parts: [
                    { type: 'file' as const, mediaType: 'image/png', url: 'http://cache/file.png' },
                    {
                        type: 'tool-Screenshot',
                        state: 'output-available',
                        toolCallId: 'call-1',
                        input: {},
                        output: { is_image: true, mime_type: 'image/jpeg', image_base64: 'a'.repeat(100), content: 'Screenshot' },
                    },
                ],
            },
        };
        const resolve = vi.fn((index: number) => (index === 1 ? 'http://cache/tool.jpg' : undefined));

        const slimmed = slimMessageImagesForRenderer(row as any, resolve);

        expect(resolve).toHaveBeenCalledWith(1);
        expect((slimmed.message!.parts[1] as any).output).toEqual({
            is_image: true,
            mime_type: 'image/jpeg',
            image_url: 'http://cache/tool.jpg',
            content: 'Screenshot',
        });
        expect((row.message.parts[1] as any).output.image_base64).toHaveLength(100);
    });

    it('caches nested images without changing the durable row or consuming flat/file gallery indices', () => {
        const image = { type: 'image', mimeType: 'image/png', data: 'AQI=', annotations: { priority: 1 } };
        const text = { type: 'text', text: 'caption' };
        const row = {
            message: {
                id: 'assistant-1',
                role: 'assistant',
                parts: [
                    { type: 'dynamic-tool', toolName: 'mcp', output: { content: [text, image] } },
                    { type: 'file', mediaType: 'image/png', url: 'file.png' },
                    { type: 'tool-Mixed', state: 'output-available', output: { image_cache_file: 'flat.jpg', content: [image], ok: true } },
                    { type: 'tool-Read', output: { image_base64: 'a'.repeat(100) } },
                ],
            },
        };
        const original = structuredClone(row);
        const resolve = vi.fn((index: number) => `gallery/${index}`);
        const persist = vi.fn((bytes: Buffer, mime: string) => `cache/${mime}/${bytes.toString('hex')}`);
        const slimmed = slimMessageImagesForRenderer(row as any, resolve, persist);
        const cached = { type: 'image', mimeType: 'image/png', image_url: 'cache/image/png/0102', annotations: { priority: 1 } };
        expect(slimmed.message.parts.map((part: any) => part.output)).toEqual([
            { content: [text, cached] },
            undefined,
            { image_url: 'gallery/1', content: [cached], ok: true },
            { image_url: 'gallery/2' },
        ]);
        expect(resolve.mock.calls).toEqual([[1], [2]]);
        expect(row).toEqual(original);
    });

    it('leaves invalid blocks and ineligible parts untouched without attempting cache writes', () => {
        const image = { type: 'image', mimeType: 'image/png', data: 'AQ==' };
        const output = { content: [image] };
        const content = [
            null,
            { ...image, type: 'audio' },
            { ...image, mimeType: 'image/svg+xml' },
            { ...image, mimeType: 'image/jpg' },
            ...['', 'AQ', 'AQ=', 'AQ===', 'A===', 'A Q=', 'AQ==\n', 'AB==', '-_8=', '!!!!', 123].map(data => ({ ...image, data })),
        ];
        const row = {
            message: {
                parts: [
                    { type: 'tool-MCP', output: { content } },
                    { type: 'text', output },
                    { type: 'dynamic-tool', state: 'output-error', output },
                    { type: 'tool-MCP', state: null, output },
                ],
            },
        };
        const persist = vi.fn(() => 'unexpected');
        expect(slimMessageImagesForRenderer(row as any, () => undefined, persist)).toBe(row);
        expect(persist).not.toHaveBeenCalled();
    });

    it('falls back per block on cache failure and still processes later images when flat lookup misses', () => {
        const content = ['jpeg', 'webp', 'gif', 'jpeg', 'webp'].map(ext => ({ type: 'image', mimeType: `image/${ext}`, data: '+/8=' }));
        const output = { image_cache_file: 'missing.jpg', content };
        const row = { message: { parts: [{ type: 'tool-MCP', output }] } };
        const persist = vi
            .fn((_bytes: Buffer, mime: string): string | undefined => `cache/${mime}`)
            .mockReturnValueOnce(undefined)
            .mockImplementationOnce(() => {
                throw new Error('disk full');
            });
        const slimmed = slimMessageImagesForRenderer(row as any, () => undefined, persist);
        expect(slimmed.message.parts[0].output).toEqual({
            image_cache_file: 'missing.jpg',
            content: [
                content[0],
                content[1],
                { type: 'image', mimeType: 'image/gif', image_url: 'cache/image/gif' },
                { type: 'image', mimeType: 'image/jpeg', image_url: 'cache/image/jpeg' },
                { type: 'image', mimeType: 'image/webp', image_url: 'cache/image/webp' },
            ],
        });
    });

    it('keeps base64 when no persisted image URL exists', () => {
        const row = {
            message: {
                id: 'assistant-1',
                role: 'assistant' as const,
                parts: [
                    {
                        type: 'tool-Read',
                        state: 'output-available',
                        toolCallId: 'call-1',
                        input: {},
                        output: { is_image: true, mime_type: 'image/png', image_base64: 'b'.repeat(100) },
                    },
                ],
            },
        };

        expect(slimMessageImagesForRenderer(row as any, () => undefined)).toBe(row);
    });

    it('externalizes durable tool images and rehydrates them only for the model', async () => {
        const message = {
            id: 'assistant-1',
            role: 'assistant' as const,
            parts: [
                {
                    type: 'tool-Screenshot',
                    state: 'output-available',
                    toolCallId: 'call-1',
                    input: {},
                    output: { is_image: true, mime_type: 'image/jpeg', image_base64: 'c'.repeat(100) },
                },
            ],
        };

        const externalized = externalizeToolImageBase64(message as any, () => 'tool-image.jpg');
        expect((externalized.parts[0] as any).output.image_base64).toBeUndefined();
        expect((externalized.parts[0] as any).output.image_cache_file).toBe('tool-image.jpg');
        expect((message.parts[0] as any).output.image_base64).toHaveLength(100);

        const [rehydrated] = await rehydrateCachedToolImages([externalized], async file => (file === 'tool-image.jpg' ? 'z'.repeat(100) : undefined));
        expect((rehydrated.parts[0] as any).output.image_base64).toHaveLength(100);
        expect((rehydrated.parts[0] as any).output.image_cache_file).toBeUndefined();
        expect((externalized.parts[0] as any).output.image_base64).toBeUndefined();
    });

    it('skips rehydration for tool parts excluded by shouldRehydrate', async () => {
        const message = {
            id: 'assistant-2',
            role: 'assistant' as const,
            parts: [
                {
                    type: 'tool-Read',
                    state: 'output-available',
                    toolCallId: 'call-read',
                    input: {},
                    output: { is_image: true, mime_type: 'image/png', image_cache_file: 'read-img.png', content: 'Image' },
                },
                {
                    type: 'tool-CustomRemovedTool',
                    state: 'output-available',
                    toolCallId: 'call-custom',
                    input: {},
                    output: { image_cache_file: 'custom-img.png', content: 'Custom' },
                },
                {
                    type: 'dynamic-tool',
                    toolName: 'unknown_dyn_tool',
                    state: 'output-available',
                    toolCallId: 'call-dyn',
                    input: {},
                    output: { image_cache_file: 'dyn-img.png' },
                },
            ],
        };

        const readCalls: string[] = [];
        const [rehydrated] = await rehydrateCachedToolImages(
            [message as any],
            async file => {
                readCalls.push(file);
                return 'z'.repeat(100);
            },
            toolName => toolName === 'Read'
        );

        expect(readCalls).toEqual(['read-img.png']);
        expect((rehydrated.parts[0] as any).output.image_base64).toHaveLength(100);
        expect((rehydrated.parts[0] as any).output.image_cache_file).toBeUndefined();
        expect((rehydrated.parts[1] as any).output.image_base64).toBeUndefined();
        expect((rehydrated.parts[1] as any).output.image_cache_file).toBe('custom-img.png');
        expect((rehydrated.parts[2] as any).output.image_base64).toBeUndefined();
        expect((rehydrated.parts[2] as any).output.image_cache_file).toBe('dyn-img.png');
    });
});
