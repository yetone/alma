import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

let storedSettings: { settingsData: string } | null = null;
vi.mock('./headless/electron-shim', () => ({
    app: { getPath: () => '/tmp', isReady: () => false },
    session: { defaultSession: { resolveProxy: async () => 'DIRECT' } },
}));
vi.mock('./database-sqlite', () => ({
    databaseService: { getSettings: () => storedSettings },
}));

const { getProxyUndiciDispatcher, invalidateNetworkSettingsCache } = await import('./network');

const PROXY_ENV_KEYS = [
    'http_proxy',
    'HTTP_PROXY',
    'https_proxy',
    'HTTPS_PROXY',
    'all_proxy',
    'ALL_PROXY',
    'no_proxy',
    'NO_PROXY',
    'SOCKS_SERVER',
] as const;

describe('env proxy fallback (issue #251)', () => {
    const saved: Record<string, string | undefined> = {};

    beforeEach(() => {
        for (const k of PROXY_ENV_KEYS) {
            saved[k] = process.env[k];
            delete process.env[k];
        }
        storedSettings = null;
        invalidateNetworkSettingsCache();
    });

    afterEach(() => {
        for (const k of PROXY_ENV_KEYS) {
            if (saved[k] === undefined) delete process.env[k];
            else process.env[k] = saved[k];
        }
        storedSettings = null;
        invalidateNetworkSettingsCache();
    });

    it('returns an env proxy dispatcher when unconfigured and env proxy is set', () => {
        process.env.HTTPS_PROXY = 'http://127.0.0.1:7890';
        expect(getProxyUndiciDispatcher()).toBeDefined();

        // Object without explicit `enabled` is also treated as unconfigured.
        storedSettings = { settingsData: JSON.stringify({ network: { proxy: { bypass: 'corp.example' } } }) };
        invalidateNetworkSettingsCache();
        expect(getProxyUndiciDispatcher()).toBeDefined();
    });

    it('returns undefined when unconfigured and no env proxy is set', () => {
        expect(getProxyUndiciDispatcher()).toBeUndefined();
    });

    it('does not fall back when network.proxy.enabled is explicitly false', () => {
        process.env.HTTPS_PROXY = 'http://127.0.0.1:7890';
        storedSettings = { settingsData: JSON.stringify({ network: { proxy: { enabled: false } } }) };
        invalidateNetworkSettingsCache();
        expect(getProxyUndiciDispatcher()).toBeUndefined();
    });

    it('uses explicit manual or system proxy config without env fallback', () => {
        process.env.HTTPS_PROXY = 'http://127.0.0.1:7890';

        storedSettings = {
            settingsData: JSON.stringify({
                network: { proxy: { enabled: true, type: 'http', host: '127.0.0.1', port: 9999 } },
            }),
        };
        invalidateNetworkSettingsCache();
        const manual = getProxyUndiciDispatcher();
        expect(manual).toBeDefined();

        storedSettings = {
            settingsData: JSON.stringify({
                network: { proxy: { enabled: true, type: 'system' } },
            }),
        };
        invalidateNetworkSettingsCache();
        const sys = getProxyUndiciDispatcher();
        expect(sys).toBeDefined();
        expect(sys).not.toBe(manual);
    });
});
