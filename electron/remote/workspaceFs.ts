import fs from 'node:fs/promises';
import path from 'node:path';
import { getWorkspaceHostId } from '../tools/utils';
import { getRemoteDaemon, type DaemonError } from './daemonManager';

/**
 * Workspace filesystem facade for the file tools (Read/Write/Edit/Glob/…).
 *
 * Every function routes on the current AsyncLocalStorage workspace context:
 * a local workspace hits node:fs directly (byte-for-byte the old behavior),
 * a remote workspace goes through the per-host daemon RPC. Errors from the
 * remote side carry the same `.code` values (ENOENT, EISDIR, …) so existing
 * error handling in the tools keeps working unchanged.
 */

export type WfsEntryType = 'file' | 'directory' | 'symlink' | 'other';

export interface WfsStat {
    type: WfsEntryType;
    size: number;
    mtimeMs: number;
    mtime: Date;
    isFile(): boolean;
    isDirectory(): boolean;
    isSymbolicLink(): boolean;
}

function toWfsStat(info: { type: WfsEntryType; size: number; mtimeMs: number }): WfsStat {
    return {
        type: info.type,
        size: info.size,
        mtimeMs: info.mtimeMs,
        mtime: new Date(info.mtimeMs),
        isFile: () => info.type === 'file',
        isDirectory: () => info.type === 'directory',
        isSymbolicLink: () => info.type === 'symlink',
    };
}

function localStatToWfs(st: import('node:fs').Stats): WfsStat {
    return toWfsStat({
        type: st.isDirectory() ? 'directory' : st.isFile() ? 'file' : st.isSymbolicLink() ? 'symlink' : 'other',
        size: st.size,
        mtimeMs: st.mtimeMs,
    });
}

type StatInfo = { type: WfsEntryType; size: number; mtimeMs: number };

export async function wfsStat(targetPath: string, hostId: string | null = getWorkspaceHostId()): Promise<WfsStat> {
    if (!hostId) return localStatToWfs(await fs.stat(targetPath));
    return toWfsStat(await getRemoteDaemon(hostId).call<StatInfo>('stat', { path: targetPath }));
}

export async function wfsLstat(targetPath: string, hostId: string | null = getWorkspaceHostId()): Promise<WfsStat> {
    if (!hostId) return localStatToWfs(await fs.lstat(targetPath));
    return toWfsStat(await getRemoteDaemon(hostId).call<StatInfo>('lstat', { path: targetPath }));
}

export async function wfsReadFile(targetPath: string, hostId: string | null = getWorkspaceHostId()): Promise<Buffer> {
    if (!hostId) return fs.readFile(targetPath);
    const result = await getRemoteDaemon(hostId).call<{ b64: string }>('readFile', { path: targetPath });
    return Buffer.from(result.b64, 'base64');
}

export async function wfsReadTextFile(targetPath: string, hostId: string | null = getWorkspaceHostId()): Promise<string> {
    return (await wfsReadFile(targetPath, hostId)).toString('utf8');
}

/**
 * wfsReadTextFile for a tool that writes the text back. Decoding a GBK or
 * Latin-1 file as UTF-8 turns its other characters into U+FFFD, and saving
 * that destroys them for good, so a file that is not UTF-8 is refused.
 */
export async function wfsReadTextFileForEdit(targetPath: string, hostId: string | null = getWorkspaceHostId()): Promise<string> {
    const bytes = await wfsReadFile(targetPath, hostId);
    try {
        // ignoreBOM keeps a BOM in the text, so it is written back.
        return new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(bytes);
    } catch {
        throw new Error(
            'File is not UTF-8 text (it may be GBK, Latin-1, UTF-16 or binary), so it was not changed: editing it here would corrupt the rest of its contents. ' +
                'Edit it with a script via Bash that reads and writes it in its original encoding.'
        );
    }
}

export async function wfsWriteFile(
    targetPath: string,
    content: string | Buffer,
    opts?: { mkdirp?: boolean },
    hostId: string | null = getWorkspaceHostId()
): Promise<void> {
    if (!hostId) {
        if (opts?.mkdirp) await fs.mkdir(path.dirname(targetPath), { recursive: true });
        await fs.writeFile(targetPath, content);
        return;
    }
    const b64 = (typeof content === 'string' ? Buffer.from(content, 'utf8') : content).toString('base64');
    await getRemoteDaemon(hostId).call('writeFile', { path: targetPath, b64, mkdirp: opts?.mkdirp ?? false });
}

export async function wfsMkdir(targetPath: string, hostId: string | null = getWorkspaceHostId()): Promise<void> {
    if (!hostId) {
        await fs.mkdir(targetPath, { recursive: true });
        return;
    }
    await getRemoteDaemon(hostId).call('mkdir', { path: targetPath, recursive: true });
}

export async function wfsUnlink(targetPath: string, hostId: string | null = getWorkspaceHostId()): Promise<void> {
    if (!hostId) {
        await fs.unlink(targetPath);
        return;
    }
    await getRemoteDaemon(hostId).call('rm', { path: targetPath });
}

export interface WfsGlobMatch {
    path: string;
    type: WfsEntryType;
    size?: number;
    mtimeMs?: number;
}

/** Remote-only glob (local Glob keeps using fast-glob directly). */
export async function wfsRemoteGlob(hostId: string, cwd: string, pattern: string, opts?: { limit?: number; dot?: boolean }): Promise<WfsGlobMatch[]> {
    return getRemoteDaemon(hostId).call<WfsGlobMatch[]>('glob', {
        cwd,
        pattern,
        limit: opts?.limit ?? 200,
        dot: opts?.dot ?? true,
    });
}

/** Same contract as utils.assertFileExists, but host-aware. */
export async function assertWorkspaceFileExists(resolved: string): Promise<void> {
    try {
        const stat = await wfsStat(resolved);
        if (!stat.isFile()) {
            throw new Error('Target path is not a file.');
        }
    } catch (error) {
        if ((error as DaemonError).code === 'ENOENT') {
            throw new Error('File does not exist.');
        }
        throw error;
    }
}
