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
    it('throws a loud error when old_string does not match instead of silently returning changed: false', async () => {
        const root = await mkdtemp(path.join(os.tmpdir(), 'alma-edit-nomatch-'));
        tempRoots.push(root);
        const file = path.join(root, 'sample.ts');
        await writeFile(file, 'export const a = 1;\n', 'utf8');

        await expect(
            runWithWorkspaceAsync(root, () =>
                executeEdit({
                    file_path: 'sample.ts',
                    old_string: 'does_not_exist',
                    new_string: 'replacement',
                })
            )
        ).rejects.toThrow(/old_string not found in sample\.ts/);
        expect(await readFile(file, 'utf8')).toBe('export const a = 1;\n');
    });

    it('returns a compact multi-hunk unified diff on replace_all without marking unchanged middle lines', async () => {
        const root = await mkdtemp(path.join(os.tmpdir(), 'alma-edit-diff-'));
        tempRoots.push(root);
        const file = path.join(root, 'multi.txt');
        const lines = Array.from({ length: 20 }, (_, i) => (i === 1 || i === 18 ? 'TARGET' : `line ${i + 1}`));
        await writeFile(file, lines.join('\n') + '\n', 'utf8');

        const result = (await runWithWorkspaceAsync(root, () =>
            executeEdit({
                file_path: 'multi.txt',
                old_string: 'TARGET',
                new_string: 'UPDATED',
                replace_all: true,
            })
        )) as { diff?: string; replacements: number };

        expect(result.replacements).toBe(2);
        expect(result.diff).toContain('-TARGET\n+UPDATED');
        // Two separate hunks for distant edits; unchanged middle lines are omitted.
        expect(result.diff?.match(/^@@ /gm)).toHaveLength(2);
        expect(result.diff).not.toContain('-line 10');
        expect(result.diff).not.toContain('+line 10');
    });

    it('caps per-line and total character size in Edit diff output for minified files', async () => {
        const root = await mkdtemp(path.join(os.tmpdir(), 'alma-edit-cap-'));
        tempRoots.push(root);
        const file = path.join(root, 'bundle.min.js');
        const hugeLine = 'a'.repeat(50_000) + 'NEEDLE' + 'b'.repeat(50_000);
        await writeFile(file, hugeLine + '\n', 'utf8');

        const result = (await runWithWorkspaceAsync(root, () =>
            executeEdit({
                file_path: 'bundle.min.js',
                old_string: 'NEEDLE',
                new_string: 'REPLACED',
            })
        )) as { diff?: string };

        expect(result.diff).toBeDefined();
        expect(result.diff!.length).toBeLessThan(2_000);
        expect(result.diff).toContain('... (+');
    });
});
