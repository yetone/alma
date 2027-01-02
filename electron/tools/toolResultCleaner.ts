import { fullOutputOf } from './outputBudget';
import { maybeApplyRtk } from './rtkBridge';
import { redactSecrets, containsSecret } from './secretRedaction';
import { spillOverflow, stripAnsi, type SpillResult } from './overflowStore';

/** `log` is for what a command printed: compactLog. */
type TruncationStrategy = 'head' | 'head-tail' | 'log';
export type ToolResultSafetyMode = 'exact' | 'compact' | 'passthrough';
export const TOOL_RESULT_SAFETY_META_KEY = 'alma/outputSafetyMode';

interface ToolResultCleaningProfile {
    maxSerializedChars: number;
    defaultStringChars: number;
    minStringChars: number;
    stringLimits?: Record<string, number>;
    lineLimits?: Record<string, number>;
    strategies?: Record<string, TruncationStrategy>;
}

const BINARY_STRING_KEYS = new Set(['image_base64', 'audio_base64', 'file_base64', 'blob', 'binary']);

const PASSTHROUGH_TOOLS = new Set(['Screenshot', 'BrowserScreenshot', 'ChromeRelayScreenshot']);
const DESCRIPTION_DIRECTIVE_REGEX = /\[alma-output-safety:\s*(exact|compact|passthrough)\s*\]/i;
const toolSafetyModeOverrides = new Map<string, ToolResultSafetyMode>();

// Tools whose outputs are either canonical source text or are consumed programmatically
// by Alma itself (dynamic activation, memory bookkeeping, task/subagent linking, etc.).
const EXACT_TOOLS = new Set([
    'AttemptCompletion',
    'CreateThread',
    'DeleteThread',
    'EnterPlanMode',
    'ExitPlanMode',
    'Read',
    'ReadSettings',
    'ReadThread',
    'Recall',
    'Skill',
    'SlashCommand',
    'Task',
    'TaskOutput',
    'TodoWrite',
    'ToolSearch',
    'UpdateSettings',
]);

// Tools audited as lossy-safe: large observational output where truncation preserves utility.
const COMPACT_TOOLS = new Set([
    'Bash',
    'BashOutput',
    'BrowserEval',
    'BrowserRead',
    'BrowserReadDom',
    'ChromeRelayEval',
    'ChromeRelayRead',
    'ChromeRelayReadDom',
    'Glob',
    'Grep',
    'WebFetch',
    'WebSearch',
    // run_script defaulted to 'exact', so a script that printed a huge blob
    // (e.g. piping rg through console.log) went to the model VERBATIM — a
    // measured 2.6M-char stdout became ~800k context tokens in one turn and
    // could overflow the window outright. Its stdout is model-authored "final
    // result" output, so it gets a generous budget (runScriptProfile), but
    // past that it is cut in its middle and the full text goes to the overflow
    // store like every other compact tool's.
    'run_script',
]);

export function parseToolResultSafetyMode(value: unknown): ToolResultSafetyMode | undefined {
    if (value === 'exact' || value === 'compact' || value === 'passthrough') {
        return value;
    }
    return undefined;
}

export function extractToolResultSafetyDirective(text?: string): { text?: string; mode?: ToolResultSafetyMode } {
    if (!text) {
        return { text, mode: undefined };
    }

    const match = text.match(DESCRIPTION_DIRECTIVE_REGEX);
    const mode = parseToolResultSafetyMode(match?.[1]);
    if (!mode) {
        return { text, mode: undefined };
    }

    const cleanedText = text
        .replace(DESCRIPTION_DIRECTIVE_REGEX, '')
        .replace(/\n{3,}/g, '\n\n')
        .trim();

    return {
        text: cleanedText || undefined,
        mode,
    };
}

export function setToolResultSafetyModeOverride(toolName: string, mode?: ToolResultSafetyMode): void {
    if (!mode) {
        toolSafetyModeOverrides.delete(toolName);
        return;
    }
    toolSafetyModeOverrides.set(toolName, mode);
}

export function clearToolResultSafetyModeOverrides(): void {
    toolSafetyModeOverrides.clear();
}

const defaultProfile: ToolResultCleaningProfile = {
    maxSerializedChars: 6_000,
    defaultStringChars: 900,
    minStringChars: 220,
    stringLimits: {
        stdout: 1_500,
        stderr: 1_500,
        content: 1_800,
        markdown: 1_500,
        elements: 1_600,
        preview: 500,
        summary: 280,
        snippet: 280,
        result: 1_000,
        output: 1_200,
        error: 700,
        rawOutput: 1_200,
        text: 600,
        formattedContext: 1_000,
    },
    lineLimits: {
        stdout: 100,
        stderr: 100,
        content: 140,
        markdown: 120,
        elements: 120,
        preview: 60,
        result: 80,
        output: 80,
        rawOutput: 80,
        formattedContext: 80,
    },
    strategies: {
        stdout: 'log',
        stderr: 'log',
        content: 'head-tail',
        markdown: 'head',
        elements: 'head',
        preview: 'head-tail',
        result: 'head-tail',
        output: 'log',
        rawOutput: 'log',
        formattedContext: 'head',
    },
};

// Command output is what the model ran the command to read. These limits were
// 1,500 characters per stream and 3,800 for the whole result, which compacted
// an ordinary successful command — 71 lines, 2,388 bytes — into a tail plus an
// "INCOMPLETE MODEL-VISIBLE OUTPUT" notice, and the whole-result cap shrank both
// streams further whenever stdout and stderr were each well under their own
// limit. This is sized so a normal command's output arrives whole and only
// genuinely large output (a build log, a cat of a binary) is compacted and
// spilled, from the text outputBudget.ts clipped rather than the clipped one.
// The serialized cap leaves room for both streams at their limits plus JSON
// escaping, so it never squeezes outputs that each fit.
const bashProfile: ToolResultCleaningProfile = {
    ...defaultProfile,
    maxSerializedChars: 24_000,
    stringLimits: {
        ...defaultProfile.stringLimits,
        stdout: 12_000,
        stderr: 6_000,
    },
    lineLimits: {
        ...defaultProfile.lineLimits,
        stdout: 400,
        stderr: 200,
    },
};

// run_script stdout is what the model CHOSE to print as its final result — the
// whole point of the sandbox is that intermediate bulk stays out of context —
// so the budget is generous compared to raw Bash output. But it is still a hard
// ceiling: a script that accidentally prints megabytes gets truncated with the
// full text spilled to the overflow store (the marker tells the model how to
// read it back), instead of flooding the context window.
const runScriptProfile: ToolResultCleaningProfile = {
    ...defaultProfile,
    maxSerializedChars: 24_000,
    stringLimits: {
        ...defaultProfile.stringLimits,
        stdout: 16_000,
        stderr: 2_000,
    },
    lineLimits: {
        ...defaultProfile.lineLimits,
        stdout: 400,
        stderr: 120,
    },
};

// Web-page reads already go through Mozilla Readability, so the markdown we
// receive is the article body — clean signal, just potentially long. Keep
// truncation as a runaway-page safety net but allow normal articles through
// untouched. Same logic for the DOM AX-tree output below.
const pageReadProfile: ToolResultCleaningProfile = {
    ...defaultProfile,
    maxSerializedChars: 25_000,
    stringLimits: {
        ...defaultProfile.stringLimits,
        markdown: 20_000,
        summary: 240,
    },
    lineLimits: {
        ...defaultProfile.lineLimits,
        markdown: 1_500,
    },
};

const domProfile: ToolResultCleaningProfile = {
    ...defaultProfile,
    maxSerializedChars: 25_000,
    stringLimits: {
        ...defaultProfile.stringLimits,
        elements: 20_000,
    },
    lineLimits: {
        ...defaultProfile.lineLimits,
        elements: 1_500,
    },
};

const webSearchProfile: ToolResultCleaningProfile = {
    ...defaultProfile,
    maxSerializedChars: 3_400,
    stringLimits: {
        ...defaultProfile.stringLimits,
        snippet: 220,
        summary: 220,
        markdown: 500,
    },
    lineLimits: {
        ...defaultProfile.lineLimits,
        markdown: 60,
    },
};

const grepProfile: ToolResultCleaningProfile = {
    ...defaultProfile,
    maxSerializedChars: 5_000,
    stringLimits: {
        ...defaultProfile.stringLimits,
        preview: 220,
        rawOutput: 1_400,
    },
};

const globProfile: ToolResultCleaningProfile = {
    ...defaultProfile,
    maxSerializedChars: 9_000,
    defaultStringChars: 180,
    minStringChars: 80,
};

const mcpProfile: ToolResultCleaningProfile = {
    ...defaultProfile,
    maxSerializedChars: 2_600,
    defaultStringChars: 1_000,
};

function serialize(value: unknown): string {
    if (typeof value === 'string') return value;

    try {
        return JSON.stringify(value);
    } catch {
        return String(value);
    }
}

function scaleLimit(limit: number, scale: number, minLimit: number): number {
    return Math.max(minLimit, Math.floor(limit * scale));
}

function normalizeText(value: string): string {
    return stripAnsi(value).replace(/\r\n/g, '\n').replace(/\r/g, '\n');
}

/** Redraws of one line left as they are; past this only the last one is shown. */
const MAX_REDRAWS = 3;

/** What stays the same from one redraw of a progress line to the next. */
function redrawKey(frame: string): string {
    return frame
        .replace(/[0-9][0-9.,:]*[A-Za-z/%]*/g, '') // 45%, 450/1000, 00:01, 44.5it/s
        .replace(/[kKMGT]i?B/g, '')
        .replace(/[^A-Za-z\u0080-\u1fff\u2c00-\uffff]/g, ''); // bars and spinners are U+2000-U+2BFF
}

/**
 * Redraws of a progress line (separated by lone carriage returns) as a terminal
 * leaves them: the last one, with a note of how many went before. As lines of
 * their own, one download filled the whole line limit and pushed out what the
 * command said (#1629). Frames that differ in their words stay, each on its own
 * line: a file with old Mac line endings is one long "line" too.
 */
function foldRedraws(value: string): string {
    const foldLine = (line: string): string => {
        const shown: string[] = [];
        let run: string[] = [];
        let runKey = '';
        const flush = () => {
            if (run.length > MAX_REDRAWS) shown.push(`...[alma compacted ${run.length - 1} earlier redraws of this line]...`, run[run.length - 1]);
            else shown.push(...run);
            run = [];
        };
        for (const frame of line.split('\r')) {
            if (frame.trim() === '') continue; // the line wiped before its next redraw
            const key = redrawKey(frame);
            if (key !== runKey) flush();
            runKey = key;
            run.push(frame);
        }
        flush();
        return shown.join('\n');
    };
    return stripAnsi(value)
        .replace(/\r\n/g, '\n')
        .split('\n')
        .map(line => (line.includes('\r') ? foldLine(line) : line))
        .join('\n');
}

function buildCompactionMarker(toolName: string, leafKey: string | undefined, removedChars: number, spill?: SpillResult | null, elided = 0): string {
    // When the full pre-compaction content was spilled to disk, point the model
    // straight at it — reading the exact slice it needs beats re-fetching or
    // re-running the tool (the token waste this whole mechanism exists to avoid).
    if (spill) {
        return `\n...[alma compacted ${removedChars} chars — INCOMPLETE MODEL-VISIBLE OUTPUT; source EOF/page counts are NOT read coverage. ${elided ? `Output without ${elided} characters of its middle` : 'Full output'} (${spill.lines} lines, ${spill.bytes} bytes) saved to ${spill.path}. For full coverage, Read this existing archive with offset/limit through every page; grep/sed only establishes excerpt coverage. Do not re-fetch]...\n`;
    }

    let hint = '';

    if (toolName === 'Read' && leafKey === 'content') {
        hint = '; use offset/limit for the next slice';
    } else if ((toolName === 'Bash' || toolName === 'BashOutput') && (leafKey === 'stdout' || leafKey === 'stderr')) {
        hint = '; rerun narrower commands or use BashOutput filter';
    } else if (toolName === 'WebSearch' && leafKey === 'markdown') {
        hint = '; reduce max_results or disable include_markdown';
    }

    return `\n...[alma compacted ${removedChars} chars — INCOMPLETE MODEL-VISIBLE OUTPUT; no complete-read claim${hint}]...\n`;
}

function compactByLines(value: string, maxLines: number, strategy: TruncationStrategy, marker: string): string {
    const lines = value.split('\n');
    if (lines.length <= maxLines) return value;

    if (strategy === 'head') {
        return [...lines.slice(0, maxLines), marker.trim()].join('\n');
    }

    const headCount = Math.max(1, Math.ceil(maxLines * 0.65));
    const tailCount = Math.max(1, maxLines - headCount);
    return [...lines.slice(0, headCount), marker.trim(), ...lines.slice(-tailCount)].join('\n');
}

function compactByChars(value: string, maxChars: number, strategy: TruncationStrategy, marker: string): string {
    if (value.length <= maxChars) return value;

    const markerLength = marker.length;
    if (maxChars <= markerLength + 20) {
        // The marker is never cut, even past the budget: it ends in the spill
        // path, and a cut there pointed the model at a file that does not
        // exist ("…/tool-overflow/mcp__x__y" without "-text-<hash>.txt"), so
        // folding lost the output it had just saved (Discord: Wakkana).
        return `${value.slice(0, Math.max(0, maxChars - markerLength))}${marker}`;
    }

    if (strategy === 'head') {
        const headChars = Math.max(1, maxChars - markerLength);
        return `${value.slice(0, headChars)}${marker}`;
    }

    const availableChars = maxChars - markerLength;
    const headChars = Math.max(1, Math.floor(availableChars * 0.65));
    const tailChars = Math.max(1, availableChars - headChars);
    return `${value.slice(0, headChars)}${marker}${value.slice(-tailChars)}`;
}

/** Whether a cut at `at` would leave half a character on each side. */
function splitsPair(value: string, at: number): boolean {
    return at > 0 && /^[\ud800-\udbff][\udc00-\udfff]$/.test(value.slice(at - 1, at + 1));
}

/** `value`'s first `count` UTF-16 units, one less where that would split a character. */
function headOf(value: string, count: number): string {
    return value.slice(0, splitsPair(value, count) ? count - 1 : count);
}

/** `value`'s last `count` UTF-16 units, one less where that would split a character. */
function tailOf(value: string, count: number): string {
    const start = Math.max(0, value.length - count);
    return value.slice(splitsPair(value, start) ? start + 1 : start);
}

/**
 * A command's output, cut in its middle: the first third of the room carries
 * what ran and the first error, the last two thirds the verdict. Exactly one
 * marker, never cut. `total` is what the output was before redraws were folded;
 * `value` that fits by itself still gets the marker, as something is missing.
 */
function compactLog(value: string, total: number, maxLines: number, maxChars: number, marker: (removedChars: number) => string): string {
    const room = Math.max(0, maxChars - marker(total).length);
    const lines = value.split('\n');
    let head = value;
    let tail = '';
    if (lines.length > maxLines || value.length > room) {
        tail = value;
        if (lines.length > maxLines) {
            const headLines = Math.max(1, Math.floor(maxLines / 3));
            head = lines.slice(0, headLines).join('\n');
            tail = lines.slice(-Math.max(1, maxLines - headLines)).join('\n');
        }
        const headChars = Math.min(head.length, Math.max(Math.floor(room / 3), room - tail.length));
        head = headOf(head, headChars);
        tail = tailOf(tail, room - headChars);
    }
    return `${head}${marker(total - head.length - tail.length)}${tail}`;
}

function compactString(toolName: string, leafKey: string | undefined, value: string, profile: ToolResultCleaningProfile, scale: number, elided = 0): string {
    if (value.length === 0) return value;

    const normalized = normalizeText(value);
    const leafLimit = profile.stringLimits?.[leafKey || ''] ?? profile.defaultStringChars;
    const maxChars = scaleLimit(leafLimit, scale, profile.minStringChars);
    const maxLines = profile.lineLimits?.[leafKey || ''];
    const strategy = profile.strategies?.[leafKey || ''] ?? 'head-tail';

    if ((!maxLines || normalized.split('\n').length <= maxLines) && normalized.length <= maxChars) {
        return normalized;
    }

    // Spill the full field value so the dropped tail isn't lost. Content-addressed,
    // so the cleaner's scale-down loop (which re-compacts the same source value)
    // writes the file at most once. Returns null for small fields / on failure.
    const spill = spillOverflow({ toolName, fieldKey: leafKey, content: normalized });
    const scaledLines = maxLines ? scaleLimit(maxLines, scale, Math.min(12, maxLines)) : 0;
    if (strategy === 'log') {
        // The file keeps every redraw; only what the model reads is folded.
        const folded = value.includes('\r') ? foldRedraws(value) : normalized;
        return compactLog(folded, normalized.length, scaledLines || Infinity, maxChars, removed =>
            buildCompactionMarker(toolName, leafKey, removed, spill, elided)
        );
    }
    const marker = buildCompactionMarker(toolName, leafKey, Math.max(0, normalized.length - maxChars), spill);

    let compacted = normalized;
    if (scaledLines) {
        compacted = compactByLines(compacted, scaledLines, strategy, marker);
    }
    if (compacted.length > maxChars) {
        compacted = compactByChars(compacted, maxChars, strategy, marker);
    }

    return compacted;
}

function cleanValue(
    toolName: string,
    value: unknown,
    profile: ToolResultCleaningProfile,
    scale: number,
    path: string[] = [],
    seen: WeakSet<object> = new WeakSet()
): unknown {
    if (typeof value === 'string') {
        const leafKey = path[path.length - 1];
        if (leafKey && BINARY_STRING_KEYS.has(leafKey)) {
            return value;
        }
        return compactString(toolName, leafKey, value, profile, scale);
    }

    if (Array.isArray(value)) {
        return value.map((item, index) => cleanValue(toolName, item, profile, scale, [...path, String(index)], seen));
    }

    if (!value || typeof value !== 'object') {
        return value;
    }

    if (seen.has(value)) {
        return '[Circular]';
    }
    seen.add(value);

    const obj = value as Record<string, unknown>;

    // MCP / AI-SDK content blocks carrying binary payloads: preserve the
    // base64 field untouched. Truncating a base64 string mid-group yields
    // an invalid payload that gets rejected by providers (Anthropic error:
    // "content.N.image.source.base64: invalid base64 data"). The shape is
    // identified by the `type` discriminator, not the `data` key name — so
    // we can't just add `data` to BINARY_STRING_KEYS without over-matching
    // regular tool outputs.
    const typeVal = obj.type;
    if (typeof typeVal === 'string' && BINARY_CONTENT_BLOCK_TYPES.has(typeVal)) {
        const copy: Record<string, unknown> = {};
        for (const [key, nested] of Object.entries(obj)) {
            if (key === 'data' || key === 'blob') {
                copy[key] = nested;
            } else {
                copy[key] = cleanValue(toolName, nested, profile, scale, [...path, key], seen);
            }
        }
        return copy;
    }

    const entries = Object.entries(obj).map(([key, nestedValue]) => {
        const full = fullOutputOf(obj, key);
        return [
            key,
            full
                ? compactString(toolName, key, full.text, profile, scale, full.elided)
                : cleanValue(toolName, nestedValue, profile, scale, [...path, key], seen),
        ];
    });

    const cleaned: Record<string, unknown> = Object.fromEntries(entries);
    // Stream receipts describe the FINAL model-visible output, not just the
    // earlier shell buffer. A second compaction must not retain a true
    // Complete / false Truncated receipt from before it dropped content.
    // Compare transformed values, rather than recognizing marker text (which
    // could itself be user-authored output). ANSI/newline normalization alone
    // does not mean source content was omitted.
    for (const stream of ['stdout', 'stderr']) {
        if (typeof obj[stream] !== 'string' || cleaned[stream] === normalizeText(obj[stream])) continue;
        if (typeof obj[`${stream}Complete`] === 'boolean') cleaned[`${stream}Complete`] = false;
        if (typeof obj[`${stream}Truncated`] === 'boolean') cleaned[`${stream}Truncated`] = true;
    }
    return cleaned;
}

// Both the MCP spec types and the AI SDK tool-result-content types we emit
// downstream. Keep in sync with mcp-client.ts, read.ts, screenshot.ts and
// browser.ts.
//
// `file` is the shape the SDK actually wants now, and it carries its payload
// one level down in a tagged union (`data: { type: 'data', data }`). Leaving it
// out of this set was not merely untidy: the guard below is what stops the
// cleaner from descending into a base64 payload and rewriting it, and a rewrite
// there is exactly the corruption that wedges a thread forever (P0 0c1678ef).
// Screenshot and browser already emitted `file` parts, so they were walking in
// unprotected. The guard copies the whole `data` value verbatim, which skips
// the tagged object and its payload together.
//
// The deprecated flat shapes stay listed: old rows in the database still carry
// them, and they are replayed on every later turn of those threads.
const BINARY_CONTENT_BLOCK_TYPES = new Set([
    'image', // MCP spec
    'audio', // MCP spec
    'file', // AI SDK, current
    'image-data', // AI SDK, deprecated -- still present in stored rows
    'file-data', // AI SDK, deprecated -- still present in stored rows
]);

export function getToolResultSafetyMode(toolName: string): ToolResultSafetyMode {
    const override = toolSafetyModeOverrides.get(toolName);
    if (override) {
        return override;
    }

    if (PASSTHROUGH_TOOLS.has(toolName) || toolName.endsWith('Screenshot')) {
        return 'passthrough';
    }

    if (EXACT_TOOLS.has(toolName)) {
        return 'exact';
    }

    if (COMPACT_TOOLS.has(toolName)) {
        return 'compact';
    }

    if (toolName.includes('__')) {
        return 'compact';
    }

    // Default to exact for built-in/plugin tools we have not explicitly audited.
    return 'exact';
}

function getProfileForTool(toolName: string): ToolResultCleaningProfile | null {
    if (getToolResultSafetyMode(toolName) !== 'compact') {
        return null;
    }

    if (toolName === 'Bash' || toolName === 'BashOutput') return bashProfile;
    if (toolName === 'run_script') return runScriptProfile;
    if (toolName === 'WebFetch' || toolName === 'BrowserRead' || toolName === 'ChromeRelayRead') return pageReadProfile;
    if (toolName === 'BrowserReadDom' || toolName === 'ChromeRelayReadDom') return domProfile;
    if (toolName === 'WebSearch') return webSearchProfile;
    if (toolName === 'Grep') return grepProfile;
    if (toolName === 'Glob') return globProfile;
    if (toolName.includes('__')) return mcpProfile;

    return defaultProfile;
}

function canonicalJSON(value: unknown): string {
    if (Array.isArray(value)) return `[${value.map(canonicalJSON).join(',')}]`;
    if (value && typeof value === 'object') {
        const record = value as Record<string, unknown>;
        return `{${Object.keys(record)
            .filter(k => record[k] !== undefined)
            .sort()
            .map(k => `${JSON.stringify(k)}:${canonicalJSON(record[k])}`)
            .join(',')}}`;
    }
    return JSON.stringify(value) ?? 'null';
}

/**
 * The MCP result without structuredContent when a text part already holds the
 * same value as JSON; otherwise the result as it was. Only an exact echo is
 * dropped: a prose summary in content keeps its structuredContent beside it.
 */
export function dropEchoedStructuredContent(result: unknown): unknown {
    if (!result || typeof result !== 'object' || Array.isArray(result)) return result;
    const record = result as Record<string, unknown>;
    const structured = record.structuredContent;
    if (!structured || typeof structured !== 'object' || !Array.isArray(record.content)) return result;
    const want = canonicalJSON(structured);
    const echoed = record.content.some(part => {
        if (!part || typeof part !== 'object') return false;
        const p = part as Record<string, unknown>;
        if (p.type !== 'text' || typeof p.text !== 'string') return false;
        const text = p.text.trim();
        if (!text.startsWith('{') && !text.startsWith('[')) return false;
        try {
            return canonicalJSON(JSON.parse(text)) === want;
        } catch {
            return false;
        }
    });
    if (!echoed) return result;
    const { structuredContent: _dropped, ...rest } = record;
    return rest;
}

export function cleanToolResult(toolName: string, result: unknown, toolInput?: Record<string, unknown>): unknown {
    // If the native RTK binary already compressed the output, skip ALL post-processing.
    // RTK produces optimally compressed output — no truncation or re-compression needed.
    if ((toolName === 'Bash' || toolName === 'BashOutput') && result && typeof result === 'object') {
        const command = (toolInput as Record<string, unknown> | undefined)?.command as string | undefined;
        if (command && maybeApplyRtk(command) !== command) {
            return redactInPlace(result);
        }
    }

    const profile = getProfileForTool(toolName);
    if (!profile || result === null || result === undefined) {
        return redactInPlace(result);
    }

    // An MCP result that carries structuredContent also carries the same object
    // serialized as a text part (the spec asks servers to, for older clients).
    // The model is given the content parts only, so the copy just doubled the
    // size the budget below measures and folded the text early.
    if (profile === mcpProfile) result = dropEchoedStructuredContent(result);

    let scale = 1;
    let cleaned = cleanValue(toolName, result, profile, scale);

    while (serialize(cleaned).length > profile.maxSerializedChars && scale > 0.35) {
        scale = Number((scale * 0.8).toFixed(2));
        cleaned = cleanValue(toolName, result, profile, scale);
    }

    return redactInPlace(cleaned);
}

/**
 * Redaction WITHOUT compaction, for programmatic callers (run_script sandbox,
 * CLI /api/tools/invoke). Their results never enter model context, so the
 * size-driven compaction that splices '[alma compacted N chars]' into strings
 * must not run — it silently corrupts machine-read payloads (JSON, CSV, diffs)
 * mid-string with success=true. Secrets are still scrubbed: a credential
 * flowing into a sandbox script is as leaked as one flowing into the model.
 */
export function redactToolResult(result: unknown): unknown {
    return redactInPlace(result);
}

/**
 * Last stop before a tool result becomes model context — and therefore
 * conversation history, database rows, and whatever the user pastes into a bug
 * report. Every return path of cleanToolResult goes through here, including the
 * early ones, because a credential that skips redaction because RTK compressed
 * the output is still a leaked credential.
 */
// Encoded image payloads: Read/Screenshot `{ is_image, image_base64 }`, MCP
// `{ type: 'image', data }`, thumbnails. Binary, not prose — skipped outright
// (redactSecrets also refuses long base64 runs, this just avoids regex-scanning
// megabytes per tool call).
const isImagePayloadField = (key: string, parent: Record<string, unknown>): boolean =>
    key === 'image_base64' || key === 'thumbBase64' || (key === 'data' && parent.type === 'image' && typeof parent.data === 'string');

function redactInPlace(value: unknown): unknown {
    if (typeof value === 'string') return containsSecret(value) ? redactSecrets(value) : value;
    if (Array.isArray(value)) return value.map(redactInPlace);
    if (value && typeof value === 'object') {
        let changed = false;
        const out: Record<string, unknown> = {};
        const record = value as Record<string, unknown>;
        for (const [k, v] of Object.entries(record)) {
            const next = isImagePayloadField(k, record) ? v : redactInPlace(v);
            if (next !== v) changed = true;
            out[k] = next;
        }
        return changed ? out : value;
    }
    return value;
}
