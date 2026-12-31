import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { editTool, hashlineEditTool } from './edit';
import { computeLineHash } from './hashline';
import { notebookEditTool } from './notebookEdit';
import { runWithWorkspaceAsync } from './utils';

const tempRoots: string[] = [];

afterEach(async () => {
    await Promise.all(tempRoots.splice(0).map(root => rm(root, { recursive: true, force: true })));
});

async function executeEdit(input: { file_path: string; old_string: string; new_string: string; replace_all?: boolean }) {
    if (!editTool.execute) throw new Error('Edit tool has no execute handler');
    return editTool.execute({ ...input, replace_all: input.replace_all ?? false }, { toolCallId: 'edit-test', messages: [] } as never);
}

describe('Edit line-ending preservation', () => {
    it('does not create CRCRLF when a multiline LF replacement targets a CRLF file', async () => {
        const root = await mkdtemp(path.join(os.tmpdir(), 'alma-edit-crlf-'));
        tempRoots.push(root);
        const file = path.join(root, 'sample.txt');
        await writeFile(file, 'before\r\none\r\ntwo\r\nafter\r\n', 'utf8');

        const result = await runWithWorkspaceAsync(root, () =>
            executeEdit({
                file_path: 'sample.txt',
                old_string: 'one\ntwo',
                new_string: 'first\nsecond\nthird',
            })
        );
        const bytes = await readFile(file);
        const content = bytes.toString('utf8');

        expect(result).toMatchObject({ replacements: 1, changed: true });
        expect(content).toBe('before\r\nfirst\r\nsecond\r\nthird\r\nafter\r\n');
        expect(content).not.toContain('\r\r\n');
        expect(content.replace(/\r\n/g, '')).not.toContain('\n');
    });

    it('normalizes multiline replacement text even when the old text matches CRLF exactly', async () => {
        const root = await mkdtemp(path.join(os.tmpdir(), 'alma-edit-crlf-exact-'));
        tempRoots.push(root);
        const file = path.join(root, 'sample.txt');
        await writeFile(file, 'one\r\ntwo\r\n', 'utf8');

        await runWithWorkspaceAsync(root, () =>
            executeEdit({
                file_path: 'sample.txt',
                old_string: 'one\r\ntwo',
                new_string: 'alpha\nbeta',
            })
        );

        expect(await readFile(file, 'utf8')).toBe('alpha\r\nbeta\r\n');
    });
});

describe('Edit concurrency', () => {
    it('keeps every edit when several Edit calls hit the same file in one parallel batch', async () => {
        const root = await mkdtemp(path.join(os.tmpdir(), 'alma-edit-parallel-'));
        tempRoots.push(root);
        const file = path.join(root, 'plan.md');
        const anchors = ['ANCHOR_1', 'ANCHOR_2', 'ANCHOR_3', 'ANCHOR_4', 'ANCHOR_5'];
        await writeFile(file, anchors.map(a => `- ${a}`).join('\n') + '\n', 'utf8');

        const results = await runWithWorkspaceAsync(root, () =>
            Promise.all(anchors.map((a, i) => executeEdit({ file_path: 'plan.md', old_string: a, new_string: `SENTINEL_${i + 1}` })))
        );
        const content = await readFile(file, 'utf8');

        for (const result of results) expect(result).toMatchObject({ changed: true });
        for (let i = 1; i <= anchors.length; i++) {
            expect(content).toContain(`SENTINEL_${i}`);
            expect(content).not.toContain(`ANCHOR_${i}`);
        }
    });
});

describe('Edit on files that are not UTF-8', () => {
    const line = 'port = 8080';
    const text = (before: number[], after: number[]) => Buffer.concat([Buffer.from(before), Buffer.from(`\n${line}\n`), Buffer.from(after)]);
    const files: [string, Buffer][] = [
        ['GBK', text([0x23, 0xb6, 0xcb, 0xbf, 0xda], [0x23, 0xc3, 0xdc, 0xc2, 0xeb, 0x0a])], // #端口, #密码
        ['Latin-1', Buffer.from(`# caf\u00e9\n${line}\n`, 'latin1')],
        ['UTF-16', Buffer.from(`\ufeff# x\n${line}\n`, 'utf16le')],
    ];

    async function withFile(name: string, bytes: Buffer, run: () => Promise<unknown>) {
        const root = await mkdtemp(path.join(os.tmpdir(), 'alma-edit-encoding-'));
        tempRoots.push(root);
        const file = path.join(root, name);
        await writeFile(file, bytes);
        const error = await runWithWorkspaceAsync(root, run).then(
            () => null,
            (e: Error) => e.message
        );
        return { error, bytes: await readFile(file) };
    }

    const replaceLine = () => executeEdit({ file_path: 'app.conf', old_string: line, new_string: 'port = 9090' });
    const replaceLineByHash = async () =>
        hashlineEditTool.execute!({ path: 'app.conf', edits: [{ op: 'replace', pos: `2#${computeLineHash(2, line)}`, lines: ['port = 9090'] }] }, {
            toolCallId: 'edit-test',
            messages: [],
        } as never);

    for (const [encoding, bytes] of files) {
        for (const [mode, run] of [
            ['str_replace', replaceLine],
            ['hashline', replaceLineByHash],
        ] as const) {
            it(`refuses a ${encoding} file and leaves every byte alone (${mode})`, async () => {
                const after = await withFile('app.conf', bytes, run);

                expect(after.error).toMatch(/not UTF-8/);
                expect(after.bytes.equals(bytes)).toBe(true);
            });
        }
    }

    it('refuses a notebook that is not UTF-8 and leaves every byte alone', async () => {
        const cell = (id: string, source: string) => ({ id, cell_type: 'markdown', source: [source], metadata: {} });
        const bytes = Buffer.from(JSON.stringify({ cells: [cell('a', 'old'), cell('b', 'caf\u00e9')] }), 'latin1');

        const after = await withFile('book.ipynb', bytes, async () =>
            notebookEditTool.execute!({ notebook_path: 'book.ipynb', new_source: 'new', cell_id: 'a', edit_mode: 'replace' }, {
                toolCallId: 'edit-test',
                messages: [],
            } as never)
        );

        expect(after.error).toMatch(/not UTF-8/);
        expect(after.bytes.equals(bytes)).toBe(true);
    });

    it('still edits UTF-8, keeping the BOM, other scripts and a U+FFFD the file already had', async () => {
        for (const run of [replaceLine, replaceLineByHash]) {
            const content = `\ufeff# 端口号 🙂 \ufffd\n${line}\n# café\n`;
            const after = await withFile('app.conf', Buffer.from(content), run);

            expect(after.error).toBeNull();
            expect(after.bytes.toString('utf8')).toBe(content.replace('8080', '9090'));
        }
    });
});
