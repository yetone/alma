import { describe, expect, it } from 'vitest';
import { lockWhenPhoneLeaves, lockWhenPhoneLeavesIn, relockWhenPhoneLeaves, relockWhenPhoneLeavesIn } from './screen-relock';

describe('relockWhenPhoneLeaves', () => {
    it('re-locks by default', () => {
        expect(relockWhenPhoneLeaves(undefined)).toBe(true);
        expect(relockWhenPhoneLeaves({})).toBe(true);
        expect(relockWhenPhoneLeaves({ screen: {} })).toBe(true);
        expect(relockWhenPhoneLeaves({ screen: null })).toBe(true);
        expect(relockWhenPhoneLeaves({ screen: { relockWhenPhoneLeaves: true } })).toBe(true);
    });

    it('leaves the computer unlocked only when turned off', () => {
        expect(relockWhenPhoneLeaves({ screen: { relockWhenPhoneLeaves: false } })).toBe(false);
        // Not a boolean false: the safe side, locked again.
        expect(relockWhenPhoneLeaves({ screen: { relockWhenPhoneLeaves: 0 } })).toBe(true);
        expect(relockWhenPhoneLeaves({ screen: { relockWhenPhoneLeaves: 'false' } })).toBe(true);
    });

    it('reads the stored settings JSON, re-locking when it cannot', () => {
        expect(relockWhenPhoneLeavesIn(JSON.stringify({ screen: { relockWhenPhoneLeaves: false } }))).toBe(false);
        expect(relockWhenPhoneLeavesIn(JSON.stringify({ general: {} }))).toBe(true);
        expect(relockWhenPhoneLeavesIn(undefined)).toBe(true);
        expect(relockWhenPhoneLeavesIn('{not json')).toBe(true);
    });
});

describe('lockWhenPhoneLeaves', () => {
    it('is off by default', () => {
        expect(lockWhenPhoneLeaves(undefined)).toBe(false);
        expect(lockWhenPhoneLeaves({})).toBe(false);
        expect(lockWhenPhoneLeaves({ screen: {} })).toBe(false);
        expect(lockWhenPhoneLeaves({ screen: null })).toBe(false);
    });

    it('locks only when explicitly turned on', () => {
        expect(lockWhenPhoneLeaves({ screen: { lockWhenPhoneLeaves: true } })).toBe(true);
        expect(lockWhenPhoneLeaves({ screen: { lockWhenPhoneLeaves: false } })).toBe(false);
        // Not a boolean true: stays off.
        expect(lockWhenPhoneLeaves({ screen: { lockWhenPhoneLeaves: 1 } })).toBe(false);
        expect(lockWhenPhoneLeaves({ screen: { lockWhenPhoneLeaves: 'true' } })).toBe(false);
    });

    it('reads the stored settings JSON, staying off when it cannot', () => {
        expect(lockWhenPhoneLeavesIn(JSON.stringify({ screen: { lockWhenPhoneLeaves: true } }))).toBe(true);
        expect(lockWhenPhoneLeavesIn(JSON.stringify({ general: {} }))).toBe(false);
        expect(lockWhenPhoneLeavesIn(undefined)).toBe(false);
        expect(lockWhenPhoneLeavesIn('{not json')).toBe(false);
    });
});
