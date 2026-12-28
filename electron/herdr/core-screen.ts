/**
 * herdr-core reads a terminal as plain text only. Its colors come with an
 * attach: the first thing a viewer gets is the screen redrawn (modes, then
 * each row with its SGR colors, then the cursor), with `history` lines of
 * scrollback above it. This plays those bytes onto a grid and writes the
 * grid out the way the old herdr's `pane.read` does with `format: "ansi"`:
 * rows joined by `\n`, colors as SGR, every other sequence gone. The
 * phone's and the desktop's screen views read that and nothing else (a
 * charset switch passed through raw shows up as a stray letter).
 */

interface Cell {
    ch: string;
    /** The SGR parameters in effect, `''` for none. */
    sgr: string;
}

const BLANK: Cell = { ch: ' ', sgr: '' };

/**
 * The code points from U+0300 that take 0 or 2 cells (every other one takes 1),
 * in order: marks that join the character before, and wide ones. Unicode 16's
 * tables, as Node 22 answered them and as server-go/internal/herdr/corescreen_width.go
 * holds them too: a runtime's own Unicode version must not move the answer.
 */
const WIDTH_RANGES: readonly [number, number, number][] = [
    [0x300, 0x36f, 0],
    [0x483, 0x489, 0],
    [0x591, 0x5bd, 0],
    [0x5bf, 0x5bf, 0],
    [0x5c1, 0x5c2, 0],
    [0x5c4, 0x5c5, 0],
    [0x5c7, 0x5c7, 0],
    [0x610, 0x61a, 0],
    [0x64b, 0x65f, 0],
    [0x670, 0x670, 0],
    [0x6d6, 0x6dc, 0],
    [0x6df, 0x6e4, 0],
    [0x6e7, 0x6e8, 0],
    [0x6ea, 0x6ed, 0],
    [0x711, 0x711, 0],
    [0x730, 0x74a, 0],
    [0x7a6, 0x7b0, 0],
    [0x7eb, 0x7f3, 0],
    [0x7fd, 0x7fd, 0],
    [0x816, 0x819, 0],
    [0x81b, 0x823, 0],
    [0x825, 0x827, 0],
    [0x829, 0x82d, 0],
    [0x859, 0x85b, 0],
    [0x897, 0x89f, 0],
    [0x8ca, 0x8e1, 0],
    [0x8e3, 0x903, 0],
    [0x93a, 0x93c, 0],
    [0x93e, 0x94f, 0],
    [0x951, 0x957, 0],
    [0x962, 0x963, 0],
    [0x981, 0x983, 0],
    [0x9bc, 0x9bc, 0],
    [0x9be, 0x9c4, 0],
    [0x9c7, 0x9c8, 0],
    [0x9cb, 0x9cd, 0],
    [0x9d7, 0x9d7, 0],
    [0x9e2, 0x9e3, 0],
    [0x9fe, 0x9fe, 0],
    [0xa01, 0xa03, 0],
    [0xa3c, 0xa3c, 0],
    [0xa3e, 0xa42, 0],
    [0xa47, 0xa48, 0],
    [0xa4b, 0xa4d, 0],
    [0xa51, 0xa51, 0],
    [0xa70, 0xa71, 0],
    [0xa75, 0xa75, 0],
    [0xa81, 0xa83, 0],
    [0xabc, 0xabc, 0],
    [0xabe, 0xac5, 0],
    [0xac7, 0xac9, 0],
    [0xacb, 0xacd, 0],
    [0xae2, 0xae3, 0],
    [0xafa, 0xaff, 0],
    [0xb01, 0xb03, 0],
    [0xb3c, 0xb3c, 0],
    [0xb3e, 0xb44, 0],
    [0xb47, 0xb48, 0],
    [0xb4b, 0xb4d, 0],
    [0xb55, 0xb57, 0],
    [0xb62, 0xb63, 0],
    [0xb82, 0xb82, 0],
    [0xbbe, 0xbc2, 0],
    [0xbc6, 0xbc8, 0],
    [0xbca, 0xbcd, 0],
    [0xbd7, 0xbd7, 0],
    [0xc00, 0xc04, 0],
    [0xc3c, 0xc3c, 0],
    [0xc3e, 0xc44, 0],
    [0xc46, 0xc48, 0],
    [0xc4a, 0xc4d, 0],
    [0xc55, 0xc56, 0],
    [0xc62, 0xc63, 0],
    [0xc81, 0xc83, 0],
    [0xcbc, 0xcbc, 0],
    [0xcbe, 0xcc4, 0],
    [0xcc6, 0xcc8, 0],
    [0xcca, 0xccd, 0],
    [0xcd5, 0xcd6, 0],
    [0xce2, 0xce3, 0],
    [0xcf3, 0xcf3, 0],
    [0xd00, 0xd03, 0],
    [0xd3b, 0xd3c, 0],
    [0xd3e, 0xd44, 0],
    [0xd46, 0xd48, 0],
    [0xd4a, 0xd4d, 0],
    [0xd57, 0xd57, 0],
    [0xd62, 0xd63, 0],
    [0xd81, 0xd83, 0],
    [0xdca, 0xdca, 0],
    [0xdcf, 0xdd4, 0],
    [0xdd6, 0xdd6, 0],
    [0xdd8, 0xddf, 0],
    [0xdf2, 0xdf3, 0],
    [0xe31, 0xe31, 0],
    [0xe34, 0xe3a, 0],
    [0xe47, 0xe4e, 0],
    [0xeb1, 0xeb1, 0],
    [0xeb4, 0xebc, 0],
    [0xec8, 0xece, 0],
    [0xf18, 0xf19, 0],
    [0xf35, 0xf35, 0],
    [0xf37, 0xf37, 0],
    [0xf39, 0xf39, 0],
    [0xf3e, 0xf3f, 0],
    [0xf71, 0xf84, 0],
    [0xf86, 0xf87, 0],
    [0xf8d, 0xf97, 0],
    [0xf99, 0xfbc, 0],
    [0xfc6, 0xfc6, 0],
    [0x102b, 0x103e, 0],
    [0x1056, 0x1059, 0],
    [0x105e, 0x1060, 0],
    [0x1062, 0x1064, 0],
    [0x1067, 0x106d, 0],
    [0x1071, 0x1074, 0],
    [0x1082, 0x108d, 0],
    [0x108f, 0x108f, 0],
    [0x109a, 0x109d, 0],
    [0x1100, 0x115f, 2],
    [0x135d, 0x135f, 0],
    [0x1712, 0x1715, 0],
    [0x1732, 0x1734, 0],
    [0x1752, 0x1753, 0],
    [0x1772, 0x1773, 0],
    [0x17b4, 0x17d3, 0],
    [0x17dd, 0x17dd, 0],
    [0x180b, 0x180d, 0],
    [0x180f, 0x180f, 0],
    [0x1885, 0x1886, 0],
    [0x18a9, 0x18a9, 0],
    [0x1920, 0x192b, 0],
    [0x1930, 0x193b, 0],
    [0x1a17, 0x1a1b, 0],
    [0x1a55, 0x1a5e, 0],
    [0x1a60, 0x1a7c, 0],
    [0x1a7f, 0x1a7f, 0],
    [0x1ab0, 0x1ace, 0],
    [0x1b00, 0x1b04, 0],
    [0x1b34, 0x1b44, 0],
    [0x1b6b, 0x1b73, 0],
    [0x1b80, 0x1b82, 0],
    [0x1ba1, 0x1bad, 0],
    [0x1be6, 0x1bf3, 0],
    [0x1c24, 0x1c37, 0],
    [0x1cd0, 0x1cd2, 0],
    [0x1cd4, 0x1ce8, 0],
    [0x1ced, 0x1ced, 0],
    [0x1cf4, 0x1cf4, 0],
    [0x1cf7, 0x1cf9, 0],
    [0x1dc0, 0x1dff, 0],
    [0x200d, 0x200d, 0],
    [0x20d0, 0x20f0, 0],
    [0x231a, 0x231b, 2],
    [0x23e9, 0x23ec, 2],
    [0x23f0, 0x23f0, 2],
    [0x23f3, 0x23f3, 2],
    [0x25fd, 0x25fe, 2],
    [0x2614, 0x2615, 2],
    [0x2648, 0x2653, 2],
    [0x267f, 0x267f, 2],
    [0x2693, 0x2693, 2],
    [0x26a1, 0x26a1, 2],
    [0x26aa, 0x26ab, 2],
    [0x26bd, 0x26be, 2],
    [0x26c4, 0x26c5, 2],
    [0x26ce, 0x26ce, 2],
    [0x26d4, 0x26d4, 2],
    [0x26ea, 0x26ea, 2],
    [0x26f2, 0x26f3, 2],
    [0x26f5, 0x26f5, 2],
    [0x26fa, 0x26fa, 2],
    [0x26fd, 0x26fd, 2],
    [0x2705, 0x2705, 2],
    [0x270a, 0x270b, 2],
    [0x2728, 0x2728, 2],
    [0x274c, 0x274c, 2],
    [0x274e, 0x274e, 2],
    [0x2753, 0x2755, 2],
    [0x2757, 0x2757, 2],
    [0x2795, 0x2797, 2],
    [0x27b0, 0x27b0, 2],
    [0x27bf, 0x27bf, 2],
    [0x2b1b, 0x2b1c, 2],
    [0x2b50, 0x2b50, 2],
    [0x2b55, 0x2b55, 2],
    [0x2cef, 0x2cf1, 0],
    [0x2d7f, 0x2d7f, 0],
    [0x2de0, 0x2dff, 0],
    [0x2e80, 0x3029, 2],
    [0x302a, 0x302f, 0],
    [0x3030, 0x303e, 2],
    [0x3041, 0x3098, 2],
    [0x3099, 0x309a, 0],
    [0x309b, 0x4dbf, 2],
    [0x4e00, 0xa4cf, 2],
    [0xa66f, 0xa672, 0],
    [0xa674, 0xa67d, 0],
    [0xa69e, 0xa69f, 0],
    [0xa6f0, 0xa6f1, 0],
    [0xa802, 0xa802, 0],
    [0xa806, 0xa806, 0],
    [0xa80b, 0xa80b, 0],
    [0xa823, 0xa827, 0],
    [0xa82c, 0xa82c, 0],
    [0xa880, 0xa881, 0],
    [0xa8b4, 0xa8c5, 0],
    [0xa8e0, 0xa8f1, 0],
    [0xa8ff, 0xa8ff, 0],
    [0xa926, 0xa92d, 0],
    [0xa947, 0xa953, 0],
    [0xa980, 0xa983, 0],
    [0xa9b3, 0xa9c0, 0],
    [0xa9e5, 0xa9e5, 0],
    [0xaa29, 0xaa36, 0],
    [0xaa43, 0xaa43, 0],
    [0xaa4c, 0xaa4d, 0],
    [0xaa7b, 0xaa7d, 0],
    [0xaab0, 0xaab0, 0],
    [0xaab2, 0xaab4, 0],
    [0xaab7, 0xaab8, 0],
    [0xaabe, 0xaabf, 0],
    [0xaac1, 0xaac1, 0],
    [0xaaeb, 0xaaef, 0],
    [0xaaf5, 0xaaf6, 0],
    [0xabe3, 0xabea, 0],
    [0xabec, 0xabed, 0],
    [0xac00, 0xd7a3, 2],
    [0xf900, 0xfaff, 2],
    [0xfb1e, 0xfb1e, 0],
    [0xfe00, 0xfe0f, 0],
    [0xfe20, 0xfe2f, 0],
    [0xfe30, 0xfe4f, 2],
    [0xff00, 0xff60, 2],
    [0xffe0, 0xffe6, 2],
    [0x101fd, 0x101fd, 0],
    [0x102e0, 0x102e0, 0],
    [0x10376, 0x1037a, 0],
    [0x10a01, 0x10a03, 0],
    [0x10a05, 0x10a06, 0],
    [0x10a0c, 0x10a0f, 0],
    [0x10a38, 0x10a3a, 0],
    [0x10a3f, 0x10a3f, 0],
    [0x10ae5, 0x10ae6, 0],
    [0x10d24, 0x10d27, 0],
    [0x10d69, 0x10d6d, 0],
    [0x10eab, 0x10eac, 0],
    [0x10efc, 0x10eff, 0],
    [0x10f46, 0x10f50, 0],
    [0x10f82, 0x10f85, 0],
    [0x11000, 0x11002, 0],
    [0x11038, 0x11046, 0],
    [0x11070, 0x11070, 0],
    [0x11073, 0x11074, 0],
    [0x1107f, 0x11082, 0],
    [0x110b0, 0x110ba, 0],
    [0x110c2, 0x110c2, 0],
    [0x11100, 0x11102, 0],
    [0x11127, 0x11134, 0],
    [0x11145, 0x11146, 0],
    [0x11173, 0x11173, 0],
    [0x11180, 0x11182, 0],
    [0x111b3, 0x111c0, 0],
    [0x111c9, 0x111cc, 0],
    [0x111ce, 0x111cf, 0],
    [0x1122c, 0x11237, 0],
    [0x1123e, 0x1123e, 0],
    [0x11241, 0x11241, 0],
    [0x112df, 0x112ea, 0],
    [0x11300, 0x11303, 0],
    [0x1133b, 0x1133c, 0],
    [0x1133e, 0x11344, 0],
    [0x11347, 0x11348, 0],
    [0x1134b, 0x1134d, 0],
    [0x11357, 0x11357, 0],
    [0x11362, 0x11363, 0],
    [0x11366, 0x1136c, 0],
    [0x11370, 0x11374, 0],
    [0x113b8, 0x113c0, 0],
    [0x113c2, 0x113c2, 0],
    [0x113c5, 0x113c5, 0],
    [0x113c7, 0x113ca, 0],
    [0x113cc, 0x113d0, 0],
    [0x113d2, 0x113d2, 0],
    [0x113e1, 0x113e2, 0],
    [0x11435, 0x11446, 0],
    [0x1145e, 0x1145e, 0],
    [0x114b0, 0x114c3, 0],
    [0x115af, 0x115b5, 0],
    [0x115b8, 0x115c0, 0],
    [0x115dc, 0x115dd, 0],
    [0x11630, 0x11640, 0],
    [0x116ab, 0x116b7, 0],
    [0x1171d, 0x1172b, 0],
    [0x1182c, 0x1183a, 0],
    [0x11930, 0x11935, 0],
    [0x11937, 0x11938, 0],
    [0x1193b, 0x1193e, 0],
    [0x11940, 0x11940, 0],
    [0x11942, 0x11943, 0],
    [0x119d1, 0x119d7, 0],
    [0x119da, 0x119e0, 0],
    [0x119e4, 0x119e4, 0],
    [0x11a01, 0x11a0a, 0],
    [0x11a33, 0x11a39, 0],
    [0x11a3b, 0x11a3e, 0],
    [0x11a47, 0x11a47, 0],
    [0x11a51, 0x11a5b, 0],
    [0x11a8a, 0x11a99, 0],
    [0x11c2f, 0x11c36, 0],
    [0x11c38, 0x11c3f, 0],
    [0x11c92, 0x11ca7, 0],
    [0x11ca9, 0x11cb6, 0],
    [0x11d31, 0x11d36, 0],
    [0x11d3a, 0x11d3a, 0],
    [0x11d3c, 0x11d3d, 0],
    [0x11d3f, 0x11d45, 0],
    [0x11d47, 0x11d47, 0],
    [0x11d8a, 0x11d8e, 0],
    [0x11d90, 0x11d91, 0],
    [0x11d93, 0x11d97, 0],
    [0x11ef3, 0x11ef6, 0],
    [0x11f00, 0x11f01, 0],
    [0x11f03, 0x11f03, 0],
    [0x11f34, 0x11f3a, 0],
    [0x11f3e, 0x11f42, 0],
    [0x11f5a, 0x11f5a, 0],
    [0x13440, 0x13440, 0],
    [0x13447, 0x13455, 0],
    [0x1611e, 0x1612f, 0],
    [0x16af0, 0x16af4, 0],
    [0x16b30, 0x16b36, 0],
    [0x16f4f, 0x16f4f, 0],
    [0x16f51, 0x16f87, 0],
    [0x16f8f, 0x16f92, 0],
    [0x16fe4, 0x16fe4, 0],
    [0x16ff0, 0x16ff1, 0],
    [0x1bc9d, 0x1bc9e, 0],
    [0x1cf00, 0x1cf2d, 0],
    [0x1cf30, 0x1cf46, 0],
    [0x1d165, 0x1d169, 0],
    [0x1d16d, 0x1d172, 0],
    [0x1d17b, 0x1d182, 0],
    [0x1d185, 0x1d18b, 0],
    [0x1d1aa, 0x1d1ad, 0],
    [0x1d242, 0x1d244, 0],
    [0x1da00, 0x1da36, 0],
    [0x1da3b, 0x1da6c, 0],
    [0x1da75, 0x1da75, 0],
    [0x1da84, 0x1da84, 0],
    [0x1da9b, 0x1da9f, 0],
    [0x1daa1, 0x1daaf, 0],
    [0x1e000, 0x1e006, 0],
    [0x1e008, 0x1e018, 0],
    [0x1e01b, 0x1e021, 0],
    [0x1e023, 0x1e024, 0],
    [0x1e026, 0x1e02a, 0],
    [0x1e08f, 0x1e08f, 0],
    [0x1e130, 0x1e136, 0],
    [0x1e2ae, 0x1e2ae, 0],
    [0x1e2ec, 0x1e2ef, 0],
    [0x1e4ec, 0x1e4ef, 0],
    [0x1e5ee, 0x1e5ef, 0],
    [0x1e8d0, 0x1e8d6, 0],
    [0x1e944, 0x1e94a, 0],
    [0x1f004, 0x1f004, 2],
    [0x1f0cf, 0x1f0cf, 2],
    [0x1f18e, 0x1f18e, 2],
    [0x1f191, 0x1f19a, 2],
    [0x1f1e6, 0x1f1ff, 2],
    [0x1f201, 0x1f201, 2],
    [0x1f21a, 0x1f21a, 2],
    [0x1f22f, 0x1f22f, 2],
    [0x1f232, 0x1f236, 2],
    [0x1f238, 0x1f23a, 2],
    [0x1f250, 0x1f251, 2],
    [0x1f300, 0x1f3fa, 2],
    [0x1f3fb, 0x1f3ff, 0],
    [0x1f400, 0x1f64f, 2],
    [0x1f680, 0x1f6c5, 2],
    [0x1f6cc, 0x1f6cc, 2],
    [0x1f6d0, 0x1f6d2, 2],
    [0x1f6d5, 0x1f6d7, 2],
    [0x1f6dc, 0x1f6df, 2],
    [0x1f6eb, 0x1f6ec, 2],
    [0x1f6f4, 0x1f6fc, 2],
    [0x1f7e0, 0x1f7eb, 2],
    [0x1f7f0, 0x1f7f0, 2],
    [0x1f900, 0x1f9ff, 2],
    [0x1fa70, 0x1fa7c, 2],
    [0x1fa80, 0x1fa89, 2],
    [0x1fa8f, 0x1fac6, 2],
    [0x1face, 0x1fadc, 2],
    [0x1fadf, 0x1fae9, 2],
    [0x1faf0, 0x1faf8, 2],
    [0x20000, 0x3fffd, 2],
    [0xe0100, 0xe01ef, 0],
];

/** Cells a character takes: 0 for marks that join the one before, 2 for wide ones. */
export function cellWidth(cp: number): number {
    if (cp < 0x300) return 1;
    let lo = 0;
    let hi = WIDTH_RANGES.length - 1;
    while (lo <= hi) {
        const mid = (lo + hi) >> 1;
        const [from, to, width] = WIDTH_RANGES[mid];
        if (cp < from) hi = mid - 1;
        else if (cp > to) lo = mid + 1;
        else return width;
    }
    return 1;
}

/** SGR parameters after `params` is applied to `current`: a reset (0 or empty) starts over. */
function nextSgr(current: string, params: string): string {
    let out = current;
    // Everything after the last reset is what is in effect.
    const codes = params.split(';');
    let last = -1;
    codes.forEach((c, i) => {
        // 38/48;5;0 and 38/48;2;0;… carry 0 as a value, not a reset.
        if ((c === '' || c === '0') && !isColorValue(codes, i)) last = i;
    });
    if (last >= 0) out = '';
    const rest = codes.slice(last + 1).filter(c => c !== '');
    if (rest.length) out = out ? `${out};${rest.join(';')}` : rest.join(';');
    return out;
}

/** Whether codes[i] is part of an extended color (38;5;n or 38;2;r;g;b). */
function isColorValue(codes: string[], i: number): boolean {
    for (let k = i - 1; k >= 0 && k >= i - 4; k--) {
        if (codes[k] !== '38' && codes[k] !== '48' && codes[k] !== '58') continue;
        const mode = codes[k + 1];
        if (mode === '5') return i === k + 2;
        if (mode === '2') return i >= k + 2 && i <= k + 4;
    }
    return false;
}

/**
 * The mouse reports the program asked for (DECSET 9/1000/1002/1003, encoded
 * per 1006): `press` reports clicks, `drag` motion with a button held too,
 * `any` all motion.
 */
export interface RepaintMouse {
    tracking: 'press' | 'drag' | 'any';
    sgr: boolean;
}

/** Where the cursor is left, rows from the top of what is returned. */
export interface RepaintCursor {
    row: number;
    col: number;
    visible: boolean;
}

/**
 * The grid `data` leaves on a screen `cols` wide, as SGR text. Rows grow
 * as the bytes need them, so history above the screen stays; `rows`, when
 * given, keeps only the last that many.
 */
export function renderRepaint(data: string, cols: number, rows?: number, height?: number): string {
    return renderRepaintScreen(data, cols, rows, height).text;
}

/**
 * `renderRepaint`, and where the bytes leave the cursor (null when that row was cut off).
 *
 * `height`: the terminal's rows, for a redraw with history. herdr-core
 * writes the history, scrolls it off with newlines, then homes the cursor
 * and clears the screen (`CSI H`, `CSI 2J`) and draws it: positions count
 * from the screen's top and the clear spares what scrolled above it, as in
 * a terminal. Without it the clear took the history too, so a read of the
 * lines above the screen (0.1.22 has no colored read of its own) came back
 * with the screen alone and the phone fell back to plain text: scrolled up,
 * the terminal went grey and its rows jumped (Discord: tangcuyu).
 */
export function renderRepaintScreen(
    data: string,
    cols: number,
    rows?: number,
    height?: number
): { text: string; cursor: RepaintCursor | null; mouse: RepaintMouse | null; alt: boolean } {
    const width = Math.max(1, cols);
    const tall = height && height > 0 ? Math.floor(height) : 0;
    // The grid row the screen's first row is (rows above it: history).
    let screenTop = 0;
    let tracking: RepaintMouse['tracking'] | null = null;
    let sgrMouse = false;
    // A repaint opens with a soft reset (`CSI ! p`), which shows the cursor; `CSI ? 25 l` hides it.
    let visible = true;
    let saved: { r: number; c: number } | null = null;
    let grid: Cell[][] = [[]];
    // The main screen while a full-screen app has the alternate one. A
    // redraw paints the main screen first (a shell's old prompts, say),
    // then `CSI ? 1049 h` and the app's screen: drawn onto one grid, the
    // app's rows came out with the prompts showing through past their ends.
    let main: { grid: Cell[][]; r: number; c: number; screenTop: number } | null = null;
    let r = 0;
    let c = 0;
    let sgr = '';
    // A character in the last column leaves the cursor there until the next one wraps.
    let lastChar = '';
    let lastWidth = 1;
    let pendingWrap = false;
    const row = (n: number) => {
        while (grid.length <= n) grid.push([]);
        return grid[n];
    };
    // Down n rows; past the screen's bottom the top row scrolls into history.
    const down = (n: number) => {
        r += n;
        if (tall && r - screenTop >= tall) screenTop = r - tall + 1;
    };
    const put = (ch: string, w: number) => {
        if (w === 0) {
            // Joins the character before it.
            const line = row(r);
            const at = Math.max(0, c - 1);
            let k = at;
            while (k > 0 && line[k]?.ch === '') k--;
            if (line[k]) {
                line[k] = { ...line[k], ch: line[k].ch + ch };
                if (lastChar) lastChar += ch;
            }
            return;
        }
        if (pendingWrap || c + w > width) {
            down(1);
            c = 0;
            pendingWrap = false;
        }
        const line = row(r);
        while (line.length < c) line.push(BLANK);
        line[c] = { ch, sgr };
        if (w === 2) line[c + 1] = { ch: '', sgr };
        lastChar = ch;
        lastWidth = w;
        c += w;
        if (c >= width) {
            c = width - 1;
            pendingWrap = true;
        }
    };
    const erase = (line: Cell[], from: number, to: number) => {
        for (let k = from; k < Math.min(to, line.length); k++) line[k] = sgr ? { ch: ' ', sgr } : BLANK;
        if (to >= line.length && !sgr) line.length = Math.min(line.length, from);
    };

    let i = 0;
    while (i < data.length) {
        const ch = data[i];
        const code = ch.charCodeAt(0);
        if (ch === '\x1b') {
            const next = data[i + 1];
            if (next === '[') {
                let j = i + 2;
                while (j < data.length && (data.charCodeAt(j) < 0x40 || data.charCodeAt(j) > 0x7e)) j++;
                const body = data.slice(i + 2, j);
                const final = data[j];
                i = j + 1;
                if (body === '!' && final === 'p') {
                    visible = true;
                    continue;
                }
                if (body.startsWith('?') && (final === 'h' || final === 'l')) {
                    const on = final === 'h';
                    for (const mode of body.slice(1).split(';')) {
                        if (mode === '25') visible = on;
                        else if (mode === '1006') sgrMouse = on;
                        else if (mode === '1049' || mode === '1047' || mode === '47') {
                            if (on && !main) {
                                // A blank screen of its own, with no history above it.
                                main = { grid, r, c, screenTop };
                                grid = [[]];
                                // The cursor keeps its place on the screen.
                                r -= screenTop;
                                screenTop = 0;
                            } else if (!on && main) {
                                grid = main.grid;
                                screenTop = main.screenTop;
                                if (mode === '1049') ({ r, c } = main);
                                else r += screenTop;
                                main = null;
                            }
                            pendingWrap = false;
                        }
                        else {
                            const kind = MOUSE_MODES[mode];
                            if (kind) tracking = on ? kind : tracking === kind ? null : tracking;
                        }
                    }
                    continue;
                }
                if (body === '' && (final === 's' || final === 'u')) {
                    if (final === 's') saved = { r, c };
                    else if (saved) {
                        ({ r, c } = saved);
                        pendingWrap = false;
                    }
                    continue;
                }
                if (/^[<=>?!]/.test(body) || /[ -/]/.test(body)) continue;
                const nums = body.split(';').map(n => Number.parseInt(n, 10));
                const n1 = Number.isFinite(nums[0]) && nums[0] > 0 ? nums[0] : 1;
                switch (final) {
                    case 'm':
                        sgr = nextSgr(sgr, body);
                        break;
                    case 'H':
                    case 'f':
                        r = screenTop + n1 - 1;
                        c = Math.min(width - 1, (Number.isFinite(nums[1]) && nums[1] > 0 ? nums[1] : 1) - 1);
                        pendingWrap = false;
                        break;
                    case 'G':
                    case '`':
                        c = Math.min(width - 1, n1 - 1);
                        pendingWrap = false;
                        break;
                    case 'd':
                        r = screenTop + n1 - 1;
                        pendingWrap = false;
                        break;
                    case 'A':
                        r = Math.max(screenTop, r - n1);
                        pendingWrap = false;
                        break;
                    case 'B':
                    case 'e':
                        r = tall ? Math.min(screenTop + tall - 1, r + n1) : r + n1;
                        pendingWrap = false;
                        break;
                    case 'C':
                    case 'a':
                        c = Math.min(width - 1, c + n1);
                        pendingWrap = false;
                        break;
                    case 'D':
                        c = Math.max(0, c - n1);
                        pendingWrap = false;
                        break;
                    case 'b':
                        if (lastChar) {
                            const count = Math.min(n1, width * Math.max(1, tall || 100));
                            for (let k = 0; k < count; k++) put(lastChar, lastWidth);
                        }
                        break;
                    case 'E':
                        r = tall ? Math.min(screenTop + tall - 1, r + n1) : r + n1;
                        c = 0;
                        pendingWrap = false;
                        break;
                    case 'F':
                        r = Math.max(screenTop, r - n1);
                        c = 0;
                        pendingWrap = false;
                        break;
                    case 'K': {
                        const line = row(r);
                        const mode = Number.isFinite(nums[0]) ? nums[0] : 0;
                        if (mode === 0) erase(line, c, Infinity);
                        else if (mode === 1) erase(line, 0, c + 1);
                        else erase(line, 0, Infinity);
                        break;
                    }
                    case 'X':
                        erase(row(r), c, c + n1);
                        break;
                    case 'J': {
                        const mode = Number.isFinite(nums[0]) ? nums[0] : 0;
                        if (mode === 2 || mode === 3) {
                            // The screen, not the history above it: the redraw clears first.
                            grid.length = Math.min(grid.length, screenTop);
                            row(screenTop);
                        } else if (mode === 0) {
                            erase(row(r), c, Infinity);
                            grid.length = Math.min(grid.length, r + 1);
                        } else {
                            for (let k = screenTop; k < r; k++) grid[k] = [];
                            erase(row(r), 0, c + 1);
                        }
                        break;
                    }
                }
                continue;
            }
            if (next === ']' || next === 'P' || next === '_' || next === '^' || next === 'X') {
                // A string sequence, to BEL or ST.
                let j = i + 2;
                while (j < data.length && data[j] !== '\x07' && !(data[j] === '\x1b' && data[j + 1] === '\\')) j++;
                i = data[j] === '\x07' ? j + 1 : j + 2;
                continue;
            }
            if (next === '7') saved = { r, c };
            else if (next === '8' && saved) {
                ({ r, c } = saved);
                pendingWrap = false;
            }
            // A charset choice takes one more character; anything else is two.
            i += next === '(' || next === ')' || next === '*' || next === '+' || next === '#' || next === '%' ? 3 : 2;
            continue;
        }
        if (code < 0x20 || code === 0x7f) {
            if (ch === '\r') {
                c = 0;
                pendingWrap = false;
            } else if (ch === '\n') {
                down(1);
                pendingWrap = false;
                row(r);
            } else if (ch === '\t') {
                c = Math.min(width - 1, (Math.floor(c / 8) + 1) * 8);
            } else if (ch === '\b') {
                c = Math.max(0, c - 1);
                pendingWrap = false;
            }
            i += 1;
            continue;
        }
        const cp = data.codePointAt(i)!;
        const s = String.fromCodePoint(cp);
        put(s, cellWidth(cp));
        i += s.length;
    }

    let lines = grid.map(line => {
        let out = '';
        let cur = '';
        // Plain blanks at the end of a row are not part of it.
        let end = line.length;
        while (end > 0 && (line[end - 1]?.ch === ' ' || line[end - 1] === undefined) && !(line[end - 1]?.sgr ?? '')) end--;
        for (let k = 0; k < end; k++) {
            const cell = line[k] ?? BLANK;
            if (cell.ch === '') continue;
            if (cell.sgr !== cur) {
                out += cell.sgr ? `\x1b[0;${cell.sgr}m` : '\x1b[0m';
                cur = cell.sgr;
            }
            out += cell.ch;
        }
        return cur ? out + '\x1b[0m' : out;
    });
    let top = 0;
    if (rows && lines.length > rows) {
        top = lines.length - rows;
        lines = lines.slice(top);
    }
    const cursorRow = r - top;
    const cursor = cursorRow >= 0 && (!rows || cursorRow < rows) ? { row: cursorRow, col: Math.min(c, width - 1), visible } : null;
    // `alt`: a full-screen app has the alternate screen, which keeps no history above it.
    return { text: lines.join('\n'), cursor, mouse: tracking ? { tracking, sgr: sgrMouse } : null, alt: main !== null };
}

const MOUSE_MODES: Record<string, RepaintMouse['tracking']> = { '9': 'press', '1000': 'press', '1002': 'drag', '1003': 'any' };
