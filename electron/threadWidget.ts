/**
 * `POST /api/threads/:threadId/widget` and `alma send widget --thread <id>`:
 * insert a `tool-widgetRenderer` card into a thread without running the model,
 * matching the schema clients already render (desktop `bp_genui.go`, Android
 * `WidgetView.kt`, and `electron/tools/generativeUI.ts`).
 *
 * When the target thread is generating, `messageId` / `toolCallId` let the
 * server splice the card inline into the live assistant message right after
 * the tool call that ran the command (matching `send-photo`'s injection path).
 */
import type { UIMessage } from 'ai';

export const THREAD_WIDGET_MAX_TITLE_LENGTH = 200;
export const THREAD_WIDGET_MAX_DESCRIPTION_LENGTH = 2000;
export const THREAD_WIDGET_MAX_HTML_BYTES = 1024 * 1024;

export interface ThreadWidgetInput {
    title: string;
    description?: string;
    html: string;
}

export interface ParsedThreadWidget extends ThreadWidgetInput {
    messageId?: string;
    toolCallId?: string;
}

export class ThreadWidgetError extends Error {
    constructor(
        public readonly status: number,
        message: string
    ) {
        super(message);
    }
}

export function parseThreadWidget(body: unknown): ParsedThreadWidget {
    const obj = body && typeof body === 'object' ? (body as Record<string, unknown>) : undefined;
    const rawTitle = obj?.title;
    if (typeof rawTitle !== 'string' || !rawTitle.trim()) {
        throw new ThreadWidgetError(400, 'title required');
    }
    const title = rawTitle.trim();
    if (title.length > THREAD_WIDGET_MAX_TITLE_LENGTH) {
        throw new ThreadWidgetError(400, `title must be at most ${THREAD_WIDGET_MAX_TITLE_LENGTH} characters`);
    }

    let description: string | undefined;
    const rawDescription = obj?.description;
    if (rawDescription !== undefined && rawDescription !== null) {
        if (typeof rawDescription !== 'string') {
            throw new ThreadWidgetError(400, 'description must be a string');
        }
        const trimmedDescription = rawDescription.trim();
        if (trimmedDescription.length > THREAD_WIDGET_MAX_DESCRIPTION_LENGTH) {
            throw new ThreadWidgetError(400, `description must be at most ${THREAD_WIDGET_MAX_DESCRIPTION_LENGTH} characters`);
        }
        if (trimmedDescription) description = trimmedDescription;
    }

    const rawHtml = obj?.html;
    if (typeof rawHtml !== 'string' || !rawHtml.trim()) {
        throw new ThreadWidgetError(400, 'html required');
    }
    const html = rawHtml.trim();
    if (Buffer.byteLength(html, 'utf8') > THREAD_WIDGET_MAX_HTML_BYTES) {
        throw new ThreadWidgetError(400, `html must be at most ${THREAD_WIDGET_MAX_HTML_BYTES} bytes`);
    }

    let messageId: string | undefined;
    const rawMessageId = obj?.messageId;
    if (rawMessageId !== undefined && rawMessageId !== null) {
        if (typeof rawMessageId !== 'string' || !rawMessageId.trim()) {
            throw new ThreadWidgetError(400, 'Invalid messageId');
        }
        messageId = rawMessageId.trim();
    }

    let toolCallId: string | undefined;
    const rawToolCallId = obj?.toolCallId;
    if (rawToolCallId !== undefined && rawToolCallId !== null) {
        if (typeof rawToolCallId !== 'string') {
            throw new ThreadWidgetError(400, 'toolCallId must be a string');
        }
        const trimmedToolCallId = rawToolCallId.trim();
        if (trimmedToolCallId) toolCallId = trimmedToolCallId;
    }

    return {
        title,
        ...(description !== undefined ? { description } : {}),
        html,
        ...(messageId !== undefined ? { messageId } : {}),
        ...(toolCallId !== undefined ? { toolCallId } : {}),
    };
}

/** Build the finished `tool-widgetRenderer` UI part (shared by idle and live-turn delivery). */
export function threadWidgetPart(input: ThreadWidgetInput, toolCallId: string): UIMessage['parts'][number] {
    return {
        type: 'tool-widgetRenderer',
        toolCallId,
        state: 'output-available',
        input:
            input.description !== undefined
                ? { title: input.title, description: input.description, html: input.html }
                : { title: input.title, html: input.html },
        output: { rendered: true },
    } as unknown as UIMessage['parts'][number];
}

/** The stored row of a standalone widget (the Go server writes the same JSON, widget.go). */
export function threadWidgetMessage(id: string, input: ThreadWidgetInput, toolCallId = `widget_${id}`): UIMessage {
    return {
        id,
        role: 'assistant',
        parts: [threadWidgetPart(input, toolCallId)],
    };
}
