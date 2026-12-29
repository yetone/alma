import { describe, expect, it } from 'vitest';
import { extractFilePaths, stripPathPunctuation } from './file-paths';

describe('extractFilePaths', () => {
    it('finds plain absolute paths', () => {
        expect(extractFilePaths('saved to /tmp/out/report.pdf for review')).toEqual(['/tmp/out/report.pdf']);
    });

    it('finds paths with spaces up to the extension', () => {
        const text = 'see /Users/me/Library/Application Support/alma/workspaces/default/report.pdf please';
        expect(extractFilePaths(text)).toEqual([
            '/Users/me/Library/Application Support/alma/workspaces/default/report.pdf',
        ]);
    });

    it('finds paths with CJK segments and spaces', () => {
        const text = 'done: /Users/me/Library/Application Support/alma/ 毛毛 / 数学 / 报告.pdf ok';
        expect(extractFilePaths(text)).toEqual([
            '/Users/me/Library/Application Support/alma/ 毛毛 / 数学 / 报告.pdf',
        ]);
    });

    it('finds tilde paths and several paths in one text', () => {
        expect(extractFilePaths('wrote ~/notes/a.png and /tmp/b c/photo final.jpg')).toEqual([
            '~/notes/a.png',
            '/tmp/b c/photo final.jpg',
        ]);
    });

    it('does not extend into a longer word after the extension', () => {
        expect(extractFilePaths('open /tmp/report.pdfx now')).toEqual([]);
        expect(extractFilePaths('open /tmp/report.pdf, then /tmp/x.zip.')).toEqual([
            '/tmp/report.pdf',
            '/tmp/x.zip',
        ]);
    });
});

describe('stripPathPunctuation', () => {
    it('trims surrounding punctuation', () => {
        expect(stripPathPunctuation('("/tmp/a b.png"),')).toBe('/tmp/a b.png');
        expect(stripPathPunctuation('`/tmp/x.pdf`.')).toBe('/tmp/x.pdf');
    });
});
