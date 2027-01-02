import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterAll, describe, expect, it } from 'vitest';
import { findSameFolder } from './sameFolder';

const base = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'same-folder-')));
afterAll(() => fs.rmSync(base, { recursive: true, force: true }));

const dir = path.join(base, 'cloud', 'notes');
const other = path.join(base, 'other', 'notes');
const link = path.join(base, 'link');
fs.mkdirSync(dir, { recursive: true });
fs.mkdirSync(other, { recursive: true });
fs.symlinkSync(path.join(base, 'cloud'), link, 'junction');

const row = (id: string, p: string, more: object = {}) => ({ id, path: p, showInList: true, createdAt: '2026-01-01', ...more });

describe('findSameFolder', () => {
    it('finds the project through a link, either way round, and past a slash at the end', () => {
        expect(findSameFolder([row('a', dir)], path.join(link, 'notes'))?.id).toBe('a');
        expect(findSameFolder([row('a', path.join(link, 'notes'))], dir)?.id).toBe('a');
        expect(findSameFolder([row('a', dir)], dir + path.sep)?.id).toBe('a');
    });

    it('takes a listed project over a hidden one, and that over an archived one', () => {
        const archived = row('arch', dir, { archivedAt: '2026-12-31' });
        const hidden = row('hidden', dir, { showInList: false });
        const via = path.join(link, 'notes');
        expect(findSameFolder([archived, hidden, row('live', dir)], via)?.id).toBe('live');
        expect(findSameFolder([archived, hidden], via)?.id).toBe('hidden');
        expect(findSameFolder([archived], via)?.id).toBe('arch');
    });

    it('leaves other folders, other computers, worktrees and temporary ones alone', () => {
        const via = path.join(link, 'notes');
        expect(findSameFolder([row('b', other)], via)).toBeUndefined();
        expect(findSameFolder([row('r', dir, { remoteHostId: 'h' })], via)).toBeUndefined();
        expect(findSameFolder([row('w', dir, { isWorktree: true }), row('t', dir, { isTemporary: true })], via)).toBeUndefined();
        expect(findSameFolder([row('a', dir)], path.join(base, 'gone'))).toBeUndefined();
    });
});
