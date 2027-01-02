import { createReadStream } from 'node:fs';

export const MAX_TEXT_READ_LINES = 2000;
export const MAX_TEXT_READ_BYTES = 50 * 1024;

const READ_CHUNK_BYTES = 128 * 1024;

type LineFormatter = (line: string, number: number) => string;

function countNewlines(buffer: Buffer, from = 0): number {
    // latin1 keeps every byte one code unit, so this counts 0x0a exactly. V8's
    // regex engine scans the chunk in native code: 369 MB of 9M-line log in
    // 38 ms here, against 207 ms for a JS byte loop.
    const matches = (from === 0 ? buffer : buffer.subarray(from)).toString('latin1').match(/\n/g);
    return matches ? matches.length : 0;
}

/** Line pagination must never advance past bytes that were not returned. */
export function readTextPage(
    text: string,
    offset = 1,
    limit = MAX_TEXT_READ_LINES,
    formatLine?: (line: string, number: number) => string
): { content: string } {
    const lines = text.split(/\r?\n/);
    const start = Math.max(0, Math.min(offset - 1, lines.length));
    const end = Math.min(lines.length, start + Math.min(limit, MAX_TEXT_READ_LINES));
    const output: string[] = [];
    let bytes = 0;
    for (let index = start; index < end; index++) {
        const line = formatLine ? formatLine(lines[index], index + 1) : lines[index];
        const nextBytes = bytes + (output.length ? 1 : 0) + Buffer.byteLength(line, 'utf8');
        if (nextBytes > MAX_TEXT_READ_BYTES) {
            if (!output.length) {
                return {
                    content: `[Line ${index + 1} exceeds ${MAX_TEXT_READ_BYTES / 1024}KB. No source content returned: line-based Read cannot paginate inside this line. Use bounded byte-range or structured extraction via Bash; this is NOT end of file.]`,
                };
            }
            break;
        }
        output.push(line);
        bytes = nextBytes;
    }
    const shownEnd = start + output.length;
    let content = output.join('\n');
    if (shownEnd < lines.length) {
        content += `\n\n[Showing lines ${start + 1}-${shownEnd} of ${lines.length}.${shownEnd < end ? ' (stopped before byte limit; no partial line returned)' : ''} Use offset=${shownEnd + 1} to continue.]`;
    }
    return { content };
}

/**
 * The same page as readTextPage, cut from a file read in 128 KB pieces: only
 * the page's own lines are kept in memory, every other line is counted. A
 * page of a 385 MB log costs the page, not the log (postmortem 750 fixed the
 * Go side; this keeps the Node tool on the same budget).
 */
export async function readTextPageFrom(
    source: AsyncIterable<Buffer>,
    offset = 1,
    limit = MAX_TEXT_READ_LINES,
    formatLine?: LineFormatter
): Promise<{ content: string }> {
    const start = Math.max(0, offset - 1);
    const end = start + Math.min(limit, MAX_TEXT_READ_LINES);
    let line = 0; // zero-based index of the line being read
    const output: string[] = [];
    let outputBytes = 0;
    let lineParts: Buffer[] = [];
    let lineBytes = 0;
    let counting = false; // page is full; only count the remaining newlines

    const tooLong = (lineNumber: number) =>
        `[Line ${lineNumber + 1} exceeds ${MAX_TEXT_READ_BYTES / 1024}KB. No source content returned: line-based Read cannot paginate inside this line. Use bounded byte-range or structured extraction via Bash; this is NOT end of file.]`;

    const takeLine = (raw: Buffer, newline: boolean): 'ok' | 'too-long' | 'stopped' => {
        if (newline && raw.length > 0 && raw[raw.length - 1] === 0x0d) {
            raw = raw.subarray(0, raw.length - 1);
        }
        let text = raw.toString('utf8');
        if (formatLine) text = formatLine(text, line + 1);
        const nextBytes = outputBytes + (output.length ? 1 : 0) + Buffer.byteLength(text, 'utf8');
        if (nextBytes > MAX_TEXT_READ_BYTES) {
            if (!output.length) return 'too-long';
            return 'stopped';
        }
        output.push(text);
        outputBytes = nextBytes;
        return 'ok';
    };

    for await (const chunk of source) {
        let pos = 0;
        while (pos < chunk.length) {
            if (counting) {
                line += countNewlines(chunk, pos);
                break;
            }
            if (line < start) {
                const newlines = countNewlines(chunk, pos);
                if (line + newlines < start) {
                    line += newlines;
                    break; // the whole chunk is before the page
                }
                // Only this boundary chunk needs the newline positions; every
                // chunk before it is counted in one native pass.
                let remaining = start - line;
                while (remaining > 0) {
                    const newline = chunk.indexOf(0x0a, pos);
                    pos = newline + 1;
                    remaining--;
                }
                line = start;
                continue;
            }
            if (line >= end) {
                line += countNewlines(chunk, pos);
                break;
            }
            const newline = chunk.indexOf(0x0a, pos);
            if (newline === -1) {
                const part = chunk.subarray(pos);
                lineParts.push(part);
                lineBytes += part.length;
                // The trailing CR aside (that can only make it shorter by one), the
                // raw line is already past the byte budget.
                if (lineBytes > MAX_TEXT_READ_BYTES + 1) {
                    if (!output.length) return { content: tooLong(line) };
                    lineParts = [];
                    lineBytes = 0;
                    counting = true;
                }
                break;
            }
            const part = chunk.subarray(pos, newline);
            if (part.length) {
                lineParts.push(part);
                lineBytes += part.length;
            }
            const raw = lineParts.length === 1 ? lineParts[0] : Buffer.concat(lineParts, lineBytes);
            lineParts = [];
            lineBytes = 0;
            const result = takeLine(raw, true);
            if (result === 'too-long') return { content: tooLong(line) };
            line++;
            pos = newline + 1;
            if (result === 'stopped') {
                counting = true;
                line += countNewlines(chunk, pos);
                break;
            }
        }
    }

    if (!counting && line >= start && line < end) {
        const raw = lineParts.length === 1 ? lineParts[0] : Buffer.concat(lineParts, lineBytes);
        if (takeLine(raw, false) === 'too-long') return { content: tooLong(line) };
    }

    const total = line + 1;
    const shownStart = Math.min(start, total);
    const shownEnd = shownStart + output.length;
    let content = output.join('\n');
    if (shownEnd < total) {
        const stopped = shownEnd < Math.min(total, end) ? ' (stopped before byte limit; no partial line returned)' : '';
        content += `\n\n[Showing lines ${shownStart + 1}-${shownEnd} of ${total}.${stopped} Use offset=${shownEnd + 1} to continue.]`;
    }
    return { content };
}

export function readTextPageFromFile(filePath: string, offset = 1, limit = MAX_TEXT_READ_LINES, formatLine?: LineFormatter): Promise<{ content: string }> {
    return readTextPageFrom(createReadStream(filePath, { highWaterMark: READ_CHUNK_BYTES }), offset, limit, formatLine);
}
