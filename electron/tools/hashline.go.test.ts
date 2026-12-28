import { mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { readFileSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

import { hashlineEditTool } from './edit';
import { computeLineHash, formatLineTag } from './hashline';
import { readTextPage } from './readTextPage';
import { runWithWorkspaceAsync } from './utils';

// The Go turn runs hashline mode's Read and Edit itself
// (server-go/internal/turns/native_hashline.go). This pins Go's copy to
// hashline.ts and hashlineEditTool: Go's TestHashlineFixture replays every
// case. UPDATE_HASHLINE_FIXTURE=1 rewrites it.
const file = path.join(__dirname, '../../server-go/internal/turns/testdata/hashline_cases.json');

const hashLines = [
    'const a = 1;',
    '    const a = 1;   ',
    'const a = 1;\r',
    '',
    '   ',
    '\t\t',
    '}',
    '  }  ',
    '});',
    '---',
    '// comment',
    'héllo wörld',
    '你好，世界',
    '　全角空格　',
    'emoji 😀 here',
    '😀',
    '\u00a0\u2003x\u3000',
    '١٢٣',
    'Ⅻ',
    '\ufeffbom',
    'a\u2028b',
];

const tag = (lines: string[], n: number) => formatLineTag(n, lines[n - 1]);

interface EditCase {
    name: string;
    file: string;
    path?: string;
    edits: (lines: string[]) => Array<{ op: string; pos?: string; end?: string; lines?: string[] | null }>;
}

const src = 'function f() {\n    return 1;\n}\n\nfunction g() {\n    return 2;\n}\n';
const editCases: EditCase[] = [
    { name: 'single replace', file: src, edits: l => [{ op: 'replace', pos: tag(l, 2), lines: ['    return 42;'] }] },
    { name: 'range replace', file: src, edits: l => [{ op: 'replace', pos: tag(l, 5), end: tag(l, 7), lines: ['const g = () => 2;'] }] },
    { name: 'delete null', file: src, edits: l => [{ op: 'replace', pos: tag(l, 4), lines: null }] },
    { name: 'delete range omitted lines', file: src, edits: l => [{ op: 'replace', pos: tag(l, 1), end: tag(l, 4) }] },
    { name: 'append pos', file: src, edits: l => [{ op: 'append', pos: tag(l, 2), lines: ['    // after'] }] },
    { name: 'append eof', file: src, edits: () => [{ op: 'append', lines: ['// eof'] }] },
    { name: 'append eof empty string pos', file: src, edits: () => [{ op: 'append', pos: '', lines: ['// eof2'] }] },
    { name: 'append empty file', file: '', edits: () => [{ op: 'append', lines: ['first', 'second'] }] },
    { name: 'append no lines', file: src, edits: l => [{ op: 'append', pos: tag(l, 1), lines: [] }] },
    { name: 'prepend pos', file: src, edits: l => [{ op: 'prepend', pos: tag(l, 5), lines: ['// g'] }] },
    { name: 'prepend bof', file: src, edits: () => [{ op: 'prepend', lines: ['// header'] }] },
    { name: 'prepend empty file', file: '', edits: () => [{ op: 'prepend', lines: ['x'] }] },
    { name: 'prepend no lines', file: src, edits: () => [{ op: 'prepend', lines: null }] },
    {
        name: 'mixed same line',
        file: src,
        edits: l => [
            { op: 'prepend', pos: tag(l, 2), lines: ['    // before'] },
            { op: 'append', pos: tag(l, 2), lines: ['    // after'] },
            { op: 'replace', pos: tag(l, 2), lines: ['    return 7;'] },
            { op: 'append', lines: ['// tail'] },
            { op: 'prepend', lines: ['// head'] },
        ],
    },
    { name: 'stale one', file: src, edits: l => [{ op: 'replace', pos: `2#${computeLineHash(2, l[1]) === 'ZZ' ? 'PP' : 'ZZ'}`, lines: ['x'] }] },
    {
        name: 'stale many with gap and dup',
        file: 'a\nb\nc\nd\ne\nf\ng\nh\ni\nj\n',
        edits: l => {
            const bad = (n: number) => `${n}#${computeLineHash(n, l[n - 1]) === 'ZZ' ? 'PP' : 'ZZ'}`;
            return [
                { op: 'replace', pos: bad(1), lines: ['x'] },
                { op: 'replace', pos: bad(9), end: tag(l, 10), lines: ['y'] },
                { op: 'append', pos: bad(1), lines: ['z'] },
            ];
        },
    },
    { name: 'noop identical', file: src, edits: l => [{ op: 'replace', pos: tag(l, 2), lines: ['    return 1;'] }] },
    {
        name: 'dedup',
        file: src,
        edits: l => [
            { op: 'append', pos: tag(l, 2), lines: ['    // dup'] },
            { op: 'append', pos: tag(l, 2), lines: ['    // dup'] },
        ],
    },
    { name: 'escaped tabs', file: src, edits: l => [{ op: 'replace', pos: tag(l, 2), lines: ['\\t\\treturn 3;', '\\tx\\t'] }] },
    { name: 'escaped tabs not leading', file: src, edits: l => [{ op: 'replace', pos: tag(l, 2), lines: ['a\\tb'] }] },
    { name: 'escaped tabs with real tab', file: src, edits: l => [{ op: 'replace', pos: tag(l, 2), lines: ['\\tx', '\ty'] }] },
    {
        name: 'range autocorrect trailing brace',
        file: src,
        edits: l => [{ op: 'replace', pos: tag(l, 1), end: tag(l, 2), lines: ['function f() {', '    return 5;', '}'] }],
    },
    {
        name: 'range autocorrect leading',
        file: 'start();\nalpha();\nbeta();\nend();\n',
        edits: l => [{ op: 'replace', pos: tag(l, 2), end: tag(l, 3), lines: ['start();', 'gamma();'] }],
    },
    {
        name: 'range autocorrect short line kept',
        file: 'x\na\nb\nx\n',
        edits: l => [{ op: 'replace', pos: tag(l, 2), end: tag(l, 3), lines: ['c', 'x'] }],
    },
    { name: 'crlf', file: 'one\r\ntwo\r\nthree\r\n', edits: l => [{ op: 'replace', pos: tag(l, 2), lines: ['TWO', 'two-b'] }] },
    { name: 'lone cr', file: 'one\rtwo\rthree', edits: l => [{ op: 'append', pos: tag(l, 3), lines: ['four'] }] },
    { name: 'unicode', file: '你好\nhéllo\n😀\n   \n', edits: l => [{ op: 'replace', pos: tag(l, 1), end: tag(l, 4), lines: ['世界', '   '] }] },
    { name: 'tag prefixes', file: src, edits: l => [{ op: 'replace', pos: `>>> ${tag(l, 2).replace('#', ' # ')}:    return 1;`, lines: ['    return 8;'] }] },
    { name: 'tag plus prefix', file: src, edits: l => [{ op: 'append', pos: `+ ${tag(l, 7)}`, lines: ['// +'] }] },
    { name: 'leading zero tag', file: src, edits: l => [{ op: 'replace', pos: `0${tag(l, 2)}`, lines: ['    return 9;'] }] },
    { name: 'subdir path', file: 'x\n', path: 'sub/dir/f.txt', edits: l => [{ op: 'replace', pos: tag(l, 1), lines: ['y'] }] },
    // Node throws: Go hands these to Node.
    { name: 'throw bad tag', file: src, edits: () => [{ op: 'replace', pos: 'line 2', lines: ['x'] }] },
    { name: 'throw zero line', file: src, edits: () => [{ op: 'replace', pos: '0#ZZ', lines: ['x'] }] },
    { name: 'throw out of range', file: src, edits: () => [{ op: 'replace', pos: '99#ZZ', lines: ['x'] }] },
    { name: 'throw inverted range', file: src, edits: l => [{ op: 'replace', pos: tag(l, 3), end: tag(l, 2), lines: ['x'] }] },
    { name: 'throw replace no pos', file: src, edits: () => [{ op: 'replace', lines: ['x'] }] },
    {
        name: 'throw out of range after mismatch',
        file: src,
        edits: l => [
            { op: 'replace', pos: `1#${computeLineHash(1, l[0]) === 'ZZ' ? 'PP' : 'ZZ'}`, lines: ['x'] },
            { op: 'append', pos: '50#ZZ', lines: ['y'] },
        ],
    },
];

const readTexts: Array<[string, number, number | undefined]> = [
    [src, 1, undefined],
    [src, 3, 2],
    ['a\r\nb\r\nc\r', 1, undefined],
    ['你好\n😀\n\n  \n}', 2, undefined],
    [`${'x'.repeat(50 * 1024 - 12)}\nnext`, 1, undefined],
    [`short\n${'y'.repeat(50 * 1024 - 20)}\nz`, 1, undefined],
    [Array.from({ length: 2100 }, (_, i) => `line ${i}`).join('\n'), 1, 5000],
];

async function build() {
    const hashes = hashLines.map((line, i) => ({ idx: i + 1, line, hash: computeLineHash(i + 1, line) }));
    const reads = readTexts.map(([text, offset, limit]) => ({
        text,
        offset,
        limit: limit ?? 2000,
        content: readTextPage(text, offset, limit, (line, number) => `${number}#${computeLineHash(number, line)}:${line}`).content,
    }));
    const edits = [];
    for (const c of editCases) {
        const root = await mkdtemp(path.join(os.tmpdir(), 'alma-hashline-go-'));
        try {
            const rel = c.path ?? 'f.txt';
            const abs = path.join(root, rel);
            await mkdir(path.dirname(abs), { recursive: true });
            await writeFile(abs, c.file, 'utf8');
            const lines = c.file.replace(/\r\n/g, '\n').replace(/\r/g, '\n').split('\n');
            const input = { path: rel, edits: c.edits(lines) };
            let output: unknown = null;
            let error: string | null = null;
            try {
                output = await runWithWorkspaceAsync(root, async () =>
                    hashlineEditTool.execute!(JSON.parse(JSON.stringify(input)), { toolCallId: 'hl', messages: [] } as never)
                );
            } catch (e) {
                error = e instanceof Error ? e.message : String(e);
            }
            edits.push({ name: c.name, file: c.file, input, output, error, after: await readFile(abs, 'utf8') });
        } finally {
            await rm(root, { recursive: true, force: true });
        }
    }
    return JSON.stringify({ hashes, reads, edits }, null, 1) + '\n';
}

describe('hashline mode (Go copy)', () => {
    it('matches the Go fixture', async () => {
        const want = await build();
        if (process.env.UPDATE_HASHLINE_FIXTURE === '1') writeFileSync(file, want);
        const recorded = readFileSync(file, 'utf8');
        // Recorded on POSIX: on Windows the edit names its file with backslashes (as Go does there).
        expect(process.platform === 'win32' ? recorded.replace('to sub/dir/f.txt', 'to sub\\\\dir\\\\f.txt') : recorded).toBe(want);
    });
});
