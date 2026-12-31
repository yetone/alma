/**
 * go-bridge(subagent): the built-in subagent loop (executeAgent's streamText)
 * runs in the Go server (server-go/internal/turns/subagent.go). Node keeps the
 * task, the prompt, the tools and every context they read; Go streams the
 * model and calls back here, from inside executeAgent's async context, for
 * each tool call, schema validation and compaction step.
 *
 * Wire: POST /__alma_go/subagent/run answers NDJSON events (blank lines are
 * keepalives); a `call` event is answered with POST /__alma_go/subagent/reply.
 */
import { getErrorMessage } from '@ai-sdk/provider';
import { safeValidateTypes } from '@ai-sdk/provider-utils';
import type { ModelMessage, ToolSet } from 'ai';
import { toWire } from './go-turn-bridge';
import { prepareBridgeBashResult } from './tools/outputBudget';
import { getAihubmixModelMetadata, type AihubmixModelMetadata } from './aihubmix-model-catalog';

/**
 * go-bridge(model admission): the provider types beyond the completions
 * bridge's whose model ai-model.ts's getRawAIModel (a preferred subagent
 * model, a summary model) and server.ts's getAIModel (the parent turn's
 * model a subagent inherits) build alike, and Go's typedModel builds the
 * same way (server-go/PLAN.md "goModelAdmission widened"). google is
 * admitted on its own (goModelAdmissionType below): only ai-model.ts wraps its
 * fetch in the thinkingLevel fallback, so a run says which builder Node would
 * have used (googleThinkingLevelFallback). aihubmix likewise: Node looks the
 * model up in AIHubMix's catalog (aihubmixResponses) and says whether the
 * builder is getRawAIModel, which sends no 128K-output beta header
 * (aihubmixNoOutput128k). cloudflare-ai-gateway too, as server.ts's
 * getAIModel builds it (ai-model.ts throws: goSubagentPreferredBlocker).
 * opencode-go and claude-subscription too: their session id is the thread
 * getAIModel was given, which a run passes on (goSubagentSession);
 * claude-subscription only while Go owns its tokens (server.ts), and a
 * preferred one stays in Node (goSubagentPreferredBlocker). copilot likewise
 * only while Go owns its accounts (server.ts), and only as getAIModel builds
 * it (createCopilotSDK; a preferred one stays in Node).
 * ALMA_NODE_MODEL_ADMISSION=1 keeps them in Node.
 */
export const GO_ADMISSION_TYPED_PROVIDER_TYPES: ReadonlySet<string> = new Set([
    'deepseek',
    'azure',
    'openrouter',
    'moonshot',
    'volcengine',
    'zai-coding-plan',
    'kimi-coding-plan',
    'ollama',
]);

/** Whether goModelAdmission lets Go build this provider type's model. */
export function goModelAdmissionType(type: string, completionTypes: ReadonlySet<string>, env: Record<string, string | undefined> = process.env): boolean {
    if (completionTypes.has(type)) return true;
    if (env.ALMA_NODE_MODEL_ADMISSION === '1') return false;
    // go-bridge(google admission): ALMA_NODE_GOOGLE_ADMISSION=1 keeps google in Node.
    if (type === 'google') return env.ALMA_NODE_GOOGLE_ADMISSION !== '1';
    // go-bridge(aihubmix admission): ALMA_NODE_AIHUBMIX_ADMISSION=1 keeps aihubmix in Node.
    if (type === 'aihubmix') return env.ALMA_NODE_AIHUBMIX_ADMISSION !== '1';
    // go-bridge(cloudflare admission): ALMA_NODE_CLOUDFLARE_ADMISSION=1 keeps cloudflare-ai-gateway in Node.
    if (type === 'cloudflare-ai-gateway') return env.ALMA_NODE_CLOUDFLARE_ADMISSION !== '1';
    // go-bridge(session admission): ALMA_NODE_OPENCODE_GO_ADMISSION=1 / ALMA_NODE_CLAUDE_SUB_ADMISSION=1 keep them in Node.
    if (type === 'opencode-go') return env.ALMA_NODE_OPENCODE_GO_ADMISSION !== '1';
    if (type === 'claude-subscription') return env.ALMA_NODE_CLAUDE_SUB_ADMISSION !== '1';
    // go-bridge(copilot admission): ALMA_NODE_COPILOT_ADMISSION=1 keeps copilot in Node.
    if (type === 'copilot') return env.ALMA_NODE_COPILOT_ADMISSION !== '1';
    return GO_ADMISSION_TYPED_PROVIDER_TYPES.has(type);
}

/**
 * go-bridge(cloudflare admission): ai-model.ts's getRawAIModel throws
 * "Unsupported provider type" for cloudflare-ai-gateway, so a Task's or
 * agent profile's model on it never initializes (resolvePreferredBuiltinModel
 * falls back to the parent model); only server.ts's getAIModel builds it (an
 * inherited parent model, a turn's summary model). Go builds either, so a
 * preferred cloudflare model, were one ever to reach a run, stays in Node.
 *
 * go-bridge(session admission): getRawAIModel's claude-subscription model
 * sends no anthropic-beta header and talks to the SDK's own base URL, unlike
 * getAIModel's (and Go's); a preferred one stays in Node too.
 *
 * go-bridge(copilot admission): getRawAIModel's copilot model is
 * createOpenAI's on the stream-fixing fetch, choosing Responses by Copilot's
 * model catalog (copilotService.isModelUsingResponses); getAIModel's (and
 * Go's) is the Copilot SDK, choosing by the model id. A preferred one stays
 * in Node.
 */
const GO_RAW_BUILD_BLOCKED: ReadonlySet<string> = new Set(['cloudflare-ai-gateway', 'claude-subscription', 'copilot']);
export function goSubagentPreferredBlocker(providerType: string, preferred: boolean): string | undefined {
    return preferred && GO_RAW_BUILD_BLOCKED.has(providerType) ? `raw-build:${providerType}` : undefined;
}

/**
 * go-bridge(session admission): the thread an inherited parent model was
 * built for (server.ts's getAIModel: opencode-go's session, claude-subscription's
 * cloaking session key). A preferred model is getRawAIModel's, built with no
 * session: opencode-go then picks a random one, as Go does for an empty id.
 */
export function goSubagentSession(preferred: boolean, parentThreadId: string | undefined): { sessionThreadId?: string } {
    return !preferred && parentThreadId ? { sessionThreadId: parentThreadId } : {};
}

/**
 * go-bridge(google admission): a subagent's preferred model is ai-model.ts's
 * getRawAIModel, whose google fetch retries a rejected thinkingBudget as
 * thinkingLevel; the parent model it inherits is server.ts's getAIModel,
 * whose fetch does not. Go wraps the fetch only when told to.
 *
 * go-bridge(aihubmix admission): both builders pick the Responses API when
 * AIHubMix's catalog lists a responses endpoint for the model (Node's lookup,
 * cached); only getAIModel adds the Claude 3.7 128K-output beta header.
 * `preferred`: the model is getRawAIModel's (a Task's or agent profile's
 * model), not getAIModel's (an inherited parent model, a turn's summary model).
 *
 * go-bridge(task setup): a preferred custom model is getRawAIModel's
 * createOpenAICompatible whatever the apiFormat, with includeUsage, the
 * model's own customHeaders and extraBody, a forced User-Agent and the
 * stream-usage fallback; getAIModel's follows apiFormat with none of those.
 */
export async function goSubagentModelFlags(
    providerType: string,
    modelId: string,
    preferred: boolean,
    lookup: (modelId: string) => Promise<AihubmixModelMetadata | undefined> = getAihubmixModelMetadata
): Promise<{ googleThinkingLevelFallback?: true; aihubmixResponses?: true; aihubmixNoOutput128k?: true; customRaw?: true }> {
    if (providerType === 'google') return preferred ? { googleThinkingLevelFallback: true } : {};
    if (providerType === 'custom') return preferred ? { customRaw: true } : {};
    if (providerType !== 'aihubmix') return {};
    const responses = (await lookup(modelId))?.endpoints.includes('responses') === true;
    return { ...(responses ? { aihubmixResponses: true as const } : {}), ...(preferred ? { aihubmixNoOutput128k: true as const } : {}) };
}

/** What the Go server needs to build a provider's model, or why it cannot. */
export type GoSubagentProvider = { provider: Record<string, unknown>; providerType: string } | { blocker: string };

let goServer: { base: string; secret: string; resolveProvider: (providerId: string) => GoSubagentProvider } | null = null;

export function useGoSubagents(base: string, secret: string, resolveProvider: (providerId: string) => GoSubagentProvider): void {
    goServer = base && secret ? { base, secret, resolveProvider } : null;
}

/** The provider a Go run would use, or why the run stays in Node. */
export function resolveGoSubagentProvider(providerId: string): GoSubagentProvider {
    if (!goServer) return { blocker: 'off' };
    try {
        return goServer.resolveProvider(providerId);
    } catch (err) {
        return { blocker: `resolve:${err instanceof Error ? err.message : String(err)}` };
    }
}

export function goSubagentsEnabled(): boolean {
    return goServer !== null;
}

export interface GoSubagentRequest {
    runId: string;
    threadId: string;
    providerId: string;
    modelId: string;
    provider: Record<string, unknown>;
    effectiveProviderType?: string;
    /** google: wrap the model's fetch as getRawAIModel does (goSubagentModelFlags). */
    googleThinkingLevelFallback?: boolean;
    /** aihubmix: the catalog lists a responses endpoint; the builder sends no 128K beta (goSubagentModelFlags). */
    aihubmixResponses?: boolean;
    aihubmixNoOutput128k?: boolean;
    /** custom: the model is getRawAIModel's (goSubagentModelFlags). */
    customRaw?: boolean;
    /** The thread the inherited parent model was built for (goSubagentSession). */
    sessionThreadId?: string;
    systemPrompt: string;
    /**
     * go-bridge(subagent prompt): the inputs Go builds systemPrompt from
     * (server-go/internal/subagentprompt); systemPrompt is the fallback for a
     * case Go does not reproduce exactly.
     */
    systemPromptInput?: {
        subagentType: string;
        agentProfileId?: string;
        workspacePath?: string;
        skills: { enabled: string[]; unoffered: string[] };
    };
    prompt: string;
    tools: Array<Record<string, unknown>>;
    providerOptions?: unknown;
    headers?: Record<string, string>;
    visionInput?: boolean;
    maxSteps: number;
    compaction: boolean;
    progress: boolean;
    deltaThreadId?: string;
    deltaMessageId?: string;
    /** Go runs the tools tagged native itself (goSubagentNativeTools). */
    nativeTools?: Record<string, unknown>;
    overflowDir?: string;
    /** executeAgent's tool context, for native Bash's ALMA_* environment (bash.ts). */
    bashContext?: { threadId: string; messageId: string };
}

/**
 * What a subagent run lets Go execute itself: the main turn's nativeTools
 * config for executeAgent's workspace, which kinds, and their safety modes.
 * server.ts registers it; null keeps every tool in Node.
 */
export interface GoSubagentNative {
    config: Record<string, unknown>;
    allowed: (kind: string) => boolean;
    safetyMode: (toolName: string) => string;
    overflowDir: string;
}

let nativeFor: ((ctx: { threadId: string; source?: string }) => GoSubagentNative | null) | null = null;

export function useGoSubagentNativeTools(fn: ((ctx: { threadId: string; source?: string }) => GoSubagentNative | null) | null): void {
    nativeFor = fn;
}

/** The native tools of a subagent run in this tool context (ALMA_NODE_SUBAGENT_NATIVE=1: none). */
export function goSubagentNativeTools(ctx: { threadId: string; source?: string }): GoSubagentNative | null {
    if (!nativeFor || process.env.ALMA_NODE_SUBAGENT_NATIVE === '1') return null;
    try {
        return nativeFor(ctx);
    } catch (err) {
        console.warn('[GoSubagent] native tools config failed:', err);
        return null;
    }
}

export interface GoSubagentStepsSummary {
    count: number;
    toolNames: string[];
    finishReason?: string;
    rawFinishReason?: string;
    responseId?: string;
    usage?: any;
}

export interface GoSubagentEnd {
    text?: string;
    steps?: GoSubagentStepsSummary;
    totalUsage?: any;
    finalMessage?: any;
    error?: { message?: string; name?: string; [k: string]: unknown };
    aborted?: boolean;
    /** The native calls' rearview visits not sent with a call. */
    rearview?: unknown[];
}

export interface GoSubagentHandlers {
    tools: ToolSet;
    /** The rearview visits of the calls Go ran natively (visitRearviewForTools). */
    visitRearview?: (visits: unknown) => void;
    /** wrapToolExecute's cleanToolResult, for a native result Go cannot clean exactly. */
    cleanToolResult?: (toolName: string, result: unknown, input?: Record<string, unknown>) => unknown;
    /** bashApprovalGate, for a Bash command Go runs natively (throws when denied). */
    bashGate?: (command: string, cwd: string, toolCallId: string) => Promise<void>;
    /** The native Bash command's output, streamed as bash.ts streams it. */
    bashStream?: (toolCallId: string, chunk: { stdout?: string; stderr?: string }) => void;
    compact?: (args: { steps: any[]; stepNumber: number; messages: ModelMessage[]; force?: boolean; contextWindowOverride?: number }) => Promise<ModelMessage[] | undefined>;
    onAdded?: (message: any) => void;
    onDelta?: (deltas: any[]) => void;
    onTool?: (ev: { name: string; state: string; input?: string; output?: string }) => void;
    onStep?: (step: any) => void;
    onStreamError?: (error: unknown) => void;
}

export type GoSubagentResult = { fallback: string } | { end: GoSubagentEnd };

/**
 * The parts of streamText's result executeAgent reads, from a Go run's end:
 * one entry per step, the last carrying every tool call's name (they are only
 * ever read flattened) and the finish metadata.
 */
export function goSubagentFinalResult(end: GoSubagentEnd): { text: Promise<string>; steps: Promise<any[]>; totalUsage: Promise<any> } {
    const s = end.steps;
    const count = Math.max(0, s?.count ?? 0);
    const steps = Array.from({ length: count }, (_, i) =>
        i === count - 1
            ? {
                  toolCalls: (s?.toolNames ?? []).map(toolName => ({ toolName })),
                  finishReason: s?.finishReason,
                  rawFinishReason: s?.rawFinishReason,
                  response: { id: s?.responseId },
                  usage: s?.usage,
              }
            : { toolCalls: [] }
    );
    return { text: Promise.resolve(end.text ?? ''), steps: Promise.resolve(steps), totalUsage: Promise.resolve(end.totalUsage) };
}

/** The parent's abort, for a run the Go server's own Task drives (go-task-run.ts). */
export async function cancelGoSubagentRun(runId: string): Promise<void> {
    const server = goServer;
    if (!server) return;
    await fetch(server.base + '/__alma_go/subagent/reply', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Alma-Go-Secret': server.secret },
        body: JSON.stringify({ runId, cancel: true }),
    });
}

const GO_SUBAGENT_CANCEL_GRACE_MS = 10_000;

function isAsyncIterable(v: unknown): v is AsyncIterable<unknown> {
    return !!v && typeof (v as any)[Symbol.asyncIterator] === 'function';
}

/** A wire error as an Error with its name, for describeFailure. */
export function goSubagentError(raw: GoSubagentEnd['error']): Error {
    const err = new Error(raw?.message || 'Subagent failed');
    if (raw?.name) err.name = raw.name;
    for (const [k, v] of Object.entries(raw ?? {})) {
        if (k !== 'message' && k !== 'name' && v !== undefined) (err as any)[k] = v;
    }
    return err;
}

/** One call's answer (exported for tests). */
export async function answerGoSubagentCall(op: string, req: any, handlers: GoSubagentHandlers, abortSignal?: AbortSignal): Promise<unknown> {
    if (op === 'validate') {
        const tool = (handlers.tools as Record<string, any>)[req?.toolName];
        if (!tool) return { success: true, value: toWire(req?.input) };
        const validated = await safeValidateTypes({ value: req?.input, schema: tool.inputSchema });
        if (!validated.success) {
            const cause = (validated.error as any).cause;
            return { success: false, cause: cause instanceof Error ? cause.message : String(cause ?? validated.error.message) };
        }
        return { success: true, value: toWire(validated.value) };
    }
    if ((op === 'tool' || op === 'tool-result') && Array.isArray(req?.rearview) && req.rearview.length > 0) {
        try {
            handlers.visitRearview?.(req.rearview);
        } catch (err) {
            console.warn('[GoSubagent] rearview visits failed:', err);
        }
    }
    if (op === 'tool-result') {
        const toolName = String(req?.toolName ?? '');
        const toolCallId = String(req?.toolCallId ?? '');
        const tool = (handlers.tools as Record<string, any>)[toolName];
        if (!tool || !handlers.cleanToolResult) {
            return { error: `Tool ${toolName} is not available in this turn`, errorKind: 'no-such-tool' };
        }
        const input = req?.input;
        const preparedResult = prepareBridgeBashResult(toolName, req?.result, req?.upstreamSpills, req?.clipStreams);
        const output = handlers.cleanToolResult(toolName, preparedResult, input);
        const answer: Record<string, unknown> = { output: toWire(output) ?? null };
        if (typeof tool.toModelOutput === 'function') {
            try {
                answer.modelOutput = toWire(await tool.toModelOutput({ toolCallId, input, output }));
            } catch (err) {
                console.warn(`[GoSubagent] ${toolName}.toModelOutput failed:`, err);
            }
        }
        return answer;
    }
    if (op === 'tool') {
        const toolName = String(req?.toolName ?? '');
        const toolCallId = String(req?.toolCallId ?? '');
        const tool = (handlers.tools as Record<string, any>)[toolName];
        if (!tool || typeof tool.execute !== 'function') {
            return { error: `Tool ${toolName} is not available in this turn`, errorKind: 'no-such-tool' };
        }
        const input = req?.input;
        const messages = (Array.isArray(req?.messages) ? req.messages : []) as ModelMessage[];
        try {
            const result = tool.execute(input, { toolCallId, messages, abortSignal, context: undefined });
            let output: unknown;
            if (isAsyncIterable(result)) {
                for await (const v of result) output = v;
            } else {
                output = await result;
            }
            const answer: Record<string, unknown> = { output: toWire(output) ?? null };
            if (typeof tool.toModelOutput === 'function') {
                try {
                    answer.modelOutput = toWire(await tool.toModelOutput({ toolCallId, input, output }));
                } catch (err) {
                    console.warn(`[GoSubagent] ${toolName}.toModelOutput failed:`, err);
                }
            }
            return answer;
        } catch (error) {
            if (abortSignal?.aborted) return { aborted: true, error: 'Generation stopped' };
            // errorString: the model's text in node mode (a ZodError's toString is its bare message), as /turn/tool sends it.
            return { error: error instanceof Error ? error.message : String(error), errorString: getErrorMessage(error), errorKind: 'execution' };
        }
    }
    if (op === 'bash') {
        // native_bash.go: the gate and the output stream of a command Go runs.
        const toolCallId = String(req?.toolCallId ?? '');
        if (req?.op === 'stream') {
            const chunk = {
                ...(typeof req.stdout === 'string' && req.stdout ? { stdout: req.stdout } : {}),
                ...(typeof req.stderr === 'string' && req.stderr ? { stderr: req.stderr } : {}),
            };
            try {
                handlers.bashStream?.(toolCallId, chunk);
            } catch (err) {
                console.warn('[GoSubagent] bash stream failed:', err);
            }
            return {};
        }
        if (req?.op !== 'gate') return { error: `unknown bash op ${String(req?.op)}` };
        if (abortSignal?.aborted) return { aborted: true, error: 'Generation stopped' };
        if (!handlers.bashGate) return { error: 'native bash is not available' };
        try {
            await handlers.bashGate(String(req?.command ?? ''), String(req?.cwd ?? ''), toolCallId);
        } catch (error) {
            if (abortSignal?.aborted) return { aborted: true, error: 'Generation stopped' };
            return { error: error instanceof Error ? error.message : String(error) };
        }
        if (abortSignal?.aborted) return { aborted: true, error: 'Generation stopped' };
        return { allowed: true };
    }
    if (op === 'compact') {
        if (!handlers.compact) return {};
        try {
            const steps = req?.usage || req?.toolMessages ? [{ usage: req.usage, response: { messages: req.toolMessages ?? [] } }] : [];
            const messages = await handlers.compact({
                steps,
                stepNumber: Number(req?.stepNumber ?? 0),
                messages: req?.messages ?? [],
                ...(req?.force ? { force: true } : {}),
                ...(typeof req?.contextWindow === 'number' && req.contextWindow > 0 ? { contextWindowOverride: req.contextWindow } : {}),
            });
            return messages ? { messages: toWire(messages) } : {};
        } catch (err) {
            console.warn('[GoSubagent] compaction failed:', err);
            return {};
        }
    }
    return {};
}

/**
 * Runs one subagent loop in Go. A `fallback` answer means Go cannot run it
 * (the model could not be built there) and nothing was sent: the caller runs
 * its own loop. A transport failure throws.
 */
export async function runSubagentInGo(req: GoSubagentRequest, handlers: GoSubagentHandlers, abortSignal?: AbortSignal): Promise<GoSubagentResult> {
    const server = goServer;
    if (!server) return { fallback: 'go subagents are off' };
    if (abortSignal?.aborted) throw abortSignal.reason instanceof Error ? abortSignal.reason : new DOMException('This operation was aborted', 'AbortError');
    const post = (body: unknown) =>
        fetch(server.base + '/__alma_go/subagent/reply', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'X-Alma-Go-Secret': server.secret },
            body: JSON.stringify(body),
        });
    const reply = async (callId: string, result: unknown) => {
        try {
            await post({ runId: req.runId, callId, result });
        } catch (err) {
            console.warn('[GoSubagent] reply failed:', err);
        }
    };
    // The parent's abort stops the run in Go, which still answers its end
    // event with the last message it streamed; the transport is cut only if
    // that never comes.
    const transport = new AbortController();
    let cutTimer: ReturnType<typeof setTimeout> | undefined;
    const onAbort = () => {
        void post({ runId: req.runId, cancel: true }).catch(() => transport.abort());
        cutTimer = setTimeout(() => transport.abort(), GO_SUBAGENT_CANCEL_GRACE_MS);
    };
    abortSignal?.addEventListener('abort', onAbort, { once: true });
    const cleanup = () => {
        abortSignal?.removeEventListener('abort', onAbort);
        if (cutTimer) clearTimeout(cutTimer);
    };
    let res: Response;
    try {
        res = await fetch(server.base + '/__alma_go/subagent/run', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'X-Alma-Go-Secret': server.secret },
            body: JSON.stringify(toWire(req)),
            signal: transport.signal,
        });
    } catch (err) {
        cleanup();
        throw err;
    }
    if (!res.ok || !res.body) {
        cleanup();
        throw new Error(`Go bridge subagent: HTTP ${res.status}`);
    }
    const decoder = new TextDecoder();
    let buffered = '';
    let end: GoSubagentEnd | null = null;
    const handle = (line: string): GoSubagentResult | null => {
        if (!line.trim()) return null;
        const ev = JSON.parse(line) as Record<string, any>;
        switch (ev.type) {
            case 'fallback':
                return { fallback: String(ev.reason ?? 'fallback') };
            case 'call':
                void answerGoSubagentCall(String(ev.op), ev.req, handlers, abortSignal).then(
                    result => reply(String(ev.callId), result),
                    err => reply(String(ev.callId), { error: err instanceof Error ? err.message : String(err) })
                );
                return null;
            case 'added':
                handlers.onAdded?.(ev.message);
                return null;
            case 'delta':
                handlers.onDelta?.(ev.deltas ?? []);
                return null;
            case 'tool':
                handlers.onTool?.(ev as any);
                return null;
            case 'step':
                handlers.onStep?.(ev.step);
                return null;
            case 'stream_error':
                handlers.onStreamError?.(goSubagentError(ev.error));
                return null;
            case 'end':
                end = ev as GoSubagentEnd;
                if (Array.isArray(end.rearview) && end.rearview.length > 0) {
                    try {
                        handlers.visitRearview?.(end.rearview);
                    } catch (err) {
                        console.warn('[GoSubagent] rearview visits failed:', err);
                    }
                }
                return { end: end };
        }
        return null;
    };
    const reader = res.body.getReader();
    try {
        for (;;) {
            const { value, done } = await reader.read();
            if (value) buffered += decoder.decode(value, { stream: true });
            let nl: number;
            while ((nl = buffered.indexOf('\n')) >= 0) {
                const line = buffered.slice(0, nl);
                buffered = buffered.slice(nl + 1);
                const out = handle(line);
                if (out) return out;
            }
            if (done) break;
        }
        const out = handle(buffered);
        if (out) return out;
    } finally {
        cleanup();
        void reader.cancel().catch(() => {});
    }
    throw new Error('Go bridge subagent: the run ended without a result');
}
