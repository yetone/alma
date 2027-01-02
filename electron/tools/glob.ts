import type { Stats } from 'node:fs';
import fs from 'node:fs/promises';
import path from 'node:path';
import fg from 'fast-glob';
import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { resolveWorkspacePath, relativeToWorkspace, getWorkspaceHostId, coercedBoolean } from './utils';
import { wfsRemoteGlob } from '../remote/workspaceFs';
import { tagNativeTool } from './nativeTool';

type EntryType = 'file' | 'directory' | 'symlink' | 'other';

const globInputSchema = z.object({
    pattern: z.string().min(1),
    path: z.string().optional().default('.'),
    limit: z.number().int().positive().max(2000).optional().default(200),
    includeStats: coercedBoolean().optional().default(true),
});

const globOutputSchema = z.object({
    cwd: z.string(),
    pattern: z.string(),
    matches: z.array(
        z.object({
            path: z.string(),
            type: z.enum(['file', 'directory', 'symlink', 'other']),
            size: z.number().optional(),
            modifiedAt: z.string().optional(),
        })
    ),
});

const getEntryType = (stat: Stats): EntryType => {
    if (stat.isDirectory()) return 'directory';
    if (stat.isFile()) return 'file';
    if (stat.isSymbolicLink()) return 'symlink';
    return 'other';
};

export const globTool = tool({
    description: 'Find files by glob pattern relative to a workspace directory.',
    inputSchema: zodSchema(globInputSchema),
    outputSchema: zodSchema(globOutputSchema),
    execute: async ({ pattern, path: cwd = '.', limit = 200, includeStats = true }) => {
        const resolvedCwd = resolveWorkspacePath(cwd);

        // Remote workspace: the daemon walks the tree host-side and returns
        // entries with stats in one round trip.
        const hostId = getWorkspaceHostId();
        if (hostId) {
            const remoteMatches = await wfsRemoteGlob(hostId, resolvedCwd, pattern, { limit });
            return {
                cwd: relativeToWorkspace(resolvedCwd),
                pattern,
                matches: remoteMatches.map(match => ({
                    path: relativeToWorkspace(path.posix.resolve(resolvedCwd, match.path)),
                    type: match.type,
                    size: includeStats && match.type !== 'directory' ? match.size : undefined,
                    modifiedAt: includeStats && match.mtimeMs ? new Date(match.mtimeMs).toISOString() : undefined,
                })),
            };
        }

        // Stop at the limit instead of collecting every match first: fg() walks
        // the whole tree before slice(0, limit). In this repo `**/*.ts` has
        // 30,457 matches (mostly under node_modules); streaming returns 200 in
        // a fraction of the time without changing which paths can match.
        const limited: string[] = [];
        const stream = fg.stream(pattern, {
            cwd: resolvedCwd,
            dot: true,
            onlyFiles: false,
            followSymbolicLinks: false,
            unique: true,
            suppressErrors: true,
        });
        for await (const entry of stream) {
            const match = typeof entry === 'string' ? entry : entry.toString('utf8');
            limited.push(match);
            if (limited.length >= limit) break;
        }

        const detailed = await Promise.all(
            limited.map(async match => {
                const absolutePath = path.resolve(resolvedCwd, match);
                const stat = await fs.lstat(absolutePath);
                return {
                    path: relativeToWorkspace(absolutePath),
                    type: getEntryType(stat),
                    size: includeStats && !stat.isDirectory() ? stat.size : undefined,
                    modifiedAt: includeStats ? stat.mtime.toISOString() : undefined,
                };
            })
        );

        return {
            cwd: relativeToWorkspace(resolvedCwd),
            pattern,
            matches: detailed,
        };
    },
});
tagNativeTool(globTool, 'Glob'); // go-bridge(turns): native_glob.go (local workspaces)
