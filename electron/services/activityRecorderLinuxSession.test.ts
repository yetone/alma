import * as fs from 'node:fs';
import * as os from 'node:os';
import * as path from 'node:path';

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const adoptLinuxSessionMock = vi.fn();
const probeWaylandScreencopyMock = vi.fn();
const waylandScreencopyMock = vi.fn<() => boolean | null>(() => null);
const wlrootsActiveWindowMock = vi.fn<(...args: unknown[]) => Promise<null>>(async () => null);
const wlrootsScreenShotMock = vi.fn<(...args: unknown[]) => Promise<Buffer>>(async () => Buffer.from([0xff, 0xd8, 0xff, 0xd9]));
const hasNativeHostMock = vi.fn(() => true);
const nativeHostSessionMock = vi.fn<() => Record<string, string> | null>(() => null);
const nativeScreenShotMock = vi.fn<(...args: unknown[]) => Promise<{ data: string; width: number; height: number }>>(async () => ({
    data: '',
    width: 0,
    height: 0,
}));

vi.mock('../screen-linux-session', () => ({
    adoptLinuxSession: (...args: unknown[]) => adoptLinuxSessionMock(...args),
}));

vi.mock('../screen-linux', async () => {
    const actual = await vi.importActual<typeof import('../screen-linux')>('../screen-linux');
    return {
        ...actual,
        probeWaylandScreencopy: () => probeWaylandScreencopyMock(),
        waylandScreencopy: () => waylandScreencopyMock(),
        wlrootsActiveWindow: (...args: Parameters<typeof actual.wlrootsActiveWindow>) => wlrootsActiveWindowMock(...args),
        wlrootsScreenShot: (...args: Parameters<typeof actual.wlrootsScreenShot>) => wlrootsScreenShotMock(...args),
    };
});

vi.mock('../window-capture-native-host', () => ({
    hasNativeHost: () => hasNativeHostMock(),
    nativeHostSession: () => nativeHostSessionMock(),
    nativeScreenShot: (...args: unknown[]) => nativeScreenShotMock(...args),
}));

vi.mock('./activityRotator', () => ({
    DEFAULT_ROTATOR_CONFIG: { maxTotalBytes: 1024 * 1024 * 1024 },
    ActivityRotator: class {
        start(): void {}
        stop(): void {}
    },
}));

import { ActivityRecorderService } from './activityRecorderService';
import type { ActivityStore } from './activityStore';

const ENV_KEYS = [
    'DISPLAY',
    'WAYLAND_DISPLAY',
    'XDG_SESSION_TYPE',
    'XDG_CURRENT_DESKTOP',
    'HYPRLAND_INSTANCE_SIGNATURE',
    'SWAYSOCK',
    'NIRI_SOCKET',
    'ALMA_GO_ACTIVITY_RECORDER',
] as const;

function fakeStore(): ActivityStore {
    return {
        listOpenSessions: () => [],
        closeSession: () => undefined,
        totalStorageBytes: () => 0,
        countSessions: () => 0,
    } as unknown as ActivityStore;
}

const flush = () => new Promise<void>(resolve => setTimeout(resolve, 20));

describe('ActivityRecorderService Linux session adoption', () => {
    const origPlatform = process.platform;
    const savedEnv: Record<string, string | undefined> = {};
    let tmpDir = '';

    beforeEach(() => {
        vi.clearAllMocks();
        for (const k of ENV_KEYS) {
            savedEnv[k] = process.env[k];
            delete process.env[k];
        }
        Object.defineProperty(process, 'platform', { value: 'linux', configurable: true });
        tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-activity-linux-'));
        waylandScreencopyMock.mockReturnValue(null);
        hasNativeHostMock.mockReturnValue(true);
        nativeHostSessionMock.mockReturnValue(null);
    });

    afterEach(() => {
        Object.defineProperty(process, 'platform', { value: origPlatform, configurable: true });
        for (const k of ENV_KEYS) {
            if (savedEnv[k] === undefined) delete process.env[k];
            else process.env[k] = savedEnv[k];
        }
        fs.rmSync(tmpDir, { recursive: true, force: true });
    });

    it('adopts a Hyprland session when started outside the desktop and captures via grim instead of /screen/shot', async () => {
        const nativeSession = {
            DISPLAY: ':0',
            WAYLAND_DISPLAY: 'wayland-1',
            XDG_SESSION_TYPE: 'wayland',
            HYPRLAND_INSTANCE_SIGNATURE: 'hypr-sig',
        };
        nativeHostSessionMock.mockReturnValue(nativeSession);
        adoptLinuxSessionMock.mockImplementation(async () => {
            Object.assign(process.env, nativeSession);
            return { env: nativeSession, source: 'native' };
        });
        probeWaylandScreencopyMock.mockImplementation(async () => {
            waylandScreencopyMock.mockReturnValue(true);
            return true;
        });

        const svc = new ActivityRecorderService(fakeStore(), {
            enabled: true,
            outputDir: tmpDir,
            heartbeatIntervalMs: 60_000,
            visualCheckIntervalMs: 0,
        });
        try {
            svc.start();
            await flush();

            expect(adoptLinuxSessionMock).toHaveBeenCalledWith(nativeSession);
            expect(probeWaylandScreencopyMock).toHaveBeenCalled();
            expect(svc.isActive()).toBe(true);

            // Trigger captureScreenImage directly to verify it uses grim, never nativeScreenShot (/screen/shot).
            await (svc as unknown as { captureScreenImage: (o: { compareOnly?: boolean }) => Promise<unknown> })
                .captureScreenImage({ compareOnly: true })
                .catch(() => {});
            expect(wlrootsScreenShotMock).toHaveBeenCalled();
            expect(nativeScreenShotMock).not.toHaveBeenCalled();
        } finally {
            svc.stop();
        }
    });

    it('adopts a later Hyprland session during captureScreenImage when started before desktop login', async () => {
        adoptLinuxSessionMock.mockResolvedValueOnce(null);

        const svc = new ActivityRecorderService(fakeStore(), {
            enabled: true,
            outputDir: tmpDir,
            heartbeatIntervalMs: 60_000,
            visualCheckIntervalMs: 0,
        });
        try {
            svc.start();
            await flush();
            expect(svc.isActive()).toBe(true);

            const nativeSession = {
                DISPLAY: ':0',
                WAYLAND_DISPLAY: 'wayland-1',
                XDG_SESSION_TYPE: 'wayland',
                HYPRLAND_INSTANCE_SIGNATURE: 'hypr-sig',
            };
            nativeHostSessionMock.mockReturnValue(nativeSession);
            adoptLinuxSessionMock.mockImplementationOnce(async () => {
                Object.assign(process.env, nativeSession);
                return { env: nativeSession, source: 'native' };
            });
            probeWaylandScreencopyMock.mockImplementationOnce(async () => {
                waylandScreencopyMock.mockReturnValue(true);
                return true;
            });

            await (svc as unknown as { captureScreenImage: (o: { compareOnly?: boolean }) => Promise<unknown> })
                .captureScreenImage({ compareOnly: true })
                .catch(() => {});
            expect(wlrootsScreenShotMock).toHaveBeenCalled();
            expect(nativeScreenShotMock).not.toHaveBeenCalled();
        } finally {
            svc.stop();
        }
    });

    it('refuses to start on GNOME/KDE Wayland after adopting the session from a headless service', async () => {
        const nativeSession = {
            DISPLAY: ':0',
            WAYLAND_DISPLAY: 'wayland-0',
            XDG_SESSION_TYPE: 'wayland',
            XDG_CURRENT_DESKTOP: 'GNOME',
        };
        nativeHostSessionMock.mockReturnValue(nativeSession);
        adoptLinuxSessionMock.mockImplementation(async () => {
            Object.assign(process.env, nativeSession);
            return { env: nativeSession, source: 'native' };
        });
        probeWaylandScreencopyMock.mockImplementation(async () => {
            waylandScreencopyMock.mockReturnValue(false);
            return false;
        });

        const svc = new ActivityRecorderService(fakeStore(), {
            enabled: true,
            outputDir: tmpDir,
            heartbeatIntervalMs: 60_000,
            visualCheckIntervalMs: 0,
        });
        try {
            svc.start();
            await flush();

            expect(adoptLinuxSessionMock).toHaveBeenCalledWith(nativeSession);
            expect(probeWaylandScreencopyMock).toHaveBeenCalled();
            expect(svc.isActive()).toBe(false);
            expect(nativeScreenShotMock).not.toHaveBeenCalled();
        } finally {
            svc.stop();
        }
    });

    it('cancels a pending start if stop() is called while adopting the Linux session', async () => {
        let resolveAdopt!: () => void;
        adoptLinuxSessionMock.mockImplementation(
            () =>
                new Promise<null>(resolve => {
                    resolveAdopt = () => resolve(null);
                })
        );

        const svc = new ActivityRecorderService(fakeStore(), {
            enabled: true,
            outputDir: tmpDir,
            heartbeatIntervalMs: 60_000,
            visualCheckIntervalMs: 0,
        });
        svc.start();
        svc.stop();
        resolveAdopt();
        await flush();

        expect(svc.isActive()).toBe(false);
    });
});
