import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { resolveWorkspacePath, relativeToWorkspace, isHashlineEnabled } from './utils';
import { wfsReadTextFile, wfsWriteFile, assertWorkspaceFileExists as assertFileExists } from '../remote/workspaceFs';
import { applyHashlineEdits, HashlineMismatchError, type HashlineEdit, parseTag } from './hashline';
import { withFileLock } from './fileLock';
import { tagNativeTool } from './nativeTool';

// ============================================================================
// Fuzzy Matching Utilities (for str_replace mode, ported from avante.nvim)
// ============================================================================

function normalizeLineEndings(str: string): string {
    return str.replace(/\r\n/g, '\n').replace(/\r/g, '\n');
}

function convertLineEndings(str: string, lineEnding: '\n' | '\r\n'): string {
    const normalized = normalizeLineEndings(str);
    return lineEnding === '\r\n' ? normalized.replace(/\n/g, '\r\n') : normalized;
}

function trimTrailingSpace(str: string): string {
    return str.replace(/[ \t\r]+$/, '');
}

function trimAllSpace(str: string): string {
    return str.replace(/\s+/g, '');
}

function trimEscapes(str: string): string {
    return str
        .replace(/\/\/n/g, '/n')
        .replace(/\/\/r/g, '/r')
        .replace(/\/\/t/g, '/t')
        .replace(/\/"/g, '"')
        .replace(/\\"/g, '"')
        .replace(/\\n/g, '\n')
        .replace(/\\r/g, '\r')
        .replace(/\\t/g, '\t');
}

type CompareFn = (lineA: string, lineB: string) => boolean;

function tryFindMatch(originalLines: string[], targetLines: string[], compareFn: CompareFn): { startLine: number; endLine: number } | null {
    if (targetLines.length === 0) return null;
    if (originalLines.length < targetLines.length) return null;
    for (let i = 0; i <= originalLines.length - targetLines.length; i++) {
        let match = true;
        for (let j = 0; j < targetLines.length; j++) {
            if (!compareFn(originalLines[i + j], targetLines[j])) {
                match = false;
                break;
            }
        }
        if (match) return { startLine: i, endLine: i + targetLines.length - 1 };
    }
    return null;
}

function fuzzyMatch(originalLines: string[], targetLines: string[]): { startLine: number; endLine: number } | null {
    let result = tryFindMatch(originalLines, targetLines, (a, b) => a === b);
    if (result) return result;
    result = tryFindMatch(originalLines, targetLines, (a, b) => trimTrailingSpace(a) === trimTrailingSpace(b));
    if (result) return result;
    result = tryFindMatch(originalLines, targetLines, (a, b) => trimAllSpace(a) === trimAllSpace(b));
    if (result) return result;
    result = tryFindMatch(originalLines, targetLines, (a, b) => a === trimEscapes(b));
    if (result) return result;
    result = tryFindMatch(originalLines, targetLines, (a, b) => trimAllSpace(a) === trimAllSpace(trimEscapes(b)));
    return result;
}

// ============================================================================
// Shared helpers
// ============================================================================

const coercedBoolean = () =>
    z.preprocess(val => {
        if (typeof val === 'string') return val === 'true' || val === '1';
        return val;
    }, z.boolean());

const EDIT_DIFF_CONTEXT_LINES = 2;
const EDIT_DIFF_MAX_LINES = 40;
const EDIT_DIFF_MAX_LINE_CHARS = 500;
const EDIT_DIFF_MAX_TOTAL_CHARS = 4_000;
const EDIT_DIFF_MAX_MYERS_D = 256;

type DiffOp = { kind: ' ' | '-' | '+'; line: string };

function clipDiffLine(line: string): string {
    if (line.length <= EDIT_DIFF_MAX_LINE_CHARS) return line;
    let cut = EDIT_DIFF_MAX_LINE_CHARS;
    const code = line.charCodeAt(cut - 1);
    if (code >= 0xd800 && code <= 0xdbff) cut--;
    return `${line.slice(0, cut)}... (+${line.length - cut} chars)`;
}

function diffCoreOps(a: string[], b: string[]): DiffOp[] {
    const n = a.length;
    const m = b.length;
    if (n === 0 && m === 0) return [];
    if (n === 0) return b.map(line => ({ kind: '+', line }));
    if (m === 0) return a.map(line => ({ kind: '-', line }));

    const maxD = Math.min(n + m, EDIT_DIFF_MAX_MYERS_D);
    const offset = maxD;
    const v = new Int32Array(2 * maxD + 1);
    const trace: Int32Array[] = [];

    let foundD = -1;
    for (let d = 0; d <= maxD; d++) {
        trace.push(v.slice());
        for (let k = -d; k <= d; k += 2) {
            let x: number;
            if (k === -d || (k !== d && v[offset + k - 1] < v[offset + k + 1])) {
                x = v[offset + k + 1];
            } else {
                x = v[offset + k - 1] + 1;
            }
            let y = x - k;
            while (x < n && y < m && a[x] === b[y]) {
                x++;
                y++;
            }
            v[offset + k] = x;
            if (x >= n && y >= m) {
                foundD = d;
                break;
            }
        }
        if (foundD >= 0) break;
    }

    if (foundD < 0) {
        return [...a.map((line): DiffOp => ({ kind: '-', line })), ...b.map((line): DiffOp => ({ kind: '+', line }))];
    }

    const rev: DiffOp[] = [];
    let x = n;
    let y = m;
    for (let d = foundD; d > 0; d--) {
        const prevV = trace[d];
        const k = x - y;
        const prevK = k === -d || (k !== d && prevV[offset + k - 1] < prevV[offset + k + 1]) ? k + 1 : k - 1;
        const prevX = prevV[offset + prevK];
        const prevY = prevX - prevK;
        while (x > prevX && y > prevY) {
            rev.push({ kind: ' ', line: a[x - 1] });
            x--;
            y--;
        }
        if (x === prevX) {
            rev.push({ kind: '+', line: b[y - 1] });
            y--;
        } else {
            rev.push({ kind: '-', line: a[x - 1] });
            x--;
        }
    }
    while (x > 0 && y > 0) {
        rev.push({ kind: ' ', line: a[x - 1] });
        x--;
        y--;
    }
    rev.reverse();

    // Normalize each contiguous change run so deletions precede insertions.
    const ops: DiffOp[] = [];
    let i = 0;
    while (i < rev.length) {
        if (rev[i].kind === ' ') {
            ops.push(rev[i++]);
            continue;
        }
        const dels: DiffOp[] = [];
        const ins: DiffOp[] = [];
        while (i < rev.length && rev[i].kind !== ' ') {
            if (rev[i].kind === '-') dels.push(rev[i]);
            else ins.push(rev[i]);
            i++;
        }
        ops.push(...dels, ...ins);
    }
    return ops;
}

/** Build a compact unified diff between `before` and `after` (mirrors Go's buildEditDiff). */
export function buildEditDiff(before: string, after: string): string {
    const oldLines = normalizeLineEndings(before).split('\n');
    const newLines = normalizeLineEndings(after).split('\n');

    let prefix = 0;
    const minLen = Math.min(oldLines.length, newLines.length);
    while (prefix < minLen && oldLines[prefix] === newLines[prefix]) {
        prefix++;
    }

    let suffix = 0;
    while (
        suffix < oldLines.length - prefix &&
        suffix < newLines.length - prefix &&
        oldLines[oldLines.length - 1 - suffix] === newLines[newLines.length - 1 - suffix]
    ) {
        suffix++;
    }

    const oldEnd = oldLines.length - suffix;
    const newEnd = newLines.length - suffix;
    if (prefix === oldEnd && prefix === newEnd) {
        return '';
    }

    const prefixCtxStart = Math.max(0, prefix - EDIT_DIFF_CONTEXT_LINES);
    const suffixCtxEnd = Math.min(oldLines.length, oldEnd + EDIT_DIFF_CONTEXT_LINES);

    const ops: DiffOp[] = [];
    for (let i = prefixCtxStart; i < prefix; i++) ops.push({ kind: ' ', line: oldLines[i] });
    ops.push(...diffCoreOps(oldLines.slice(prefix, oldEnd), newLines.slice(prefix, newEnd)));
    for (let i = oldEnd; i < suffixCtxEnd; i++) ops.push({ kind: ' ', line: oldLines[i] });

    const oldLineAt: number[] = [];
    const newLineAt: number[] = [];
    let ol = prefixCtxStart + 1;
    let nl = prefixCtxStart + 1;
    for (const op of ops) {
        oldLineAt.push(ol);
        newLineAt.push(nl);
        if (op.kind !== '+') ol++;
        if (op.kind !== '-') nl++;
    }

    const hunks: Array<{ start: number; end: number }> = [];
    for (let i = 0; i < ops.length; i++) {
        if (ops[i].kind === ' ') continue;
        const start = Math.max(0, i - EDIT_DIFF_CONTEXT_LINES);
        const end = Math.min(ops.length, i + EDIT_DIFF_CONTEXT_LINES + 1);
        if (hunks.length > 0 && start <= hunks[hunks.length - 1].end) {
            hunks[hunks.length - 1].end = Math.max(hunks[hunks.length - 1].end, end);
        } else {
            hunks.push({ start, end });
        }
    }

    const out: string[] = [];
    for (const hunk of hunks) {
        let oldCount = 0;
        let newCount = 0;
        for (let i = hunk.start; i < hunk.end; i++) {
            if (ops[i].kind !== '+') oldCount++;
            if (ops[i].kind !== '-') newCount++;
        }
        out.push(`@@ -${oldLineAt[hunk.start]},${oldCount} +${newLineAt[hunk.start]},${newCount} @@`);
        for (let i = hunk.start; i < hunk.end; i++) {
            out.push(`${ops[i].kind}${clipDiffLine(ops[i].line)}`);
        }
    }

    const bounded: string[] = [];
    let totalChars = 0;
    const maxLines = EDIT_DIFF_MAX_LINES + 1;
    for (let i = 0; i < out.length; i++) {
        const line = out[i];
        const nextTotal = totalChars + (bounded.length > 0 ? 1 : 0) + line.length;
        if (bounded.length >= maxLines || (bounded.length > 0 && nextTotal > EDIT_DIFF_MAX_TOTAL_CHARS)) {
            bounded.push(`... (${out.length - i} more diff lines omitted)`);
            break;
        }
        bounded.push(line);
        totalChars = nextTotal;
    }
    return bounded.join('\n');
}

// ============================================================================
// str_replace mode (classic)
// ============================================================================

const strReplaceInputSchema = z.object({
    file_path: z.string(),
    old_string: z.string().min(1),
    new_string: z.string().optional().default(''),
    replace_all: coercedBoolean().optional().default(false),
});

const strReplaceOutputSchema = z.object({
    file_path: z.string(),
    replacements: z.number(),
    changed: z.boolean(),
    preview: z.string().optional(),
    start_line: z.number().optional(),
    diff: z.string().optional(),
});

const strReplaceTool = tool({
    description: 'Perform search-and-replace operations inside a file. Always inspect the file with Read first.',
    inputSchema: zodSchema(strReplaceInputSchema),
    outputSchema: zodSchema(strReplaceOutputSchema),
    execute: async ({ file_path, old_string, new_string = '', replace_all = false }) => {
        const resolved = resolveWorkspacePath(file_path);
        return withFileLock(resolved, async () => {
            await assertFileExists(resolved);

            const original = await wfsReadTextFile(resolved);

            let occurrences = original.split(old_string).length - 1;
            let normalizedOldString = old_string;
            let useNormalized = false;
            if (occurrences === 0) {
                normalizedOldString = normalizeLineEndings(old_string);
                const normalizedOriginal = normalizeLineEndings(original);
                occurrences = normalizedOriginal.split(normalizedOldString).length - 1;
                useNormalized = occurrences > 0;
            }

            if (occurrences === 0) {
                const normalizedOriginal = normalizeLineEndings(original);
                const originalLines = normalizedOriginal.split('\n');
                const targetLines = normalizeLineEndings(old_string).split('\n');
                const matchResult = fuzzyMatch(originalLines, targetLines);
                if (!matchResult) {
                    throw new Error(
                        `old_string not found in ${relativeToWorkspace(resolved)}. Read the file to verify exact content and whitespace before retrying.`
                    );
                }
                const { startLine, endLine } = matchResult;
                const originalLineEnding = original.includes('\r\n') ? '\r\n' : '\n';
                const newLines = normalizeLineEndings(new_string)
                    .split('\n')
                    .map(line => line.replace(/\s+$/, ''));
                const beforeLines = originalLines.slice(0, startLine);
                const afterLines = originalLines.slice(endLine + 1);
                const updatedLines = [...beforeLines, ...newLines, ...afterLines];
                let updated = updatedLines.join('\n');
                if (originalLineEnding === '\r\n') {
                    updated = updated.replace(/\n/g, '\r\n');
                }
                await wfsWriteFile(resolved, updated);
                const changeIndex = beforeLines.join('\n').length + (beforeLines.length > 0 ? 1 : 0);
                const anchorCandidate = new_string ? updated.indexOf(newLines[0]) : changeIndex;
                const anchor = anchorCandidate >= 0 ? anchorCandidate : changeIndex;
                const snippetStart = Math.max(0, anchor - 200);
                const snippet = updated.slice(snippetStart, snippetStart + 400);
                const diff = buildEditDiff(original, updated);
                return {
                    file_path: relativeToWorkspace(resolved),
                    replacements: 1,
                    changed: true,
                    preview: snippet,
                    start_line: startLine + 1,
                    ...(diff ? { diff } : {}),
                };
            }

            const searchString = useNormalized ? normalizedOldString : old_string;
            const workingContent = useNormalized ? normalizeLineEndings(original) : original;
            const originalLineEnding = original.includes('\r\n') ? '\r\n' : '\n';
            // Match in normalized LF space when the model supplied LF for a CRLF
            // file, then restore the file's line endings exactly once. Converting
            // the replacement to CRLF *before* restoring the whole string used to
            // turn every replacement newline into "\r\r\n" on Windows.
            const replacementForWorking = useNormalized ? normalizeLineEndings(new_string) : convertLineEndings(new_string, originalLineEnding);

            let changeIndex = workingContent.indexOf(searchString);
            const startLine = workingContent.slice(0, changeIndex).split('\n').length;
            let updated: string;
            let replacements = 1;
            if (replace_all) {
                updated = workingContent.split(searchString).join(replacementForWorking);
                replacements = occurrences;
                changeIndex = replacementForWorking ? updated.indexOf(replacementForWorking) : changeIndex;
            } else {
                updated = `${workingContent.slice(0, changeIndex)}${replacementForWorking}${workingContent.slice(changeIndex + searchString.length)}`;
            }
            if (useNormalized && originalLineEnding === '\r\n') {
                updated = updated.replace(/\n/g, '\r\n');
            }
            await wfsWriteFile(resolved, updated);
            const finalReplacement = convertLineEndings(new_string, originalLineEnding);
            const anchorCandidate = finalReplacement ? updated.indexOf(finalReplacement) : changeIndex;
            const anchor = anchorCandidate >= 0 ? anchorCandidate : changeIndex;
            const snippetStart = Math.max(0, anchor - 200);
            const snippet = updated.slice(snippetStart, snippetStart + 400);
            const diff = buildEditDiff(original, updated);
            return {
                file_path: relativeToWorkspace(resolved),
                replacements,
                changed: true,
                preview: snippet,
                start_line: startLine,
                ...(diff ? { diff } : {}),
            };
        });
    },
});
tagNativeTool(strReplaceTool, 'Edit'); // go-bridge(turns): native.go

// ============================================================================
// Hashline mode
// ============================================================================

const anchorSchema = z.string().describe('Line reference in LINE#ID format (e.g. "5#ZP") from read output');

const hashlineEditOpSchema = z.object({
    op: z
        .enum(['replace', 'append', 'prepend'])
        .describe(
            'replace: rewrite lines at pos (single) or pos..end (range). ' +
                'append: insert new lines after pos (or at EOF if pos omitted). ' +
                'prepend: insert new lines before pos (or at BOF if pos omitted).'
        ),
    pos: anchorSchema.optional().describe('Anchor line reference. Required for replace.'),
    end: anchorSchema.optional().describe('End of range (inclusive). Only for range replace.'),
    lines: z.array(z.string()).nullable().optional().describe('Replacement/insertion content. null or [] to delete lines.'),
});

const hashlineInputSchema = z.object({
    path: z.string().describe('Path to the file to edit'),
    edits: z.array(hashlineEditOpSchema).min(1).describe('Edit operations to apply (batched, bottom-up)'),
});

const hashlineOutputSchema = z.object({
    result: z.string(),
    changed: z.boolean(),
    firstChangedLine: z.number().optional(),
    diff: z.string().optional(),
});

export const hashlineEditTool = tool({
    description: `Applies precise file edits by referencing LINE#ID tags from read output. Each tag uniquely identifies a line.

WORKFLOW: Read file → get LINE#ID tags → submit edits referencing those tags.
OPERATIONS: replace (single/range), append (after pos or EOF), prepend (before pos or BOF).
Tags MUST match the most recent read output. Stale tags are rejected with updated references.`,
    inputSchema: zodSchema(hashlineInputSchema),
    outputSchema: zodSchema(hashlineOutputSchema),
    execute: async ({ path, edits: rawEdits }) => {
        const resolved = resolveWorkspacePath(path);
        return withFileLock(resolved, async () => {
            await assertFileExists(resolved);

            const original = await wfsReadTextFile(resolved);
            const normalizedOriginal = original.replace(/\r\n/g, '\n').replace(/\r/g, '\n');

            const edits: HashlineEdit[] = rawEdits.map(rawEdit => {
                const lines = rawEdit.lines === null || rawEdit.lines === undefined ? [] : rawEdit.lines;
                switch (rawEdit.op) {
                    case 'replace': {
                        if (!rawEdit.pos) throw new Error('replace requires a pos reference');
                        const pos = parseTag(rawEdit.pos);
                        const end = rawEdit.end ? parseTag(rawEdit.end) : undefined;
                        return { op: 'replace' as const, pos, end, lines };
                    }
                    case 'append': {
                        const pos = rawEdit.pos ? parseTag(rawEdit.pos) : undefined;
                        return { op: 'append' as const, pos, lines };
                    }
                    case 'prepend': {
                        const pos = rawEdit.pos ? parseTag(rawEdit.pos) : undefined;
                        return { op: 'prepend' as const, pos, lines };
                    }
                }
            });

            try {
                const result = applyHashlineEdits(normalizedOriginal, edits);
                if (normalizedOriginal === result.lines) {
                    let diagnostic = `No changes made to ${path}.`;
                    if (result.noopEdits?.length) {
                        diagnostic += '\n' + result.noopEdits.map(e => `Edit ${e.editIndex}: identical content at ${e.loc}`).join('\n');
                        diagnostic += '\nRe-read the file to see current state.';
                    }
                    return { result: diagnostic, changed: false };
                }

                let finalContent = result.lines;
                if (original.includes('\r\n')) {
                    finalContent = finalContent.replace(/\n/g, '\r\n');
                }
                await wfsWriteFile(resolved, finalContent);

                const addedLines = result.lines.split('\n').length - normalizedOriginal.split('\n').length;
                const warningText = result.warnings?.length ? `\nWarnings: ${result.warnings.join('; ')}` : '';
                const diff = buildEditDiff(normalizedOriginal, result.lines);
                return {
                    result: `Applied ${edits.length} edit(s) to ${relativeToWorkspace(resolved)} (net ${addedLines >= 0 ? '+' : ''}${addedLines} lines)${warningText}`,
                    changed: true,
                    firstChangedLine: result.firstChangedLine,
                    ...(diff ? { diff } : {}),
                };
            } catch (err) {
                if (err instanceof HashlineMismatchError) {
                    return { result: err.message, changed: false };
                }
                throw err;
            }
        });
    },
});

// go-bridge(turns): native_hashline.go (the tool is named Edit; the tag tells Go which one).
tagNativeTool(hashlineEditTool, 'EditHashline');

// ============================================================================
// Export: dynamically selects mode based on setting
// ============================================================================

/**
 * Returns the appropriate edit tool based on the hashline setting.
 * When hashline is enabled, uses LINE#HASH reference-based editing.
 * When disabled (default), uses classic str_replace matching.
 */
export function getEditTool() {
    if (isHashlineEnabled()) {
        return hashlineEditTool;
    }
    return strReplaceTool;
}

// Default export for backward compatibility — evaluated at import time.
// For dynamic mode switching, use getEditTool() instead.
export const editTool = strReplaceTool;
