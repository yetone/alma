import http from 'node:http';
import type { AddressInfo } from 'node:net';
import { afterEach, describe, expect, it } from 'vitest';
import { jsonSchema, tool } from 'ai';
import { z } from 'zod';
import { fullOutputOf } from './tools/outputBudget';
import {
    answerGoSubagentCall,
    goSubagentError,
    goSubagentFinalResult,
    goModelAdmissionType,
    goSubagentModelFlags,
    goSubagentPreferredBlocker,
    goSubagentSession,
    goSubagentNativeTools,
    resolveGoSubagentProvider,
    runSubagentInGo,
    useGoSubagentNativeTools,
    useGoSubagents,
} from './go-subagent-bridge';

const echo = tool({
    description: 'echo',
    inputSchema: jsonSchema<{ text: string }>({ type: 'object', properties: { text: { type: 'string' } }, required: ['text'] }),
    execute: async ({ text }) => `echo:${text}`,
});

const req = {
    runId: 'r1',
    threadId: 't',
    providerId: 'p',
    modelId: 'm',
    provider: { id: 'p' },
    systemPrompt: 's',
    prompt: 'hi',
    tools: [],
    maxSteps: 3,
    compaction: false,
    progress: true,
};

type Replies = Array<Record<string, any>>;

/** A fake Go server: `script` writes the run's NDJSON, replies are collected. */
async function fakeGo(script: (res: http.ServerResponse, replies: Replies, waitReply: () => Promise<Record<string, any>>) => Promise<void>) {
    const replies: Replies = [];
    let waiters: Array<(r: Record<string, any>) => void> = [];
    const server = http.createServer((rq, rs) => {
        let body = '';
        rq.on('data', c => (body += c));
        rq.on('end', () => {
            expect(rq.headers['x-alma-go-secret']).toBe('sec');
            if (rq.url === '/__alma_go/subagent/reply') {
                const r = JSON.parse(body);
                replies.push(r);
                const w = waiters;
                waiters = [];
                w.forEach(f => f(r));
                rs.end('{}');
                return;
            }
            rs.writeHead(200, { 'Content-Type': 'application/x-ndjson' });
            void script(rs, replies, () => new Promise(resolve => waiters.push(resolve)));
        });
    });
    await new Promise<void>(r => server.listen(0, '127.0.0.1', r));
    const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
    useGoSubagents(base, 'sec', id => (id === 'p' ? { provider: { id }, providerType: 'custom' } : { blocker: 'nope' }));
    return { replies, close: () => new Promise<void>(r => server.close(() => r())) };
}

const line = (res: http.ServerResponse, ev: unknown) => res.write(JSON.stringify(ev) + '\n');

afterEach(() => useGoSubagents('', '', () => ({ blocker: 'off' })));

describe('go-subagent-bridge', () => {
    it('answers tool and validate calls, relays progress, returns the end', async () => {
        const go = await fakeGo(async (res, _replies, waitReply) => {
            line(res, { type: 'added', message: { id: 'm', parts: [] } });
            res.write('\n'); // keepalive
            line(res, { type: 'call', callId: 'c1', op: 'validate', req: { toolName: 'echo', input: { text: 'a' } } });
            const v = await waitReply();
            expect(v.result).toEqual({ success: true, value: { text: 'a' } });
            line(res, { type: 'call', callId: 'c2', op: 'tool', req: { toolName: 'echo', toolCallId: 'tc', input: { text: 'a' } } });
            const t = await waitReply();
            expect(t.result.output).toBe('echo:a');
            line(res, { type: 'delta', deltas: [{ d: 1 }] });
            line(res, { type: 'tool', name: 'echo', state: 'output-available', input: '{"text":"a"}', output: 'echo:a' });
            line(res, {
                type: 'end',
                text: 'done',
                steps: { count: 2, toolNames: ['echo'], finishReason: 'stop', responseId: 'rid', usage: { inputTokens: 3, inputTokenDetails: {} } },
                totalUsage: { inputTokens: 5 },
                finalMessage: { id: 'm', parts: [{ type: 'text', text: 'done' }] },
            });
            res.end();
        });
        const seen: string[] = [];
        const out = await runSubagentInGo(req, {
            tools: { echo },
            onAdded: () => seen.push('added'),
            onDelta: d => seen.push(`delta:${d.length}`),
            onTool: ev => seen.push(`tool:${ev.name}`),
        });
        await go.close();
        expect(seen).toEqual(['added', 'delta:1', 'tool:echo']);
        expect('end' in out && out.end.text).toBe('done');
        const fr = goSubagentFinalResult((out as any).end);
        const steps = await fr.steps;
        expect(steps).toHaveLength(2);
        expect(steps[1]).toMatchObject({ toolCalls: [{ toolName: 'echo' }], finishReason: 'stop', response: { id: 'rid' } });
        expect(await fr.totalUsage).toEqual({ inputTokens: 5 });
    });

    it('returns a fallback without an end', async () => {
        const go = await fakeGo(async res => {
            line(res, { type: 'fallback', reason: 'no model' });
            res.end();
        });
        const out = await runSubagentInGo(req, { tools: {} });
        await go.close();
        expect(out).toEqual({ fallback: 'no model' });
    });

    it('cancels the run in Go on abort and still reads its end', async () => {
        const go = await fakeGo(async (res, _r, waitReply) => {
            line(res, { type: 'added', message: { id: 'm', parts: [] } });
            const r = await waitReply();
            expect(r).toEqual({ runId: 'r1', cancel: true });
            line(res, { type: 'end', aborted: true, error: { name: 'AbortError', message: 'aborted' }, finalMessage: { id: 'm', parts: [] } });
            res.end();
        });
        const ac = new AbortController();
        const out = await runSubagentInGo(req, { tools: {}, onAdded: () => ac.abort() }, ac.signal);
        await go.close();
        expect('end' in out && out.end.aborted).toBe(true);
        expect(goSubagentError((out as any).end.error).name).toBe('AbortError');
    });

    it('reports a tool error as a string and an unknown tool as no-such-tool', async () => {
        const bad = tool({ inputSchema: jsonSchema({ type: 'object' }), execute: async () => Promise.reject(new Error('boom')) });
        expect(await answerGoSubagentCall('tool', { toolName: 'bad', input: {} }, { tools: { bad } })).toEqual({ error: 'boom', errorString: expect.stringContaining('boom'), errorKind: 'execution' });
        expect(await answerGoSubagentCall('tool', { toolName: 'x' }, { tools: {} })).toMatchObject({ errorKind: 'no-such-tool' });
        const v = (await answerGoSubagentCall(
            'validate',
            { toolName: 'strict', input: { text: 1 } },
            { tools: { strict: tool({ inputSchema: z.object({ text: z.string() }), execute: async () => '' }) } }
        )) as any;
        expect(v.success).toBe(false);
    });

    it('cleans a native result in Node and visits the rearview before each call', async () => {
        const visits: unknown[] = [];
        const read = tool({
            inputSchema: jsonSchema({ type: 'object' }),
            execute: async () => ({ content: 'x' }),
            toModelOutput: ({ output }: any) => ({ type: 'text', value: `model:${output.content}` }),
        });
        const handlers = {
            tools: { Read: read },
            visitRearview: (v: unknown) => visits.push(...(v as unknown[])),
            cleanToolResult: (name: string, result: any) => ({ ...result, content: `${name}:${result.content}:clean` }),
        };
        const answer = await answerGoSubagentCall(
            'tool-result',
            { toolName: 'Read', toolCallId: 'c1', input: {}, result: { content: 'raw' }, rearview: [{ tool: 'Grep', mark: '\u2713' }] },
            handlers
        );
        expect(answer).toEqual({ output: { content: 'Read:raw:clean' }, modelOutput: { type: 'text', value: 'model:Read:raw:clean' } });
        expect(
            await answerGoSubagentCall('tool', { toolName: 'Read', toolCallId: 'c2', input: {}, rearview: [{ tool: 'Glob', mark: '!' }] }, handlers)
        ).toMatchObject({
            output: { content: 'x' },
        });
        expect(visits).toEqual([
            { tool: 'Grep', mark: '\u2713' },
            { tool: 'Glob', mark: '!' },
        ]);
        let full: unknown;
        await answerGoSubagentCall(
            'tool-result',
            { toolName: 'Read', toolCallId: 'c3', input: {}, result: { stdout: 'a … z' }, full: { stdout: { text: 'a to z' } } },
            { ...handlers, cleanToolResult: (_name: string, result: any) => ((full = fullOutputOf(result, 'stdout')), result) }
        );
        expect(full).toEqual({ shown: 'a … z', text: 'a to z', elided: 0 });
        expect(await answerGoSubagentCall('tool-result', { toolName: 'Read', result: {} }, { tools: { Read: read } })).toMatchObject({
            errorKind: 'no-such-tool',
        });
    });

    it("answers a native Bash gate and stream in the run's context", async () => {
        const gated: string[] = [];
        const streamed: unknown[] = [];
        const handlers = {
            tools: {},
            bashGate: async (command: string, cwd: string, toolCallId: string) => {
                gated.push(`${toolCallId}:${cwd}:${command}`);
                if (command.includes('DENY')) throw new Error('[Bash Permission] Command denied by user.');
            },
            bashStream: (toolCallId: string, chunk: unknown) => void streamed.push([toolCallId, chunk]),
        };
        expect(await answerGoSubagentCall('bash', { op: 'gate', toolCallId: 'b1', command: 'rm x', cwd: '/w' }, handlers)).toEqual({ allowed: true });
        expect(await answerGoSubagentCall('bash', { op: 'gate', toolCallId: 'b2', command: 'DENY', cwd: '/w' }, handlers)).toEqual({
            error: '[Bash Permission] Command denied by user.',
        });
        expect(await answerGoSubagentCall('bash', { op: 'stream', toolCallId: 'b1', stdout: 'hi', stderr: '' }, handlers)).toEqual({});
        expect(gated).toEqual(['b1:/w:rm x', 'b2:/w:DENY']);
        expect(streamed).toEqual([['b1', { stdout: 'hi' }]]);
        const ac = new AbortController();
        ac.abort();
        expect(await answerGoSubagentCall('bash', { op: 'gate', toolCallId: 'b3', command: 'x', cwd: '/w' }, handlers, ac.signal)).toEqual({
            aborted: true,
            error: 'Generation stopped',
        });
        expect(await answerGoSubagentCall('bash', { op: 'gate', toolCallId: 'b4', command: 'x', cwd: '/w' }, { tools: {} })).toEqual({
            error: 'native bash is not available',
        });
        expect(gated).toHaveLength(2);
    });

    it('asks the server hook for native tools unless ALMA_NODE_SUBAGENT_NATIVE=1', () => {
        expect(goSubagentNativeTools({ threadId: 't' })).toBeNull();
        const cfg = { config: { root: '/w' }, allowed: () => true, safetyMode: () => 'exact', overflowDir: '/o' };
        useGoSubagentNativeTools(ctx => (ctx.threadId === 't' ? cfg : null));
        expect(goSubagentNativeTools({ threadId: 't' })).toBe(cfg);
        process.env.ALMA_NODE_SUBAGENT_NATIVE = '1';
        try {
            expect(goSubagentNativeTools({ threadId: 't' })).toBeNull();
        } finally {
            delete process.env.ALMA_NODE_SUBAGENT_NATIVE;
            useGoSubagentNativeTools(null);
        }
    });

    it('resolves the provider through the server hook', () => {
        expect(resolveGoSubagentProvider('p')).toEqual({ blocker: 'off' });
        useGoSubagents('http://x', 's', () => ({ blocker: 'plugin-provider' }));
        expect(resolveGoSubagentProvider('p')).toEqual({ blocker: 'plugin-provider' });
    });

    it('admits the provider types Go builds as both getAIModels do', () => {
        const completion = new Set(['custom', 'openai', 'anthropic']);
        for (const type of ['custom', 'openai', 'anthropic', 'deepseek', 'azure', 'openrouter', 'moonshot', 'volcengine', 'zai-coding-plan', 'kimi-coding-plan', 'ollama']) {
            expect(goModelAdmissionType(type, completion, {}), type).toBe(true);
        }
        for (const type of ['acp', 'unknown']) {
            expect(goModelAdmissionType(type, completion, {}), type).toBe(false);
        }
        // ALMA_NODE_MODEL_ADMISSION=1: only the completions bridge's types.
        expect(goModelAdmissionType('deepseek', completion, { ALMA_NODE_MODEL_ADMISSION: '1' })).toBe(false);
        expect(goModelAdmissionType('custom', completion, { ALMA_NODE_MODEL_ADMISSION: '1' })).toBe(true);
    });

    it('admits google under its own kill switch and flags the getRawAIModel build', async () => {
        const completion = new Set(['custom', 'openai', 'anthropic']);
        expect(goModelAdmissionType('google', completion, {})).toBe(true);
        expect(goModelAdmissionType('google', completion, { ALMA_NODE_GOOGLE_ADMISSION: '1' })).toBe(false);
        expect(goModelAdmissionType('google', completion, { ALMA_NODE_MODEL_ADMISSION: '1' })).toBe(false);
        expect(goModelAdmissionType('deepseek', completion, { ALMA_NODE_GOOGLE_ADMISSION: '1' })).toBe(true);
        // A preferred model is ai-model.ts's (thinkingLevel fallback); an inherited one is server.ts's.
        const none = async () => undefined;
        await expect(goSubagentModelFlags('google', 'gemini-x', true, none)).resolves.toEqual({ googleThinkingLevelFallback: true });
        await expect(goSubagentModelFlags('google', 'gemini-x', false, none)).resolves.toEqual({});
        await expect(goSubagentModelFlags('deepseek', 'd', true, none)).resolves.toEqual({});
        await expect(goSubagentModelFlags('custom', 'c', true, none)).resolves.toEqual({ customRaw: true });
        await expect(goSubagentModelFlags('custom', 'c', false, none)).resolves.toEqual({});
    });

    it('admits aihubmix under its own kill switch with the catalog answer and the builder', async () => {
        const completion = new Set(['custom', 'openai', 'anthropic']);
        expect(goModelAdmissionType('aihubmix', completion, {})).toBe(true);
        expect(goModelAdmissionType('aihubmix', completion, { ALMA_NODE_AIHUBMIX_ADMISSION: '1' })).toBe(false);
        expect(goModelAdmissionType('aihubmix', completion, { ALMA_NODE_MODEL_ADMISSION: '1' })).toBe(false);
        expect(goModelAdmissionType('google', completion, { ALMA_NODE_AIHUBMIX_ADMISSION: '1' })).toBe(true);
        const seen: string[] = [];
        const catalog = async (id: string) => {
            seen.push(id);
            return id === 'gpt-r' ? ({ id, name: id, endpoints: ['responses', 'chat_completions'], inputModalities: [], outputModalities: [], capabilities: [] } as any) : undefined;
        };
        await expect(goSubagentModelFlags('aihubmix', 'gpt-r', false, catalog)).resolves.toEqual({ aihubmixResponses: true });
        await expect(goSubagentModelFlags('aihubmix', 'gpt-r', true, catalog)).resolves.toEqual({ aihubmixResponses: true, aihubmixNoOutput128k: true });
        await expect(goSubagentModelFlags('aihubmix', 'claude-3-7-sonnet', true, catalog)).resolves.toEqual({ aihubmixNoOutput128k: true });
        await expect(goSubagentModelFlags('aihubmix', 'claude-3-7-sonnet', false, catalog)).resolves.toEqual({});
        expect(seen).toEqual(['gpt-r', 'gpt-r', 'claude-3-7-sonnet', 'claude-3-7-sonnet']);
    });

    it('admits cloudflare-ai-gateway under its own kill switch, only as getAIModel builds it', async () => {
        const completion = new Set(['custom', 'openai', 'anthropic']);
        expect(goModelAdmissionType('cloudflare-ai-gateway', completion, {})).toBe(true);
        expect(goModelAdmissionType('cloudflare-ai-gateway', completion, { ALMA_NODE_CLOUDFLARE_ADMISSION: '1' })).toBe(false);
        expect(goModelAdmissionType('cloudflare-ai-gateway', completion, { ALMA_NODE_MODEL_ADMISSION: '1' })).toBe(false);
        expect(goModelAdmissionType('aihubmix', completion, { ALMA_NODE_CLOUDFLARE_ADMISSION: '1' })).toBe(true);
        // ai-model.ts's getRawAIModel throws for it: a preferred model stays in Node.
        expect(goSubagentPreferredBlocker('cloudflare-ai-gateway', true)).toBe('raw-build:cloudflare-ai-gateway');
        expect(goSubagentPreferredBlocker('cloudflare-ai-gateway', false)).toBeUndefined();
        expect(goSubagentPreferredBlocker('google', true)).toBeUndefined();
        await expect(goSubagentModelFlags('cloudflare-ai-gateway', 'm', false, async () => undefined)).resolves.toEqual({});
    });

    it('admits opencode-go and claude-subscription under their kill switches, with the session thread an inherited model was built for', () => {
        const completion = new Set(['custom', 'openai', 'anthropic']);
        expect(goModelAdmissionType('opencode-go', completion, {})).toBe(true);
        expect(goModelAdmissionType('claude-subscription', completion, {})).toBe(true);
        expect(goModelAdmissionType('opencode-go', completion, { ALMA_NODE_OPENCODE_GO_ADMISSION: '1' })).toBe(false);
        expect(goModelAdmissionType('claude-subscription', completion, { ALMA_NODE_OPENCODE_GO_ADMISSION: '1' })).toBe(true);
        expect(goModelAdmissionType('claude-subscription', completion, { ALMA_NODE_CLAUDE_SUB_ADMISSION: '1' })).toBe(false);
        expect(goModelAdmissionType('opencode-go', completion, { ALMA_NODE_CLAUDE_SUB_ADMISSION: '1' })).toBe(true);
        expect(goModelAdmissionType('opencode-go', completion, { ALMA_NODE_MODEL_ADMISSION: '1' })).toBe(false);
        expect(goModelAdmissionType('claude-subscription', completion, { ALMA_NODE_MODEL_ADMISSION: '1' })).toBe(false);
        // getRawAIModel's claude-subscription model differs (no beta header, the SDK's base URL); opencode-go's does not.
        expect(goSubagentPreferredBlocker('claude-subscription', true)).toBe('raw-build:claude-subscription');
        expect(goSubagentPreferredBlocker('claude-subscription', false)).toBeUndefined();
        expect(goSubagentPreferredBlocker('opencode-go', true)).toBeUndefined();
        // An inherited model carries its thread; a preferred one none (opencode-go: a random session).
        expect(goSubagentSession(false, 'th-1')).toEqual({ sessionThreadId: 'th-1' });
        expect(goSubagentSession(true, 'th-1')).toEqual({});
        expect(goSubagentSession(false, undefined)).toEqual({});
    });

    it('admits copilot under its own kill switch, only as getAIModel builds it', () => {
        const completion = new Set(['custom', 'openai', 'anthropic']);
        expect(goModelAdmissionType('copilot', completion, {})).toBe(true);
        expect(goModelAdmissionType('copilot', completion, { ALMA_NODE_COPILOT_ADMISSION: '1' })).toBe(false);
        expect(goModelAdmissionType('copilot', completion, { ALMA_NODE_MODEL_ADMISSION: '1' })).toBe(false);
        expect(goModelAdmissionType('opencode-go', completion, { ALMA_NODE_COPILOT_ADMISSION: '1' })).toBe(true);
        // getRawAIModel builds it with createOpenAI and Copilot's catalog: a preferred model stays in Node.
        expect(goSubagentPreferredBlocker('copilot', true)).toBe('raw-build:copilot');
        expect(goSubagentPreferredBlocker('copilot', false)).toBeUndefined();
    });
});
