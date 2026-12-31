import type { Stats } from 'node:fs';
import fs from 'node:fs/promises';
import path from 'node:path';
import fg from 'fast-glob';
import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { resolveWorkspacePath, relativeToWorkspace, getWorkspaceRoot, getWorkspaceHostId, coercedBoolean } from './utils';
import { assertBotPathAllowed, globPatternEscapes, isBotIsolatedRoot } from './botIsolation';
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

        const wsRoot = getWorkspaceRoot();
        if (isBotIsolatedRoot(wsRoot).ok && globPatternEscapes(pattern)) {
            throw new Error(`Access denied: this bot is isolated to its own workspace folder (${wsRoot})`);
        }
        const matches = await fg(pattern, {
            cwd: resolvedCwd,
            dot: true,
            onlyFiles: false,
            followSymbolicLinks: false,
            unique: true,
            suppressErrors: true,
        });

        const safeMatches = isBotIsolatedRoot(wsRoot).ok
            ? matches.filter(match => {
                  try {
                      assertBotPathAllowed(wsRoot, path.resolve(resolvedCwd, match));
                      return true;
                  } catch {
                      return false;
                  }
              })
            : matches;
        const limited = safeMatches.slice(0, limit);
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
