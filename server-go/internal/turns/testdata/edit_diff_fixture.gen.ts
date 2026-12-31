// Generates server-go/internal/turns/testdata/edit_diff_fixture.json: what
// electron/tools/editDiff.ts says of each change and of each old_string that is
// not in the file. Go's TestEditDiffMatchesNode replays it. To regenerate, from
// the repo root:
// `npx -y tsx@4 server-go/internal/turns/testdata/edit_diff_fixture.gen.ts > server-go/internal/turns/testdata/edit_diff_fixture.json`
import { editDiff, editNoMatchMessage } from '../../../../electron/tools/editDiff';
import { computeLineHash } from '../../../../electron/tools/hashline';

const numbered = (n: number, of = (i: number) => `line ${i}`) => Array.from({ length: n }, (_, i) => of(i + 1));
const text = (lines: string[]) => lines.join('\n') + '\n';
const changed = (lines: string[], at: Record<number, string | null>) =>
    text(lines.flatMap((line, i) => (i + 1 in at ? (at[i + 1] === null ? [] : [at[i + 1] as string]) : [line])));

const twenty = numbered(20);
const wide = 'a'.repeat(500) + 'OLD' + 'b'.repeat(500);
const pairs: Record<string, [string, string]> = {
    same: ['a\nb\n', 'a\nb\n'],
    'one line': [text(twenty), changed(twenty, { 10: 'ten' })],
    'first line': [text(twenty), changed(twenty, { 1: 'one' })],
    'last line': [text(twenty), changed(twenty, { 20: 'twenty' })],
    'two hunks': [text(twenty), changed(twenty, { 3: 'three', 15: 'fifteen' })],
    'hunks that touch': [text(twenty), changed(twenty, { 5: 'five', 12: 'twelve' })],
    'one line hidden': [text(twenty), changed(twenty, { 5: 'five', 13: 'thirteen' })],
    'a line removed': [text(twenty), changed(twenty, { 7: null })],
    'a line in two': [text(twenty), changed(twenty, { 7: 'x\ny' })],
    'all removed': ['a\nb\n', ''],
    'from nothing': ['', 'a\nb\n'],
    'newline added': ['a\nb', 'a\nb\n'],
    'newline removed': ['a\nb\n', 'a\nb'],
    'newline and text': ['a\nb', 'a\nc\n'],
    'only a newline': ['', '\n'],
    'blank lines': ['a\n\n\nb\n', 'a\n\nb\n'],
    'a moved block': ['a\nb\nc\nd\ne\nf\n', 'd\ne\nf\na\nb\nc\n'],
    'long lines': [`x\n${wide}\ny\n`, `x\n${wide.replace('OLD', 'NEW')}\ny\n`],
    'a cut in an emoji': ['😀'.repeat(400) + 'x\n', '😀'.repeat(400) + 'y\n'],
    'an emoji at the clip': ['a'.repeat(299) + '😀b\n', 'c' + 'a'.repeat(298) + '😀b\n'],
    'a long line removed': [`${wide}\nx\n`, 'x\n'],
    'too many rows': [text(numbered(200)), text(numbered(200, i => `row ${i}`))],
    'too many characters': [text(numbered(60)), text(numbered(60, i => `${i} ` + 'z'.repeat(200)))],
    'too many changes': [text(numbered(700)), text(numbered(700, i => `row ${i}`))],
    'just under too many': [text(numbered(500)), text(numbered(500, i => `row ${i}`))],
    'wide characters': ['日本\n語\n', '日本\n語!\n'],
};

// The same small numbers in every run.
let seed = 1629;
const random = (n: number) => {
    seed = (seed * 1103515245 + 12345) % 2147483648;
    return Math.floor((seed / 2147483648) * n);
};
const words = ['if (x) {', '}', '', 'return x;', '    y += 1;', '\treturn y;', 'é', '😀 done', '// note'];
const someLines = (n: number) => Array.from({ length: random(n) }, () => words[random(words.length)]);
for (let i = 0; i < 60; i++) {
    const before = someLines(40);
    const after = [...before];
    for (let n = random(6); n >= 0; n--) after.splice(random(after.length + 1), random(4), ...someLines(4));
    pairs[`random ${i}`] = [before.join('\n') + (random(4) ? '\n' : ''), after.join('\n') + (random(4) ? '\n' : '')];
}

const source = ['package x', '', 'func a() int {', '\tn := 1', '\treturn n', '}', '', 'func b() int {', '\tn := 2', '\treturn n', '}', ''].join('\n');
// Written as FAKE_KEY: the repository holds nothing that looks like a real key.
const fakeKey = 'sk-ant-api03-' + 'Ab1'.repeat(30);
const long = numbered(120, i => `statement number ${i};`);
const misses: Record<string, [string, string]> = {
    'nothing close': [source, 'class Missing {'],
    'an empty file': ['', 'anything'],
    'one line differs': [source, 'func b() int {\n\tn := 3\n\treturn n\n}'],
    'only the indent of a short line': [source, 'func a() int {\n  n := 1\n  return m\n}'],
    'runs past the end': [source, '\treturn n\n}\n\nfunc c() int {\n\treturn 1\n}'],
    'starts before the file': ['second line\nthird line\n', 'first line\nsecond line\nthird line'],
    'more lines than are shown': [
        text(long),
        long
            .slice(20, 80)
            .map((l, i) => (i === 40 ? 'another statement;' : l))
            .join('\n'),
    ],
    'a near miss late in a long one': [
        text(long),
        long
            .slice(20, 80)
            .map((l, i) => (i === 58 ? 'another statement;' : l))
            .join('\n'),
    ],
    'a single line': [source, '\treturn n\n\treturn n + 1'],
    'a secret nearby': [
        `name = "x"\npassword = "hunter2hunter2"\nAPI_KEY=${fakeKey}\nlast = 1\n`,
        'name = "x"\npassword = "other"\nlast = 1',
    ],
    'a wide line': [`const start = 1;\n${wide}\n`, 'const start = 1;\nconst end = 2;'],
};
for (let i = 0; i < 40; i++) {
    const lines = someLines(40);
    const from = random(lines.length + 1);
    const old = lines.slice(from, from + 1 + random(8));
    old.splice(random(old.length + 1), random(2), 'a line that is new');
    misses[`random ${i}`] = [lines.join('\n') + '\n', old.join('\n')];
}

const diffs = Object.entries(pairs).map(([name, [before, after]]) => ({
    name,
    before,
    after,
    diff: editDiff(before, after),
    tagged: editDiff(before, after, (line, number) => `${number}#${computeLineHash(number, line)}`),
}));
const noMatch = Object.entries(misses).map(([name, [file, old]]) => ({
    name,
    file: file.replace(fakeKey, 'FAKE_KEY'),
    old,
    message: editNoMatchMessage('src/x.go', file, old),
}));
process.stdout.write(JSON.stringify({ diffs, noMatch }, null, 1) + '\n');
