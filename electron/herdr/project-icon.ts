// A workspace's own logo, found in its folder: the card on the Agents
// screen shows it in place of the name's first letter.
//
// The folder is the git checkout its panes are in. Every image tracked
// there (git ls-files; a shallow walk where there is no git) is ranked by
// where it is and what it is called: an Xcode or Icon Composer app icon, an
// Electron/Tauri build icon, a logo, a favicon, a picture named after the
// project. Test data, vendored code and icon sets don't count. The best few
// are decoded and the wide ones (wordmarks) and the tiny ones sink; the
// winner comes back as a small square PNG.
//
// One look per folder serves every workspace in it and every client asking,
// kept a while so a sidebar asking every few minutes costs little.
//
// A pane on another of herdr-core's machines has its folder on that
// machine's disk: the same look runs there through hc's `machine.exec`
// (git ls-files, then the few best candidates' bytes), and the drawing here.

import { execFile } from 'child_process';
import fs from 'fs';
import os from 'os';
import path from 'path';
import type { MachineExec } from './core-machine';

/** The edge of the PNG sent: the card's mark is 22–24pt, so 3x and a bit. */
export const ICON_PX = 96;

const IMAGE = /\.(png|svg|ico|jpe?g|webp)$/i;

/** Folders whose images are never the project's own logo. */
const SKIP_DIR =
    /^(node_modules|vendor|vendors|third_party|third-party|thirdparty|deps|external|pods|carthage|\.git|\.next|\.nuxt|\.svelte-kit|\.turbo|\.cache|dist|out|target|coverage|deriveddata|tmp|temp|__fixtures__|fixtures?|testdata|test|tests|__tests__|e2e|spec|specs|__snapshots__|snapshots|mocks?|__mocks__|examples?|samples?|demos?|screenshots?|playground|benchmarks?|locales?|i18n|emoji|emojis|flags|avatars?|stickers?|wallpapers?|backgrounds?|textures?|sprites?|fonts?|node|site-packages|\.venv|venv)$/;

/** Folders that hold a project's own artwork. */
const ART_DIR = /^(public|static|assets|asset|build|buildresources|resources|res|app|images|image|img|imgs|media|branding|brand|logo|logos|icon|icons|art|artwork|\.github|docs|doc|web|www|site|src-tauri|electron)$/;

export interface IconCandidate {
    rel: string;
    score: number;
}

/** A name without its size or density suffixes: "icon-256@2x" → "icon". */
function stem(base: string): string {
    return base
        .toLowerCase()
        .replace(IMAGE, '')
        .replace(/@\dx$/, '')
        .replace(/[-_.]?(\d+x\d+|\d{2,4}(px)?|x?x?x?hdpi|mdpi|ldpi|dark|light|white|black|color|colour|mono|default|round|rounded|square|filled|transparent|bg|nobg|original|full|large|small)$/g, '')
        .replace(/[-_.]?(\d+x\d+|\d{2,4}(px)?|dark|light|white|black|color|colour|mono|default|round|rounded|square|filled|transparent)$/g, '');
}

/** How a project's name may be written in a file name. */
function nameForms(project: string): string[] {
    const p = project.toLowerCase();
    const forms = new Set([p, p.replace(/[-_ .]/g, ''), p.replace(/[-_ .]/g, '-'), p.replace(/[-_ .]/g, '_')]);
    return [...forms].filter(f => f.length >= 2);
}

/**
 * How likely a path (relative, `/`-separated) is the project's logo; null
 * when it can't be. `project` is the folder's name.
 */
export function rankIconPath(rel: string, project: string): number | null {
    if (!IMAGE.test(rel)) return null;
    const parts = rel.split('/');
    const file = parts[parts.length - 1];
    const dirs = parts.slice(0, -1).map(d => d.toLowerCase());
    if (dirs.some(d => SKIP_DIR.test(d) || d.startsWith('.') && d !== '.github')) return null;
    const ext = path.extname(file).toLowerCase();
    const s = stem(file);
    const names = nameForms(project);
    const inAppIconSet = dirs.some(d => d.endsWith('.appiconset'));
    const inIconComposer = dirs.some(d => d.endsWith('.icon'));
    const inMipmap = dirs.some(d => d.startsWith('mipmap'));
    // An icon set (lucide, flags, file types…) is many small pictures of
    // other things: inside an icons/ folder only the app's own names count.
    const inIconsDir = dirs.some(d => d === 'icons' || d === 'icon');

    let score: number;
    if (inAppIconSet) score = 92 + (/^(app)?icon/.test(s) ? 2 : 0) - (/(dark|tinted)/.test(file.toLowerCase()) ? 2 : 0);
    else if (inIconComposer) score = names.some(n => s.includes(n)) ? 90 : 84;
    else if (/^app[-_ ]?icon$/.test(s)) score = 90;
    else if (names.includes(s)) score = 86;
    else if (names.some(n => s === `${n}-icon` || s === `${n}_icon` || s === `${n}icon` || s === `${n}-logo` || s === `${n}_logo` || s === `${n}logo`)) score = 88;
    else if (s === 'logo' || /^logo[-_ ]?(mark|icon|symbol|square|only)$/.test(s) || /^(mark|symbol)$/.test(s)) score = 85;
    else if (s === 'icon' || s === 'app' || /^icon[-_ ]?(only|mark)$/.test(s)) score = 82;
    else if (inMipmap && /^ic_launcher$/.test(s)) score = 80;
    else if (s === 'favicon' || s === 'apple-touch-icon' || /^android-chrome$/.test(s)) score = 72;
    else if (/^logo[-_ ]/.test(s) && !/(text|word|type|full|horizontal|banner|wide|long|name|lockup)/.test(s)) score = 66;
    else if (names.some(n => s.startsWith(n)) && /(icon|logo)/.test(s)) score = 70;
    else if (/^ic_launcher_foreground$/.test(s)) score = 55;
    // A browser extension's or a web app's sizes: icons/128.png.
    else if (inIconsDir && /^(icon)?[-_]?$/.test(s) && /\d{2,4}/.test(file)) score = 82;
    else return null;

    if (inIconsDir && !inAppIconSet && score < 82 && !names.some(n => s.includes(n))) return null;

    // Near the top, or in a folder for artwork; a picture deep in a module
    // is more likely one of its own.
    const depth = dirs.length;
    score -= Math.max(0, depth - 1) * 3;
    if (depth === 0) score += 6;
    else if (ART_DIR.test(dirs[0]) || dirs.some(d => d === 'src-tauri' || d === 'build')) score += 4;
    // A folder named for the project's own app (ios/App/App/Assets.xcassets)
    // or the project, over a module's.
    if (dirs.some(d => names.includes(d))) score += 2;

    if (ext === '.svg') score += 2;
    else if (ext === '.ico') score -= 4;
    else if (ext === '.jpg' || ext === '.jpeg') score -= 8;
    // The bigger of a set of sizes (icon-1024 over icon-16).
    const size = /(\d{2,4})(?:x\d+)?(?:@(\d)x)?\.[a-z]+$/i.exec(file);
    if (size) {
        const px = Number(size[1]) * (size[2] ? Number(size[2]) : 1);
        score += px >= 512 ? 2 : px >= 128 ? 1 : px < 48 ? -3 : 0;
    }
    return score;
}

/** Home's own folders, which hold everyone's files. */
const HOME_DIR = /^(desktop|documents|downloads|library|movies|music|pictures|public|videos)$/;

/** A root that is no project: home, /, a folder home is in, or one of home's own (Documents, Pictures…). */
function tooWide(root: string, home: string | null): boolean {
    const r = path.posix.normalize(root.replace(/\\/g, '/')).replace(/\/+$/, '') || '/';
    if (r === '/' || /^[a-z]:$/i.test(r)) return true;
    if (!home) return false;
    const h = path.posix.normalize(home.replace(/\\/g, '/')).replace(/\/+$/, '');
    if (r.startsWith(h + '/') && HOME_DIR.test(r.slice(h.length + 1).toLowerCase())) return true;
    return r === h || h.startsWith(r + '/');
}

/** Where a folder's files are read: this machine's disk, or another's through hc. */
export interface ProjectFiles {
    /** The checkout a folder is in, else the folder itself; null for home or /. */
    root(cwd: string): Promise<string | null>;
    /** The image files under a root, relative and `/`-separated. */
    images(root: string): Promise<string[]>;
    /** A file's bytes; null when it can't be read or is too big. */
    read(root: string, rel: string): Promise<Buffer | null>;
}

const MAX_BYTES = 8 * 1024 * 1024;
/** How many folders the walk without git looks into. */
const MAX_DIRS = 3000;
const IMAGE_GLOBS = ['*.png', '*.svg', '*.ico', '*.jpg', '*.jpeg', '*.webp', '*.PNG', '*.SVG'];

/** Whether a folder is a checkout: a .git folder, or a worktree's .git file. */
function holdsGit(dir: string): boolean {
    try {
        fs.lstatSync(path.join(dir, '.git'));
        return true;
    } catch {
        return false;
    }
}

/** A listing without the checkouts inside the folder, each marked by its .git. */
function ownFiles(files: string[]): string[] {
    const nested = files.filter(f => f.endsWith('/.git')).map(f => f.slice(0, -'.git'.length));
    return files.filter(f => f !== '.git' && !nested.some(n => f.startsWith(n)));
}

/** This machine's folders. */
export const localFiles: ProjectFiles = {
    async root(cwd) {
        const top = (await git(['rev-parse', '--show-toplevel'], cwd))?.trim();
        const root = path.resolve(top || cwd);
        return tooWide(root, path.resolve(os.homedir())) ? null : root;
    },
    async images(root) {
        const listed = await git(['ls-files', '-z', '--cached', '--others', '--exclude-standard', '--', ...IMAGE_GLOBS], root);
        // Nothing listed in a folder that is no checkout itself: the one
        // around it (someone's dotfiles in home) may ignore it whole.
        if (listed != null && (listed || holdsGit(root))) return listed.split('\0').filter(Boolean);
        const out: string[] = [];
        let dirs = 0;
        const walk = (dir: string, rel: string, depth: number) => {
            if (out.length > 4000 || depth > 4) return;
            if (++dirs > MAX_DIRS) return;
            let entries: fs.Dirent[];
            try {
                entries = fs.readdirSync(dir, { withFileTypes: true });
            } catch {
                return;
            }
            for (const e of entries) {
                const r = rel ? `${rel}/${e.name}` : e.name;
                if (e.isDirectory()) {
                    // A checkout inside a folder of them is a project of its own.
                    if (!SKIP_DIR.test(e.name.toLowerCase()) && !e.name.startsWith('.') && !holdsGit(path.join(dir, e.name)))
                        walk(path.join(dir, e.name), r, depth + 1);
                } else if (e.isFile() && IMAGE.test(e.name)) out.push(r);
            }
        };
        walk(root, '', 0);
        return out;
    },
    async read(root, rel) {
        const file = path.join(root, rel);
        try {
            const st = fs.statSync(file);
            if (!st.isFile() || st.size === 0 || st.size > MAX_BYTES) return null;
            return fs.readFileSync(file);
        } catch {
            return null;
        }
    },
};

const shq = (s: string) => `'${s.replace(/'/g, `'\\''`)}'`;

/**
 * Another machine's folders, read through hc's `machine.exec` (a POSIX
 * shell there): one line finds the checkout, one lists its images, one
 * reads each candidate drawn.
 */
export function machineFiles(exec: MachineExec, machine: string): ProjectFiles {
    return {
        async root(cwd) {
            const r = await exec(machine, `cd ${shq(cwd)} 2>/dev/null || exit 3; printf 'H %s\\n' "$HOME"; t=$(git rev-parse --show-toplevel 2>/dev/null) || t=$(pwd -P); printf 'R %s\\n' "$t"`, 15);
            if (r.code !== 0) return null;
            const text = r.stdout.toString('utf8');
            const root = /^R (.+)$/m.exec(text)?.[1]?.trim();
            const home = /^H (.*)$/m.exec(text)?.[1]?.trim() || null;
            return root && !tooWide(root, home) ? root : null;
        },
        async images(root) {
            const globs = IMAGE_GLOBS.map(shq).join(' ');
            const names = IMAGE_GLOBS.map(g => `-name ${shq(g)}`).join(' -o ');
            // git's list, else a shallow find that leaves out hidden folders and
            // dependencies; it names the .git folders it passes, for ownFiles.
            const line =
                `cd ${shq(root)} 2>/dev/null || exit 3; ` +
                `git ls-files -z --cached --others --exclude-standard -- ${globs} 2>/dev/null || ` +
                `find . -maxdepth 5 -name .git -prune -print0 -o \\( -name node_modules -o -name '.*' ! -name . \\) -prune -o -type f \\( ${names} \\) -print0 2>/dev/null | head -c 1048576`;
            const r = await exec(machine, line, 20);
            if (r.code !== 0 && !r.stdout.length) return [];
            return ownFiles(
                r.stdout
                    .toString('utf8')
                    .split('\0')
                    .map(f => f.replace(/^\.\//, ''))
                    .filter(Boolean)
            );
        },
        async read(root, rel) {
            const f = shq(`${root.replace(/\/+$/, '')}/${rel}`);
            const r = await exec(machine, `[ -f ${f} ] && [ $(wc -c < ${f}) -le ${MAX_BYTES} ] || exit 3; cat ${f}`, 20);
            return r.code === 0 && r.stdout.length ? r.stdout : null;
        },
    };
}

/** Runs git in a folder; null when it fails. */
function git(args: string[], cwd: string): Promise<string | null> {
    return new Promise(resolve => {
        execFile('git', args, { cwd, timeout: 10_000, maxBuffer: 64 * 1024 * 1024, env: { ...process.env, GIT_TERMINAL_PROMPT: '0', GIT_OPTIONAL_LOCKS: '0' } }, (err, stdout) =>
            resolve(err ? null : String(stdout))
        );
    });
}

/** The checkout a folder on this machine is in, else the folder itself (never home or /). */
export function projectRoot(cwd: string): Promise<string | null> {
    return localFiles.root(cwd);
}

/** Folders whose subfolders are each a thing of its own. */
const PARTS_DIR = /^(packages|plugins|extensions|addons|modules|skills|themes|templates|integrations|connectors|providers)$/;
const MAX_PARTS = 6;

/** The folder of parts a path is in and which part; null for neither. */
function partOf(rel: string): { parent: string; part: string } | null {
    const parts = rel.split('/');
    for (let i = 0; i + 2 < parts.length; i++) {
        if (PARTS_DIR.test(parts[i].toLowerCase())) return { parent: parts.slice(0, i + 1).join('/'), part: parts[i + 1].toLowerCase() };
    }
    return null;
}

/**
 * Many packages with a logo each are pictures of the parts, none of them the
 * whole's (a repository of plugins); one named for the project still is.
 */
function withoutParts(ranked: IconCandidate[], project: string): IconCandidate[] {
    const seen = new Map<string, Set<string>>();
    for (const c of ranked) {
        const p = partOf(c.rel);
        if (p) seen.set(p.parent, (seen.get(p.parent) ?? new Set()).add(p.part));
    }
    const names = nameForms(project);
    return ranked.filter(c => {
        const p = partOf(c.rel);
        return !p || seen.get(p.parent)!.size < MAX_PARTS || names.includes(p.part);
    });
}

/** The paths most likely the logo, best first. */
export function rankIconPaths(files: string[], project: string, keep = 8): IconCandidate[] {
    let ranked: IconCandidate[] = [];
    for (const rel of files) {
        const score = rankIconPath(rel, project);
        if (score != null) ranked.push({ rel, score });
    }
    ranked = withoutParts(ranked, project);
    ranked.sort((a, b) => b.score - a.score || a.rel.length - b.rel.length);
    return ranked.slice(0, keep);
}

type CanvasLib = typeof import('@napi-rs/canvas');
let canvasLib: Promise<CanvasLib | null> | null = null;
function canvas(): Promise<CanvasLib | null> {
    // Loaded on first use: Skia costs an idle server ~35 MB.
    canvasLib ??= import('@napi-rs/canvas').catch(() => null);
    return canvasLib;
}

/** An .ico's largest PNG entry; null when it has none (Skia reads the rest). */
function icoPNG(b: Buffer): Buffer | null {
    if (b.length < 6 || b.readUInt16LE(0) !== 0 || b.readUInt16LE(2) !== 1) return null;
    let best: Buffer | null = null;
    let bestW = 0;
    for (let i = 0, n = b.readUInt16LE(4); i < n && 6 + 16 * (i + 1) <= b.length; i++) {
        const e = 6 + 16 * i;
        const w = b[e] || 256;
        const size = b.readUInt32LE(e + 8);
        const off = b.readUInt32LE(e + 12);
        if (off + size > b.length) continue;
        const d = b.subarray(off, off + size);
        if (w > bestW && d.subarray(0, 4).equals(Buffer.from([0x89, 0x50, 0x4e, 0x47]))) {
            best = d;
            bestW = w;
        }
    }
    return best;
}

interface Drawn {
    png: Buffer;
    score: number;
}

/**
 * Whether the bytes are a whole picture canvas can draw. Canvas's decoders
 * hang or crash the process on some broken files (a cut-off PNG takes the
 * server down), so a picture must be of a known kind and complete before it
 * gets there: every PNG chunk in place up to IEND, a JPEG's end marker, a
 * GIF's trailer, a WebP's or BMP's stated size, an ICO's entries inside it.
 */
export function wholeImage(b: Buffer): boolean {
    const at = (sig: number[], off = 0) => b.length >= off + sig.length && sig.every((v, i) => b[off + i] === v);
    const tail = (n: number) => b.subarray(Math.max(0, b.length - n));
    if (at([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])) {
        let off = 8;
        let first = true;
        while (off + 12 <= b.length) {
            const len = b.readUInt32BE(off);
            const type = b.toString('latin1', off + 4, off + 8);
            if (first && (type !== 'IHDR' || len !== 13)) return false;
            first = false;
            if (len > b.length - off - 12) return false;
            off += 12 + len;
            if (type === 'IEND') return true;
        }
        return false;
    }
    if (at([0xff, 0xd8, 0xff])) return b.length > 4 && tail(1024).includes(Buffer.from([0xff, 0xd9]));
    if (at([0x47, 0x49, 0x46, 0x38])) return b.length > 13 && tail(16).includes(0x3b);
    if (at([0x52, 0x49, 0x46, 0x46]) && at([0x57, 0x45, 0x42, 0x50], 8)) return b.readUInt32LE(4) + 8 <= b.length && b.length >= 20;
    if (at([0x42, 0x4d])) return b.length >= 26 && b.readUInt32LE(2) <= b.length && b.readUInt32LE(10) < b.length;
    if (at([0x00, 0x00, 0x01, 0x00])) {
        const n = b.length >= 6 ? b.readUInt16LE(4) : 0;
        if (!n || b.length < 6 + 16 * n) return false;
        for (let k = 0; k < n; k++) {
            const e = 6 + 16 * k;
            const size = b.readUInt32LE(e + 8);
            const start = b.readUInt32LE(e + 12);
            if (!size || start < 6 + 16 * n || start + size > b.length) return false;
        }
        return true;
    }
    return /<svg[\s>]/i.test(b.subarray(0, 4096).toString('utf8'));
}

/**
 * The picture, decoded; null for one canvas can't read. Only a whole
 * picture gets to loadImage (wholeImage), and a decode that never settles
 * counts as unreadable.
 */
async function decodeImage(lib: CanvasLib, bytes: Buffer): Promise<Awaited<ReturnType<CanvasLib['loadImage']>> | null> {
    if (!wholeImage(bytes)) return null;
    let timer: NodeJS.Timeout | undefined;
    try {
        return await Promise.race([
            lib.loadImage(bytes),
            new Promise<null>(resolve => {
                timer = setTimeout(() => resolve(null), 5000);
                timer.unref?.();
            }),
        ]);
    } catch {
        return null;
    } finally {
        clearTimeout(timer);
    }
}

/** A candidate decoded and drawn into a square; its score moved by what it looks like. */
async function draw(files: ProjectFiles, root: string, project: string, c: IconCandidate): Promise<Drawn | null> {
    const lib = await canvas();
    if (!lib) return null;
    let bytes = await files.read(root, c.rel).catch(() => null);
    if (!bytes) return null;
    if (c.rel.toLowerCase().endsWith('.ico')) bytes = icoPNG(bytes) ?? bytes;
    const img = await decodeImage(lib, bytes);
    if (!img) return null;
    const w = img.width;
    const h = img.height;
    if (!w || !h) return null;
    let score = c.score;
    const aspect = Math.max(w, h) / Math.min(w, h);
    // A wordmark or a banner is no mark for a small square.
    if (aspect > 1.6) score -= 40;
    else if (aspect > 1.2) score -= 12;
    const isSvg = c.rel.toLowerCase().endsWith('.svg');
    if (!isSvg) {
        const edge = Math.min(w, h);
        if (edge < 32) score -= 14;
        else if (edge < 64) score -= 6;
        else if (edge >= 256) score += 2;
    }
    const out = lib.createCanvas(ICON_PX, ICON_PX);
    const ctx = out.getContext('2d');
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = 'high';
    const k = Math.min(ICON_PX / w, ICON_PX / h);
    const dw = w * k;
    const dh = h * k;
    ctx.drawImage(img, (ICON_PX - dw) / 2, (ICON_PX - dh) / 2, dw, dh);
    // Nothing drawn (an SVG Skia can't paint, a blank layer): not a logo.
    const px = ctx.getImageData(0, 0, ICON_PX, ICON_PX).data;
    let opaque = 0;
    for (let i = 3; i < px.length; i += 4) if (px[i] > 24) opaque++;
    if (opaque < (ICON_PX * ICON_PX) / 50) return null;
    // A photo that happens to be called what the folder is: longer one way,
    // and nothing of its frame left clear.
    if (!isSvg && aspect > 1.2 && opaque > dw * dh * 0.97 && nameForms(project).includes(stem(path.posix.basename(c.rel)))) return null;
    // A black (or white) mark on nothing disappears on a card of the same
    // shade in one of the themes; a full app icon reads on both.
    const coverage = opaque / (ICON_PX * ICON_PX);
    if (coverage < 0.55) {
        let lum = 0;
        let spread = 0;
        const ls: number[] = [];
        for (let i = 0; i < px.length; i += 4) {
            if (px[i + 3] <= 24) continue;
            const l = (0.2126 * px[i] + 0.7152 * px[i + 1] + 0.0722 * px[i + 2]) / 255;
            ls.push(l);
            lum += l;
        }
        lum /= ls.length;
        for (const l of ls) spread += Math.abs(l - lum);
        spread /= ls.length;
        if ((lum < 0.18 || lum > 0.88) && spread < 0.12) score -= 10;
    }
    return { png: out.toBuffer('image/png'), score };
}

/**
 * A picture someone chose for a workspace (custom-icons.ts), drawn whole
 * into the same small square PNG a found logo is; null when it isn't one.
 */
export async function squareIcon(bytes: Buffer): Promise<Buffer | null> {
    const lib = await canvas();
    if (!lib || !bytes.length || bytes.length > MAX_BYTES) return null;
    bytes = icoPNG(bytes) ?? bytes;
    const img = await decodeImage(lib, bytes);
    if (!img) return null;
    const w = img.width;
    const h = img.height;
    if (!w || !h) return null;
    const out = lib.createCanvas(ICON_PX, ICON_PX);
    const ctx = out.getContext('2d');
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = 'high';
    const k = Math.min(ICON_PX / w, ICON_PX / h);
    ctx.drawImage(img, (ICON_PX - w * k) / 2, (ICON_PX - h * k) / 2, w * k, h * k);
    return out.toBuffer('image/png');
}

/** A folder's logo as a small PNG, and the file it came from; null for none. */
export async function findProjectIcon(root: string, files: ProjectFiles = localFiles): Promise<{ png: Buffer; file: string } | null> {
    const project = path.posix.basename(root.replace(/\\/g, '/').replace(/\/+$/, ''));
    const ranked = rankIconPaths(await files.images(root), project);
    let best: (Drawn & { rel: string }) | null = null;
    for (const c of ranked) {
        // The rest can't beat the best even with every bonus.
        if (best && c.score + 2 < best.score) break;
        const d = await draw(files, root, project, c);
        if (d && (!best || d.score > best.score)) best = { ...d, rel: c.rel };
    }
    return best ? { png: best.png, file: best.rel } : null;
}

interface Kept {
    at: number;
    icon: Promise<{ png: Buffer; file: string } | null>;
}

const KEEP_MS = 10 * 60_000;

/** A pane's folder: on this machine (machine null), or on another of hc's. */
export interface PaneSpace {
    workspace: string;
    cwd: string;
    machine?: string | null;
}

/** Every workspace's logo, one look per folder, kept KEEP_MS. */
export class HerdrProjectIcons {
    private byRoot = new Map<string, Kept>();
    private rootOf = new Map<string, { at: number; root: Promise<string | null> }>();

    /**
     * `filesOn` gives where a machine's folders are read (null: this one);
     * null when that machine can't be read.
     */
    constructor(
        private readonly find: (root: string, files: ProjectFiles) => Promise<{ png: Buffer; file: string } | null> = findProjectIcon,
        private readonly filesOn: (machine: string | null) => ProjectFiles | null = m => (m ? null : localFiles)
    ) {}

    private root(files: ProjectFiles, machine: string, cwd: string): Promise<string | null> {
        const key = `${machine}\0${cwd}`;
        const kept = this.rootOf.get(key);
        if (kept && Date.now() - kept.at < KEEP_MS) return kept.root;
        const root = files.root(cwd).catch(() => null);
        this.rootOf.set(key, { at: Date.now(), root });
        return root;
    }

    private icon(files: ProjectFiles, machine: string, root: string): Kept['icon'] {
        const key = `${machine}\0${root}`;
        const kept = this.byRoot.get(key);
        if (kept && Date.now() - kept.at < KEEP_MS) return kept.icon;
        const icon = this.find(root, files).catch(() => null);
        this.byRoot.set(key, { at: Date.now(), icon });
        return icon;
    }

    /**
     * The logo of the project in a folder on this machine as a data: URL;
     * null for none. A project may be a part of a bigger checkout (apps/web):
     * its own logo first, then the checkout's.
     */
    async forFolder(folder: string): Promise<string | null> {
        const dir = path.resolve(folder);
        let icon = tooWide(dir, path.resolve(os.homedir())) ? null : await this.icon(localFiles, '', dir);
        if (!icon) {
            const root = await this.root(localFiles, '', dir);
            if (!root || root === dir || root === (await fs.promises.realpath(dir).catch(() => dir))) return null;
            icon = await this.icon(localFiles, '', root);
        }
        return icon && `data:image/png;base64,${icon.png.toString('base64')}`;
    }

    /**
     * Each workspace's logo as a data: URL, by workspace id. A workspace's
     * folder is the checkout most of its panes are in.
     */
    async forPanes(panes: PaneSpace[]): Promise<Record<string, string>> {
        const roots = new Map<string, Map<string, { n: number; machine: string; files: ProjectFiles; root: string }>>();
        const filesBy = new Map<string, ProjectFiles | null>();
        await Promise.all(
            panes.map(async p => {
                const machine = p.machine ?? '';
                if (!filesBy.has(machine)) filesBy.set(machine, this.filesOn(p.machine || null));
                const files = filesBy.get(machine);
                if (!files) return;
                const root = await this.root(files, machine, p.cwd);
                if (!root) return;
                const counts = roots.get(p.workspace) ?? new Map();
                const key = `${machine}\0${root}`;
                const c = counts.get(key) ?? { n: 0, machine, files, root };
                c.n++;
                counts.set(key, c);
                roots.set(p.workspace, counts);
            })
        );
        const out: Record<string, string> = {};
        await Promise.all(
            [...roots].map(async ([ws, counts]) => {
                const top = [...counts.values()].sort((a, b) => b.n - a.n || a.root.length - b.root.length)[0];
                const icon = top ? await this.icon(top.files, top.machine, top.root) : null;
                if (icon) out[ws] = `data:image/png;base64,${icon.png.toString('base64')}`;
            })
        );
        return out;
    }
}
