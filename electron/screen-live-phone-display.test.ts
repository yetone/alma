import { EventEmitter } from 'node:events';
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { WebSocket } from 'ws';

// "Fit to phone screen" through a whole /ws/screen session: the phone asks,
// the video moves to the display at its shape on the same connection, and
// the display goes again (turned off, the phone gone, another phone). The
// native bridge and the Mac are fakes; the rest is screen-live itself.

const realPlatform = process.platform;
const h = vi.hoisted(() => {
    Object.defineProperty(process, 'platform', { value: 'darwin' });
    const mac = { id: 1, label: 'Built-in Display', internal: true, bounds: { x: 0, y: 0, width: 1512, height: 982 }, scaleFactor: 2 };
    const state = {
        displays: [mac] as Array<typeof mac>,
        vdFail: '' as string,
        vdCalls: [] as string[],
        vdGone: null as null | (() => void),
        vdBack: null as null | (() => void),
        sessions: [] as Array<{ opts: Record<string, any>; updates: Record<string, unknown>[]; closed: boolean }>,
        // What the helper's focusWindow answers (a window chosen on the phone).
        focus: null as null | Promise<unknown>,
        focusCalls: [] as number[],
        windows: null as null | Array<Record<string, unknown>>,
        closed: [] as number[],
        closeError: null as null | Error,
        movedOnto: [] as string[],
        moveResult: undefined as undefined | boolean | ((wid: number) => Promise<boolean> | boolean),
        fitted: [] as string[],
    };
    return { mac, state };
});

vi.mock('./headless/electron-shim', () => ({
    desktopCapturer: { getSources: async () => [{ id: 'screen:1:0', display_id: '1' }] },
    powerSaveBlocker: { start: () => 1, isStarted: () => false, stop() {} },
    screen: { getAllDisplays: () => h.state.displays, getPrimaryDisplay: () => h.mac },
    systemPreferences: { getMediaAccessStatus: () => 'granted' },
}));

vi.mock('./iab-rtc-bridge', () => ({
    iabRtcBridge: {
        available: true,
        videoCodecs: ['video/H264'],
        motion: false,
        virtualDisplays: true,
        onVirtualDisplays(gone: () => void, back: () => void) {
            h.state.vdGone = gone;
            h.state.vdBack = back;
            return () => undefined;
        },
        moveWindowOnto(key: string, wid: number) {
            h.state.movedOnto.push(`${key.replace(/\d+/, 'N')} ${wid}`);
            const r = h.state.moveResult;
            if (typeof r === 'function') return r(wid);
            if (typeof r === 'boolean') return Promise.resolve(r);
            return undefined;
        },
        async virtualDisplay(key: string, w: number, hh: number) {
            h.state.vdCalls.push(`${key.replace(/\d+/, 'N')} ${w}x${hh}`);
            if (w === 0) return null;
            if (h.state.vdFail) throw new Error(h.state.vdFail);
            // Turned: the bridge's new display (macOS fixes a display's shape).
            if (w > hh) return { id: 78, x: 1512, y: 982, width: 1704, height: 786, scale: 2 };
            return { id: 77, x: 1512, y: -1704, width: 786, height: 1704, scale: 2 };
        },
        async createSession(opts: Record<string, any>) {
            const rec = { opts, updates: [] as Record<string, unknown>[], closed: false };
            h.state.sessions.push(rec);
            return {
                id: `s${h.state.sessions.length}`,
                sendFrame() {},
                answer() {},
                addIce() {},
                update: (l: Record<string, unknown>) => rec.updates.push(l),
                close: () => {
                    rec.closed = true;
                },
            };
        },
    },
}));

vi.mock('./tools/computerUseManager', () => {
    class ComputerUseError extends Error {}
    const computerUseManager = new Proxy(
        {},
        {
            get: (_t, prop) => {
                if (prop === 'isAvailable') return () => true;
                if (prop === 'sessionState') return async () => ({ locked: false });
                if (prop === 'focusWindow')
                    return (id: number) => {
                        h.state.focusCalls.push(id);
                        return h.state.focus ?? Promise.resolve({});
                    };
                if (prop === 'screenWindows')
                    return async () => {
                        if (h.state.windows) return { windows: h.state.windows };
                        throw new Error('no helper in tests');
                    };
                if (prop === 'fitWindow')
                    return async (id: number, w: number, hh: number) => {
                        h.state.fitted.push(`${id} ${w}x${hh}`);
                        return { before: { x: 0, y: 25, width: 1200, height: 800 }, frame: { x: 0, y: 25, width: w, height: hh } };
                    };
                if (prop === 'closeWindow')
                    return async (id: number) => {
                        h.state.closed.push(id);
                        if (h.state.closeError) throw h.state.closeError;
                        return { ok: true };
                    };
                return async () => {
                    throw new Error('no helper in tests');
                };
            },
        }
    );
    return { computerUseManager, ComputerUseError, isRetryableComputerUseError: () => false };
});
vi.mock('./system-clipboard', () => ({
    clipboardIsTransient: () => false,
    readClipboardText: async () => '',
    writeClipboardText: async () => undefined,
}));
vi.mock('./screenLockSetting', () => ({ readScreenLockSetting: () => ({ enabled: false }) }));
vi.mock('./pip/computerUseActivityClock', () => ({ msSinceLastComputerUseAction: () => 1e9 }));

const { attachScreenLiveSocket, phoneDisplays, PHONE_SILENT_MS, FIT_FIRST_WAIT_MS } = await import('./screen-live');
const { PHONE_DISPLAY_RELEASE_MS, parseFitParam } = await import('./screen-phone-display');

class FakeWs extends EventEmitter {
    readonly OPEN = 1;
    readyState = 1;
    bufferedAmount = 0;
    out: Record<string, any>[] = [];
    terminated = false;
    send(data: string) {
        this.out.push(JSON.parse(data));
    }
    terminate() {
        this.terminated = true;
        this.readyState = 3;
        this.emit('close');
    }
    phone(m: Record<string, unknown>) {
        this.emit('message', Buffer.from(JSON.stringify(m)));
    }
    statuses() {
        return this.out.filter(m => m.type === 'status');
    }
    lastStatus() {
        return this.statuses().at(-1)!;
    }
}

const settle = async () => {
    for (let i = 0; i < 20; i++) await new Promise(r => setImmediate(r));
};

/** A phone watching the Mac's display (or one window) over a connected native video. */
async function connected(options: { windowId?: number; bin?: boolean } = {}) {
    const ws = new FakeWs();
    attachScreenLiveSocket(ws as unknown as WebSocket, options);
    ws.phone({ type: 'rtc_start', view: { w: 1179, h: 2556 } });
    await settle();
    const s = h.state.sessions.at(-1)!;
    s.opts.handlers.onSource('display', 2560, 1662, false, true);
    s.opts.handlers.onState('connected');
    await settle();
    return { ws, s };
}

beforeEach(() => {
    h.state.displays = [h.mac];
    h.state.vdFail = '';
    h.state.vdCalls = [];
    h.state.sessions = [];
    h.state.focus = null;
    h.state.focusCalls = [];
    h.state.windows = null;
    h.state.closed = [];
    h.state.closeError = null;
    h.state.movedOnto = [];
    h.state.moveResult = undefined;
});

afterEach(async () => {
    await phoneDisplays.hideAll();
});

afterAll(() => {
    Object.defineProperty(process, 'platform', { value: realPlatform });
});

describe('Fit to phone screen (screen-live)', () => {
    it('moves the video to the phone display and back on the same connection', async () => {
        const { ws, s } = await connected();
        expect(ws.lastStatus()).toMatchObject({ phoneDisplay: false, displayId: 1 });

        ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        // The Mac's list has it now too: it is not one to pick.
        h.state.displays = [h.mac, { ...h.mac, id: 77, label: 'Alma Phone', internal: false }];
        expect(ws.lastStatus()).toMatchObject({ phoneDisplay: true, displayId: 77, width: 786, height: 1704, scale: 2 });
        expect(ws.lastStatus().phoneDisplayError).toBeUndefined();
        expect(s.updates.at(-1)).toMatchObject({ display: 77 });
        expect(h.state.sessions).toHaveLength(1);
        expect(s.closed).toBe(false);

        // The same size again (the phone re-sends it): nothing moves.
        const moved = s.updates.length;
        ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        expect(s.updates.length).toBe(moved);

        ws.phone({ type: 'phone_display' });
        await settle();
        h.state.displays = [h.mac];
        expect(s.updates.at(-1)).toMatchObject({ display: 1 });
        expect(h.state.vdCalls).toEqual(['screen-N 393x852', 'screen-N 393x852', 'screen-N 0x0']);
        expect(ws.lastStatus()).toMatchObject({ phoneDisplay: false, displayId: 1, width: 1512, height: 982 });
        expect(ws.lastStatus().displays.map((d: { id: number }) => d.id)).toEqual([1]);
        expect(h.state.sessions).toHaveLength(1);
        expect(phoneDisplays.current).toBeNull();
        ws.emit('close');
    });

    it('a socket opened with ?fit= opens on the phone display: no status or picture of the Mac display first', async () => {
        let made!: () => void;
        const slow = new Promise<void>(r => (made = r));
        const real = phoneDisplays.show.bind(phoneDisplays);
        const show = vi.spyOn(phoneDisplays, 'show').mockImplementation(async (...a) => {
            await slow;
            return real(...a);
        });
        try {
            const ws = new FakeWs();
            attachScreenLiveSocket(ws as unknown as WebSocket, { fit: { w: 393, h: 852 } });
            ws.phone({ type: 'rtc_start', view: { w: 1179, h: 2556 } });
            await settle();
            // Still making it: nothing said of the Mac's display, no video yet.
            expect(ws.statuses()).toHaveLength(0);
            expect(h.state.sessions).toHaveLength(0);
            made();
            await settle();
            h.state.displays = [h.mac, { ...h.mac, id: 77, label: 'Alma Phone', internal: false }];
            expect(ws.statuses()[0]).toMatchObject({ phoneDisplay: true, displayId: 77, width: 786, height: 1704 });
            expect(h.state.sessions).toHaveLength(1);
            // The phone's own ask after the status: the same display, nothing moves.
            const s = h.state.sessions[0];
            const moved = s.updates.length;
            ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
            await settle();
            expect(s.updates.length).toBe(moved);
            expect(ws.lastStatus()).toMatchObject({ phoneDisplay: true, displayId: 77 });
            ws.emit('close');
        } finally {
            show.mockRestore();
        }
    });

    it('a ?fit= display that takes too long: the Mac display shows meanwhile', async () => {
        vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
        const show = vi.spyOn(phoneDisplays, 'show').mockImplementation(() => new Promise(() => undefined));
        try {
            const ws = new FakeWs();
            attachScreenLiveSocket(ws as unknown as WebSocket, { fit: { w: 393, h: 852 } });
            await settle();
            expect(ws.statuses()).toHaveLength(0);
            await vi.advanceTimersByTimeAsync(FIT_FIRST_WAIT_MS);
            await settle();
            expect(ws.lastStatus()).toMatchObject({ phoneDisplay: false, displayId: 1 });
            ws.emit('close');
        } finally {
            show.mockRestore();
            vi.useRealTimers();
        }
    });

    it('reads ?fit= sizes', () => {
        expect(parseFitParam('393x852')).toEqual({ w: 393, h: 852 });
        expect(parseFitParam('393.5x852')).toMatchObject({ w: 394 });
        expect(parseFitParam(null)).toBeUndefined();
        expect(parseFitParam('x852')).toBeUndefined();
        expect(parseFitParam('0x0')).toBeUndefined();
    });

    it('brings an app chosen in the dock onto the phone display, and leaves it be on the Mac display', async () => {
        const { ws } = await connected();
        // The Mac's own display: the window comes forward where it is.
        ws.phone({ type: 'focus_window', id: 41 });
        await settle();
        expect(h.state.movedOnto).toEqual([]);

        ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        ws.phone({ type: 'focus_window', id: 42 });
        await settle();
        expect(h.state.movedOnto).toEqual(['screen-N 42']);
        ws.emit('close');
        await settle();
    });

    it('re-focuses a window after moving it onto the phone display, and skips stale switches', async () => {
        const { ws } = await connected();
        ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();

        // Already on the phone display (moved=false): focused once.
        h.state.moveResult = false;
        ws.phone({ type: 'focus_window', id: 41 });
        await settle();
        expect(h.state.focusCalls).toEqual([41]);

        // Moved from the Mac's display (moved=true): focused before and re-raised after.
        h.state.focusCalls = [];
        h.state.moveResult = true;
        ws.phone({ type: 'focus_window', id: 42 });
        await settle();
        expect(h.state.focusCalls).toEqual([42, 42]);

        // Rapid switch 51 -> 52 while 51's move is still in flight: 51 must not re-raise over 52.
        h.state.focusCalls = [];
        let finish51!: (moved: boolean) => void;
        h.state.moveResult = (wid: number) => (wid === 51 ? new Promise<boolean>(r => (finish51 = r)) : Promise.resolve(true));
        ws.phone({ type: 'focus_window', id: 51 });
        await settle();
        ws.phone({ type: 'focus_window', id: 52 });
        await settle();
        finish51(true);
        await settle();
        expect(h.state.focusCalls).toEqual([51, 52, 52]);

        ws.emit('close');
        await settle();
    });

    it('invalidates light window dedup on focus_window and honors fresh polls', async () => {
        h.state.windows = [
            { id: 10, pid: 1, app: 'magpie', title: 'magpie', width: 800, height: 600, displayId: 1, focused: true },
            { id: 20, pid: 2, app: 'Alma', title: 'Alma', width: 800, height: 600, displayId: 1 },
        ];
        const { ws } = await connected({ bin: true });
        ws.phone({ type: 'windows', light: true, icons: false });
        await settle();
        ws.phone({ type: 'windows', light: true, icons: false });
        await settle();
        const winMsgs = () => ws.out.filter(m => m.type === 'windows');
        expect(winMsgs().at(-1)).toMatchObject({ light: true, unchanged: true });

        // Fresh poll bypasses dedup even when nothing changed.
        ws.phone({ type: 'windows', light: true, icons: false, fresh: true });
        await settle();
        expect(winMsgs().at(-1)?.unchanged).toBeUndefined();
        expect(winMsgs().at(-1)?.windows?.map((w: { id: number }) => w.id)).toEqual([10, 20]);

        // focus_window leaves the Mac order unchanged: server pushes the real list, not unchanged:true.
        const before = winMsgs().length;
        ws.phone({ type: 'focus_window', id: 20 });
        await settle();
        const afterFocus = winMsgs().slice(before);
        expect(afterFocus.length).toBeGreaterThanOrEqual(1);
        expect(afterFocus.at(-1)?.unchanged).toBeUndefined();
        expect(afterFocus.at(-1)?.windows?.map((w: { id: number }) => w.id)).toEqual([10, 20]);

        ws.emit('close');
        await settle();
    });

    it('brings the previous window onto the phone display and re-focuses it', async () => {
        h.state.windows = [
            { id: 10, pid: 1, app: 'magpie', title: 'magpie', width: 800, height: 600, displayId: 77, focused: true },
            { id: 20, pid: 2, app: 'Alma', title: 'Alma', width: 800, height: 600, displayId: 1 },
        ];
        h.state.moveResult = true;
        const { ws } = await connected();
        ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        ws.phone({ type: 'focus_previous' });
        await settle();
        expect(h.state.movedOnto).toEqual(['screen-N 20']);
        expect(h.state.focusCalls).toEqual([20, 20]);
        ws.emit('close');
        await settle();
    });

    it('follows the phone turning onto the display the bridge made for it', async () => {
        const { ws, s } = await connected();
        ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        ws.phone({ type: 'phone_display', size: { w: 852, h: 393 } });
        await settle();
        expect(ws.lastStatus()).toMatchObject({ phoneDisplay: true, displayId: 78, width: 1704, height: 786 });
        expect(s.updates.at(-1)).toMatchObject({ display: 78 });
        expect(h.state.sessions).toHaveLength(1);
        // The old one is not a display to pick, even while macOS still lists it.
        expect(phoneDisplays.wasPhoneDisplay({ id: 77 })).toBe(true);
        ws.phone({ type: 'leave' });
        ws.emit('close');
        await settle();
        expect(phoneDisplays.current).toBeNull();
    });

    it('takes the display away immediately on explicit leave, and keeps it warm on an unplanned drop', async () => {
        const { ws } = await connected();
        ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        expect(phoneDisplays.current?.id).toBe(77);
        // Unplanned drop (app suspended, brief network reset): display stays warm for reconnect.
        ws.emit('close');
        await settle();
        expect(phoneDisplays.current?.id).toBe(77);
        expect(h.state.vdCalls).toEqual(['screen-N 393x852']);

        // Reconnecting phone reuses the warm display immediately without marking the old one "lost".
        const again = await connected();
        again.ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        expect(phoneDisplays.current?.id).toBe(77);
        expect(ws.lastStatus().phoneDisplayError).toBeUndefined();

        // Explicit Disconnect (`leave`): removed at once.
        again.ws.phone({ type: 'leave' });
        again.ws.emit('close');
        await settle();
        expect(h.state.vdCalls.at(-1)).toBe('screen-N 0x0');
        expect(phoneDisplays.current).toBeNull();
    });

    // X: @WeekitAlex, 2026-12-09: the phone app killed (or left) mid-session,
    // the Mac kept the display for minutes, its Dock and a browser's window
    // on it, out of sight, until Alma was quit.
    describe('a phone that goes away without saying so', () => {
        const fake = () => vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
        afterEach(() => {
            vi.useRealTimers();
        });

        it('a dropped socket keeps the display only a few seconds when no phone comes back', async () => {
            expect(PHONE_DISPLAY_RELEASE_MS).toBeLessThanOrEqual(10_000);
            fake();
            const { ws } = await connected();
            ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
            await settle();
            expect(phoneDisplays.current?.id).toBe(77);

            // Killed: the socket closes with no `leave`.
            ws.emit('close');
            await settle();
            expect(phoneDisplays.current?.id).toBe(77);
            await vi.advanceTimersByTimeAsync(PHONE_DISPLAY_RELEASE_MS + 100);
            await settle();
            expect(phoneDisplays.current).toBeNull();
            expect(h.state.vdCalls).toEqual(['screen-N 393x852', 'screen-N 0x0']);
        });

        it('a phone that reported and then fell silent is taken for gone: its display goes at once', async () => {
            fake();
            const { ws, s } = await connected();
            ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
            await settle();
            ws.phone({ type: 'viewer_stats', mode: 'video', fps: 30, frames: 120, freezes: 0, worstFreezeMs: 0 });
            // Still talking: nothing ends.
            for (let i = 0; i < 6; i++) {
                await vi.advanceTimersByTimeAsync(5_000);
                ws.phone({ type: 'viewer_stats', mode: 'video', fps: 30, frames: 120 + i, freezes: 0, worstFreezeMs: 0 });
            }
            await settle();
            expect(ws.terminated).toBe(false);
            expect(phoneDisplays.current?.id).toBe(77);

            // Frozen in the background, or killed with the socket left open behind the relay.
            await vi.advanceTimersByTimeAsync(PHONE_SILENT_MS + 2_000);
            await settle();
            expect(ws.terminated).toBe(true);
            expect(s.closed).toBe(true);
            expect(phoneDisplays.current).toBeNull();
            expect(h.state.vdCalls.at(-1)).toBe('screen-N 0x0');
            // No pulses to a phone that is gone.
            const sent = ws.out.length;
            await vi.advanceTimersByTimeAsync(5_000);
            expect(ws.out.length).toBe(sent);
        });

        it("the phone's own lines about its picture reach this log, plain and capped", async () => {
            fake();
            const { ws } = await connected();
            const log = vi.spyOn(console, 'log').mockImplementation(() => {});
            try {
                ws.phone({ type: 'viewer_log', line: 'picture frozen 6.0s (quiet, video); reconnecting\nx' });
                ws.phone({ type: 'viewer_log', line: 'y'.repeat(300) });
                for (let i = 0; i < 30; i++) ws.phone({ type: 'viewer_log', line: `spam ${i}` });
                await settle();
                const lines = log.mock.calls.map((c) => String(c[0])).filter((l) => l.startsWith('[screen-live] phone: '));
                expect(lines[0]).toBe('[screen-live] phone: picture frozen 6.0s (quiet, video); reconnecting x');
                expect(lines[1]).toBe(`[screen-live] phone: ${'y'.repeat(240)}`);
                expect(lines).toHaveLength(20);
                expect(lines.at(-1)).toBe('[screen-live] phone: spam 17');
                await vi.advanceTimersByTimeAsync(60_000);
                ws.phone({ type: 'viewer_log', line: 'next minute' });
                await settle();
                expect(log.mock.calls.map((c) => String(c[0]))).toContain('[screen-live] phone: next minute');
                expect(ws.out.some((m) => m.type === 'input_ack')).toBe(false);
            } finally {
                log.mockRestore();
            }
        });

        it('a viewer that never reports (an older one) is not cut off for being quiet', async () => {
            fake();
            const { ws } = await connected();
            ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
            await settle();
            await vi.advanceTimersByTimeAsync(PHONE_SILENT_MS * 3);
            await settle();
            expect(ws.terminated).toBe(false);
            expect(phoneDisplays.current?.id).toBe(77);
            ws.phone({ type: 'leave' });
            ws.emit('close');
            await settle();
            expect(phoneDisplays.current).toBeNull();
        });
    });

    it('does not clamp a portrait phone display to the prior landscape fitted view box', async () => {
        const ws = new FakeWs();
        attachScreenLiveSocket(ws as unknown as WebSocket, {});
        // Prior landscape Mac monitor (1440×900) fitted on a folded portrait phone (1146×716).
        ws.phone({ type: 'rtc_start', view: { w: 1146, h: 716 } });
        await settle();
        const s = h.state.sessions.at(-1)!;
        s.opts.handlers.onSource('display', 1146, 716, false, true);
        s.opts.handlers.onState('connected');
        await settle();

        ws.phone({ type: 'phone_display', size: { w: 382, h: 678 } });
        await settle();
        const retarget = s.updates.at(-1);
        expect(retarget).toMatchObject({ display: 77 });
        if (!retarget) throw new Error('Expected a phone display retarget');
        // Must NOT be crushed down to the old landscape height (716px).
        expect(retarget.maxWidth).toBeGreaterThan(1200);
        expect(retarget.maxHeight).toBeGreaterThan(1200);
        ws.phone({ type: 'leave' });
        ws.emit('close');
        await settle();
    });

    it('drops a released warm display once the grace window elapses', async () => {
        const { ws } = await connected();
        ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        await phoneDisplays.release((phoneDisplays as any).owner.key, 30);
        expect(phoneDisplays.current?.id).toBe(77);
        await new Promise(r => setTimeout(r, 80));
        await settle();
        expect(phoneDisplays.current).toBeNull();
        expect(h.state.vdCalls.at(-1)).toBe('screen-N 0x0');
        ws.emit('close');
    });

    it('stays on the Mac display and says why when the display cannot be made', async () => {
        const { ws, s } = await connected();
        h.state.vdFail = 'headless: this Mac has no monitor to put the display beside';
        ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        expect(ws.lastStatus()).toMatchObject({ phoneDisplay: false, displayId: 1, phoneDisplayError: h.state.vdFail });
        expect(s.updates.some(u => 'display' in u)).toBe(false);
        // Turned off: the reason goes with it.
        ws.phone({ type: 'phone_display' });
        await settle();
        expect(ws.lastStatus().phoneDisplayError).toBeUndefined();
        ws.emit('close');
    });

    it('starts the video again when the capture cannot move', async () => {
        const { ws, s } = await connected();
        ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        s.opts.handlers.onRetargetFailed('display 77 not found');
        await settle();
        expect(h.state.sessions).toHaveLength(2);
        expect(h.state.sessions[1].opts.source).toMatchObject({ kind: 'display', id: 'screen:77:0' });
        ws.emit('close');
        await settle();
    });

    // 2026-11-30: the native app crashed mid-reshape and the phone kept a
    // 1200×1268 status (and aimed its taps at it) over a picture of the
    // Mac's own 16:9 display.
    it('leaves a display the Mac app took with it, says so, and asks again once it is back', async () => {
        const { ws, s } = await connected();
        ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        h.state.displays = [h.mac, { ...h.mac, id: 77, label: 'Alma Phone', internal: false }];
        expect(ws.lastStatus()).toMatchObject({ phoneDisplay: true, displayId: 77, width: 786, height: 1704 });

        // The app goes, and its display with it.
        h.state.displays = [h.mac];
        h.state.vdGone!();
        await settle();
        expect(ws.lastStatus()).toMatchObject({ phoneDisplay: false, displayId: 1, width: 1512, height: 982 });
        expect(ws.lastStatus().phoneDisplayError).toMatch(/closed/);
        expect(s.updates.at(-1)).toMatchObject({ display: 1 });
        expect(phoneDisplays.current).toBeNull();
        // Nothing is asked of an app that is gone.
        expect(h.state.vdCalls).toEqual(['screen-N 393x852']);

        // Back: the same shape is asked for again.
        h.state.vdBack!();
        await settle();
        expect(h.state.vdCalls).toEqual(['screen-N 393x852', 'screen-N 393x852']);
        expect(ws.lastStatus()).toMatchObject({ phoneDisplay: true, displayId: 77, width: 786, height: 1704 });
        expect(ws.lastStatus().phoneDisplayError).toBeUndefined();
        ws.phone({ type: 'leave' });
        ws.emit('close');
        await settle();
        expect(phoneDisplays.current).toBeNull();
    });

    it('a second phone takes it over; the first goes back to its own display', async () => {
        const a = await connected();
        a.ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        const b = await connected();
        b.ws.phone({ type: 'phone_display', size: { w: 400, h: 1100 } });
        await settle();
        expect(a.s.updates.at(-1)).toMatchObject({ display: 1 });
        expect(a.ws.lastStatus()).toMatchObject({ phoneDisplay: false, displayId: 1 });
        expect(a.ws.lastStatus().phoneDisplayError).toMatch(/Another phone/);
        expect(b.ws.lastStatus()).toMatchObject({ phoneDisplay: true, displayId: 77 });
        // The first leaving doesn't take the second's display.
        a.ws.emit('close');
        await settle();
        expect(phoneDisplays.current?.id).toBe(77);
        b.ws.phone({ type: 'leave' });
        b.ws.emit('close');
        await settle();
        expect(phoneDisplays.current).toBeNull();
    });

    // Discord: EC, 2026-12-10. On a Mac with no screen of its own the phone
    // display is the only one: the phone that lost it showed the other
    // phone's shape until it reconnected.
    it('a phone whose display another took asks for it back when tapped', async () => {
        const a = await connected();
        a.ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        const b = await connected();
        b.ws.phone({ type: 'phone_display', size: { w: 400, h: 1100 } });
        await settle();
        expect(a.ws.lastStatus().phoneDisplayError).toMatch(/Another phone/);
        const calls = h.state.vdCalls.length;
        a.ws.phone({ type: 'pointer', action: 'move', x: 0.5, y: 0.5 });
        await settle();
        expect(h.state.vdCalls).toHaveLength(calls);
        a.ws.phone({ type: 'pointer', action: 'click', x: 0.5, y: 0.5 });
        await settle();
        expect(h.state.vdCalls.slice(calls)).toEqual([expect.stringMatching(/ 393x852$/)]);
        expect(a.ws.lastStatus()).toMatchObject({ phoneDisplay: true, displayId: 77 });
        expect(a.ws.lastStatus().phoneDisplayError).toBeUndefined();
        expect(b.ws.lastStatus().phoneDisplayError).toMatch(/Another phone/);
        a.ws.emit('close');
        b.ws.emit('close');
        await settle();
    });

    // 2026-12-01: with Fit to phone screen on, a window chosen on the phone
    // fell straight back to the whole desktop: the phone asks for its display
    // on every connection, the one opened for the window too, and that took
    // the window's place.
    it('keeps a chosen window, and makes the display once the window is gone', async () => {
        let close!: (e: Error) => void;
        h.state.focus = new Promise((_, reject) => (close = reject));
        const { ws, s } = await connected({ windowId: 42 });
        expect(s.opts.source).toBeUndefined();
        ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        expect(h.state.vdCalls).toEqual([]);
        expect(ws.lastStatus()).toMatchObject({ phoneDisplay: false, displayId: 1 });
        expect(ws.lastStatus().phoneDisplayError).toBeUndefined();
        expect(phoneDisplays.current).toBeNull();

        // The window closes: back on the desktop, at the phone's shape.
        close(Object.assign(new Error('window_closed'), { code: 'window_closed' }));
        await settle();
        expect(ws.statuses().some(m => m.windowClosed === true)).toBe(true);
        expect(h.state.vdCalls).toEqual(['screen-N 393x852']);
        expect(ws.lastStatus()).toMatchObject({ phoneDisplay: true, displayId: 77 });
        ws.phone({ type: 'leave' });
        ws.emit('close');
        await settle();
        expect(phoneDisplays.current).toBeNull();
    });

    // 2026-12-04 (X: @sunbelife, Sill on a Duo): a window shown alone takes
    // the phone's shape on the Mac, so it fills the phone as an app would;
    // the phone turning on its side asks again and the window follows.
    it("fits a chosen window to the phone's shape, and again as the phone turns", async () => {
        h.state.fitted = [];
        const { ws } = await connected({ windowId: 42 });
        ws.phone({ type: 'phone_display', size: { w: 393, h: 852 } });
        await settle();
        ws.phone({ type: 'phone_display', size: { w: 852, h: 393 } });
        await settle();
        expect(h.state.fitted).toEqual(['42 393x852', '42 852x393']);
        expect(h.state.vdCalls).toEqual([]);
        ws.emit('close');
        await settle();
    });

    // 2026-12-02 (Discord: fengweilin): a resolution picked in BetterDisplay
    // while the phone watched left the video at the display's old shape,
    // the new one fitted in with bars, so the phone's pointer and the Mac's
    // drifted apart. The phone hears the new size; the capture is sized for it.
    it('follows the shown display to a new resolution', async () => {
        const { ws, s } = await connected();
        expect(ws.lastStatus()).toMatchObject({ displayId: 1, width: 1512, height: 982 });
        h.state.displays = [{ ...h.mac, bounds: { x: 0, y: 0, width: 1800, height: 1125 } }];
        await new Promise(r => setTimeout(r, 1_100)); // one pulse
        expect(ws.lastStatus()).toMatchObject({ displayId: 1, width: 1800, height: 1125, scale: 2 });
        expect(s.updates.at(-1)).toMatchObject({ sourceWidth: 3600, sourceHeight: 2250 });
        const n = s.updates.length;
        await new Promise(r => setTimeout(r, 1_100)); // unchanged: nothing more
        expect(s.updates.length).toBe(n);
        ws.emit('close');
        await settle();
    });
});

// 2026-12-02 (Discord: Been): an x on each window in the phone's Control panel.
describe('closing a window from the phone (screen-live)', () => {
    it("says a Mac's windows can be closed, and closes the one asked for", async () => {
        const { ws } = await connected();
        expect(ws.lastStatus()).toMatchObject({ windowClose: 'mac', windowFocus: true });
        const errors = () => ws.out.filter(m => m.type === 'error').map(m => m.message);
        const before = errors();
        ws.phone({ type: 'close_window', id: 4242 });
        ws.phone({ type: 'close_window', id: 'nope' });
        await settle();
        expect(h.state.closed).toEqual([4242]);
        expect(errors()).toEqual(before);
        ws.emit('close');
    });

    it('tells the phone why a window would not close, but not that it was already gone', async () => {
        const { ws } = await connected();
        const errors = () => ws.out.filter(m => m.type === 'error').map(m => m.message);
        const before = errors();
        h.state.closeError = Object.assign(new Error('window_closed: the window is no longer on screen'), { code: 'window_closed' });
        ws.phone({ type: 'close_window', id: 1 });
        await settle();
        expect(errors()).toEqual(before);
        h.state.closeError = new Error('This window has no close button');
        ws.phone({ type: 'close_window', id: 2 });
        await settle();
        expect(errors()).toEqual([...before, 'This window has no close button']);
        ws.emit('close');
    });
});
