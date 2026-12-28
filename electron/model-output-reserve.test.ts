import { beforeEach, describe, expect, it, vi } from 'vitest';

const state = vi.hoisted(() => ({
    provider: null as {
        id: string;
        type: string;
        availableModels?: Array<{ id: string; capabilityOverrides?: { maxOutputTokens?: number } }>;
    } | null,
    plugin: false,
    sdkType: 'openai' as string | null,
    opencodeFormat: 'openai-chat' as 'anthropic' | 'openai-chat',
}));

vi.mock('./database-sqlite', () => ({
    databaseService: {
        getProviderByIdFromDatabaseOnly: (id: string) => (state.provider && state.provider.id === id ? state.provider : null),
    },
}));
vi.mock('./plugins/providerRegistry', () => ({
    providerRegistry: {
        isPluginProvider: (id: string) => state.plugin && id.startsWith('plugin:'),
        getSDKType: () => state.sdkType,
    },
}));
vi.mock('./opencode-go-provider', () => ({
    getOpenCodeGoModelApiFormat: () => state.opencodeFormat,
}));

import { resolveModelOutputReserve } from './model-output-reserve';

beforeEach(() => {
    state.provider = null;
    state.plugin = false;
    state.sdkType = 'openai';
    state.opencodeFormat = 'openai-chat';
});

describe('resolveModelOutputReserve', () => {
    it('reserves the capability max_tokens for a provider that requires it', () => {
        state.provider = { id: 'anthropic', type: 'anthropic', availableModels: [{ id: 'claude-opus-5' }] };
        expect(resolveModelOutputReserve('anthropic:claude-opus-5', 128_000)).toEqual({ reserve: 128_000, explicit: true });
    });

    it('does not reserve a capability max_tokens that is not sent', () => {
        state.provider = { id: 'openai', type: 'openai', availableModels: [{ id: 'gpt-5.2' }] };
        expect(resolveModelOutputReserve('openai:gpt-5.2', 128_000)).toEqual({ reserve: 0, explicit: false });
    });

    it('reserves a user Max Output Tokens override', () => {
        state.provider = {
            id: 'magpie',
            type: 'custom',
            availableModels: [{ id: 'workbuddy-ai/deepseek-v4.1-flash', capabilityOverrides: { maxOutputTokens: 393_216 } }],
        };
        expect(resolveModelOutputReserve('magpie:workbuddy-ai/deepseek-v4.1-flash', 393_216)).toEqual({ reserve: 393_216, explicit: true });
    });

    it('treats an opencode-go anthropic-format model as requiring max_tokens', () => {
        state.provider = { id: 'oc', type: 'opencode-go', availableModels: [{ id: 'claude-opus-5' }] };
        state.opencodeFormat = 'anthropic';
        expect(resolveModelOutputReserve('oc:claude-opus-5', 64_000)).toEqual({ reserve: 64_000, explicit: true });
    });

    it('does not reserve for a plugin provider (its turn sends no max_tokens here)', () => {
        state.plugin = true;
        state.sdkType = 'anthropic';
        expect(resolveModelOutputReserve('plugin:p:local:claude-opus-5', 128_000)).toEqual({ reserve: 0, explicit: false });
    });

    it('omits max_tokens for Copilot GPT models even with an override', () => {
        state.provider = {
            id: 'copilot',
            type: 'copilot',
            availableModels: [{ id: 'gpt-5', capabilityOverrides: { maxOutputTokens: 64_000 } }],
        };
        expect(resolveModelOutputReserve('copilot:gpt-5', 64_000)).toEqual({ reserve: 0, explicit: false });
    });

    it('returns no reserve for an unknown provider or unparseable model', () => {
        expect(resolveModelOutputReserve('missing:model', 128_000)).toEqual({ reserve: 0, explicit: false });
        expect(resolveModelOutputReserve('', 128_000)).toEqual({ reserve: 0, explicit: false });
        expect(resolveModelOutputReserve(null, 128_000)).toEqual({ reserve: 0, explicit: false });
    });
});
