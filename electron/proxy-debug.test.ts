import { EventEmitter } from 'node:events';
import type { Request, Response as ExpressResponse } from 'express';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { handleAnthropicApiRequest } from './anthropic-api';
import { handleResponsesApiRequest } from './responses-api';
import { logProxyBody, proxyRequestSummary } from './proxy-debug';

interface FakeRes extends EventEmitter {
    writableFinished: boolean;
    setHeader: () => void;
    flushHeaders: () => void;
    write: () => boolean;
    end: () => void;
    status: () => FakeRes;
    json: () => FakeRes;
}

function fakeRes(): FakeRes {
    const res = new EventEmitter() as FakeRes;
    res.writableFinished = false;
    res.setHeader = () => {};
    res.flushHeaders = () => {};
    res.write = () => true;
    res.end = () => {
        res.writableFinished = true;
        res.emit('close');
    };
    res.status = () => res;
    res.json = () => res;
    return res;
}

function completedStream(): Response {
    const events = [
        { choices: [{ delta: { role: 'assistant' } }] },
        { choices: [{ delta: { content: 'hello' } }] },
        { choices: [{ delta: {}, finish_reason: 'stop' }] },
    ];
    const body = events.map(e => `data: ${JSON.stringify(e)}\n\n`).join('') + 'data: [DONE]\n\n';
    return new Response(body, { headers: { 'content-type': 'text/event-stream' } });
}

function requestWith(body: unknown): Request {
    return { body } as unknown as Request;
}

describe('proxy debug logging', () => {
    afterEach(() => {
        delete process.env.ALMA_PROXY_DEBUG;
        vi.restoreAllMocks();
    });

    it('summarizes a request without touching message content', () => {
        const line = proxyRequestSummary({
            model: 'claude-sonnet-4',
            stream: true,
            messages: [{ role: 'user', content: 'TOP_SECRET_PROMPT' }],
        });
        expect(line).toBe('model=claude-sonnet-4 stream=true messages=1');
        expect(proxyRequestSummary({ model: 'm', input: [{ role: 'user' }, { role: 'assistant' }] })).toBe('model=m input=2');
        expect(proxyRequestSummary({ model: 'm', input: 'hi' })).toBe('model=m input=1');
    });

    it('logs no body by default and the preview under ALMA_PROXY_DEBUG=1', () => {
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        logProxyBody('Tag', { secret: 'TOP_SECRET_PROMPT' });
        expect(log).not.toHaveBeenCalled();
        process.env.ALMA_PROXY_DEBUG = '1';
        logProxyBody('Tag', { secret: 'TOP_SECRET_PROMPT' });
        expect(log).toHaveBeenCalledTimes(1);
        expect(String(log.mock.calls[0][1])).toContain('TOP_SECRET_PROMPT');
    });

    it('Responses proxy keeps prompt text out of default logs', async () => {
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        const request = requestWith({
            model: 'm',
            stream: true,
            input: [{ type: 'message', role: 'user', content: 'TOP_SECRET_PROMPT' }],
        });
        const customFetch = (async () => completedStream()) as unknown as typeof fetch;
        await handleResponsesApiRequest(request, fakeRes() as unknown as ExpressResponse, { baseUrl: 'http://up/v1', apiKey: 'k', customFetch });
        const written = log.mock.calls.map(args => args.map(String).join(' ')).join('\n');
        expect(written).toContain('[Responses API] Request: model=m stream=true input=1');
        expect(written).not.toContain('TOP_SECRET_PROMPT');
        expect(written).not.toContain('Input items');
    });

    it('Responses proxy dumps the body and input items when ALMA_PROXY_DEBUG=1', async () => {
        process.env.ALMA_PROXY_DEBUG = '1';
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        const request = requestWith({
            model: 'm',
            stream: true,
            input: [{ type: 'message', role: 'user', content: 'TOP_SECRET_PROMPT' }],
        });
        const customFetch = (async () => completedStream()) as unknown as typeof fetch;
        await handleResponsesApiRequest(request, fakeRes() as unknown as ExpressResponse, { baseUrl: 'http://up/v1', apiKey: 'k', customFetch });
        const written = log.mock.calls.map(args => args.map(String).join(' ')).join('\n');
        expect(written).toContain('TOP_SECRET_PROMPT');
        expect(written).toContain('Input items (1)');
    });

    it('Anthropic proxy logs metadata but not the prompt by default', async () => {
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        const errorLog = vi.spyOn(console, 'error').mockImplementation(() => {});
        const body = {
            model: 'claude-sonnet-4',
            stream: false,
            messages: [{ role: 'user', content: 'TOP_SECRET_PROMPT' }],
        };
        await handleAnthropicApiRequest(requestWith(body), fakeRes() as unknown as ExpressResponse, { baseUrl: 'http://up/v1', apiKey: 'k' });
        let written = log.mock.calls.map(args => args.map(String).join(' ')).join('\n');
        expect(written).toContain('[Anthropic API] Request: model=claude-sonnet-4 stream=false messages=1');
        expect(written).not.toContain('TOP_SECRET_PROMPT');

        process.env.ALMA_PROXY_DEBUG = '1';
        log.mockClear();
        await handleAnthropicApiRequest(requestWith(body), fakeRes() as unknown as ExpressResponse, { baseUrl: 'http://up/v1', apiKey: 'k' });
        written = log.mock.calls.map(args => args.map(String).join(' ')).join('\n');
        expect(written).toContain('TOP_SECRET_PROMPT');
        errorLog.mockRestore();
    });
});
