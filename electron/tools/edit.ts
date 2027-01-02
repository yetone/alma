import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { resolveWorkspacePath, relativeToWorkspace, isHashlineEnabled } from './utils';
import { wfsReadTextFileForEdit, wfsWriteFile, assertWorkspaceFileExists as assertFileExists } from '../remote/workspaceFs';
import { applyHashlineEdits, computeLineHash, HashlineMismatchError, type HashlineEdit, parseTag } from './hashline';
import { editDiff, editNoMatchMessage, trimAllSpace } from './editDiff';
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
    // What changed, as a unified diff with the file's line numbers. Older
    // rows have `preview` instead, 400 characters around the change.
    diff: z.string().optional(),
    preview: z.string().optional(),
    start_line: z.number().optional(),
});

/** What a str_replace that wrote `updated` answers; the caller writes it. */
function strReplaceResult(resolved: string, original: string, updated: string, replacements: number, startLine: number) {
    const diff = editDiff(normalizeLineEndings(original), normalizeLineEndings(updated));
    return {
        file_path: relativeToWorkspace(resolved),
        replacements,
        changed: true,
        ...(diff ? { diff } : {}),
        start_line: startLine,
    };
}

/** An edit that leaves the file as it was is an error: nothing was done. */
function assertChanges(resolved: string, original: string, updated: string): void {
    if (updated !== original) return;
    throw new Error(
        `The edit leaves ${relativeToWorkspace(resolved)} exactly as it was, so nothing was changed: new_string gives the text that is already there.`
    );
}

const strReplaceTool = tool({
    description: 'Perform search-and-replace operations inside a file. Always inspect the file with Read first.',
    inputSchema: zodSchema(strReplaceInputSchema),
    outputSchema: zodSchema(strReplaceOutputSchema),
    execute: async ({ file_path, old_string, new_string = '', replace_all = false }) => {
        const resolved = resolveWorkspacePath(file_path);
        return withFileLock(resolved, async () => {
            await assertFileExists(resolved);

            const original = await wfsReadTextFileForEdit(resolved);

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
                    // An error, not a result: a "success" with 0 replacements
                    // is read as an edit that was made (#1629).
                    throw new Error(editNoMatchMessage(relativeToWorkspace(resolved), normalizedOriginal, normalizeLineEndings(old_string)));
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
                assertChanges(resolved, original, updated);
                const result = strReplaceResult(resolved, original, updated, 1, startLine + 1);
                await wfsWriteFile(resolved, updated);
                return result;
            }

            const searchString = useNormalized ? normalizedOldString : old_string;
            const workingContent = useNormalized ? normalizeLineEndings(original) : original;
            const originalLineEnding = original.includes('\r\n') ? '\r\n' : '\n';
            // Match in normalized LF space when the model supplied LF for a CRLF
            // file, then restore the file's line endings exactly once. Converting
            // the replacement to CRLF *before* restoring the whole string used to
            // turn every replacement newline into "\r\r\n" on Windows.
            const replacementForWorking = useNormalized ? normalizeLineEndings(new_string) : convertLineEndings(new_string, originalLineEnding);

            const changeIndex = workingContent.indexOf(searchString);
            const startLine = workingContent.slice(0, changeIndex).split('\n').length;
            let updated: string;
            let replacements = 1;
            if (replace_all) {
                updated = workingContent.split(searchString).join(replacementForWorking);
                replacements = occurrences;
            } else {
                updated = `${workingContent.slice(0, changeIndex)}${replacementForWorking}${workingContent.slice(changeIndex + searchString.length)}`;
            }
            if (useNormalized && originalLineEnding === '\r\n') {
                updated = updated.replace(/\n/g, '\r\n');
            }
            assertChanges(resolved, original, updated);
            const result = strReplaceResult(resolved, original, updated, replacements, startLine);
            await wfsWriteFile(resolved, updated);
            return result;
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

            const original = await wfsReadTextFileForEdit(resolved);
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
                const diff = editDiff(normalizedOriginal, result.lines, (line, number) => `${number}#${computeLineHash(number, line)}`);
                await wfsWriteFile(resolved, finalContent);

                const addedLines = result.lines.split('\n').length - normalizedOriginal.split('\n').length;
                const warningText = result.warnings?.length ? `\nWarnings: ${result.warnings.join('; ')}` : '';
                return {
                    result: `Applied ${edits.length} edit(s) to ${relativeToWorkspace(resolved)} (net ${addedLines >= 0 ? '+' : ''}${addedLines} lines)${warningText}${diff ? `\nThe change, with the file's current LINE#ID tags:\n${diff}` : ''}`,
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
