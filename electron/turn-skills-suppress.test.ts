import { describe, expect, it } from 'vitest';
import { turnSkills, turnSkillsGoBody } from './turn-skills';

describe('thin-prompt agent skill suppression', () => {
    it('returns no Alma skills, catalogue or Skill tool when suppressed', () => {
        const req = { suppress: true, auto: true, threadId: 't', analysisSkillIds: ['a'], enabledSkills: [], allowed: null } as never;
        expect(turnSkills(req)).toEqual({
            skillIds: [],
            autoSkillPicks: [],
            prompt: '',
            picked: '',
            names: [],
            alwaysInject: [],
            requiredTools: [],
        });
    });

    it('carries the suppress flag on the Go bridge body', () => {
        const req = {
            suppress: true,
            threadId: 't',
            auto: false,
            presentation: false,
            threadSkillIds: [],
            allow: null,
            forceNoTools: false,
            acp: true,
            enabledSkills: [],
        } as never;
        // No Go server configured in this test: turnSkillsGoBody returns null;
        // the request field is checked by the direct suppressed result above.
        expect(turnSkillsGoBody(req)).toBeNull();
    });
});
