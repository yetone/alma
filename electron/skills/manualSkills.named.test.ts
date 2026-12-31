import { beforeEach, describe, expect, it, vi } from 'vitest';

let rows: Array<{ id: string; message: { role: string }; metadata?: unknown; parentToolCallId?: string }> = [];
const getActivePathMessages = vi.hoisted(() => vi.fn());
vi.mock('../database-sqlite', () => ({ databaseService: { getActivePathMessages } }));

import { slashSkillIds, turnNamedSkillIds } from './manualSkills';

const names = (...ids: string[]) => ({ slashSelectedSkills: ids.map(id => ({ id, name: id })) });

describe('turnNamedSkillIds', () => {
    beforeEach(() => {
        getActivePathMessages.mockReset().mockImplementation(() => rows);
        rows = [
            { id: 'u1', message: { role: 'user' }, metadata: names('pdf') },
            { id: 'a1', message: { role: 'assistant' } },
            { id: 'u2', message: { role: 'user' }, metadata: {} },
            { id: 'a2', message: { role: 'assistant' } },
        ];
    });

    it('reads a fresh send’s own metadata, without the database', () => {
        expect(turnNamedSkillIds('t', { userMessageMetadata: names('b', 'a', 'b') })).toEqual(['b', 'a']);
        expect(turnNamedSkillIds('t', {})).toEqual([]);
        expect(turnNamedSkillIds('t', undefined)).toEqual([]);
        expect(getActivePathMessages).not.toHaveBeenCalled();
    });

    it('reads the stored message on a retry', () => {
        expect(turnNamedSkillIds('t', { retryOfMessageId: 'a1' })).toEqual(['pdf']);
        expect(turnNamedSkillIds('t', { retryOfMessageId: 'a2' })).toEqual([]);
        expect(turnNamedSkillIds('t', { regenerate: true })).toEqual([]);
    });

    it('has none for a turn somebody else started', () => {
        expect(turnNamedSkillIds('t', { source: 'cron', userMessageMetadata: names('pdf') })).toEqual([]);
    });

    it('passes over what is not a named skill', () => {
        expect(slashSkillIds({ slashSelectedSkills: [null, 'a', { id: 3 }, { id: '' }] })).toEqual([]);
    });
});
