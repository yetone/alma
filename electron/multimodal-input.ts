import type {
    LanguageModelV3,
    LanguageModelV3CallOptions,
    LanguageModelV3FilePart,
    LanguageModelV3Prompt,
    LanguageModelV3ToolResultOutput,
    LanguageModelV4,
    LanguageModelV4CallOptions,
    LanguageModelV4FilePart,
    LanguageModelV4Prompt,
    LanguageModelV4ToolResultOutput,
} from '@ai-sdk/provider';
import { wrapLanguageModel } from 'ai';

import { passesBackEmptyReasoning, replaysReasoningAsText, stripAssistantReasoning, withEmptyReasoningContent } from './reasoning-replay';
import { dedupeToolCallIds, dedupeToolCallStream } from './tool-call-dedupe';
import { stopRunawayToolInput } from './runaway-tool-input';

function isV4ImageFile(value: unknown): value is LanguageModelV4FilePart {
    if (!value || typeof value !== 'object') return false;
    const part = value as { type?: unknown; mediaType?: unknown };
    return part.type === 'file' && typeof part.mediaType === 'string' && (part.mediaType === 'image' || part.mediaType.startsWith('image/'));
}

type ImageBatch<T> = { images: T[]; fallback?: string };

function firstTextLine(output: { type: string; value?: unknown }): string | undefined {
    if (output.type !== 'content' || !Array.isArray(output.value)) return undefined;
    for (const item of output.value as Array<{ type?: unknown; text?: unknown }>) {
        if (item.type !== 'text' || typeof item.text !== 'string') continue;
        const raw = item.text.split(/\r?\n/).find(l => l.trim());
        const line = raw?.trim();
        if (!line) continue;
        return line.length <= 200 ? line : `${line.slice(0, line.charCodeAt(196) >= 0xd800 && line.charCodeAt(196) <= 0xdbff ? 196 : 197)}...`;
    }
    return undefined;
}

function promotedImageContent<T extends { filename?: string }>(batches: ImageBatch<T>[]): Array<{ type: 'text'; text: string } | T> {
    return [
        { type: 'text', text: 'Images returned by the preceding tool call:' },
        ...batches.flatMap(b =>
            b.images.flatMap(part => {
                const label = part.filename?.trim() || (batches.length > 1 ? b.fallback : undefined);
                return label ? [{ type: 'text' as const, text: `Image: ${label}` }, part] : [part];
            })
        ),
    ];
}

function splitV4ToolResultImages(output: LanguageModelV4ToolResultOutput): {
    output: LanguageModelV4ToolResultOutput;
    images: LanguageModelV4FilePart[];
} {
    if (output.type !== 'content') return { output, images: [] };
    const images = output.value.filter(isV4ImageFile);
    if (images.length === 0) return { output, images };
    const remaining = output.value.filter(item => !isV4ImageFile(item));
    return {
        output: {
            ...output,
            value: remaining.length > 0 ? remaining : [{ type: 'text', text: `[${images.length} image${images.length === 1 ? '' : 's'} attached below]` }],
        },
        images,
    };
}

/**
 * Tool outputs have no portable multimodal representation: OpenAI-compatible
 * chat APIs stringify them, while Anthropic and Google use different native
 * schemas. Move images to an adjacent user message, the one representation all
 * vision-capable provider adapters support, while preserving textual output.
 */
export function promoteToolResultImagesV4(prompt: LanguageModelV4Prompt): LanguageModelV4Prompt {
    const promoted: LanguageModelV4Prompt = [];
    let pending: ImageBatch<LanguageModelV4FilePart>[] = [];
    const flush = () => {
        if (pending.length === 0) return;
        promoted.push({ role: 'user', content: promotedImageContent(pending) });
        pending = [];
    };

    for (const message of prompt) {
        if (message.role !== 'tool') flush();
        if ((message.role !== 'tool' && message.role !== 'assistant') || !Array.isArray(message.content)) {
            promoted.push(message);
            continue;
        }
        const images: ImageBatch<LanguageModelV4FilePart>[] = [];
        const content = message.content.map(part => {
            if (part.type !== 'tool-result') return part;
            const split = splitV4ToolResultImages(part.output);
            if (split.images.length === 0) return part;
            images.push({ images: split.images, fallback: firstTextLine(part.output) });
            return { ...part, output: split.output };
        });
        promoted.push({ ...message, content } as typeof message);
        if (images.length > 0) {
            if (message.role === 'tool') pending.push(...images);
            else promoted.push({ role: 'user', content: promotedImageContent(images) });
        }
    }
    flush();
    return promoted;
}

type V3OutputFile = Extract<LanguageModelV3ToolResultOutput, { type: 'content' }>['value'][number];

function v3OutputImageToInputFile(value: V3OutputFile): LanguageModelV3FilePart | null {
    if (value.type !== 'file-data' && value.type !== 'file-url') return null;
    if (value.type === 'file-data') {
        if (!value.mediaType.startsWith('image/')) return null;
        return { type: 'file', data: value.data, mediaType: value.mediaType, filename: value.filename, providerOptions: value.providerOptions };
    }
    try {
        const url = new URL(value.url);
        const extension = url.pathname.split('.').pop()?.toLowerCase();
        const mediaType =
            extension === 'png'
                ? 'image/png'
                : extension === 'jpg' || extension === 'jpeg'
                  ? 'image/jpeg'
                  : extension === 'gif'
                    ? 'image/gif'
                    : extension === 'webp'
                      ? 'image/webp'
                      : null;
        return mediaType ? { type: 'file', data: url, mediaType, providerOptions: value.providerOptions } : null;
    } catch {
        return null;
    }
}

function splitV3ToolResultImages(output: LanguageModelV3ToolResultOutput): {
    output: LanguageModelV3ToolResultOutput;
    images: LanguageModelV3FilePart[];
} {
    if (output.type !== 'content') return { output, images: [] };
    const images = output.value.map(v3OutputImageToInputFile).filter((part): part is LanguageModelV3FilePart => !!part);
    if (images.length === 0) return { output, images };
    const remaining = output.value.filter(item => !v3OutputImageToInputFile(item));
    return {
        output: {
            ...output,
            value: remaining.length > 0 ? remaining : [{ type: 'text', text: `[${images.length} image${images.length === 1 ? '' : 's'} attached below]` }],
        },
        images,
    };
}

export function promoteToolResultImagesV3(prompt: LanguageModelV3Prompt): LanguageModelV3Prompt {
    const promoted: LanguageModelV3Prompt = [];
    let pending: ImageBatch<LanguageModelV3FilePart>[] = [];
    const flush = () => {
        if (pending.length === 0) return;
        promoted.push({ role: 'user', content: promotedImageContent(pending) });
        pending = [];
    };

    for (const message of prompt) {
        if (message.role !== 'tool') flush();
        if ((message.role !== 'tool' && message.role !== 'assistant') || !Array.isArray(message.content)) {
            promoted.push(message);
            continue;
        }
        const images: ImageBatch<LanguageModelV3FilePart>[] = [];
        const content = message.content.map(part => {
            if (part.type !== 'tool-result') return part;
            const split = splitV3ToolResultImages(part.output);
            if (split.images.length === 0) return part;
            images.push({ images: split.images, fallback: firstTextLine(part.output) });
            return { ...part, output: split.output };
        });
        promoted.push({ ...message, content } as typeof message);
        if (images.length > 0) {
            if (message.role === 'tool') pending.push(...images);
            else promoted.push({ role: 'user', content: promotedImageContent(images) });
        }
    }
    flush();
    return promoted;
}

export function withUniversalMultimodalInput<T>(model: T): T {
    if (!model || typeof model !== 'object') return model;
    const version = (model as { specificationVersion?: string }).specificationVersion;
    // A Claude model on Chat Completions would get earlier turns' thinking as
    // plain `reasoning_content` (reasoning-replay.ts).
    const stripReasoning = replaysReasoningAsText(model);
    // DeepSeek/Kimi thinking: every assistant message carries reasoning_content.
    const replay = <P extends readonly { role: string; content: unknown }[]>(prompt: P): P =>
        stripReasoning ? stripAssistantReasoning(prompt) : passesBackEmptyReasoning(model, prompt) ? withEmptyReasoningContent(prompt) : prompt;
    if (version === 'v3') {
        const v3Model = model as unknown as LanguageModelV3;
        return wrapLanguageModel({
            model: v3Model as never,
            middleware: {
                specificationVersion: 'v3',
                transformParams: async ({ params }: { params: LanguageModelV3CallOptions }) => ({
                    ...params,
                    prompt: promoteToolResultImagesV3(dedupeToolCallIds(replay(params.prompt))),
                }),
                wrapStream: async ({ doStream }: { doStream: () => ReturnType<LanguageModelV3['doStream']> }) => {
                    const result = await doStream();
                    return { ...result, stream: stopRunawayToolInput(dedupeToolCallStream(result.stream)) };
                },
            } as never,
        }) as unknown as T;
    }
    if (version !== 'v4') return model;
    const v4Model = model as unknown as LanguageModelV4;
    return wrapLanguageModel({
        model: v4Model,
        middleware: {
            transformParams: async ({ params }) =>
                ({
                    ...params,
                    prompt: promoteToolResultImagesV4(dedupeToolCallIds(replay(params.prompt))),
                }) as LanguageModelV4CallOptions,
            wrapStream: async ({ doStream }) => {
                const result = await doStream();
                return { ...result, stream: stopRunawayToolInput(dedupeToolCallStream(result.stream)) };
            },
        },
    }) as unknown as T;
}
