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

type PromotedImage<T> = {
    part: T;
    filename?: string;
    fallbackLabel?: string;
    sourceId: number;
};

function firstNonEmptyTextLine(items: ReadonlyArray<{ type?: unknown; text?: unknown }>): string | undefined {
    for (const item of items) {
        if (item.type !== 'text' || typeof item.text !== 'string') continue;
        const firstLine = item.text
            .split(/\r?\n/)
            .map(l => l.trim())
            .find(Boolean);
        if (firstLine) {
            if (firstLine.length <= 200) return firstLine;
            let cut = 197;
            const code = firstLine.charCodeAt(cut - 1);
            if (code >= 0xd800 && code <= 0xdbff) cut--;
            return `${firstLine.slice(0, cut)}...`;
        }
    }
    return undefined;
}

function buildPromotedImageContent<T extends { filename?: string }>(items: PromotedImage<T>[]): Array<{ type: 'text'; text: string } | T> {
    const sources = new Set(items.map(i => i.sourceId));
    const multiSource = sources.size > 1;
    const content: Array<{ type: 'text'; text: string } | T> = [{ type: 'text', text: 'Images returned by the preceding tool call:' }];
    for (const item of items) {
        const label = item.filename?.trim() || (multiSource ? item.fallbackLabel?.trim() : undefined);
        if (label) {
            content.push({ type: 'text', text: `Image: ${label}` });
        }
        content.push(item.part);
    }
    return content;
}

function splitV4ToolResultImages(
    output: LanguageModelV4ToolResultOutput,
    sourceId: number
): {
    output: LanguageModelV4ToolResultOutput;
    images: PromotedImage<LanguageModelV4FilePart>[];
} {
    if (output.type !== 'content') return { output, images: [] };
    const rawImages = output.value.filter(isV4ImageFile);
    if (rawImages.length === 0) return { output, images: [] };
    const remaining = output.value.filter(item => !isV4ImageFile(item));
    const fallbackLabel = firstNonEmptyTextLine(remaining);
    const images: PromotedImage<LanguageModelV4FilePart>[] = rawImages.map(part => ({
        part,
        filename: typeof part.filename === 'string' && part.filename.trim() ? part.filename.trim() : undefined,
        fallbackLabel,
        sourceId,
    }));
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
 * vision-capable provider adapters support, while preserving textual output
 * and labeling each image with its filename/source so parallel calls stay unambiguous.
 */
export function promoteToolResultImagesV4(prompt: LanguageModelV4Prompt): LanguageModelV4Prompt {
    const promoted: LanguageModelV4Prompt = [];
    let pending: PromotedImage<LanguageModelV4FilePart>[] = [];
    let nextSourceId = 0;
    const flush = () => {
        if (pending.length === 0) return;
        promoted.push({ role: 'user', content: buildPromotedImageContent(pending) });
        pending = [];
    };

    for (const message of prompt) {
        if (message.role !== 'tool') flush();
        if ((message.role !== 'tool' && message.role !== 'assistant') || !Array.isArray(message.content)) {
            promoted.push(message);
            continue;
        }
        const images: PromotedImage<LanguageModelV4FilePart>[] = [];
        const content = message.content.map(part => {
            if (part.type !== 'tool-result') return part;
            const split = splitV4ToolResultImages(part.output, ++nextSourceId);
            images.push(...split.images);
            return split.images.length > 0 ? { ...part, output: split.output } : part;
        });
        promoted.push({ ...message, content } as typeof message);
        if (images.length > 0) {
            if (message.role === 'tool') pending.push(...images);
            else promoted.push({ role: 'user', content: buildPromotedImageContent(images) });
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

function splitV3ToolResultImages(
    output: LanguageModelV3ToolResultOutput,
    sourceId: number
): {
    output: LanguageModelV3ToolResultOutput;
    images: PromotedImage<LanguageModelV3FilePart>[];
} {
    if (output.type !== 'content') return { output, images: [] };
    const rawImages = output.value.map(v3OutputImageToInputFile).filter((part): part is LanguageModelV3FilePart => !!part);
    if (rawImages.length === 0) return { output, images: [] };
    const remaining = output.value.filter(item => !v3OutputImageToInputFile(item));
    const fallbackLabel = firstNonEmptyTextLine(remaining);
    const images: PromotedImage<LanguageModelV3FilePart>[] = rawImages.map(part => ({
        part,
        filename: typeof part.filename === 'string' && part.filename.trim() ? part.filename.trim() : undefined,
        fallbackLabel,
        sourceId,
    }));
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
    let pending: PromotedImage<LanguageModelV3FilePart>[] = [];
    let nextSourceId = 0;
    const flush = () => {
        if (pending.length === 0) return;
        promoted.push({ role: 'user', content: buildPromotedImageContent(pending) });
        pending = [];
    };

    for (const message of prompt) {
        if (message.role !== 'tool') flush();
        if ((message.role !== 'tool' && message.role !== 'assistant') || !Array.isArray(message.content)) {
            promoted.push(message);
            continue;
        }
        const images: PromotedImage<LanguageModelV3FilePart>[] = [];
        const content = message.content.map(part => {
            if (part.type !== 'tool-result') return part;
            const split = splitV3ToolResultImages(part.output, ++nextSourceId);
            images.push(...split.images);
            return split.images.length > 0 ? { ...part, output: split.output } : part;
        });
        promoted.push({ ...message, content } as typeof message);
        if (images.length > 0) {
            if (message.role === 'tool') pending.push(...images);
            else promoted.push({ role: 'user', content: buildPromotedImageContent(images) });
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
