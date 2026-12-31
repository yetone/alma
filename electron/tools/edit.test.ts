import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { editTool } from './edit';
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

describe('Edit loud failure and unified diff output', () => {
    it('throws loudly on no-match and emits bounded multi-hunk unified diffs on success', async () => {
        const setup = async (name: string, initial: string, args: { old_string: string; new_string: string; replace_all?: boolean }) => {
            const root = await mkdtemp(path.join(os.tmpdir(), 'alma-edit-'));
            tempRoots.push(root);
            const file = path.join(root, name);
            await writeFile(file, initial, 'utf8');
            return {
                file,
                run: () => runWithWorkspaceAsync(root, () => executeEdit({ file_path: name, ...args })) as Promise<{ diff?: string; replacements: number }>,
            };
        };
        const noMatch = await setup('sample.ts', 'export const a = 1;\n', { old_string: 'does_not_exist', new_string: 'replacement' });
        await expect(noMatch.run()).rejects.toThrow(/old_string not found in sample\.ts/);
        expect(await readFile(noMatch.file, 'utf8')).toBe('export const a = 1;\n');
        const lines = Array.from({ length: 20 }, (_, i) => (i === 1 || i === 18 ? 'TARGET' : `line ${i + 1}`)).join('\n') + '\n';
        const multi = await (await setup('multi.txt', lines, { old_string: 'TARGET', new_string: 'UPDATED', replace_all: true })).run();
        expect(multi.replacements).toBe(2);
        expect(multi.diff).toContain('-TARGET\n+UPDATED');
        expect(multi.diff?.match(/^@@ /gm)).toHaveLength(2);
        expect(multi.diff).not.toContain('-line 10');
        const hugeSrc = 'a'.repeat(50_000) + 'NEEDLE' + 'b'.repeat(50_000) + '\n';
        const huge = await (await setup('bundle.min.js', hugeSrc, { old_string: 'NEEDLE', new_string: 'REPLACED' })).run();
        expect(huge.diff!.length).toBeLessThan(2_000);
        expect(huge.diff).toContain('... (+');
    });
});
