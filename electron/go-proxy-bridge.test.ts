import { describe, expect, it, vi } from 'vitest';

vi.mock('./resolve-model-capabilities', () => ({
    resolveModelCapabilities: async () => ({ maxOutputTokens: 1000 }),
    resolveModelCapabilitiesFromString: async () => ({ maxOutputTokens: 1000 }),
}));
vi.mock('./network', () => ({
    networkFetch: vi.fn(),
    withStreamChunkTimeout: (s: unknown) => s,
    readWithTimeout: vi.fn(),
}));

import { jsonParseErrorMessage, markModelApiType, prepareProxyRequest, registerGoProxyBridge, sdkChatRequest, type ProxyBridgeHost } from './go-proxy-bridge';
import { getModelApiType } from './anthropic-api';

const proxy = (over: Record<string, unknown> = {}): ProxyBridgeHost => ({
    resolve: async () => ({ kind: 'proxy', options: { baseUrl: 'http://127.0.0.1:9/v1', apiKey: 'k', providerId: 'p', ...over }, google: false }),
});

describe('sdkChatRequest', () => {
    it('describes the SDK request: URL, auth, JSON body, retry count 0, default headers', async () => {
        const r = await sdkChatRequest({ baseUrl: 'http://127.0.0.1:9/v1', apiKey: 'k', headers: { 'X-Extra': 'e' } }, { model: 'm', stream: true });
        expect(r.url).toBe('http://127.0.0.1:9/v1/chat/completions');
        expect(r.body).toBe('{"model":"m","stream":true}');
        const h = Object.fromEntries(r.headers);
        expect(h.authorization).toBe('Bearer k');
        expect(h.accept).toBe('application/json');
        expect(h['content-type']).toBe('application/json');
        expect(h['x-stainless-retry-count']).toBe('0');
        expect(h['x-extra']).toBe('e');
        expect(r.maxRetries).toBe(2);
        expect(r.timeoutMs).toBe(600000);
    });
});

describe('prepareProxyRequest', () => {
    it('hands resolver replies, plugin providers and Gemini back as reply / node', async () => {
        const reply: ProxyBridgeHost = { resolve: async () => ({ kind: 'reply', status: 404, body: { error: { message: 'nope' } } }) };
        expect(await prepareProxyRequest({ route: 'responses', providerId: 'x', body: {} }, reply)).toEqual({ kind: 'reply', status: 404, body: '{"error":{"message":"nope"}}' });
        const plugin: ProxyBridgeHost = { resolve: async () => ({ kind: 'plugin', providerId: 'x' }) };
        expect((await prepareProxyRequest({ route: 'anthropic', providerId: 'x', body: {} }, plugin)).kind).toBe('node');
        const google: ProxyBridgeHost = { resolve: async () => ({ kind: 'proxy', options: { baseUrl: 'b', apiKey: 'k' }, google: true }) };
        expect(await prepareProxyRequest({ route: 'anthropic', providerId: 'x', body: {} }, google)).toEqual({ kind: 'node', reason: 'google' });
        expect((await prepareProxyRequest({ route: 'other' }, reply)).kind).toBe('node');
    });

    it('answers the zod errors as the routes do', async () => {
        const r = await prepareProxyRequest({ route: 'responses', providerId: 'p', body: { input: 5 } }, proxy());
        expect(r.kind).toBe('reply');
        if (r.kind === 'reply') {
            expect(r.status).toBe(400);
            expect(JSON.parse(r.body).error.message).toBe('Invalid request body');
        }
        const a = await prepareProxyRequest({ route: 'anthropic', providerId: 'p', body: { model: 'm' } }, proxy());
        expect(a.kind === 'reply' && JSON.parse(a.body).error.type).toBe('invalid_request_error');
    });

    it('describes a Responses request for Go', async () => {
        const r = await prepareProxyRequest({ route: 'responses', providerId: 'p', body: { model: 'm', input: 'hi', stream: true } }, proxy());
        expect(r.kind).toBe('go');
        if (r.kind !== 'go' || r.route !== 'responses') return;
        expect(r.stream).toBe(true);
        expect((r.responseObject as any).status).toBe('in_progress');
        expect(JSON.parse(r.chat.body)).toMatchObject({ model: 'm', stream: true, stream_options: { include_usage: true } });

        const rv = await prepareProxyRequest(
            { route: 'responses', providerId: 'p', body: { model: 'm', input: 'hi', stream: true, text: { verbosity: 'low' } } },
            proxy()
        );
        expect(rv.kind).toBe('go');
        if (rv.kind !== 'go' || rv.route !== 'responses') return;
        expect((rv.responseObject as { text?: unknown }).text).toEqual({ format: { type: 'text' }, verbosity: 'low' });
        expect(JSON.parse(rv.chat.body).response_format).toBeUndefined();
    });

    it('describes an Anthropic request: capped chat payload plus the Responses fallback', async () => {
        const body = { model: 'am', max_tokens: 5000, messages: [{ role: 'user', content: 'hi' }], stream: false };
        const r = await prepareProxyRequest({ route: 'anthropic', providerId: 'p', body }, proxy({ headers: { H: 'v' } }));
        expect(r.kind).toBe('go');
        if (r.kind !== 'go' || r.route !== 'anthropic') return;
        expect(r.cachedApiType).toBeNull();
        expect(JSON.parse(r.chat!.body)).toMatchObject({ model: 'am', max_completion_tokens: 1000 });
        expect(JSON.parse(r.chat!.body).stream).toBeUndefined();
        expect(r.responses.url).toBe('http://127.0.0.1:9/v1/responses');
        expect(r.responses.headers).toEqual([
            ['Content-Type', 'application/json'],
            ['Authorization', 'Bearer k'],
            ['H', 'v'],
        ]);
        expect(JSON.parse(r.responses.body)).toMatchObject({ model: 'am', max_output_tokens: 1000, stream: false });

        markModelApiType('http://127.0.0.1:9/v1', 'am', 'responses');
        expect(getModelApiType('http://127.0.0.1:9/v1', 'am')).toBe('responses');
        const cached = await prepareProxyRequest({ route: 'anthropic', providerId: 'p', body }, proxy());
        expect(cached.kind === 'go' && cached.route === 'anthropic' && cached.cachedApiType).toBe('responses');
        expect(cached.kind === 'go' && cached.route === 'anthropic' && cached.chat).toBeUndefined();
    });
});

describe('bridge ops', () => {
    it('reports V8 JSON.parse messages', () => {
        expect(jsonParseErrorMessage('{"a":1}')).toBeNull();
        expect(jsonParseErrorMessage('{oops')).toMatch(/JSON/);
    });

    it('requires the bridge credential', async () => {
        const routes: Record<string, (req: any, res: any) => unknown> = {};
        registerGoProxyBridge({ post: (p, h) => (routes[p] = h) }, proxy(), req => req.ok === true);
        expect(Object.keys(routes).sort()).toEqual(['/__alma_go/proxy/api-type', '/__alma_go/proxy/json-error', '/__alma_go/proxy/prepare']);
        let status = 0;
        const res = { status: (s: number) => ((status = s), res), end: () => res, json: vi.fn() };
        await routes['/__alma_go/proxy/json-error']({ ok: false, body: { text: 'x' } }, res);
        expect(status).toBe(403);
        await routes['/__alma_go/proxy/json-error']({ ok: true, body: { text: 'x' } }, res);
        expect(res.json).toHaveBeenCalledWith({ message: expect.stringMatching(/JSON/) });
    });
});
