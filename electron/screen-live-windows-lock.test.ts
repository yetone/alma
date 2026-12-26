import { EventEmitter } from 'node:events';
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { WebSocket } from 'ws';

// Windows behind its lock screen, through a whole /ws/screen session: the
// native app's capture answers `locked` (sl_winscreen.go errSlwLocked) until
// the person unlocks it at the computer. A phone that was watching, or one
// that opens the screen while it is locked, must hear so for as long as it
// lasts — not once, then a status that reads as a working screen — and hear
// when it is over (X: @LinChristi58144: "电脑锁屏后，无法连接"). With the
// Alma Screen service installed the lock screen is seen, and the phone
// unlocks it as it does a Mac's (X: @recih: "Windows 下必须要先解锁才能看到桌面").

const realPlatform = process.platform;
const h = vi.hoisted(() => {
    Object.defineProperty(process, 'platform', { value: 'win32' });
    const display = { id: 1, label: 'Display 1', internal: true, bounds: { x: 0, y: 0, width: 1920, height: 1080 }, scaleFactor: 1 };
    const state = {
        locked: false,
        // The Alma Screen service (internal/secdesk): the lock screen is
        // seen, and the phone types the password (X: @recih).
        service: false,
        unlocks: [] as string[],
        relocks: 0,
        shots: 0,
        sessions: [] as Array<{ opts: Record<string, any>; frames: number; closed: boolean }>,
        rtc: false,
        sources: [] as Array<{ id: string; name: string; display_id: string }>,
        widths: [] as number[],
    };
    return { display, state };
});

const LOCKED =
    "Windows is showing its lock screen or a security prompt. Turn on Unlock from phone in Alma's Settings → Remote Access on the computer to see and unlock it from here, or unlock it at the computer";

vi.mock('./headless/electron-shim', () => ({
    desktopCapturer: { getSources: async () => h.state.sources },
    powerSaveBlocker: { start: () => 1, isStarted: () => false, stop() {} },
    screen: { getAllDisplays: () => [h.display], getPrimaryDisplay: () => h.display },
    systemPreferences: { getMediaAccessStatus: () => 'granted' },
}));

const sessionState = async () => ({ locked: h.state.locked, service: h.state.service });
const lockSession = async () => {
    h.state.relocks += 1;
    h.state.locked = true;
};
vi.mock('./window-capture-native-host', async importActual => ({
    ...(await importActual<typeof import('./window-capture-native-host')>()),
    nativeScreenState: () => sessionState(),
    nativeScreenLock: () => lockSession(),
}));

vi.mock('./screen-windows', async () => {
    const { NativeScreenError } = await import('./window-capture-native-host');
    return {
        openWindowsScreen: async () => ({
            sessionState: () => sessionState(),
            unlock: async (password: string) => {
                h.state.unlocks.push(password);
                if (!h.state.locked) return 'not_locked';
                if (password !== 'hunter2') return 'still_locked';
                h.state.locked = false;
                return 'unlocked';
            },
            lock: () => lockSession(),
            shot: async (o: { maxWidth: number }) => {
                h.state.shots += 1;
                h.state.widths.push(o.maxWidth);
                // The service grabs Winlogon's desktop: the lock screen is the picture.
                if (h.state.locked && !h.state.service) throw new NativeScreenError(LOCKED, 'locked');
                return { data: Buffer.from(`jpeg-${h.state.shots}`).toString('base64'), width: 1920, height: 1080 };
            },
            input: async () => undefined,
            displays: async () => [{ id: 1, name: 'Display 1', width: 1920, height: 1080, x: 0, y: 0, scale: 1, primary: true }],
            close: () => undefined,
            honorsCursor: true,
        }),
        windowsDisplays: async () => [],
    };
});

vi.mock('./iab-rtc-bridge', () => ({
    iabRtcBridge: {
        get available() {
            return h.state.rtc;
        },
        whenAvailable: async () => h.state.rtc,
        videoCodecs: ['video/H264'],
        motion: false,
        virtualDisplays: false,
        onVirtualDisplays: () => () => undefined,
        async createSession(opts: Record<string, any>) {
            const rec = { opts, frames: 0, closed: false };
            h.state.sessions.push(rec);
            return {
                id: `s${h.state.sessions.length}`,
                sendFrame: () => {
                    rec.frames += 1;
                },
                answer() {},
                addIce() {},
                update() {},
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
                if (prop === 'isAvailable') return () => false;
                return async () => {
                    throw new Error('no helper on Windows');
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
vi.mock('./screenLockSetting', () => ({ readScreenLockSetting: async () => 'unknown' }));
vi.mock('./pip/computerUseActivityClock', () => ({ msSinceLastComputerUseAction: () => 1e9 }));

const { attachScreenLiveSocket } = await import('./screen-live');

class FakeWs extends EventEmitter {
    readonly OPEN = 1;
    readyState = 1;
    bufferedAmount = 0;
    out: Record<string, any>[] = [];
    send(data: string) {
        const msg = JSON.parse(data);
        this.out.push(msg);
        if (msg.type === 'frame' && typeof msg.seq === 'number') {
            this.phone({ type: 'frame_ack', frame: msg.seq });
        }
    }
    phone(m: Record<string, unknown>) {
        this.emit('message', Buffer.from(JSON.stringify(m)));
    }
    lastStatus() {
        return this.out.filter(m => m.type === 'status').at(-1)!;
    }
    /** What the phone heard, a line each, a run of the same line counted. */
    log() {
        const lines: string[] = [];
        let last = '';
        let n = 0;
        const flush = () => {
            if (n) lines.push(n > 1 ? `${last} ×${n}` : last);
        };
        for (const m of this.out) {
            const line =
                m.type === 'status'
                    ? `status bound=${m.bound}${m.unlockAtComputer !== undefined ? ` unlockAtComputer=${m.unlockAtComputer}` : ''}${m.error ? ` error="${m.error}"` : ''}`
                    : m.type === 'error'
                      ? `error code=${m.code ?? '-'} "${m.message}"`
                      : `${m.type}${m.state ? ` ${m.state}` : ''}`;
            if (line === last) {
                n += 1;
                continue;
            }
            flush();
            last = line;
            n = 1;
        }
        flush();
        return lines;
    }
}

const ms = (n: number) => vi.advanceTimersByTimeAsync(n);

beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    h.state.locked = false;
    h.state.service = false;
    h.state.unlocks = [];
    h.state.relocks = 0;
    h.state.shots = 0;
    h.state.sessions = [];
    h.state.rtc = false;
    h.state.sources = [];
    h.state.widths = [];
});

afterEach(() => {
    vi.useRealTimers();
});

afterAll(() => {
    Object.defineProperty(process, 'platform', { value: realPlatform });
});

describe('Windows behind its lock screen (screen-live)', () => {
    it('a phone watching hears the lock for as long as it lasts, and when it is over', async () => {
        const ws = new FakeWs();
        attachScreenLiveSocket(ws as unknown as WebSocket, {});
        await ms(1000);
        expect(ws.out.some(m => m.type === 'frame')).toBe(true);
        expect(ws.lastStatus()).toMatchObject({ bound: true, unlockAtComputer: false });

        // Win+L at the computer.
        h.state.locked = true;
        await ms(1500);
        expect(ws.out.filter(m => m.type === 'error')).toEqual([{ type: 'error', message: LOCKED, code: 'locked' }]);
        expect(ws.lastStatus()).toMatchObject({ bound: true, unlockAtComputer: true, error: LOCKED });

        // Anything that sends the status again (the phone's video, a
        // display change) still says so.
        ws.phone({ type: 'mouse_mode', phone: true });
        await ms(30_000);
        expect(ws.lastStatus()).toMatchObject({ unlockAtComputer: true, error: LOCKED });
        // It keeps looking, so the picture comes back by itself.
        const shots = h.state.shots;
        await ms(10_000);
        expect(h.state.shots).toBeGreaterThan(shots);

        // Unlocked at the computer.
        h.state.locked = false;
        await ms(6_000);
        expect(ws.lastStatus()).toMatchObject({ bound: true, unlockAtComputer: false });
        expect(ws.lastStatus().error).toBeUndefined();
        expect(ws.out.at(-1)!.type).toBe('frame');
        console.log(`[windows-lock] watching, locked, unlocked:\n  ${ws.log().join('\n  ')}`);
        ws.emit('close');
    });

    it('a phone that opens the screen of a locked computer is told so, and a video that connects does not take it back', async () => {
        h.state.locked = true;
        h.state.rtc = true;
        const ws = new FakeWs();
        attachScreenLiveSocket(ws as unknown as WebSocket, {});
        ws.phone({ type: 'rtc_start', view: { w: 1080, h: 2400 } });
        await ms(1000);
        expect(ws.lastStatus()).toMatchObject({ bound: true, unlockAtComputer: true, error: LOCKED });

        // The video (the native app's canvas source on Windows) connects.
        const s = h.state.sessions.at(-1)!;
        s.opts.handlers.onState('connected');
        await ms(100);
        expect(ws.lastStatus()).toMatchObject({ unlockAtComputer: true, error: LOCKED });

        h.state.locked = false;
        await ms(6_000);
        expect(ws.lastStatus()).toMatchObject({ unlockAtComputer: false });
        expect(ws.lastStatus().error).toBeUndefined();
        expect(s.frames).toBeGreaterThan(0);
        console.log(`[windows-lock] opened while locked, video connected, unlocked:\n  ${ws.log().join('\n  ')}`);
        ws.emit('close');
    });

    it("the app's own capture streams the display, and a tiny shot still tells the lock (X: @Tomyu_2034)", async () => {
        // A native app that grabs the monitor itself lists it.
        h.state.rtc = true;
        h.state.sources = [{ id: 'screen:1:0', name: 'Display 1', display_id: '1' }];
        const ws = new FakeWs();
        attachScreenLiveSocket(ws as unknown as WebSocket, {});
        ws.phone({ type: 'rtc_start', view: { w: 1080, h: 2400 } });
        await ms(1000);
        const s = h.state.sessions.at(-1)!;
        expect(s.opts.source).toMatchObject({ kind: 'display', id: 'screen:1:0' });
        s.opts.handlers.onSource('display', 1920, 1080, false, false);
        s.opts.handlers.onState('connected');
        await ms(100);
        expect(ws.lastStatus()).toMatchObject({ bound: true, unlockAtComputer: false });

        // No more screenshots for the video: only a probe now and then.
        const frames = s.frames;
        h.state.widths = [];
        await ms(5_000);
        expect(s.frames).toBe(frames);
        expect(h.state.widths.length).toBeGreaterThan(0);
        // The JPEG pump took 8 a second (40 here); a probe every 500ms.
        expect(h.state.widths.length).toBeLessThanOrEqual(12);
        expect(Math.max(...h.state.widths)).toBeLessThanOrEqual(32);

        h.state.locked = true;
        await ms(1_500);
        expect(ws.lastStatus()).toMatchObject({ unlockAtComputer: true, error: LOCKED });

        h.state.locked = false;
        await ms(1_500);
        expect(ws.lastStatus()).toMatchObject({ unlockAtComputer: false });
        expect(ws.lastStatus().error).toBeUndefined();
        expect(s.frames).toBe(frames);
        ws.emit('close');
    });

    it('with the Alma Screen service the phone sees the lock screen, unlocks it with the password, and it locks again when the phone leaves', async () => {
        h.state.service = true;
        const ws = new FakeWs();
        attachScreenLiveSocket(ws as unknown as WebSocket, {});
        await ms(1000);
        expect(ws.lastStatus()).toMatchObject({ bound: true, locked: false, unlockAtComputer: false });

        // Win+L at the computer: the phone gets the unlock card, not "unlock it at the computer".
        h.state.locked = true;
        await ms(2000);
        expect(ws.lastStatus()).toMatchObject({ bound: true, locked: true, unlockAtComputer: false });
        expect(ws.lastStatus().error).toBeUndefined();
        expect(ws.out.filter(m => m.type === 'error')).toEqual([]);
        // The picture keeps coming: it is the lock screen.
        const frames = ws.out.filter(m => m.type === 'frame').length;
        await ms(1000);
        expect(ws.out.filter(m => m.type === 'frame').length).toBeGreaterThan(frames);

        ws.phone({ type: 'unlock', password: 'wrong' });
        await ms(100);
        expect(ws.out.filter(m => m.type === 'unlock_result').at(-1)).toMatchObject({ ok: false, outcome: 'still_locked' });

        ws.phone({ type: 'unlock', password: 'hunter2' });
        await ms(100);
        expect(ws.out.filter(m => m.type === 'unlock_result').at(-1)).toMatchObject({ ok: true, outcome: 'unlocked' });
        await ms(2000);
        expect(ws.lastStatus()).toMatchObject({ locked: false });
        expect(h.state.unlocks).toEqual(['wrong', 'hunter2']);

        // The phone leaves: what it unlocked is locked again.
        ws.phone({ type: 'leave' });
        ws.emit('close');
        await ms(3000);
        expect(h.state.relocks).toBe(1);
        expect(h.state.locked).toBe(true);
    });

    it('with "Lock the computer again when the phone leaves" off, what the phone unlocked stays unlocked (X: @JasonLeeForOnly)', async () => {
        h.state.service = true;
        h.state.locked = true;
        let relock = true;
        const ws = new FakeWs();
        attachScreenLiveSocket(ws as unknown as WebSocket, { relockWhenPhoneLeaves: () => relock });
        await ms(1000);
        ws.phone({ type: 'unlock', password: 'hunter2' });
        await ms(2000);
        expect(h.state.locked).toBe(false);

        // Read when the re-lock is due, not when the phone connected.
        relock = false;
        ws.phone({ type: 'leave' });
        ws.emit('close');
        await ms(35_000);
        expect(h.state.relocks).toBe(0);
        expect(h.state.locked).toBe(false);
    });

    it('with "Lock the computer when the phone leaves" on, the computer the phone did not unlock is locked when the phone leaves', async () => {
        h.state.service = true;
        const ws = new FakeWs();
        attachScreenLiveSocket(ws as unknown as WebSocket, { lockWhenPhoneLeaves: () => true });
        await ms(1000);
        expect(h.state.locked).toBe(false);

        ws.phone({ type: 'leave' });
        ws.emit('close');
        await ms(3000);
        expect(h.state.relocks).toBe(1);
        expect(h.state.locked).toBe(true);
    });

    it('with "Lock the computer when the phone leaves" off, the computer the phone did not unlock stays unlocked', async () => {
        h.state.service = true;
        const ws = new FakeWs();
        attachScreenLiveSocket(ws as unknown as WebSocket, { lockWhenPhoneLeaves: () => false });
        await ms(1000);

        ws.phone({ type: 'leave' });
        ws.emit('close');
        await ms(35_000);
        expect(h.state.relocks).toBe(0);
        expect(h.state.locked).toBe(false);
    });

    it('reconnecting within the grace when "Lock the computer when the phone leaves" is off does not mark the new session as phone-unlocked', async () => {
        h.state.service = true;
        const opts = { relockWhenPhoneLeaves: () => true, lockWhenPhoneLeaves: () => false };
        const ws1 = new FakeWs();
        attachScreenLiveSocket(ws1 as unknown as WebSocket, opts);
        await ms(1000);
        ws1.emit('close');

        await ms(5000);
        const ws2 = new FakeWs();
        attachScreenLiveSocket(ws2 as unknown as WebSocket, opts);
        await ms(1000);
        ws2.phone({ type: 'leave' });
        ws2.emit('close');
        await ms(35_000);
        expect(h.state.relocks).toBe(0);
        expect(h.state.locked).toBe(false);
    });

    it('with "Lock the computer when the phone leaves" on and re-lock off, a computer the phone unlocked is still locked', async () => {
        h.state.service = true;
        h.state.locked = true;
        const ws = new FakeWs();
        attachScreenLiveSocket(ws as unknown as WebSocket, {
            relockWhenPhoneLeaves: () => false,
            lockWhenPhoneLeaves: () => true,
        });
        await ms(1000);
        ws.phone({ type: 'unlock', password: 'hunter2' });
        await ms(2000);
        expect(h.state.locked).toBe(false);

        ws.phone({ type: 'leave' });
        ws.emit('close');
        await ms(3000);
        expect(h.state.relocks).toBe(1);
        expect(h.state.locked).toBe(true);
    });

    it('reconnecting within the grace cancels a pending lock from "Lock the computer when the phone leaves"', async () => {
        h.state.service = true;
        const opts = { relockWhenPhoneLeaves: () => true, lockWhenPhoneLeaves: () => true };
        const ws1 = new FakeWs();
        attachScreenLiveSocket(ws1 as unknown as WebSocket, opts);
        await ms(1000);
        ws1.emit('close');

        await ms(5000);
        const ws2 = new FakeWs();
        attachScreenLiveSocket(ws2 as unknown as WebSocket, opts);
        await ms(35_000);
        expect(h.state.relocks).toBe(0);
        expect(h.state.locked).toBe(false);

        ws2.phone({ type: 'leave' });
        ws2.emit('close');
        await ms(3000);
        expect(h.state.relocks).toBe(1);
        expect(h.state.locked).toBe(true);
    });

    it('an unreadable "Lock the computer when the phone leaves" setting keeps the computer unlocked', async () => {
        h.state.service = true;
        const ws = new FakeWs();
        attachScreenLiveSocket(ws as unknown as WebSocket, {
            lockWhenPhoneLeaves: () => {
                throw new Error('settings unavailable');
            },
        });
        await ms(1000);

        ws.phone({ type: 'leave' });
        ws.emit('close');
        await ms(35_000);
        expect(h.state.relocks).toBe(0);
        expect(h.state.locked).toBe(false);
    });

    it('three wrong passwords pause unlocking for a minute', async () => {
        h.state.service = true;
        h.state.locked = true;
        const ws = new FakeWs();
        attachScreenLiveSocket(ws as unknown as WebSocket, {});
        await ms(2000);
        expect(ws.lastStatus()).toMatchObject({ locked: true });
        for (let i = 0; i < 3; i++) {
            ws.phone({ type: 'unlock', password: `nope${i}` });
            await ms(100);
        }
        ws.phone({ type: 'unlock', password: 'hunter2' });
        await ms(100);
        expect(ws.out.filter(m => m.type === 'unlock_result').at(-1)).toMatchObject({ ok: false, outcome: 'error' });
        expect(h.state.unlocks).toHaveLength(3);
        await ms(61_000);
        ws.phone({ type: 'unlock', password: 'hunter2' });
        await ms(100);
        expect(ws.out.filter(m => m.type === 'unlock_result').at(-1)).toMatchObject({ ok: true, outcome: 'unlocked' });
        ws.emit('close');
    });

    it('clears unlockAtComputer once the Alma Screen service reports the session locked', async () => {
        h.state.service = false;
        h.state.locked = true;
        const ws = new FakeWs();
        attachScreenLiveSocket(ws as unknown as WebSocket, {});
        await ms(1_000);
        expect(ws.lastStatus()).toMatchObject({ locked: false, unlockAtComputer: true, error: LOCKED });

        // Service becomes ready (or stale capture cache catches up): unlock card replaces at-the-computer error.
        h.state.service = true;
        await ms(2_000);
        expect(ws.lastStatus()).toMatchObject({ locked: true, unlockAtComputer: false });
        expect(ws.lastStatus().error).toBeUndefined();
        ws.emit('close');
    });
});
