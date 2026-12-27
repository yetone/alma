import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { chatSessionLeft } from './index';
import {
    heldPiSession,
    parseLsofFiles,
    PiSessionFinder,
    ompSessionAsPi,
    ompSessionDirName,
    ompTitle,
    piArgvResumeId,
    piArgvSession,
    piResumes,
    piScreenShowsNewSession,
    piSessionDirName,
    piSessionIn,
    piReportSeq,
    piSessionReport,
    piSessionTouchedSince,
} from './pi-session';

const A = '/work/app';
const B = '/work/other';
// omp resolves an absolute working directory before encoding it, including the drive on Windows.
const ompSessions = (home: string) => path.join(home, '.omp', 'agent', 'sessions', piSessionDirName(path.resolve(A)));

describe('pi sessions for herdr panes without the pi extension (Discord: oioio)', () => {
    let home: string;
    const sessions = (cwd: string) => path.join(home, '.pi', 'agent', 'sessions', `--${cwd.slice(1).replace(/\//g, '-')}--`);
    const write = (cwd: string, at: number, id: string, mtime = at) => {
        fs.mkdirSync(sessions(cwd), { recursive: true });
        const file = path.join(sessions(cwd), `${new Date(at).toISOString().replace(/:/g, '-').replace('.', '-')}_${id}.jsonl`);
        fs.writeFileSync(file, '{}\n');
        fs.utimesSync(file, mtime / 1000, mtime / 1000);
    };

    beforeEach(() => {
        home = fs.mkdtempSync(path.join(os.tmpdir(), 'pi-sess-'));
    });
    afterEach(() => fs.rmSync(home, { recursive: true, force: true }));

    it('names a pi pane by the session begun in its folder since Alma saw it', () => {
        const now = Date.parse('2026-11-01T03:00:00Z');
        write(A, now - 3_600_000, 'old-one', now - 3_600_000);
        write(A, now + 5_000, 'new-one');
        write(A, now - 7_200_000, 'older', now + 60_000);
        const finder = new PiSessionFinder(home);
        const panes = [
            { pane_id: 'p1', agent: 'pi', cwd: '/home', foreground_cwd: A },
            { pane_id: 'p2', agent: 'pi', cwd: A },
        ];
        // Two pis in the folder, both there before Alma looked: the one file
        // begun since may be either's (a /new), so it names neither. Given to
        // the first, an idle second one's chat showed the other's talk (X: @Orz_C).
        expect(finder.find(panes, now)).toEqual([]);
        expect(finder.find([panes[0]], now + 1_000)).toEqual([{ paneId: 'p1', sessionId: 'new-one', agent: 'pi' }]);
    });

    it('a pi alone in its folder gets the session written to last; named panes and other agents are left alone', () => {
        const now = Date.parse('2026-11-01T03:00:00Z');
        write(A, now - 7_200_000, 'resumed', now - 1_000);
        write(A, now - 3_600_000, 'stale', now - 3_600_000);
        write(B, now - 3_600_000, 'claimed', now);
        const finder = new PiSessionFinder(home);
        const panes = [
            { pane_id: 'p1', agent: 'pi', cwd: A, agent_session: null },
            { pane_id: 'p2', agent: 'pi', cwd: B, agent_session: { value: 'claimed' } },
            { pane_id: 'p3', agent: 'claude', cwd: A },
        ];
        expect(finder.find(panes, now)).toEqual([{ paneId: 'p1', sessionId: 'resumed', agent: 'pi' }]);
    });

    it("names an omp pane by the session omp began under ~/.omp, and tells herdr it is omp's", () => {
        const now = Date.parse('2026-11-01T03:00:00Z');
        write(A, now + 5_000, 'pis-own');
        const dir = ompSessions(home);
        fs.mkdirSync(dir, { recursive: true });
        fs.writeFileSync(path.join(dir, `${new Date(now + 3_000).toISOString().replace(/:/g, '-').replace('.', '-')}_omp-one.jsonl`), '{}\n');
        const finder = new PiSessionFinder(home);
        const panes = [
            { pane_id: 'p1', agent: 'omp', cwd: A },
            { pane_id: 'p2', agent: 'pi', cwd: A },
        ];
        expect(finder.find(panes, now)).toEqual([
            { paneId: 'p1', sessionId: 'omp-one', agent: 'omp' },
            { paneId: 'p2', sessionId: 'pis-own', agent: 'pi' },
        ]);
        expect(piSessionReport('p1', 'omp-one', 1, 'omp')).toMatchObject({ source: 'herdr:omp', agent: 'omp', agent_session_id: 'omp-one' });
    });

    it("an omp session goes to phones and the desktop as pi's, which they open as a chat", () => {
        const s = { agent: 'omp', kind: 'path', source: 'herdr:omp', value: '/h/.omp/agent/sessions/-a/x_1.jsonl' };
        expect(ompSessionAsPi(s)).toEqual({ ...s, agent: 'pi' });
        expect(ompSessionAsPi({ agent: 'pi', kind: 'path', value: 'x' })).toBeNull();
        expect(ompSessionAsPi({ agent: 'omp', kind: 'path', value: '' })).toBeNull();
        expect(ompSessionAsPi(null)).toBeNull();
    });

    it("doesn't give a pi that came up after Alma's first look its folder's last-written session (GitHub: alma-releases#568)", () => {
        const now = Date.parse('2026-11-01T03:00:00Z');
        write(A, now - 7_200_000, 'earlier', now - 3_600_000);
        const finder = new PiSessionFinder(home);
        expect(finder.find([], now)).toEqual([]);
        const panes = [{ pane_id: 'p1', agent: 'pi', cwd: A }];
        expect(finder.find(panes, now + 120_000)).toEqual([]);
        write(A, now + 130_000, 'its-own');
        expect(finder.find(panes, now + 140_000)).toEqual([{ paneId: 'p1', sessionId: 'its-own', agent: 'pi' }]);
    });

    it('gives each of two pis in a folder its own session, whichever speaks first (X: giluoo64514)', () => {
        const now = Date.parse('2026-11-01T03:00:00Z');
        const finder = new PiSessionFinder(home);
        expect(finder.find([], now)).toEqual([]);
        const first = { pane_id: 'p1', agent: 'pi', cwd: A };
        const second = { pane_id: 'p2', agent: 'pi', cwd: A };
        expect(finder.find([first], now + 10_000)).toEqual([]);
        expect(finder.find([first, second], now + 20_000)).toEqual([]);
        // The second pi, begun just before Alma saw it, is talked to first.
        write(A, now + 19_000, 'seconds', now + 30_000);
        expect(finder.find([first, second], now + 31_000)).toEqual([{ paneId: 'p2', sessionId: 'seconds', agent: 'pi' }]);
        // herdr gives it back as the pane's; the first pi speaks later.
        const named = { ...second, agent_session: { value: 'seconds' } };
        write(A, now + 9_000, 'firsts', now + 40_000);
        expect(finder.find([first, named], now + 41_000)).toEqual([{ paneId: 'p1', sessionId: 'firsts', agent: 'pi' }]);
        // Asked again with neither named, each keeps its own.
        expect(finder.find([first, second], now + 42_000)).toEqual([
            { paneId: 'p1', sessionId: 'firsts', agent: 'pi' },
            { paneId: 'p2', sessionId: 'seconds', agent: 'pi' },
        ]);
    });

    it('reads the session file a pi was run with (--session)', () => {
        expect(piArgvSession(['pi', '--session', 'C:\\Users\\u\\.pi\\agent\\sessions\\--C--x--\\2026-11-19T10-00-00-000Z_abc-1.jsonl'])).toMatchObject({ id: 'abc-1' });
        expect(piArgvSession(['pi', '--session=/h/.pi/agent/sessions/--a--/2026-11-19T10-00-00-000Z_abc-2.jsonl'])).toMatchObject({ id: 'abc-2' });
        expect(piArgvSession(['pi', '--session', '/tmp/mine.jsonl'])).toBeNull();
        expect(piArgvSession(['pi', '-c'])).toBeNull();
    });

    it("doesn't give a second omp in a folder the session herdr has for the first by its file (X: @Orz_C)", () => {
        const now = Date.parse('2026-11-01T03:00:00Z');
        const dir = ompSessions(home);
        const writeOmp = (at: number, id: string, mtime = at) => {
            fs.mkdirSync(dir, { recursive: true });
            const file = path.join(dir, `${new Date(at).toISOString().replace(/:/g, '-').replace('.', '-')}_${id}.jsonl`);
            fs.writeFileSync(file, '{}\n');
            fs.utimesSync(file, mtime / 1000, mtime / 1000);
            return file;
        };
        // p1's omp is in A, which herdr's omp extension named by its path.
        const a = writeOmp(now - 7_200_000, 'conv-a', now + 100_000);
        const finder = new PiSessionFinder(home);
        expect(finder.find([], now)).toEqual([]);
        const p1 = { pane_id: 'p1', agent: 'omp', cwd: A, agent_session: { value: a } };
        // p2's omp just came up, its extension not heard yet: it is not in A.
        expect(finder.find([p1, { pane_id: 'p2', agent: 'omp', cwd: A }], now + 120_000)).toEqual([]);
        // Nor when Alma came up after both.
        expect(new PiSessionFinder(home).find([p1, { pane_id: 'p2', agent: 'omp', cwd: A }], now + 120_000)).toEqual([]);
        writeOmp(now + 119_000, 'conv-c', now + 125_000);
        expect(finder.find([p1, { pane_id: 'p2', agent: 'omp', cwd: A }], now + 130_000)).toEqual([{ paneId: 'p2', sessionId: 'conv-c', agent: 'omp' }]);
    });

    for (const agent of ['pi', 'omp'] as const) {
        it(`doesn't give an idle second ${agent} in a folder the session the first began later and keeps writing (X: @Orz_C)`, () => {
            const now = Date.parse('2026-11-01T03:00:00Z');
            const dir = agent === 'omp' ? ompSessions(home) : sessions(A);
            const writeAt = (at: number, id: string, mtime: number) => {
                fs.mkdirSync(dir, { recursive: true });
                const file = path.join(dir, `${new Date(at).toISOString().replace(/:/g, '-').replace('.', '-')}_${id}.jsonl`);
                fs.appendFileSync(file, '{}\n');
                fs.utimesSync(file, mtime / 1000, mtime / 1000);
            };
            const finder = new PiSessionFinder(home);
            expect(finder.find([], now)).toEqual([]);
            // Pane 1's agent comes up, begins conv-a, and Alma names it.
            expect(finder.find([{ pane_id: 'p1', agent, cwd: A }], now + 10_000)).toEqual([]);
            writeAt(now + 9_000, 'conv-a', now + 20_000);
            expect(finder.find([{ pane_id: 'p1', agent, cwd: A }], now + 21_000)).toEqual([{ paneId: 'p1', sessionId: 'conv-a', agent }]);
            // From then on namePiSessions hands it in to be looked at again:
            // no session in the look, but conv-a is still its.
            const p1 = { pane_id: 'p1', agent, cwd: A, agent_session: null, alma_named: 'conv-a' };
            // Pane 2's agent comes up in the same folder and sits idle, writing nothing.
            const p2 = { pane_id: 'p2', agent, cwd: A };
            expect(finder.find([p2, p1], now + 100_000)).toEqual([{ paneId: 'p1', sessionId: 'conv-a', agent }]);
            // Pane 1 begins a new session (/new) and keeps writing it: none of
            // it is pane 2's, whichever pane is looked at first.
            for (let i = 0; i < 4; i++) {
                writeAt(now + 200_000, 'conv-b', now + 201_000 + i * 10_000);
                for (const panes of [
                    [p2, p1],
                    [p1, p2],
                ]) {
                    const found = finder.find(panes, now + 202_000 + i * 10_000);
                    expect(found.filter(f => f.paneId === 'p2')).toEqual([]);
                    expect(found.filter(f => f.paneId === 'p1').map(f => f.sessionId)).not.toContain('conv-b');
                }
            }
            // Nor, once Alma has named pane 1 but its session began within a
            // minute of pane 2 coming up, does pane 2 take it.
            const p3 = { pane_id: 'p3', agent, cwd: A };
            expect(finder.find([{ ...p1, alma_named: 'conv-b' }, p2, p3], now + 230_000).filter(f => f.paneId !== 'p1')).toEqual([]);
        });
    }

    it("numbers Alma's reports below the seqs of the agent's own extension, so its /new and /resume still reach herdr (X: @Orz_C)", () => {
        const seen = Date.parse('2026-11-01T03:00:00Z');
        // herdr's pi and omp extensions start at Date.now() * 1000 when they load,
        // at most a minute before Alma sees the pane.
        const extensionStart = (seen - 30_000) * 1000;
        const first = piReportSeq(seen);
        expect(first).toBeLessThan(extensionStart);
        expect(first).toBeGreaterThan(0);
        const again = piReportSeq(seen, first);
        expect(again).toBeGreaterThan(first);
        expect(again).toBeLessThan(extensionStart);
    });

    it('names nothing without pi session files', () => {
        expect(new PiSessionFinder(home).find([{ pane_id: 'p1', agent: 'pi', cwd: A }])).toEqual([]);
    });

    it('reports a session herdr takes: herdr:pi needs a session_start reason that may replace one', () => {
        // herdr drops a herdr:pi report without session_start_source (still answering ok),
        // and lets one replace an earlier session only for new, resume or fork.
        const report = piSessionReport('w1:p1', 'abc', 7);
        expect(report).toMatchObject({ pane_id: 'w1:p1', source: 'herdr:pi', agent: 'pi', agent_session_id: 'abc', seq: 7 });
        expect(['new', 'resume', 'fork']).toContain(report.session_start_source);
    });

    it('a pi run anew is guessed only into a session written to since it began', () => {
        const now = Date.parse('2026-11-01T03:00:00Z');
        write(A, now - 3_600_000, 'old-one', now - 30_000);
        expect(piSessionIn(home, A, now - 60_000, new Set(), true)).toBe('old-one');
        expect(piSessionIn(home, A, now - 60_000, new Set(), true, now)).toBeNull();
        write(A, now - 3_600_000, 'old-one', now + 5_000); // /resume, then a message
        expect(piSessionIn(home, A, now - 60_000, new Set(), true, now)).toBe('old-one');
        expect(piSessionTouchedSince(home, A, 'old-one', now)).toBe(true);
        expect(piSessionTouchedSince(home, A, 'old-one', now + 10_000)).toBe(false);
        expect(piSessionTouchedSince(home, A, 'gone', 0)).toBe(false);
    });

    it('knows a pi run to resume a session by its arguments', () => {
        expect(piResumes(['pi'])).toBe(false);
        expect(piResumes(['node', '/usr/local/bin/pi', '--model', 'x'])).toBe(false);
        expect(piResumes(['pi', '-c'])).toBe(true);
        expect(piResumes(['pi', '--resume'])).toBe(true);
        expect(piResumes(['pi', '--session=abc'])).toBe(true);
        expect(piResumes(['pi', '--fork', 'abc'])).toBe(true);
        expect(piResumes(['omp', '--restore', '01a27da7-8bd8-7048-883c-89e0fe3bbeb0'])).toBe(true);
        expect(piResumes(undefined)).toBe(false);
    });

    it('reads explicit session IDs from --resume, --restore, --session-id, and --session', () => {
        const uuid = '01a27da7-8bd8-7048-883c-89e0fe3bbeb0';
        expect(piArgvResumeId('omp', ['bun', '/u/.bun/bin/omp', '--thinking', 'xhigh', '--resume', uuid])).toBe(uuid);
        expect(piArgvResumeId('omp', ['omp', `--resume=${uuid}`])).toBe(uuid);
        expect(piArgvResumeId('omp', ['omp', '-r', uuid])).toBe(uuid);
        expect(piArgvResumeId('omp', ['omp', '--restore', uuid])).toBe(uuid);
        expect(piArgvResumeId('omp', ['omp', '--session-id', uuid])).toBe(uuid);
        expect(piArgvResumeId('omp', ['omp', '--resume'])).toBeNull();
        expect(piArgvResumeId('omp', ['omp', '--resume', '--thinking', 'high'])).toBeNull();
        expect(piArgvResumeId('omp', ['omp', '--resume', 'short-prefix'])).toBeNull();
        expect(piArgvResumeId('pi', ['pi', '--resume', uuid])).toBeNull();
        expect(piArgvResumeId('pi', ['pi', '--session-id', uuid])).toBe(uuid);
    });
});

describe('a chat stream starts over when its pane leaves the session it follows', () => {
    it('for another session, any agent', () => {
        expect(chatSessionLeft('claude', 'a', 'b', true)).toBe(true);
        expect(chatSessionLeft('pi', 'a', 'a', true)).toBe(false);
    });

    it('for none only when pi: a pi run anew has no session until its first message', () => {
        expect(chatSessionLeft('pi', 'a', null, true)).toBe(true);
        expect(chatSessionLeft('pi', 'a', null, false)).toBe(false);
        expect(chatSessionLeft('claude', 'a', null, true)).toBe(false);
        expect(chatSessionLeft('codex', 'a', null, true)).toBe(false);
    });
});

describe("a pi's screen after /new (Discord: heliar0352)", () => {
    const rule = '─'.repeat(40);
    it('shows a new session nothing has been said in', () => {
        expect(piScreenShowsNewSession(` v1.5.0\n\n ✓ New session started\n\n model · ~/app\n${rule}\n> \n${rule}\n`)).toBe(true);
        expect(piScreenShowsNewSession(` ✓ New session started\n\n> \n ~/app\n 0.0%\n`)).toBe(true);
    });
    it('not once it is talked to, nor without /new', () => {
        expect(piScreenShowsNewSession(` ✓ New session started\n\n hi\n\n Hello! How can I help?\n Ask away.\n${rule}\n> \n${rule}\n`)).toBe(false);
        expect(piScreenShowsNewSession(` v1.5.0\n\n model · ~/app\n${rule}\n> \n${rule}\n`)).toBe(false);
    });
});

describe("omp's (oh-my-pi's) session folders, named as its session-paths.ts names them", () => {
    it('home-relative, temp-relative (looked at first) and absolute', () => {
        expect(ompSessionDirName('/Users/me/.cache/omp-probe', '/Users/me', '/private/var/T')).toBe('-.cache-omp-probe');
        expect(ompSessionDirName('/Users/me/work/alma', '/Users/me', '/private/var/T')).toBe('-work-alma');
        expect(ompSessionDirName('/Users/me', '/Users/me', '/private/var/T')).toBe('-');
        expect(ompSessionDirName('/Users/me/tmp/x', '/Users/me', '/Users/me/tmp')).toBe('-tmp-x');
        expect(ompSessionDirName('/private/var/T', '/Users/me', '/private/var/T')).toBe('-tmp');
        expect(ompSessionDirName('/work/app', '/Users/me', '/private/var/T')).toBe('--work-app--');
        expect(ompSessionDirName('/Users/meow/x', '/Users/me', '/private/var/T')).toBe('--Users-meow-x--');
    });

    it("an omp's session is found in its own folder under ~/.omp, never in pi's", () => {
        const home = fs.mkdtempSync(path.join(os.tmpdir(), 'omp-sess-'));
        try {
            const at = Date.parse('2026-11-15T03:53:28.724Z');
            const name = '2026-11-15T03-53-28-724Z_01a1dd56-b194-77fb-b7bb-a033d7a19258.jsonl';
            const dir = ompSessions(home);
            fs.mkdirSync(dir, { recursive: true });
            fs.writeFileSync(path.join(dir, name), '{}\n');
            expect(piSessionIn(home, A, at - 1_000, new Set(), true, -Infinity, 'omp')).toBe('01a1dd56-b194-77fb-b7bb-a033d7a19258');
            expect(piSessionIn(home, A, at - 1_000, new Set(), true)).toBeNull();
            expect(piSessionTouchedSince(home, A, '01a1dd56-b194-77fb-b7bb-a033d7a19258', at - 1_000, 'omp')).toBe(true);
        } finally {
            fs.rmSync(home, { recursive: true, force: true });
        }
    });
});

describe("omp's terminal title in pi's words", () => {
    it('reads a folder as only the agent and a session name as the topic', () => {
        expect(ompTitle('π > alma', '/Users/me/alma')).toBe('π - alma');
        expect(ompTitle('π ⠋ alma', '/Users/me/alma/')).toBe('π - alma');
        expect(ompTitle('π ! Fix the login bug', '/Users/me/alma')).toBe('Fix the login bug');
        expect(ompTitle('π: Fix it', '/x')).toBe('Fix it');
        expect(ompTitle('π >', '/x')).toBe('π');
        expect(ompTitle('π', '/x')).toBe('π');
        expect(ompTitle('omp', '/x')).toBe('π');
        expect(ompTitle('Fix it · #12', '/x')).toBeNull();
        expect(ompTitle('zsh', '/x')).toBeNull();
    });
});

describe('heldPiSession', () => {
    const home = '/h';
    it('takes the session file the agent holds, not a subagent beside it', () => {
        const files = [
            '/h/.omp/agent/sessions/-x/2026-11-25T09-06-08-901Z_01a211f4-8b85-720d-abe3-3fe191c93f32/sub_01a2aaaa-0000-0000-0000-000000000000.jsonl',
            '/dev/ttys004',
            '/h/.omp/agent/sessions/-x/2026-11-25T09-06-08-901Z_01a211f4-8b85-720d-abe3-3fe191c93f32.jsonl',
        ];
        expect(heldPiSession(files, home)).toEqual({ id: '01a211f4-8b85-720d-abe3-3fe191c93f32', file: files[2] });
    });
    it('none outside the sessions roots', () => {
        expect(heldPiSession(['/tmp/x/2026_01a211f4-8b85-720d-abe3-3fe191c93f32.jsonl'], home)).toBeNull();
    });
    it('reads lsof -Fpn', () => {
        const m = parseLsofFiles('p70079\nfcwd\nn/Users/y\nf23\nn/h/.omp/a.jsonl\np80\nn/dev/null\n');
        expect(m.get(70079)).toEqual(['/Users/y', '/h/.omp/a.jsonl']);
        expect(m.get(80)).toEqual(['/dev/null']);
    });
});
