import { afterEach, expect, it, vi } from 'vitest';
import type { ProviderSDKConfig } from './context';
import { providerRegistry } from './providerRegistry';

const id = 'plugin:example:relay';

async function register(headers?: Record<string, string>) {
    const config: ProviderSDKConfig = { apiKey: 'test', baseURL: 'https://example.com/v1', headers };
    await providerRegistry.register(
        'example',
        {
            id: 'relay',
            name: 'Relay',
            authType: 'none',
            isAuthenticated: async () => true,
            getModels: async () => [],
            getSDKConfig: async () => config,
        },
        {
            logger: { info: vi.fn(), warn: vi.fn(), error: vi.fn(), debug: vi.fn() },
            secrets: { get: vi.fn(), set: vi.fn(), delete: vi.fn() },
            storage: { get: vi.fn(), set: vi.fn(), delete: vi.fn(), keys: vi.fn(), clear: vi.fn() },
        }
    );
    return config;
}

afterEach(() => providerRegistry.unregister(id));

it('expands session placeholders for each chat without mutating a shared plugin config', async () => {
    const headers = { 'X-Chat': 'chat-{{ threadId }}', 'X-Session': '{{sessionId}}', Other: 'fixed' };
    const shared = await register(headers);
    const a = await providerRegistry.getSDKConfig(id, 'first');
    const b = await providerRegistry.getSDKConfig(id, 'second');
    expect(a.headers).toEqual({ 'X-Chat': 'chat-first', 'X-Session': 'first', Other: 'fixed' });
    expect(b.headers).toEqual({ 'X-Chat': 'chat-second', 'X-Session': 'second', Other: 'fixed' });
    expect(shared.headers?.['X-Chat']).toBe('chat-{{ threadId }}');
});

it('does not add a session header when the plugin did not request one', async () => {
    const config = await register({ 'X-Static': 'fixed' });
    expect(await providerRegistry.getSDKConfig(id, 'first')).toBe(config);
});

it('uses one fresh id per config outside a chat', async () => {
    await register({ A: '{{sessionId}}', B: '{{threadId}}' });
    const a = await providerRegistry.getSDKConfig(id);
    const b = await providerRegistry.getSDKConfig(id);
    expect(a.headers?.A).toMatch(/^[0-9a-f-]{36}$/);
    expect(a.headers?.B).toBe(a.headers?.A);
    expect(b.headers?.A).not.toBe(a.headers?.A);
});
