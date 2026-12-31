import fs from 'node:fs/promises';
import path from 'node:path';
import os from 'node:os';
import { spawn } from 'node:child_process';
import { performance } from 'node:perf_hooks';
import { AsyncLocalStorage } from 'node:async_hooks';
import { z } from 'zod';
import { assertBotPathAllowed } from './botIsolation';

// AsyncLocalStorage to store the current thread's workspace
// This allows async tool executions to maintain correct workspace context.
// The context carries the workspace root plus the remote host it lives on
// (null = local filesystem) so every tool can route fs/exec correctly.
export interface WorkspaceContext {
    root: string;
    hostId: string | null;
}

const workspaceStorage = new AsyncLocalStorage<WorkspaceContext>();

/**
 * Optional resolver mapping a workspace root path to its remote host id.
 * Registered by the server at startup (it owns the DB); kept as a callback so
 * this leaf module never imports the database layer. Used when a caller enters
 * a workspace without stating the host explicitly (PTC invoke, subagents).
 */
let workspaceHostLookup: ((workspacePath: string) => string | null) | null = null;

export function setWorkspaceHostLookup(lookup: (workspacePath: string) => string | null): void {
    workspaceHostLookup = lookup;
}

function resolveHostId(workspacePath: string, hostId?: string | null): string | null {
    if (hostId !== undefined) return hostId;
    try {
        return workspaceHostLookup?.(workspacePath) ?? null;
    } catch {
        return null;
    }
}

// Default workspace (for backward compatibility)
export const DEFAULT_WORKSPACE_ROOT = process.env.APP_ROOT ? path.resolve(process.env.APP_ROOT) : path.resolve(process.cwd());

// Legacy export for backward compatibility
export const WORKSPACE_ROOT = DEFAULT_WORKSPACE_ROOT;

export const DEFAULT_MAX_BYTES = 200_000;

// ============================================================================
// Hashline edit mode toggle
// ============================================================================
let _hashlineEnabled = false;

export function setHashlineEnabled(enabled: boolean): void {
    _hashlineEnabled = enabled;
}

export function isHashlineEnabled(): boolean {
    return _hashlineEnabled;
}

// Get the current workspace root (from AsyncLocalStorage or default)
export function getWorkspaceRoot(): string {
    return workspaceStorage.getStore()?.root || DEFAULT_WORKSPACE_ROOT;
}

/** Remote host id of the current workspace, or null when it is local. */
export function getWorkspaceHostId(): string | null {
    return workspaceStorage.getStore()?.hostId ?? null;
}

// Run a function within a specific workspace context
export function runWithWorkspace<T>(workspacePath: string, fn: () => T, hostId?: string | null): T {
    return workspaceStorage.run({ root: workspacePath, hostId: resolveHostId(workspacePath, hostId) }, fn);
}

/**
 * Set the workspace for the CURRENT async flow via enterWith (not run()).
 *
 * The Vercel AI SDK executes tool `execute` callbacks while the response stream
 * is consumed by the HTTP pipe — which lives OUTSIDE the runWithWorkspaceAsync()
 * run() subtree, so a run()-scoped store is invisible there and getWorkspaceRoot()
 * falls back to DEFAULT (the app's own cwd). enterWith() pins the store onto the
 * request-handler async resource, an ancestor of both the generation and the
 * stream consumer, so tools (bash cwd, etc.) see the right workspace. This mirrors
 * how toolHooksContext propagates threadId to tools.
 */
export function enterWorkspace(workspacePath: string, hostId?: string | null): void {
    if (workspacePath) {
        workspaceStorage.enterWith({ root: workspacePath, hostId: resolveHostId(workspacePath, hostId) });
    }
}

// Async version for async functions
export async function runWithWorkspaceAsync<T>(workspacePath: string, fn: () => Promise<T>, hostId?: string | null): Promise<T> {
    return workspaceStorage.run({ root: workspacePath, hostId: resolveHostId(workspacePath, hostId) }, fn);
}

export function ensureInsideWorkspace(resolved: string) {
    const workspaceRoot = getWorkspaceRoot();
    const normalizedRoot = path.resolve(workspaceRoot);
    if (resolved === normalizedRoot) {
        return;
    }
    const rootWithSep = normalizedRoot.endsWith(path.sep) ? normalizedRoot : `${normalizedRoot}${path.sep}`;
    if (!resolved.startsWith(rootWithSep)) {
        throw new Error('Path is outside the workspace root.');
    }
}

/**
 * Git Bash prints Windows drives as `/d/Programs/...`, and a model that just
 * ran `pwd`/`find` there hands that spelling straight to Read/Edit/Glob. On
 * win32 `path.resolve('/d/x')` silently becomes `<current drive>:\d\x`, so
 * the tool answered "File does not exist." for a file that was right there.
 * Accept the MSYS spelling as what it means: `D:\Programs\...`.
 */
export function msysPathToWindows(targetPath: string, platform: NodeJS.Platform = process.platform): string {
    if (platform !== 'win32') return targetPath;
    const match = targetPath.match(/^\/([a-zA-Z])(?:\/(.*))?$/);
    if (!match) return targetPath;
    return `${match[1].toUpperCase()}:\\${(match[2] ?? '').replace(/\//g, '\\')}`;
}

// Expand ~ to home directory
function expandTilde(targetPath: string): string {
    if (targetPath.startsWith('~/') || targetPath === '~') {
        return path.join(os.homedir(), targetPath.slice(1));
    }
    return targetPath;
}

export function resolveWorkspacePath(targetPath: string): string {
    if (!targetPath || !targetPath.trim()) {
        throw new Error('Path is required.');
    }

    // Remote workspaces are always POSIX. `~` is left intact for the remote
    // daemon to expand against the REMOTE home directory — the local homedir
    // would be a different machine's path.
    if (getWorkspaceHostId()) {
        if (targetPath === '~' || targetPath.startsWith('~/')) {
            return targetPath;
        }
        if (targetPath.startsWith('/')) {
            return path.posix.normalize(targetPath);
        }
        return path.posix.resolve(getWorkspaceRoot(), targetPath);
    }

    // Expand ~ to home directory
    const expandedPath = msysPathToWindows(expandTilde(targetPath));

    // Allow absolute paths without workspace restriction
    // This enables the AI to access files anywhere on the system (e.g., ~/.zshrc)
    if (path.isAbsolute(expandedPath)) {
        const resolvedAbs = path.resolve(expandedPath);
        assertBotPathAllowed(getWorkspaceRoot(), resolvedAbs);
        return resolvedAbs;
    }

    // For relative paths, resolve against workspace root
    const workspaceRoot = getWorkspaceRoot();
    const resolved = path.resolve(workspaceRoot, expandedPath);
    assertBotPathAllowed(workspaceRoot, resolved);
    return resolved;
}

export function relativeToWorkspace(resolved: string): string {
    const workspaceRoot = getWorkspaceRoot();
    if (getWorkspaceHostId()) {
        return path.posix.relative(workspaceRoot, resolved) || '.';
    }
    return path.relative(workspaceRoot, resolved) || '.';
}

export async function assertFileExists(resolved: string) {
    try {
        const stat = await fs.stat(resolved);
        if (!stat.isFile()) {
            throw new Error('Target path is not a file.');
        }
    } catch (error) {
        if ((error as NodeJS.ErrnoException).code === 'ENOENT') {
            throw new Error('File does not exist.');
        }
        throw error;
    }
}

export function truncateText(text: string, limit = DEFAULT_MAX_BYTES): { text: string; truncated: boolean } {
    if (text.length <= limit) {
        return { text, truncated: false };
    }
    return { text: `${text.slice(0, limit)}\n…`, truncated: true };
}

export function nthIndexOf(source: string, search: string, occurrence: number): number {
    if (!search) return -1;
    let index = -1;
    for (let i = 0; i < occurrence; i++) {
        index = source.indexOf(search, index + 1);
        if (index === -1) break;
    }
    return index;
}

export function formatDuration(start: number): number {
    return Math.round(performance.now() - start);
}

/**
 * A Zod boolean schema that also accepts string values "true"/"false".
 * Some AI models incorrectly pass boolean parameters as strings.
 * Note: z.coerce.boolean() can't be used because Boolean("false") === true in JS.
 */
export function coercedBoolean() {
    return z.preprocess(val => {
        if (typeof val === 'string') {
            if (val === 'true') return true;
            if (val === 'false') return false;
        }
        return val;
    }, z.boolean());
}

/**
 * Runs command in cwd. With stopWhen, the output so far is checked as it comes and the command is stopped once
 * stopWhen says there is enough (its exit code is then 0).
 */
export async function spawnCommand(
    command: string,
    args: string[],
    cwd: string,
    stopWhen?: (stdout: Buffer) => boolean
): Promise<{ stdout: string; stderr: string; exitCode: number }> {
    // Validate that cwd is a directory to prevent ENOTDIR errors
    try {
        const stat = await fs.stat(cwd);
        if (!stat.isDirectory()) {
            throw new Error(`spawn cwd "${cwd}" is not a directory.`);
        }
    } catch (error) {
        if ((error as NodeJS.ErrnoException).code === 'ENOENT') {
            throw new Error(`spawn cwd "${cwd}" does not exist.`);
        }
        throw error;
    }

    return new Promise((resolve, reject) => {
        const child = spawn(command, args, { cwd, stdio: ['ignore', 'pipe', 'pipe'] });
        const chunks: Buffer[] = [];
        let stopped = false;
        let stderr = '';
        child.stdout?.on('data', (chunk: Buffer) => {
            if (stopped) return;
            chunks.push(chunk);
            if (stopWhen?.(Buffer.concat(chunks))) {
                stopped = true;
                child.kill();
            }
        });
        child.stderr?.on('data', chunk => {
            stderr += chunk.toString();
        });
        child.on('error', error => reject(error));
        child.on('close', code => {
            resolve({ stdout: Buffer.concat(chunks).toString(), stderr, exitCode: stopped ? 0 : (code ?? 0) });
        });
    });
}
