import { EventEmitter } from 'node:events';
import { describe, expect, it } from 'vitest';
import { buildChatCompletionPayload, buildResponseObject, createResponseParamsSchema, handleResponsesApiRequest } from './responses-api';

interface FakeRes extends EventEmitter {
    chunks: string[];
    statusCode: number;
    writableFinished: boolean;
    setHeader: () => void;
    flushHeaders: () => void;
    write: (s: string) => boolean;
    end: () => void;
    status: (code: number) => FakeRes;
    json: (v: unknown) => void;
}

function fakeRes(): FakeRes {
    const chunks: string[] = [];
    const res = Object.assign(new EventEmitter(), {
        chunks,
        statusCode: 200,
        writableFinished: false,
        setHeader: () => {},
        flushHeaders: () => {},
        write: (s: string) => {
            chunks.push(s);
            return true;
        },
        end: () => {
            res.writableFinished = true;
            res.emit('close');
        },
        status: (code: number) => {
            res.statusCode = code;
            return res;
        },
        json: (v: unknown) => {
            chunks.push(JSON.stringify(v));
            res.end();
        },
    }) as FakeRes;
    return res;
}

describe('Responses API text.verbosity without text.format (GitHub: #1205)', () => {
    it('accepts verbosity-only, empty, and combined text configs while rejecting invalid values', () => {
        for (const text of [
            { verbosity: 'low' },
            { verbosity: 'medium' },
            { verbosity: 'high' },
            { verbosity: null },
            {},
            { format: { type: 'text' }, verbosity: 'low' },
            { format: { type: 'json_object' }, verbosity: 'high' },
        ]) {
            const parsed = createResponseParamsSchema.safeParse({ model: 'm', input: 'hi', text });
            expect(parsed.success, JSON.stringify(text)).toBe(true);
        }

        for (const text of [null, 'low', { format: null }, { verbosity: 'verbose' }, { verbosity: 1 }, { format: { type: 'xml' } }]) {
            const parsed = createResponseParamsSchema.safeParse({ model: 'm', input: 'hi', text });
            expect(parsed.success, JSON.stringify(text)).toBe(false);
        }
    });

    it('defaults responseObject.text.format to text without sending response_format to chat completions', () => {
        const parsed = createResponseParamsSchema.parse({ model: 'm', input: 'hi', text: { verbosity: 'low' } });
        const ro = buildResponseObject(parsed);
        expect(ro.text).toEqual({ format: { type: 'text' }, verbosity: 'low' });

        const payload = buildChatCompletionPayload(parsed);
        expect(payload.response_format).toBeUndefined();

        const withFormat = createResponseParamsSchema.parse({
            model: 'm',
            input: 'hi',
            text: { format: { type: 'json_object' }, verbosity: 'high' },
        });
        expect(buildResponseObject(withFormat).text).toEqual({ format: { type: 'json_object' }, verbosity: 'high' });
        expect(buildChatCompletionPayload(withFormat).response_format).toEqual({ type: 'json_object' });

        const emptyText = createResponseParamsSchema.parse({ model: 'm', input: 'hi', text: {} });
        expect(buildResponseObject(emptyText).text).toEqual({ format: { type: 'text' } });
        expect(buildChatCompletionPayload(emptyText).response_format).toBeUndefined();
    });

    it('streams a Codex text.verbosity request end-to-end without 400 validation failure', async () => {
        let upstreamBody = '';
        const customFetch = (async (_url: unknown, init?: RequestInit) => {
            upstreamBody = String(init?.body ?? '');
            const sse =
                `data: ${JSON.stringify({ choices: [{ delta: { role: 'assistant', content: 'ok' } }] })}\n\n` +
                `data: ${JSON.stringify({ choices: [{ delta: {}, finish_reason: 'stop' }] })}\n\n` +
                'data: [DONE]\n\n';
            return new Response(sse, { headers: { 'content-type': 'text/event-stream' } });
        }) as typeof fetch;

        const res = fakeRes();
        await handleResponsesApiRequest({ body: { model: 'm', input: 'hi', stream: true, text: { verbosity: 'low' } } } as never, res as never, {
            baseUrl: 'http://up/v1',
            apiKey: 'k',
            customFetch,
        });

        expect(res.statusCode).toBe(200);
        const out = res.chunks.join('');
        expect(out).toContain('response.created');
        expect(out).toContain('"text":{"format":{"type":"text"},"verbosity":"low"}');
        expect(out).toContain('response.completed');
        expect(JSON.parse(upstreamBody)).not.toHaveProperty('response_format');
    });
});
