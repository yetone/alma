/**
 * One line of plain words out of Markdown, for a notification: it has room for
 * a line and draws no Markdown.
 *
 * The same rules as server-go/internal/mdline and desktop-native/internal/mdline;
 * shared/lib/plainLine.cases.json holds all three to them.
 */

/** How many characters are looked at: a line has room for about 110. */
const MOST = 2000;

const ROOM_FULL = '，、；：。！？';
const ROOM = ',;:.!?…';

/** How a text begins: its first paragraph that says anything. */
export function plainOpening(md: string): string {
    return line(md, false);
}

/** The whole text in a line. */
export function plainLine(md: string): string {
    return line(md, true);
}

const flat = (s: string): string => s.replace(/\s+/g, ' ').trim();

function line(md: string, all: boolean): string {
    const chars = Array.from(md.slice(0, MOST * 2 + 2));
    const cut = chars.length > MOST;
    if (cut) md = chars.slice(0, MOST).join('');

    let out = '';
    const say = (words: string, item: boolean) => {
        const s = flat(words);
        if (!s) return;
        const last = out.slice(-1);
        if (out && !ROOM_FULL.includes(last)) out += item && !ROOM.includes(last) ? ' · ' : ' ';
        out += s;
    };
    let block: string[] = [];
    let item = false;
    const flush = () => {
        say(inline(Array.from(block.join(' ')), cut), item);
        block = [];
        item = false;
    };
    let fence = '';
    for (const raw of md.split('\n')) {
        let l = raw.trim();
        if (fence) {
            if (l.startsWith(fence) && onlyOf(l, fence[0])) fence = '';
            else say(l, false);
            continue;
        }
        while (l.startsWith('>')) l = l.slice(1).trim();
        if (!l) {
            flush();
            if (out && !all) return out;
            continue;
        }
        const open = /^(?:`{3,}|~{3,})/.exec(l)?.[0] ?? '';
        if (open && !l.slice(open.length).includes('`')) {
            flush();
            fence = open;
            continue;
        }
        if (isRuler(l)) {
            flush();
            continue;
        }
        const heading = /^#{1,6}(?: (.*))?$/.exec(l);
        if (heading) {
            flush();
            block.push((heading[1] ?? '').trim());
            flush();
            continue;
        }
        const bullet = /^[-*+][ \t](.*)$/.exec(l);
        if (bullet) {
            flush();
            l = bullet[1]
                .trim()
                .replace(/^\[[ xX]\] /, '')
                .trim();
            item = true;
        } else if (/^\d{1,3}[.)] /.test(l)) {
            flush();
        } else if (l.length > 2 && l.startsWith('|') && l.endsWith('|')) {
            flush();
            l = l
                .slice(1, -1)
                .split('|')
                .map(c => c.trim())
                .filter(Boolean)
                .join(' · ');
        }
        block.push(l);
    }
    flush();
    return out || flat(md); // nothing but marks: better than no words at all
}

const onlyOf = (s: string, c: string): boolean => Array.from(s).every(x => x === c);

/** A line of marks alone: a rule, the line under a heading or a table's head. */
function isRuler(l: string): boolean {
    const s = l.replaceAll(' ', '');
    if (s.includes('|') && s.includes('-') && /^[|:-]+$/.test(s)) return true;
    return s.length >= 3 && '-*_='.includes(s[0]) && onlyOf(s, s[0]);
}

/** Words, or a run of marks that may be emphasis. */
interface Piece {
    text: string;
    mark: string;
    n: number;
    open: boolean;
    close: boolean;
}

const isSpace = (c: string): boolean => /\s/u.test(c);
const inWord = (c: string): boolean => /[\p{L}\p{Nd}_]/u.test(c);

/**
 * Takes the marks out of a block's words: emphasis, code, links. What is in
 * code stays as it is, and so does a mark that is none (a * b, a_b). cut: the
 * text was cut off, so what it never closed was open.
 */
function inline(s: string[], cut: boolean): string {
    const ps: Piece[] = [];
    const text = (t: string) => ps.push({ text: t, mark: '', n: 0, open: false, close: false });
    const part = (from: number, to: number) => s.slice(from, to).join('');
    for (let i = 0; i < s.length; ) {
        const c = s[i];
        if (c === '\\' && i + 1 < s.length && /^[!-/:-@[-`{-~]$/.test(s[i + 1])) {
            text(s[i + 1]);
            i += 2;
        } else if (c === '`') {
            const n = run(s, i);
            let end = i + n;
            while (end < s.length && (s[end] !== '`' || run(s, end) !== n)) end += s[end] === '`' ? run(s, end) : 1;
            if (end < s.length) {
                text(part(i + n, end).trim());
                i = end + n;
                continue;
            }
            if (!cut) text(part(i, i + n));
            i += n;
        } else if (c === '[' || (c === '!' && s[i + 1] === '[')) {
            const at = c === '!' ? i + 1 : i;
            const mid = closing(s, at, '[', ']');
            let end = mid >= 0 && s[mid + 1] === '(' ? closing(s, mid + 1, '(', ')') : -2;
            if (end === -1 && cut) end = s.length - 1;
            if (end < 0) {
                text(part(i, at + 1));
                i = at + 1;
                continue;
            }
            text(inline(s.slice(at + 1, mid), false));
            i = end + 1;
        } else if (c === '<') {
            let end = i + 1;
            while (end < s.length && s[end] !== '>' && !isSpace(s[end])) end++;
            const within = s[end] === '>' ? part(i + 1, end) : '';
            if (/^https?:\/\//.test(within)) {
                text(within);
                i = end + 1;
            } else if (within === 'br' || within === 'br/') {
                text(' ');
                i = end + 1;
            } else {
                text('<');
                i++;
            }
        } else if (c === '*' || c === '_' || c === '~') {
            const n = run(s, i);
            const before = s[i - 1] ?? ' ';
            const after = s[i + n] ?? ' ';
            let open = !isSpace(after);
            let close = !isSpace(before);
            if (c === '_') {
                open = open && !inWord(before);
                close = close && !inWord(after);
            }
            if (c === '~' && n !== 2) open = close = false;
            ps.push({ text: '', mark: c, n, open, close });
            i += n;
        } else {
            let j = i + 1;
            while (j < s.length && !'\\`[!<*_~'.includes(s[j])) j++;
            text(part(i, j));
            i = j;
        }
    }
    // A closing run takes the nearest open one of its kind, and what was open
    // between the two was no emphasis.
    let opens: Piece[] = [];
    for (const p of ps) {
        if (!p.mark) continue;
        for (let j = opens.length - 1; p.close && p.n > 0 && j >= 0; ) {
            const o = opens[j];
            if (o.mark !== p.mark) {
                j--;
                continue;
            }
            const n = o.n > 1 && p.n > 1 ? 2 : 1;
            o.n -= n;
            p.n -= n;
            opens = opens.slice(0, j + 1);
            if (o.n === 0) {
                opens.pop();
                j--;
            }
        }
        if (p.open && p.n > 0) opens.push(p);
    }
    if (cut) for (const o of opens) if (o.n > 1) o.n = 0;
    return ps.map(p => p.text + p.mark.repeat(p.n)).join('');
}

/** How many of the same mark stand from i on. */
function run(s: string[], i: number): number {
    let n = 1;
    while (s[i + n] === s[i]) n++;
    return n;
}

/** Where the bracket opened at i is closed, -1 for nowhere. */
function closing(s: string[], i: number, open: string, shut: string): number {
    let deep = 0;
    for (; i < s.length; i++) {
        if (s[i] === '\\') i++;
        else if (s[i] === open) deep++;
        else if (s[i] === shut && --deep === 0) return i;
    }
    return -1;
}
