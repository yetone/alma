import { mkdir, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import { readFileSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { safeValidateTypes } from '@ai-sdk/provider-utils';

import { readTool } from './read';
import { writeTool } from './write';
import { editTool } from './edit';
import { grepTool } from './grep';
import { globTool } from './glob';
import { relativeToWorkspace, resolveWorkspacePath, runWithWorkspace, runWithWorkspaceAsync } from './utils';

// The Go turn runs Read, Write, Edit, Grep and Glob itself on Windows too
// (server-go/internal/turns/native_path_windows.go). This records what Node's
// tools do on win32 -- resolveWorkspacePath / relativeToWorkspace for many
// spellings, then a run of tool calls on a small tree -- and Go's
// TestNativeWindowsFixture (go:build windows) replays it: every answer Go
// gives must be Node's, files included; anything else must go to Node.
// Run on Windows only (win-run); UPDATE_NATIVE_WINDOWS=1 rewrites the fixture.
const file = path.join(__dirname, '../../server-go/internal/turns/testdata/native_windows.json');

const tree: Record<string, string> = {
    'lf.txt': 'one\ntwo\nthree\nhello world\n',
    'crlf.txt': 'alpha\r\nbeta\r\ngamma hello\r\n',
    'mixed.txt': 'a\r\nb\nc\rd hello\n',
    'sub/b.txt': 'hello from b\nsecond line\n',
    'sub/C.md': '# Title\nHello upper\n',
    'sub/deep/d.txt': 'deep hello\n',
    'odd name.txt': 'space name hello\n',
    '中文/文件.txt': '你好 hello\n',
    'café.txt': 'accent hello\n',
    'Zeta.txt': 'z\n',
    '_under.txt': 'u\n',
    'sub/.hidden': 'hidden hello\n',
    'quote.txt': 'say "hi" a b \\d 42\n',
};

// Inputs spell the workspace with placeholders, so Go replays them in its own
// temp tree: {root} as is, {ROOT} upper-cased, {rootfwd} with /, {msysroot}
// in Git Bash spelling, {root2} a non-ASCII workspace beside it, {d2} a
// drive letter other than the root's.
interface Spots {
    root: string;
    root2: string;
    home: string;
    d2: string;
}

function fill(s: string, sp: Spots, json = false): string {
    // In JSON text (a call's input) the values go in escaped.
    const v = (x: string) => (json ? JSON.stringify(x).slice(1, -1) : x);
    return s
        .replaceAll('{ROOT}', v(sp.root.toUpperCase()))
        .replaceAll('{rootfwd}', v(sp.root.replaceAll('\\', '/')))
        .replaceAll('{msysroot}', v(`/${sp.root[0].toLowerCase()}/${sp.root.slice(3).replaceAll('\\', '/')}`))
        .replaceAll('{root2}', v(sp.root2))
        .replaceAll('{root}', v(sp.root))
        .replaceAll('{d2}', v(sp.d2));
}

// Output strings carry the paths back as placeholders and times as <time>.
function unfill(s: string, sp: Spots): string {
    const esc = (v: string) => JSON.stringify(v).slice(1, -1);
    return s
        .replaceAll(esc(sp.root2), '{root2}')
        .replaceAll(esc(sp.root), '{root}')
        .replaceAll(esc(sp.home), '{home}')
        .replace(/"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z"/g, '"<time>"');
}

const pathCases: Array<{ in: string; root?: string }> = [
    ...[
        'a.txt',
        'sub/b.txt',
        'sub\\b.txt',
        'sub/../a.txt',
        'sub//b.txt',
        'sub\\/b.txt',
        'sub/./b.txt',
        'sub/',
        '.',
        './',
        '..',
        '../x',
        '..\\..',
        '../../../../../../../../x',
        '...',
        ' a.txt',
        'a.txt ',
        'trailingdot.',
        'x\n/y',
        '{root}',
        '{root}\\',
        '{root}\\sub',
        '{root}\\sub\\..\\..\\other',
        '{rootfwd}/sub/b.txt',
        '{ROOT}',
        '{ROOT}\\SUB\\b.txt',
        '{msysroot}',
        '{msysroot}/sub/b.txt',
        '/c',
        '/C/x',
        '/x/y',
        '/c/',
        '/tmp/x',
        '/tmpx',
        '\\x',
        '\\\\server\\share\\x',
        '//server/share/x',
        '\\\\?\\C:\\x',
        'C:x',
        'C:',
        'a:b',
        'file.txt:stream',
        'c:\\Lower\\x',
        'C:/Windows/../Users',
        '{d2}:\\x\\y',
        '{d2}:/x',
        '{d2}:\\',
        '~',
        '~/x',
        '~/x/../y',
        '~\\x',
        '~x',
        'nul',
        'NUL.txt',
        'com1',
        'con\\x',
        'COM\u00b9',
        'lpt9.log',
        'console.txt',
        'a*b',
        'a?b',
        '中文\\文件.txt',
        'café.txt',
        'CAFÉ.txt',
        '{root}\\Ünïcode',
        'İstanbul.txt',
        'Σ.txt',
        'ſ.txt',
        '\u212a.txt',
        'µ.txt',
        '😀.txt',
        '\ufffd.txt',
    ].map(p => ({ in: p })),
    ...['a.txt', '..\\x', '{root2}', '{root2}\\b', '{root}', '{ROOT}\\WÖRK 中文\\b', '{root}\\wörk 中文\\b'].map(p => ({ in: p, root: '{root2}' })),
];

type Call = { tool: 'Read' | 'Write' | 'Edit' | 'Grep' | 'Glob'; input: Record<string, unknown>; native?: boolean };

const calls: Call[] = [
    { tool: 'Read', input: { file_path: 'lf.txt' }, native: true },
    { tool: 'Read', input: { file_path: 'crlf.txt' }, native: true },
    { tool: 'Read', input: { file_path: 'mixed.txt', offset: 2, limit: 2 }, native: true },
    { tool: 'Read', input: { file_path: '{root}\\sub\\b.txt' }, native: true },
    { tool: 'Read', input: { file_path: '{rootfwd}/sub/b.txt' }, native: true },
    { tool: 'Read', input: { file_path: '{msysroot}/sub/b.txt' }, native: true },
    { tool: 'Read', input: { file_path: 'SUB\\B.TXT' }, native: true },
    { tool: 'Read', input: { file_path: '{ROOT}\\sub\\b.txt' }, native: true },
    { tool: 'Read', input: { file_path: '中文/文件.txt' }, native: true },
    { tool: 'Read', input: { file_path: 'café.txt' }, native: true },
    { tool: 'Read', input: { file_path: 'odd name.txt' }, native: true },
    { tool: 'Read', input: { file_path: 'missing.txt' } },
    { tool: 'Read', input: { file_path: 'sub' } },
    { tool: 'Read', input: { file_path: '\\x\\y.txt' } },
    { tool: 'Write', input: { file_path: 'new/deep/n.txt', content: 'x\r\ny\r\n' }, native: true },
    { tool: 'Write', input: { file_path: 'sub\\b.txt', content: 'rewritten hello\n' }, native: true },
    { tool: 'Write', input: { file_path: '{ROOT}\\w2.txt', content: 'w2 é 中\n' }, native: true },
    { tool: 'Write', input: { file_path: '{msysroot}/w3.txt', content: '' }, native: true },
    { tool: 'Write', input: { file_path: 'unicode é.txt', content: 'é' }, native: true },
    { tool: 'Write', input: { file_path: 'nodir/x.txt', content: 'x', create_directories: false } },
    { tool: 'Edit', input: { file_path: 'crlf.txt', old_string: 'beta\ngamma', new_string: 'BETA\nGAMMA' }, native: true },
    { tool: 'Edit', input: { file_path: 'mixed.txt', old_string: 'b', new_string: 'B' }, native: true },
    { tool: 'Edit', input: { file_path: 'lf.txt', old_string: 'o', new_string: '0', replace_all: true }, native: true },
    { tool: 'Edit', input: { file_path: '{root}\\SUB\\b.txt', old_string: 'rewritten', new_string: 'edited' }, native: true },
    { tool: 'Edit', input: { file_path: 'lf.txt', old_string: 'not there', new_string: 'x' } },
    { tool: 'Edit', input: { file_path: 'missing.txt', old_string: 'a', new_string: 'b' } },
    { tool: 'Grep', input: { pattern: 'hello' }, native: true },
    { tool: 'Grep', input: { pattern: 'hello', output_mode: 'content' }, native: true },
    { tool: 'Grep', input: { pattern: 'hello', output_mode: 'count' }, native: true },
    { tool: 'Grep', input: { pattern: 'HELLO', '-i': true, output_mode: 'content', '-n': true }, native: true },
    { tool: 'Grep', input: { pattern: 'hello', glob: '*.txt', output_mode: 'content' }, native: true },
    { tool: 'Grep', input: { pattern: 'hello', path: 'sub' }, native: true },
    { tool: 'Grep', input: { pattern: 'hello', path: 'sub\\deep\\d.txt', output_mode: 'content' }, native: true },
    { tool: 'Grep', input: { pattern: 'hello', path: '{root}\\sub' }, native: true },
    { tool: 'Grep', input: { pattern: 'hello', path: '{msysroot}/sub', output_mode: 'count' }, native: true },
    { tool: 'Grep', input: { pattern: '"hi" a b \\\\d \\d+', output_mode: 'content' }, native: true },
    { tool: 'Grep', input: { pattern: '你好', output_mode: 'content' }, native: true },
    { tool: 'Grep', input: { pattern: 'hello', path: '..', output_mode: 'count', glob: 'ws/sub/*.txt' }, native: true },
    { tool: 'Grep', input: { pattern: 'nomatchzz' }, native: true },
    { tool: 'Glob', input: { pattern: '*', includeStats: false }, native: true },
    { tool: 'Glob', input: { pattern: '**/*.txt' }, native: true },
    { tool: 'Glob', input: { pattern: 'sub/*' }, native: true },
    { tool: 'Glob', input: { pattern: 'SUB/*', includeStats: false }, native: true },
    { tool: 'Glob', input: { pattern: '*.TXT' }, native: true },
    { tool: 'Glob', input: { pattern: 'sub', includeStats: false }, native: true },
    { tool: 'Glob', input: { pattern: 'SUB', includeStats: false }, native: true },
    { tool: 'Glob', input: { pattern: '*', path: 'sub' }, native: true },
    { tool: 'Glob', input: { pattern: '*', path: '{root}\\sub\\deep' }, native: true },
    { tool: 'Glob', input: { pattern: '*', path: '{msysroot}/sub' }, native: true },
    { tool: 'Glob', input: { pattern: '中文/*' }, native: true },
    { tool: 'Glob', input: { pattern: '*', path: '..', includeStats: false }, native: true },
    { tool: 'Glob', input: { pattern: '{root}/*' } },
    { tool: 'Glob', input: { pattern: 'C:/x/*' } },
];

const tools = { Read: readTool, Write: writeTool, Edit: editTool, Grep: grepTool, Glob: globTool };

async function snapshot(dir: string, rel = ''): Promise<Record<string, string>> {
    const out: Record<string, string> = {};
    for (const e of await readdir(path.join(dir, rel), { withFileTypes: true })) {
        const r = rel ? `${rel}/${e.name}` : e.name;
        if (e.isDirectory()) Object.assign(out, await snapshot(dir, r));
        else out[r] = await readFile(path.join(dir, r), 'utf8');
    }
    return Object.fromEntries(Object.entries(out).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)));
}

const byKey = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

/**
 * fast-glob reads directories concurrently and rg searches files on several
 * threads, so neither orders results across files (on POSIX too); the set
 * is what is pinned. native_windows_test.go settles Go's the same way.
 */
function settleOrder(tool: string, res: unknown): unknown {
    if (!res || typeof res !== 'object') return res;
    const o = { ...(res as Record<string, unknown>) };
    const byFile = (k: string, f: string) => {
        if (Array.isArray(o[k])) o[k] = [...(o[k] as Record<string, string>[])].sort((a, b) => byKey(a[f], b[f]));
    };
    if (tool === 'Glob') byFile('matches', 'path');
    if (tool === 'Grep') {
        if (Array.isArray(o.files)) o.files = [...(o.files as string[])].sort(byKey);
        byFile('counts', 'file');
        byFile('matches', 'file');
        if (typeof o.rawOutput === 'string') o.rawOutput = o.rawOutput.split('\n').sort(byKey).join('\n');
    }
    return o;
}

async function build(): Promise<string> {
    // A fixed name: the parent paths ('..', another drive's relative) carry it
    // and its depth, and native_windows_test.go builds the same one.
    const base = path.join(os.tmpdir(), 'alma-nw-fixture');
    await rm(base, { recursive: true, force: true });
    await mkdir(base, { recursive: true });
    const sp: Spots = {
        root: path.join(base, 'ws'),
        root2: path.join(base, 'wörk 中文'),
        home: os.homedir(),
        d2: base[0].toUpperCase() === 'C' ? 'D' : 'C',
    };
    try {
        for (const [rel, content] of Object.entries(tree)) {
            await mkdir(path.dirname(path.join(sp.root, rel)), { recursive: true });
            await writeFile(path.join(sp.root, rel), content);
        }
        await mkdir(path.join(sp.root, 'empty'));
        await mkdir(sp.root2);
        const paths = pathCases.map(c => {
            const root = c.root ? fill(c.root, sp) : sp.root;
            return runWithWorkspace(
                root,
                () => {
                    try {
                        const resolved = resolveWorkspacePath(fill(c.in, sp));
                        return { ...c, resolved: unfill(JSON.stringify(resolved), sp), rel: unfill(JSON.stringify(relativeToWorkspace(resolved)), sp) };
                    } catch (e) {
                        return { ...c, error: (e as Error).message };
                    }
                },
                null
            );
        });
        const out: unknown[] = [];
        for (const c of calls) {
            const input = JSON.parse(fill(JSON.stringify(c.input), sp, true));
            // What the AI SDK hands execute: the input after the schema (defaults filled in).
            const validated = await safeValidateTypes({ value: input, schema: tools[c.tool].inputSchema as never });
            if (!validated.success) throw new Error(`${c.tool} ${JSON.stringify(c.input)}: ${validated.error.message}`);
            const parsed = validated.value;
            let output: string | undefined;
            let error: string | undefined;
            try {
                const res = await runWithWorkspaceAsync(
                    sp.root,
                    () => (tools[c.tool].execute as (i: unknown, o: unknown) => Promise<unknown>)(parsed, { toolCallId: 'nw', messages: [] }),
                    null
                );
                output = unfill(JSON.stringify(settleOrder(c.tool, res)), sp);
            } catch (e) {
                error = unfill(JSON.stringify((e as Error).message), sp);
            }
            const after = c.tool === 'Write' || c.tool === 'Edit' ? await snapshot(sp.root) : undefined;
            out.push({ ...c, output, error, after });
        }
        return `${JSON.stringify({ tree, pathCases: paths, calls: out }, null, 2)}\n`;
    } finally {
        await rm(base, { recursive: true, force: true });
    }
}

describe.runIf(process.platform === 'win32')('native tools on Windows (Go fixture)', () => {
    it('matches the Go fixture', async () => {
        const want = await build();
        if (process.env.UPDATE_NATIVE_WINDOWS === '1') writeFileSync(file, want);
        expect(readFileSync(file, 'utf8')).toBe(want);
    }, 60_000);
});
