import { afterEach, describe, expect, it } from 'vitest';
import * as path from 'node:path';
import {
    clearShellCache,
    configureTerminalShell,
    configureWindowsShellPreference,
    getInteractiveShell,
    getPosixShell,
    getShellInfo,
    getTerminalShell,
    getUserShell,
    getWindowsNiubashPath,
    getWindowsPowerShellPath,
    isPwsh,
    resolveTerminalShell,
} from './shellDetector';

// Windows path semantics on any host: the resolver joins with the host's
// `path`, so the fixtures are built the same way and compared by string.
// PATH entries are kept drive-less because on POSIX hosts `path.delimiter`
// is ':' and a `C:` drive prefix would be split as a separator.
const j = (...parts: string[]) => path.join(...parts);
const existsIn = (files: string[]) => (file: string) => files.includes(file);

describe('getWindowsPowerShellPath', () => {
    it('falls back to Windows PowerShell 5.1 when pwsh is installed nowhere', () => {
        expect(getWindowsPowerShellPath({ PATH: j('Windows', 'System32') }, () => false)).toBe('powershell.exe');
    });

    it('prefers pwsh.exe found on PATH over every default install location', () => {
        const onPath = j('tools', 'pwsh', 'pwsh.exe');
        const msi = j('C:', 'Program Files', 'PowerShell', '7', 'pwsh.exe');
        const env = { PATH: [j('Windows', 'System32'), j('tools', 'pwsh')].join(path.delimiter), ProgramFiles: j('C:', 'Program Files') };
        expect(getWindowsPowerShellPath(env, existsIn([onPath, msi]))).toBe(onPath);
    });

    it('finds the MSI/winget install when pwsh is not on PATH', () => {
        const msi = j('C:', 'Program Files', 'PowerShell', '7', 'pwsh.exe');
        const env = { PATH: j('Windows', 'System32'), ProgramFiles: j('C:', 'Program Files') };
        expect(getWindowsPowerShellPath(env, existsIn([msi]))).toBe(msi);
    });

    it('finds the Store/MSIX alias under LOCALAPPDATA\\Microsoft\\WindowsApps', () => {
        const store = j('C:', 'Users', 'u', 'AppData', 'Local', 'Microsoft', 'WindowsApps', 'pwsh.exe');
        const env = { PATH: '', LOCALAPPDATA: j('C:', 'Users', 'u', 'AppData', 'Local') };
        expect(getWindowsPowerShellPath(env, existsIn([store]))).toBe(store);
    });

    it('never picks powershell.exe from PATH as a pwsh hit', () => {
        const legacy = j('Windows', 'System32', 'WindowsPowerShell', 'v1.0', 'powershell.exe');
        const env = { PATH: path.dirname(legacy) };
        expect(getWindowsPowerShellPath(env, existsIn([legacy]))).toBe('powershell.exe');
    });
});

describe('getWindowsNiubashPath', () => {
    it('prefers niu.exe found on PATH (an installer dir or a Scoop shim) over the default install locations', () => {
        const onPath = j('tools', 'niu', 'niu.exe');
        const installed = j('C:', 'Users', 'u', 'AppData', 'Local', 'Programs', 'Niubash', 'niu.exe');
        const env = {
            PATH: [j('Windows', 'System32'), j('tools', 'niu')].join(path.delimiter),
            LOCALAPPDATA: j('C:', 'Users', 'u', 'AppData', 'Local'),
        };
        expect(getWindowsNiubashPath(env, existsIn([onPath, installed]))).toBe(onPath);
    });

    it('finds the per-user installer location under LOCALAPPDATA\\Programs\\Niubash', () => {
        const installed = j('C:', 'Users', 'u', 'AppData', 'Local', 'Programs', 'Niubash', 'niu.exe');
        const env = { PATH: j('Windows', 'System32'), LOCALAPPDATA: j('C:', 'Users', 'u', 'AppData', 'Local') };
        expect(getWindowsNiubashPath(env, existsIn([installed]))).toBe(installed);
    });

    it('finds the all-users install under Program Files', () => {
        const installed = j('C:', 'Program Files', 'Niubash', 'niu.exe');
        const env = { PATH: '', ProgramFiles: j('C:', 'Program Files') };
        expect(getWindowsNiubashPath(env, existsIn([installed]))).toBe(installed);
    });

    it('is null when niubash is installed nowhere', () => {
        expect(getWindowsNiubashPath({ PATH: j('Windows', 'System32') }, () => false)).toBeNull();
    });
});

describe('isPwsh', () => {
    it('recognises pwsh by basename regardless of case or location', () => {
        expect(isPwsh(j('C:', 'Program Files', 'PowerShell', '7', 'pwsh.exe'))).toBe(true);
        expect(isPwsh('PWSH.EXE')).toBe(true);
        expect(isPwsh('powershell.exe')).toBe(false);
        expect(isPwsh(j('C:', 'Program Files', 'Git', 'bin', 'bash.exe'))).toBe(false);
    });
});

describe('Windows shell preference', () => {
    const realPlatform = process.platform;
    afterEach(() => {
        Object.defineProperty(process, 'platform', { value: realPlatform });
        configureWindowsShellPreference('auto');
        clearShellCache();
    });

    it('the built-in terminal uses the same shell as tool commands', () => {
        Object.defineProperty(process, 'platform', { value: 'win32' });
        configureWindowsShellPreference('powershell');
        expect(getShellInfo().type).toBe('powershell');
        expect(getInteractiveShell()).toBe(getShellInfo().path);
    });

    it('PowerShell loads the user profile, as Git Bash runs as a login shell', () => {
        Object.defineProperty(process, 'platform', { value: 'win32' });
        configureWindowsShellPreference('powershell');
        expect(getShellInfo().args).toEqual(['-Command']);
    });

    it('a niubash preference with niubash nowhere installed falls back instead of failing', () => {
        // Relies on the test host having neither niubash nor Git Bash where
        // the (Windows-spelled) detectors look; the fallback chain must land
        // on PowerShell, never throw or return an empty path.
        Object.defineProperty(process, 'platform', { value: 'win32' });
        configureWindowsShellPreference('niubash');
        const info = getShellInfo();
        expect(info.type).toBe('powershell');
        expect(info.path).toBeTruthy();
    });
});

describe('terminal.shell (resolveTerminalShell)', () => {
    const posix = (files: string[]) => (file: string) => files.includes(file);

    it('takes an absolute path to an executable as is', () => {
        expect(resolveTerminalShell('/opt/homebrew/bin/fish', { PATH: '/usr/bin' }, 'darwin', posix(['/opt/homebrew/bin/fish']))).toBe(
            '/opt/homebrew/bin/fish'
        );
    });

    it('finds a bare name on PATH, expands ~ and drops quotes', () => {
        const env = { PATH: '/usr/bin:/opt/homebrew/bin', HOME: '/Users/u' };
        expect(resolveTerminalShell('fish', env, 'darwin', posix(['/opt/homebrew/bin/fish']))).toBe('/opt/homebrew/bin/fish');
        expect(resolveTerminalShell('~/bin/nu', env, 'linux', posix(['/Users/u/bin/nu']))).toBe('/Users/u/bin/nu');
        expect(resolveTerminalShell('"/bin/zsh"', env, 'darwin', posix(['/bin/zsh']))).toBe('/bin/zsh');
    });

    it('is null for a missing, relative or empty shell', () => {
        expect(resolveTerminalShell('/nope/zsh', { PATH: '/usr/bin' }, 'darwin', posix([]))).toBeNull();
        expect(resolveTerminalShell('bin/zsh', { PATH: '/usr/bin' }, 'darwin', posix(['/usr/bin/bin/zsh']))).toBeNull();
        expect(resolveTerminalShell('  ', { PATH: '/usr/bin' }, 'darwin', posix(['/usr/bin/']))).toBeNull();
    });

    it('resolves pwsh, cmd and Git Bash on Windows with PATHEXT', () => {
        const pwsh = 'C:\\Program Files\\PowerShell\\7\\pwsh.exe';
        const cmd = 'C:\\Windows\\System32\\cmd.exe';
        const bash = 'C:\\Program Files\\Git\\bin\\bash.exe';
        const env = { Path: 'C:\\Windows\\System32;C:\\Program Files\\PowerShell\\7', PATHEXT: '.COM;.EXE;.BAT;.CMD' };
        const exists = (f: string) => [pwsh, cmd, bash].map(x => x.toLowerCase()).includes(f.toLowerCase());
        expect(resolveTerminalShell('pwsh', env, 'win32', exists)?.toLowerCase()).toBe(pwsh.toLowerCase());
        expect(resolveTerminalShell('cmd.exe', env, 'win32', exists)).toBe(cmd);
        expect(resolveTerminalShell(bash, env, 'win32', exists)).toBe(bash);
        expect(resolveTerminalShell('C:\\Program Files\\Git\\bin\\bash', env, 'win32', exists)?.toLowerCase()).toBe(bash.toLowerCase());
        expect(resolveTerminalShell('powershell', env, 'win32', exists)).toBeNull();
    });
});

describe('terminal.shell (getTerminalShell)', () => {
    afterEach(() => configureTerminalShell(''));

    it('falls back to the default shell when the configured one is missing', () => {
        configureTerminalShell('/definitely/not/a/shell');
        expect(getTerminalShell()).toBe(getInteractiveShell());
    });

    it('uses the configured shell when it is there', () => {
        configureTerminalShell(process.execPath); // an executable on every host
        expect(getTerminalShell()).toBe(process.execPath);
        configureTerminalShell('');
        expect(getTerminalShell()).toBe(getInteractiveShell());
    });
});

describe('getPosixShell (tool commands on macOS/Linux)', () => {
    const has = (files: string[]) => (f: string) => files.includes(f);
    it('keeps a login shell that speaks sh syntax', () => {
        expect(getPosixShell({ SHELL: '/bin/zsh' }, has([]))).toBe('/bin/zsh');
        expect(getPosixShell({ SHELL: '/usr/bin/bash' }, has([]))).toBe('/usr/bin/bash');
        expect(getPosixShell({ SHELL: '/bin/dash' }, has([]))).toBe('/bin/dash');
    });
    it('uses bash instead of fish, nu, xonsh or elvish (Discord: tangcuyu)', () => {
        for (const sh of ['/usr/bin/fish', '/home/u/.cargo/bin/nu', '/usr/bin/xonsh', '/usr/bin/elvish', '/usr/bin/pwsh']) {
            expect(getPosixShell({ SHELL: sh }, has(['/bin/bash']))).toBe('/bin/bash');
        }
        expect(getPosixShell({ SHELL: '/usr/bin/fish' }, has(['/usr/bin/bash']))).toBe('/usr/bin/bash');
    });
    it('falls back to sh when there is no bash, and to bash when SHELL is unset', () => {
        expect(getPosixShell({ SHELL: '/usr/bin/fish' }, has([]))).toBe('/bin/sh');
        expect(getPosixShell({}, has(['/bin/bash']))).toBe('/bin/bash');
    });
});

describe('getUserShell (a terminal tab a person opens)', () => {
    // A fish login shell stays fish in the user's own tab (the agent's
    // commands still get bash): it gave macOS's bash 3.2 (Discord: littlepoint).
    const isExec = existsIn(['/opt/homebrew/bin/fish', '/bin/zsh', '/bin/bash']);
    it('runs $SHELL whatever its syntax', () => {
        expect(getUserShell({ SHELL: '/opt/homebrew/bin/fish' }, isExec, () => '/bin/zsh')).toBe('/opt/homebrew/bin/fish');
    });
    it('takes the account shell when $SHELL is missing (a launchd start)', () => {
        expect(getUserShell({}, isExec, () => '/bin/zsh')).toBe('/bin/zsh');
    });
    it('falls back to the posix pick', () => {
        expect(getUserShell({ SHELL: '/gone/fish' }, isExec, () => undefined)).toBe(getPosixShell({ SHELL: '/gone/fish' }));
    });
});
