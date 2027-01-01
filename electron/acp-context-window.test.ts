import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const fetchedAt = new Date().toISOString();
const catalog = {
    'claude-opus-4-8': { vision: true, reasoning: true, contextWindow: 200_000, maxOutputTokens: 64_000 },
    'claude-haiku-4-5': { vision: true, reasoning: true, contextWindow: 200_000 },
    'claude-haiku-5-5': { vision: true, reasoning: true, contextWindow: 1_000_000 },
};

const providers: Record<string, unknown> = {};

vi.mock('./database-sqlite', () => ({
    databaseService: {
        getAllModelCapabilitiesCache: () => Object.entries(catalog).map(([id, capabilities]) => ({ id, capabilities, fetchedAt })),
        bulkSetModelCapabilitiesCache: vi.fn(),
        getProviderByIdFromDatabaseOnly: (id: string) => providers[id],
    },
}));
vi.mock('./network', () => ({ networkFetch: vi.fn() }));
vi.mock('./aihubmix-model-catalog', () => ({ getAihubmixModelMetadata: vi.fn(), getCachedAihubmixModelMetadata: vi.fn() }));
vi.mock('./plugins/providerRegistry', () => ({ providerRegistry: { isPluginProvider: () => false } }));
vi.mock('./plugin-provider-capability-overrides', () => ({ getPluginModelCapabilityOverrides: () => undefined }));

import {
    __resetAcpContextWindowCache,
    acpContextWindowKey,
    claudeCodeAutoCompactWindow,
    claudeCodeConfiguredContextWindow,
    claudeCodeSessionMeta,
    supportsClaudeUltracode,
    isClaudeCodeAcp,
    reportedWindowFromSessionUpdate,
    resolveAcpContextWindow,
    withClaudeCodeCompactWindow,
} from './acp-context-window';
import { __resetContextLimits, effectiveContextWindow, getReportedContextWindow, initContextLimits, recordReportedContextWindow } from './contextLimits';
import { resolveModelCapabilities, resolveModelCapabilitiesSync } from './resolve-model-capabilities';

let tmp: string;
const savedEnv = { ...process.env };

beforeEach(() => {
    tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'acp-ctx-'));
    process.env.CLAUDE_CONFIG_DIR = path.join(tmp, 'claude');
    delete process.env.CLAUDE_CODE_MAX_CONTEXT_TOKENS;
    delete process.env.CLAUDE_CODE_AUTO_COMPACT_WINDOW;
    __resetContextLimits();
    __resetAcpContextWindowCache();
    for (const k of Object.keys(providers)) delete providers[k];
});

afterEach(() => {
    process.env = { ...savedEnv };
    fs.rmSync(tmp, { recursive: true, force: true });
});

function writeClaudeSettings(settings: unknown) {
    fs.mkdirSync(process.env.CLAUDE_CONFIG_DIR!, { recursive: true });
    fs.writeFileSync(path.join(process.env.CLAUDE_CONFIG_DIR!, 'settings.json'), JSON.stringify(settings));
}

describe('reported window from ACP usage_update', () => {
    it('takes size only from the end-of-turn update (the one carrying cost)', () => {
        expect(reportedWindowFromSessionUpdate({ sessionUpdate: 'usage_update', used: 1200, size: 265_000, cost: { amount: 0.1, currency: 'USD' } })).toBe(
            265_000
        );
        // Mid-stream updates may still hold the agent's 200K placeholder.
        expect(reportedWindowFromSessionUpdate({ sessionUpdate: 'usage_update', used: 1200, size: 200_000 })).toBeNull();
        expect(reportedWindowFromSessionUpdate({ sessionUpdate: 'agent_message_chunk', size: 265_000, cost: {} })).toBeNull();
        expect(reportedWindowFromSessionUpdate({ sessionUpdate: 'usage_update', size: 50_000_000, cost: {} })).toBeNull();
        expect(reportedWindowFromSessionUpdate(undefined)).toBeNull();
    });

    it('takes a costless size from an agent other than Claude Code (pi-acp on a free model)', () => {
        const free = { sessionUpdate: 'usage_update', used: 140_000, size: 1_048_576 };
        expect(reportedWindowFromSessionUpdate(free)).toBeNull();
        expect(reportedWindowFromSessionUpdate(free, false)).toBe(1_048_576);
        expect(reportedWindowFromSessionUpdate({ ...free, size: 50_000_000 }, false)).toBeNull();
        expect(reportedWindowFromSessionUpdate({ sessionUpdate: 'agent_message_chunk', size: 1_048_576 }, false)).toBeNull();
    });

    it('persists reports across restarts', () => {
        initContextLimits(tmp);
        recordReportedContextWindow('p:default', 265_000);
        __resetContextLimits();
        expect(getReportedContextWindow('p:default')).toBeUndefined();
        initContextLimits(tmp);
        expect(getReportedContextWindow('p:default')).toBe(265_000);
    });
});

describe('Claude Code configured window', () => {
    it('reads CLAUDE_CODE_MAX_CONTEXT_TOKENS from settings.json env, environment first', () => {
        expect(claudeCodeConfiguredContextWindow()).toBeUndefined();
        writeClaudeSettings({ env: { ANTHROPIC_MODEL: 'my-gateway-model', CLAUDE_CODE_MAX_CONTEXT_TOKENS: '265000' } });
        expect(claudeCodeConfiguredContextWindow()).toBe(265_000);
        expect(claudeCodeConfiguredContextWindow({ ...process.env, CLAUDE_CODE_MAX_CONTEXT_TOKENS: '300000' })).toBe(300_000);
    });

    it('falls back to CLAUDE_CODE_AUTO_COMPACT_WINDOW and ignores garbage', () => {
        writeClaudeSettings({ env: { CLAUDE_CODE_MAX_CONTEXT_TOKENS: 'lots', CLAUDE_CODE_AUTO_COMPACT_WINDOW: 256000 } });
        expect(claudeCodeConfiguredContextWindow()).toBe(256_000);
    });

    it('recognises the Claude Code agent', () => {
        expect(isClaudeCodeAcp('claude-code-acp')).toBe(true);
        expect(isClaudeCodeAcp('npx', ['-y', '@zed-industries/claude-agent-acp'])).toBe(true);
        expect(isClaudeCodeAcp('codex-acp')).toBe(false);
    });
});

describe('Claude Code auto-compact window', () => {
    it('reads modelSettings.<model>, then the top-level autoCompactWindow; the variable beats both', () => {
        expect(claudeCodeAutoCompactWindow('opus[1m]')).toBeUndefined();
        writeClaudeSettings({ autoCompactWindow: 500_000, modelSettings: { opus: { autoCompactWindow: 400_000 }, sonnet: { autoCompactWindow: 'auto' } } });
        expect(claudeCodeAutoCompactWindow('opus[1m]')).toBe(400_000);
        expect(claudeCodeAutoCompactWindow('Opus')).toBe(400_000);
        expect(claudeCodeAutoCompactWindow('sonnet')).toBe(500_000);
        expect(claudeCodeAutoCompactWindow('default')).toBe(500_000);
        expect(claudeCodeAutoCompactWindow('opus', { ...process.env, CLAUDE_CODE_AUTO_COMPACT_WINDOW: '300000' })).toBe(300_000);
        __resetAcpContextWindowCache();
        writeClaudeSettings({ env: { CLAUDE_CODE_AUTO_COMPACT_WINDOW: '250000' }, autoCompactWindow: 500_000 });
        expect(claudeCodeAutoCompactWindow('opus')).toBe(250_000);
    });
});

describe('resolveAcpContextWindow order', () => {
    const base = { providerId: 'cc', modelId: 'default', isClaudeCode: true };

    it('user override > agent report > [1m] > catalog > Claude Code config', () => {
        writeClaudeSettings({ env: { CLAUDE_CODE_MAX_CONTEXT_TOKENS: '265000' } });
        expect(resolveAcpContextWindow(base)).toBe(265_000);
        expect(resolveAcpContextWindow({ ...base, declared: 200_000 })).toBe(200_000);
        expect(resolveAcpContextWindow({ ...base, modelId: 'opus[1m]', declared: 200_000 })).toBe(1_000_000);
        expect(resolveAcpContextWindow({ ...base, description: 'Opus 4.8 with 1M context', declared: 200_000 })).toBe(1_000_000);
        recordReportedContextWindow(acpContextWindowKey('cc', 'default'), 272_000);
        expect(resolveAcpContextWindow({ ...base, declared: 200_000 })).toBe(272_000);
        expect(resolveAcpContextWindow({ ...base, declared: 200_000, userOverride: 150_000 })).toBe(150_000);
    });

    it('never reads Claude Code config for another agent', () => {
        writeClaudeSettings({ env: { CLAUDE_CODE_MAX_CONTEXT_TOKENS: '265000' } });
        expect(resolveAcpContextWindow({ ...base, isClaudeCode: false })).toBeUndefined();
    });
});

describe('resolveModelCapabilities for a Claude Code ACP provider', () => {
    const custom = {
        id: 'default',
        name: 'Default',
        description: 'Use the default model (currently my-gateway-model)',
        capabilities: { streaming: true, functionCalling: true },
    };

    beforeEach(() => {
        providers.cc = { id: 'cc', type: 'acp', acpCommand: 'claude-code-acp', availableModels: [custom] };
    });

    it('was 128K for a custom model; now uses the Claude Code configured window', async () => {
        expect(effectiveContextWindow('default', (await resolveModelCapabilities('cc', 'default')).contextWindow)).toBe(128_000);
        writeClaudeSettings({ env: { CLAUDE_CODE_MAX_CONTEXT_TOKENS: '265000' } });
        const caps = await resolveModelCapabilities('cc', 'default');
        expect(caps.contextWindow).toBe(265_000);
        expect(effectiveContextWindow('default', caps.contextWindow)).toBe(265_000);
        expect(resolveModelCapabilitiesSync('cc', 'default').contextWindow).toBe(265_000);
    });

    it('prefers what the agent reported, and the user override over both', async () => {
        recordReportedContextWindow(acpContextWindowKey('cc', 'default'), 265_000);
        expect((await resolveModelCapabilities('cc', 'default')).contextWindow).toBe(265_000);
        providers.cc = { ...(providers.cc as object), availableModels: [{ ...custom, capabilityOverrides: { contextWindow: 180_000 } }] };
        expect((await resolveModelCapabilities('cc', 'default')).contextWindow).toBe(180_000);
    });

    it('a stored opus[1m] entry with the catalog 200K becomes 1M', async () => {
        providers.cc = {
            id: 'cc',
            type: 'acp',
            acpCommand: 'claude-code-acp',
            availableModels: [{ id: 'opus[1m]', name: 'Opus (1M context)', capabilities: { streaming: true, contextWindow: 200_000 } }],
        };
        expect((await resolveModelCapabilities('cc', 'opus[1m]')).contextWindow).toBe(1_000_000);
    });

    // Discord (Kotori0629): `haiku` was stored with Haiku 4.5's 200K from a list
    // fetched under the adapter's bundled Claude Code; the user's own Claude Code
    // names it "Haiku 5.5" (1M) and leaves the version out of the description.
    it('takes the window of the model the row names now, not the stale stored one', async () => {
        providers.cc = {
            id: 'cc',
            type: 'acp',
            acpCommand: 'claude-code-acp',
            availableModels: [{ id: 'haiku', name: 'Haiku 5.5', description: 'Fastest for quick answers', capabilities: { streaming: true, contextWindow: 200_000 } }],
        };
        expect((await resolveModelCapabilities('cc', 'haiku')).contextWindow).toBe(1_000_000);
        recordReportedContextWindow(acpContextWindowKey('cc', 'haiku'), 200_000);
        expect((await resolveModelCapabilities('cc', 'haiku')).contextWindow).toBe(200_000);
    });

    it('keeps the stored window for another agent', async () => {
        providers.cx = {
            id: 'cx',
            type: 'acp',
            acpCommand: 'codex-acp',
            availableModels: [{ id: 'haiku', name: 'Haiku 5.5', capabilities: { streaming: true, contextWindow: 200_000 } }],
        };
        expect((await resolveModelCapabilities('cx', 'haiku')).contextWindow).toBe(200_000);
    });
});

// The Context Window a user set on a Claude Code model reaches the agent as
// CLAUDE_CODE_AUTO_COMPACT_WINDOW (Discord: xiaoyumuxi).
describe('withClaudeCodeCompactWindow', () => {
    it('hands the override to Claude Code and leaves everything else', () => {
        expect(withClaudeCodeCompactWindow(undefined, true, 200000)).toEqual({ CLAUDE_CODE_AUTO_COMPACT_WINDOW: '200000' });
        expect(withClaudeCodeCompactWindow({ ANTHROPIC_API_KEY: 'k' }, true, 150000)).toEqual({ ANTHROPIC_API_KEY: 'k', CLAUDE_CODE_AUTO_COMPACT_WINDOW: '150000' });
        expect(withClaudeCodeCompactWindow(undefined, true, undefined)).toBeUndefined();
        expect(withClaudeCodeCompactWindow(undefined, false, 200000)).toBeUndefined();
        expect(withClaudeCodeCompactWindow({ CLAUDE_CODE_AUTO_COMPACT_WINDOW: '300000' }, true, 200000)).toEqual({ CLAUDE_CODE_AUTO_COMPACT_WINDOW: '300000' });
    });
});

// …and in its session's own settings, which come after the user's
// settings.json: a window in its `env` block beat the variable
// (Discord: xiaoyumuxi). Go: TestClaudeCodeSessionMeta.
describe('claudeCodeSessionMeta', () => {
    it('only offers workflow mode on Claude Code with effort options', () => {
        expect(supportsClaudeUltracode('claude-code-acp', ['xhigh'])).toBe(true);
        expect(supportsClaudeUltracode('acp-extension-claude', ['high'])).toBe(false);
        expect(supportsClaudeUltracode('claude-agent-acp', ['xhigh'])).toBe(true);
        expect(claudeCodeSessionMeta(true, undefined, undefined, true, 'max')).toEqual({
            claudeCode: { options: { effort: 'max', settings: { ultracode: true } } },
        });
        expect(supportsClaudeUltracode('codex-acp', ['xhigh'])).toBe(false);
        expect(claudeCodeSessionMeta(false, undefined, undefined, true)).toBeUndefined();
        expect(claudeCodeSessionMeta(true, undefined, undefined, true)).toEqual({
            claudeCode: { options: { settings: { ultracode: true } } },
        });
        expect(claudeCodeSessionMeta(true, 200_000, '{"availableModels":["opus"]}', true)).toEqual({
            claudeCode: { options: { settings: {
                availableModels: ['opus'], ultracode: true, autoCompactEnabled: true,
                env: { CLAUDE_CODE_AUTO_COMPACT_WINDOW: '200000' },
            } } },
        });
    });

    const env = { CLAUDE_CODE_AUTO_COMPACT_WINDOW: '200000' };
    it('holds the window, with what CLAUDE_MODEL_CONFIG carries', () => {
        expect(claudeCodeSessionMeta(true, 200_000)).toEqual({ claudeCode: { options: { settings: { autoCompactEnabled: true, env } } } });
        const config = JSON.stringify({ availableModels: ['opus'], modelOverrides: { opus: 'x' }, other: 1 });
        expect(JSON.stringify(claudeCodeSessionMeta(true, 200_000, config))).toBe(
            JSON.stringify({
                claudeCode: { options: { settings: { modelOverrides: { opus: 'x' }, availableModels: ['opus'], autoCompactEnabled: true, env } } },
            })
        );
        expect(claudeCodeSessionMeta(true, 200_000, '{')).toEqual({ claudeCode: { options: { settings: { autoCompactEnabled: true, env } } } });
    });
    it('is nothing without a window, or for another agent', () => {
        expect(claudeCodeSessionMeta(true, undefined)).toBeUndefined();
        expect(claudeCodeSessionMeta(false, 200_000)).toBeUndefined();
    });
});
