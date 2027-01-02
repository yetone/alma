import { describe, expect, it } from 'vitest';
import cases from '../shared/lib/plainLine.cases.json';
import { plainLine, plainOpening } from './plain-line';

describe('plain line', () => {
    for (const c of cases as { name: string; md: string; line: string; all?: boolean }[]) {
        it(c.name, () => expect((c.all ? plainLine : plainOpening)(c.md)).toBe(c.line));
    }

    it('looks at a paragraph without an end only as far as a line has room', () => {
        const got = plainOpening('**' + '字*a_ ['.repeat(200_000));
        expect(Array.from(got).length).toBeLessThanOrEqual(2000);
        expect(got.startsWith('**')).toBe(false);
    });
});
