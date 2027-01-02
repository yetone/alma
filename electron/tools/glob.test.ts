import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { globTool } from './glob';
import { runWithWorkspaceAsync } from './utils';

const tempRoots: string[] = [];

afterEach(async () => {
    await Promise.all(tempRoots.splice(0).map(root => rm(root, { recursive: true, force: true })));
});

type GlobResult = {
    cwd: string;
    pattern: string;
    matches: Array<{ path: string; type: 'file' | 'directory' | 'symlink' | 'other'; size?: number; modifiedAt?: string }>;
};

async function executeGlob(input: { pattern: string; path?: string; limit?: number; includeStats?: boolean }): Promise<GlobResult> {
    if (!globTool.execute) throw new Error('Glob tool has no execute handler');
    return (await globTool.execute(
        {
            pattern: input.pattern,
            path: input.path ?? '.',
            limit: input.limit ?? 200,
            includeStats: input.includeStats ?? true,
        },
        { toolCallId: 'glob-test', messages: [] } as never
    )) as GlobResult;
}

async function fixture() {
    const root = await mkdtemp(path.join(os.tmpdir(), 'alma-glob-'));
    tempRoots.push(root);
    await mkdir(path.join(root, 'src', 'nested'), { recursive: true });
    await mkdir(path.join(root, 'docs'), { recursive: true });
    await writeFile(path.join(root, 'package.json'), '{"name":"test"}\n');
    await writeFile(path.join(root, 'src', 'a.ts'), 'a');
    await writeFile(path.join(root, 'src', 'b.ts'), 'bb');
    await writeFile(path.join(root, 'src', 'nested', 'c.ts'), 'ccc');
    await writeFile(path.join(root, 'docs', 'readme.md'), '# docs\n');
    return root;
}

describe('Glob tool', () => {
    it('returns relative paths with file types and stats', async () => {
        const root = await fixture();
        const result = await runWithWorkspaceAsync(root, () => executeGlob({ pattern: '**/*.ts' }));

        expect(result.cwd).toBe('.');
        expect(result.pattern).toBe('**/*.ts');
        expect(result.matches.map(match => match.path).sort()).toEqual(['src/a.ts', 'src/b.ts', 'src/nested/c.ts']);
        for (const match of result.matches) {
            expect(match.type).toBe('file');
            expect(match.size).toBeGreaterThan(0);
            expect(Date.parse(match.modifiedAt ?? '')).not.toBeNaN();
        }
    });

    it('stops after limit matches but returns valid entries', async () => {
        const root = await fixture();
        const result = await runWithWorkspaceAsync(root, () => executeGlob({ pattern: '**/*.ts', limit: 2 }));

        expect(result.matches).toHaveLength(2);
        expect(new Set(result.matches.map(match => match.path)).size).toBe(2);
        for (const match of result.matches) {
            expect(['src/a.ts', 'src/b.ts', 'src/nested/c.ts']).toContain(match.path);
        }
    });

    it('omits stats when includeStats is false', async () => {
        const root = await fixture();
        const result = await runWithWorkspaceAsync(root, () => executeGlob({ pattern: 'src/**', includeStats: false }));

        expect(result.matches.length).toBeGreaterThan(0);
        for (const match of result.matches) {
            expect(match.size).toBeUndefined();
            expect(match.modifiedAt).toBeUndefined();
        }
    });

    it('handles brace patterns and explicit path', async () => {
        const root = await fixture();
        const result = await runWithWorkspaceAsync(root, () => executeGlob({ pattern: '{src,docs}/*.{ts,md}' }));

        expect(result.matches.map(match => match.path).sort()).toEqual(['docs/readme.md', 'src/a.ts', 'src/b.ts']);
    });
});
