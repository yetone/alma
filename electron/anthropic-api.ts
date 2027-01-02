/**
 * Anthropic Messages API to OpenAI Chat Completions API Converter
 *
 * This module provides a proxy that converts Anthropic Messages API requests
 * to OpenAI Chat Completions API requests, enabling compatibility with providers
 * that only support the OpenAI Chat Completions API.
 */

import { randomUUID } from 'node:crypto';
import { z } from 'zod';
import OpenAI from 'openai';
import type {
    ChatCompletionCreateParamsStreaming,
    ChatCompletionCreateParamsNonStreaming,
    ChatCompletionMessageParam,
    ChatCompletionTool,
    ChatCompletionContentPart,
} from 'openai/resources/chat/completions';
import type { FunctionParameters } from 'openai/resources/shared';
import type { Request, Response as ExpressResponse } from 'express';
import type { ModelCapabilities } from './model-capabilities';
import { resolveModelCapabilities, resolveModelCapabilitiesFromString } from './resolve-model-capabilities';
import { networkFetch, withStreamChunkTimeout, readWithTimeout } from './network';
import { clientAbortController, PROXY_ABORTED_MESSAGE, PROXY_CHAT_TRUNCATED_MESSAGE, type ProxyOptions } from './responses-api';
import { logProxyBody, proxyRequestSummary } from './proxy-debug';

/** A Responses API stream that ended before its terminal event (response.completed / incomplete / failed). */
export const PROXY_RESPONSES_TRUNCATED_MESSAGE = 'Upstream stream ended before response.completed';

/**
 * Resolve model capabilities for a proxied request, honoring the user's per-model
 * overrides when the caller threaded a providerId through ProxyOptions. Falls back to
 * the raw model string (auto caps) for the legacy no-providerId signature.
 */
function resolveProxyCapabilities(options: ProxyOptions, model: string): Promise<ModelCapabilities> {
    return options.providerId ? resolveModelCapabilities(options.providerId, model) : resolveModelCapabilitiesFromString(model);
}

// ============================================================================
// Anthropic Types
// ============================================================================

// Content block types
interface AnthropicTextBlock {
    type: 'text';
    text: string;
}

interface AnthropicImageSource {
    type: 'base64';
    media_type: 'image/jpeg' | 'image/png' | 'image/gif' | 'image/webp';
    data: string;
}

interface AnthropicImageBlock {
    type: 'image';
    source: AnthropicImageSource;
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

// Message types (used by zod schema inference)

// Tool types
interface AnthropicTool {
    name: string;
    description?: string;
    input_schema: Record<string, unknown>;
}

// Response types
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

// Streaming event types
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

// ============================================================================
// Zod Schemas for Validation
// ============================================================================

// Simplified content block schema without recursive lazy
const anthropicTextBlockSchema = z.object({
    type: z.literal('text'),
    text: z.string(),
});

const anthropicImageBlockSchema = z.object({
    type: z.literal('image'),
    source: z.object({
        type: z.literal('base64'),
        media_type: z.enum(['image/jpeg', 'image/png', 'image/gif', 'image/webp']),
        data: z.string(),
    }),
});

const anthropicToolUseBlockSchema = z.object({
    type: z.literal('tool_use'),
    id: z.string(),
    name: z.string(),
    input: z.record(z.string(), z.unknown()),
});

const anthropicToolResultBlockSchema = z.object({
    type: z.literal('tool_result'),
    tool_use_id: z.string(),
    content: z.union([z.string(), z.array(z.any())]).optional(),
    is_error: z.boolean().optional(),
});

const anthropicContentBlockSchema = z.union([anthropicTextBlockSchema, anthropicImageBlockSchema, anthropicToolUseBlockSchema, anthropicToolResultBlockSchema]);

const anthropicMessageSchema = z.object({
    role: z.enum(['user', 'assistant', 'system']),
    content: z.union([z.string(), z.array(anthropicContentBlockSchema)]),
});

const anthropicToolSchema = z.object({
    name: z.string(),
    description: z.string().optional(),
    input_schema: z.record(z.string(), z.unknown()),
});

export const anthropicMessagesRequestSchema = z.object({
    model: z.string(),
    messages: z.array(anthropicMessageSchema),
    max_tokens: z.number().int().min(1),
    system: z
        .union([
            z.string(),
            z.array(
                z.object({
                    type: z.literal('text'),
                    text: z.string(),
                })
            ),
        ])
        .optional(),
    metadata: z
        .object({
            user_id: z.string().optional(),
        })
        .optional(),
    stop_sequences: z.array(z.string()).optional(),
    stream: z.boolean().optional().default(false),
    temperature: z.number().min(0).max(1).optional(),
    top_p: z.number().min(0).max(1).optional(),
    top_k: z.number().int().min(0).optional(),
    tools: z.array(anthropicToolSchema).optional(),
    tool_choice: z
        .union([z.object({ type: z.literal('auto') }), z.object({ type: z.literal('any') }), z.object({ type: z.literal('tool'), name: z.string() })])
        .optional(),
});

export type AnthropicMessagesRequestInput = z.infer<typeof anthropicMessagesRequestSchema>;

// ============================================================================
// Utilities
// ============================================================================

function generateUniqueId(prefix: string): string {
    // Use crypto.randomUUID for truly unique IDs without global state
    return `${prefix}_${randomUUID()}`;
}

// Cache for model API type detection
// Key format: `${baseUrl}:${model}` -> 'chat' | 'responses' | undefined
type ModelApiType = 'chat' | 'responses';
const modelApiTypeCache = new Map<string, ModelApiType>();

function getModelCacheKey(baseUrl: string, model: string): string {
    return `${baseUrl}:${model}`;
}

export function getModelApiType(baseUrl: string, model: string): ModelApiType | undefined {
    return modelApiTypeCache.get(getModelCacheKey(baseUrl, model));
}

export function markModelAsChatCompletions(baseUrl: string, model: string): void {
    const key = getModelCacheKey(baseUrl, model);
    if (!modelApiTypeCache.has(key)) {
        modelApiTypeCache.set(key, 'chat');
        console.log(`[Anthropic API] Cached: model "${model}" supports Chat Completions API`);
    }
}

export function markModelAsResponsesApiRequired(baseUrl: string, model: string): void {
    const key = getModelCacheKey(baseUrl, model);
    modelApiTypeCache.set(key, 'responses');
    console.log(`[Anthropic API] Cached: model "${model}" requires Responses API`);
}

// ============================================================================
// Main Handler
// ============================================================================

export async function handleAnthropicApiRequest(req: Request, res: ExpressResponse, optionsOrBaseUrl: ProxyOptions | string, apiKey?: string): Promise<void> {
    // Support both new ProxyOptions and legacy (baseUrl, apiKey) signatures
    const base: ProxyOptions = typeof optionsOrBaseUrl === 'string' ? { baseUrl: optionsOrBaseUrl, apiKey: apiKey! } : optionsOrBaseUrl;
    // The upstream request is cancelled when the client goes away.
    const abort = clientAbortController(res);
    try {
        await serveAnthropicApiRequest(req, res, { ...base, signal: abort.signal });
    } finally {
        abort.abort();
    }
}

async function serveAnthropicApiRequest(req: Request, res: ExpressResponse, options: ProxyOptions): Promise<void> {
    const startTime = Date.now();
    console.log(`[Anthropic API] Request: ${proxyRequestSummary(req.body)}`);
    logProxyBody('Anthropic API', req.body);

    // Validate request body
    const parseResult = anthropicMessagesRequestSchema.safeParse(req.body);
    if (!parseResult.success) {
        console.error(`[Anthropic API] Validation failed:`, JSON.stringify(parseResult.error.issues, null, 2));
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
    console.log(`[Anthropic API] Validation took ${Date.now() - startTime}ms`);

    const body = parseResult.data;

    // Check cached API type for this model, or use Responses API if explicitly requested
    const cachedApiType = options.useResponsesAPI ? 'responses' : getModelApiType(options.baseUrl, body.model);
    if (cachedApiType) {
        console.log(`[Anthropic API] Using ${options.useResponsesAPI ? 'explicit' : 'cached'} API type "${cachedApiType}" for model "${body.model}"`);
    }

    if (body.stream) {
        res.setHeader('Content-Type', 'text/event-stream');
        res.setHeader('Connection', 'keep-alive');
        res.setHeader('Cache-Control', 'no-cache');
        res.flushHeaders();

        // If cached as Responses API, use it directly
        if (cachedApiType === 'responses') {
            try {
                for await (const event of runAnthropicStreamViaResponses(body, options)) {
                    res.write(`event: ${event.type}\n`);
                    res.write(`data: ${JSON.stringify(event)}\n\n`);
                }
            } catch (error) {
                console.error('[Anthropic API] Responses API error:', error);
                const errorEvent = {
                    type: 'error',
                    error: {
                        type: 'api_error',
                        message: error instanceof Error ? error.message : 'An error occurred',
                    },
                };
                res.write(`event: error\n`);
                res.write(`data: ${JSON.stringify(errorEvent)}\n\n`);
            }
            res.end();
            return;
        }

        // Try Chat Completions (or use directly if cached as 'chat')
        try {
            for await (const event of runAnthropicStream(body, options)) {
                res.write(`event: ${event.type}\n`);
                res.write(`data: ${JSON.stringify(event)}\n\n`);
            }
            // Success - cache as Chat Completions
            markModelAsChatCompletions(options.baseUrl, body.model);
        } catch (error) {
            // Check if this is a "not a chat model" error, if so try Responses API
            if (isNotChatModelError(error)) {
                console.log(`[Anthropic API] Chat Completions failed, falling back to Responses API`);
                markModelAsResponsesApiRequired(options.baseUrl, body.model);
                try {
                    for await (const event of runAnthropicStreamViaResponses(body, options)) {
                        res.write(`event: ${event.type}\n`);
                        res.write(`data: ${JSON.stringify(event)}\n\n`);
                    }
                } catch (responsesError) {
                    console.error('[Anthropic API] Responses API fallback error:', responsesError);
                    const errorEvent = {
                        type: 'error',
                        error: {
                            type: 'api_error',
                            message: responsesError instanceof Error ? responsesError.message : 'An error occurred',
                        },
                    };
                    res.write(`event: error\n`);
                    res.write(`data: ${JSON.stringify(errorEvent)}\n\n`);
                }
            } else {
                console.error('[Anthropic API] Stream error:', error);
                const errorEvent = {
                    type: 'error',
                    error: {
                        type: 'api_error',
                        message: error instanceof Error ? error.message : 'An error occurred',
                    },
                };
                res.write(`event: error\n`);
                res.write(`data: ${JSON.stringify(errorEvent)}\n\n`);
            }
        }
        res.end();
    } else {
        // If cached as Responses API, use it directly
        if (cachedApiType === 'responses') {
            try {
                const response = await runAnthropicNonStreamViaResponses(body, options);
                res.json(response);
            } catch (error) {
                console.error('[Anthropic API] Responses API error:', error);
                res.status(500).json({
                    type: 'error',
                    error: {
                        type: 'api_error',
                        message: error instanceof Error ? error.message : 'An error occurred',
                    },
                });
            }
            return;
        }

        // Try Chat Completions (or use directly if cached as 'chat')
        try {
            const response = await runAnthropicNonStream(body, options);
            // Success - cache as Chat Completions
            markModelAsChatCompletions(options.baseUrl, body.model);
            res.json(response);
        } catch (error) {
            // Check if this is a "not a chat model" error, if so try Responses API
            if (isNotChatModelError(error)) {
                console.log(`[Anthropic API] Chat Completions failed, falling back to Responses API`);
                markModelAsResponsesApiRequired(options.baseUrl, body.model);
                try {
                    const response = await runAnthropicNonStreamViaResponses(body, options);
                    res.json(response);
                } catch (responsesError) {
                    console.error('[Anthropic API] Responses API fallback error:', responsesError);
                    res.status(500).json({
                        type: 'error',
                        error: {
                            type: 'api_error',
                            message: responsesError instanceof Error ? responsesError.message : 'An error occurred',
                        },
                    });
                }
            } else {
                console.error('[Anthropic API] Error:', error);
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
}

// ============================================================================
// Request Conversion: Anthropic → OpenAI
// ============================================================================

/**
 * Detect if the last message is an "assistant prefill" - a technique used by Claude
 * to guide JSON output by starting the assistant response with `{` or `[`.
 * Many OpenAI-compatible providers don't support this pattern.
 */
function detectAssistantPrefill(messages: AnthropicMessagesRequestInput['messages']): { hasPrefill: boolean; prefillContent: string | null } {
    if (messages.length === 0) {
        return { hasPrefill: false, prefillContent: null };
    }

    const lastMsg = messages[messages.length - 1];
    if (lastMsg.role !== 'assistant') {
        return { hasPrefill: false, prefillContent: null };
    }

    // Get the text content of the assistant message
    let textContent = '';
    if (typeof lastMsg.content === 'string') {
        textContent = lastMsg.content;
    } else {
        textContent = lastMsg.content
            .filter((block): block is AnthropicTextBlock => block.type === 'text')
            .map(block => block.text)
            .join('');
    }

    // Check if it looks like a JSON prefill (very short content starting with { or [)
    const trimmed = textContent.trim();
    if (trimmed.length <= 10 && (trimmed.startsWith('{') || trimmed.startsWith('['))) {
        return { hasPrefill: true, prefillContent: trimmed };
    }

    return { hasPrefill: false, prefillContent: null };
}

// Coerce a tool_use block's `input` into a valid JSON-object string for the
// OpenAI `function.arguments` field. Conversation history can carry a malformed
// `input` when an earlier streaming turn was interrupted mid tool-call: the
// accumulated argument JSON lives in a local during streaming and never gets
// parsed back into the block, so the persisted block keeps either an empty `{}`
// or — worse — a truncated raw JSON string. Forwarding a non-object value
// upstream yields "tool_use.input: Input should be a valid dictionary" (error
// 2013). Guarantee a dict here. An empty object `{}` is preserved as-is because
// it is a valid input for parameter-less tools.
function coerceToolUseArguments(input: unknown): string {
    if (input && typeof input === 'object' && !Array.isArray(input)) {
        try {
            return JSON.stringify(input);
        } catch {
            return '{}';
        }
    }
    // A raw (possibly truncated) JSON string left over from an interrupted
    // stream. Recover it to an object when fully parseable; otherwise drop the
    // partial args rather than forwarding a non-dict.
    if (typeof input === 'string') {
        const trimmed = input.trim();
        if (trimmed) {
            try {
                const parsed = JSON.parse(trimmed);
                if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
                    return JSON.stringify(parsed);
                }
            } catch {
                // truncated / invalid JSON from an interrupted tool call
            }
        }
        return '{}';
    }
    // null / undefined / number / boolean / array → not a valid tool input dict
    return '{}';
}

function extractSystemMessageText(content: string | AnthropicContentBlock[]): string {
    if (typeof content === 'string') {
        return content && content.trim().length > 0 ? content : '';
    }
    const textParts: string[] = [];
    for (const block of content) {
        if (block.type === 'text' && block.text && block.text.trim().length > 0) {
            textParts.push(block.text);
        }
    }
    return textParts.join('\n');
}

function pushOpenAISystemMessage(messages: ChatCompletionMessageParam[], text: string): void {
    if (!text) return;
    const prev = messages[messages.length - 1];
    if (prev && prev.role === 'system' && typeof prev.content === 'string') {
        messages[messages.length - 1] = { role: 'system', content: `${prev.content}\n\n${text}` };
        return;
    }
    messages.push({ role: 'system', content: text });
}

function convertToOpenAIMessages(body: AnthropicMessagesRequestInput): ChatCompletionMessageParam[] {
    const messages: ChatCompletionMessageParam[] = [];

    // Detect assistant prefill (e.g., "{" to force JSON output)
    const { hasPrefill, prefillContent } = detectAssistantPrefill(body.messages);

    // Build system message
    let systemContent = '';
    if (body.system) {
        systemContent = typeof body.system === 'string' ? body.system : body.system.map(block => block.text).join('\n');
    }

    // If there's an assistant prefill, add instruction to system prompt instead
    if (hasPrefill && prefillContent) {
        const prefillInstruction = `\n\nIMPORTANT: Your response must start with "${prefillContent}" and be valid JSON.`;
        systemContent += prefillInstruction;
        console.log(`[Anthropic API] Detected assistant prefill "${prefillContent}", moved to system prompt`);
    }

    if (systemContent) {
        messages.push({ role: 'system', content: systemContent });
    }

    // Convert Anthropic messages to OpenAI format (excluding prefill if detected)
    const messagesToConvert = hasPrefill ? body.messages.slice(0, -1) : body.messages;

    // Defer mid-conversation system messages that sit right after an assistant
    // tool_calls message so we never break assistant(tool_calls) -> tool adjacency.
    let pendingToolCalls = false;
    const deferredSystem: string[] = [];
    const flushDeferredSystem = () => {
        for (const text of deferredSystem) {
            pushOpenAISystemMessage(messages, text);
        }
        deferredSystem.length = 0;
    };

    for (const msg of messagesToConvert) {
        if (msg.role === 'system') {
            const text = extractSystemMessageText(msg.content);
            if (!text) continue;
            if (pendingToolCalls) {
                deferredSystem.push(text);
            } else {
                pushOpenAISystemMessage(messages, text);
            }
        } else if (msg.role === 'user') {
            if (typeof msg.content === 'string') {
                // Only add user message if there's actual content
                if (msg.content && msg.content.trim().length > 0) {
                    if (pendingToolCalls) {
                        flushDeferredSystem();
                        pendingToolCalls = false;
                    }
                    messages.push({ role: 'user', content: msg.content });
                }
            } else {
                const contentParts: ChatCompletionContentPart[] = [];
                const toolResults: Array<{ tool_use_id: string; content: string }> = [];

                for (const block of msg.content) {
                    if (block.type === 'text') {
                        // Skip empty text blocks to avoid "text content blocks must be non-empty" error
                        if (block.text && block.text.trim().length > 0) {
                            contentParts.push({ type: 'text', text: block.text });
                        }
                    } else if (block.type === 'image') {
                        contentParts.push({
                            type: 'image_url',
                            image_url: {
                                url: `data:${block.source.media_type};base64,${block.source.data}`,
                            },
                        });
                    } else if (block.type === 'tool_result') {
                        // Collect tool results to add as separate tool messages
                        let resultContent = '';
                        if (typeof block.content === 'string') {
                            resultContent = block.content;
                        } else if (Array.isArray(block.content)) {
                            resultContent = block.content
                                .filter((b): b is AnthropicTextBlock => b.type === 'text')
                                .map(b => b.text)
                                .join('\n');
                        }
                        toolResults.push({
                            tool_use_id: block.tool_use_id,
                            content: block.is_error ? `Error: ${resultContent}` : resultContent,
                        });
                    }
                }

                if (toolResults.length > 0) {
                    // Add user content parts if any
                    if (contentParts.length > 0) {
                        messages.push({ role: 'user', content: contentParts });
                    }

                    // Add tool result messages
                    for (const result of toolResults) {
                        messages.push({
                            role: 'tool',
                            // Truncate to 64 chars (OpenAI API limit)
                            tool_call_id: result.tool_use_id.slice(0, 64),
                            content: result.content,
                        });
                    }

                    if (pendingToolCalls) {
                        pendingToolCalls = false;
                        flushDeferredSystem();
                    }
                } else if (contentParts.length > 0) {
                    if (pendingToolCalls) {
                        flushDeferredSystem();
                        pendingToolCalls = false;
                    }
                    messages.push({ role: 'user', content: contentParts });
                }
            }
        } else if (msg.role === 'assistant') {
            if (typeof msg.content === 'string') {
                // Only add assistant message if there's actual content
                if (msg.content && msg.content.trim().length > 0) {
                    if (pendingToolCalls) {
                        flushDeferredSystem();
                        pendingToolCalls = false;
                    }
                    messages.push({ role: 'assistant', content: msg.content });
                }
            } else {
                // Extract text content and tool calls
                const textParts: string[] = [];
                const toolCalls: Array<{
                    id: string;
                    type: 'function';
                    function: { name: string; arguments: string };
                }> = [];

                for (const block of msg.content) {
                    if (block.type === 'text') {
                        // Skip empty text blocks to avoid "text content blocks must be non-empty" error
                        if (block.text && block.text.trim().length > 0) {
                            textParts.push(block.text);
                        }
                    } else if (block.type === 'tool_use') {
                        toolCalls.push({
                            // Truncate to 64 chars (OpenAI API limit)
                            id: block.id.slice(0, 64),
                            type: 'function',
                            function: {
                                name: block.name,
                                arguments: coerceToolUseArguments(block.input),
                            },
                        });
                    }
                }

                if (toolCalls.length > 0) {
                    if (pendingToolCalls) {
                        flushDeferredSystem();
                    }
                    // Some OpenAI-compatible providers (e.g. OneAPI) reject assistant messages that have
                    // tool_calls with empty/null content. Use a single whitespace as a safe placeholder.
                    const safeContent = textParts.length > 0 ? textParts.join('\n') : ' ';
                    messages.push({
                        role: 'assistant',
                        content: safeContent,
                        tool_calls: toolCalls,
                    });
                    pendingToolCalls = true;
                } else if (textParts.length > 0) {
                    if (pendingToolCalls) {
                        flushDeferredSystem();
                        pendingToolCalls = false;
                    }
                    // Only add assistant message if there's actual content
                    messages.push({
                        role: 'assistant',
                        content: textParts.join('\n'),
                    });
                }
            }
        }
    }

    flushDeferredSystem();

    return messages;
}

function convertToOpenAITools(tools?: AnthropicTool[]): ChatCompletionTool[] | undefined {
    if (!tools || tools.length === 0) {
        return undefined;
    }

    return tools.map(tool => ({
        type: 'function' as const,
        function: {
            name: tool.name,
            description: tool.description,
            parameters: tool.input_schema as FunctionParameters,
        },
    }));
}

function convertToolChoice(
    toolChoice?: AnthropicMessagesRequestInput['tool_choice']
): 'auto' | 'none' | 'required' | { type: 'function'; function: { name: string } } | undefined {
    if (!toolChoice) {
        return undefined;
    }

    switch (toolChoice.type) {
        case 'auto':
            return 'auto';
        case 'any':
            return 'required';
        case 'tool':
            return {
                type: 'function',
                function: { name: toolChoice.name! },
            };
        default:
            return undefined;
    }
}

// ============================================================================
// Streaming Implementation
// ============================================================================

// Default fallback for max tokens when model capabilities are not available
const DEFAULT_MAX_TOKENS_FALLBACK = 16384;

/**
 * The Chat Completions request an Anthropic request becomes: streaming
 * (with usage) for `stream`, else the plain completion request.
 */
export async function buildAnthropicChatPayload(
    body: AnthropicMessagesRequestInput,
    options: ProxyOptions,
    stream: true
): Promise<ChatCompletionCreateParamsStreaming>;
export async function buildAnthropicChatPayload(
    body: AnthropicMessagesRequestInput,
    options: ProxyOptions,
    stream: false
): Promise<ChatCompletionCreateParamsNonStreaming>;
export async function buildAnthropicChatPayload(
    body: AnthropicMessagesRequestInput,
    options: ProxyOptions,
    stream: boolean
): Promise<ChatCompletionCreateParamsStreaming | ChatCompletionCreateParamsNonStreaming> {
    const messages = convertToOpenAIMessages(body);
    const tools = convertToOpenAITools(body.tools);

    // Get model capabilities to determine max output tokens
    const capabilities = await resolveProxyCapabilities(options, body.model);
    const modelMaxTokens = capabilities.maxOutputTokens || DEFAULT_MAX_TOKENS_FALLBACK;

    // Cap max_tokens to model's limit to prevent errors
    const maxTokens = Math.min(body.max_tokens, modelMaxTokens);
    if (body.max_tokens > modelMaxTokens) {
        console.log(`[Anthropic API] Capping max_tokens from ${body.max_tokens} to ${modelMaxTokens} (model: ${body.model})`);
    }

    if (!stream) {
        return {
            model: body.model,
            messages,
            max_completion_tokens: maxTokens,
            temperature: body.temperature,
            top_p: body.top_p,
            stop: body.stop_sequences,
            tools,
            tool_choice: convertToolChoice(body.tool_choice),
        };
    }
    return {
        model: body.model,
        messages,
        stream: true,
        stream_options: { include_usage: true },
        max_completion_tokens: maxTokens,
        temperature: body.temperature,
        top_p: body.top_p,
        stop: body.stop_sequences,
        tools,
        tool_choice: convertToolChoice(body.tool_choice),
    };
}

async function* runAnthropicStream(body: AnthropicMessagesRequestInput, options: ProxyOptions): AsyncGenerator<AnthropicStreamEvent> {
    const client = new OpenAI({
        baseURL: options.baseUrl,
        apiKey: options.apiKey,
        fetch: options.customFetch,
        ...(options.headers ? { defaultHeaders: options.headers } : {}),
    });

    const payload = await buildAnthropicChatPayload(body, options, true);

    logProxyBody('Anthropic API', payload, 'OpenAI payload', 1000);

    const messageId = generateUniqueId('msg');
    let inputTokens = 0;
    let outputTokens = 0;

    // Emit message_start
    yield {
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

    const stream = await client.chat.completions.create(payload, { signal: options.signal });

    let currentContentIndex = -1;
    let currentToolCall: { id: string; name: string; arguments: string } | null = null;
    let hasTextContent = false;
    let finishReason: string | null = null;
    let finished = false;

    for await (const chunk of withStreamChunkTimeout(stream)) {
        // Update usage
        if (chunk.usage) {
            inputTokens = chunk.usage.prompt_tokens;
            outputTokens = chunk.usage.completion_tokens;
        }

        const choice = chunk.choices?.[0];
        if (!choice) continue;

        const delta = choice.delta;
        finishReason = choice.finish_reason;
        if (finishReason) finished = true;

        // Handle text content
        if (delta.content) {
            if (!hasTextContent) {
                hasTextContent = true;
                currentContentIndex++;
                yield {
                    type: 'content_block_start',
                    index: currentContentIndex,
                    content_block: { type: 'text', text: '' },
                };
            }

            yield {
                type: 'content_block_delta',
                index: currentContentIndex,
                delta: { type: 'text_delta', text: delta.content },
            };
        }

        // Handle tool calls
        if (delta.tool_calls && delta.tool_calls.length > 0) {
            for (const toolCall of delta.tool_calls) {
                // New tool call
                if (toolCall.function?.name) {
                    // Close previous text content block if exists
                    if (hasTextContent && currentToolCall === null) {
                        yield {
                            type: 'content_block_stop',
                            index: currentContentIndex,
                        };
                    }

                    // Close previous tool call if exists
                    if (currentToolCall) {
                        yield {
                            type: 'content_block_stop',
                            index: currentContentIndex,
                        };
                    }

                    currentContentIndex++;
                    currentToolCall = {
                        id: toolCall.id || generateUniqueId('toolu'),
                        name: toolCall.function.name,
                        arguments: '',
                    };

                    yield {
                        type: 'content_block_start',
                        index: currentContentIndex,
                        content_block: {
                            type: 'tool_use',
                            id: currentToolCall.id,
                            name: currentToolCall.name,
                            input: {},
                        },
                    };
                }

                // Tool call arguments delta
                if (toolCall.function?.arguments && currentToolCall) {
                    currentToolCall.arguments += toolCall.function.arguments;
                    yield {
                        type: 'content_block_delta',
                        index: currentContentIndex,
                        delta: {
                            type: 'input_json_delta',
                            partial_json: toolCall.function.arguments,
                        },
                    };
                }
            }
        }
    }
    // The SDK's iterator ends quietly when the request was aborted, and a stream
    // the upstream closed early ends like a finished one: neither may stop cleanly.
    if (options.signal?.aborted) throw new Error(PROXY_ABORTED_MESSAGE);
    if (!finished) throw new Error(PROXY_CHAT_TRUNCATED_MESSAGE);

    // Close any open content block
    if (currentContentIndex >= 0) {
        yield {
            type: 'content_block_stop',
            index: currentContentIndex,
        };
    }

    // Map OpenAI finish reason to Anthropic stop reason
    let stopReason: AnthropicResponseMessage['stop_reason'] = null;
    switch (finishReason) {
        case 'stop':
            stopReason = 'end_turn';
            break;
        case 'length':
            stopReason = 'max_tokens';
            break;
        case 'tool_calls':
            stopReason = 'tool_use';
            break;
        case 'content_filter':
            stopReason = 'end_turn';
            break;
    }

    // Emit message_delta with final usage and stop reason
    yield {
        type: 'message_delta',
        delta: {
            type: 'message_delta',
            stop_reason: stopReason || undefined,
            stop_sequence: null,
        },
        usage: { input_tokens: inputTokens, output_tokens: outputTokens },
    };

    // Emit message_stop
    yield {
        type: 'message_stop',
    };
}

// ============================================================================
// Non-Streaming Implementation
// ============================================================================

async function runAnthropicNonStream(body: AnthropicMessagesRequestInput, options: ProxyOptions): Promise<AnthropicResponseMessage> {
    const client = new OpenAI({
        baseURL: options.baseUrl,
        apiKey: options.apiKey,
        fetch: options.customFetch,
        ...(options.headers ? { defaultHeaders: options.headers } : {}),
    });

    const payload = await buildAnthropicChatPayload(body, options, false);
    const response = await client.chat.completions.create(payload, { signal: options.signal });

    const choice = response.choices?.[0];
    if (!choice) {
        throw new Error('No choices returned from the API');
    }
    const content: AnthropicContentBlock[] = [];

    // Add text content
    if (choice.message.content) {
        content.push({
            type: 'text',
            text: choice.message.content,
        });
    }

    // Add tool calls
    if (choice.message.tool_calls) {
        for (const toolCall of choice.message.tool_calls) {
            if ('function' in toolCall) {
                content.push({
                    type: 'tool_use',
                    id: toolCall.id,
                    name: toolCall.function.name,
                    input: JSON.parse(toolCall.function.arguments || '{}'),
                });
            }
        }
    }

    // Map finish reason
    let stopReason: AnthropicResponseMessage['stop_reason'] = null;
    switch (choice.finish_reason) {
        case 'stop':
            stopReason = 'end_turn';
            break;
        case 'length':
            stopReason = 'max_tokens';
            break;
        case 'tool_calls':
            stopReason = 'tool_use';
            break;
        case 'content_filter':
            stopReason = 'end_turn';
            break;
    }

    return {
        id: generateUniqueId('msg'),
        type: 'message',
        role: 'assistant',
        content,
        model: body.model,
        stop_reason: stopReason,
        stop_sequence: null,
        usage: {
            input_tokens: response.usage?.prompt_tokens || 0,
            output_tokens: response.usage?.completion_tokens || 0,
        },
    };
}

// ============================================================================
// Responses API Fallback Implementation
// ============================================================================

/**
 * Check if an error indicates that the model only supports Responses API
 */
function isNotChatModelError(error: unknown): boolean {
    if (error instanceof Error) {
        const message = error.message.toLowerCase();
        return (
            message.includes('not a chat model') ||
            message.includes('not supported in the v1/chat/completions') ||
            message.includes('use v1/completions') ||
            message.includes('use v1/responses')
        );
    }
    return false;
}

function pushResponsesSystemMessage(input: Array<Record<string, unknown>>, text: string): void {
    if (!text) return;
    const prev = input[input.length - 1];
    if (
        prev &&
        prev.type === 'message' &&
        prev.role === 'system' &&
        Array.isArray(prev.content) &&
        prev.content.length === 1 &&
        prev.content[0] &&
        typeof prev.content[0] === 'object' &&
        (prev.content[0] as Record<string, unknown>).type === 'input_text' &&
        typeof (prev.content[0] as Record<string, unknown>).text === 'string'
    ) {
        const prevText = (prev.content[0] as { text: string }).text;
        input[input.length - 1] = {
            type: 'message',
            role: 'system',
            content: [{ type: 'input_text', text: `${prevText}\n\n${text}` }],
        };
        return;
    }
    input.push({
        type: 'message',
        role: 'system',
        content: [{ type: 'input_text', text }],
    });
}

/**
 * Convert Anthropic messages to Responses API input format
 */
function convertToResponsesInput(body: AnthropicMessagesRequestInput): Array<Record<string, unknown>> {
    const input: Array<Record<string, unknown>> = [];

    let pendingToolCalls = false;
    const deferredSystem: string[] = [];
    const flushDeferredSystem = () => {
        for (const text of deferredSystem) {
            pushResponsesSystemMessage(input, text);
        }
        deferredSystem.length = 0;
    };

    for (const msg of body.messages) {
        if (msg.role === 'system') {
            const text = extractSystemMessageText(msg.content);
            if (!text) continue;
            if (pendingToolCalls) {
                deferredSystem.push(text);
            } else {
                pushResponsesSystemMessage(input, text);
            }
        } else if (msg.role === 'user') {
            if (typeof msg.content === 'string') {
                // Only add user message if there's actual content
                if (msg.content && msg.content.trim().length > 0) {
                    if (pendingToolCalls) {
                        flushDeferredSystem();
                        pendingToolCalls = false;
                    }
                    input.push({
                        type: 'message',
                        role: 'user',
                        content: [{ type: 'input_text', text: msg.content }],
                    });
                }
            } else {
                const contentParts: Array<Record<string, unknown>> = [];
                let hasToolResult = false;
                for (const block of msg.content) {
                    if (block.type === 'text') {
                        // Skip empty text blocks to avoid "text content blocks must be non-empty" error
                        if (block.text && block.text.trim().length > 0) {
                            contentParts.push({ type: 'input_text', text: block.text });
                        }
                    } else if (block.type === 'image') {
                        contentParts.push({
                            type: 'input_image',
                            image_url: `data:${block.source.media_type};base64,${block.source.data}`,
                        });
                    } else if (block.type === 'tool_result') {
                        // Add tool result as function_call_output
                        let resultContent = '';
                        if (typeof block.content === 'string') {
                            resultContent = block.content;
                        } else if (Array.isArray(block.content)) {
                            resultContent = block.content
                                .filter((b): b is AnthropicTextBlock => b.type === 'text')
                                .map(b => b.text)
                                .join('\n');
                        }
                        hasToolResult = true;
                        // Truncate call_id to 64 chars (OpenAI Responses API limit)
                        input.push({
                            type: 'function_call_output',
                            call_id: block.tool_use_id.slice(0, 64),
                            output: block.is_error ? `Error: ${resultContent}` : resultContent,
                        });
                    }
                }
                if (hasToolResult && pendingToolCalls) {
                    pendingToolCalls = false;
                    flushDeferredSystem();
                }
                if (contentParts.length > 0) {
                    if (pendingToolCalls) {
                        flushDeferredSystem();
                        pendingToolCalls = false;
                    }
                    input.push({
                        type: 'message',
                        role: 'user',
                        content: contentParts,
                    });
                }
            }
        } else if (msg.role === 'assistant') {
            if (typeof msg.content === 'string') {
                // Only add assistant message if there's actual content
                if (msg.content && msg.content.trim().length > 0) {
                    if (pendingToolCalls) {
                        flushDeferredSystem();
                        pendingToolCalls = false;
                    }
                    input.push({
                        type: 'message',
                        role: 'assistant',
                        content: [{ type: 'output_text', text: msg.content }],
                    });
                }
            } else {
                const textParts: string[] = [];
                const toolUses: AnthropicToolUseBlock[] = [];
                for (const block of msg.content) {
                    if (block.type === 'text') {
                        // Skip empty text blocks to avoid "text content blocks must be non-empty" error
                        if (block.text && block.text.trim().length > 0) {
                            textParts.push(block.text);
                        }
                    } else if (block.type === 'tool_use') {
                        toolUses.push(block);
                    }
                }
                if (toolUses.length > 0 || textParts.length > 0) {
                    if (pendingToolCalls) {
                        flushDeferredSystem();
                        pendingToolCalls = false;
                    }
                    for (const block of toolUses) {
                        // Add tool call as function_call
                        // Truncate call_id to 64 chars (OpenAI Responses API limit)
                        input.push({
                            type: 'function_call',
                            call_id: block.id.slice(0, 64),
                            name: block.name,
                            arguments: JSON.stringify(block.input),
                        });
                    }
                    if (textParts.length > 0) {
                        input.push({
                            type: 'message',
                            role: 'assistant',
                            content: [{ type: 'output_text', text: textParts.join('\n') }],
                        });
                    }
                    if (toolUses.length > 0) {
                        pendingToolCalls = true;
                    }
                }
            }
        }
    }

    flushDeferredSystem();

    return input;
}

/**
 * Convert Anthropic tools to Responses API format
 */
function convertToResponsesTools(tools?: AnthropicTool[]): Array<Record<string, unknown>> | undefined {
    if (!tools || tools.length === 0) {
        return undefined;
    }

    return tools.map(tool => ({
        type: 'function',
        name: tool.name,
        description: tool.description,
        parameters: tool.input_schema,
    }));
}

/**
 * Stream implementation using Responses API
 */
/**
 * The Responses API request (networkFetch's url and init minus the signal)
 * an Anthropic request becomes when its model is not a chat model.
 */
export async function buildAnthropicResponsesRequest(
    body: AnthropicMessagesRequestInput,
    options: ProxyOptions,
    stream: boolean
): Promise<{ url: string; headers: Record<string, string>; payload: Record<string, unknown> }> {
    // Build system/instructions from body.system
    let instructions: string | null = null;
    if (body.system) {
        instructions = typeof body.system === 'string' ? body.system : body.system.map(block => block.text).join('\n');
    }

    // Handle assistant prefill
    const { hasPrefill, prefillContent } = detectAssistantPrefill(body.messages);
    if (hasPrefill && prefillContent) {
        const prefillInstruction = `\n\nIMPORTANT: Your response must start with "${prefillContent}" and be valid JSON.`;
        instructions = (instructions || '') + prefillInstruction;
        if (stream) console.log(`[Anthropic API/Responses] Detected assistant prefill "${prefillContent}", moved to instructions`);
    }

    const messagesToConvert = hasPrefill ? { ...body, messages: body.messages.slice(0, -1) } : body;

    // Get model capabilities to determine max output tokens
    const capabilities = await resolveProxyCapabilities(options, body.model);
    const modelMaxTokens = capabilities.maxOutputTokens || DEFAULT_MAX_TOKENS_FALLBACK;
    const maxOutputTokens = Math.min(body.max_tokens, modelMaxTokens);

    // Build Responses API payload
    const payload = {
        model: body.model,
        input: convertToResponsesInput(messagesToConvert),
        instructions,
        max_output_tokens: maxOutputTokens,
        temperature: body.temperature,
        top_p: body.top_p,
        tools: convertToResponsesTools(body.tools),
        stream,
    };
    return {
        url: `${options.baseUrl}/responses`,
        headers: {
            'Content-Type': 'application/json',
            Authorization: `Bearer ${options.apiKey}`,
            ...options.headers,
        },
        payload,
    };
}

async function* runAnthropicStreamViaResponses(body: AnthropicMessagesRequestInput, options: ProxyOptions): AsyncGenerator<AnthropicStreamEvent> {
    const messageId = generateUniqueId('msg');
    let inputTokens = 0;
    let outputTokens = 0;

    const request = await buildAnthropicResponsesRequest(body, options, true);
    logProxyBody('Anthropic API/Responses', request.payload, 'Payload', 1000);

    // Make request to Responses API
    const fetchFn = options.customFetch ?? networkFetch;
    const response = await fetchFn(request.url, {
        method: 'POST',
        headers: request.headers,
        body: JSON.stringify(request.payload),
        signal: options.signal,
    });

    if (!response.ok) {
        const errorText = await response.text();
        throw new Error(`Responses API error: ${response.status} ${errorText}`);
    }

    // Emit message_start
    yield {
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

    // Parse SSE stream
    const reader = response.body?.getReader();
    if (!reader) {
        throw new Error('No response body');
    }

    const decoder = new TextDecoder();
    let buffer = '';
    let currentContentIndex = -1;
    let hasStartedText = false;
    let currentToolCall: { id: string; name: string; arguments: string } | null = null;
    let stopReason: AnthropicResponseMessage['stop_reason'] = null;
    let terminal = false;
    // networkFetch lets go of the caller's signal once headers arrive: the body
    // is cancelled by hand when the client goes away.
    const cancelBody = () => void reader.cancel().catch(() => undefined);
    options.signal?.addEventListener('abort', cancelBody);

    try {
        while (true) {
            if (options.signal?.aborted) throw new Error(PROXY_ABORTED_MESSAGE);
            const { done, value } = await readWithTimeout(reader);
            if (done) break;

            buffer += decoder.decode(value, { stream: true });
            const lines = buffer.split('\n');
            buffer = lines.pop() || '';

            for (const line of lines) {
                if (!line.startsWith('data: ')) continue;
                const data = line.slice(6).trim();
                if (data === '[DONE]') continue;

                let event: any;
                try {
                    event = JSON.parse(data);
                } catch {
                    // Ignore JSON parse errors
                    continue;
                }
                // (A non-object event was dropped by the old catch-all too.)
                if (!event || typeof event !== 'object') continue;
                // An upstream failure surfaces as the stream's error, never as a clean stop.
                if (event.type === 'response.failed') {
                    throw new Error(event.response?.error?.message || 'Response failed');
                }
                if (event.type === 'error') {
                    throw new Error(event.message || event.error?.message || 'Response stream error');
                }
                if (event.type === 'response.completed' || event.type === 'response.incomplete') terminal = true;

                // Handle different event types
                if (event.type === 'response.output_text.delta' && event.delta) {
                    if (!hasStartedText) {
                        hasStartedText = true;
                        currentContentIndex++;
                        yield {
                            type: 'content_block_start',
                            index: currentContentIndex,
                            content_block: { type: 'text', text: '' },
                        };
                    }
                    yield {
                        type: 'content_block_delta',
                        index: currentContentIndex,
                        delta: { type: 'text_delta', text: event.delta },
                    };
                } else if (event.type === 'response.function_call_arguments.delta' && event.delta) {
                    if (currentToolCall) {
                        currentToolCall.arguments += event.delta;
                        yield {
                            type: 'content_block_delta',
                            index: currentContentIndex,
                            delta: { type: 'input_json_delta', partial_json: event.delta },
                        };
                    }
                } else if (event.type === 'response.output_item.added' && event.item?.type === 'function_call') {
                    // Close previous content block if needed
                    if (hasStartedText) {
                        yield { type: 'content_block_stop', index: currentContentIndex };
                        hasStartedText = false;
                    }
                    currentContentIndex++;
                    currentToolCall = {
                        id: event.item.call_id || generateUniqueId('toolu'),
                        name: event.item.name,
                        arguments: '',
                    };
                    yield {
                        type: 'content_block_start',
                        index: currentContentIndex,
                        content_block: {
                            type: 'tool_use',
                            id: currentToolCall.id,
                            name: currentToolCall.name,
                            input: {},
                        },
                    };
                } else if (event.type === 'response.output_item.done' && currentToolCall) {
                    yield { type: 'content_block_stop', index: currentContentIndex };
                    currentToolCall = null;
                } else if (event.type === 'response.completed' && event.response) {
                    inputTokens = event.response.usage?.input_tokens || 0;
                    outputTokens = event.response.usage?.output_tokens || 0;
                    stopReason = event.response.status === 'completed' ? 'end_turn' : null;
                }
            }
        }
    } finally {
        options.signal?.removeEventListener('abort', cancelBody);
        reader.releaseLock();
    }
    if (options.signal?.aborted) throw new Error(PROXY_ABORTED_MESSAGE);
    if (!terminal) throw new Error(PROXY_RESPONSES_TRUNCATED_MESSAGE);

    // Close any open content block
    if (hasStartedText || currentToolCall) {
        yield { type: 'content_block_stop', index: currentContentIndex };
    }

    // Emit message_delta with final usage
    yield {
        type: 'message_delta',
        delta: {
            type: 'message_delta',
            stop_reason: stopReason || 'end_turn',
            stop_sequence: null,
        },
        usage: { input_tokens: inputTokens, output_tokens: outputTokens },
    };

    yield { type: 'message_stop' };
}

/**
 * response.text(), cancelled when `signal` aborts: networkFetch lets go of the
 * caller's signal once headers arrive.
 */
async function readBodyText(response: Response, signal: AbortSignal | undefined): Promise<string> {
    const reader = response.body?.getReader();
    if (!reader) return '';
    const cancelBody = () => void reader.cancel().catch(() => undefined);
    signal?.addEventListener('abort', cancelBody);
    const decoder = new TextDecoder();
    let text = '';
    try {
        for (;;) {
            if (signal?.aborted) throw new Error(PROXY_ABORTED_MESSAGE);
            const { done, value } = await reader.read();
            if (done) break;
            text += decoder.decode(value, { stream: true });
        }
        if (signal?.aborted) throw new Error(PROXY_ABORTED_MESSAGE);
        return text + decoder.decode();
    } finally {
        signal?.removeEventListener('abort', cancelBody);
        reader.releaseLock();
    }
}

/**
 * Non-streaming implementation using Responses API
 */
async function runAnthropicNonStreamViaResponses(body: AnthropicMessagesRequestInput, options: ProxyOptions): Promise<AnthropicResponseMessage> {
    const request = await buildAnthropicResponsesRequest(body, options, false);

    const fetchFn = options.customFetch ?? networkFetch;
    const response = await fetchFn(request.url, {
        method: 'POST',
        headers: request.headers,
        body: JSON.stringify(request.payload),
        signal: options.signal,
    });

    if (!response.ok) {
        const errorText = await response.text();
        throw new Error(`Responses API error: ${response.status} ${errorText}`);
    }

    const result = JSON.parse(await readBodyText(response, options.signal));
    const content: AnthropicContentBlock[] = [];

    // Convert output to Anthropic format
    for (const item of result.output || []) {
        if (item.type === 'message' && item.content) {
            for (const part of item.content) {
                if (part.type === 'output_text') {
                    content.push({ type: 'text', text: part.text });
                }
            }
        } else if (item.type === 'function_call') {
            content.push({
                type: 'tool_use',
                id: item.call_id || generateUniqueId('toolu'),
                name: item.name,
                input: JSON.parse(item.arguments || '{}'),
            });
        }
    }

    return {
        id: generateUniqueId('msg'),
        type: 'message',
        role: 'assistant',
        content,
        model: body.model,
        stop_reason: result.status === 'completed' ? 'end_turn' : null,
        stop_sequence: null,
        usage: {
            input_tokens: result.usage?.input_tokens || 0,
            output_tokens: result.usage?.output_tokens || 0,
        },
    };
}
