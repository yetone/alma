/**
 * The differential golden for the reading and typing half of
 * HerdrCoreSource's call() (server-go/internal/herdr/corecall2.go):
 * pane.read, pane.send_keys, pane.send_text, pane.process_info, agent.start
 * and agent.prompt, every case in testdata/corecall2-cases.json run step
 * by step against a fake hc whose screens and terminals change as the case
 * says, on a clock that the waits move. `HERDR_GOLDEN_UPDATE=1` writes
 * corecall2-golden.jsonl; otherwise the output must equal it. The Go test
 * (TestCoreCall2Golden) compares its own output to the same file, byte for
 * byte.
 */
import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterAll, describe, expect, it, vi } from 'vitest';
import { HerdrRpcError } from './client';
import { HerdrCoreSource, isCoreCall } from './core-source';

const TESTDATA = path.join(__dirname, '..', '..', 'server-go', 'internal', 'herdr', 'testdata');
const GOLDEN = path.join(TESTDATA, 'corecall2-golden.jsonl');

type Json = any;

interface Step {
    call: [string, Record<string, unknown>];
    now?: number;
    /** Each terminal's screens from here on: each read takes the next, the last stays. */
    screens?: Record<string, string[]>;
    /** A terminal changed on the nth terminal.get of the step. */
    after?: Record<string, { gets: number; set: Json }>;
    /** What typing into a terminal changes. */
    onType?: Record<string, { screens?: string[]; set?: Json }>;
    observe?: Record<string, { data: string; cols: number; rows: number }>;
    ansi?: Record<string, { text?: string; complete?: boolean }>;
    send?: Json;
    sendError?: [string, string];
    readFail?: string[];
    asked?: string[];
}

interface Case {
    name: string;
    windows?: boolean;
    features?: string[];
    terminals: Json[];
    screens?: Record<string, string[]>;
    processes?: [number, number, number, string, string[]?][];
    ttyForeground?: Record<string, { program?: string; shell?: boolean; known?: boolean }>;
    folders?: string[];
    steps: Step[];
}

const clone = <T>(v: T): T => (v === undefined ? v : JSON.parse(JSON.stringify(v)));

async function settle(): Promise<void> {
    for (let i = 0; i < 8; i++) await new Promise(r => setImmediate(r));
}

async function run(c: Case, home: string): Promise<unknown> {
    let step: Step = c.steps[0];
    let clock = 1_000_000_000_000;
    const st = {
        terminals: clone(c.terminals) as Json[],
        screens: clone(c.screens ?? {}) as Record<string, string[]>,
        gets: {} as Record<string, number>,
    };
    let calls: unknown[] = [];
    let labels: unknown[] = [];
    const fail = (e: [string, string]) => Promise.reject(new HerdrRpcError(e[0], e[1]));
    const find = (address: string) => st.terminals.find(x => x.address === address);
    const client = {
        call: (method: string, p: Json, ms: number) => {
            switch (method) {
                case 'hello':
                    calls.push(['hello', ms]);
                    return Promise.resolve({ features: c.features ?? ['ansi'] });
                case 'terminal.get': {
                    calls.push(['get', ms, p.terminal]);
                    const t = find(p.terminal);
                    if (!t) return fail(['not_found', `no terminal ${p.terminal}`]);
                    st.gets[p.terminal] = (st.gets[p.terminal] ?? 0) + 1;
                    const a = step.after?.[p.terminal];
                    if (a && st.gets[p.terminal] === a.gets) Object.assign(t, clone(a.set));
                    return Promise.resolve(clone(t));
                }
                case 'terminal.read': {
                    calls.push(['read', ms, p.terminal, p.lines, p.format ?? null]);
                    if (!find(p.terminal)) return fail(['not_found', `no terminal ${p.terminal}`]);
                    if (step.readFail?.includes(p.terminal)) return Promise.reject(new Error('read failed'));
                    if (p.format === 'ansi') return Promise.resolve(clone(step.ansi?.[p.terminal] ?? { text: '' }));
                    const q = st.screens[p.terminal] ?? [];
                    const text = q.length > 1 ? q.shift() : q[0];
                    return Promise.resolve(text === undefined ? {} : { text });
                }
                case 'terminal.keys':
                    calls.push(['keys', ms, p.terminal, p.keys]);
                    return find(p.terminal) ? Promise.resolve({ ok: true }) : fail(['not_found', `no terminal ${p.terminal}`]);
                case 'terminal.send':
                    calls.push(['send', ms, p.terminal, p.text, ...(p.force === true ? ['force'] : [])]);
                    // hc types to a blocked program when forced.
                    if (step.sendError && !(p.force === true && step.sendError[0] === 'blocked')) return fail(step.sendError);
                    return Promise.resolve(clone(step.send ?? null));
                case 'terminal.label':
                    labels.push(['label', ms, p.terminal, p.labels]);
                    return Promise.resolve({});
            }
            calls.push(['unexpected', method]);
            return Promise.reject(new Error('unexpected ' + method));
        },
        observe: (terminal: string, history = 0, ms = 3_000) => {
            calls.push(['observe', terminal, history, ms]);
            const o = step.observe?.[terminal];
            return o ? Promise.resolve(clone(o)) : Promise.reject(new Error('no attach'));
        },
        type: (terminal: string, data: string, size: { cols: number; rows: number }, ms = 5_000) => {
            calls.push(['type', terminal, data, size.cols, size.rows, ms]);
            const t = find(terminal);
            if (!t) return Promise.reject(new HerdrRpcError('not_found', `no terminal ${terminal}`));
            const e = step.onType?.[terminal];
            if (e?.screens) st.screens[terminal] = clone(e.screens);
            if (e?.set) Object.assign(t, clone(e.set));
            return Promise.resolve();
        },
    };
    const now = vi.spyOn(Date, 'now').mockImplementation(() => clock);
    // sleep(): the clock moves on, at once.
    const timer = vi.spyOn(globalThis, 'setTimeout').mockImplementation(((fn: () => void, ms?: number) => {
        clock += ms ?? 0;
        void Promise.resolve().then(fn);
        return 0;
    }) as never);
    const procs = new Map(
        (c.processes ?? []).map(([pid, ppid, start, command, argv]) => [pid, { ppid, start, command, ...(argv ? { argv } : {}) }] as const)
    );
    const folders = new Set(c.folders ?? []);
    const ttyFg = c.ttyForeground ?? {};
    const src = new HerdrCoreSource(client as never, {
        home,
        appSocket: path.join(home, 'app', 'herdr-app.sock'),
        claudeConfigDirs: () => [],
        processes: () => Promise.resolve(procs),
        platform: c.windows ? 'win32' : 'linux',
        codex: { find: () => [] } as never,
        machineExec: async () => ({ code: 1, stdout: Buffer.from('') }),
        mirrorDir: path.join(home, 'mirror'),
        ttyForeground: pid => {
            const hit = ttyFg[String(pid)];
            return hit ? { program: hit.program ?? '', shell: !!hit.shell, known: !!hit.known } : { program: '', shell: false, known: false };
        },
        folderExists: folder => folders.has(folder),
    });
    (src as any).appRunning = async () => false;
    const out: unknown[] = [];
    try {
        for (const raw of c.steps) {
            step = raw;
            if (step.now !== undefined) clock = step.now;
            for (const [k, v] of Object.entries(step.screens ?? {})) st.screens[k] = clone(v);
            for (const a of step.asked ?? []) (src as any).screenAskedAt.set(a, 1);
            st.gets = {};
            calls = [];
            labels = [];
            const from = clock;
            let r: unknown;
            try {
                r = await src.call(step.call[0], clone(step.call[1]), 7_000);
            } catch (e) {
                r = { error: e instanceof HerdrRpcError ? { code: e.code, message: e.message } : { message: (e as Error).message } };
            }
            const took = clock - from;
            await settle();
            const p = step.call[1];
            out.push({
                r: r ?? null,
                calls: [...calls],
                labels: labels.map(x => JSON.stringify(x)).sort(),
                took,
                core: isCoreCall(p, n => src.hasAgent(n)),
                terminals: st.terminals.map(t => [t.address, t.foreground?.name ?? null]),
            });
        }
    } finally {
        timer.mockRestore();
        now.mockRestore();
    }
    return out;
}

describe('core-source call golden: reading and typing', () => {
    const cases = (JSON.parse(fs.readFileSync(path.join(TESTDATA, 'corecall2-cases.json'), 'utf8')) as { cases: Case[] }).cases;
    const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'corecall2-')));
    const lines: string[] = [];
    cases.forEach((c, i) => {
        it(c.name, async () => {
            vi.stubEnv('CLAUDE_CONFIG_DIR', '');
            vi.stubEnv('CODEX_HOME', '');
            try {
                const dir = path.join(root, 'c' + i);
                fs.mkdirSync(dir);
                const out = await run(c, dir);
                const esc = JSON.stringify(dir).slice(1, -1);
                lines[i] = JSON.stringify({ name: c.name, out }).split(esc).join('@DIR@');
            } finally {
                vi.unstubAllEnvs();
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
