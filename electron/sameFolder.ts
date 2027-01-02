/**
 * Two paths can name one folder: through a link (~/Dropbox for
 * ~/Library/CloudStorage/Dropbox), in another case on a disk that ignores it,
 * with a slash at the end. Go's twin is
 * server-go/internal/workspaces/samefolder.go.
 */
import fs from 'node:fs';
import path from 'node:path';

interface FolderRow {
    path: string;
    remoteHostId?: string | null;
    isTemporary?: boolean | null;
    isSession?: boolean | null;
    isWorktree?: boolean | null;
    showInList?: boolean | null;
    archivedAt?: string | null;
    createdAt?: string;
}

const isUNC = (p: string) => p.startsWith('\\\\') || p.startsWith('//');

const rank = (r: FolderRow) => (r.archivedAt ? 2 : r.showInList ? 0 : 1);

/**
 * The project on this computer whose folder is `folder`'s. One in the lists
 * wins over a hidden one, and that over an archived one. Only a folder of the
 * same name is looked at on disk: a project on a sleeping share must not hold
 * up adding another.
 */
export function findSameFolder<T extends FolderRow>(rows: readonly T[], folder: string): T | undefined {
    const stat = (p: string) => {
        try {
            return fs.statSync(p, { bigint: true });
        } catch {
            return undefined;
        }
    };
    const at = stat(folder);
    if (!at?.isDirectory()) return undefined;
    const names = new Set([path.basename(folder).toLowerCase()]);
    try {
        names.add(path.basename(fs.realpathSync(folder)).toLowerCase());
    } catch {
        // The name as given is enough.
    }
    return rows
        .filter(r => r.path && !r.remoteHostId && !r.isTemporary && !r.isSession && !r.isWorktree)
        .filter(r => isUNC(r.path) === isUNC(folder) && names.has(path.basename(r.path).toLowerCase()))
        .sort((a, b) => rank(a) - rank(b) || (a.createdAt ?? '').localeCompare(b.createdAt ?? ''))
        .find(r => {
            const s = stat(r.path);
            return !!s && s.dev === at.dev && s.ino === at.ino;
        });
}
