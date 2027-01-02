import { afterAll, describe, expect, it, vi } from 'vitest';
import * as fs from 'fs';
import * as path from 'path';

const home = await vi.hoisted(async () => {
    const nodeFs = await import('fs');
    const nodeOs = await import('os');
    const nodePath = await import('path');
    return nodeFs.mkdtempSync(nodePath.join(nodeOs.tmpdir(), 'alma-skill-manual-'));
});
vi.mock('../headless/electron-shim', () => ({ app: { getPath: () => home, getAppPath: () => home, isPackaged: false } }));
vi.mock('../database-sqlite', () => ({ databaseService: { getActivePathMessages: () => [] } }));

import { messageNamesSkill } from './manualSkills';
import { skillsManager } from './skillsManager';

function writeSkill(name: string, extra: string) {
    fs.mkdirSync(path.join(home, '.claude/skills', name), { recursive: true });
    fs.writeFileSync(path.join(home, '.claude/skills', name, 'SKILL.md'), `---\nname: ${name}\ndescription: ${name} skill\n${extra}---\nbody\n`);
}

describe('skill invocation frontmatter', () => {
    writeSkill('deploy-prod', 'disable-model-invocation: true\n');
    writeSkill('quoted', 'disable-model-invocation: "true"\n');
    writeSkill('normal', 'disable-model-invocation: false\n');
    writeSkill('plain', '');
    writeSkill('runbook', 'user-invocable: false\n');
    writeSkill('quoted-hidden', 'user-invocable: " False "\n');
    writeSkill('visible', 'user-invocable: true\n');
    afterAll(() => fs.rmSync(home, { recursive: true, force: true }));

    it('keeps user-invocable: false skills available to the model', async () => {
        const all = await skillsManager.loadSkills();
        const by = (name: string) => all.find(s => s.name === name)!;
        for (const name of ['runbook', 'quoted-hidden']) {
            expect(by(name).userInvocable).toBe(false);
            expect(by(name).enabled).toBe(true);
            expect(skillsManager.getEnabledSkills()).toContain(by(name));
            expect(skillsManager.buildSkillsContext([by(name).id])).toContain(name);
        }
        for (const name of ['plain', 'visible', 'deploy-prod']) expect(by(name).userInvocable).toBeUndefined();
    });

    it('keeps disable-model-invocation skills enabled in Settings but out of model offers (Discord: cgyy)', async () => {
        const all = await skillsManager.loadSkills();
        const by = (n: string) => all.find(s => s.name === n)!;
        expect(by('deploy-prod').manualOnly).toBe(true);
        expect(by('quoted').manualOnly).toBe(true);
        expect(by('normal').manualOnly).toBeUndefined();
        expect(by('plain').manualOnly).toBeUndefined();
        expect(by('deploy-prod').enabled).toBe(true);

        const offered = skillsManager.getEnabledSkills().map(s => s.name);
        expect(offered).toEqual(expect.arrayContaining(['normal', 'plain']));
        expect(offered).not.toContain('deploy-prod');
        expect(offered).not.toContain('quoted');
        expect(skillsManager.offerSplit().unoffered).toEqual(expect.arrayContaining([by('deploy-prod').id, by('quoted').id]));
        expect(skillsManager.buildSkillsContext([by('deploy-prod').id])).toBe('');
    });

    it('counts as named by the /skills: pick, its <name> token, or /name', () => {
        const sk = { id: 'id1', name: 'deploy-prod' };
        expect(messageNamesSkill('run it', [{ id: 'id1', name: 'deploy-prod' }], sk)).toBe(true);
        expect(messageNamesSkill('<deploy-prod> now', undefined, sk)).toBe(true);
        expect(messageNamesSkill('/deploy-prod', undefined, sk)).toBe(true);
        expect(messageNamesSkill('please /Deploy-Prod staging', undefined, sk)).toBe(true);
        expect(messageNamesSkill('/skills:deploy-prod', undefined, sk)).toBe(true);
        expect(messageNamesSkill('deploy to prod', undefined, sk)).toBe(false);
        expect(messageNamesSkill('/deploy-production', undefined, sk)).toBe(false);
        expect(messageNamesSkill('see a/deploy-prod', undefined, sk)).toBe(false);
    });
});
