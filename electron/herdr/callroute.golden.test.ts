/**
 * The differential golden for HerdrService's call routing (index.ts
 * callDirect, toBackend, promptWent, withWorktree, workspaceFolder,
 * workspaceOfPane and the workspace extras; server-go/internal/herdr/
 * callroute.go): every case in testdata/callroute-cases.json run step by
 * step against a service whose old herdr and Herdr Core are fakes that
 * answer as the case says, in a sandbox HOME, with a real git repository
 * for the worktrees made on this computer. `HERDR_GOLDEN_UPDATE=1` writes
 * callroute-golden.jsonl; otherwise the output must equal it. The Go test
 * (TestCallRouteGolden) compares its own output to the same file, byte for
 * byte.
 */
import { execFileSync } from 'child_process';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { HerdrRpcError } from './client';
import { HerdrService } from './index';

const TESTDATA = path.join(__dirname, '..', '..', 'server-go', 'internal', 'herdr', 'testdata');
const GOLDEN = path.join(TESTDATA, 'callroute-golden.jsonl');

type Json = any;

const ENV_KEYS = ['HOME', 'SHELL', 'ALMA_HERDR_SESSION', 'ALMA_HERDR_AUTOSTART', 'ALMA_WORKTREES_DIR', 'XDG_CONFIG_HOME', 'XDG_STATE_HOME', 'XDG_RUNTIME_DIR', 'HERDR_SESSION', 'HERDR_SOCKET_PATH', 'HC_SOCKET', 'HC_SESSION', 'GIT_CONFIG_NOSYSTEM'];
const saved: Record<string, string | undefined> = {};

beforeAll(() => {
    for (const k of ENV_KEYS) saved[k] = process.env[k];
    for (const k of ENV_KEYS) delete process.env[k];
    process.env.SHELL = '/usr/bin/false'; // no login shell's variables
    process.env.ALMA_HERDR_AUTOSTART = '0';
    process.env.GIT_CONFIG_NOSYSTEM = '1';
});

afterAll(() => {
    for (const k of ENV_KEYS) {
        if (saved[k] === undefined) delete process.env[k];
        else process.env[k] = saved[k];
    }
});

const failure = (e: unknown) => ({ error: e instanceof HerdrRpcError ? { code: e.code, message: e.message } : { message: (e as Error).message } });

/** A fake's answer: {$throw: {code?, message}} throws, {$seq: [...]} answers in turn (the last again), else the value. */
function answerer(table: Record<string, Json> | undefined) {
    const turns: Record<string, number> = {};
    return (method: string): unknown => {
        let a = table?.[method];
        if (a === undefined) return { ok: true };
        if (a && typeof a === 'object' && Array.isArray(a.$seq)) {
            const n = turns[method] ?? 0;
            turns[method] = n + 1;
            a = a.$seq[Math.min(n, a.$seq.length - 1)];
        }
        if (a && typeof a === 'object' && a.$throw) throw a.$throw.code ? new HerdrRpcError(a.$throw.code, a.$throw.message) : new Error(a.$throw.message);
        return a;
    };
}

function makeRepo(repo: string): void {
    fs.mkdirSync(path.join(repo, 'web'), { recursive: true });
    const env = { ...process.env, GIT_AUTHOR_NAME: 't', GIT_AUTHOR_EMAIL: 't@t', GIT_COMMITTER_NAME: 't', GIT_COMMITTER_EMAIL: 't@t' };
    const git = (...a: string[]) => execFileSync('git', a, { cwd: repo, env, stdio: 'pipe' });
    git('init', '-q', '-b', 'main');
    fs.writeFileSync(path.join(repo, 'web', 'x'), 'x');
    git('add', '.');
    git('commit', '-qm', 'x');
}

async function settle(): Promise<void> {
    for (let i = 0; i < 8; i++) await new Promise(r => setImmediate(r));
}

async function runCase(raw: Json, dir: string): Promise<{ out: unknown; names: string[] }> {
    const c = JSON.parse(JSON.stringify(raw).split('@DIR@').join(dir));
    const now = vi.spyOn(Date, 'now').mockImplementation(() => 1_000_000_000_000);
    const logs: string[] = [];
    const log = vi.spyOn(console, 'log').mockImplementation((...a: unknown[]) => void logs.push(a.map(String).join(' ')));
    process.env.HOME = path.join(dir, 'home');
    process.env.ALMA_WORKTREES_DIR = path.join(dir, 'worktrees');
    fs.mkdirSync(process.env.HOME, { recursive: true });
    if (c.repo) makeRepo(path.join(dir, 'app'));
    const dataDir = path.join(dir, 'data');
    fs.mkdirSync(dataDir, { recursive: true });
    for (const [name, body] of Object.entries((c.files ?? {}) as Record<string, string>)) fs.writeFileSync(path.join(dataDir, name), body);
    const svc = new HerdrService({ dataDir });
    const s = svc as unknown as Record<string, any>;
    s.hub.stop();
    logs.length = 0;
    let calls: unknown[] = [];
    let sleeps: number[] = [];
    let redecorated = 0;
    const old = answerer(c.old);
    s.client = {
        call: async (m: string, p: unknown, ms: number) => {
            calls.push(['old', m, p, ms]);
            return old(m);
        },
    };
    if (c.core) {
        const core = answerer(c.core.answers);
        s.core = {
            call: async (m: string, p: unknown, ms: number) => {
                calls.push(['core', m, p, ms]);
                return core(m);
            },
            hasAgent: (name: string) => (c.core.agents ?? []).includes(name),
            machineExec: async (machine: string, line: string, timeoutS: number) => {
                const repoAsk = line.startsWith('git -C ');
                calls.push(['exec', repoAsk ? 'repo' : 'worktree', machine, timeoutS]);
                const a = repoAsk ? c.core.repo?.[machine] : c.core.worktree;
                if (a === undefined || a === 'throw') throw new Error('unreachable');
                return { code: a.code ?? 0, stdout: Buffer.from(a.stdout) };
            },
        };
    } else s.core = null;
    const backends = c.backends ?? { herdr: true, core: false };
    s.hub.backends = () => backends;
    s.hub.snapshot = c.snapshot === undefined ? { workspaces: [], panes: c.panes ?? [] } : c.snapshot;
    s.hub.redecorate = () => void redecorated++;
    const names: string[] = [];
    const out: unknown[] = [];
    try {
        for (const st of c.steps) {
            calls = [];
            sleeps = [];
            let step: Record<string, unknown>;
            if (st.call) {
                const timer = c.fastSleep
                    ? vi.spyOn(globalThis, 'setTimeout').mockImplementation(((fn: () => void, ms: number) => {
                          sleeps.push(ms);
                          setImmediate(fn);
                          return 0;
                      }) as never)
                    : null;
                try {
                    const r = await s.callDirect(st.call[0], st.call[1], ...(st.call[2] === undefined ? [] : [st.call[2]]));
                    const wt = r && typeof r === 'object' ? (r as { worktree?: { path?: unknown; branch?: unknown } }).worktree : undefined;
                    if (wt && typeof wt.branch === 'string' && typeof wt.path === 'string') names.push(wt.branch, path.basename(wt.path));
                    step = { r: r === undefined ? null : r };
                } catch (e) {
                    step = failure(e);
                } finally {
                    timer?.mockRestore();
                }
                if (c.fastSleep) step.sleeps = sleeps;
            } else if (st.extras) {
                const panes = st.extras[1] ?? (s.hub.snapshot as { panes: unknown[] }).panes;
                step = { extras: s.hub.workspaceExtras(st.extras[0], panes) ?? null };
                await settle();
            } else throw new Error('unknown step');
            step.calls = calls;
            step.redecorated = redecorated;
            step.dirs = svc.workspaceDirs.all();
            out.push(step);
        }
        const file = (n: string) => (fs.existsSync(path.join(dataDir, n)) ? fs.readFileSync(path.join(dataDir, n), 'utf8') : null);
        const kept = Object.fromEntries(((c.kept ?? []) as string[]).map(id => [id, svc.worktrees.get(id) ?? null]));
        return { out: { steps: out, kept, logs, dirsFile: file('workspace-dirs.json'), settingsFile: file('worktree-settings.json') }, names };
    } finally {
        log.mockRestore();
        now.mockRestore();
    }
}

it('skips the Codex update menu on start without overriding explicit settings or prompt text', async () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'codex-start-'));
    const off = ['-c', 'check_for_update_on_startup=false'];
    const effort = ['-c', 'model_reasoning_effort=high', 'resume', 's1'];
    const explicit = ['--config=check_for_update_on_startup=true'];
    const prompt = ['--', ...explicit];
    const steps = [[], effort, off, explicit, prompt].map(args => ({ call: ['agent.start', { pane_id: 'hc:t1', kind: 'codex', args }] }));
    try {
        const { out } = await runCase({ core: {}, steps }, dir);
        expect((out as Json).steps.map((step: Json) => step.calls[0][2].args)).toEqual([off, [...off, ...effort], off, explicit, [...off, ...prompt]]);
    } finally {
        fs.rmSync(dir, { recursive: true, force: true });
    }
});

describe.skipIf(process.platform === 'win32')('HerdrService call routing golden', () => {
    const cases = (JSON.parse(fs.readFileSync(path.join(TESTDATA, 'callroute-cases.json'), 'utf8')) as { cases: Json[] }).cases;
    const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'callroute-golden-')));
    const lines: string[] = [];
    cases.forEach((c, i) => {
        it(c.name, async () => {
            const dir = path.join(root, 'c' + i);
            fs.mkdirSync(dir);
            const { out, names } = await runCase(c, dir);
            const esc = JSON.stringify(dir).slice(1, -1);
            let line = JSON.stringify({ name: c.name, out }).split(esc).join('@DIR@');
            // A worktree has a name picked at random (its folder's and its branch's).
            const picked = new Set([...line.matchAll(/\/worktrees\/app\/([a-z0-9]+(?:-[a-z0-9]+)+)/g)].map(m => m[1]));
            for (const n of [...names, ...picked]) line = line.split(n).join('@BRANCH@');
            lines[i] = line;
        });
    });
    afterAll(() => {
        fs.rmSync(root, { recursive: true, force: true });
        const text = lines.join('\n') + '\n';
        if (process.env.HERDR_GOLDEN_UPDATE === '1') fs.writeFileSync(GOLDEN, text);
        else expect(text).toBe(fs.readFileSync(GOLDEN, 'utf8'));
    });
});
