import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { HerdrService } from './index';
import type { HerdrSleep } from './sleep';

// Alma never closes a herdr chat by itself (postmortem/356). The old idle
// sweep closed every tab past the sixth in a workspace once it sat 3 hours
// without a write to its session file, so chats people read every day but
// hadn't typed into lately disappeared. These tests run what used to fire it
// — the 2-minute timer, a settings change, a restart, days going by — and
// check every chat is still there; idle ones only go to sleep, their tab kept.

const HOUR = 3_600_000;
const DAY = 24 * HOUR;

interface Chat {
    pane: string;
    tab: string;
    session: string;
    /** How long ago its session file was last written. */
    idleMs: number;
}

/** 14 chats in one workspace: from just used to untouched for 40 days, and ones only read, never typed into. */
function chats(): Chat[] {
    const ages = [0, 10 * 60_000, 2 * HOUR, 4 * HOUR, 9 * HOUR, 1 * DAY, 2 * DAY, 3 * DAY, 7 * DAY, 12 * DAY, 20 * DAY, 30 * DAY, 35 * DAY, 40 * DAY];
    return ages.map((idleMs, i) => ({ pane: `w1:p${i}`, tab: `w1:t${i}`, session: `00000000-0000-4000-8000-${String(i).padStart(12, '0')}`, idleMs }));
}

interface Fake {
    svc: HerdrService;
    calls: string[];
    /** Tabs herdr has now. */
    tabs: () => string[];
    slept: string[];
}

interface ServiceFixture {
    hub: HerdrService['hub'];
    archive: HerdrService['archive'];
    sleep: HerdrSleep;
    sweepArchive?: unknown;
    noteUse(snapshot: unknown): void;
    lastActive(pane: { pane_id: string }): number | null;
    waitsOnAnswer(paneId: string): Promise<boolean>;
    sleepPane(paneId: string): Promise<void>;
    callDirect(method: string, params: Record<string, unknown>): Promise<unknown>;
}

const tempDirs: string[] = [];

function dataDir(prefix: string): string {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
    tempDirs.push(dir);
    return dir;
}

function service(dataDir: string): HerdrService {
    const svc = new HerdrService({ dataDir });
    // These scenarios drive the sweeps and provide their own snapshots. The
    // real Hub must not poll a missing socket through 75 hours of fake time,
    // or keep polling when the next fake service represents an app restart.
    svc.hub.stop();
    return svc;
}

function fakeHerdr(dataDir: string, list: Chat[], startNow: number): Fake {
    const svc = service(dataDir);
    const s = svc as unknown as ServiceFixture;
    const open = new Map(list.map(c => [c.tab, c]));
    const calls: string[] = [];
    const slept: string[] = [];
    s.hub.currentSnapshot = () => ({
        workspaces: [{ workspace_id: 'w1', label: 'alma', cwd: '/code/alma' }],
        tabs: [...open.values()].map(c => ({ tab_id: c.tab, workspace_id: 'w1', label: '' })),
        panes: [...open.values()].map(c => ({
            pane_id: c.pane,
            tab_id: c.tab,
            workspace_id: 'w1',
            agent: 'claude',
            agent_status: 'idle',
            agent_session: { agent: 'claude', kind: 'id', value: c.session },
        })),
    });
    s.hub.kick = () => {};
    s.hub.isOnline = () => true;
    // Its session file's last write, as the clock stood when the fake started.
    s.lastActive = (p: { pane_id: string }) => {
        const c = list.find(x => x.pane === p.pane_id);
        return c ? startNow - c.idleMs : null;
    };
    s.waitsOnAnswer = async () => false;
    // Sleeping quits the agent and keeps the tab: record it, nothing closes.
    s.sleepPane = async (pane: string) => {
        slept.push(pane);
        s.sleep.add({
            pane_id: pane,
            tab_id: '',
            workspace_id: 'w1',
            agent: 'claude',
            agent_session: {},
            args: [],
            cwd: null,
            terminal_title: null,
            slept_at: Date.now(),
            asleep: true,
        });
    };
    const herdr = async (method: string, params: Record<string, unknown>) => {
        calls.push(method);
        if (method === 'tab.close' && typeof params.tab_id === 'string') open.delete(params.tab_id);
        return {};
    };
    svc.call = herdr as HerdrService['call'];
    s.callDirect = herdr;
    return { svc, calls, tabs: () => [...open.keys()], slept };
}

describe('HerdrService: no chat is archived by itself', () => {
    const session = process.env.ALMA_HERDR_SESSION;
    beforeEach(() => {
        // A herdr session that isn't there: nothing touches real agents.
        process.env.ALMA_HERDR_SESSION = `alma-no-archive-test-${process.pid}`;
        vi.useFakeTimers();
        vi.setSystemTime(new Date('2026-11-29T12:00:00Z'));
    });
    afterEach(() => {
        vi.useRealTimers();
        if (session === undefined) delete process.env.ALMA_HERDR_SESSION;
        else process.env.ALMA_HERDR_SESSION = session;
        while (tempDirs.length) fs.rmSync(tempDirs.pop()!, { recursive: true, force: true });
    });

    it('keeps every chat through the old triggers, restarts and more than a day', async () => {
        const dir = dataDir('herdr-no-archive-');
        // The settings file as the old app left it: auto-archive on, 6 tabs, 3 hours.
        fs.writeFileSync(
            path.join(dir, 'archived-tabs.json'),
            JSON.stringify({
                settings: { enabled: true, max_tabs: 6, idle_hours: 3, sleep_enabled: true, sleep_minutes: 30, reap_enabled: true, reap_minutes: 10 },
                chats: [],
            })
        );
        const list = chats();
        const before = list.map(c => c.tab).sort();
        let closes = 0;
        for (let run = 0; run < 3; run++) {
            // Alma (re)starts: a new service on the same data folder.
            const f = fakeHerdr(dir, list, Date.now());
            const s = f.svc as unknown as ServiceFixture;
            expect(s.sweepArchive).toBeUndefined();
            expect(s.archive.settings()).not.toHaveProperty('enabled');
            // Every minute for 25 hours: what the old 2-minute timer and the sleep sweep ran on.
            for (let minute = 0; minute < 25 * 60; minute += 30) {
                s.noteUse(s.hub.currentSnapshot());
                await f.svc.sweepSleep();
                await f.svc.restoreAutoArchived();
                await vi.advanceTimersByTimeAsync(30 * 60_000);
            }
            closes += f.calls.filter(m => m === 'tab.close' || m === 'workspace.close' || m === 'pane.close').length;
            expect(f.tabs().sort()).toEqual(before);
            expect(s.archive.count()).toBe(0);
            // Sleeping still brings the agents down: every chat idle past 30 minutes went to sleep the first run.
            if (run === 0) expect(f.slept.length).toBeGreaterThanOrEqual(list.length - 1);
        }
        expect(closes).toBe(0);
        const saved = JSON.parse(fs.readFileSync(path.join(dir, 'archived-tabs.json'), 'utf8'));
        expect(saved.chats).toEqual([]);
    });

    it('opens the chats the old sweep archived again, asleep, with no agent started', async () => {
        const dir = dataDir('herdr-restore-');
        const entry = (id: string, reason: 'auto' | 'manual', session: string, title: string, tab = '') => ({
            id,
            archived_at: Date.now() - DAY,
            reason,
            workspace_id: 'w1',
            workspace: 'alma',
            folder: '/code/alma',
            tab,
            title,
            agent: 'claude',
            session,
            cwd: '/code/alma',
            args: ['--model', 'opus'],
            last_active_at: Date.now() - 2 * DAY,
        });
        const alreadyOpen = chats()[0];
        fs.writeFileSync(
            path.join(dir, 'archived-tabs.json'),
            JSON.stringify({
                chats: [
                    entry('a1', 'auto', 'aaaaaaaa-0000-4000-8000-000000000001', 'iOS 端同步 omp 运行状态', 'herdr'),
                    // Only numbered by herdr: the new tab takes a new number.
                    entry('a2', 'auto', 'aaaaaaaa-0000-4000-8000-000000000002', '彻底根修终端无光标问题', '9'),
                    // Reopened by hand since: only its list entry goes.
                    entry('a3', 'auto', alreadyOpen.session, 'already open'),
                    entry('m1', 'manual', 'bbbbbbbb-0000-4000-8000-000000000001', 'archived by hand'),
                ],
            })
        );
        const svc = service(dir);
        const s = svc as unknown as ServiceFixture;
        const panes: Record<string, unknown>[] = [
            {
                pane_id: alreadyOpen.pane,
                tab_id: alreadyOpen.tab,
                workspace_id: 'w1',
                agent: 'claude',
                agent_status: 'idle',
                agent_session: { agent: 'claude', kind: 'id', value: alreadyOpen.session },
            },
        ];
        s.hub.currentSnapshot = () => ({
            workspaces: [{ workspace_id: 'w1', label: 'alma', cwd: '/code/alma' }],
            tabs: panes.map(p => ({ tab_id: p.tab_id, workspace_id: 'w1' })),
            panes,
        });
        s.hub.kick = () => {};
        s.hub.isOnline = () => true;
        const calls: { method: string; params: Record<string, unknown> }[] = [];
        let next = 10;
        s.callDirect = async (method: string, params: Record<string, unknown>) => {
            calls.push({ method, params });
            if (method === 'tab.create') {
                const n = next++;
                panes.push({ pane_id: `w1:p${n}`, tab_id: `w1:t${n}`, workspace_id: 'w1', agent: null, agent_status: null });
                return { tab: { tab_id: `w1:t${n}` }, root_pane: { pane_id: `w1:p${n}` } };
            }
            return {};
        };
        svc.call = (() => {
            throw new Error('restoring must not go through call (it wakes chats)');
        }) as HerdrService['call'];

        expect(await svc.restoreAutoArchived()).toBe(3);
        expect(calls.map(c => c.method)).toEqual(['tab.create', 'tab.rename', 'tab.create']);
        expect(calls[1].params).toEqual({ tab_id: 'w1:t10', label: 'herdr' });
        expect(calls.filter(c => c.method === 'tab.create').every(c => c.params.workspace_id === 'w1' && c.params.cwd === '/code/alma')).toBe(true);
        // Asleep on their sessions: the clients show them as the chats they were.
        const asleep = s.sleep.list();
        expect(asleep.map(e => [e.pane_id, e.agent_session.value, e.terminal_title, e.asleep, e.args])).toEqual([
            ['w1:p10', 'aaaaaaaa-0000-4000-8000-000000000001', 'iOS 端同步 omp 运行状态', true, ['--model', 'opus']],
            ['w1:p11', 'aaaaaaaa-0000-4000-8000-000000000002', '彻底根修终端无光标问题', true, ['--model', 'opus']],
        ]);
        expect(s.sleep.overlay('w1:p10', { agent: null }).overlay).toMatchObject({
            agent: 'claude',
            sleeping: true,
            terminal_title_stripped: 'iOS 端同步 omp 运行状态',
        });
        // What the user archived by hand stays archived.
        expect(svc.archive.list().map(c => c.id)).toEqual(['m1']);
        // Done once: nothing more to open.
        expect(await svc.restoreAutoArchived()).toBe(0);
        expect(calls).toHaveLength(3);
    });

    it("waits for herdr's panes before restoring, so no workspace is opened twice", async () => {
        const dir = dataDir('herdr-restore-wait-');
        fs.writeFileSync(
            path.join(dir, 'archived-tabs.json'),
            JSON.stringify({
                chats: [
                    {
                        id: 'a1',
                        archived_at: 1,
                        reason: 'auto',
                        workspace_id: 'w1',
                        workspace: 'alma',
                        agent: 'claude',
                        session: 's1',
                        cwd: '/code/alma',
                        args: [],
                    },
                ],
            })
        );
        const svc = service(dir);
        const s = svc as unknown as ServiceFixture;
        s.hub.currentSnapshot = () => ({ workspaces: [], tabs: [], panes: [] });
        s.hub.isOnline = () => true;
        s.callDirect = async (method: string) => {
            throw new Error(`unexpected ${method}`);
        };
        expect(await svc.restoreAutoArchived()).toBe(0);
        expect(svc.archive.count()).toBe(1);
    });
});
