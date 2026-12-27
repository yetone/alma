// pi sessions for panes nothing named.
//
// pi does not say which session it is in unless herdr's pi extension is
// installed (`herdr integration install pi`). Without it a pi pane in the
// herdr command line had no session, and Alma's chat view stayed empty while
// the terminal showed the talk (Discord: oioio). pi names each session file
// for the folder and the moment it began, which picks the pane out.

import fs from 'fs';
import os from 'os';
import path from 'path';

export interface UnnamedPiPane {
    pane_id: string;
    agent?: string | null;
    cwd?: string | null;
    foreground_cwd?: string | null;
    agent_session?: { value?: string } | null;
    /**
     * The session Alma named for this pane, looked at again: the pane has none
     * in the look (`agent_session` is null), but no other pane may take it.
     */
    alma_named?: string | null;
}

export interface PiSessionFile {
    id: string;
    /** When the session began, from the file's name. */
    at: number;
    name: string;
}

/**
 * The pi agents whose sessions Alma reads: pi itself and oh-my-pi (`omp`), a
 * fork of it that writes the same session files under ~/.omp, in folders
 * named its own way (Timon on X asked for omp's chats).
 */
export type PiAgent = 'pi' | 'omp';

export const isPiAgent = (agent: string | null | undefined): agent is PiAgent => agent === 'pi' || agent === 'omp';

/**
 * A pane's session as phones and the desktop are given it: an omp session is
 * a pi session file, and every client opens pi's chats (and none knows omp's),
 * so it goes out as pi's, as Herdr.app's panes already do (core-source.ts).
 * Null when it needs no change.
 */
export function ompSessionAsPi<S extends { agent?: string | null; value?: string | null }>(s: S | null | undefined): (S & { agent: 'pi' }) | null {
    return s?.agent === 'omp' && s.value ? { ...s, agent: 'pi' } : null;
}

/**
 * An omp pane's terminal title in pi's words, which every client already
 * reads: omp writes `π <state> label` (`>` idle, a spinner frame while it
 * works, `!` when it waits on the person, `π: label` with the state off),
 * the label being the session's name, else the folder's. A folder (or no
 * label) only names the agent, as pi's `π - folder` does; a session name is
 * the topic. A TSP terminal's plain `omp` names only the agent too. Null
 * when the title is none of these.
 */
export function ompTitle(title: string | null | undefined, cwd?: string | null, paths: typeof path.posix = path): string | null {
    const t = (title ?? '').trim();
    if (t === 'omp') return 'π';
    const m = /^π(?::\s+(.+)|\s+\S(?:\s+(.+))?|:?)$/u.exec(t);
    if (!m) return null;
    const label = (m[1] ?? m[2] ?? '').trim();
    if (!label) return 'π';
    const folder = cwd ? paths.basename(cwd.replace(/[\\/]+$/, '')) : '';
    return label === folder ? `π - ${label}` : label;
}

function piSessionDir(home: string, cwd: string, agent: PiAgent = 'pi'): string {
    if (agent === 'omp') return path.join(home, '.omp', 'agent', 'sessions', ompSessionDirName(real(cwd), real(home), real(os.tmpdir())));
    return path.join(home, '.pi', 'agent', 'sessions', piSessionDirName(cwd));
}

function real(p: string): string {
    try {
        return fs.realpathSync(p);
    } catch {
        return path.resolve(p);
    }
}

/**
 * The folder omp keeps `cwd`'s sessions in, as its session-paths.ts names
 * it from the folder's real path: one under the temp folder is `-tmp-a-b`
 * (the temp folder is looked at first, as it may be inside home), one under
 * home `-a-b` (home itself `-`), any other pi's `--a-b--`.
 */
export function ompSessionDirName(cwd: string, home: string, tmp: string, paths: typeof path.posix = path): string {
    const under = (root: string): string | null => {
        const rel = paths.relative(root, cwd);
        return rel === '' || (!rel.startsWith('..') && !paths.isAbsolute(rel)) ? rel : null;
    };
    const named = (prefix: string, rel: string): string => {
        const e = rel.replace(/[/\\:]/g, '-');
        return e ? (prefix.endsWith('-') ? prefix + e : `${prefix}-${e}`) : prefix;
    };
    const inTmp = under(tmp);
    if (inTmp !== null) return named('-tmp', inTmp);
    const inHome = under(home);
    if (inHome !== null) return named('-', inHome);
    return `--${cwd.replace(/^[/\\]/, '').replace(/[/\\:]/g, '-')}--`;
}

/** The folder pi keeps `cwd`'s sessions in: `--a-b--`. */
export function piSessionDirName(cwd: string): string {
    return `--${cwd.replace(/^[/\\]/, '').replace(/[/\\:]/g, '-')}--`;
}

/** A pi session file's ID and when it began, from its name; null for any other file. */
export function piSessionFileName(n: string): PiSessionFile | null {
    const m = n.match(/^(\d{4}-\d\d-\d\d)T(\d\d)-(\d\d)-(\d\d)-(\d{3})Z_([\w-]+)\.jsonl$/);
    return m ? { id: m[6], at: Date.parse(`${m[1]}T${m[2]}:${m[3]}:${m[4]}.${m[5]}Z`), name: n } : null;
}

function piSessionFiles(dir: string): PiSessionFile[] | null {
    let names: string[];
    try {
        names = fs.readdirSync(dir);
    } catch {
        return null;
    }
    return names.map(piSessionFileName).filter((f): f is PiSessionFile => !!f);
}

/** The pi sessions in `cwd`'s folder, by ID, with when each began. */
export function piSessionsIn(home: string, cwd: string, agent: PiAgent = 'pi'): { id: string; at: number }[] {
    return (piSessionFiles(piSessionDir(home, cwd, agent)) ?? []).map(f => ({ id: f.id, at: f.at }));
}

/**
 * The one pi session begun in `cwd` since `since` that no pane has, by its
 * ID. A pi that resumed an older session (`pi -c`, `/resume`) or began a
 * second one (`/new`) has no such single file; when it is the only pi in that
 * folder, its session is the one written to last (Discord: mars_chat), and
 * only one written to since `writtenSince`: a pi that was not run to resume
 * one is in no older session until it writes to it.
 */
export function piSessionIn(
    home: string,
    cwd: string,
    since: number,
    claimed: Set<string | undefined>,
    alone: boolean,
    writtenSince = -Infinity,
    agent: PiAgent = 'pi'
): string | null {
    const dir = piSessionDir(home, cwd, agent);
    const fits = piSessionFiles(dir)?.filter(f => !claimed.has(f.id));
    if (!fits) return null;
    const begun = fits.filter(f => f.at >= since);
    if (begun.length === 1) return begun[0].id;
    if (!alone) return null;
    let latest: { id: string; mtime: number } | null = null;
    for (const f of fits) {
        try {
            const mtime = fs.statSync(path.join(dir, f.name)).mtimeMs;
            if (!latest || mtime > latest.mtime) latest = { id: f.id, mtime };
        } catch {
            // Gone since the listing.
        }
    }
    return latest && latest.mtime >= writtenSince ? latest.id : null;
}

/**
 * Whether pi session `id` in `cwd`'s folder was begun or written to since
 * `since`: the session of a pi begun then, or one it took up and wrote to.
 * A session whose file is gone is no pi's.
 */
export function piSessionTouchedSince(home: string, cwd: string, id: string, since: number, agent: PiAgent = 'pi'): boolean {
    const dir = piSessionDir(home, cwd, agent);
    const f = piSessionFiles(dir)?.find(f => f.id === id);
    if (!f) return false;
    if (f.at >= since) return true;
    try {
        return fs.statSync(path.join(dir, f.name)).mtimeMs >= since;
    } catch {
        return false;
    }
}

/** When pi session `id` in `cwd`'s folder began, by its file's name; null when its file is gone. */
export function piSessionBeganAt(home: string, cwd: string, id: string, agent: PiAgent = 'pi'): number | null {
    return piSessionFiles(piSessionDir(home, cwd, agent))?.find(f => f.id === id)?.at ?? null;
}

/** When pi session `id` in `cwd`'s folder was last written to, null when its file is gone. */
export function piSessionWrittenAt(home: string, cwd: string, id: string, agent: PiAgent = 'pi'): number | null {
    const dir = piSessionDir(home, cwd, agent);
    const f = piSessionFiles(dir)?.find(f => f.id === id);
    if (!f) return null;
    try {
        return fs.statSync(path.join(dir, f.name)).mtimeMs;
    } catch {
        return null;
    }
}

/**
 * What each omp session file said of its last activation, read up to `size`.
 * A file is read again only from where it was, as it grows.
 */
const ompActivations = new Map<string, { size: number; mtime: number; at: number | null }>();
const OMP_ACTIVATION = '"customType":"session_activation"';
const OMP_ACTIVATION_TAIL = 1024 * 1024;

/**
 * When omp last took up the session in `file`: it writes a
 * `session_activation` entry as it opens one (`/resume`, `omp -c`,
 * `omp --resume`), the session it then is in. Null when the file says
 * none (an older omp) or is gone.
 */
export function ompActivatedAt(file: string): number | null {
    let st: fs.Stats;
    try {
        st = fs.statSync(file);
    } catch {
        ompActivations.delete(file);
        return null;
    }
    const seen = ompActivations.get(file);
    if (seen && seen.size === st.size && seen.mtime === st.mtimeMs) return seen.at;
    const grown = seen && st.size > seen.size;
    // A line cut where the last read ended is read again whole.
    const from = grown ? Math.max(0, seen.size - 1024) : Math.max(0, st.size - OMP_ACTIVATION_TAIL);
    let at = grown ? seen.at : null;
    try {
        const fd = fs.openSync(file, 'r');
        try {
            const buf = Buffer.alloc(st.size - from);
            const n = fs.readSync(fd, buf, 0, buf.length, from);
            const lines = buf.subarray(0, n).toString('utf8').split('\n');
            if (from > 0) lines.shift();
            for (const line of lines) {
                if (!line.includes(OMP_ACTIVATION)) continue;
                try {
                    const t = Date.parse((JSON.parse(line) as { timestamp?: string }).timestamp ?? '');
                    if (Number.isFinite(t) && (at === null || t > at)) at = t;
                } catch {
                    // A line still being written.
                }
            }
        } finally {
            fs.closeSync(fd);
        }
    } catch {
        return seen?.at ?? null;
    }
    ompActivations.set(file, { size: st.size, mtime: st.mtimeMs, at });
    return at;
}

/**
 * The omp session in `cwd`'s folder taken up last since `since`, of those
 * not in `claimed`: an omp that `/resume`d an older session (or was run
 * with `--resume`) is in it, though it began before the one it left
 * (Discord: SayaGoodBye). Only files written to since are read.
 */
export function ompActivatedIn(home: string, cwd: string, since: number, claimed: Set<string | undefined>): { id: string; at: number } | null {
    const dir = piSessionDir(home, cwd, 'omp');
    let best: { id: string; at: number } | null = null;
    for (const f of piSessionFiles(dir) ?? []) {
        if (claimed.has(f.id)) continue;
        const file = path.join(dir, f.name);
        try {
            if (fs.statSync(file).mtimeMs < since) continue;
        } catch {
            continue;
        }
        const at = ompActivatedAt(file);
        if (at !== null && at >= since && (!best || at > best.at)) best = { id: f.id, at };
    }
    return best;
}

/**
 * Whether pi was run to take up an earlier session: `pi -c`, `pi -r`,
 * `pi --session <file>`, `--session-id`, `--fork`. A pi run without them
 * begins a new one, which it writes no file for until the first message.
 */
const PI_RESUME_FLAGS = new Set(['-c', '--continue', '-r', '--resume', '--restore', '--session', '--session-id', '--fork']);
export function piResumes(argv: readonly string[] | null | undefined): boolean {
    return !!argv?.some(a => PI_RESUME_FLAGS.has(a.split('=')[0]));
}

/**
 * The session a pi was run in by `--session <file>` when that file is named
 * the way pi names its own (`<when>_<id>.jsonl`): that pane's session, file
 * written or not. A launcher that starts each pane's pi so had its new pane
 * given the folder's last-written session, an older one, and its chat showed
 * that talk (GitHub: alma-releases#568).
 */
export function piArgvSession(argv: readonly string[] | null | undefined): PiSessionFile | null {
    if (!argv) return null;
    for (let i = 0; i < argv.length; i++) {
        const [flag, inline] = argv[i].split(/=(.*)/s);
        if (flag !== '--session') continue;
        const value = inline ?? argv[i + 1];
        if (!value) return null;
        return piSessionFileName(value.split(/[/\\]/).pop() ?? '');
    }
    return null;
}

const PI_UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * Explicit session ID passed on a `pi` or `omp` command line (`--session`,
 * `--session-id`, and for omp `--resume` / `-r` / `--restore` with a UUID or
 * session file path). Null when no explicit session ID is present (e.g. bare
 * `--resume` picker).
 */
export function piArgvResumeId(kind: PiAgent, argv: readonly string[] | null | undefined): string | null {
    if (!argv) return null;
    for (let i = 0; i < argv.length; i++) {
        const [flag, inline] = argv[i].split(/=(.*)/s);
        const ok = flag === '--session' || flag === '--session-id' || (kind === 'omp' && (flag === '--resume' || flag === '-r' || flag === '--restore'));
        if (!ok) continue;
        const value = inline ?? argv[i + 1];
        if (!value || value.startsWith('-')) continue;
        const base = value.split(/[/\\]/).pop() ?? '';
        const f = piSessionFileName(base);
        if (f) return f.id;
        if (PI_UUID_RE.test(value)) return value;
    }
    return null;
}

/**
 * herdr's `pane.report_agent_session` for a pi pane's session. herdr takes a
 * session from `herdr:pi`, an agent it hears the whole lifecycle of, only
 * with a pi session_start reason, and lets one replace another only for
 * "new", "resume" or "fork". Without it herdr answered ok and kept the pane
 * unnamed, so its chat stayed empty while pi worked. "resume" is what Alma
 * names: a session that already began, taken up by the pane. `seq` is
 * herdr's order for the pane's `herdr:<agent>` reports: see piReportSeq.
 */
export function piSessionReport(paneId: string, sessionId: string, seq: number, agent: PiAgent = 'pi') {
    return { pane_id: paneId, source: `herdr:${agent}`, agent, seq, agent_session_id: sessionId, session_start_source: 'resume' };
}

/**
 * The seq of Alma's report naming the session of a pi first seen at
 * `seenAt`, after Alma's last report for that pane (`last`). herdr takes a
 * pane's reports from one source only in rising seq, and herdr's pi and omp
 * extensions number theirs from the moment they loaded, in microseconds
 * (`Date.now() * 1000`, then one more each). An agent began no earlier than
 * a minute before Alma saw it, so a seq from then lets its own extension's
 * reports win. Alma's `now * 1_000_000` outran every one of them: a second
 * omp named in the moment before its extension spoke kept that name, and
 * its chat stayed on the session given while omp's own `/new` and
 * `/resume` were dropped (X: @Orz_C).
 */
export function piReportSeq(seenAt: number, last = 0): number {
    return Math.max((seenAt - 60_000) * 1000, last + 1);
}

/** A pane's session as herdr has it, by ID: herdr's pi and omp extensions name it by its file. */
function piSessionKey(value: string): string {
    return piSessionFileName(value.split(/[/\\]/).pop() ?? '')?.id ?? value;
}

/** How long after Alma first saw a pi its session file may say it began: the clocks of a look. */
const PI_SEEN_SLACK_MS = 2_000;

/**
 * Names the herdr command line's pi panes that have no session. A pane's pi
 * began no earlier than a minute before Alma first saw it without one; a pi
 * Alma saw start is named by the file it began, an older one only when it is
 * alone in its folder.
 */
export class PiSessionFinder {
    private firstSeen = new Map<string, number>();
    /** When Alma first looked: a pane seen after that began after it. */
    private watchFrom: number | null = null;

    constructor(private readonly home = os.homedir()) {}

    /** When Alma first saw a pane's pi without a session. */
    seenAt(paneId: string): number | undefined {
        return this.firstSeen.get(paneId);
    }

    find(panes: UnnamedPiPane[], now = Date.now()): { paneId: string; sessionId: string; agent: PiAgent }[] {
        const missing = panes.filter(p => isPiAgent(p.agent) && !p.agent_session?.value && (p.foreground_cwd || p.cwd));
        for (const id of this.firstSeen.keys()) if (!missing.some(p => p.pane_id === id)) this.firstSeen.delete(id);
        if (this.watchFrom === null) this.watchFrom = now;
        if (missing.length === 0) return [];
        // herdr's extensions name a session by its file, Alma by its ID: a
        // second omp in the folder was given the first one's session, which
        // herdr had by its path (X: @Orz_C). A session Alma named is another
        // pane's too while that pane is looked at again: left out, the next
        // pi in the folder took it (X: @Orz_C, again).
        const claimedBy = new Map<string, Set<string>>();
        const claim = (value: string, paneId: string) => {
            const key = piSessionKey(value);
            const by = claimedBy.get(key) ?? new Set<string>();
            by.add(paneId);
            claimedBy.set(key, by);
        };
        for (const p of panes) {
            if (p.agent_session?.value) claim(p.agent_session.value, p.pane_id);
            else if (p.alma_named) claim(p.alma_named, p.pane_id);
        }
        const folder = (p: UnnamedPiPane) => (p.foreground_cwd || p.cwd)!;
        for (const p of missing) if (!this.firstSeen.has(p.pane_id)) this.firstSeen.set(p.pane_id, now);
        // With two pis in a folder, a session begun as one of them came up is
        // that one's: pi names its file for when it started, a little before
        // Alma sees it, so it is the pi seen first at or after then. Without
        // this the pi seen earlier took the session the other began, kept
        // it, and its chat showed the other's talk (X: giluoo64514; Herdr.app
        // panes, by their processes' starts: X: Anthony25794594).
        const watchFrom = this.watchFrom ?? now;
        const ownerOf = (agent: PiAgent, cwd: string, at: number): string | null => {
            let owner: { id: string; seen: number } | null = null;
            let tie = false;
            for (const q of missing) {
                const seen = this.firstSeen.get(q.pane_id)!;
                if (q.agent !== agent || folder(q) !== cwd || seen <= watchFrom) continue;
                if (at < seen - 60_000 || at > seen + PI_SEEN_SLACK_MS) continue;
                if (owner && seen === owner.seen) tie = true;
                else if (!owner || seen < owner.seen) [owner, tie] = [{ id: q.pane_id, seen }, false];
            }
            return tie ? null : (owner?.id ?? null);
        };
        // Whether pane q's pi was running when a session was begun at `at`,
        // so the session may be its `/new`: one there before Alma looked may
        // have begun any, one Alma saw come up began no earlier than a minute
        // before.
        const ranAt = (q: UnnamedPiPane, at: number) => {
            const seen = this.firstSeen.get(q.pane_id)!;
            return seen <= watchFrom || at >= seen - 60_000;
        };
        const out: { paneId: string; sessionId: string; agent: PiAgent }[] = [];
        for (const p of missing) {
            // omp keeps its sessions apart from pi's, under ~/.omp.
            const agent = p.agent as PiAgent;
            const peers = missing.filter(q => q.agent === agent && folder(q) === folder(p) && q.pane_id !== p.pane_id);
            const allPeers = panes.filter(q => q.agent === agent && folder(q) === folder(p) && q.pane_id !== p.pane_id);
            const alone = allPeers.length === 0;
            const notOwn = new Set<string>();
            for (const [key, by] of claimedBy) if ([...by].some(id => id !== p.pane_id)) notOwn.add(key);
            if (peers.length > 0) {
                // Not its own: a session another pi here began as it came up,
                // nor one begun later while another pi here ran, which may be
                // that one's `/new`. The first pi's next session went to an
                // idle second one, whose chat then showed the first's talk
                // (X: @Orz_C).
                for (const f of piSessionsIn(this.home, folder(p), agent)) {
                    const owner = ownerOf(agent, folder(p), f.at);
                    if (owner !== null ? owner !== p.pane_id : peers.some(q => ranAt(q, f.at))) notOwn.add(f.id);
                }
            }
            // A pane Alma already named never jumps to a session begun before
            // its own session finished being written (e.g. a child/sibling
            // session written while this pane stayed active in alma_named; X: @Orz_C).
            if (p.alma_named) {
                const hadWritten = piSessionWrittenAt(this.home, folder(p), p.alma_named, agent);
                if (hadWritten !== null) {
                    for (const f of piSessionsIn(this.home, folder(p), agent)) {
                        if (f.id !== p.alma_named && f.at < hadWritten - 1_000) notOwn.add(f.id);
                    }
                }
            }
            // A pi that came up while Alma watched is in no older session
            // until it writes to one: the folder's last-written file is some
            // earlier pi's, and the new pane's chat showed that talk
            // (GitHub: alma-releases#568).
            const seen = this.firstSeen.get(p.pane_id)!;
            const writtenSince = seen > watchFrom ? seen - 60_000 : -Infinity;
            const id = piSessionIn(this.home, folder(p), seen - 60_000, notOwn, alone, writtenSince, agent);
            if (!id) continue;
            claim(id, p.pane_id);
            out.push({ paneId: p.pane_id, sessionId: id, agent });
        }
        return out;
    }
}

/**
 * Whether a pi's screen shows it just began a new session (`/new`) and
 * nothing has been said in it yet: "✓ New session started" is the last thing
 * in the talk, with only the composer and pi's footer below. pi writes no
 * file for that session until its first message, so its folder can't tell;
 * without this the chat kept the session before `/new` while the terminal
 * showed the new one empty (Discord: heliar0352).
 */
export function piScreenShowsNewSession(text: string): boolean {
    const lines = text.split('\n');
    let at = -1;
    for (let i = lines.length - 1; i >= 0; i--) {
        if (lines[i].includes('New session started')) {
            at = i;
            break;
        }
    }
    if (at < 0) return false;
    // Up to the composer's top edge, a row of box lines: a line of status an
    // extension puts above the composer, at most, not a message and a reply.
    let between = 0;
    for (let i = at + 1; i < lines.length; i++) {
        const line = lines[i].trim();
        if (/^[─━═-]{10,}/.test(line)) return between <= 2;
        if (line) between++;
    }
    // A composer drawn some other way: only it and the footer below.
    return between <= 6;
}

/**
 * The session a running pi or omp is in, from the files it holds open: the
 * one session file directly in a folder of its sessions root
 * (`~/.pi/agent/sessions/<folder>/<time>_<id>.jsonl`, the same under
 * ~/.omp). Its subagents' files sit a level deeper, beside it, and don't
 * count. herdr can be told a pane's session by another pi that pane started
 * (an omp the agent ran to try something inherits the pane's HERDR_PANE_ID,
 * says it began a session there, and herdr then drops the real agent's
 * reports as another session's); the file the agent holds is the truth.
 */
export function heldPiSession(files: readonly string[], home = os.homedir()): { id: string; file: string } | null {
    const roots = [path.join(home, '.pi', 'agent', 'sessions'), path.join(home, '.omp', 'agent', 'sessions')];
    for (const file of files) {
        if (!file.endsWith('.jsonl')) continue;
        const native = path.sep === '/' ? file : file.replaceAll('/', path.sep);
        const root = roots.find(r => native.startsWith(r + path.sep));
        if (!root) continue;
        const rest = native.slice(root.length + 1).split(path.sep);
        if (rest.length !== 2) continue;
        const m = /_([0-9a-f-]{8,})\.jsonl$/i.exec(rest[1]);
        if (m) return { id: m[1], file };
    }
    return null;
}

/** `lsof -nP -Fpn` output: each process's open files by pid. */
export function parseLsofFiles(out: string): Map<number, string[]> {
    const files = new Map<number, string[]>();
    let pid = 0;
    for (const line of out.split('\n')) {
        if (line.startsWith('p')) {
            pid = Number(line.slice(1));
            if (!files.has(pid)) files.set(pid, []);
        } else if (line.startsWith('n') && pid) files.get(pid)!.push(line.slice(1));
    }
    return files;
}

const piTitleCache = new Map<string, { stamp: string; title: string | null }>();
const PI_TITLE_WHOLE_MAX = 512 * 1024;
const PI_TITLE_HEAD_READ = 16 * 1024;
const PI_TITLE_TAIL_READ = 256 * 1024;

/**
 * The session's own title from a pi or omp `.jsonl` transcript (line-0
 * `{"type":"title"}`, session header `title`, or the latest `title_change` /
 * `session_info` name), or null when untitled or unreadable (X: @Orz_C).
 */
export function piSessionTitle(file: string): string | null {
    if (!file) return null;
    let st: fs.Stats;
    try {
        st = fs.statSync(file);
        if (!st.isFile()) return null;
    } catch {
        return null;
    }
    const stamp = `${st.mtimeMs}:${st.size}`;
    const cached = piTitleCache.get(file);
    if (cached && cached.stamp === stamp) return cached.title;

    const title = readPiSessionTitle(file, st.size);
    if (piTitleCache.size > 2000) piTitleCache.clear();
    piTitleCache.set(file, { stamp, title });
    return title;
}

function readPiSessionTitle(file: string, size: number): string | null {
    const chunks: string[] = [];
    let fd = -1;
    try {
        if (size <= PI_TITLE_WHOLE_MAX) {
            chunks.push(fs.readFileSync(file, 'utf8'));
        } else {
            fd = fs.openSync(file, 'r');
            const head = Buffer.allocUnsafe(PI_TITLE_HEAD_READ);
            const hn = fs.readSync(fd, head, 0, head.length, 0);
            if (hn > 0) chunks.push(head.subarray(0, hn).toString('utf8'));
            const tailOff = Math.max(0, size - PI_TITLE_TAIL_READ);
            const tail = Buffer.allocUnsafe(size - tailOff);
            const tn = fs.readSync(fd, tail, 0, tail.length, tailOff);
            if (tn > 0) {
                let s = tail.subarray(0, tn).toString('utf8');
                if (tailOff > 0) {
                    const nl = s.indexOf('\n');
                    s = nl >= 0 ? s.slice(nl + 1) : '';
                }
                if (s) chunks.push(s);
            }
        }
    } catch {
        return null;
    } finally {
        if (fd >= 0) {
            try {
                fs.closeSync(fd);
            } catch {
                /* ignore */
            }
        }
    }

    let headerTitle: string | null = null;
    let latestChange: string | null = null;
    for (const chunk of chunks) {
        for (const line of chunk.split('\n')) {
            if (!line.startsWith('{')) continue;
            if (!line.includes('"title"') && !line.includes('"title_change"') && !line.includes('"session_info"')) continue;
            let o: { type?: unknown; title?: unknown; name?: unknown };
            try {
                o = JSON.parse(line) as { type?: unknown; title?: unknown; name?: unknown };
            } catch {
                continue;
            }
            if (!o || typeof o !== 'object') continue;
            if (o.type === 'title' || o.type === 'session') {
                if (typeof o.title === 'string') {
                    const t = o.title.trim();
                    if (t) headerTitle = t;
                }
            } else if (o.type === 'title_change') {
                if (typeof o.title === 'string') {
                    const t = o.title.trim();
                    if (t) latestChange = t;
                }
            } else if (o.type === 'session_info') {
                if (typeof o.name === 'string') {
                    const t = o.name.trim();
                    if (t) latestChange = t;
                }
            }
        }
    }
    return latestChange ?? headerTitle;
}

const PI_VALUE_FLAGS = new Set([
    '-m',
    '--model',
    '--models',
    '--provider',
    '--thinking',
    '--effort',
    '--session',
    '--session-id',
    '--session-dir',
    '--cwd',
    '-C',
    '--mode',
    '-e',
    '--extension',
    '--skill',
    '--add-dir',
    '--tools',
    '--system-prompt',
    '--append-system-prompt',
    '--api-key',
    '--fork',
    '-r',
    '--resume',
    '--restore',
]);

const PI_ASK_CHARS = 160;
const PI_FIRST_ASK_MAX = 64 * 1024;
const piFirstAskCache = new Map<string, { stamp: string; ask: string | null }>();

function normPiAsk(text: string): string | null {
    const s = text.replace(/\s+/g, ' ').trim().slice(0, PI_ASK_CHARS);
    return s || null;
}

/**
 * The initial task prompt passed on a `pi` or `omp` command line (e.g.
 * `hc run --bg omp "fix bug X"`), normalized for matching against a session
 * file's first user message when several child agents boot at once in one
 * folder (X: @Orz_C). Null for interactive shells or bare `pi`/`omp`.
 */
export function piArgvPrompt(argv: readonly string[] | null | undefined): string | null {
    if (!argv || argv.length < 2) return null;
    const base = (a: string) =>
        (a.split(/[\\/]/).pop() ?? '')
            .replace(/\.(js|mjs|cjs|exe)$/i, '')
            .toLowerCase();
    const isPiWord = (a: string) => {
        const b = base(a);
        return b === 'pi' || b === 'omp' || /[\\/]pi-coding-agent[\\/]/.test(a);
    };
    let start = -1;
    for (let i = 0; i < Math.min(argv.length, 4); i++) {
        if (isPiWord(argv[i])) {
            start = i + 1;
            break;
        }
        const b = base(argv[i]);
        if (b !== 'node' && b !== 'bun' && b !== 'deno' && b !== 'npx' && b !== 'bunx' && b !== 'pnpx' && b !== 'env' && !argv[i].startsWith('-')) break;
    }
    if (start < 0 || start >= argv.length) return null;
    const words: string[] = [];
    let literal = false;
    for (let i = start; i < argv.length; i++) {
        const a = argv[i];
        if (!literal) {
            if (a === '--') {
                literal = true;
                continue;
            }
            if (a.startsWith('-')) {
                if (!a.includes('=') && PI_VALUE_FLAGS.has(a)) i++;
                continue;
            }
        }
        if (a.trim()) words.push(a);
    }
    return words.length ? normPiAsk(words.join(' ')) : null;
}

/** The first user message written in pi/omp session `id` in `cwd`, normalized; null when none yet. */
export function piFirstAsk(home: string, cwd: string, id: string, agent: PiAgent = 'pi'): string | null {
    const dir = piSessionDir(home, cwd, agent);
    const f = piSessionFiles(dir)?.find(x => x.id === id);
    if (!f) return null;
    const file = path.join(dir, f.name);
    let st: fs.Stats;
    try {
        st = fs.statSync(file);
        if (!st.isFile()) return null;
    } catch {
        return null;
    }
    const stamp = `${st.mtimeMs}:${st.size}`;
    const cached = piFirstAskCache.get(file);
    if (cached && cached.stamp === stamp) return cached.ask;
    let ask: string | null = null;
    let fd = -1;
    try {
        fd = fs.openSync(file, 'r');
        const len = Math.min(st.size, PI_FIRST_ASK_MAX);
        const buf = Buffer.allocUnsafe(len);
        const n = fs.readSync(fd, buf, 0, len, 0);
        if (n > 0) {
            for (const line of buf.subarray(0, n).toString('utf8').split('\n')) {
                if (!line.startsWith('{') || !line.includes('"user"')) continue;
                let o: { type?: unknown; message?: { role?: unknown; content?: unknown } };
                try {
                    o = JSON.parse(line) as { type?: unknown; message?: { role?: unknown; content?: unknown } };
                } catch {
                    continue;
                }
                if (o?.type !== 'message' || o.message?.role !== 'user') continue;
                const c = o.message.content;
                let text = '';
                if (typeof c === 'string') text = c;
                else if (Array.isArray(c)) {
                    text = c
                        .map(b => (b && typeof b === 'object' && (b as { type?: unknown }).type === 'text' && typeof (b as { text?: unknown }).text === 'string' ? (b as { text: string }).text : ''))
                        .filter(Boolean)
                        .join('\n');
                }
                ask = normPiAsk(text);
                if (ask) break;
            }
        }
    } catch {
        ask = null;
    } finally {
        if (fd >= 0) {
            try {
                fs.closeSync(fd);
            } catch {
                /* ignore */
            }
        }
    }
    if (piFirstAskCache.size > 2000) piFirstAskCache.clear();
    piFirstAskCache.set(file, { stamp, ask });
    return ask;
}

/** Whether a session's first user message matches a pane's launch prompt. */
export function samePiAsk(first: string | null, ask: string | null): boolean {
    if (!first || !ask) return false;
    const n = Math.min(first.length, ask.length);
    return n >= Math.min(12, ask.length) && first.slice(0, n) === ask.slice(0, n);
}
