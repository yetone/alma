import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { isPathWithin, isSafePathSegment, joinWithin, realPathLenient, realPathWithin, resolveWorkspaceEntry } from './pathContainment';

describe('isPathWithin', () => {
    it('accepts the root and paths under it', () => {
        expect(isPathWithin('/ws', '/ws')).toBe(true);
        expect(isPathWithin('/ws', '/ws/')).toBe(true);
        expect(isPathWithin('/ws', '/ws/a/b.txt')).toBe(true);
        expect(isPathWithin('/ws/', '/ws/a')).toBe(true);
        expect(isPathWithin('/ws', '/ws/a/../b')).toBe(true);
        // A name that merely starts with dots is still inside.
        expect(isPathWithin('/ws', '/ws/..hidden')).toBe(true);
        expect(isPathWithin('/ws', '/ws/...')).toBe(true);
    });

    it('rejects a sibling that shares the root as a string prefix', () => {
        expect(isPathWithin('/ws', '/ws-evil')).toBe(false);
        expect(isPathWithin('/ws', '/ws-evil/x')).toBe(false);
        expect(isPathWithin('/ws', '/wsx')).toBe(false);
    });

    it('rejects parents and escapes', () => {
        expect(isPathWithin('/ws', '/')).toBe(false);
        expect(isPathWithin('/ws', '/ws/..')).toBe(false);
        expect(isPathWithin('/ws', '/ws/a/../../etc')).toBe(false);
        expect(isPathWithin('/ws/a', '/ws')).toBe(false);
    });

    it('treats the filesystem root as containing everything', () => {
        expect(isPathWithin('/', '/etc/passwd')).toBe(true);
    });

    it('rejects empty input', () => {
        expect(isPathWithin('', '/ws')).toBe(false);
        expect(isPathWithin('/ws', '')).toBe(false);
    });

    it('uses the path flavour it is given', () => {
        expect(isPathWithin('/home/u/ws', '/home/u/ws/a', path.posix)).toBe(true);
        expect(isPathWithin('/home/u/ws', '/home/u/ws-evil', path.posix)).toBe(false);
        expect(isPathWithin('C:\\ws', 'C:\\ws\\a', path.win32)).toBe(true);
        expect(isPathWithin('C:\\ws', 'C:\\ws-evil\\a', path.win32)).toBe(false);
        expect(isPathWithin('C:\\ws', 'D:\\ws\\a', path.win32)).toBe(false);
        expect(isPathWithin('C:\\ws', 'C:\\ws\\..\\x', path.win32)).toBe(false);
    });
});

describe('joinWithin', () => {
    it('joins relative segments under the root', () => {
        expect(joinWithin('/ws', 'a/b.txt', path.posix)).toBe('/ws/a/b.txt');
        expect(joinWithin('/ws', ['a', 'b'], path.posix)).toBe('/ws/a/b');
        expect(joinWithin('/ws', '.', path.posix)).toBe('/ws');
    });

    it('folds an absolute segment under the root, like path.join', () => {
        expect(joinWithin('/ws', '/etc/passwd', path.posix)).toBe('/ws/etc/passwd');
    });

    it('refuses traversal, including to a prefix-sharing sibling', () => {
        expect(joinWithin('/ws', '../ws-evil', path.posix)).toBeNull();
        expect(joinWithin('/ws', '../ws-evil/x', path.posix)).toBeNull();
        expect(joinWithin('/ws', 'a/../../x', path.posix)).toBeNull();
        expect(joinWithin('/ws', '..', path.posix)).toBeNull();
        expect(joinWithin('C:\\ws', '..\\ws-evil', path.win32)).toBeNull();
    });

    it('refuses NUL bytes and non-strings', () => {
        expect(joinWithin('/ws', 'a\0b', path.posix)).toBeNull();
        expect(joinWithin('/ws', [undefined as unknown as string], path.posix)).toBeNull();
    });
});

describe('isSafePathSegment', () => {
    it('accepts ordinary names', () => {
        for (const n of ['tiny.en', 'large-v3-turbo', 'Alice Smith', '张三', 'a..b', '...']) {
            expect(isSafePathSegment(n)).toBe(true);
        }
    });

    it('rejects separators, dot names, NUL and non-strings', () => {
        for (const n of ['', '.', '..', '../x', 'a/b', 'a\\b', '..\\..\\x', 'a\0b', undefined, null, 3, ['a']]) {
            expect(isSafePathSegment(n)).toBe(false);
        }
    });
});

describe('symlink-aware containment', () => {
    let tmp: string;
    let root: string;
    let outside: string;

    beforeAll(() => {
        tmp = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'alma-contain-')));
        root = path.join(tmp, 'repo');
        outside = path.join(tmp, 'outside');
        fs.mkdirSync(path.join(root, 'src'), { recursive: true });
        fs.mkdirSync(outside);
        fs.writeFileSync(path.join(root, 'src', 'a.txt'), 'a');
        fs.symlinkSync(outside, path.join(root, 'escape'), 'dir');
        fs.symlinkSync(path.join(root, 'src'), path.join(root, 'inner'), 'dir');
    });

    afterAll(() => {
        fs.rmSync(tmp, { recursive: true, force: true });
    });

    it('resolves the existing prefix and keeps the rest', () => {
        expect(realPathLenient(path.join(root, 'escape', 'new', 'file.txt'))).toBe(path.join(outside, 'new', 'file.txt'));
        expect(realPathLenient(path.join(root, 'src', 'a.txt'))).toBe(path.join(root, 'src', 'a.txt'));
    });

    it('accepts real files and not-yet-existing files inside the root', () => {
        expect(realPathWithin(root, 'src/a.txt')).toBe(path.join(root, 'src', 'a.txt'));
        expect(realPathWithin(root, 'src/new/b.txt')).toBe(path.join(root, 'src', 'new', 'b.txt'));
        expect(realPathWithin(root, 'inner/a.txt')).toBe(path.join(root, 'inner', 'a.txt'));
    });

    it('refuses a path that escapes through a symlink', () => {
        expect(realPathWithin(root, 'escape/x.txt')).toBeNull();
        expect(realPathWithin(root, 'escape')).toBeNull();
    });

    it('refuses lexical escapes', () => {
        expect(realPathWithin(root, '../outside/x.txt')).toBeNull();
        expect(realPathWithin(root, '../repo-evil/x.txt')).toBeNull();
        expect(realPathWithin(root, outside)).toBeNull();
    });

    it('works when the root itself is reached through a symlink', () => {
        const alias = path.join(tmp, 'alias');
        fs.symlinkSync(root, alias, 'dir');
        expect(realPathWithin(alias, 'src/a.txt')).toBe(path.join(alias, 'src', 'a.txt'));
        expect(realPathWithin(alias, 'escape/x')).toBeNull();
    });

    it('refuses dangling symlinks pointing outside the root, while allowing internal ones and leafAsIs', () => {
        fs.symlinkSync(path.join(outside, 'not-yet-created.txt'), path.join(root, 'dangling-abs'));
        fs.symlinkSync('../outside/rel-created.txt', path.join(root, 'dangling-rel'));
        fs.symlinkSync(path.join(root, 'dangling-abs'), path.join(root, 'dangling-chain'));
        fs.symlinkSync('src/future.txt', path.join(root, 'dangling-inside'));
        fs.mkdirSync(path.join(root, 'sub', 'deep'), { recursive: true });
        fs.symlinkSync('..', path.join(root, 'sub', 'deep', 'up'), 'dir');
        fs.symlinkSync('../../outside/tricky.txt', path.join(root, 'sub', 'dangling-tricky'));
        fs.symlinkSync(path.join(root, 'loop-b'), path.join(root, 'loop-a'));
        fs.symlinkSync(path.join(root, 'loop-a'), path.join(root, 'loop-b'));

        expect(realPathWithin(root, 'dangling-abs')).toBeNull();
        expect(realPathWithin(root, 'dangling-rel')).toBeNull();
        expect(realPathWithin(root, 'dangling-chain')).toBeNull();
        expect(realPathWithin(root, 'sub/deep/up/dangling-tricky')).toBeNull();
        expect(realPathWithin(root, 'loop-a')).toBeNull();

        expect(realPathWithin(root, 'dangling-inside')).toBe(path.join(root, 'dangling-inside'));

        // leafAsIs lets rename/move/delete act on the symlink entry itself,
        // while still blocking escapes through a symlinked parent directory.
        expect(realPathWithin(root, 'escape', { leafAsIs: true })).toBe(path.join(root, 'escape'));
        expect(realPathWithin(root, 'dangling-abs', { leafAsIs: true })).toBe(path.join(root, 'dangling-abs'));
        expect(realPathWithin(root, 'escape/x.txt', { leafAsIs: true })).toBeNull();

        // resolveWorkspaceEntry enforces symlink containment on local workspaces.
        expect(resolveWorkspaceEntry(root, false, 'escape/x.txt')).toBeNull();
        expect(resolveWorkspaceEntry(root, false, 'dangling-abs')).toBeNull();
        expect(resolveWorkspaceEntry(root, false, 'escape', false, { leafAsIs: true })).toBe(path.join(root, 'escape'));
        expect(resolveWorkspaceEntry(root, false, 'escape/x.txt', false, { leafAsIs: true })).toBeNull();
    });
});

describe('resolveWorkspaceEntry', () => {
    const ws = path.resolve('/tmp/ct-ws/proj');

    it('resolves paths inside the workspace', () => {
        expect(resolveWorkspaceEntry(ws, false, 'src/a.ts')).toBe(path.join(ws, 'src', 'a.ts'));
        expect(resolveWorkspaceEntry('/home/u/proj', true, 'src/a.ts')).toBe('/home/u/proj/src/a.ts');
    });

    it('refuses the sibling-prefix escape the contract suite found (../proj-evil)', () => {
        expect(resolveWorkspaceEntry(ws, false, '../proj-evil')).toBeNull();
        expect(resolveWorkspaceEntry(ws, false, '../proj-evil/x.txt', true)).toBeNull();
        expect(resolveWorkspaceEntry('/home/u/proj', true, '../proj-evil')).toBeNull();
        expect(resolveWorkspaceEntry(ws, false, 'a/../../proj2')).toBeNull();
    });

    it('lets the workspace root through only when asked', () => {
        expect(resolveWorkspaceEntry(ws, false, '.')).toBeNull();
        expect(resolveWorkspaceEntry(ws, false, 'src/..')).toBeNull();
        expect(resolveWorkspaceEntry(ws, false, '.', true)).toBe(ws);
    });

    it('refuses empty and non-string input', () => {
        expect(resolveWorkspaceEntry(ws, false, '')).toBeNull();
        expect(resolveWorkspaceEntry(ws, false, undefined)).toBeNull();
        expect(resolveWorkspaceEntry(ws, false, ['a'])).toBeNull();
    });
});

describe('freeUploadName', () => {
    const taken = (names: string[]) => async (r: string) => names.includes(r);
    it('keeps a free name and numbers a taken one', async () => {
        const { freeUploadName } = await import('./pathContainment');
        expect(await freeUploadName('a.txt', taken([]))).toBe('a.txt');
        expect(await freeUploadName('d/a.txt', taken(['d/a.txt']))).toBe('d/a 2.txt');
        expect(await freeUploadName('d/a.txt', taken(['d/a.txt', 'd/a 2.txt']))).toBe('d/a 3.txt');
        expect(await freeUploadName('.env', taken(['.env']))).toBe('.env 2');
        expect(await freeUploadName('folder', taken(['folder']))).toBe('folder 2');
        expect(await freeUploadName('a.tar.gz', taken(['a.tar.gz']))).toBe('a.tar 2.gz');
    });
});
