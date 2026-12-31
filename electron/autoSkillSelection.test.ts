import { describe, expect, it } from 'vitest';
import { AUTO_SKILL_PICK_CAP, autoPickIdsFromMetadata, mergeAutoSkillPicks } from './autoSkillSelection';

describe('mergeAutoSkillPicks', () => {
    it('keeps earlier picks in place and appends new ones below the cap', () => {
        expect(mergeAutoSkillPicks(['a', 'b'], ['c', 'a'])).toEqual(['a', 'b', 'c']);
    });

    it('keeps earlier picks when this turn has no analysis result', () => {
        expect(mergeAutoSkillPicks(['a', 'b'], [])).toEqual(['a', 'b']);
        expect(mergeAutoSkillPicks(['a', 'b'], null)).toEqual(['a', 'b']);
        expect(mergeAutoSkillPicks(['a', 'b'], undefined)).toEqual(['a', 'b']);
    });

    it('deduplicates repeated picks, keeping the first introduction position', () => {
        expect(mergeAutoSkillPicks(['a', 'b', 'a'], ['c', 'b'])).toEqual(['a', 'b', 'c']);
    });

    it('caps a long thread at the most recently introduced picks', () => {
        const earlier = Array.from({ length: AUTO_SKILL_PICK_CAP + 4 }, (_, i) => `old${i}`);
        const result = mergeAutoSkillPicks(earlier, ['new1', 'new2']);
        expect(result).toHaveLength(AUTO_SKILL_PICK_CAP);
        expect(result.slice(-2)).toEqual(['new1', 'new2']);
        expect(result[0]).toBe('old6');
        expect(result).not.toContain('old0');
    });

    it('keeps the last picks when a no-new-pick turn follows a capped thread', () => {
        const earlier = Array.from({ length: 20 }, (_, i) => `s${i}`);
        const withoutPicks = mergeAutoSkillPicks(earlier, []);
        expect(withoutPicks).toEqual(earlier.slice(-AUTO_SKILL_PICK_CAP));
        // An analysis that re-picks a skill already in the active window does
        // not reorder or evict it.
        expect(mergeAutoSkillPicks(earlier, ['s5'])).toEqual(withoutPicks);
        // An evicted skill re-picked appends at the tail and evicts the oldest
        // active one.
        expect(mergeAutoSkillPicks(earlier, ['s3'])).toEqual([...earlier.slice(-AUTO_SKILL_PICK_CAP + 1), 's3']);
    });
});

describe('autoPickIdsFromMetadata', () => {
    const enabled = [
        { id: 'alpha', name: 'alpha' },
        { id: 'beta', name: 'beta' },
        { id: 'tg', name: 'telegram' },
        { id: 'pres', name: 'Presentations' },
        { id: 'always', name: 'always', alwaysInject: true },
    ];

    it('prefers metadata.autoSkillPicks and keeps only enabled ids', () => {
        expect(
            autoPickIdsFromMetadata(
                { autoSkillPicks: ['beta', 7, 'gone'], autoSelectedSkills: ['always', 'alpha'] },
                enabled
            )
        ).toEqual(['beta']);
    });

    it('reads old metadata minus rule-appended skills', () => {
        expect(autoPickIdsFromMetadata({ autoSelectedSkills: ['tg', 'pres', 'always', 'alpha', 'beta'] }, enabled)).toEqual([
            'alpha',
            'beta',
        ]);
    });

    it('reads non-array metadata shapes as none', () => {
        expect(autoPickIdsFromMetadata({ autoSelectedSkills: { a: 1 } }, enabled)).toEqual([]);
        expect(autoPickIdsFromMetadata({ autoSelectedSkills: 'alpha' }, enabled)).toEqual([]);
        expect(autoPickIdsFromMetadata({ autoSkillPicks: 'beta', autoSelectedSkills: ['alpha'] }, enabled)).toEqual(['alpha']);
    });
});
