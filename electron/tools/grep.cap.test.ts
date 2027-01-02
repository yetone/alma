import { describe, expect, it } from 'vitest';
import { GREP_MAX_BYTES, buildPosixGrepFallback, grepCut } from './grep';

// head_limit caps the whole answer and no answer passes GREP_MAX_BYTES (Discord: tangcuyu: 432 MB once).
// native.go TestGrepCut checks the same cases.
describe('grepCut', () => {
    it('keeps the first maxLines lines', () => {
        const cut = (s: string, n: number) => {
            const r = grepCut(Buffer.from(s), n);
            return [r.out.toString(), r.cut];
        };
        expect(cut('a\nb\nc\n', 0)).toEqual(['a\nb\nc\n', false]);
        expect(cut('a\nb\nc\n', 2)).toEqual(['a\nb\n', true]);
        expect(cut('a\nb\nc\n', 3)).toEqual(['a\nb\nc\n', false]);
        expect(cut('a\nb\nc', 5)).toEqual(['a\nb\nc', false]);
    });
    it('stops at GREP_MAX_BYTES on a line end, or a character start', () => {
        const line = 'x'.repeat(1000) + '\n';
        const r = grepCut(Buffer.from(line.repeat(200)), 0);
        expect(r.cut).toBe(true);
        expect(r.out.length).toBeLessThanOrEqual(GREP_MAX_BYTES);
        expect(r.out.length % line.length).toBe(0);
        const long = 'é'.repeat(GREP_MAX_BYTES);
        const l = grepCut(Buffer.from(long), 0);
        expect(l.cut).toBe(true);
        expect(l.out.length % 2).toBe(0);
        expect(long.startsWith(l.out.toString())).toBe(true);
    });
});

describe('buildPosixGrepFallback', () => {
    it('passes -e and -- so leading-dash patterns and targets are not parsed as flags', () => {
        const cmd = buildPosixGrepFallback({
            output_mode: 'content',
            pattern: '--flag|--other',
            searchTarget: '-file.txt',
            hasType: false,
            multiline: false,
        });
        expect(cmd).toBe(
            "grep '-r' '-E' '--exclude-dir=.git' '-n' '-e' '--flag|--other' '--' '-file.txt'",
        );
    });
});
