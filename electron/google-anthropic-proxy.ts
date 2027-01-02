/**
 * Google Anthropic Proxy
 *
 * This module provides proxy functionality to convert Anthropic Messages API requests
 * to Google Gemini API format for plugin providers using the Google SDK.
 *
 * Unlike the AI SDK approach, this directly calls the Gemini API using the plugin's
 * custom fetch function, which allows proper URL construction and authentication.
 */

import { randomUUID } from 'node:crypto';
import type { Request, Response as ExpressResponse } from 'express';
import { clientAbortController, PROXY_ABORTED_MESSAGE, type ProxyOptions } from './responses-api';

/** A Gemini stream that ended (cleanly) before any candidate carried a finishReason. */
export const GEMINI_STREAM_TRUNCATED_MESSAGE = 'Upstream stream ended before a finish reason';
import { anthropicMessagesRequestSchema, type AnthropicMessagesRequestInput } from './anthropic-api';
import { logProxyBody } from './proxy-debug';

// ============================================================================
// Types
// ============================================================================

interface AnthropicTextBlock {
    type: 'text';
    text: string;
}

interface AnthropicImageBlock {
    type: 'image';
    source: {
        type: 'base64';
        media_type: 'image/jpeg' | 'image/png' | 'image/gif' | 'image/webp';
        data: string;
    };
}

interface AnthropicToolUseBlock {
    type: 'tool_use';
    id: string;
    name: string;
    input: Record<string, unknown>;
}

interface AnthropicToolResultBlock {
    type: 'tool_result';
    tool_use_id: string;
    content?: string | AnthropicContentBlock[];
    is_error?: boolean;
}

type AnthropicContentBlock = AnthropicTextBlock | AnthropicImageBlock | AnthropicToolUseBlock | AnthropicToolResultBlock;

interface AnthropicUsage {
    input_tokens: number;
    output_tokens: number;
}

interface AnthropicResponseMessage {
    id: string;
    type: 'message';
    role: 'assistant';
    content: AnthropicContentBlock[];
    model: string;
    stop_reason: 'end_turn' | 'max_tokens' | 'stop_sequence' | 'tool_use' | null;
    stop_sequence: string | null;
    usage: AnthropicUsage;
}

interface AnthropicStreamEvent {
    type: string;
    index?: number;
    message?: Partial<AnthropicResponseMessage>;
    content_block?: AnthropicContentBlock;
    delta?: {
        type: string;
        text?: string;
        partial_json?: string;
        stop_reason?: string;
        stop_sequence?: string | null;
    };
    usage?: { input_tokens?: number; output_tokens?: number };
}

// Google Gemini API types
interface GeminiPart {
    text?: string;
    inlineData?: {
        mimeType: string;
        data: string;
    };
    functionCall?: {
        name: string;
        args: Record<string, unknown>;
    };
    functionResponse?: {
        name: string;
        response: {
            content: string;
        };
    };
}

interface GeminiContent {
    role: 'user' | 'model';
    parts: GeminiPart[];
}

interface GeminiRequest {
    contents: GeminiContent[];
    systemInstruction?: {
        parts: Array<{ text: string }>;
    };
    generationConfig?: {
        maxOutputTokens?: number;
        temperature?: number;
        topP?: number;
        topK?: number;
        stopSequences?: string[];
    };
    tools?: Array<{
        functionDeclarations: Array<{
            name: string;
            description?: string;
            parameters?: Record<string, unknown>;
        }>;
    }>;
}

interface GeminiCandidate {
    content: {
        role: string;
        parts: GeminiPart[];
    };
    finishReason: string;
}

interface GeminiResponse {
    candidates: GeminiCandidate[];
    usageMetadata?: {
        promptTokenCount?: number;
        candidatesTokenCount?: number;
        totalTokenCount?: number;
    };
}

// ============================================================================
// Utilities
// ============================================================================

function generateUniqueId(prefix: string): string {
    // Use crypto.randomUUID for truly unique IDs without global state
    return `${prefix}_${randomUUID()}`;
}

/**
 * Transform JSON Schema to Gemini-compatible format.
 * Uses a whitelist approach - only keeps fields that Gemini supports.
 *
 * Gemini supported fields:
 * - type: string, number, integer, boolean, array, object
 * - description: field description
 * - properties: object properties (recursively transformed)
 * - required: array of required property names
 * - items: array item schema (recursively transformed)
 * - enum: enumeration values
 * - nullable: whether value can be null
 * - format: format hint (date-time, etc.)
 * - anyOf: union types (recursively transformed)
 * - oneOf: one-of types (recursively transformed)
 */
function transformSchemaForGemini(schema: Record<string, unknown>): Record<string, unknown> {
    const result: Record<string, unknown> = {};

    // Supported primitive fields (copy directly)
    if ('type' in schema) result.type = schema.type;
    if ('description' in schema) result.description = schema.description;
    if ('enum' in schema) result.enum = schema.enum;
    if ('nullable' in schema) result.nullable = schema.nullable;
    if ('format' in schema) result.format = schema.format;
    if ('required' in schema) result.required = schema.required;

    // Recursively transform nested schemas
    if ('properties' in schema && schema.properties && typeof schema.properties === 'object') {
        const properties: Record<string, unknown> = {};
        for (const [key, value] of Object.entries(schema.properties as Record<string, unknown>)) {
            if (value && typeof value === 'object') {
                properties[key] = transformSchemaForGemini(value as Record<string, unknown>);
            }
        }
        result.properties = properties;
    }

    if ('items' in schema && schema.items && typeof schema.items === 'object') {
        result.items = transformSchemaForGemini(schema.items as Record<string, unknown>);
    }

    if ('anyOf' in schema && Array.isArray(schema.anyOf)) {
        result.anyOf = schema.anyOf.map(item => (item && typeof item === 'object' ? transformSchemaForGemini(item as Record<string, unknown>) : item));
    }

    if ('oneOf' in schema && Array.isArray(schema.oneOf)) {
        result.oneOf = schema.oneOf.map(item => (item && typeof item === 'object' ? transformSchemaForGemini(item as Record<string, unknown>) : item));
    }

    return result;
}

// ============================================================================
// Conversion: Anthropic → Google Gemini
// ============================================================================

export function convertAnthropicToGemini(body: AnthropicMessagesRequestInput): GeminiRequest {
    const contents: GeminiContent[] = [];

    // Track tool names for tool_result mapping
    const toolCallNames = new Map<string, string>();
    let hasSystemInstruction = Boolean(body.system);
    let systemText = body.system ? (typeof body.system === 'string' ? body.system : body.system.map(block => block.text).join('\n')) : '';
    let seenConversationMsg = false;
    const pendingSystemTexts: string[] = [];

    const flushPendingSystem = () => {
        if (pendingSystemTexts.length === 0) return;
        const sysParts: GeminiPart[] = pendingSystemTexts.map(text => ({ text }));
        const last = contents[contents.length - 1];
        if (last && last.role === 'user') {
            last.parts.push(...sysParts);
        } else {
            contents.push({ role: 'user', parts: sysParts });
        }
        pendingSystemTexts.length = 0;
    };

    // Convert messages
    for (const msg of body.messages) {
        if (msg.role === 'system') {
            let text = '';
            if (typeof msg.content === 'string') {
                if (msg.content && msg.content.trim().length > 0) {
                    text = msg.content;
                }
            } else {
                text = msg.content
                    .filter((block): block is AnthropicTextBlock => block.type === 'text' && Boolean(block.text) && block.text.trim().length > 0)
                    .map(block => block.text)
                    .join('\n');
            }
            if (!text) continue;
            if (!seenConversationMsg) {
                systemText = hasSystemInstruction && systemText !== '' ? `${systemText}\n\n${text}` : text;
                hasSystemInstruction = true;
            } else {
                pendingSystemTexts.push(text);
            }
        } else if (msg.role === 'user') {
            seenConversationMsg = true;
            const parts: GeminiPart[] = [];
            let hasFunctionResponse = false;

            if (typeof msg.content === 'string') {
                parts.push({ text: msg.content });
            } else {
                for (const block of msg.content) {
                    if (block.type === 'text') {
                        parts.push({ text: block.text });
                    } else if (block.type === 'image') {
                        const imageBlock = block as AnthropicImageBlock;
                        parts.push({
                            inlineData: {
                                mimeType: imageBlock.source.media_type,
                                data: imageBlock.source.data,
                            },
                        });
                    } else if (block.type === 'tool_result') {
                        const toolResult = block as AnthropicToolResultBlock;
                        const toolName = toolCallNames.get(toolResult.tool_use_id) || 'unknown_tool';
                        const resultContent =
                            typeof toolResult.content === 'string'
                                ? toolResult.content
                                : Array.isArray(toolResult.content)
                                  ? toolResult.content
                                        .filter((b): b is AnthropicTextBlock => b.type === 'text')
                                        .map(b => b.text)
                                        .join('\n')
                                  : '';
                        hasFunctionResponse = true;
                        parts.push({
                            functionResponse: {
                                name: toolName,
                                response: { content: resultContent },
                            },
                        });
                    }
                }
            }

            if (parts.length > 0) {
                if (pendingSystemTexts.length > 0) {
                    const sysParts: GeminiPart[] = pendingSystemTexts.map(text => ({ text }));
                    if (hasFunctionResponse) {
                        parts.push(...sysParts);
                    } else {
                        parts.unshift(...sysParts);
                    }
                    pendingSystemTexts.length = 0;
                }
                contents.push({ role: 'user', parts });
            }
        } else if (msg.role === 'assistant') {
            seenConversationMsg = true;
            const parts: GeminiPart[] = [];

            if (typeof msg.content === 'string') {
                parts.push({ text: msg.content });
            } else {
                for (const block of msg.content) {
                    if (block.type === 'text') {
                        parts.push({ text: block.text });
                    } else if (block.type === 'tool_use') {
                        const toolUse = block as AnthropicToolUseBlock;
                        // Track tool call for later tool_result mapping
                        toolCallNames.set(toolUse.id, toolUse.name);
                        parts.push({
                            functionCall: {
                                name: toolUse.name,
                                args: toolUse.input,
                            },
                        });
                    }
                }
            }

            if (parts.length > 0) {
                flushPendingSystem();
                contents.push({ role: 'model', parts });
            }
        }
    }

    flushPendingSystem();

    // Build request
    // Note: Don't include model in body - internal APIs get it from URL path
    // and the plugin's fetch function handles URL transformation
    const request: GeminiRequest = {
        contents,
    };

    // Add system instruction
    if (hasSystemInstruction) {
        request.systemInstruction = {
            parts: [{ text: systemText }],
        };
    }

    // Add generation config
    request.generationConfig = {
        maxOutputTokens: body.max_tokens,
        temperature: body.temperature,
        topP: body.top_p,
        topK: body.top_k,
        stopSequences: body.stop_sequences,
    };

    // Add tools
    if (body.tools && body.tools.length > 0) {
        request.tools = [
            {
                functionDeclarations: body.tools.map(tool => ({
                    name: tool.name,
                    description: tool.description,
                    // Transform to Gemini-compatible JSON Schema (whitelist approach)
                    parameters: transformSchemaForGemini(tool.input_schema as Record<string, unknown>),
                })),
            },
        ];
    }

    return request;
}

// ============================================================================
// Conversion: Google Gemini → Anthropic
// ============================================================================

function convertGeminiToAnthropic(geminiResponse: GeminiResponse, model: string, messageId: string): AnthropicResponseMessage {
    const content: AnthropicContentBlock[] = [];
    let stopReason: AnthropicResponseMessage['stop_reason'] = 'end_turn';

    if (geminiResponse.candidates && geminiResponse.candidates.length > 0) {
        const candidate = geminiResponse.candidates[0];

        // Map finish reason
        switch (candidate.finishReason) {
            case 'MAX_TOKENS':
                stopReason = 'max_tokens';
                break;
            case 'STOP':
                stopReason = 'end_turn';
                break;
            case 'SAFETY':
            case 'RECITATION':
            case 'OTHER':
                stopReason = 'end_turn';
                break;
            default:
                stopReason = 'end_turn';
        }

        // Check for function calls to set stop_reason
        const hasFunctionCalls = candidate.content?.parts?.some(p => p.functionCall);
        if (hasFunctionCalls) {
            stopReason = 'tool_use';
        }

        // Convert parts to Anthropic content blocks
        if (candidate.content?.parts) {
            for (const part of candidate.content.parts) {
                if (part.text) {
                    content.push({ type: 'text', text: part.text });
                } else if (part.functionCall) {
                    content.push({
                        type: 'tool_use',
                        id: generateUniqueId('toolu'),
                        name: part.functionCall.name,
                        input: part.functionCall.args || {},
                    });
                }
            }
        }
    }

    return {
        id: messageId,
        type: 'message',
        role: 'assistant',
        content,
        model,
        stop_reason: stopReason,
        stop_sequence: null,
        usage: {
            input_tokens: geminiResponse.usageMetadata?.promptTokenCount || 0,
            output_tokens: geminiResponse.usageMetadata?.candidatesTokenCount || 0,
        },
    };
}

// ============================================================================
// Main Handler
// ============================================================================

export async function handleAnthropicApiViaGoogle(req: Request, res: ExpressResponse, base: ProxyOptions): Promise<void> {
    // The upstream request is cancelled when the client goes away.
    const abort = clientAbortController(res);
    try {
        await serveViaGoogle(req, res, { ...base, signal: abort.signal });
    } finally {
        abort.abort();
    }
}

async function serveViaGoogle(req: Request, res: ExpressResponse, options: ProxyOptions): Promise<void> {
    const startTime = Date.now();
    console.log(`[Google Anthropic Proxy] Request started at ${startTime}`);
    console.log(`[Google Anthropic Proxy] baseUrl: ${options.baseUrl}, hasCustomFetch: ${!!options.customFetch}`);

    // Validate request body
    const parseResult = anthropicMessagesRequestSchema.safeParse(req.body);
    if (!parseResult.success) {
        console.error(`[Google Anthropic Proxy] Validation failed:`, JSON.stringify(parseResult.error.issues, null, 2));
        res.status(400).json({
            type: 'error',
            error: {
                type: 'invalid_request_error',
                message: 'Invalid request body',
                details: parseResult.error.issues,
            },
        });
        return;
    }

    const body = parseResult.data;
    console.log(`[Google Anthropic Proxy] Model: ${body.model}, Stream: ${body.stream}`);

    // Convert Anthropic request to Gemini format
    const geminiRequest = convertAnthropicToGemini(body);
    const messageId = generateUniqueId('msg');

    // Use the plugin's custom fetch if available, otherwise use global fetch
    const fetchFn = options.customFetch || globalThis.fetch;

    // Construct the API URL
    // The plugin's custom fetch will handle URL transformation if needed
    const baseUrl = (options.baseUrl || 'https://generativelanguage.googleapis.com/v1beta').replace(/\/+$/, '');
    const endpoint = body.stream ? 'streamGenerateContent' : 'generateContent';
    const apiUrl = `${baseUrl}/models/${body.model}:${endpoint}`;

    console.log(`[Google Anthropic Proxy] API URL: ${apiUrl}`);
    logProxyBody('Google Anthropic Proxy', geminiRequest, 'Request body', 2000, true);

    // Build headers
    const headers: Record<string, string> = {
        'Content-Type': 'application/json',
        ...options.headers,
    };

    // Add API key if provided and not using custom fetch (custom fetch handles auth)
    if (options.apiKey && !options.customFetch) {
        headers['x-goog-api-key'] = options.apiKey;
    }

    if (body.stream) {
        // Streaming response
        res.setHeader('Content-Type', 'text/event-stream');
        res.setHeader('Connection', 'keep-alive');
        res.setHeader('Cache-Control', 'no-cache');
        res.flushHeaders();

        try {
            const response = await fetchFn(apiUrl + '?alt=sse', {
                method: 'POST',
                headers,
                body: JSON.stringify(geminiRequest),
                signal: options.signal,
            });

            if (!response.ok) {
                const errorText = await response.text();
                console.error(`[Google Anthropic Proxy] API error: ${response.status} ${errorText}`);
                throw new Error(`API error: ${response.status} - ${errorText}`);
            }

            // Emit message_start
            const messageStart: AnthropicStreamEvent = {
                type: 'message_start',
                message: {
                    id: messageId,
                    type: 'message',
                    role: 'assistant',
                    content: [],
                    model: body.model,
                    stop_reason: null,
                    stop_sequence: null,
                    usage: { input_tokens: 0, output_tokens: 0 },
                },
            };
            res.write(`event: message_start\ndata: ${JSON.stringify(messageStart)}\n\n`);

            let contentBlockIndex = 0;
            let currentTextBlock = false;
            let inputTokens = 0;
            let outputTokens = 0;
            let stopReason: AnthropicResponseMessage['stop_reason'] = 'end_turn';

            // Process SSE stream
            const reader = response.body?.getReader();
            if (!reader) {
                throw new Error('No response body');
            }

            const decoder = new TextDecoder();
            let buffer = '';
            let readerDone = false;
            let finished = false;
            // A custom fetch may let go of the signal once headers arrive.
            const cancelBody = () => void reader.cancel().catch(() => undefined);
            options.signal?.addEventListener('abort', cancelBody);

            while (!readerDone) {
                const { done, value } = await reader.read();
                if (done) {
                    readerDone = true;
                    break;
                }

                buffer += decoder.decode(value, { stream: true });
                const lines = buffer.split('\n');
                buffer = lines.pop() || '';

                for (const line of lines) {
                    if (line.startsWith('data: ')) {
                        const data = line.slice(6);
                        if (data === '[DONE]') continue;

                        try {
                            const chunk: GeminiResponse = JSON.parse(data);

                            // Update usage
                            if (chunk.usageMetadata) {
                                inputTokens = chunk.usageMetadata.promptTokenCount || 0;
                                outputTokens = chunk.usageMetadata.candidatesTokenCount || 0;
                            }

                            if (chunk.candidates && chunk.candidates.length > 0) {
                                const candidate = chunk.candidates[0];

                                // Check finish reason
                                if (candidate.finishReason) {
                                    finished = true;
                                    if (candidate.finishReason === 'MAX_TOKENS') {
                                        stopReason = 'max_tokens';
                                    } else if (candidate.finishReason === 'STOP') {
                                        stopReason = 'end_turn';
                                    }
                                }

                                // Process parts
                                if (candidate.content?.parts) {
                                    for (const part of candidate.content.parts) {
                                        if (part.text) {
                                            if (!currentTextBlock) {
                                                // Start new text block
                                                const blockStart: AnthropicStreamEvent = {
                                                    type: 'content_block_start',
                                                    index: contentBlockIndex,
                                                    content_block: { type: 'text', text: '' },
                                                };
                                                res.write(`event: content_block_start\ndata: ${JSON.stringify(blockStart)}\n\n`);
                                                currentTextBlock = true;
                                            }

                                            const delta: AnthropicStreamEvent = {
                                                type: 'content_block_delta',
                                                index: contentBlockIndex,
                                                delta: { type: 'text_delta', text: part.text },
                                            };
                                            res.write(`event: content_block_delta\ndata: ${JSON.stringify(delta)}\n\n`);
                                        } else if (part.functionCall) {
                                            // Close text block if open
                                            if (currentTextBlock) {
                                                const blockStop: AnthropicStreamEvent = {
                                                    type: 'content_block_stop',
                                                    index: contentBlockIndex,
                                                };
                                                res.write(`event: content_block_stop\ndata: ${JSON.stringify(blockStop)}\n\n`);
                                                contentBlockIndex++;
                                                currentTextBlock = false;
                                            }

                                            stopReason = 'tool_use';

                                            // Emit tool use block
                                            const toolId = generateUniqueId('toolu');
                                            const toolBlockStart: AnthropicStreamEvent = {
                                                type: 'content_block_start',
                                                index: contentBlockIndex,
                                                content_block: {
                                                    type: 'tool_use',
                                                    id: toolId,
                                                    name: part.functionCall.name,
                                                    input: {},
                                                },
                                            };
                                            res.write(`event: content_block_start\ndata: ${JSON.stringify(toolBlockStart)}\n\n`);

                                            // Emit input JSON
                                            const inputJson = JSON.stringify(part.functionCall.args || {});
                                            const toolDelta: AnthropicStreamEvent = {
                                                type: 'content_block_delta',
                                                index: contentBlockIndex,
                                                delta: { type: 'input_json_delta', partial_json: inputJson },
                                            };
                                            res.write(`event: content_block_delta\ndata: ${JSON.stringify(toolDelta)}\n\n`);

                                            const toolBlockStop: AnthropicStreamEvent = {
                                                type: 'content_block_stop',
                                                index: contentBlockIndex,
                                            };
                                            res.write(`event: content_block_stop\ndata: ${JSON.stringify(toolBlockStop)}\n\n`);
                                            contentBlockIndex++;
                                        }
                                    }
                                }
                            }
                        } catch {
                            // Ignore JSON parse errors
                        }
                    }
                }
            }

            options.signal?.removeEventListener('abort', cancelBody);
            // An aborted or early-closed stream must not stop cleanly.
            if (options.signal?.aborted) throw new Error(PROXY_ABORTED_MESSAGE);
            if (!finished) throw new Error(GEMINI_STREAM_TRUNCATED_MESSAGE);

            // Close text block if still open
            if (currentTextBlock) {
                const blockStop: AnthropicStreamEvent = {
                    type: 'content_block_stop',
                    index: contentBlockIndex,
                };
                res.write(`event: content_block_stop\ndata: ${JSON.stringify(blockStop)}\n\n`);
            }

            // Emit message_delta with stop_reason
            const messageDelta: AnthropicStreamEvent = {
                type: 'message_delta',
                delta: { type: 'message_delta', stop_reason: stopReason },
                usage: { input_tokens: inputTokens, output_tokens: outputTokens },
            };
            res.write(`event: message_delta\ndata: ${JSON.stringify(messageDelta)}\n\n`);

            // Emit message_stop
            const messageStop: AnthropicStreamEvent = { type: 'message_stop' };
            res.write(`event: message_stop\ndata: ${JSON.stringify(messageStop)}\n\n`);

            res.end();
        } catch (error) {
            console.error('[Google Anthropic Proxy] Stream error:', error);
            // The Messages API's in-stream error form (it used to send a bare message, with no error).
            const errorEvent = {
                type: 'error',
                error: {
                    type: 'api_error',
                    message: error instanceof Error ? error.message : 'An error occurred',
                },
            };
            res.write(`event: error\ndata: ${JSON.stringify(errorEvent)}\n\n`);
            res.end();
        }
    } else {
        // Non-streaming response
        try {
            const response = await fetchFn(apiUrl, {
                method: 'POST',
                headers,
                body: JSON.stringify(geminiRequest),
                signal: options.signal,
            });

            if (!response.ok) {
                const errorText = await response.text();
                console.error(`[Google Anthropic Proxy] API error: ${response.status} ${errorText}`);
                throw new Error(`API error: ${response.status} - ${errorText}`);
            }

            const geminiResponse: GeminiResponse = await response.json();
            const anthropicResponse = convertGeminiToAnthropic(geminiResponse, body.model, messageId);

            res.json(anthropicResponse);
        } catch (error) {
            console.error('[Google Anthropic Proxy] Error:', error);
            res.status(500).json({
                type: 'error',
                error: {
                    type: 'api_error',
                    message: error instanceof Error ? error.message : 'An error occurred',
                },
            });
        }
    }
}
