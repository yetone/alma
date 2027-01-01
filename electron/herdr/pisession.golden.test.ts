/**
 * The differential golden for G64's Go port of pi-session.ts
 * (server-go/internal/herdrtranscript/pisession.go): every case in
 * testdata/pisession-cases.json is a run of steps (files written, calls,
 * finds), run through the TypeScript, one JSON line each.
 * `HERDR_GOLDEN_UPDATE=1` writes pisession-golden.jsonl; otherwise the output
 * must equal it. The Go test (TestPiSessionGolden) compares its own output to
 * the same file.
 */
import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterAll, describe, expect, it } from 'vitest';
import {
    heldPiSession,
    ompActivatedAt,
    ompActivatedIn,
    ompSessionAsPi,
    ompSessionDirName,
    ompTitle,
    parseLsofFiles,
    piArgvSession,
    piReportSeq,
    piResumes,
    piScreenShowsNewSession,
    piSessionBeganAt,
    piSessionDirName,
    piSessionFileName,
    PiSessionFinder,
    piSessionIn,
    piSessionReport,
    piSessionsIn,
    piSessionTouchedSince,
    piSessionWrittenAt,
} from './pi-session';

const TESTDATA = path.join(__dirname, '..', '..', 'server-go', 'internal', 'herdrtranscript', 'testdata');
const GOLDEN = path.join(TESTDATA, 'pisession-golden.jsonl');

const tmpEnv = process.platform === 'win32' ? 'TEMP' : 'TMPDIR';
// Unlike pi, omp resolves /work/app before encoding it, including the drive on Windows.
const ompApp = piSessionDirName(path.resolve('/work/app'));

type Case = { name: string; steps: Record<string, any>[] };

/** Every "@DIR@" in a case's strings as the case's folder. */
function fill(v: any, dir: string): any {
    if (typeof v === 'string') return v.replaceAll('@OMP_APP@', ompApp).split('@DIR@').join(dir);
    if (Array.isArray(v)) return v.map(x => fill(x, dir));
    if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, fill(x, dir)]));
    return v;
}

/** A number as JSON has it: NaN and the infinities as their names. */
const num = (n: number | null) => (n === null ? null : Number.isFinite(n) ? n : String(n));

function run(c: Case, dir: string): unknown[] {
    let finder: PiSessionFinder | null = null;
    const out: unknown[] = [];
    const claimed = (v: string[] | undefined) => new Set<string | undefined>(v ?? []);
    for (const step of c.steps) {
        const [kind, v] = Object.entries(step)[0];
        switch (kind) {
            case 'write':
            case 'append': {
                const p = path.join(dir, v.path);
                fs.mkdirSync(path.dirname(p), { recursive: true });
                const text = (v.head ?? '').repeat(v.times ?? 0) + (v.text ?? '');
                if (kind === 'write') fs.writeFileSync(p, text);
                else fs.appendFileSync(p, text);
                fs.utimesSync(p, new Date(v.mtime), new Date(v.mtime));
                break;
            }
            case 'touch':
                fs.utimesSync(path.join(dir, v.path), new Date(v.mtime), new Date(v.mtime));
                break;
            case 'rm':
                fs.rmSync(path.join(dir, v), { recursive: true, force: true });
                break;
            case 'tmpdir':
                process.env[tmpEnv] = v;
                break;
            case 'title':
                out.push(ompTitle(v.title, v.cwd, v.win ? path.win32 : path.posix));
                break;
            case 'ompDir':
                out.push(ompSessionDirName(v.cwd, v.home, v.tmp, v.win ? path.win32 : path.posix));
                break;
            case 'piDir':
                out.push(piSessionDirName(v));
                break;
            case 'fileName': {
                const f = piSessionFileName(v);
                out.push(f && { ...f, at: num(f.at) });
                break;
            }
            case 'asPi':
                out.push(ompSessionAsPi(v));
                break;
            case 'sessionsIn':
                out.push(
                    piSessionsIn(v.home, v.cwd, v.agent)
                        .map(f => ({ ...f, at: num(f.at) }))
                        .sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0))
                );
                break;
            case 'sessionIn':
                out.push(piSessionIn(v.home, v.cwd, v.since, claimed(v.claimed), !!v.alone, v.writtenSince ?? -Infinity, v.agent));
                break;
            case 'touchedSince':
                out.push(piSessionTouchedSince(v.home, v.cwd, v.id, v.since, v.agent));
                break;
            case 'beganAt':
                out.push(num(piSessionBeganAt(v.home, v.cwd, v.id, v.agent)));
                break;
            case 'writtenAt':
                out.push(num(piSessionWrittenAt(v.home, v.cwd, v.id, v.agent)));
                break;
            case 'activatedAt':
                out.push(ompActivatedAt(path.join(dir, v)));
                break;
            case 'activatedIn':
                out.push(ompActivatedIn(v.home, v.cwd, v.since, claimed(v.claimed)));
                break;
            case 'resumes':
                out.push(piResumes(v));
                break;
            case 'argvSession': {
                const f = piArgvSession(v);
                out.push(f && { ...f, at: num(f.at) });
                break;
            }
            case 'report':
                out.push(piSessionReport(v.pane, v.session, v.seq, v.agent));
                break;
            case 'seq':
                out.push(piReportSeq(v.seenAt, v.last));
                break;
            case 'screen':
                out.push(piScreenShowsNewSession(v));
                break;
            case 'held':
                out.push(heldPiSession(v.files, v.home));
                break;
            case 'lsof':
                out.push([...parseLsofFiles(v)].map(([pid, files]) => [num(pid), files]));
                break;
            case 'new':
                finder = new PiSessionFinder(v.home);
                break;
            case 'find': {
                const found = finder!.find(v.panes, v.now);
                const seen = Object.fromEntries(v.panes.map((p: { pane_id: string }) => [p.pane_id, finder!.seenAt(p.pane_id) ?? null]));
                out.push({ found, seen });
                break;
            }
            default:
                throw new Error('unknown step ' + kind);
        }
    }
    return out;
}

describe('pi-session golden', () => {
    const cases = (JSON.parse(fs.readFileSync(path.join(TESTDATA, 'pisession-cases.json'), 'utf8')) as { cases: Case[] }).cases;
    const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'pisession-')));
    const lines: string[] = [];
    cases.forEach((c, i) => {
        it(c.name, () => {
            const dir = path.join(root, 'c' + i);
            fs.mkdirSync(dir);
            const was = process.env[tmpEnv];
            try {
                const out = run(fill(c, dir), dir);
                const esc = (s: string) => JSON.stringify(s).slice(1, -1);
                lines[i] = JSON.stringify({ name: c.name, out })
                    .split(esc(dir))
                    .join('@DIR@')
                    .split(esc(os.homedir()))
                    .join('@HOME@');
            } finally {
                if (was === undefined) delete process.env[tmpEnv];
                else process.env[tmpEnv] = was;
            }
        });
    });
    afterAll(() => {
        fs.rmSync(root, { recursive: true, force: true });
        const text = lines.join('\n') + '\n';
        if (process.env.HERDR_GOLDEN_UPDATE === '1') fs.writeFileSync(GOLDEN, text);
        else expect(text).toBe(fs.readFileSync(GOLDEN, 'utf8'));
    });
});
