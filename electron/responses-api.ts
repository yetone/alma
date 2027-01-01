/**
 * OpenAI Responses API to Chat Completions API Converter
 * Adapted from huggingface/responses.js
 *
 * This module provides a proxy that converts OpenAI Responses API requests
 * to Chat Completions API requests, enabling compatibility with providers
 * that only support the Chat Completions API (like Moonshot).
 */

import { randomUUID } from 'node:crypto';
import { z } from 'zod';
import OpenAI from 'openai';
import type { ChatCompletionCreateParamsStreaming, ChatCompletionMessageParam, ChatCompletionTool } from 'openai/resources/chat/completions';
import type { FunctionParameters } from 'openai/resources/shared';
import type { Request, Response as ExpressResponse } from 'express';
import { StreamChunkTimeoutError, withStreamChunkTimeout } from './network';

// ============================================================================
// Types
// ============================================================================

export interface ProxyOptions {
    baseUrl: string;
    apiKey: string;
    customFetch?: typeof fetch;
    headers?: Record<string, string>;
    /** The per-chunk stall timeout (tests shorten it); withStreamChunkTimeout's default otherwise. */
    chunkTimeoutMs?: number;
    /** When true, skip Chat Completions and use Responses API directly */
    useResponsesAPI?: boolean;
    /**
     * Alma provider id for the request. Threaded through so capability lookups can
     * honor the user's per-model `capabilityOverrides` (e.g. Max Output Tokens) via
     * resolveModelCapabilities. Undefined for the legacy (baseUrl, apiKey) signature.
     */
    providerId?: string;
    /**
     * Aborted when the client that asked goes away (see clientAbortSignal), so the
     * upstream request is cancelled with it instead of running to its end.
     */
    signal?: AbortSignal;
}

/** The error a proxy stream throws when its client went away mid-request. */
export const PROXY_ABORTED_MESSAGE = 'Request was aborted.';

/**
 * How long the upstream gets to answer with headers (the SDK's per-attempt
 * timeout, retried by the SDK). Its default is 10 minutes × 3 attempts, and the
 * client (codex) has already been sent response.created, so an upstream that
 * never answered kept the turn "thinking" with nothing coming (Discord:
 * tangcuyu, codex + magpie). Every request runs as a stream, so headers come
 * before the first token.
 */
export const RESPONSES_UPSTREAM_TIMEOUT_MS = 90_000;

/**
 * Attempts after the first for an upstream that stalled before the proxy sent
 * the client anything past response.in_progress: nothing reached the client,
 * so a fresh request is what Regenerate would have done.
 */
export const RESPONSES_STALL_RETRIES = 2;
/** A chat/completions stream that ended (cleanly) before any choice carried a finish_reason. */
export const PROXY_CHAT_TRUNCATED_MESSAGE = 'Upstream stream ended before a finish reason';

/**
 * An AbortController aborted when `res` closes before it finished — the client
 * disconnected. The caller aborts it once more when it is done, which releases
 * an upstream still being read (a chunk timeout, an error thrown mid-stream).
 */
export function clientAbortController(res: ExpressResponse): AbortController {
    const controller = new AbortController();
    res.on('close', () => {
        if (!res.writableFinished) controller.abort();
    });
    return controller;
}

interface ResponseUsage {
    input_tokens: number;
    input_tokens_details: { cached_tokens: number };
    output_tokens: number;
    output_tokens_details: { reasoning_tokens: number };
    total_tokens: number;
}

interface ResponseError {
    code: string;
    message: string;
}

export interface ResponseObject {
    created_at: number;
    error: ResponseError | null;
    id: string;
    instructions: string | null;
    max_output_tokens: number | null;
    metadata: Record<string, string> | null;
    model: string;
    object: 'response';
    output: ResponseOutputItem[];
    status: 'in_progress' | 'completed' | 'failed' | 'incomplete';
    text?: { format: { type: string } };
    tool_choice: string | { type: string; name: string };
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    tools: any[];
    temperature: number;
    top_p: number;
    usage: ResponseUsage;
}

interface ResponseOutputMessage {
    id: string;
    type: 'message';
    role: 'assistant';
    status: 'in_progress' | 'completed' | 'incomplete';
    content: ResponseContentPart[];
}

interface ResponseContentPartText {
    type: 'output_text';
    text: string;
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    annotations: any[];
}

interface ResponseReasoningItem {
    id: string;
    type: 'reasoning';
    status: 'in_progress' | 'completed';
    content: ReasoningTextContent[];
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    summary: any[];
}

interface ReasoningTextContent {
    type: 'reasoning_text';
    text: string;
}

interface ResponseFunctionToolCall {
    type: 'function_call';
    id: string;
    call_id: string;
    name: string;
    arguments: string;
    status?: 'in_progress' | 'completed' | 'incomplete';
}

interface ResponseCustomToolCall {
    type: 'custom_tool_call';
    id: string;
    call_id: string;
    name: string;
    input: string;
    status?: 'in_progress' | 'completed' | 'incomplete';
}

type ResponseContentPart = ResponseContentPartText | { type: 'refusal'; refusal: string };
type ResponseOutputItem = ResponseOutputMessage | ResponseReasoningItem | ResponseFunctionToolCall | ResponseCustomToolCall;

interface ResponseStreamEvent {
    type: string;
    sequence_number: number;
    response?: ResponseObject;
    output_index?: number;
    content_index?: number;
    item_id?: string;
    item?: ResponseOutputItem;
    part?: ResponseContentPart | ReasoningTextContent;
    delta?: string;
    text?: string;
    arguments?: string;
    input?: string;
}

// ============================================================================
// Schemas
// ============================================================================

const inputContentSchema = z.array(
    z.union([
        z.object({
            type: z.literal('input_text'),
            text: z.string(),
        }),
        z.object({
            type: z.literal('input_image'),
            image_url: z.string(),
        }),
    ])
);

export const createResponseParamsSchema = z.object({
    include: z.array(z.string()).optional(),
    input: z.union([
        z.string(),
        z.array(
            z.union([
                z.object({
                    content: z.union([z.string(), inputContentSchema]),
                    role: z.enum(['user', 'assistant', 'system', 'developer']),
                    type: z.enum(['message']).default('message'),
                }),
                z.object({
                    role: z.enum(['user', 'system', 'developer']),
                    status: z.enum(['in_progress', 'completed', 'incomplete']).nullable().default(null),
                    content: inputContentSchema,
                    type: z.enum(['message']).default('message'),
                }),
                z.object({
                    id: z.string().optional(),
                    role: z.enum(['assistant']),
                    status: z.enum(['in_progress', 'completed', 'incomplete']).optional(),
                    type: z.enum(['message']).default('message'),
                    content: z.array(
                        z.union([
                            z.object({
                                type: z.literal('output_text'),
                                text: z.string(),
                                annotations: z.array(z.record(z.string(), z.any())).nullable().optional(),
                                logprobs: z.array(z.record(z.string(), z.any())).nullable().optional(),
                            }),
                            z.object({
                                type: z.literal('refusal'),
                                refusal: z.string(),
                            }),
                        ])
                    ),
                }),
                z.object({
                    type: z.literal('function_call'),
                    id: z.string().optional(),
                    call_id: z.string(),
                    name: z.string(),
                    arguments: z.string(),
                    status: z.enum(['in_progress', 'completed', 'incomplete']).optional(),
                }),
                z.object({
                    call_id: z.string(),
                    output: z.string(),
                    type: z.literal('function_call_output'),
                    id: z.string().optional(),
                    status: z.enum(['in_progress', 'completed', 'incomplete']).optional(),
                }),
                z.object({
                    type: z.literal('custom_tool_call'),
                    id: z.string().optional(),
                    call_id: z.string(),
                    name: z.string(),
                    input: z.string(),
                    status: z.enum(['in_progress', 'completed', 'incomplete']).optional(),
                }),
                z.object({
                    call_id: z.string(),
                    output: z.string(),
                    type: z.literal('custom_tool_call_output'),
                    id: z.string().optional(),
                    status: z.enum(['in_progress', 'completed', 'incomplete']).optional(),
                }),
                // Catch-all for other input types (item_reference, reasoning, etc.)
                z
                    .object({
                        type: z.string(),
                    })
                    .passthrough(),
            ])
        ),
    ]),
    instructions: z.string().nullable().default(null),
    max_output_tokens: z.number().int().min(0).nullable().default(null),
    metadata: z
        .record(z.string().max(64), z.string().max(512))
        .refine(val => Object.keys(val).length <= 16, {
            message: 'Must have at most 16 items',
        })
        .nullable()
        .default(null),
    model: z.string(),
    reasoning: z
        .object({
            effort: z.enum(['low', 'medium', 'high']).default('medium'),
            summary: z.enum(['auto', 'concise', 'detailed']).nullable().default(null),
        })
        .nullable()
        .optional(),
    stream: z.boolean().default(false),
    temperature: z.number().min(0).max(2).default(1),
    text: z
        .object({
            format: z.union([
                z.object({
                    type: z.literal('text'),
                }),
                z.object({
                    type: z.literal('json_object'),
                }),
                z.object({
                    type: z.literal('json_schema'),
                    name: z
                        .string()
                        .max(64, 'Must be at most 64 characters')
                        .regex(/^[a-zA-Z0-9_-]+$/, 'Only letters, numbers, underscores, and dashes are allowed'),
                    description: z.string().optional(),
                    schema: z.record(z.string(), z.any()),
                    strict: z.boolean().default(false),
                }),
            ]),
        })
        .optional(),
    tool_choice: z
        .union([
            z.enum(['auto', 'none', 'required']),
            z.object({
                type: z.literal('function'),
                name: z.string(),
            }),
        ])
        .optional(),
    tools: z
        .array(
            z.union([
                // Function tool
                z.object({
                    name: z.string(),
                    parameters: z.record(z.string(), z.any()).optional(),
                    strict: z.boolean().optional(),
                    type: z.literal('function'),
                    description: z.string().optional(),
                }),
                // Other tool types (web_search, code_interpreter, etc.) - pass through
                z
                    .object({
                        type: z.string(),
                    })
                    .passthrough(),
            ])
        )
        .optional(),
    top_p: z.number().min(0).max(1).default(1),
    store: z.boolean().optional(),
    previous_response_id: z.string().nullable().optional(),
});

export type CreateResponseParams = z.infer<typeof createResponseParamsSchema>;

// ============================================================================
// Utilities
// ============================================================================

function generateUniqueId(prefix: string): string {
    // Use crypto.randomUUID for truly unique IDs without global state
    return `${prefix}_${randomUUID()}`;
}

const SEQUENCE_NUMBER_PLACEHOLDER = -1;

/**
 * Recursively normalize a JSON Schema object to ensure OpenAI compatibility.
 * - Ensures `required` is `[]` (not undefined/null) for object schemas
 * - Ensures `properties` is `{}` (not undefined/null) for object schemas
 * This fixes strict validation errors with models like GPT-5.4.
 */
function normalizeJsonSchema(schema: Record<string, unknown>): Record<string, unknown> {
    if (!schema || typeof schema !== 'object') return schema;

    const result = { ...schema };

    if (result.type === 'object') {
        if (result.properties == null) {
            result.properties = {};
        }
        if (result.required == null) {
            result.required = [];
        }
        // Recursively normalize nested properties
        if (typeof result.properties === 'object' && result.properties !== null) {
            const props = result.properties as Record<string, Record<string, unknown>>;
            const normalized: Record<string, Record<string, unknown>> = {};
            for (const [key, value] of Object.entries(props)) {
                normalized[key] = normalizeJsonSchema(value);
            }
            result.properties = normalized;
        }
    }

    // Handle array items
    if (result.items && typeof result.items === 'object') {
        result.items = normalizeJsonSchema(result.items as Record<string, unknown>);
    }

    // Handle combinators
    for (const combinator of ['anyOf', 'oneOf', 'allOf']) {
        if (Array.isArray(result[combinator])) {
            result[combinator] = (result[combinator] as Record<string, unknown>[]).map(s => normalizeJsonSchema(s));
        }
    }

    return result;
}
// ============================================================================
// Main Handler
// ============================================================================

export async function handleResponsesApiRequest(req: Request, res: ExpressResponse, optionsOrBaseUrl: ProxyOptions | string, apiKey?: string): Promise<void> {
    // Support both new ProxyOptions and legacy (baseUrl, apiKey) signatures
    const options: ProxyOptions = typeof optionsOrBaseUrl === 'string' ? { baseUrl: optionsOrBaseUrl, apiKey: apiKey! } : optionsOrBaseUrl;

    const startTime = Date.now();
    console.log(`[Responses API] Request started at ${startTime}`);
    console.log(`[Responses API] Raw request body:`, JSON.stringify(req.body).slice(0, 2000));
    // Log each input item's type and role for debugging
    if (Array.isArray(req.body?.input)) {
        console.log(`[Responses API] Input items (${req.body.input.length}):`);
        req.body.input.forEach((item: { type?: string; role?: string }, i: number) => {
            console.log(`  [${i}] type=${item.type}, role=${item.role}`);
        });
    }

    // Validate request body
    const parseResult = createResponseParamsSchema.safeParse(req.body);
    if (!parseResult.success) {
        console.error(`[Responses API] Validation failed:`, JSON.stringify(parseResult.error.issues, null, 2));
        // Log more details for union errors
        for (const issue of parseResult.error.issues) {
            if (issue.code === 'invalid_union' && 'unionErrors' in issue) {
                console.error(`[Responses API] Union error details at path [${issue.path.join('.')}]:`, JSON.stringify(issue.unionErrors, null, 2));
            }
        }
        res.status(400).json({
            error: {
                message: 'Invalid request body',
                details: parseResult.error.issues,
            },
        });
        return;
    }
    console.log(`[Responses API] Validation took ${Date.now() - startTime}ms`);

    const body = parseResult.data;
    if (body.previous_response_id) {
        console.warn(
            `[Responses API] previous_response_id="${body.previous_response_id}" was provided but is not supported by the proxy. Full conversation history must be sent in the input array.`
        );
    }
    console.log(`[Responses API] Request body:`, JSON.stringify(body).slice(0, 500));

    const abort = clientAbortController(res);
    try {
        await writeResponsesApiEvents(body, res, { ...options, signal: abort.signal }, startTime);
    } finally {
        abort.abort();
    }
}

async function writeResponsesApiEvents(body: CreateResponseParams, res: ExpressResponse, options: ProxyOptions, startTime: number): Promise<void> {
    // Run all requests as stream internally
    const events = runCreateResponseStream(body, options);

    // Return in the correct format depending on the user 'stream' flag
    if (body.stream) {
        res.setHeader('Content-Type', 'text/event-stream');
        res.setHeader('Connection', 'keep-alive');
        res.setHeader('Cache-Control', 'no-cache');
        res.flushHeaders(); // 立即发送响应头
        console.log(`[Responses API] Headers sent at ${Date.now() - startTime}ms`);
        for await (const event of events) {
            console.debug(`[Responses API] Event #${event.sequence_number}: ${event.type}`);
            res.write(`data: ${JSON.stringify(event)}\n\n`);
        }
        res.end();
    } else {
        console.debug('[Responses API] Non-stream request');
        for await (const event of events) {
            if (event.type === 'response.completed' || event.type === 'response.failed') {
                console.debug(`[Responses API] ${event.type}`);
                res.json(event.response);
            }
        }
    }
}

/**
 * Passthrough handler for providers that natively support the Responses API.
 * Instead of converting to Chat Completions, forwards the request as-is
 * and streams/returns the provider's native Responses API response.
 */
export async function handleResponsesApiPassthrough(req: Request, res: ExpressResponse, options: ProxyOptions): Promise<void> {
    const fetchFn = options.customFetch || fetch;
    const url = `${options.baseUrl}/responses`;
    const isStream = req.body?.stream;

    console.log(`[Responses API Passthrough] Forwarding to ${url}, stream: ${isStream}`);

    const response = await fetchFn(url, {
        method: 'POST',
        headers: {
            'Content-Type': 'application/json',
            Authorization: `Bearer ${options.apiKey}`,
            ...(options.headers || {}),
        },
        body: JSON.stringify(req.body),
    });

    if (!response.ok) {
        const errorText = await response.text();
        console.error(`[Responses API Passthrough] Error ${response.status}: ${errorText.slice(0, 500)}`);
        res.status(response.status).json({
            error: {
                message: `${response.status} ${errorText.slice(0, 1000)}`,
                type: 'upstream_error',
                code: 'passthrough_error',
            },
        });
        return;
    }

    if (isStream) {
        res.setHeader('Content-Type', 'text/event-stream');
        res.setHeader('Connection', 'keep-alive');
        res.setHeader('Cache-Control', 'no-cache');
        res.flushHeaders();

        const reader = response.body?.getReader();
        if (!reader) {
            res.end();
            return;
        }

        const decoder = new TextDecoder();
        try {
            for (;;) {
                const { done, value } = await reader.read();
                if (done) break;
                res.write(decoder.decode(value, { stream: true }));
            }
        } catch (error) {
            console.error('[Responses API Passthrough] Stream error:', error);
        }
        res.end();
    } else {
        const data = await response.json();
        res.json(data);
    }
}

// ============================================================================
// Stream Logic
// ============================================================================

/** The response object a request starts with (in_progress, no output yet). */
export function buildResponseObject(body: CreateResponseParams): ResponseObject {
    return {
        created_at: Math.floor(Date.now() / 1000),
        error: null,
        id: generateUniqueId('resp'),
        instructions: body.instructions,
        max_output_tokens: body.max_output_tokens,
        metadata: body.metadata,
        model: body.model,
        object: 'response',
        output: [],
        status: 'in_progress',
        text: body.text,
        tool_choice: body.tool_choice ?? 'auto',
        tools: body.tools ?? [],
        temperature: body.temperature,
        top_p: body.top_p,
        usage: {
            input_tokens: 0,
            input_tokens_details: { cached_tokens: 0 },
            output_tokens: 0,
            output_tokens_details: { reasoning_tokens: 0 },
            total_tokens: 0,
        },
    };
}

async function* runCreateResponseStream(body: CreateResponseParams, options: ProxyOptions): AsyncGenerator<ResponseStreamEvent> {
    let sequenceNumber = 0;

    // Prepare response object
    const responseObject = buildResponseObject(body);

    // Response created event
    yield {
        type: 'response.created',
        response: responseObject,
        sequence_number: sequenceNumber++,
    };

    // Response in progress event
    yield {
        type: 'response.in_progress',
        response: responseObject,
        sequence_number: sequenceNumber++,
    };

    try {
        for await (const event of innerRunStream(body, responseObject, options)) {
            yield { ...event, sequence_number: sequenceNumber++ };
        }
    } catch (error) {
        console.error('[Responses API] Error in stream:', error);
        const message =
            typeof error === 'object' && error && 'message' in error && typeof (error as { message: unknown }).message === 'string'
                ? (error as { message: string }).message
                : 'An error occurred in stream';

        responseObject.status = 'failed';
        responseObject.error = {
            code: 'server_error',
            message,
        };
        yield {
            type: 'response.failed',
            response: responseObject,
            sequence_number: sequenceNumber++,
        };
        return;
    }

    // Response completed event
    responseObject.status = 'completed';
    yield {
        type: 'response.completed',
        response: responseObject,
        sequence_number: sequenceNumber++,
    };
}

async function* innerRunStream(body: CreateResponseParams, responseObject: ResponseObject, options: ProxyOptions): AsyncGenerator<ResponseStreamEvent> {
    const payload = buildChatCompletionPayload(body);

    // Call the LLM; a stall before any output is retried with a fresh request.
    for (let attempt = 0; ; attempt++) {
        let emitted = false;
        try {
            for await (const event of handleOneTurnStream(payload, responseObject, options)) {
                emitted = true;
                yield event;
            }
            return;
        } catch (error) {
            if (emitted || attempt >= RESPONSES_STALL_RETRIES || options.signal?.aborted || !(error instanceof StreamChunkTimeoutError)) throw error;
            console.warn(`[Responses API] Upstream stalled before any output — retrying (${attempt + 1}/${RESPONSES_STALL_RETRIES})`);
        }
    }
}

/** Tells the chat model how a freeform (custom) tool's raw input fits its single `input` string argument. */
const CUSTOM_TOOL_NOTE = '\n\nCall this tool with its input as the single string in the `input` field.';

/** The chat function schema a Responses `custom` (freeform) tool becomes: one string argument, `input`. */
function customToolParameters(): FunctionParameters {
    return {
        type: 'object',
        properties: { input: { type: 'string', description: 'The tool input, as one raw string.' } },
        required: ['input'],
    } as FunctionParameters;
}

/** A custom tool's chat arguments ({"input": "..."}) as the raw freeform input; anything else is used as-is. */
function customToolInput(raw: string): string {
    if (raw === '') return '';
    try {
        const parsed = JSON.parse(raw) as { input?: unknown };
        if (parsed && typeof parsed === 'object' && typeof parsed.input === 'string') return parsed.input;
    } catch {
        // not JSON: the arguments are the input itself
    }
    return raw;
}

/** Whether the request declared a freeform ("custom") tool by this name. */
function isCustomTool(responseObject: ResponseObject, name: string): boolean {
    return Array.isArray(responseObject.tools) && responseObject.tools.some(t => t && t.type === 'custom' && t.name === name);
}

/** The Chat Completions request a Responses API request becomes. */
export function buildChatCompletionPayload(body: CreateResponseParams): ChatCompletionCreateParamsStreaming {
    // Prepare tools for the LLM (function tools, and freeform `custom` tools as one string argument)
    let tools: ChatCompletionTool[] | undefined = [];
    if (body.tools) {
        for (const tool of body.tools) {
            if (tool.type === 'function' && 'name' in tool) {
                const funcTool = tool as {
                    type: 'function';
                    name: string;
                    parameters?: Record<string, unknown>;
                    description?: string;
                    strict?: boolean;
                };
                tools.push({
                    type: 'function',
                    function: {
                        name: funcTool.name,
                        parameters: normalizeJsonSchema(funcTool.parameters || {}) as FunctionParameters,
                        description: funcTool.description,
                        strict: funcTool.strict,
                    },
                });
            } else if (tool.type === 'custom' && typeof (tool as { name?: unknown }).name === 'string') {
                // A freeform tool (Codex's code-mode `exec`, apply_patch) carries no
                // JSON schema; a chat model can only take it as a function with one
                // string argument (its call comes back as custom_tool_call).
                const customTool = tool as { name: string; description?: string };
                tools.push({
                    type: 'function',
                    function: {
                        name: customTool.name,
                        parameters: customToolParameters(),
                        description: typeof customTool.description === 'string' ? customTool.description + CUSTOM_TOOL_NOTE : CUSTOM_TOOL_NOTE,
                    },
                });
            }
            // Other non-function tools (web_search, namespace, ...) are ignored
            // as they are not supported by standard Chat Completions API
        }
    }
    if (tools.length === 0) {
        tools = undefined;
    }

    // Convert input to Chat Completion format
    const messages: ChatCompletionMessageParam[] = body.instructions ? [{ role: 'system', content: body.instructions }] : [];

    if (Array.isArray(body.input)) {
        messages.push(
            ...body.input
                .map((item): ChatCompletionMessageParam | undefined => {
                    switch (item.type) {
                        case 'function_call': {
                            const funcItem = item as { call_id: string; name: string; arguments: string };
                            return {
                                role: 'assistant',
                                content: null,
                                tool_calls: [
                                    {
                                        // Truncate to 64 chars (OpenAI API limit)
                                        id: funcItem.call_id.slice(0, 64),
                                        type: 'function',
                                        function: {
                                            name: funcItem.name,
                                            arguments: funcItem.arguments,
                                        },
                                    },
                                ],
                            };
                        }
                        case 'function_call_output': {
                            const outputItem = item as { call_id: string; output: string };
                            // Truncate output to stay under OpenAI Responses API limit (10,485,760 chars)
                            const MAX_OUTPUT_SIZE = 10_000_000;
                            let output = outputItem.output;
                            if (typeof output === 'string' && output.length > MAX_OUTPUT_SIZE) {
                                output = output.slice(0, MAX_OUTPUT_SIZE) + '\n\n... [output truncated due to size limit]';
                            }
                            return {
                                role: 'tool',
                                content: output,
                                // Truncate to 64 chars (OpenAI API limit)
                                tool_call_id: outputItem.call_id.slice(0, 64),
                            };
                        }
                        case 'custom_tool_call': {
                            // The freeform call in history: the chat model made it as a
                            // function call with {"input": ...}, which is how it is replayed.
                            const customItem = item as { call_id: string; name: string; input: string };
                            return {
                                role: 'assistant',
                                content: null,
                                tool_calls: [
                                    {
                                        id: customItem.call_id.slice(0, 64),
                                        type: 'function',
                                        function: {
                                            name: customItem.name,
                                            arguments: JSON.stringify({ input: customItem.input }),
                                        },
                                    },
                                ],
                            };
                        }
                        case 'custom_tool_call_output': {
                            const customOutput = item as { call_id: string; output: string };
                            const MAX_OUTPUT_SIZE = 10_000_000;
                            let output = customOutput.output;
                            if (typeof output === 'string' && output.length > MAX_OUTPUT_SIZE) {
                                output = output.slice(0, MAX_OUTPUT_SIZE) + '\n\n... [output truncated due to size limit]';
                            }
                            return {
                                role: 'tool',
                                content: output,
                                tool_call_id: customOutput.call_id.slice(0, 64),
                            };
                        }
                        case 'message':
                        case undefined: {
                            const msgItem = item as { role: string; content: string | Array<{ type: string; text?: string; image_url?: string }> };
                            const role = msgItem.role === 'developer' ? 'system' : msgItem.role;
                            if (role === 'assistant' || role === 'user' || role === 'system') {
                                const content =
                                    typeof msgItem.content === 'string'
                                        ? msgItem.content
                                        : msgItem.content
                                              .map((c: { type: string; text?: string; image_url?: string }) => {
                                                  if ('text' in c && c.type === 'input_text') {
                                                      return { type: 'text' as const, text: c.text };
                                                  }
                                                  if ('text' in c && c.type === 'output_text') {
                                                      return c.text ? { type: 'text' as const, text: c.text } : undefined;
                                                  }
                                                  if (c.type === 'input_image') {
                                                      return {
                                                          type: 'image_url' as const,
                                                          image_url: { url: c.image_url },
                                                      };
                                                  }
                                                  if (c.type === 'refusal') {
                                                      return undefined;
                                                  }
                                                  return undefined;
                                              })
                                              .filter(
                                                  (x): x is { type: 'text'; text: string } | { type: 'image_url'; image_url: { url: string } } =>
                                                      x !== undefined
                                              );

                                const flatContent = Array.isArray(content) && content.length === 1 && content[0]?.type === 'text' ? content[0].text : content;

                                return {
                                    role,
                                    content: flatContent,
                                } as ChatCompletionMessageParam;
                            }
                            return undefined;
                        }
                        default:
                            return undefined;
                    }
                })
                .filter((m): m is ChatCompletionMessageParam => m !== undefined)
        );
    } else {
        messages.push({ role: 'user', content: body.input });
    }

    // Merge consecutive messages with the same role (some providers like MiniMax reject them)
    for (let i = messages.length - 1; i > 0; i--) {
        if (messages[i].role === messages[i - 1].role && messages[i].role === 'system') {
            const prevContent = typeof messages[i - 1].content === 'string' ? messages[i - 1].content : '';
            const currContent = typeof messages[i].content === 'string' ? messages[i].content : '';
            messages[i - 1] = { role: 'system', content: `${prevContent}\n\n${currContent}` };
            messages.splice(i, 1);
        }
    }

    // Prepare Chat Completion payload
    const payload: ChatCompletionCreateParamsStreaming = {
        model: body.model,
        messages,
        stream: true,
        stream_options: { include_usage: true },
        max_tokens: body.max_output_tokens === null ? undefined : body.max_output_tokens,
        response_format: body.text?.format
            ? body.text.format.type === 'json_schema'
                ? {
                      type: 'json_schema',
                      json_schema: {
                          description: body.text.format.description,
                          name: body.text.format.name,
                          schema: body.text.format.schema,
                          strict: false,
                      },
                  }
                : { type: body.text.format.type }
            : undefined,
        reasoning_effort: body.reasoning?.effort,
        temperature: body.temperature,
        tool_choice:
            typeof body.tool_choice === 'string'
                ? body.tool_choice
                : body.tool_choice
                  ? {
                        type: 'function',
                        function: { name: body.tool_choice.name },
                    }
                  : undefined,
        tools,
        top_p: body.top_p,
    };
    return payload;
}

interface DeltaWithReasoning {
    content?: string | null;
    reasoning?: string | null;
    reasoning_content?: string | null;
    tool_calls?: Array<{
        index: number;
        id?: string;
        function?: {
            name?: string;
            arguments?: string;
        };
    }>;
}

async function* handleOneTurnStream(
    payload: ChatCompletionCreateParamsStreaming,
    responseObject: ResponseObject,
    options: ProxyOptions
): AsyncGenerator<ResponseStreamEvent> {
    const client = new OpenAI({
        baseURL: options.baseUrl,
        apiKey: options.apiKey,
        fetch: options.customFetch,
        timeout: RESPONSES_UPSTREAM_TIMEOUT_MS,
        ...(options.headers ? { defaultHeaders: options.headers } : {}),
    });

    const stream = await client.chat.completions.create(payload, { signal: options.signal });
    const previousInputTokens = responseObject.usage?.input_tokens ?? 0;
    const previousOutputTokens = responseObject.usage?.output_tokens ?? 0;
    const previousTotalTokens = responseObject.usage?.total_tokens ?? 0;
    let currentTextMode: 'text' | 'reasoning' = 'text';
    let finished = false;
    // A freeform ("custom") tool call's chat arguments, buffered by item id: they
    // arrive as JSON {"input": "..."} while the client expects the raw string.
    const customArgs = new Map<string, string>();

    for await (const chunk of withStreamChunkTimeout(stream, options.chunkTimeoutMs)) {
        if (chunk.choices?.[0]?.finish_reason) finished = true;
        if (chunk.usage) {
            responseObject.usage = {
                input_tokens: previousInputTokens + chunk.usage.prompt_tokens,
                input_tokens_details: { cached_tokens: 0 },
                output_tokens: previousOutputTokens + chunk.usage.completion_tokens,
                output_tokens_details: { reasoning_tokens: 0 },
                total_tokens: previousTotalTokens + chunk.usage.total_tokens,
            };
        }

        if (!chunk.choices?.[0]) {
            continue;
        }

        const delta = chunk.choices[0].delta as DeltaWithReasoning;
        const reasoningText = delta.reasoning ?? delta.reasoning_content;

        if (delta.content || reasoningText) {
            const currentOutputItem = responseObject.output.at(-1);

            // Handle mode switching between text and reasoning
            if (reasoningText) {
                if (currentTextMode === 'text' && currentOutputItem) {
                    for await (const event of closeLastOutputItem(responseObject, customArgs)) {
                        yield event;
                    }
                }
                currentTextMode = 'reasoning';
            } else if (delta.content) {
                if (currentTextMode === 'reasoning' && currentOutputItem) {
                    for await (const event of closeLastOutputItem(responseObject, customArgs)) {
                        yield event;
                    }
                }
                currentTextMode = 'text';
            }

            // Create new output item if needed
            if (currentTextMode === 'text') {
                if (currentOutputItem?.type !== 'message' || (currentOutputItem as ResponseOutputMessage)?.status !== 'in_progress') {
                    const outputObject: ResponseOutputMessage = {
                        id: generateUniqueId('msg'),
                        type: 'message',
                        role: 'assistant',
                        status: 'in_progress',
                        content: [],
                    };
                    responseObject.output.push(outputObject);

                    yield {
                        type: 'response.output_item.added',
                        output_index: responseObject.output.length - 1,
                        item: outputObject,
                        sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
                    };
                }
            } else if (currentTextMode === 'reasoning') {
                if (currentOutputItem?.type !== 'reasoning' || (currentOutputItem as ResponseReasoningItem)?.status !== 'in_progress') {
                    const outputObject: ResponseReasoningItem = {
                        id: generateUniqueId('rs'),
                        type: 'reasoning',
                        status: 'in_progress',
                        content: [],
                        summary: [],
                    };
                    responseObject.output.push(outputObject);

                    yield {
                        type: 'response.output_item.added',
                        output_index: responseObject.output.length - 1,
                        item: outputObject,
                        sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
                    };
                }
            }

            // Handle content
            if (currentTextMode === 'text') {
                const currentOutputMessage = responseObject.output.at(-1) as ResponseOutputMessage;
                if (currentOutputMessage.content.length === 0) {
                    const contentPart: ResponseContentPartText = {
                        type: 'output_text',
                        text: '',
                        annotations: [],
                    };
                    currentOutputMessage.content.push(contentPart);

                    yield {
                        type: 'response.content_part.added',
                        item_id: currentOutputMessage.id,
                        output_index: responseObject.output.length - 1,
                        content_index: currentOutputMessage.content.length - 1,
                        part: contentPart,
                        sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
                    };
                }

                const contentPart = currentOutputMessage.content.at(-1) as ResponseContentPartText;
                contentPart.text += delta.content;
                yield {
                    type: 'response.output_text.delta',
                    item_id: currentOutputMessage.id,
                    output_index: responseObject.output.length - 1,
                    content_index: currentOutputMessage.content.length - 1,
                    delta: delta.content as string,
                    sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
                };
            } else if (currentTextMode === 'reasoning') {
                const currentReasoningItem = responseObject.output.at(-1) as ResponseReasoningItem;
                if (currentReasoningItem.content.length === 0) {
                    const contentPart: ReasoningTextContent = {
                        type: 'reasoning_text',
                        text: '',
                    };
                    currentReasoningItem.content.push(contentPart);

                    yield {
                        type: 'response.content_part.added',
                        item_id: currentReasoningItem.id,
                        output_index: responseObject.output.length - 1,
                        content_index: currentReasoningItem.content.length - 1,
                        part: contentPart,
                        sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
                    };
                }

                const contentPart = currentReasoningItem.content.at(-1) as ReasoningTextContent;
                contentPart.text += reasoningText;
                yield {
                    type: 'response.reasoning_text.delta',
                    item_id: currentReasoningItem.id,
                    output_index: responseObject.output.length - 1,
                    content_index: currentReasoningItem.content.length - 1,
                    delta: reasoningText as string,
                    sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
                };
            }
        } else if (delta.tool_calls && delta.tool_calls.length > 0) {
            const toolCall = delta.tool_calls[0];
            let currentOutputItem = responseObject.output.at(-1);

            if (toolCall.function?.name) {
                // New tool call
                // Truncate call_id to 64 chars (OpenAI Responses API limit)
                const callId = toolCall.id ? toolCall.id.slice(0, 64) : generateUniqueId('call');
                const newOutputObject: ResponseFunctionToolCall | ResponseCustomToolCall = isCustomTool(responseObject, toolCall.function.name)
                    ? {
                          type: 'custom_tool_call',
                          id: generateUniqueId('ctc'),
                          call_id: callId,
                          name: toolCall.function.name,
                          input: '',
                      }
                    : {
                          type: 'function_call',
                          id: generateUniqueId('fc'),
                          call_id: callId,
                          name: toolCall.function.name,
                          arguments: '',
                      };

                responseObject.output.push(newOutputObject);
                yield {
                    type: 'response.output_item.added',
                    output_index: responseObject.output.length - 1,
                    item: newOutputObject,
                    sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
                };
            }

            if (toolCall.function?.arguments) {
                currentOutputItem = responseObject.output.at(-1) as ResponseFunctionToolCall | ResponseCustomToolCall;
                if (currentOutputItem.type === 'custom_tool_call') {
                    // A freeform call's JSON arguments are buffered; its raw input is
                    // sent when the item closes.
                    customArgs.set(currentOutputItem.id, (customArgs.get(currentOutputItem.id) ?? '') + toolCall.function.arguments);
                } else {
                    currentOutputItem.arguments += toolCall.function.arguments;
                    yield {
                        type: 'response.function_call_arguments.delta',
                        item_id: currentOutputItem.id,
                        output_index: responseObject.output.length - 1,
                        delta: toolCall.function.arguments,
                        sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
                    };
                }
            }
        }
    }
    // The SDK's iterator ends quietly when the request was aborted, and a stream
    // the upstream closed early ends like a finished one: neither may complete.
    if (options.signal?.aborted) throw new Error(PROXY_ABORTED_MESSAGE);
    if (!finished) throw new Error(PROXY_CHAT_TRUNCATED_MESSAGE);

    // Close the last output item
    for await (const event of closeLastOutputItem(responseObject, customArgs)) {
        yield event;
    }
}

async function* closeLastOutputItem(responseObject: ResponseObject, customArgs?: Map<string, string>): AsyncGenerator<ResponseStreamEvent> {
    const lastOutputItem = responseObject.output.at(-1);
    if (!lastOutputItem) return;

    if (lastOutputItem.type === 'message') {
        const contentPart = lastOutputItem.content.at(-1);
        if (contentPart?.type === 'output_text') {
            yield {
                type: 'response.output_text.done',
                item_id: lastOutputItem.id,
                output_index: responseObject.output.length - 1,
                content_index: lastOutputItem.content.length - 1,
                text: contentPart.text,
                sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
            };

            yield {
                type: 'response.content_part.done',
                item_id: lastOutputItem.id,
                output_index: responseObject.output.length - 1,
                content_index: lastOutputItem.content.length - 1,
                part: contentPart,
                sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
            };
        }

        lastOutputItem.status = 'completed';
        yield {
            type: 'response.output_item.done',
            output_index: responseObject.output.length - 1,
            item: lastOutputItem,
            sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
        };
    } else if (lastOutputItem.type === 'reasoning') {
        const contentPart = lastOutputItem.content.at(-1);
        if (contentPart) {
            yield {
                type: 'response.reasoning_text.done',
                item_id: lastOutputItem.id,
                output_index: responseObject.output.length - 1,
                content_index: lastOutputItem.content.length - 1,
                text: contentPart.text,
                sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
            };

            yield {
                type: 'response.content_part.done',
                item_id: lastOutputItem.id,
                output_index: responseObject.output.length - 1,
                content_index: lastOutputItem.content.length - 1,
                part: contentPart,
                sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
            };
        }

        lastOutputItem.status = 'completed';
        yield {
            type: 'response.output_item.done',
            output_index: responseObject.output.length - 1,
            item: lastOutputItem,
            sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
        };
    } else if (lastOutputItem.type === 'function_call') {
        yield {
            type: 'response.function_call_arguments.done',
            item_id: lastOutputItem.id,
            output_index: responseObject.output.length - 1,
            arguments: lastOutputItem.arguments,
            sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
        };

        lastOutputItem.status = 'completed';
        yield {
            type: 'response.output_item.done',
            output_index: responseObject.output.length - 1,
            item: lastOutputItem,
            sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
        };
    } else if (lastOutputItem.type === 'custom_tool_call') {
        const input = customToolInput(customArgs?.get(lastOutputItem.id) ?? '');
        lastOutputItem.input = input;
        if (input !== '') {
            yield {
                type: 'response.custom_tool_call_input.delta',
                item_id: lastOutputItem.id,
                output_index: responseObject.output.length - 1,
                delta: input,
                sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
            };
        }
        yield {
            type: 'response.custom_tool_call_input.done',
            item_id: lastOutputItem.id,
            output_index: responseObject.output.length - 1,
            input,
            sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
        };

        lastOutputItem.status = 'completed';
        yield {
            type: 'response.output_item.done',
            output_index: responseObject.output.length - 1,
            item: lastOutputItem,
            sequence_number: SEQUENCE_NUMBER_PLACEHOLDER,
        };
    }
}
