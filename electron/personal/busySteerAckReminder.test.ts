import { describe, expect, it } from 'vitest';
import { busySteerAckReminder } from './policy';

describe('busySteerAckReminder', () => {
    it('returns empty string for blank replies', () => {
        expect(busySteerAckReminder('')).toBe('');
        expect(busySteerAckReminder('   ')).toBe('');
    });

    it('wraps the quoted acknowledgment in a system reminder', () => {
        const note = busySteerAckReminder('  我看下  ');
        expect(note).toContain('<system-reminder>');
        expect(note).toContain('</system-reminder>');
        expect(note).toContain('"我看下"');
        expect(note).toContain('Do not send another acknowledgment before calling tools');
    });
});
