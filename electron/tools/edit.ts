import { tool, zodSchema } from 'ai';
import { diffArrays } from 'diff';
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

export function buildEditDiff(before: string, after: string): string {
    const [oldL, newL] = [before, after].map(x => normalizeLineEndings(x).split('\n'));
    let [p, s] = [0, 0];
    while (p < oldL.length && p < newL.length && oldL[p] === newL[p]) p++;
    const rem = Math.min(oldL.length, newL.length) - p;
    while (s < rem && oldL[oldL.length - 1 - s] === newL[newL.length - 1 - s]) s++;
    const [oEnd, nEnd] = [oldL.length - s, newL.length - s];
    if (p === oEnd && p === nEnd) return '';
    const [cs, a, b] = [Math.max(0, p - 2), oldL.slice(p, oEnd), newL.slice(p, nEnd)];
    const core =
        !a.length || !b.length || a.length * b.length > 262_144
            ? [...a.map(l => `-${l}`), ...b.map(l => `+${l}`)]
            : diffArrays(a, b).flatMap(c => c.value.map(l => `${c.added ? '+' : c.removed ? '-' : ' '}${l}`));
    const ops = [...oldL.slice(cs, p).map(l => ` ${l}`), ...core, ...oldL.slice(oEnd, oEnd + 2).map(l => ` ${l}`)];
    const hunks: Array<[number, number]> = [];
    for (let i = 0; i < ops.length; i++) {
        if (ops[i][0] === ' ') continue;
        const [st, en, last] = [Math.max(0, i - 2), Math.min(ops.length, i + 3), hunks.at(-1)];
        if (last && st <= last[1]) last[1] = Math.max(last[1], en);
        else hunks.push([st, en]);
    }
    const out: string[] = [];
    let [ol, nl, pos] = [cs + 1, cs + 1, 0];
    const step = (to: number) => {
        const prev = [ol, nl] as const;
        for (; pos < to; pos++) {
            if (ops[pos][0] !== '+') ol++;
            if (ops[pos][0] !== '-') nl++;
        }
        return prev;
    };
    const clip = (l: string) => {
        if (l.length <= 500) return l;
        const cut = l.charCodeAt(499) >= 0xd800 && l.charCodeAt(499) <= 0xdbff ? 499 : 500;
        return `${l.slice(0, cut)}... (+${l.length - cut} chars)`;
    };
    for (const [st, en] of hunks) {
        step(st);
        const [os, ns] = step(en);
        out.push(`@@ -${os},${ol - os} +${ns},${nl - ns} @@`, ...ops.slice(st, en).map(op => op[0] + clip(op.slice(1))));
    }
    for (let i = 0, total = 0; i < out.length; i++) {
        const next = total + (i > 0 ? 1 : 0) + out[i].length;
        if (i >= 41 || (i > 0 && next > 4_000)) return [...out.slice(0, i), `... (${out.length - i} more diff lines omitted)`].join('\n');
        total = next;
    }
    return out.join('\n');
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
                const rel = relativeToWorkspace(resolved);
                if (!matchResult) {
                    throw new Error(`old_string not found in ${rel}. Read the file to verify exact content and whitespace before retrying.`);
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
