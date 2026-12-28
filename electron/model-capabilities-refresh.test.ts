import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

/**
 * Regression: a models.dev refresh whose response headers arrive but whose
 * body then stalls (Alma launched at login just before a TUN proxy came up)
 * used to pin the inflight refresh forever, and every chat turn awaited it in
 * resolveModelCapabilities → "Thinking…" forever.
 */

const db = vi.hoisted(() => ({
    rows: [] as Array<{ id: string; capabilities: Record<string, unknown>; fetchedAt: string }>,
}));
const net = vi.hoisted(() => ({ fetch: vi.fn<(...args: unknown[]) => Promise<Response>>() }));

vi.mock('./database-sqlite', () => ({
    databaseService: {
        getAllModelCapabilitiesCache: () => db.rows,
        bulkSetModelCapabilitiesCache: () => undefined,
    },
}));
vi.mock('./network', () => ({ networkFetch: (...args: unknown[]) => net.fetch(...args) }));
vi.mock('./aihubmix-model-catalog', () => ({ getAihubmixModelMetadata: vi.fn(), getCachedAihubmixModelMetadata: vi.fn() }));

/** A fetch that delivers 200 + headers immediately, then never sends the body. */
function stallingBodyFetch() {
    return vi.fn(async () => {
        const body = new ReadableStream<Uint8Array>({
            start(controller) {
                controller.enqueue(new TextEncoder().encode('{"openai":{"id":"openai","name":"OpenAI","models":{'));
                // ...and nothing more, ever. Like networkFetch after headers, the
                // caller's abort signal is NOT wired to the body.
            },
        });
        return new Response(body, { status: 200, headers: { 'content-type': 'application/json' } });
    });
}

const modelsDevPayload = {
    openai: {
        id: 'openai',
        name: 'OpenAI',
        models: { 'gpt-test': { id: 'gpt-test', name: 'GPT Test', tool_call: true, limit: { context: 123_456, output: 8_000 } } },
    },
};

async function loadModule() {
    vi.resetModules();
    return import('./model-capabilities');
}

const HOUR = 60 * 60 * 1000;

describe('models.dev refresh never blocks the chat path', () => {
    beforeEach(() => {
        vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
        vi.setSystemTime(new Date('2026-11-09T12:00:00Z'));
        vi.spyOn(console, 'log').mockImplementation(() => undefined);
        vi.spyOn(console, 'warn').mockImplementation(() => undefined);
        vi.spyOn(console, 'error').mockImplementation(() => undefined);
    });
    afterEach(() => {
        vi.useRealTimers();
        vi.restoreAllMocks();
    });

    it('serves a stale DB cache immediately to every caller while a refresh stalls', async () => {
        db.rows = [
            { id: 'gpt-test', capabilities: { contextWindow: 200_000, functionCalling: true }, fetchedAt: new Date(Date.now() - 2 * HOUR).toISOString() },
        ];
        net.fetch = stallingBodyFetch();
        const mc = await loadModule();

        // First caller starts the background refresh; the following ones arrive
        // while it is inflight — they used to `await` it and hang forever.
        const results = await Promise.all([
            mc.getModelCapabilities('gpt-test'),
            mc.getModelCapabilities('gpt-test'),
            mc.getModelCapabilitiesWithOverrides('gpt-test', 'openai', { forApiResponse: false }),
        ]);
        for (const caps of results) expect(caps.contextWindow).toBe(200_000);
        expect(net.fetch).toHaveBeenCalledTimes(1);

        // Still stalled: another turn is still answered from the cache, no new fetch.
        await expect(mc.getModelCapabilities('gpt-test')).resolves.toMatchObject({ contextWindow: 200_000 });
        expect(net.fetch).toHaveBeenCalledTimes(1);
    });

    it('times out a refresh whose body stalls, clears inflight and backs off', async () => {
        db.rows = [];
        net.fetch = stallingBodyFetch();
        const mc = await loadModule();

        // No cache at all: the caller waits for the first refresh, but bounded.
        let settled = false;
        const first = mc.getModelCapabilities('gpt-test').then(caps => {
            settled = true;
            return caps;
        });
        await vi.advanceTimersByTimeAsync(9_000);
        expect(settled).toBe(false);
        await vi.advanceTimersByTimeAsync(1_500);
        expect(settled).toBe(true);
        await first;

        // The refresh itself gives up at its overall deadline (headers + body).
        await vi.advanceTimersByTimeAsync(25_000);
        expect(console.error).toHaveBeenCalledWith('[ModelCapabilities] Failed to fetch capabilities from API:', expect.any(Error));

        // Inflight was cleared and the failure counted: within backoff no new fetch,
        // and the caller returns at once with heuristics.
        const calls = net.fetch.mock.calls.length;
        await expect(mc.getModelCapabilities('gpt-test')).resolves.toBeDefined();
        expect(net.fetch.mock.calls.length).toBe(calls);

        // After the backoff a new refresh starts (so inflight really was cleared)
        // and this time it succeeds.
        net.fetch = vi.fn(async () => new Response(JSON.stringify(modelsDevPayload), { status: 200 }));
        await vi.advanceTimersByTimeAsync(5 * 60 * 1000);
        await expect(mc.getModelCapabilities('gpt-test')).resolves.toMatchObject({ contextWindow: 123_456 });
        expect(net.fetch).toHaveBeenCalledTimes(1);
    });

    it('dates the DB cache by its newest row, so leftover rows do not make it stale forever', async () => {
        db.rows = [
            { id: 'gpt-test', capabilities: { contextWindow: 200_000 }, fetchedAt: new Date(Date.now() - 60_000).toISOString() },
            { id: 'retired-model', capabilities: { contextWindow: 4_096 }, fetchedAt: new Date(Date.now() - 300 * 24 * HOUR).toISOString() },
        ];
        net.fetch = stallingBodyFetch();
        const mc = await loadModule();

        await expect(mc.getModelCapabilities('gpt-test')).resolves.toMatchObject({ contextWindow: 200_000 });
        expect(net.fetch).not.toHaveBeenCalled();
    });
});
