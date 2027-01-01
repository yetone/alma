import { describe, it, expect } from 'vitest';
import {
    activeRoleForAgent,
    buildManagedAgentCatalog,
    createDefaultManagedAgentsSettings,
    getManagedAgentById,
    normalizeAgentId,
    normalizeManagedAgentsSettings,
    normalizeSubagentMaxSteps,
    dropSubagentTools,
    resolveTaskModel,
} from './managedAgents';

describe('normalizeAgentId', () => {
    it('keeps the ASCII part of a mixed CJK/ASCII name (the 0.0.990 bug report shape)', () => {
        expect(normalizeAgentId('中文代理引用测试 D039-URI-REPRO', 'fallback')).toBe('d039-uri-repro');
    });

    it('gives a pure-CJK name a stable content-hashed id, not a positional fallback', () => {
        const first = normalizeAgentId('中文代理', 'custom-agent-1');
        const again = normalizeAgentId('中文代理', 'custom-agent-99');
        expect(first).toMatch(/^agent-[a-z0-9]+$/);
        expect(again).toBe(first);
        expect(normalizeAgentId('另一个代理', 'x')).not.toBe(first);
    });

    it('is idempotent over its own output', () => {
        const id = normalizeAgentId('中文代理引用测试 D039-URI-REPRO', 'x');
        expect(normalizeAgentId(id, 'y')).toBe(id);
        const hashed = normalizeAgentId('纯中文', 'x');
        expect(normalizeAgentId(hashed, 'y')).toBe(hashed);
    });

    it('uses the fallback only for genuinely empty input', () => {
        expect(normalizeAgentId('', 'fb')).toBe('fb');
        expect(normalizeAgentId('   ', 'fb')).toBe('fb');
    });
});

describe('getManagedAgentById', () => {
    const settings = normalizeManagedAgentsSettings({
        enabled: true,
        allowSubagentDelegation: true,
        profiles: [{ id: '中文代理引用测试-d039-uri-repro', name: '中文代理引用测试 D039-URI-REPRO', prompt: 'p' }],
    });

    it('normalization stores the canonical ASCII id', () => {
        expect(settings.profiles.some(p => p.id === 'd039-uri-repro')).toBe(true);
    });

    it('resolves the canonical id exactly', () => {
        expect(getManagedAgentById(settings, 'd039-uri-repro')?.name).toBe('中文代理引用测试 D039-URI-REPRO');
    });

    it('forgivingly resolves the un-normalized id old CLI output echoed', () => {
        expect(getManagedAgentById(settings, '中文代理引用测试-d039-uri-repro')?.id).toBe('d039-uri-repro');
    });

    it('returns undefined for unknown ids', () => {
        expect(getManagedAgentById(settings, 'nope-not-here')).toBeUndefined();
    });
});

describe('normalizeManagedAgentsSettings id collisions', () => {
    it('suffixes profiles whose names collapse to the same canonical id', () => {
        const settings = normalizeManagedAgentsSettings({
            profiles: [
                { id: '甲 report-bot', name: '甲 report-bot', prompt: 'a' },
                { id: '乙 report-bot', name: '乙 report-bot', prompt: 'b' },
            ],
        });
        const ids = settings.profiles.map(p => p.id);
        expect(ids).toContain('report-bot');
        expect(ids).toContain('report-bot-2');
    });
});

describe('subagents', () => {
    it('defaults to on and keeps an explicit off', () => {
        expect(normalizeManagedAgentsSettings(null).subagents).toBe(true);
        expect(normalizeManagedAgentsSettings({ subagents: false }).subagents).toBe(false);
        expect(normalizeManagedAgentsSettings({ subagents: 'no' as never }).subagents).toBe(true);
    });

    it('takes the Task tool away when off, and only then', () => {
        const tools = { Task: 1, TaskOutput: 2, Bash: 3 };
        expect(dropSubagentTools(tools, true)).toBe(tools);
        expect(Object.keys(dropSubagentTools(tools, false))).toEqual(['TaskOutput', 'Bash']);
        expect(tools).toHaveProperty('Task');
    });
});

describe('subagentFastMode', () => {
    it('defaults to following the chat and keeps only known pins', () => {
        expect(normalizeManagedAgentsSettings(null).subagentFastMode).toBe('inherit');
        expect(normalizeManagedAgentsSettings({ subagentFastMode: 'off' }).subagentFastMode).toBe('off');
        expect(normalizeManagedAgentsSettings({ subagentFastMode: 'on' }).subagentFastMode).toBe('on');
        expect(normalizeManagedAgentsSettings({ subagentFastMode: 'turbo' as never }).subagentFastMode).toBe('inherit');
    });
});

describe('subagentMaxSteps', () => {
    it('defaults to 100 and keeps a whole number within 10–500 (Discord: Sloan)', () => {
        expect(normalizeManagedAgentsSettings(null).subagentMaxSteps).toBe(100);
        expect(normalizeManagedAgentsSettings({ subagentMaxSteps: 200 }).subagentMaxSteps).toBe(200);
        expect(normalizeManagedAgentsSettings({ subagentMaxSteps: '250' as never }).subagentMaxSteps).toBe(250);
        expect(normalizeManagedAgentsSettings({ subagentMaxSteps: 3 }).subagentMaxSteps).toBe(10);
        expect(normalizeManagedAgentsSettings({ subagentMaxSteps: 9000 }).subagentMaxSteps).toBe(500);
        expect(normalizeManagedAgentsSettings({ subagentMaxSteps: 120.5 }).subagentMaxSteps).toBe(121);
        expect(normalizeManagedAgentsSettings({ subagentMaxSteps: 'lots' as never }).subagentMaxSteps).toBe(100);
        expect(normalizeSubagentMaxSteps(undefined)).toBeUndefined();
        expect(normalizeSubagentMaxSteps(Number.NaN)).toBeUndefined();
    });
});

describe('per-agent fastMode', () => {
    const developerFast = (fastMode: unknown) =>
        normalizeManagedAgentsSettings({ profiles: [{ id: 'developer', fastMode } as never] }).profiles.find(p => p.id === 'developer')?.fastMode;

    it('keeps an on/off pin on a profile and drops anything else to the default', () => {
        expect(developerFast('on')).toBe('on');
        expect(developerFast('off')).toBe('off');
        expect(developerFast('inherit')).toBeUndefined();
        expect(developerFast('turbo')).toBeUndefined();
        expect(developerFast(undefined)).toBeUndefined();
    });
});

describe('resolveTaskModel', () => {
    it("keeps the agent's pinned model over one the caller guessed (Discord: pinned developer ran on gpt-5.1)", () => {
        expect(resolveTaskModel('gpt-5.1', 'openai:gpt-6.1-sol')).toEqual({ model: 'openai:gpt-6.1-sol', fromCaller: false });
        expect(resolveTaskModel(undefined, 'openai:gpt-6.1-sol')).toEqual({ model: 'openai:gpt-6.1-sol', fromCaller: false });
    });

    it('uses the requested model only when nothing is pinned', () => {
        expect(resolveTaskModel('openai:gpt-5.1', undefined)).toEqual({ model: 'openai:gpt-5.1', fromCaller: true });
        expect(resolveTaskModel('openai:gpt-5.1', '  ')).toEqual({ model: 'openai:gpt-5.1', fromCaller: true });
        expect(resolveTaskModel(undefined, undefined)).toEqual({ model: undefined, fromCaller: false });
        expect(resolveTaskModel('', '')).toEqual({ model: undefined, fromCaller: false });
    });
});

describe('role models', () => {
    const on = { model: ' p:m ', enabled: true, provider: 'd' };
    // What a settings file may hold, whatever its shape.
    const normalize = (roleModels: unknown) => normalizeManagedAgentsSettings({ roleModels } as Parameters<typeof normalizeManagedAgentsSettings>[0]);

    it('leaves settings without a role as they were', () => {
        for (const roleModels of [undefined, null, {}, [], { review: null, research: { enabled: true }, other: on }]) {
            expect(normalize(roleModels)).toEqual(normalizeManagedAgentsSettings({}));
        }
        expect('roleModels' in createDefaultManagedAgentsSettings()).toBe(false);
    });

    it('is on only when switched on, for its own agent', () => {
        const s = normalize({ review: on, implement: { model: 'p:m', enabled: 'yes' } });
        expect(s.roleModels).toEqual({ implement: { model: 'p:m', enabled: false, provider: '' }, review: { model: 'p:m', enabled: true, provider: 'd' } });
        expect(activeRoleForAgent(s, 'evaluator')).toBe('review');
        expect(activeRoleForAgent(s, 'Evaluator')).toBe('review');
        expect(activeRoleForAgent(s, 'developer')).toBeUndefined();
        expect(activeRoleForAgent(s, 'designer')).toBeUndefined();
        expect(normalizeManagedAgentsSettings(s)).toEqual(s);
    });

    it('lists the advisor only while its role is on', () => {
        const plain = buildManagedAgentCatalog(normalizeManagedAgentsSettings({}));
        expect(plain).not.toContain('independent-advisor');
        const advised = buildManagedAgentCatalog(normalizeManagedAgentsSettings({ roleModels: { advise: on } }));
        expect(advised).toContain('- independent-advisor: Independent Advisor');
    });
});
