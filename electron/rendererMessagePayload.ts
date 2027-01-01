import type { UIMessage } from 'ai';

type ToolImageOutput = Record<string, unknown> & {
    image_base64?: unknown;
    image_cache_file?: unknown;
    mime_type?: unknown;
};

const isImageFilePart = (part: unknown): boolean => {
    if (!part || typeof part !== 'object') return false;
    const candidate = part as { type?: unknown; mediaType?: unknown };
    return candidate.type === 'file' && typeof candidate.mediaType === 'string' && candidate.mediaType.startsWith('image/');
};

const getToolOutput = (part: unknown): ToolImageOutput | null => {
    if (!part || typeof part !== 'object') return null;
    const candidate = part as { type?: unknown; state?: unknown; output?: unknown };
    if (typeof candidate.type !== 'string' || !(candidate.type.startsWith('tool-') || candidate.type === 'dynamic-tool')) return null;
    if (typeof candidate.state === 'string' && candidate.state !== 'output-available') return null;
    if (!candidate.output || typeof candidate.output !== 'object') return null;
    return candidate.output as ToolImageOutput;
};

const getFlatToolImageOutput = (part: unknown): ToolImageOutput | null => {
    const output = getToolOutput(part);
    if (!output) return null;
    const hasBase64 = typeof output.image_base64 === 'string' && output.image_base64.length >= 16;
    const hasCacheFile = typeof output.image_cache_file === 'string' && output.image_cache_file.length > 0;
    return hasBase64 || hasCacheFile ? output : null;
};

export function externalizeToolImageBase64(message: UIMessage, persist: (base64: string, mediaType: string) => string | undefined): UIMessage {
    const parts = message.parts;
    if (!Array.isArray(parts)) return message;

    let changed = false;
    const nextParts = parts.map(part => {
        const output = getFlatToolImageOutput(part);
        if (!output || typeof output.image_base64 !== 'string') return part;
        const mediaType = typeof output.mime_type === 'string' && output.mime_type.startsWith('image/') ? output.mime_type : 'image/jpeg';
        const cacheFile = persist(output.image_base64, mediaType);
        if (!cacheFile) return part;
        const { image_base64: _discardedBase64, ...restOutput } = output;
        changed = true;
        return {
            ...(part as object),
            output: { ...restOutput, image_cache_file: cacheFile },
        } as (typeof parts)[number];
    });

    return changed ? { ...message, parts: nextParts as typeof parts } : message;
}

function getToolPartName(part: unknown): string | undefined {
    if (!part || typeof part !== 'object') return undefined;
    const candidate = part as { type?: unknown; toolName?: unknown };
    if (typeof candidate.type === 'string' && candidate.type.startsWith('tool-')) {
        return candidate.type.slice('tool-'.length);
    }
    if (candidate.type === 'dynamic-tool' && typeof candidate.toolName === 'string') {
        return candidate.toolName;
    }
    return undefined;
}

export async function rehydrateCachedToolImages(
    messages: UIMessage[],
    readBase64: (cacheFile: string) => Promise<string | undefined>,
    shouldRehydrate?: (toolName: string) => boolean
): Promise<UIMessage[]> {
    const result: UIMessage[] = [];
    for (const message of messages) {
        const parts = message.parts;
        if (!Array.isArray(parts)) {
            result.push(message);
            continue;
        }
        let changed = false;
        const nextParts = [] as typeof parts;
        for (const part of parts) {
            const output = getFlatToolImageOutput(part);
            if (!output || typeof output.image_cache_file !== 'string' || typeof output.image_base64 === 'string') {
                nextParts.push(part);
                continue;
            }
            if (shouldRehydrate) {
                const toolName = getToolPartName(part);
                if (!toolName || !shouldRehydrate(toolName)) {
                    nextParts.push(part);
                    continue;
                }
            }
            const base64 = await readBase64(output.image_cache_file);
            if (!base64) {
                nextParts.push(part);
                continue;
            }
            const { image_cache_file: _privateCacheFile, ...modelOutput } = output;
            changed = true;
            nextParts.push({ ...(part as object), output: { ...modelOutput, image_base64: base64 } } as (typeof parts)[number]);
        }
        result.push(changed ? { ...message, parts: nextParts } : message);
    }
    return result;
}

type PersistImage = (bytes: Buffer, mimeType: string) => string | undefined;
const nestedImageTypes = new Set(['image/png', 'image/jpeg', 'image/webp', 'image/gif']);

function slimContentImage(block: unknown, persist: PersistImage): unknown {
    if (!block || typeof block !== 'object') return block;
    const image = block as Record<string, unknown>;
    const { data, mimeType } = image;
    if (image.type !== 'image' || typeof mimeType !== 'string' || !nestedImageTypes.has(mimeType)) return block;
    if (typeof data !== 'string' || !data.length || data.length % 4 !== 0) return block;
    try {
        // Node also accepts whitespace, URL-safe characters and malformed padding.
        const bytes = Buffer.from(data, 'base64');
        if (bytes.toString('base64') !== data) return block;
        const imageUrl = persist(bytes, mimeType);
        if (!imageUrl) return block;
        const { data: _discardedData, ...rest } = image;
        return { ...rest, image_url: imageUrl };
    } catch {
        return block;
    }
}

/** Replace image bytes only on HTTP/WS copies, leaving durable and model messages intact. */
export function slimMessageImagesForRenderer<T extends { message?: UIMessage }>(
    row: T,
    resolveImageUrl: (imageIndex: number) => string | undefined,
    persistImage?: PersistImage
): T {
    const parts = row.message?.parts;
    if (!Array.isArray(parts)) return row;

    let imageIndex = 0;
    let changed = false;
    const nextParts = parts.map(part => {
        if (isImageFilePart(part)) {
            imageIndex += 1;
            return part;
        }

        const output = getToolOutput(part);
        if (!output) return part;

        let nextOutput = output;
        // Only file parts and flat tool images have gallery indices. A tool can carry both shapes.
        if (getFlatToolImageOutput(part)) {
            const imageUrl = resolveImageUrl(imageIndex++);
            if (imageUrl) {
                const { image_base64: _discardedBase64, image_cache_file: _privateCacheFile, ...rest } = output;
                nextOutput = { ...rest, image_url: imageUrl };
            }
        }
        const state = (part as { state?: unknown }).state;
        if (persistImage && (state === undefined || state === 'output-available') && Array.isArray(output.content)) {
            let replaced = false;
            const content = output.content.map(block => {
                const next = slimContentImage(block, persistImage);
                if (next !== block) replaced = true;
                return next;
            });
            if (replaced) nextOutput = { ...nextOutput, content };
        }
        if (nextOutput === output) return part;
        changed = true;
        return { ...(part as object), output: nextOutput } as (typeof parts)[number];
    });

    if (!changed) return row;
    return {
        ...row,
        message: {
            ...row.message,
            parts: nextParts as typeof parts,
        },
    };
}
