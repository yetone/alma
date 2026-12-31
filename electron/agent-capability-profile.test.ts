import { describe, expect, it } from 'vitest';
import {
    ACP_LEGACY_PROFILE,
    DSH_CAPABILITY_PROFILE,
    agentCapabilityProfileById,
    agentCapabilityProfileFor,
    isDshAgent,
    thinAgentSystemPrompt,
} from './agent-capability-profile';

describe('ACP agent capability profiles', () => {
    it('recognises DSH by command/acpCommand', () => {
        expect(isDshAgent({ command: 'dsh', args: ['--profile', 'acp'] })).toBe(true);
        expect(isDshAgent({ acpCommand: '/opt/homebrew/bin/dsh' })).toBe(true);
        expect(isDshAgent({ command: 'C:\\Users\\me\\dsh.cmd' })).toBe(true);
        expect(isDshAgent({ command: 'codex-acp' })).toBe(false);
        expect(agentCapabilityProfileFor({ command: 'dsh' }).id).toBe('dsh');
        expect(agentCapabilityProfileFor({ command: 'claude-agent-acp' })).toBe(ACP_LEGACY_PROFILE);
    });

    it('declares the DSH runtime contract', () => {
        const p = DSH_CAPABILITY_PROFILE;
        expect(p).toMatchObject({
            ownsContext: true,
            thinPrompt: true,
            reportsBilledUsage: false,
            reportsContextUsage: true,
            reportsModelCatalog: true,
            resumable: true,
            longLived: true,
            autoCompact: false,
            autoSkillAccumulation: false,
            skillInjection: false,
            memoryInjection: false,
            replay: 'thin-handoff',
            triggerIsolation: true,
            supportsNativeCompact: true,
        });
        expect(p.idleTtlMs).toBe(60 * 60_000);
    });

    it('keeps legacy ACP behaviour unchanged for other agents', () => {
        expect(ACP_LEGACY_PROFILE).toMatchObject({
            ownsContext: false,
            thinPrompt: false,
            autoCompact: true,
            replay: 'bounded',
            triggerIsolation: false,
        });
        expect(ACP_LEGACY_PROFILE.idleTtlMs).toBe(10 * 60_000);
    });

    it('applies profile-layer overrides without losing the base id', () => {
        const p = agentCapabilityProfileFor({ command: 'dsh' }, { idleTtlMs: 120 * 60_000, autoCompact: true });
        expect(p.id).toBe('dsh');
        expect(p.idleTtlMs).toBe(120 * 60_000);
        expect(p.autoCompact).toBe(true);
        expect(p.thinPrompt).toBe(true);
        expect(agentCapabilityProfileById('dsh')).toBe(DSH_CAPABILITY_PROFILE);
    });

    it('builds the thin DSH system prompt with goal/project context and discovery guidance', () => {
        const prompt = thinAgentSystemPrompt(DSH_CAPABILITY_PROFILE, { title: 'Financial sample', projectContext: 'Project focus: find latest sample.\nBoundary: read-only.' });
        expect(prompt).toContain('DeepSeek Harness running in an Alma thread "Financial sample"');
        expect(prompt).toContain('own session owns its context');
        expect(prompt).toContain('own skills, MCP tools and memory discovery');
        expect(prompt).toContain('<project_context>');
        expect(prompt).toContain('Project focus: find latest sample.');
        expect(prompt).not.toContain('<available_skills>');
        const long = thinAgentSystemPrompt(DSH_CAPABILITY_PROFILE, { projectContext: 'x'.repeat(7_000) });
        expect(long.length).toBeLessThan(4_600);
    });
});
