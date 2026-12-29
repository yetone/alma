/**
 * Node loopback language model for provider.type 'gemini-web'.
 * Normal turns stream in Go's turn runner (geminiweb.Provider); non-turn callers
 * (Node toolgen fallbacks, provider tests, summaries) call Go's
 * POST /api/gemini-web/generate over loopback.
 */

export interface GeminiWebLoopbackOptions {
    sessionThreadId?: string;
}

async function callGeminiWebGenerate(
    modelId: string,
    prompt: unknown,
    options: GeminiWebLoopbackOptions | undefined,
    abortSignal?: AbortSignal,
): Promise<{ text: string; reasoning: string }> {
    const port = process.env.ALMA_PUBLIC_PORT || process.env.PORT || '23001';
    const threadId = options?.sessionThreadId?.trim() || undefined;
    const resp = await fetch(`http://127.0.0.1:${port}/api/gemini-web/generate`, {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify({
            modelId,
            prompt,
            ...(threadId ? { threadId, ephemeral: false } : { ephemeral: true }),
        }),
        signal: abortSignal,
    });
    const body = await resp.json().catch(() => ({})) as any;
    if (!resp.ok || body?.ok === false) {
        throw new Error(body?.error || `gemini-web generate failed (HTTP ${resp.status})`);
    }
    return { text: String(body?.text ?? ''), reasoning: String(body?.reasoning ?? '') };
}

export function createGeminiWebLoopbackModel(modelId: string, options?: GeminiWebLoopbackOptions) {
    return {
        specificationVersion: 'v4',
        provider: 'gemini-web',
        modelId,
        supportedUrls: {},
        doGenerate: async (callOpts: any) => {
            const { text, reasoning } = await callGeminiWebGenerate(modelId, callOpts?.prompt, options, callOpts?.abortSignal);
            return {
                content: [
                    ...(reasoning ? [{ type: 'reasoning', text: reasoning }] : []),
                    { type: 'text', text },
                ],
                finishReason: { unified: 'stop', raw: 'stop' },
                usage: {
                    inputTokens: { total: 0, noCache: undefined, cacheRead: undefined, cacheWrite: undefined },
                    outputTokens: { total: 0, text: undefined, reasoning: undefined },
                },
                warnings: [],
            };
        },
        doStream: async (callOpts: any) => {
            const { text, reasoning } = await callGeminiWebGenerate(modelId, callOpts?.prompt, options, callOpts?.abortSignal);
            const stream = new ReadableStream({
                start(controller) {
                    controller.enqueue({ type: 'stream-start', warnings: [] });
                    if (reasoning) {
                        controller.enqueue({ type: 'reasoning-start', id: 'gw-r-1' });
                        controller.enqueue({ type: 'reasoning-delta', id: 'gw-r-1', delta: reasoning });
                        controller.enqueue({ type: 'reasoning-end', id: 'gw-r-1' });
                    }
                    controller.enqueue({ type: 'text-start', id: 'gw-t-1' });
                    if (text) controller.enqueue({ type: 'text-delta', id: 'gw-t-1', delta: text });
                    controller.enqueue({ type: 'text-end', id: 'gw-t-1' });
                    controller.enqueue({
                        type: 'finish',
                        finishReason: { unified: 'stop', raw: 'stop' },
                        usage: {
                            inputTokens: { total: 0, noCache: undefined, cacheRead: undefined, cacheWrite: undefined },
                            outputTokens: { total: 0, text: undefined, reasoning: undefined },
                        },
                    });
                    controller.close();
                },
            });
            return { stream };
        },
    } as any;
}
