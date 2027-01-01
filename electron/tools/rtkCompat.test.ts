import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

type FakeStat = { size: number; mtimeMs: number; executable?: boolean };

const fixture = vi.hoisted(() => ({
    files: new Map<string, FakeStat>(),
    cpuinfo: '',
    shell: 'bash' as 'bash' | 'powershell' | 'cmd',
    hostId: null as string | null,
}));

vi.mock('node:fs', () => ({
    constants: { X_OK: 1 },
    existsSync: (file: string) => fixture.files.has(file),
    statSync: (file: string) => {
        const entry = fixture.files.get(file);
        if (!entry) throw Object.assign(new Error(`ENOENT: ${file}`), { code: 'ENOENT' });
        return { size: entry.size, mtimeMs: entry.mtimeMs };
    },
    accessSync: (file: string) => {
        const entry = fixture.files.get(file);
        if (!entry) throw Object.assign(new Error(`ENOENT: ${file}`), { code: 'ENOENT' });
        if (entry.executable === false) throw Object.assign(new Error(`EACCES: ${file}`), { code: 'EACCES' });
    },
    readFileSync: (file: string) => {
        if (file === '/proc/cpuinfo') return fixture.cpuinfo;
        throw Object.assign(new Error(`ENOENT: ${file}`), { code: 'ENOENT' });
    },
}));
vi.mock('../shellDetector', () => ({ getShellInfo: () => ({ type: fixture.shell }) }));
vi.mock('./utils', () => ({ getWorkspaceHostId: () => fixture.hostId }));

const platformDescriptor = Object.getOwnPropertyDescriptor(process, 'platform')!;
const archDescriptor = Object.getOwnPropertyDescriptor(process, 'arch')!;
const resourcesDescriptor = Object.getOwnPropertyDescriptor(process, 'resourcesPath');

function setRuntime(platform: string, arch: string, resources: string) {
    Object.defineProperty(process, 'platform', { configurable: true, value: platform });
    Object.defineProperty(process, 'arch', { configurable: true, value: arch });
    Object.defineProperty(process, 'resourcesPath', { configurable: true, value: resources });
}

const BUNDLED_RTK = '/opt/alma/resources/rtk/rtk';
const SYSTEM_RTK = '/usr/local/bin/rtk';

describe('Linux RTK AVX2 compatibility and SIGILL fallback', () => {
    beforeEach(() => {
        vi.resetModules();
        fixture.files.clear();
        fixture.cpuinfo = '';
        fixture.shell = 'bash';
        fixture.hostId = null;
        setRuntime('linux', 'x64', '/opt/alma/resources');
    });

    afterEach(() => {
        Object.defineProperty(process, 'platform', platformDescriptor);
        Object.defineProperty(process, 'arch', archDescriptor);
        if (resourcesDescriptor) Object.defineProperty(process, 'resourcesPath', resourcesDescriptor);
        else delete (process as unknown as { resourcesPath?: string }).resourcesPath;
        vi.restoreAllMocks();
    });

    it('skips bundled Linux x86_64 RTK without spawning when CPU lacks AVX2, warns once, and probes compatible system RTK once', async () => {
        fixture.files.set(BUNDLED_RTK, { size: 100, mtimeMs: 1 });
        fixture.files.set(SYSTEM_RTK, { size: 200, mtimeMs: 2 });
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
        const probe = vi.fn(() => ({ status: 0, signal: null }));

        const api = await import('./rtkBridge');
        api.resetRtkStateForTest();
        api.setLinuxAvx2CheckForTest(false);
        api.setRtkProbeRunnerForTest(probe);

        expect(api.getRtkDir()).toBe('/usr/local/bin');
        expect(api.getRtkDir()).toBe('/usr/local/bin');
        expect(probe).toHaveBeenCalledTimes(1);
        expect(probe).toHaveBeenCalledWith(SYSTEM_RTK);
        expect(warn).toHaveBeenCalledTimes(1);
        expect(warn.mock.calls[0]?.[0]).toContain('CPU lacks AVX2 support');
    });

    it('disables a failing system RTK until the binary file changes', async () => {
        fixture.files.set(SYSTEM_RTK, { size: 200, mtimeMs: 10 });
        vi.spyOn(console, 'warn').mockImplementation(() => {});
        const probe = vi.fn().mockReturnValueOnce({ status: null, signal: 'SIGILL' }).mockReturnValueOnce({ status: 0, signal: null });

        const api = await import('./rtkBridge');
        api.resetRtkStateForTest();
        api.setLinuxAvx2CheckForTest(false);
        api.setRtkProbeRunnerForTest(probe);

        expect(api.getRtkDir()).toBeNull();
        expect(api.getRtkDir()).toBeNull();
        expect(probe).toHaveBeenCalledTimes(1);

        // Replacing the binary updates its size/mtime identity and re-enables probing.
        fixture.files.set(SYSTEM_RTK, { size: 250, mtimeMs: 20 });
        expect(api.getRtkDir()).toBe('/usr/local/bin');
        expect(probe).toHaveBeenCalledTimes(2);
    });

    it('disables RTK without caching on sync SIGILL signal and recovers when the binary changes', async () => {
        fixture.files.set(BUNDLED_RTK, { size: 100, mtimeMs: 1 });
        vi.spyOn(console, 'warn').mockImplementation(() => {});
        const runner = vi
            .fn()
            .mockReturnValueOnce({ status: null, stdout: '', signal: 'SIGILL' })
            .mockReturnValueOnce({ status: 0, stdout: 'rtk git status && echo done\n', signal: null });

        const api = await import('./rtkBridge');
        api.resetRtkStateForTest();
        api.setLinuxAvx2CheckForTest(true);
        api.setRtkRewriteRunnerForTest(runner);

        const cmd = 'git status && echo done';
        expect(api.applyRtk(cmd)).toBe(cmd);
        expect(api.maybeApplyRtk('git status')).toBe('git status');
        expect(api.applyRtk(cmd)).toBe(cmd);
        expect(runner).toHaveBeenCalledTimes(1);

        // Replacing the binary clears the disabled state and lets the rewrite run again (not cached as null).
        fixture.files.set(BUNDLED_RTK, { size: 101, mtimeMs: 2 });
        expect(api.applyRtk(cmd)).toContain(`'${BUNDLED_RTK}'`);
        expect(runner).toHaveBeenCalledTimes(2);
    });

    it('disables RTK without caching on async exit code 132', async () => {
        fixture.files.set(BUNDLED_RTK, { size: 100, mtimeMs: 1 });
        vi.spyOn(console, 'warn').mockImplementation(() => {});
        const runner = vi
            .fn()
            .mockResolvedValueOnce({ status: 132, stdout: '', signal: null })
            .mockResolvedValueOnce({ status: 0, stdout: 'rtk git status && echo ok\n', signal: null });

        const api = await import('./rtkBridge');
        api.resetRtkStateForTest();
        api.setLinuxAvx2CheckForTest(true);
        api.setRtkRewriteAsyncRunnerForTest(runner);

        const cmd = 'git status && echo ok';
        expect(await api.applyRtkAsync(cmd)).toBe(cmd);
        expect(api.maybeApplyRtk('git status')).toBe('git status');
        expect(await api.applyRtkAsync(cmd)).toBe(cmd);
        expect(runner).toHaveBeenCalledTimes(1);

        fixture.files.set(BUNDLED_RTK, { size: 102, mtimeMs: 3 });
        expect(await api.applyRtkAsync(cmd)).toContain(`'${BUNDLED_RTK}'`);
        expect(runner).toHaveBeenCalledTimes(2);
    });

    it('disables active RTK when reportRtkCommandSigill receives exit code 132', async () => {
        fixture.files.set(BUNDLED_RTK, { size: 100, mtimeMs: 1 });
        vi.spyOn(console, 'warn').mockImplementation(() => {});

        const api = await import('./rtkBridge');
        api.resetRtkStateForTest();
        api.setLinuxAvx2CheckForTest(true);

        expect(api.maybeApplyRtk('git status')).toBe(`'${BUNDLED_RTK}' git status`);
        expect(api.reportRtkCommandSigill(1)).toBe(false);
        expect(api.maybeApplyRtk('git status')).toBe(`'${BUNDLED_RTK}' git status`);
        expect(api.reportRtkCommandSigill(132)).toBe(true);
        expect(api.maybeApplyRtk('git status')).toBe('git status');
    });
});
