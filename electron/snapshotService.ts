/**
 * Snapshot Service for Alma
 *
 * Provides file snapshotting and rollback functionality for the agent.
 * Uses content-addressed storage (similar to Rustory/Git) for efficient
 * deduplication and incremental snapshots.
 *
 * Architecture:
 * - Content-addressed storage: files stored by SHA-256 hash
 * - Gzip compression for space efficiency
 * - Index-based change detection
 * - Workspace-scoped snapshots
 */

import { execFile } from 'node:child_process';
import fs from 'node:fs/promises';
import path from 'node:path';
import crypto from 'node:crypto';
import zlib from 'node:zlib';
import { promisify } from 'node:util';
import { compileIgnoreGlobs } from './snapshotIgnore';

const gzip = promisify(zlib.gzip);
const gunzip = promisify(zlib.gunzip);

export type SnapshotIgnoreMode = 'exclude' | 'gitignore' | 'off';

export function normalizeSnapshotIgnoreMode(value: unknown): SnapshotIgnoreMode {
    if (typeof value === 'string') {
        const v = value.trim().toLowerCase();
        if (v === 'exclude' || v === 'gitignore' || v === 'off') return v;
    }
    return 'exclude';
}

export function snapshotIgnoreModeFromSettingsJson(json: string | null | undefined): SnapshotIgnoreMode {
    if (!json) return 'exclude';
    try {
        const v = (JSON.parse(json) as { git?: { snapshotIgnoreMode?: unknown } } | null)?.git?.snapshotIgnoreMode;
        return normalizeSnapshotIgnoreMode(v);
    } catch {
        return 'exclude';
    }
}

let snapshotIgnoreModeReader: (() => Promise<SnapshotIgnoreMode> | SnapshotIgnoreMode) | null = null;

export function setSnapshotIgnoreModeReader(reader: (() => Promise<SnapshotIgnoreMode> | SnapshotIgnoreMode) | null): void {
    snapshotIgnoreModeReader = reader;
}

async function readSnapshotIgnoreMode(): Promise<SnapshotIgnoreMode> {
    if (!snapshotIgnoreModeReader) return 'exclude';
    try {
        return normalizeSnapshotIgnoreMode(await snapshotIgnoreModeReader());
    } catch {
        return 'exclude';
    }
}

const SNAPSHOT_IGNORE_PATTERNS: Record<string, true> = {
    '.alma-snapshots': true,
    '.alma-snapshots/': true,
    '/.alma-snapshots': true,
    '/.alma-snapshots/': true,
    '.alma-snapshots/*': true,
    '/.alma-snapshots/*': true,
    '.alma-snapshots/**': true,
    '/.alma-snapshots/**': true,
    '**/.alma-snapshots': true,
    '**/.alma-snapshots/': true,
    '**/.alma-snapshots/*': true,
    '**/.alma-snapshots/**': true,
};

export function hasSnapshotIgnoreEntry(content: string): boolean {
    for (const line of content.split('\n')) {
        const trimmed = line.trim();
        if (!trimmed || trimmed.startsWith('#') || trimmed.startsWith('!')) continue;
        if (Object.prototype.hasOwnProperty.call(SNAPSHOT_IGNORE_PATTERNS, trimmed)) return true;
    }
    return false;
}

interface GitExecResult {
    exitCode: number;
    stdout: string;
    spawnError?: NodeJS.ErrnoException;
}

function runGit(cwd: string, args: string[], timeoutMs = 3000): Promise<GitExecResult> {
    return new Promise<GitExecResult>(resolve => {
        execFile(
            'git',
            args,
            {
                cwd,
                timeout: timeoutMs,
                windowsHide: true,
                env: { ...process.env, GIT_TERMINAL_PROMPT: '0' },
            },
            (err, stdout) => {
                if (!err) {
                    resolve({ exitCode: 0, stdout: String(stdout ?? '') });
                    return;
                }
                const e = err as NodeJS.ErrnoException & { code?: number | string };
                if (typeof e.code === 'number') {
                    resolve({ exitCode: e.code, stdout: String(stdout ?? '') });
                    return;
                }
                resolve({ exitCode: -1, stdout: String(stdout ?? ''), spawnError: e });
            }
        );
    });
}

async function resolveGitInfoExcludeFS(workspaceRoot: string): Promise<string | null> {
    let dir: string | null = path.resolve(workspaceRoot);
    while (dir) {
        const dotGit = path.join(dir, '.git');
        try {
            const st = await fs.stat(dotGit);
            if (st.isDirectory()) {
                return path.join(dotGit, 'info', 'exclude');
            }
            if (st.isFile()) {
                const text = await fs.readFile(dotGit, 'utf8');
                const match = text.match(/^\s*gitdir:\s*(.+?)\s*$/m);
                if (match && match[1]) {
                    const gitDir = path.isAbsolute(match[1]) ? match[1] : path.resolve(dir, match[1]);
                    let commonDir = gitDir;
                    try {
                        const commonRaw = (await fs.readFile(path.join(gitDir, 'commondir'), 'utf8')).trim();
                        if (commonRaw) {
                            commonDir = path.isAbsolute(commonRaw) ? commonRaw : path.resolve(gitDir, commonRaw);
                        }
                    } catch {
                        // No commondir file; gitDir itself is the common dir
                    }
                    return path.join(commonDir, 'info', 'exclude');
                }
            }
        } catch {
            // No .git at this level
        }
        const parent = path.dirname(dir);
        dir = parent === dir ? null : parent;
    }
    return null;
}

async function resolveGitExcludePath(workspaceRoot: string): Promise<{ isRepo: boolean; excludePath: string | null; gitAvailable: boolean }> {
    const res = await runGit(workspaceRoot, ['rev-parse', '--is-inside-work-tree', '--git-path', 'info/exclude']);
    if (!res.spawnError) {
        if (res.exitCode !== 0) {
            return { isRepo: false, excludePath: null, gitAvailable: true };
        }
        const lines = res.stdout
            .split(/\r?\n/)
            .map(l => l.trim())
            .filter(Boolean);
        if (lines[0] !== 'true' || !lines[1]) {
            return { isRepo: false, excludePath: null, gitAvailable: true };
        }
        const excludePath = path.isAbsolute(lines[1]) ? lines[1] : path.resolve(workspaceRoot, lines[1]);
        return { isRepo: true, excludePath, gitAvailable: true };
    }
    const fallback = await resolveGitInfoExcludeFS(workspaceRoot);
    return { isRepo: fallback !== null, excludePath: fallback, gitAvailable: false };
}

// ============================================================================
// Types
// ============================================================================

export interface SnapshotMeta {
    id: string;
    timestamp: string;
    message: string;
    parentId: string | null;
    stats: {
        added: number;
        modified: number;
        deleted: number;
    };
}

export interface FileIndex {
    [filePath: string]: string; // path -> hash
}

export interface Snapshot extends SnapshotMeta {
    index: FileIndex;
}

export interface SnapshotDiff {
    added: string[];
    modified: string[];
    deleted: string[];
}

export interface RollbackResult {
    success: boolean;
    restoredFiles: string[];
    backupPath?: string;
    error?: string;
}

export class SnapshotTooLargeError extends Error {
    constructor(workspaceRoot: string) {
        super(`Workspace ${workspaceRoot} has more than ${SnapshotService.MAX_SNAPSHOT_FILES} files; snapshots are off for it`);
        this.name = 'SnapshotTooLargeError';
    }
}

export class SnapshotTimeoutError extends Error {
    constructor(workspaceRoot: string, timeoutMs: number) {
        super(`Snapshot of ${workspaceRoot} timed out after ${timeoutMs}ms`);
        this.name = 'SnapshotTimeoutError';
    }
}

// Node's local snapshot fallback when Go is unavailable or handed it back.
// A workspace on a blocked path (macOS TCC) can wedge a libuv worker forever;
// the turn waits for this promise before streaming, so it must not hang.
export const NODE_SNAPSHOT_TIMEOUT_MS = 60_000;

function withTimeout<T>(promise: Promise<T>, timeoutMs: number, onTimeout: () => Error): Promise<T> {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const timeout = new Promise<never>((_, reject) => {
        timer = setTimeout(() => reject(onTimeout()), timeoutMs);
    });
    return Promise.race([promise, timeout]).finally(() => clearTimeout(timer));
}

// ============================================================================
// Snapshot Service
// ============================================================================

export class SnapshotService {
    private workspaceRoot: string;
    private snapshotDir: string;
    private objectsDir: string;
    private snapshotsDir: string;
    private configPath: string;
    private currentIndexPath: string;
    private historyPath: string;

    // Cache for performance
    private currentIndex: FileIndex | null = null;
    private initialized = false;

    // File modification time cache for incremental scanning
    private mtimeCache: Map<string, number> = new Map();

    // Configuration
    private static readonly MAX_FILE_SIZE = 10 * 1024 * 1024; // 10MB - skip larger files
    private static readonly HASH_CONCURRENCY = 4; // Number of parallel hash operations
    private static readonly SCAN_CONCURRENCY = 4; // Number of parallel directory scans
    // A workspace with more files than this is not snapshotted. The scan holds
    // every path several times over (file list, index, copy, mtime cache, JSON
    // text), so a 700k-file workspace cost ~1 GB of main heap per user message
    // and two overlapping turns pushed it past V8's 4 GB cage (Discord: xhxgr).
    // Mutable only so tests can lower it.
    static MAX_SNAPSHOT_FILES = 100_000;
    // After a too-large scan, don't walk the workspace again for this long.
    private static readonly TOO_LARGE_RETRY_MS = 10 * 60 * 1000;
    private tooLargeAt = 0;
    // Concurrent turns in one workspace share a scan instead of running several.
    private inFlight: Promise<Snapshot> | null = null;

    // Default ignore patterns
    private ignorePatterns: RegExp[] = [
        /node_modules/,
        /\.git/,
        /\.alma-snapshots/,
        /dist/,
        /build/,
        /\.next/,
        /\.nuxt/,
        /\.cache/,
        /\.vscode/,
        /\.idea/,
        /out/,
        /coverage/,
        /__pycache__/,
        /\.pytest_cache/,
        /\.mypy_cache/,
        /\.venv/,
        /venv/,
        /\.turbo/,
        /vendor/,
        /target/,
        /\.DS_Store/,
        /Thumbs\.db/,
        /\.env\.local/,
        /\.env\.\w+\.local/,
    ];
    // config.json's ignorePatterns (snapshotIgnore.ts), on top of the
    // defaults above; read again at every scan, so an edit applies to the
    // next snapshot.
    private configIgnorePatterns: RegExp[] = [];

    constructor(workspaceRoot: string) {
        this.workspaceRoot = workspaceRoot;
        this.snapshotDir = path.join(workspaceRoot, '.alma-snapshots');
        this.objectsDir = path.join(this.snapshotDir, 'objects');
        this.snapshotsDir = path.join(this.snapshotDir, 'snapshots');
        this.configPath = path.join(this.snapshotDir, 'config.json');
        this.currentIndexPath = path.join(this.snapshotDir, 'index.json');
        this.historyPath = path.join(this.snapshotDir, 'history.json');
    }

    // ========================================================================
    // Initialization
    // ========================================================================

    async initialize(): Promise<void> {
        if (this.initialized) {
            // This instance outlives its workspace: a deleted thread's workspace
            // goes to the trash and the next thread of that title gets the same
            // path. Writing into the missing snapshots/ failed every snapshot
            // there (ENOENT), so start over on the new folder.
            try {
                await fs.access(this.snapshotsDir);
                return;
            } catch {
                this.initialized = false;
                this.currentIndex = null;
                this.mtimeCache.clear();
            }
        }

        // Create directory structure
        await fs.mkdir(this.objectsDir, { recursive: true });
        await fs.mkdir(this.snapshotsDir, { recursive: true });

        // Ensure .alma-snapshots is in .gitignore
        await this.ensureGitignore();

        // Load or create current index
        try {
            const indexData = await fs.readFile(this.currentIndexPath, 'utf8');
            this.currentIndex = JSON.parse(indexData);
        } catch {
            this.currentIndex = {};
            await this.saveCurrentIndex();
        }

        // Create config if not exists
        try {
            await fs.access(this.configPath);
        } catch {
            await fs.writeFile(
                this.configPath,
                JSON.stringify(
                    {
                        version: 1,
                        ignorePatterns: ['node_modules/**', '.git/**', 'dist/**', 'build/**', '.next/**', '*.log'],
                    },
                    null,
                    2
                )
            );
        }

        this.initialized = true;
    }

    /**
     * Ensure .alma-snapshots is ignored by Git according to git.snapshotIgnoreMode
     * ("exclude" -> <gitdir>/info/exclude, "gitignore" -> <workspace>/.gitignore, "off" -> no-op).
     * Never writes anything outside a Git repository or when .alma-snapshots is already ignored.
     */
    private async ensureGitignore(): Promise<void> {
        const entry = '.alma-snapshots';

        try {
            const mode = await readSnapshotIgnoreMode();
            if (mode === 'off') return;

            const repo = await resolveGitExcludePath(this.workspaceRoot);
            if (!repo.isRepo) return;

            // Check if .alma-snapshots is already ignored by any git ignore source
            // (.gitignore, parent .gitignore, info/exclude, global core.excludesFile).
            if (repo.gitAvailable) {
                const check = await runGit(this.workspaceRoot, ['check-ignore', '--', entry, `${entry}/__alma_ignore_probe__`]);
                if (!check.spawnError && check.exitCode === 0) return;
            } else {
                // Fallback when git binary is unavailable: check both .gitignore and info/exclude
                for (const candidate of [path.join(this.workspaceRoot, '.gitignore'), repo.excludePath]) {
                    if (!candidate) continue;
                    try {
                        const existing = await fs.readFile(candidate, 'utf8');
                        if (hasSnapshotIgnoreEntry(existing)) return;
                    } catch {
                        // Missing file
                    }
                }
            }

            const targetPath = mode === 'gitignore' ? path.join(this.workspaceRoot, '.gitignore') : repo.excludePath;
            if (!targetPath) return;

            let content = '';
            try {
                content = await fs.readFile(targetPath, 'utf8');
            } catch {
                // Target file doesn't exist yet
            }

            if (hasSnapshotIgnoreEntry(content)) return;

            if (mode === 'exclude') {
                await fs.mkdir(path.dirname(targetPath), { recursive: true });
            }
            const newContent = content ? (content.endsWith('\n') ? `${content}${entry}\n` : `${content}\n${entry}\n`) : `${entry}\n`;
            await fs.writeFile(targetPath, newContent, 'utf8');
        } catch (error) {
            // Silently fail - not critical if we can't update git ignore/exclude
            console.warn('Failed to update git ignore:', error);
        }
    }

    // ========================================================================
    // Core Operations
    // ========================================================================

    /**
     * Create a snapshot of the current workspace state
     */
    async createSnapshot(message: string, options?: { timeoutMs?: number }): Promise<Snapshot> {
        const run = this.inFlight ?? this.startSnapshot(message);
        const timeoutMs = options?.timeoutMs;
        if (timeoutMs === undefined) return run;
        return withTimeout(run, timeoutMs, () => new SnapshotTimeoutError(this.workspaceRoot, timeoutMs));
    }

    private startSnapshot(message: string): Promise<Snapshot> {
        const run = this.createSnapshotOnce(message);
        this.inFlight = run;
        const clear = () => {
            if (this.inFlight === run) this.inFlight = null;
        };
        run.then(clear, clear);
        return run;
    }

    private async createSnapshotOnce(message: string): Promise<Snapshot> {
        if (this.tooLargeAt && Date.now() - this.tooLargeAt < SnapshotService.TOO_LARGE_RETRY_MS) {
            throw new SnapshotTooLargeError(this.workspaceRoot);
        }
        await this.initialize();

        const timestamp = new Date().toISOString();
        const id = this.generateSnapshotId(timestamp, message);

        // Get current file index by scanning workspace
        const newIndex = await this.scanWorkspace();
        if (!newIndex) {
            this.tooLargeAt = Date.now();
            throw new SnapshotTooLargeError(this.workspaceRoot);
        }
        this.tooLargeAt = 0;

        // Calculate diff from previous index
        const diff = this.calculateDiff(this.currentIndex || {}, newIndex);

        // Store new/modified files (filePath is relative, need to convert to absolute)
        const filesToStore = [...diff.added, ...diff.modified];
        for (let i = 0; i < filesToStore.length; i++) {
            const filePath = filesToStore[i];
            const absolutePath = path.join(this.workspaceRoot, filePath);
            await this.storeFile(absolutePath);
            if ((i + 1) % 16 === 0) {
                await SnapshotService.yieldToEventLoop();
            }
        }

        // Get parent snapshot ID
        const parentId = await this.getLatestSnapshotId();

        // Create snapshot metadata
        const snapshot: Snapshot = {
            id,
            timestamp,
            message,
            parentId,
            stats: {
                added: diff.added.length,
                modified: diff.modified.length,
                deleted: diff.deleted.length,
            },
            index: { ...newIndex },
        };

        // Save snapshot
        await this.saveSnapshot(snapshot);

        // Update current index
        this.currentIndex = newIndex;
        await this.saveCurrentIndex();

        // Append to history
        await this.appendHistory(snapshot);

        console.log(`[Snapshot] Created snapshot ${id}: ${message}`);
        console.log(`[Snapshot] Stats: +${diff.added.length} ~${diff.modified.length} -${diff.deleted.length}`);

        return snapshot;
    }

    /**
     * Snapshot a single file before modification
     * This is called automatically by file operation hooks
     */
    async snapshotFile(filePath: string): Promise<string | null> {
        await this.initialize();

        const absolutePath = this.resolveToAbsolute(filePath);

        // Check if file exists
        try {
            await fs.access(absolutePath);
        } catch {
            // File doesn't exist, nothing to snapshot
            return null;
        }

        // Store the file and get its hash
        const hash = await this.storeFile(absolutePath);

        // Update current index
        const relativePath = this.resolveToRelative(absolutePath);
        if (this.currentIndex) {
            this.currentIndex[relativePath] = hash;
            await this.saveCurrentIndex();
        }

        return hash;
    }

    /**
     * Rollback to a specific snapshot
     */
    async rollbackToSnapshot(snapshotId: string, createBackup = true): Promise<RollbackResult> {
        await this.initialize();

        try {
            const snapshot = await this.loadSnapshot(snapshotId);
            if (!snapshot) {
                return { success: false, restoredFiles: [], error: `Snapshot ${snapshotId} not found` };
            }

            let backupPath: string | undefined;

            // One scan of the workspace as it is now. Only what differs from
            // the snapshot is backed up, written or deleted: copying and
            // rewriting every file made a rollback of a real project take
            // longer than the desktop waits for it (X: @LinChristi58144).
            const currentIndex = await this.scanWorkspaceOrThrow();
            const toWrite = Object.entries(snapshot.index).filter(([filePath, hash]) => currentIndex[filePath] !== hash);
            const toDelete = Object.keys(currentIndex).filter(filePath => !(filePath in snapshot.index));

            // Back up the current version of every file the rollback replaces or deletes
            if (createBackup) {
                const backupId = `backup-${Date.now()}`;
                backupPath = path.join(this.snapshotDir, 'backups', backupId);
                await fs.mkdir(backupPath, { recursive: true });

                const touched = [...toWrite.map(([filePath]) => filePath).filter(filePath => filePath in currentIndex), ...toDelete];
                for (const filePath of touched) {
                    const absolutePath = this.resolveToAbsolute(filePath);
                    const backupFilePath = path.join(backupPath, filePath);
                    await fs.mkdir(path.dirname(backupFilePath), { recursive: true });
                    try {
                        await fs.copyFile(absolutePath, backupFilePath);
                    } catch {
                        // File may have been deleted, skip
                    }
                }
            }

            const restoredFiles: string[] = [];
            const writes = new Set(toWrite.map(([filePath]) => filePath));

            // Restore files from snapshot; a file that already matches it counts as restored
            for (const [filePath, hash] of Object.entries(snapshot.index)) {
                if (!writes.has(filePath)) {
                    if (await this.hasObject(hash)) restoredFiles.push(filePath);
                    continue;
                }
                const absolutePath = this.resolveToAbsolute(filePath);
                const content = await this.readObject(hash);

                if (content !== null) {
                    await fs.mkdir(path.dirname(absolutePath), { recursive: true });
                    await fs.writeFile(absolutePath, content);
                    restoredFiles.push(filePath);
                }
            }

            // Delete files that don't exist in snapshot
            for (const filePath of toDelete) {
                try {
                    await fs.unlink(this.resolveToAbsolute(filePath));
                } catch {
                    // Ignore deletion errors
                }
            }

            // Update current index and clear mtime cache (files were restored, mtimes changed)
            this.currentIndex = { ...snapshot.index };
            this.mtimeCache.clear();
            await this.saveCurrentIndex();

            console.log(`[Snapshot] Rolled back to ${snapshotId}, restored ${restoredFiles.length} files`);

            return { success: true, restoredFiles, backupPath };
        } catch (error) {
            return {
                success: false,
                restoredFiles: [],
                error: error instanceof Error ? error.message : 'Unknown error',
            };
        }
    }

    /**
     * Rollback a single file to a specific snapshot or its last known state
     */
    async rollbackFile(filePath: string, snapshotId?: string): Promise<RollbackResult> {
        await this.initialize();

        const relativePath = this.resolveToRelative(filePath);
        const absolutePath = this.resolveToAbsolute(filePath);

        try {
            let hash: string | undefined;

            if (snapshotId) {
                const snapshot = await this.loadSnapshot(snapshotId);
                hash = snapshot?.index[relativePath];
            } else {
                // Find the most recent snapshot containing this file
                const snapshots = await this.listSnapshots();
                for (let i = snapshots.length - 1; i >= 0; i--) {
                    const snapshot = await this.loadSnapshot(snapshots[i].id);
                    if (snapshot?.index[relativePath]) {
                        hash = snapshot.index[relativePath];
                        break;
                    }
                }
            }

            if (!hash) {
                return {
                    success: false,
                    restoredFiles: [],
                    error: `No snapshot found containing ${relativePath}`,
                };
            }

            const content = await this.readObject(hash);
            if (content === null) {
                return {
                    success: false,
                    restoredFiles: [],
                    error: `Object ${hash} not found`,
                };
            }

            await fs.mkdir(path.dirname(absolutePath), { recursive: true });
            await fs.writeFile(absolutePath, content);

            return { success: true, restoredFiles: [relativePath] };
        } catch (error) {
            return {
                success: false,
                restoredFiles: [],
                error: error instanceof Error ? error.message : 'Unknown error',
            };
        }
    }

    /**
     * List all snapshots
     */
    async listSnapshots(): Promise<SnapshotMeta[]> {
        await this.initialize();

        try {
            const historyData = await fs.readFile(this.historyPath, 'utf8');
            return JSON.parse(historyData);
        } catch {
            return [];
        }
    }

    /**
     * Get a specific snapshot
     */
    async getSnapshot(snapshotId: string): Promise<Snapshot | null> {
        return this.loadSnapshot(snapshotId);
    }

    /**
     * Get diff between two snapshots or current state
     */
    async getDiff(fromSnapshotId?: string, toSnapshotId?: string): Promise<SnapshotDiff> {
        await this.initialize();

        let fromIndex: FileIndex;
        let toIndex: FileIndex;

        if (fromSnapshotId) {
            const snapshot = await this.loadSnapshot(fromSnapshotId);
            fromIndex = snapshot?.index || {};
        } else {
            fromIndex = {};
        }

        if (toSnapshotId) {
            const snapshot = await this.loadSnapshot(toSnapshotId);
            toIndex = snapshot?.index || {};
        } else {
            toIndex = await this.scanWorkspaceOrThrow();
        }

        return this.calculateDiff(fromIndex, toIndex);
    }

    /**
     * Clean up old snapshots (keep last N)
     */
    async cleanup(keepCount = 50): Promise<number> {
        await this.initialize();

        const snapshots = await this.listSnapshots();
        if (snapshots.length <= keepCount) {
            return 0;
        }

        const toDelete = snapshots.slice(0, snapshots.length - keepCount);

        for (const snapshot of toDelete) {
            const snapshotPath = path.join(this.snapshotsDir, `${snapshot.id}.json`);
            try {
                await fs.unlink(snapshotPath);
            } catch {
                // Ignore deletion errors
            }
        }

        // Update history
        const remaining = snapshots.slice(snapshots.length - keepCount);
        await fs.writeFile(this.historyPath, JSON.stringify(remaining, null, 2));

        // TODO: Clean up orphaned objects (requires reference counting)

        return toDelete.length;
    }

    // ========================================================================
    // Storage Layer
    // ========================================================================

    /**
     * Store a file in content-addressed storage
     */
    private async storeFile(absolutePath: string): Promise<string> {
        const content = await fs.readFile(absolutePath);
        const hash = await this.hashContent(content);

        const objectPath = this.getObjectPath(hash);

        // Check if object already exists (deduplication)
        try {
            await fs.access(objectPath);
            return hash; // Already stored
        } catch {
            // Need to store
        }

        // Compress and store
        const compressed = await gzip(content);
        await fs.mkdir(path.dirname(objectPath), { recursive: true });
        await fs.writeFile(objectPath, compressed);

        return hash;
    }

    /**
     * Read an object from storage
     */
    private async readObject(hash: string): Promise<Buffer | null> {
        const objectPath = this.getObjectPath(hash);

        try {
            const compressed = await fs.readFile(objectPath);
            return await gunzip(compressed);
        } catch {
            return null;
        }
    }

    /** Whether an object is in storage (readObject without the read). */
    private async hasObject(hash: string): Promise<boolean> {
        try {
            await fs.access(this.getObjectPath(hash));
            return true;
        } catch {
            return false;
        }
    }

    /**
     * Get the storage path for a hash
     */
    private getObjectPath(hash: string): string {
        // Shard by first 2 characters of hash for filesystem efficiency
        return path.join(this.objectsDir, hash.slice(0, 2), hash.slice(2));
    }

    /**
     * Hash file content using SHA-256
     */
    private async hashContent(content: Buffer): Promise<string> {
        // Buffer already describes the exact byte view; do not copy whole files
        // solely to accommodate the WebCrypto BufferSource declaration.
        return crypto.createHash('sha256').update(content).digest('hex');
    }

    // ========================================================================
    // Index Operations
    // ========================================================================

    /**
     * Scan workspace and build file index
     * Uses incremental scanning with parallel processing for performance
     */
    private async scanWorkspace(): Promise<FileIndex | null> {
        await this.loadConfigIgnorePatterns();
        const index: FileIndex = {};
        const previousIndex = this.currentIndex || {};
        let scannedCount = 0;
        let skippedCount = 0;
        let skippedLargeCount = 0;

        // Collect all files first, then process in parallel batches
        const filesToProcess: Array<{ fullPath: string; relativePath: string; stat: { mtimeMs: number; size: number } }> = [];

        let fileCount = 0;
        let tooLarge = false;
        const collectFiles = async (dir: string): Promise<void> => {
            if (tooLarge) return;
            let entries;
            try {
                entries = await fs.readdir(dir, { withFileTypes: true });
            } catch {
                return;
            }

            const dirs: string[] = [];
            const files: Array<{ fullPath: string; relativePath: string }> = [];

            for (const entry of entries) {
                const fullPath = path.join(dir, entry.name);
                const relativePath = path.relative(this.workspaceRoot, fullPath);

                if (this.shouldIgnore(relativePath)) {
                    continue;
                }

                if (entry.isDirectory()) {
                    dirs.push(fullPath);
                } else if (entry.isFile()) {
                    files.push({ fullPath, relativePath });
                }
            }

            fileCount += files.length;
            if (fileCount > SnapshotService.MAX_SNAPSHOT_FILES) {
                tooLarge = true;
                return;
            }

            // Stat files in parallel
            const fileStats = await Promise.all(
                files.map(async ({ fullPath, relativePath }) => {
                    try {
                        const stat = await fs.stat(fullPath);
                        return { fullPath, relativePath, stat: { mtimeMs: stat.mtimeMs, size: stat.size } };
                    } catch {
                        return null;
                    }
                })
            );

            for (const file of fileStats) {
                if (file) {
                    filesToProcess.push(file);
                }
            }

            // Scan subdirectories in parallel (with concurrency limit)
            const chunks = this.chunkArray(dirs, SnapshotService.SCAN_CONCURRENCY);
            for (const chunk of chunks) {
                await Promise.all(chunk.map(d => collectFiles(d)));
                await SnapshotService.yieldToEventLoop();
            }
        };

        const startTime = Date.now();
        await collectFiles(this.workspaceRoot);
        const collectDuration = Date.now() - startTime;
        if (tooLarge) {
            console.warn(`[Snapshot] ${this.workspaceRoot}: over ${SnapshotService.MAX_SNAPSHOT_FILES} files, snapshot skipped (${collectDuration}ms)`);
            return null;
        }

        // Process files in parallel batches
        const hashStartTime = Date.now();
        const chunks = this.chunkArray(filesToProcess, SnapshotService.HASH_CONCURRENCY);

        for (const chunk of chunks) {
            await Promise.all(
                chunk.map(async ({ fullPath, relativePath, stat }) => {
                    // Skip large files
                    if (stat.size > SnapshotService.MAX_FILE_SIZE) {
                        skippedLargeCount++;
                        return;
                    }

                    const cachedMtime = this.mtimeCache.get(relativePath);

                    // If mtime hasn't changed and we have a cached hash, reuse it
                    if (cachedMtime === stat.mtimeMs && previousIndex[relativePath]) {
                        index[relativePath] = previousIndex[relativePath];
                        skippedCount++;
                    } else {
                        try {
                            const content = await fs.readFile(fullPath);
                            index[relativePath] = await this.hashContent(content);
                            this.mtimeCache.set(relativePath, stat.mtimeMs);
                            scannedCount++;
                        } catch {
                            // Skip files we can't read
                        }
                    }
                })
            );
            await SnapshotService.yieldToEventLoop();
        }

        const hashDuration = Date.now() - hashStartTime;
        const totalDuration = Date.now() - startTime;

        console.log(
            `[Snapshot] Scanned workspace in ${totalDuration}ms ` +
                `(collect: ${collectDuration}ms, hash: ${hashDuration}ms) ` +
                `[hashed: ${scannedCount}, reused: ${skippedCount}, skipped-large: ${skippedLargeCount}]`
        );

        return index;
    }

    // Rollback and diff must never read a skipped scan as an empty workspace:
    // rollback deletes every file missing from the snapshot.
    private async scanWorkspaceOrThrow(): Promise<FileIndex> {
        const index = await this.scanWorkspace();
        if (!index) throw new SnapshotTooLargeError(this.workspaceRoot);
        return index;
    }

    /**
     * Split array into chunks for parallel processing
     */
    private chunkArray<T>(array: T[], chunkSize: number): T[][] {
        const chunks: T[][] = [];
        for (let i = 0; i < array.length; i += chunkSize) {
            chunks.push(array.slice(i, i + chunkSize));
        }
        return chunks;
    }

    private static async yieldToEventLoop(): Promise<void> {
        await new Promise<void>(resolve => setImmediate(resolve));
    }

    /**
     * Check if a path should be ignored
     */
    private shouldIgnore(relativePath: string): boolean {
        if (this.ignorePatterns.some(pattern => pattern.test(relativePath))) return true;
        if (this.configIgnorePatterns.length === 0) return false;
        const slashed = path.sep === '/' ? relativePath : relativePath.split(path.sep).join('/');
        return this.configIgnorePatterns.some(pattern => pattern.test(slashed));
    }

    /** Read config.json's ignorePatterns; a missing or broken file keeps none. */
    private async loadConfigIgnorePatterns(): Promise<void> {
        try {
            this.configIgnorePatterns = compileIgnoreGlobs(JSON.parse(await fs.readFile(this.configPath, 'utf8'))?.ignorePatterns);
        } catch {
            this.configIgnorePatterns = [];
        }
    }

    /**
     * Calculate diff between two indexes
     */
    private calculateDiff(fromIndex: FileIndex, toIndex: FileIndex): SnapshotDiff {
        const added: string[] = [];
        const modified: string[] = [];
        const deleted: string[] = [];

        // Find added and modified files
        for (const [path, hash] of Object.entries(toIndex)) {
            if (!(path in fromIndex)) {
                added.push(path);
            } else if (fromIndex[path] !== hash) {
                modified.push(path);
            }
        }

        // Find deleted files
        for (const path of Object.keys(fromIndex)) {
            if (!(path in toIndex)) {
                deleted.push(path);
            }
        }

        return { added, modified, deleted };
    }

    // ========================================================================
    // Persistence
    // ========================================================================

    private async saveCurrentIndex(): Promise<void> {
        await fs.writeFile(this.currentIndexPath, JSON.stringify(this.currentIndex || {}));
    }

    private async saveSnapshot(snapshot: Snapshot): Promise<void> {
        const snapshotPath = path.join(this.snapshotsDir, `${snapshot.id}.json`);
        await fs.writeFile(snapshotPath, JSON.stringify(snapshot));
    }

    private async loadSnapshot(snapshotId: string): Promise<Snapshot | null> {
        const snapshotPath = path.join(this.snapshotsDir, `${snapshotId}.json`);
        try {
            const data = await fs.readFile(snapshotPath, 'utf8');
            return JSON.parse(data);
        } catch {
            return null;
        }
    }

    private async appendHistory(snapshot: Snapshot): Promise<void> {
        const meta: SnapshotMeta = {
            id: snapshot.id,
            timestamp: snapshot.timestamp,
            message: snapshot.message,
            parentId: snapshot.parentId,
            stats: snapshot.stats,
        };

        let history: SnapshotMeta[] = [];
        try {
            const data = await fs.readFile(this.historyPath, 'utf8');
            history = JSON.parse(data);
        } catch {
            // Start fresh
        }

        history.push(meta);
        await fs.writeFile(this.historyPath, JSON.stringify(history, null, 2));
    }

    private async getLatestSnapshotId(): Promise<string | null> {
        const history = await this.listSnapshots();
        return history.length > 0 ? history[history.length - 1].id : null;
    }

    // ========================================================================
    // Helpers
    // ========================================================================

    private generateSnapshotId(timestamp: string, message: string): string {
        const data = `${timestamp}-${message}-${Math.random()}`;
        return crypto.createHash('sha256').update(data).digest('hex').slice(0, 16);
    }

    private resolveToAbsolute(filePath: string): string {
        if (path.isAbsolute(filePath)) {
            return filePath;
        }
        return path.join(this.workspaceRoot, filePath);
    }

    private resolveToRelative(filePath: string): string {
        if (path.isAbsolute(filePath)) {
            return path.relative(this.workspaceRoot, filePath);
        }
        return filePath;
    }
}

// ============================================================================
// Singleton Instance Management
// ============================================================================

const instances = new Map<string, SnapshotService>();

export function getSnapshotService(workspaceRoot: string): SnapshotService {
    if (!instances.has(workspaceRoot)) {
        instances.set(workspaceRoot, new SnapshotService(workspaceRoot));
    }
    return instances.get(workspaceRoot)!;
}

export function clearSnapshotService(workspaceRoot: string): void {
    instances.delete(workspaceRoot);
}
