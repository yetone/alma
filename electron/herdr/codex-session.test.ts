import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterEach, describe, expect, it } from 'vitest';
import {
    CodexSessionFinder,
    codexHomes,
    forgetCodexPrompts,
    noteCodexPrompt,
    parseFirstAsk,
    isSideThread,
    noteCodexHomes,
    parseCodexCommand,
    parseCodexDaemon,
    parseCodexPs,
    parseLsofRollouts,
    parseRolloutMeta,
    registryThread,
} from './codex-session';
import { findCodexTranscript } from './transcript';

const dirs: string[] = [];

afterEach(() => {
    for (const d of dirs.splice(0)) fs.rmSync(d, { recursive: true, force: true });
    forgetCodexPrompts();
});

/** Appends what the person asked, as Codex writes it after its instructions. */
function ask(file: string, text: string, event = true): void {
    const lines = [
        { type: 'response_item', payload: { type: 'message', role: 'developer', content: [{ type: 'input_text', text: 'You are Codex' }] } },
        {
            type: 'response_item',
            payload: { type: 'message', role: 'user', content: [{ type: 'input_text', text: '# AGENTS.md instructions\n\n<INSTRUCTIONS>x</INSTRUCTIONS>' }] },
        },
        {
            type: 'response_item',
            payload: { type: 'message', role: 'user', content: [{ type: 'input_text', text: '<environment_context>\n</environment_context>' }] },
        },
        { type: 'response_item', payload: { type: 'message', role: 'user', content: [{ type: 'input_text', text }] } },
        ...(event ? [{ type: 'event_msg', payload: { type: 'user_message', message: text } }] : []),
    ];
    fs.appendFileSync(file, lines.map(l => JSON.stringify(l)).join('\n') + '\n');
}

const NOW = Date.parse('2026-10-30T12:00:00Z');

function home(): string {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-codex-session-'));
    dirs.push(dir);
    return dir;
}

function rollout(dir: string, id: string, cwd: string, started: number, originator = 'codex-tui', extra: Record<string, unknown> = {}): string {
    const d = new Date(NOW);
    const day = path.join(dir, '.codex', 'sessions', String(d.getFullYear()), String(d.getMonth() + 1).padStart(2, '0'), String(d.getDate()).padStart(2, '0'));
    fs.mkdirSync(day, { recursive: true });
    const meta = { type: 'session_meta', payload: { id, cwd, timestamp: new Date(started).toISOString(), originator, ...extra } };
    const file = path.join(day, `rollout-${id}.jsonl`);
    fs.writeFileSync(file, JSON.stringify(meta) + '\n');
    fs.utimesSync(file, new Date(started), new Date(started));
    return file;
}

/** A `ps -o lstart=` time: "Fri Oct 30 12:00:00 2026", local. */
function lstart(ms: number): string {
    const d = new Date(ms);
    const days = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
    const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
    const two = (n: number) => String(n).padStart(2, '0');
    return `${days[d.getDay()]} ${months[d.getMonth()]} ${String(d.getDate()).padStart(2, ' ')} ${two(d.getHours())}:${two(d.getMinutes())}:${two(d.getSeconds())} ${d.getFullYear()}`;
}

const codex = (pane_id: string, cwd: string, session?: string) => ({
    pane_id,
    cwd,
    agent: 'codex',
    agent_session: session ? { agent: 'codex', value: session } : null,
});

describe('CodexSessionFinder', () => {
    it('names the one new thread in the pane’s folder', () => {
        const dir = home();
        const finder = new CodexSessionFinder(dir, () => NOW);
        rollout(dir, 'old', '/p', NOW - 3_600_000);
        rollout(dir, 'other-folder', '/q', NOW - 1_000);
        rollout(dir, 'exec', '/p', NOW - 1_000, 'codex_exec');
        rollout(dir, 'new', '/p', NOW - 1_000);
        expect(finder.find([codex('w1:a', '/p')])).toEqual([{ paneId: 'w1:a', sessionId: 'new' }]);
        // Once only.
        expect(finder.find([codex('w1:a', '/p')])).toEqual([]);
    });

    it('leaves threads other panes have alone', () => {
        const dir = home();
        rollout(dir, 'taken', '/p', NOW - 1_000);
        const finder = new CodexSessionFinder(dir, () => NOW);
        expect(finder.find([codex('w1:a', '/p'), codex('w1:b', '/p', 'taken')])).toEqual([]);
    });

    it('says nothing when two panes in one folder could own the thread', () => {
        const dir = home();
        rollout(dir, 'new', '/p', NOW - 1_000);
        const finder = new CodexSessionFinder(dir, () => NOW);
        expect(finder.find([codex('w1:a', '/p'), codex('w1:b', '/p')])).toEqual([]);
    });

    it('waits for the thread to be written', () => {
        const dir = home();
        let t = NOW;
        const finder = new CodexSessionFinder(dir, () => t);
        expect(finder.find([codex('w1:a', '/p')])).toEqual([]);
        t += 30_000;
        rollout(dir, 'new', '/p', NOW + 5_000);
        expect(finder.find([codex('w1:a', '/p')])).toEqual([{ paneId: 'w1:a', sessionId: 'new' }]);
    });

    it('reads a rollout again once Codex finishes writing its first line', () => {
        const dir = home();
        let t = NOW;
        const finder = new CodexSessionFinder(
            dir,
            () => t,
            () => []
        );
        const file = rollout(dir, 'new', '/p', NOW - 1_000);
        const whole = fs.readFileSync(file, 'utf8');
        fs.writeFileSync(file, whole.slice(0, 40));
        fs.utimesSync(file, new Date(NOW - 1_000), new Date(NOW - 1_000));
        expect(finder.find([codex('w1:a', '/p')])).toEqual([]);
        t += 5_000;
        fs.writeFileSync(file, whole);
        fs.utimesSync(file, new Date(NOW + 1_000), new Date(NOW + 1_000));
        expect(finder.find([codex('w1:a', '/p')])).toEqual([{ paneId: 'w1:a', sessionId: 'new' }]);
    });

    it('tells panes in one folder apart by their Codex process', () => {
        const dir = home();
        rollout(dir, 'a-thread', '/p', NOW - 600_000 + 3_000);
        rollout(dir, 'b-thread', '/p', NOW - 2_000);
        const procs = [
            { paneId: 'w1:a', started: NOW - 600_000 },
            { paneId: 'w1:b', started: NOW - 4_000 },
            { paneId: 'w1:c', started: NOW },
        ];
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => procs
        );
        const found = finder.find([codex('w1:a', '/p'), codex('w1:b', '/p'), codex('w1:c', '/p')]);
        // w1:c started after both threads and hasn't written its own yet.
        // Only w1:a was running when a-thread began; once it has that one,
        // b-thread can only be w1:b's.
        expect(new Map(found.map(f => [f.paneId, f.sessionId]))).toEqual(
            new Map([
                ['w1:a', 'a-thread'],
                ['w1:b', 'b-thread'],
            ])
        );
    });

    it('never hands one Codex pane in a folder the thread the other began (Codex 0.165+, Discord: antigenus)', () => {
        // Both TUIs leave their rollouts to the app-server daemon, so neither
        // has one open. The older Codex wrote first.
        const dir = home();
        rollout(dir, 'older-thread', '/u', NOW - 200_000);
        rollout(dir, 'newer-thread', '/u', NOW - 100_000);
        const procs = () => [
            { paneId: 'ppt', started: NOW - 600_000 },
            { paneId: 'codex', started: NOW - 300_000 },
        ];
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            procs,
            () => null
        );
        // Either pane could have begun either thread: neither is sure.
        expect(finder.find([codex('ppt', '/u'), codex('codex', '/u')])).toEqual([]);
    });

    it('never hands a Codex resumed from the /resume picker the thread a folder-mate began (Codex 0.165+, Discord: antigenus)', () => {
        const dir = home();
        rollout(dir, 'ppt-thread', '/u', NOW - 100_000);
        const procs = () => [
            { paneId: 'ppt', started: NOW - 600_000 },
            // A plain `codex` that resumed yesterday's thread from the picker.
            { paneId: 'codex', started: NOW - 300_000 },
        ];
        const registry = () => [
            { id: 'ip-thread', cwd: '/u', created: NOW - 86_400_000, updated: NOW - 10_000, archived: false },
            { id: 'ppt-thread', cwd: '/u', created: NOW - 100_000, updated: NOW - 5_000, archived: false },
        ];
        const finder = new CodexSessionFinder(dir, () => NOW, procs, registry);
        const found = finder.find([codex('ppt', '/u'), codex('codex', '/u')]);
        expect(found).not.toContainEqual({ paneId: 'codex', sessionId: 'ppt-thread' });
        expect(found).not.toContainEqual({ paneId: 'ppt', sessionId: 'ip-thread' });
        // Resumed by command line, it is no rival for the new thread.
        const sure = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [
                { paneId: 'ppt', started: NOW - 600_000 },
                { paneId: 'codex', started: NOW - 300_000, resumed: true },
            ],
            registry
        );
        expect(new Map(sure.find([codex('ppt', '/u'), codex('codex', '/u')]).map(f => [f.paneId, f.sessionId]))).toEqual(
            new Map([
                ['ppt', 'ppt-thread'],
                ['codex', 'ip-thread'],
            ])
        );
    });

    it('names the thread a pane resumed', () => {
        const dir = home();
        const id = '01a18dc8-bc13-7761-8ba1-d864c3c68b4c';
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [{ paneId: 'w1:a', started: NOW, resume: id }]
        );
        expect(finder.find([codex('w1:a', '/p')])).toEqual([{ paneId: 'w1:a', sessionId: id }]);
    });

    it('names the thread a pane has open, even one resumed from the picker weeks ago', () => {
        const dir = home();
        const day = path.join(dir, '.codex', 'sessions', '2026', '09', '24');
        fs.mkdirSync(day, { recursive: true });
        const file = path.join(day, 'rollout-2026-09-24T07-34-00-old-thread.jsonl');
        const meta = { type: 'session_meta', payload: { id: 'old-thread', cwd: '/p', timestamp: '2026-09-24T07:34:00Z', originator: 'codex-tui' } };
        fs.writeFileSync(file, JSON.stringify(meta) + '\n');
        rollout(dir, 'someone-else', '/p', NOW - 1_000);
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [
                { paneId: 't12', started: NOW - 5_000 },
                { paneId: 't12', started: NOW - 6_000, rollout: file },
            ]
        );
        expect(finder.find([codex('t12', '/p')])).toEqual([{ paneId: 't12', sessionId: 'old-thread' }]);
    });

    it('renames a pane whose Codex started a new thread with /new (Discord: kano458)', () => {
        const dir = home();
        rollout(dir, 'first', '/p', NOW - 600_000);
        const next = rollout(dir, 'second', '/p', NOW - 1_000);
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [{ paneId: 't1', started: NOW - 700_000, rollout: next }],
            () => null
        );
        expect(finder.find([codex('t1', '/p', 'first')])).toEqual([{ paneId: 't1', sessionId: 'second' }]);
        // Once, and not for a pane herdr-core names itself.
        expect(finder.find([codex('t1', '/p', 'first')])).toEqual([]);
        const fresh = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [{ paneId: 't1', started: NOW - 700_000, rollout: next }],
            () => null
        );
        expect(fresh.find([codex('t1', '/p', 'first')], () => false)).toEqual([]);
        // Already on it, or another pane has it: nothing.
        expect(fresh.find([codex('t1', '/p', 'second')])).toEqual([]);
        expect(fresh.find([codex('t1', '/p', 'first'), codex('t2', '/p', 'second')])).toEqual([]);
    });

    it('never moves a working pane onto a thread another terminal shows while that one’s Codex is not seen (Discord: lwaay)', () => {
        const dir = home();
        rollout(dir, 'a-thread', '/p', NOW - 600_000);
        // The other tab's thread, written just now by its own Codex, which
        // dropped out of this look (on Windows: the last process list).
        rollout(dir, 'b-thread', '/p', NOW - 1_000);
        const working = { ...codex('t1', '/p', 'a-thread'), agent_status: 'working' };
        const blind = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [],
            () => null
        );
        expect(blind.find([working])).toEqual([{ paneId: 't1', sessionId: 'b-thread' }]);
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [],
            () => null
        );
        expect(finder.find([working], undefined, undefined, new Set(['b-thread']))).toEqual([]);
        // A Codex started on that very thread (`codex resume <id>`) still gets it.
        const resumed = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [{ paneId: 't2', started: NOW - 5_000, resume: 'b-thread' }],
            () => null
        );
        expect(resumed.find([codex('t2', '/p')], undefined, undefined, new Set(['b-thread']))).toEqual([{ paneId: 't2', sessionId: 'b-thread' }]);
    });

    it('names a thread resumed with --last by its writes, never a stale or newer one (Discord: Fu Hsi)', () => {
        const dir = home();
        const old = (id: string, cwd: string, started: string, written: number) => {
            const day = path.join(dir, '.codex', 'sessions', started.slice(0, 4), started.slice(5, 7), started.slice(8, 10));
            fs.mkdirSync(day, { recursive: true });
            const file = path.join(day, `rollout-${id}.jsonl`);
            const meta = { type: 'session_meta', payload: { id, cwd, timestamp: started, originator: 'codex-tui' } };
            fs.writeFileSync(file, JSON.stringify(meta) + '\n');
            fs.utimesSync(file, new Date(written), new Date(written));
        };
        const t11 = NOW - 86_400_000;
        const t12 = NOW - 3_600_000;
        old('t11-thread', '/review', '2026-10-21T01:52:00Z', NOW - 60_000);
        old('t12-thread', '/other', '2026-09-24T07:34:00Z', NOW - 30_000);
        // Began just after t11's Codex, in its folder, and stopped writing
        // before t12 started: some other Codex's thread.
        old('stale', '/review', new Date(t11 + 60_000).toISOString(), t12 - 7_200_000);
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [
                { paneId: 't11', started: t11, resumed: true },
                { paneId: 't12', started: t12, resumed: true },
            ]
        );
        expect(finder.find([codex('t11', '/review'), codex('t12', '/other')])).toEqual([
            { paneId: 't11', sessionId: 't11-thread' },
            { paneId: 't12', sessionId: 't12-thread' },
        ]);
    });

    it('says nothing for a resumed pane when two old threads in its folder are being written', () => {
        const dir = home();
        rollout(dir, 'x', '/p', NOW - 7_200_000);
        rollout(dir, 'y', '/p', NOW - 7_000_000);
        for (const id of ['x', 'y']) {
            const d = new Date(NOW);
            const day = path.join(
                dir,
                '.codex',
                'sessions',
                String(d.getFullYear()),
                String(d.getMonth() + 1).padStart(2, '0'),
                String(d.getDate()).padStart(2, '0')
            );
            fs.utimesSync(path.join(day, `rollout-${id}.jsonl`), new Date(NOW), new Date(NOW));
        }
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [{ paneId: 'w1:a', started: NOW - 3_600_000, resumed: true }]
        );
        expect(finder.find([codex('w1:a', '/p')])).toEqual([]);
    });
    it('names a thread an ACP client began and the TUI picker resumed (Discord: Fu Hsi)', () => {
        const dir = home();
        rollout(dir, 'acp-thread', '/p', NOW - 7_200_000, 'acp-extension-codex');
        rollout(dir, 'exec-thread', '/p', NOW - 7_200_000, 'codex_exec');
        const d = new Date(NOW);
        const day = path.join(
            dir,
            '.codex',
            'sessions',
            String(d.getFullYear()),
            String(d.getMonth() + 1).padStart(2, '0'),
            String(d.getDate()).padStart(2, '0')
        );
        for (const id of ['acp-thread', 'exec-thread']) fs.utimesSync(path.join(day, `rollout-${id}.jsonl`), new Date(NOW), new Date(NOW));
        // A plain `codex`: the /resume picker leaves no trace in its command line.
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [{ paneId: 'w1:a', started: NOW - 3_600_000 }]
        );
        expect(finder.find([codex('w1:a', '/p')])).toEqual([{ paneId: 'w1:a', sessionId: 'acp-thread' }]);
    });

    it("trusts Codex's thread registry over a leftover rollout the process has open (Discord: Fu Hsi)", () => {
        const dir = home();
        // A rollout Codex never registered, begun before the process and written since.
        rollout(dir, 'orphan', '/review', NOW - 8 * 3_600_000);
        const d = new Date(NOW);
        const day = path.join(
            dir,
            '.codex',
            'sessions',
            String(d.getFullYear()),
            String(d.getMonth() + 1).padStart(2, '0'),
            String(d.getDate()).padStart(2, '0')
        );
        const orphan = path.join(day, 'rollout-orphan.jsonl');
        fs.utimesSync(orphan, new Date(NOW - 600_000), new Date(NOW - 600_000));
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [{ paneId: 't11', started: NOW - 3_600_000, rollout: orphan }],
            () => [
                { id: 'picked', cwd: '/review', created: NOW - 10 * 86_400_000, updated: NOW - 60_000, archived: false },
                { id: 'older', cwd: '/review', created: NOW - 9 * 86_400_000, updated: NOW - 5 * 86_400_000, archived: false },
                { id: 'gone', cwd: '/review', created: NOW - 9 * 86_400_000, updated: NOW - 60_000, archived: true },
            ]
        );
        expect(finder.find([codex('t11', '/review')])).toEqual([{ paneId: 't11', sessionId: 'picked' }]);
    });

    it('still names the rollout a process has open when Codex registered it', () => {
        const dir = home();
        rollout(dir, 'mine', '/p', NOW - 8 * 3_600_000);
        const d = new Date(NOW);
        const day = path.join(
            dir,
            '.codex',
            'sessions',
            String(d.getFullYear()),
            String(d.getMonth() + 1).padStart(2, '0'),
            String(d.getDate()).padStart(2, '0')
        );
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [{ paneId: 'w1:a', started: NOW - 3_600_000, rollout: path.join(day, 'rollout-mine.jsonl') }],
            () => [{ id: 'mine', cwd: '/p', created: NOW - 8 * 3_600_000, updated: NOW, archived: false }]
        );
        expect(finder.find([codex('w1:a', '/p')])).toEqual([{ paneId: 'w1:a', sessionId: 'mine' }]);
    });

    it('follows /clear and /new when the app-server daemon holds the rollouts (Codex 0.165+, Discord: jamesqvq)', () => {
        const dir = home();
        rollout(dir, 'before', '/p', NOW - 900_000);
        rollout(dir, 'first', '/p', NOW - 600_000);
        rollout(dir, 'other-folder', '/q', NOW - 2_000);
        const procs = () => [{ paneId: 't1', started: NOW - 700_000 }];
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            procs,
            () => null
        );
        // Nothing newer yet: stays put, and never goes back to an older thread.
        expect(finder.find([codex('t1', '/p', 'first')])).toEqual([]);
        rollout(dir, 'second', '/p', NOW - 1_000);
        expect(finder.find([codex('t1', '/p', 'first')])).toEqual([{ paneId: 't1', sessionId: 'second' }]);
        expect(finder.find([codex('t1', '/p', 'second')])).toEqual([]);
        // Another Codex pane in the folder could have begun it: nobody is sure.
        const fresh = new CodexSessionFinder(
            dir,
            () => NOW,
            procs,
            () => null
        );
        expect(fresh.find([codex('t1', '/p', 'first'), codex('t2', '/p', 'x')])).toEqual([]);
    });

    it('follows a pane to an older thread it resumed when no process is known, as on Windows (alma-releases#286)', () => {
        const dir = home();
        const named = rollout(dir, 'named', '/p', NOW - 3_600_000);
        const resumed = rollout(dir, 'resumed', '/p', NOW - 7_200_000);
        rollout(dir, 'other-folder', '/q', NOW - 7_000_000);
        fs.utimesSync(named, new Date(NOW - 600_000), new Date(NOW - 600_000));
        let t = NOW;
        const finder = new CodexSessionFinder(
            dir,
            () => t,
            () => [],
            () => null
        );
        const pane = (session: string, status: string) => ({ ...codex('t1', '/p', session), agent_status: status });
        expect(finder.find([pane('named', 'working')])).toEqual([]);
        // /resume in the TUI, then a turn: the old thread is written, the named one is not.
        t = NOW + 60_000;
        fs.utimesSync(resumed, new Date(t - 5_000), new Date(t - 5_000));
        // An idle pane is not the one writing it.
        expect(finder.find([pane('named', 'idle')])).toEqual([]);
        expect(finder.find([pane('named', 'working')])).toEqual([{ paneId: 't1', sessionId: 'resumed' }]);
        expect(finder.find([pane('resumed', 'working')])).toEqual([]);
        // And back again.
        t = NOW + 120_000;
        fs.utimesSync(named, new Date(t - 5_000), new Date(t - 5_000));
        expect(finder.find([pane('resumed', 'working')])).toEqual([{ paneId: 't1', sessionId: 'named' }]);
    });

    it('keeps a pane on its thread while another Codex in the folder writes its own (Discord: tangcuyu)', () => {
        // A Codex no herdr pane claims (a plain terminal's) works in the same
        // folder: both threads are written a few seconds apart, look after look.
        const dir = home();
        const mine = rollout(dir, 'mine', '/p', NOW - 3_600_000);
        const outside = rollout(dir, 'outside', '/p', NOW - 1_800_000);
        let t = NOW;
        const finder = new CodexSessionFinder(
            dir,
            () => t,
            () => [{ paneId: 't1', started: NOW - 3_700_000 }],
            () => null
        );
        const pane = (session: string) => [{ ...codex('t1', '/p', session), agent_status: 'working' }];
        for (let i = 0; i < 6; i++) {
            t = NOW + i * 31_000;
            const [a, b] = i % 2 ? [mine, outside] : [outside, mine];
            fs.utimesSync(a, new Date(t - 6_000), new Date(t - 6_000));
            fs.utimesSync(b, new Date(t - 1_000), new Date(t - 1_000));
            expect(finder.find(pane('mine'))).toEqual([]);
        }
    });

    it('follows the working pane of two in one folder to the thread it resumed (Codex 0.165+, alma-releases#286)', () => {
        const dir = home();
        const a = rollout(dir, 'a-thread', '/p', NOW - 3_600_000);
        const b = rollout(dir, 'b-thread', '/p', NOW - 3_000_000);
        const old = rollout(dir, 'old', '/p', NOW - 86_400_000 / 2);
        fs.utimesSync(a, new Date(NOW - 600_000), new Date(NOW - 600_000));
        fs.utimesSync(b, new Date(NOW - 500_000), new Date(NOW - 500_000));
        fs.utimesSync(old, new Date(NOW - 2_000), new Date(NOW - 2_000));
        const procs = () => [
            { paneId: 't1', started: NOW - 3_700_000 },
            { paneId: 't2', started: NOW - 3_100_000 },
        ];
        const finder = () =>
            new CodexSessionFinder(
                dir,
                () => NOW,
                procs,
                () => null
            );
        const pane = (id: string, session: string, status: string) => ({ ...codex(id, '/p', session), agent_status: status });
        expect(finder().find([pane('t1', 'a-thread', 'working'), pane('t2', 'b-thread', 'idle')])).toEqual([{ paneId: 't1', sessionId: 'old' }]);
        // Both at work: either may be writing it.
        expect(finder().find([pane('t1', 'a-thread', 'working'), pane('t2', 'b-thread', 'working')])).toEqual([]);
        // The folder-mate still writing its own thread is not the one that moved.
        fs.utimesSync(b, new Date(NOW - 1_000), new Date(NOW - 1_000));
        expect(finder().find([pane('t1', 'a-thread', 'working'), pane('t2', 'b-thread', 'working')])).toEqual([{ paneId: 't1', sessionId: 'old' }]);
    });

    describe('several Codex panes a board started in one folder at once (Discord: lwaay)', () => {
        it('names each pane the thread that begins with what Alma typed into it', () => {
            const dir = home();
            const cards = ['Fix the login page', 'Write the release notes for 2.0', 'Add a dark mode toggle'];
            const files = cards.map((_, i) => rollout(dir, `t${i}`, '/proj', NOW - 20_000 + i * 500));
            // Written in another order than the panes were opened.
            ask(files[2], cards[2]);
            ask(files[0], cards[0], false);
            ask(files[1], cards[1]);
            cards.forEach((c, i) => noteCodexPrompt(`w1:${i}`, c, NOW - 25_000));
            const finder = new CodexSessionFinder(dir, () => NOW);
            const found = finder.find(cards.map((_, i) => codex(`w1:${i}`, '/proj')));
            expect(new Map(found.map(f => [f.paneId, f.sessionId]))).toEqual(
                new Map([
                    ['w1:0', 't0'],
                    ['w1:1', 't1'],
                    ['w1:2', 't2'],
                ])
            );
        });

        it('waits for a thread whose first message is not written yet', () => {
            const dir = home();
            const a = rollout(dir, 'ta', '/proj', NOW - 20_000);
            const b = rollout(dir, 'tb', '/proj', NOW - 19_000);
            rollout(dir, 'tc', '/proj', NOW - 18_000);
            ask(a, 'First card');
            noteCodexPrompt('w1:a', 'First card', NOW - 25_000);
            noteCodexPrompt('w1:b', 'Second card', NOW - 25_000);
            noteCodexPrompt('w1:c', 'Third card', NOW - 25_000);
            let now = NOW;
            const finder = new CodexSessionFinder(dir, () => now);
            expect(finder.find([codex('w1:a', '/proj'), codex('w1:b', '/proj'), codex('w1:c', '/proj')])).toEqual([{ paneId: 'w1:a', sessionId: 'ta' }]);
            ask(b, 'Second card');
            now += 3_000;
            const found = finder.find([codex('w1:a', '/proj', 'ta'), codex('w1:b', '/proj'), codex('w1:c', '/proj')]);
            expect(new Map(found.map(f => [f.paneId, f.sessionId]))).toEqual(
                new Map([
                    ['w1:b', 'tb'],
                    ['w1:c', 'tc'],
                ])
            );
        });

        it('says nothing when two panes were told the same thing', () => {
            const dir = home();
            ask(rollout(dir, 'ta', '/proj', NOW - 20_000), 'Same card');
            ask(rollout(dir, 'tb', '/proj', NOW - 19_000), 'Same card');
            noteCodexPrompt('w1:a', 'Same card', NOW - 25_000);
            noteCodexPrompt('w1:b', 'Same card', NOW - 25_000);
            const finder = new CodexSessionFinder(dir, () => NOW);
            expect(finder.find([codex('w1:a', '/proj'), codex('w1:b', '/proj')])).toEqual([]);
        });
    });

    it('reads the first thing the person asked, past the instructions Codex puts ahead of it', () => {
        const lines = (event: boolean) => {
            const f = path.join(home(), 'r.jsonl');
            fs.writeFileSync(f, '{"type":"session_meta","payload":{}}\n');
            ask(f, 'Hello   there\nfriend', event);
            return fs.readFileSync(f, 'utf8');
        };
        expect(parseFirstAsk(lines(true))).toBe('Hello   there\nfriend');
        expect(parseFirstAsk(lines(false))).toBe('Hello   there\nfriend');
        expect(parseFirstAsk('{"type":"session_meta","payload":{}}\n')).toBeNull();
        // A line still being written is not read.
        expect(parseFirstAsk('{"type":"event_msg","payload":{"type":"user_message","message":"hal')).toBeNull();
    });

    it('names each pane its own thread when Codex runs them all in its app-server daemon (Codex 0.165+)', () => {
        // The first TUI starts the daemon, which keeps that pane's environment
        // and holds every TUI's rollout open; the TUIs hold none.
        const dir = home();
        const aFile = rollout(dir, 'a-thread', '/a', NOW - 50_000);
        const bFile = rollout(dir, 'b-thread', '/b', NOW - 20_000);
        const daemon = '/Users/u/.codex/packages/app-server-daemon/releases/0.166.0-aarch64-apple-darwin/bin/codex';
        const ps = [
            `  100 ${lstart(NOW - 60_000)} codex TERM=xterm HERDR_PANE_ID=w1:a HOME=/u`,
            `  200 ${lstart(NOW - 59_000)} ${daemon} app-server --listen unix:// --analytics-default-enabled --managed-daemon TERM=xterm HERDR_PANE_ID=w1:a HOME=/u`,
            `  201 ${lstart(NOW - 59_000)} ${daemon} app-server daemon pid-update-loop HERDR_PANE_ID=w1:a HOME=/u`,
            `  300 ${lstart(NOW - 30_000)} codex TERM=xterm HERDR_PANE_ID=w1:b HOME=/u`,
            '',
        ].join('\n');
        const lsof = ['p200', `n${aFile}`, `n${bFile}`, ''].join('\n');
        const procs = parseCodexPs(ps, parseLsofRollouts(lsof));
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => procs
        );
        const found = finder.find([codex('w1:a', '/a'), codex('w1:b', '/b')]);
        expect(new Map(found.map(f => [f.paneId, f.sessionId]))).toEqual(
            new Map([
                ['w1:a', 'a-thread'],
                ['w1:b', 'b-thread'],
            ])
        );
    });

    it("never takes the app-server daemon for a pane's Codex in real macOS ps output (Discord: become_48345)", () => {
        // macOS's ps pads lstart to a 28-character column, so the command
        // follows five spaces; the daemon, begun by the first pane's TUI,
        // keeps that pane's HC_TERMINAL_ID and holds every pane's rollout.
        const dir = home();
        const aFile = rollout(dir, 'a-thread', '/t', NOW - 50_000);
        const bFile = rollout(dir, 'b-thread', '/t', NOW - 5_000);
        const daemon = '/Users/u/.codex/packages/app-server-daemon/releases/0.167.0-aarch64-apple-darwin/bin/codex';
        const ps = [
            `97152 ${lstart(NOW - 60_000)}     /opt/homebrew/bin/codex TERM=xterm HC_TERMINAL_ID=t1 HOME=/u`,
            `97849 ${lstart(NOW - 59_000)}     ${daemon} app-server --listen unix:// --analytics-default-enabled --managed-daemon HC_TERMINAL_ID=t1 HOME=/u`,
            `97876 ${lstart(NOW - 59_000)}     ${daemon} app-server daemon pid-update-loop HC_TERMINAL_ID=t1 HOME=/u`,
            `11831 ${lstart(NOW - 10_000)}     /opt/homebrew/bin/codex TERM=xterm HC_TERMINAL_ID=t2 HOME=/u`,
            '',
        ].join('\n');
        const procs = parseCodexPs(ps, parseLsofRollouts(['p97849', `n${aFile}`, `n${bFile}`, ''].join('\n')));
        expect(procs.filter(p => !p.daemon).map(p => p.paneId)).toEqual(['t1', 't2']);
        expect(procs.some(p => p.rollout && !p.daemon)).toBe(false);
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => procs
        );
        const found = finder.find([codex('t1', '/t', 'a-thread'), codex('t2', '/t')]);
        expect(found).toEqual([{ paneId: 't2', sessionId: 'b-thread' }]);
        expect(parseCodexCommand(`     ${daemon} app-server --managed-daemon HC_TERMINAL_ID=t1`)).toBeNull();
    });

    describe('two Codex tabs in one folder, one of them left idle (yetone, 2026-11-26)', () => {
        // The real case: w2:p6Y's Codex sat idle in ~/alma since 14:02:16
        // without a thread; w2:p6Z's started at 14:08:34 and began its
        // thread at 14:08:38, was interrupted at 14:25 and went on in the
        // same rollout. Either could have begun that thread, so neither was
        // ever named and p6Z's chat stayed empty.
        const THREAD = NOW - 60_000;
        const P6Z = THREAD - 4_000;
        const P6Y = P6Z - 378_000;
        const procs = () => [
            { paneId: 'w2:p6Y', started: P6Y },
            { paneId: 'w2:p6Z', started: P6Z },
        ];
        const pane = (id: string, status?: string) => ({ ...codex(id, '/alma'), ...(status ? { agent_status: status } : {}) });

        it('gives the thread to the Codex it began seconds after, when the other is not at work', () => {
            const dir = home();
            rollout(dir, '01a21678', '/alma', THREAD);
            const finder = new CodexSessionFinder(
                dir,
                () => NOW,
                procs,
                () => null
            );
            expect(finder.find([pane('w2:p6Y', 'idle'), pane('w2:p6Z', 'done')])).toEqual([{ paneId: 'w2:p6Z', sessionId: '01a21678' }]);
        });

        it('gives a thread being written to the one Codex at work, the other idle', () => {
            const dir = home();
            // Begun long after both started: only herdr's statuses tell.
            const file = rollout(dir, 'later', '/alma', NOW - 120_000);
            fs.utimesSync(file, new Date(NOW - 5_000), new Date(NOW - 5_000));
            const at = (s: number) => () => [
                { paneId: 'w2:p6Y', started: s - 400_000 },
                { paneId: 'w2:p6Z', started: s - 300_000 },
            ];
            const finder = new CodexSessionFinder(
                dir,
                () => NOW,
                at(NOW),
                () => null
            );
            expect(finder.find([pane('w2:p6Y', 'idle'), pane('w2:p6Z', 'working')])).toEqual([{ paneId: 'w2:p6Z', sessionId: 'later' }]);
            // Not when the other could be at it too.
            const unsure = new CodexSessionFinder(
                dir,
                () => NOW,
                at(NOW),
                () => null
            );
            expect(unsure.find([pane('w2:p6Y', 'working'), pane('w2:p6Z', 'working')])).toEqual([]);
            const done = new CodexSessionFinder(
                dir,
                () => NOW,
                at(NOW),
                () => null
            );
            expect(done.find([pane('w2:p6Y', 'done'), pane('w2:p6Z', 'working')])).toEqual([]);
        });

        it('stays unsure while the other Codex is at work', () => {
            const dir = home();
            rollout(dir, '01a21678', '/alma', THREAD);
            const finder = new CodexSessionFinder(
                dir,
                () => NOW,
                procs,
                () => null
            );
            expect(finder.find([pane('w2:p6Y', 'working'), pane('w2:p6Z', 'working')])).toEqual([]);
        });

        it('says why a pane has no thread, for its empty chat', () => {
            const dir = home();
            rollout(dir, 'shared', '/alma', THREAD);
            const finder = new CodexSessionFinder(
                dir,
                () => NOW,
                procs,
                () => null
            );
            expect(finder.find([pane('w2:p6Y', 'working'), pane('w2:p6Z', 'working')])).toEqual([]);
            const why = finder.explain('w2:p6Z');
            expect(why).toMatchObject({ cwd: '/alma', since: P6Z, thread: 'shared', rivals: ['w2:p6Y'] });
            expect(why!.searched).toContain(path.join(dir, '.codex', 'sessions'));
            // Nothing to say once it is named, or of a pane gone.
            expect(finder.find([pane('w2:p6Z', 'working')])).toEqual([{ paneId: 'w2:p6Z', sessionId: 'shared' }]);
            expect(finder.explain('w2:p6Z')).toBeNull();
            expect(finder.explain('w2:p6Y')).toBeNull();
        });

        it('keeps the thread through an interrupt, and reads the rollout it goes on in', () => {
            const dir = home();
            const id = '01a21678-63b9-7782-82b6-fb1f964c126c';
            const file = rollout(dir, id, '/alma', THREAD);
            const finder = new CodexSessionFinder(
                dir,
                () => NOW,
                procs,
                () => null
            );
            const panes = [pane('w2:p6Y', 'idle'), pane('w2:p6Z', 'working')];
            expect(finder.find(panes)).toEqual([{ paneId: 'w2:p6Z', sessionId: id }]);
            // Interrupted and continued: the same thread goes on in the same file.
            fs.appendFileSync(file, JSON.stringify({ type: 'event_msg', payload: { type: 'turn_aborted', reason: 'interrupted' } }) + '\n');
            const named = [pane('w2:p6Y', 'idle'), { ...codex('w2:p6Z', '/alma', id), agent_status: 'working' }];
            expect(finder.find(named)).toEqual([]);
            expect(findCodexTranscript(id, dir)).toBe(file);
            // A Codex that resumes it after the interrupt writes on in a file of its own.
            const resumed = path.join(path.dirname(file), `rollout-2026-10-30T12-30-00-${id}_01a2168f-0000-7000-8000-000000000000.jsonl`);
            fs.writeFileSync(resumed, '{}\n');
            fs.utimesSync(file, new Date(NOW - 10_000), new Date(NOW - 10_000));
            expect(findCodexTranscript(id, dir)).toBe(resumed);
        });
    });
});

describe("herdr's hook run from Codex's app-server daemon (Codex 0.165+)", () => {
    // Codex 0.171's daemon, begun by the first pane's TUI, runs every TUI's
    // SessionStart hook with that pane's environment: herdr's hook named the
    // first pane for each thread a later pane began (seen on a real 0.171).
    const daemon = '/Users/u/.codex/packages/app-server-daemon/releases/0.171.0-aarch64-apple-darwin/bin/codex';
    const ps = (panes: [string, number][]) =>
        [
            `  100 ${lstart(NOW - 120_000)}     /opt/homebrew/bin/codex TERM=xterm HERDR_PANE_ID=w1:a HOME=/u`,
            `  200 ${lstart(NOW - 119_000)}     ${daemon} app-server --listen unix:// --analytics-default-enabled --managed-daemon HERDR_PANE_ID=w1:a HOME=/u`,
            `  201 ${lstart(NOW - 119_000)}     ${daemon} app-server daemon pid-update-loop HERDR_PANE_ID=w1:a HOME=/u`,
            ...panes.map(([pane, started], i) => `  ${300 + i} ${lstart(started)}     /opt/homebrew/bin/codex TERM=xterm HERDR_PANE_ID=${pane} HOME=/u`),
            '',
        ].join('\n');
    /** A 0.171 rollout's first line. */
    const meta171 = { cli_version: '0.171.0', source: 'vscode', thread_source: 'user', history_mode: 'paginated', account_scoped: true };
    const old = () => true;
    const pane = (id: string, cwd: string, session?: string, status?: string) => ({ ...codex(id, cwd, session), agent_status: status ?? 'idle' });

    it('reads the daemon and the pane it speaks for', () => {
        expect(parseCodexDaemon(`     ${daemon} app-server --listen unix:// --analytics-default-enabled --managed-daemon HERDR_PANE_ID=w1:a HOME=/u`)).toEqual({
            paneId: 'w1:a',
            daemon: true,
        });
        expect(parseCodexDaemon(`${daemon} app-server daemon pid-update-loop HERDR_PANE_ID=w1:a`)).toBeNull();
        expect(parseCodexDaemon('/opt/homebrew/bin/codex HERDR_PANE_ID=w1:a')).toBeNull();
        expect(parseCodexDaemon(`${daemon} app-server --managed-daemon HOME=/u`)).toBeNull();
        const procs = parseCodexPs(ps([['w1:b', NOW - 60_000]]), new Map());
        expect(procs.filter(p => !p.daemon).map(p => p.paneId)).toEqual(['w1:a', 'w1:b']);
        expect(procs.filter(p => p.daemon).map(p => p.paneId)).toEqual(['w1:a']);
    });

    it('gives a later pane its thread back from the first pane, which goes back to its own', () => {
        const dir = home();
        rollout(dir, 'a-thread', '/p', NOW - 100_000, 'codex-tui', meta171);
        const procs = parseCodexPs(ps([['w1:b', NOW - 60_000]]), new Map());
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => procs,
            () => null
        );
        // The hook named the first pane for its own thread: it stays.
        expect(finder.find([pane('w1:a', '/p', 'a-thread'), pane('w1:b', '/p')], old, old)).toEqual([]);
        // Then for the thread the second pane began.
        rollout(dir, 'b-thread', '/p', NOW - 5_000, 'codex-tui', meta171);
        const found = finder.find([pane('w1:a', '/p', 'b-thread'), pane('w1:b', '/p', undefined, 'working')], old, old);
        expect(new Map(found.map(f => [f.paneId, f.sessionId]))).toEqual(
            new Map([
                ['w1:a', 'a-thread'],
                ['w1:b', 'b-thread'],
            ])
        );
        // Once herdr has them, nothing more.
        expect(finder.find([pane('w1:a', '/p', 'a-thread'), pane('w1:b', '/p', 'b-thread')], old, old)).toEqual([]);
    });

    it('sorts the threads out when Alma first sees the first pane named for the second’s', () => {
        const dir = home();
        rollout(dir, 'a-thread', '/p', NOW - 100_000, 'codex-tui', meta171);
        rollout(dir, 'b-thread', '/p', NOW - 5_000, 'codex-tui', meta171);
        const procs = parseCodexPs(ps([['w1:b', NOW - 60_000]]), new Map());
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => procs,
            () => null
        );
        const found = finder.find([pane('w1:a', '/p', 'b-thread'), pane('w1:b', '/p')], old, old);
        expect(new Map(found.map(f => [f.paneId, f.sessionId]))).toEqual(
            new Map([
                ['w1:a', 'a-thread'],
                ['w1:b', 'b-thread'],
            ])
        );
    });

    it('gives back a thread begun in another folder', () => {
        const dir = home();
        rollout(dir, 'a-thread', '/p', NOW - 100_000, 'codex-tui', meta171);
        const procs = parseCodexPs(ps([['w1:b', NOW - 60_000]]), new Map());
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => procs,
            () => null
        );
        expect(finder.find([pane('w1:a', '/p', 'a-thread'), pane('w1:b', '/q')], old, old)).toEqual([]);
        rollout(dir, 'b-thread', '/q', NOW - 5_000, 'codex-tui', meta171);
        const found = finder.find([pane('w1:a', '/p', 'b-thread'), pane('w1:b', '/q')], old, old);
        expect(new Map(found.map(f => [f.paneId, f.sessionId]))).toEqual(
            new Map([
                ['w1:a', 'a-thread'],
                ['w1:b', 'b-thread'],
            ])
        );
    });

    it('keeps a new thread the first pane began with /new while it is the one at work', () => {
        const dir = home();
        rollout(dir, 'a-thread', '/p', NOW - 100_000, 'codex-tui', meta171);
        const procs = parseCodexPs(ps([['w1:b', NOW - 60_000]]), new Map());
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => procs,
            () => null
        );
        expect(finder.find([pane('w1:a', '/p', 'a-thread'), pane('w1:b', '/p')], old, old)).toEqual([]);
        rollout(dir, 'a-new', '/p', NOW - 5_000, 'codex-tui', meta171);
        expect(finder.find([pane('w1:a', '/p', 'a-new', 'working'), pane('w1:b', '/p')], old, old)).toEqual([]);
        expect(finder.find([pane('w1:a', '/p', 'a-new'), pane('w1:b', '/p')], old, old)).toEqual([]);
    });

    it('leaves names alone where no hook gives them (herdr-core)', () => {
        const dir = home();
        rollout(dir, 'a-thread', '/p', NOW - 100_000, 'codex-tui', meta171);
        rollout(dir, 'b-thread', '/p', NOW - 5_000, 'codex-tui', meta171);
        const procs = parseCodexPs(ps([['w1:b', NOW - 60_000]]), new Map());
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => procs,
            () => null
        );
        expect(finder.find([pane('w1:a', '/p', 'b-thread'), pane('w1:b', '/p')])).toEqual([]);
    });

    it('gives a pane restarted on its thread (`codex resume <id>`) that thread back from the first pane (Discord: KzofWs)', () => {
        const dir = home();
        const a = '01a22c4d-e5fb-7d33-a220-0aa518b9ba18';
        const b = '01a22c92-32f7-7142-bd7e-c26fe61252f7';
        rollout(dir, a, '/p', NOW - 7_200_000, 'codex-tui', meta171);
        // Begun an hour ago; Alma's Restart quit that Codex and started `codex resume <b>`.
        rollout(dir, b, '/p', NOW - 3_600_000, 'codex-tui', meta171);
        const procs = parseCodexPs(
            ps([]) + `  300 ${lstart(NOW - 10_000)}     /opt/homebrew/bin/codex resume ${b} TERM=xterm HERDR_PANE_ID=w1:b HOME=/u\n`,
            new Map()
        );
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => procs,
            () => null
        );
        expect(finder.find([pane('w1:a', '/p', a), pane('w1:b', '/p')], old, old)).toEqual([{ paneId: 'w1:b', sessionId: b }]);
        // The daemon's hook names the first pane for the resumed thread.
        const found = finder.find([pane('w1:a', '/p', b), pane('w1:b', '/p')], old, old);
        expect(new Map(found.map(f => [f.paneId, f.sessionId]))).toEqual(
            new Map([
                ['w1:a', a],
                ['w1:b', b],
            ])
        );
    });

    it("drops the hook's name from a pane whose Codex has quit while the daemon runs on", () => {
        const dir = home();
        rollout(dir, 'b-thread', '/p', NOW - 5_000, 'codex-tui', meta171);
        const procs = parseCodexPs(ps([['w1:b', NOW - 60_000]]), new Map()).filter(p => p.paneId !== 'w1:a' || p.daemon);
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => procs,
            () => null
        );
        const shell = { pane_id: 'w1:a', cwd: '/p', agent: null, agent_session: { agent: 'codex', value: 'b-thread' } };
        expect(finder.find([shell, pane('w1:b', '/p')], old, old)).toEqual([{ paneId: 'w1:b', sessionId: 'b-thread' }]);
    });
});

describe("Codex's approval reviewer (guardian)", () => {
    // What Codex 0.166 writes first for the reviewer it runs beside a chat
    // (SessionSource::SubAgent(Other("guardian")), ThreadSource::GuardianReview).
    const GUARDIAN = { source: { subagent: { other: 'guardian' } }, thread_source: 'guardian_review', cli_version: '0.166.0' };
    const CHAT = { source: 'vscode', thread_source: 'user', cli_version: '0.166.0' };

    it('tells side threads from chats', () => {
        expect(isSideThread({ subagent: { other: 'guardian' } }, undefined)).toBe(true);
        expect(isSideThread({ subagent: { thread_spawn: { parent_thread_id: 'x', depth: 1 } } }, 'subagent')).toBe(true);
        expect(isSideThread({ internal: 'guardian' }, null)).toBe(true);
        expect(isSideThread('vscode', 'guardian_review')).toBe(true);
        expect(isSideThread('vscode', 'user')).toBe(false);
        expect(isSideThread('vscode', 'miyi-helper')).toBe(false);
        expect(isSideThread('cli', null)).toBe(false);
        expect(isSideThread(undefined, undefined)).toBe(false);
    });

    it('never moves a pane onto the reviewer when the app-server daemon holds the rollouts (Codex 0.165+)', () => {
        const dir = home();
        rollout(dir, 'chat', '/p', NOW - 600_000, 'codex-tui', CHAT);
        rollout(dir, 'guardian-trunk', '/p', NOW - 300_000, 'codex-tui', GUARDIAN);
        rollout(dir, 'guardian-fork', '/p', NOW - 2_000, 'codex-tui', GUARDIAN);
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [{ paneId: 't1', started: NOW - 700_000 }],
            () => null
        );
        expect(finder.find([codex('t1', '/p', 'chat')])).toEqual([]);
        // A pane without a session yet gets the chat, not the newer reviewer.
        const fresh = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [{ paneId: 't1', started: NOW - 700_000 }],
            () => null
        );
        expect(fresh.find([codex('t1', '/p')])).toEqual([{ paneId: 't1', sessionId: 'chat' }]);
    });

    it('moves a pane left on the reviewer back to its chat', () => {
        const dir = home();
        rollout(dir, 'chat', '/p', NOW - 600_000, 'codex-tui', CHAT);
        rollout(dir, 'guardian-trunk', '/p', NOW - 300_000, 'codex-tui', GUARDIAN);
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [{ paneId: 't1', started: NOW - 700_000 }],
            () => null
        );
        expect(finder.find([codex('t1', '/p', 'guardian-trunk')])).toEqual([{ paneId: 't1', sessionId: 'chat' }]);
    });

    it("skips the reviewer's rollout a Codex process has open beside its chat", () => {
        const dir = home();
        const chat = rollout(dir, '2026-10-30T11-50-00-chat', '/p', NOW - 600_000, 'codex-tui', CHAT);
        const guardian = rollout(dir, '2026-10-30T11-55-00-guardian', '/p', NOW - 300_000, 'codex-tui', GUARDIAN);
        const open = parseLsofRollouts(['p100', `n${chat}`, `n${guardian}`, ''].join('\n'));
        expect(open.get('100')).toBe(chat);
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [{ paneId: 't1', started: NOW - 700_000, rollout: open.get('100') }],
            () => null
        );
        expect(finder.find([codex('t1', '/p', '2026-10-30T11-50-00-chat')])).toEqual([]);
    });

    it("reads which threads in Codex's registry are side threads", () => {
        const row = (id: string, source: string | null, thread_source: string | null) =>
            registryThread({ id, cwd: '/p', created: 1, updated: 2, archived: 0, source, thread_source });
        expect(row('chat', 'vscode', 'user').side).toBeUndefined();
        expect(row('helper', 'vscode', 'miyi-helper').side).toBeUndefined();
        expect(row('old', 'cli', null).side).toBeUndefined();
        expect(row('guardian', '{"subagent":{"other":"guardian"}}', null).side).toBe(true);
        expect(row('review', 'vscode', 'guardian_review').side).toBe(true);
    });

    it("ignores the reviewer's threads in Codex's registry when naming a resumed pane", () => {
        const dir = home();
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [{ paneId: 't1', started: NOW - 60_000, resumed: true }],
            () => [
                { id: 'chat', cwd: '/p', created: NOW - 86_400_000, updated: NOW - 1_000, archived: false },
                { id: 'guardian', cwd: '/p', created: NOW - 86_000_000, updated: NOW - 500, archived: false, side: true },
            ]
        );
        expect(finder.find([codex('t1', '/p')])).toEqual([{ paneId: 't1', sessionId: 'chat' }]);
    });
});

describe('parseCodexCommand', () => {
    it('reads the pane and resumed thread', () => {
        expect(parseCodexCommand('codex TERM=xterm HERDR_ENV=1 HERDR_PANE_ID=w2:pZ HOME=/u')).toEqual({ paneId: 'w2:pZ' });
        expect(parseCodexCommand('codex resume 01a18dc8-bc13-7761-8ba1-d864c3c68b4c HERDR_PANE_ID=w2:pZ')).toEqual({
            paneId: 'w2:pZ',
            resume: '01a18dc8-bc13-7761-8ba1-d864c3c68b4c',
        });
        expect(parseCodexCommand('codex app-server')).toBeNull();
        // Codex 0.165+'s shared daemon carries the environment of the pane that started it.
        const daemon = '/Users/u/.codex/packages/app-server-daemon/releases/0.166.0-aarch64-apple-darwin/bin/codex';
        expect(parseCodexCommand(`${daemon} app-server --listen unix:// --analytics-default-enabled --managed-daemon HERDR_PANE_ID=w1:a HOME=/u`)).toBeNull();
        expect(parseCodexCommand(`${daemon} app-server daemon pid-update-loop HC_TERMINAL_ID=t11 HOME=/u`)).toBeNull();
        expect(parseCodexCommand('codex fix the app-server HERDR_PANE_ID=w2:pZ')).toEqual({ paneId: 'w2:pZ' });
        expect(parseCodexCommand('codex resume HC_SCOPE=x HC_TERMINAL_ID=t11 HOME=/u')).toEqual({ paneId: 't11', resumed: true });
        expect(parseCodexCommand('codex resume --last HC_TERMINAL_ID=t11')).toEqual({ paneId: 't11', resumed: true });
        expect(parseCodexCommand('codex --no-daemon HC_TERMINAL_ID=t11')).toEqual({ paneId: 't11', noDaemon: true });
        expect(parseCodexCommand('codex FOO=--no-daemon HC_TERMINAL_ID=t11')).toEqual({ paneId: 't11' });
        expect(parseCodexCommand('codex CODEX_HOME=/u/work-codex HC_TERMINAL_ID=t11')).toEqual({ paneId: 't11', home: '/u/work-codex' });
    });
});

describe('a Codex whose home is not ~/.codex (Discord: leslie_luo)', () => {
    it('looks for its threads under CODEX_HOME and the homes pane Codexes use', () => {
        expect(codexHomes(os.homedir(), { CODEX_HOME: '/srv/ch' })).toEqual(expect.arrayContaining(['/srv/ch', path.join(os.homedir(), '.codex')]));
        expect(codexHomes(os.homedir(), { CODEX_HOME: '/srv/ch' })[0]).toBe('/srv/ch');
        noteCodexHomes([
            { paneId: 'a', started: NOW, home: '/srv/pane-home' },
            { paneId: 'b', started: NOW, rollout: '/srv/daemon-home/sessions/2026/10/30/rollout-x.jsonl' },
            { paneId: 'c', started: NOW, home: 'relative' },
        ]);
        const all = codexHomes(os.homedir(), {});
        expect(all).toEqual(expect.arrayContaining(['/srv/pane-home', '/srv/daemon-home']));
        expect(all).not.toContain(path.resolve('relative'));
        // Another home (a remote's, a test's) is only its own.
        expect(codexHomes('/elsewhere', { CODEX_HOME: '/srv/ch' })).toEqual(['/elsewhere/.codex']);
    });

    it('names the pane’s thread from a rollout in another Codex home', () => {
        const dir = home();
        const other = home();
        // The rollout helper writes under <dir>/.codex: that folder is the other Codex home.
        rollout(other, 'new', '/p', NOW - 1_000);
        const finder = new CodexSessionFinder(
            dir,
            () => NOW,
            () => [],
            () => null,
            undefined,
            () => [path.join(dir, '.codex'), path.join(other, '.codex')]
        );
        expect(finder.find([codex('w1:a', '/p')])).toEqual([{ paneId: 'w1:a', sessionId: 'new' }]);
    });

    it('takes an older Codex’s TUI (codex_cli_rs) for a TUI, and never an exec run', () => {
        const meta = (originator: string, source?: string) =>
            parseRolloutMeta(
                JSON.stringify({ type: 'session_meta', payload: { id: 'x', cwd: '/p', timestamp: new Date(NOW).toISOString(), originator, source } })
            );
        expect(meta('codex_cli_rs', 'cli')).toMatchObject({ tui: true, exec: false });
        expect(meta('codex_cli_rs', 'exec')).toMatchObject({ tui: false, exec: true });
        expect(meta('codex-tui', 'vscode')).toMatchObject({ tui: true, exec: false });
        expect(meta('miyi-helper')).toMatchObject({ tui: false });
    });
});

describe('parseLsofRollouts', () => {
    it('keeps the rollout each process has open', () => {
        const text = [
            'p101',
            'n/dev/ttys003',
            'n/Users/u/.codex/sessions/2026/10/21/rollout-2026-10-21T01-52-00-abc.jsonl',
            'p102',
            'n/Users/u/.codex/log/codex-tui.log',
            '',
        ].join('\n');
        expect(parseLsofRollouts(text)).toEqual(new Map([['101', '/Users/u/.codex/sessions/2026/10/21/rollout-2026-10-21T01-52-00-abc.jsonl']]));
    });

    it('keeps the newest when a process has two open', () => {
        const text = [
            'p101',
            'n/Users/u/.codex/sessions/2026/10/21/rollout-2026-10-21T09-00-00-new.jsonl',
            'n/Users/u/.codex/sessions/2026/10/21/rollout-2026-10-21T01-52-00-old.jsonl',
            '',
        ].join('\n');
        expect(parseLsofRollouts(text).get('101')).toBe('/Users/u/.codex/sessions/2026/10/21/rollout-2026-10-21T09-00-00-new.jsonl');
    });
});

describe('CodexSessionFinder noteLeft / leftSession (Discord: xy)', () => {
    it('keeps the left session claimed until a new rollout begins after /new', () => {
        const dir = home();
        let now = NOW;
        const oldPath = rollout(dir, 'old-1', '/p', now - 60_000);
        const finder = new CodexSessionFinder(
            dir,
            () => now,
            () => [{ paneId: 't1', started: now - 120_000, rollout: oldPath }],
            () => null
        );
        finder.noteLeft('t1', 'old-1', now);
        expect(finder.leftSession('t1', 'old-1')).toBe(true);
        expect(finder.leftSession('t1', 'other')).toBe(false);
        expect(finder.find([codex('t1', '/p')])).toEqual([]);
        expect(finder.leftSession('t1', 'old-1')).toBe(true);

        now += 5_000;
        rollout(dir, 'new-2', '/p', now);
        expect(finder.find([codex('t1', '/p')])).toEqual([{ paneId: 't1', sessionId: 'new-2' }]);
        expect(finder.leftSession('t1', 'old-1')).toBe(false);

        // Subsequent polls with proc.rollout still pointing to oldPath must NOT
        // snap t1 back to old-1 (Discord: 阿肥).
        for (let i = 0; i < 4; i++) {
            now += 100;
            expect(finder.find([codex('t1', '/p', 'new-2')])).toEqual([]);
        }

        // A second /new while oldPath stays open must not re-attach old-1 either.
        now += 1_000;
        finder.noteLeft('t1', 'new-2', now);
        expect(finder.find([codex('t1', '/p')])).toEqual([]);
        now += 5_000;
        rollout(dir, 'new-3', '/p', now);
        expect(finder.find([codex('t1', '/p')])).toEqual([{ paneId: 't1', sessionId: 'new-3' }]);
    });

    it('gives a woken `codex resume <id>` its thread when its banner was taken for /new (Discord: wawaa)', () => {
        const dir = home();
        let now = NOW;
        // The thread began hours before; the woken Codex has no rollout open (0.165+ daemon).
        rollout(dir, 'th-1', '/p', now - 8 * 3_600_000);
        const started = now;
        const finder = new CodexSessionFinder(
            dir,
            () => now,
            () => [{ paneId: 't1', started, resume: 'th-1' }],
            () => null
        );
        // Its first screen, banner over an empty composer, read as a new chat.
        now += 4_000;
        finder.noteLeft('t1', 'th-1', now);
        now += 1_000;
        expect(finder.find([codex('t1', '/p')])).toEqual([{ paneId: 't1', sessionId: 'th-1' }]);
        expect(finder.leftSession('t1', 'th-1')).toBe(false);
    });

    it('keeps a resumed Codex off its thread after a real /new later on', () => {
        const dir = home();
        let now = NOW;
        rollout(dir, 'th-1', '/p', now - 3_600_000);
        const started = now - 10 * 60_000;
        const finder = new CodexSessionFinder(
            dir,
            () => now,
            () => [{ paneId: 't1', started, resume: 'th-1' }],
            () => null
        );
        finder.noteLeft('t1', 'th-1', now);
        now += 1_000;
        expect(finder.find([codex('t1', '/p')])).toEqual([]);
        expect(finder.leftSession('t1', 'th-1')).toBe(true);
    });

    it('never oscillates between an open rollout and a newer unclaimed rollout in the same folder (Discord: 阿肥)', () => {
        const dir = home();
        let now = NOW;
        const oldPath = rollout(dir, 'old-1', '/p', now - 60_000);
        rollout(dir, 'other-2', '/p', now - 10_000);
        const finder = new CodexSessionFinder(
            dir,
            () => now,
            () => [{ paneId: 't1', started: now - 120_000, rollout: oldPath }],
            () => null
        );
        for (let i = 0; i < 6; i++) {
            now += 100;
            expect(finder.find([{ ...codex('t1', '/p', 'old-1'), agent_status: 'idle' }])).toEqual([]);
        }
    });

    it('keeps a new empty --no-daemon tab unbound while another client updates an older session (issue #373)', () => {
        const dir = home();
        let now = NOW;
        const otherId = '01a18dc8-bc13-7761-8ba1-d864c3c68b4d';
        const otherPath = rollout(dir, otherId, '/p', now - 11 * 3_600_000);
        fs.utimesSync(otherPath, new Date(now - 1_000), new Date(now - 1_000));
        const procs = parseCodexPs(
            `  501 ${lstart(now - 30_000)}     /opt/homebrew/bin/codex --no-daemon TERM=xterm HC_TERMINAL_ID=t1 HOME=/u\n`,
            new Map()
        );
        const finder = new CodexSessionFinder(
            dir,
            () => now,
            () => procs,
            () => [{ id: otherId, cwd: '/p', created: now - 11 * 3_600_000, updated: now - 1_000, archived: false }]
        );
        expect(finder.find([codex('t1', '/p')])).toEqual([]);

        now += 10_000;
        rollout(dir, 'own-new', '/p', now - 1_000);
        expect(finder.find([codex('t1', '/p')])).toEqual([{ paneId: 't1', sessionId: 'own-new' }]);
    });
});
