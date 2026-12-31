import { execFile } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { promisify } from 'node:util';
import { afterEach, describe, expect, it, vi } from 'vitest';

const { disposeAcpProvider, acpAgentPid, turnFiles } = vi.hoisted(() => ({
    disposeAcpProvider: vi.fn(),
    acpAgentPid: vi.fn(() => 200),
    turnFiles: { writes: [] as Array<[string, unknown]>, removed: [] as string[] },
}));

vi.mock('./acp-dispose', async importOriginal => ({ ...(await importOriginal<typeof import('./acp-dispose')>()), disposeAcpProvider, acpAgentPid }));
vi.mock('./acp-thread-env', async importOriginal => {
    const real = await importOriginal<typeof import('./acp-thread-env')>();
    return {
        ...real,
        writeAcpTurnState: (file: string, state: unknown) => {
            turnFiles.writes.push([file, state]);
            return true;
        },
        removeAcpTurnFile: (file: string | undefined) => {
            if (file) turnFiles.removed.push(file);
        },
    };
});
vi.mock('./tool-approval', () => ({ requestToolApproval: vi.fn() }));
vi.mock('./user-question', () => ({ cancelPendingQuestionsForThread: vi.fn(), requestUserQuestion: vi.fn() }));
vi.mock('./tools/toolHooks', () => ({ toolHooksContext: { getContext: () => undefined } }));
vi.mock('./contextLimits', () => ({ recordReportedContextWindow: vi.fn(), getReportedContextWindow: vi.fn(), IMPLAUSIBLE_WINDOW: 100_000_000 }));
vi.mock('@mcpc-tech/acp-ai-provider', () => ({
    createACPProvider: vi.fn(() => {
        const model = {
            connection: null,
            sessionId: null,
            async connectClient() {},
            async doStream() {
                return { stream: null };
            },
        };
        return {
            model,
            languageModel: () => model,
            initSession: async () => ({}),
            cleanup: vi.fn(),
        };
    }),
}));

import { createACPProvider } from '@mcpc-tech/acp-ai-provider';
import { buildAcpEnv, prependAcpPathDir } from './acp-launch';
import { acpSessionManager, type ACPSessionConfig } from './acp-session-manager';

const execFileAsync = promisify(execFile);
const tempRoots: string[] = [];

function makeTempDir(prefix: string): string {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
    tempRoots.push(dir);
    return dir;
}

const lastSpawnEnv = () => (vi.mocked(createACPProvider).mock.calls.at(-1)![0] as unknown as { env: Record<string, string> }).env;

afterEach(async () => {
    await acpSessionManager.cleanupAllSessions();
    acpSessionManager.useRunningCliDir(null);
    acpSessionManager.useSecrets({ env: () => ({}), redact: t => t });
    vi.restoreAllMocks();
    vi.unstubAllEnvs();
    for (const dir of tempRoots.splice(0)) {
        fs.rmSync(dir, { recursive: true, force: true });
    }
});

describe('prependAcpPathDir', () => {
    it('merges Windows Path/PATH case-insensitively and prepends cliDir ahead of global Alma bin', () => {
        const cliDir = 'C:\\Temp\\alma-scratch\\cli-42';
        const globalDir = 'C:\\Users\\example\\AppData\\Local\\Alma\\bin';
        const sysDir = 'C:\\Windows\\System32';
        const env: Record<string, string> = {
            PATH: `${globalDir};${sysDir}`,
            OTHER: '1',
        };
        prependAcpPathDir(env, cliDir, {
            platform: 'win32',
            baseEnv: { Path: `${globalDir};${sysDir}` },
            dirExists: d => d === cliDir,
        });
        expect(Object.keys(env).filter(k => k.toLowerCase() === 'path')).toEqual(['Path']);
        expect(env.Path).toBe(`${cliDir};${globalDir};${sysDir}`);
        expect(env.OTHER).toBe('1');
    });

    it('collapses duplicate Path and PATH keys and deduplicates cliDir case-insensitively', () => {
        const cliDir = 'C:\\Temp\\alma\\cli-7';
        const env: Record<string, string> = {
            Path: 'C:\\old',
            PATH: `C:\\Windows;c:\\temp\\alma\\CLI-7\\;C:\\Tools;`,
        };
        prependAcpPathDir(env, cliDir, {
            platform: 'win32',
            baseEnv: { Path: 'C:\\ignored' },
            dirExists: () => true,
        });
        expect(Object.keys(env).filter(k => k.toLowerCase() === 'path')).toEqual(['Path']);
        expect(env.Path).toBe(`${cliDir};C:\\Windows;C:\\Tools`);
    });

    it('handles empty Windows Path without leaving a trailing delimiter', () => {
        const cliDir = 'C:\\Temp\\alma\\cli-9';
        const env: Record<string, string> = {};
        prependAcpPathDir(env, cliDir, {
            platform: 'win32',
            baseEnv: { Path: '' },
            dirExists: () => true,
        });
        expect(env).toEqual({ Path: cliDir });
    });

    it('prepends on POSIX with colon separator and deduplicates trailing slashes', () => {
        const cliDir = '/tmp/alma/cli-10';
        const env: Record<string, string> = { PATH: '/usr/local/bin:/tmp/alma/cli-10/:/usr/bin' };
        prependAcpPathDir(env, cliDir, {
            platform: 'darwin',
            baseEnv: { PATH: '/usr/bin' },
            dirExists: () => true,
        });
        expect(env.PATH).toBe('/tmp/alma/cli-10:/usr/local/bin:/usr/bin');
    });

    it('degrades safely when directory is null, empty, missing, or a file', () => {
        const root = makeTempDir('alma-cli-missing-');
        const missing = path.join(root, 'does-not-exist');
        const regularFile = path.join(root, 'alma.cmd');
        fs.writeFileSync(regularFile, '@echo off\r\n');
        const env: Record<string, string> = { PATH: '/usr/bin' };
        for (const candidate of [null, undefined, '', missing, regularFile]) {
            prependAcpPathDir(env, candidate, { platform: 'darwin', baseEnv: { PATH: '/usr/bin' } });
        }
        expect(env).toEqual({ PATH: '/usr/bin' });
    });
});

describe('acpSessionManager running CLI PATH injection', () => {
    it('prepends cli-<pid> to a single canonical Path/PATH key ahead of secrets and apiProviderEnv', async () => {
        const root = makeTempDir('alma-acp-cli-');
        const cwd = path.join(root, 'work');
        const cliDir = path.join(root, 'cli-1234');
        const globalDir = path.join(root, 'global-bin');
        fs.mkdirSync(cwd, { recursive: true });
        fs.mkdirSync(cliDir, { recursive: true });
        fs.mkdirSync(globalDir, { recursive: true });
        fs.writeFileSync(path.join(cliDir, 'alma'), '#!/bin/sh\necho running\n', { mode: 0o700 });
        fs.writeFileSync(path.join(cliDir, 'alma.cmd'), '@echo off\r\necho running-instance\r\n');
        fs.writeFileSync(path.join(globalDir, 'alma.cmd'), '@echo off\r\necho global-stale\r\n');

        const sep = path.delimiter;
        const sys32 = process.platform === 'win32' ? path.join(process.env.SystemRoot || 'C:\\Windows', 'System32') : '/usr/bin';
        const altKey = process.platform === 'win32' ? (Object.keys(process.env).find(k => k.toLowerCase() === 'path') === 'PATH' ? 'Path' : 'PATH') : 'PATH';
        acpSessionManager.useRunningCliDir(() => cliDir);
        acpSessionManager.useSecrets({ env: () => ({ [altKey]: `${globalDir}${sep}${sys32}${sep}extra`, MY_SECRET: 'val' }), redact: t => t });

        const config: ACPSessionConfig = {
            command: 'codex-acp',
            args: [],
            cwd,
            mcpServers: [],
            apiProviderEnv: { [altKey]: `${globalDir}${sep}${sys32}${sep}api-dir` } as ACPSessionConfig['apiProviderEnv'],
        };
        await acpSessionManager.getOrCreateSession('cli-path-test', 'codex', config);
        const env = lastSpawnEnv();
        const pathKeys = Object.keys(env).filter(k => (process.platform === 'win32' ? k.toLowerCase() === 'path' : k === 'PATH'));
        expect(pathKeys).toHaveLength(1);
        const entries = env[pathKeys[0]].split(sep);
        expect(entries[0]).toBe(cliDir);
        expect(entries).toContain(globalDir);
        expect(entries.indexOf(cliDir)).toBeLessThan(entries.indexOf(globalDir));
        expect(env.MY_SECRET).toBe('val');

        if (process.platform === 'win32') {
            const cmdExe = path.join(sys32, 'cmd.exe');
            const { stdout } = await execFileAsync(cmdExe, ['/d', '/c', 'alma'], {
                env: { ...process.env, ...env },
            });
            expect(stdout.trim()).toBe('running-instance');
        }
    });

    it('keeps session creation working when runningCliDir is null or missing', async () => {
        const root = makeTempDir('alma-acp-cli-none-');
        const cwd = path.join(root, 'work');
        const missing = path.join(root, 'cli-gone');
        fs.mkdirSync(cwd, { recursive: true });
        acpSessionManager.useRunningCliDir(() => missing);

        await acpSessionManager.getOrCreateSession('cli-missing-test', 'codex', {
            command: 'codex-acp',
            args: [],
            cwd,
            mcpServers: [],
        });
        const env = lastSpawnEnv();
        const pathKeys = Object.keys(env).filter(k => (process.platform === 'win32' ? k.toLowerCase() === 'path' : k === 'PATH'));
        expect(pathKeys).toHaveLength(1);
        expect(env[pathKeys[0]]).not.toContain(missing);
    });

    it('buildAcpEnv does not emit duplicate Path/PATH keys when apiProviderEnv sets PATH on Windows', () => {
        if (process.platform !== 'win32') return;
        const overridden = 'C:\\Custom\\Bin;C:\\Windows\\System32';
        const env = buildAcpEnv('codex-acp', { PATH: overridden } as Record<string, string>);
        const pathKeys = Object.keys(env).filter(k => k.toLowerCase() === 'path');
        expect(pathKeys).toHaveLength(1);
        expect(env[pathKeys[0]]).toBe(overridden);
    });
});
