import { execFile } from 'child_process';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { CodexSessionFinder, codexProcessesAsync, type CodexProcess } from './codex-session';

vi.mock('child_process', async importOriginal => ({ ...(await importOriginal<typeof import('child_process')>()), execFile: vi.fn() }));

const NOW = Date.parse('2026-12-25T12:00:00Z');
const MIN = 60_000;
const STARTED = NOW - 20 * MIN;
const OWN = '01a18dc8-bc13-7761-8ba1-d864c3c68b4c';
const OTHER = '01a18dc8-bc13-7761-8ba1-d864c3c68b4d';
const TUI = `/opt/homebrew/bin/codex resume ${OWN}`;
const DAEMON = '/u/.codex/bin/codex app-server --listen unix:// --managed-daemon';
const DESKTOP = '/Applications/Codex.app/Contents/Resources/codex app-server';
const PANE = 'HERDR_PANE_ID=w1:a';

/** A Codex process the scan sees. */
interface OpenCodex {
    argv: string;
    env: string;
    open: string[];
    started?: number;
}

const dirs: string[] = [];

function tmp(): string {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-codex-external-'));
    dirs.push(dir);
    return dir;
}

afterEach(() => {
    vi.restoreAllMocks();
    for (const d of dirs.splice(0)) fs.rmSync(d, { recursive: true, force: true });
});

function rollout(dir: string, id: string, cwd: string, began: number, written: number): string {
    const d = new Date(began);
    const two = (n: number) => String(n).padStart(2, '0');
    const day = path.join(dir, '.codex', 'sessions', String(d.getFullYear()), two(d.getMonth() + 1), two(d.getDate()));
    fs.mkdirSync(day, { recursive: true });
    const timestamp = d.toISOString();
    const file = path.join(day, `rollout-${timestamp.slice(0, 19).replace(/:/g, '-')}-${id}.jsonl`);
    fs.writeFileSync(file, JSON.stringify({ type: 'session_meta', payload: { id, cwd, timestamp, originator: 'codex-tui', source: 'vscode' } }) + '\n');
    fs.utimesSync(file, new Date(written), new Date(written));
    return file;
}

/** codexProcessesAsync over these processes, started at STARTED unless they name their own. */
async function scan(platform: 'darwin' | 'linux', procs: OpenCodex[], base = STARTED): Promise<CodexProcess[]> {
    const pid = (i: number) => String(100 + i);
    const at = (p: OpenCodex) => p.started ?? base;
    // ps's lstart, local: "Fri Dec 25 12:00:00 2026".
    const lstart = (ms: number) => new Date(ms).toString().replace(/^(\w+ \w+ \d+) (\d+) (\S+) .*$/, '$1 $3 $2');
    const printed: Record<string, string> = {
        pgrep: procs.map((_, i) => `${pid(i)}\n`).join(''),
        lsof: procs.map((p, i) => [`p${pid(i)}`, ...p.open.map(f => `n${f}`), ''].join('\n')).join(''),
        ps: procs.map((p, i) => `  ${pid(i)} ${lstart(at(p))}     ${p.argv} ${p.env}\n`).join(''),
    };
    vi.mocked(execFile).mockImplementation(((cmd: string, _args: string[], _opts: unknown, done: (err: null, out: string) => void) =>
        done(null, printed[cmd] ?? '')) as unknown as typeof execFile);
    // The scan's /proc, in a folder of the test's own.
    const proc = tmp();
    fs.writeFileSync(path.join(proc, 'stat'), `btime ${base / 1000}\n`);
    procs.forEach((p, i) => {
        const dir = path.join(proc, pid(i));
        fs.mkdirSync(path.join(dir, 'fd'), { recursive: true });
        p.open.forEach((f, n) => fs.symlinkSync(f, path.join(dir, 'fd', String(n))));
        fs.writeFileSync(path.join(dir, 'cmdline'), p.argv.split(' ').join('\0') + '\0');
        fs.writeFileSync(path.join(dir, 'environ'), p.env + '\0');
        fs.writeFileSync(path.join(dir, 'stat'), `${pid(i)} (codex) S${' 1'.repeat(18)} ${Math.round((at(p) - base) / 10)} 1000\n`);
    });
    const fsp = fs.promises;
    for (const name of ['readFile', 'readdir', 'readlink'] as const) {
        const real = fsp[name] as (file: string, ...rest: unknown[]) => Promise<unknown>;
        vi.spyOn(fsp, name).mockImplementation(((file: string, ...rest: unknown[]) => real.call(fsp, file.replace(/^\/proc(?=\/)/, proc), ...rest)) as never);
    }
    vi.spyOn(process, 'platform', 'get').mockReturnValue(platform);
    return codexProcessesAsync();
}

describe.each(['darwin', 'linux'] as const)('a Codex pane beside an external Codex in its folder, on %s (issue #170)', platform => {
    /** What a look names the pane, just sent a message its own rollout does not have yet. */
    async function look(otherBegan: number, procs: (own: string, other: string, elsewhere: string) => OpenCodex[]) {
        const dir = tmp();
        const own = rollout(dir, OWN, '/w', NOW - 120 * MIN, NOW - 10 * MIN);
        const other = rollout(dir, OTHER, '/w', otherBegan, NOW - 1_000);
        const elsewhere = rollout(dir, 'elsewhere', '/else', NOW - MIN, NOW - MIN);
        const list = await scan(platform, procs(own, other, elsewhere));
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => list,
            () => null
        );
        return finder.find([{ pane_id: 'w1:a', cwd: '/w', agent: 'codex', agent_status: 'working', agent_session: { agent: 'codex', value: OWN } }]);
    }
    const moved = [{ paneId: 'w1:a', sessionId: OTHER }];

    it.each([
        ['an older thread', NOW - 60 * MIN],
        ['a thread begun since', NOW - 5 * MIN],
    ])('stays on its own thread while Codex Desktop writes %s', async (_name, began) => {
        // Desktop's newest open rollout is another folder's.
        const got = await look(began, (own, other, elsewhere) => [
            { argv: TUI, env: PANE, open: [] },
            { argv: DAEMON, env: PANE, open: [own] },
            { argv: DESKTOP, env: 'HOME=/u', open: [other, elsewhere] },
        ]);
        expect(got).toEqual([]);
    });

    it.each([
        ["the pane's daemon", PANE],
        ['a daemon started outside herdr', 'HOME=/u'],
    ])('still follows a thread %s has open', async (_name, env) => {
        const got = await look(NOW - 60 * MIN, (own, other) => [
            { argv: TUI, env: PANE, open: [] },
            { argv: DAEMON, env, open: [own, other] },
        ]);
        expect(got).toEqual(moved);
    });

    it('still follows the rollout its own process has open, whoever else has it', async () => {
        const got = await look(NOW - 60 * MIN, (_own, other) => [
            { argv: TUI, env: PANE, open: [other] },
            { argv: DESKTOP, env: 'HOME=/u', open: [other] },
        ]);
        expect(got).toEqual(moved);
    });
});

describe.each(['darwin', 'linux'] as const)('a new empty Codex tab beside another client in its folder, on %s (issue #373)', platform => {
    const BASE = NOW - 12 * 60 * MIN;
    const TAB_STARTED = NOW - MIN;
    const TAB = 'HERDR_PANE_ID=w1:b';
    const OTHER_PANE = 'HERDR_PANE_ID=w1:a';
    const PASEO = '/opt/homebrew/bin/codex app-server';
    const PLAIN = '/opt/homebrew/bin/codex --no-daemon';

    async function look(otherBegan: number, panes: { pane_id: string; cwd: string; agent: string }[], procs: (other: string, elsewhere: string) => OpenCodex[]) {
        const dir = tmp();
        const other = rollout(dir, OTHER, '/w', otherBegan, NOW - 1_000);
        const elsewhere = rollout(dir, 'elsewhere', '/else', NOW - MIN, NOW - MIN);
        const list = await scan(platform, procs(other, elsewhere), BASE);
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => list,
            () => null
        );
        return finder.find(panes);
    }
    const tab = [{ pane_id: 'w1:b', cwd: '/w', agent: 'codex' }];

    it('stays unbound while an external client holds the active rollout', async () => {
        const got = await look(NOW - 11 * 60 * MIN, tab, other => [
            { argv: PLAIN, env: TAB, open: [], started: TAB_STARTED },
            { argv: PASEO, env: 'HOME=/u', open: [other], started: BASE },
        ]);
        expect(got).toEqual([]);
    });

    it('stays unbound when the external client holds a rollout begun after the tab', async () => {
        const got = await look(NOW - 30_000, tab, other => [
            { argv: PLAIN, env: TAB, open: [], started: TAB_STARTED },
            { argv: PASEO, env: 'HOME=/u', open: [other], started: BASE },
        ]);
        expect(got).toEqual([]);
    });

    it("stays unbound while another pane's Codex holds the rollout", async () => {
        const got = await look(NOW - 11 * 60 * MIN, tab, other => [
            { argv: PLAIN, env: OTHER_PANE, open: [other], started: NOW - 120 * MIN },
            { argv: PLAIN, env: TAB, open: [], started: TAB_STARTED },
        ]);
        expect(got).toEqual([]);
    });

    it("gives the rollout to the other pane's Codex, not the empty tab", async () => {
        const got = await look(
            NOW - 11 * 60 * MIN,
            [{ pane_id: 'w1:a', cwd: '/w', agent: 'codex' }, ...tab],
            other => [
                { argv: PLAIN, env: OTHER_PANE, open: [other], started: NOW - 120 * MIN },
                { argv: PLAIN, env: TAB, open: [], started: TAB_STARTED },
            ]
        );
        expect(got).toEqual([{ paneId: 'w1:a', sessionId: OTHER }]);
    });

    it('still names an unheld old rollout as a picker resume', async () => {
        const got = await look(NOW - 11 * 60 * MIN, tab, (_other, elsewhere) => [
            { argv: PLAIN, env: TAB, open: [], started: TAB_STARTED },
            { argv: PASEO, env: 'HOME=/u', open: [elsewhere], started: BASE },
        ]);
        expect(got).toEqual([{ paneId: 'w1:b', sessionId: OTHER }]);
    });
});
