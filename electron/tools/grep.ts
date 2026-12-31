import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import path from 'node:path';
import { resolveWorkspacePath, relativeToWorkspace, getWorkspaceHostId, spawnCommand, coercedBoolean } from './utils';
import { wfsStat } from '../remote/workspaceFs';
import { execOnHost } from '../remote/remoteHostService';
import { shq, remoteCdExpr } from '../remote/sshConfig';
import { tagNativeTool } from './nativeTool';

const grepInputSchema = z.object({
    pattern: z.string().min(1),
    path: z.string().optional().default('.'),
    glob: z.string().optional(),
    type: z.string().optional(),
    output_mode: z.enum(['content', 'files_with_matches', 'count']).optional().default('files_with_matches'),
    '-i': coercedBoolean().optional(),
    '-n': coercedBoolean().optional(),
    '-A': z.number().int().nonnegative().optional(),
    '-B': z.number().int().nonnegative().optional(),
    '-C': z.number().int().nonnegative().optional(),
    multiline: coercedBoolean().optional(),
    head_limit: z.number().int().positive().optional(),
    offset: z.number().int().nonnegative().optional().default(0),
});

const matchSchema = z.object({
    file: z.string(),
    line: z.number(),
    preview: z.string(),
});

const grepOutputSchema = z.object({
    cwd: z.string(),
    pattern: z.string(),
    mode: z.enum(['content', 'files_with_matches', 'count']),
    matches: z.array(matchSchema).optional(),
    files: z.array(z.string()).optional(),
    counts: z.array(z.object({ file: z.string(), count: z.number() })).optional(),
    rawOutput: z.string().optional(),
    truncated: z.boolean().optional(),
    engine: z.literal('ripgrep'),
});

/** The most rg output one Grep keeps (native.go grepMaxBytes): a big repository answered 432 MB once (Discord: tangcuyu). */
export const GREP_MAX_BYTES = 128 * 1024;

/**
 * The first maxLines lines (0: all), then at most GREP_MAX_BYTES, cut at a line's end (inside one long line, at a
 * character's start); cut says something was left out. native.go grepCut is the same.
 */
export function grepCut(out: Buffer, maxLines: number): { out: Buffer; cut: boolean } {
    let cut = false;
    if (maxLines > 0) {
        let i = 0;
        for (let n = 0; n < maxLines && i < out.length; n++) {
            const j = out.indexOf(10, i);
            if (j < 0) {
                i = out.length;
                break;
            }
            i = j + 1;
        }
        if (i < out.length) {
            out = out.subarray(0, i);
            cut = true;
        }
    }
    if (out.length > GREP_MAX_BYTES) {
        let end = out.lastIndexOf(10, GREP_MAX_BYTES - 1) + 1;
        if (end === 0) {
            end = GREP_MAX_BYTES;
            while (end > 0 && (out[end] & 0xc0) === 0x80) end--;
        }
        out = out.subarray(0, end);
        cut = true;
    }
    return { out, cut };
}

const countNewlines = (b: Buffer): number => {
    let n = 0;
    for (let i = b.indexOf(10); i >= 0; i = b.indexOf(10, i + 1)) n++;
    return n;
};

const parseContentOutput = (stdout: string, offset: number): z.infer<typeof matchSchema>[] => {
    const parsed: z.infer<typeof matchSchema>[] = [];
    for (const line of stdout.split('\n')) {
        if (!line.trim()) continue;
        const colonIndex = line.indexOf(':');
        if (colonIndex === -1) continue;
        const filePart = line.slice(0, colonIndex);
        const rest = line.slice(colonIndex + 1);
        const secondColon = rest.indexOf(':');
        if (secondColon === -1) continue;
        const lineNumber = Number(rest.slice(0, secondColon));
        if (Number.isNaN(lineNumber)) continue;
        const preview = rest.slice(secondColon + 1);
        parsed.push({ file: filePart, line: lineNumber, preview: preview.trim() });
    }
    return parsed.slice(offset);
};

/**
 * Translate the common subset of the tool's rg flags into a POSIX `grep -rE`
 * command line for remote hosts without ripgrep. Returns null when the query
 * uses rg-only features (type filters, multiline).
 */
function buildPosixGrepFallback(opts: {
    ignoreCase?: boolean;
    showLineNumbers?: boolean;
    after?: number;
    before?: number;
    context?: number;
    glob?: string;
    head_limit?: number;
    output_mode: 'content' | 'files_with_matches' | 'count';
    pattern: string;
    searchTarget: string;
    hasType: boolean;
    multiline: boolean;
}): string | null {
    if (opts.hasType || opts.multiline) return null;
    const gargs = ['-r', '-E', '--exclude-dir=.git'];
    if (opts.ignoreCase) gargs.push('-i');
    if (opts.output_mode === 'content' && (opts.showLineNumbers ?? true)) gargs.push('-n');
    if (typeof opts.after === 'number') gargs.push('-A', String(opts.after));
    if (typeof opts.before === 'number') gargs.push('-B', String(opts.before));
    if (typeof opts.context === 'number') gargs.push('-C', String(opts.context));
    if (opts.glob) gargs.push(`--include=${opts.glob}`);
    if (opts.head_limit) gargs.push('-m', String(opts.head_limit));
    if (opts.output_mode === 'files_with_matches') gargs.push('-l');
    else if (opts.output_mode === 'count') gargs.push('-c');
    gargs.push(opts.pattern, opts.searchTarget);
    return `grep ${gargs.map(shq).join(' ')}`;
}

export const grepTool = tool({
    description:
        'Search file contents with ripgrep. `pattern` is a regex (multiline=true for multi-line matches); filter by `glob`, `type`, and `path` (default workspace). `output_mode` defaults to `files_with_matches`; use `content` with `-n`/`-C` for matching lines and context. Use Glob to find files by name.',
    inputSchema: zodSchema(grepInputSchema),
    outputSchema: zodSchema(grepOutputSchema),
    execute: async ({
        pattern,
        path: targetPath = '.',
        glob,
        type,
        output_mode = 'files_with_matches',
        '-i': ignoreCase,
        '-n': showLineNumbers,
        '-A': after,
        '-B': before,
        '-C': context,
        multiline,
        head_limit,
        offset = 0,
    }) => {
        const resolvedPath = resolveWorkspacePath(targetPath);
        const hostId = getWorkspaceHostId();
        const pathApi = hostId ? path.posix : path;

        // Validate the resolved path and handle file vs directory
        let cwd: string;
        let searchTarget = '.';
        try {
            const stat = await wfsStat(resolvedPath);
            if (stat.isFile()) {
                // If the path points to a file, use its parent directory as cwd
                // and restrict the search to that specific file
                cwd = pathApi.dirname(resolvedPath);
                searchTarget = pathApi.basename(resolvedPath);
            } else if (stat.isDirectory()) {
                cwd = resolvedPath;
            } else {
                throw new Error(`Path "${targetPath}" is neither a file nor a directory.`);
            }
        } catch (error) {
            if ((error as NodeJS.ErrnoException).code === 'ENOENT') {
                throw new Error(`Path "${targetPath}" does not exist.`);
            }
            throw error;
        }

        const args = ['--color', 'never'];
        if (ignoreCase) args.push('-i');
        if (showLineNumbers ?? output_mode === 'content') args.push('-n');
        if (typeof after === 'number') args.push('-A', String(after));
        if (typeof before === 'number') args.push('-B', String(before));
        if (typeof context === 'number') args.push('-C', String(context));
        if (multiline) args.push('-U');
        if (glob) args.push('--glob', glob);
        if (type) args.push('-t', type);
        if (head_limit) args.push('-m', String(head_limit));

        if (output_mode === 'files_with_matches') {
            args.push('-l');
        } else if (output_mode === 'count') {
            args.push('-c');
        }

        args.push(pattern);
        args.push(searchTarget);

        // head_limit caps the whole answer (rg's -m only caps each file), and no answer is bigger than GREP_MAX_BYTES.
        const maxLines = head_limit ? head_limit + (output_mode === 'content' ? offset : 0) : 0;
        let stdout: string;
        let stderr: string;
        let exitCode: number;
        if (hostId) {
            // Remote workspace: run rg on the host; fall back to POSIX grep when
            // rg isn't installed there (covers everything but type filters and
            // multiline, which have no grep equivalent).
            const grepFallback = buildPosixGrepFallback({
                ignoreCase,
                showLineNumbers,
                after,
                before,
                context,
                glob,
                head_limit,
                output_mode,
                pattern,
                searchTarget,
                hasType: Boolean(type),
                multiline: Boolean(multiline),
            });
            const rgCommand = `rg ${args.map(shq).join(' ')}`;
            const script = `${remoteCdExpr(cwd)} || exit 96; if command -v rg >/dev/null 2>&1; then ${rgCommand}; else ${grepFallback ?? 'echo rg-required >&2; exit 94'}; fi`;
            const result = await execOnHost(hostId, script, { timeoutMs: 60_000 });
            if (result.exitCode === 96) throw new Error(`Path "${targetPath}" does not exist on the remote host.`);
            if (result.exitCode === 94)
                throw new Error(
                    'ripgrep (rg) is not installed on the remote host, and this query needs it (type filter / multiline). Install rg there, or search with plain grep via Bash.'
                );
            ({ stdout, stderr, exitCode } = result);
        } else {
            try {
                ({ stdout, stderr, exitCode } = await spawnCommand(
                    'rg',
                    args,
                    cwd,
                    b => b.length > GREP_MAX_BYTES || (maxLines > 0 && countNewlines(b) > maxLines)
                ));
            } catch (error) {
                if ((error as NodeJS.ErrnoException).code === 'ENOENT') {
                    throw new Error('ripgrep (rg) is not installed or not available in PATH.');
                }
                throw error;
            }
        }
        if (exitCode > 1) {
            throw new Error(stderr || 'ripgrep failed to execute');
        }
        const kept = grepCut(Buffer.from(stdout), maxLines);
        stdout = kept.out.toString();
        const truncated = kept.cut ? { truncated: true } : {};

        if (output_mode === 'files_with_matches') {
            const files = stdout
                .split('\n')
                .map(line => line.trim())
                .filter(Boolean)
                .map(line => relativeToWorkspace(pathApi.resolve(cwd, line)));
            return {
                cwd: relativeToWorkspace(cwd),
                pattern,
                mode: output_mode,
                files,
                ...truncated,
                engine: 'ripgrep',
            };
        }

        if (output_mode === 'count') {
            const counts = stdout
                .split('\n')
                .map(line => line.trim())
                .filter(Boolean)
                .map(line => {
                    const [file, countStr] = line.split(':');
                    return {
                        file: relativeToWorkspace(pathApi.resolve(cwd, file)),
                        count: Number(countStr ?? '0'),
                    };
                });
            return {
                cwd: relativeToWorkspace(cwd),
                pattern,
                mode: output_mode,
                counts,
                ...truncated,
                engine: 'ripgrep',
            };
        }

        const matches = parseContentOutput(stdout, offset).map(match => ({
            file: relativeToWorkspace(pathApi.resolve(cwd, match.file)),
            line: match.line,
            preview: match.preview,
        }));

        return {
            cwd: relativeToWorkspace(cwd),
            pattern,
            mode: output_mode,
            matches,
            rawOutput: stdout,
            ...truncated,
            engine: 'ripgrep',
        };
    },
});
tagNativeTool(grepTool, 'Grep'); // go-bridge(turns): native.go (local workspaces)
