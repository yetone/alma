import { afterEach, expect, it, vi } from 'vitest';

vi.mock('./headless/electron-shim', () => ({ app: { getVersion: () => '0.0.0', getPath: () => '/tmp' }, session: {} }));
vi.mock('./database-sqlite', () => ({ databaseService: { getSettings: () => null } }));

afterEach(() => {
    vi.unstubAllGlobals();
    vi.resetModules();
});

it('only probes the root once, without a body, credentials, redirect or nested transport retries', async () => {
    const mock = vi.fn<typeof fetch>(async () => new Response(null, { status: 503 }));
    vi.stubGlobal('fetch', mock);
    const { probeModelOrigin } = await import('./network');
    const controller = new AbortController();
    expect(await probeModelOrigin('https://model.example/v1?ignored=path', controller.signal)).toBe(503);
    expect(mock).toHaveBeenCalledTimes(1);
    const [url, init] = mock.mock.calls[0];
    expect(url).toBe('https://model.example/');
    expect(init).toMatchObject({ method: 'HEAD', credentials: 'omit', redirect: 'manual' });
    expect(init?.body).toBeUndefined();
    const headers = new Headers(init?.headers);
    for (const name of ['authorization', 'cookie', 'x-api-key', 'x-session-id']) expect(headers.has(name)).toBe(false);
});
