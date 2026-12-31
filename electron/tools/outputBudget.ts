/**
 * How much command output the model is allowed to read in one tool result.
 *
 * Nothing bounded this before. The foreground shell accumulates every byte a
 * command prints and handed all of it to the model verbatim; the background
 * shell keeps a 200,000-character-per-stream buffer and BashOutput returned
 * that whole buffer. So one `cargo test`, one `npm ci`, one accidental `cat` of
 * a binary could add ~100k tokens to the context -- permanently, since tool
 * results are replayed on every subsequent turn -- and nothing capped the sum.
 *
 * In a benchmark run one task's prompt reached 842k tokens by step 27. Each
 * completion then took 25-55s, and the agent got 40 steps out of its 15-minute
 * budget instead of the ~150 the work needed. It did not fail the task; it ran
 * out of clock reading its own scrollback.
 *
 * The remedy is to clip, keeping both ends: the head carries the command's echo
 * and the first error, the tail carries the verdict; the middle of a 200k-line
 * build log is almost never what the model is reading for. And to say so --
 * output that has been clipped but reports itself complete is a false receipt,
 * and a model that cannot tell reads a truncated log as the whole story.
 */
import { localOverflowArchivePath, recordUpstreamSpills, spillOverflow, type SpillResult, type UpstreamSpillMap } from './overflowStore';

export const MODEL_OUTPUT_BUDGET = 30_000;

/** Share of the budget spent on the beginning of the output; the rest is the tail. */
const HEAD_SHARE = 0.3;

const ANSI_ESCAPE_RE =
    // eslint-disable-next-line no-control-regex
    /\x1B(?:[@-Z\\-_]|\[[0-?]*[ -/]*[@-~])/g;

export type ClippedOutput = {
    text: string;
    /** Characters dropped from the middle. 0 when the output fit. */
    elided: number;
    /** Unclipped archive written before clipping, when spillOpts was supplied. */
    spill?: SpillResult | null;
};

export type ClipSpillOptions = {
    toolName: string;
    fieldKey: 'stdout' | 'stderr';
};

/**
 * Collapse carriage-return progress-bar overwrites (`\r` without `\n`) so
 * repeated in-place status updates stay on one line instead of expanding into
 * hundreds of lines that trip line limits. CRLF is normalized to LF first;
 * trailing `\r` or `\r<ANSI>` control-only frames (e.g. `\r\x1b[0m`) do not
 * erase visible content on that line.
 */
export function collapseCarriageReturns(text: string): string {
    if (!text.includes('\r')) return text;
    const lf = text.replace(/\r\n/g, '\n');
    if (!lf.includes('\r')) return lf;
    return lf
        .split('\n')
        .map(line => {
            if (!line.includes('\r')) return line;
            const segments = line.split('\r');
            for (let i = segments.length - 1; i >= 0; i--) {
                if (segments[i].replace(ANSI_ESCAPE_RE, '').length > 0) return segments[i];
            }
            return '';
        })
        .join('\n');
}

export function clipOutputForModel(text: string, budget: number = MODEL_OUTPUT_BUDGET, spillOpts?: ClipSpillOptions): ClippedOutput {
    const normalized = collapseCarriageReturns(text);
    if (normalized.length <= budget) return { text: normalized, elided: 0 };

    const headBudget = Math.floor(budget * HEAD_SHARE);
    const tailBudget = budget - headBudget;
    const head = normalized.slice(0, headBudget);
    const tail = normalized.slice(normalized.length - tailBudget);
    const elided = normalized.length - headBudget - tailBudget;
    const elidedLines = normalized.slice(headBudget, normalized.length - tailBudget).split('\n').length - 1;

    const spill = spillOpts ? spillOverflow({ toolName: spillOpts.toolName, fieldKey: spillOpts.fieldKey, content: normalized }) : null;
    const recovery = spill
        ? `Full output (${spill.lines} lines, ${spill.bytes} bytes) saved to ${spill.path}. ` +
          `Read that archive with offset/limit or grep/head/tail/sed if the middle matters.`
        : `Re-run with grep/head/tail/sed, or redirect to a file and Read the part you need, if the middle matters.`;

    const marker =
        `\n\n... [${elided} characters (${elidedLines} lines) elided from the middle of this output — ` +
        `only the first ${headBudget} and last ${tailBudget} characters are shown. ` +
        `${recovery}] ...\n\n`;

    return { text: `${head}${marker}${tail}`, elided, spill };
}

const RUN_SCRIPT_HARD_CAP_CHARS = 256_000;

export function hardCapRunScriptStream(value: string, fieldKey: 'stdout' | 'stderr'): string;
export function hardCapRunScriptStream(value: string | undefined, fieldKey: 'stdout' | 'stderr'): string | undefined;
export function hardCapRunScriptStream(value: string | undefined, fieldKey: 'stdout' | 'stderr'): string | undefined {
    if (!value || value.length <= RUN_SCRIPT_HARD_CAP_CHARS) return value;
    const spill = spillOverflow({ toolName: 'run_script', fieldKey, content: value });
    const pointer = spill ? `; full output saved to ${spill.path} — read it with Read offset/limit or grep` : '';
    return `${value.slice(0, RUN_SCRIPT_HARD_CAP_CHARS)}\n...[run_script ${fieldKey} hard-capped: ${value.length} chars${pointer}]`;
}

/**
 * Prepare a Bash/BashOutput/run_script result forwarded across the Go→Node
 * tool-result bridge: restores trusted out-of-band upstream spill provenance
 * and runs Node pre-clip or hard-cap spilling for any stream whose Go
 * redaction fell back to Node.
 */
export function prepareBridgeBashResult(toolName: string, result: unknown, upstreamSpills?: unknown, clipStreams?: unknown): unknown {
    if ((toolName !== 'Bash' && toolName !== 'BashOutput' && toolName !== 'run_script') || !result || typeof result !== 'object' || Array.isArray(result)) {
        return result;
    }
    const obj = result as Record<string, unknown>;
    if (toolName === 'run_script') {
        if (Array.isArray(clipStreams)) {
            for (const stream of ['stdout', 'stderr'] as const) {
                if (!clipStreams.includes(stream) || typeof obj[stream] !== 'string') continue;
                obj[stream] = hardCapRunScriptStream(obj[stream] as string, stream);
            }
        }
        return obj;
    }
    const spills: UpstreamSpillMap = {};

    if (upstreamSpills && typeof upstreamSpills === 'object' && !Array.isArray(upstreamSpills)) {
        const rec = upstreamSpills as Record<string, unknown>;
        for (const stream of ['stdout', 'stderr'] as const) {
            const raw = rec[stream];
            if (!raw || typeof raw !== 'object') continue;
            const entry = raw as { path?: unknown; bytes?: unknown; lines?: unknown };
            if (
                typeof entry.path !== 'string' ||
                typeof entry.bytes !== 'number' ||
                typeof entry.lines !== 'number' ||
                !Number.isSafeInteger(entry.bytes) ||
                !Number.isSafeInteger(entry.lines) ||
                entry.bytes <= 0 ||
                entry.lines <= 0
            ) {
                continue;
            }
            const archive = localOverflowArchivePath(entry.path);
            if (archive) {
                spills[stream] = { path: archive, bytes: entry.bytes, lines: entry.lines };
            }
        }
    }

    if (Array.isArray(clipStreams)) {
        for (const stream of ['stdout', 'stderr'] as const) {
            if (!clipStreams.includes(stream) || typeof obj[stream] !== 'string') continue;
            const clipped = clipOutputForModel(obj[stream] as string, undefined, { toolName, fieldKey: stream });
            obj[stream] = clipped.text;
            if (clipped.elided > 0) {
                if (typeof obj[`${stream}Complete`] === 'boolean') obj[`${stream}Complete`] = false;
                if (typeof obj[`${stream}Truncated`] === 'boolean') obj[`${stream}Truncated`] = true;
            }
            if (clipped.spill) {
                spills[stream] = clipped.spill;
            }
        }
    }

    recordUpstreamSpills(obj, spills);
    return obj;
}

/**
 * Prefix for a background shell whose own ring buffer overflowed. That loss
 * happens before this module ever sees the text -- the shell keeps the tail and
 * drops the head -- and clipping cannot bring it back, so it is worth naming
 * separately: the remedy is to re-run redirecting to a file, not to re-run with
 * a filter.
 */
export function bufferOverflowNotice(stream: 'stdout' | 'stderr', bufferLimit: number): string {
    return (
        `... [this command has produced more than ${bufferLimit} characters of ${stream}; ` +
        `everything before this point was dropped by the shell buffer and cannot be recovered. ` +
        `Re-run redirecting output to a file if you need the beginning.] ...\n\n`
    );
}
