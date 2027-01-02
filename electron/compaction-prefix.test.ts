import { createServer } from 'node:http';
import { once } from 'node:events';
import { createOpenAI } from '@ai-sdk/openai';
import { createOpenAICompatible } from '@ai-sdk/openai-compatible';
import { jsonSchema, streamText, type ModelMessage, type ToolSet, type UIMessage } from 'ai';
import { afterEach, expect, it, vi } from 'vitest';
import { withResponsesMessageType } from './responses-message-type';
import { wrapFetchWithRefusedParams } from './refusedParamsFallback';
import { wrapFetchWithStreamUsageFallback } from './streamUsageOption';
import { withSummaryOutputCap } from './summary-output-cap';
import { GAP_SYSTEM } from './compaction-gaps';
import { compactContext, compactModelMessages } from './context-compactor';
import { wrapFetchWithCacheControlFallback } from './cacheControlFallback';
import type { SummaryPrefix } from './compaction-prefix';

const note =
    '## Active work\n- **Original request:** keep working\n- **First next action:** verify\n## Constraints\nNone\n## Decisions\nNone\n## Context\nNone';
const id = 'gpt-6.3-astra';
const close: (() => void)[] = [];
afterEach(() => {
    for (const stop of close.splice(0)) stop();
});

async function mock(client = 'custom-chat', mode = 'ok') {
    const responses = client === 'responses';
    const raw: string[] = [];
    const controller = new AbortController();
    const server = createServer(async (req, res) => {
        let body = '';
        for await (const data of req) body += data;
        raw.push(body);
        const prefix = JSON.parse(body).tool_choice === 'none';
        if (prefix && mode === 'cancel') {
            controller.abort();
            return;
        }
        if (prefix && mode === 'refuse') {
            res.writeHead(400);
            res.end("does not support parameters: ['tool_choice']");
            return;
        }
        res.writeHead(200, { 'Content-Type': 'text/event-stream' });
        const send = (event: object) => res.write('data: ' + JSON.stringify(event) + '\n\n');
        const text = prefix && mode === 'invalid' ? 'No thanks' : note;
        if (responses) {
            const item = { type: 'message', id: 'msg_1', role: 'assistant', status: 'in_progress', content: [] };
            send({ type: 'response.output_item.added', output_index: 0, item });
            send({ type: 'response.output_text.delta', item_id: item.id, output_index: 0, content_index: 0, delta: text });
            send({ type: 'response.output_item.done', output_index: 0, item: { ...item, status: 'completed' } });
            send({
                type: 'response.completed',
                response: { id: 'resp_1', status: 'completed', usage: { input_tokens: 10, output_tokens: 5, total_tokens: 15 } },
            });
        } else {
            const call = prefix && mode === 'tool';
            const delta = call ? { tool_calls: [{ index: 0, type: 'function', id: 'bad', function: { name: 'echo', arguments: '{}' } }] } : { content: text };
            send({ id: 'test', object: 'chat.completion.chunk', created: 1, model: id, choices: [{ index: 0, delta, finish_reason: null }] });
            send({
                id: 'test',
                object: 'chat.completion.chunk',
                created: 1,
                model: id,
                choices: [{ index: 0, delta: {}, finish_reason: call ? 'tool_calls' : 'stop' }],
            });
        }
        res.end('data: [DONE]\n\n');
    });
    server.listen(0, '127.0.0.1');
    await once(server, 'listening');
    close.push(() => {
        server.closeAllConnections();
        server.close();
    });
    const address = server.address();
    if (!address || typeof address === 'string') throw new Error('no test port');
    const baseURL = 'http://127.0.0.1:' + address.port;
    const send = wrapFetchWithRefusedParams(id, fetch);
    const model = responses
        ? createOpenAI({ baseURL, apiKey: 'test', fetch: withResponsesMessageType(send) }).responses(id)
        : client === 'openai-chat'
          ? createOpenAI({ baseURL, apiKey: 'test', fetch: send }).chat(id)
          : createOpenAICompatible({
                baseURL,
                name: 'relay',
                apiKey: 'test',
                includeUsage: true,
                fetch: wrapFetchWithStreamUsageFallback(wrapFetchWithCacheControlFallback(send)),
            }).chatModel(id);
    const run = vi.fn(async () => 'must not execute');
    const tool = {
        description: 'echo',
        inputSchema: jsonSchema({ type: 'object', properties: { z: { type: 'string' }, a: { type: 'number' } } }),
        execute: run,
        onInputStart: () => {
            void run();
        },
    };
    const tools: ToolSet = { lookup: tool, deferred: tool, echo: tool };
    const messages: ModelMessage[] = [{ role: 'user', content: 'old request ' + 'words '.repeat(800) }];
    for (const toolCallId of ['one', 'two']) {
        messages.push(
            { role: 'assistant', content: [{ type: 'tool-call', toolCallId, toolName: 'echo', input: { z: '<x>', a: 1 } }] },
            {
                role: 'tool',
                content: [{ type: 'tool-result', toolCallId, toolName: 'echo', output: { type: 'text', value: 'cache_control inside ' + toolCallId } }],
            }
        );
    }
    messages.push({ role: 'user', content: 'RECENT-A' }, { role: 'assistant', content: 'recent reply' }, { role: 'user', content: 'RECENT-B' });
    const prefix: SummaryPrefix = {
        system: [{ role: 'system', content: 'stable head', providerOptions: { openaiCompatible: { cache_control: { type: 'ephemeral' } } } }],
        providerOptions: client === 'custom-chat' ? {} : { openai: { store: false, promptCacheKey: 'root' } },
        contextWindow: 100000,
        wireRatio: 1,
        threadId: 'test',
        modelId: id,
        outputLimit: 7000,
        tools,
        activeTools: ['echo', 'lookup'],
        messages,
    };
    const opts = { model, targetTokenLimit: 30000, keepRecentMessages: 2, signal: controller.signal, prefix };
    return { raw, run, prefix, opts, messages, model };
}

it.each(['custom-chat', 'openai-chat', 'responses'])('serializes the prepared prefix through the SDK, %s', async client => {
    const { raw, run, prefix, opts, messages, model } = await mock(client);
    const responses = client === 'responses';
    const normal = streamText({
        model,
        instructions: prefix.system,
        messages,
        tools: prefix.tools,
        activeTools: prefix.activeTools,
        providerOptions: prefix.providerOptions,
        maxRetries: 0,
    });
    await normal.consumeStream();
    expect(await normal.text).toContain('keep working');
    const result = await compactModelMessages(messages, 'stable head', opts);
    expect(result?.summary).toContain('keep working');
    // Control: old transcript path, with the same content, SDK and output reserve.
    await compactModelMessages(messages, 'stable head', { ...opts, prefix: undefined, model: withSummaryOutputCap(model, prefix.outputLimit) });
    expect(raw).toHaveLength(3);
    const [a, b, legacy] = raw.map(body => JSON.parse(body));
    const key = responses ? 'input' : 'messages';
    expect(legacy[key]).toHaveLength(2);
    expect(legacy.tools).toBeUndefined();
    expect(legacy.prompt_cache_key).toBeUndefined();
    expect(raw[2]).toContain('<conversation>');
    expect(raw[2]).not.toContain('RECENT-');
    expect(b.tool_choice).toBe('none');
    expect(b.max_output_tokens ?? b.max_tokens ?? b.max_completion_tokens).toBe(7000);
    expect(b.tools).toEqual(a.tools);
    expect(b.tools.map((t: { name?: string; function?: { name: string } }) => t.name ?? t.function?.name)).toEqual(['lookup', 'echo']);
    expect(b.prompt_cache_key).toBe(a.prompt_cache_key);
    expect(b.prompt_cache_key).toBe(client === 'custom-chat' ? undefined : 'root');
    expect(b[key].slice(0, -1)).toEqual(a[key].slice(0, 6));
    expect(b[key]).toHaveLength(7);
    expect(raw[1]).not.toContain('RECENT-');
    expect(JSON.stringify(b[key].at(-1))).toContain('## Active work');
    for (const part of [a.tools, ...a[key].slice(0, 6)]) {
        const bytes = JSON.stringify(part);
        expect(raw[0]).toContain(bytes);
        expect(raw[1]).toContain(bytes);
    }
    const [normalBody, preparedBody, legacyBody] = raw.map(s => Buffer.from(s));
    const common = (other: Buffer) => {
        let i = 0;
        while (i < Math.min(normalBody.length, other.length) && normalBody[i] === other[i]) i++;
        return i;
    };
    console.log('whole-body common prefix (bytes)', { legacy: common(legacyBody), prepared: common(preparedBody) });
    expect(run).not.toHaveBeenCalled();
});

it.each(['refuse', 'tool', 'invalid', 'budget', 'orphan', 'image', 'different', 'unsafe', 'edited', 'cancel'])(
    'safe fallback or cancellation: %s',
    async mode => {
        const { raw, run, prefix, opts, messages } = await mock('custom-chat', mode);
        if (mode === 'different') prefix.modelId = 'other';
        if (mode === 'unsafe') prefix.providerOptions = { relay: { tool_choice: 'required' } };
        if (mode === 'edited') prefix.messages = [{ role: 'user', content: 'superseded' }, ...messages.slice(1)];
        if (mode === 'budget') prefix.contextWindow = 7200;
        if (mode === 'orphan') messages.splice(4, 1);
        if (mode === 'image')
            messages[0] = {
                role: 'user',
                content: [
                    { type: 'text', text: 'old request' },
                    { type: 'image', image: 'https://example.invalid/image' },
                ],
            };
        const result = compactModelMessages(messages, 'stable head', opts);
        if (mode === 'cancel') {
            await expect(result).rejects.toThrow();
            expect(raw).toHaveLength(1);
        } else {
            expect((await result)?.summary).toContain('keep working');
            const attempted = ['refuse', 'tool', 'invalid'].includes(mode);
            expect(raw).toHaveLength(attempted || mode === 'image' ? 2 : 1);
            const transcript = JSON.parse(raw[attempted ? 1 : 0]);
            expect(transcript.tools).toBeUndefined();
            expect(transcript.messages[1].content).toContain('old request');
            expect(raw.join('')).not.toContain('RECENT-');
            if (mode === 'image') {
                const gap = JSON.parse(raw[1]);
                expect(gap.tools).toBeUndefined();
                expect(gap.messages[0].content).toBe(GAP_SYSTEM);
            }
        }
        expect(run).not.toHaveBeenCalled();
    }
);

it('folds a previous checkpoint once, passing only the old UI rows to the converter', async () => {
    const { raw, prefix, opts } = await mock();
    const ui = (role: 'user' | 'assistant', text: string): UIMessage => ({ role, id: text.slice(0, 10), parts: [{ type: 'text', text }] });
    const rows = [
        ui('user', '<context_summary>PREVIOUS NOTE</context_summary>'),
        ui('assistant', 'ack'),
        ui('user', 'old request ' + 'words '.repeat(800)),
        ui('assistant', 'new activity'),
        ui('user', 'RECENT-A'),
        ui('user', 'RECENT-B'),
    ];
    const result = await compactContext(rows, 'stable head', {
        ...opts,
        prefix: undefined,
        preparePrefix: async old => {
            expect(old).toEqual(rows.slice(0, 4));
            return { ...prefix, messages: old.map(m => ({ role: m.role as 'user' | 'assistant', content: (m.parts[0] as { text: string }).text })) };
        },
    });
    expect(result.success).toBe(true);
    expect(raw[0].match(/PREVIOUS NOTE/g)).toHaveLength(1);
    expect(raw[0]).toContain('Merge the subsequent messages');
    expect(raw[0]).not.toContain('RECENT-');
    expect(result.compactedMessages.slice(-2)).toEqual(rows.slice(-2));
});
