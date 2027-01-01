import Database from 'better-sqlite3';
import { execFile } from 'child_process';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { fileURLToPath } from 'url';
import { promisify } from 'util';

import { coreId } from './core-snapshot';

const run = promisify(execFile);

/**
 * Names the conversation of each Antigravity (agy) pane.
 *
 * herdr only learns an agy pane's conversation from its optional
 * antigravity-cli hook, and its session files (`implicit/*.pb`) are
 * encrypted. What agy does leave is a lock file per conversation it has
 * open, `<app data>/presence/<conversation id>.lock`, which the process
 * keeps open while it runs, and a readable transcript of the conversation
 * under `<app data>/brain/<conversation id>/.system_generated/logs/`. The
 * pane comes from the process's environment: HERDR_PANE_ID in the old
 * herdr, HC_TERMINAL_ID (the terminal's address) in herdr-core.
 *
 * The app data folder is ~/.gemini/antigravity-cli for the CLI, but agy
 * takes any ~/.gemini/<name> it was pointed at, and it runs under the names
 * herdr knows it by (agy, antigravity, antigravity-cli; Discord: Sergio).
 * Windows has no lsof and no other process's environment, so there the
 * pane's agy is found among the processes herdr-core sees under its
 * terminal, and its conversation in the log each agy process writes.
 * Where no process names a pane, the newest conversation agy's index has
 * for the pane's folder since the pane started running agy stands in.
 */

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** An agy process's command line: its program, by any of the names herdr knows it by, as a word of its own. */
export const AGY_COMMAND = '(^|/)(agy|antigravity|antigravity-cli)( |$)';

export function agyRoot(home = os.homedir()): string {
    return path.join(home, '.gemini', 'antigravity-cli');
}

/** App data folders seen in the locks agy processes hold, for the ones found nowhere else. */
const seenRoots = new Set<string>();

/**
 * The folders agy may keep its app data in: the environment's, the CLI's,
 * every ~/.gemini/<name> with conversations, and those its processes were
 * seen using.
 */
export function agyDataDirs(home = os.homedir(), env: Record<string, string | undefined> = process.env): string[] {
    const gemini = env.ANTIGRAVITY_GEMINI_DIR || path.join(home, '.gemini');
    const dirs = [env.ANTIGRAVITY_APP_DATA_DIR, env.JETSKI_APP_DATA_DIR, path.join(gemini, 'antigravity-cli')];
    try {
        for (const e of fs.readdirSync(gemini, { withFileTypes: true })) {
            const dir = path.join(gemini, e.name);
            if (e.isDirectory() && (fs.existsSync(path.join(dir, 'brain')) || fs.existsSync(path.join(dir, 'presence')))) dirs.push(dir);
        }
    } catch {
        /* no ~/.gemini */
    }
    return [...new Set([...dirs.filter((d): d is string => !!d), ...seenRoots])];
}

/** The conversation a presence lock names, when the path is one. */
export function presenceConversation(file: string): string | null {
    const m = /[\\/]presence[\\/]([^\\/]+)\.lock$/.exec(file);
    return m && UUID.test(m[1]) ? m[1].toLowerCase() : null;
}

/** The pane a process's command line and environment name, as the hub's snapshot calls it. */
export function agyPaneOf(command: string): string | null {
    const core = /(?:^|\s)HC_TERMINAL_ID=(\S+)/.exec(command)?.[1];
    if (core) return coreId(core);
    return /(?:^|\s)HERDR_PANE_ID=(\S+)/.exec(command)?.[1] ?? null;
}

/** `ps -ww -E -o pid=,command=` output → PID → pane. */
export function parseAgyPs(text: string): Map<string, string> {
    const out = new Map<string, string>();
    for (const line of text.split('\n')) {
        const m = /^\s*(\d+)\s+(.*)$/.exec(line);
        if (!m) continue;
        const pane = agyPaneOf(m[2]);
        if (pane) out.set(m[1], pane);
    }
    return out;
}

/**
 * `lsof -Fpn` output → PID → the conversation whose lock it has open. A
 * process holding several (it switched conversations without letting the
 * first go) is in the one whose lock was written last.
 */
export function parseLsofPresence(text: string, writtenAt: (file: string) => number = mtime): Map<string, string> {
    const best = new Map<string, { id: string; at: number }>();
    let pid = '';
    for (const line of text.split('\n')) {
        if (line.startsWith('p')) pid = line.slice(1);
        else if (line.startsWith('n') && pid) {
            const file = line.slice(1);
            const id = presenceConversation(file);
            if (!id) continue;
            seenRoots.add(path.dirname(path.dirname(file)));
            const at = writtenAt(file);
            const had = best.get(pid);
            if (!had || at > had.at) best.set(pid, { id, at });
        }
    }
    return new Map([...best].map(([pid, v]) => [pid, v.id]));
}

function mtime(file: string): number {
    try {
        return fs.statSync(file).mtimeMs;
    } catch {
        return 0;
    }
}

/** What a look at the running agy processes found. */
export interface AgyLook {
    /** Pane → the conversation its agy process has open. */
    conversations: Map<string, string>;
    /** The panes an agy process was found in, with a conversation open or not yet. */
    panes: Set<string>;
}

/** The presence locks in agy's app data folders, newest first. */
function presenceLocks(roots: string[]): string[] {
    const locks: { file: string; at: number }[] = [];
    for (const root of roots) {
        const dir = path.join(root, 'presence');
        try {
            for (const name of fs.readdirSync(dir)) {
                const file = path.join(dir, name);
                if (presenceConversation(file)) locks.push({ file, at: mtime(file) });
            }
        } catch {
            /* none here */
        }
    }
    return locks
        .sort((a, b) => b.at - a.at)
        .slice(0, 500)
        .map(l => l.file);
}

/** A process in an agy pane: its pid, and when it started (ms, 0 when unknown). */
export interface AgyProcess {
    pid: number;
    start: number;
}

/** The pid an agy log's first line names: `Starting language server process with pid 20864`. */
export function agyLogPid(head: string): number | null {
    const m = /Starting language server process with pid (\d+)/.exec(head);
    return m ? Number(m[1]) : null;
}

/** The conversation an agy log last went into (a new one, a `/new`, a resume), if any. */
export function agyLogConversation(text: string): string | null {
    let last: string | null = null;
    const re = /\] Streaming conversation ([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\b/gi;
    for (let m = re.exec(text); m; m = re.exec(text)) last = m[1].toLowerCase();
    return last;
}

/**
 * What an agy process last set, as its log says: the model it runs by the
 * name its picker shows ("Gemini 4 Neon (High)", which holds the effort),
 * and the mode Shift+Tab cycled it to ("auto", "plan", "accept-edits", ''
 * for the default). Neither is in the transcript until the next message.
 */
export interface AgyLogSettings {
    label: string | null;
    mode: string | null;
}

const RE_AGY_LABEL = /Propagating selected model override to backend: label="([^"\n]*)"/g;
const RE_AGY_MODE = /\] SetCycleMode called: ?([^\r\n]*)/g;

/** The model and mode `text` (whole lines of an agy log) sets last, over `into`. */
export function agyLogSettings(text: string, into: AgyLogSettings = { label: null, mode: null }): AgyLogSettings {
    for (let m = RE_AGY_LABEL.exec(text); m; m = RE_AGY_LABEL.exec(text)) into.label = Buffer.from(m[1], 'latin1').toString('utf8');
    for (let m = RE_AGY_MODE.exec(text); m; m = RE_AGY_MODE.exec(text)) into.mode = m[1].trim();
    RE_AGY_LABEL.lastIndex = 0;
    RE_AGY_MODE.lastIndex = 0;
    return into;
}

interface AgyLogState extends AgyLogSettings {
    pid: number;
    born: number;
    read: number;
    id: string | null;
    tail: string;
}

/** Each log read so far: whose it is, when it began, how far it was read, the conversation it was in and what it set. */
const agyLogs = new Map<string, AgyLogState>();

/** Reads what was added to an agy log since the last look, and the conversation it names now. */
function agyLogNow(file: string, log: AgyLogState): string | null {
    let fd: number | null = null;
    try {
        fd = fs.openSync(file, 'r');
        const buf = Buffer.alloc(256 * 1024);
        for (;;) {
            const n = fs.readSync(fd, buf, 0, buf.length, log.read);
            if (n <= 0) break;
            log.read += n;
            // A line cut by the read is finished by the next one.
            const text = log.tail + buf.subarray(0, n).toString('latin1');
            const nl = text.lastIndexOf('\n');
            const lines = text.slice(0, nl + 1);
            log.id = agyLogConversation(lines) ?? log.id;
            agyLogSettings(lines, log);
            log.tail = text.slice(nl + 1).slice(-4096);
        }
    } catch {
        /* gone */
    } finally {
        if (fd !== null) fs.closeSync(fd);
    }
    return log.id;
}

/**
 * Drops the logs gone from a folder just listed. Dropping them all at a
 * count made a folder with more logs than that read again from the start at
 * every look.
 */
function forgetAgyLogs(dir: string, names: string[]): void {
    if (agyLogs.size <= names.length) return;
    const here = new Set(names.map(n => path.join(dir, n)));
    for (const file of agyLogs.keys()) if (path.dirname(file) === dir && !here.has(file)) agyLogs.delete(file);
}

/** The log's entry in `agyLogs`, made on the first look; null until its first line names its pid. */
function agyLogOf(file: string): AgyLogState | null {
    const had = agyLogs.get(file);
    if (had) return had.pid < 0 ? null : had;
    let head = '';
    let born = 0;
    try {
        const fd = fs.openSync(file, 'r');
        try {
            const buf = Buffer.alloc(1024);
            head = buf.subarray(0, fs.readSync(fd, buf, 0, buf.length, 0)).toString('latin1');
            const st = fs.fstatSync(fd);
            // When it was begun; an open file's mtime may lag on Windows, but not precede it.
            born = st.birthtimeMs > 0 ? Math.min(st.birthtimeMs, st.mtimeMs) : st.mtimeMs;
        } finally {
            fs.closeSync(fd);
        }
    } catch {
        return null;
    }
    const pid = agyLogPid(head);
    // Not written yet: looked at again next time.
    if (pid === null) {
        if (head.includes('\n')) agyLogs.set(file, { pid: -1, born, read: 0, id: null, tail: '', label: null, mode: null });
        return null;
    }
    const log: AgyLogState = { pid, born, read: 0, id: null, tail: '', label: null, mode: null };
    agyLogs.set(file, log);
    return log;
}

/**
 * The model and mode the agy in a conversation set last, from the newest
 * log (by name, which is when it began) whose process is in it now; null
 * when none is, as for a conversation read from another machine. The logs
 * sit in the app data folder whose `brain/` holds the transcript.
 */
export function agyLiveSettings(transcript: string): AgyLogSettings | null {
    const logs = path.dirname(transcript);
    const id = path.basename(path.dirname(path.dirname(logs))).toLowerCase();
    if (!UUID.test(id)) return null;
    const dir = path.join(path.dirname(path.dirname(path.dirname(path.dirname(logs)))), 'log');
    let names: string[];
    try {
        names = fs.readdirSync(dir).filter(n => n.endsWith('.log'));
    } catch {
        return null;
    }
    names.sort((a, b) => (a < b ? 1 : a > b ? -1 : 0));
    let out: AgyLogSettings | null = null;
    for (const name of names) {
        const file = path.join(dir, name);
        const log = agyLogOf(file);
        if (!log || agyLogNow(file, log) !== id) continue;
        out = { label: log.label, mode: log.mode };
        break;
    }
    forgetAgyLogs(dir, names);
    return out;
}

/**
 * Where no process can be asked which lock it holds (Windows), its log
 * says the same: agy writes one per process under `<app data>/log/`, whose
 * first line names its pid and which says `Streaming conversation <id>`
 * each time it goes into a conversation. `panes` are the processes in each
 * agy pane (the shell's and those under it): the newest log of one of them,
 * begun after it started, is the pane's agy's.
 */
export function agyLookFromLogs(panes: Map<string, AgyProcess[]>, roots: string[]): AgyLook {
    const out: AgyLook = { conversations: new Map(), panes: new Set() };
    const owner = new Map<number, { pane: string; start: number }>();
    for (const [pane, procs] of panes) for (const p of procs) owner.set(p.pid, { pane, start: p.start });
    if (owner.size === 0) return out;
    const best = new Map<string, { file: string; born: number }>();
    for (const root of roots) {
        const dir = path.join(root, 'log');
        let names: string[];
        try {
            names = fs.readdirSync(dir).filter(n => n.endsWith('.log'));
        } catch {
            continue;
        }
        forgetAgyLogs(dir, names);
        for (const name of names) {
            const file = path.join(dir, name);
            const log = agyLogOf(file);
            if (!log) continue;
            const who = owner.get(log.pid);
            // A pid Windows gave again: the log is an earlier process's.
            if (!who || (who.start && log.born < who.start - 60_000)) continue;
            const had = best.get(who.pane);
            if (!had || log.born > had.born) best.set(who.pane, { file, born: log.born });
        }
    }
    for (const [pane, { file }] of best) {
        out.panes.add(pane);
        const id = agyLogNow(file, agyLogs.get(file)!);
        if (id) out.conversations.set(pane, id);
    }
    return out;
}

/** The agys found by the locks they hold, whatever their process is called, and when they were looked for. */
const lockScan = { at: 0, pids: new Set<string>() };
const LOCK_SCAN_MS = 60_000;

/**
 * The running agy processes in herdr panes: pane → conversation. macOS and
 * Linux by the lock each holds; Windows by each one's log, given the
 * processes in each agy pane.
 */
export async function agyConversations(processes?: () => Map<string, AgyProcess[]>): Promise<AgyLook> {
    const out: AgyLook = { conversations: new Map(), panes: new Set() };
    if (process.platform === 'win32') return processes ? agyLookFromLogs(processes(), agyDataDirs()) : out;
    if (process.platform !== 'darwin' && process.platform !== 'linux') return out;
    const stdout = async (cmd: string, args: string[]) => {
        try {
            return (await run(cmd, args, { timeout: 3_000, maxBuffer: 16 * 1024 * 1024 })).stdout;
        } catch (err) {
            // ps and lsof exit non-zero when one PID is gone, yet print the rest.
            return String((err as { stdout?: unknown }).stdout ?? '');
        }
    };
    const pids = new Set((await stdout('pgrep', ['-f', AGY_COMMAND])).split('\n').filter(Boolean));
    if (process.platform === 'linux') {
        const bestPid = new Map<string, number>();
        for (const pid of pids) {
            try {
                const env = fs.readFileSync(`/proc/${pid}/environ`, 'utf8').split('\0').join(' ');
                const pane = agyPaneOf(env);
                if (!pane) continue;
                out.panes.add(pane);
                let best: { id: string; at: number } | null = null;
                for (const fd of fs.readdirSync(`/proc/${pid}/fd`)) {
                    let target: string;
                    try {
                        target = fs.readlinkSync(`/proc/${pid}/fd/${fd}`);
                    } catch {
                        continue;
                    }
                    const id = presenceConversation(target);
                    if (!id) continue;
                    seenRoots.add(path.dirname(path.dirname(target)));
                    const at = mtime(target);
                    if (!best || at > best.at) best = { id, at };
                }
                if (best) {
                    const n = Number(pid);
                    const hadPid = bestPid.get(pane);
                    if (hadPid === undefined || (Number.isFinite(n) && n > 0 && n < hadPid)) {
                        bestPid.set(pane, Number.isFinite(n) && n > 0 ? n : Number.MAX_SAFE_INTEGER);
                        out.conversations.set(pane, best.id);
                    }
                }
            } catch {
                /* gone, or not ours */
            }
        }
        return out;
    }
    // Whoever holds a lock is an agy, whatever its process is called. Asking
    // lsof who holds every lock makes it go through every process on the
    // Mac, and dead agys leave their locks behind: that is done once a
    // minute, and each look in between asks only of the agys known.
    const now = Date.now();
    if (now - lockScan.at > LOCK_SCAN_MS) {
        lockScan.at = now;
        const locks = presenceLocks(agyDataDirs());
        lockScan.pids = new Set(locks.length ? parseLsofPresence(await stdout('lsof', ['-Fpn', '--', ...locks])).keys() : []);
    }
    for (const pid of lockScan.pids) pids.add(pid);
    if (pids.size === 0) return out;
    const held = parseLsofPresence(await stdout('lsof', ['-nP', '-Fpn', '-p', [...pids].join(',')]));
    const panes = parseAgyPs(await stdout('ps', ['-ww', '-E', '-o', 'pid=,command=', '-p', [...pids].join(',')]));
    const bestPid = new Map<string, number>();
    for (const [pid, pane] of panes) {
        out.panes.add(pane);
        const id = held.get(pid);
        if (id) {
            const n = Number(pid);
            const hadPid = bestPid.get(pane);
            if (hadPid === undefined || (Number.isFinite(n) && n > 0 && n < hadPid)) {
                bestPid.set(pane, Number.isFinite(n) && n > 0 ? n : Number.MAX_SAFE_INTEGER);
                out.conversations.set(pane, id);
            }
        }
    }
    return out;
}

/** The transcript agy writes for a conversation, once it has one, in whichever app data folder it is. */
export function findAgyTranscript(id: string, home = os.homedir(), roots = agyDataDirs(home)): string | null {
    if (!UUID.test(id)) return null;
    for (const root of roots) {
        const file = path.join(root, 'brain', id.toLowerCase(), '.system_generated', 'logs', 'transcript.jsonl');
        if (fs.existsSync(file)) return file;
    }
    return null;
}

/** A conversation in agy's index: the folders it works in and when it last moved. */
export interface AgyRecent {
    id: string;
    workspaces: string[];
    at: number;
}

/** agy's timestamps: `2026-11-17 09:19:47.570789+00:00`. */
export function agyTime(text: string): number {
    const m = /^(\d{4}-\d\d-\d\dT?\s?\d\d:\d\d:\d\d)(\.\d+)?(.*)$/.exec(text.trim());
    if (!m) return NaN;
    return Date.parse(`${m[1].replace(' ', 'T')}${(m[2] ?? '').slice(0, 4)}${m[3] || 'Z'}`);
}

/** The conversations with any steps in each app data folder's conversation_summaries.db. */
export function agyRecentConversations(roots = agyDataDirs()): AgyRecent[] {
    const out: AgyRecent[] = [];
    for (const root of roots) {
        const file = path.join(root, 'conversation_summaries.db');
        if (!fs.existsSync(file)) continue;
        let db: Database.Database | null = null;
        try {
            db = new Database(file, { readonly: true, fileMustExist: true });
            const rows = db
                .prepare('SELECT conversation_id AS id, workspace_uris AS uris, last_modified_time AS at FROM conversation_summaries WHERE step_count > 0')
                .all() as { id: string; uris: string; at: string }[];
            for (const r of rows) {
                if (!UUID.test(r.id)) continue;
                let uris: unknown;
                try {
                    uris = JSON.parse(r.uris);
                } catch {
                    continue;
                }
                const workspaces = (Array.isArray(uris) ? uris : []).flatMap(u => {
                    try {
                        return typeof u === 'string' && u.startsWith('file:') ? [fileURLToPath(u)] : [];
                    } catch {
                        return [];
                    }
                });
                out.push({ id: r.id.toLowerCase(), workspaces, at: agyTime(r.at) });
            }
        } catch {
            /* locked, or another shape */
        } finally {
            db?.close();
        }
    }
    return out;
}

/**
 * What agy's index (conversation_summaries.db, in the app data folder the
 * transcript is in) says of the transcript's conversation: how many steps
 * it has and when its row last changed. A /rewind changes only this.
 */
export function agyIndexEntry(transcript: string): { count: number; at: number } | null {
    const logs = path.dirname(transcript);
    const conversation = path.basename(path.dirname(path.dirname(logs)));
    const root = path.dirname(path.dirname(path.dirname(path.dirname(logs))));
    if (!UUID.test(conversation)) return null;
    const file = path.join(root, 'conversation_summaries.db');
    if (!fs.existsSync(file)) return null;
    let db: Database.Database | null = null;
    try {
        db = new Database(file, { readonly: true, fileMustExist: true });
        const row = db
            .prepare('SELECT step_count AS count, last_modified_time AS at FROM conversation_summaries WHERE lower(conversation_id) = ?')
            .get(conversation.toLowerCase()) as { count: number; at: string } | undefined;
        if (!row || typeof row.count !== 'number') return agyMetaEntry(root, conversation);
        const indexed = { count: row.count, at: agyTime(String(row.at ?? '')) || 0 };
        const meta = agyMetaEntry(root, conversation);
        return meta && meta.at > indexed.at ? meta : indexed;
    } catch {
        return null;
    } finally {
        db?.close();
    }
}

interface AgyTitleEntry {
    title: string;
    at: number;
}

const agyMetaCache = new Map<string, { stamp: string; byId: Map<string, { count: number; at: number }>; titles: Map<string, AgyTitleEntry> }>();

function agyMetaLoad(root: string): { byId: Map<string, { count: number; at: number }>; titles: Map<string, AgyTitleEntry> } | null {
    const file = path.join(root, 'cache', 'conversation_metadata.json');
    let stamp: string;
    try {
        const st = fs.statSync(file);
        stamp = `${st.mtimeMs}:${st.size}`;
    } catch {
        return null;
    }
    let cached = agyMetaCache.get(file);
    if (!cached || cached.stamp !== stamp) {
        const byId = new Map<string, { count: number; at: number }>();
        const titles = new Map<string, AgyTitleEntry>();
        try {
            const all =
                (
                    JSON.parse(fs.readFileSync(file, 'utf8')) as {
                        conversations?: Record<string, { summary?: { NumSteps?: unknown; UpdatedAt?: unknown; Title?: unknown } }>;
                    }
                ).conversations ?? {};
            for (const [id, c] of Object.entries(all)) {
                const key = id.toLowerCase();
                const atRaw = agyTime(String(c?.summary?.UpdatedAt ?? ''));
                const at = Number.isFinite(atRaw) && atRaw > 0 ? atRaw : 0;
                const title = typeof c?.summary?.Title === 'string' ? c.summary.Title.trim() : '';
                if (title) titles.set(key, { title, at });
                const count = c?.summary?.NumSteps;
                if (typeof count === 'number' && at > 0) byId.set(key, { count, at });
            }
        } catch {
            /* half-written; the index alone */
        }
        cached = { stamp, byId, titles };
        agyMetaCache.set(file, cached);
    }
    return cached;
}

/**
 * What agy's cache/conversation_metadata.json says about a conversation
 * (NumSteps, UpdatedAt). conversation_summaries.db can stay behind for
 * hours while agy keeps working: a 221-step conversation indexed at 102 had
 * its later steps cut as a rewind (Discord: xiangri1124). agyIndexEntry
 * takes whichever of the two changed last, so a real /rewind, which
 * writes the index first, still reads as one.
 */
function agyMetaEntry(root: string, conversation: string): { count: number; at: number } | null {
    return agyMetaLoad(root)?.byId.get(conversation.toLowerCase()) ?? null;
}

const agyDbTitlesCache = new Map<string, { stamp: string; titles: Map<string, AgyTitleEntry> }>();

function agyDbStamp(file: string): string | null {
    try {
        const st = fs.statSync(file);
        let stamp = `${st.mtimeMs}:${st.size}`;
        try {
            const wal = fs.statSync(`${file}-wal`);
            stamp += `|${wal.mtimeMs}:${wal.size}`;
        } catch {
            /* no wal */
        }
        return stamp;
    } catch {
        return null;
    }
}

function agyDbTitleMap(root: string): Map<string, AgyTitleEntry> | null {
    const file = path.join(root, 'conversation_summaries.db');
    const stamp = agyDbStamp(file);
    if (!stamp) return null;
    const cached = agyDbTitlesCache.get(file);
    if (cached && cached.stamp === stamp) return cached.titles;
    const titles = new Map<string, AgyTitleEntry>();
    let db: Database.Database | null = null;
    try {
        db = new Database(file, { readonly: true, fileMustExist: true });
        const rows = db
            .prepare("SELECT conversation_id AS id, title, last_modified_time AS at FROM conversation_summaries WHERE title IS NOT NULL AND title != ''")
            .all() as { id: string; title: string; at: string }[];
        for (const row of rows) {
            if (typeof row.id !== 'string' || !UUID.test(row.id)) continue;
            const title = typeof row.title === 'string' ? row.title.trim() : '';
            if (!title) continue;
            const atRaw = agyTime(String(row.at ?? ''));
            const at = Number.isFinite(atRaw) && atRaw > 0 ? atRaw : 0;
            titles.set(row.id.toLowerCase(), { title, at });
        }
    } catch {
        /* unreadable or schema differs */
    } finally {
        db?.close();
    }
    if (agyDbTitlesCache.size > 64) agyDbTitlesCache.clear();
    agyDbTitlesCache.set(file, { stamp, titles });
    return titles;
}

/**
 * The title Antigravity gave conversation `id` in conversation_summaries.db
 * or cache/conversation_metadata.json (whichever was updated last), or null
 * when untitled or unknown (X: @Orz_C).
 */
export function agySessionTitle(id: string, roots = agyDataDirs()): string | null {
    const trimmed = id.trim();
    if (!UUID.test(trimmed)) return null;
    const key = trimmed.toLowerCase();
    let best: AgyTitleEntry | null = null;
    const consider = (entry: AgyTitleEntry | undefined) => {
        if (!entry || !entry.title) return;
        if (!best || entry.at > best.at) best = entry;
    };
    for (const root of roots) {
        consider(agyDbTitleMap(root)?.get(key));
        consider(agyMetaLoad(root)?.titles.get(key));
    }
    return best ? (best as AgyTitleEntry).title : null;
}

/** A folder as compared: links resolved, no trailing separator, and case folded where the file system usually does. */
function folderKey(p: string): string {
    let r = p;
    try {
        r = fs.realpathSync.native(p);
    } catch {
        /* gone */
    }
    r = path.resolve(r).replace(/[\\/]+$/, '');
    return process.platform === 'win32' || process.platform === 'darwin' ? r.toLowerCase() : r;
}

/** An agy pane no process names: its folder, and since when it has run agy. */
export interface AgyGuessPane {
    id: string;
    cwd: string;
    since: number;
}

/**
 * Each pane's newest conversation in its folder that moved since the pane
 * started running agy and no other pane has. Two such panes in one folder
 * can't be told apart, so neither gets one.
 */
export function guessAgyConversations(panes: AgyGuessPane[], recent: AgyRecent[], claimed: (pane: string) => Set<string>): Map<string, string> {
    const keys = new Map<string, string>();
    const key = (p: string) => {
        let k = keys.get(p);
        if (k === undefined) keys.set(p, (k = folderKey(p)));
        return k;
    };
    const out = new Map<string, string>();
    for (const p of panes) {
        const here = key(p.cwd);
        if (panes.some(o => o !== p && key(o.cwd) === here)) continue;
        const taken = claimed(p.id);
        let best: AgyRecent | null = null;
        for (const r of recent) {
            if (taken.has(r.id) || !(r.at >= p.since - 5_000)) continue;
            if (!r.workspaces.some(w => key(w) === here)) continue;
            if (!best || r.at > best.at) best = r;
        }
        if (best) out.set(p.id, best.id);
    }
    return out;
}

/** An agy pane in the snapshot: its folder, and the session it shows now. */
export interface AgyPane {
    id: string;
    cwd?: string | null;
    session?: string | null;
}

/** A pane's conversation, and whether its own process said so (sure) or it was guessed from its folder. */
export interface AgyFound {
    id: string;
    sure: boolean;
}

/**
 * Keeps the pane → conversation map up to date while agy panes exist,
 * looking every few seconds (a `/new` or a resume moves a pane to another
 * conversation without any snapshot change), and calls `changed` when it
 * moves.
 */
export class AgySessions {
    private map = new Map<string, AgyFound>();
    private running = false;
    private timer: NodeJS.Timeout | null = null;
    private wanted: AgyPane[] = [];
    /** When each pane was first seen running agy. */
    private since = new Map<string, number>();
    /** Conversations previously held by another pane (e.g. a finished child), never guessed onto a folder-mate. */
    private everClaimed = new Map<string, string>();

    constructor(
        private readonly changed: () => void,
        private readonly look: () => Promise<AgyLook> = agyConversations,
        private readonly everyMs = 4_000,
        private readonly recent: () => AgyRecent[] = () => agyRecentConversations(),
        private readonly now: () => number = Date.now
    ) {}

    get(paneId: string): AgyFound | undefined {
        return this.map.get(paneId);
    }

    /** Called with each snapshot's agy panes: looks while there are any, stops when there are none. */
    panes(panes: AgyPane[]): void {
        this.wanted = panes;
        const now = this.now();
        for (const p of panes) if (!this.since.has(p.id)) this.since.set(p.id, now);
        for (const id of this.since.keys()) if (!panes.some(p => p.id === id)) this.since.delete(id);
        if (panes.length === 0) {
            if (this.timer) clearTimeout(this.timer);
            this.timer = null;
            if (this.map.size) {
                this.map = new Map();
                this.changed();
            }
            return;
        }
        if (!this.timer && !this.running) void this.tick();
    }

    /**
     * One look, then the next one timed. Only ever one look in flight and
     * one timer: `changed` redecorates the snapshot, which calls `panes`
     * back at once, and with `running` already cleared there that started a
     * second chain each time a pane moved, until dozens of ps and lsof ran
     * at once and a Mac's load went past 400 (Discord: wf2311).
     */
    private async tick(): Promise<void> {
        if (this.running) return;
        if (this.timer) clearTimeout(this.timer);
        this.timer = null;
        if (this.wanted.length === 0) return;
        this.running = true;
        try {
            let next: Map<string, AgyFound>;
            try {
                next = this.resolve(await this.look());
            } catch {
                next = this.map;
            }
            // The panes went while looking: panes([]) has cleared the map already.
            if (this.wanted.length === 0) return;
            const same = next.size === this.map.size && [...next].every(([k, v]) => this.map.get(k)?.id === v.id && this.map.get(k)?.sure === v.sure);
            this.map = next;
            if (!same) {
                try {
                    this.changed();
                } catch (err) {
                    console.warn(`[herdr] agy sessions: ${err}`);
                }
            }
        } finally {
            this.running = false;
        }
        if (this.wanted.length && !this.timer) {
            this.timer = setTimeout(() => void this.tick(), this.everyMs);
            this.timer.unref?.();
        }
    }

    private resolve(look: AgyLook): Map<string, AgyFound> {
        const next = new Map<string, AgyFound>();
        for (const [pane, id] of look.conversations) {
            next.set(pane, { id, sure: true });
            this.everClaimed.set(id, pane);
        }
        for (const p of this.wanted) {
            if (p.session) this.everClaimed.set(p.session, p.id);
        }
        if (this.everClaimed.size > 500) {
            const drop = this.everClaimed.size - 500;
            let n = 0;
            for (const k of this.everClaimed.keys()) {
                this.everClaimed.delete(k);
                if (++n >= drop) break;
            }
        }
        // A pane no agy process names: its folder's newest conversation, only
        // when no other live agy pane shares the folder.
        const wantedKeys = new Map<string, string>();
        for (const p of this.wanted) if (p.cwd) wantedKeys.set(p.id, folderKey(p.cwd));
        const open = this.wanted.filter(p => {
            if (look.panes.has(p.id) || look.conversations.has(p.id) || !p.cwd) return false;
            const here = wantedKeys.get(p.id);
            return !this.wanted.some(o => o.id !== p.id && wantedKeys.get(o.id) === here);
        });
        if (open.length === 0) return next;
        let recent: AgyRecent[];
        try {
            recent = this.recent();
        } catch {
            recent = [];
        }
        const claimed = (pane: string) =>
            new Set([
                ...[...next].filter(([p]) => p !== pane).map(([, f]) => f.id),
                ...this.wanted.filter(p => p.id !== pane && p.session).map(p => p.session as string),
                ...[...this.everClaimed].filter(([, owner]) => owner !== pane).map(([id]) => id),
            ]);
        const guesses = guessAgyConversations(
            open.map(p => ({ id: p.id, cwd: p.cwd as string, since: this.since.get(p.id) ?? this.now() })),
            recent,
            claimed
        );
        for (const [pane, id] of guesses) next.set(pane, { id, sure: false });
        return next;
    }
}
