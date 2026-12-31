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
});

const strReplaceTool = tool({
    description:
        'Replace text in a file. Always inspect the file with Read first. `old_string` must match exactly (CRLF files accept LF input and keep CRLF line endings). Replaces only the first match unless `replace_all` is true; empty `new_string` deletes `old_string`. Use Write only for full-file rewrites.',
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
                    return {
                        file_path: relativeToWorkspace(resolved),
                        replacements: 0,
                        changed: false,
                        preview: original.slice(0, 400),
                    };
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
                return {
                    file_path: relativeToWorkspace(resolved),
                    replacements: 1,
                    changed: true,
                    preview: snippet,
                    start_line: startLine + 1,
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
            return {
                file_path: relativeToWorkspace(resolved),
                replacements,
                changed: true,
                preview: snippet,
                start_line: startLine,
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
        .describe('replace: rewrite pos (or pos..end). append: insert after pos (EOF if omitted). prepend: insert before pos (BOF if omitted).'),
    pos: anchorSchema.optional().describe('Anchor LINE#ID tag from Read output (required for replace).'),
    end: anchorSchema.optional().describe('Inclusive end LINE#ID tag for range replace only.'),
    lines: z.array(z.string()).nullable().optional().describe('Replacement or inserted lines; null or [] deletes lines.'),
});

const hashlineInputSchema = z.object({
    path: z.string().describe('Path to the file to edit'),
    edits: z.array(hashlineEditOpSchema).min(1).describe('Edit operations to apply (batched, bottom-up)'),
});

const hashlineOutputSchema = z.object({
    result: z.string(),
    changed: z.boolean(),
    firstChangedLine: z.number().optional(),
});

export const hashlineEditTool = tool({
    description:
        "Applies precise file edits by referencing LINE#ID tags from Read output (e.g. `5#ZP` = line 5 plus a hash of that line's text; tag follows line content, not just line number). WORKFLOW: Read → copy `LINE#ID` tags into `pos`/`end` → submit `edits` in one call. OPERATIONS: `replace` (line at `pos`, or inclusive range `pos`..`end`; requires `pos`), `append` (after `pos`, or EOF if omitted), `prepend` (before `pos`, or BOF if omitted). `lines` holds replacement/inserted lines; null or [] deletes lines. Tags MUST match the most recent read output: if any tag is stale or mismatched, the ENTIRE batch is rejected without writing and the result returns updated tags — resubmit with the new tags. Edits are applied bottom-up, so tags within one call do not affect each other.",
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
                return {
                    result: `Applied ${edits.length} edit(s) to ${relativeToWorkspace(resolved)} (net ${addedLines >= 0 ? '+' : ''}${addedLines} lines)${warningText}`,
                    changed: true,
                    firstChangedLine: result.firstChangedLine,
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
