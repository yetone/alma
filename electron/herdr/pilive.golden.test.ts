/**
 * The differential golden for G65's Go port of pi-live.ts
 * (server-go/internal/herdrtranscript/pilive.go): every case in
 * testdata/pilive-cases.json is a run of steps (files written, calls,
 * follows), run through the TypeScript, one JSON line each.
 * `HERDR_GOLDEN_UPDATE=1` writes pilive-golden.jsonl; otherwise the output
 * must equal it. The Go test (TestPiLiveGolden) compares its own output to
 * the same file.
 */
import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterAll, describe, expect, it } from 'vitest';
import {
    PI_EXT_LABEL_PREFIX,
    PI_LIVE_EXTENSION,
    PI_LIVE_EXTENSION_NAME,
    PI_LIVE_MARKER,
    PiLiveFollow,
    parsePiPidSession,
    piExtLabel,
    piExtPidOf,
    piExtensionsDir,
    piLiveDir,
    piLiveMtime,
    piLiveStamp,
    piSessionIdOf,
    piSessionsDir,
    pruneDeadPiSessions,
    readPiLive,
    readPiPidSession,
    syncPiLiveExtension,
} from './pi-live';

const TESTDATA = path.join(__dirname, '..', '..', 'server-go', 'internal', 'herdrtranscript', 'testdata');
const GOLDEN = path.join(TESTDATA, 'pilive-golden.jsonl');

type Case = { name: string; steps: Record<string, any>[] };

/** Every "@DIR@" in a case's strings as the case's folder. */
function fill(v: any, dir: string): any {
    if (typeof v === 'string') return v.split('@DIR@').join(dir);
    if (Array.isArray(v)) return v.map(x => fill(x, dir));
    if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, fill(x, dir)]));
    return v;
}

/** A file's text: `parts` is [text, times] pairs, else `text`. */
function textOf(v: { text?: string; parts?: [string, number][] }): string {
    return v.parts ? v.parts.map(([s, n]) => s.repeat(n)).join('') : (v.text ?? '');
}

/** Every file and folder under dir, sorted, folders with a trailing slash. */
function list(dir: string): string[] {
    const out: string[] = [];
    const walk = (d: string, rel: string) => {
        let names: string[];
        try {
            names = fs.readdirSync(d);
        } catch {
            return;
        }
        for (const n of names.sort()) {
            const p = path.join(d, n);
            if (fs.lstatSync(p).isDirectory()) {
                out.push(rel + n + '/');
                walk(p, rel + n + '/');
            } else out.push(rel + n);
        }
    };
    walk(dir, '');
    return out;
}

// Only the returned file paths use portable separators. Keep extension source and messages verbatim.
const portable = (s: string | null) => s?.split(path.sep).join('/') ?? null;

function run(c: Case, dir: string): unknown[] {
    let follow: PiLiveFollow | null = null;
    const out: unknown[] = [];
    for (const step of c.steps) {
        const [kind, v] = Object.entries(step)[0];
        switch (kind) {
            case 'write': {
                const p = path.join(dir, v.path);
                fs.mkdirSync(path.dirname(p), { recursive: true });
                fs.writeFileSync(p, textOf(v));
                if (v.mtime !== undefined) fs.utimesSync(p, v.mtime / 1000, v.mtime / 1000);
                break;
            }
            case 'mkdir':
                fs.mkdirSync(path.join(dir, v), { recursive: true });
                break;
            case 'rm':
                fs.rmSync(path.join(dir, v), { recursive: true, force: true });
                break;
            case 'consts':
                out.push({ name: PI_LIVE_EXTENSION_NAME, marker: PI_LIVE_MARKER, prefix: PI_EXT_LABEL_PREFIX, ext: PI_LIVE_EXTENSION });
                break;
            case 'dirs':
                out.push([portable(piLiveDir(v)), portable(piSessionsDir(v))]);
                break;
            case 'label':
                out.push(piExtLabel(v));
                break;
            case 'pidOf':
                out.push(piExtPidOf(v));
                break;
            case 'parse':
                out.push(parsePiPidSession(v.raw, v.pid, v.fallbackAt));
                break;
            case 'read':
                out.push(readPiPidSession(v.pid, { home: v.home, terminalId: v.terminalId, startedAt: v.startedAt }));
                break;
            case 'prune':
                pruneDeadPiSessions(v.home, v.now, pid => (v.alive as number[]).includes(pid));
                out.push(list(piSessionsDir(v.home)));
                break;
            case 'extDir':
                out.push(portable(piExtensionsDir(v)));
                break;
            case 'sync':
                out.push(portable(syncPiLiveExtension(v.on, v.home)));
                break;
            case 'cat': {
                const p = path.join(dir, v);
                let text: string | null = null;
                try {
                    text = fs.readFileSync(p, 'utf8');
                } catch {
                    /* none */
                }
                out.push(text === PI_LIVE_EXTENSION ? 'EXT' : text);
                break;
            }
            case 'ls':
                out.push(list(path.join(dir, v)));
                break;
            case 'idOf':
                out.push(piSessionIdOf(v));
                break;
            case 'live':
                out.push(readPiLive(v.id, v.home));
                break;
            case 'stamp':
                out.push([piLiveStamp(v.id, v.home), piLiveMtime(v.id, v.home)]);
                break;
            case 'follow':
                follow = new PiLiveFollow(v.file, v.id, v.home);
                break;
            case 'finished':
                follow!.finished((v as string[]).map(id => ({ id })));
                break;
            case 'next':
                out.push(follow!.next(m => [JSON.stringify(m.content)]));
                break;
            default:
                throw new Error('unknown step ' + kind);
        }
    }
    return out;
}

describe('pi-live golden', () => {
    const cases = (JSON.parse(fs.readFileSync(path.join(TESTDATA, 'pilive-cases.json'), 'utf8')) as { cases: Case[] }).cases;
    const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'pilive-')));
    const lines: string[] = [];
    cases.forEach((c, i) => {
        it(c.name, () => {
            const dir = path.join(root, 'c' + i);
            fs.mkdirSync(dir);
            const out = run(fill(c, dir), dir);
            const escapedDir = JSON.stringify(portable(dir)).slice(1, -1);
            lines[i] = JSON.stringify({ name: c.name, out }).split(escapedDir).join('@DIR@');
        });
    });
    afterAll(() => {
        fs.rmSync(root, { recursive: true, force: true });
        const text = lines.join('\n') + '\n';
        if (process.env.HERDR_GOLDEN_UPDATE === '1') fs.writeFileSync(GOLDEN, text);
        else expect(text).toBe(fs.readFileSync(GOLDEN, 'utf8'));
    });
});
