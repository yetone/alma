import { asSchema, jsonSchema, streamText, type LanguageModel, type ModelMessage, type SystemModelMessage, type ToolSet } from 'ai';
import { ALMA_RETRY_ATTEMPTS_HEADER, ALMA_TIMEOUT_HEADER } from './network-hints';
import { SUMMARY_OUTPUT_CAP, summaryOutputLimit } from './summary-output-cap';
import { estimateTokensFromText } from './token-counter';

// An in-memory view of a prepared request. Never attach this to the result,
// the archive or the bridge. The SDK serializes it just like a regular step.
export interface SummaryPrefix {
    system: SystemModelMessage[];
    messages: ModelMessage[];
    tools?: ToolSet;
    activeTools?: string[];
    providerOptions: NonNullable<SystemModelMessage['providerOptions']>;
    threadId: string;
    modelId: string;
    contextWindow: number;
    outputLimit?: number;
    wireRatio: number;
}

function safePrefix(messages: ModelMessage[]): boolean {
    const pending = new Map<string, string>();
    const seen = new Set<string>();
    for (const message of messages) {
        if (message.role === 'tool' && (!pending.size || !message.content.length)) return false;
        if (pending.size && message.role !== 'tool') return false;
        if (typeof message.content === 'string') continue;
        for (const part of message.content) {
            switch (part.type) {
                case 'text':
                case 'reasoning':
                    break;
                case 'tool-call':
                    if (message.role !== 'assistant' || !part.toolCallId || !part.toolName || seen.has(part.toolCallId) || part.providerExecuted) return false;
                    seen.add(part.toolCallId);
                    pending.set(part.toolCallId, part.toolName);
                    break;
                case 'tool-result':
                    if (message.role !== 'tool' || pending.get(part.toolCallId) !== part.toolName || part.output.type === 'content') return false;
                    pending.delete(part.toolCallId);
                    break;
                default:
                    // Files, images, approvals and provider-native parts cannot
                    // be re-priced or replayed safely as a text-only checkpoint.
                    return false;
            }
        }
    }
    return messages.length > 0 && !pending.size;
}

export async function streamPrefix(model: LanguageModel, prefix: SummaryPrefix, instruction: string, signal?: AbortSignal): Promise<string | undefined> {
    const { messages, system, providerOptions, activeTools } = prefix;
    if (typeof model === 'string' || model.modelId !== prefix.modelId || !/\.(chat|responses)$/.test(model.provider)) return;
    if (!safePrefix(messages) || !system.length) return;
    const unsafe = [
        'model',
        'stream',
        'instructions',
        'previousResponseId',
        'previous_response_id',
        'conversation',
        'contextManagement',
        'context_management',
        'tools',
        'tool_choice',
        'messages',
        'input',
        'max_tokens',
        'max_completion_tokens',
        'max_output_tokens',
        'maxCompletionTokens',
        'maxOutputTokens',
        'toolChoice',
    ];
    if (Object.values(providerOptions).some(options => unsafe.some(key => options?.[key] != null))) return;
    const maxOutputTokens = summaryOutputLimit(prefix.outputLimit) ?? SUMMARY_OUTPUT_CAP;
    let tokens =
        estimateTokensFromText(instruction) + estimateTokensFromText(JSON.stringify(system)) + estimateTokensFromText(JSON.stringify(providerOptions)) + 256;
    for (const message of messages) {
        const raw = JSON.stringify(message);
        tokens += Math.max(estimateTokensFromText(raw), raw.length / 4) + 8;
    }
    const tools: ToolSet = {};
    for (const [name, tool] of Object.entries(prefix.tools ?? {})) {
        if (activeTools && !activeTools.includes(name)) continue;
        if (tool.type === 'provider') return;
        // Whitelist schema fields only. No execute, validation, input hooks,
        // approvals or repair can run even if the host ignores toolChoice.
        const schema = await asSchema(tool.inputSchema).jsonSchema;
        const { description, strict, inputExamples, providerOptions } = tool;
        tools[name] = { description, strict, inputExamples, providerOptions, inputSchema: jsonSchema(schema) };
        tokens += estimateTokensFromText(JSON.stringify({ name, description, schema, inputExamples, providerOptions })) + 32;
    }
    if (!(tokens * Math.max(1, prefix.wireRatio) + maxOutputTokens < prefix.contextWindow)) return;
    signal?.throwIfAborted();
    const timeout = AbortSignal.timeout(300_000);
    const result = streamText({
        model,
        instructions: system,
        messages: [...messages, { role: 'user', content: instruction }],
        allowSystemInMessages: true,
        providerOptions,
        tools,
        toolChoice: 'none',
        maxOutputTokens,
        maxRetries: 0,
        abortSignal: signal ? AbortSignal.any([signal, timeout]) : timeout,
        headers: { 'x-session-id': prefix.threadId, [ALMA_TIMEOUT_HEADER]: '300000', [ALMA_RETRY_ATTEMPTS_HEADER]: '0' },
        onError: () => {}, // handled below, never log the request body
    });
    let invalid = false;
    for await (const part of result.fullStream) {
        if (part.type === 'error' || part.type === 'abort' || part.type.startsWith('tool-')) invalid = true;
    }
    if (invalid || (await result.finishReason) !== 'stop') return;
    return result.text;
}
