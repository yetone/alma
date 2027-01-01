import { EventEmitter } from 'node:events';
import { describe, expect, it } from 'vitest';
import { buildChatCompletionPayload, createResponseParamsSchema, handleResponsesApiRequest } from './responses-api';

/** An Express response stand-in that records what was written. */
function fakeRes() {
    const res = new EventEmitter() as EventEmitter & Record<string, any>;
    res.chunks = [] as string[];
    res.writableFinished = false;
    res.setHeader = () => {};
    res.flushHeaders = () => {};
    res.write = (s: string) => {
        res.chunks.push(s);
        return true;
    };
    res.end = () => {
        res.writableFinished = true;
        res.emit('close');
    };
    res.status = () => res;
    res.json = (v: unknown) => {
        res.chunks.push(JSON.stringify(v));
        res.end();
    };
    return res;
}

function sse(events: unknown[]): Response {
    const body = events.map(e => `data: ${JSON.stringify(e)}\n\n`).join('') + 'data: [DONE]\n\n';
    return new Response(body, { headers: { 'content-type': 'text/event-stream' } });
}

const body = {
    model: 'm',
    instructions: 'sys',
    input: [
        { type: 'message', role: 'user', content: [{ type: 'input_text', text: 'run ls' }] },
        { type: 'custom_tool_call', call_id: 'call_1', name: 'exec', input: 'await tools.exec_command({cmd:"ls"})' },
        { type: 'custom_tool_call_output', call_id: 'call_1', output: 'a.txt' },
    ],
    tools: [
        { type: 'custom', name: 'exec', description: 'Run JS', format: { type: 'grammar', syntax: 'lark', definition: 'start: /.*/' } },
        { type: 'function', name: 'wait', description: 'wait', parameters: { type: 'object', properties: {} } },
        { type: 'namespace', name: 'collaboration', tools: [{ type: 'function', name: 'spawn_agent' }] },
        { type: 'web_search' },
    ],
};

describe('Responses proxy: a freeform (custom) tool', () => {
    it('goes out as a chat function with one string argument', () => {
        const parsed = createResponseParamsSchema.parse(body);
        const payload = buildChatCompletionPayload(parsed);
        const tools = payload.tools as Array<{ type: string; function: { name: string; parameters: unknown; description?: string } }>;
        expect(tools.map(t => t.function.name)).toEqual(['exec', 'wait']);
        expect(tools[0].function.parameters).toEqual({
            type: 'object',
            properties: { input: { type: 'string', description: 'The tool input, as one raw string.' } },
            required: ['input'],
        });
        expect(tools[0].function.description).toContain('Run JS');
        expect(tools[0].function.description).toContain('`input` field');

        const messages = payload.messages as Array<Record<string, any>>;
        expect(messages).toHaveLength(4);
        const call = messages[2].tool_calls[0];
        expect(call.id).toBe('call_1');
        expect(call.function.name).toBe('exec');
        expect(JSON.parse(call.function.arguments)).toEqual({ input: 'await tools.exec_command({cmd:"ls"})' });
        expect(messages[3]).toEqual({ role: 'tool', content: 'a.txt', tool_call_id: 'call_1' });
    });

    it('comes back as a custom_tool_call whose input is the raw string', async () => {
        const customFetch = (async () =>
            sse([
                { choices: [{ delta: { tool_calls: [{ id: 'call_9', function: { name: 'exec', arguments: '{"input":"line1\\n' } }] } }] },
                { choices: [{ delta: { tool_calls: [{ function: { arguments: 'line2"}' } }] } }] },
                { choices: [{ delta: {}, finish_reason: 'tool_calls' }] },
            ])) as typeof fetch;
        const res = fakeRes();
        await handleResponsesApiRequest({ body: { ...body, stream: true } } as any, res as any, { baseUrl: 'http://up/v1', apiKey: 'k', customFetch });
        const events = res.chunks
            .join('')
            .split('\n')
            .filter(l => l.startsWith('data: '))
            .map(l => JSON.parse(l.slice(6)));
        expect(events.map(e => e.type)).toEqual([
            'response.created',
            'response.in_progress',
            'response.output_item.added',
            'response.custom_tool_call_input.delta',
            'response.custom_tool_call_input.done',
            'response.output_item.done',
            'response.completed',
        ]);
        const done = events[events.length - 2].item;
        expect(done.type).toBe('custom_tool_call');
        expect(done.name).toBe('exec');
        expect(done.input).toBe('line1\nline2');
        expect(done.status).toBe('completed');
        expect(events[events.length - 1].response.output[0].input).toBe('line1\nline2');
    });
});
