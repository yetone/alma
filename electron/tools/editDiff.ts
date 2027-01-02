import { redactSecrets } from './secretRedaction';

/**
 * What an Edit tells the model about the file it changed (#1629).
 *
 * A bare "success", or 400 characters cut around the change, makes a model
 * read the file again to see what it did. So an edit answers with a unified
 * diff whose lines carry the file's line numbers, and an old_string that is
 * not in the file is an error naming the closest lines.
 *
 * go-bridge(turns): edit_diff.go. Both must give the same text for the same
 * edit (testdata/edit_diff_fixture.json).
 */

/** Unchanged lines around a change. */
const CONTEXT = 3;
/** A diff stays this small: the model wrote most of it itself. */
const MAX_ROWS = 80;
const MAX_CHARS = 4_000;
/** UTF-16 units of one line; a minified file is one line. */
const MAX_LINE = 300;
/** Past this many removed and added lines the diff is not worked out. */
const MAX_EDITS = 1_000;
/** Lines shown of the text closest to an old_string that is not there. */
const MAX_CLOSEST = 20;

const count = (n: number, one: string): string => `${n} ${one}${n === 1 ? '' : 's'}`;
const isLowSurrogate = (s: string, i: number): boolean => {
    const c = s.charCodeAt(i);
    return c >= 0xdc00 && c <= 0xdfff;
};

/** The part of a line from `from` on, with a mark where something is left out. */
function clipLine(line: string, from = 0): string {
    if (from === 0 && line.length <= MAX_LINE) return line;
    const start = from > 0 && isLowSurrogate(line, from) ? from - 1 : from;
    let end = Math.min(line.length, start + MAX_LINE);
    if (end < line.length && isLowSurrogate(line, end)) end--;
    const before = start > 0 ? `[${count(start, 'character')}]…` : '';
    const after = end < line.length ? `…[${count(line.length - end, 'more character')}]` : '';
    return before + line.slice(start, end) + after;
}

/** Where to start showing a long line and the one it became: near what differs. */
function clipFrom(a: string, b: string): number {
    if (a.length <= MAX_LINE && b.length <= MAX_LINE) return 0;
    const max = Math.min(a.length, b.length);
    let same = 0;
    while (same < max && a.charCodeAt(same) === b.charCodeAt(same)) same++;
    return same > 200 ? same - 100 : 0;
}

/** The lines of an LF text, and whether its last one ends in a newline. */
function linesOf(text: string): { lines: string[]; newline: boolean } {
    if (text === '') return { lines: [], newline: true };
    const lines = text.split('\n');
    const newline = lines[lines.length - 1] === '';
    if (newline) lines.pop();
    return { lines, newline };
}

/**
 * Which lines of `a` went and which of `b` are new: Myers' shortest edit, or
 * null past MAX_EDITS.
 */
function changedLines(a: string[], b: string[]): { removed: boolean[]; added: boolean[] } | null {
    const removed = new Array<boolean>(a.length).fill(false);
    const added = new Array<boolean>(b.length).fill(false);
    if (a.length === 0 || b.length === 0) return { removed: removed.fill(true), added: added.fill(true) };
    const max = Math.min(a.length + b.length, MAX_EDITS);
    const mid = max + 1;
    const v = new Int32Array(2 * max + 3);
    // trace[d]: v[k] for k in -d-1..d+1, as round d found it.
    const trace: Int32Array[] = [];
    let rounds = -1;
    for (let d = 0; d <= max && rounds < 0; d++) {
        trace.push(v.slice(mid - d - 1, mid + d + 2));
        for (let k = -d; k <= d; k += 2) {
            let x = k === -d || (k !== d && v[mid + k - 1] < v[mid + k + 1]) ? v[mid + k + 1] : v[mid + k - 1] + 1;
            let y = x - k;
            while (x < a.length && y < b.length && a[x] === b[y]) {
                x++;
                y++;
            }
            v[mid + k] = x;
            if (x >= a.length && y >= b.length) {
                rounds = d;
                break;
            }
        }
    }
    if (rounds < 0) return null;
    let x = a.length;
    let y = b.length;
    for (let d = rounds; d > 0; d--) {
        const at = (k: number): number => trace[d][k + d + 1];
        const k = x - y;
        const down = k === -d || (k !== d && at(k - 1) < at(k + 1));
        x = down ? at(k + 1) : at(k - 1);
        y = x - (down ? k + 1 : k - 1);
        if (down) added[y] = true;
        else removed[x] = true;
    }
    return { removed, added };
}

type Row = { op: ' ' | '-' | '+'; line: number; text: string; from: number; next: number };

/**
 * The change from `before` to `after` (LF texts) as a unified diff: `-12:` is
 * line 12 of the old file, `+12:` and ` 12:` are lines of the file as it is
 * now. `tag` writes a current line's reference (hashline mode) in place of the
 * number. '' when no line changed.
 */
export function editDiff(before: string, after: string, tag: (line: string, number: number) => string = (_line, number) => `${number}`): string {
    const { lines: a, newline: hadNewline } = linesOf(before);
    const { lines: b, newline: hasNewline } = linesOf(after);
    const shortest = Math.min(a.length, b.length);
    let head = 0;
    while (head < shortest && a[head] === b[head]) head++;
    let tail = 0;
    while (tail < shortest - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++;
    const aEnd = a.length - tail;
    const bEnd = b.length - tail;

    const out: string[] = [];
    if (head < aEnd || head < bEnd) {
        const changed = changedLines(a.slice(head, aEnd), b.slice(head, bEnd));
        if (!changed) return `[Too many changed lines to show. The change is in lines ${head + 1}-${bEnd} of the file: Read them if you need to see it.]`;

        const rows: Row[] = [];
        const keepRow = (op: Row['op'], line: number, text: string, from: number, next: number) => rows.push({ op, line, text, from, next });
        for (let i = Math.max(0, head - CONTEXT); i < head; i++) keepRow(' ', i + 1, b[i], 0, i + 1);
        let i = head;
        let j = head;
        while (i < aEnd || j < bEnd) {
            const gone = i;
            const fresh = j;
            while (i < aEnd && changed.removed[i - head]) i++;
            while (j < bEnd && changed.added[j - head]) j++;
            for (let n = gone; n < i; n++) keepRow('-', n + 1, a[n], fresh + n - gone < j ? clipFrom(a[n], b[fresh + n - gone]) : 0, fresh + 1);
            for (let n = fresh; n < j; n++) keepRow('+', n + 1, b[n], gone + n - fresh < i ? clipFrom(a[gone + n - fresh], b[n]) : 0, n + 1);
            if (i < aEnd && j < bEnd) {
                keepRow(' ', j + 1, b[j], 0, j + 1);
                i++;
                j++;
            }
        }
        for (let n = bEnd; n < Math.min(b.length, bEnd + CONTEXT); n++) keepRow(' ', n + 1, b[n], 0, n + 1);

        // Only the unchanged lines next to a change are shown.
        const near = new Array<boolean>(rows.length).fill(false);
        for (let pass = 0, last = -Infinity; pass < rows.length; pass++) {
            if (rows[pass].op !== ' ') last = pass;
            if (pass - last <= CONTEXT) near[pass] = true;
        }
        for (let pass = rows.length - 1, last = Infinity; pass >= 0; pass--) {
            if (rows[pass].op !== ' ') last = pass;
            if (last - pass <= CONTEXT) near[pass] = true;
        }

        let chars = 0;
        let shown = -1;
        for (let n = 0; n < rows.length; n++) {
            if (!near[n]) continue;
            const row = rows[n];
            const line = `${row.op}${row.op === '-' ? row.line : tag(row.text, row.line)}:${clipLine(row.text, row.from)}`;
            if (out.length >= MAX_ROWS || (out.length > 0 && chars + line.length > MAX_CHARS)) {
                const hidden = rows.slice(n).filter(r => r.op !== ' ').length;
                if (hidden > 0) out.push(`[${count(hidden, 'more changed line')} not shown: Read the file from line ${row.next} if you need to see the rest.]`);
                break;
            }
            if (shown >= 0 && n > shown + 1) out.push('...');
            out.push(line);
            chars += line.length;
            shown = n;
        }
    }
    if (hadNewline !== hasNewline) out.push(hasNewline ? '[The file now ends in a newline.]' : '[The file no longer ends in a newline.]');
    return out.join('\n');
}

/** The loosest way two lines still match: whitespace aside. */
export function trimAllSpace(str: string): string {
    return str.replace(/\s+/g, '');
}

/**
 * What an Edit whose old_string is not in the file says. `original` and
 * `oldString` are LF texts. The result of a call is checked for credentials on
 * its way to the model and an error is not, so the lines quoted here are
 * checked here.
 */
export function editNoMatchMessage(file: string, original: string, oldString: string): string {
    const missing = `old_string was not found in ${file}, so nothing was changed.`;
    const lines = linesOf(original).lines;
    const wanted = linesOf(oldString).lines.map(trimAllSpace);
    const places = new Map<string, number[]>();
    wanted.forEach((line, j) => {
        if (line.length < 4) return; // `}` is everywhere
        const at = places.get(line);
        if (!at) places.set(line, [j]);
        else if (at.length < 20) at.push(j);
    });
    // The shift that puts the most lines of old_string on their like.
    const votes = new Map<number, number>();
    const squashed = lines.map(trimAllSpace);
    squashed.forEach((line, i) => {
        for (const j of places.get(line) ?? []) votes.set(i - j, (votes.get(i - j) ?? 0) + 1);
    });
    let shift = 0;
    let most = 0;
    for (const [at, n] of votes) {
        if (n > most || (n === most && at < shift)) {
            shift = at;
            most = n;
        }
    }
    if (most === 0) return `${missing} Nothing close to it is there either: Read the file again, its text may have changed or be in another file.`;

    const start = Math.max(0, shift);
    const end = Math.min(lines.length, shift + wanted.length);
    let differs = 0;
    while (differs < wanted.length && squashed[shift + differs] === wanted[differs]) differs++;
    const at = shift + differs;
    const inside = at >= start && at < end;
    const from = inside && end - start > MAX_CLOSEST ? Math.max(start, Math.min(at - CONTEXT, end - MAX_CLOSEST)) : start;
    const to = Math.min(end, from + MAX_CLOSEST);
    const quoted = lines.slice(from, to).map((line, n) => `${from + n + 1}:${clipLine(line)}`);
    return (
        `${missing} The closest text there is at ${end - start === 1 ? `line ${start + 1}` : `lines ${start + 1}-${end}`}` +
        `${inside ? `, and line ${at + 1} is the first that differs` : ''}:\n${redactSecrets(quoted.join('\n'))}\n` +
        'Write old_string as the file has it, without these line numbers.'
    );
}
